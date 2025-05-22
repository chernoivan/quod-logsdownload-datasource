import React, { useState, useEffect } from 'react';
import { InlineField, Input, MultiSelect, Select, Button } from '@grafana/ui';
import { QueryEditorProps, SelectableValue } from '@grafana/data';
import { DataSource } from '../datasource';
import { MyDataSourceOptions, MyQuery } from '../types';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

export function QueryEditor({ query, datasource, onChange, onRunQuery, range }: Props) {
  const [downloadInProgress, setDownloadInProgress] = useState(false);
  const [jobs, setJobs] = useState<string[]>([]);
  const [filenames, setFilenames] = useState<string[]>([]);
  const [selectedJob, setSelectedJob] = useState<SelectableValue<string> | null>(null);
  const [selectedFilenames, setSelectedFilenames] = useState<Array<SelectableValue<string>>>([]);

  const { queryText } = query;

  //jobs
  useEffect(() => {
    if (!range) return;

    const start = range.from.valueOf() * 1e6;
    const end = range.to.valueOf() * 1e6;

    datasource
      .getResource<{ status: string; data: string[] }>(`label/job?start=${start}&end=${end}`)
      .then((response) => {
        if (response.status === 'success') {
          setJobs(response.data || []);
        }
      });
  }, [datasource, range]);

  // filenames for job
  useEffect(() => {
    if (selectedJob?.value && range) {
      const start = range.from.valueOf() * 1e6;
      const end = range.to.valueOf() * 1e6;

      datasource
        .getResource<{ status: string; data: Array<{ filename: string }> }>(
          `series?match[]={job="${selectedJob.value}"}&start=${start}&end=${end}`
        )
        .then((response) => {
          if (response.status === 'success') {
            const filenamesList = response.data.map((item) => item.filename);
            setFilenames(filenamesList);
          }
        });
    } else {
      setFilenames([]);
      setSelectedFilenames([]);
    }
  }, [selectedJob, datasource, range]);

  const onJobChange = (item: SelectableValue<string>) => {
    setSelectedJob(item);
  };

const onFilenamesChange = (items: Array<SelectableValue<string>>) => {
  setSelectedFilenames(items);

  const filenamesRegex = items.map((item) => item.value).join('|');
  if (selectedJob?.value) {
    const newQueryText = `{job="${selectedJob.value}", filename=~"${filenamesRegex}"}`;
    onChange({ ...query, queryText: newQueryText });
    onRunQuery();
  }
};

  const handleDownloadLogs = async () => {
    if (!range) return;

    if (!queryText || queryText.trim() === '') return;

    setDownloadInProgress(true);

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

      const job = selectedJob?.value || 'unknown';
      const date = new Date().toISOString().split('T')[0];
      const zipFileName = `${job}_${date}.zip`;

      const url = window.URL.createObjectURL(response);
      const link = document.createElement('a');
      link.href = url;
      link.download = zipFileName;
      link.click();
      window.URL.revokeObjectURL(url);
    } finally {
      setDownloadInProgress(false);
    }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
      <div style={{ display: 'flex', gap: '16px', alignItems: 'center' }}>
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

        <InlineField label="Filenames" labelWidth={16}>
          <MultiSelect
            options={filenames.map((filename) => ({ label: filename, value: filename }))}
            value={selectedFilenames}
            onChange={onFilenamesChange}
            placeholder="Select filenames"
            isDisabled={!selectedJob?.value}
            width={30}
          />
        </InlineField>
      </div>

      <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
        <label style={{ minWidth: '80px', fontWeight: '600' }}>Loki query:</label>
        <Input
          value={query.queryText || ''}
          onChange={(e) => onChange({ ...query, queryText: e.currentTarget.value })}
          placeholder="Enter query text"
          required
          style={{ flexGrow: 1 }}
        />
      </div>

      <Button
        variant="secondary"
        onClick={handleDownloadLogs}
        disabled={downloadInProgress}
        style={{ 
          width: '200px', 
          maxWidth: '200px', 
          minWidth: '200px', 
          textAlign: 'center', 
          display: 'flex', 
          justifyContent: 'center', 
          alignItems: 'center' 
        }}
      >
        {downloadInProgress ? 'Downloading...' : 'Download Logs'}
      </Button>
    </div>
  );
}
