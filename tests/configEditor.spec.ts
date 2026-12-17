import { test, expect } from '@grafana/plugin-e2e';

test('smoke: connection config shows the manifest picker', async ({
  createDataSourceConfigPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await createDataSourceConfigPage({ type: ds.type });
  await expect(page.getByText('1. Manifest')).toBeVisible();
});
