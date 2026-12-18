import { test, expect } from '@grafana/plugin-e2e';

test('connection settings show the manifest picker and only the fields the manifest needs', async ({
  gotoDataSourceConfigPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml', name: 'httpbin (bearer token)' });
  await gotoDataSourceConfigPage(ds.uid);
  await expect(page.getByText('Follows manifest')).toBeVisible();
  // httpbin uses a static URL, so the connection shows the resolved URL instead of a URL input.
  await expect(page.getByText('https://httpbin.org')).toBeVisible();
  await expect(page.getByText('Auth type')).toBeVisible();
});

test('Save & test succeeds for a reachable API', async ({ gotoDataSourceConfigPage, readProvisionedDataSource }) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml', name: 'JSONPlaceholder' });
  const configPage = await gotoDataSourceConfigPage(ds.uid);
  await expect(configPage.saveAndTest()).toBeOK();
});

test('required connection fields are flagged until they have a value (MAN-FR-03)', async ({
  createDataSourceConfigPage,
  page,
  selectors,
}) => {
  const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
  await page.getByRole('combobox', { name: 'Follows manifest' }).click();
  await configPage.getByGrafanaSelector(selectors.components.Select.option).getByText('grafana-stack').click();

  // grafana-stack builds its URL from the required stack slug.
  await expect(page.getByText('Stack slug is required')).toBeVisible();
  await page.getByRole('textbox', { name: /Stack slug/ }).fill('mystack');
  await expect(page.getByText('Stack slug is required')).toBeHidden();
  await expect(page.getByText('https://mystack.grafana.net')).toBeVisible();
});
