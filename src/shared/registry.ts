// The manifest registry and connections.
//
// - Registry: one live manifest per name, stored org-wide in the app plugin's settings
//   (jsonData.registry). Each entry has the published definition, an optional unpublished
//   draft, and a short history of earlier published definitions for audit and restore.
// - Connections: datasources of the nested `yesoreyeram-entire-datasource` type. Each stores
//   its own URL, config and secrets, plus the manifest *name*. Connections always run the
//   published definition; the datasource backend reads it from this registry.
import { lastValueFrom } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { Manifest } from './manifest';

export const APP_ID = 'yesoreyeram-entire-app';
export const DATASOURCE_TYPE = 'yesoreyeram-entire-datasource';
export const HISTORY_LIMIT = 10;

export interface Revision {
  revision: number;
  manifest: Manifest;
  publishedAt: string;
  publishedBy?: string;
}

export interface Draft {
  manifest: Manifest;
  updatedAt: string;
  updatedBy?: string;
}

export interface RegistryEntry {
  name: string;
  current?: Revision;
  draft?: Draft;
  history: Revision[];
}

export interface Registry {
  manifests: Record<string, RegistryEntry>;
}

export interface Connection {
  uid: string;
  name: string;
  url?: string;
  manifest?: string;
  authType?: string;
  config?: Record<string, string>;
}

interface AppSettings {
  enabled: boolean;
  pinned: boolean;
  jsonData?: { registry?: unknown };
}

const settingsUrl = `/api/plugins/${APP_ID}/settings`;

async function getAppSettings(): Promise<AppSettings> {
  const r = await lastValueFrom(getBackendSrv().fetch<AppSettings>({ url: settingsUrl, showErrorAlert: false }));
  return r.data;
}

/** Reads the registry, upgrading entries saved by the earlier versioned format. */
function normalize(raw: unknown): Registry {
  const manifests: Record<string, RegistryEntry> = {};
  const src = (raw as { manifests?: Record<string, any> } | undefined)?.manifests ?? {};
  for (const [name, e] of Object.entries(src)) {
    if (Array.isArray(e.versions)) {
      const revs: Revision[] = e.versions.map((v: any) => ({
        revision: v.version,
        manifest: v.manifest,
        publishedAt: v.publishedAt,
        publishedBy: v.publishedBy,
      }));
      manifests[name] = { name, current: revs[revs.length - 1], history: revs.slice(0, -1).reverse() };
    } else {
      manifests[name] = { name, current: e.current, draft: e.draft, history: e.history ?? [] };
    }
  }
  return { manifests };
}

export async function loadRegistry(): Promise<Registry> {
  const s = await getAppSettings();
  return normalize(s.jsonData?.registry);
}

/** Read-modify-write of the whole registry. Re-reads right before writing to keep the race window small. */
async function update(fn: (r: Registry) => void): Promise<Registry> {
  const s = await getAppSettings();
  const registry = normalize(s.jsonData?.registry);
  fn(registry);
  await getBackendSrv().post(settingsUrl, {
    enabled: s.enabled,
    pinned: s.pinned,
    jsonData: { ...(s.jsonData ?? {}), registry },
  });
  return registry;
}

const now = () => new Date().toISOString();

export function saveDraft(name: string, manifest: Manifest, user?: string) {
  return update((r) => {
    const e = r.manifests[name] ?? { name, history: [] };
    e.draft = { manifest: { ...manifest, name }, updatedAt: now(), updatedBy: user };
    r.manifests[name] = e;
  });
}

export function discardDraft(name: string) {
  return update((r) => {
    if (r.manifests[name]) {
      delete r.manifests[name].draft;
    }
  });
}

/** Publishes: the manifest becomes the live definition for every connection; the old one goes to history. */
export function publish(name: string, manifest: Manifest, user?: string) {
  return update((r) => {
    const e = r.manifests[name] ?? { name, history: [] };
    if (e.current) {
      e.history = [e.current, ...e.history].slice(0, HISTORY_LIMIT);
    }
    e.current = {
      revision: (e.current?.revision ?? 0) + 1,
      manifest: { ...manifest, name },
      publishedAt: now(),
      publishedBy: user,
    };
    delete e.draft;
    r.manifests[name] = e;
  });
}

export function deleteManifest(name: string) {
  return update((r) => {
    delete r.manifests[name];
  });
}

/** The manifest name a connection uses. Older builds stored "name@version". */
export const manifestNameOf = (jsonData?: { manifest?: string; manifestRef?: string }) =>
  (jsonData?.manifest || jsonData?.manifestRef || '').replace(/@\d+$/, '') || undefined;

export async function listConnections(): Promise<Connection[]> {
  const all =
    await getBackendSrv().get<
      Array<{ uid: string; name: string; type: string; url?: string; jsonData?: Record<string, any> }>
    >('/api/datasources');
  return all
    .filter((d) => d.type === DATASOURCE_TYPE)
    .map((d) => ({
      uid: d.uid,
      name: d.name,
      url: d.url,
      manifest: manifestNameOf(d.jsonData),
      authType: d.jsonData?.authType,
      config: d.jsonData?.config,
    }));
}

/** Creates a connection that follows a manifest and returns its uid. */
export async function createConnection(name: string, manifestName: string): Promise<string> {
  const res = await getBackendSrv().post<{ datasource: { uid: string } }>('/api/datasources', {
    name,
    type: DATASOURCE_TYPE,
    access: 'proxy',
    jsonData: { manifest: manifestName, authType: 'none' },
  });
  return res.datasource.uid;
}

export const connectionSettingsUrl = (uid: string) => `/connections/datasources/edit/${uid}`;

export const exploreUrl = (uid: string) =>
  `/explore?left=${encodeURIComponent(JSON.stringify({ datasource: uid, queries: [{ refId: 'A', datasource: { uid } }] }))}`;
