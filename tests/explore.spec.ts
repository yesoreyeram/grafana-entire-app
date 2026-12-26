import { test, expect } from '@grafana/plugin-e2e';

test.setTimeout(60_000);

// A connection works in Explore like any built-in datasource (TST-FR-04). The JSONPlaceholder
// connection calls the local mock API (TST-FR-05), so the data is known.
test('Explore runs a manifest query and shows its rows', async ({ explorePage, readProvisionedDataSource, page }) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml', name: 'JSONPlaceholder' });
  await explorePage.datasource.set(ds.name);

  const queried = page.waitForResponse((r) => r.url().includes('/api/ds/query') && r.request().method() === 'POST');
  await explorePage.getQueryEditorRow('A').getByRole('combobox', { name: 'Query' }).click();
  await page.getByRole('option', { name: 'Users' }).click();
  const response = await queried;
  expect(response.ok()).toBeTruthy();
  const body = await response.json();
  expect(body.results.A.error).toBeUndefined();
  expect(body.results.A.frames[0].data.values[0].length).toBeGreaterThan(0);

  await expect(explorePage.tablePanel.locator).toContainText('@example.com');
});
