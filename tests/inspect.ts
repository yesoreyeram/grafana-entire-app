import type { Page } from '@playwright/test';
import { expect } from '@grafana/plugin-e2e';

const query = { refId: 'A', datasource: { uid: 'jsonplaceholder' }, queryId: 'users' };
const range = { from: 'now-1h', to: 'now' };

/** Runs a query that asks for response details and checks it succeeds without them (SEC-INSP-02, SEC-INSP-03). */
export async function expectQueryWithholdsDetails(page: Page) {
  const res = await page.request.post('/api/ds/query', {
    data: { ...range, queries: [{ ...query, inspect: true }] },
  });
  expect(res.ok()).toBeTruthy();
  const { meta } = (await res.json()).results.A.frames[0].schema;
  expect(meta.custom.response.status).toBe(200);
  expect(meta.custom.response).not.toHaveProperty('headers');
  expect(meta.custom.response).not.toHaveProperty('body');
  expect(meta.custom.inspect).toBe('withheld');
  expect(meta.notices.map((n: { text: string }) => n.text).join()).toContain('only shown in the manifest Test tab');
}

/** Posts the same query to the connection's inspect route. */
export const postInspect = (page: Page) =>
  page.request.post('/api/datasources/uid/jsonplaceholder/resources/inspect', { data: { query, ...range } });
