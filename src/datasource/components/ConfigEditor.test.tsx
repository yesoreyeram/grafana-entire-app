import React from 'react';
import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { DataSourceSettings } from '@grafana/data';
import { ConfigEditor } from './ConfigEditor';
import { Manifest } from '../../shared/manifest';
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
  loadRegistry: () =>
    Promise.resolve({
      manifests: {
        demo: {
          name: 'demo',
          history: [],
          current: { revision: 1, manifest, publishedAt: '2026-01-01T00:00:00Z' },
        },
      },
    }),
}));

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
const renderEditor = (options: DataSourceSettings<MyDataSourceOptions, MySecureJsonData>) =>
  render(
    <MemoryRouter>
      <ConfigEditor options={options} onOptionsChange={jest.fn()} />
    </MemoryRouter>
  );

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
