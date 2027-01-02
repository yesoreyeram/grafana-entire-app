import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { DataSourceSettings } from '@grafana/data';
import { ConfigEditor } from './ConfigEditor';
import { Manifest } from '../../shared/manifest';
import { loadRegistry, Registry } from '../../shared/registry';
import { MyDataSourceOptions, MySecureJsonData } from '../types';

const manifest: Manifest = {
  name: 'demo',
  connection: {
    fields: [
      { key: 'tenant', label: 'Tenant', required: true },
      { key: 'region', label: 'Region', default: 'eu', required: true },
      { key: 'key', label: 'Signing key', type: 'secret', required: true },
      { key: 'note', label: 'Note' },
      { key: 'tier', label: 'Tier', type: 'select', options: ['free', 'pro'], default: 'free' },
    ],
  },
  queries: [{ id: 'items', request: { path: '/items' } }],
};

jest.mock('../../shared/registry', () => ({
  ...jest.requireActual('../../shared/registry'),
  loadRegistry: jest.fn(),
}));

/** A registry in which each given manifest is published once. */
const registryOf = (...manifests: Manifest[]): Registry => ({
  manifests: Object.fromEntries(
    manifests.map((m) => [
      m.name,
      {
        name: m.name,
        etag: 't1',
        history: [],
        current: { revision: 1, manifest: m, publishedAt: '2026-01-01T00:00:00Z' },
      },
    ])
  ),
});

beforeEach(() => {
  jest.mocked(loadRegistry).mockResolvedValue(registryOf(manifest));
});

const settings = (
  config: Record<string, string>,
  secureJsonFields: Record<string, boolean> = {}
): DataSourceSettings<MyDataSourceOptions, MySecureJsonData> =>
  ({
    jsonData: { manifest: 'demo', config },
    secureJsonFields,
    secureJsonData: {},
  }) as unknown as DataSourceSettings<MyDataSourceOptions, MySecureJsonData>;

// TextLink needs a router.
const renderEditor = (
  options: DataSourceSettings<MyDataSourceOptions, MySecureJsonData>,
  onOptionsChange = jest.fn()
) => {
  const { unmount } = render(
    <MemoryRouter>
      <ConfigEditor options={options} onOptionsChange={onOptionsChange} />
    </MemoryRouter>
  );
  return { onOptionsChange, unmount };
};

/** Settings of a connection that follows the given manifest, with any other jsonData. */
const following = (
  name: string,
  jsonData: Partial<MyDataSourceOptions> = {},
  extra: Partial<DataSourceSettings<MyDataSourceOptions, MySecureJsonData>> = {}
) =>
  ({
    jsonData: { manifest: name, ...jsonData },
    secureJsonFields: {},
    secureJsonData: {},
    ...extra,
  }) as unknown as DataSourceSettings<MyDataSourceOptions, MySecureJsonData>;

/** The last settings the editor passed to onOptionsChange. */
const lastChange = (onOptionsChange: jest.Mock) =>
  onOptionsChange.mock.calls[onOptionsChange.mock.calls.length - 1][0] as DataSourceSettings<
    MyDataSourceOptions,
    MySecureJsonData
  >;

describe('ConfigEditor required connection fields (MAN-FR-03)', () => {
  it('flags empty required fields, including secrets, but not ones with a default', async () => {
    renderEditor(settings({}));
    expect(await screen.findByText('Tenant is required')).toBeInTheDocument();
    expect(screen.getByText('Signing key is required')).toBeInTheDocument();
    expect(screen.queryByText('Region is required')).not.toBeInTheDocument();
    expect(screen.queryByText('Note is required')).not.toBeInTheDocument();
  });

  it('accepts a saved secret and a filled field', async () => {
    renderEditor(settings({ tenant: 'acme' }, { 'config.key': true }));
    expect(await screen.findByDisplayValue('acme')).toBeInTheDocument();
    expect(screen.queryByText(/is required/)).not.toBeInTheDocument();
  });
});

