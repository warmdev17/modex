import type React from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { Dict } from '../i18n/strings';
import { focusTauriMainWindow } from '../lib/bridgeConfig';
import {
  NOTIFICATION_DEDUP_STORAGE_KEY,
  NOTIFICATION_DEDUP_TTL_MS,
  NotificationDeduplicator,
  canonicalDedupKey,
  canonicalEventDedupKey,
  evaluateHubNotificationEvent,
  type InAppNotificationItem,
  type NotificationClickPayload,
} from '../lib/notifications';
import { configureCustomModexSound, playModexSound, playModexSoundAsync } from '../lib/notificationSound';
import type { OrchestratorRun, SessionItem } from '../lib/types';
import type { HubEventMsg, ModexWSClient } from '../lib/wsClient';
import type { PersistedPrefs } from './prefs';

const MAX_KNOWN_DECISION_THREADS = 512;

function rememberDecisionThread(map: Map<string, string>, decisionId: string, threadId: string): void {
  if (map.has(decisionId)) {
    map.delete(decisionId);
  }
  map.set(decisionId, threadId);
  while (map.size > MAX_KNOWN_DECISION_THREADS) {
    const oldest = map.keys().next().value;
    if (oldest === undefined) break;
    map.delete(oldest);
  }
}

export interface UseNotificationsControllerDeps {
  t: Dict;
  client: ModexWSClient | null;
  clientRef: React.MutableRefObject<ModexWSClient | null>;
  prefsRef: React.MutableRefObject<PersistedPrefs>;
  customSoundPath: string;
  onUpdatePrefs: React.Dispatch<React.SetStateAction<PersistedPrefs>>;
  pushToast: (text: string, isError?: boolean) => void;
  activeHostRef: React.MutableRefObject<string>;
  activeHostNameRef: React.MutableRefObject<string>;
  activeThreadRef: React.MutableRefObject<string>;
  activeOrchRunRef: React.MutableRefObject<string>;
  activeAgentRef: React.MutableRefObject<string>;
  homeAgentRef: React.MutableRefObject<string>;
  orchestratorRunsRef: React.MutableRefObject<OrchestratorRun[]>;
  sessionsRef: React.MutableRefObject<SessionItem[]>;
  bootstrapSyncedRef: React.MutableRefObject<boolean>;
  pendingCrossHostNavRef: React.MutableRefObject<NotificationClickPayload | null>;
  connectHostRef: React.MutableRefObject<(id: string) => Promise<void>>;
  openOrchRunRef: React.MutableRefObject<((runId: string) => Promise<void>) | null>;
  openThreadRef: React.MutableRefObject<(threadId: string, opts?: { agent?: string; workspace?: string }) => Promise<void>>;
}

