import { test, expect } from '@grafana/plugin-e2e';

const APP = '/a/yesoreyeram-entire-app';

test.describe('Manifests page', () => {
  test('lists the provisioned sample manifests', async ({ page }) => {
    await page.goto(`${APP}/manifests`);
    const main = page.getByRole('main');
    for (const name of ['httpbin', 'jsonplaceholder', 'grafana-stack']) {
      await expect(main.getByRole('heading', { name, exact: true })).toBeVisible();
    }
  });

  test('filters manifests by search', async ({ page }) => {
    await page.goto(`${APP}/manifests`);
    const main = page.getByRole('main');
    await main.getByPlaceholder(/search/i).fill('json');
    await expect(main.getByRole('heading', { name: 'jsonplaceholder', exact: true })).toBeVisible();
    await expect(main.getByRole('heading', { name: 'httpbin', exact: true })).toHaveCount(0);
  });

  test('opens the manifest editor with all tabs', async ({ page }) => {
    await page.goto(`${APP}/manifests/jsonplaceholder`);
    for (const tab of ['Definition', 'Preview', 'Test', 'Connections', 'History']) {
      await expect(page.getByRole('tab', { name: new RegExp(tab) })).toBeVisible();
    }
    await expect(page.getByText('Valid manifest')).toBeVisible();
  });
});

test.describe('Connections page', () => {
  test('lists the provisioned connections', async ({ page }) => {
    await page.goto(`${APP}/connections`);
    await expect(page.getByRole('main').getByText('JSONPlaceholder', { exact: true })).toBeVisible();
    await expect(page.getByRole('main').getByText('httpbin (basic auth)')).toBeVisible();
  });
});