describe('ConfigEditor pickers (UI-NFR-06)', () => {
  it('names the followed manifest in a labelled combobox', async () => {
    renderEditor(settings({ tenant: 'acme' }));
    expect(await screen.findByRole('combobox', { name: 'Follows manifest' })).toHaveValue('demo');
  });

  it('shows a select connection field as a labelled combobox with its saved value or default', async () => {
    const { unmount } = renderEditor(settings({}));
    expect(await screen.findByRole('combobox', { name: 'Tier' })).toHaveValue('free');
    unmount();
    renderEditor(settings({ tier: 'pro' }));
    expect(await screen.findByRole('combobox', { name: 'Tier' })).toHaveValue('pro');
  });
});

describe('ConfigEditor manifest (UI-FR-08)', () => {
  it('warns when the registry cannot be read', async () => {
    jest.mocked(loadRegistry).mockRejectedValue(new Error('forbidden'));
    renderEditor(following('demo'));
    expect(
      await screen.findByText('Could not read the manifest registry. Is the Entire app enabled?')
    ).toBeInTheDocument();
  });

  it('asks for a manifest when the connection follows none', async () => {
    renderEditor(following(''));
    expect(await screen.findByText('Pick the manifest this connection follows.')).toBeInTheDocument();
  });

  it('warns when the followed manifest is not published', async () => {
    renderEditor(following('gone'));
    expect(await screen.findByText('Manifest "gone" is not published in the registry.')).toBeInTheDocument();
    expect(screen.queryByText('Authentication')).not.toBeInTheDocument();
  });

  it('reads the manifest name that older builds stored as name@version', async () => {
    renderEditor(following('', { manifestRef: 'demo@3' }));
    expect(await screen.findByRole('combobox', { name: 'Follows manifest' })).toHaveValue('demo');
    expect(screen.queryByText(/not published/)).not.toBeInTheDocument();
  });

  it('links to the followed manifest in the app', async () => {
    renderEditor(following('demo'));
    expect(await screen.findByRole('link', { name: /Entire app/ })).toHaveAttribute(
      'href',
      '/a/yesoreyeram-entire-app/manifests/demo'
    );
  });
});

describe('ConfigEditor connection URL (UI-FR-08, MAN-FR-02)', () => {
  const withUrl = (url: Manifest['url'], fields: Manifest['connection'] = undefined): Manifest => ({
    ...manifest,
    name: 'api',
    url,
    connection: fields,
  });

  it('asks for the URL when the manifest leaves it to the connection', async () => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(withUrl({ type: 'input', placeholder: 'https://x.test' })));
    const { onOptionsChange } = renderEditor(following('api'));
    const input = await screen.findByPlaceholderText('https://x.test');
    fireEvent.change(input, { target: { value: 'https://api.test' } });
    expect(lastChange(onOptionsChange).url).toBe('https://api.test');
    expect(screen.queryByText('Calls')).not.toBeInTheDocument();
  });

  it('shows the fixed URL of a static manifest instead of an input', async () => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(withUrl({ type: 'static', value: 'https://fixed.test' })));
    renderEditor(following('api'));
    expect(await screen.findByText('https://fixed.test')).toBeInTheDocument();
    expect(screen.getByText('The manifest sets this URL. Connections only differ in credentials.')).toBeInTheDocument();
    expect(screen.queryByPlaceholderText('https://api.example.com')).not.toBeInTheDocument();
  });

  it('builds a template URL from the connection fields and their defaults', async () => {
    jest
      .mocked(loadRegistry)
      .mockResolvedValue(
        registryOf(
          withUrl(
            { type: 'template', value: 'https://${config.tenant}.${config.region}.test' },
            { fields: [{ key: 'tenant' }, { key: 'region', default: 'eu' }] }
          )
        )
      );
    renderEditor(following('api', { config: { tenant: 'acme' } }));
    expect(await screen.findByText('https://acme.eu.test')).toBeInTheDocument();
  });

  it('stores a typed connection field in jsonData.config, keeping the others', async () => {
    const { onOptionsChange } = renderEditor(following('demo', { config: { region: 'us' } }));
    fireEvent.change(await screen.findByRole('textbox', { name: /^Tenant/ }), { target: { value: 'acme' } });
    expect(lastChange(onOptionsChange).jsonData.config).toEqual({ region: 'us', tenant: 'acme' });
  });
});

