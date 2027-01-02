import React, { useEffect, useState } from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Route, Router, Routes } from 'react-router-dom';
import { hasPermission, locationService } from '@grafana/runtime';
import { listConnections, loadRegistry, publish, Registry, RegistryEntry, saveDraft } from '../shared/registry';
import { Manifest } from '../shared/manifest';
import ManifestPage, { bodyText } from './ManifestPage';

// The editor must never save the wrong definition (UI-FR-17): these tests run the page with the real
// useRegistry and unsaved-changes guard, on Grafana's own history.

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
jest.mock('./manifest/DefinitionTab', () => ({
  DefinitionTab: ({ text, onChange, readOnly }: { text: string; onChange: (t: string) => void; readOnly: boolean }) => (
    <textarea aria-label="Definition" value={text} readOnly={readOnly} onChange={(e) => onChange(e.target.value)} />
  ),
}));

jest.mock('../shared/registry', () => ({
  ...jest.requireActual('../shared/registry'),
  loadRegistry: jest.fn(),
  listConnections: jest.fn(),
  saveDraft: jest.fn(),
  publish: jest.fn(),
}));

const manifestOf = (name: string, queryId = name): Manifest => ({
  name,
  queries: [{ id: queryId, request: { path: `/${queryId}` } }],
});
const entryOf = (name: string, extra: Partial<RegistryEntry> = {}): RegistryEntry => ({
  name,
  etag: `etag-${name}`,
  history: [],
  current: { revision: 1, manifest: manifestOf(name), publishedAt: '2026-01-01T00:00:00Z' },
  ...extra,
});
const registry: Registry = { manifests: { alpha: entryOf('alpha'), beta: entryOf('beta') } };
const edited = bodyText(manifestOf('beta', 'edited'));

function GrafanaRouter({ children }: { children: React.ReactNode }) {
  const history = locationService.getHistory();
  const [location, setLocation] = useState(history.location);
  useEffect(() => history.listen(setLocation), [history]);
  return (
    <Router location={location} navigator={history as never}>
      {children}
    </Router>
  );
}

const route = (name: string) => `/a/yesoreyeram-entire-app/manifests/${name}`;

function renderAt(name: string) {
  locationService.replace(route(name));
  return render(
    <GrafanaRouter>
      <Routes>
        <Route path={route(':name')} element={<ManifestPage />} />
      </Routes>
    </GrafanaRouter>
  );
}

const editor = () => screen.findByRole('textbox', { name: 'Definition' });
const type = async (text: string) => fireEvent.change(await editor(), { target: { value: text } });
const click = (name: RegExp) => fireEvent.click(screen.getByRole('button', { name }));

beforeEach(() => {
  jest.mocked(hasPermission).mockReturnValue(true);
  jest.mocked(loadRegistry).mockReset().mockResolvedValue(registry);
  jest.mocked(listConnections).mockReset().mockResolvedValue([]);
  jest.mocked(saveDraft).mockReset();
  jest.mocked(publish).mockReset();
});

describe('moving between manifests', () => {
  it('drops the discarded text of one manifest instead of showing it under the next', async () => {
    renderAt('beta');
    await type(edited);
    act(() => locationService.push(route('alpha')));
    fireEvent.click(await screen.findByRole('button', { name: /discard changes/i }));

    await waitFor(async () => expect(await editor()).toHaveValue(bodyText(manifestOf('alpha'))));
    expect(screen.getByRole('button', { name: /save draft/i })).toBeDisabled();
    expect(screen.getByRole('button', { name: /^publish$/i })).toBeDisabled();
  });
});

describe('when loading fails', () => {
  it('offers no editor or write actions without the registry, and recovers on retry', async () => {
    jest.mocked(loadRegistry).mockRejectedValueOnce({ data: { message: 'Database is locked' } });
    renderAt('alpha');
    expect(await screen.findByText('Database is locked')).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /publish|save draft/i })).not.toBeInTheDocument();

    click(/try again/i);
    expect(await editor()).toHaveValue(bodyText(manifestOf('alpha')));
  });

  it('does not offer the create form without the registry', async () => {
    jest.mocked(loadRegistry).mockRejectedValue(new Error('offline'));
    renderAt('new');
    expect(await screen.findByText(/offline/)).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
  });

  it('still shows the manifest when only the connections fail, without claiming it has none', async () => {
    jest.mocked(listConnections).mockRejectedValue(new Error('forbidden'));
    renderAt('alpha');
    expect(await editor()).toHaveValue(bodyText(manifestOf('alpha')));
    expect(screen.getByText('Could not load the connections of this manifest')).toBeInTheDocument();
    expect(screen.queryByText(/0 connections/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: /history/i }));
    click(/delete manifest/i);
    expect(screen.getByText(/connections could not be loaded/i)).toBeInTheDocument();
    expect(screen.queryByText(/no connections use it/i)).not.toBeInTheDocument();
  });
});

