// Manifest types (mirror pkg/manifest/manifest.go) and helpers shared by the
// app (registry pages) and the nested datasource (connections).
import httpbin from '../samples/httpbin.manifest.json';
import jsonplaceholder from '../samples/jsonplaceholder.manifest.json';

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

export interface ManifestQuery {
  id: string;
  label?: string;
  params?: ManifestInput[];
  request: ManifestRequest;
  frame?: {
    rows?: string;
    fields?: Array<{ name: string; path: string; type?: string }>;
  };
}

export type AuthType = 'none' | 'basic' | 'bearer' | 'apiKey';

export const AUTH_LABELS: Record<AuthType, string> = {
  none: 'No auth',
  basic: 'Basic auth',
  bearer: 'Bearer token',
  apiKey: 'API key',
};

export interface Manifest {
  name: string;
  description?: string;
  connection?: { fields?: ManifestInput[] };
  auth?: { types?: AuthType[]; apiKey?: { in?: 'header' | 'query'; name?: string } };
  health?: ManifestRequest;
  queries: ManifestQuery[];
}

export function parseManifest(text?: string): { manifest?: Manifest; error?: string } {
  if (!text || !text.trim()) {
    return { error: 'This connection has no manifest. Pick one from the registry above.' };
  }
  try {
    const manifest = JSON.parse(text) as Manifest;
    if (!manifest.name) {
      return { manifest, error: 'The manifest needs a "name".' };
    }
    if (!Array.isArray(manifest.queries) || manifest.queries.length === 0) {
      return { manifest, error: 'The manifest needs at least one entry in "queries".' };
    }
    return { manifest };
  } catch (e) {
    return { error: `Manifest is not valid JSON: ${(e as Error).message}` };
  }
}

/** A manifest reference: `name@version`. */
export function formatRef(name: string, version: number) {
  return `${name}@${version}`;
}

export function parseRef(ref?: string): { name: string; version: number } | undefined {
  const m = ref?.match(/^(.+)@(\d+)$/);
  return m ? { name: m[1], version: Number(m[2]) } : undefined;
}

export const SAMPLE_MANIFESTS = [httpbin, jsonplaceholder] as unknown as Manifest[];

export const BLANK_MANIFEST: Manifest = {
  name: 'my-api',
  description: 'Describe the API',
  auth: { types: ['none', 'basic', 'bearer', 'apiKey'], apiKey: { in: 'header', name: 'X-API-Key' } },
  connection: { fields: [] },
  queries: [{ id: 'items', label: 'Items', request: { path: '/items' } }],
};
