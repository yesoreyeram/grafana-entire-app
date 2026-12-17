import type { DataSourceJsonData } from '@grafana/data';
import type { DataQuery } from '@grafana/schema';
import type { AuthType } from '../shared/manifest';

export interface MyQuery extends DataQuery {
  queryId?: string;
  params?: Record<string, string | string[]>;
  /** Run the manifest's unpublished draft (manifest editor tests only). */
  draft?: boolean;
}

/** Connection settings. `manifest` is the name of a manifest in the app's registry. */
export interface MyDataSourceOptions extends DataSourceJsonData {
  manifest?: string;
  /** Older builds stored "name@version". */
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
