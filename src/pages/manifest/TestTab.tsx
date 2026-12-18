import React, { useState } from 'react';
import { lastValueFrom } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { Alert, Button, EmptyState, Field, Input, RadioButtonGroup, Select, Stack } from '@grafana/ui';
import { Manifest } from '../../shared/manifest';
import { Connection, DATASOURCE_TYPE } from '../../shared/registry';
import { usePageStyles } from '../../components/shared';

interface Props {
  name: string;
  connections: Connection[];
  draft?: Manifest;
  hasSavedDraft: boolean;
  dirty: boolean;
  /** Absent when the user can't edit manifests. */
  onSaveDraft?: () => void;
  /** Absent when the user can't create connections. */
  onNewConnection?: () => void;
}

interface FrameJSON {
  schema?: { fields: Array<{ name: string }>; meta?: { executedQueryString?: string } };
  data?: { values: unknown[][] };
}

/** Runs a query through a real connection, against the published manifest or the saved draft. */
export function TestTab({ connections, draft, hasSavedDraft, dirty, onSaveDraft, onNewConnection }: Props) {
  const s = usePageStyles();
  const [uid, setUid] = useState<string | undefined>(connections[0]?.uid);
  const [target, setTarget] = useState<'draft' | 'published'>(hasSavedDraft ? 'draft' : 'published');
  const [queryId, setQueryId] = useState<string>();
  const [params, setParams] = useState<Record<string, string>>({});
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState<{ frame?: FrameJSON; error?: string; ms?: number }>();

  if (connections.length === 0) {
    return (
      <EmptyState
        variant="call-to-action"
        message="Tests run through a connection"
        button={
          onNewConnection && (
            <Button icon="plus" onClick={onNewConnection}>
              New connection
            </Button>
          )
        }
      >
        {onNewConnection
          ? 'Create a connection with a URL and credentials, then run queries against the published manifest or your draft.'
          : 'No connection uses this manifest yet. Ask an administrator to create one.'}
      </EmptyState>
    );
  }

  const query = draft?.queries.find((q) => q.id === queryId) ?? draft?.queries[0];

  const runQuery = async () => {
    if (!query || !uid) {
      return;
    }
    setRunning(true);
    const started = performance.now();
    const values: Record<string, string | string[]> = {};
    for (const p of query.params ?? []) {
      const v = params[p.key];
      if (v) {
        values[p.key] = p.type === 'multiselect' ? v.split(',').map((x) => x.trim()) : v;
      }
    }
    try {
      const res = await lastValueFrom(
        getBackendSrv().fetch<{ results: Record<string, { frames?: FrameJSON[]; error?: string }> }>({
          url: '/api/ds/query',
          method: 'POST',
          showErrorAlert: false,
          data: {
            from: 'now-6h',
            to: 'now',
            queries: [
              {
                refId: 'A',
                datasource: { uid, type: DATASOURCE_TYPE },
                queryId: query.id,
                params: values,
                draft: target === 'draft',
              },
            ],
          },
        })
      );
      const a = res.data.results.A;
      setResult({ frame: a.frames?.[0], error: a.error, ms: Math.round(performance.now() - started) });
    } catch (e) {
      const err = e as { data?: { results?: Record<string, { error?: string }>; message?: string } };
      setResult({ error: err.data?.results?.A?.error ?? err.data?.message ?? String(e) });
    } finally {
      setRunning(false);
    }
  };

  const fields = result?.frame?.schema?.fields ?? [];
  const cols = result?.frame?.data?.values ?? [];
  const rowCount = cols[0]?.length ?? 0;

  return (
    <Stack direction="column" gap={2}>
      <div className={s.panel}>
        <Stack gap={2} wrap="wrap" alignItems="flex-end">
          <Field label="Connection" noMargin>
            <Select
              width={32}
              options={connections.map((c) => ({ label: c.name, value: c.uid }))}
              value={uid}
              onChange={(o) => setUid(o.value)}
            />
          </Field>
          <Field label="Run against" noMargin>
            <RadioButtonGroup
              options={[
                { label: 'Published', value: 'published' },
                { label: 'Saved draft', value: 'draft', description: hasSavedDraft ? undefined : 'Save a draft first' },
              ]}
              value={target}
              disabledOptions={hasSavedDraft ? [] : ['draft']}
              onChange={(v) => setTarget(v as 'draft' | 'published')}
            />
          </Field>
          <Field label="Query" noMargin>
            <Select
              width={32}
              options={(draft?.queries ?? []).map((q) => ({ label: q.label ?? q.id, value: q.id }))}
              value={query?.id}
              onChange={(o) => {
                setQueryId(o.value);
                setParams({});
              }}
            />
          </Field>
          {(query?.params ?? []).map((p) => (
            <Field
              key={p.key}
              label={p.label ?? p.key}
              description={p.type === 'multiselect' ? 'Comma separated' : undefined}
              noMargin
            >
              <Input
                width={20}
                placeholder={p.placeholder ?? (p.options ?? []).join(', ')}
                value={params[p.key] ?? ''}
                onChange={(e) => setParams({ ...params, [p.key]: e.currentTarget.value })}
              />
            </Field>
          ))}
          <Button icon={running ? 'spinner' : 'play'} disabled={running || !query} onClick={runQuery}>
            Run
          </Button>
        </Stack>
        {dirty && target === 'draft' && onSaveDraft && (
          <Alert severity="info" title="The editor has unsaved changes" style={{ marginTop: 16, marginBottom: 0 }}>
            Tests use the saved draft.{' '}
            <Button size="sm" variant="secondary" onClick={onSaveDraft}>
              Save draft
            </Button>
          </Alert>
        )}
      </div>

      {result?.error && <Alert title="Query failed">{result.error}</Alert>}
      {result && !result.error && (
        <div className={s.panel}>
          <Stack justifyContent="space-between" wrap="wrap">
            <span className={s.mono}>{result.frame?.schema?.meta?.executedQueryString}</span>
            <span className={s.muted}>
              {rowCount} row{rowCount === 1 ? '' : 's'} · {result.ms} ms
            </span>
          </Stack>
          <div style={{ overflowX: 'auto', marginTop: 8 }}>
            <table className={s.table}>
              <thead>
                <tr>
                  {fields.map((f) => (
                    <th key={f.name}>{f.name}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {Array.from({ length: Math.min(rowCount, 50) }, (_, r) => (
                  <tr key={r}>
                    {cols.map((col, c) => (
                      <td key={c} className={s.mono}>
                        {col[r] === null || col[r] === undefined ? '' : String(col[r])}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </Stack>
  );
}
