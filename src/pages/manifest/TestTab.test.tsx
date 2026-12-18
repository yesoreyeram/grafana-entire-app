import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { Observable, of, throwError } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { Manifest } from '../../shared/manifest';
import { Connection } from '../../shared/registry';
import { TestTab } from './TestTab';
import { RequestDetails, RequestSummary } from './RequestDetails';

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
  render(<TestTab name="demo" connections={[connection]} draft={manifest} hasSavedDraft={false} dirty={false} />);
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
        data: { results: { A: { error: 'api.example.com returned 401: bad key', frames: [frame(401)] } } },
      }))
    );

    const details = await runTest();

    expect(screen.getByText('api.example.com returned 401: bad key')).toBeInTheDocument();
    expect(within(details).getByText('HTTP 401')).toBeInTheDocument();
  });

  it('falls back to the error alone when the backend sent no request summary', async () => {
    mockFetch(throwError(() => ({ data: { message: 'datasource not found' } })));

    render(<TestTab name="demo" connections={[connection]} draft={manifest} hasSavedDraft={false} dirty={false} />);
    fireEvent.click(screen.getByRole('button', { name: /run/i }));

    expect(await screen.findByText('datasource not found')).toBeInTheDocument();
    expect(screen.queryByTestId('test-request')).not.toBeInTheDocument();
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

  it.each([
    [undefined, 'No response'],
    [302, 'HTTP 302'],
    [503, 'HTTP 503'],
  ])('labels status %s as %s', (status, label) => {
    render(<RequestDetails request={request} response={{ status, durationMs: 1, bytes: 0 }} />);
    expect(screen.getByText(label)).toBeInTheDocument();
  });
});
