import React from 'react';
import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { Manifest } from '../../shared/manifest';
import { Connection, RegistryEntry } from '../../shared/registry';
import { ConnectionsTab } from './ConnectionsTab';
import { HistoryTab } from './HistoryTab';
import { PreviewTab } from './PreviewTab';
import { TestTab } from './TestTab';

const manifest: Manifest = { name: 'demo', queries: [{ id: 'items', request: { path: '/items' } }] };
const revision = (revision: number) => ({ revision, manifest, publishedAt: '2026-01-01T00:00:00Z' });
const entry: RegistryEntry = { name: 'demo', etag: 'e1', current: revision(2), history: [revision(1)] };
const connection: Connection = { uid: 'c1', name: 'Demo prod', manifest: 'demo' };
// Connection names are links, which need a router.
const renderInRouter = (ui: React.ReactElement) => render(<MemoryRouter>{ui}</MemoryRouter>);

describe('HistoryTab (UI-FR-11)', () => {
  it('offers restore and delete to editors', () => {
    render(<HistoryTab entry={entry} onRestore={jest.fn()} onDelete={jest.fn()} />);
    expect(screen.getByRole('button', { name: /load into editor/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /restore/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /delete manifest/i })).toBeInTheDocument();
  });

  it('lists revisions without actions for read-only users', () => {
    render(<HistoryTab entry={entry} />);
    expect(screen.getByText('rev 2')).toBeInTheDocument();
    expect(screen.getByText('rev 1')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});

describe('ConnectionsTab (UI-FR-11)', () => {
  it.each([
    ['with connections', [connection]],
    ['without connections', []],
  ])('offers New connection to users who can create one, %s', (_label, connections) => {
    renderInRouter(<ConnectionsTab manifest={manifest} connections={connections} onNew={jest.fn()} />);
    expect(screen.getByRole('button', { name: /new connection/i })).toBeInTheDocument();
  });

  it.each([
    ['with connections', [connection]],
    ['without connections', []],
  ])('hides New connection from users who cannot create one, %s', (_label, connections) => {
    renderInRouter(<ConnectionsTab manifest={manifest} connections={connections} />);
    expect(screen.queryByRole('button', { name: /new connection/i })).not.toBeInTheDocument();
  });

  it('tells read-only users who can create a connection', () => {
    renderInRouter(<ConnectionsTab manifest={manifest} connections={[]} />);
    expect(screen.getByText(/ask an administrator/i)).toBeInTheDocument();
  });
});

describe('TestTab without connections (UI-FR-11)', () => {
  const props = { name: 'demo', connections: [], draft: manifest, hasSavedDraft: false, dirty: false };

  it('offers New connection to users who can create one', () => {
    render(<TestTab {...props} onNewConnection={jest.fn()} />);
    expect(screen.getByRole('button', { name: /new connection/i })).toBeInTheDocument();
  });

  it('asks read-only users to get a connection from an administrator', () => {
    render(<TestTab {...props} />);
    expect(screen.queryByRole('button', { name: /new connection/i })).not.toBeInTheDocument();
    expect(screen.getByText(/ask an administrator/i)).toBeInTheDocument();
  });
});

describe('PreviewTab query summary', () => {
  it('shows the method and path of an http query', () => {
    render(<PreviewTab manifest={manifest} />);
    expect(screen.getByText('GET /items')).toBeInTheDocument();
  });

  it('shows the statement of a sql query (SQL-FR-01)', () => {
    const sql: Manifest = {
      schemaVersion: 1,
      kind: 'sql',
      driver: 'postgres',
      name: 'db',
      queries: [{ id: 'q', sql: 'SELECT 1' }],
    };
    render(<PreviewTab manifest={sql} />);
    expect(screen.getByText('SELECT 1')).toBeInTheDocument();
  });
});
