import { test, expect } from '@grafana/plugin-e2e';
import { pick } from './pickers';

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
}) => {
  const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
  await pick(page, 'Follows manifest', 'grafana-stack');

  // grafana-stack builds its URL from the required stack slug.
  await expect(page.getByText('Stack slug is required')).toBeVisible();
  await page.getByRole('textbox', { name: /Stack slug/ }).fill('mystack');
  await expect(page.getByText('Stack slug is required')).toBeHidden();
  await expect(page.getByText('https://mystack.grafana.net')).toBeVisible();
});

test('timeout and response limit are validated in the editor and by Save & test (HTTP-NFR-01, HTTP-NFR-02)', async ({
  createDataSourceConfigPage,
  page,
}) => {
  const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
  await pick(page, 'Follows manifest', 'jsonplaceholder');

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
}) => {
  const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
  await pick(page, 'Follows manifest', 'jsonplaceholder');
  // Grafana's host: loopback is on the built-in deny list. https, so the scheme rule (SEC-FR-02) passes.
  await page.getByRole('textbox', { name: 'URL' }).fill('https://localhost:3000');

  await expect(configPage.saveAndTest()).not.toBeOK();
  await expect(
    page.getByText(/upstream request failed: host policy \(plain http and internal addresses are refused by default/)
  ).toBeVisible();
});

test('Save & test refuses plain http unless the server admin allows it (SEC-FR-02)', async ({
  createDataSourceConfigPage,
  page,
}) => {
  const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
  await pick(page, 'Follows manifest', 'jsonplaceholder');
  // A public host, so only the scheme rule applies; the request is refused before it is sent.
  await page.getByRole('textbox', { name: 'URL' }).fill('http://jsonplaceholder.typicode.com');

  await expect(configPage.saveAndTest()).not.toBeOK();
  await expect(
    page.getByText(/upstream request failed: host policy \(plain http and internal addresses are refused by default/)
  ).toBeVisible();
});

test('a readable value under a secret field is removed on save (AUTH-FR-17)', async ({
  gotoDataSourceConfigPage,
  page,
}) => {
  // Written through the API, as a connection set up before the field became secret would hold it.
  const created = await page.request.post('/api/datasources', {
    data: {
      name: `entire-e2e-readable-secret-${Date.now()}`,
      type: 'yesoreyeram-entire-datasource',
      access: 'proxy',
      jsonData: { manifest: 'httpbin', config: { basicUser: 'user', basicPassword: 'readable-e2e-value' } },
    },
  });
  expect(created.ok()).toBeTruthy();
  const { uid } = (await created.json()).datasource;
  try {
    const configPage = await gotoDataSourceConfigPage(uid);
    await expect(page.getByText('Readable secret values removed')).toBeVisible();
    await expect(page.getByText(/Expected basic auth password had a value stored/)).toBeVisible();
    await expect(page.getByText('readable-e2e-value')).toBeHidden();

    // Saving stores the cleaned settings, whatever the health check of httpbin.org says.
    await configPage.saveAndTest();
    const saved = await (await page.request.get(`/api/datasources/uid/${uid}`)).json();
    expect(saved.jsonData.config).toEqual({ basicUser: 'user' });
  } finally {
    await page.request.delete(`/api/datasources/uid/${uid}`);
  }
});
