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

// Values are checked on the server whoever sends the query (MAN-FR-19): an API call can't send a
// select value the manifest doesn't offer, while a value that came from a dashboard variable can.
test('the backend refuses param values that do not fit their type', async ({ page }) => {
  const runTodos = (params: Record<string, string>, extra: Record<string, unknown> = {}) =>
    page.request.post('/api/ds/query', {
      data: {
        from: 'now-1h',
        to: 'now',
        queries: [{ refId: 'A', datasource: { uid: 'jsonplaceholder' }, queryId: 'todos', params, ...extra }],
      },
    });

  const refused = (await (await runTodos({ completed: 'maybe' })).json()).results.A;
  expect(refused.status).toBe(400);
  expect(refused.error).toContain('param "Completed" must be one of the options, not "maybe"');

  const fromVariable = (await (await runTodos({ completed: 'maybe' }, { variableParams: ['completed'] })).json())
    .results.A;
  // The value passes the options check and reaches the API, which answers for itself.
  expect(fromVariable.error).toContain('upstream returned HTTP 400');
  expect(fromVariable.error).not.toContain('must be one of the options');

  const valid = (await (await runTodos({ completed: 'true' })).json()).results.A;
  expect(valid.error).toBeUndefined();
  expect(valid.frames[0].data.values.length).toBeGreaterThan(0);
});
