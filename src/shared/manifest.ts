// Manifest types (mirror pkg/manifest/manifest.go) and helpers shared by the
// app (registry pages) and the nested datasource (connections).
import httpbin from '../samples/httpbin.manifest.json';
import jsonplaceholder from '../samples/jsonplaceholder.manifest.json';
import grafanaStack from '../samples/grafana-stack.manifest.json';

export type InputType = 'string' | 'number' | 'select' | 'multiselect' | 'secret';

export interface ManifestInput {
  key: string;
  label?: string;
  type?: InputType;
  options?: string[];
  default?: string | string[] | number;
  placeholder?: string;
  description?: string;
}

export interface ManifestRequest {
  method?: string;
  path: string;
  query?: Record<string, string>;
  headers?: Record<string, string>;
  body?: string;
}

export interface ManifestField {
  name: string;
  path: string;
  type?: string;
}

export interface ManifestQuery {
  id: string;
  label?: string;
  params?: ManifestInput[];
  request: ManifestRequest;
  frame?: { rows?: string; fields?: ManifestField[] };
}

export type AuthType = 'none' | 'basic' | 'bearer' | 'apiKey';

export const AUTH_LABELS: Record<AuthType, string> = {
  none: 'No auth',
  basic: 'Basic auth',
  bearer: 'Bearer token',
  apiKey: 'API key',
};

/**
 * Where a connection's base URL comes from:
 * - input (default): each connection enters its own URL
 * - static: always `value`; connections only differ in credentials (multi-tenant SaaS)
 * - template: `value` with ${config.key} parts that each connection fills in
 */
export type URLType = 'input' | 'static' | 'template';

export interface ManifestURL {
  type?: URLType;
  value?: string;
  placeholder?: string;
  description?: string;
}

export interface Manifest {
  name: string;
  description?: string;
  url?: ManifestURL;
  connection?: { fields?: ManifestInput[] };
  auth?: { types?: AuthType[]; apiKey?: { in?: 'header' | 'query'; name?: string } };
  health?: ManifestRequest;
  queries: ManifestQuery[];
}

export const urlType = (m?: Manifest): URLType => m?.url?.type ?? 'input';

/** The base URL a connection will call, for display. */
export function resolveBaseUrl(m: Manifest, instanceUrl: string | undefined, config: Record<string, string> = {}) {
  switch (urlType(m)) {
    case 'static':
      return m.url?.value ?? '';
    case 'template':
      return (m.url?.value ?? '').replace(/\$\{config\.([^}]+)\}/g, (_, key: string) => {
        const field = m.connection?.fields?.find((f) => f.key === key);
        return config[key] || (field?.default !== undefined ? String(field.default) : `{${key}}`);
      });
    default:
      return instanceUrl ?? '';
  }
}

export function parseManifest(text?: string): { manifest?: Manifest; error?: string } {
  if (!text || !text.trim()) {
    return { error: 'The manifest is empty.' };
  }
  try {
    const manifest = JSON.parse(text) as Manifest;
    if (!Array.isArray(manifest.queries) || manifest.queries.length === 0) {
      return { manifest, error: 'Add at least one entry to "queries".' };
    }
    const t = urlType(manifest);
    if (!['input', 'static', 'template'].includes(t)) {
      return { manifest, error: 'url.type must be input, static or template.' };
    }
    if (t !== 'input' && !manifest.url?.value) {
      return { manifest, error: `url.value is required when url.type is "${t}".` };
    }
    const ids = manifest.queries.map((q) => q.id);
    if (ids.some((id) => !id)) {
      return { manifest, error: 'Every query needs an "id".' };
    }
    const dupe = ids.find((id, i) => ids.indexOf(id) !== i);
    if (dupe) {
      return { manifest, error: `Query id "${dupe}" is used twice.` };
    }
    return { manifest };
  } catch (e) {
    return { error: `Not valid JSON: ${(e as Error).message}` };
  }
}

/**
 * Compares a published manifest with a new one. Breaking changes are those that can break saved panels,
 * alerts or connection settings, because every connection follows the published manifest.
 */
