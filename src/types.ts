import type { DataSourceJsonData } from '@grafana/data';
import type { DataQuery } from '@grafana/schema';

// ---------- Manifest (mirrors pkg/manifest/manifest.go) ----------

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
    fields?: Array<{ name: string; path: string; type?: 'string' | 'number' | 'time' | 'boolean' }>;
  };
}

export type AuthType = 'none' | 'basic' | 'apiKey';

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
    return { error: 'No manifest yet. Paste one or load the sample.' };
  }
  try {
    const manifest = JSON.parse(text) as Manifest;
    if (!Array.isArray(manifest.queries) || manifest.queries.length === 0) {
      return { manifest, error: 'The manifest needs at least one entry in "queries".' };
    }
    return { manifest };
  } catch (e) {
    return { error: `Manifest is not valid JSON: ${(e as Error).message}` };
  }
}

// ---------- Query and settings ----------

export interface MyQuery extends DataQuery {
  queryId?: string;
  params?: Record<string, string | string[]>;
}

export interface MyDataSourceOptions extends DataSourceJsonData {
  manifest?: string;
  authType?: AuthType;
  username?: string;
  config?: Record<string, string>;
}

/** Values that are only sent to the backend. Secret connection fields use `config.<key>`. */
export interface MySecureJsonData {
  password?: string;
  apiKey?: string;
  [configKey: string]: string | undefined;
}

// ---------- Sample manifest: JSONPlaceholder, a free public test API ----------

export const SAMPLE_MANIFEST: Manifest = {
  name: 'jsonplaceholder',
  description: 'Users, posts and todos from https://jsonplaceholder.typicode.com',
  auth: { types: ['none', 'basic', 'apiKey'], apiKey: { in: 'header', name: 'X-API-Key' } },
  connection: {
    fields: [
      {
        key: 'pageSize',
        label: 'Page size',
        type: 'select',
        options: ['10', '50', '100'],
        default: '10',
        description: 'Maximum rows per query',
      },
    ],
  },
  health: { path: '/users/1' },
  queries: [
    {
      id: 'users',
      label: 'Users',
      request: { path: '/users' },
      frame: {
        fields: [
          { name: 'id', path: '$.id', type: 'number' },
          { name: 'name', path: '$.name' },
          { name: 'email', path: '$.email' },
          { name: 'city', path: '$.address.city' },
          { name: 'company', path: '$.company.name' },
        ],
      },
    },
    {
      id: 'posts',
      label: 'Posts by user',
      params: [{ key: 'userId', label: 'User ID', type: 'string', placeholder: '1', default: '1' }],
      request: { path: '/posts', query: { userId: '${userId}', _limit: '${config.pageSize}' } },
    },
    {
      id: 'todos',
      label: 'Todos',
      params: [
        { key: 'completed', label: 'Completed', type: 'select', options: ['true', 'false'] },
        { key: 'userId', label: 'User IDs', type: 'multiselect', options: ['1', '2', '3', '4', '5'] },
      ],
      request: {
        path: '/todos',
        query: { completed: '${completed}', userId: '${userId}', _limit: '${config.pageSize}' },
      },
    },
  ],
};
