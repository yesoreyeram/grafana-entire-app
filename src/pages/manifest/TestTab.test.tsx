import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { Observable, of, throwError } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { Manifest } from '../../shared/manifest';
import { Connection } from '../../shared/registry';
import { TestTab } from './TestTab';
import { formatBody, RequestDetails, RequestSummary } from './RequestDetails';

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

  it('asks the backend for the response details (OBS-FR-05)', async () => {
    const fetch = jest.fn(() => of({ data: { results: { A: { frames: [frame(200)] } } } }));
    (getBackendSrv as jest.Mock).mockReturnValue({ fetch });

    await runTest();

    expect(fetch).toHaveBeenCalledWith(
      expect.objectContaining({
        data: expect.objectContaining({ queries: [expect.objectContaining({ inspect: true })] }),
      })
    );
  });

  it('shows the request that failed next to the error', async () => {
    mockFetch(
      throwError(() => ({
        data: { results: { A: { error: 'api.example.com returned 401: bad key', frames: [frame(401)] } } },
      }))
    );

    const details = await runTest();

    expect(screen.getByText('api.example.com returned 401: bad key')).toBeInTheDocument();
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