export function compareManifests(
  prev: Manifest | undefined,
  next: Manifest
): { breaking: string[]; changes: string[] } {
  const breaking: string[] = [];
  const changes: string[] = [];
  if (!prev) {
    return { breaking, changes: ['First publish'] };
  }
  const prevQueries = new Map(prev.queries.map((q) => [q.id, q]));
  const nextQueries = new Map(next.queries.map((q) => [q.id, q]));
  for (const [id, pq] of prevQueries) {
    const nq = nextQueries.get(id);
    if (!nq) {
      breaking.push(`Query "${id}" removed: panels and alerts using it will fail`);
      continue;
    }
    const nextParams = new Map((nq.params ?? []).map((p) => [p.key, p]));
    for (const p of pq.params ?? []) {
      const np = nextParams.get(p.key);
      if (!np) {
        breaking.push(`Query "${id}": param "${p.key}" removed`);
      } else if ((np.type ?? 'string') !== (p.type ?? 'string')) {
        breaking.push(`Query "${id}": param "${p.key}" changed from ${p.type ?? 'string'} to ${np.type ?? 'string'}`);
      }
    }
    for (const p of nq.params ?? []) {
      if (!(pq.params ?? []).some((x) => x.key === p.key)) {
        changes.push(`Query "${id}": param "${p.key}" added`);
      }
    }
    const nextFields = new Map((nq.frame?.fields ?? []).map((f) => [f.name, f]));
    for (const f of pq.frame?.fields ?? []) {
      const nf = nextFields.get(f.name);
      if (!nf) {
        breaking.push(`Query "${id}": column "${f.name}" removed`);
      } else if ((nf.type ?? 'string') !== (f.type ?? 'string')) {
        breaking.push(`Query "${id}": column "${f.name}" changed from ${f.type ?? 'string'} to ${nf.type ?? 'string'}`);
      }
    }
    if (JSON.stringify(pq.request) !== JSON.stringify(nq.request)) {
      changes.push(`Query "${id}": request changed`);
    }
  }
  for (const id of nextQueries.keys()) {
    if (!prevQueries.has(id)) {
      changes.push(`Query "${id}" added`);
    }
  }
  const prevFields = new Map((prev.connection?.fields ?? []).map((f) => [f.key, f]));
  for (const f of next.connection?.fields ?? []) {
    const pf = prevFields.get(f.key);
    if (!pf) {
      changes.push(`Connection field "${f.key}" added`);
    } else if ((pf.type ?? 'string') !== (f.type ?? 'string')) {
      breaking.push(
        `Connection field "${f.key}" changed from ${pf.type ?? 'string'} to ${f.type ?? 'string'}: existing values may not fit`
      );
    }
  }
  for (const key of prevFields.keys()) {
    if (!(next.connection?.fields ?? []).some((f) => f.key === key)) {
      breaking.push(`Connection field "${key}" removed: values saved in connections are ignored`);
    }
  }
  const prevAuth = prev.auth?.types ?? ['none'];
  const nextAuth = next.auth?.types ?? ['none'];
  for (const a of prevAuth) {
    if (!nextAuth.includes(a) && a !== 'none') {
      breaking.push(`Auth type "${a}" removed: connections using it stop authenticating`);
    }
  }
  if (urlType(prev) !== urlType(next) || prev.url?.value !== next.url?.value) {
    (urlType(prev) !== urlType(next) ? breaking : changes).push(
      `Base URL changed (${urlType(prev)} → ${urlType(next)}${next.url?.value ? `: ${next.url.value}` : ''})`
    );
  }
  if (prev.description !== next.description) {
    changes.push('Description changed');
  }
  return { breaking, changes };
}

export const SAMPLE_MANIFESTS = [httpbin, jsonplaceholder, grafanaStack] as unknown as Manifest[];

export const BLANK_MANIFEST: Omit<Manifest, 'name'> = {
  description: 'What this API provides',
  url: { type: 'input', placeholder: 'https://api.example.com' },
  auth: { types: ['none', 'bearer'] },
  connection: { fields: [] },
  queries: [{ id: 'items', label: 'Items', request: { path: '/items' } }],
};
