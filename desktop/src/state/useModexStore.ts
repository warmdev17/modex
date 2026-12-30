import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { resolveBridgeConfig } from '../lib/bridgeConfig';
import { useFollowUpQueue } from './useFollowUpQueue';
import type { NotificationClickPayload } from '../lib/notifications';
import {
  decodeHistoryMessages,
  decodePromptIndex,
  extractSubagentsFromHistory,
  extractPendingPlanFromHistory,
  filterSidebarSessions,
  hasVisibleConversationMessages,
  mergeNewerHistoryMessages,
  mergeOlderHistoryMessages,
  mergeOlderSubagents,
  parseAgentsList,
  parseGitStatus,
  parseGoal,
  parseModelsList,
  parseOrchestratorRuns,
  parseProjectsList,
  parseSessionOptions,
  parseSessionPermissions,
  parseSlashCommands,
  parseThreadsList,
  parseThreadStatus,
  resolveActiveTurnStartedAt,
  settleHistoricalRunningTools,
} from '../lib/parsers';
import { ModexWSClient, type HubEventMsg, type HubStatusMsg } from '../lib/wsClient';
import type {
  AgentInfo,
  AttachmentItem,
  ChatMessage,
  DecisionItem,
  ModeOption,
  ModelInfo,
  PendingPlanItem,
  ProjectItem,
  PromptIndexEntry,
  SessionGoal,
  SessionItem,
  SessionOption,
  SessionPermissionState,
  SessionUsage,
  SlashCommand,
  SubagentItem,
  TakeoverPrompt,
  ToastItem,
  EffortOption,
} from '../lib/types';
import {
  bundleToPrefs,
  defaultDesktopPrefsSlice,
  normalizeDefaultAgent,
  prefsToConfigPatch,
  resolvePreferredHomeModel,
  shouldMigrateLegacyPrefs,
  syncInitialConfig,
  type PersistedPrefs,
} from './prefs';
import {
  addThreadId,
  agentSupportsTakeover,
  applyThreadsUpdatedToSessionList,
  isTakeoverError,
  isThreadNotLoaded,
  isThreadUnloadedError,
  mergeModelMetadata,
  removeThreadId,
} from './storeHelpers';
import { dispatchHubEvent } from './hubEventReducer';
import { useHostsController } from './useHostsController';
import { useNotificationsController } from './useNotificationsController';
import { useOrchestratorController } from './useOrchestratorController';
import { useSnippetsController } from './useSnippetsController';
import { useThemeAndPrefs } from './useThemeAndPrefs';
import { useThreadSessionActions } from './useThreadSessionActions';
import {
  ATTACHMENTS_STORAGE_KEY,
  DRAFTS_STORAGE_KEY,
  loadStoredAttachments,
  loadStoredDrafts,
  saveStoredAttachments,
  saveStoredDrafts,
  useHostBookmarks,
  useMessagesSearchCache,
  useSessionPersistence,
} from './useSessionPersistence';
import {
  RECENT_CHATS_STORAGE_KEY,
  loadStoredRecentChats,
  mergeRecentChatsCache,
  saveStoredRecentChats,
  useTrayRecentChats,
} from './useTrayRecentChats';

export type { PersistedPrefs };
export {
  bundleToPrefs,
  prefsToConfigPatch,
  shouldMigrateLegacyPrefs,
  syncInitialConfig,
  defaultDesktopPrefsSlice,
  applyThreadsUpdatedToSessionList,
  RECENT_CHATS_STORAGE_KEY,
  loadStoredRecentChats,
  saveStoredRecentChats,
  mergeRecentChatsCache,
  DRAFTS_STORAGE_KEY,
  ATTACHMENTS_STORAGE_KEY,
  loadStoredDrafts,
  saveStoredDrafts,
  loadStoredAttachments,
  saveStoredAttachments,
};

