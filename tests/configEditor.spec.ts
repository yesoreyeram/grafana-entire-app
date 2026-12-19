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

test('timeout and response limit are validated in the editor and by Save & test (HTTP-NFR-01, HTTP-NFR-02)', async ({
  createDataSourceConfigPage,
  page,
  selectors,
}) => {
  const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
  await page.getByRole('combobox', { name: 'Follows manifest' }).click();
  await configPage
    .getByGrafanaSelector(selectors.components.Select.option)
    .getByText('jsonplaceholder', { exact: true })
    .click();

  const timeout = page.getByRole('spinbutton', { name: 'Timeout' });
  await expect(timeout).toHaveAttribute('placeholder', '30');
  await expect(page.getByRole('spinbutton', { name: 'Response size limit' })).toHaveAttribute('placeholder', '20');

  await timeout.fill('500');
  await expect(page.getByText('Enter a whole number of seconds from 1 to 120')).toBeVisible();
  await expect(configPage.saveAndTest()).not.toBeOK();
  await expect(page.getByText(/timeout must be a whole number of seconds from 1 to 120/)).toBeVisible();

  await timeout.fill('60');
  await expect(page.getByText('Enter a whole number of seconds from 1 to 120')).toBeHidden();
});

test('Save & test refuses a loopback URL under the default host policy (SEC-FR-01)', async ({
  createDataSourceConfigPage,
  page,
  selectors,
}) => {
  const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
  await page.getByRole('combobox', { name: 'Follows manifest' }).click();
  await configPage
    .getByGrafanaSelector(selectors.components.Select.option)
    .getByText('jsonplaceholder', { exact: true })
    .click();
  // Grafana's host: loopback is on the built-in deny list. https, so the scheme rule (SEC-FR-02) passes.
  await page.getByRole('textbox', { name: 'URL' }).fill('https://localhost:3000');

  await expect(configPage.saveAndTest()).not.toBeOK();
  await expect(page.getByText(/blocked by the Entire host policy: loopback address/)).toBeVisible();
});

test('Save & test refuses plain http unless the server admin allows it (SEC-FR-02)', async ({
  createDataSourceConfigPage,
  page,
  selectors,
}) => {
  const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
  await page.getByRole('combobox', { name: 'Follows manifest' }).click();
  await configPage
    .getByGrafanaSelector(selectors.components.Select.option)
    .getByText('jsonplaceholder', { exact: true })
    .click();
  // A public host, so only the scheme rule applies; the request is refused before it is sent.
  await page.getByRole('textbox', { name: 'URL' }).fill('http://jsonplaceholder.typicode.com');

  await expect(configPage.saveAndTest()).not.toBeOK();
  await expect(page.getByText(/plain http is not allowed, use https/)).toBeVisible();
});
