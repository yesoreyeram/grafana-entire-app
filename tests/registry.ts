import type { Page } from '@playwright/test';
import { expect } from '@grafana/plugin-e2e';

/** The registry write API of one manifest. */
export const writesFor = (name: string) => `/api/plugins/yesoreyeram-entire-app/resources/manifests/${name}`;

export async function deleteManifest(page: Page, name: string, etag: string) {
  const deleted = await page.request.post(`${writesFor(name)}/delete`, { data: { etag } });
  expect(deleted.status()).toBe(200);
}

/** Deletes the manifest if a failed test left it behind; the registry lives in the app's settings. */
export async function removeIfLeft(page: Page, name: string) {
  const settings = await page.request.get('/api/plugins/yesoreyeram-entire-app/settings');
  const etag = (await settings.json()).jsonData?.registry?.manifests?.[name]?.etag;
  if (etag) {
    await deleteManifest(page, name, etag);
  }
}