export function useModexStore() {
  const [client, setClient] = useState<ModexWSClient | null>(null);
  const clientRef = useRef<ModexWSClient | null>(null);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const toastSeqRef = useRef(1);
  const toastTimersRef = useRef<Map<number, number>>(new Map());
  const computerListenersRef = useRef<Set<(ev: HubEventMsg) => void>>(new Set());
  const subscribeComputerEvents = useCallback((listener: (ev: HubEventMsg) => void) => {
    computerListenersRef.current.add(listener);
    return () => {
      computerListenersRef.current.delete(listener);
    };
  }, []);

  const dismissToast = useCallback((id: number) => {
    const timer = toastTimersRef.current.get(id);
    if (timer !== undefined) {
      window.clearTimeout(timer);
      toastTimersRef.current.delete(id);
    }
    setToasts((prev) => prev.filter((x) => x.id !== id));
  }, []);

  const pushToast = useCallback((text: string, isError = false) => {
    const id = toastSeqRef.current++;
    setToasts((prev) => [...prev.slice(-3), { id, text, isError }]);
    const timer = window.setTimeout(() => {
      toastTimersRef.current.delete(id);
      setToasts((prev) => prev.filter((x) => x.id !== id));
    }, 4200);
    toastTimersRef.current.set(id, timer);
  }, []);
  const pushToastRef = useRef(pushToast);

  const {
    t,
    prefs,
    prefsRef,
    setPrefs: setPrefsTracked,
    configDir,
    activeThemeId,
    palette,
    syntax,
    hydrateConfig,
    toggleProjectExpanded,
    toggleProjectsCollapsed,
    collapseAllProjects,
    togglePinThread,
    prunePinnedThreads,
    removeExpandedProject,
    adjustZoom,
    resetZoom,
    resetDesktopConfig,
  } = useThemeAndPrefs({ client, clientRef, pushToast });
  const tRef = useRef(t);
  tRef.current = t;
  const hadBusyTurnBeforeReconnectRef = useRef(false);

  const [bridgeError, setBridgeError] = useState<string>('');
  const [hubStatus, setHubStatus] = useState<HubStatusMsg>({ connected: false, reconnecting: true });
  const [defaultWorkspace, setDefaultWorkspace] = useState<string>('');
  const [hostname, setHostname] = useState<string>('');
  const [versionStr, setVersionStr] = useState<string>('');
  const [previewCodeUpdatedNonce, setPreviewCodeUpdatedNonce] = useState<number>(0);
  const [previewTurnCompletedNonce, setPreviewTurnCompletedNonce] = useState<number>(0);

  const [agents, setAgents] = useState<AgentInfo[]>([]);
  const [projects, setProjects] = useState<ProjectItem[]>([]);
  const [sessions, setSessions] = useState<SessionItem[]>([]);
  const [runningThreadIds, setRunningThreadIds] = useState<Set<string>>(() => new Set());
  const [unreadThreadIds, setUnreadThreadIds] = useState<Set<string>>(() => new Set());
  const threadTurnEpochRef = useRef<Map<string, number>>(new Map());
  const [showArchived, setShowArchived] = useState<boolean>(false);

  const [homeAgent, setHomeAgent] = useState<string>('');
  const [homeWorkspace, setHomeWorkspace] = useState<string>('');
  const [homeProjectId, setHomeProjectId] = useState<string>('');
  const [homeModel, setHomeModel] = useState<string>('');
  const [homeEffort, setHomeEffort] = useState<string>('');
  const [homeMode, setHomeMode] = useState<string>('default');
  const [homePermissionMode, setHomePermissionMode] = useState<string>('host-default');

  const [activeThreadId, setActiveThreadId] = useState<string>('');
  const [activeAgent, setActiveAgent] = useState<string>('');
  const [activeWorkspace, setActiveWorkspace] = useState<string>('');
  const [activeBranch, setActiveBranch] = useState<string>('');
  const [activeModel, setActiveModel] = useState<string>('');
  const [activeEffort, setActiveEffort] = useState<string>('');
  const [activeMode, setActiveMode] = useState<string>('default');
  const [availableModes, setAvailableModes] = useState<string[]>(['default', 'plan']);
  const [modeOptions, setModeOptions] = useState<ModeOption[]>([]);
  const [models, setModels] = useState<ModelInfo[]>([]);
  const [thoughtOptions, setThoughtOptions] = useState<EffortOption[]>([]);
  const [plannerOption, setPlannerOption] = useState<SessionOption | null>(null);
  const [executorOption, setExecutorOption] = useState<SessionOption | null>(null);
  const [sessionOptions, setSessionOptions] = useState<SessionOption[]>([]);
  const [permissionState, setPermissionState] = useState<SessionPermissionState | null>(null);
  const [slashCommands, setSlashCommands] = useState<SlashCommand[]>([]);

  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [subagents, setSubagents] = useState<SubagentItem[]>([]);
  const [promptIndex, setPromptIndex] = useState<PromptIndexEntry[]>([]);
  const [loadingCatalogue, setLoadingCatalogue] = useState<boolean>(true);
  const [loadingThread, setLoadingThread] = useState<boolean>(false);
  const [loadingOlder, setLoadingOlder] = useState<boolean>(false);
  const [loadingNewer, setLoadingNewer] = useState<boolean>(false);
  const [loadingModels, setLoadingModels] = useState<boolean>(false);
  const [loadingPermissions, setLoadingPermissions] = useState<boolean>(false);
  const [loadingUsage, setLoadingUsage] = useState<boolean>(false);
  const loadingOlderRef = useRef(false);
  const loadingNewerRef = useRef(false);
  const compactHistoryRef = useRef(false);
  compactHistoryRef.current =
    Array.isArray(hubStatus.ready?.capabilities) &&
    hubStatus.ready.capabilities.includes('compact_history');
  const [historyCursor, setHistoryCursor] = useState<string | null>(null);
  const historyCursorRef = useRef<string | null>(null);
  historyCursorRef.current = historyCursor;
  const [newerHistoryCursor, setNewerHistoryCursor] = useState<string | null>(null);
  const newerHistoryCursorRef = useRef<string | null>(null);
  newerHistoryCursorRef.current = newerHistoryCursor;
  const turnActivityCacheRef = useRef<Map<string, import('../lib/types').ToolEvent[]>>(new Map());
  const latestHistoryBackupRef = useRef<{ messages: ChatMessage[]; cursor: string | null } | null>(null);
  const [activeTurnId, setActiveTurnId] = useState<string>('');
  const [turnStartedAt, setTurnStartedAt] = useState<number>(0);
  const [pendingTurn, setPendingTurn] = useState<boolean>(false);
  const [stoppingTurn, setStoppingTurn] = useState<boolean>(false);

  const [decisions, setDecisions] = useState<DecisionItem[]>([]);
  const [pendingPlan, setPendingPlan] = useState<PendingPlanItem | null>(null);
  const [usage, setUsage] = useState<SessionUsage | null>(null);
  const [goal, setGoal] = useState<SessionGoal | null>(null);
  const [takeoverPrompt, setTakeoverPrompt] = useState<TakeoverPrompt | null>(null);

  const {
    drafts,
    setDrafts,
    attachmentsByThread,
    setAttachmentsByThread,
  } = useSessionPersistence(() => {
    const timers = toastTimersRef.current;
    timers.forEach((tid) => window.clearTimeout(tid));
    timers.clear();
  });

  const decisionsRef = useRef<DecisionItem[]>(decisions);
  decisionsRef.current = decisions;
  const pendingPlanRef = useRef<PendingPlanItem | null>(pendingPlan);
  pendingPlanRef.current = pendingPlan;
  const pendingTurnRef = useRef(false);
  pendingTurnRef.current = pendingTurn;
  const hubConnectedRef = useRef(false);
  hubConnectedRef.current = hubStatus.connected;
  const sendPromptRef = useRef<(textOverride?: string, attachmentsOverride?: AttachmentItem[], taggedTabs?: import('../lib/computerUse').BrowserTab[]) => Promise<unknown>>(async () => undefined);
  const handleTurnSettledRef = useRef<(threadId: string, status: string) => void>(() => {});
  const pruneFollowUpQueuesRef = useRef<(ids: string[]) => void>(() => {});
  const resetFollowUpQueuesRef = useRef<() => void>(() => {});
  const recentVisitedRef = useRef<string[]>([]);
  const navHistoryRef = useRef<string[]>([]);
  const navCursorRef = useRef<number>(-1);
  const navNavigatingRef = useRef(false);
  const bootstrapSyncedRef = useRef(false);
  const pendingCrossHostNavRef = useRef<NotificationClickPayload | null>(null);
  const openGenRef = useRef(1);
  const refreshTimerRef = useRef<number | null>(null);
  const refreshGenRef = useRef(1);
  const activeThreadRef = useRef('');
  const loadingThreadRef = useRef('');
  const sessionsRef = useRef<SessionItem[]>([]);
  const agentsRef = useRef<AgentInfo[]>([]);
  const showArchivedRef = useRef(false);
  const workspaceRef = useRef('');
  const activeAgentRef = useRef('');
  const activeWorkspaceRef = useRef('');
  const activeTurnIdRef = useRef('');
  const pendingInterruptRef = useRef(false);
  const messagesRef = useRef<ChatMessage[]>([]);
  const homeAgentRef = useRef('');
  const homeModelRef = useRef('');
  const homeEffortRef = useRef('');
  const modelsRef = useRef<ModelInfo[]>([]);
  const userPickedHomeAgentRef = useRef(false);
  const userPickedHomeModelRef = useRef(false);

  activeThreadRef.current = activeThreadId;
  sessionsRef.current = sessions;
  agentsRef.current = agents;
  showArchivedRef.current = showArchived;
  workspaceRef.current = defaultWorkspace;
  activeAgentRef.current = activeAgent;
  activeWorkspaceRef.current = activeWorkspace;
  activeTurnIdRef.current = activeTurnId;
  messagesRef.current = messages;
  homeAgentRef.current = homeAgent;
  homeModelRef.current = homeModel;
  homeEffortRef.current = homeEffort;
  modelsRef.current = models;
  pushToastRef.current = pushToast;

  const resetForHostSwitchRef = useRef<(nextId: string, nextName: string, nextTransport: string) => void>(() => {});
  const dismissNotificationsRef = useRef<(threadId?: string, orchRunId?: string, decisionId?: string) => void>(() => {});
  const openThreadRef = useRef<(threadId: string, opts?: { agent?: string; workspace?: string }) => Promise<void>>(
    async () => {},
  );

  const stableDismissNotifications = useCallback(
    (threadId?: string, orchRunId?: string, decisionId?: string) =>
      dismissNotificationsRef.current(threadId, orchRunId, decisionId),
    [],
  );

  const hostsCtrl = useHostsController({
    clientRef,
    pushToast,
    resetForHostSwitchRef,
  });

  const {
    bookmarks,
    toggleMessageBookmark,
    removeMessageBookmark,
    pruneBookmarksForRemovedThreads,
  } = useHostBookmarks(hostsCtrl.activeHostId);

  const {
    pruneCachedMessages,
    clearCachedMessages,
    trimCachedMessages: trimCachedMessagesImpl,
    getCachedMessages,
    getMessagesSnapshot,
  } = useMessagesSearchCache(hostsCtrl.activeHostId, activeThreadId, messages);

  const trimCachedMessages = useCallback(
    () => trimCachedMessagesImpl(activeThreadRef.current || undefined),
    [trimCachedMessagesImpl],
  );

  const pruneThreadState = useCallback(
    (ids: string[]) => {
      prunePinnedThreads(ids);
      pruneBookmarksForRemovedThreads(ids);
      pruneCachedMessages(ids);
    },
    [pruneBookmarksForRemovedThreads, pruneCachedMessages, prunePinnedThreads],
  );

  const snippetsCtrl = useSnippetsController({
    client,
    clientRef,
  });

  const orchCtrl = useOrchestratorController({
    clientRef,
    openGenRef,
    loadingThreadRef,
    pendingInterruptRef,
    setLoadingThread,
    setLoadingUsage,
    setActiveThreadId,
    setPendingPlan,
    setTakeoverPrompt,
    setActiveWorkspace,
    dismissNotificationsForTarget: stableDismissNotifications,
    pushToast,
  });

  const notifCtrl = useNotificationsController({
    t,
    client,
    clientRef,
    prefsRef,
    customSoundPath: prefs.notifications.custom_sound_path ?? '',
    onUpdatePrefs: setPrefsTracked,
    pushToast,
    activeHostRef: hostsCtrl.activeHostRef,
    activeHostNameRef: hostsCtrl.activeHostNameRef,
    activeThreadRef,
    activeOrchRunRef: orchCtrl.activeOrchRunRef,
    activeAgentRef,
    homeAgentRef,
    orchestratorRunsRef: orchCtrl.orchestratorRunsRef,
    sessionsRef,
    bootstrapSyncedRef,
    pendingCrossHostNavRef,
    connectHostRef: hostsCtrl.connectHostRef,
    openOrchRunRef: orchCtrl.openOrchRunRef,
    openThreadRef,
  });
  dismissNotificationsRef.current = notifCtrl.dismissNotificationsForTarget;

  const applyParsedOptions = useCallback((parsed: ReturnType<typeof parseSessionOptions>) => {
    if (parsed.model) setActiveModel(parsed.model);
    if (parsed.mode) setActiveMode(parsed.mode);
    if (parsed.sessionOptions.length > 0) {
      setActiveEffort(parsed.thoughtLevel);
    } else if (parsed.thoughtLevel) {
      setActiveEffort(parsed.thoughtLevel);
    }
    if (parsed.models.length > 0) setModels((prev) => mergeModelMetadata(parsed.models, prev));
    if (parsed.modes.length > 0) setAvailableModes(parsed.modes);
    if (parsed.modeOptions.length > 0) setModeOptions(parsed.modeOptions);
    setThoughtOptions(parsed.thoughtOptions);
    setPlannerOption(parsed.plannerOption);
    setExecutorOption(parsed.executorOption);
    setSessionOptions(parsed.sessionOptions);
  }, []);

  const refreshCatalogueAndSessions = useCallback(
    async (wsClient: ModexWSClient, archivedFlag = showArchivedRef.current, includeAgents = false) => {
      const gen = ++refreshGenRef.current;
      try {
        let agentList = agentsRef.current;
        if (includeAgents || agentList.length === 0) {
          try {
            const agRaw = await wsClient.call('agents/list', workspaceRef.current ? { workspace: workspaceRef.current } : {});
            if (gen !== refreshGenRef.current) return;
            agentList = parseAgentsList(agRaw);
            setAgents(agentList);
            setHomeAgent((cur) => {
              if (cur && userPickedHomeAgentRef.current && agentList.some((a) => a.id === cur && a.ready)) return cur;
              const prefAgent = prefsRef.current.defaultAgent;
              if (prefAgent && agentList.some((a) => a.id === prefAgent && a.ready)) return prefAgent;
              if (cur && agentList.some((a) => a.id === cur && a.ready)) return cur;
              return agentList.find((a) => a.ready)?.id ?? agentList[0]?.id ?? '';
            });
          } catch {
            // Keep existing agents
          }
        }

        const [projRes, orchRes, ...threadPages] = await Promise.allSettled([
          wsClient.call('projects/list', { limit: 100 }),
          wsClient.call('orchestrator/run/list', {}),
          ...agentList
            .filter((a) => a.ready)
            .map((a) =>
              wsClient
                .call('threads/list', {
                  agent: a.id,
                  all_workspaces: true,
                  archived: archivedFlag,
                  limit: 30,
                })
                .then((res) => parseThreadsList(res, a.id, archivedFlag)),
            ),
        ]);
        if (gen !== refreshGenRef.current) return;

        if (projRes.status === 'fulfilled') {
          setProjects(parseProjectsList(projRes.value));
        }
        if (orchRes.status === 'fulfilled') {
          const parsedRuns = parseOrchestratorRuns(orchRes.value);
          notifCtrl.syncKnownOrchRuns(parsedRuns);
          orchCtrl.setOrchestratorRuns(parsedRuns);
        }
        const merged = new Map<string, SessionItem>();
        for (const p of threadPages) {
          if (p.status === 'fulfilled') {
            for (const item of p.value) {
              merged.set(item.id, item);
            }
          }
        }
        const sorted = Array.from(merged.values()).sort((a, b) => {
          if (b.updatedAt !== a.updatedAt) return b.updatedAt - a.updatedAt;
          return a.id.localeCompare(b.id);
        });
        setSessions(sorted);
        setRunningThreadIds((prev) => {
          let next: Set<string> | null = null;
          for (const s of sorted) {
            if (s.active === true && !prev.has(s.id)) {
              if (!next) next = new Set(prev);
              next.add(s.id);
            }
          }
          return next ?? prev;
        });
        bootstrapSyncedRef.current = true;
        const pendingNav = pendingCrossHostNavRef.current;
        if (pendingNav && (!pendingNav.host_id || pendingNav.host_id === hostsCtrl.activeHostRef.current)) {
          pendingCrossHostNavRef.current = null;
          if (pendingNav.orch_run_id && orchCtrl.openOrchRunRef.current) {
            void orchCtrl.openOrchRunRef.current(pendingNav.orch_run_id);
          } else if (pendingNav.thread_id) {
            const matchedSess = sorted.find((s) => s.id === pendingNav.thread_id);
            void openThreadRef.current(pendingNav.thread_id, {
              agent: matchedSess?.agent,
              workspace: matchedSess?.workspace,
            });
          }
        }
      } finally {
        if (gen === refreshGenRef.current) {
          setLoadingCatalogue(false);
        }
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  const scheduleSessionsRefresh = useCallback(
    (wsClient: ModexWSClient) => {
      if (refreshTimerRef.current !== null) {
        window.clearTimeout(refreshTimerRef.current);
      }
      refreshTimerRef.current = window.setTimeout(() => {
        refreshTimerRef.current = null;
        void refreshCatalogueAndSessions(wsClient, showArchivedRef.current, false);
      }, 150);
    },
    [refreshCatalogueAndSessions],
  );

  const clearUnreadForThread = useCallback((threadId: string) => {
    setUnreadThreadIds((prev) => removeThreadId(prev, threadId));
  }, []);

  const markAllRead = useCallback(() => {
    setUnreadThreadIds((prev) => (prev.size === 0 ? prev : new Set()));
  }, []);

  const markUnreadIfNeeded = useCallback((threadId: string) => {
    const clean = threadId.trim();
    if (!clean) return;
    const focused =
      typeof document !== 'undefined'
        ? (typeof document.hasFocus === 'function' ? document.hasFocus() : true) && !document.hidden
        : true;
    if (!focused || clean !== activeThreadRef.current) {
      setUnreadThreadIds((prev) => addThreadId(prev, clean));
    }
  }, []);

  useEffect(() => {
    const onFocusVisible = () => {
      if (typeof document === 'undefined') return;
      const focused = (typeof document.hasFocus === 'function' ? document.hasFocus() : true) && !document.hidden;
      if (focused && activeThreadRef.current) {
        clearUnreadForThread(activeThreadRef.current);
      }
    };
    window.addEventListener('focus', onFocusVisible);
    document.addEventListener('visibilitychange', onFocusVisible);
    return () => {
      window.removeEventListener('focus', onFocusVisible);
      document.removeEventListener('visibilitychange', onFocusVisible);
    };
  }, [clearUnreadForThread]);

  const resetToHome = useCallback(() => {
    openGenRef.current++;
    orchCtrl.orchOpenGenRef.current++;
    loadingThreadRef.current = '';
    loadingOlderRef.current = false;
    loadingNewerRef.current = false;
    pendingInterruptRef.current = false;
    latestHistoryBackupRef.current = null;
    setLoadingThread(false);
    setLoadingOlder(false);
    setLoadingNewer(false);
    setLoadingModels(false);
    setLoadingPermissions(false);
    setLoadingUsage(false);
    orchCtrl.setActiveOrchRunId('');
    orchCtrl.setLoadingOrchRun(false);
    setActiveThreadId('');
    setActiveBranch('');
    setMessages([]);
    setSubagents([]);
    setPromptIndex([]);
    setHistoryCursor(null);
    setNewerHistoryCursor(null);
    setActiveTurnId('');
    setTurnStartedAt(0);
    setPendingTurn(false);
    setStoppingTurn(false);
    setPendingPlan(null);
    setGoal(null);
    setTakeoverPrompt(null);
    setUsage(null);
    setActiveEffort('');
    setModeOptions([]);
    setAvailableModes(['default', 'plan']);
    setThoughtOptions([]);
    setPlannerOption(null);
    setExecutorOption(null);
    setSessionOptions([]);
    setPermissionState(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const openThread = useCallback(
    async (threadId: string, opts?: { agent?: string; workspace?: string }) => {
      const c = clientRef.current;
      if (!c) return;
      const gen = ++openGenRef.current;
      orchCtrl.orchOpenGenRef.current++;
      const sess = sessionsRef.current.find((s) => s.id === threadId);
      const agent = opts?.agent || sess?.agent || activeAgentRef.current || homeAgentRef.current;
      const ws = opts?.workspace || sess?.workspace || workspaceRef.current;
      loadingThreadRef.current = threadId;
      loadingOlderRef.current = false;
      loadingNewerRef.current = false;
      pendingInterruptRef.current = false;
      latestHistoryBackupRef.current = null;
      orchCtrl.setActiveOrchRunId('');
      orchCtrl.setLoadingOrchRun(false);
      setTakeoverPrompt(null);
      setLoadingThread(true);
      setLoadingOlder(false);
      setLoadingNewer(false);
      setLoadingUsage(true);
      setPromptIndex([]);
      setNewerHistoryCursor(null);
      clearUnreadForThread(threadId);
      if (threadId) {
        recentVisitedRef.current = [threadId, ...recentVisitedRef.current.filter((id) => id !== threadId)].slice(0, 12);
        if (!navNavigatingRef.current) {
          const hist = navHistoryRef.current;
          const cur = navCursorRef.current;
          const trimmed = cur >= 0 && cur < hist.length - 1 ? hist.slice(0, cur + 1) : hist;
          if (trimmed[trimmed.length - 1] !== threadId) {
            const nextHist = [...trimmed, threadId].slice(-24);
            navHistoryRef.current = nextHist;
            navCursorRef.current = nextHist.length - 1;
          }
        }
      }
      setActiveThreadId(threadId);
      setActiveAgent(agent);
      setActiveWorkspace(ws);
      const cachedMsgs = getCachedMessages(threadId);
      setMessages(cachedMsgs && cachedMsgs.length > 0 ? cachedMsgs : []);
      setSubagents([]);
      setHistoryCursor(null);
      notifCtrl.dismissNotificationsForTarget(threadId);
      setActiveTurnId('');
      setTurnStartedAt(0);
      setPendingTurn(false);
      setStoppingTurn(false);
      setPendingPlan(null);
      setGoal(null);
      setUsage(null);
      setSlashCommands([]);
      setModels([]);
      setActiveEffort('');
      setModeOptions([]);
      setThoughtOptions([]);
      setPlannerOption(null);
      setExecutorOption(null);
      setSessionOptions([]);
      setPermissionState(null);

      const agInfo = agentsRef.current.find((a) => a.id === agent);
      const supportsOptions = agInfo?.capabilities.includes('session_options') ?? false;
      const supportsGoals = agInfo?.capabilities.includes('goals') ?? false;
      const supportsPermissions = agInfo?.capabilities.includes('permission_profiles') ?? false;
      setLoadingModels(true);
      setLoadingPermissions(supportsPermissions);

      const startTurnEpoch = threadTurnEpochRef.current.get(threadId) ?? 0;
      try {
        const useCompact = compactHistoryRef.current;
        const readParams: Record<string, unknown> = {
          thread_id: threadId,
          workspace: ws,
          include_turns: true,
          limit: useCompact ? 25 : 50,
        };
        if (useCompact) {
          readParams.view = 'compact';
          readParams.include_prompt_index = true;
        }
        const readP = c.call<Record<string, unknown>>('threads/read', readParams);
        const optsP = supportsOptions
          ? c.call<Record<string, unknown>>('threads/options', { thread_id: threadId, workspace: ws }).catch(() => null)
          : Promise.resolve(null);
        const [readRes, optsRes] = await Promise.all([readP, optsP]);
        if (gen !== openGenRef.current) return;

        const rawTurnId = typeof readRes.active_turn_id === 'string' ? readRes.active_turn_id.trim() : '';
        const isActiveTurn = Boolean(rawTurnId) || readRes.active_turn === true;
        const turnId = rawTurnId || (isActiveTurn ? 'active' : '');
        const epochChanged = (threadTurnEpochRef.current.get(threadId) ?? 0) !== startTurnEpoch;
        let decoded = settleHistoricalRunningTools(decodeHistoryMessages(readRes.messages), isActiveTurn);
        let decodedSubagents = extractSubagentsFromHistory(readRes.messages, turnId, true);
        let nextCursor = typeof readRes.next_cursor === 'string' && readRes.next_cursor ? readRes.next_cursor : null;
        if (!hasVisibleConversationMessages(decoded) && nextCursor) {
          const seenCursors = new Set<string>();
          for (let page = 0; page < 7 && nextCursor && !seenCursors.has(nextCursor); page += 1) {
            const reqCursor: string = nextCursor;
            seenCursors.add(reqCursor);
            const olderParams: Record<string, unknown> = {
              thread_id: threadId,
              workspace: ws,
              include_turns: true,
              cursor: reqCursor,
              limit: useCompact ? 25 : 50,
            };
            if (useCompact) olderParams.view = 'compact';
            const olderRes: Record<string, unknown> | null = await c.call<Record<string, unknown>>('threads/read', olderParams).catch(() => null);
            if (!olderRes || gen !== openGenRef.current) return;
            const older = settleHistoricalRunningTools(decodeHistoryMessages(olderRes.messages), false);
            if (older.length > 0) {
              decoded = mergeOlderHistoryMessages(older, decoded);
            }
            const olderSubs = extractSubagentsFromHistory(olderRes.messages, '', true);
            if (olderSubs.length > 0) {
              decodedSubagents = mergeOlderSubagents(olderSubs, decodedSubagents);
            }
            const candidateCursor: string | null =
              typeof olderRes.next_cursor === 'string' && olderRes.next_cursor ? olderRes.next_cursor : null;
            nextCursor = candidateCursor && candidateCursor !== reqCursor ? candidateCursor : null;
            if (hasVisibleConversationMessages(decoded)) break;
          }
        }
        setMessages(decoded);
        setSubagents(decodedSubagents);
        if (Array.isArray(readRes.prompt_index)) {
          setPromptIndex(decodePromptIndex(readRes.prompt_index));
        }
        setPendingPlan(extractPendingPlanFromHistory(readRes.messages, threadId));
        setHistoryCursor(nextCursor);
        setNewerHistoryCursor(null);
        if (!epochChanged) {
          setActiveTurnId(turnId);
          setRunningThreadIds((prev) => (isActiveTurn ? addThreadId(prev, threadId) : removeThreadId(prev, threadId)));
          setTurnStartedAt(resolveActiveTurnStartedAt(readRes));
        }

        const threadObj = (readRes.thread && typeof readRes.thread === 'object' ? readRes.thread : {}) as Record<string, unknown>;
        const resolvedAgent = (typeof threadObj.agent === 'string' && threadObj.agent) || agent;
        setActiveAgent(resolvedAgent);

        let nextModel = (typeof readRes.model === 'string' && readRes.model) || (typeof threadObj.model === 'string' ? threadObj.model : '');
        let nextMode = (typeof readRes.mode === 'string' && readRes.mode) || (typeof threadObj.mode === 'string' ? threadObj.mode : 'default');
        let nextEffort = typeof readRes.effort === 'string' ? readRes.effort : (typeof threadObj.effort === 'string' ? threadObj.effort : '');
        let nextModels: ModelInfo[] = [];
        let nextModes = ['default', 'plan'];
        let nextModeOptions: ModeOption[] = [];

        if (optsRes) {
          const parsedOpts = parseSessionOptions(optsRes);
          if (parsedOpts.model) nextModel = parsedOpts.model;
          if (parsedOpts.mode) nextMode = parsedOpts.mode;
          if (parsedOpts.thoughtLevel) nextEffort = parsedOpts.thoughtLevel;
          if (parsedOpts.models.length > 0) nextModels = parsedOpts.models;
          if (parsedOpts.modes.length > 0) nextModes = parsedOpts.modes;
          if (parsedOpts.modeOptions.length > 0) nextModeOptions = parsedOpts.modeOptions;
          setThoughtOptions(parsedOpts.thoughtOptions);
          setPlannerOption(parsedOpts.plannerOption);
          setExecutorOption(parsedOpts.executorOption);
          setSessionOptions(parsedOpts.sessionOptions);
        }
        setActiveModel(nextModel);
        setActiveMode(nextMode);
        setActiveEffort(nextEffort);
        setAvailableModes(nextModes);
        setModeOptions(nextModeOptions);
        if (nextModels.length > 0) setModels(nextModels);
        const willFetchModels =
          Boolean(resolvedAgent) &&
          (nextModels.length === 0 || !nextModels.some((m) => m.supportedEfforts && m.supportedEfforts.length > 0));
        if (!willFetchModels) setLoadingModels(false);
        loadingThreadRef.current = '';
        setLoadingThread(false);

        const needsInitialResume = isThreadNotLoaded(threadObj);
        let resumePromise: Promise<boolean> | null = null;
        const ensureResumed = (): Promise<boolean> => {
          if (resumePromise) return resumePromise;
          resumePromise = (async () => {
            try {
              const res = await c.call<Record<string, unknown>>('threads/resume', {
                thread_id: threadId,
                workspace: ws,
              });
              if (gen === openGenRef.current) {
                const resModel = typeof res.model === 'string' ? res.model : '';
                const resMode = typeof res.collaboration_mode === 'string' ? res.collaboration_mode : '';
                const resEffort = typeof res.effort === 'string' ? res.effort : '';
                if (resModel) setActiveModel(resModel);
                if (resMode) setActiveMode(resMode);
                if (resEffort) setActiveEffort(resEffort);
                if (
                  typeof res.permission_profile === 'string' ||
                  typeof res.sandbox === 'string' ||
                  typeof res.approval_policy === 'string' ||
                  typeof res.approvals_reviewer === 'string'
                ) {
                  setPermissionState((prev) => ({
                    ...(prev ?? { profiles: [] }),
                    profile: typeof res.permission_profile === 'string' ? res.permission_profile : prev?.profile,
                    sandbox: typeof res.sandbox === 'string' ? res.sandbox : prev?.sandbox,
                    approvalPolicy: typeof res.approval_policy === 'string' ? res.approval_policy : prev?.approvalPolicy,
                    approvalsReviewer:
                      typeof res.approvals_reviewer === 'string' ? res.approvals_reviewer : prev?.approvalsReviewer,
                  }));
                }
              }
              return true;
            } catch (err) {
              if (gen === openGenRef.current) {
                const errMsg = err instanceof Error ? err.message : 'Failed to resume session';
                if (isTakeoverError(errMsg) && agentSupportsTakeover(agentsRef.current, resolvedAgent)) {
                  setTakeoverPrompt({ threadId, agent: resolvedAgent, workspace: ws, reason: errMsg });
                }
              }
              return false;
            }
          })();
          return resumePromise;
        };

        const stage2: Promise<void>[] = [
          (async () => {
            try {
              if (needsInitialResume) {
                const ok = await ensureResumed();
                if (!ok || gen !== openGenRef.current) return;
              }
              let st: Record<string, unknown>;
              try {
                st = await c.call<Record<string, unknown>>('threads/status', { thread_id: threadId, workspace: ws });
              } catch (err) {
                const errMsg = err instanceof Error ? err.message : '';
                if (needsInitialResume || !isThreadUnloadedError(errMsg)) throw err;
                const ok = await ensureResumed();
                if (!ok || gen !== openGenRef.current) return;
                st = await c.call<Record<string, unknown>>('threads/status', { thread_id: threadId, workspace: ws });
              }
              if (gen !== openGenRef.current) return;
              const parsed = parseThreadStatus(st);
              if (parsed.model) setActiveModel(parsed.model);
              if (parsed.mode) setActiveMode(parsed.mode);
              if (parsed.effort) setActiveEffort(parsed.effort);
              if (parsed.availableModes.length > 0) setAvailableModes(parsed.availableModes);
              if (parsed.modeOptions.length > 0) setModeOptions(parsed.modeOptions);
              if (parsed.usage) setUsage(parsed.usage);
              if (parsed.permissionProfile || parsed.sandbox || parsed.approvalPolicy || parsed.approvalsReviewer) {
                setPermissionState((prev) => ({
                  ...(prev ?? { profiles: [] }),
                  profile: parsed.permissionProfile || prev?.profile,
                  sandbox: parsed.sandbox || prev?.sandbox,
                  approvalPolicy: parsed.approvalPolicy || prev?.approvalPolicy,
                  approvalsReviewer: parsed.approvalsReviewer || prev?.approvalsReviewer,
                }));
              }
            } catch {
              // Non-fatal
            } finally {
              if (gen === openGenRef.current) setLoadingUsage(false);
            }
          })(),
          c
            .call<Record<string, unknown>>('threads/commands', { thread_id: threadId, workspace: ws })
            .then((cmds) => {
              if (gen === openGenRef.current) setSlashCommands(parseSlashCommands(cmds));
            })
            .catch(() => undefined),
        ];
        if (supportsPermissions) {
          stage2.push(
            (async () => {
              try {
                if (needsInitialResume) {
                  const ok = await ensureResumed();
                  if (!ok || gen !== openGenRef.current) return;
                }
                let permRes: Record<string, unknown>;
                try {
                  permRes = await c.call<Record<string, unknown>>('threads/permissions', {
                    thread_id: threadId,
                    workspace: ws,
                  });
                } catch (err) {
                  const errMsg = err instanceof Error ? err.message : '';
                  if (needsInitialResume || !isThreadUnloadedError(errMsg)) throw err;
                  const ok = await ensureResumed();
                  if (!ok || gen !== openGenRef.current) return;
                  permRes = await c.call<Record<string, unknown>>('threads/permissions', {
                    thread_id: threadId,
                    workspace: ws,
                  });
                }
                if (gen !== openGenRef.current) return;
                const parsedPerm = parseSessionPermissions(permRes);
                setPermissionState((prev) => ({
                  profile: parsedPerm.profile || prev?.profile,
                  sandbox: parsedPerm.sandbox || prev?.sandbox,
                  approvalPolicy: parsedPerm.approvalPolicy || prev?.approvalPolicy,
                  approvalsReviewer: parsedPerm.approvalsReviewer || prev?.approvalsReviewer,
                  profiles: parsedPerm.profiles.length > 0 ? parsedPerm.profiles : (prev?.profiles ?? []),
                }));
              } catch {
                // Non-fatal
              } finally {
                if (gen === openGenRef.current) setLoadingPermissions(false);
              }
            })(),
          );
        }
        if (
          resolvedAgent &&
          (nextModels.length === 0 || !nextModels.some((m) => m.supportedEfforts && m.supportedEfforts.length > 0))
        ) {
          stage2.push(
            c
              .call<Record<string, unknown>>('models/list', { agent: resolvedAgent, workspace: ws })
              .then((mRes) => {
                if (gen === openGenRef.current) {
                  const list = parseModelsList(mRes);
                  setModels((prev) => (prev.length === 0 ? list : mergeModelMetadata(prev, list)));
                }
              })
              .catch(() => undefined)
              .finally(() => {
                if (gen === openGenRef.current) setLoadingModels(false);
              }),
          );
        }
        if (supportsGoals) {
          stage2.push(
            c
              .call<Record<string, unknown>>('threads/goal/get', { thread_id: threadId, workspace: ws })
              .then((gRes) => {
                if (gen === openGenRef.current) setGoal(parseGoal(gRes));
              })
              .catch(() => undefined),
          );
        }
        void Promise.allSettled(stage2);
      } catch (err) {
        if (gen !== openGenRef.current) return;
        loadingThreadRef.current = '';
        setLoadingThread(false);
        setLoadingModels(false);
        setLoadingPermissions(false);
        setLoadingUsage(false);
        const errMsg = err instanceof Error ? err.message : 'Failed to open session';
        if (isTakeoverError(errMsg) && agentSupportsTakeover(agentsRef.current, agent)) {
          setTakeoverPrompt({ threadId, agent, workspace: ws, reason: errMsg });
        }
        pushToastRef.current(errMsg, true);
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );
  openThreadRef.current = openThread;

  const takeoverThread = useCallback(
    async (threadId: string, opts?: { agent?: string; workspace?: string }): Promise<boolean> => {
      const c = clientRef.current;
      if (!c || !threadId) return false;
      const sess = sessionsRef.current.find((s) => s.id === threadId);
      const agent = opts?.agent || sess?.agent || activeAgentRef.current || homeAgentRef.current;
      const ws = opts?.workspace || sess?.workspace || workspaceRef.current;
      try {
        const params: Record<string, unknown> = { thread_id: threadId, confirm: true };
        if (ws) params.workspace = ws;
        await c.call('threads/takeover', params);
        setTakeoverPrompt(null);
        pushToastRef.current('Session ownership transferred');
        await openThread(threadId, { agent, workspace: ws });
        return true;
      } catch (err) {
        pushToastRef.current(err instanceof Error ? err.message : 'Takeover failed', true);
        return false;
      }
    },
    [openThread],
  );

  const handleHubEvent = useCallback(
    (ev: HubEventMsg, wsClient: ModexWSClient) => {
      if (ev.event.startsWith('computer/')) {
        for (const fn of computerListenersRef.current) {
          fn(ev);
        }
        return;
      }
      dispatchHubEvent(ev, wsClient, {
        activeThreadRef,
        loadingThreadRef,
        activeOrchRunRef: orchCtrl.activeOrchRunRef,
        activeHostRef: hostsCtrl.activeHostRef,
        activeTurnIdRef,
        activeWorkspaceRef,
        showArchivedRef,
        pendingInterruptRef,
        messagesRef,
        openGenRef,
        knownDecisionThreadsRef: notifCtrl.knownDecisionThreadsRef,
        threadTurnEpochRef,
        notifDedupRef: notifCtrl.notifDedupRef,
        pushToastRef,
        setSessions,
        setRunningThreadIds,
        setDecisions,
        setInAppNotifications: notifCtrl.setInAppNotifications,
        setPendingPlan,
        setUsage,
        setOrchestratorRuns: orchCtrl.setOrchestratorRuns,
        setActiveOrchRunId: orchCtrl.setActiveOrchRunId,
        setLoadingOrchRun: orchCtrl.setLoadingOrchRun,
        setActiveWorkspace,
        setActiveModel,
        setActiveEffort,
        setActiveMode,
        setPermissionState,
        setGoal,
        setActiveTurnId,
        setPendingTurn,
        setStoppingTurn,
        setTurnStartedAt,
        setMessages,
        setSubagents,
        setPreviewCodeUpdatedNonce,
        setPreviewTurnCompletedNonce,
        resetToHome,
        scheduleSessionsRefresh,
        refreshCatalogueAndSessions,
        dismissNotificationsForTarget: notifCtrl.dismissNotificationsForTarget,
        evaluateAndEmitHubNotification: notifCtrl.evaluateAndEmitHubNotification,
        onMarkUnread: markUnreadIfNeeded,
        onTurnSettled: (tid, status) => handleTurnSettledRef.current(tid, status),
        onPrunePinnedThreads: (ids) => {
          pruneThreadState(ids);
          pruneFollowUpQueuesRef.current(ids);
          const removed = new Set(ids);
          recentVisitedRef.current = recentVisitedRef.current.filter((id) => !removed.has(id));
          const nextHist = navHistoryRef.current.filter((id) => !removed.has(id));
          navHistoryRef.current = nextHist;
          navCursorRef.current = nextHist.length > 0 ? Math.min(navCursorRef.current, nextHist.length - 1) : -1;
        },
        onRemoveExpandedProject: removeExpandedProject,
        applyParsedOptions,
        remoteArchivedToast: t.remoteArchivedToast,
        remoteDeletedToast: t.remoteDeletedToast,
        remoteProjectDeletedToast: t.remoteProjectDeletedToast,
      });
    },
    [
      applyParsedOptions,
      hostsCtrl.activeHostRef,
      markUnreadIfNeeded,
      pruneThreadState,
      removeExpandedProject,
      notifCtrl.dismissNotificationsForTarget,
      notifCtrl.evaluateAndEmitHubNotification,
      notifCtrl.knownDecisionThreadsRef,
      notifCtrl.notifDedupRef,
      notifCtrl.setInAppNotifications,
      orchCtrl.activeOrchRunRef,
      orchCtrl.setActiveOrchRunId,
      orchCtrl.setLoadingOrchRun,
      orchCtrl.setOrchestratorRuns,
      refreshCatalogueAndSessions,
      resetToHome,
      scheduleSessionsRefresh,
      t.remoteArchivedToast,
      t.remoteDeletedToast,
      t.remoteProjectDeletedToast,
    ],
  );

  const resetForHostSwitch = useCallback(
    (nextId: string, nextName: string, nextTransport: string) => {
      resetToHome();
      if (refreshTimerRef.current !== null) {
        window.clearTimeout(refreshTimerRef.current);
        refreshTimerRef.current = null;
      }
      refreshGenRef.current++;
      orchCtrl.orchActionGenRef.current++;
      setAgents([]);
      setProjects([]);
      setSessions([]);
      setRunningThreadIds(new Set());
      setUnreadThreadIds(new Set());
      resetFollowUpQueuesRef.current();
      clearCachedMessages();
      recentVisitedRef.current = [];
      navHistoryRef.current = [];
      navCursorRef.current = -1;
      threadTurnEpochRef.current.clear();
      notifCtrl.clearKnownOrchRuns();
      orchCtrl.setOrchestratorRuns([]);
      orchCtrl.setOrchActionBusy(false);
      setModels([]);
      setSlashCommands([]);
      setDecisions([]);
      setActiveWorkspace('');
      setHomeAgent('');
      setHomeProjectId('');
      setHomeModel('');
      setHomeEffort('');
      userPickedHomeAgentRef.current = false;
      userPickedHomeModelRef.current = false;
      setDrafts((prev) => {
        if (!('__home__' in prev)) return prev;
        const next = { ...prev };
        delete next.__home__;
        return next;
      });
      setDefaultWorkspace('');
      setHomeWorkspace('');
      setHostname('');
      setVersionStr('');
      hostsCtrl.activeHostRef.current = nextId || 'local';
      hostsCtrl.setActiveHostId(nextId || 'local');
      hostsCtrl.setActiveHostName(nextName || 'This computer');
      hostsCtrl.setActiveHostTransport(nextTransport || 'local');
      bootstrapSyncedRef.current = false;
      notifCtrl.knownDecisionThreadsRef.current.clear();
      notifCtrl.setInAppNotifications((prev) => prev.filter((item) => item.isTest));
      setLoadingCatalogue(true);
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [resetToHome],
  );
  resetForHostSwitchRef.current = resetForHostSwitch;

  const handleHubEventRef = useRef(handleHubEvent);
  handleHubEventRef.current = handleHubEvent;

  // Initialize bridge client once
  useEffect(() => {
    let mounted = true;
    let wsInstance: ModexWSClient | null = null;
    void resolveBridgeConfig()
      .then((cfg) => {
        if (!mounted) return;
        const c = new ModexWSClient(cfg);
        wsInstance = c;
        clientRef.current = c;
        setClient(c);

        c.onHostSwitched((sw) => {
          if (!mounted) return;
          if (hostsCtrl.activeHostRef.current !== sw.host_id) {
            resetForHostSwitchRef.current(sw.host_id, sw.host_name, sw.host_transport);
          } else {
            hostsCtrl.setActiveHostName(sw.host_name);
            hostsCtrl.setActiveHostTransport(sw.host_transport);
          }
          void hostsCtrl.refreshHostsRef.current(c);
        });

        c.onStatus((st) => {
          if (!mounted) return;
          setHubStatus(st);
          if (st.host_id) {
            if (hostsCtrl.activeHostRef.current !== st.host_id) {
              resetForHostSwitchRef.current(
                st.host_id,
                st.host_name || 'This computer',
                st.host_transport || 'local',
              );
            } else {
              if (st.host_name) hostsCtrl.setActiveHostName(st.host_name);
              if (st.host_transport) hostsCtrl.setActiveHostTransport(st.host_transport);
            }
          } else {
            if (st.host_name) hostsCtrl.setActiveHostName(st.host_name);
            if (st.host_transport) hostsCtrl.setActiveHostTransport(st.host_transport);
          }
          if (st.workspace && (st.host_id ?? hostsCtrl.activeHostRef.current) === 'local') {
            setDefaultWorkspace((cur) => cur || st.workspace!);
            setHomeWorkspace((cur) => cur || st.workspace!);
          }
          if (st.hostname) setHostname(st.hostname);
          if (st.version) setVersionStr(st.version);
          if (st.connected) {
            const wasBusy = hadBusyTurnBeforeReconnectRef.current || Boolean(activeTurnIdRef.current) || pendingTurnRef.current;
            hadBusyTurnBeforeReconnectRef.current = false;
            if (st.instance_changed) {
              setRunningThreadIds(new Set());
              if (wasBusy) {
                setActiveTurnId('');
                setPendingTurn(false);
                setStoppingTurn(false);
                pushToastRef.current(tRef.current.hostRestartedInterruptedTurn, true);
              }
            }
            void refreshCatalogueAndSessions(c, showArchivedRef.current, true);
            if (st.instance_changed && activeThreadRef.current) {
              void openThreadRef.current(activeThreadRef.current);
            } else if (st.instance_changed && orchCtrl.activeOrchRunRef.current && orchCtrl.openOrchRunRef.current) {
              void orchCtrl.openOrchRunRef.current(orchCtrl.activeOrchRunRef.current);
            }
          } else {
            if (Boolean(activeTurnIdRef.current) || pendingTurnRef.current) {
              hadBusyTurnBeforeReconnectRef.current = true;
            }
            if (Boolean(st.error) || !st.reconnecting) {
              setLoadingCatalogue(false);
            }
          }
        });

        c.onEvent((ev) => {
          if (mounted) handleHubEventRef.current(ev, c);
        });

        c.onNotificationClick((payload) => {
          if (mounted) void notifCtrl.handleNotificationClickRef.current(payload);
        });

        c.connect();
        void hostsCtrl.refreshHostsRef.current(c);
        void snippetsCtrl.refreshSnippetsRef.current({ silent: true, explicitClient: c });
        hydrateConfig(c, () => mounted, (diskPrefs) => {
          if (!activeThreadRef.current) {
            const prefAgent = diskPrefs.defaultAgent;
            if (
              !userPickedHomeAgentRef.current &&
              prefAgent &&
              prefAgent !== homeAgentRef.current &&
              agentsRef.current.some((a) => a.id === prefAgent && a.ready)
            ) {
              setHomeAgent(prefAgent);
              setModels([]);
              setHomeModel('');
              setHomeEffort('');
            } else if (
              !userPickedHomeModelRef.current &&
              homeAgentRef.current &&
              modelsRef.current.length > 0
            ) {
              const resolved = resolvePreferredHomeModel(
                modelsRef.current,
                diskPrefs.defaultModels[homeAgentRef.current],
                '',
                '',
                false,
              );
              setHomeModel(resolved.model);
              setHomeEffort(resolved.effort);
            }
          }
        });
      })
      .catch((err) => {
        if (mounted) {
          setLoadingCatalogue(false);
          setBridgeError(err instanceof Error ? err.message : 'Failed initializing Modex Desktop bridge');
        }
      });

    return () => {
      mounted = false;
      if (refreshTimerRef.current !== null) window.clearTimeout(refreshTimerRef.current);
      wsInstance?.close();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshCatalogueAndSessions]);

  useEffect(() => {
    const c = clientRef.current;
    if (!c || !hubStatus.connected || activeThreadId || !homeAgent) {
      if (!activeThreadId) setLoadingModels(false);
      return;
    }
    const ws = homeWorkspace || defaultWorkspace;
    const ag = agents.find((a) => a.id === homeAgent);
    setHomeMode((curMode) => {
      if (ag?.capabilities.includes('start_options')) return curMode || 'default';
      return curMode === 'plan' ? 'plan' : 'default';
    });
    let cancelled = false;
    setLoadingModels(true);
    c.call<Record<string, unknown>>('models/list', { agent: homeAgent, ...(ws ? { workspace: ws } : {}) })
      .then((res) => {
        if (cancelled) return;
        const list = parseModelsList(res);
        setModels(list);
        const resolved = resolvePreferredHomeModel(
          list,
          prefsRef.current.defaultModels[homeAgent],
          homeModelRef.current,
          homeEffortRef.current,
          userPickedHomeModelRef.current,
        );
        setHomeModel(resolved.model);
        setHomeEffort(resolved.effort);
      })
      .catch(() => {
        if (cancelled) return;
        setModels([]);
        setHomeModel('');
        setHomeEffort('');
      })
      .finally(() => {
        if (!cancelled) setLoadingModels(false);
      });
    return () => {
      cancelled = true;
    };
  }, [activeThreadId, agents, defaultWorkspace, homeAgent, homeWorkspace, hubStatus.connected]);

  useEffect(() => {
    const ws = activeWorkspace.trim();
    const tid = activeThreadId.trim();
    if (!client || !hubStatus.connected || !tid || !ws) {
      setActiveBranch('');
      return;
    }
    let cancelled = false;
    setActiveBranch('');
    client
      .call('git/status', { workspace: ws, thread_id: tid })
      .then((raw) => {
        if (cancelled) return;
        const parsed = parseGitStatus(raw);
        setActiveBranch(parsed.isRepo ? (parsed.branch || '') : '');
      })
      .catch(() => {
        if (!cancelled) setActiveBranch('');
      });
    return () => {
      cancelled = true;
    };
  }, [activeThreadId, activeWorkspace, client, hubStatus.connected]);

  const draftKey = activeThreadId || '__home__';
  const draftText = drafts[draftKey] ?? '';
  const attachments = attachmentsByThread[draftKey] ?? [];
  const setDraftText = useCallback(
    (next: string | ((prev: string) => string)) => {
      setDrafts((prev) => {
        const cur = prev[draftKey] ?? '';
        const val = typeof next === 'function' ? next(cur) : next;
        if (val === cur) return prev;
        return { ...prev, [draftKey]: val };
      });
    },
    [draftKey],
  );
  const setAttachments = useCallback(
    (next: AttachmentItem[] | ((prev: AttachmentItem[]) => AttachmentItem[])) => {
      setAttachmentsByThread((prev) => {
        const cur = prev[draftKey] ?? [];
        const val = typeof next === 'function' ? next(cur) : next;
        if (val === cur) return prev;
        if (val.length === 0) {
          if (!(draftKey in prev)) return prev;
          const copy = { ...prev };
          delete copy[draftKey];
          return copy;
        }
        return { ...prev, [draftKey]: val };
      });
    },
    [draftKey],
  );

  const selectHomeAgent = useCallback(
    (nextAgent: string) => {
      userPickedHomeAgentRef.current = true;
      if (nextAgent === homeAgent) return;
      userPickedHomeModelRef.current = false;
      setHomeAgent(nextAgent);
      setModels([]);
      setHomeModel('');
      setHomeEffort('');
      const ag = agents.find((a) => a.id === nextAgent);
      setHomeMode((cur) => (ag?.capabilities.includes('start_options') ? (cur || 'default') : cur === 'plan' ? 'plan' : 'default'));
    },
    [agents, homeAgent],
  );

  const persistDefaultModelSilently = useCallback(
    (agentId: string, model: string, effort = '') => {
      const cleanAgent = normalizeDefaultAgent(agentId);
      const cleanModel = model.trim();
      const cleanEffort = effort.trim();
      if (!cleanAgent || !cleanModel) return;
      setPrefsTracked((prev) => {
        const existing = prev.defaultModels[cleanAgent];
        if (existing && existing.model === cleanModel && (existing.effort ?? '') === cleanEffort) {
          return prev;
        }
        return {
          ...prev,
          defaultModels: {
            ...prev.defaultModels,
            [cleanAgent]: cleanEffort ? { model: cleanModel, effort: cleanEffort } : { model: cleanModel },
          },
        };
      });
    },
    [setPrefsTracked],
  );

  const selectHomeModel = useCallback(
    (nextModel: string) => {
      userPickedHomeModelRef.current = true;
      homeModelRef.current = nextModel;
      setHomeModel(nextModel);
      const modelObj = modelsRef.current.find((m) => m.id === nextModel);
      const supp = modelObj?.supportedEfforts ?? [];
      const curEffort = homeEffortRef.current;
      const resolvedEffort =
        supp.length === 0
          ? ''
          : curEffort && supp.some((e) => e.value === curEffort)
            ? curEffort
            : modelObj?.defaultEffort || supp[0]?.value || '';
      homeEffortRef.current = resolvedEffort;
      setHomeEffort(resolvedEffort);
      persistDefaultModelSilently(homeAgentRef.current, nextModel, resolvedEffort);
    },
    [persistDefaultModelSilently],
  );

  const selectHomeEffort = useCallback<React.Dispatch<React.SetStateAction<string>>>(
    (next) => {
      userPickedHomeModelRef.current = true;
      const resolvedEffort = typeof next === 'function' ? next(homeEffortRef.current) : next;
      homeEffortRef.current = resolvedEffort;
      setHomeEffort(resolvedEffort);
      const curModel = homeModelRef.current;
      if (curModel.trim()) {
        persistDefaultModelSilently(homeAgentRef.current, curModel, resolvedEffort);
      }
    },
    [persistDefaultModelSilently],
  );

  const selectHomeModelAndEffort = useCallback(
    (nextModel: string, nextEffort: string) => {
      userPickedHomeModelRef.current = true;
      homeModelRef.current = nextModel;
      homeEffortRef.current = nextEffort;
      setHomeModel(nextModel);
      setHomeEffort(nextEffort);
      persistDefaultModelSilently(homeAgentRef.current, nextModel, nextEffort);
    },
    [persistDefaultModelSilently],
  );

  const setDefaultModelForAgent = useCallback(
    (agentId: string, model: string, effort = '') => {
      const cleanAgent = normalizeDefaultAgent(agentId);
      const cleanModel = model.trim();
      const cleanEffort = effort.trim();
      if (!cleanAgent || !cleanModel) return;
      setPrefsTracked((prev) => ({
        ...prev,
        defaultModels: {
          ...prev.defaultModels,
          [cleanAgent]: cleanEffort ? { model: cleanModel, effort: cleanEffort } : { model: cleanModel },
        },
      }));
      const agLabel = agentsRef.current.find((a) => a.id === cleanAgent)?.label || cleanAgent;
      const modelLabel = modelsRef.current.find((m) => m.id === cleanModel)?.displayName || cleanModel;
      const fullLabel = cleanEffort ? `${modelLabel} · ${cleanEffort}` : modelLabel;
      pushToastRef.current(
        t.defaultModelSavedToast.replace('{agent}', agLabel).replace('{model}', fullLabel),
      );
    },
    [setPrefsTracked, t.defaultModelSavedToast],
  );

  const clearDefaultModelForAgent = useCallback(
    (agentId: string) => {
      const cleanAgent = normalizeDefaultAgent(agentId);
      if (!cleanAgent) return;
      setPrefsTracked((prev) => {
        if (!(cleanAgent in prev.defaultModels)) return prev;
        const next = { ...prev.defaultModels };
        delete next[cleanAgent];
        return { ...prev, defaultModels: next };
      });
      const agLabel = agentsRef.current.find((a) => a.id === cleanAgent)?.label || cleanAgent;
      pushToastRef.current(t.defaultModelClearedToast.replace('{agent}', agLabel));
    },
    [setPrefsTracked, t.defaultModelClearedToast],
  );

  const setDefaultAgent = useCallback(
    (agentId: string) => {
      const cleanAgent = normalizeDefaultAgent(agentId);
      setPrefsTracked((prev) => ({ ...prev, defaultAgent: cleanAgent }));
      if (!cleanAgent) {
        pushToastRef.current(t.defaultAgentClearedToast);
      } else {
        const agLabel = agentsRef.current.find((a) => a.id === cleanAgent)?.label || cleanAgent;
        pushToastRef.current(t.defaultAgentSavedToast.replace('{agent}', agLabel));
      }
    },
    [setPrefsTracked, t.defaultAgentClearedToast, t.defaultAgentSavedToast],
  );

  const loadTurnActivity = useCallback(
    async (turnId: string) => {
      const c = clientRef.current;
      const tid = activeThreadRef.current;
      const ws = activeWorkspaceRef.current;
      const cleanTurnId = turnId.trim();
      if (!c || !tid || !cleanTurnId || !compactHistoryRef.current) return;
      const cacheKey = `${tid}:${cleanTurnId}`;
      const cached = turnActivityCacheRef.current.get(cacheKey);
      if (cached) {
        setMessages((prev) =>
          prev.map((m) =>
            m.turnSummary?.turnId === cleanTurnId || (m.turnId === cleanTurnId && m.turnSummary)
              ? {
                  ...m,
                  tools: cached,
                  turnSummary: { ...m.turnSummary!, loaded: true, loading: false, loadError: undefined },
                }
              : m,
          ),
        );
        return;
      }
      setMessages((prev) =>
        prev.map((m) =>
          m.turnSummary?.turnId === cleanTurnId || (m.turnId === cleanTurnId && m.turnSummary)
            ? { ...m, turnSummary: { ...m.turnSummary!, loading: true, loadError: undefined } }
            : m,
        ),
      );
      try {
        const res = await c.call<Record<string, unknown>>('threads/turn_activity', {
          thread_id: tid,
          turn_id: cleanTurnId,
          workspace: ws,
        });
        if (activeThreadRef.current !== tid) return;
        const decoded = decodeHistoryMessages(res.messages);
        const tools = decoded.flatMap((m) => m.tools);
        const cache = turnActivityCacheRef.current;
        cache.delete(cacheKey);
        cache.set(cacheKey, tools);
        while (cache.size > 60) {
          const oldest = cache.keys().next().value;
          if (!oldest) break;
          cache.delete(oldest);
        }
        setMessages((prev) =>
          prev.map((m) =>
            m.turnSummary?.turnId === cleanTurnId || (m.turnId === cleanTurnId && m.turnSummary)
              ? {
                  ...m,
                  tools,
                  turnSummary: { ...m.turnSummary!, loaded: true, loading: false, loadError: undefined },
                }
              : m,
          ),
        );
      } catch (err) {
        if (activeThreadRef.current !== tid) return;
        const msg = err instanceof Error ? err.message : 'Failed to load turn activity';
        setMessages((prev) =>
          prev.map((m) =>
            m.turnSummary?.turnId === cleanTurnId || (m.turnId === cleanTurnId && m.turnSummary)
              ? { ...m, turnSummary: { ...m.turnSummary!, loading: false, loadError: msg } }
              : m,
          ),
        );
      }
    },
    [clientRef],
  );

  const returnToLatestHistory = useCallback(() => {
    const backup = latestHistoryBackupRef.current;
    latestHistoryBackupRef.current = null;
    if (backup) {
      setMessages(backup.messages);
      setHistoryCursor(backup.cursor);
    }
    setNewerHistoryCursor(null);
    loadingNewerRef.current = false;
    setLoadingNewer(false);
  }, []);

  const jumpToPromptEntry = useCallback(
    async (entry: PromptIndexEntry): Promise<string> => {
      const c = clientRef.current;
      const tid = activeThreadRef.current;
      const ws = activeWorkspaceRef.current;
      if (!c || !tid || !entry.id) return '';
      if (messagesRef.current.some((m) => m.id === entry.id)) {
        return entry.id;
      }
      if (!entry.cursor || !compactHistoryRef.current) return '';
      const gen = openGenRef.current;
      try {
        const res = await c.call<Record<string, unknown>>('threads/read', {
          thread_id: tid,
          workspace: ws,
          include_turns: true,
          limit: 25,
          cursor: entry.cursor,
          view: 'compact',
        });
        if (gen !== openGenRef.current || activeThreadRef.current !== tid) return '';
        const decoded = settleHistoricalRunningTools(decodeHistoryMessages(res.messages), false);
        const nextCursor = typeof res.next_cursor === 'string' && res.next_cursor ? res.next_cursor : null;
        const afterCursor = typeof res.after_cursor === 'string' && res.after_cursor ? res.after_cursor : null;
        const curMsgs = messagesRef.current;
        const curIds = new Set(curMsgs.map((m) => m.id));
        const overlaps = decoded.some((m) => m.id && curIds.has(m.id));
        if (!afterCursor || overlaps) {
          const merged = mergeOlderHistoryMessages(decoded, curMsgs);
          const visFirstId = curMsgs.find((m) => m.id)?.id;
          const coversStart = !visFirstId || decoded.some((m) => m.id === visFirstId);
          setMessages(merged);
          setHistoryCursor(!afterCursor || coversStart ? nextCursor : historyCursorRef.current);
          setNewerHistoryCursor(null);
          latestHistoryBackupRef.current = null;
        } else {
          if (!latestHistoryBackupRef.current) {
            latestHistoryBackupRef.current = { messages: curMsgs, cursor: historyCursorRef.current };
          }
          setMessages(decoded);
          setHistoryCursor(nextCursor);
          setNewerHistoryCursor(afterCursor);
        }
        return entry.id;
      } catch (err) {
        pushToastRef.current(err instanceof Error ? err.message : 'Failed to jump to prompt', true);
        return '';
      }
    },
    [clientRef],
  );

  const loadNewerHistory = useCallback(async () => {
    const c = clientRef.current;
    const tid = activeThreadRef.current;
    const ws = activeWorkspaceRef.current;
    const afterCursor = newerHistoryCursorRef.current;
    if (!c || !tid || !afterCursor || loadingNewerRef.current || !compactHistoryRef.current) return;
    const gen = openGenRef.current;
    loadingNewerRef.current = true;
    setLoadingNewer(true);
    try {
      const res = await c.call<Record<string, unknown>>('threads/read', {
        thread_id: tid,
        workspace: ws,
        include_turns: true,
        limit: 25,
        after_cursor: afterCursor,
        view: 'compact',
      });
      if (gen !== openGenRef.current || activeThreadRef.current !== tid) return;
      const decoded = settleHistoricalRunningTools(decodeHistoryMessages(res.messages), false);
      const nextAfter =
        typeof res.after_cursor === 'string' && res.after_cursor && res.after_cursor !== afterCursor
          ? res.after_cursor
          : null;
      const backup = latestHistoryBackupRef.current;
      const mergedJump = mergeNewerHistoryMessages(messagesRef.current, decoded);
      const backupIds = new Set(backup?.messages.map((m) => m.id) ?? []);
      const overlapsBackup = Boolean(backup && mergedJump.some((m) => m.id && backupIds.has(m.id)));
      if (!nextAfter || overlapsBackup) {
        const unified = backup ? mergeNewerHistoryMessages(mergedJump, backup.messages) : mergedJump;
        setMessages(unified);
        setNewerHistoryCursor(null);
        latestHistoryBackupRef.current = null;
      } else {
        setMessages(mergedJump);
        setNewerHistoryCursor(nextAfter);
      }
    } catch (err) {
      if (gen === openGenRef.current && activeThreadRef.current === tid) {
        pushToastRef.current(err instanceof Error ? err.message : 'Failed loading newer messages', true);
      }
    } finally {
      if (gen === openGenRef.current && activeThreadRef.current === tid) {
        loadingNewerRef.current = false;
        setLoadingNewer(false);
      }
    }
  }, [clientRef]);

  const threadActions = useThreadSessionActions({
    t,
    clientRef,
    openGenRef,
    activeThreadRef,
    pendingInterruptRef,
    agents,
    models,
    defaultWorkspace,
    homeAgent,
    homeWorkspace,
    homeProjectId,
    homeModel,
    homeEffort,
    homeMode,
    homePermissionMode,
    defaultModels: prefs.defaultModels,
    activeThreadId,
    activeAgent,
    activeWorkspace,
    activeModel,
    activeEffort,
    activeMode,
    activeTurnId,
    historyCursor,
    pendingTurn,
    stoppingTurn,
    draftText,
    attachments,
    setHomeModel,
    setHomeEffort: selectHomeEffort,
    selectHomeModelAndEffort,
    setHomeMode,
    setActiveThreadId,
    setActiveAgent,
    setActiveWorkspace,
    setActiveModel,
    setActiveEffort,
    setActiveMode,
    setModeOptions,
    setPermissionState,
    setDrafts,
    setAttachments,
    setPendingTurn,
    setStoppingTurn,
    setTurnStartedAt,
    setActiveTurnId,
    setRunningThreadIds,
    setMessages,
    setSubagents,
    setHistoryCursor,
    loadingOlderRef,
    compactHistoryRef,
    setLoadingOlder,
    setUsage,
    setLoadingUsage,
    setTakeoverPrompt,
    selectHomeModel,
    applyParsedOptions,
    scheduleSessionsRefresh,
    pushToast,
    connected: hubStatus.connected,
    loadingThread,
    refreshCatalogueAndSessions,
    openThread,
  });

  const restoreFollowUpDraft = useCallback((tid: string, text: string, restoredAttachments?: AttachmentItem[]) => {
    if (text) {
      setDrafts((prev) => ({ ...prev, [tid]: text }));
    }
    if (restoredAttachments && restoredAttachments.length > 0) {
      setAttachments((prev) => {
        const seen = new Set(prev.map((a) => a.path));
        const merged = [...prev];
        for (const item of restoredAttachments) {
          if (merged.length >= 8) break;
          if (!seen.has(item.path)) {
            seen.add(item.path);
            merged.push(item);
          }
        }
        return merged;
      });
    }
  }, []);

  const followUpCtrl = useFollowUpQueue({
    activeThreadId,
    activeThreadRef,
    activeTurnIdRef,
    pendingTurnRef,
    hubConnectedRef,
    decisions,
    decisionsRef,
    pendingPlan,
    pendingPlanRef,
    sendPromptRef,
    pushToastRef,
    onRestoreDraft: restoreFollowUpDraft,
    queuedToast: t.followUpQueuedToast,
    queueFullToast: t.followUpQueueFullToast,
  });

  handleTurnSettledRef.current = followUpCtrl.handleTurnSettled;
  pruneFollowUpQueuesRef.current = followUpCtrl.pruneQueues;
  resetFollowUpQueuesRef.current = followUpCtrl.resetQueues;
  sendPromptRef.current = threadActions.sendPrompt;

  const switchToPreviousSession = useCallback(() => {
    const curId = activeThreadRef.current;
    const valid = new Map(sessionsRef.current.map((s) => [s.id, s]));
    const targetId = recentVisitedRef.current.find((id) => id !== curId && valid.has(id));
    if (!targetId) return;
    const target = valid.get(targetId)!;
    void openThread(target.id, { agent: target.agent, workspace: target.workspace });
  }, [openThread]);

  const navigateSessionHistory = useCallback(
    (delta: -1 | 1) => {
      const valid = new Map(sessionsRef.current.map((s) => [s.id, s]));
      let idx = navCursorRef.current + delta;
      while (idx >= 0 && idx < navHistoryRef.current.length) {
        const candidateId = navHistoryRef.current[idx];
        const target = valid.get(candidateId);
        if (target && candidateId !== activeThreadRef.current) {
          navCursorRef.current = idx;
          navNavigatingRef.current = true;
          void openThread(target.id, { agent: target.agent, workspace: target.workspace }).finally(() => {
            navNavigatingRef.current = false;
          });
          return;
        }
        idx += delta;
      }
    },
    [openThread],
  );

  const setHomeProjectAndWorkspace = useCallback(
    (projectId: string) => {
      setHomeProjectId(projectId);
      if (projectId) {
        const proj = projects.find((p) => p.id === projectId);
        if (proj?.root) {
          setHomeWorkspace(proj.root);
        }
      } else if (defaultWorkspace) {
        setHomeWorkspace(defaultWorkspace);
      }
    },
    [defaultWorkspace, projects],
  );

  const visibleSessions = useMemo(
    () => filterSidebarSessions(sessions, orchCtrl.orchestratorRuns),
    [orchCtrl.orchestratorRuns, sessions],
  );

  const orchestratorSupported =
    Boolean(Array.isArray(hubStatus.ready?.capabilities) && hubStatus.ready.capabilities.includes('orchestrator_runs')) ||
    agents.some((a) => a.capabilities.includes('orchestrator_runs')) ||
    orchCtrl.orchestratorRuns.length > 0;

  const effectiveRunningThreadIds = useMemo(() => {
    if (activeThreadId && (pendingTurn || Boolean(activeTurnId))) {
      return addThreadId(runningThreadIds, activeThreadId);
    }
    return runningThreadIds;
  }, [activeThreadId, activeTurnId, pendingTurn, runningThreadIds]);

  const { recentChats } = useTrayRecentChats({
    activeHostId: hostsCtrl.activeHostId,
    activeHostName: hostsCtrl.activeHostName,
    sessions,
    showArchived,
    bootstrapSyncedRef,
    runningThreadIds: effectiveRunningThreadIds,
    unreadThreadIds,
    waitingCount: decisions.length,
    closeToTray: prefs.closeToTray,
  });

  return {
    t,
    prefs,
    setPrefs: setPrefsTracked,
    configDir,
    activeThemeId,
    palette,
    syntax,
    client,
    bridgeError,
    hubStatus,
    defaultWorkspace,
    hostname,
    versionStr,
    hosts: hostsCtrl.hosts,
    activeHostId: hostsCtrl.activeHostId,
    activeHostName: hostsCtrl.activeHostName,
    activeHostTransport: hostsCtrl.activeHostTransport,
    loadingHosts: hostsCtrl.loadingHosts,
    switchingHost: hostsCtrl.switchingHost,
    startingLocalHost: hostsCtrl.startingLocalHost,
    refreshHosts: hostsCtrl.refreshHosts,
    connectHost: hostsCtrl.connectHost,
    applyExternalHostSwitch: hostsCtrl.applyExternalHostSwitch,
    saveHost: hostsCtrl.saveHost,
    deleteHost: hostsCtrl.deleteHost,
    testHost: hostsCtrl.testHost,
    parsePairUri: hostsCtrl.parsePairUri,
    discoverRelayHosts: hostsCtrl.discoverRelayHosts,
    agents,
    projects,
    sessions: visibleSessions,
    allSessions: sessions,
    runningThreadIds: effectiveRunningThreadIds,
    unreadThreadIds,
    recentChats,
    orchestratorRuns: orchCtrl.orchestratorRuns,
    orchestratorSupported,
    activeOrchRunId: orchCtrl.activeOrchRunId,
    loadingOrchRun: orchCtrl.loadingOrchRun,
    orchActionBusy: orchCtrl.orchActionBusy,
    openOrchestratorRun: orchCtrl.openOrchestratorRun,
    refreshOrchestratorRuns: orchCtrl.refreshOrchestratorRuns,
    startOrchestratorRun: orchCtrl.startOrchestratorRun,
    approveOrchestratorGate: orchCtrl.approveOrchestratorGate,
    cancelOrchestratorRun: orchCtrl.cancelOrchestratorRun,
    retryOrchestratorRun: orchCtrl.retryOrchestratorRun,
    sendOrchestratorFollowUp: orchCtrl.sendOrchestratorFollowUp,
    cleanupOrchestratorWorktree: orchCtrl.cleanupOrchestratorWorktree,
    deleteOrchestratorRun: orchCtrl.deleteOrchestratorRun,
    showArchived,
    setShowArchived: (val: boolean) => {
      setShowArchived(val);
      setSessions([]);
      setLoadingCatalogue(true);
      if (clientRef.current) {
        void refreshCatalogueAndSessions(clientRef.current, val, false);
      }
    },
    homeAgent,
    setHomeAgent: selectHomeAgent,
    homeWorkspace,
    setHomeWorkspace,
    homeProjectId,
    setHomeProjectId: setHomeProjectAndWorkspace,
    homeModel,
    setHomeModel: selectHomeModel,
    homeEffort,
    setHomeEffort: selectHomeEffort,
    setDefaultModelForAgent,
    clearDefaultModelForAgent,
    setDefaultAgent,
    homeMode,
    setHomeMode,
    homePermissionMode,
    setHomePermissionMode,
    activeThreadId,
    activeAgent,
    activeWorkspace,
    activeBranch,
    activeModel,
    activeEffort,
    activeMode,
    availableModes,
    modeOptions,
    models,
    thoughtOptions,
    plannerOption,
    executorOption,
    sessionOptions,
    permissionState,
    slashCommands,
    messages,
    subagents,
    promptIndex,
    loadingCatalogue,
    loadingThread,
    loadingOlder,
    loadingNewer,
    loadingModels,
    loadingPermissions,
    loadingUsage,
    historyCursor,
    newerHistoryCursor,
    activeTurnId,
    turnStartedAt,
    pendingTurn,
    stoppingTurn,
    decisions,
    pendingPlan,
    usage,
    goal,
    setGoal,
    takeoverPrompt,
    dismissTakeoverPrompt: () => setTakeoverPrompt(null),
    takeoverThread,
    dismissDecision: (id: string) => setDecisions((prev) => prev.filter((d) => d.id !== id)),
    clearPendingPlan: () => setPendingPlan(null),
    draftText,
    setDraftText,
    attachments,
    setAttachments,
    toasts,
    pushToast,
    dismissToast,
    inAppNotifications: notifCtrl.inAppNotifications,
    dismissInAppNotification: notifCtrl.dismissInAppNotification,
    openInAppNotification: notifCtrl.openInAppNotification,
    openNotificationTarget: notifCtrl.openNotificationTarget,
    sendTestNotification: notifCtrl.sendTestNotification,
    previewNotificationSound: notifCtrl.previewNotificationSound,
    selectCustomSoundPath: notifCtrl.selectCustomSoundPath,
    uploadNotificationSound: notifCtrl.uploadNotificationSound,
    resetToHome,
    openThread,
    sendPrompt: threadActions.sendPrompt,
    sendStructuredParts: threadActions.sendStructuredParts,
    sendQuickPrompt: threadActions.sendQuickPrompt,
    activeFollowUpQueue: followUpCtrl.activeFollowUpQueue,
    enqueueFollowUp: followUpCtrl.enqueueFollowUp,
    removeQueuedFollowUp: followUpCtrl.removeQueuedFollowUp,
    moveQueuedFollowUp: followUpCtrl.moveQueuedFollowUp,
    editQueuedFollowUp: followUpCtrl.editQueuedFollowUp,
    toggleFollowUpPaused: followUpCtrl.toggleFollowUpPaused,
    clearQueuedFollowUps: followUpCtrl.clearQueuedFollowUps,
    dispatchNextFollowUp: () => followUpCtrl.dispatchNextFollowUp(),
    markAllRead,
    switchToPreviousSession,
    navigateSessionHistory,
    previewSupported:
      (Array.isArray(hubStatus.ready?.capabilities) &&
        hubStatus.ready.capabilities.includes('preview_tunnel')) ||
      agents.some((a) => a.capabilities.includes('preview_tunnel')),
    computerSupported:
      Array.isArray(hubStatus.ready?.capabilities) &&
      hubStatus.ready.capabilities.includes('computer_use'),
    compactHistorySupported:
      Array.isArray(hubStatus.ready?.capabilities) &&
      hubStatus.ready.capabilities.includes('compact_history'),
    subscribeComputerEvents,
    previewCodeUpdatedNonce,
    previewTurnCompletedNonce,
    interruptTurn: threadActions.interruptTurn,
    changeMode: threadActions.changeMode,
    changeModel: threadActions.changeModel,
    changeEffort: threadActions.changeEffort,
    changeModelAndEffort: threadActions.changeModelAndEffort,
    changeOption: threadActions.changeOption,
    loadPermissionProfiles: threadActions.loadPermissionProfiles,
    changePermissionProfile: threadActions.changePermissionProfile,
    refreshUsage: threadActions.refreshUsage,
    toggleProjectExpanded,
    toggleProjectsCollapsed,
    collapseAllProjects,
    togglePinThread,
    prunePinnedThreads: pruneThreadState,
    removeExpandedProject,
    bookmarks,
    toggleMessageBookmark,
    removeMessageBookmark,
    getMessagesSnapshot,
    trimCachedMessages,
    adjustZoom,
    resetZoom,
    resetDesktopConfig,
    snippets: snippetsCtrl.snippets,
    loadingSnippets: snippetsCtrl.loadingSnippets,
    pinnedSnippetNames: snippetsCtrl.pinnedSnippetNames,
    togglePinSnippet: snippetsCtrl.togglePinSnippet,
    moveSnippet: snippetsCtrl.moveSnippet,
    refreshSnippets: snippetsCtrl.refreshSnippets,
    saveSnippet: snippetsCtrl.saveSnippet,
    deleteSnippet: snippetsCtrl.deleteSnippet,
    startLocalHost: hostsCtrl.startLocalHost,
    retryHostConnection: hostsCtrl.retryHostConnection,
    refreshAll: () => clientRef.current && refreshCatalogueAndSessions(clientRef.current, showArchivedRef.current, true),
    loadOlderHistory: threadActions.loadOlderHistory,
    loadNewerHistory,
    returnToLatestHistory,
    jumpToPromptEntry,
    loadTurnActivity,
    forkFromMessage: threadActions.forkFromMessage,
  };
}
