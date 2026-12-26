import type { DataSourceJsonData } from '@grafana/data';
import type { DataQuery } from '@grafana/schema';
import type { AuthType } from '../shared/manifest';

export interface MyQuery extends DataQuery {
  queryId?: string;
  params?: Record<string, string | string[]>;
  /** Run the manifest's unpublished draft (manifest editor tests only). */
  draft?: boolean;
  /**
   * Set when dashboard variables are resolved: the params whose value used one. The backend skips
   * only their options check (MAN-FR-19).
   */
  variableParams?: string[];
}

/** Connection settings. `manifest` is the name of a manifest in the app's registry. */
export interface MyDataSourceOptions extends DataSourceJsonData {
  manifest?: string;
  /** Older builds stored "name@version". */
  manifestRef?: string;
  authType?: AuthType;
  username?: string;
  config?: Record<string, string>;
  /** Request timeout in seconds, 1–120; unset means 30 (HTTP-NFR-01). */
  timeout?: number;
  /** Response size limit in MiB, 1–20; unset means 20 (HTTP-NFR-02). */
  responseLimitMiB?: number;
  /** sql connections (SQL-FR-02): the database server, validated by pkg/sqlconn. */
  host?: string;
  /** Unset means the driver's default port. */
  port?: number;
  database?: string;
  tlsMode?: SqlTlsMode;
  /** Most rows a sql query returns, 1–1 000 000; unset means 100 000 (SQL-NFR-02). */
  rowLimit?: number;
}

/** verify-full (the default) checks the server certificate and host name; disable sends plain text. */
export type SqlTlsMode = 'verify-full' | 'disable';

/** Only sent to the backend. Secret connection fields use `config.<key>`. */
export interface MySecureJsonData {
  password?: string;
  token?: string;
  apiKey?: string;
  /** PEM blocks for a sql connection's TLS (SQL-FR-02). */
  tlsCACert?: string;
  tlsClientCert?: string;
  tlsClientKey?: string;
  [configKey: string]: string | undefined;
}
