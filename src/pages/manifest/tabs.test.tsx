import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { Manifest } from '../../shared/manifest';
import { Connection, RegistryEntry } from '../../shared/registry';
import { ConnectionsTab } from './ConnectionsTab';
import { HistoryTab, RevisionChanges, VISIBLE_CHANGES } from './HistoryTab';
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

  it('shows what each revision changed, breaking changes first (AUD-FR-01)', () => {
    const withSummaries: RegistryEntry = {
      ...entry,
      current: { ...revision(2), summary: { breaking: ['Query "old" removed'], changes: ['Query "new" added'] } },
      history: [{ ...revision(1), summary: { breaking: [], changes: ['First publish'] } }],
    };
    render(<HistoryTab entry={withSummaries} />);
    const [current, first] = screen.getAllByRole('list', { name: /changes in this revision/i });
    expect(
      within(current)
        .getAllByRole('listitem')
        .map((li) => li.textContent)
    ).toEqual(['Breaking change: Query "old" removed', 'Query "new" added']);
    expect(within(first).getByText('First publish')).toBeInTheDocument();
  });

  it('marks security-relevant changes, after breaking ones (AUTH-UI-02)', () => {
    const summary = { breaking: ['Query "old" removed'], security: ['API key moved'], changes: ['Query "new" added'] };
    const { rerender } = render(<RevisionChanges summary={summary} />);
    const items = () => screen.getAllByRole('listitem').map((li) => li.textContent);
    expect(items()).toEqual([
      'Breaking change: Query "old" removed',
      'Security-relevant change: API key moved',
      'Query "new" added',
    ]);

    rerender(<RevisionChanges summary={{ breaking: [], security: ['API key moved'], changes: [] }} />);
    expect(items()).toEqual(['Security-relevant change: API key moved']);
  });

  it.each([
    ['revisions published before summaries existed', undefined, 'Not recorded'],
    ['a publish that changed nothing', { breaking: [], changes: [] }, 'No changes'],
  ])('labels %s', (_label, summary, text) => {
    render(<HistoryTab entry={{ ...entry, current: { ...revision(2), summary }, history: [] }} />);
    expect(screen.getByText(text)).toBeInTheDocument();
  });
});

describe('RevisionChanges', () => {
  const changes = Array.from({ length: VISIBLE_CHANGES + 2 }, (_, i) => `Query "q${i}" added`);

  it('folds long summaries behind Show more', () => {
    render(<RevisionChanges summary={{ breaking: [], changes }} />);
    expect(screen.getAllByRole('listitem')).toHaveLength(VISIBLE_CHANGES);
    fireEvent.click(screen.getByRole('button', { name: 'Show 2 more' }));
    expect(screen.getAllByRole('listitem')).toHaveLength(changes.length);
    fireEvent.click(screen.getByRole('button', { name: 'Show less' }));
    expect(screen.getAllByRole('listitem')).toHaveLength(VISIBLE_CHANGES);
  });

  it('shows short summaries without a toggle', () => {
    render(<RevisionChanges summary={{ breaking: [], changes: changes.slice(0, VISIBLE_CHANGES) }} />);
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
  const props = {
    name: 'demo',
    connections: [],
    draft: manifest,
    hasSavedDraft: false,
    canTestDrafts: false,
    canInspect: false,
    dirty: false,
  };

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

  it('labels every preview input, connection fields and params apart (UI-NFR-06)', () => {
    const withInputs: Manifest = {
      name: 'demo',
      connection: {
        fields: [{ key: 'region', label: 'Region', type: 'select', options: ['eu', 'us'], default: 'eu' }],
      },
      queries: [
        {
          id: 'items',
          label: 'Items',
          params: [
            { key: 'region', label: 'Region filter', type: 'select', options: ['eu', 'us'] },
            { key: 'tags', label: 'Tags', type: 'multiselect', options: ['a', 'b'] },
          ],
          request: { path: '/items' },
        },
      ],
    };
    render(<PreviewTab manifest={withInputs} />);
    expect(screen.getByRole('combobox', { name: 'Query' })).toHaveValue('Items');
    expect(screen.getByRole('combobox', { name: 'Region' })).toHaveValue('eu');
    expect(screen.getByRole('combobox', { name: 'Region filter' })).toHaveValue('');
    expect(screen.getByRole('combobox', { name: 'Tags' })).toBeInTheDocument();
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
