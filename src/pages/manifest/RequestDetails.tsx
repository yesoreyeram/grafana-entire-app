import React, { useState } from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { Badge, Collapse, Stack, useStyles2 } from '@grafana/ui';
import { usePageStyles } from '../../components/shared';

/** The request a query sent, as the backend reports it in `meta.custom.request`: already redacted. */
export interface RequestSummary {
  method: string;
  url: string;
  headers?: Array<{ name: string; value: string }>;
  body?: string;
}

/** The upstream's answer, from `meta.custom.response`. `status` is absent when no response arrived. */
export interface ResponseSummary {
  status?: number;
  durationMs: number;
  bytes: number;
}

interface Props {
  request: RequestSummary;
  response?: ResponseSummary;
  /** Round trip seen by the browser, including Grafana and the plugin. */
  totalMs?: number;
}

const formatMs = (ms: number) => `${ms < 10 ? ms.toFixed(1) : Math.round(ms)} ms`;

const formatBytes = (n: number) =>
  n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MiB` : n >= 1 << 10 ? `${(n / (1 << 10)).toFixed(1)} KiB` : `${n} B`;

function StatusBadge({ status }: { status?: number }) {
  if (!status) {
    return <Badge color="red" icon="exclamation-triangle" text="No response" />;
  }
  const color = status < 300 ? 'green' : status < 400 ? 'blue' : status < 500 ? 'orange' : 'red';
  return <Badge color={color} text={`HTTP ${status}`} />;
}

const getStyles = (theme: GrafanaTheme2) => ({
  // Long URLs and header values wrap instead of scrolling the page sideways (UI-NFR-02).
  wrap: css({ wordBreak: 'break-all' }),
  timing: css({ marginTop: theme.spacing(0.5) }),
  details: css({ marginTop: theme.spacing(1), marginBottom: 0 }),
  body: css({ marginTop: theme.spacing(1), marginBottom: 0, whiteSpace: 'pre-wrap', wordBreak: 'break-all' }),
});

/** The redacted request a Test tab run sent and how long the upstream took (UI-FR-06). */
export function RequestDetails({ request, response, totalMs }: Props) {
  const s = usePageStyles();
  const styles = useStyles2(getStyles);
  const [open, setOpen] = useState(false);
  const headers = request.headers ?? [];
  return (
    <div data-testid="test-request">
      <Stack gap={1} alignItems="center" wrap="wrap">
        {response && <StatusBadge status={response.status} />}
        <span className={`${s.mono} ${styles.wrap}`}>
          {request.method} {request.url}
        </span>
      </Stack>
      <div className={`${s.muted} ${styles.timing}`}>
        {response && `Upstream ${formatMs(response.durationMs)}`}
        {response && response.bytes > 0 && ` · ${formatBytes(response.bytes)}`}
        {totalMs !== undefined && `${response ? ' · ' : ''}Total ${formatMs(totalMs)}`}
      </div>
      <div className={styles.details}>
        <Collapse label="Request details" isOpen={open} onToggle={() => setOpen(!open)}>
          <p className={s.muted}>Credentials and secret connection values are shown as ***.</p>
          {headers.length > 0 && (
            <table className={s.table} aria-label="Request headers">
              <thead>
                <tr>
                  <th>Header</th>
                  <th>Value</th>
                </tr>
              </thead>
              <tbody>
                {headers.map((h) => (
                  <tr key={h.name}>
                    <td className={s.mono}>{h.name}</td>
                    <td className={`${s.mono} ${styles.wrap}`}>{h.value}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {request.body && (
            <pre className={`${s.mono} ${styles.body}`} aria-label="Request body">
              {request.body}
            </pre>
          )}
        </Collapse>
      </div>
    </div>
  );
}
