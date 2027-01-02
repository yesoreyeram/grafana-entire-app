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
    expect(result.current.registryError).toBeUndefined();
    expect(result.current.connectionsError).toBeUndefined();
  });

  it('keeps the registry when only the connections fail, with the server message (UI-FR-17)', async () => {
    jest.mocked(listConnections).mockRejectedValue({ data: { message: 'Permission denied' } });
    const { result } = renderHook(() => useRegistry());
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.connectionsError).toBe('Permission denied');
    expect(result.current.connections).toEqual([]);
    expect(result.current.registry).toBe(registry);
    expect(result.current.registryError).toBeUndefined();
  });

  it('keeps the connections when only the registry fails, with the error text when there is no server message', async () => {
    jest.mocked(loadRegistry).mockRejectedValue(new Error('offline'));
    const { result } = renderHook(() => useRegistry());
    await waitFor(() => expect(result.current.registryError).toBe('Error: offline'));
    expect(result.current.registry).toBeUndefined();
    expect(result.current.connections).toBe(connections);
  });

  it('reloads on demand, clearing an earlier error', async () => {
    jest.mocked(loadRegistry).mockRejectedValueOnce(new Error('offline'));
    const { result } = renderHook(() => useRegistry());
    await waitFor(() => expect(result.current.registryError).toBeDefined());
    await act(() => result.current.reload());
    expect(result.current.registryError).toBeUndefined();
    expect(result.current.registry).toBe(registry);
    expect(loadRegistry).toHaveBeenCalledTimes(2);
  });

  it('keeps the last good copies when a reload fails (UI-FR-17)', async () => {
    const { result } = renderHook(() => useRegistry());
    await waitFor(() => expect(result.current.registry).toBe(registry));
    jest.mocked(loadRegistry).mockRejectedValueOnce(new Error('offline'));
    jest.mocked(listConnections).mockRejectedValueOnce(new Error('offline'));
    await act(() => result.current.reload());
    expect(result.current.registry).toBe(registry);
    expect(result.current.registryError).toBe('Error: offline');
    expect(result.current.connections).toBe(connections);
    expect(result.current.connectionsError).toBe('Error: offline');
  });

  it('shows the registry a write returned without reading it again', async () => {
    const { result } = renderHook(() => useRegistry());
    await waitFor(() => expect(result.current.registry).toBe(registry));
    const written: Registry = { manifests: {} };
    act(() => result.current.setRegistry(written));
    expect(result.current.registry).toBe(written);
    expect(loadRegistry).toHaveBeenCalledTimes(1);
  });
});
