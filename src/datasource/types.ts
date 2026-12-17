import type { DataSourceJsonData } from '@grafana/data';
import type { DataQuery } from '@grafana/schema';
import type { AuthType } from '../shared/manifest';

export interface MyQuery extends DataQuery {
  queryId?: string;
  params?: Record<string, string | string[]>;
}

/** Connection settings. `manifestRef` ("name@version") points at a version in the app's registry. */
export interface MyDataSourceOptions extends DataSourceJsonData {
  manifestRef?: string;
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
