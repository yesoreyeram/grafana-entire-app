import { act, renderHook, waitFor } from '@testing-library/react';
import { Connection, listConnections, loadRegistry, Registry } from './registry';
import { useRegistry } from './useRegistry';

jest.mock('./registry', () => ({
  ...jest.requireActual('./registry'),
  loadRegistry: jest.fn(),
  listConnections: jest.fn(),
}));

const registry: Registry = { manifests: {} };
const connections: Connection[] = [{ uid: 'a', name: 'Prod API', manifest: 'demo' }];

beforeEach(() => {
  jest.clearAllMocks();
  jest.mocked(loadRegistry).mockResolvedValue(registry);
  jest.mocked(listConnections).mockResolvedValue(connections);
});

describe('useRegistry', () => {
  it('loads the registry and the connections together', async () => {
    const { result } = renderHook(() => useRegistry());
    expect(result.current.loading).toBe(true);
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.registry).toBe(registry);
    expect(result.current.connections).toBe(connections);
    expect(result.current.error).toBeUndefined();
  });

  it('reports the server message when either load fails', async () => {
    jest.mocked(listConnections).mockRejectedValue({ data: { message: 'Permission denied' } });
    const { result } = renderHook(() => useRegistry());
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.error).toBe('Permission denied');
    expect(result.current.registry).toBeUndefined();
    expect(result.current.connections).toEqual([]);
  });

  it('falls back to the error text when the failure has no server message', async () => {
    jest.mocked(loadRegistry).mockRejectedValue(new Error('offline'));
    const { result } = renderHook(() => useRegistry());
    await waitFor(() => expect(result.current.error).toBe('Error: offline'));
  });

  it('reloads on demand, clearing an earlier error', async () => {
    jest.mocked(loadRegistry).mockRejectedValueOnce(new Error('offline'));
    const { result } = renderHook(() => useRegistry());
    await waitFor(() => expect(result.current.error).toBeDefined());
    await act(() => result.current.reload());
    expect(result.current.error).toBeUndefined();
    expect(result.current.registry).toBe(registry);
    expect(loadRegistry).toHaveBeenCalledTimes(2);
  });
});
