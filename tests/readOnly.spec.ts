import { test, expect } from '@grafana/plugin-e2e';
import { expectQueryWithholdsDetails, postInspect } from './inspect';

const APP = '/a/yesoreyeram-entire-app';
const viewer = { user: 'entire-e2e-viewer', password: 'entire-e2e-viewer-pw', role: 'Viewer' as const };

// Every test in this file runs as a Viewer, who has no plugins:write on the app and no
// datasources:create (UI-FR-11). `user` forces its own worker, so it is set for the whole file.
test.use({ user: viewer, storageState: { cookies: [], origins: [] } });

test.describe('Read-only users (UI-FR-11)', () => {
  test.beforeEach(async ({ createUser, page }) => {
    await createUser();
    const res = await page.request.post('/login', { data: viewer });
    expect(res.ok()).toBeTruthy();
  });

  test('manifests page lists manifests without write actions', async ({ page }) => {
    await page.goto(`${APP}/manifests`);
    const main = page.getByRole('main');
    await expect(main.getByRole('heading', { name: 'jsonplaceholder', exact: true })).toBeVisible();
    await expect(main.getByText('Read-only access')).toBeVisible();
    await expect(page.getByRole('link', { name: 'New manifest' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Add samples' })).toHaveCount(0);
  });

  test('manifest editor is read-only', async ({ page }) => {
    await page.goto(`${APP}/manifests/jsonplaceholder`);
    await expect(page.getByText('Read-only access')).toBeVisible();
    await expect(page.getByText('Valid manifest')).toBeVisible();
    for (const name of ['Save draft', 'Publish', 'Discard draft']) {
      await expect(page.getByRole('button', { name })).toHaveCount(0);
    }
    await page.getByRole('tab', { name: /History/ }).click();
    await expect(page.getByRole('cell', { name: /^rev \d+/ }).first()).toBeVisible();
    await expect(page.getByRole('button', { name: /Restore|Load into editor|Delete manifest/ })).toHaveCount(0);
  });

  test('new manifest form is not offered', async ({ page }) => {
    await page.goto(`${APP}/manifests/new`);
    await expect(page.getByText('Read-only access')).toBeVisible();
    await expect(page.getByRole('textbox', { name: /Name/ })).toHaveCount(0);
  });

  test('the registry write API refuses them (REG-NFR-04)', async ({ page }) => {
    const res = await page.request.post(
      '/api/plugins/yesoreyeram-entire-app/resources/manifests/jsonplaceholder/discard-draft',
      {
        data: { etag: '' },
      }
    );
    expect(res.status()).toBe(403);
    expect((await res.json()).code).toBe('forbidden');
  });

  test('connections refuse to run or serve unpublished drafts to them (SEC-FR-09)', async ({ page }) => {
    const query = await page.request.post('/api/ds/query', {
      data: {
        from: 'now-1h',
        to: 'now',
        queries: [{ refId: 'A', datasource: { uid: 'jsonplaceholder' }, queryId: 'users', draft: true }],
      },
    });
    const result = (await query.json()).results.A;
    expect(result.status).toBe(403);
    expect(result.error).toContain('unpublished drafts');

    const resources = '/api/datasources/uid/jsonplaceholder/resources/manifest';
    expect((await page.request.get(`${resources}?draft=true`)).status()).toBe(403);
    expect((await page.request.get(resources)).status()).toBe(200);
  });

  test('queries never show them what the upstream returned (SEC-INSP-01, SEC-INSP-02)', async ({ page }) => {
    await expectQueryWithholdsDetails(page);

    const res = await postInspect(page);
    expect(res.status()).toBe(403);
    expect((await res.json()).code).toBe('inspect_refused');
  });

  test('connections page has no New connection action', async ({ page }) => {
    await page.goto(`${APP}/connections`);
    await expect(page.getByRole('main').getByText('JSONPlaceholder', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'New connection' })).toHaveCount(0);
  });
});
