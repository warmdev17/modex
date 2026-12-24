import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { stringsFor } from '../i18n/strings';
import { applyDesktopDisplaySettings, applyThemeVariables } from '../theme/applyTheme';
import { resolveActiveThemeId, resolveThemeAndSyntax } from '../theme/catalog';
import { resolveBridgeConfig } from '../lib/bridgeConfig';
import type { NotificationClickPayload } from '../lib/notifications';
import {
  decodeHistoryMessages,
  extractSubagentsFromHistory,
  extractPendingPlanFromHistory,
  filterSidebarSessions,
  isClearableTerminalSubagentStatus,
  parseAgentsList,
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
import type { TrayRecentChat } from '../lib/tauriNative';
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
  PREFS_KEY,
  bundleToPrefs,
  defaultDesktopPrefsSlice,
  hasLegacyLocalStoragePrefs,
  loadPrefs,
  normalizeDefaultAgent,
  normalizePositiveClamp,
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
import { useThreadSessionActions } from './useThreadSessionActions';

export type { PersistedPrefs };
export {
  bundleToPrefs,
  prefsToConfigPatch,
  shouldMigrateLegacyPrefs,
  syncInitialConfig,
  defaultDesktopPrefsSlice,
  applyThreadsUpdatedToSessionList,
};

export const DRAFTS_STORAGE_KEY = 'modex.desktop.drafts.v1';
export const ATTACHMENTS_STORAGE_KEY = 'modex.desktop.attachments.v1';
export const DISMISSED_SUBAGENTS_STORAGE_KEY = 'modex.desktop.dismissedSubagents.v1';
export const RECENT_CHATS_STORAGE_KEY = 'modex.desktop.recentChats.v1';
const MAX_STORED_COMPOSER_KEYS = 64;
const MAX_STORED_DRAFT_CHARS = 32768;
const MAX_DISMISSED_SUBAGENT_KEYS = 64;
const MAX_DISMISSED_SUBAGENTS_PER_KEY = 256;
const MAX_STORED_RECENT_CHATS = 8;

export function dismissedSubagentKey(hostId: string, threadId: string): string {
  return `${(hostId || 'local').trim()}:${threadId.trim()}`;
}

export function loadDismissedSubagents(): Record<string, string[]> {
  try {
    const raw = localStorage.getItem(DISMISSED_SUBAGENTS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, string[]> = {};
    for (const [k, val] of Object.entries(parsed as Record<string, unknown>).slice(-MAX_DISMISSED_SUBAGENT_KEYS)) {
      if (!k || !Array.isArray(val)) continue;
      const ids = Array.from(
        new Set(val.filter((x): x is string => typeof x === 'string' && x.trim().length > 0)),
      ).slice(-MAX_DISMISSED_SUBAGENTS_PER_KEY);
      if (ids.length > 0) out[k] = ids;
    }
    return out;
  } catch {
    return {};
  }
}

export function saveDismissedSubagents(map: Record<string, string[]>): void {
  try {
    const entries = Object.entries(map).filter(([k, v]) => Boolean(k) && Array.isArray(v) && v.length > 0);
    const bounded = Object.fromEntries(
      entries.slice(-MAX_DISMISSED_SUBAGENT_KEYS).map(([k, v]) => [k, v.slice(-MAX_DISMISSED_SUBAGENTS_PER_KEY)]),
    );
    localStorage.setItem(DISMISSED_SUBAGENTS_STORAGE_KEY, JSON.stringify(bounded));
  } catch {
    // Ignore storage quota/unavailable errors.
  }
}

export function partitionClearableSubagents(items: SubagentItem[]): {
  kept: SubagentItem[];
  clearedIds: string[];
} {
  const kept: SubagentItem[] = [];
  const clearedIds: string[] = [];
  for (const item of items) {
    if (isClearableTerminalSubagentStatus(item.status)) {
      clearedIds.push(item.id);
    } else {
      kept.push(item);
    }
  }
  return { kept, clearedIds };
}

export function loadStoredRecentChats(): TrayRecentChat[] {
  try {
    const raw = localStorage.getItem(RECENT_CHATS_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const out: TrayRecentChat[] = [];
    for (const item of parsed.slice(0, MAX_STORED_RECENT_CHATS)) {
      if (!item || typeof item !== 'object') continue;
      const r = item as Record<string, unknown>;
      if (typeof r.thread_id !== 'string' || !r.thread_id.trim()) continue;
      out.push({
        host_id: typeof r.host_id === 'string' && r.host_id.trim() ? r.host_id : 'local',
        host_name: typeof r.host_name === 'string' && r.host_name.trim() ? r.host_name : 'This computer',
        thread_id: r.thread_id,
        title: typeof r.title === 'string' ? r.title : r.thread_id,
        agent: typeof r.agent === 'string' ? r.agent : '',
        workspace: typeof r.workspace === 'string' ? r.workspace : '',
        updated_at: typeof r.updated_at === 'number' ? r.updated_at : 0,
        running: false,
        unread: false,
      });
    }
    return out;
  } catch {
    return [];
  }
}

export function saveStoredRecentChats(items: TrayRecentChat[]): void {
  try {
    const bounded = items.slice(0, MAX_STORED_RECENT_CHATS).map((it) => ({
      ...it,
      running: false,
      unread: false,
    }));
    localStorage.setItem(RECENT_CHATS_STORAGE_KEY, JSON.stringify(bounded));
  } catch {
    // Ignore storage quota/unavailable errors.
  }
}

export function mergeRecentChatsCache(
  existing: TrayRecentChat[],
  hostId: string,
  hostName: string,
  unarchivedSessions: SessionItem[],
): TrayRecentChat[] {
  const cleanHost = (hostId || 'local').trim();
  const cleanHostName = (hostName || (cleanHost === 'local' ? 'This computer' : cleanHost)).trim();
  const byKey = new Map<string, TrayRecentChat>();
  for (const prev of existing) {
    if (!prev.thread_id) continue;
    byKey.set(`${prev.host_id}:${prev.thread_id}`, {
      ...prev,
      running: false,
      unread: false,
    });
  }
  for (const s of unarchivedSessions) {
    if (s.archived || !s.id) continue;
    byKey.set(`${cleanHost}:${s.id}`, {
      host_id: cleanHost,
      host_name: cleanHostName,
      thread_id: s.id,
      title: s.title || s.id,
      agent: s.agent || '',
      workspace: s.workspace || '',
      updated_at: s.updatedAt || 0,
      running: false,
      unread: false,
    });
  }
  return Array.from(byKey.values())
    .sort((a, b) => {
      if (b.updated_at !== a.updated_at) return b.updated_at - a.updated_at;
      return a.thread_id.localeCompare(b.thread_id);
    })
    .slice(0, MAX_STORED_RECENT_CHATS);
}

export function loadStoredDrafts(): Record<string, string> {
  try {
    const raw = localStorage.getItem(DRAFTS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, string> = {};
    const entries = Object.entries(parsed as Record<string, unknown>);
    for (const [key, val] of entries.slice(-MAX_STORED_COMPOSER_KEYS)) {
      if (!key || typeof val !== 'string' || val.length === 0) continue;
      out[key] = val.slice(0, MAX_STORED_DRAFT_CHARS);
    }
    return out;
  } catch {
    return {};
  }
}

export function saveStoredDrafts(drafts: Record<string, string>) {
  try {
    const entries = Object.entries(drafts).filter(([k, v]) => Boolean(k) && typeof v === 'string' && v.length > 0);
    const bounded = Object.fromEntries(
      entries.slice(-MAX_STORED_COMPOSER_KEYS).map(([k, v]) => [k, v.slice(0, MAX_STORED_DRAFT_CHARS)]),
    );
    localStorage.setItem(DRAFTS_STORAGE_KEY, JSON.stringify(bounded));
  } catch {
    // Ignore storage quota/unavailable errors.
  }
}

export function loadStoredAttachments(): Record<string, AttachmentItem[]> {
  try {
    const raw = localStorage.getItem(ATTACHMENTS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, AttachmentItem[]> = {};
    for (const [key, val] of Object.entries(parsed as Record<string, unknown>).slice(-MAX_STORED_COMPOSER_KEYS)) {
      if (!key || !Array.isArray(val)) continue;
      const items: AttachmentItem[] = [];
      for (const item of val.slice(0, 32)) {
        if (!item || typeof item !== 'object') continue;
        const rec = item as Record<string, unknown>;
        if (typeof rec.path !== 'string' || !rec.path.trim()) continue;
        if (typeof rec.name !== 'string') continue;
        const kind = rec.kind === 'image' ? 'image' : 'file';
        items.push({
          path: rec.path,
          name: rec.name,
          kind,
          size: typeof rec.size === 'number' ? rec.size : undefined,
        });
      }
      if (items.length > 0) out[key] = items;
    }
    return out;
  } catch {
    return {};
  }
}

export function saveStoredAttachments(byThread: Record<string, AttachmentItem[]>) {
  try {
    const entries = Object.entries(byThread).filter(([k, v]) => Boolean(k) && Array.isArray(v) && v.length > 0);
    const bounded = Object.fromEntries(entries.slice(-MAX_STORED_COMPOSER_KEYS).map(([k, v]) => [k, v.slice(0, 32)]));
    localStorage.setItem(ATTACHMENTS_STORAGE_KEY, JSON.stringify(bounded));
  } catch {
    // Ignore storage quota/unavailable errors.
  }
}

export function useModexStore() {
  const hadLegacyPrefsRef = useRef<boolean | null>(null);
  if (hadLegacyPrefsRef.current === null) {
    hadLegacyPrefsRef.current = hasLegacyLocalStoragePrefs();
  }
  const [prefs, setPrefs] = useState<PersistedPrefs>(loadPrefs);
  const initialPrefsRef = useRef<PersistedPrefs>(prefs);
  const prefsDirtyBeforeHydrateRef = useRef<boolean>(false);
  const configHydratedRef = useRef<boolean>(false);
  const [configHydrated, setConfigHydrated] = useState<boolean>(false);
  const lastSyncedPatchJsonRef = useRef<string>('');
  const configSaveTimerRef = useRef<number | null>(null);
  const [configDir, setConfigDir] = useState<string>('');
  const [systemDark, setSystemDark] = useState<boolean>(() =>
    typeof window !== 'undefined' ? window.matchMedia('(prefers-color-scheme: dark)').matches : true,
  );

  const setPrefsTracked: typeof setPrefs = useCallback((updater) => {
    if (!configHydratedRef.current) {
      prefsDirtyBeforeHydrateRef.current = true;
    }
    setPrefs(updater);
  }, []);

  useEffect(() => {
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
    } catch {
      // Ignore
    }
  }, [prefs]);

  useEffect(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const handler = (e: MediaQueryListEvent) => setSystemDark(e.matches);
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, []);

  const activeThemeId = useMemo(
    () => resolveActiveThemeId(prefs.themeMode, prefs.darkThemeId, prefs.lightThemeId, systemDark),
    [prefs.themeMode, prefs.darkThemeId, prefs.lightThemeId, systemDark],
  );

  const { palette, syntax } = useMemo(
    () => resolveThemeAndSyntax(activeThemeId, prefs.accentId),
    [activeThemeId, prefs.accentId],
  );

  useEffect(() => {
    applyThemeVariables(palette, syntax);
  }, [palette, syntax]);

  useEffect(() => {
    applyDesktopDisplaySettings({
      zoom: prefs.zoom,
      uiFont: prefs.uiFont,
      uiFontSize: prefs.uiFontSize,
      monoFont: prefs.monoFont,
      monoFontSize: prefs.monoFontSize,
      terminalFontSize: prefs.terminalFontSize,
      chatWidth: prefs.chatWidth,
      density: prefs.density,
      sidebarPosition: prefs.sidebarPosition,
      transparentComposer: prefs.transparentComposer,
    });
  }, [
    prefs.chatWidth,
    prefs.density,
    prefs.monoFont,
    prefs.monoFontSize,
    prefs.sidebarPosition,
    prefs.terminalFontSize,
    prefs.transparentComposer,
    prefs.uiFont,
    prefs.uiFontSize,
    prefs.zoom,
  ]);

  const t = useMemo(() => stringsFor(prefs.lang), [prefs.lang]);

  const [client, setClient] = useState<ModexWSClient | null>(null);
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
  const [recentChatsCache, setRecentChatsCache] = useState<TrayRecentChat[]>(loadStoredRecentChats);
  const dismissedSubagentsRef = useRef<Record<string, string[]>>(loadDismissedSubagents());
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
  const [loadingCatalogue, setLoadingCatalogue] = useState<boolean>(true);
  const [loadingThread, setLoadingThread] = useState<boolean>(false);
  const [loadingOlder, setLoadingOlder] = useState<boolean>(false);
  const [loadingModels, setLoadingModels] = useState<boolean>(false);
  const [loadingPermissions, setLoadingPermissions] = useState<boolean>(false);
  const [loadingUsage, setLoadingUsage] = useState<boolean>(false);
  const loadingOlderRef = useRef(false);
  const [historyCursor, setHistoryCursor] = useState<string | null>(null);
  const [activeTurnId, setActiveTurnId] = useState<string>('');
  const [turnStartedAt, setTurnStartedAt] = useState<number>(0);
  const [pendingTurn, setPendingTurn] = useState<boolean>(false);
  const [stoppingTurn, setStoppingTurn] = useState<boolean>(false);

  const [decisions, setDecisions] = useState<DecisionItem[]>([]);
  const [pendingPlan, setPendingPlan] = useState<PendingPlanItem | null>(null);
  const [usage, setUsage] = useState<SessionUsage | null>(null);
  const [goal, setGoal] = useState<SessionGoal | null>(null);
  const [takeoverPrompt, setTakeoverPrompt] = useState<TakeoverPrompt | null>(null);

  const [drafts, setDrafts] = useState<Record<string, string>>(loadStoredDrafts);
  const [attachmentsByThread, setAttachmentsByThread] = useState<Record<string, AttachmentItem[]>>(loadStoredAttachments);
  const [toasts, setToasts] = useState<ToastItem[]>([]);

  const toastSeqRef = useRef(1);
  const toastTimersRef = useRef<Map<number, number>>(new Map());
  const draftsRef = useRef<Record<string, string>>(drafts);
  draftsRef.current = drafts;
  const attachmentsByThreadRef = useRef<Record<string, AttachmentItem[]>>(attachmentsByThread);
  attachmentsByThreadRef.current = attachmentsByThread;
  const bootstrapSyncedRef = useRef(false);
  const pendingCrossHostNavRef = useRef<NotificationClickPayload | null>(null);
  const prefsRef = useRef<PersistedPrefs>(prefs);
  prefsRef.current = prefs;
  const clientRef = useRef<ModexWSClient | null>(null);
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

  useEffect(() => {
    const timer = window.setTimeout(() => {
      saveStoredDrafts(drafts);
      saveStoredAttachments(attachmentsByThread);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [attachmentsByThread, drafts]);

  useEffect(() => {
    const flushComposerStorage = () => {
      saveStoredDrafts(draftsRef.current);
      saveStoredAttachments(attachmentsByThreadRef.current);
    };
    window.addEventListener('beforeunload', flushComposerStorage);
    window.addEventListener('pagehide', flushComposerStorage);
    const timers = toastTimersRef.current;
    return () => {
      flushComposerStorage();
      window.removeEventListener('beforeunload', flushComposerStorage);
      window.removeEventListener('pagehide', flushComposerStorage);
      timers.forEach((tid) => window.clearTimeout(tid));
      timers.clear();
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
    clientRef,
    prefsRef,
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

  const getDismissedSubagentIds = useCallback((threadId: string): Set<string> => {
    const key = dismissedSubagentKey(hostsCtrl.activeHostRef.current, threadId);
    return new Set(dismissedSubagentsRef.current[key] ?? []);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const clearCompletedSubagents = useCallback(() => {
    const tid = activeThreadRef.current;
    if (!tid) return;
    const key = dismissedSubagentKey(hostsCtrl.activeHostRef.current, tid);
    setSubagents((prev) => {
      const { kept, clearedIds } = partitionClearableSubagents(prev);
      if (clearedIds.length === 0) return prev;
      const merged = Array.from(new Set([...(dismissedSubagentsRef.current[key] ?? []), ...clearedIds])).slice(
        -MAX_DISMISSED_SUBAGENTS_PER_KEY,
      );
      dismissedSubagentsRef.current = {
        ...dismissedSubagentsRef.current,
        [key]: merged,
      };
      saveDismissedSubagents(dismissedSubagentsRef.current);
      return kept;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const resetToHome = useCallback(() => {
    openGenRef.current++;
    orchCtrl.orchOpenGenRef.current++;
    loadingThreadRef.current = '';
    loadingOlderRef.current = false;
    pendingInterruptRef.current = false;
    setLoadingThread(false);
    setLoadingOlder(false);
    setLoadingModels(false);
    setLoadingPermissions(false);
    setLoadingUsage(false);
    orchCtrl.setActiveOrchRunId('');
    orchCtrl.setLoadingOrchRun(false);
    setActiveThreadId('');
    setMessages([]);
    setSubagents([]);
    setHistoryCursor(null);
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
      pendingInterruptRef.current = false;
      orchCtrl.setActiveOrchRunId('');
      orchCtrl.setLoadingOrchRun(false);
      setTakeoverPrompt(null);
      setLoadingThread(true);
      setLoadingOlder(false);
      setLoadingUsage(true);
      clearUnreadForThread(threadId);
      setActiveThreadId(threadId);
      setActiveAgent(agent);
      setActiveWorkspace(ws);
      setMessages([]);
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
        const readP = c.call<Record<string, unknown>>('threads/read', {
          thread_id: threadId,
          workspace: ws,
          include_turns: true,
          limit: 25,
        });
        const optsP = supportsOptions
          ? c.call<Record<string, unknown>>('threads/options', { thread_id: threadId, workspace: ws }).catch(() => null)
          : Promise.resolve(null);
        const [readRes, optsRes] = await Promise.all([readP, optsP]);
        if (gen !== openGenRef.current) return;

        const rawTurnId = typeof readRes.active_turn_id === 'string' ? readRes.active_turn_id.trim() : '';
        const isActiveTurn = Boolean(rawTurnId) || readRes.active_turn === true;
        const turnId = rawTurnId || (isActiveTurn ? 'active' : '');
        const epochChanged = (threadTurnEpochRef.current.get(threadId) ?? 0) !== startTurnEpoch;
        const decoded = settleHistoricalRunningTools(decodeHistoryMessages(readRes.messages), isActiveTurn);
        setMessages(decoded);
        const dismissedIds = getDismissedSubagentIds(threadId);
        const extractedSubagents = extractSubagentsFromHistory(readRes.messages, turnId, true);
        setSubagents(
          dismissedIds.size > 0
            ? extractedSubagents.filter((s) => !dismissedIds.has(s.id))
            : extractedSubagents,
        );
        setPendingPlan(extractPendingPlanFromHistory(readRes.messages, threadId));
        setHistoryCursor(typeof readRes.next_cursor === 'string' && readRes.next_cursor ? readRes.next_cursor : null);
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
            if (st.instance_changed) {
              setRunningThreadIds(new Set());
            }
            void refreshCatalogueAndSessions(c, showArchivedRef.current, true);
            if (st.instance_changed && activeThreadRef.current) {
              void openThreadRef.current(activeThreadRef.current);
            } else if (st.instance_changed && orchCtrl.activeOrchRunRef.current && orchCtrl.openOrchRunRef.current) {
              void orchCtrl.openOrchRunRef.current(orchCtrl.activeOrchRunRef.current);
            }
          } else if (Boolean(st.error) || !st.reconnecting) {
            setLoadingCatalogue(false);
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
        void syncInitialConfig(c, initialPrefsRef.current, Boolean(hadLegacyPrefsRef.current))
          .then(({ bundle, migrated }) => {
            if (!mounted) return;
            setConfigDir(bundle.config_dir || '');
            const diskPrefs = bundleToPrefs(bundle);
            lastSyncedPatchJsonRef.current = JSON.stringify(prefsToConfigPatch(diskPrefs));
            configHydratedRef.current = true;
            if (!migrated && !prefsDirtyBeforeHydrateRef.current) {
              setPrefs(diskPrefs);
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
            }
            setConfigHydrated(true);
          })
          .catch(() => {
            if (mounted) {
              configHydratedRef.current = true;
              setConfigHydrated(true);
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
      if (configSaveTimerRef.current !== null) window.clearTimeout(configSaveTimerRef.current);
      wsInstance?.close();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshCatalogueAndSessions]);

  useEffect(() => {
    if (!client || !configHydrated) return;
    const patch = prefsToConfigPatch(prefs);
    const nextJson = JSON.stringify(patch);
    if (nextJson === lastSyncedPatchJsonRef.current) return;
    if (configSaveTimerRef.current !== null) {
      window.clearTimeout(configSaveTimerRef.current);
    }
    configSaveTimerRef.current = window.setTimeout(() => {
      configSaveTimerRef.current = null;
      void client
        .saveConfig(patch)
        .then(() => {
          lastSyncedPatchJsonRef.current = nextJson;
        })
        .catch(() => {
          // Non-fatal: keep localStorage cache until next edit or reconnect
        });
    }, 250);
    return () => {
      if (configSaveTimerRef.current !== null) {
        window.clearTimeout(configSaveTimerRef.current);
        configSaveTimerRef.current = null;
      }
    };
  }, [client, configHydrated, prefs]);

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
    setLoadingOlder,
    getDismissedSubagentIds,
    setUsage,
    setLoadingUsage,
    setTakeoverPrompt,
    selectHomeModel,
    applyParsedOptions,
    scheduleSessionsRefresh,
    pushToast,
  });

  const toggleProjectExpanded = useCallback(
    (projectId: string) => {
      setPrefsTracked((prev) => {
        const exists = prev.expandedProjects.includes(projectId);
        return {
          ...prev,
          expandedProjects: exists
            ? prev.expandedProjects.filter((id) => id !== projectId)
            : [...prev.expandedProjects, projectId],
        };
      });
    },
    [setPrefsTracked],
  );

  const adjustZoom = useCallback(
    (delta: number) => {
      setPrefsTracked((prev) => ({
        ...prev,
        zoom: normalizePositiveClamp(prev.zoom + delta, 80, 150, 100),
      }));
    },
    [setPrefsTracked],
  );

  const resetZoom = useCallback(() => {
    setPrefsTracked((prev) => ({ ...prev, zoom: 100 }));
  }, [setPrefsTracked]);

  const resetDesktopConfig = useCallback(async () => {
    const c = clientRef.current;
    if (configSaveTimerRef.current !== null) {
      window.clearTimeout(configSaveTimerRef.current);
      configSaveTimerRef.current = null;
    }
    if (c) {
      try {
        const nextBundle = await c.resetConfig('desktop');
        const nextPrefs = bundleToPrefs(nextBundle);
        lastSyncedPatchJsonRef.current = JSON.stringify(prefsToConfigPatch(nextPrefs));
        configHydratedRef.current = true;
        prefsDirtyBeforeHydrateRef.current = false;
        setPrefs(nextPrefs);
        pushToast(prefsRef.current.lang === 'vi' ? 'Đã đặt lại cài đặt Desktop mặc định' : 'Desktop settings reset to defaults');
        return;
      } catch (err) {
        pushToast(err instanceof Error ? err.message : 'Reset failed', true);
        return;
      }
    }
    setPrefsTracked((prev) => ({
      ...prev,
      ...defaultDesktopPrefsSlice(),
    }));
    pushToast(prefsRef.current.lang === 'vi' ? 'Đã đặt lại cài đặt Desktop mặc định' : 'Desktop settings reset to defaults');
  }, [pushToast, setPrefsTracked]);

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

  useEffect(() => {
    if (showArchived || !bootstrapSyncedRef.current) return;
    setRecentChatsCache((prev) => {
      const next = mergeRecentChatsCache(prev, hostsCtrl.activeHostId, hostsCtrl.activeHostName, sessions);
      saveStoredRecentChats(next);
      return next;
    });
  }, [hostsCtrl.activeHostId, hostsCtrl.activeHostName, sessions, showArchived]);

  const recentChats = useMemo<TrayRecentChat[]>(() => {
    const activeHost = hostsCtrl.activeHostId;
    return recentChatsCache.map((item) => ({
      ...item,
      running: item.host_id === activeHost && effectiveRunningThreadIds.has(item.thread_id),
      unread: item.host_id === activeHost && unreadThreadIds.has(item.thread_id),
    }));
  }, [effectiveRunningThreadIds, hostsCtrl.activeHostId, recentChatsCache, unreadThreadIds]);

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
    clearCompletedSubagents,
    loadingCatalogue,
    loadingThread,
    loadingOlder,
    loadingModels,
    loadingPermissions,
    loadingUsage,
    historyCursor,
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
    resetToHome,
    openThread,
    sendPrompt: threadActions.sendPrompt,
    sendStructuredParts: threadActions.sendStructuredParts,
    sendQuickPrompt: threadActions.sendQuickPrompt,
    previewSupported:
      (Array.isArray(hubStatus.ready?.capabilities) &&
        hubStatus.ready.capabilities.includes('preview_tunnel')) ||
      agents.some((a) => a.capabilities.includes('preview_tunnel')),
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
    adjustZoom,
    resetZoom,
    resetDesktopConfig,
    snippets: snippetsCtrl.snippets,
    loadingSnippets: snippetsCtrl.loadingSnippets,
    refreshSnippets: snippetsCtrl.refreshSnippets,
    saveSnippet: snippetsCtrl.saveSnippet,
    deleteSnippet: snippetsCtrl.deleteSnippet,
    startLocalHost: hostsCtrl.startLocalHost,
    retryHostConnection: hostsCtrl.retryHostConnection,
    refreshAll: () => clientRef.current && refreshCatalogueAndSessions(clientRef.current, showArchivedRef.current, true),
    loadOlderHistory: threadActions.loadOlderHistory,
  };
}
