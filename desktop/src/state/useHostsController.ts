import type React from 'react';
import { useCallback, useRef, useState } from 'react';
import { isTauriRuntime, restartTauriBridge } from '../lib/bridgeConfig';
import type { HostProfile, HostSaveInput } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export interface UseHostsControllerDeps {
  clientRef: React.MutableRefObject<ModexWSClient | null>;
  pushToast: (text: string, isError?: boolean) => void;
  resetForHostSwitchRef: React.MutableRefObject<(nextId: string, nextName: string, nextTransport: string) => void>;
}

export function useHostsController({
  clientRef,
  pushToast,
  resetForHostSwitchRef,
}: UseHostsControllerDeps) {
  const [hosts, setHosts] = useState<HostProfile[]>([]);
  const [activeHostId, setActiveHostId] = useState<string>('local');
  const [activeHostName, setActiveHostName] = useState<string>('This computer');
  const [activeHostTransport, setActiveHostTransport] = useState<string>('local');
  const [loadingHosts, setLoadingHosts] = useState<boolean>(false);
  const [switchingHost, setSwitchingHost] = useState<boolean>(false);
  const [startingLocalHost, setStartingLocalHost] = useState<boolean>(false);

  const hostSwitchSeqRef = useRef(0);
  const activeHostRef = useRef('local');
  activeHostRef.current = activeHostId;
  const activeHostNameRef = useRef<string>(activeHostName);
  activeHostNameRef.current = activeHostName;

  const refreshHosts = useCallback(
    async (explicitClient?: ModexWSClient) => {
      const c = explicitClient ?? clientRef.current;
      if (!c) return;
      const seq = hostSwitchSeqRef.current;
      setLoadingHosts(true);
      try {
        const res = await c.listHosts();
        setHosts(res.hosts ?? []);
        if (seq === hostSwitchSeqRef.current) {
          if (res.active_host_id) setActiveHostId(res.active_host_id);
          if (res.active_host_name) setActiveHostName(res.active_host_name);
          if (res.active_host_transport) setActiveHostTransport(res.active_host_transport);
        }
      } catch (err) {
        if (!explicitClient) {
          pushToast(err instanceof Error ? err.message : 'Failed loading saved hosts', true);
        }
      } finally {
        setLoadingHosts(false);
      }
    },
    [clientRef, pushToast],
  );

  const connectHost = useCallback(
    async (id: string) => {
      const c = clientRef.current;
      if (!c) return;
      const seq = ++hostSwitchSeqRef.current;
      setSwitchingHost(true);
      try {
        const res = await c.connectHost(id);
        if (seq !== hostSwitchSeqRef.current) return;
        if (activeHostRef.current !== res.host_id) {
          resetForHostSwitchRef.current(res.host_id, res.host_name, res.host_transport);
        }
        await refreshHosts(c);
      } catch (err) {
        if (seq === hostSwitchSeqRef.current) {
          pushToast(err instanceof Error ? err.message : 'Failed switching host', true);
        }
      } finally {
        if (seq === hostSwitchSeqRef.current) {
          setSwitchingHost(false);
        }
      }
    },
    [clientRef, pushToast, refreshHosts, resetForHostSwitchRef],
  );

  const saveHost = useCallback(
    async (input: HostSaveInput) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      const res = await c.saveHost(input);
      await refreshHosts(c);
      return res.host;
    },
    [clientRef, refreshHosts],
  );

  const deleteHost = useCallback(
    async (id: string) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      const res = await c.deleteHost(id);
      await refreshHosts(c);
      return res;
    },
    [clientRef, refreshHosts],
  );

  const testHost = useCallback(
    async (id: string) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      return c.testHost(id);
    },
    [clientRef],
  );

  const parsePairUri = useCallback(
    async (uri: string) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      return c.parsePairUri(uri);
    },
    [clientRef],
  );

  const discoverRelayHosts = useCallback(
    async (req: { host_id?: string; relay_url: string; relay_tls_pin?: string; relay_token?: string }) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      return c.discoverRelayHosts(req);
    },
    [clientRef],
  );

  const retryHostConnection = useCallback(async () => {
    if (isTauriRuntime()) {
      try {
        const nextCfg = await restartTauriBridge();
        clientRef.current?.updateConfig(nextCfg);
        return;
      } catch (err) {
        pushToast(err instanceof Error ? err.message : 'Bridge restart failed', true);
      }
    }
    clientRef.current?.reconnectNow();
  }, [clientRef, pushToast]);

  const startLocalHost = useCallback(async () => {
    const c = clientRef.current;
    if (!c) return;
    setStartingLocalHost(true);
    try {
      await c.startLocalHost();
    } catch (err) {
      pushToast(err instanceof Error ? err.message : 'Failed starting local host', true);
    } finally {
      setStartingLocalHost(false);
    }
  }, [clientRef, pushToast]);

  const refreshHostsRef = useRef(refreshHosts);
  const connectHostRef = useRef(connectHost);
  refreshHostsRef.current = refreshHosts;
  connectHostRef.current = connectHost;

  const applyExternalHostSwitch = useCallback(
    async (hostId: string, hostName: string, hostTransport: string) => {
      hostSwitchSeqRef.current++;
      setSwitchingHost(false);
      if (activeHostRef.current !== hostId) {
        resetForHostSwitchRef.current(hostId, hostName, hostTransport);
      }
      await refreshHosts();
    },
    [refreshHosts, resetForHostSwitchRef],
  );

  return {
    hosts,
    activeHostId,
    activeHostName,
    activeHostTransport,
    loadingHosts,
    switchingHost,
    startingLocalHost,
    setActiveHostId,
    setActiveHostName,
    setActiveHostTransport,
    activeHostRef,
    activeHostNameRef,
    refreshHosts,
    connectHost,
    applyExternalHostSwitch,
    saveHost,
    deleteHost,
    testHost,
    parsePairUri,
    discoverRelayHosts,
    startLocalHost,
    retryHostConnection,
    refreshHostsRef,
    connectHostRef,
  };
}
