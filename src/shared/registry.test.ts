import { of, throwError } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import {
  connectionSettingsUrl,
  createConnection,
  deleteManifest,
  discardDraft,
  exploreUrl,
  listConnections,
  loadRegistry,
  manifestNameOf,
  ManifestInUseError,
  publish,
  RegistryConflictError,
  saveDraft,
} from './registry';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const manifest = { name: 'demo', queries: [{ id: 'items', request: { path: '/items' } }] };

const published = (etag?: string) => ({
  name: 'demo',
  ...(etag === undefined ? {} : { etag }),
  current: { revision: 1, manifest, publishedAt: '2026-01-01T00:00:00Z' },
  history: [],
});

/** Answers every fetch with the given response, or fails it with the given error body. */
function fakeFetch(answer: { data?: unknown; error?: { status: number; data: unknown } }) {
  const fetch = jest.fn(() => (answer.error ? throwError(() => answer.error) : of({ data: answer.data })));
  jest.mocked(getBackendSrv).mockReturnValue({ fetch } as any);
  return fetch;
}

describe('loadRegistry', () => {
  it('gives entries saved before etags existed an empty tag', async () => {
    fakeFetch({ data: { jsonData: { registry: { manifests: { demo: published() } } } } });
    expect((await loadRegistry()).manifests.demo.etag).toBe('');
  });

  it('reads an empty registry when the app has none yet', async () => {
    fakeFetch({ data: { jsonData: {} } });
    expect(await loadRegistry()).toEqual({ manifests: {} });
  });

  it('upgrades entries saved by the earlier versioned format: newest live, the rest history newest first', async () => {
    const v = (version: number) => ({ version, manifest, publishedAt: `2025-0${version}-01`, publishedBy: 'ann' });
    fakeFetch({ data: { jsonData: { registry: { manifests: { demo: { versions: [v(1), v(2), v(3)] } } } } } });
    const entry = (await loadRegistry()).manifests.demo;
    expect(entry.etag).toBe('');
    expect(entry.current).toEqual({ revision: 3, manifest, publishedAt: '2025-03-01', publishedBy: 'ann' });
    expect(entry.history.map((r) => r.revision)).toEqual([2, 1]);
  });

  it('defaults a missing history to empty', async () => {
    const { history, ...withoutHistory } = published('t1');
    fakeFetch({ data: { jsonData: { registry: { manifests: { demo: withoutHistory } } } } });
    expect((await loadRegistry()).manifests.demo.history).toEqual([]);
  });

  it('does not show a loading error alert of its own', async () => {
    const fetch = fakeFetch({ data: { jsonData: {} } });
    await loadRegistry();
    expect(fetch).toHaveBeenCalledWith({ url: '/api/plugins/yesoreyeram-entire-app/settings', showErrorAlert: false });
  });
});

describe('manifestNameOf', () => {
  it.each([
    [undefined, undefined],
    [{}, undefined],
    [{ manifest: 'demo' }, 'demo'],
    [{ manifestRef: 'demo@3' }, 'demo'],
    [{ manifest: 'demo', manifestRef: 'old@1' }, 'demo'],
    [{ manifest: 'v2@beta' }, 'v2@beta'],
  ])('%p → %p', (jsonData, want) => {
    expect(manifestNameOf(jsonData)).toBe(want);
  });
});

