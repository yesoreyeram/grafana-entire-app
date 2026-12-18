import { test, expect } from '@grafana/plugin-e2e';

test.setTimeout(60_000);

const isQueryRequest = (r: { url(): string; request(): { method(): string } }) =>
  r.url().includes('/api/ds/query') && r.request().method() === 'POST';

test('query builder is generated from the manifest and returns data', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml', name: 'JSONPlaceholder' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');

  // Choosing a query runs it, so wait for that query request.
  const queryResponse = page.waitForResponse(isQueryRequest);
  await row.getByRole('combobox', { name: 'Query' }).click();
  await page.getByRole('option', { name: 'Users' }).click();

  const response = await queryResponse;
  expect(response.ok()).toBeTruthy();
  const body = await response.json();
  expect(body.results.A.frames[0].data.values.length).toBeGreaterThan(0);
});

test('select params offer only the declared options and send the chosen value', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml', name: 'JSONPlaceholder' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');

  await row.getByRole('combobox', { name: 'Query' }).click();
  await page.getByRole('option', { name: 'Todos' }).click();

  const completed = row.getByRole('combobox', { name: /^Completed/ });
  await completed.click();
  await expect(page.getByRole('option')).toHaveText(['true', 'false']);

  const queryRequest = page.waitForRequest(
    (r) => r.url().includes('/api/ds/query') && r.method() === 'POST' && (r.postData() ?? '').includes('"completed"')
  );
  await page.getByRole('option', { name: 'true' }).click();
  const sent = (await queryRequest).postDataJSON();
  expect(sent.queries[0].params.completed).toBe('true');
});
