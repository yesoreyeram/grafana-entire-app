import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { hasPermission } from '@grafana/runtime';
import { Connection, deleteManifest, discardDraft, Registry, RegistryConflictError } from '../shared/registry';
import ManifestPage, { failureMessage } from './ManifestPage';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  hasPermission: jest.fn(() => true),
  PluginPage: ({ actions, children }: { actions?: React.ReactNode; children?: React.ReactNode }) => (
    <div>
      <div data-testid="page-actions">{actions}</div>
      {children}
    </div>
  ),
}));

jest.mock('./manifest/DefinitionTab', () => ({ DefinitionTab: () => <div>editor</div> }));

jest.mock('../shared/registry', () => ({
  ...jest.requireActual('../shared/registry'),
  deleteManifest: jest.fn(),
  discardDraft: jest.fn(),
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

let connections: Connection[] = [];
const reload = jest.fn();
jest.mock('../shared/useRegistry', () => ({
  useRegistry: () => ({ registry, connections, loading: false, reload }),
}));

const renderPage = () =>
  render(
    <MemoryRouter initialEntries={['/manifests/demo']}>
      <Routes>
        <Route path="/manifests/:name" element={<ManifestPage />} />
        <Route path="*" element={<div>other page</div>} />
      </Routes>
    </MemoryRouter>
  );

const openDelete = () => {
  fireEvent.click(screen.getByRole('tab', { name: /history/i }));
  fireEvent.click(screen.getByRole('button', { name: /delete manifest/i }));
};

beforeEach(() => {
  jest.mocked(hasPermission).mockReturnValue(true);
  jest.mocked(deleteManifest).mockReset().mockResolvedValue(registry);
  jest.mocked(discardDraft).mockReset();
  reload.mockReset();
  connections = [];
});

describe('deleting a manifest (REG-FR-06)', () => {
  it('deletes an unused manifest after a plain confirm, sending the tag it read', async () => {
    renderPage();
    openDelete();
    expect(screen.getByText(/no connections use it/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /^delete$/i }));
    await waitFor(() => expect(deleteManifest).toHaveBeenCalledWith('demo', 'e1', { force: false }));
  });

  it('lists the connections that use it and asks for the name before a forced delete', async () => {
    connections = [{ uid: 'a', name: 'Prod API', manifest: 'demo' }];
    renderPage();
    openDelete();
    expect(screen.getByTestId('delete-manifest-connections')).toHaveTextContent('Prod API');
    const confirm = screen.getByRole('button', { name: /delete anyway/i });
    expect(confirm).toBeDisabled();
    fireEvent.change(screen.getByPlaceholderText(/type "demo" to confirm/i), { target: { value: 'demo' } });
    expect(confirm).toBeEnabled();
    fireEvent.click(confirm);
    await waitFor(() => expect(deleteManifest).toHaveBeenCalledWith('demo', 'e1', { force: true }));
  });

  it('shows why a delete was refused and reloads', async () => {
    jest.mocked(deleteManifest).mockRejectedValue(new Error('Manifest "demo" is used by 1 connection: New one.'));
    renderPage();
    openDelete();
    fireEvent.click(screen.getByRole('button', { name: /^delete$/i }));
    expect(await screen.findByText(/used by 1 connection: New one/)).toBeInTheDocument();
    await waitFor(() => expect(reload).toHaveBeenCalled());
  });
});

describe('concurrent edits (REG-FR-07)', () => {
  it('offers to load the latest version when another writer won', async () => {
    jest.mocked(discardDraft).mockRejectedValue(new RegistryConflictError('demo', true));
    renderPage();
    fireEvent.click(screen.getByRole('button', { name: /discard draft/i }));
    expect(discardDraft).toHaveBeenCalledWith('demo', 'e1');
    expect(await screen.findByText(/changed by someone else/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /load latest version/i }));
    await waitFor(() => expect(reload).toHaveBeenCalled());
    expect(screen.queryByText(/changed by someone else/i)).not.toBeInTheDocument();
  });
});

describe('failureMessage', () => {
  it.each([
    [new RegistryConflictError('demo', true), true, /your edits stay in the editor/],
    [new RegistryConflictError('demo', false), false, /deleted by someone else/],
    [{ data: { message: 'Forbidden' } }, undefined, /^Forbidden$/],
    [new Error('boom'), undefined, /boom/],
  ])('%#', (err, conflict, text) => {
    const m = failureMessage(err);
    expect(m.severity).toBe('error');
    expect(m.conflict).toBe(conflict);
    expect(m.text).toMatch(text);
  });
});