describe('connections', () => {
  const fakeBackend = (api: { get?: jest.Mock; post?: jest.Mock }) =>
    jest.mocked(getBackendSrv).mockReturnValue(api as any);

  it('lists only Entire datasources, with their manifest, auth and sql target', async () => {
    fakeBackend({
      get: jest.fn().mockResolvedValue([
        { uid: 'p', name: 'Prometheus', type: 'prometheus', jsonData: { manifest: 'demo' } },
        {
          uid: 'h',
          name: 'API',
          type: 'yesoreyeram-entire-datasource',
          url: 'https://x.test',
          jsonData: { manifestRef: 'demo@2', authType: 'bearer', config: { tenant: 'a' } },
        },
        {
          uid: 's',
          name: 'Shop',
          type: 'yesoreyeram-entire-datasource',
          jsonData: { manifest: 'shop', host: 'db', port: 5433, database: 'shop', username: 'ro', tlsMode: 'disable' },
        },
        { uid: 'n', name: 'New', type: 'yesoreyeram-entire-datasource' },
      ]),
    });
    expect(await listConnections()).toEqual([
      {
        uid: 'h',
        name: 'API',
        url: 'https://x.test',
        manifest: 'demo',
        authType: 'bearer',
        config: { tenant: 'a' },
        sql: undefined,
      },
      {
        uid: 's',
        name: 'Shop',
        url: undefined,
        manifest: 'shop',
        authType: undefined,
        config: undefined,
        sql: { host: 'db', port: 5433, database: 'shop', tlsMode: 'disable', username: 'ro' },
      },
      {
        uid: 'n',
        name: 'New',
        url: undefined,
        manifest: undefined,
        authType: undefined,
        config: undefined,
        sql: undefined,
      },
    ]);
  });

  it('creates a proxy-access connection that follows the manifest with no auth', async () => {
    const post = jest.fn().mockResolvedValue({ datasource: { uid: 'new-uid' } });
    fakeBackend({ post });
    expect(await createConnection('Prod API', 'demo')).toBe('new-uid');
    expect(post).toHaveBeenCalledWith('/api/datasources', {
      name: 'Prod API',
      type: 'yesoreyeram-entire-datasource',
      access: 'proxy',
      jsonData: { manifest: 'demo', authType: 'none' },
    });
  });

  it('links to a connection’s settings and to Explore with it selected', () => {
    expect(connectionSettingsUrl('abc')).toBe('/connections/datasources/edit/abc');
    const left = new URL(exploreUrl('a b'), 'http://grafana.test').searchParams.get('left');
    expect(JSON.parse(left!)).toEqual({ datasource: 'a b', queries: [{ refId: 'A', datasource: { uid: 'a b' } }] });
  });
});

describe('registry writes go to the app backend (REG-FR-08)', () => {
  it.each([
    ['draft', () => saveDraft('demo', manifest, 't1'), { etag: 't1', manifest }],
    ['discard-draft', () => discardDraft('demo', 't1'), { etag: 't1' }],
    ['publish', () => publish('demo', manifest, null), { etag: null, manifest }],
    ['delete', () => deleteManifest('demo', 't1'), { etag: 't1', force: false }],
    ['delete', () => deleteManifest('demo', 't1', { force: true }), { etag: 't1', force: true }],
  ])('posts %s with the entry tag the user read', async (action, call, body) => {
    const fetch = fakeFetch({ data: { manifests: { demo: published('t2') } } });
    const registry = await call();
    expect(fetch).toHaveBeenCalledWith(
      expect.objectContaining({
        url: `/api/plugins/yesoreyeram-entire-app/resources/manifests/demo/${action}`,
        method: 'POST',
        data: body,
      })
    );
    expect(registry.manifests.demo.etag).toBe('t2');
  });

  it('encodes the manifest name in the path', async () => {
    const fetch = fakeFetch({ data: { manifests: {} } });
    await discardDraft('a/b', 't1');
    expect(fetch).toHaveBeenCalledWith(expect.objectContaining({ url: expect.stringContaining('/manifests/a%2Fb/') }));
  });

  it.each([
    [true, /changed by someone else/],
    [false, /deleted by someone else/],
  ])('turns a conflict (exists: %p) into RegistryConflictError', async (exists, message) => {
    fakeFetch({ error: { status: 409, data: { code: 'conflict', exists, message: 'x' } } });
    const err = await saveDraft('demo', manifest, 't1').catch((e) => e);
    expect(err).toBeInstanceOf(RegistryConflictError);
    expect((err as RegistryConflictError).exists).toBe(exists);
    expect(err.message).toMatch(message);
  });

  it('turns an in-use refusal into ManifestInUseError naming the connections (REG-FR-06)', async () => {
    fakeFetch({
      error: { status: 409, data: { code: 'in_use', message: 'x', connections: [{ uid: 'a', name: 'Prod API' }] } },
    });
    const err = await deleteManifest('demo', 't1').catch((e) => e);
    expect(err).toBeInstanceOf(ManifestInUseError);
    expect((err as ManifestInUseError).connections).toEqual([{ uid: 'a', name: 'Prod API', manifest: 'demo' }]);
    expect(err.message).toContain('Prod API');
  });

  it('passes other failures through with the server message', async () => {
    const failure = { status: 400, data: { code: 'invalid', message: 'manifest has no queries' } };
    fakeFetch({ error: failure });
    await expect(publish('demo', manifest, 't1')).rejects.toBe(failure);
  });
});
