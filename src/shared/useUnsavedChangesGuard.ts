import { useCallback, useEffect, useRef, useState } from 'react';
import { locationService } from '@grafana/runtime';

/** A location the user tried to leave to. */
export interface PendingLocation {
  pathname: string;
  search?: string;
  hash?: string;
}

/** The part of Grafana's history (history v4) the guard needs; injected in tests. */
export interface BlockingHistory {
  location: PendingLocation;
  block(prompt: (location: PendingLocation) => false | void): () => void;
  push(location: string): void;
  replace(location: string): void;
}

export interface UnsavedChangesGuard {
  /** Where the user tried to go while there were unsaved changes; show a prompt while set. */
  pending?: PendingLocation;
  /** Leave to the pending location, dropping the unsaved changes. */
  leave: () => void;
  /** Stay on the page and keep the changes. */
  stay: () => void;
  /** Navigate without prompting, for the page's own navigation after save, publish or delete. */
  navigate: (to: string, replace?: boolean) => void;
}

const defaultHistory = (): BlockingHistory => locationService.getHistory() as unknown as BlockingHistory;

/**
 * Asks before leaving a page with unsaved changes (UI-FR-10).
 *
 * In-app navigation to another page (links, back button, programmatic) is held and exposed as
 * `pending` so the page can ask; closing or reloading the tab gets the browser's own prompt.
 * Changes to only the query string or hash of the current page are not blocked.
 */
export function useUnsavedChangesGuard(
  dirty: boolean,
  getHistory: () => BlockingHistory = defaultHistory
): UnsavedChangesGuard {
  const [pending, setPending] = useState<PendingLocation>();
  const bypass = useRef(false);

  useEffect(() => {
    if (!dirty) {
      return;
    }
    const h = getHistory();
    const current = h.location.pathname;
    const unblock = h.block((location) => {
      if (bypass.current || location.pathname === current) {
        return;
      }
      setPending({ pathname: location.pathname, search: location.search, hash: location.hash });
      return false;
    });
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      unblock();
      window.removeEventListener('beforeunload', onBeforeUnload);
    };
  }, [dirty, getHistory]);

  const navigate = useCallback(
    (to: string, replace = false) => {
      bypass.current = true;
      try {
        const h = getHistory();
        if (replace) {
          h.replace(to);
        } else {
          h.push(to);
        }
      } finally {
        bypass.current = false;
      }
    },
    [getHistory]
  );

  const leave = useCallback(() => {
    if (!pending) {
      return;
    }
    setPending(undefined);
    navigate(`${pending.pathname}${pending.search ?? ''}${pending.hash ?? ''}`);
  }, [pending, navigate]);

  const stay = useCallback(() => setPending(undefined), []);

  return { pending, leave, stay, navigate };
}
