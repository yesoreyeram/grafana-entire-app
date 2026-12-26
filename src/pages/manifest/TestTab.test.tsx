import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { Observable, of, throwError } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { Manifest } from '../../shared/manifest';
import { Connection } from '../../shared/registry';
import { TestTab } from './TestTab';
import { formatBody, RequestDetails, RequestSummary, RESPONSE_HIDDEN_MESSAGE } from './RequestDetails';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const manifest: Manifest = { name: 'demo', queries: [{ id: 'items', request: { path: '/items' } }] };
const connection: Connection = { uid: 'c1', name: 'Demo prod', manifest: 'demo' };

const request: RequestSummary = {
  method: 'POST',
  url: 'https://api.example.com/items?key=***',
  headers: [
    { name: 'Accept', value: 'application/json' },
    { name: 'Authorization', value: '***' },
  ],
  body: '{"tenant":"***"}',
};

const frame = (status?: number, values: unknown[][] = []) => ({
  schema: {
    fields: values.length ? [{ name: 'id' }] : [],
    meta: {
      executedQueryString: `${request.method} ${request.url}`,
      custom: { request, response: { status, durationMs: 42.4, bytes: 2048 } },
    },
  },
  data: { values },
});

const mockFetch = (result: Observable<unknown>) =>
  (getBackendSrv as jest.Mock).mockReturnValue({ fetch: jest.fn(() => result) });

const runTest = async () => {
  render(
    <TestTab
      name="demo"
      connections={[connection]}
      draft={manifest}
      hasSavedDraft={false}
      canTestDrafts
      canInspect={false}
      dirty={false}
    />
  );
  fireEvent.click(screen.getByRole('button', { name: /run/i }));
  return screen.findByTestId('test-request');
};

describe('TestTab request view (UI-FR-06)', () => {
  it('shows the redacted request, status and timing of a successful run', async () => {
    mockFetch(of({ data: { results: { A: { frames: [frame(200, [[1, 2]])] } } } }));

    const details = await runTest();

    expect(within(details).getByText('HTTP 200')).toBeInTheDocument();
    expect(within(details).getByText(`POST ${request.url}`)).toBeInTheDocument();
    expect(within(details).getByText(/Upstream 42 ms · 2.0 KiB · Total/)).toBeInTheDocument();
    expect(screen.getByText('2 rows')).toBeInTheDocument();
  });

  it('shows the request that failed next to the error', async () => {
    mockFetch(
      throwError(() => ({
        data: {
          results: {
            A: { error: 'upstream returned HTTP 401 (text/plain, 7 bytes, details hidden)', frames: [frame(401)] },
          },
        },
      }))
    );

    const details = await runTest();

    expect(screen.getByText('upstream returned HTTP 401 (text/plain, 7 bytes, details hidden)')).toBeInTheDocument();
    expect(within(details).getByText('HTTP 401')).toBeInTheDocument();
  });

  it('falls back to the error alone when the backend sent no request summary', async () => {
    mockFetch(throwError(() => ({ data: { message: 'datasource not found' } })));

    render(
      <TestTab
        name="demo"
        connections={[connection]}
        draft={manifest}
        hasSavedDraft={false}
        canTestDrafts
        canInspect={false}
        dirty={false}
      />
    );
    fireEvent.click(screen.getByRole('button', { name: /run/i }));

    expect(await screen.findByText('datasource not found')).toBeInTheDocument();
    expect(screen.queryByTestId('test-request')).not.toBeInTheDocument();
  });
});

