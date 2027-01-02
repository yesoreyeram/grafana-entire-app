import { act, renderHook } from '@testing-library/react';
import { BlockingHistory, PendingLocation, useUnsavedChangesGuard } from './useUnsavedChangesGuard';

/** A minimal history v4 stand-in: navigation runs the active blocker first. */
function fakeHistory(pathname = '/a/app/manifests/demo') {
  let blocker: ((l: PendingLocation) => false | void) | undefined;
  const h = {
    location: { pathname } as PendingLocation,
    visited: [] as string[],
    block: jest.fn((fn: (l: PendingLocation) => false | void) => {
      blocker = fn;
      return () => {
        blocker = undefined;
      };
    }),
    go(to: string) {
      const url = new URL(to, 'http://grafana');
      if (blocker?.({ pathname: url.pathname, search: url.search, hash: url.hash }) === false) {
        return;
      }
      h.location = { pathname: url.pathname };
      h.visited.push(to);
    },
    push: (to: string) => h.go(to),
    replace: (to: string) => h.go(to),
  };
  return h;
}

const setup = (dirty: boolean, h = fakeHistory()) => {
  const get = () => h as BlockingHistory;
  const hook = renderHook(({ d }) => useUnsavedChangesGuard(d, get), { initialProps: { d: dirty } });
  return { h, hook };
};

describe('useUnsavedChangesGuard (UI-FR-10)', () => {
  it('does not block or listen for unload without changes', () => {
    const add = jest.spyOn(window, 'addEventListener');
    const { h, hook } = setup(false);
    act(() => h.push('/a/app/connections'));
    expect(h.block).not.toHaveBeenCalled();
    expect(h.visited).toEqual(['/a/app/connections']);
    expect(hook.result.current.pending).toBeUndefined();
    expect(add).not.toHaveBeenCalledWith('beforeunload', expect.anything());
    add.mockRestore();
  });

  it('holds navigation to another page and leaves on confirm', () => {
    const { h, hook } = setup(true);
    act(() => h.push('/a/app/connections?q=x#top'));
    expect(h.visited).toEqual([]);
    expect(hook.result.current.pending).toEqual({ pathname: '/a/app/connections', search: '?q=x', hash: '#top' });

    act(() => hook.result.current.leave());
    expect(hook.result.current.pending).toBeUndefined();
    expect(h.visited).toEqual(['/a/app/connections?q=x#top']);
  });

  it('stays on the page when the user keeps editing', () => {
    const { h, hook } = setup(true);
    act(() => h.push('/a/app/connections'));
    act(() => hook.result.current.stay());
    expect(hook.result.current.pending).toBeUndefined();
    expect(h.visited).toEqual([]);
    expect(h.location.pathname).toBe('/a/app/manifests/demo');
  });

  it('lets query-string changes on the same page through', () => {
    const { h, hook } = setup(true);
    act(() => h.push('/a/app/manifests/demo?tab=test'));
    expect(h.visited).toEqual(['/a/app/manifests/demo?tab=test']);
    expect(hook.result.current.pending).toBeUndefined();
  });

  it("never prompts for the page's own navigation", () => {
    const { h, hook } = setup(true);
    act(() => hook.result.current.navigate('/a/app/manifests/new-name', true));
    act(() => hook.result.current.navigate('/a/app/manifests'));
    expect(h.visited).toEqual(['/a/app/manifests/new-name', '/a/app/manifests']);
    expect(hook.result.current.pending).toBeUndefined();
  });

  it('releases the block once changes are saved', () => {
    const { h, hook } = setup(true);
    hook.rerender({ d: false });
    act(() => h.push('/a/app/connections'));
    expect(h.visited).toEqual(['/a/app/connections']);
  });

  it('asks the browser to confirm closing or reloading the tab', () => {
    const { hook } = setup(true);
    const event = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(true);

    hook.unmount();
    const after = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(after);
    expect(after.defaultPrevented).toBe(false);
  });

  it('ignores leave without a pending location', () => {
    const { h, hook } = setup(true);
    act(() => hook.result.current.leave());
    expect(h.visited).toEqual([]);
  });
});