export function useNotificationsController({
  t,
  client,
  clientRef,
  prefsRef,
  customSoundPath,
  onUpdatePrefs,
  pushToast,
  activeHostRef,
  activeHostNameRef,
  activeThreadRef,
  activeOrchRunRef,
  activeAgentRef,
  homeAgentRef,
  orchestratorRunsRef,
  sessionsRef,
  bootstrapSyncedRef,
  pendingCrossHostNavRef,
  connectHostRef,
  openOrchRunRef,
  openThreadRef,
}: UseNotificationsControllerDeps) {
  const [inAppNotifications, setInAppNotifications] = useState<InAppNotificationItem[]>([]);
  const [customSoundRev, setCustomSoundRev] = useState<number>(0);
  const notifSeqRef = useRef(1);
  const notifDedupRef = useRef<NotificationDeduplicator>(null as unknown as NotificationDeduplicator);
  if (notifDedupRef.current === null) {
    notifDedupRef.current = new NotificationDeduplicator(256, {
      storageKey: NOTIFICATION_DEDUP_STORAGE_KEY,
      ttlMs: NOTIFICATION_DEDUP_TTL_MS,
    });
  }
  const knownDecisionThreadsRef = useRef<Map<string, string>>(new Map());
  const knownOrchRunStatusRef = useRef<Map<string, string>>(new Map());
  const windowFocusedRef = useRef<boolean>(
    typeof document !== 'undefined'
      ? (typeof document.hasFocus === 'function' ? document.hasFocus() : true) && !document.hidden
      : true,
  );
  const handleNotificationClickRef = useRef<(payload: NotificationClickPayload) => Promise<void>>(async () => {});

  useEffect(() => {
    const syncFocus = () => {
      if (typeof document === 'undefined') return;
      const focused = (typeof document.hasFocus === 'function' ? document.hasFocus() : true) && !document.hidden;
      windowFocusedRef.current = focused;
    };
    window.addEventListener('focus', syncFocus);
    window.addEventListener('blur', syncFocus);
    document.addEventListener('visibilitychange', syncFocus);
    return () => {
      window.removeEventListener('focus', syncFocus);
      window.removeEventListener('blur', syncFocus);
      document.removeEventListener('visibilitychange', syncFocus);
    };
  }, []);

  const dismissInAppNotification = useCallback((id: number) => {
    setInAppNotifications((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const dismissNotificationsForTarget = useCallback((threadId?: string, orchRunId?: string, decisionId?: string) => {
    const cleanTid = threadId?.trim() ?? '';
    const cleanRun = orchRunId?.trim() ?? '';
    const cleanDec = decisionId?.trim() ?? '';
    if (!cleanTid && !cleanRun && !cleanDec) return;
    if (cleanDec) {
      const decThread = cleanTid || knownDecisionThreadsRef.current.get(cleanDec) || '';
      if (decThread) {
        notifDedupRef.current?.markResolved(
          canonicalDedupKey(activeHostRef.current, 'decision_required', decThread, cleanDec),
        );
      }
    }
    setInAppNotifications((prev) =>
      prev.filter((item) => {
        if (item.isTest) return true;
        if (cleanDec && item.decisionId === cleanDec) return false;
        if (cleanRun && item.navOrchRunId === cleanRun) return false;
        if (cleanTid && (item.threadId === cleanTid || item.navThreadId === cleanTid)) return false;
        return true;
      }),
    );
  }, [activeHostRef]);

  const enqueueInAppBanner = useCallback((nextItem: InAppNotificationItem) => {
    setInAppNotifications((prev) => {
      const filtered = nextItem.isTest
        ? prev
        : prev.filter(
            (existing) =>
              existing.isTest ||
              existing.hostId !== nextItem.hostId ||
              existing.threadId !== nextItem.threadId ||
              existing.navOrchRunId !== nextItem.navOrchRunId ||
              existing.kind !== nextItem.kind ||
              existing.decisionId !== nextItem.decisionId,
          );
      return [nextItem, ...filtered].slice(0, 8);
    });
  }, []);

  const dispatchOSAlert = useCallback(
    (
      heading: string,
      body: string,
      tag: string,
      urgency: 'normal' | 'critical',
      sound: boolean,
      nav: NotificationClickPayload,
    ) => {
      const c = clientRef.current;
      const fireBrowserFallback = () => {
        if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return;
        try {
          const n = new Notification(heading, { body: body.replace(/\n+/g, ' · '), tag });
          n.onclick = () => {
            window.focus();
            void handleNotificationClickRef.current(nav);
            n.close();
          };
        } catch {
          // Ignore browser Notification runtime restrictions
        }
      };

      if (!c) {
        fireBrowserFallback();
        return;
      }
      void c
        .sendNotification({
          title: heading,
          body,
          tag,
          urgency,
          sound,
          thread_id: nav.thread_id,
          orch_run_id: nav.orch_run_id,
          host_id: nav.host_id,
          decision_id: nav.decision_id,
        })
        .then((res) => {
          if (!res.native_os) {
            fireBrowserFallback();
          }
        })
        .catch(() => {
          fireBrowserFallback();
        });
    },
    [clientRef],
  );

  const syncKnownOrchRuns = useCallback((runs: OrchestratorRun[]) => {
    const next = new Map<string, string>();
    for (const run of runs) {
      if (run.id && run.status) {
        next.set(run.id, run.status.trim().toLowerCase());
      }
    }
    knownOrchRunStatusRef.current = next;
  }, []);

  const clearKnownOrchRuns = useCallback(() => {
    knownOrchRunStatusRef.current.clear();
  }, []);

  const evaluateAndEmitHubNotification = useCallback(
    (ev: HubEventMsg) => {
      if (ev.snapshot || !bootstrapSyncedRef.current) {
        const dedupKey = canonicalEventDedupKey(activeHostRef.current, ev.event, ev.params);
        if (dedupKey) {
          notifDedupRef.current?.recordSeen(dedupKey);
        }
        if (ev.event === 'decision/required') {
          const tid = String(ev.params.thread_id ?? ev.params.threadId ?? '').trim();
          const decId = String(ev.params.decision_id ?? '').trim();
          if (tid && decId) rememberDecisionThread(knownDecisionThreadsRef.current, decId, tid);
        }
        if (ev.event === 'orchestrator/run/updated') {
          const runObj = ev.params.run && typeof ev.params.run === 'object'
            ? (ev.params.run as Record<string, unknown>)
            : ev.params;
          const rid = String(runObj.id ?? ev.params.run_id ?? '').trim();
          const st = String(runObj.status ?? '').trim().toLowerCase();
          if (rid && st) knownOrchRunStatusRef.current.set(rid, st);
        }
        return;
      }
      if (ev.event === 'decision/required') {
        const tid = String(ev.params.thread_id ?? ev.params.threadId ?? '').trim();
        const decId = String(ev.params.decision_id ?? '').trim();
        if (tid && decId) rememberDecisionThread(knownDecisionThreadsRef.current, decId, tid);
      }
      const decision = evaluateHubNotificationEvent(
        ev.event,
        ev.params,
        {
          hostId: activeHostRef.current,
          hostName: activeHostNameRef.current,
          activeThreadId: activeThreadRef.current,
          activeOrchRunId: activeOrchRunRef.current,
          focused: windowFocusedRef.current,
          lang: prefsRef.current.lang,
          threadTitle: (tid) => sessionsRef.current.find((s) => s.id === tid)?.title ?? '',
          threadAgent: (tid) => sessionsRef.current.find((s) => s.id === tid)?.agent ?? '',
          orchRunForStep: (tid) => {
            for (const run of orchestratorRunsRef.current) {
              const src = (run.sourceThreadId || run.brief?.sourceThreadId || '').trim();
              if (src && src === tid) continue;
              const matchStep = run.steps?.find((s) => s.threadId === tid);
              if (matchStep) {
                return { runId: run.id, title: run.title || run.goal, agent: matchStep.agent };
              }
              const rt = run.roleThreads ? Object.values(run.roleThreads).find((v) => v?.threadId === tid) : undefined;
              if (rt) {
                return { runId: run.id, title: run.title || run.goal, agent: rt.agent };
              }
            }
            return null;
          },
          isOrchStep: (tid) =>
            orchestratorRunsRef.current.some(
              (run) =>
                (run.sourceThreadId || run.brief?.sourceThreadId || '').trim() !== tid &&
                (run.steps?.some((s) => s.threadId === tid) ||
                  (run.roleThreads ? Object.values(run.roleThreads).some((v) => v?.threadId === tid) : false)),
            ),
          previousOrchRunStatus: (rid) => knownOrchRunStatusRef.current.get(rid),
        },
        prefsRef.current.notifications,
        notifDedupRef.current!,
      );
      if (ev.event === 'orchestrator/run/updated') {
        const runObj = ev.params.run && typeof ev.params.run === 'object'
          ? (ev.params.run as Record<string, unknown>)
          : ev.params;
        const rid = String(runObj.id ?? ev.params.run_id ?? '').trim();
        const st = String(runObj.status ?? '').trim().toLowerCase();
        if (rid && st) knownOrchRunStatusRef.current.set(rid, st);
      }
      if (!decision) return;

      const hostId = activeHostRef.current;
      const soundEnabled = prefsRef.current.notifications.sound;
      let playedCustom = false;
      if (decision.showInApp || decision.sendOS) {
        if (soundEnabled) {
          playedCustom = playModexSound('notify');
        }
      } else if (decision.playInChatSound) {
        playModexSound('chime');
      }
      if (decision.showInApp) {
        enqueueInAppBanner({
          id: notifSeqRef.current++,
          hostId,
          hostName: activeHostNameRef.current,
          threadId: decision.threadId,
          navThreadId: decision.navThreadId,
          navOrchRunId: decision.navOrchRunId,
          decisionId: decision.decisionId,
          decisionKind: decision.decisionKind,
          turnId: decision.turnId,
          agent: decision.agent,
          kind: decision.bannerKind,
          heading: decision.heading,
          body: decision.body,
          createdAtMs: Date.now(),
        });
      }
      if (decision.sendOS) {
        dispatchOSAlert(
          decision.heading,
          decision.body,
          decision.tag,
          decision.urgency,
          soundEnabled && !playedCustom,
          {
            thread_id: decision.navThreadId,
            orch_run_id: decision.navOrchRunId,
            host_id: hostId,
            decision_id: decision.decisionId,
          },
        );
      }
    },
    [
      activeHostNameRef,
      activeHostRef,
      activeOrchRunRef,
      activeThreadRef,
      bootstrapSyncedRef,
      dispatchOSAlert,
      enqueueInAppBanner,
      orchestratorRunsRef,
      prefsRef,
      sessionsRef,
    ],
  );

  handleNotificationClickRef.current = async (payload: NotificationClickPayload) => {
    void focusTauriMainWindow();
    if (typeof window !== 'undefined' && typeof window.focus === 'function') {
      window.focus();
    }
    if (payload.host_id && payload.host_id !== activeHostRef.current) {
      pendingCrossHostNavRef.current = payload;
      await connectHostRef.current(payload.host_id);
      return;
    }
    if (payload.orch_run_id && openOrchRunRef.current) {
      await openOrchRunRef.current(payload.orch_run_id);
      return;
    }
    if (payload.thread_id) {
      const sess = sessionsRef.current.find((s) => s.id === payload.thread_id);
      await openThreadRef.current(payload.thread_id, {
        agent: sess?.agent,
        workspace: sess?.workspace,
      });
    }
  };

  const openInAppNotification = async (item: InAppNotificationItem) => {
    dismissInAppNotification(item.id);
    await handleNotificationClickRef.current({
      host_id: item.hostId,
      thread_id: item.navThreadId,
      orch_run_id: item.navOrchRunId,
      decision_id: item.decisionId,
    });
  };

  const sendTestNotification = async () => {
    const testHeading = t.notifTestHeading;
    const testBody = t.notifTestBody;
    enqueueInAppBanner({
      id: notifSeqRef.current++,
      hostId: activeHostRef.current,
      hostName: activeHostNameRef.current,
      threadId: '',
      navThreadId: '',
      navOrchRunId: '',
      decisionId: '',
      decisionKind: '',
      turnId: '',
      agent: activeAgentRef.current || homeAgentRef.current || 'claude',
      kind: 'turn_completed',
      heading: testHeading,
      body: testBody,
      isTest: true,
      createdAtMs: Date.now(),
    });
    const playedCustom = prefsRef.current.notifications.sound ? playModexSound('notify') : false;
    dispatchOSAlert(
      testHeading,
      testBody,
      'modex:test',
      'normal',
      prefsRef.current.notifications.sound && !playedCustom,
      { host_id: activeHostRef.current },
    );
  };

  useEffect(() => {
    const cleanPath = customSoundPath.trim();
    if (!cleanPath || !client) {
      configureCustomModexSound(null);
      return;
    }
    configureCustomModexSound({
      key: `${cleanPath}|${customSoundRev}`,
      loadBytes: () => client.fetchNotificationSound(),
    });
  }, [client, customSoundPath, customSoundRev]);

  const previewNotificationSound = useCallback(async () => {
    const res = await playModexSoundAsync('notify', { ignoreCooldown: true });
    if (res.usedFallback) {
      pushToast(`${t.notifSoundLoadError}${res.error ? ` (${res.error})` : ''}`, true);
    }
  }, [pushToast, t.notifSoundLoadError]);

  const uploadNotificationSound = useCallback(
    async (file: File) => {
      const c = clientRef.current;
      if (!c) {
        pushToast(t.notifSoundUploadError, true);
        return;
      }
      try {
        const bundle = await c.uploadNotificationSound(file);
        const nextCustomPath = bundle.shared.notifications.custom_sound_path?.trim() ?? '';
        onUpdatePrefs((prev) => ({
          ...prev,
          notifications: {
            ...prev.notifications,
            custom_sound_path: nextCustomPath || undefined,
          },
        }));
        setCustomSoundRev((r) => r + 1);
        configureCustomModexSound(
          nextCustomPath
            ? {
                key: `${nextCustomPath}|${customSoundRev + 1}`,
                loadBytes: () => c.fetchNotificationSound(),
              }
            : null,
        );
        const res = await playModexSoundAsync('notify', { ignoreCooldown: true });
        if (res.usedFallback) {
          pushToast(`${t.notifSoundLoadError}${res.error ? ` (${res.error})` : ''}`, true);
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : t.notifSoundUploadError;
        pushToast(`${t.notifSoundUploadError}: ${msg}`, true);
      }
    },
    [clientRef, customSoundRev, onUpdatePrefs, pushToast, t.notifSoundLoadError, t.notifSoundUploadError],
  );

  const selectCustomSoundPath = useCallback(
    async (rawPath: string) => {
      const cleanPath = rawPath.trim();
      if (!cleanPath) return;
      const nextNotif = {
        ...prefsRef.current.notifications,
        custom_sound_path: cleanPath,
      };
      onUpdatePrefs((prev) => ({
        ...prev,
        notifications: {
          ...prev.notifications,
          custom_sound_path: cleanPath,
        },
      }));
      const c = clientRef.current;
      if (c) {
        try {
          await c.saveConfig({
            shared: {
              notifications: {
                ...nextNotif,
                custom_sound_path: cleanPath,
              },
            },
          });
        } catch (err) {
          const msg = err instanceof Error ? err.message : t.notifSoundUploadError;
          pushToast(`${t.notifSoundUploadError}: ${msg}`, true);
          return;
        }
        const nextRev = customSoundRev + 1;
        setCustomSoundRev(nextRev);
        configureCustomModexSound({
          key: `${cleanPath}|${nextRev}`,
          loadBytes: () => c.fetchNotificationSound(),
        });
      }
      const res = await playModexSoundAsync('notify', { ignoreCooldown: true });
      if (res.usedFallback) {
        pushToast(`${t.notifSoundLoadError}${res.error ? ` (${res.error})` : ''}`, true);
      }
    },
    [clientRef, customSoundRev, onUpdatePrefs, prefsRef, pushToast, t.notifSoundLoadError, t.notifSoundUploadError],
  );

  const openNotificationTarget = useCallback(
    (payload: NotificationClickPayload) => handleNotificationClickRef.current(payload),
    [],
  );

  return {
    inAppNotifications,
    setInAppNotifications,
    notifDedupRef,
    knownDecisionThreadsRef,
    dismissInAppNotification,
    dismissNotificationsForTarget,
    evaluateAndEmitHubNotification,
    syncKnownOrchRuns,
    clearKnownOrchRuns,
    handleNotificationClickRef,
    openNotificationTarget,
    openInAppNotification,
    sendTestNotification,
    previewNotificationSound,
    selectCustomSoundPath,
    uploadNotificationSound,
  };
}