describe('TestTab cancellation (REL-FR-05)', () => {
  // A run that never answers; aborted() tells whether its request was cancelled.
  const pendingRun = () => {
    let aborted = false;
    mockFetch(new Observable(() => () => (aborted = true)));
    return () => aborted;
  };

  it('cancels the run in flight from the Cancel button', async () => {
    const aborted = pendingRun();
    render(
      <TestTab
        name="demo"
        connections={[connection]}
        draft={manifest}
        hasSavedDraft={false}
        canTestDrafts
        canInspect={false}
        dirty={false}
      />
    );
    fireEvent.click(screen.getByRole('button', { name: /run/i }));

    fireEvent.click(await screen.findByRole('button', { name: /cancel/i }));

    expect(aborted()).toBe(true);
    expect(screen.queryByRole('button', { name: /cancel/i })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /run/i })).toBeEnabled();
  });

  it('cancels the run in flight when the tab closes', () => {
    const aborted = pendingRun();
    const { unmount } = render(
      <TestTab
        name="demo"
        connections={[connection]}
        draft={manifest}
        hasSavedDraft={false}
        canTestDrafts
        canInspect={false}
        dirty={false}
      />
    );
    fireEvent.click(screen.getByRole('button', { name: /run/i }));

    unmount();

    expect(aborted()).toBe(true);
  });

  it('has no Cancel button when nothing runs', () => {
    render(
      <TestTab
        name="demo"
        connections={[connection]}
        draft={manifest}
        hasSavedDraft={false}
        canTestDrafts
        canInspect={false}
        dirty={false}
      />
    );
    expect(screen.queryByRole('button', { name: /cancel/i })).not.toBeInTheDocument();
  });
});

describe('RequestDetails (UI-FR-06)', () => {
  it('lists headers and body when expanded', () => {
    render(<RequestDetails request={request} response={{ status: 200, durationMs: 3.4, bytes: 10 }} totalMs={9} />);
    expect(screen.queryByRole('table', { name: /request headers/i })).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('Request details'));

    const headers = screen.getByRole('table', { name: /request headers/i });
    expect(within(headers).getByText('Authorization')).toBeInTheDocument();
    expect(within(headers).getByText('***')).toBeInTheDocument();
    expect(screen.getByLabelText(/request body/i)).toHaveTextContent('{"tenant":"***"}');
    expect(screen.getByText('Upstream 3.4 ms · 10 B · Total 9.0 ms')).toBeInTheDocument();
  });

  it('shows the redacted response headers and the body, indented when it is JSON (OBS-FR-05)', () => {
    const response = {
      status: 200,
      durationMs: 3,
      bytes: 20,
      headers: [
        { name: 'Content-Type', value: 'application/json' },
        { name: 'Set-Cookie', value: '***' },
      ],
      body: '{"items":[1],"token":"***"}',
    };
    render(<RequestDetails request={request} response={response} />);
    expect(screen.queryByRole('table', { name: /response headers/i })).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('Response details'));

    const headers = screen.getByRole('table', { name: /response headers/i });
    expect(within(headers).getByRole('row', { name: /Set-Cookie/ })).toHaveTextContent('***');
    const body = screen.getByLabelText(/response body/i);
    expect(body.textContent).toBe(formatBody(response.body));
    expect(body.textContent).toContain('\n  "items"');
  });

  it.each([
    [1, '1 other header hidden'],
    [3, '3 other headers hidden'],
  ])('counts %d response header(s) it does not name (SEC-INSP-04)', (otherHeaders, text) => {
    render(<RequestDetails request={request} response={{ status: 204, durationMs: 1, bytes: 0, otherHeaders }} />);
    fireEvent.click(screen.getByText('Response details'));
    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.getByText(/other headers are only counted/)).toBeInTheDocument();
  });

  it.each([
    ['invalid_json' as const, /rest of the body isn't valid JSON/],
    ['limit' as const, /too large to scan/],
    [undefined, undefined],
  ])('says why the body preview stops: %s (SEC-INSP-07)', (bodyCut, text) => {
    render(
      <RequestDetails request={request} response={{ status: 200, durationMs: 1, bytes: 9, body: '{"a":1…', bodyCut }} />
    );
    fireEvent.click(screen.getByText('Response details'));
    if (text) {
      expect(screen.getByText(text)).toBeInTheDocument();
    } else {
      expect(screen.queryByText(/The preview stops here/)).not.toBeInTheDocument();
    }
  });

  it('has no response details when the backend sent none', () => {
    render(<RequestDetails request={request} response={{ status: 200, durationMs: 1, bytes: 0 }} />);
    expect(screen.queryByText('Response details')).not.toBeInTheDocument();
  });

  it.each([
    ['{"a":1}', '{\n  "a": 1\n}'],
    ['{"a":1…', '{"a":1…'],
    ['<html>', '<html>'],
  ])('formats body %s', (body, want) => {
    expect(formatBody(body)).toBe(want);
  });

  it.each([
    [undefined, 'No response'],
    [302, 'HTTP 302'],
    [503, 'HTTP 503'],
  ])('labels status %s as %s', (status, label) => {
    render(<RequestDetails request={request} response={{ status, durationMs: 1, bytes: 0 }} />);
    expect(screen.getByText(label)).toBeInTheDocument();
  });
});

