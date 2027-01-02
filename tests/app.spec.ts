import { test, expect } from '@grafana/plugin-e2e';
import { definitionEditor, replaceDefinition } from './editor';
import { expectQueryWithholdsDetails, postInspect } from './inspect';
import { pick } from './pickers';

const APP = '/a/yesoreyeram-entire-app';

test.describe('Manifests page', () => {
  test('lists the provisioned sample manifests', async ({ page }) => {
    await page.goto(`${APP}/manifests`);
    const main = page.getByRole('main');
    const sqlSamples = ['postgres-sample', 'mysql-sample', 'mssql-sample', 'clickhouse-sample'];
    for (const name of ['httpbin', 'jsonplaceholder', 'grafana-stack', ...sqlSamples]) {
      await expect(main.getByRole('heading', { name, exact: true })).toBeVisible();
    }
  });

  test('filters manifests by search', async ({ page }) => {
    await page.goto(`${APP}/manifests`);
    const main = page.getByRole('main');
    await main.getByPlaceholder(/search/i).fill('json');
    await expect(main.getByRole('heading', { name: 'jsonplaceholder', exact: true })).toBeVisible();
    await expect(main.getByRole('heading', { name: 'httpbin', exact: true })).toHaveCount(0);
  });

  test('opens the manifest editor with all tabs', async ({ page }) => {
    await page.goto(`${APP}/manifests/jsonplaceholder`);
    for (const tab of ['Definition', 'Preview', 'Test', 'Connections', 'History']) {
      await expect(page.getByRole('tab', { name: new RegExp(tab) })).toBeVisible();
    }
    await expect(page.getByText('Valid manifest')).toBeVisible();
  });
});

test.describe('Connections page', () => {
  test('lists the provisioned connections', async ({ page }) => {
    await page.goto(`${APP}/connections`);
    await expect(page.getByRole('main').getByText('JSONPlaceholder', { exact: true })).toBeVisible();
    await expect(page.getByRole('main').getByText('httpbin (basic auth)')).toBeVisible();
    for (const name of ['PostgreSQL (dev)', 'MySQL (dev)', 'SQL Server (dev)', 'ClickHouse (dev)']) {
      await expect(page.getByRole('main').getByText(name, { exact: true })).toBeVisible();
    }
  });

  test('filters connections by manifest and clears the filter (UI-NFR-06)', async ({ page }) => {
    await page.goto(`${APP}/connections`);
    const table = page.getByRole('main').getByRole('table');
    await pick(page, 'Filter by manifest', 'httpbin');
    await expect(table.getByRole('row', { name: /httpbin \(basic auth\)/ })).toBeVisible();
    await expect(table.getByRole('row', { name: /JSONPlaceholder/ })).toHaveCount(0);

    await page.getByRole('main').getByRole('button', { name: 'Clear value' }).click();
    await expect(table.getByRole('row', { name: /JSONPlaceholder/ })).toBeVisible();
  });

  test('new connection dialog picks a manifest (UI-NFR-06)', async ({ page }) => {
    await page.goto(`${APP}/connections`);
    await page.getByRole('main').getByRole('button', { name: 'New connection' }).first().click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('button', { name: 'Create and configure' })).toBeDisabled();
    await pick(page, 'Manifest', 'jsonplaceholder');
    await expect(dialog.getByRole('textbox', { name: 'Connection name' })).toHaveAttribute(
      'placeholder',
      'jsonplaceholder (prod)'
    );
    await expect(dialog.getByRole('button', { name: 'Create and configure' })).toBeEnabled();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
  });
});

