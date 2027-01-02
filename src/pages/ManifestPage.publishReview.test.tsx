import React from 'react';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { hasPermission } from '@grafana/runtime';
import { listConnections, loadRegistry, publish, Registry } from '../shared/registry';
import { Manifest } from '../shared/manifest';
import ManifestPage, { bodyText } from './ManifestPage';

// The review before a publish (AUTH-UI-02), with the real Definition tab.

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  hasPermission: jest.fn(() => true),
  PluginPage: ({ actions, children }: { actions?: React.ReactNode; children?: React.ReactNode }) => (
    <div>
      {actions}
      {children}
    </div>
  ),
}));

// The code editor (Monaco) doesn't run in jsdom.
jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  CodeEditor: ({ value, onBlur }: { value: string; onBlur: (text: string) => void }) => (
    <textarea aria-label="Definition" value={value} onChange={(e) => onBlur(e.target.value)} />
  ),
}));

jest.mock('../shared/registry', () => ({
  ...jest.requireActual('../shared/registry'),
  loadRegistry: jest.fn(),
  listConnections: jest.fn(),
  publish: jest.fn(),
}));

const published: Manifest = {
  schemaVersion: 1,
  kind: 'http',
  name: 'shop',
  url: { type: 'static', value: 'https://api.example.com' },
  auth: { types: ['bearer'] },
  queries: [{ id: 'items', request: { path: '/items' } }],
};
const registry: Registry = {
  manifests: {
    shop: {
      name: 'shop',
      etag: 'e1',
      history: [],
      current: { revision: 1, manifest: published, publishedAt: '2026-01-01T00:00:00Z' },
    },
  },
};
const moved: Manifest = { ...published, url: { type: 'static', value: 'https://eu.example.com' } };
const movedMessage = 'Base URL changed (static → static: https://eu.example.com)';
const connection = (uid: string) => ({ uid, name: uid, manifest: 'shop' });

const renderWith = async (manifest: Manifest) => {
  render(
    <MemoryRouter initialEntries={['/manifests/shop']}>
      <Routes>
        <Route path="/manifests/:name" element={<ManifestPage />} />
      </Routes>
    </MemoryRouter>
  );
  fireEvent.change(await screen.findByRole('textbox', { name: 'Definition' }), {
    target: { value: bodyText(manifest) },
  });
};
const clickPublish = () => fireEvent.click(screen.getByRole('button', { name: 'Publish' }));
const findReview = () => screen.findByRole('dialog', { name: 'Publish breaking or security-relevant changes?' });

beforeEach(() => {
  jest.mocked(hasPermission).mockReturnValue(true);
  jest.mocked(loadRegistry).mockReset().mockResolvedValue(registry);
  jest
    .mocked(listConnections)
    .mockReset()
    .mockResolvedValue([connection('a'), connection('b')]);
  jest.mocked(publish).mockReset().mockResolvedValue(registry);
});

describe('publish review (AUTH-UI-02)', () => {
  it('lists a security-relevant change under its own heading', async () => {
    await renderWith(moved);
    const list = await screen.findByRole('list', { name: 'Security-relevant' });
    expect(within(list).getByText(movedMessage)).toBeInTheDocument();
    expect(screen.queryByText('Breaking for existing connections')).not.toBeInTheDocument();
    expect(screen.queryByText('Same as published.')).not.toBeInTheDocument();
  });

  it('publishes a security-relevant change only after a confirmation that counts the connections', async () => {
    await renderWith(moved);
    clickPublish();
    const review = await findReview();
    expect(within(review).getByText(/^2 connections use this manifest\./)).toBeInTheDocument();
    expect(within(review).getByText(movedMessage)).toBeInTheDocument();
    expect(publish).not.toHaveBeenCalled();

    fireEvent.click(within(review).getByRole('button', { name: 'Publish anyway' }));
    await waitFor(() => expect(publish).toHaveBeenCalledTimes(1));
  });

  it('says so when the connections could not be loaded, instead of counting none', async () => {
    jest.mocked(listConnections).mockRejectedValue(new Error('offline'));
    await renderWith(moved);
    clickPublish();
    const review = await findReview();
    expect(within(review).getByText(/not known how many use this manifest/)).toBeInTheDocument();
    expect(within(review).queryByText(/0 connections/)).not.toBeInTheDocument();
  });

  it('publishes other changes without a confirmation', async () => {
    await renderWith({ ...published, description: 'Shop API' });
    clickPublish();
    await waitFor(() => expect(publish).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('shows why a placement is refused and offers no publish', async () => {
    await renderWith({
      ...published,
      connection: { fields: [{ key: 'k', type: 'secret', placement: { headers: ['Authorization'] } }] },
    });
    expect(await screen.findByText(/placement\.headers: header "Authorization"/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Publish' })).toBeDisabled();
  });
});