describe('while a write is pending', () => {
  const saved: Registry = {
    manifests: {
      ...registry.manifests,
      beta: entryOf('beta', {
        etag: 'etag-2',
        draft: { manifest: manifestOf('beta', 'edited'), updatedAt: '2026-01-02T00:00:00Z' },
        history: [{ revision: 0, manifest: manifestOf('beta', 'older'), publishedAt: '2025-01-01T00:00:00Z' }],
      }),
    },
  };

  it('makes the editor read-only, then shows what the server stored without another read', async () => {
    let finish = (_: Registry) => {};
    jest.mocked(saveDraft).mockReturnValue(new Promise((resolve) => (finish = resolve)));
    renderAt('beta');
    await type(edited);
    click(/save draft/i);
    expect(await editor()).toHaveAttribute('readonly');

    await act(async () => finish(saved));
    expect(await editor()).not.toHaveAttribute('readonly');
    expect(await editor()).toHaveValue(edited);
    expect(loadRegistry).toHaveBeenCalledTimes(1);

    // The next write sends the tag of the entry just saved.
    jest.mocked(publish).mockResolvedValue(saved);
    click(/^publish$/i);
    click(/publish anyway/i);
    await waitFor(() => expect(publish).toHaveBeenCalledWith('beta', manifestOf('beta', 'edited'), 'etag-2'));
  });

  it('keeps a revision restored meanwhile', async () => {
    jest.mocked(loadRegistry).mockResolvedValue({
      manifests: { beta: { ...saved.manifests.beta, draft: undefined } },
    });
    let finish = (_: Registry) => {};
    jest.mocked(saveDraft).mockReturnValue(new Promise((resolve) => (finish = resolve)));
    renderAt('beta');
    await type(edited);
    click(/save draft/i);
    fireEvent.click(screen.getByRole('tab', { name: /history/i }));
    fireEvent.click(screen.getAllByRole('button', { name: /load into editor|restore/i }).at(-1)!);

    await act(async () => finish(saved));
    fireEvent.click(screen.getByRole('tab', { name: /definition/i }));
    expect(await editor()).toHaveValue(bodyText(manifestOf('beta', 'older')));
  });
});

describe('creating a manifest', () => {
  it('opens the new manifest and reports the outcome there, once', async () => {
    renderAt('new');
    fireEvent.change(await screen.findByRole('textbox', { name: /^name/i }), { target: { value: 'gamma' } });
    await type(bodyText(manifestOf('gamma')));
    const next: Registry = { manifests: { ...registry.manifests, gamma: entryOf('gamma') } };
    jest.mocked(publish).mockResolvedValue(next);
    jest.mocked(loadRegistry).mockResolvedValue(next);
    click(/^publish$/i);

    expect(await screen.findByText('Published. 0 connections now use this definition.')).toBeInTheDocument();
    expect(publish).toHaveBeenCalledWith('gamma', manifestOf('gamma'), null);
    expect(locationService.getLocation().pathname).toBe(route('gamma'));

    act(() => locationService.push(route('alpha')));
    await waitFor(async () => expect(await editor()).toHaveValue(bodyText(manifestOf('alpha'))));
    expect(screen.queryByText(/^Published\. /)).not.toBeInTheDocument();
    act(() => locationService.push(route('gamma')));
    await waitFor(async () => expect(await editor()).toHaveValue(bodyText(manifestOf('gamma'))));
    expect(screen.queryByText(/^Published\. /)).not.toBeInTheDocument();
  });

  it('refuses the name of the create form (REG-FR-17)', async () => {
    renderAt('new');
    fireEvent.change(await screen.findByRole('textbox', { name: /^name/i }), { target: { value: 'new' } });
    expect(screen.getByText(/"new" is reserved/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /save draft/i })).toBeDisabled();
  });
});

describe('an invalid definition', () => {
  it.each(['{}', '{"queries":{}}', '[]', 'null', '{'])('reports %s without breaking the page', async (text) => {
    renderAt('alpha');
    await type(text);
    expect(await editor()).toHaveValue(text);
    expect(screen.getByRole('button', { name: /^publish$/i })).toBeDisabled();
  });
});
