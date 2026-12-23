import React, { useEffect, useRef, useState } from 'react';
import { Subscription } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { Alert, Button, Combobox, EmptyState, Field, Input, RadioButtonGroup, Stack } from '@grafana/ui';
import { Manifest } from '../../shared/manifest';
import { Connection, DATASOURCE_TYPE } from '../../shared/registry';
import { usePageStyles } from '../../components/shared';
import { RequestDetails, RequestSummary, ResponseSummary } from './RequestDetails';

interface Props {
  name: string;
  connections: Connection[];
  draft?: Manifest;
  hasSavedDraft: boolean;
  /** Whether the user may run unpublished drafts; the backend refuses other users (SEC-FR-09). */
  canTestDrafts: boolean;
  dirty: boolean;
  /** Absent when the user can't edit manifests. */
  onSaveDraft?: () => void;
  /** Absent when the user can't create connections. */
  onNewConnection?: () => void;
}

interface FrameJSON {
  schema?: {
    fields: Array<{ name: string }>;
    meta?: { executedQueryString?: string; custom?: { request?: RequestSummary; response?: ResponseSummary } };
  };
  data?: { values: unknown[][] };
}

interface QueryResult {
  frames?: FrameJSON[];
  error?: string;
}

interface RunResult {
  frame?: FrameJSON;
  error?: string;
  ms?: number;
}

/** Runs a query through a real connection, against the published manifest or the saved draft. */
export function TestTab({
  connections,
  draft,
  hasSavedDraft,
  canTestDrafts,
  dirty,
  onSaveDraft,
  onNewConnection,
}: Props) {
  const s = usePageStyles();
  const draftRunnable = canTestDrafts && hasSavedDraft;
  const [uid, setUid] = useState<string | undefined>(connections[0]?.uid);
  const [target, setTarget] = useState<'draft' | 'published'>(draftRunnable ? 'draft' : 'published');
  const [queryId, setQueryId] = useState<string>();
  const [params, setParams] = useState<ReadonlyMap<string, string>>(new Map());
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState<RunResult>();
  // The run in flight. Unsubscribing aborts its HTTP request, and Grafana then
  // cancels the query in the backend (REL-FR-05).
  const inFlight = useRef<Subscription | undefined>(undefined);
  useEffect(() => () => inFlight.current?.unsubscribe(), []);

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

  const runQuery = () => {
    if (!query || !uid) {
      return;
    }
    inFlight.current?.unsubscribe();
    setRunning(true);
    const started = performance.now();
    const elapsed = () => Math.round(performance.now() - started);
    const values = Object.fromEntries(
      (query.params ?? []).flatMap((p) => {
        const v = params.get(p.key);
        return v ? [[p.key, p.type === 'multiselect' ? v.split(',').map((x) => x.trim()) : v]] : [];
      })
    );
    inFlight.current = getBackendSrv()
      .fetch<{ results: Record<string, QueryResult> }>({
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
              draft: draftRunnable && target === 'draft',
              // Ask for the response headers and body start, which dashboards don't get (OBS-FR-05).
              inspect: true,
            },
          ],
        },
      })
      .subscribe({
        next: (res) => {
          const a = res.data.results.A;
          setResult({ frame: a.frames?.[0], error: a.error, ms: elapsed() });
        },
        error: (e) => {
          // Grafana answers a failed query with an HTTP error whose body still holds the
          // result, including the frame that describes the request that was sent.
          const err = e as { data?: { results?: Record<string, QueryResult>; message?: string } };
          const a = err.data?.results?.A;
          setResult({ frame: a?.frames?.[0], error: a?.error ?? err.data?.message ?? String(e), ms: elapsed() });
          setRunning(false);
        },
        complete: () => setRunning(false),
      });
  };

  const cancelRun = () => {
    inFlight.current?.unsubscribe();
    setRunning(false);
    setResult(undefined);
  };

  const meta = result?.frame?.schema?.meta;
  const sent = meta?.custom?.request;
  const received = meta?.custom?.response;
  const fields = result?.frame?.schema?.fields ?? [];
  const cols = result?.frame?.data?.values ?? [];
  const rowCount = cols[0]?.length ?? 0;

  return (
    <Stack direction="column" gap={2}>
      <div className={s.panel}>
        <Stack gap={2} wrap="wrap" alignItems="flex-end">
          <Field label="Connection" htmlFor="test-connection" noMargin>
            <Combobox
              id="test-connection"
              width={32}
              options={connections.map((c) => ({ label: c.name, value: c.uid }))}
              value={uid ?? null}
              onChange={(o) => setUid(o.value)}
            />
          </Field>
          <Field label="Run against" noMargin>
            <RadioButtonGroup
              options={[
                { label: 'Published', value: 'published' },
                {
                  label: 'Saved draft',
                  value: 'draft',
                  description: draftUnavailableReason(canTestDrafts, hasSavedDraft),
                },
              ]}
              value={target}
              disabledOptions={draftRunnable ? [] : ['draft']}
              onChange={(v) => setTarget(v as 'draft' | 'published')}
            />
          </Field>
          <Field label="Query" htmlFor="test-query" noMargin>
            <Combobox
              id="test-query"
              width={32}
              options={(draft?.queries ?? []).map((q) => ({ label: q.label ?? q.id, value: q.id }))}
              value={query?.id ?? null}
              onChange={(o) => {
                setQueryId(o.value);
                setParams(new Map());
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
                value={params.get(p.key) ?? ''}
                onChange={(e) => setParams(new Map(params).set(p.key, e.currentTarget.value))}
              />
            </Field>
          ))}
          <Button icon={running ? 'spinner' : 'play'} disabled={running || !query} onClick={runQuery}>
            Run
          </Button>
          {running && (
            <Button variant="secondary" icon="times" onClick={cancelRun}>
              Cancel
            </Button>
          )}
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

      {result?.error && (
        <Alert title="Query failed" severity="error">
          {result.error}
        </Alert>
      )}
      {sent && result?.error && (
        <div className={s.panel}>
          <RequestDetails request={sent} response={received} totalMs={result.ms} />
        </div>
      )}
      {result && !result.error && (
        <div className={s.panel}>
          {sent ? (
            <RequestDetails request={sent} response={received} totalMs={result.ms} />
          ) : (
            <span className={s.mono}>{meta?.executedQueryString}</span>
          )}
          <div className={s.muted}>
            {rowCount} row{rowCount === 1 ? '' : 's'}
            {!sent && ` · ${result.ms} ms`}
          </div>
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

/** Why the saved draft can't be tested, or undefined when it can. */
function draftUnavailableReason(canTestDrafts: boolean, hasSavedDraft: boolean): string | undefined {
  if (!canTestDrafts) {
    return 'Only users who can edit manifests can test drafts';
  }
  return hasSavedDraft ? undefined : 'Save a draft first';
}
