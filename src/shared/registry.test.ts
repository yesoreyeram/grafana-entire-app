import { of, throwError } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import {
  deleteManifest,
  discardDraft,
  loadRegistry,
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
