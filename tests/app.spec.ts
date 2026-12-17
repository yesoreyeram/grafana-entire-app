import { test, expect } from '@grafana/plugin-e2e';

test('manifests page lists the provisioned sample manifests', async ({ page }) => {
  await page.goto('/a/yesoreyeram-entire-app/manifests');
  await expect(page.getByText('httpbin', { exact: true })).toBeVisible();
  await expect(page.getByText('jsonplaceholder', { exact: true })).toBeVisible();
});

test('connections page lists the provisioned connections', async ({ page }) => {
  await page.goto('/a/yesoreyeram-entire-app/connections');
  await expect(page.getByText('httpbin (basic auth)')).toBeVisible();
});