describe('ConfigEditor authentication (UI-FR-08, AUTH-FR-01..04)', () => {
  const withAuth = (auth: Manifest['auth']): Manifest => ({ ...manifest, name: 'api', connection: undefined, auth });

  it('offers no auth plus the types the manifest allows', async () => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(withAuth({ types: ['bearer', 'apiKey'] })));
    renderEditor(following('api'));
    expect(await screen.findByRole('radio', { name: 'No auth' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'Bearer token' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'API key' })).toBeInTheDocument();
    expect(screen.queryByRole('radio', { name: 'Basic auth' })).not.toBeInTheDocument();
  });

  it('stores the chosen auth type', async () => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(withAuth({ types: ['bearer'] })));
    const { onOptionsChange } = renderEditor(following('api'));
    fireEvent.click(await screen.findByRole('radio', { name: 'Bearer token' }));
    expect(lastChange(onOptionsChange).jsonData.authType).toBe('bearer');
  });

  it('asks basic auth for a username and a password kept in secureJsonData', async () => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(withAuth({ types: ['basic'] })));
    const { onOptionsChange } = renderEditor(following('api', { authType: 'basic' }));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Username' }), { target: { value: 'ann' } });
    expect(lastChange(onOptionsChange).jsonData.username).toBe('ann');
    fireEvent.change(document.querySelector('input[type="password"]')!, { target: { value: 's3cret' } });
    const saved = lastChange(onOptionsChange);
    expect(saved.secureJsonData).toEqual({ password: 's3cret' });
    expect(saved.jsonData).not.toHaveProperty('password');
  });

  it('describes where an API key is sent, defaulting the name by location', async () => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(withAuth({ types: ['apiKey'], apiKey: { in: 'query' } })));
    renderEditor(following('api', { authType: 'apiKey' }));
    expect(await screen.findByText('Sent as query parameter "api_key"')).toBeInTheDocument();
  });

  it('describes a bearer token and resets a saved one without revealing it', async () => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(withAuth({ types: ['bearer'] })));
    const { onOptionsChange } = renderEditor(
      following('api', { authType: 'bearer' }, { secureJsonFields: { token: true } } as never)
    );
    expect(await screen.findByText('Sent as "Authorization: Bearer <token>"')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
    const saved = lastChange(onOptionsChange);
    expect(saved.secureJsonFields).toEqual({ token: false });
    expect(saved.secureJsonData).toEqual({ token: '' });
  });

  it('shows the database settings instead of URL and auth for a sql manifest (SQL-FR-02)', async () => {
    jest
      .mocked(loadRegistry)
      .mockResolvedValue(
        registryOf({ ...manifest, name: 'db', kind: 'sql', driver: 'postgres', connection: undefined })
      );
    renderEditor(following('db'));
    expect(await screen.findByText('Database server')).toBeInTheDocument();
    expect(screen.queryByRole('radio', { name: 'No auth' })).not.toBeInTheDocument();
    expect(screen.queryByText('URL')).not.toBeInTheDocument();
  });
});

describe('ConfigEditor choosing a manifest (UI-FR-08)', () => {
  it('lists published manifests and stores the chosen name, dropping the old name@version', async () => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(manifest, { ...manifest, name: 'other' }));
    const { onOptionsChange } = renderEditor(following('', { manifestRef: 'demo@3' }));
    const picker = await screen.findByRole('combobox', { name: 'Follows manifest' });
    fireEvent.change(picker, { target: { value: 'oth' } });
    fireEvent.keyDown(picker, { key: 'Enter' });
    expect(lastChange(onOptionsChange).jsonData).toEqual({ manifest: 'other', manifestRef: undefined });
  });
});

