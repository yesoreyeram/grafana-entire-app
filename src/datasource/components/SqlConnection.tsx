import React from 'react';
import { DataSourceSettings } from '@grafana/data';
import { Alert, Field, FieldSet, Input, RadioButtonGroup, SecretInput, SecretTextArea } from '@grafana/ui';
import { SqlDriver } from '../../shared/manifest';
import { MyDataSourceOptions, MySecureJsonData, SqlTlsMode } from '../types';
import { requiredProps, settingsUpdaters } from './settingsUpdaters';

/** Each driver's standard port, as defaultPorts in pkg/sqlconn/endpoint.go. */
export const SQL_DEFAULT_PORTS: Record<SqlDriver, number> = {
  postgres: 5432,
  mysql: 3306,
  mssql: 1433,
  clickhouse: 9000,
};

/** Drivers that need a database name; the others use the user's default database (pkg/sqlconn). */
const DATABASE_REQUIRED: Record<SqlDriver, boolean> = {
  postgres: true,
  mysql: true,
  mssql: false,
  clickhouse: false,
};

const TLS_OPTIONS: Array<{ label: string; value: SqlTlsMode; description: string }> = [
  { label: 'Verify', value: 'verify-full', description: 'Encrypt and verify the server certificate and host name' },
  { label: 'Disable', value: 'disable', description: 'Send everything, the password included, unencrypted' },
];

/** Returns why a port is invalid, or undefined when it is unset or a whole number from 1 to 65535. */
export function portError(port: number | undefined): string | undefined {
  if (port === undefined) {
    return undefined;
  }
  return Number.isInteger(port) && port >= 1 && port <= 65535 ? undefined : 'Enter a whole number from 1 to 65535';
}

interface Props {
  driver: SqlDriver;
  options: DataSourceSettings<MyDataSourceOptions, MySecureJsonData>;
  onOptionsChange: (options: DataSourceSettings<MyDataSourceOptions, MySecureJsonData>) => void;
}

/**
 * The database server, credentials and TLS of a sql connection (SQL-FR-02). The backend validates
 * the same settings on Save & test (pkg/sqlconn); this form flags what it can check without the server.
 */
export function SqlConnection({ driver, options, onOptionsChange }: Props) {
  const { jsonData, secureJsonFields, secureJsonData } = options;
  const { setJsonData, setSecret, resetSecret } = settingsUpdaters(options, onOptionsChange);
  const tlsMode = jsonData.tlsMode ?? 'verify-full';
  const port = portError(jsonData.port);
  const pemKeys = ['tlsCACert', 'tlsClientCert', 'tlsClientKey'] as const;
  const hasPem = pemKeys.some((k) => secureJsonFields[k] || secureJsonData?.[k]);

  const textField = (key: 'host' | 'database' | 'username', label: string, description: string, required: boolean) => (
    <Field label={label} description={description} {...requiredProps(label, required, !jsonData[key])}>
      <Input
        id={`entire-sql-${key}`}
        data-testid={`entire-sql-${key}`}
        width={40}
        value={jsonData[key] ?? ''}
        onChange={(e) => setJsonData({ [key]: e.currentTarget.value })}
      />
    </Field>
  );

  const pemField = (key: 'tlsCACert' | 'tlsClientCert' | 'tlsClientKey', label: string, description: string) => (
    <Field label={label} description={description}>
      <SecretTextArea
        id={`entire-sql-${key}`}
        data-testid={`entire-sql-${key}`}
        rows={5}
        cols={60}
        placeholder="-----BEGIN ..."
        isConfigured={!!secureJsonFields[key]}
        value={secureJsonData?.[key] ?? ''}
        onChange={(e) => setSecret(key, e.currentTarget.value)}
        onReset={() => resetSecret(key)}
      />
    </Field>
  );

  return (
    <>
      <FieldSet label="Database server">
        {textField('host', 'Host', 'Name or IP address of the database server, without a port or scheme', true)}
        <Field label="Port" description="Empty uses the driver's standard port" invalid={!!port} error={port}>
          <Input
            id="entire-sql-port"
            data-testid="entire-sql-port"
            width={20}
            type="number"
            min={1}
            max={65535}
            step={1}
            placeholder={String(SQL_DEFAULT_PORTS[driver])}
            value={jsonData.port ?? ''}
            onChange={(e) => {
              const text = e.currentTarget.value.trim();
              setJsonData({ port: text === '' ? undefined : Number(text) });
            }}
          />
        </Field>
        {textField(
          'database',
          'Database',
          DATABASE_REQUIRED[driver] ? 'The database to query' : "Empty uses the user's default database",
          DATABASE_REQUIRED[driver]
        )}
      </FieldSet>

      <FieldSet label="Authentication">
        {textField('username', 'Username', 'Use a database user that can only read', true)}
        <Field label="Password">
          <SecretInput
            id="entire-sql-password"
            width={40}
            isConfigured={!!secureJsonFields.password}
            value={secureJsonData?.password ?? ''}
            onChange={(e) => setSecret('password', e.currentTarget.value)}
            onReset={() => resetSecret('password')}
          />
        </Field>
      </FieldSet>

      <FieldSet label="TLS">
        <Field label="Mode">
          <RadioButtonGroup<SqlTlsMode>
            options={TLS_OPTIONS}
            value={tlsMode}
            onChange={(v) => setJsonData({ tlsMode: v })}
          />
        </Field>
        {tlsMode === 'disable' && (
          <Alert severity="warning" title="TLS is off">
            Queries, results and the password travel unencrypted. Use this only for databases on a trusted local
            network.
          </Alert>
        )}
        {tlsMode === 'disable' && hasPem && (
          <Alert severity="error" title="Certificates are set while TLS is off">
            Reset the certificates below or choose Verify; Save &amp; test refuses this combination.
          </Alert>
        )}
        {(tlsMode !== 'disable' || hasPem) && (
          <>
            {pemField('tlsCACert', 'CA certificate', 'PEM. Empty trusts the system certificate authorities')}
            {pemField('tlsClientCert', 'Client certificate', 'PEM. Only for servers that require client certificates')}
            {pemField('tlsClientKey', 'Client key', 'PEM. Set together with the client certificate')}
          </>
        )}
      </FieldSet>
    </>
  );
}
