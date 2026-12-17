// The manifest registry and connections.
//
// Storage model (MVP stand-in for the design doc):
// - Registry: versioned manifests, stored org-wide in the app plugin's settings
//   (jsonData.registry). Published versions are immutable; editing publishes a new one.
//   This stands in for a `DatasourceDefinition` App Platform kind.
// - Connections: ordinary datasources of the nested `yesoreyeram-entire-datasource`
//   type. Each stores its own URL, config and secrets, plus `manifestRef` (name@version).
//   The app also writes a read-only copy of that version into the connection
//   (`jsonData.manifest`). That copy works as the runtime cache: a datasource
//   backend can't read another plugin's settings without a managed service account.
import { lastValueFrom } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import { formatRef, Manifest, parseRef } from './manifest';

export const APP_ID = 'yesoreyeram-entire-app';
export const DATASOURCE_TYPE = 'yesoreyeram-entire-datasource';

export interface ManifestVersion {
  version: number;
  manifest: Manifest;
  publishedAt: string;
  publishedBy?: string;
}

export interface RegistryEntry {
  name: string;
  versions: ManifestVersion[];
}

export interface Registry {
  manifests: Record<string, RegistryEntry>;
}

export interface Connection {
  uid: string;
  name: string;
  url?: string;
  manifestRef?: string;
}

interface AppSettings {
  enabled: boolean;
  pinned: boolean;
  jsonData?: { registry?: Registry };
}

const settingsUrl = `/api/plugins/${APP_ID}/settings`;

async function getAppSettings(): Promise<AppSettings> {
  return lastValueFrom(getBackendSrv().fetch<AppSettings>({ url: settingsUrl, showErrorAlert: false })).then(
    (r) => r.data
  );
}

export async function loadRegistry(): Promise<Registry> {
  const s = await getAppSettings();
  return s.jsonData?.registry ?? { manifests: {} };
}

async function saveRegistry(registry: Registry): Promise<void> {
  const s = await getAppSettings();
  await getBackendSrv().post(settingsUrl, {
    enabled: s.enabled,
    pinned: s.pinned,
    jsonData: { ...(s.jsonData ?? {}), registry },
  });
}

export function latest(entry?: RegistryEntry): ManifestVersion | undefined {
  return entry?.versions[entry.versions.length - 1];
}

export function findVersion(registry: Registry, ref?: string): ManifestVersion | undefined {
  const r = parseRef(ref);
  return r ? registry.manifests[r.name]?.versions.find((v) => v.version === r.version) : undefined;
}

/** Publishes a manifest as the next version of its name. Earlier versions never change. */
export async function publish(manifest: Manifest, publishedBy?: string): Promise<ManifestVersion> {
  const registry = await loadRegistry();
  const entry = registry.manifests[manifest.name] ?? { name: manifest.name, versions: [] };
  const version: ManifestVersion = {
    version: (latest(entry)?.version ?? 0) + 1,
    manifest,
    publishedAt: new Date().toISOString(),
    publishedBy,
  };
  entry.versions = [...entry.versions, version];
  registry.manifests[manifest.name] = entry;
  await saveRegistry(registry);
  return version;
}

export async function deleteManifest(name: string): Promise<void> {
  const registry = await loadRegistry();
  delete registry.manifests[name];
  await saveRegistry(registry);
}

export async function listConnections(): Promise<Connection[]> {
  const all =
    await getBackendSrv().get<
      Array<{ uid: string; name: string; type: string; url?: string; jsonData?: { manifestRef?: string } }>
    >('/api/datasources');
  return all
    .filter((d) => d.type === DATASOURCE_TYPE)
    .map((d) => ({ uid: d.uid, name: d.name, url: d.url, manifestRef: d.jsonData?.manifestRef }));
}

/** Creates a connection pinned to a manifest version and returns its uid. */
export async function createConnection(name: string, mv: ManifestVersion): Promise<string> {
  const res = await getBackendSrv().post<{ datasource: { uid: string } }>('/api/datasources', {
    name,
    type: DATASOURCE_TYPE,
    access: 'proxy',
    jsonData: {
      manifestRef: formatRef(mv.manifest.name, mv.version),
      manifest: JSON.stringify(mv.manifest),
      authType: 'none',
    },
  });
  return res.datasource.uid;
}

/** Moves an existing connection to another version of its manifest. Secrets are left untouched. */
export async function pinConnection(uid: string, mv: ManifestVersion): Promise<void> {
  const ds = await getBackendSrv().get(`/api/datasources/uid/${uid}`);
  await getBackendSrv().put(`/api/datasources/uid/${uid}`, {
    ...ds,
    jsonData: {
      ...(ds.jsonData ?? {}),
      manifestRef: formatRef(mv.manifest.name, mv.version),
      manifest: JSON.stringify(mv.manifest),
    },
  });
}

export const connectionSettingsUrl = (uid: string) => `/connections/datasources/edit/${uid}`;
