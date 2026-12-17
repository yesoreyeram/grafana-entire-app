import { useCallback, useEffect, useState } from 'react';
import { Connection, listConnections, loadRegistry, Registry } from './registry';

/** Loads the registry and all connections, with a reload function. */
export function useRegistry() {
  const [registry, setRegistry] = useState<Registry>();
  const [connections, setConnections] = useState<Connection[]>([]);
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(true);

  const reload = useCallback(async () => {
    setLoading(true);
    try {
      const [r, c] = await Promise.all([loadRegistry(), listConnections()]);
      setRegistry(r);
      setConnections(c);
      setError(undefined);
    } catch (e) {
      setError((e as { data?: { message?: string } }).data?.message ?? String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    reload();
  }, [reload]);

  return { registry, connections, error, loading, reload };
}
