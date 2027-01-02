// The manifest registry and connections.
//
// - Registry: one live manifest per name, stored org-wide in the app plugin's settings
//   (jsonData.registry). Each entry has the published definition, an optional unpublished
//   draft, and a short history of earlier published definitions for audit and restore.
//   The browser reads it from the settings; every write goes through the app backend's resource
//   API, which validates, checks the entry tag and attributes the write (REG-FR-08).
// - Connections: datasources of the nested `yesoreyeram-entire-datasource` type. Each stores
//   its own URL, config and secrets, plus the manifest *name*. Connections always run the
//   published definition; the datasource backend reads it from this registry.
import { lastValueFrom } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { Manifest, SqlTarget } from './manifest';

export const APP_ID = 'yesoreyeram-entire-app';
export const DATASOURCE_TYPE = 'yesoreyeram-entire-datasource';

/** What a publish changed, computed by the server from the previous revision (AUD-FR-01). */
export interface ChangeSummary {
  breaking: string[];
  /** Absent when there are none, and on revisions published before the list existed (AUTH-FR-16). */
  security?: string[];
  changes: string[];
}

export interface Revision {
  revision: number;
  manifest: Manifest;
  publishedAt: string;
  publishedBy?: string;
  /** Absent on revisions published before change summaries were recorded. */
  summary?: ChangeSummary;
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
  /** The database a sql connection reaches (SQL-FR-02); unset for http connections. */
  sql?: SqlTarget & { username?: string };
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

const resourcesUrl = `/api/plugins/${APP_ID}/resources`;

/** The error body of the app's registry write API. */
interface WriteErrorBody {
  message?: string;
  code?: 'conflict' | 'in_use' | 'invalid' | 'forbidden' | 'unavailable';
  exists?: boolean;
  connections?: Array<{ uid: string; name: string }>;
}

/** Turns a failed write into the error the pages handle; other failures pass through. */
function writeError(name: string, e: unknown): unknown {
  const body = (e as { data?: WriteErrorBody }).data;
  switch (body?.code) {
    case 'conflict':
      return new RegistryConflictError(name, !!body.exists);
    case 'in_use':
      return new ManifestInUseError(
        name,
        (body.connections ?? []).map((c) => ({ uid: c.uid, name: c.name, manifest: name }))
      );
    default:
      return e;
  }
}

/**
 * Sends one registry write to the app backend, which validates it, checks the entry tag, attributes
 * it to the signed-in user and saves it (REG-FR-08). Returns the registry after the write.
 */
async function write(name: string, action: string, body: { etag: ExpectedEtag; manifest?: Manifest; force?: boolean }) {
  try {
    const r = await lastValueFrom(
      getBackendSrv().fetch<unknown>({
        url: `${resourcesUrl}/manifests/${encodeURIComponent(name)}/${action}`,
        method: 'POST',
        data: body,
        showErrorAlert: false,
      })
    );
    return normalize(r.data);
  } catch (e) {
    throw writeError(name, e);
  }
}

export function saveDraft(name: string, manifest: Manifest, expected: ExpectedEtag) {
  return write(name, 'draft', { etag: expected, manifest });
}

export function discardDraft(name: string, expected: ExpectedEtag) {
  return write(name, 'discard-draft', { etag: expected });
}

/** Publishes: the manifest becomes the live definition for every connection; the old one goes to history. */
export function publish(name: string, manifest: Manifest, expected: ExpectedEtag) {
  return write(name, 'publish', { etag: expected, manifest });
}

export interface DeleteOptions {
  /** Delete even though connections use the manifest; they fail until it is recreated. */
  force?: boolean;
}

/**
 * Deletes a manifest. The server looks up the connections that use it at delete time and refuses
 * with ManifestInUseError unless forced (REG-FR-06).
 */
export function deleteManifest(name: string, expected: ExpectedEtag, { force = false }: DeleteOptions = {}) {
  return write(name, 'delete', { etag: expected, force });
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
      sql: d.jsonData?.host
        ? {
            host: d.jsonData.host,
            port: d.jsonData.port,
            database: d.jsonData.database,
            tlsMode: d.jsonData.tlsMode,
            username: d.jsonData.username,
          }
        : undefined,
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
