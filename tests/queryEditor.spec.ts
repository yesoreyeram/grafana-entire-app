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
  await row.getByRole('combobox', { name: 'Query' }).click();
  await panelEditPage.getByGrafanaSelector(selectors.components.Select.option).getByText('Users').click();
  await panelEditPage.setVisualization('Table');
  await expect(panelEditPage.refreshPanel()).toBeOK();
  await expect(page.getByRole('grid')).toBeVisible();
});
