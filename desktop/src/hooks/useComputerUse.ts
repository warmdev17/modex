import { useCallback, useEffect, useRef, useState } from 'react';
import {
  activeBrowserTab,
  isBrowserTabStreamable,
  parseBrowserStatus,
  parseComputerStatus,
  parsePickedBrowserElement,
  type BrowserStatus,
  type ComputerUseAction,
  type ComputerUseConfig,
  type ComputerUseConfigPatch,
  type ComputerUseFrame,
  type ComputerUseInputRequest,
  type ComputerUseSession,
  type ComputerUseStatus,
  type ComputerUseTakeoverAlert,
  type ComputerViewSource,
  type PickedBrowserElement,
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
  const [browserTakeover, setBrowserTakeover] = useState(false);
  const [pickedElements, setPickedElements] = useState<PickedBrowserElement[]>([]);
  const [pickingElement, setPickingElement] = useState(false);
  const [hidden, setHidden] = useState<boolean>(() => isWindowCurrentlyHidden());

  const clientRef = useRef(client);
  clientRef.current = client;
  const frameRef = useRef<ComputerUseFrame | null>(null);
  frameRef.current = frame;
  const activeTabIdRef = useRef('');
  activeTabIdRef.current = status?.browser?.active_tab_id ?? '';
  const activeTabStreamableRef = useRef(false);
  const currentActiveTab = activeBrowserTab(status?.browser);
  activeTabStreamableRef.current = !status?.browser?.frozen && (currentActiveTab
    ? isBrowserTabStreamable(currentActiveTab)
    : Boolean(status?.browser?.internal_running));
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
    setBrowserTakeover(false);
    setPickedElements([]);
    setPickingElement(false);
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
      if (ev.event === 'computer/tabs/updated') {
        const br = parseBrowserStatus(p);
        if (!br) return;
        const liveIds = new Set(br.tabs.map((tab) => tab.id));
        const curFrame = frameRef.current;
        const isBrowserFrame = Boolean(
          curFrame && (curFrame.session_id.startsWith('ext:') || curFrame.session_id.startsWith('int:')),
        );
        const staleBrowserFrame = Boolean(
          isBrowserFrame &&
            curFrame &&
            (!liveIds.has(curFrame.session_id) ||
              (br.view_source === 'browser' && br.active_tab_id && curFrame.session_id !== br.active_tab_id)),
        );
        const isLiveBr = br.internal_running || (br.extension_connected && br.tabs.length > 0);
        const nextActiveTab = activeBrowserTab(br);
        const nextStreamable = !br.frozen && (nextActiveTab ? isBrowserTabStreamable(nextActiveTab) : br.internal_running);
        const becameStreamable = br.view_source === 'browser' && nextStreamable && !activeTabStreamableRef.current;
        const activeChanged = br.view_source === 'browser' && (br.active_tab_id ?? '') !== activeTabIdRef.current;
        if (staleBrowserFrame || (br.view_source === 'browser' && (!isLiveBr || !nextStreamable))) {
          setFrame(null);
        }
        if (!isLiveBr) {
          setBrowserTakeover(false);
        }
        setStatus((prev) => (prev ? { ...prev, browser: br } : prev));
        if (
          watchingRef.current &&
          !hiddenRef.current &&
          br.view_source === 'browser' &&
          isLiveBr &&
          nextStreamable &&
          (staleBrowserFrame || activeChanged || becameStreamable)
        ) {
          void clientRef.current
            ?.call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
            .then((res) => {
              if (res?.frame && res.frame.data_base64) {
                setFrame(res.frame);
              }
            })
            .catch(() => undefined);
        }
        return;
      }
      if (ev.event === 'computer/element_picked') {
        const el = parsePickedBrowserElement(p);
        if (!el) return;
        setPickingElement(false);
        setPickedElements((prev) => {
          const next = prev.filter((it) => it.id !== el.id && !(it.tab_id === el.tab_id && it.selector === el.selector));
          next.push(el);
          return next.slice(-4);
        });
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

  // Manage adaptive stream watching strictly while panel is visible and active source is live.
  const hasLiveSandbox = Boolean(status?.session && status.session.state !== 'stopped');
  const hasLiveBrowser = Boolean(
    status?.browser &&
      status.browser.view_source === 'browser' &&
      (status.browser.internal_running || (status.browser.extension_connected && status.browser.tabs.length > 0)),
  );
  const hasStreamableBrowser = Boolean(
    hasLiveBrowser &&
      !status?.browser?.frozen &&
      (currentActiveTab ? isBrowserTabStreamable(currentActiveTab) : status?.browser?.internal_running),
  );
  const shouldWatch =
    panelOpen &&
    connected &&
    computerSupported &&
    Boolean(status?.config.enabled) &&
    (hasLiveSandbox || hasStreamableBrowser) &&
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
  }, [
    computerSupported,
    connected,
    shouldWatch,
    status?.session?.id,
    status?.browser?.view_source,
    status?.browser?.active_tab_id,
  ]);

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
        setBrowserTakeover(active);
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
        setFrame(null);
        setBrowserTakeover(false);
        setTakeoverAlert(null);
        if (terminate) {
          setStatus((prev) =>
            prev
              ? {
                  ...prev,
                  session: null,
                  browser: prev.browser ? { ...prev.browser, frozen: false } : prev.browser,
                }
              : prev,
          );
        } else {
          setStatus((prev) =>
            prev
              ? {
                  ...prev,
                  ...(res?.session ? { session: res.session } : {}),
                  browser: prev.browser ? { ...prev.browser, frozen: true } : prev.browser,
                }
              : prev,
          );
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

  const applyBrowserPatch = useCallback((br?: BrowserStatus) => {
    if (!br) return;
    setStatus((prev) => (prev ? { ...prev, browser: br } : prev));
  }, []);

  const startInternalBrowser = useCallback(
    async (url?: string) => {
      const c = clientRef.current;
      if (!c || !connected) return null;
      setBusy(true);
      try {
        const res = await c.call<unknown>('computer/browser/start', url ? { url } : {});
        const br = parseBrowserStatus(res);
        applyBrowserPatch(br);
        setError('');
        void c
          .call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
          .then((fr) => {
            if (fr?.frame?.data_base64) setFrame(fr.frame);
          })
          .catch(() => undefined);
        return br ?? null;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
        return null;
      } finally {
        setBusy(false);
      }
    },
    [applyBrowserPatch, connected, onToast],
  );

  const stopInternalBrowser = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !connected) return;
    setBusy(true);
    try {
      const res = await c.call<unknown>('computer/browser/stop', {});
      applyBrowserPatch(parseBrowserStatus(res));
      setFrame(null);
      setBrowserTakeover(false);
      setError('');
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      onToast?.(msg, true);
    } finally {
      setBusy(false);
    }
  }, [applyBrowserPatch, connected, onToast]);

  const openBrowserTab = useCallback(
    async (source: 'extension' | 'internal' | '', url?: string) => {
      const c = clientRef.current;
      if (!c || !connected) return null;
      setBusy(true);
      try {
        const payload: Record<string, string> = {};
        if (source) payload.source = source;
        if (url?.trim()) payload.url = url.trim();
        const res = await c.call<{ browser?: unknown }>('computer/browser/open', payload);
        const br = parseBrowserStatus(res?.browser);
        applyBrowserPatch(br);
        setError('');
        return br ?? null;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
        return null;
      } finally {
        setBusy(false);
      }
    },
    [applyBrowserPatch, connected, onToast],
  );

  const selectBrowserTab = useCallback(
    async (tabId: string) => {
      const c = clientRef.current;
      if (!c || !connected) return;
      try {
        const res = await c.call<unknown>('computer/browser/select', { tab_id: tabId });
        const br = parseBrowserStatus(res);
        applyBrowserPatch(br);
        const tab = activeBrowserTab(br);
        const canFetch = !br?.frozen && (tab ? isBrowserTabStreamable(tab) : Boolean(br?.internal_running));
        if (canFetch) {
          void c
            .call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
            .then((fr) => {
              if (fr?.frame?.data_base64) setFrame(fr.frame);
            })
            .catch(() => undefined);
        } else {
          setFrame(null);
        }
      } catch (err) {
        onToast?.(err instanceof Error ? err.message : String(err), true);
      }
    },
    [applyBrowserPatch, connected, onToast],
  );

  const attachBrowserTab = useCallback(
    async (tabId: string) => {
      const c = clientRef.current;
      if (!c || !connected) return;
      setBusy(true);
      try {
        const res = await c.call<unknown>('computer/browser/select', { tab_id: tabId, attach: true });
        const br = parseBrowserStatus(res);
        applyBrowserPatch(br);
        setError('');
        const tab = activeBrowserTab(br);
        const canFetch = !br?.frozen && (tab ? isBrowserTabStreamable(tab) : Boolean(br?.internal_running));
        if (canFetch) {
          void c
            .call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
            .then((fr) => {
              if (fr?.frame?.data_base64) setFrame(fr.frame);
            })
            .catch(() => undefined);
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
      } finally {
        setBusy(false);
      }
    },
    [applyBrowserPatch, connected, onToast],
  );

  const navigateBrowserTab = useCallback(
    async (url: string, tabId?: string) => {
      const c = clientRef.current;
      if (!c || !connected) return;
      setBusy(true);
      try {
        const payload: Record<string, string> = { url };
        if (tabId) payload.tab_id = tabId;
        const res = await c.call<unknown>('computer/browser/navigate', payload);
        applyBrowserPatch(parseBrowserStatus(res));
        setError('');
        window.setTimeout(() => {
          void c
            .call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
            .then((fr) => {
              if (fr?.frame?.data_base64) setFrame(fr.frame);
            })
            .catch(() => undefined);
        }, 700);
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
      } finally {
        setBusy(false);
      }
    },
    [applyBrowserPatch, connected, onToast],
  );

  const closeBrowserTab = useCallback(
    async (tabId: string) => {
      const c = clientRef.current;
      if (!c || !connected) return;
      try {
        const res = await c.call<unknown>('computer/browser/close_tab', { tab_id: tabId });
        const br = parseBrowserStatus(res);
        if (br) {
          const liveIds = new Set(br.tabs.map((tab) => tab.id));
          const curFrame = frameRef.current;
          const isBrowserFrame = Boolean(
            curFrame && (curFrame.session_id.startsWith('ext:') || curFrame.session_id.startsWith('int:')),
          );
          const staleBrowserFrame = Boolean(
            isBrowserFrame &&
              curFrame &&
              (!liveIds.has(curFrame.session_id) ||
                (br.view_source === 'browser' && br.active_tab_id && curFrame.session_id !== br.active_tab_id)),
          );
          const isLiveBr = br.internal_running || (br.extension_connected && br.tabs.length > 0);
          const nextActiveTab = activeBrowserTab(br);
          const nextStreamable =
            !br.frozen && (nextActiveTab ? isBrowserTabStreamable(nextActiveTab) : br.internal_running);
          if (staleBrowserFrame || (br.view_source === 'browser' && (!isLiveBr || !nextStreamable))) {
            setFrame(null);
          }
          if (!isLiveBr) {
            setBrowserTakeover(false);
          }
          applyBrowserPatch(br);
        }
      } catch (err) {
        onToast?.(err instanceof Error ? err.message : String(err), true);
      }
    },
    [applyBrowserPatch, connected, onToast],
  );

  const clearBrowserProfile = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !connected) return;
    setBusy(true);
    try {
      const res = await c.call<unknown>('computer/browser/clear_profile', {});
      applyBrowserPatch(parseBrowserStatus(res));
      setFrame(null);
      setError('');
    } catch (err) {
      onToast?.(err instanceof Error ? err.message : String(err), true);
    } finally {
      setBusy(false);
    }
  }, [applyBrowserPatch, connected, onToast]);

  const setViewSource = useCallback(
    async (source: ComputerViewSource, tabId?: string) => {
      const c = clientRef.current;
      if (!c || !connected) return;
      try {
        const payload: Record<string, string> = { source };
        if (tabId) payload.tab_id = tabId;
        const res = await c.call<unknown>('computer/view/source', payload);
        const br = parseBrowserStatus(res);
        applyBrowserPatch(br);
        setFrame(null);
        const tab = activeBrowserTab(br);
        const canFetch = source !== 'browser' || (!br?.frozen && (tab ? isBrowserTabStreamable(tab) : Boolean(br?.internal_running)));
        if (canFetch) {
          void c
            .call<{ frame?: ComputerUseFrame }>('computer/frame', { force: true })
            .then((fr) => {
              if (fr?.frame?.data_base64) setFrame(fr.frame);
            })
            .catch(() => undefined);
        }
      } catch (err) {
        onToast?.(err instanceof Error ? err.message : String(err), true);
      }
    },
    [applyBrowserPatch, connected, onToast],
  );

  const pickBrowserElement = useCallback(
    async (x: number, y: number, tabId?: string) => {
      const c = clientRef.current;
      if (!c || !connected) return null;
      setPickingElement(true);
      try {
        const payload: Record<string, unknown> = {
          x: Math.max(0, Math.min(1000, Math.round(x))),
          y: Math.max(0, Math.min(1000, Math.round(y))),
        };
        if (tabId) payload.tab_id = tabId;
        const res = await c.call<{ element?: unknown }>('computer/browser/pick', payload);
        const el = parsePickedBrowserElement(res?.element);
        if (el) {
          setPickedElements((prev) => {
            const next = prev.filter((it) => it.id !== el.id && !(it.tab_id === el.tab_id && it.selector === el.selector));
            next.push(el);
            return next.slice(-4);
          });
        }
        setError('');
        return el;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setError(msg);
        onToast?.(msg, true);
        return null;
      } finally {
        setPickingElement(false);
      }
    },
    [connected, onToast],
  );

  const removePickedElement = useCallback((id: string) => {
    setPickedElements((prev) => prev.filter((it) => it.id !== id));
  }, []);

  const clearPickedElements = useCallback(() => {
    setPickedElements([]);
  }, []);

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
    browserTakeover,
    pickedElements,
    pickingElement,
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
    startInternalBrowser,
    stopInternalBrowser,
    openBrowserTab,
    selectBrowserTab,
    attachBrowserTab,
    navigateBrowserTab,
    closeBrowserTab,
    clearBrowserProfile,
    setViewSource,
    pickBrowserElement,
    removePickedElement,
    clearPickedElements,
    dismissTakeoverAlert,
  };
}
