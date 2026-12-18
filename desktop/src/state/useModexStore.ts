import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { stringsFor, type Lang } from '../i18n/strings';
import {
  applyDesktopDisplaySettings,
  applyThemeVariables,
  type ChatWidthChoice,
  type DensityChoice,
  type MonoFontChoice,
  type SidebarPositionChoice,
  type UIFontChoice,
} from '../theme/applyTheme';
import {
  DEFAULT_DESKTOP_KEYBINDINGS,
  normalizeDesktopKeybindings,
} from '../lib/keybindings';
import { resolveActiveThemeId, resolveThemeAndSyntax, type ThemeMode } from '../theme/catalog';
import { resolveBridgeConfig, restartTauriBridge, isTauriRuntime, focusTauriMainWindow } from '../lib/bridgeConfig';
import {
  DEFAULT_NOTIFICATION_PREFS,
  NotificationDeduplicator,
  canonicalDedupKey,
  evaluateHubNotificationEvent,
  normalizeNotificationPrefs,
  type InAppNotificationItem,
  type NotificationClickPayload,
} from '../lib/notifications';
import {
  decodeHistoryMessages,
  extractPendingPlanFromHistory,
  filterSidebarSessions,
  isSubagentOrInternalEvent,
  parseAgentsList,
  parseAttachments,
  parseDecisionEvent,
  parseGoal,
  parseModelsList,
  parseOrchestratorRun,
  parseOrchestratorRuns,
  parseProjectsList,
  parseRateLimits,
  parseSessionOptions,
  parseSessionPermissions,
  parseSlashCommands,
  parseThreadsList,
  parseThreadStatus,
  parseThreadsUpdated,
  resolveActiveTurnStartedAt,
  resolveTurnStartedAtFromEvent,
  normalizeAgentActivityId,
  normalizeToolStatus,
  classifyCommandTool,
  sanitizeSingleLine,
  sanitizeUiText,
  settleHistoricalRunningTools,
  upsertOrchestratorRun,
} from '../lib/parsers';
import { ModexWSClient, type HubEventMsg, type HubStatusMsg } from '../lib/wsClient';
import type {
  AgentInfo,
  AttachmentItem,
  ChatMessage,
  ClientConfigBundle,
  ClientConfigPatch,
  DecisionItem,
  DesktopKeybindings,
  DetailLevel,
  EffortOption,
  HostProfile,
  HostSaveInput,
  InputPart,
  InspectorTab,
  ModeOption,
  ModelInfo,
  NotificationClientConfig,
  OrchestratorRun,
  PendingPlanItem,
  ProjectItem,
  SessionGoal,
  SessionItem,
  SessionOption,
  SessionPermissionState,
  SessionUsage,
  SlashCommand,
  TakeoverPrompt,
  ToastItem,
  ToolEvent,
} from '../lib/types';

function isTakeoverError(msg: string): boolean {
  return /active_writer|session_not_owned|session_busy/i.test(msg);
}

function agentSupportsTakeover(agentsList: AgentInfo[], agentId: string): boolean {
  const ag = agentsList.find((a) => a.id === agentId);
  if (!ag) return agentId === 'codex';
  return ag.capabilities.includes('takeover');
}

export interface PersistedPrefs {
  themeMode: ThemeMode;
  darkThemeId: string;
  lightThemeId: string;
  accentId: string;
  lang: Lang;
  detail: DetailLevel;
  zoom: number;
  uiFont: UIFontChoice;
  uiFontSize: number;
  monoFont: MonoFontChoice;
  monoFontSize: number;
  terminalFontSize: number;
  chatWidth: ChatWidthChoice;
  density: DensityChoice;
  sidebarPosition: SidebarPositionChoice;
  sidebarOpen: boolean;
  inspectorOpen: boolean;
  inspectorTab: InspectorTab;
  terminalOpen: boolean;
  transparentComposer: boolean;
  sendOnEnter: boolean;
  showTopbarUsage: boolean;
  showTopbarPath: boolean;
  showComposerHints: boolean;
  expandedProjects: string[];
  notifications: NotificationClientConfig;
  keybindings: DesktopKeybindings;
}

function normalizePositiveClamp(val: unknown, min: number, max: number, fallback: number): number {
  if (typeof val !== 'number' || !Number.isFinite(val) || val === 0) return fallback;
  return Math.max(min, Math.min(max, Math.round(val)));
}

function normalizeUIFont(val: unknown): UIFontChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'inter' || s === 'system' ? s : 'roboto';
}

function normalizeMonoFont(val: unknown): MonoFontChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'fira-code' || s === 'system-mono' ? s : 'jetbrains-mono';
}

function normalizeChatWidth(val: unknown): ChatWidthChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'standard' || s === 'full' ? s : 'wide';
}

function normalizeDensity(val: unknown): DensityChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'compact' ? 'compact' : 'comfortable';
}

function normalizeSidebarPosition(val: unknown): SidebarPositionChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'right' ? 'right' : 'left';
}

export function bundleToPrefs(bundle: ClientConfigBundle): PersistedPrefs {
  const s = bundle.shared;
  const d = bundle.desktop;
  const themeMode: ThemeMode = s.theme_mode === 'light' || s.theme_mode === 'system' ? s.theme_mode : 'dark';
  const inspectorTab: InspectorTab =
    d.inspector_tab === 'git' || d.inspector_tab === 'checkpoints' || d.inspector_tab === 'orch'
      ? d.inspector_tab
      : 'session';
  return {
    themeMode,
    darkThemeId: s.dark_theme || 'catppuccin-mocha',
    lightThemeId: s.light_theme || 'catppuccin-latte',
    accentId: s.accent || 'theme',
    lang: s.lang === 'vi' ? 'vi' : 'en',
    detail: s.detail_mode === 'tech' ? 'tech' : 'vibe',
    zoom: normalizePositiveClamp(d.zoom, 80, 150, 100),
    uiFont: normalizeUIFont(d.ui_font),
    uiFontSize: normalizePositiveClamp(d.ui_font_size, 12, 18, 14),
    monoFont: normalizeMonoFont(d.mono_font),
    monoFontSize: normalizePositiveClamp(d.mono_font_size, 11, 17, 13),
    terminalFontSize: normalizePositiveClamp(d.terminal_font_size, 10, 20, 13),
    chatWidth: normalizeChatWidth(d.chat_width),
    density: normalizeDensity(d.density),
    sidebarPosition: normalizeSidebarPosition(d.sidebar_position),
    sidebarOpen: typeof d.sidebar_open === 'boolean' ? d.sidebar_open : true,
    inspectorOpen: typeof d.inspector_open === 'boolean' ? d.inspector_open : false,
    inspectorTab,
    terminalOpen: typeof d.terminal_open === 'boolean' ? d.terminal_open : false,
    transparentComposer: typeof d.transparent_composer === 'boolean' ? d.transparent_composer : false,
    sendOnEnter: typeof d.send_on_enter === 'boolean' ? d.send_on_enter : true,
    showTopbarUsage: typeof d.show_topbar_usage === 'boolean' ? d.show_topbar_usage : true,
    showTopbarPath: typeof d.show_topbar_path === 'boolean' ? d.show_topbar_path : true,
    showComposerHints: typeof d.show_composer_hints === 'boolean' ? d.show_composer_hints : true,
    expandedProjects: Array.isArray(d.expanded_projects) ? d.expanded_projects : [],
    notifications: normalizeNotificationPrefs(s.notifications),
    keybindings: normalizeDesktopKeybindings(d.keybindings),
  };
}

export function prefsToConfigPatch(prefs: PersistedPrefs): ClientConfigPatch {
  return {
    shared: {
      theme_mode: prefs.themeMode,
      dark_theme: prefs.darkThemeId,
      light_theme: prefs.lightThemeId,
      accent: prefs.accentId,
      lang: prefs.lang,
      detail_mode: prefs.detail,
      notifications: normalizeNotificationPrefs(prefs.notifications),
    },
    desktop: {
      zoom: normalizePositiveClamp(prefs.zoom, 80, 150, 100),
      ui_font: normalizeUIFont(prefs.uiFont),
      ui_font_size: normalizePositiveClamp(prefs.uiFontSize, 12, 18, 14),
      mono_font: normalizeMonoFont(prefs.monoFont),
      mono_font_size: normalizePositiveClamp(prefs.monoFontSize, 11, 17, 13),
      terminal_font_size: normalizePositiveClamp(prefs.terminalFontSize, 10, 20, 13),
      chat_width: normalizeChatWidth(prefs.chatWidth),
      density: normalizeDensity(prefs.density),
      sidebar_position: normalizeSidebarPosition(prefs.sidebarPosition),
      sidebar_open: prefs.sidebarOpen,
      inspector_open: prefs.inspectorOpen,
      inspector_tab: prefs.inspectorTab,
      terminal_open: prefs.terminalOpen,
      transparent_composer: prefs.transparentComposer,
      send_on_enter: prefs.sendOnEnter,
      show_topbar_usage: prefs.showTopbarUsage,
      show_topbar_path: prefs.showTopbarPath,
      show_composer_hints: prefs.showComposerHints,
      expanded_projects: prefs.expandedProjects,
      keybindings: normalizeDesktopKeybindings(prefs.keybindings),
    },
  };
}

export function shouldMigrateLegacyPrefs(bundle: ClientConfigBundle, hasLocalPrefs: boolean): boolean {
  return !bundle.shared_exists && !bundle.desktop_exists && hasLocalPrefs;
}

export async function syncInitialConfig(
  cfgClient: Pick<ModexWSClient, 'getConfig' | 'saveConfig'>,
  localPrefs: PersistedPrefs,
  hasLocalPrefs: boolean,
): Promise<{ bundle: ClientConfigBundle; migrated: boolean }> {
  const bundle = await cfgClient.getConfig();
  if (shouldMigrateLegacyPrefs(bundle, hasLocalPrefs)) {
    const saved = await cfgClient.saveConfig(prefsToConfigPatch(localPrefs));
    return { bundle: saved, migrated: true };
  }
  return { bundle, migrated: false };
}

const PREFS_KEY = 'modex_desktop_prefs_v1';

function hasLegacyLocalStoragePrefs(): boolean {
  try {
    return typeof localStorage !== 'undefined' && Boolean(localStorage.getItem(PREFS_KEY));
  } catch {
    return false;
  }
}

export function defaultDesktopPrefsSlice(): Omit<
  PersistedPrefs,
  'themeMode' | 'darkThemeId' | 'lightThemeId' | 'accentId' | 'lang' | 'detail' | 'notifications'
> {
  return {
    zoom: 100,
    uiFont: 'roboto',
    uiFontSize: 14,
    monoFont: 'jetbrains-mono',
    monoFontSize: 13,
    terminalFontSize: 13,
    chatWidth: 'wide',
    density: 'comfortable',
    sidebarPosition: 'left',
    sidebarOpen: true,
    inspectorOpen: false,
    inspectorTab: 'session',
    terminalOpen: false,
    transparentComposer: false,
    sendOnEnter: true,
    showTopbarUsage: true,
    showTopbarPath: true,
    showComposerHints: true,
    expandedProjects: [],
    keybindings: { ...DEFAULT_DESKTOP_KEYBINDINGS },
  };
}

