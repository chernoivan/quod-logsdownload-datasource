import React, { ChangeEvent, useState, useEffect } from 'react';
import { InlineField, Input, Select, Stack, Button, Alert } from '@grafana/ui';
import { QueryEditorProps, SelectableValue } from '@grafana/data';
import { DataSource } from '../datasource';
import { MyDataSourceOptions, MyQuery } from '../types';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

export function QueryEditor({ query, datasource, onChange, onRunQuery, range }: Props) {
  const [downloadInProgress, setDownloadInProgress] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [jobs, setJobs] = useState<string[]>([]);
  const [filenames, setFilenames] = useState<string[]>([]);
  const [selectedJob, setSelectedJob] = useState<SelectableValue<string> | null>(null);
  const [selectedFilename, setSelectedFilename] = useState<SelectableValue<string> | null>(null);

  const { queryText } = query;

  // Загрузка списка jobs
useEffect(() => {
  if (!range) {
    setError('Time range is not defined.');
    return;
  }

  const start = range.from.valueOf() * 1e6; // В наносекундах
  const end = range.to.valueOf() * 1e6;

  datasource
    .getResource<{ status: string; data: string[] }>(`label/job?start=${start}&end=${end}`)
    .then((response) => {
      console.log('Jobs response:', response); // Логируем весь ответ
      if (response.status === 'success' && Array.isArray(response.data)) {
        setJobs(response.data); // Устанавливаем список jobs
      } else {
        console.error('Unexpected response format:', response);
        setError('Failed to fetch jobs: Unexpected response format');
        setJobs([]);
      }
    })
    .catch((err) => {
      console.error('Failed to fetch jobs:', err);
      setError(`Failed to fetch jobs: ${err.message || err}`);
    });
}, [datasource, range]);


  // Загрузка filenames для выбранного job
  useEffect(() => {
    if (selectedJob?.value && range) {
      const start = range.from.valueOf() * 1e6;
      const end = range.to.valueOf() * 1e6;

      datasource
        .getResource<{ status: string; data: Array<{ filename: string }> }>(
          `series?match[]={job="${selectedJob.value}"}&start=${start}&end=${end}`
        )
        .then((response) => {
          if (response?.status === 'success' && Array.isArray(response.data)) {
            const filenamesList = response.data.map((item) => item.filename);
            setFilenames(filenamesList);
          } else {
            console.error('Unexpected filenames format:', response);
            setFilenames([]);
          }
        })
        .catch((err) => {
          console.error('Failed to fetch filenames:', err);
          setError(`Failed to fetch filenames: ${err.message || err}`);
        });
    } else {
      setFilenames([]);
      setSelectedFilename(null);
    }
  }, [selectedJob, datasource, range]);

  const onJobChange = (item: SelectableValue<string>) => {
    setSelectedJob(item);
  };

  const onFilenameChange = (item: SelectableValue<string>) => {
    setSelectedFilename(item);
    if (item.value && selectedJob?.value) {
      const newQueryText = `{job="${selectedJob.value}", filename="${item.value}"}`;
      onChange({ ...query, queryText: newQueryText });
      onRunQuery();
    }
  };

  const handleDownloadLogs = async () => {
    if (!range) {
      setError('Failed to get time range');
      return;
    }

    if (!queryText || queryText.trim() === '') {
      setError('Query text cannot be empty');
      return;
    }

    setDownloadInProgress(true);
    setError(null);

    try {
      const response = await datasource.postResource<Blob>(
        'query',
        {
          queries: [
            {
              refId: 'A',
              queryText,
              timeRange: {
                from: range.from.valueOf(),
                to: range.to.valueOf(),
              },
            },
          ],
        },
        { responseType: 'blob' }
      );

      const filename = selectedFilename?.value || 'unknown';
      const job = selectedJob?.value || 'unknown';
      const date = new Date().toISOString().split('T')[0];
      const zipFileName = `${job}_${filename}_${date}.zip`;

      const url = window.URL.createObjectURL(response);
      const link = document.createElement('a');
      link.href = url;
      link.download = zipFileName;
      link.click();
      window.URL.revokeObjectURL(url);
    } catch (err) {
      console.error('Error during log download', err);
      setError(err instanceof Error ? err.message : 'Unknown error');
    } finally {
      setDownloadInProgress(false);
    }
  };

  return (
    <Stack gap={0}>
      <InlineField label="Job" labelWidth={16}>
        <Select
          options={jobs.map((job) => ({ label: job, value: job }))}
          value={selectedJob}
          onChange={onJobChange}
          placeholder="Select a job"
          isClearable
          width={30}
        />
      </InlineField>

      <InlineField label="Filename" labelWidth={16}>
        <Select
          options={filenames.map((filename) => ({ label: filename, value: filename }))}
          value={selectedFilename}
          onChange={onFilenameChange}
          placeholder="Select a filename"
          isClearable
          width={30}
          disabled={!selectedJob?.value}
        />
      </InlineField>

      <InlineField label="Query Text" labelWidth={16}>
        <Input
          value={queryText || ''}
          onChange={(e: ChangeEvent<HTMLInputElement>) => onChange({ ...query, queryText: e.currentTarget.value })}
          placeholder="Enter query text"
          required
        />
      </InlineField>

      <Button
        variant="secondary"
        onClick={handleDownloadLogs}
        disabled={downloadInProgress}
      >
        {downloadInProgress ? 'Downloading...' : 'Download Logs'}
      </Button>

      {error && <Alert title="Error" severity="error">{error}</Alert>}
    </Stack>
  );
}