describe('TestTab draft runs (SEC-FR-09)', () => {
  const renderTab = (canTestDrafts: boolean) =>
    render(
      <TestTab
        name="demo"
        connections={[connection]}
        draft={manifest}
        hasSavedDraft
        canTestDrafts={canTestDrafts}
        canInspect={false}
        dirty={false}
      />
    );
  const sentDraftFlag = (fetch: jest.Mock) =>
    (fetch.mock.calls[0] as unknown as [{ data: { queries: Array<{ draft: boolean }> } }])[0].data.queries[0].draft;

  it('runs the saved draft by default for users who can edit manifests', () => {
    const fetch = jest.fn(() => of({ data: { results: { A: { frames: [frame(200)] } } } }));
    (getBackendSrv as jest.Mock).mockReturnValue({ fetch });

    renderTab(true);
    fireEvent.click(screen.getByRole('button', { name: /run/i }));

    expect(screen.getByRole('radio', { name: 'Saved draft' })).toBeChecked();
    expect(sentDraftFlag(fetch)).toBe(true);
  });

  it('only offers the published manifest to other users, and says why', async () => {
    const fetch = jest.fn(() => of({ data: { results: { A: { frames: [frame(200)] } } } }));
    (getBackendSrv as jest.Mock).mockReturnValue({ fetch });

    renderTab(false);
    fireEvent.click(screen.getByRole('button', { name: /run/i }));

    expect(screen.getByRole('radio', { name: 'Published' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'Saved draft' })).toBeDisabled();
    expect(sentDraftFlag(fetch)).toBe(false);

    fireEvent.mouseEnter(screen.getByRole('radio', { name: 'Saved draft' }));
    expect(await screen.findByText(/only users who can edit manifests can test drafts/i)).toBeInTheDocument();
  });
});

