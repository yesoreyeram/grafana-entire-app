import React from 'react';
import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { hasPermission } from '@grafana/runtime';
import { ACTIONS } from '../shared/permissions';
import { Connection, Registry } from '../shared/registry';
import ManifestsPage from './ManifestsPage';
import ConnectionsPage from './ConnectionsPage';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  hasPermission: jest.fn(),
  PluginPage: ({ actions, children }: { actions?: React.ReactNode; children: React.ReactNode }) => (
    <div>
      <div data-testid="page-actions">{actions}</div>
      {children}
    </div>
  ),
}));

const registry: Registry = {
  manifests: {
    demo: {
      name: 'demo',
      etag: 'e1',
      history: [],
      current: {
        revision: 1,
        manifest: { name: 'demo', queries: [{ id: 'items', request: { path: '/items' } }] },
        publishedAt: '2026-01-01T00:00:00Z',
      },
    },
  },
};
const empty: Registry = { manifests: {} };
const withSql: Registry = {
  manifests: {
    ...registry.manifests,
    shop: {
      name: 'shop',
      etag: 'e2',
      history: [],
      current: {
        revision: 1,
        manifest: { name: 'shop', kind: 'sql', driver: 'postgres', queries: [{ id: 'orders', sql: 'SELECT 1' }] },
        publishedAt: '2026-01-01T00:00:00Z',
      },
    },
  },
};
let state: { registry: Registry; connections?: Connection[]; registryError?: string; connectionsError?: string };

jest.mock('../shared/useRegistry', () => ({
  useRegistry: () => ({ connections: [], ...state, loading: false, reload: jest.fn() }),
}));

const grant = (...actions: string[]) =>
  jest.mocked(hasPermission).mockImplementation((action: string) => actions.includes(action));

describe('ManifestsPage (UI-FR-11)', () => {
  it('offers New manifest and Add samples to registry writers', () => {
    state = { registry };
    grant(ACTIONS.editRegistry);
    render(<ManifestsPage />);
    expect(screen.getByRole('link', { name: /new manifest/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /add samples/i })).toBeInTheDocument();
    expect(screen.queryByText('Read-only access')).not.toBeInTheDocument();
  });

  it.each([
    ['with manifests', registry],
    ['without manifests', empty],
  ])('is read-only without plugins:write, %s', (_label, r) => {
    state = { registry: r };
    grant();
    render(<ManifestsPage />);
    expect(screen.getByText('Read-only access')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /new manifest/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /add samples/i })).not.toBeInTheDocument();
  });

  it('shows the database of a sql manifest instead of URL mode and auth types (UI-FR-14)', () => {
    state = { registry: withSql };
    grant();
    render(<ManifestsPage />);
    const shop = screen.getByRole('heading', { name: 'shop' }).closest('a, div') as HTMLElement;
    expect(within(shop.parentElement!).getByText('PostgreSQL')).toBeInTheDocument();
    expect(screen.getAllByText('URL per connection')).toHaveLength(1);
    expect(screen.getAllByText('none')).toHaveLength(1);
  });

  it('still lists manifests for read-only users', () => {
    state = { registry };
    grant();
    render(<ManifestsPage />);
    expect(screen.getByRole('heading', { name: 'demo' })).toBeInTheDocument();
  });
});

describe('when the connections could not be loaded (UI-FR-17)', () => {
  it('lists the manifests without claiming that nothing uses them', () => {
    state = { registry, connectionsError: 'Forbidden' };
    grant();
    render(<ManifestsPage />);
    expect(screen.getByText('Forbidden')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'demo' })).toBeInTheDocument();
    expect(screen.getByText('connections').parentElement).toHaveTextContent('—');
  });

  it('does not say there are no connections yet', () => {
    state = { registry, connectionsError: 'Forbidden' };
    grant(ACTIONS.createConnection);
    render(<ConnectionsPage />);
    expect(screen.getByText('Forbidden')).toBeInTheDocument();
    expect(screen.queryByText('No connections yet')).not.toBeInTheDocument();
  });
});

describe('ConnectionsPage (UI-FR-11)', () => {
  it.each([
    ['can', [ACTIONS.createConnection], 2],
    ['cannot', [], 0],
  ])('users who %s create datasources see %p New connection buttons', (_label, actions, want) => {
    state = { registry };
    grant(...actions);
    render(<ConnectionsPage />);
    expect(screen.queryAllByRole('button', { name: /new connection/i })).toHaveLength(want);
  });

  it('shows the database and user of sql connections, the URL and auth of http ones (UI-FR-14)', () => {
    state = {
      registry: withSql,
      connections: [
        {
          uid: 'a',
          name: 'Orders DB',
          manifest: 'shop',
          sql: { host: 'db.internal', database: 'shop', username: 'reader' },
        },
        { uid: 'b', name: 'Items API', manifest: 'demo', url: 'https://api.example.com', authType: 'bearer' },
      ],
    };
    grant();
    render(
      <MemoryRouter>
        <ConnectionsPage />
      </MemoryRouter>
    );
    const sqlRow = screen.getByRole('row', { name: /Orders DB/ });
    expect(within(sqlRow).getByText('db.internal:5432/shop')).toBeInTheDocument();
    expect(within(sqlRow).getByText('User reader')).toBeInTheDocument();
    const httpRow = screen.getByRole('row', { name: /Items API/ });
    expect(within(httpRow).getByText('https://api.example.com')).toBeInTheDocument();
    expect(within(httpRow).getByText('Bearer token')).toBeInTheDocument();
  });

  it('filters connections by manifest with a labelled combobox (UI-NFR-06)', () => {
    state = { registry, connections: [{ uid: 'b', name: 'Items API', manifest: 'demo' }] };
    grant();
    render(
      <MemoryRouter>
        <ConnectionsPage />
      </MemoryRouter>
    );
    const filter = screen.getByRole('combobox', { name: 'Filter by manifest' });
    expect(filter).toHaveAttribute('placeholder', 'All manifests');
    expect(screen.getByRole('textbox', { name: 'Search connections' })).toBeInTheDocument();
  });
});