function loadPrefs(): PersistedPrefs {
  const defDesktop = defaultDesktopPrefsSlice();
  try {
    const raw = localStorage.getItem(PREFS_KEY);
    if (raw) {
      const p = JSON.parse(raw) as Partial<PersistedPrefs>;
      return {
        themeMode: p.themeMode === 'light' || p.themeMode === 'dark' || p.themeMode === 'system' ? p.themeMode : 'dark',
        darkThemeId: typeof p.darkThemeId === 'string' ? p.darkThemeId : 'catppuccin-mocha',
        lightThemeId: typeof p.lightThemeId === 'string' ? p.lightThemeId : 'catppuccin-latte',
        accentId: typeof p.accentId === 'string' ? p.accentId : 'theme',
        lang: p.lang === 'vi' ? 'vi' : 'en',
        detail: p.detail === 'tech' ? 'tech' : 'vibe',
        zoom: normalizePositiveClamp(p.zoom, 80, 150, defDesktop.zoom),
        uiFont: normalizeUIFont(p.uiFont),
        uiFontSize: normalizePositiveClamp(p.uiFontSize, 12, 18, defDesktop.uiFontSize),
        monoFont: normalizeMonoFont(p.monoFont),
        monoFontSize: normalizePositiveClamp(p.monoFontSize, 11, 17, defDesktop.monoFontSize),
        terminalFontSize: normalizePositiveClamp(p.terminalFontSize, 10, 20, defDesktop.terminalFontSize),
        chatWidth: normalizeChatWidth(p.chatWidth),
        density: normalizeDensity(p.density),
        sidebarPosition: normalizeSidebarPosition(p.sidebarPosition),
        sidebarOpen: typeof p.sidebarOpen === 'boolean' ? p.sidebarOpen : defDesktop.sidebarOpen,
        inspectorOpen: typeof p.inspectorOpen === 'boolean' ? p.inspectorOpen : defDesktop.inspectorOpen,
        inspectorTab: p.inspectorTab === 'git' || p.inspectorTab === 'checkpoints' || p.inspectorTab === 'orch' ? p.inspectorTab : 'session',
        terminalOpen: typeof p.terminalOpen === 'boolean' ? p.terminalOpen : defDesktop.terminalOpen,
        transparentComposer: typeof p.transparentComposer === 'boolean' ? p.transparentComposer : defDesktop.transparentComposer,
        sendOnEnter: typeof p.sendOnEnter === 'boolean' ? p.sendOnEnter : defDesktop.sendOnEnter,
        showTopbarUsage: typeof p.showTopbarUsage === 'boolean' ? p.showTopbarUsage : defDesktop.showTopbarUsage,
        showTopbarPath: typeof p.showTopbarPath === 'boolean' ? p.showTopbarPath : defDesktop.showTopbarPath,
        showComposerHints: typeof p.showComposerHints === 'boolean' ? p.showComposerHints : defDesktop.showComposerHints,
        expandedProjects: Array.isArray(p.expandedProjects) ? p.expandedProjects : [],
        notifications: normalizeNotificationPrefs(p.notifications),
        keybindings: normalizeDesktopKeybindings(p.keybindings),
      };
    }
  } catch {
    // Ignore storage read failure
  }
  return {
    themeMode: 'dark',
    darkThemeId: 'catppuccin-mocha',
    lightThemeId: 'catppuccin-latte',
    accentId: 'theme',
    lang: 'en',
    detail: 'vibe',
    notifications: { ...DEFAULT_NOTIFICATION_PREFS },
    ...defDesktop,
  };
}

export function applyThreadsUpdatedToSessionList(
  prev: SessionItem[],
  ev: { action: string; threadId: string; title: string; deletedThreads: string[] },
  showingArchived: boolean,
): SessionItem[] {
  if (ev.action === 'renamed' && ev.threadId && ev.title) {
    return prev.map((s) => (s.id === ev.threadId ? { ...s, title: ev.title } : s));
  }
  if (ev.action === 'deleted') {
    return prev.filter((s) => s.id !== ev.threadId);
  }
  if (ev.action === 'archived' && !showingArchived) {
    return prev.filter((s) => s.id !== ev.threadId);
  }
  if (ev.action === 'unarchived' && showingArchived) {
    return prev.filter((s) => s.id !== ev.threadId);
  }
  if (ev.action === 'project_deleted' && ev.deletedThreads.length > 0) {
    const doomed = new Set(ev.deletedThreads);
    return prev.filter((s) => !doomed.has(s.id));
  }
  return prev;
}

