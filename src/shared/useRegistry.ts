import { useCallback, useEffect, useState } from 'react';
import { Connection, listConnections, loadRegistry, Registry } from './registry';

interface State {
  registry?: Registry;
  connections: Connection[];
  error?: string;
  loading: boolean;
}

async function fetchAll(): Promise<State> {
  try {
    const [registry, connections] = await Promise.all([loadRegistry(), listConnections()]);
    return { registry, connections, loading: false };
  } catch (e) {
    const error = (e as { data?: { message?: string } }).data?.message ?? String(e);
    return { connections: [], error, loading: false };
  }
}

/** Loads the registry and all connections, with a reload function. */
export function useRegistry() {
  const [state, setState] = useState<State>({ connections: [], loading: true });

  useEffect(() => {
    let cancelled = false;
    fetchAll().then((s) => !cancelled && setState(s));
    return () => {
      cancelled = true;
    };
  }, []);

  const reload = useCallback(async () => {
    setState((s) => ({ ...s, loading: true }));
    setState(await fetchAll());
  }, []);

  return { ...state, reload };
}
