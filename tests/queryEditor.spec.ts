import { test, expect } from '@grafana/plugin-e2e';

test('smoke: query builder is generated from the provisioned manifest', async ({
  panelEditPage,
  readProvisionedDataSource,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  await expect(panelEditPage.getQueryEditorRow('A').getByText('Query')).toBeVisible();
});
