import { test, expect } from '@grafana/plugin-e2e';

test('smoke: config editor shows the manifest section', async ({
  createDataSourceConfigPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await createDataSourceConfigPage({ type: ds.type });
  await expect(page.getByText('1. Manifest')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Load sample manifest' })).toBeVisible();
});

test('loading the sample renders the connection and auth sections', async ({
  createDataSourceConfigPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await createDataSourceConfigPage({ type: ds.type });
  await page.getByRole('button', { name: 'Load sample with its URL' }).click();
  await expect(page.getByText('2. Connection')).toBeVisible();
  await expect(page.getByText('3. Authentication')).toBeVisible();
  await expect(page.getByText('Page size')).toBeVisible();
});
