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
  /** Changes on every write to this entry; writers send the one they read (REG-FR-07). */
  etag: string;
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
      manifests[name] = { name, etag: '', current: revs[revs.length - 1], history: revs.slice(0, -1).reverse() };
    } else {
      manifests[name] = { name, etag: e.etag ?? '', current: e.current, draft: e.draft, history: e.history ?? [] };
    }
  }
  return { manifests };
}

export async function loadRegistry(): Promise<Registry> {
  const s = await getAppSettings();
  return normalize(s.jsonData?.registry);
}

/**
 * The entry tag a writer read before changing a manifest: its `etag`, or `null` when the writer
 * expects to create the manifest (it must not exist yet).
 */
export type ExpectedEtag = string | null;

/** Another writer changed the manifest after it was read; nothing was written (REG-FR-07). */
export class RegistryConflictError extends Error {
  constructor(
    readonly manifest: string,
    readonly exists: boolean
  ) {
    super(
      exists
        ? `Manifest "${manifest}" was changed by someone else after you opened it. Nothing was saved.`
        : `Manifest "${manifest}" was deleted by someone else after you opened it. Nothing was saved.`
    );
    this.name = 'RegistryConflictError';
  }
}

/** A delete was refused because connections still use the manifest (REG-FR-06). */
export class ManifestInUseError extends Error {
  constructor(
    readonly manifest: string,
    readonly connections: Connection[]
  ) {
    super(
      `Manifest "${manifest}" is used by ${connections.length} connection${connections.length === 1 ? '' : 's'}: ` +
        `${connections.map((c) => c.name).join(', ')}. Nothing was deleted.`
    );
    this.name = 'ManifestInUseError';
  }
}

/** A new random entry tag; it only has to differ per write. */
export const newEtag = () =>
  Array.from(crypto.getRandomValues(new Uint32Array(2)), (n) => n.toString(16).padStart(8, '0')).join('');

/** Throws RegistryConflictError unless the stored entry still matches what the writer read. */
export function checkEtag(name: string, stored: RegistryEntry | undefined, expected: ExpectedEtag) {
  const matches = expected === null ? !stored : !!stored && stored.etag === expected;
  if (!matches) {
    throw new RegistryConflictError(name, !!stored);
  }
}

/**
 * Read-modify-write of the whole registry. Re-reads right before writing and refuses the write when
 * the entry changed since the caller read it. The settings API has no compare-and-swap, so a write
 * landing between this re-read and the post can still win; REG-FR-08 moves the check server-side.
 */
async function updateEntry(name: string, expected: ExpectedEtag, fn: (r: Registry) => void): Promise<Registry> {
  const s = await getAppSettings();
  const registry = normalize(s.jsonData?.registry);
  checkEtag(name, registry.manifests[name], expected);
  fn(registry);
  if (registry.manifests[name]) {
    registry.manifests[name].etag = newEtag();
  }
  await getBackendSrv().post(settingsUrl, {
    enabled: s.enabled,
    pinned: s.pinned,
    jsonData: { ...(s.jsonData ?? {}), registry },
  });
  return registry;
}

const now = () => new Date().toISOString();

const emptyEntry = (name: string): RegistryEntry => ({ name, etag: '', history: [] });

export function saveDraft(name: string, manifest: Manifest, expected: ExpectedEtag, user?: string) {
  return updateEntry(name, expected, (r) => {
    const e = r.manifests[name] ?? emptyEntry(name);
    e.draft = { manifest: { ...manifest, name }, updatedAt: now(), updatedBy: user };
    r.manifests[name] = e;
  });
}

export function discardDraft(name: string, expected: ExpectedEtag) {
  return updateEntry(name, expected, (r) => {
    delete r.manifests[name]?.draft;
  });
}

/** Publishes: the manifest becomes the live definition for every connection; the old one goes to history. */
export function publish(name: string, manifest: Manifest, expected: ExpectedEtag, user?: string) {
  return updateEntry(name, expected, (r) => {
    const e = r.manifests[name] ?? emptyEntry(name);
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

export interface DeleteOptions {
  /** Delete even though connections use the manifest; they fail until it is recreated. */
  force?: boolean;
}

/**
 * Deletes a manifest. Looks up the connections that use it at delete time, not from the page the
 * user opened, and refuses with ManifestInUseError unless forced (REG-FR-06).
 */
export async function deleteManifest(name: string, expected: ExpectedEtag, { force = false }: DeleteOptions = {}) {
  if (!force) {
    const users = (await listConnections()).filter((c) => c.manifest === name);
    if (users.length > 0) {
      throw new ManifestInUseError(name, users);
    }
  }
  return updateEntry(name, expected, (r) => {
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