describe('ConfigEditor select connection field (MAN-FR-03)', () => {
  it('stores the picked option in jsonData.config', async () => {
    const { onOptionsChange } = renderEditor(following('demo', { config: { tenant: 'acme' } }));
    const tier = await screen.findByRole('combobox', { name: 'Tier' });
    fireEvent.change(tier, { target: { value: 'pr' } });
    fireEvent.keyDown(tier, { key: 'Enter' });
    expect(lastChange(onOptionsChange).jsonData.config).toEqual({ tenant: 'acme', tier: 'pro' });
  });
});

describe('ConfigEditor connection field values (MAN-FR-19)', () => {
  const typed: Manifest = {
    name: 'demo',
    connection: {
      fields: [
        { key: 'region', label: 'Region', type: 'select', options: ['eu', 'us'] },
        { key: 'pageSize', label: 'Page size', type: 'number' },
      ],
    },
    queries: [{ id: 'items', request: { path: '/items' } }],
  };

  beforeEach(() => {
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(typed));
  });

  it('flags a saved option the manifest no longer offers and a saved value that is not a number', async () => {
    renderEditor(settings({ region: 'apac', pageSize: 'many' }));
    expect(
      await screen.findByText('Region: "apac" is no longer one of the options; choose another')
    ).toBeInTheDocument();
    expect(screen.getByText('Page size must be a number')).toBeInTheDocument();
  });

  it('accepts values that fit their field', async () => {
    renderEditor(settings({ region: 'us', pageSize: '50' }));
    expect(await screen.findByDisplayValue('50')).toBeInTheDocument();
    expect(screen.queryByText(/must be a number|no longer one of the options/)).not.toBeInTheDocument();
  });
});

describe('ConfigEditor readable secret values (AUTH-FR-17)', () => {
  it('drops a readable value under a secret key and names the field, not the value', async () => {
    const { onOptionsChange } = renderEditor(settings({ tenant: 'acme', key: 'leaked-value' }, { 'config.key': true }));
    expect(await screen.findByText('Readable secret values removed')).toBeInTheDocument();
    expect(screen.getByText(/Signing key had a value stored where anyone/)).toBeInTheDocument();
    expect(screen.queryByText(/leaked-value/)).not.toBeInTheDocument();
    expect(onOptionsChange).toHaveBeenCalledTimes(1);
    const saved = lastChange(onOptionsChange);
    expect(saved.jsonData.config).toEqual({ tenant: 'acme' });
    expect(saved.secureJsonData).toEqual({});
    expect(saved.secureJsonFields).toEqual({ 'config.key': true });
  });

  it('keeps the warning once the cleaned settings come back, and changes them only once', async () => {
    const onChange = jest.fn();
    function Stateful() {
      const [options, setOptions] = React.useState(settings({ tenant: 'acme', key: 'leaked-value' }));
      return (
        <ConfigEditor
          options={options}
          onOptionsChange={(o) => {
            onChange(o);
            setOptions(o);
          }}
        />
      );
    }
    render(
      <MemoryRouter>
        <Stateful />
      </MemoryRouter>
    );
    expect(await screen.findByText('Readable secret values removed')).toBeInTheDocument();
    expect(await screen.findByDisplayValue('acme')).toBeInTheDocument();
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(lastChange(onChange).jsonData.config).toEqual({ tenant: 'acme' });
    expect(screen.getByText('Readable secret values removed')).toBeInTheDocument();
  });

  it('names every field whose value it removed', async () => {
    const two: Manifest = {
      ...manifest,
      connection: { fields: [...(manifest.connection?.fields ?? []), { key: 'pin', label: 'PIN', type: 'secret' }] },
    };
    jest.mocked(loadRegistry).mockResolvedValue(registryOf(two));
    renderEditor(settings({ key: 'a', pin: 'b' }));
    expect(await screen.findByText(/Signing key, PIN had values stored/)).toBeInTheDocument();
  });

  it('changes nothing when no secret field has a readable value', async () => {
    const { onOptionsChange } = renderEditor(settings({ tenant: 'acme' }));
    expect(await screen.findByDisplayValue('acme')).toBeInTheDocument();
    expect(onOptionsChange).not.toHaveBeenCalled();
    expect(screen.queryByText('Readable secret values removed')).not.toBeInTheDocument();
  });
});