function mergeModelMetadata(primary: ModelInfo[], fallback: ModelInfo[]): ModelInfo[] {
  if (primary.length === 0) return fallback;
  if (fallback.length === 0) return primary;
  const byId = new Map(fallback.map((m) => [m.id, m]));
  return primary.map((m) => {
    const fb = byId.get(m.id);
    if (!fb) return m;
    return {
      ...m,
      defaultEffort: m.defaultEffort || fb.defaultEffort,
      supportedEfforts: m.supportedEfforts && m.supportedEfforts.length > 0 ? m.supportedEfforts : fb.supportedEfforts,
    };
  });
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
  const [hosts, setHosts] = useState<HostProfile[]>([]);
  const [activeHostId, setActiveHostId] = useState<string>('local');
  const [activeHostName, setActiveHostName] = useState<string>('This computer');
  const [activeHostTransport, setActiveHostTransport] = useState<string>('local');
  const [loadingHosts, setLoadingHosts] = useState<boolean>(false);
  const [switchingHost, setSwitchingHost] = useState<boolean>(false);
  const [previewCodeUpdatedNonce, setPreviewCodeUpdatedNonce] = useState<number>(0);
  const [previewTurnCompletedNonce, setPreviewTurnCompletedNonce] = useState<number>(0);

  const [agents, setAgents] = useState<AgentInfo[]>([]);
  const [projects, setProjects] = useState<ProjectItem[]>([]);
  const [sessions, setSessions] = useState<SessionItem[]>([]);
  const [orchestratorRuns, setOrchestratorRuns] = useState<OrchestratorRun[]>([]);
  const [showArchived, setShowArchived] = useState<boolean>(false);

  const [homeAgent, setHomeAgent] = useState<string>('');
  const [homeWorkspace, setHomeWorkspace] = useState<string>('');
  const [homeProjectId, setHomeProjectId] = useState<string>('');
  const [homeModel, setHomeModel] = useState<string>('');
  const [homeEffort, setHomeEffort] = useState<string>('');
  const [homeMode, setHomeMode] = useState<string>('default');
  const [homePermissionMode, setHomePermissionMode] = useState<string>('host-default');

  const [activeThreadId, setActiveThreadId] = useState<string>('');
  const [activeOrchRunId, setActiveOrchRunId] = useState<string>('');
  const [loadingOrchRun, setLoadingOrchRun] = useState<boolean>(false);
  const [orchActionBusy, setOrchActionBusy] = useState<boolean>(false);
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
  const [loadingCatalogue, setLoadingCatalogue] = useState<boolean>(true);
  const [loadingThread, setLoadingThread] = useState<boolean>(false);
  const [loadingUsage, setLoadingUsage] = useState<boolean>(false);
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

  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [attachments, setAttachments] = useState<AttachmentItem[]>([]);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const [inAppNotifications, setInAppNotifications] = useState<InAppNotificationItem[]>([]);

  const toastSeqRef = useRef(1);
  const notifSeqRef = useRef(1);
  const notifDedupRef = useRef<NotificationDeduplicator>(new NotificationDeduplicator(256));
  const knownDecisionThreadsRef = useRef<Map<string, string>>(new Map());
  const bootstrapSyncedRef = useRef(false);
  const pendingCrossHostNavRef = useRef<NotificationClickPayload | null>(null);
  const windowFocusedRef = useRef<boolean>(
    typeof document !== 'undefined'
      ? (typeof document.hasFocus === 'function' ? document.hasFocus() : true) && !document.hidden
      : true,
  );
  const prefsRef = useRef<PersistedPrefs>(prefs);
  prefsRef.current = prefs;
  const activeHostNameRef = useRef<string>(activeHostName);
  activeHostNameRef.current = activeHostName;
  const clientRef = useRef<ModexWSClient | null>(null);
  const openGenRef = useRef(1);
  const orchOpenGenRef = useRef(1);
  const orchActionGenRef = useRef(1);
  const hostSwitchSeqRef = useRef(0);
  const refreshTimerRef = useRef<number | null>(null);
  const refreshGenRef = useRef(1);
  const activeThreadRef = useRef('');
  const activeOrchRunRef = useRef('');
  const orchestratorRunsRef = useRef<OrchestratorRun[]>([]);
  const loadingThreadRef = useRef('');
  const sessionsRef = useRef<SessionItem[]>([]);
  const agentsRef = useRef<AgentInfo[]>([]);
  const showArchivedRef = useRef(false);
  const workspaceRef = useRef('');
  const activeAgentRef = useRef('');
  const activeHostRef = useRef('local');
  activeHostRef.current = activeHostId;
  const activeWorkspaceRef = useRef('');
  const activeTurnIdRef = useRef('');
  const pendingInterruptRef = useRef(false);
  const messagesRef = useRef<ChatMessage[]>([]);
  const homeAgentRef = useRef('');
  const homeModelRef = useRef('');

  const pushToast = useCallback((text: string, isError = false) => {
    const id = toastSeqRef.current++;
    setToasts((prev) => [...prev.slice(-3), { id, text, isError }]);
    window.setTimeout(() => {
      setToasts((prev) => prev.filter((x) => x.id !== id));
    }, 4200);
  }, []);

  const pushToastRef = useRef(pushToast);

  activeThreadRef.current = activeThreadId;
  activeOrchRunRef.current = activeOrchRunId;
  orchestratorRunsRef.current = orchestratorRuns;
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
  pushToastRef.current = pushToast;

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
    setInAppNotifications((prev) =>
      prev.filter((item) => {
        if (item.isTest) return true;
        if (cleanDec && item.decisionId === cleanDec) return false;
        if (cleanRun && item.navOrchRunId === cleanRun) return false;
        if (cleanTid && (item.threadId === cleanTid || item.navThreadId === cleanTid)) return false;
        return true;
      }),
    );
  }, []);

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
    [],
  );

  const evaluateAndEmitHubNotification = useCallback(
    (ev: HubEventMsg) => {
      if (ev.snapshot || !bootstrapSyncedRef.current) return;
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
        },
        prefsRef.current.notifications,
        notifDedupRef.current,
      );
      if (!decision) return;

      const hostId = activeHostRef.current;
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
          prefsRef.current.notifications.sound,
          {
            thread_id: decision.navThreadId,
            orch_run_id: decision.navOrchRunId,
            host_id: hostId,
            decision_id: decision.decisionId,
          },
        );
      }
    },
    [dispatchOSAlert, enqueueInAppBanner],
  );

  const handleNotificationClickRef = useRef<(payload: NotificationClickPayload) => Promise<void>>(async () => {});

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
          setOrchestratorRuns(parseOrchestratorRuns(orchRes.value));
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
        if (pendingNav && (!pendingNav.host_id || pendingNav.host_id === activeHostRef.current)) {
          pendingCrossHostNavRef.current = null;
          if (pendingNav.orch_run_id && openOrchRunRef.current) {
            void openOrchRunRef.current(pendingNav.orch_run_id);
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

  const resetToHome = useCallback(() => {
    openGenRef.current++;
    orchOpenGenRef.current++;
    loadingThreadRef.current = '';
    pendingInterruptRef.current = false;
    setLoadingThread(false);
    setLoadingUsage(false);
    setActiveOrchRunId('');
    setLoadingOrchRun(false);
    setActiveThreadId('');
    setMessages([]);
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
    setAttachments([]);
  }, []);

  const openThread = useCallback(
    async (threadId: string, opts?: { agent?: string; workspace?: string }) => {
      const c = clientRef.current;
      if (!c) return;
      const gen = ++openGenRef.current;
      orchOpenGenRef.current++;
      const sess = sessionsRef.current.find((s) => s.id === threadId);
      const agent = opts?.agent || sess?.agent || activeAgentRef.current || homeAgentRef.current;
      const ws = opts?.workspace || sess?.workspace || workspaceRef.current;
      loadingThreadRef.current = threadId;
      pendingInterruptRef.current = false;
      setActiveOrchRunId('');
      setLoadingOrchRun(false);
      setTakeoverPrompt(null);
      setLoadingThread(true);
      setLoadingUsage(true);
      setActiveThreadId(threadId);
      setActiveAgent(agent);
      setActiveWorkspace(ws);
      setMessages([]);
      setHistoryCursor(null);
      dismissNotificationsForTarget(threadId);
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
      setAttachments([]);

      const agInfo = agentsRef.current.find((a) => a.id === agent);
      const supportsOptions = agInfo?.capabilities.includes('session_options') ?? false;
      const supportsGoals = agInfo?.capabilities.includes('goals') ?? false;
      const supportsPermissions = agInfo?.capabilities.includes('permission_profiles') ?? false;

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
        const decoded = settleHistoricalRunningTools(decodeHistoryMessages(readRes.messages), isActiveTurn);
        setMessages(decoded);
        setPendingPlan(extractPendingPlanFromHistory(readRes.messages, threadId));
        setHistoryCursor(typeof readRes.next_cursor === 'string' && readRes.next_cursor ? readRes.next_cursor : null);
        setActiveTurnId(turnId);
        setTurnStartedAt(resolveActiveTurnStartedAt(readRes));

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
        loadingThreadRef.current = '';
        setLoadingThread(false);

        // Background Stage 2 hydration (status, models if needed, slash commands, goal, permissions)
        const stage2: Promise<void>[] = [
          c
            .call<Record<string, unknown>>('threads/status', { thread_id: threadId, workspace: ws })
            .then((st) => {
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
            })
            .catch(() => undefined)
            .finally(() => {
              if (gen === openGenRef.current) setLoadingUsage(false);
            }),
          c
            .call<Record<string, unknown>>('threads/commands', { thread_id: threadId, workspace: ws })
            .then((cmds) => {
              if (gen === openGenRef.current) setSlashCommands(parseSlashCommands(cmds));
            })
            .catch(() => undefined),
        ];
        if (supportsPermissions) {
          stage2.push(
            c
              .call<Record<string, unknown>>('threads/permissions', { thread_id: threadId, workspace: ws })
              .then((permRes) => {
                if (gen !== openGenRef.current) return;
                const parsedPerm = parseSessionPermissions(permRes);
                setPermissionState((prev) => ({
                  profile: parsedPerm.profile || prev?.profile,
                  sandbox: parsedPerm.sandbox || prev?.sandbox,
                  approvalPolicy: parsedPerm.approvalPolicy || prev?.approvalPolicy,
                  approvalsReviewer: parsedPerm.approvalsReviewer || prev?.approvalsReviewer,
                  profiles: parsedPerm.profiles.length > 0 ? parsedPerm.profiles : (prev?.profiles ?? []),
                }));
              })
              .catch(() => undefined),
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
              .catch(() => undefined),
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
        setLoadingUsage(false);
        const errMsg = err instanceof Error ? err.message : 'Failed to open session';
        if (isTakeoverError(errMsg) && agentSupportsTakeover(agentsRef.current, agent)) {
          setTakeoverPrompt({ threadId, agent, workspace: ws, reason: errMsg });
        }
        pushToastRef.current(errMsg, true);
      }
    },
    [],
  );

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
      const p = ev.params;
      const evThread = String(p.threadId ?? p.thread_id ?? '').trim();

      if (ev.event === 'threads/updated') {
        const upd = parseThreadsUpdated(p);
        if (!upd) return;
        setSessions((prev) => applyThreadsUpdatedToSessionList(prev, upd, showArchivedRef.current));
        const curActive = activeThreadRef.current;
        const curLoading = loadingThreadRef.current;
        if (
          (upd.action === 'deleted' || upd.action === 'archived') &&
          upd.threadId &&
          (curActive === upd.threadId || curLoading === upd.threadId)
        ) {
          resetToHome();
          pushToast(upd.action === 'archived' ? t.remoteArchivedToast : t.remoteDeletedToast, true);
        } else if (
          upd.action === 'project_deleted' &&
          upd.deletedThreads.some((id) => id === curActive || id === curLoading)
        ) {
          resetToHome();
          pushToast(t.remoteProjectDeletedToast, true);
        }
        if (upd.action !== 'renamed') {
          scheduleSessionsRefresh(wsClient);
        }
        return;
      }

      if (ev.event === 'thread/name/updated') {
        const name = sanitizeSingleLine(String(p.threadName ?? ''));
        if (evThread && name) {
          setSessions((prev) => prev.map((s) => (s.id === evThread ? { ...s, title: name } : s)));
        }
        return;
      }

      if (ev.event === 'decision/required') {
        const dec = parseDecisionEvent(p);
        if (dec) {
          if (dec.threadId) {
            knownDecisionThreadsRef.current.set(dec.id, dec.threadId);
          }
          setDecisions((prev) => (prev.some((d) => d.id === dec.id) ? prev : [...prev, dec]));
        }
        evaluateAndEmitHubNotification(ev);
        return;
      }

      if (ev.event === 'decision/resolved') {
        const decId = String(p.decision_id ?? '').trim();
        if (decId) {
          const decTid = evThread || knownDecisionThreadsRef.current.get(decId) || '';
          knownDecisionThreadsRef.current.delete(decId);
          notifDedupRef.current.markResolved(
            canonicalDedupKey(activeHostRef.current, 'decision_required', decTid, decId),
          );
          dismissNotificationsForTarget(undefined, undefined, decId);
          setDecisions((prev) => prev.filter((d) => d.id !== decId));
        }
        return;
      }

      if (ev.event === 'decision/reset') {
        knownDecisionThreadsRef.current.clear();
        setDecisions([]);
        setInAppNotifications((prev) => prev.filter((item) => item.isTest || item.kind !== 'decision_required'));
        return;
      }

      if (ev.event === 'plan/resolved') {
        const pk = String(p.plan_key ?? '').trim();
        const planTid = String(p.source_thread_id ?? p.thread_id ?? p.threadId ?? '').trim();
        if (planTid) dismissNotificationsForTarget(planTid);
        setPendingPlan((cur) => (cur && (!pk || cur.planKey === pk) ? null : cur));
        return;
      }

      if (ev.event === 'account/rateLimits/updated') {
        const rl = parseRateLimits(p.rateLimits ?? p.rate_limits);
        if (rl) {
          setUsage((prev) => ({ ...(prev ?? { groups: [] }), ...rl }));
        }
        return;
      }

      if (ev.event === 'accounts/updated') {
        void refreshCatalogueAndSessions(wsClient, showArchivedRef.current, true);
        return;
      }

      if (ev.event === 'orchestrator/run/updated') {
        const upd = parseOrchestratorRun(p);
        if (upd) {
          setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
          if (activeOrchRunRef.current === upd.id) {
            const nextWs = upd.worktreePath || upd.workspace;
            if (nextWs) setActiveWorkspace(nextWs);
          }
        }
        return;
      }

      if ((ev.event === 'turn/started' || ev.event === 'turn/completed') && evThread && !isSubagentOrInternalEvent(evThread, p)) {
        setSessions((prev) => {
          const idx = prev.findIndex((s) => s.id === evThread);
          if (idx <= 0) return prev;
          const next = [...prev];
          const [item] = next.splice(idx, 1);
          next.unshift({ ...item, updatedAt: Date.now() });
          return next;
        });
      }

      if (ev.event === 'turn/completed' || ev.event === 'error') {
        if (ev.event === 'turn/completed' && evThread) {
          for (const [dId, mappedTid] of knownDecisionThreadsRef.current.entries()) {
            if (mappedTid === evThread) {
              knownDecisionThreadsRef.current.delete(dId);
              notifDedupRef.current.markResolved(
                canonicalDedupKey(activeHostRef.current, 'decision_required', evThread, dId),
              );
              dismissNotificationsForTarget(undefined, undefined, dId);
            }
          }
        }
        evaluateAndEmitHubNotification(ev);
      }

      if (!activeThreadRef.current || (evThread && evThread !== activeThreadRef.current)) {
        return;
      }

      switch (ev.event) {
        case 'thread/options/updated': {
          applyParsedOptions(parseSessionOptions(p));
          break;
        }
        case 'thread/settings/updated': {
          const ts = (p.threadSettings && typeof p.threadSettings === 'object' ? p.threadSettings : {}) as Record<string, unknown>;
          if (typeof ts.model === 'string' && ts.model) setActiveModel(ts.model);
          if (typeof ts.effort === 'string') setActiveEffort(ts.effort);
          const cm = (ts.collaborationMode && typeof ts.collaborationMode === 'object' ? ts.collaborationMode : {}) as Record<string, unknown>;
          if (typeof cm.mode === 'string' && cm.mode) setActiveMode(cm.mode);
          const permProf = typeof ts.permission_profile === 'string' ? ts.permission_profile : '';
          const permSb = typeof ts.sandbox === 'string' ? ts.sandbox : '';
          const permPol = typeof ts.approval_policy === 'string' ? ts.approval_policy : '';
          const permRev = typeof ts.approvals_reviewer === 'string' ? ts.approvals_reviewer : '';
          if (permProf || permSb || permPol || permRev) {
            setPermissionState((prev) => ({
              ...(prev ?? { profiles: [] }),
              profile: permProf || prev?.profile,
              sandbox: permSb || prev?.sandbox,
              approvalPolicy: permPol || prev?.approvalPolicy,
              approvalsReviewer: permRev || prev?.approvalsReviewer,
            }));
          }
          break;
        }
        case 'thread/tokenUsage/updated': {
          const tu = (p.tokenUsage && typeof p.tokenUsage === 'object' ? p.tokenUsage : null) as Record<string, unknown> | null;
          setUsage((prev) => {
            if (!tu) {
              return prev ? { ...prev, contextTokens: undefined, contextWindow: undefined } : prev;
            }
            const last = (tu.last && typeof tu.last === 'object' ? tu.last : {}) as Record<string, unknown>;
            const total = (tu.total && typeof tu.total === 'object' ? tu.total : {}) as Record<string, unknown>;
            return {
              ...(prev ?? { groups: [] }),
              contextTokens: typeof last.totalTokens === 'number' ? last.totalTokens : prev?.contextTokens,
              contextWindow: typeof tu.modelContextWindow === 'number' ? tu.modelContextWindow : prev?.contextWindow,
              totalTokens: typeof total.totalTokens === 'number' ? total.totalTokens : prev?.totalTokens,
            };
          });
          break;
        }
        case 'thread/goal/updated': {
          const g = parseGoal(p);
          if (g) setGoal(g);
          break;
        }
        case 'thread/goal/cleared':
          setGoal(null);
          break;
        case 'turn/started': {
          const turnObj = (p.turn && typeof p.turn === 'object' ? p.turn : {}) as Record<string, unknown>;
          const tid = String(turnObj.id ?? p.turnId ?? '').trim();
          const evStartedAt = resolveTurnStartedAtFromEvent(p);
          setPendingTurn(false);
          setActiveTurnId(tid || 'active');
          setTurnStartedAt((prev) => evStartedAt || prev || Date.now());
          if (pendingInterruptRef.current && tid && activeThreadRef.current) {
            pendingInterruptRef.current = false;
            setStoppingTurn(true);
            void wsClient
              .call('turn/interrupt', {
                thread_id: activeThreadRef.current,
                workspace: activeWorkspaceRef.current,
                turn_id: tid,
              })
              .catch(() => setStoppingTurn(false));
          } else {
            setStoppingTurn(false);
          }
          break;
        }
        case 'item/agentMessage/delta': {
          const delta = sanitizeUiText(String(p.delta ?? ''));
          const itemId = String(p.itemId ?? 'stream');
          if (!delta) break;
          setMessages((prev) => {
            const last = prev[prev.length - 1];
            if (last && last.role === 'assistant' && last.streaming) {
              return [...prev.slice(0, -1), { ...last, text: last.text + delta }];
            }
            return [
              ...prev,
              { id: itemId, role: 'assistant', text: delta, attachments: [], tools: [], streaming: true, createdAt: Date.now() },
            ];
          });
          break;
        }
        case 'item/reasoning/summaryTextDelta': {
          const delta = sanitizeUiText(String(p.delta ?? ''));
          const itemId = String(p.itemId ?? 'thought');
          if (!delta) break;
          setMessages((prev) => {
            const last = prev[prev.length - 1];
            const updateThought = (tools: ToolEvent[]): ToolEvent[] => {
              const idx = tools.findIndex((x) => x.kind === 'thought' && x.id === itemId);
              if (idx >= 0) {
                const nextDetail = (tools[idx].detail ?? '') + delta;
                const updated = [...tools];
                updated[idx] = { ...tools[idx], detail: nextDetail, title: sanitizeSingleLine(nextDetail).slice(0, 96) };
                return updated;
              }
              return [
                ...tools,
                { id: itemId, kind: 'thought', title: sanitizeSingleLine(delta).slice(0, 96), detail: delta, status: 'running', startedAt: Date.now() },
              ];
            };
            if (last && last.role === 'assistant' && last.streaming) {
              return [...prev.slice(0, -1), { ...last, tools: updateThought(last.tools) }];
            }
            return [
              ...prev,
              {
                id: `turn-${Date.now()}`,
                role: 'assistant',
                text: '',
                attachments: [],
                tools: updateThought([]),
                streaming: true,
                createdAt: Date.now(),
              },
            ];
          });
          break;
        }
        case 'item/started': {
          const item = (p.item && typeof p.item === 'object' ? p.item : {}) as Record<string, unknown>;
          const itemType = String(item.type ?? '');
          let normId = String(item.id ?? `tool-${Date.now()}`);
          let tool: ToolEvent | null = null;
          if (itemType === 'reasoning') {
            tool = { id: normId, kind: 'thought', title: 'Thinking…', status: 'running', startedAt: Date.now() };
          } else if (itemType === 'commandExecution') {
            const { kind, title } = classifyCommandTool(String(item.command ?? ''), Array.isArray(item.commandActions) ? item.commandActions : []);
            tool = { id: normId, kind, title, status: 'running', startedAt: Date.now() };
          } else if (itemType === 'fileChange') {
            const ch = Array.isArray(item.changes) ? item.changes : [];
            const title = ch.map((c) => String((c as Record<string, unknown>).path ?? '')).filter(Boolean).join(', ') || 'file change';
            tool = { id: normId, kind: 'file', title: sanitizeSingleLine(title), status: 'running', startedAt: Date.now() };
          } else if (itemType === 'webSearch') {
            tool = { id: normId, kind: 'search', title: sanitizeSingleLine(String(item.query ?? 'web search')), status: 'running', startedAt: Date.now() };
          } else if (itemType === 'agentActivity') {
            const targets = Array.isArray(item.targets) ? (item.targets as Array<{ id?: string; label?: string }>) : [];
            normId = normalizeAgentActivityId(normId, targets);
            const labels = targets.map((tg) => sanitizeSingleLine(tg.label || tg.id || '')).filter(Boolean);
            tool = { id: normId, kind: 'tool', title: labels.join(', ') || 'agent activity', status: 'running', startedAt: Date.now() };
          }
          if (!tool) break;
          setMessages((prev) => {
            const last = prev[prev.length - 1];
            if (last && last.role === 'assistant' && last.streaming) {
              if (last.tools.some((x) => x.id === tool!.id)) return prev;
              return [...prev.slice(0, -1), { ...last, tools: [...last.tools, tool!] }];
            }
            return [
              ...prev,
              { id: `turn-${Date.now()}`, role: 'assistant', text: '', attachments: [], tools: [tool!], streaming: true, createdAt: Date.now() },
            ];
          });
          break;
        }
        case 'item/completed': {
          const item = (p.item && typeof p.item === 'object' ? p.item : {}) as Record<string, unknown>;
          const itemType = String(item.type ?? '');
          const rawId = String(item.id ?? '');
          if (itemType === 'userMessage') {
            const parts = Array.isArray(item.content) ? (item.content as Array<Record<string, unknown>>) : [];
            const textParts: string[] = [];
            const partAtts: AttachmentItem[] = [];
            for (const part of parts) {
              if (!part || typeof part !== 'object') continue;
              const pType = String(part.type ?? 'text');
              if (pType === 'text' && typeof part.text === 'string') {
                textParts.push(part.text);
              } else if (pType === 'localImage' && typeof part.path === 'string' && part.path.trim()) {
                const pth = part.path.trim();
                partAtts.push({ path: pth, name: pth.split(/[\\/]/).pop() ?? pth, kind: 'image' });
              }
            }
            const msgAtts = [...parseAttachments(item.attachments), ...partAtts];
            const userText = sanitizeUiText(textParts.join('\n')).trim();
            if (userText || msgAtts.length > 0) {
              setMessages((prev) => {
                const last = prev[prev.length - 1];
                if (last && last.role === 'user' && last.text.trim() === userText && (userText !== '' || last.attachments.length === msgAtts.length)) {
                  return prev;
                }
                // Also avoid duplicate if trailing user message was immediately followed by an empty/streaming assistant placeholder
                if (prev.length >= 2) {
                  const prevUser = prev[prev.length - 2];
                  if (prevUser && prevUser.role === 'user' && prevUser.text.trim() === userText && (userText !== '' || prevUser.attachments.length === msgAtts.length)) {
                    return prev;
                  }
                }
                return [
                  ...prev,
                  {
                    id: rawId || `user-${Date.now()}`,
                    role: 'user',
                    text: userText,
                    attachments: msgAtts,
                    tools: [],
                    createdAt: Date.now(),
                  },
                ];
              });
            }
            break;
          }
          if (itemType === 'plan') {
            const planText = sanitizeUiText(String(item.text ?? ''));
            const turnId = String(p.turnId ?? activeTurnIdRef.current);
            if (planText.trim()) {
              setPendingPlan({
                threadId: activeThreadRef.current,
                turnId,
                itemId: rawId,
                planKey: `${turnId}:${rawId}`,
                text: planText,
              });
            }
          }
          if (itemType === 'agentMessage') {
            const fullText = sanitizeUiText(String(item.text ?? ''));
            if (fullText) {
              setMessages((prev) => {
                const last = prev[prev.length - 1];
                if (last && last.role === 'assistant' && last.streaming) {
                  return [...prev.slice(0, -1), { ...last, id: rawId || last.id, text: fullText.length >= last.text.length ? fullText : last.text }];
                }
                return [...prev, { id: rawId || `msg-${Date.now()}`, role: 'assistant', text: fullText, attachments: [], tools: [], createdAt: Date.now() }];
              });
            }
            break;
          }
          const targets = Array.isArray(item.targets) ? (item.targets as Array<{ id?: string }>) : undefined;
          const normId = itemType === 'agentActivity' ? normalizeAgentActivityId(rawId, targets) : rawId;
          const ec = typeof item.exitCode === 'number' ? item.exitCode : null;
          const status = normalizeToolStatus(item.status, ec) === 'failed' ? 'failed' : 'completed';
          setMessages((prev) =>
            prev.map((m) => {
              if (!m.tools.some((tool) => tool.id === normId)) return m;
              return {
                ...m,
                tools: m.tools.map((tool) =>
                  tool.id === normId
                    ? {
                        ...tool,
                        status,
                        exitCode: ec,
                        durationMs: tool.startedAt ? Date.now() - tool.startedAt : tool.durationMs,
                      }
                    : tool,
                ),
              };
            }),
          );
          if (itemType === 'fileChange' && status === 'completed') {
            setPreviewCodeUpdatedNonce((n) => n + 1);
          }
          break;
        }
        case 'turn/completed': {
          const turnObj = (p.turn && typeof p.turn === 'object' ? p.turn : {}) as Record<string, unknown>;
          const turnStatus = String(turnObj.status ?? '');
          pendingInterruptRef.current = false;
          setActiveTurnId('');
          setPendingTurn(false);
          setStoppingTurn(false);
          setTurnStartedAt(0);
          setPreviewTurnCompletedNonce((n) => n + 1);
          setMessages((prev) =>
            prev.map((m) => {
              if (m.role !== 'assistant' || !m.streaming) return m;
              return {
                ...m,
                streaming: false,
                tools: m.tools.map((tl) =>
                  tl.status === 'running'
                    ? {
                        ...tl,
                        status: turnStatus === 'failed' ? 'failed' : 'completed',
                        durationMs: tl.startedAt ? Date.now() - tl.startedAt : tl.durationMs,
                      }
                    : tl,
                ),
              };
            }),
          );
          const notifCtx = (p.notification_context && typeof p.notification_context === 'object' ? p.notification_context : {}) as Record<string, unknown>;
          const pp = (notifCtx.pending_plan && typeof notifCtx.pending_plan === 'object' ? notifCtx.pending_plan : {}) as Record<string, unknown>;
          const ppItemId = String(pp.item_id ?? '').trim();
          if (ppItemId) {
            const ppTurnId = String(pp.turn_id ?? turnObj.id ?? '').trim();
            const lastAssistant = [...messagesRef.current].reverse().find((m) => m.role === 'assistant' && m.text.trim());
            const planText = sanitizeUiText(String(pp.text ?? lastAssistant?.text ?? notifCtx.preview ?? '')).trim();
            if (planText) {
              setPendingPlan({
                threadId: activeThreadRef.current,
                turnId: ppTurnId || undefined,
                itemId: ppItemId,
                planKey: `${ppTurnId}:${ppItemId}`,
                text: planText,
              });
            }
          }
          if (activeThreadRef.current) {
            const gen = openGenRef.current;
            const reqThread = activeThreadRef.current;
            void wsClient
              .call<Record<string, unknown>>('threads/status', {
                thread_id: reqThread,
                workspace: activeWorkspaceRef.current,
              })
              .then((st) => {
                if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
                const parsed = parseThreadStatus(st);
                if (parsed.usage) setUsage(parsed.usage);
              })
              .catch(() => undefined);
          }
          break;
        }
        case 'error':
          pushToastRef.current(sanitizeSingleLine(String(p.message ?? 'Runtime error')), true);
          break;
      }
    },
    [
      dismissNotificationsForTarget,
      evaluateAndEmitHubNotification,
      resetToHome,
      scheduleSessionsRefresh,
      t.remoteArchivedToast,
      t.remoteDeletedToast,
      t.remoteProjectDeletedToast,
    ],
  );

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
    [pushToast],
  );

  const resetForHostSwitch = useCallback(
    (nextId: string, nextName: string, nextTransport: string) => {
      resetToHome();
      if (refreshTimerRef.current !== null) {
        window.clearTimeout(refreshTimerRef.current);
        refreshTimerRef.current = null;
      }
      refreshGenRef.current++;
      orchActionGenRef.current++;
      setAgents([]);
      setProjects([]);
      setSessions([]);
      setOrchestratorRuns([]);
      setOrchActionBusy(false);
      setModels([]);
      setSlashCommands([]);
      setDecisions([]);
      setActiveWorkspace('');
      setHomeAgent('');
      setHomeProjectId('');
      setHomeModel('');
      setHomeEffort('');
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
      activeHostRef.current = nextId || 'local';
      setActiveHostId(nextId || 'local');
      setActiveHostName(nextName || 'This computer');
      setActiveHostTransport(nextTransport || 'local');
      bootstrapSyncedRef.current = false;
      knownDecisionThreadsRef.current.clear();
      setInAppNotifications((prev) => prev.filter((item) => item.isTest));
      setLoadingCatalogue(true);
    },
    [resetToHome],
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
          resetForHostSwitch(res.host_id, res.host_name, res.host_transport);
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
    [pushToast, refreshHosts, resetForHostSwitch],
  );

  const saveHost = useCallback(
    async (input: HostSaveInput) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      const res = await c.saveHost(input);
      await refreshHosts(c);
      return res.host;
    },
    [refreshHosts],
  );

  const deleteHost = useCallback(
    async (id: string) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      const res = await c.deleteHost(id);
      await refreshHosts(c);
      return res;
    },
    [refreshHosts],
  );

  const testHost = useCallback(async (id: string) => {
    const c = clientRef.current;
    if (!c) throw new Error('Bridge is unavailable');
    return c.testHost(id);
  }, []);

  const parsePairUri = useCallback(async (uri: string) => {
    const c = clientRef.current;
    if (!c) throw new Error('Bridge is unavailable');
    return c.parsePairUri(uri);
  }, []);

  const discoverRelayHosts = useCallback(
    async (req: { host_id?: string; relay_url: string; relay_tls_pin?: string; relay_token?: string }) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      return c.discoverRelayHosts(req);
    },
    [],
  );

  const handleHubEventRef = useRef(handleHubEvent);
  const openThreadRef = useRef(openThread);
  const openOrchRunRef = useRef<((runId: string) => Promise<void>) | null>(null);
  const refreshHostsRef = useRef(refreshHosts);
  const resetForHostSwitchRef = useRef(resetForHostSwitch);
  const connectHostRef = useRef(connectHost);
  handleHubEventRef.current = handleHubEvent;
  openThreadRef.current = openThread;
  refreshHostsRef.current = refreshHosts;
  resetForHostSwitchRef.current = resetForHostSwitch;
  connectHostRef.current = connectHost;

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
          if (activeHostRef.current !== sw.host_id) {
            resetForHostSwitchRef.current(sw.host_id, sw.host_name, sw.host_transport);
          } else {
            setActiveHostName(sw.host_name);
            setActiveHostTransport(sw.host_transport);
          }
          void refreshHostsRef.current(c);
        });

        c.onStatus((st) => {
          if (!mounted) return;
          setHubStatus(st);
          if (st.host_id) {
            if (activeHostRef.current !== st.host_id) {
              resetForHostSwitchRef.current(
                st.host_id,
                st.host_name || 'This computer',
                st.host_transport || 'local',
              );
            } else {
              if (st.host_name) setActiveHostName(st.host_name);
              if (st.host_transport) setActiveHostTransport(st.host_transport);
            }
          } else {
            if (st.host_name) setActiveHostName(st.host_name);
            if (st.host_transport) setActiveHostTransport(st.host_transport);
          }
          if (st.workspace && (st.host_id ?? activeHostRef.current) === 'local') {
            setDefaultWorkspace((cur) => cur || st.workspace!);
            setHomeWorkspace((cur) => cur || st.workspace!);
          }
          if (st.hostname) setHostname(st.hostname);
          if (st.version) setVersionStr(st.version);
          if (st.connected) {
            void refreshCatalogueAndSessions(c, showArchivedRef.current, true);
            if (st.instance_changed && activeThreadRef.current) {
              void openThreadRef.current(activeThreadRef.current);
            } else if (st.instance_changed && activeOrchRunRef.current && openOrchRunRef.current) {
              void openOrchRunRef.current(activeOrchRunRef.current);
            }
          } else if (Boolean(st.error) || !st.reconnecting) {
            setLoadingCatalogue(false);
          }
        });

        c.onEvent((ev) => {
          if (mounted) handleHubEventRef.current(ev, c);
        });

        c.onNotificationClick((payload) => {
          if (mounted) void handleNotificationClickRef.current(payload);
        });

        c.connect();
        void refreshHostsRef.current(c);
        void syncInitialConfig(c, initialPrefsRef.current, Boolean(hadLegacyPrefsRef.current))
          .then(({ bundle, migrated }) => {
            if (!mounted) return;
            setConfigDir(bundle.config_dir || '');
            const diskPrefs = bundleToPrefs(bundle);
            lastSyncedPatchJsonRef.current = JSON.stringify(prefsToConfigPatch(diskPrefs));
            configHydratedRef.current = true;
            if (!migrated && !prefsDirtyBeforeHydrateRef.current) {
              setPrefs(diskPrefs);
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
    if (!c || !hubStatus.connected || activeThreadId || !homeAgent) return;
    const ws = homeWorkspace || defaultWorkspace;
    const ag = agents.find((a) => a.id === homeAgent);
    setHomeMode((curMode) => {
      if (ag?.capabilities.includes('start_options')) return curMode || 'default';
      return curMode === 'plan' ? 'plan' : 'default';
    });
    let cancelled = false;
    c.call<Record<string, unknown>>('models/list', { agent: homeAgent, ...(ws ? { workspace: ws } : {}) })
      .then((res) => {
        if (cancelled) return;
        const list = parseModelsList(res);
        setModels(list);
        const curModel = homeModelRef.current;
        const pickedId =
          curModel && list.some((m) => m.id === curModel)
            ? curModel
            : (list.find((m) => m.isDefault)?.id ?? list[0]?.id ?? '');
        setHomeModel(pickedId);
        const pickedModel = list.find((m) => m.id === pickedId);
        const effList = pickedModel?.supportedEfforts ?? [];
        setHomeEffort((curEff) => {
          if (effList.length === 0) return '';
          if (curEff && effList.some((e) => e.value === curEff)) return curEff;
          return pickedModel?.defaultEffort || effList[0]?.value || '';
        });
      })
      .catch(() => {
        if (cancelled) return;
        setModels([]);
        setHomeModel('');
        setHomeEffort('');
      });
    return () => {
      cancelled = true;
    };
  }, [activeThreadId, agents, defaultWorkspace, homeAgent, homeWorkspace, hubStatus.connected]);

  const draftKey = activeThreadId || '__home__';
  const draftText = drafts[draftKey] ?? '';
  const setDraftText = useCallback(
    (next: string) => {
      setDrafts((prev) => ({ ...prev, [draftKey]: next }));
    },
    [draftKey],
  );

  const sendTurnPayload = useCallback(
    async (opts: {
      text?: string;
      parts?: InputPart[];
      displayText: string;
      attachments?: AttachmentItem[];
      clearComposer?: boolean;
    }): Promise<boolean> => {
      const c = clientRef.current;
      const text = (opts.text ?? '').trim();
      const parts = opts.parts ?? [];
      const hasParts = parts.length > 0;
      const attList = [...(opts.attachments ?? [])];
      const clearComposer = Boolean(opts.clearComposer);
      if (!c || (!text && !hasParts && attList.length === 0) || stoppingTurn || pendingTurn) {
        return false;
      }

      const currentAg = agents.find((a) => a.id === (activeThreadId ? activeAgent : homeAgent));
      if (activeTurnId && !currentAg?.capabilities.includes('steer')) {
        pushToast(`${currentAg?.label || activeAgent || 'Agent'} turn is unavailable for steering`, true);
        return false;
      }
      if (activeTurnId && (hasParts || attList.length > 0) && !currentAg?.capabilities.includes('steer_attachments')) {
        pushToast(`${currentAg?.label || activeAgent || 'Agent'} does not support visual/file attachments while steering`, true);
        return false;
      }

      let targetThread = activeThreadId;
      let targetAgent = activeAgent;
      let targetWs = activeWorkspace;
      let startedModel = '';
      let startedEffort = '';

      if (!targetThread) {
        targetAgent = homeAgent;
        targetWs = homeWorkspace || defaultWorkspace;
        if (!targetAgent) {
          pushToast('No ready agent available', true);
          return false;
        }
        const ag = agents.find((a) => a.id === targetAgent);
        let startModel = homeModel;
        if (!startModel && ag?.capabilities.includes('requires_start_model') && models.length > 0) {
          startModel = models.find((m) => m.isDefault)?.id || models[0].id;
        }
        const startParams: Record<string, unknown> = { agent: targetAgent, workspace: targetWs };
        if (startModel) startParams.model = startModel;
        if (homeProjectId) startParams.project_id = homeProjectId;
        const supportsStartOptions =
          Boolean(ag?.capabilities.includes('start_options')) && Boolean(ag?.capabilities.includes('session_options'));
        if (supportsStartOptions) {
          if (homeEffort) startParams.effort = homeEffort;
          if (homeMode) startParams.mode = homeMode;
        } else {
          if (homePermissionMode && homePermissionMode !== 'host-default' && ag?.capabilities.includes('permission_profiles')) {
            startParams.permission_mode = homePermissionMode;
          }
        }

        try {
          const res = await c.call<Record<string, unknown>>('threads/start', startParams);
          const th = (res.thread && typeof res.thread === 'object' ? res.thread : {}) as Record<string, unknown>;
          const newId = String(th.id ?? '').trim();
          if (!newId) throw new Error('Agent returned empty session ID');
          const effModel =
            (typeof res.model === 'string' && res.model) ||
            (typeof th.model === 'string' && th.model) ||
            startModel;
          startedModel = effModel;
          startedEffort = (typeof res.effort === 'string' && res.effort) || homeEffort;
          let effMode =
            (typeof res.collaboration_mode === 'string' && res.collaboration_mode) ||
            (typeof th.collaboration_mode === 'string' && th.collaboration_mode) ||
            (typeof th.mode === 'string' && th.mode) ||
            (supportsStartOptions ? homeMode || 'default' : 'default');
          if (homeMode === 'plan' && !ag?.capabilities.includes('session_options')) {
            const modeModel = effModel || models.find((m) => m.isDefault)?.id || models[0]?.id || '';
            const abortBeforeTurn = (errText: string) => {
              pushToast(errText, true);
              setActiveThreadId(newId);
              setActiveAgent(targetAgent);
              setActiveWorkspace(targetWs);
              setActiveModel(effModel);
              setActiveEffort(startedEffort);
              setActiveMode('default');
              if (clearComposer) {
                setDrafts((prev) => ({ ...prev, __home__: '', [newId]: text }));
              }
              scheduleSessionsRefresh(c);
            };
            if (!modeModel) {
              abortBeforeTurn('Model unavailable for switching to Plan mode');
              return false;
            }
            try {
              await c.call('threads/mode', {
                thread_id: newId,
                workspace: targetWs,
                mode: 'plan',
                model: modeModel,
                ...(startedEffort ? { effort: startedEffort } : {}),
              });
              effMode = 'plan';
            } catch (modeErr) {
              abortBeforeTurn(modeErr instanceof Error ? modeErr.message : 'Failed enabling Plan mode');
              return false;
            }
          } else if (homeMode === 'plan' && ag?.capabilities.includes('session_options')) {
            effMode = (typeof res.collaboration_mode === 'string' && res.collaboration_mode) || 'plan';
          }
          targetThread = newId;
          setActiveThreadId(newId);
          setActiveAgent(targetAgent);
          setActiveWorkspace(targetWs);
          setActiveModel(effModel);
          setActiveEffort(startedEffort);
          setActiveMode(effMode);
          if (
            typeof res.permission_profile === 'string' ||
            typeof res.sandbox === 'string' ||
            typeof res.approval_policy === 'string' ||
            typeof res.approvals_reviewer === 'string'
          ) {
            setPermissionState({
              profile: typeof res.permission_profile === 'string' ? res.permission_profile : undefined,
              sandbox: typeof res.sandbox === 'string' ? res.sandbox : undefined,
              approvalPolicy: typeof res.approval_policy === 'string' ? res.approval_policy : undefined,
              approvalsReviewer: typeof res.approvals_reviewer === 'string' ? res.approvals_reviewer : undefined,
              profiles: [],
            });
          }
          if (ag?.capabilities.includes('session_options')) {
            void c
              .call<Record<string, unknown>>('threads/options', { thread_id: newId, workspace: targetWs })
              .then((optsRes) => {
                if (activeThreadRef.current === newId) applyParsedOptions(parseSessionOptions(optsRes));
              })
              .catch(() => undefined);
          }
          if (ag?.capabilities.includes('permission_profiles')) {
            void c
              .call<Record<string, unknown>>('threads/permissions', { thread_id: newId, workspace: targetWs })
              .then((permRes) => {
                if (activeThreadRef.current !== newId) return;
                const parsedPerm = parseSessionPermissions(permRes);
                setPermissionState((prev) => ({
                  profile: parsedPerm.profile || prev?.profile,
                  sandbox: parsedPerm.sandbox || prev?.sandbox,
                  approvalPolicy: parsedPerm.approvalPolicy || prev?.approvalPolicy,
                  approvalsReviewer: parsedPerm.approvalsReviewer || prev?.approvalsReviewer,
                  profiles: parsedPerm.profiles.length > 0 ? parsedPerm.profiles : (prev?.profiles ?? []),
                }));
              })
              .catch(() => undefined);
          }
          if (clearComposer) {
            setDrafts((prev) => ({ ...prev, __home__: '', [newId]: '' }));
          }
          scheduleSessionsRefresh(c);
        } catch (err) {
          pushToast(err instanceof Error ? err.message : 'Failed to start session', true);
          return false;
        }
      }

      const params: Record<string, unknown> = {
        thread_id: targetThread,
        workspace: targetWs,
      };
      if (hasParts) {
        params.parts = parts;
      } else {
        params.text = text;
        if (attList.length > 0) {
          params.attachments = attList.map((a) => ({ path: a.path, kind: a.kind }));
        }
      }

      const agInfo = agents.find((a) => a.id === targetAgent);
      const isSteering = Boolean(activeTurnId);
      if (isSteering) {
        if (!agInfo?.capabilities.includes('steer')) {
          pushToast(`${agInfo?.label || targetAgent} turn is unavailable for steering`, true);
          return false;
        }
        params.turn_id = activeTurnId;
        try {
          await c.call('turn/steer', params);
          if (clearComposer) {
            setDrafts((prev) => ({ ...prev, [targetThread]: '' }));
            setAttachments([]);
          }
          return true;
        } catch (err) {
          const errMsg = err instanceof Error ? err.message : 'Steer failed';
          if (isTakeoverError(errMsg) && agentSupportsTakeover(agents, targetAgent)) {
            setTakeoverPrompt({ threadId: targetThread, agent: targetAgent, workspace: targetWs, reason: errMsg });
          }
          pushToast(errMsg, true);
          return false;
        }
      }

      const sendModel = activeThreadId ? activeModel : (startedModel || homeModel);
      const sendEffort = activeThreadId ? activeEffort : (startedEffort || homeEffort);
      if (sendModel && targetAgent !== 'antigravity') {
        params.model = sendModel;
      }
      if (sendEffort && targetAgent !== 'antigravity') {
        params.effort = sendEffort;
      }

      const optMsgId = `user-${Date.now()}`;
      pendingInterruptRef.current = false;
      setPendingTurn(true);
      setTurnStartedAt((prev) => prev || Date.now());
      if (clearComposer) {
        setDrafts((prev) => ({ ...prev, [targetThread]: '' }));
        setAttachments([]);
      }
      setMessages((prev) => [
        ...prev,
        { id: optMsgId, role: 'user', text: opts.displayText, attachments: attList, tools: [], createdAt: Date.now() },
      ]);

      try {
        const startTurnRes = await c.call<Record<string, unknown>>('turn/start', params);
        const tObj = (startTurnRes.turn && typeof startTurnRes.turn === 'object' ? startTurnRes.turn : {}) as Record<string, unknown>;
        if (typeof tObj.id === 'string' && tObj.id && tObj.status !== 'completed') {
          setActiveTurnId(tObj.id);
          if (pendingInterruptRef.current) {
            pendingInterruptRef.current = false;
            setStoppingTurn(true);
            void c
              .call('turn/interrupt', {
                thread_id: targetThread,
                workspace: targetWs,
                turn_id: tObj.id,
              })
              .catch(() => setStoppingTurn(false));
          }
        }
        return true;
      } catch (err) {
        pendingInterruptRef.current = false;
        setPendingTurn(false);
        setStoppingTurn(false);
        setTurnStartedAt(0);
        setMessages((prev) => prev.filter((m) => m.id !== optMsgId));
        if (clearComposer) {
          setDrafts((prev) => ({ ...prev, [targetThread]: text }));
          setAttachments(attList);
        }
        const errMsg = err instanceof Error ? err.message : 'Failed to start turn';
        if (isTakeoverError(errMsg) && agentSupportsTakeover(agents, targetAgent)) {
          setTakeoverPrompt({ threadId: targetThread, agent: targetAgent, workspace: targetWs, reason: errMsg });
        }
        pushToast(errMsg, true);
        return false;
      }
    },
    [
      activeAgent,
      activeEffort,
      activeModel,
      activeThreadId,
      activeTurnId,
      activeWorkspace,
      agents,
      applyParsedOptions,
      defaultWorkspace,
      homeAgent,
      homeEffort,
      homeMode,
      homeModel,
      homePermissionMode,
      homeProjectId,
      homeWorkspace,
      models,
      pendingTurn,
      pushToast,
      scheduleSessionsRefresh,
      stoppingTurn,
    ],
  );

  const sendPrompt = useCallback(async () => {
    const trimmed = draftText.trim();
    if (!trimmed && attachments.length === 0) return;
    await sendTurnPayload({
      text: trimmed,
      displayText: trimmed,
      attachments,
      clearComposer: true,
    });
  }, [attachments, draftText, sendTurnPayload]);

  const sendStructuredParts = useCallback(
    async (opts: { parts: InputPart[]; displayText: string; attachments?: AttachmentItem[] }) => {
      return sendTurnPayload({
        parts: opts.parts,
        displayText: opts.displayText,
        attachments: opts.attachments ?? [],
        clearComposer: false,
      });
    },
    [sendTurnPayload],
  );

  const sendQuickPrompt = useCallback(
    async (promptText: string) => {
      const clean = promptText.trim();
      if (!clean) return false;
      return sendTurnPayload({
        text: clean,
        displayText: clean,
        attachments: [],
        clearComposer: false,
      });
    },
    [sendTurnPayload],
  );

  const interruptTurn = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !activeThreadId || (!activeTurnId && !pendingTurn) || stoppingTurn) return;
    setStoppingTurn(true);
    if (!activeTurnId && pendingTurn) {
      pendingInterruptRef.current = true;
      return;
    }
    try {
      await c.call('turn/interrupt', {
        thread_id: activeThreadId,
        workspace: activeWorkspace,
        turn_id: activeTurnId,
      });
    } catch (err) {
      setStoppingTurn(false);
      const msg = err instanceof Error ? err.message : 'Failed stopping turn';
      if (msg.toLowerCase().includes('no longer active') || msg.toLowerCase().includes('unavailable')) {
        setActiveTurnId('');
        setPendingTurn(false);
        setTurnStartedAt(0);
      } else {
        pushToast(msg, true);
      }
    }
  }, [activeThreadId, activeTurnId, activeWorkspace, pendingTurn, pushToast, stoppingTurn]);

  const selectHomeAgent = useCallback(
    (nextAgent: string) => {
      if (nextAgent === homeAgent) return;
      setHomeAgent(nextAgent);
      setModels([]);
      setHomeModel('');
      setHomeEffort('');
      const ag = agents.find((a) => a.id === nextAgent);
      setHomeMode((cur) => (ag?.capabilities.includes('start_options') ? (cur || 'default') : cur === 'plan' ? 'plan' : 'default'));
    },
    [agents, homeAgent],
  );

  const selectHomeModel = useCallback(
    (nextModel: string) => {
      setHomeModel(nextModel);
      const modelObj = models.find((m) => m.id === nextModel);
      const supp = modelObj?.supportedEfforts ?? [];
      setHomeEffort((cur) => {
        if (supp.length === 0) return '';
        if (cur && supp.some((e) => e.value === cur)) return cur;
        return modelObj?.defaultEffort || supp[0]?.value || '';
      });
    },
    [models],
  );

  const changeMode = useCallback(
    async (nextMode: string) => {
      if (activeThreadId && (activeTurnId || pendingTurn)) {
        pushToast(t.midTurnModeGuard, true);
        return;
      }
      if (!activeThreadId) {
        setHomeMode(nextMode);
        return;
      }
      const c = clientRef.current;
      if (!c) return;
      const ag = agents.find((a) => a.id === activeAgent);
      const modeModel = activeModel || models.find((m) => m.isDefault)?.id || models[0]?.id || '';
      if (!ag?.capabilities.includes('session_options') && !modeModel) {
        pushToast('Model must be loaded before switching mode', true);
        return;
      }
      const prevMode = activeMode;
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      setActiveMode(nextMode);
      try {
        if (ag?.capabilities.includes('session_options')) {
          const res = await c.call<Record<string, unknown>>('threads/options/set', {
            thread_id: reqThread,
            workspace: activeWorkspace,
            id: 'mode',
            value: nextMode,
          });
          if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
          applyParsedOptions(parseSessionOptions(res));
        } else {
          await c.call('threads/mode', {
            thread_id: reqThread,
            workspace: activeWorkspace,
            mode: nextMode,
            model: modeModel,
            ...(activeEffort ? { effort: activeEffort } : {}),
          });
        }
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        setActiveMode(prevMode);
        pushToast(err instanceof Error ? err.message : 'Failed changing mode', true);
      }
    },
    [
      activeAgent,
      activeEffort,
      activeMode,
      activeModel,
      activeThreadId,
      activeTurnId,
      activeWorkspace,
      agents,
      applyParsedOptions,
      models,
      pendingTurn,
      pushToast,
      t.midTurnModeGuard,
    ],
  );

  const changeModel = useCallback(
    async (nextModel: string) => {
      if (!activeThreadId) {
        selectHomeModel(nextModel);
        return;
      }
      const ag = agents.find((a) => a.id === activeAgent);
      const supportsSessionOpts = ag?.capabilities.includes('session_options') ?? false;
      if (!supportsSessionOpts && (activeTurnId || pendingTurn) && !ag?.capabilities.includes('turn_model_override')) {
        pushToast(t.midTurnModeGuard, true);
        return;
      }
      const c = clientRef.current;
      if (!c) return;
      const prevModel = activeModel;
      setActiveModel(nextModel);
      if (!supportsSessionOpts) {
        const modelObj = models.find((m) => m.id === nextModel);
        const supp = modelObj?.supportedEfforts ?? [];
        setActiveEffort((cur) => {
          if (supp.length === 0) return '';
          if (cur && supp.some((e) => e.value === cur)) return cur;
          return modelObj?.defaultEffort || supp[0]?.value || '';
        });
        return;
      }
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const res = await c.call<Record<string, unknown>>('threads/options/set', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          id: 'model',
          value: nextModel,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        applyParsedOptions(parseSessionOptions(res));
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        setActiveModel(prevModel);
        pushToast(err instanceof Error ? err.message : 'Failed changing model', true);
      }
    },
    [
      activeAgent,
      activeModel,
      activeThreadId,
      activeTurnId,
      activeWorkspace,
      agents,
      applyParsedOptions,
      models,
      pendingTurn,
      pushToast,
      selectHomeModel,
      t.midTurnModeGuard,
    ],
  );

  const changeEffort = useCallback(
    async (nextEffort: string) => {
      if (!activeThreadId) {
        setHomeEffort(nextEffort);
        return;
      }
      const ag = agents.find((a) => a.id === activeAgent);
      const supportsSessionOpts = ag?.capabilities.includes('session_options') ?? false;
      const prevEffort = activeEffort;
      setActiveEffort(nextEffort);
      if (!supportsSessionOpts) {
        return;
      }
      const c = clientRef.current;
      if (!c) return;
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const res = await c.call<Record<string, unknown>>('threads/options/set', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          id: 'thought_level',
          value: nextEffort,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        applyParsedOptions(parseSessionOptions(res));
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        setActiveEffort(prevEffort);
        pushToast(err instanceof Error ? err.message : 'Failed changing thinking effort', true);
      }
    },
    [activeAgent, activeEffort, activeThreadId, activeWorkspace, agents, applyParsedOptions, pushToast],
  );

  const changeModelAndEffort = useCallback(
    async (nextModel: string, nextEffort: string) => {
      if (!activeThreadId) {
        setHomeModel(nextModel);
        setHomeEffort(nextEffort);
        return;
      }
      const ag = agents.find((a) => a.id === activeAgent);
      const supportsSessionOpts = ag?.capabilities.includes('session_options') ?? false;
      if (!supportsSessionOpts) {
        if ((activeTurnId || pendingTurn) && !ag?.capabilities.includes('turn_model_override')) {
          pushToast(t.midTurnModeGuard, true);
          return;
        }
        setActiveModel(nextModel);
        setActiveEffort(nextEffort);
        return;
      }
      if (nextModel === activeModel) {
        await changeEffort(nextEffort);
        return;
      }
      const c = clientRef.current;
      if (!c) return;
      const prevModel = activeModel;
      const prevEffort = activeEffort;
      setActiveModel(nextModel);
      if (nextEffort) {
        setActiveEffort(nextEffort);
      }
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      let modelApplied = false;
      let postModelEffort = prevEffort;
      try {
        const modelRes = await c.call<Record<string, unknown>>('threads/options/set', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          id: 'model',
          value: nextModel,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        const parsedAfterModel = parseSessionOptions(modelRes);
        applyParsedOptions(parsedAfterModel);
        modelApplied = true;
        postModelEffort = parsedAfterModel.sessionOptions.length > 0 ? parsedAfterModel.thoughtLevel : prevEffort;

        if (
          nextEffort &&
          parsedAfterModel.thoughtOptions.some((o) => o.value === nextEffort) &&
          parsedAfterModel.thoughtLevel !== nextEffort
        ) {
          const effRes = await c.call<Record<string, unknown>>('threads/options/set', {
            thread_id: reqThread,
            workspace: activeWorkspace,
            id: 'thought_level',
            value: nextEffort,
          });
          if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
          applyParsedOptions(parseSessionOptions(effRes));
        }
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        if (!modelApplied) {
          setActiveModel(prevModel);
          setActiveEffort(prevEffort);
        } else {
          setActiveEffort(postModelEffort);
        }
        pushToast(err instanceof Error ? err.message : 'Failed updating model & effort', true);
      }
    },
    [
      activeAgent,
      activeEffort,
      activeModel,
      activeThreadId,
      activeTurnId,
      activeWorkspace,
      agents,
      applyParsedOptions,
      changeEffort,
      pendingTurn,
      pushToast,
      t.midTurnModeGuard,
    ],
  );

  const changeOption = useCallback(
    async (optionId: string, value: string) => {
      const c = clientRef.current;
      if (!c || !activeThreadId) return;
      if ((activeTurnId || pendingTurn) && optionId !== 'model' && optionId !== 'thought_level') {
        pushToast(t.midTurnModeGuard, true);
        return;
      }
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const res = await c.call<Record<string, unknown>>('threads/options/set', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          id: optionId,
          value,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        applyParsedOptions(parseSessionOptions(res));
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        pushToast(err instanceof Error ? err.message : `Failed setting ${optionId}`, true);
      }
    },
    [activeThreadId, activeTurnId, activeWorkspace, applyParsedOptions, pendingTurn, pushToast, t.midTurnModeGuard],
  );

  const loadPermissionProfiles = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !activeThreadId) return;
    const gen = openGenRef.current;
    const reqThread = activeThreadId;
    try {
      const res = await c.call<Record<string, unknown>>('threads/permissions', {
        thread_id: reqThread,
        workspace: activeWorkspace,
      });
      if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
      const parsed = parseSessionPermissions(res);
      setPermissionState((prev) => ({
        profile: parsed.profile || prev?.profile,
        sandbox: parsed.sandbox || prev?.sandbox,
        approvalPolicy: parsed.approvalPolicy || prev?.approvalPolicy,
        approvalsReviewer: parsed.approvalsReviewer || prev?.approvalsReviewer,
        profiles: parsed.profiles.length > 0 ? parsed.profiles : (prev?.profiles ?? []),
      }));
    } catch (err) {
      if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
      pushToast(err instanceof Error ? err.message : 'Failed loading permissions', true);
    }
  }, [activeThreadId, activeWorkspace, pushToast]);

  const changePermissionProfile = useCallback(
    async (profileId: string) => {
      const c = clientRef.current;
      if (!c || !activeThreadId) return;
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const res = await c.call<Record<string, unknown>>('threads/permissions', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          profile: profileId,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        const parsed = parseSessionPermissions(res);
        setPermissionState((prev) => ({
          profile: parsed.profile || profileId,
          sandbox: parsed.sandbox || prev?.sandbox,
          approvalPolicy: parsed.approvalPolicy || prev?.approvalPolicy,
          approvalsReviewer: parsed.approvalsReviewer || prev?.approvalsReviewer,
          profiles: parsed.profiles.length > 0 ? parsed.profiles : (prev?.profiles ?? []),
        }));
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        pushToast(err instanceof Error ? err.message : 'Failed applying permission profile', true);
      }
    },
    [activeThreadId, activeWorkspace, pushToast],
  );

  const refreshUsage = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !activeThreadId) return;
    const gen = openGenRef.current;
    const reqThread = activeThreadId;
    setLoadingUsage(true);
    try {
      const st = await c.call<Record<string, unknown>>('threads/status', {
        thread_id: reqThread,
        workspace: activeWorkspace,
      });
      if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
      const parsed = parseThreadStatus(st);
      if (parsed.usage) setUsage(parsed.usage);
      if (parsed.effort) setActiveEffort(parsed.effort);
      if (parsed.modeOptions.length > 0) setModeOptions(parsed.modeOptions);
    } catch {
      // Non-fatal
    } finally {
      if (gen === openGenRef.current && reqThread === activeThreadRef.current) {
        setLoadingUsage(false);
      }
    }
  }, [activeThreadId, activeWorkspace]);

  const toggleProjectExpanded = useCallback((projectId: string) => {
    setPrefsTracked((prev) => {
      const exists = prev.expandedProjects.includes(projectId);
      return {
        ...prev,
        expandedProjects: exists
          ? prev.expandedProjects.filter((id) => id !== projectId)
          : [...prev.expandedProjects, projectId],
      };
    });
  }, [setPrefsTracked]);

  const adjustZoom = useCallback((delta: number) => {
    setPrefsTracked((prev) => ({
      ...prev,
      zoom: normalizePositiveClamp(prev.zoom + delta, 80, 150, 100),
    }));
  }, [setPrefsTracked]);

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
  }, [pushToast]);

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

  const refreshOrchestratorRuns = useCallback(async () => {
    const c = clientRef.current;
    if (!c) return;
    const gen = orchOpenGenRef.current;
    try {
      const res = await c.call('orchestrator/run/list', {});
      if (gen !== orchOpenGenRef.current) return;
      setOrchestratorRuns(parseOrchestratorRuns(res));
    } catch (err) {
      if (gen === orchOpenGenRef.current) {
        pushToast(err instanceof Error ? err.message : 'Failed loading orchestrator runs', true);
      }
    }
  }, [pushToast]);

  const openOrchestratorRun = useCallback(
    async (runId: string) => {
      const cleanId = runId.trim();
      const c = clientRef.current;
      if (!cleanId) return;
      openGenRef.current++;
      const gen = ++orchOpenGenRef.current;
      loadingThreadRef.current = '';
      pendingInterruptRef.current = false;
      setLoadingThread(false);
      setLoadingUsage(false);
      setActiveThreadId('');
      setPendingPlan(null);
      setTakeoverPrompt(null);
      setActiveOrchRunId(cleanId);
      dismissNotificationsForTarget(undefined, cleanId);
      const cached = orchestratorRunsRef.current.find((r) => r.id === cleanId);
      if (cached) {
        const ws = cached.worktreePath || cached.workspace;
        if (ws) setActiveWorkspace(ws);
      }
      if (!c) {
        setLoadingOrchRun(false);
        return;
      }
      setLoadingOrchRun(true);
      try {
        const res = await c.call('orchestrator/run/get', { run_id: cleanId });
        if (gen !== orchOpenGenRef.current || activeOrchRunRef.current !== cleanId) return;
        const parsed = parseOrchestratorRun(res);
        if (parsed) {
          setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, parsed));
          const ws = parsed.worktreePath || parsed.workspace;
          if (ws) setActiveWorkspace(ws);
        }
      } catch (err) {
        if (gen === orchOpenGenRef.current && activeOrchRunRef.current === cleanId) {
          pushToast(err instanceof Error ? err.message : 'Failed loading orchestrator run', true);
        }
      } finally {
        if (gen === orchOpenGenRef.current) {
          setLoadingOrchRun(false);
        }
      }
    },
    [dismissNotificationsForTarget, pushToast],
  );
  openOrchRunRef.current = openOrchestratorRun;

  const startOrchestratorRun = useCallback(
    async (opts: {
      goal: string;
      workspace: string;
      projectId?: string;
      sourceThreadId?: string;
      planSummary?: string;
      skipPlanner?: boolean;
      skipDeployer?: boolean;
    }): Promise<OrchestratorRun | null> => {
      const c = clientRef.current;
      const cleanGoal = opts.goal.trim();
      const cleanWs = opts.workspace.trim();
      if (!c || !cleanGoal || !cleanWs) return null;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const params: Record<string, unknown> = {
          goal: cleanGoal,
          workspace: cleanWs,
        };
        if (opts.projectId?.trim()) params.project_id = opts.projectId.trim();
        if (opts.sourceThreadId?.trim()) params.source_thread_id = opts.sourceThreadId.trim();
        if (opts.planSummary?.trim()) params.plan_summary = opts.planSummary.trim();
        if (opts.skipPlanner) params.skip_planner = true;
        if (opts.skipDeployer) params.skip_deployer = true;
        const res = await c.call('orchestrator/run/start', params);
        if (gen !== orchActionGenRef.current) return null;
        const started = parseOrchestratorRun(res);
        if (started) {
          setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, started));
          void openOrchestratorRun(started.id);
        }
        return started;
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Failed starting orchestrator run', true);
        }
        return null;
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [openOrchestratorRun, pushToast],
  );

  const approveOrchestratorGate = useCallback(
    async (runId: string, action: 'approve' | 'revise' | 'reject', feedback?: string) => {
      const c = clientRef.current;
      if (!c || !runId) return;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const params: Record<string, unknown> = { run_id: runId, action };
        if (feedback?.trim()) params.feedback = feedback.trim();
        const res = await c.call('orchestrator/run/approve', params);
        if (gen !== orchActionGenRef.current) return;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Approval action failed', true);
        }
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [pushToast],
  );

  const cancelOrchestratorRun = useCallback(
    async (runId: string) => {
      const c = clientRef.current;
      if (!c || !runId) return;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const res = await c.call('orchestrator/run/cancel', { run_id: runId });
        if (gen !== orchActionGenRef.current) return;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Cancel run failed', true);
        }
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [pushToast],
  );

  const retryOrchestratorRun = useCallback(
    async (runId: string) => {
      const c = clientRef.current;
      if (!c || !runId) return;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const res = await c.call('orchestrator/run/retry', { run_id: runId });
        if (gen !== orchActionGenRef.current) return;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Retry run failed', true);
        }
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [pushToast],
  );

  const sendOrchestratorFollowUp = useCallback(
    async (runId: string, message: string, replan: boolean, parts?: InputPart[]): Promise<boolean> => {
      const c = clientRef.current;
      const cleanMsg = message.trim();
      if (!c || !runId || (!cleanMsg && (!parts || parts.length === 0))) return false;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const params: Record<string, unknown> = {
          run_id: runId,
          message: cleanMsg,
          replan,
        };
        if (parts && parts.length > 0) params.parts = parts;
        const res = await c.call('orchestrator/run/followup', params);
        if (gen !== orchActionGenRef.current) return false;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
        return true;
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Follow-up failed', true);
        }
        return false;
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [pushToast],
  );

  const cleanupOrchestratorWorktree = useCallback(
    async (runId: string) => {
      const c = clientRef.current;
      if (!c || !runId) return;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const res = await c.call('orchestrator/run/cleanup', { run_id: runId });
        if (gen !== orchActionGenRef.current) return;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
        pushToast('Cleaned orchestrator worktree');
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Worktree cleanup failed', true);
        }
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [pushToast],
  );

  const visibleSessions = useMemo(
    () => filterSidebarSessions(sessions, orchestratorRuns),
    [orchestratorRuns, sessions],
  );

  const orchestratorSupported =
    Boolean(Array.isArray(hubStatus.ready?.capabilities) && hubStatus.ready.capabilities.includes('orchestrator_runs')) ||
    agents.some((a) => a.capabilities.includes('orchestrator_runs')) ||
    orchestratorRuns.length > 0;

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
    hosts,
    activeHostId,
    activeHostName,
    activeHostTransport,
    loadingHosts,
    switchingHost,
    refreshHosts,
    connectHost,
    saveHost,
    deleteHost,
    testHost,
    parsePairUri,
    discoverRelayHosts,
    agents,
    projects,
    sessions: visibleSessions,
    allSessions: sessions,
    orchestratorRuns,
    orchestratorSupported,
    activeOrchRunId,
    loadingOrchRun,
    orchActionBusy,
    openOrchestratorRun,
    refreshOrchestratorRuns,
    startOrchestratorRun,
    approveOrchestratorGate,
    cancelOrchestratorRun,
    retryOrchestratorRun,
    sendOrchestratorFollowUp,
    cleanupOrchestratorWorktree,
    showArchived,
    setShowArchived: (val: boolean) => {
      setShowArchived(val);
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
    setHomeEffort,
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
    loadingCatalogue,
    loadingThread,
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
    inAppNotifications,
    dismissInAppNotification,
    openInAppNotification: async (item: InAppNotificationItem) => {
      dismissInAppNotification(item.id);
      await handleNotificationClickRef.current({
        host_id: item.hostId,
        thread_id: item.navThreadId,
        orch_run_id: item.navOrchRunId,
        decision_id: item.decisionId,
      });
    },
    sendTestNotification: async () => {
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
      dispatchOSAlert(
        testHeading,
        testBody,
        'modex:test',
        'normal',
        prefsRef.current.notifications.sound,
        { host_id: activeHostRef.current },
      );
    },
    resetToHome,
    openThread,
    sendPrompt,
    sendStructuredParts,
    sendQuickPrompt,
    previewSupported:
      (Array.isArray(hubStatus.ready?.capabilities) &&
        hubStatus.ready.capabilities.includes('preview_tunnel')) ||
      agents.some((a) => a.capabilities.includes('preview_tunnel')),
    previewCodeUpdatedNonce,
    previewTurnCompletedNonce,
    interruptTurn,
    changeMode,
    changeModel,
    changeEffort,
    changeModelAndEffort,
    changeOption,
    loadPermissionProfiles,
    changePermissionProfile,
    refreshUsage,
    toggleProjectExpanded,
    adjustZoom,
    resetZoom,
    resetDesktopConfig,
    retryHostConnection,
    refreshAll: () => clientRef.current && refreshCatalogueAndSessions(clientRef.current, showArchivedRef.current, true),
    loadOlderHistory: async () => {
      const c = clientRef.current;
      if (!c || !activeThreadId || !historyCursor) return;
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const res = await c.call<Record<string, unknown>>('threads/read', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          include_turns: true,
          cursor: historyCursor,
          limit: 25,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        const older = settleHistoricalRunningTools(decodeHistoryMessages(res.messages), false);
        if (older.length > 0) {
          setMessages((prev) => [...older, ...prev]);
        }
        setHistoryCursor(typeof res.next_cursor === 'string' && res.next_cursor ? res.next_cursor : null);
      } catch (err) {
        pushToast(err instanceof Error ? err.message : 'Failed loading older messages', true);
      }
    },
  };
}
