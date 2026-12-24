import { catchError, map, Observable, of, throwError } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { DATASOURCE_TYPE } from '../../shared/registry';
import { RequestSummary, ResponseSummary } from './RequestDetails';

export interface FrameJSON {
  schema?: {
    fields: Array<{ name: string }>;
    meta?: { executedQueryString?: string; custom?: { request?: RequestSummary; response?: ResponseSummary } };
  };
  data?: { values: unknown[][] };
}

/** What one test run came back with; a failed query is a result too, with `error` set. */
export interface TestResult {
  frame?: FrameJSON;
  error?: string;
  request?: RequestSummary;
  response?: ResponseSummary;
  /** The upstream's headers and body were not asked for, or the backend refused them (SEC-INSP-07). */
  detailsHidden: boolean;
}

export interface TestRun {
  /** The connection the query runs through. */
  uid: string;
  queryId: string;
  params: Record<string, string | string[]>;
  draft: boolean;
}

/** One result of `/api/ds/query`. */
interface QueryResult {
  frames?: FrameJSON[];
  error?: string;
}

/** The answer of the datasource's `POST inspect` route, whatever became of the query. */
interface InspectAnswer {
  frame?: FrameJSON;
  error?: string;
  request?: RequestSummary;
  response?: ResponseSummary;
}

/** How Grafana's backend service reports a failed request. */
interface FetchError {
  status?: number;
  data?: { results?: Record<string, QueryResult>; message?: string };
}

const TIME_RANGE = { from: 'now-6h', to: 'now' };

const queryOf = ({ uid, ...query }: TestRun) => ({
  refId: 'A',
  datasource: { uid, type: DATASOURCE_TYPE },
  ...query,
});

const errorText = (err: FetchError) => err.data?.message ?? String(err);

/**
 * Runs a query through the connection's `POST inspect` route, which also returns what the upstream sent
 * (OBS-FR-05). When the route refuses (403) or can't show details (503), the query runs without them.
 */
export function runInspected(run: TestRun): Observable<TestResult> {
  return getBackendSrv()
    .fetch<InspectAnswer>({
      url: `/api/datasources/uid/${encodeURIComponent(run.uid)}/resources/inspect`,
      method: 'POST',
      showErrorAlert: false,
      data: { query: queryOf(run), ...TIME_RANGE },
    })
    .pipe(
      map(({ data }) => {
        const summary = data.frame?.schema?.meta?.custom;
        return {
          frame: data.frame,
          error: data.error,
          request: data.request ?? summary?.request,
          response: data.response ?? summary?.response,
          detailsHidden: false,
        };
      }),
      catchError((err: FetchError) =>
        err.status === 403 || err.status === 503 ? runQuery(run) : throwError(() => new Error(errorText(err)))
      )
    );
}

/** Runs a query as a panel would; the result never has the upstream's headers or body (SEC-INSP-02). */
export function runQuery(run: TestRun): Observable<TestResult> {
  return getBackendSrv()
    .fetch<{ results: Record<string, QueryResult> }>({
      url: '/api/ds/query',
      method: 'POST',
      showErrorAlert: false,
      data: { ...TIME_RANGE, queries: [queryOf(run)] },
    })
    .pipe(
      map((res) => toResult(res.data.results.A)),
      // Grafana answers a failed query with an HTTP error whose body still holds the
      // result, including the frame that describes the request that was sent.
      catchError((err: FetchError) => {
        const result = err.data?.results?.A;
        return result
          ? of({ ...toResult(result), error: result.error ?? errorText(err) })
          : throwError(() => new Error(errorText(err)));
      })
    );
}

const toResult = ({ frames, error }: QueryResult): TestResult => {
  const custom = frames?.[0]?.schema?.meta?.custom;
  return { frame: frames?.[0], error, request: custom?.request, response: custom?.response, detailsHidden: true };
};
