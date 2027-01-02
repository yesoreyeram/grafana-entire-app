import React, { useState } from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { Badge, Collapse, Stack, Text, useStyles2 } from '@grafana/ui';
import { usePageStyles } from '../../components/shared';

/** The request a query sent, as the backend reports it in `meta.custom.request`: already redacted. */
export interface RequestSummary {
  method: string;
  url: string;
  headers?: HeaderSummary[];
  body?: string;
}

/** A header as the backend reports it: credentials already shown as `***`. */
export interface HeaderSummary {
  name: string;
  value: string;
  /** Why a response header's value is `***`: it carries credentials, or it is not one the backend shows. */
  hidden?: 'credential' | 'not_allowed';
}

/**
 * The upstream's answer, from `meta.custom.response`. `status` is absent when no response arrived;
 * `headers` and `body` (its start, masked) only come back from the inspect route (OBS-FR-05).
 */
export interface ResponseSummary {
  status?: number;
  durationMs: number;
  bytes: number;
  headers?: HeaderSummary[];
  /** How many more headers there were; the backend doesn't name them (SEC-INSP-04). */
  otherHeaders?: number;
  body?: string;
  /** Why `body` ends early, when that is not its length (SEC-INSP-05). */
  bodyCut?: 'invalid_json' | 'limit';
}

const BODY_CUT_MESSAGES = {
  invalid_json: "The preview stops here because the rest of the body isn't valid JSON.",
  limit: 'The preview stops here because the body is too large to scan.',
};

/** Shown in place of the response details to users who don't get them. */
export const RESPONSE_HIDDEN_MESSAGE =
  'Response headers and body are hidden. Only users who can edit manifests see what the upstream returned.';

interface Props {
  request: RequestSummary;
  response?: ResponseSummary;
  /** The run came back without the upstream's headers and body, so say who can see them (SEC-INSP-07). */
  detailsHidden?: boolean;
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

/** Indents a complete JSON body so nested data is readable; anything else, or a cut body, stays as sent. */
export function formatBody(body: string): string {
  try {
    return JSON.stringify(JSON.parse(body), null, 2);
  } catch {
    return body;
  }
}

function HeadersTable({ label, headers }: { label: string; headers: HeaderSummary[] }) {
  const s = usePageStyles();
  const styles = useStyles2(getStyles);
  return (
    <table className={s.table} aria-label={label}>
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
  );
}

function Body({ label, text }: { label: string; text: string }) {
  const s = usePageStyles();
  const styles = useStyles2(getStyles);
  return (
    <pre className={`${s.mono} ${styles.body}`} aria-label={label}>
      {text}
    </pre>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  // Long URLs and header values wrap instead of scrolling the page sideways (UI-NFR-02).
  wrap: css({ wordBreak: 'break-all' }),
  timing: css({ marginTop: theme.spacing(0.5) }),
  details: css({ marginTop: theme.spacing(1), marginBottom: 0 }),
  body: css({
    marginTop: theme.spacing(1),
    marginBottom: 0,
    maxHeight: 400,
    overflowY: 'auto',
    whiteSpace: 'pre-wrap',
    wordBreak: 'break-all',
  }),
});

/**
 * The redacted request a Test tab run sent, how long the upstream took (UI-FR-06) and, when the backend
 * returned them, the response headers and the start of the body (OBS-FR-05, UI-FR-13).
 */
export function RequestDetails({ request, response, detailsHidden, totalMs }: Props) {
  const s = usePageStyles();
  const styles = useStyles2(getStyles);
  const [requestOpen, setRequestOpen] = useState(false);
  const [responseOpen, setResponseOpen] = useState(false);
  const headers = request.headers ?? [];
  const responseHeaders = response?.headers ?? [];
  const otherHeaders = response?.otherHeaders ?? 0;
  const hasResponseDetails = responseHeaders.length > 0 || otherHeaders > 0 || Boolean(response?.body);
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
        <Collapse label="Request details" isOpen={requestOpen} onToggle={() => setRequestOpen(!requestOpen)}>
          <p className={s.muted}>Credentials and secret connection values are shown as ***.</p>
          {headers.length > 0 && <HeadersTable label="Request headers" headers={headers} />}
          {request.body && <Body label="Request body" text={request.body} />}
        </Collapse>
        {hasResponseDetails && (
          <Collapse label="Response details" isOpen={responseOpen} onToggle={() => setResponseOpen(!responseOpen)}>
            <p className={s.muted}>
              What the upstream returned, before the frame mapping. Only the content type, encoding and caching headers
              show values; cookies and credential headers are shown as ***, and other headers are only counted. Values
              under keys like token or password are shown as ***. Long bodies are cut.
            </p>
            {responseHeaders.length > 0 && <HeadersTable label="Response headers" headers={responseHeaders} />}
            {otherHeaders > 0 && (
              <Text element="p" variant="bodySmall" color="secondary">
                {otherHeaders === 1 ? '1 other header hidden' : `${otherHeaders} other headers hidden`}
              </Text>
            )}
            {response?.body && <Body label="Response body" text={formatBody(response.body)} />}
            {response?.bodyCut && (
              <Text element="p" variant="bodySmall" color="secondary">
                {BODY_CUT_MESSAGES[response.bodyCut]}
              </Text>
            )}
          </Collapse>
        )}
        {detailsHidden && Boolean(response?.status) && (
          <Text element="p" variant="bodySmall" color="secondary">
            {RESPONSE_HIDDEN_MESSAGE}
          </Text>
        )}
      </div>
    </div>
  );
}
