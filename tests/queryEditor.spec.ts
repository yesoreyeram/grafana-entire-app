import { test, expect } from '@grafana/plugin-e2e';

test.setTimeout(60_000);

test('query builder is generated from the manifest and returns data', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
  selectors,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml', name: 'JSONPlaceholder' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');

  // Choosing a query runs it, so wait for that query request.
  const queryResponse = page.waitForResponse(
    (r) => r.url().includes('/api/ds/query') && r.request().method() === 'POST'
  );
  await row.getByRole('combobox', { name: 'Query' }).click();
  await panelEditPage.getByGrafanaSelector(selectors.components.Select.option).getByText('Users').click();

  const response = await queryResponse;
  expect(response.ok()).toBeTruthy();
  const body = await response.json();
  expect(body.results.A.frames[0].data.values.length).toBeGreaterThan(0);
});
