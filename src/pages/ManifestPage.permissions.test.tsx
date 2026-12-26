import React from 'react';
import { render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { hasPermission } from '@grafana/runtime';
import { ACTIONS } from '../shared/permissions';
import { Registry } from '../shared/registry';
import ManifestPage from './ManifestPage';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  hasPermission: jest.fn(),
  PluginPage: ({ actions, children }: { actions?: React.ReactNode; children?: React.ReactNode }) => (
    <div>
      <div data-testid="page-actions">{actions}</div>
      {children}
    </div>
  ),
}));

// The code editor (Monaco) doesn't run in jsdom; record whether it was made read-only instead.
jest.mock('./manifest/DefinitionTab', () => ({
  DefinitionTab: ({ readOnly }: { readOnly?: boolean }) => <div>{readOnly ? 'read-only editor' : 'editor'}</div>,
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
      draft: {
        manifest: { name: 'demo', description: 'Draft', queries: [{ id: 'items', request: { path: '/items' } }] },
        updatedAt: '2026-01-02T00:00:00Z',
      },
    },
  },
};

jest.mock('../shared/useRegistry', () => ({
  useRegistry: () => ({ registry, connections: [], loading: false, reload: jest.fn() }),
}));

const grant = (...actions: string[]) =>
  jest.mocked(hasPermission).mockImplementation((action: string) => actions.includes(action));

const renderAt = (name: string) =>
  render(
    <MemoryRouter initialEntries={[`/manifests/${name}`]}>
      <Routes>
        <Route path="/manifests/:name" element={<ManifestPage />} />
      </Routes>
    </MemoryRouter>
  );

const writeActions = [/save draft/i, /publish/i, /discard draft/i];

describe('ManifestPage permissions (UI-FR-11)', () => {
  it('lets registry writers edit, save, publish and discard', () => {
    grant(ACTIONS.editRegistry);
    renderAt('demo');
    expect(screen.getByText('editor')).toBeInTheDocument();
    for (const name of writeActions) {
      expect(screen.getByRole('button', { name })).toBeInTheDocument();
    }
    expect(screen.queryByText('Read-only access')).not.toBeInTheDocument();
  });

  it('shows a read-only editor without write actions to other users', () => {
    grant();
    renderAt('demo');
    expect(screen.getByText('read-only editor')).toBeInTheDocument();
    expect(screen.getByText('Read-only access')).toBeInTheDocument();
    for (const name of writeActions) {
      expect(screen.queryByRole('button', { name })).not.toBeInTheDocument();
    }
  });

  it('does not open the new manifest form without plugins:write', () => {
    grant();
    renderAt('new');
    expect(screen.getByText('Read-only access')).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
    expect(screen.queryByText(/editor/)).not.toBeInTheDocument();
  });
});