describe('TestTab response details (SEC-INSP-07)', () => {
  const INSPECT_URL = '/api/datasources/uid/c1/resources/inspect';
  const QUERY_URL = '/api/ds/query';
  const response = { status: 200, durationMs: 42.4, bytes: 2048 };
  const details = { headers: [{ name: 'Content-Type', value: 'application/json' }], body: '{"unmapped":"x"}' };
  const queryAnswer = of({ data: { results: { A: { frames: [frame(200, [[1, 2]])] } } } });
  const inspectAnswer = (extra: object) =>
    of({
      data: { frame: frame(200, [[1, 2]]), status: 200, request, response: { ...response, ...details }, ...extra },
    });

  /** Answers each URL with its own result and returns the calls, in order. */
  const mockRoutes = (answers: Record<string, Observable<unknown>>) => {
    const fetch = jest.fn((options: { url: string; data: unknown }) => answers[options.url]);
    (getBackendSrv as jest.Mock).mockReturnValue({ fetch });
    return fetch;
  };
  const urls = (fetch: jest.Mock) => fetch.mock.calls.map(([options]) => options.url);

  const runAs = async (canInspect: boolean, tested: Manifest = manifest) => {
    render(
      <TestTab
        name="demo"
        connections={[connection]}
        draft={tested}
        hasSavedDraft={false}
        canTestDrafts={canInspect}
        canInspect={canInspect}
        dirty={false}
      />
    );
    fireEvent.click(screen.getByRole('button', { name: /run/i }));
    return screen.findByTestId('test-request');
  };

  it('runs inspectors through the inspect route and shows what the upstream returned', async () => {
    const fetch = mockRoutes({ [INSPECT_URL]: inspectAnswer({}) });

    await runAs(true);

    expect(urls(fetch)).toEqual([INSPECT_URL]);
    expect(fetch.mock.calls[0][0].data).toEqual({
      query: {
        refId: 'A',
        datasource: { uid: 'c1', type: 'yesoreyeram-entire-datasource' },
        queryId: 'items',
        params: {},
        draft: false,
      },
      from: 'now-6h',
      to: 'now',
    });
    expect(screen.getByText('2 rows')).toBeInTheDocument();
    expect(screen.queryByText(RESPONSE_HIDDEN_MESSAGE)).not.toBeInTheDocument();
    fireEvent.click(screen.getByText('Response details'));
    expect(screen.getByLabelText(/response body/i)).toHaveTextContent('unmapped');
  });

  it('shows a failed query of the route next to its details', async () => {
    mockRoutes({ [INSPECT_URL]: inspectAnswer({ error: 'upstream returned HTTP 502 (empty body)', status: 502 }) });

    await runAs(true);

    expect(screen.getByText('upstream returned HTTP 502 (empty body)')).toBeInTheDocument();
    expect(screen.getByText('Response details')).toBeInTheDocument();
  });

  it.each([403, 503])('runs the query without details when the route answers %d', async (status) => {
    const refusal = throwError(() => ({ status, data: { message: 'no details' } }));
    const fetch = mockRoutes({ [INSPECT_URL]: refusal, [QUERY_URL]: queryAnswer });

    await runAs(true);

    expect(urls(fetch)).toEqual([INSPECT_URL, QUERY_URL]);
    expect(screen.getByText('2 rows')).toBeInTheDocument();
    expect(screen.getByText(RESPONSE_HIDDEN_MESSAGE)).toBeInTheDocument();
    expect(screen.queryByText('no details')).not.toBeInTheDocument();
  });

  it('reports any other failure of the route instead of running the query again', async () => {
    const fetch = mockRoutes({
      [INSPECT_URL]: throwError(() => ({ status: 500, data: { message: 'plugin unavailable' } })),
    });
    render(
      <TestTab
        name="demo"
        connections={[connection]}
        draft={manifest}
        hasSavedDraft={false}
        canTestDrafts
        canInspect
        dirty={false}
      />
    );
    fireEvent.click(screen.getByRole('button', { name: /run/i }));

    expect(await screen.findByText('plugin unavailable')).toBeInTheDocument();
    expect(urls(fetch)).toEqual([INSPECT_URL]);
    expect(screen.getByRole('button', { name: /run/i })).toBeEnabled();
  });

  it('runs other users through the query API without asking to inspect, and says who sees the details', async () => {
    const fetch = mockRoutes({ [QUERY_URL]: queryAnswer });

    await runAs(false);

    expect(urls(fetch)).toEqual([QUERY_URL]);
    expect(JSON.stringify(fetch.mock.calls[0][0].data)).not.toContain('inspect');
    expect(screen.getByText('HTTP 200')).toBeInTheDocument();
    expect(screen.getByText(RESPONSE_HIDDEN_MESSAGE)).toBeInTheDocument();
    expect(screen.queryByText('Response details')).not.toBeInTheDocument();
  });

  it('runs sql queries through the query API: they have nothing to inspect', async () => {
    const sqlFrame = { schema: { fields: [], meta: { executedQueryString: 'SELECT 1' } }, data: { values: [] } };
    const fetch = mockRoutes({ [QUERY_URL]: of({ data: { results: { A: { frames: [sqlFrame] } } } }) });
    render(
      <TestTab
        name="demo"
        connections={[connection]}
        draft={{ name: 'demo', kind: 'sql', driver: 'postgres', queries: [{ id: 'one', sql: 'SELECT 1' }] }}
        hasSavedDraft={false}
        canTestDrafts
        canInspect
        dirty={false}
      />
    );
    fireEvent.click(screen.getByRole('button', { name: /run/i }));

    expect(await screen.findByText('SELECT 1')).toBeInTheDocument();
    expect(urls(fetch)).toEqual([QUERY_URL]);
    expect(screen.queryByText(RESPONSE_HIDDEN_MESSAGE)).not.toBeInTheDocument();
  });

  it('has nothing to hide when no response arrived', () => {
    render(<RequestDetails request={request} response={{ durationMs: 1, bytes: 0 }} detailsHidden />);
    expect(screen.queryByText(RESPONSE_HIDDEN_MESSAGE)).not.toBeInTheDocument();
  });
});
