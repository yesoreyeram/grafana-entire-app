import React from 'react';
import { render, screen } from '@testing-library/react';
import { hasPermission } from '@grafana/runtime';
import { ACTIONS } from '../shared/permissions';
import { Registry } from '../shared/registry';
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
let state: { registry: Registry };

jest.mock('../shared/useRegistry', () => ({
  useRegistry: () => ({ ...state, connections: [], loading: false, reload: jest.fn() }),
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

  it('still lists manifests for read-only users', () => {
    state = { registry };
    grant();
    render(<ManifestsPage />);
    expect(screen.getByRole('heading', { name: 'demo' })).toBeInTheDocument();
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
});
