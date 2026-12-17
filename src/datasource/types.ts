import type { DataSourceJsonData } from '@grafana/data';
import type { DataQuery } from '@grafana/schema';
import type { AuthType } from '../shared/manifest';

export interface MyQuery extends DataQuery {
  queryId?: string;
  params?: Record<string, string | string[]>;
}

/**
 * Connection settings. `manifestRef` points at a registry version; `manifest` is the
 * read-only copy of that version written by the app (the runtime cache).
 */
export interface MyDataSourceOptions extends DataSourceJsonData {
  manifestRef?: string;
  manifest?: string;
  authType?: AuthType;
  username?: string;
  config?: Record<string, string>;
}

/** Only sent to the backend. Secret connection fields use `config.<key>`. */
export interface MySecureJsonData {
  password?: string;
  token?: string;
  apiKey?: string;
  [configKey: string]: string | undefined;
}
