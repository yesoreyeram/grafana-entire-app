import { useCallback, useEffect, useState } from 'react';
import { Connection, listConnections, loadRegistry, Registry } from './registry';

interface State {
  /** The registry as last read; undefined only until it has been read once. */
  registry?: Registry;
  /** Why the last read of the registry failed; `registry` then holds the last good copy, if any. */
  registryError?: string;
  connections: Connection[];
  /** Why the last listing of connections failed; `connections` is then out of date or empty. */
  connectionsError?: string;
  loading: boolean;
}

const errorMessage = (e: unknown) => (e as { data?: { message?: string } })?.data?.message ?? String(e);

/**
 * Reads the registry and the connections. They fail independently: one that can't be read keeps its
 * last good copy and reports an error, and never discards the other (UI-FR-17).
 */
async function fetchAll(): Promise<(previous: State) => State> {
  const [registry, connections] = await Promise.allSettled([loadRegistry(), listConnections()]);
  return (previous) => ({
    registry: registry.status === 'fulfilled' ? registry.value : previous.registry,
    registryError: registry.status === 'rejected' ? errorMessage(registry.reason) : undefined,
    connections: connections.status === 'fulfilled' ? connections.value : previous.connections,
    connectionsError: connections.status === 'rejected' ? errorMessage(connections.reason) : undefined,
    loading: false,
  });
}

/** Loads the registry and all connections, with a reload function. */
export function useRegistry() {
  const [state, setState] = useState<State>({ connections: [], loading: true });

  useEffect(() => {
    let cancelled = false;
    fetchAll().then((next) => !cancelled && setState(next));
    return () => {
      cancelled = true;
    };
  }, []);

  const reload = useCallback(async () => {
    setState((s) => ({ ...s, loading: true }));
    setState(await fetchAll());
  }, []);

  /** Shows the registry a write returned, without reading it again. */
  const setRegistry = useCallback(
    (registry: Registry) => setState((s) => ({ ...s, registry, registryError: undefined })),
    []
  );

  return { ...state, reload, setRegistry };
}
