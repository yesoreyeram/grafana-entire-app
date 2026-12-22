import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { DataSourceSettings } from '@grafana/data';
import { ConfigEditor } from './ConfigEditor';
import { portError, SqlConnection } from './SqlConnection';
import { Manifest } from '../../shared/manifest';
import { MyDataSourceOptions, MySecureJsonData } from '../types';

type Options = DataSourceSettings<MyDataSourceOptions, MySecureJsonData>;

const sqlManifest: Manifest = {
  schemaVersion: 1,
  kind: 'sql',
  driver: 'postgres',
  name: 'shop',
  connection: { fields: [{ key: 'schema', label: 'Schema' }] },
  queries: [{ id: 'orders', sql: 'SELECT 1' }],
};

jest.mock('../../shared/registry', () => ({
  ...jest.requireActual('../../shared/registry'),
  loadRegistry: () =>
    Promise.resolve({
      manifests: {
        shop: {
          name: 'shop',
          history: [],
          current: { revision: 1, manifest: sqlManifest, publishedAt: '2026-01-01T00:00:00Z' },
        },
      },
    }),
}));

const options = (
  jsonData: Partial<MyDataSourceOptions> = {},
  secureJsonFields: Record<string, boolean> = {}
): Options =>
  ({
    jsonData: { manifest: 'shop', ...jsonData },
    secureJsonFields,
    secureJsonData: {},
  }) as unknown as Options;

describe('portError', () => {
  it.each([
    [undefined, undefined],
    [5432, undefined],
    [1, undefined],
    [65535, undefined],
    [0, 'Enter a whole number from 1 to 65535'],
    [65536, 'Enter a whole number from 1 to 65535'],
    [54.5, 'Enter a whole number from 1 to 65535'],
  ])('port %p → %p', (port, want) => {
    expect(portError(port)).toBe(want);
  });
});

describe('SqlConnection (SQL-FR-02)', () => {
  it('flags the required settings and shows the driver default port', () => {
    render(<SqlConnection driver="postgres" options={options()} onOptionsChange={jest.fn()} />);
    expect(screen.getByText('Host is required')).toBeInTheDocument();
    expect(screen.getByText('Database is required')).toBeInTheDocument();
    expect(screen.getByText('Username is required')).toBeInTheDocument();
    expect(screen.getByTestId('entire-sql-port')).toHaveAttribute('placeholder', '5432');
  });

  it('lets mssql and clickhouse leave the database empty', () => {
    render(<SqlConnection driver="clickhouse" options={options()} onOptionsChange={jest.fn()} />);
    expect(screen.queryByText('Database is required')).not.toBeInTheDocument();
  });

  it('shows the ClickHouse secure port with TLS and the plain port without it (SQL-FR-14)', () => {
    const { rerender } = render(<SqlConnection driver="clickhouse" options={options()} onOptionsChange={jest.fn()} />);
    expect(screen.getByTestId('entire-sql-port')).toHaveAttribute('placeholder', '9440');

    rerender(
      <SqlConnection driver="clickhouse" options={options({ tlsMode: 'disable' })} onOptionsChange={jest.fn()} />
    );
    expect(screen.getByTestId('entire-sql-port')).toHaveAttribute('placeholder', '9000');
  });

  it('writes host to jsonData and the port as a number', () => {
    const onChange = jest.fn();
    render(<SqlConnection driver="postgres" options={options()} onOptionsChange={onChange} />);
    fireEvent.change(screen.getByTestId('entire-sql-host'), { target: { value: 'db.internal' } });
    expect(onChange.mock.calls[0][0].jsonData.host).toBe('db.internal');
    fireEvent.change(screen.getByTestId('entire-sql-port'), { target: { value: '6432' } });
    expect(onChange.mock.calls[1][0].jsonData.port).toBe(6432);
  });

  it('keeps the TLS certificates in secureJsonData', () => {
    const onChange = jest.fn();
    render(<SqlConnection driver="postgres" options={options()} onOptionsChange={onChange} />);
    fireEvent.change(screen.getByTestId('entire-sql-tlsClientKey'), { target: { value: 'PEM' } });
    const next: Options = onChange.mock.calls[0][0];
    expect(next.secureJsonData?.tlsClientKey).toBe('PEM');
    expect(JSON.stringify(next.jsonData)).not.toContain('PEM');
  });

  it('verifies TLS by default and warns when it is disabled', () => {
    const { rerender } = render(<SqlConnection driver="postgres" options={options()} onOptionsChange={jest.fn()} />);
    expect(screen.getByTestId('entire-sql-tlsCACert')).toBeInTheDocument();
    expect(screen.queryByText('TLS is off')).not.toBeInTheDocument();

    rerender(<SqlConnection driver="postgres" options={options({ tlsMode: 'disable' })} onOptionsChange={jest.fn()} />);
    expect(screen.getByText('TLS is off')).toBeInTheDocument();
    expect(screen.queryByTestId('entire-sql-tlsCACert')).not.toBeInTheDocument();
  });

  it('shows saved certificates with an error when TLS is disabled, so they can be reset', () => {
    render(
      <SqlConnection
        driver="postgres"
        options={options({ tlsMode: 'disable' }, { tlsCACert: true })}
        onOptionsChange={jest.fn()}
      />
    );
    expect(screen.getByText('Certificates are set while TLS is off')).toBeInTheDocument();
    expect(screen.getByTestId('entire-sql-tlsCACert')).toBeInTheDocument();
  });
});

describe('ConfigEditor with a sql manifest', () => {
  it('shows the database settings and manifest fields instead of the HTTP sections', async () => {
    render(
      <MemoryRouter>
        <ConfigEditor options={options({ host: 'db.internal' })} onOptionsChange={jest.fn()} />
      </MemoryRouter>
    );
    expect(await screen.findByText('Database server')).toBeInTheDocument();
    expect(screen.getByDisplayValue('db.internal')).toBeInTheDocument();
    expect(screen.getByText('Connection fields')).toBeInTheDocument();
    expect(screen.getByText('Schema')).toBeInTheDocument();
    expect(screen.queryByText('Auth type')).not.toBeInTheDocument();
    expect(screen.getByText('Row limit')).toBeInTheDocument();
    expect(screen.queryByText('Response size limit')).not.toBeInTheDocument();
    expect(screen.queryByText('URL')).not.toBeInTheDocument();
  });
});
