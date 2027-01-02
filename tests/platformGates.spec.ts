import { createHash } from 'node:crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect } from '@grafana/plugin-e2e';
import { removeIfLeft, writesFor } from './registry';

// What RFC 0008 and RFC 0009 assume about Grafana (their phase 0 gates, TST-FR-07), checked on every
// Grafana version CI runs. A failure means the designs no longer hold: revise the RFCs, not this file.
// The gates about Go and the plugin SDK are in pkg/plugin/platformgates_test.go.

const suffix = `${Date.now()}-${process.pid}`;
const name = `e2e-gates-${suffix}`;
const connection = `/api/datasources/uid/${name}`;
const digest = (secret: string) => createHash('sha256').update(secret).digest('hex');

/** The mock API answers /credential with the digest of the token it received, never the token. */
const manifest = {
  schemaVersion: 1,
  kind: 'http',
  auth: { types: ['bearer'] },
  queries: [{ id: 'credential', request: { path: '/credential' } }],
};

const query = {
  from: 'now-1h',
  to: 'now',
  queries: [{ refId: 'A', datasource: { uid: name }, queryId: 'credential' }],
};

async function mockUrl(page: Page): Promise<string> {
  const provisioned = await page.request.get('/api/datasources/uid/jsonplaceholder');
  return (await provisioned.json()).url;
}

const settings = (url: string, secureJsonData?: Record<string, string>) => ({
  name,
  uid: name,
  type: 'yesoreyeram-entire-datasource',
  access: 'proxy',
  url,
  jsonData: { manifest: name, authType: 'bearer', tlsSkipVerify: true },
  ...(secureJsonData ? { secureJsonData } : {}),
});

/** Saves the connection and returns Grafana's whole answer as text. */
async function save(page: Page, data: ReturnType<typeof settings>): Promise<string> {
  const saved = await page.request.put(connection, { data });
  expect(saved.status()).toBe(200);
  return saved.text();
}

/** The digest of the token the connection sends now. */
async function sentDigest(request: APIRequestContext): Promise<string> {
  const res = await request.post('/api/ds/query', { data: query });
  const { A } = (await res.json()).results;
  expect(A.error).toBeUndefined();
  return A.frames[0].data.values[0][0];
}

test.describe('Platform gates of RFC 0008 and RFC 0009 (TST-FR-07)', () => {
  // The tests share one connection.
  test.describe.configure({ mode: 'serial' });

  test.beforeEach(async ({ page }) => {
    const published = await page.request.post(`${writesFor(name)}/publish`, { data: { etag: null, manifest } });
    expect(published.status()).toBe(200);
    const created = await page.request.post('/api/datasources', {
      data: settings(await mockUrl(page), { token: 'first-token', 'bound.probe': 'first-envelope' }),
    });
    expect(created.status()).toBe(200);
  });

  test.afterEach(async ({ page }) => {
    await page.request.delete(connection);
    await removeIfLeft(page, name);
  });

  test('a secret is replaced whole, never returned, and used at once (gates a and b, AUTH-NFR-10)', async ({
    page,
  }) => {
    const url = await mockUrl(page);
    expect(await sentDigest(page.request)).toBe(digest('first-token'));

    // Only secureJsonData changes. Several saves in a row fall into the same second, the precision
    // Grafana stores the time of change with.
    for (const token of ['second-token', 'third', 'fourth-token']) {
      const answer = await save(page, settings(url, { token, 'bound.probe': `envelope-${token}` }));
      expect(answer).not.toContain(token);
      expect(await sentDigest(page.request)).toBe(digest(token));
    }

    const stored = await page.request.get(connection);
    const text = await stored.text();
    expect(text).not.toMatch(/first-|second-|third|fourth-|envelope/);
    expect(JSON.parse(text).secureJsonFields).toEqual({ token: true, 'bound.probe': true });
  });

  test('the settings page replaces a secret whole and never shows it (gate a)', async ({
    page,
    gotoDataSourceConfigPage,
  }) => {
    const configPage = await gotoDataSourceConfigPage(name);
    await expect(page.getByText('Auth type')).toBeVisible();
    expect(await page.content()).not.toContain('first-token');
    await page.getByRole('button', { name: 'Reset' }).click();
    const token = page.getByRole('textbox', { name: /^Token/ });
    await expect(token).toHaveValue('');
    await token.fill('typed-token');

    const saved = page.waitForResponse((r) => r.url().endsWith(connection) && r.request().method() === 'PUT');
    await configPage.saveAndTest();
    expect(await (await saved).text()).not.toContain('typed-token');
    expect(await sentDigest(page.request)).toBe(digest('typed-token'));
  });

  test('saving without secureJsonData keeps the stored secrets (RFC 0009 gate c)', async ({ page }) => {
    const url = await mockUrl(page);
    const moved = JSON.parse(await save(page, settings(`${url}/moved`))).datasource;
    expect(moved.url).toBe(`${url}/moved`);
    expect(moved.secureJsonFields).toEqual({ token: true, 'bound.probe': true });

    await save(page, settings(url));
    expect(await sentDigest(page.request)).toBe(digest('first-token'));
  });

  test('a health check needs the permission to query (RFC 0008 gate d)', async ({ page, playwright, baseURL }) => {
    const login = `e2e-no-role-${suffix}`;
    const password = `pw-${suffix}`;
    const created = await page.request.post('/api/admin/users', { data: { name: login, login, password, OrgId: 1 } });
    expect(created.status()).toBe(200);
    const { id } = await created.json();
    const as = await playwright.request.newContext({ baseURL, storageState: { cookies: [], origins: [] } });
    try {
      // A session, because the development image of Grafana has basic auth switched off.
      expect((await as.post('/login', { data: { user: login, password } })).status()).toBe(200);
      expect((await page.request.patch(`/api/org/users/${id}`, { data: { role: 'None' } })).status()).toBe(200);
      for (const refused of [
        await as.get(`${connection}/health`),
        await as.get(`${connection}/resources/manifest`),
        await as.post('/api/ds/query', { data: query }),
      ]) {
        expect(refused.status()).toBe(403);
        expect((await refused.json()).message).toContain('datasources:query');
      }

      expect((await page.request.patch(`/api/org/users/${id}`, { data: { role: 'Viewer' } })).status()).toBe(200);
      expect((await as.get(`${connection}/health`)).status()).toBe(200);
      expect(await sentDigest(as)).toBe(digest('first-token'));
    } finally {
      await as.dispose();
      await page.request.delete(`/api/admin/users/${id}`);
    }
  });
});
