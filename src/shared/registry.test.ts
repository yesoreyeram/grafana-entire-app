import { of } from 'rxjs';
import { getBackendSrv } from '@grafana/runtime';
import {
  checkEtag,
  deleteManifest,
  discardDraft,
  loadRegistry,
  ManifestInUseError,
  newEtag,
  publish,
  RegistryConflictError,
  RegistryEntry,
  saveDraft,
} from './registry';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const manifest = { name: 'demo', queries: [{ id: 'items', request: { path: '/items' } }] };

interface Fake {
  stored: Record<string, any>;
  datasources: Array<{ uid: string; name: string; type: string; jsonData?: Record<string, any> }>;
  post: jest.Mock;
}

/** An in-memory app settings API: reads return what the last post wrote. */
function fakeBackend(manifests: Record<string, any>, datasources: Fake['datasources'] = []): Fake {
  const fake: Fake = {
    stored: { enabled: true, pinned: true, jsonData: { other: 'kept', registry: { manifests } } },
    datasources,
    post: jest.fn(async (_url: string, body: Record<string, any>) => {
      fake.stored = body;
    }),
  };
  jest.mocked(getBackendSrv).mockReturnValue({
    fetch: () => of({ data: fake.stored }),
    post: fake.post,
    get: async () => fake.datasources,
  } as any);
  return fake;
}

const published = (etag?: string) => ({
  name: 'demo',
  ...(etag === undefined ? {} : { etag }),
  current: { revision: 1, manifest, publishedAt: '2026-01-01T00:00:00Z' },
  history: [],
});

const savedManifests = (f: Fake) => f.stored.jsonData.registry.manifests;

describe('newEtag', () => {
  it('returns a different tag on each call', () => {
    const tags = new Set(Array.from({ length: 50 }, newEtag));
    expect(tags.size).toBe(50);
  });
});

describe('checkEtag (REG-FR-07)', () => {
  const entry = { name: 'demo', etag: 'a', history: [] } as RegistryEntry;
  it.each([
    ['same tag', entry, 'a', undefined],
    ['create when absent', undefined, null, undefined],
    ['stale tag', entry, 'b', true],
    ['create when someone else created it', entry, null, true],
    ['edit after someone else deleted it', undefined, 'a', false],
  ])('%s', (_name, stored, expected, conflictExists) => {
    const call = () => checkEtag('demo', stored, expected);
    if (conflictExists === undefined) {
      expect(call).not.toThrow();
    } else {
      expect(call).toThrow(RegistryConflictError);
      try {
        call();
      } catch (e) {
        expect((e as RegistryConflictError).exists).toBe(conflictExists);
      }
    }
  });
});

describe('registry writes', () => {
  it('gives entries saved before etags existed an empty tag', async () => {
    fakeBackend({ demo: published() });
    expect((await loadRegistry()).manifests.demo.etag).toBe('');
  });

  it('writes when the tag matches, gives the entry a new tag and keeps other settings', async () => {
    const f = fakeBackend({ demo: published('t1'), other: { ...published('o1'), name: 'other' } });
    await saveDraft('demo', manifest, 't1', 'alice');
    const m = savedManifests(f);
    expect(m.demo.draft.updatedBy).toBe('alice');
    expect(m.demo.etag).not.toBe('t1');
    expect(m.other.etag).toBe('o1');
    expect(f.stored.jsonData.other).toBe('kept');
  });

  it('accepts the empty tag of a legacy entry', async () => {
    const f = fakeBackend({ demo: published() });
    await publish('demo', manifest, '', 'alice');
    expect(savedManifests(f).demo.current.revision).toBe(2);
  });

  it('refuses a stale write without posting anything', async () => {
    const f = fakeBackend({ demo: published('t2') });
    await expect(saveDraft('demo', manifest, 't1')).rejects.toThrow(RegistryConflictError);
    await expect(publish('demo', manifest, 't1')).rejects.toThrow(/changed by someone else/);
    await expect(discardDraft('demo', 't1')).rejects.toThrow(RegistryConflictError);
    expect(f.post).not.toHaveBeenCalled();
  });

  it('refuses to create a manifest that someone else created meanwhile', async () => {
    const f = fakeBackend({ demo: published('t1') });
    await expect(publish('demo', manifest, null)).rejects.toThrow(RegistryConflictError);
    expect(f.post).not.toHaveBeenCalled();
  });

  it('refuses to edit a manifest that someone else deleted', async () => {
    const f = fakeBackend({});
    await expect(saveDraft('demo', manifest, 't1')).rejects.toThrow(/deleted by someone else/);
    expect(f.post).not.toHaveBeenCalled();
  });

  it('creates a new manifest with a tag', async () => {
    const f = fakeBackend({});
    await publish('demo', manifest, null);
    expect(savedManifests(f).demo.etag).toMatch(/^[0-9a-f]{16}$/);
  });
});

describe('deleteManifest (REG-FR-06)', () => {
  const users = [
    { uid: 'a', name: 'Prod API', type: 'yesoreyeram-entire-datasource', jsonData: { manifest: 'demo' } },
    { uid: 'b', name: 'Other', type: 'yesoreyeram-entire-datasource', jsonData: { manifest: 'other' } },
    { uid: 'c', name: 'Prometheus', type: 'prometheus', jsonData: { manifest: 'demo' } },
  ];

  it('deletes a manifest no connection uses', async () => {
    const f = fakeBackend({ demo: published('t1') }, [users[1]]);
    await deleteManifest('demo', 't1');
    expect(savedManifests(f).demo).toBeUndefined();
  });

  it('refuses while connections use it, naming only those connections', async () => {
    const f = fakeBackend({ demo: published('t1') }, users);
    const err = await deleteManifest('demo', 't1').catch((e) => e);
    expect(err).toBeInstanceOf(ManifestInUseError);
    expect((err as ManifestInUseError).connections.map((c) => c.name)).toEqual(['Prod API']);
    expect(err.message).toContain('Prod API');
    expect(f.post).not.toHaveBeenCalled();
  });

  it('deletes anyway when forced', async () => {
    const f = fakeBackend({ demo: published('t1') }, users);
    await deleteManifest('demo', 't1', { force: true });
    expect(savedManifests(f).demo).toBeUndefined();
  });

  it('refuses a forced delete of a manifest changed since it was read', async () => {
    const f = fakeBackend({ demo: published('t2') }, users);
    await expect(deleteManifest('demo', 't1', { force: true })).rejects.toThrow(RegistryConflictError);
    expect(f.post).not.toHaveBeenCalled();
  });
});
