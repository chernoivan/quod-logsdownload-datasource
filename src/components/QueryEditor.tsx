import React, { ChangeEvent, useState } from 'react';
import { InlineField, Input, Stack, Button, Alert } from '@grafana/ui';
import { QueryEditorProps } from '@grafana/data';
import { DataSource } from '../datasource';
import { MyDataSourceOptions, MyQuery } from '../types';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

// interface DownloadLogsResponse {
//   logs: string;  // Это пример того, что может содержать ответ
// }

export function QueryEditor({ query, datasource, onChange, onRunQuery, range }: Props) {
  const [downloadInProgress, setDownloadInProgress] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const { queryText } = query;

  const onQueryTextChange = (event: ChangeEvent<HTMLInputElement>) => {
    onChange({ ...query, queryText: event.target.value });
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
      const queryString = queryText.startsWith('{') && queryText.endsWith('}')
        ? queryText
        : `{filename="${queryText}", job="varloggs"}`;
  
        const response = await datasource.postResource<{ logs: string }>('query', {
          queries: [
            {
              refId: 'A',
              queryText: queryString,
              timeRange: {
                from: range.from.valueOf(),
                to: range.to.valueOf(),
              },
            },
          ],
        });
  
      const logs = response.logs; // Ответ уже строка, объединение не требуется

      const filenameMatch = queryText.match(/filename="([^"]+)"/);
      const jobMatch = queryText.match(/job="([^"]+)"/);

      const filename = filenameMatch ? filenameMatch[1] : 'unknown';
      const job = jobMatch ? jobMatch[1] : 'unknown';
      const date = new Date().toISOString().split('T')[0]; // Формат: YYYY-MM-DD
      const logFileName = `${job}_${filename}_${date}.log`;

      const blob = new Blob([logs], { type: 'text/plain' });
      const url = window.URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = logFileName;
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
      <InlineField label="Query Text" labelWidth={16} tooltip="Enter a LogQL query">
        <Input
          id="query-editor-query-text"
          onChange={onQueryTextChange}
          value={queryText || ''}
          required
          placeholder="Enter a query"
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
