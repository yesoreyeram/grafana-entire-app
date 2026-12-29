import { test, expect } from '@grafana/plugin-e2e';
import type { Page } from '@playwright/test';
import { replaceDefinition } from './editor';

// Create and publish flows of the manifest editor (TST-FR-04). Each test owns a uniquely named
// manifest and deletes it through the registry write API, so tests stay independent.

const APP = '/a/yesoreyeram-entire-app';
const writesFor = (name: string) => `/api/plugins/yesoreyeram-entire-app/resources/manifests/${name}`;
const manifest = (queryId: string) => ({
  schemaVersion: 1,
  kind: 'http',
  queries: [{ id: queryId, request: { path: `/${queryId}` } }],
});

const isPublish = (name: string) => (r: { url(): string; request(): { method(): string } }) =>
  r.url().endsWith(`${writesFor(name)}/publish`) && r.request().method() === 'POST';

async function deleteManifest(page: Page, name: string, etag: string) {
  const deleted = await page.request.post(`${writesFor(name)}/delete`, { data: { etag } });
  expect(deleted.status()).toBe(200);
}

/** Deletes the manifest if a failed test left it behind; the registry lives in the app's settings. */
async function removeIfLeft(page: Page, name: string) {
  const settings = await page.request.get('/api/plugins/yesoreyeram-entire-app/settings');
  const etag = (await settings.json()).jsonData?.registry?.manifests?.[name]?.etag;
  if (etag) {
    await deleteManifest(page, name, etag);
  }
}

test.describe('Creating a manifest (TST-FR-04)', () => {
  const name = `e2e-create-${Date.now()}`;
  test.afterEach(({ page }) => removeIfLeft(page, name));

  test('publishes a new manifest from the editor and lists it', async ({ page }) => {
    await page.goto(`${APP}/manifests/new`);
    await page.getByRole('textbox', { name: /Name/ }).fill(name);
    await replaceDefinition(page, JSON.stringify(manifest('items')));
    await page.getByRole('textbox', { name: /Name/ }).click();
    await expect(page.getByText('Valid manifest')).toBeVisible();

    const published = page.waitForResponse(isPublish(name));
    await page.getByRole('button', { name: 'Publish', exact: true }).click();
    const response = await published;
    expect(response.status()).toBe(200);
    // Read before navigating: the browser drops the body of a response once the page moves on.
    const { etag } = (await response.json()).manifests[name];
    await expect(page.getByText('Published. 0 connections now use this definition.')).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/manifests/${name}$`));

    await page.goto(`${APP}/manifests`);
    await expect(page.getByRole('main').getByRole('heading', { name, exact: true })).toBeVisible();

    await deleteManifest(page, name, etag);
  });
});

test.describe('Publishing a breaking change (TST-FR-04, REG-FR-04)', () => {
  const name = `e2e-breaking-${Date.now()}`;
  test.afterEach(({ page }) => removeIfLeft(page, name));

  test('lists what breaks, publishes nothing on cancel and publishes on confirm', async ({ page }) => {
    const seeded = await page.request.post(`${writesFor(name)}/publish`, {
      data: { etag: null, manifest: manifest('a') },
    });
    expect(seeded.status()).toBe(200);

    await page.goto(`${APP}/manifests/${name}`);
    await replaceDefinition(page, JSON.stringify(manifest('b')));
    // The editor reports typed text when it loses focus.
    await page.getByRole('tab', { name: /Definition/ }).click();
    const removed = 'Query "a" removed: panels and alerts using it will fail';
    await expect(page.getByText('Breaking for existing connections')).toBeVisible();
    await expect(page.getByRole('main').getByText(removed)).toBeVisible();

    const publishes: string[] = [];
    page.on('request', (r) => {
      if (r.url().endsWith(`${writesFor(name)}/publish`) && r.method() === 'POST') {
        publishes.push(r.url());
      }
    });

    await page.getByRole('button', { name: 'Publish', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Publish breaking or security-relevant changes?' });
    await expect(dialog.getByRole('listitem')).toHaveText([removed]);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
    expect(publishes).toHaveLength(0);

    await page.getByRole('button', { name: 'Publish', exact: true }).click();
    const published = page.waitForResponse(isPublish(name));
    await dialog.getByRole('button', { name: 'Publish anyway' }).click();
    const response = await published;
    expect(response.status()).toBe(200);
    const { etag } = (await response.json()).manifests[name];
    await expect(page.getByText('Published. 0 connections now use this definition.')).toBeVisible();

    await page.getByRole('tab', { name: /History/ }).click();
    const [current] = await page.getByRole('list', { name: 'Changes in this revision' }).all();
    await expect(current.getByRole('listitem')).toHaveText([`Breaking change: ${removed}`, 'Query "b" added']);

    await deleteManifest(page, name, etag);
  });
});

test.describe('Publishing a security-relevant change (AUTH-UI-02)', () => {
  const name = `e2e-security-${Date.now()}`;
  test.afterEach(({ page }) => removeIfLeft(page, name));

  test('asks before moving the base URL of a manifest with credentials, and records it', async ({ page }) => {
    const withUrl = (value: string) => ({
      ...manifest('a'),
      url: { type: 'static', value },
      auth: { types: ['bearer'] },
    });
    const seeded = await page.request.post(`${writesFor(name)}/publish`, {
      data: { etag: null, manifest: withUrl('https://api.example.com') },
    });
    expect(seeded.status()).toBe(200);

    await page.goto(`${APP}/manifests/${name}`);
    await replaceDefinition(page, JSON.stringify(withUrl('https://eu.example.com')));
    await page.getByRole('tab', { name: /Definition/ }).click();
    const moved = 'Base URL changed (static → static: https://eu.example.com)';
    await expect(page.getByRole('list', { name: 'Security-relevant' }).getByRole('listitem')).toHaveText([moved]);

    await page.getByRole('button', { name: 'Publish', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Publish breaking or security-relevant changes?' });
    await expect(dialog.getByText('0 connections use this manifest.')).toBeVisible();
    await expect(dialog.getByRole('listitem')).toHaveText([moved]);
    const published = page.waitForResponse(isPublish(name));
    await dialog.getByRole('button', { name: 'Publish anyway' }).click();
    const response = await published;
    expect(response.status()).toBe(200);
    const { etag } = (await response.json()).manifests[name];

    await page.getByRole('tab', { name: /History/ }).click();
    const [current] = await page.getByRole('list', { name: 'Changes in this revision' }).all();
    await expect(current.getByRole('listitem')).toHaveText([`Security-relevant change: ${moved}`]);

    await deleteManifest(page, name, etag);
  });
});
