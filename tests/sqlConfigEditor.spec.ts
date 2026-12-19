import { test, expect } from '@grafana/plugin-e2e';

const APP_RESOURCES = '/api/plugins/yesoreyeram-entire-app/resources';
const name = `e2e-sql-${Date.now()}`;
const writes = `${APP_RESOURCES}/manifests/${name}`;

const sqlManifest = {
  schemaVersion: 1,
  kind: 'sql',
  driver: 'postgres',
  name,
  description: 'Temporary sql manifest for the connection editor test',
  queries: [{ id: 'one', sql: 'SELECT 1' }],
};

test.describe('sql connection settings (SQL-FR-02)', () => {
  test.beforeAll(async ({ request }) => {
    const res = await request.post(`${writes}/publish`, { data: { etag: null, manifest: sqlManifest } });
    expect(res.status()).toBe(200);
  });

  test.afterAll(async ({ request }) => {
    const registry = await (await request.get('/api/plugins/yesoreyeram-entire-app/settings')).json();
    const etag = registry.jsonData?.registry?.manifests?.[name]?.etag ?? null;
    await request.post(`${writes}/delete`, { data: { etag, force: true } });
  });

  // Each test saves once: Grafana reuses a connection's backend instance until its settings' updated
  // time (whole seconds) changes, so a second save within the same second can test the old settings.
  test('shows the database fields and refuses a host with a port', async ({
    createDataSourceConfigPage,
    page,
    selectors,
  }) => {
    const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
    await page.getByRole('combobox', { name: 'Follows manifest' }).click();
    await configPage.getByGrafanaSelector(selectors.components.Select.option).getByText(name, { exact: true }).click();

    // HTTP sections give way to the database server, credentials and TLS.
    await expect(page.getByText('Database server', { exact: true })).toBeVisible();
    await expect(page.getByText('Auth type')).toBeHidden();
    await expect(page.getByText('Host is required')).toBeVisible();
    await expect(page.getByTestId('entire-sql-port')).toHaveAttribute('placeholder', '5432');

    // The server refuses settings the driver can't use.
    await page.getByTestId('entire-sql-host').fill('db.internal:5432');
    await page.getByTestId('entire-sql-database').fill('shop');
    await page.getByTestId('entire-sql-username').fill('reader');
    await expect(configPage.saveAndTest()).not.toBeOK();
    await expect(page.getByText(/host must not include a port/)).toBeVisible();
  });

  test('connects through the host policy on Save & test (SQL-FR-07, SQL-NFR-06)', async ({
    createDataSourceConfigPage,
    page,
    selectors,
  }) => {
    const configPage = await createDataSourceConfigPage({ type: 'yesoreyeram-entire-datasource' });
    await page.getByRole('combobox', { name: 'Follows manifest' }).click();
    await configPage.getByGrafanaSelector(selectors.components.Select.option).getByText(name, { exact: true }).click();

    // sql connections limit statements and rows (SQL-NFR-02).
    await expect(page.getByText('Statement timeout', { exact: true })).toBeVisible();
    await expect(page.getByTestId('entire-config-rowLimit')).toHaveAttribute('placeholder', '100000');
    await expect(page.getByTestId('entire-config-responseLimitMiB')).toBeHidden();

    // Valid settings get as far as the connection, which the host policy refuses for a
    // cloud metadata address before anything is sent.
    await page.getByTestId('entire-sql-host').fill('169.254.169.254');
    await page.getByTestId('entire-sql-database').fill('shop');
    await page.getByTestId('entire-sql-username').fill('reader');
    await page.getByRole('radio', { name: 'Disable' }).check({ force: true });
    await expect(page.getByText('TLS is off')).toBeVisible();
    await expect(configPage.saveAndTest()).not.toBeOK();
    await expect(page.getByText(/blocked by the Entire host policy/)).toBeVisible();
  });
});
