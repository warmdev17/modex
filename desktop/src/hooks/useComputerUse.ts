import { useCallback, useEffect, useRef, useState } from 'react';
import {
  parseComputerStatus,
  type ComputerUseAction,
  type ComputerUseConfig,
  type ComputerUseConfigPatch,
  type ComputerUseFrame,
  type ComputerUseInputRequest,
  type ComputerUseSession,
  type ComputerUseStatus,
  type ComputerUseTakeoverAlert,
} from '../lib/computerUse';
import type { HubEventMsg, ModexWSClient } from '../lib/wsClient';

const MAX_RECENT_ACTIONS = 40;

export type ComputerEventListener = (ev: HubEventMsg) => void;

export interface UseComputerUseOptions {
  client: ModexWSClient | null;
  connected: boolean;
  computerSupported: boolean;
  activeHostId: string;
  panelOpen: boolean;
  subscribeComputerEvents: (listener: ComputerEventListener) => () => void;
  onToast?: (msg: string, isError?: boolean) => void;
}

function isWindowCurrentlyHidden(): boolean {
  if (typeof document === 'undefined') return false;
  return document.hidden || document.documentElement.dataset.windowHidden === 'true';
}

export function useComputerUse({
  client,
  connected,
  computerSupported,
  activeHostId,
  panelOpen,
  subscribeComputerEvents,
  onToast,
}: UseComputerUseOptions) {
  const [status, setStatus] = useState<ComputerUseStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [frame, setFrame] = useState<ComputerUseFrame | null>(null);
  const [recentActions, setRecentActions] = useState<ComputerUseAction[]>([]);
  const [takeoverAlert, setTakeoverAlert] = useState<ComputerUseTakeoverAlert | null>(null);
  const [watching, setWatching] = useState(false);
  const [hidden, setHidden] = useState<boolean>(() => isWindowCurrentlyHidden());

  const clientRef = useRef(client);
  clientRef.current = client;
  const watchingRef = useRef(false);
  watchingRef.current = watching;
  const hiddenRef = useRef(hidden);
  hiddenRef.current = hidden;
  const hostGenRef = useRef(0);

  const resetState = useCallback(() => {
    hostGenRef.current += 1;
    setStatus(null);
    setLoading(false);
    setBusy(false);
    setError('');
    setFrame(null);
    setRecentActions([]);
    setTakeoverAlert(null);
    setWatching(false);
  }, []);

  useEffect(() => {
    resetState();
  }, [activeHostId, resetState]);

  const refreshStatus = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !connected || !computerSupported) return null;
    const gen = hostGenRef.current;
    setLoading(true);
    try {
      const res = await c.call<unknown>('computer/status', {});
      if (hostGenRef.current !== gen) return null;
      const parsed = parseComputerStatus(res);
      if (parsed) {
        setStatus(parsed);
        setRecentActions(parsed.recent_actions.slice(-MAX_RECENT_ACTIONS));
        if (!parsed.session || parsed.session.state === 'stopped') {
          setFrame(null);
          setTakeoverAlert(null);
        }
        setError('');
      }
      return parsed;
    } catch (err) {
      if (hostGenRef.current === gen) {
        setError(err instanceof Error ? err.message : String(err));
      }
      return null;
    } finally {
      if (hostGenRef.current === gen) {
        setLoading(false);
      }
    }
  }, [computerSupported, connected]);

  useEffect(() => {
    if (connected && computerSupported && client) {
      void refreshStatus();
    } else if (!connected || !computerSupported) {
      setWatching(false);
    }
  }, [client, computerSupported, connected, refreshStatus]);

  // Track browser visibility and Tauri tray hibernation (`data-window-hidden`).
  useEffect(() => {
    if (typeof document === 'undefined') return;
    const sync = () => setHidden(isWindowCurrentlyHidden());
    document.addEventListener('visibilitychange', sync);
    const observer = new MutationObserver(sync);
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-window-hidden'],
    });
    return () => {
      document.removeEventListener('visibilitychange', sync);
      observer.disconnect();
    };
  }, []);

  // Subscribe to computer/* streaming events directly from the store.
  useEffect(() => {
    if (typeof subscribeComputerEvents !== 'function') return undefined;
    return subscribeComputerEvents((ev) => {
      const p = ev.params ?? {};
      if (ev.event === 'computer/session/updated') {
        const sess = p as unknown as ComputerUseSession;
        if (!sess || typeof sess.id !== 'string') return;
        const nextSess = sess.state === 'stopped' ? null : sess;
        setStatus((prev) => (prev ? { ...prev, session: nextSess } : prev));
        if (!nextSess) {
          setFrame(null);
          setTakeoverAlert(null);
        } else if (nextSess.state !== 'takeover') {
          setTakeoverAlert(null);
        }
        return;
      }
      if (ev.event === 'computer/action') {
        const act = p as unknown as ComputerUseAction;
        if (!act || typeof act.seq !== 'number') return;
        setRecentActions((prev) => {
          const next = prev.some((it) => it.seq === act.seq) ? prev : [...prev, act];
          return next.length > MAX_RECENT_ACTIONS ? next.slice(-MAX_RECENT_ACTIONS) : next;
        });
        return;
      }
      if (ev.event === 'computer/frame') {
        if (!watchingRef.current || hiddenRef.current) return;
        const fr = p as unknown as ComputerUseFrame;
        if (fr && typeof fr.data_base64 === 'string' && fr.data_base64.length > 0) {
          setFrame(fr);
        }
        return;
      }
      if (ev.event === 'computer/takeover_required') {
        const reason = typeof p.reason === 'string' ? p.reason : 'Human assistance requested';
        const sessionId = typeof p.session_id === 'string' ? p.session_id : '';
        const ts = typeof p.timestamp_ms === 'number' ? p.timestamp_ms : Date.now();
        setTakeoverAlert({ session_id: sessionId, reason, timestamp_ms: ts });
      }
    });
  }, [subscribeComputerEvents]);

  // Manage adaptive stream watching strictly while panel is visible and live.
  const shouldWatch =
    panelOpen &&
    connected &&
    computerSupported &&
    Boolean(status?.config.enabled) &&
    Boolean(status?.session && status.session.state !== 'stopped') &&
    !hidden;

  useEffect(() => {
    const c = clientRef.current;
    if (!c || !connected || !computerSupported) {
      setWatching(false);
      return;
    }
    if (shouldWatch) {
      setWatching(true);
      void c.call('computer/stream/set', { watching: true, paused: false }).catch(() => undefined);
      void c
        .call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
        .then((res) => {
          if (res?.frame && res.frame.data_base64) {
            setFrame(res.frame);
          }
        })
        .catch(() => undefined);
      return () => {
        setWatching(false);
        void c.call('computer/stream/set', { watching: false, paused: true }).catch(() => undefined);
      };
    }
    setWatching(false);
    if (status?.session) {
      void c.call('computer/stream/set', { watching: false, paused: true }).catch(() => undefined);
    }
    return undefined;
  }, [computerSupported, connected, shouldWatch, status?.session?.id]);

  const updateConfig = useCallback(
    async (patch: ComputerUseConfigPatch) => {
      const c = clientRef.current;
      if (!c || !connected) return null;
      setBusy(true);
      try {
        const res = await c.call<{ config?: ComputerUseConfig }>('computer/config/set', { ...patch });
        if (res?.config) {
          setStatus((prev) =>
            prev
              ? {
                  ...prev,
                  config: res.config!,
                  config_warning: undefined,
                  session: res.config!.enabled ? prev.session : null,
                }
              : prev,
          );
          if (!res.config.enabled) {
            setFrame(null);
            setTakeoverAlert(null);
          }
        }
        setError('');
        await refreshStatus();
        return res?.config ?? null;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
        return null;
      } finally {
        setBusy(false);
      }
    },
    [connected, onToast, refreshStatus],
  );

  const startSandbox = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !connected) return null;
    setBusy(true);
    try {
      const res = await c.call<{ session?: ComputerUseSession }>('computer/session/start', {});
      if (res?.session) {
        setStatus((prev) => (prev ? { ...prev, session: res.session! } : prev));
      }
      setError('');
      return res?.session ?? null;
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      onToast?.(msg, true);
      return null;
    } finally {
      setBusy(false);
    }
  }, [connected, onToast]);

  const stopSandbox = useCallback(
    async (reason?: string) => {
      const c = clientRef.current;
      if (!c || !connected) return;
      setBusy(true);
      try {
        await c.call('computer/session/stop', reason ? { reason } : {});
        setStatus((prev) => (prev ? { ...prev, session: null } : prev));
        setFrame(null);
        setTakeoverAlert(null);
        setError('');
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
      } finally {
        setBusy(false);
      }
    },
    [connected, onToast],
  );

  const launchApp = useCallback(
    async (req: { preset: 'browser' | 'terminal' | 'custom'; url?: string; executable?: string; args?: string[] }) => {
      const c = clientRef.current;
      if (!c || !connected) return null;
      setBusy(true);
      try {
        const res = await c.call<{ app?: unknown }>('computer/session/launch', req);
        setError('');
        void c
          .call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
          .then((fr) => {
            if (fr?.frame?.data_base64) setFrame(fr.frame);
          })
          .catch(() => undefined);
        window.setTimeout(() => {
          void c
            .call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
            .then((fr) => {
              if (fr?.frame?.data_base64) setFrame(fr.frame);
            })
            .catch(() => undefined);
        }, 800);
        return res?.app ?? null;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
        return null;
      } finally {
        setBusy(false);
      }
    },
    [connected, onToast],
  );

  const setTakeover = useCallback(
    async (active: boolean, reason?: string) => {
      const c = clientRef.current;
      if (!c || !connected) return null;
      setBusy(true);
      try {
        const res = await c.call<{ session?: ComputerUseSession }>('computer/takeover/set', {
          active,
          ...(reason ? { reason } : {}),
        });
        if (res?.session) {
          setStatus((prev) => (prev ? { ...prev, session: res.session! } : prev));
        }
        if (!active) setTakeoverAlert(null);
        setError('');
        return res?.session ?? null;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
        return null;
      } finally {
        setBusy(false);
      }
    },
    [connected, onToast],
  );

  const panicStop = useCallback(
    async (terminate: boolean) => {
      const c = clientRef.current;
      if (!c || !connected) return;
      setBusy(true);
      try {
        const res = await c.call<{ session?: ComputerUseSession }>('computer/panic_stop', { terminate });
        if (terminate) {
          setStatus((prev) => (prev ? { ...prev, session: null } : prev));
          setFrame(null);
          setTakeoverAlert(null);
        } else if (res?.session) {
          setStatus((prev) => (prev ? { ...prev, session: res.session! } : prev));
        }
        setError('');
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
      } finally {
        setBusy(false);
      }
    },
    [connected, onToast],
  );

  const sendInput = useCallback(
    async (req: ComputerUseInputRequest) => {
      const c = clientRef.current;
      if (!c || !connected) return null;
      try {
        const res = await c.call<{ action?: ComputerUseAction }>('computer/input', { ...req });
        return res?.action ?? null;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
        return null;
      }
    },
    [connected, onToast],
  );

  const clipboardGet = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !connected) return '';
    try {
      const res = await c.call<{ text?: string }>('computer/clipboard/get', {});
      return typeof res?.text === 'string' ? res.text : '';
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      onToast?.(msg, true);
      return '';
    }
  }, [connected, onToast]);

  const clipboardSet = useCallback(
    async (text: string) => {
      const c = clientRef.current;
      if (!c || !connected) return false;
      try {
        await c.call('computer/clipboard/set', { text });
        return true;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        onToast?.(msg, true);
        return false;
      }
    },
    [connected, onToast],
  );

  const dismissTakeoverAlert = useCallback(() => setTakeoverAlert(null), []);

  return {
    status,
    loading,
    busy,
    error,
    frame,
    recentActions,
    takeoverAlert,
    watching,
    refreshStatus,
    updateConfig,
    startSandbox,
    stopSandbox,
    launchApp,
    setTakeover,
    panicStop,
    sendInput,
    clipboardGet,
    clipboardSet,
    dismissTakeoverAlert,
  };
}