test.describe('Manifest editor unsaved changes (UI-FR-10)', () => {
  test('asks before leaving with unsaved changes', async ({ page }) => {
    await page.goto(`${APP}/manifests/new`);
    await page.getByRole('textbox', { name: /Name/ }).fill('unsaved-demo');

    await page.getByRole('link', { name: 'Manifests', exact: true }).last().click();
    const dialog = page.getByRole('dialog', { name: 'Unsaved changes' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Save draft and leave' })).toBeVisible();

    await dialog.getByRole('button', { name: 'Keep editing' }).click();
    await expect(dialog).toBeHidden();
    await expect(page).toHaveURL(/\/manifests\/new/);
    await expect(page.getByRole('textbox', { name: /Name/ })).toHaveValue('unsaved-demo');

    await page.getByRole('link', { name: 'Manifests', exact: true }).last().click();
    await dialog.getByRole('button', { name: 'Discard changes' }).click();
    await expect(page).toHaveURL(/\/manifests$/);
  });

  test('leaves without asking when nothing changed', async ({ page }) => {
    await page.goto(`${APP}/manifests/jsonplaceholder`);
    await expect(page.getByText('Valid manifest')).toBeVisible();
    await page.getByRole('link', { name: 'Manifests', exact: true }).last().click();
    await expect(page).toHaveURL(/\/manifests$/);
    await expect(page.getByRole('dialog', { name: 'Unsaved changes' })).toHaveCount(0);
  });
});

test.describe('Manifest editor without the registry (UI-FR-17)', () => {
  test('offers nothing to save until the registry loads', async ({ page }) => {
    await page.goto(`${APP}/manifests`);
    const tile = page.getByRole('main').getByRole('button', { name: /jsonplaceholder/ });
    await expect(tile).toBeVisible();

    const settings = '**/api/plugins/yesoreyeram-entire-app/settings';
    await page.route(settings, (route) => route.fulfill({ status: 500, json: { message: 'Database is locked' } }));
    await tile.click();
    await expect(page.getByText('Could not load the manifest')).toBeVisible();
    await expect(page.getByText('Database is locked')).toBeVisible();
    await expect(definitionEditor(page)).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Publish', exact: true })).toHaveCount(0);

    await page.unroute(settings);
    await page.getByRole('button', { name: 'Try again' }).click();
    await expect(page.getByText('Valid manifest')).toBeVisible();
    await expect(definitionEditor(page)).toContainText('jsonplaceholder.typicode.com');
  });

  test('refuses the name of the create form (REG-FR-17)', async ({ page }) => {
    await page.goto(`${APP}/manifests/new`);
    await page.getByRole('textbox', { name: /Name/ }).fill('new');
    await expect(page.getByText('"new" is reserved. Choose another name.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save draft' })).toBeDisabled();
  });
});

test.describe('Manifest schema in the editor (MAN-FR-10)', () => {
  test('suggests manifest properties', async ({ page }) => {
    await page.goto(`${APP}/manifests/new`);
    await replaceDefinition(page, '{\n  \n}');
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('End');
    await page.keyboard.press('Control+Space');
    const suggestions = definitionEditor(page).locator('.suggest-widget');
    await expect(suggestions.getByText('schemaVersion', { exact: true })).toBeVisible();
    await expect(suggestions.getByText('queries', { exact: true })).toBeVisible();
  });

  test('marks properties the schema does not know', async ({ page }) => {
    await page.goto(`${APP}/manifests/new`);
    await replaceDefinition(page, '{"queries": [{"id": "a", "reqest": {"path": "/a"}}]}');
    await expect(definitionEditor(page).locator('.squiggly-warning, .squiggly-error').first()).toBeVisible();
    await page.getByRole('textbox', { name: /Name/ }).click();
    await expect(page.getByText('/queries/0: unknown property "reqest"')).toBeVisible();
  });
});

test.describe('Deleting a manifest in use (REG-FR-06)', () => {
  test('lists the connections and asks for the name before deleting', async ({ page }) => {
    await page.goto(`${APP}/manifests/httpbin`);
    await page.getByRole('tab', { name: /History/ }).click();
    await page.getByRole('button', { name: 'Delete manifest' }).click();

    const dialog = page.getByRole('dialog', { name: 'Delete httpbin?' });
    await expect(dialog.getByTestId('delete-manifest-connections')).toContainText('httpbin (basic auth)');
    const confirm = dialog.getByRole('button', { name: 'Delete anyway' });
    await expect(confirm).toBeDisabled();
    await dialog.getByPlaceholder('Type "httpbin" to confirm').fill('httpbin');
    await expect(confirm).toBeEnabled();

    // Leave the shared fixture intact.
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });
});

test.describe('Test tab request view (UI-FR-06)', () => {
  test('shows the redacted request whether or not the upstream answers', async ({ page }) => {
    await page.goto(`${APP}/manifests/httpbin`);
    await page.getByRole('tab', { name: /Test/ }).click();
    // The Connection picker is the first combobox on the tab.
    await page.getByRole('main').getByRole('combobox').first().click();
    await page.getByRole('option', { name: 'httpbin (basic auth)' }).click();
    await page.getByRole('button', { name: 'Run', exact: true }).click();

    const request = page.getByTestId('test-request');
    await expect(request).toContainText('GET https://httpbin.org/basic-auth/user/***');
    await expect(request).toContainText(/Upstream .* ms/);

    await request.getByText('Request details').click();
    const headers = request.getByRole('table', { name: 'Request headers' });
    await expect(headers.getByRole('row', { name: /Authorization/ })).toContainText('***');
    await expect(page.getByRole('main')).not.toContainText('passwd');
  });

  // Gate C1 of RFC 0014 is closed (SEC-INSP-11), so nobody gets the upstream's headers and body yet.
  test('says that the response headers and body are hidden (SEC-INSP-07)', async ({ page }) => {
    await page.goto(`${APP}/manifests/jsonplaceholder`);
    await page.getByRole('tab', { name: /Test/ }).click();
    await page.getByRole('button', { name: 'Run', exact: true }).click();

    const request = page.getByTestId('test-request');
    await expect(request.getByText('HTTP 200')).toBeVisible({ timeout: 30_000 });
    await expect(request.getByText(/^Response headers and body are hidden/)).toBeVisible();
    await expect(request.getByText('Response details')).toHaveCount(0);
  });
});

test.describe('Draft runs (SEC-FR-09)', () => {
  test('org admins can run and read drafts through a connection', async ({ page }) => {
    const query = await page.request.post('/api/ds/query', {
      data: {
        from: 'now-1h',
        to: 'now',
        queries: [{ refId: 'A', datasource: { uid: 'jsonplaceholder' }, queryId: 'users', draft: true }],
      },
    });
    expect(query.ok()).toBeTruthy();
    expect((await query.json()).results.A.error).toBeUndefined();

    const manifest = await page.request.get('/api/datasources/uid/jsonplaceholder/resources/manifest?draft=true');
    expect(manifest.status()).toBe(200);
  });
});

test.describe('Inspect access (RFC 0014)', () => {
  test('org admins get no response details from queries (SEC-INSP-02)', async ({ page }) => {
    await expectQueryWithholdsDetails(page);
  });

  test('the inspect route is unavailable until gate C1 has evidence (SEC-INSP-11)', async ({ page }) => {
    const res = await postInspect(page);
    expect(res.status()).toBe(503);
    expect((await res.json()).code).toBe('inspect_unavailable');
    expect(res.headers()['cache-control']).toContain('no-store');
  });
});

test.describe('Registry writes through the app backend (REG-FR-08)', () => {
  const name = `e2e-draft-${Date.now()}`;
  const writes = `/api/plugins/yesoreyeram-entire-app/resources/manifests/${name}`;

  test('saves a draft from the editor, refuses a stale write and deletes', async ({ page }) => {
    await page.goto(`${APP}/manifests/new`);
    await page.getByRole('textbox', { name: /Name/ }).fill(name);
    const saved = page.waitForResponse((r) => r.url().endsWith(`${writes}/draft`) && r.request().method() === 'POST');
    await page.getByRole('button', { name: 'Save draft' }).click();
    expect((await saved).status()).toBe(200);
    await expect(page.getByText(/Draft saved\. Connections keep/)).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/manifests/${name}$`));

    // A write with a tag nobody read is refused, and nothing changes.
    const stale = await page.request.post(`${writes}/discard-draft`, { data: { etag: 'not-the-current-tag' } });
    expect(stale.status()).toBe(409);
    expect((await stale.json()).code).toBe('conflict');

    await page.getByRole('tab', { name: /History/ }).click();
    await page.getByRole('button', { name: 'Delete manifest' }).click();
    await page
      .getByRole('dialog', { name: `Delete ${name}?` })
      .getByRole('button', { name: 'Delete' })
      .click();
    await expect(page).toHaveURL(/\/manifests$/);
    await expect(page.getByRole('main').getByRole('heading', { name, exact: true })).toHaveCount(0);
  });
});

test.describe('Declared secret positions (AUTH-FR-10)', () => {
  test('a secret in the URL path can be neither saved as a draft nor published', async ({ page }) => {
    const name = `e2e-secret-path-${Date.now()}`;
    const manifest = {
      schemaVersion: 1,
      kind: 'http',
      connection: { fields: [{ key: 'token', type: 'secret', placement: { headers: ['X-Token'] } }] },
      queries: [{ id: 'a', request: { path: '/${config.token}' } }],
    };
    for (const action of ['draft', 'publish']) {
      const res = await page.request.post(`/api/plugins/yesoreyeram-entire-app/resources/manifests/${name}/${action}`, {
        data: { etag: null, manifest },
      });
      expect(res.status()).toBe(400);
      expect(await res.text()).toContain("can't be used in the URL path");
    }
  });
});

test.describe('History change summaries (AUD-FR-01)', () => {
  const name = `e2e-summary-${Date.now()}`;
  const writes = `/api/plugins/yesoreyeram-entire-app/resources/manifests/${name}`;
  const manifest = (id: string) => ({ schemaVersion: 1, kind: 'http', queries: [{ id, request: { path: `/${id}` } }] });

  test('lists what each published revision changed', async ({ page }) => {
    const first = await page.request.post(`${writes}/publish`, { data: { etag: null, manifest: manifest('a') } });
    expect(first.status()).toBe(200);
    const second = await page.request.post(`${writes}/publish`, {
      data: { etag: (await first.json()).manifests[name].etag, manifest: manifest('b') },
    });
    expect(second.status()).toBe(200);

    await page.goto(`${APP}/manifests/${name}`);
    await page.getByRole('tab', { name: /History/ }).click();
    const [current, previous] = await page.getByRole('list', { name: 'Changes in this revision' }).all();
    await expect(current.getByRole('listitem')).toHaveText([
      'Breaking change: Query "a" removed: panels and alerts using it will fail',
      'Query "b" added',
    ]);
    await expect(previous.getByRole('listitem')).toHaveText(['First publish']);

    const deleted = await page.request.post(`${writes}/delete`, {
      data: { etag: (await second.json()).manifests[name].etag },
    });
    expect(deleted.status()).toBe(200);
  });
});
