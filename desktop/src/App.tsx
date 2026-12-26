import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Loader2, ShieldAlert, WifiOff } from 'lucide-react';
import { ChatGlyph } from './components/icons/ChatGlyph';
import { TopBar } from './components/TopBar';
import { Sidebar } from './components/Sidebar';
import { HomeLaunchView } from './components/HomeLaunchView';
import { ChatTranscript } from './components/ChatTranscript';
import { DecisionPanel } from './components/DecisionPanel';
import { Composer } from './components/Composer';
import { ConfirmDialog } from './components/ConfirmDialog';
import { PreviewReturnBanners } from './components/PreviewReturnBanners';
import type { AttachmentItem, DesktopUpdateCheck, FileViewerTarget, PreviewStudioMode } from './lib/types';
import { InAppNotificationBanner } from './components/InAppNotificationBanner';
import type { SettingsTab } from './components/SettingsModal';
import { ToastBanner } from './components/ToastBanner';
import { useDesktopShortcuts } from './hooks/useDesktopShortcuts';
import { usePreviewAutoSuggest } from './hooks/usePreviewAutoSuggest';
import { resolveWorkspaceForFileLink, type ParsedFileLink } from './lib/fileLinks';
import { ANTIGRAVITY_START_MODES, isOrchestratorRunTerminal } from './lib/parsers';
import { expandSnippet } from './lib/snippets';
import { findTranscriptMatches } from './lib/transcriptSearch';
import {
  buildTranscriptFilename,
  downloadTranscriptMarkdown,
  formatTranscriptMarkdown,
} from './lib/transcriptExport';
import { extractActiveTurnState } from './lib/turnActivity';
import { isNewChatDeepLink, parseNotificationOpenUri, subscribeDeepLinks } from './lib/tauriNative';
import { useModexStore } from './state/useModexStore';
import { resolveMonoFontStack } from './theme/applyTheme';

const PreviewStudioPane = lazy(() =>
  import('./components/PreviewStudioPane').then((m) => ({ default: m.PreviewStudioPane })),
);
const FileViewerModal = lazy(() =>
  import('./components/FileViewerModal').then((m) => ({ default: m.FileViewerModal })),
);
const SettingsModal = lazy(() =>
  import('./components/SettingsModal').then((m) => ({ default: m.SettingsModal })),
);
const OrchestratorView = lazy(() =>
  import('./components/OrchestratorView').then((m) => ({ default: m.OrchestratorView })),
);
const TerminalDrawer = lazy(() =>
  import('./components/TerminalDrawer').then((m) => ({ default: m.TerminalDrawer })),
);
const CommandPalette = lazy(() =>
  import('./components/CommandPalette').then((m) => ({ default: m.CommandPalette })),
);
const ProjectModal = lazy(() =>
  import('./components/ProjectModal').then((m) => ({ default: m.ProjectModal })),
);
const NewOrchestratorModal = lazy(() =>
  import('./components/NewOrchestratorModal').then((m) => ({ default: m.NewOrchestratorModal })),
);
const InspectorPane = lazy(() =>
  import('./components/InspectorPane').then((m) => ({ default: m.InspectorPane })),
);
const PromptJumpModal = lazy(() =>
  import('./components/PromptJumpModal').then((m) => ({ default: m.PromptJumpModal })),
);
const TranscriptSearchBar = lazy(() =>
  import('./components/TranscriptSearchBar').then((m) => ({ default: m.TranscriptSearchBar })),
);

function PaneSuspenseFallback() {
  return (
    <div
      style={{
        flex: 1,
        minHeight: 0,
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        background: 'var(--mx-base)',
      }}
      aria-busy="true"
    >
      <Loader2 size={18} className="mx-spin" style={{ color: 'var(--mx-subtext)' }} aria-hidden="true" />
    </div>
  );
}

export function App() {
  const store = useModexStore();

  useEffect(() => {
    const preventNav = (e: DragEvent) => {
      e.preventDefault();
    };
    window.addEventListener('dragover', preventNav);
    window.addEventListener('drop', preventNav);
    return () => {
      window.removeEventListener('dragover', preventNav);
      window.removeEventListener('drop', preventNav);
    };
  }, []);

  const [paletteOpen, setPaletteOpen] = useState(false);
  const [transcriptSearchOpen, setTranscriptSearchOpen] = useState(false);
  const [transcriptSearchQuery, setTranscriptSearchQuery] = useState('');
  const [transcriptSearchIdx, setTranscriptSearchIdx] = useState(0);
  const [transcriptSearchFocusNonce, setTranscriptSearchFocusNonce] = useState(0);
  const [transcriptSearchJumpNonce, setTranscriptSearchJumpNonce] = useState(0);
  const [promptJumpOpen, setPromptJumpOpen] = useState(false);
  const [promptJumpTarget, setPromptJumpTarget] = useState<{ messageId: string; nonce: number } | null>(null);
  const [projectModalOpen, setProjectModalOpen] = useState(false);
  const [orchModalOpen, setOrchModalOpen] = useState(false);
  const [orchInspectorSubTab, setOrchInspectorSubTab] = useState<'runs' | 'roles'>('runs');
  const [orchInspectorNonce, setOrchInspectorNonce] = useState(0);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('appearance');
  const [desktopUpdate, setDesktopUpdate] = useState<DesktopUpdateCheck | null>(null);
  const desktopUpdateCheckedClientRef = useRef<object | null>(null);
  const desktopUpdateManualSeqRef = useRef(0);
  const [incomingPairUri, setIncomingPairUri] = useState('');
  const [takeoverBusy, setTakeoverBusy] = useState(false);
  const [takeoverConfirmOpen, setTakeoverConfirmOpen] = useState(false);
  const [fileViewerTabs, setFileViewerTabs] = useState<FileViewerTarget[]>([]);
  const [activeFileTabIdx, setActiveFileTabIdx] = useState(0);
  const [fileViewerSplitPct, setFileViewerSplitPct] = useState(48);
  const [fileViewerMaximized, setFileViewerMaximized] = useState(false);
  const [previewModeReq, setPreviewModeReq] = useState<{ mode: PreviewStudioMode; nonce: number } | null>(null);
  const bodyWrapRef = useRef<HTMLDivElement | null>(null);
  const messagesRef = useRef(store.messages);
  messagesRef.current = store.messages;
  const storeRef = useRef(store);
  storeRef.current = store;

  const openSettingsModal = (tab: SettingsTab = 'appearance') => {
    setSettingsTab(tab);
    setSettingsOpen(true);
  };

  const activeSession = useMemo(
    () => store.allSessions.find((s) => s.id === store.activeThreadId),
    [store.activeThreadId, store.allSessions],
  );

  const activeOrchRun = useMemo(
    () => store.orchestratorRuns.find((r) => r.id === store.activeOrchRunId) ?? null,
    [store.activeOrchRunId, store.orchestratorRuns],
  );

  const effectiveAgent = store.activeThreadId ? store.activeAgent : store.homeAgent;
  const effectiveRepoWorkspace =
    activeOrchRun?.workspace ||
    store.activeWorkspace ||
    store.homeWorkspace ||
    store.defaultWorkspace;
  const effectiveWorkspace =
    (activeOrchRun ? activeOrchRun.worktreePath || activeOrchRun.workspace : '') ||
    effectiveRepoWorkspace;
  const inspectorThreadId =
    store.activeThreadId || (store.activeOrchRunId ? `orch:${store.activeOrchRunId}` : '');
  const effectiveMode = store.activeThreadId ? store.activeMode : store.homeMode;
  const effectiveModel = store.activeThreadId ? store.activeModel : store.homeModel;
  const effectiveEffort = store.activeThreadId ? store.activeEffort : store.homeEffort;
  const effectiveAgentInfo = store.agents.find((a) => a.id === effectiveAgent);

  const activeFileTarget = fileViewerTabs[activeFileTabIdx] ?? null;

  const openFileViewerTarget = useCallback((next: FileViewerTarget) => {
    setFileViewerTabs((prev) => {
      const idx = prev.findIndex((item) => {
        if (item.source !== next.source) return false;
        if (item.source === 'image-url' && next.source === 'image-url') return item.src === next.src;
        if (item.source === 'workspace' && next.source === 'workspace') {
          return item.workspace === next.workspace && item.path === next.path;
        }
        if (item.source === 'attachment' && next.source === 'attachment') {
          return item.path === next.path;
        }
        return false;
      });
      if (idx >= 0) {
        const updated = prev.slice();
        updated[idx] = next;
        setActiveFileTabIdx(idx);
        return updated;
      }
      setActiveFileTabIdx(prev.length);
      return [...prev, next];
    });
  }, []);

  const closeFileViewerTab = useCallback((idx: number) => {
    setFileViewerTabs((prev) => {
      const next = prev.filter((_, i) => i !== idx);
      setActiveFileTabIdx((cur) => {
        if (next.length === 0) return 0;
        if (idx < cur) return cur - 1;
        return Math.min(cur, next.length - 1);
      });
      if (next.length === 0) {
        setFileViewerMaximized(false);
      }
      return next;
    });
  }, []);

  const handlePreviewImage = useCallback((src: string, alt: string) => {
    openFileViewerTarget({ source: 'image-url', src, name: alt });
  }, [openFileViewerTarget]);

  const handleOpenAttachment = useCallback((att: AttachmentItem) => {
    if (!att.path) return;
    openFileViewerTarget({ source: 'attachment', path: att.path, name: att.name });
  }, [openFileViewerTarget]);

  const handleOpenWorkspaceFile = useCallback((relPath: string, name: string) => {
    if (!effectiveWorkspace) return;
    openFileViewerTarget({ source: 'workspace', workspace: effectiveWorkspace, path: relPath, name });
  }, [effectiveWorkspace, openFileViewerTarget]);

  const handleOpenFileLink = useCallback((link: ParsedFileLink) => {
    const cur = storeRef.current;
    const candidates = [
      effectiveWorkspace,
      effectiveRepoWorkspace,
      ...cur.projects.flatMap((p) => [p.root, ...(p.roots ?? [])]),
      ...cur.allSessions.map((s) => s.workspace),
    ];
    const resolved = resolveWorkspaceForFileLink(link, candidates);
    if (!resolved) {
      store.pushToast('Open a workspace first to view files', true);
      return;
    }
    openFileViewerTarget({
      source: 'workspace',
      workspace: resolved.workspace,
      path: resolved.path,
      name: link.displayName,
      lineStart: link.lineStart,
      lineEnd: link.lineEnd,
    });
  }, [effectiveWorkspace, effectiveRepoWorkspace, store.pushToast, openFileViewerTarget]);

  const handleInsertMention = useCallback((relPath: string) => {
    const token = `@${relPath} `;
    store.setDraftText((cur) => (cur && !cur.endsWith(' ') && !cur.endsWith('\n') ? `${cur} ${token}` : `${cur}${token}`));
    store.pushToast(`Inserted @${relPath}`);
  }, [store.setDraftText, store.pushToast]);

  const isLocalHost = store.activeHostId === 'local';

  const handleOpenInEditor = useCallback((relPath: string, workspaceOverride?: string) => {
    const ws = workspaceOverride || effectiveWorkspace;
    if (!store.client || !ws || !isLocalHost) return;
    const editorPref = storeRef.current.prefs.editor;
    void store.client
      .openInEditor(ws, relPath, editorPref)
      .then((res) => {
        const name = relPath.split(/[\\/]/).pop() || relPath;
        store.pushToast(
          storeRef.current.t.openedInEditor
            .replace('{name}', name)
            .replace('{editor}', res.editor || editorPref),
        );
      })
      .catch((err) => {
        store.pushToast(err instanceof Error ? err.message : 'Unable to open editor', true);
      });
  }, [store.client, store.pushToast, effectiveWorkspace, isLocalHost]);

  const handleSendPrompt = useCallback((text?: string) => {
    void storeRef.current.sendPrompt(text);
  }, []);

  useEffect(() => {
    setFileViewerTabs([]);
    setActiveFileTabIdx(0);
    setFileViewerMaximized(false);
  }, [store.activeHostId]);

  const loadOlderRef = useRef(store.loadOlderHistory);
  loadOlderRef.current = store.loadOlderHistory;
  const handleLoadOlder = useCallback(() => {
    void loadOlderRef.current();
  }, []);

  const previewCtrl = usePreviewAutoSuggest({
    client: store.client,
    connected: store.hubStatus.connected,
    previewSupported: store.previewSupported,
    activeHostId: store.activeHostId,
    activeThreadId: inspectorThreadId,
    effectiveWorkspace,
    previewTurnCompletedNonce: store.previewTurnCompletedNonce,
    messagesRef,
  });

  const [previewMounted, setPreviewMounted] = useState(previewCtrl.previewOpen);
  const [terminalMounted, setTerminalMounted] = useState(store.prefs.terminalOpen);
  useEffect(() => {
    if (previewCtrl.previewOpen || previewCtrl.previewOpenReq) {
      setPreviewMounted(true);
    }
  }, [previewCtrl.previewOpen, previewCtrl.previewOpenReq]);
  useEffect(() => {
    if (store.prefs.terminalOpen) {
      setTerminalMounted(true);
    }
  }, [store.prefs.terminalOpen]);

  const isTurnBusy = Boolean(store.activeTurnId) || store.pendingTurn;
  const activeTurnState = useMemo(
    () => extractActiveTurnState(store.messages, isTurnBusy),
    [store.messages, isTurnBusy],
  );

  const searchOlderGenRef = useRef(0);
  const lastAutoSearchKeyRef = useRef('');
  const lastTrimmedQueryRef = useRef('');

  useEffect(() => {
    searchOlderGenRef.current += 1;
    lastAutoSearchKeyRef.current = '';
    lastTrimmedQueryRef.current = '';
    setTranscriptSearchOpen(false);
    setTranscriptSearchQuery('');
    setTranscriptSearchIdx(0);
    setPromptJumpOpen(false);
    setPromptJumpTarget(null);
  }, [store.activeThreadId, store.activeOrchRunId]);

  const searchMatches = useMemo(
    () =>
      transcriptSearchOpen
        ? findTranscriptMatches(store.messages, transcriptSearchQuery, {
            excludedToolMessageIds: activeTurnState.activeMessageIds,
          })
        : [],
    [activeTurnState.activeMessageIds, store.messages, transcriptSearchOpen, transcriptSearchQuery],
  );
  const matchingMessageIds = useMemo(
    () => new Set(searchMatches.map((m) => m.messageId)),
    [searchMatches],
  );
  const safeSearchIdx = searchMatches.length > 0 ? Math.min(transcriptSearchIdx, searchMatches.length - 1) : 0;
  const activeSearchMessageId =
    transcriptSearchOpen && searchMatches.length > 0 ? (searchMatches[safeSearchIdx]?.messageId ?? '') : '';

  const runSearchOlderBatch = useCallback(async (rawQuery: string, maxPages: number) => {
    const query = rawQuery.trim();
    const startThreadId = storeRef.current.activeThreadId;
    if (!query || !startThreadId || storeRef.current.activeOrchRunId) return;
    lastAutoSearchKeyRef.current = `${startThreadId}\u0000${query}`;
    const gen = ++searchOlderGenRef.current;
    let cursor = storeRef.current.historyCursor;
    for (let page = 0; page < maxPages; page += 1) {
      if (!cursor) break;
      if (gen !== searchOlderGenRef.current || storeRef.current.activeThreadId !== startThreadId) break;
      const result = await loadOlderRef.current(cursor);
      if (!result) break;
      if (gen !== searchOlderGenRef.current || storeRef.current.activeThreadId !== startThreadId) break;
      if (findTranscriptMatches(result.messages, query).length > 0) {
        setTranscriptSearchJumpNonce((n) => n + 1);
        break;
      }
      if (!result.nextCursor || result.nextCursor === cursor) break;
      cursor = result.nextCursor;
    }
  }, []);

  useEffect(() => {
    if (
      !transcriptSearchOpen ||
      !store.activeThreadId ||
      store.activeOrchRunId ||
      store.loadingThread ||
      store.loadingOlder ||
      !store.historyCursor
    ) {
      return;
    }
    const trimmed = transcriptSearchQuery.trim();
    if (trimmed.length < 2 || searchMatches.length > 0) return;
    const key = `${store.activeThreadId}\u0000${trimmed}`;
    if (lastAutoSearchKeyRef.current === key) return;
    const timer = window.setTimeout(() => {
      if (lastAutoSearchKeyRef.current === key) return;
      lastAutoSearchKeyRef.current = key;
      void runSearchOlderBatch(trimmed, 4);
    }, 350);
    return () => window.clearTimeout(timer);
  }, [
    runSearchOlderBatch,
    searchMatches.length,
    store.activeOrchRunId,
    store.activeThreadId,
    store.historyCursor,
    store.loadingOlder,
    store.loadingThread,
    transcriptSearchOpen,
    transcriptSearchQuery,
  ]);

  const openTranscriptSearch = useCallback(() => {
    if (!storeRef.current.activeThreadId || storeRef.current.activeOrchRunId) return;
    setTranscriptSearchOpen(true);
    setTranscriptSearchFocusNonce((n) => n + 1);
  }, []);

  const closeTranscriptSearch = useCallback(() => {
    searchOlderGenRef.current += 1;
    lastAutoSearchKeyRef.current = '';
    lastTrimmedQueryRef.current = '';
    setTranscriptSearchOpen(false);
    setTranscriptSearchQuery('');
    setTranscriptSearchIdx(0);
  }, []);

  const handleSearchQueryChange = useCallback((query: string) => {
    setTranscriptSearchQuery(query);
    const trimmed = query.trim();
    if (trimmed === lastTrimmedQueryRef.current) return;
    lastTrimmedQueryRef.current = trimmed;
    searchOlderGenRef.current += 1;
    lastAutoSearchKeyRef.current = '';
    setTranscriptSearchIdx(0);
    if (trimmed) {
      setTranscriptSearchJumpNonce((n) => n + 1);
    }
  }, []);

  const stepTranscriptSearch = useCallback(
    (delta: number) => {
      if (searchMatches.length === 0) return;
      setTranscriptSearchIdx((cur) => (cur + delta + searchMatches.length) % searchMatches.length);
      setTranscriptSearchJumpNonce((n) => n + 1);
    },
    [searchMatches.length],
  );

  const openPromptJump = useCallback(() => {
    if (!storeRef.current.activeThreadId || storeRef.current.activeOrchRunId) return;
    setPromptJumpOpen(true);
  }, []);

  const handlePromptJumpSelect = useCallback((messageId: string) => {
    setPromptJumpTarget((prev) => ({ messageId, nonce: (prev?.nonce ?? 0) + 1 }));
  }, []);

  const handleExportTranscript = useCallback(() => {
    const cur = storeRef.current;
    if (!cur.activeThreadId || cur.messages.length === 0) return;
    try {
      const sess = cur.allSessions.find((s) => s.id === cur.activeThreadId);
      const now = new Date();
      const title = sess?.title || cur.activeThreadId;
      const content = formatTranscriptMarkdown({
        title,
        agent: cur.activeAgent,
        workspace: effectiveWorkspace,
        exportedAt: now,
        messages: cur.messages,
      });
      const filename = buildTranscriptFilename(title, now);
      downloadTranscriptMarkdown(filename, content);
      cur.pushToast(cur.t.exportMarkdownDone);
    } catch (err) {
      cur.pushToast(err instanceof Error ? err.message : cur.t.exportMarkdownFailed, true);
    }
  }, [effectiveWorkspace]);

  const handleEditAndResend = useCallback((text: string) => {
    storeRef.current.setDraftText(text);
    window.requestAnimationFrame(() => {
      const el = document.querySelector<HTMLTextAreaElement>('.mx-composer-textarea');
      if (el) {
        el.focus();
        el.setSelectionRange(el.value.length, el.value.length);
      }
    });
  }, []);

  const handleForkFromMessage = useCallback((nativeMessageId: string) => {
    void storeRef.current.forkFromMessage(nativeMessageId);
  }, []);

  const cycleModeList = useMemo(() => {
    if (store.activeThreadId && store.modeOptions.length > 0) {
      return store.modeOptions.map((m) => m.id);
    }
    if (
      !store.activeThreadId &&
      effectiveAgentInfo?.capabilities.includes('start_options') &&
      effectiveAgentInfo?.capabilities.includes('session_options')
    ) {
      return ANTIGRAVITY_START_MODES.map((m) => m.id);
    }
    if (store.availableModes.length > 0) return store.availableModes;
    if (effectiveAgentInfo?.capabilities.includes('plan_mode')) return ['default', 'plan'];
    return [];
  }, [effectiveAgentInfo, store.activeThreadId, store.availableModes, store.modeOptions]);

  const cycleMode = useCallback(() => {
    if (cycleModeList.length === 0) return;
    const curIdx = cycleModeList.indexOf(effectiveMode);
    const nextMode = cycleModeList[(curIdx + 1) % cycleModeList.length] ?? cycleModeList[0];
    void store.changeMode(nextMode);
  }, [cycleModeList, effectiveMode, store.changeMode]);

  const toggleTerminal = useCallback(
    () => store.setPrefs((p) => ({ ...p, terminalOpen: !p.terminalOpen })),
    [store.setPrefs],
  );
  const toggleSidebar = useCallback(
    () => store.setPrefs((p) => ({ ...p, sidebarOpen: !p.sidebarOpen })),
    [store.setPrefs],
  );
  const toggleInspector = useCallback(
    () => store.setPrefs((p) => ({ ...p, inspectorOpen: !p.inspectorOpen })),
    [store.setPrefs],
  );

  useDesktopShortcuts({
    keybindings: store.prefs.keybindings,
    previewSupported: store.previewSupported,
    paletteOpen,
    projectModalOpen,
    orchModalOpen,
    settingsOpen,
    takeoverConfirmOpen,
    lightboxOpen: false,
    activeThreadId: store.activeThreadId,
    transcriptSearchOpen,
    promptJumpOpen,
    activeOrchRunId: store.activeOrchRunId,
    activeTurnId: store.activeTurnId,
    pendingTurn: store.pendingTurn,
    cycleModeListLength: cycleModeList.length,
    cycleMode,
    setPaletteOpen,
    setPreviewOpen: previewCtrl.setPreviewOpen,
    onOpenTranscriptSearch: openTranscriptSearch,
    onCloseTranscriptSearch: closeTranscriptSearch,
    onOpenPromptJump: openPromptJump,
    onToggleTerminal: toggleTerminal,
    onToggleSidebar: toggleSidebar,
    onToggleInspector: toggleInspector,
    onAdjustZoom: store.adjustZoom,
    onResetZoom: store.resetZoom,
    onResetToHome: store.resetToHome,
    onInterruptTurn: store.interruptTurn,
    onSwitchPreviousSession: store.switchToPreviousSession,
    onNavigateSessionHistory: store.navigateSessionHistory,
  });

  useEffect(() => {
    window.dispatchEvent(new Event('modex:close-popovers'));
  }, [
    paletteOpen,
    promptJumpOpen,
    projectModalOpen,
    orchModalOpen,
    settingsOpen,
    takeoverConfirmOpen,
    activeFileTarget,
    store.prefs.sidebarOpen,
    store.prefs.inspectorOpen,
    store.prefs.terminalOpen,
    previewCtrl.previewOpen,
  ]);

  useEffect(() => {
    const activeClient = store.client;
    if (!activeClient || !store.hubStatus.connected || desktopUpdateCheckedClientRef.current === activeClient) return;
    let cancelled = false;
    const manualSeq = desktopUpdateManualSeqRef.current;
    void activeClient
      .checkDesktopUpdate()
      .then((res) => {
        if (cancelled) return;
        desktopUpdateCheckedClientRef.current = activeClient;
        if (desktopUpdateManualSeqRef.current === manualSeq) {
          setDesktopUpdate(res);
        }
      })
      .catch(() => {
        if (!cancelled) desktopUpdateCheckedClientRef.current = activeClient;
      });
    return () => {
      cancelled = true;
    };
  }, [store.client, store.hubStatus.connected]);

  useEffect(() => {
    return subscribeDeepLinks((uri) => {
      if (isNewChatDeepLink(uri)) {
        setPaletteOpen(false);
        setPromptJumpOpen(false);
        setProjectModalOpen(false);
        setOrchModalOpen(false);
        setSettingsOpen(false);
        setTakeoverConfirmOpen(false);
        closeTranscriptSearch();
        storeRef.current.resetToHome();
        return;
      }
      if (/^modex:\/\/pair\b/i.test(uri)) {
        setIncomingPairUri(uri);
        setSettingsTab('hosts');
        setSettingsOpen(true);
        return;
      }
      const target = parseNotificationOpenUri(uri);
      if (target) {
        void storeRef.current.openNotificationTarget(target);
      }
    });
  }, []);

  const showOfflineBanner = Boolean(store.bridgeError) || !store.hubStatus.connected;

  const handleCloudHostConnected = useCallback(
    (res: { host_id: string; host_name: string; host_transport: string }) =>
      store.applyExternalHostSwitch(res.host_id, res.host_name, res.host_transport),
    [store.applyExternalHostSwitch],
  );
  const handleCloudStateChanged = useCallback(
    async (nextActiveId?: string) => {
      if (nextActiveId === 'local') {
        await store.applyExternalHostSwitch('local', 'This computer', 'local');
        return;
      }
      await store.refreshHosts();
    },
    [store.applyExternalHostSwitch, store.refreshHosts],
  );

  const sidebarEl = store.prefs.sidebarOpen ? (
    <Sidebar
      t={store.t}
      client={store.client}
      agents={store.agents}
      projects={store.projects}
      sessions={store.sessions}
      runningThreadIds={store.runningThreadIds}
      unreadThreadIds={store.unreadThreadIds}
      pinnedThreadIds={store.prefs.pinnedThreads}
      orchestratorRuns={store.orchestratorRuns}
      orchestratorSupported={store.orchestratorSupported}
      loading={store.loadingCatalogue}
      position={store.prefs.sidebarPosition}
      activeThreadId={store.activeThreadId}
      activeOrchRunId={store.activeOrchRunId}
      showArchived={store.showArchived}
      expandedProjects={store.prefs.expandedProjects}
      hostname={store.hostname}
      versionStr={store.versionStr}
      desktopUpdateVersion={desktopUpdate?.update_available ? desktopUpdate.latest_version : undefined}
      onOpenDesktopUpdate={() => openSettingsModal('host')}
      onSetShowArchived={store.setShowArchived}
      onToggleProject={store.toggleProjectExpanded}
      onTogglePinThread={store.togglePinThread}
      onPrunePinnedThreads={store.prunePinnedThreads}
      onRemoveExpandedProject={store.removeExpandedProject}
      onMarkAllRead={store.markAllRead}
      onNewChat={() => store.resetToHome()}
      onNewProject={() => setProjectModalOpen(true)}
      onSelectSession={(s) => void store.openThread(s.id, { agent: s.agent, workspace: s.workspace })}
      onSelectOrchestratorRun={(runId) => void store.openOrchestratorRun(runId)}
      onDeleteOrchestratorRun={(runId) => store.deleteOrchestratorRun(runId)}
      onNewOrchestratorRun={() => setOrchModalOpen(true)}
      onTakeoverSession={(s) => store.takeoverThread(s.id, { agent: s.agent, workspace: s.workspace })}
      onRefresh={() => void store.refreshAll()}
      onToast={store.pushToast}
    />
  ) : null;

  return (
    <div className="mx-shell">
      <TopBar
        t={store.t}
        sidebarOpen={store.prefs.sidebarOpen}
        sidebarPosition={store.prefs.sidebarPosition}
        onToggleSidebar={toggleSidebar}
        inspectorOpen={store.prefs.inspectorOpen}
        onToggleInspector={toggleInspector}
        previewSupported={store.previewSupported}
        previewOpen={previewCtrl.previewOpen}
        previewPort={previewCtrl.livePreview?.target.port ?? null}
        onTogglePreview={() => previewCtrl.setPreviewOpen((v) => !v)}
        terminalOpen={store.prefs.terminalOpen}
        onToggleTerminal={toggleTerminal}
        activeThreadId={store.activeThreadId}
        activeOrchRun={activeOrchRun}
        sessionTitle={activeSession?.title ?? ''}
        activeAgent={effectiveAgent}
        workspacePath={effectiveWorkspace}
        showUsage={store.prefs.showTopbarUsage}
        showWorkspacePath={store.prefs.showTopbarPath}
        paletteShortcut={store.prefs.keybindings.palette}
        inspectorShortcut={store.prefs.keybindings.toggle_inspector}
        terminalShortcut={store.prefs.keybindings.toggle_terminal}
        previewShortcut={store.prefs.keybindings.toggle_preview}
        usage={store.usage}
        loadingUsage={store.loadingUsage}
        onRefreshUsage={() => void store.refreshUsage()}
        subagents={store.subagents}
        onOpenSubagents={() => store.setPrefs((p) => ({ ...p, inspectorOpen: true, inspectorTab: 'session' }))}
        hasMessages={store.messages.length > 0}
        transcriptSearchOpen={transcriptSearchOpen}
        promptJumpOpen={promptJumpOpen}
        onOpenTranscriptSearch={openTranscriptSearch}
        onOpenPromptJump={openPromptJump}
        onExportTranscript={handleExportTranscript}
        hubStatus={store.hubStatus}
        hosts={store.hosts}
        activeHostId={store.activeHostId}
        activeHostName={store.activeHostName}
        activeHostTransport={store.activeHostTransport}
        switchingHost={store.switchingHost}
        onSelectHost={(id) => void store.connectHost(id)}
        onManageHosts={() => openSettingsModal('hosts')}
        onRetryHub={() => void store.retryHostConnection()}
        onOpenPalette={() => setPaletteOpen(true)}
        onOpenSettings={() => openSettingsModal('appearance')}
      />

      <div className="mx-workspace-body" ref={bodyWrapRef}>
        {store.prefs.sidebarPosition === 'left' && sidebarEl}

        <main
          className="mx-main-col"
          style={
            (previewCtrl.previewOpen && previewCtrl.previewMaximized) || (activeFileTarget && fileViewerMaximized)
              ? { display: 'none' }
              : undefined
          }
        >
          <div className="mx-chat-stage">
            {showOfflineBanner && (
              store.activeHostId === 'local' &&
              !store.bridgeError &&
              (store.hubStatus.local_host_starting || store.startingLocalHost) ? (
                <div
                  style={{
                    padding: '7px 14px',
                    background: 'var(--mx-mantle)',
                    borderBottom: '1px solid var(--mx-accent)',
                    color: 'var(--mx-text)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 10,
                    fontSize: 12.5,
                  }}
                  role="status"
                >
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
                    <Loader2 size={14} className="mx-spin" style={{ color: 'var(--mx-accent)' }} />
                    <span>{store.t.localHostStarting}</span>
                  </span>
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={() => openSettingsModal('hosts')}>
                    <span>{store.t.switchHost}</span>
                  </button>
                </div>
              ) : (
                <div
                  style={{
                    padding: '7px 14px',
                    background: 'var(--mx-error-container)',
                    borderBottom: '1px solid var(--mx-danger)',
                    color: 'var(--mx-danger)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 10,
                    fontSize: 12.5,
                  }}
                  role="status"
                >
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                    <WifiOff size={14} style={{ flexShrink: 0 }} />
                    <span>
                      {store.bridgeError || store.hubStatus.local_host_error || store.hubStatus.error || store.t.hostOfflineBanner}
                    </span>
                  </span>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                    {store.activeHostId === 'local' && store.hubStatus.local_host_available && !store.bridgeError && (
                      <button
                        type="button"
                        className="mx-btn mx-btn-sm mx-btn-primary"
                        disabled={store.startingLocalHost}
                        onClick={() => void store.startLocalHost()}
                      >
                        <span>{store.startingLocalHost ? store.t.startingLocalHost : store.t.startLocalHost}</span>
                      </button>
                    )}
                    <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={() => openSettingsModal('hosts')}>
                      <span>{store.t.switchHost}</span>
                    </button>
                    <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" onClick={() => void store.retryHostConnection()}>
                      <ChatGlyph name="refresh" size={12} />
                      <span>{store.t.retry}</span>
                    </button>
                  </div>
                </div>
              )
            )}

            {store.takeoverPrompt && (
              <div
                style={{
                  padding: '8px 14px',
                  background: 'var(--mx-mantle)',
                  borderBottom: '1px solid var(--mx-warning)',
                  color: 'var(--mx-warning)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: 10,
                  fontSize: 12.5,
                }}
                role="status"
              >
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                  <ShieldAlert size={14} style={{ flexShrink: 0 }} />
                  <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {store.t.takeoverBannerTitle}
                  </span>
                </span>
                <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-primary"
                    disabled={takeoverBusy}
                    onClick={() => setTakeoverConfirmOpen(true)}
                  >
                    <span>{store.t.takeoverAction}</span>
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon"
                    style={{ width: 24, height: 24 }}
                    onClick={() => store.dismissTakeoverPrompt()}
                    aria-label={store.t.close}
                  >
                    <ChatGlyph name="close" size={13} />
                  </button>
                </div>
              </div>
            )}

            {store.activeOrchRunId ? (
              <Suspense fallback={<PaneSuspenseFallback />}>
                <OrchestratorView
                  t={store.t}
                  client={store.client}
                  run={activeOrchRun}
                  loading={store.loadingOrchRun}
                  actionBusy={store.orchActionBusy}
                  connected={store.hubStatus.connected}
                  decisions={store.decisions}
                  previewSupported={store.previewSupported}
                  transparentComposer={store.prefs.transparentComposer}
                  sendOnEnter={store.prefs.sendOnEnter}
                  onRefresh={() =>
                    store.activeOrchRunId
                      ? void store.openOrchestratorRun(store.activeOrchRunId)
                      : void store.refreshOrchestratorRuns()
                  }
                  onOpenRoles={() => {
                    setOrchInspectorSubTab('roles');
                    setOrchInspectorNonce((n) => n + 1);
                    store.setPrefs((p) => ({ ...p, inspectorOpen: true, inspectorTab: 'orch' }));
                  }}
                  onOpenPreview={store.previewSupported ? () => previewCtrl.setPreviewOpen(true) : undefined}
                  onOpenReference={
                    store.previewSupported
                      ? () => {
                          setPreviewModeReq((cur) => ({ mode: 'reference', nonce: (cur?.nonce ?? 0) + 1 }));
                          previewCtrl.setPreviewOpen(true);
                        }
                      : undefined
                  }
                  onOpenGit={() => store.setPrefs((p) => ({ ...p, inspectorOpen: true, inspectorTab: 'git' }))}
                  onOpenCheckpoints={() => store.setPrefs((p) => ({ ...p, inspectorOpen: true, inspectorTab: 'checkpoints' }))}
                  onBackToSourceChat={(threadId) => {
                    const srcSess = store.allSessions.find((s) => s.id === threadId);
                    void store.openThread(threadId, {
                      agent: srcSess?.agent || activeOrchRun?.sourceAgent || activeOrchRun?.brief?.sourceAgent,
                      workspace: srcSess?.workspace || activeOrchRun?.workspace,
                    });
                  }}
                  onOpenStepThread={(threadId, agent, ws) => void store.openThread(threadId, { agent, workspace: ws })}
                  onOpenPreviewLink={store.previewSupported ? previewCtrl.handleOpenPreviewLink : undefined}
                  onOpenFileLink={handleOpenFileLink}
                  onApproveGate={(action, feedback) =>
                    store.approveOrchestratorGate(store.activeOrchRunId, action, feedback)
                  }
                  onCancelRun={() => store.cancelOrchestratorRun(store.activeOrchRunId)}
                  onRetryRun={() => store.retryOrchestratorRun(store.activeOrchRunId)}
                  onSendFollowUp={(msg, replan) =>
                    store.sendOrchestratorFollowUp(store.activeOrchRunId, msg, replan)
                  }
                  onCleanupWorktree={() => store.cleanupOrchestratorWorktree(store.activeOrchRunId)}
                  onDeleteRun={() => store.deleteOrchestratorRun(store.activeOrchRunId)}
                  onDecisionResolved={store.dismissDecision}
                  onToast={store.pushToast}
                />
              </Suspense>
            ) : (
              <>
                {store.activeThreadId ? (
                  <ChatTranscript
                    t={store.t}
                    threadId={store.activeThreadId}
                    messages={store.messages}
                    loadingThread={store.loadingThread}
                    loadingOlder={store.loadingOlder}
                    historyCursor={store.historyCursor}
                    detail={store.prefs.detail}
                    connected={store.hubStatus.connected}
                    activeTurnMessageIds={activeTurnState.activeMessageIds}
                    isTurnBusy={Boolean(store.activeTurnId) || store.pendingTurn}
                    activeTurnId={store.activeTurnId}
                    turnStartedAt={store.turnStartedAt}
                    stoppingTurn={store.stoppingTurn}
                    activeTurnTools={activeTurnState.activeTools}
                    activeTurnLiveTitle={activeTurnState.liveTitle}
                    matchingMessageIds={matchingMessageIds}
                    activeSearchMessageId={activeSearchMessageId}
                    searchQuery={transcriptSearchOpen ? transcriptSearchQuery : ''}
                    searchJumpNonce={transcriptSearchJumpNonce}
                    jumpTargetMessageId={promptJumpTarget?.messageId ?? ''}
                    jumpTargetNonce={promptJumpTarget?.nonce ?? 0}
                    topOverlay={
                      transcriptSearchOpen ? (
                        <Suspense fallback={null}>
                          <TranscriptSearchBar
                            t={store.t}
                            open={transcriptSearchOpen}
                            query={transcriptSearchQuery}
                            matchCount={searchMatches.length}
                            activeMatchIndex={safeSearchIdx}
                            focusNonce={transcriptSearchFocusNonce}
                            hasOlderHistory={Boolean(store.historyCursor)}
                            loadingOlder={store.loadingOlder}
                            onSearchOlder={() => void runSearchOlderBatch(transcriptSearchQuery, 4)}
                            onChangeQuery={handleSearchQueryChange}
                            onNext={() => stepTranscriptSearch(1)}
                            onPrev={() => stepTranscriptSearch(-1)}
                            onClose={closeTranscriptSearch}
                          />
                        </Suspense>
                      ) : null
                    }
                    client={store.client}
                    onLoadOlder={handleLoadOlder}
                    onPreviewImage={handlePreviewImage}
                    onOpenAttachment={handleOpenAttachment}
                    onOpenPreviewLink={store.previewSupported ? previewCtrl.handleOpenPreviewLink : undefined}
                    onOpenFileLink={handleOpenFileLink}
                    onEditAndResend={handleEditAndResend}
                    onForkFromMessage={handleForkFromMessage}
                    onToast={store.pushToast}
                  />
                ) : (
                  <HomeLaunchView
                    t={store.t}
                    agents={store.agents}
                    projects={store.projects}
                    loading={store.loadingCatalogue}
                    connected={store.hubStatus.connected}
                    homeAgent={store.homeAgent}
                    homeWorkspace={store.homeWorkspace}
                    homeProjectId={store.homeProjectId}
                    homePermissionMode={store.homePermissionMode}
                    defaultWorkspace={store.defaultWorkspace}
                    onSelectAgent={store.setHomeAgent}
                    onSelectProject={store.setHomeProjectId}
                    onChangeWorkspace={store.setHomeWorkspace}
                    onSelectPermissionMode={store.setHomePermissionMode}
                    onNewProject={() => setProjectModalOpen(true)}
                    onManageHosts={() => openSettingsModal('hosts')}
                    onRefreshAgents={() => void store.refreshAll()}
                    refreshingAgents={store.loadingCatalogue}
                    defaultAgent={store.prefs.defaultAgent}
                    onSetDefaultAgent={store.setDefaultAgent}
                  />
                )}

                <DecisionPanel
                  t={store.t}
                  client={store.client}
                  activeThreadId={store.activeThreadId}
                  activeWorkspace={effectiveWorkspace}
                  decisions={store.decisions}
                  pendingPlan={store.pendingPlan}
                  orchestratorSupported={store.orchestratorSupported}
                  onRunPlanWithOrchestrator={(planText) => {
                    const goalText = store.pendingPlan?.text || planText;
                    const ws = effectiveRepoWorkspace;
                    const srcThread = store.activeThreadId;
                    store.clearPendingPlan();
                    void store.startOrchestratorRun({
                      goal: goalText,
                      workspace: ws,
                      sourceThreadId: srcThread,
                      planSummary: planText,
                      skipPlanner: true,
                    });
                  }}
                  onDecisionResolved={store.dismissDecision}
                  onPlanResolved={(nextThreadId) => {
                    store.clearPendingPlan();
                    if (nextThreadId) {
                      void store.openThread(nextThreadId, { agent: store.activeAgent, workspace: effectiveWorkspace });
                    }
                  }}
                  onOpenPreviewLink={store.previewSupported ? previewCtrl.handleOpenPreviewLink : undefined}
                  onOpenFileLink={handleOpenFileLink}
                  onToast={store.pushToast}
                />
              </>
            )}

            <PreviewReturnBanners
              t={store.t}
              previewOpen={previewCtrl.previewOpen}
              previewSupported={store.previewSupported}
              livePreview={previewCtrl.livePreview}
              autoSuggestion={previewCtrl.autoSuggestion}
              onOpenLivePreview={() => previewCtrl.setPreviewOpen(true)}
              onDismissLivePreview={previewCtrl.dismissLivePreview}
              onOpenAutoSuggestion={previewCtrl.openAutoSuggestion}
              onDismissAutoSuggestion={previewCtrl.dismissAutoSuggestion}
            />

            {!store.activeOrchRunId && (
              <Composer
                t={store.t}
                lang={store.prefs.lang}
                client={store.client}
                activeThreadId={store.activeThreadId}
                activeAgent={effectiveAgent}
                agents={store.agents}
                workspace={effectiveWorkspace}
                models={store.models}
                loadingModels={store.loadingModels}
                loadingPermissions={store.loadingPermissions}
                activeModel={effectiveModel}
                activeEffort={effectiveEffort}
                activeMode={effectiveMode}
                availableModes={store.availableModes}
                modeOptions={store.modeOptions}
                thoughtOptions={store.thoughtOptions}
                plannerOption={store.plannerOption}
                executorOption={store.executorOption}
                permissionState={store.permissionState}
                activeTurnId={store.activeTurnId}
                turnStartedAt={store.turnStartedAt}
                pendingTurn={store.pendingTurn}
                stoppingTurn={store.stoppingTurn}
                draftText={store.draftText}
                attachments={store.attachments}
                slashCommands={store.slashCommands}
                snippets={store.snippets}
                transparentComposer={store.prefs.transparentComposer}
                sendOnEnter={store.prefs.sendOnEnter}
                showComposerHints={store.prefs.showComposerHints}
                modeShortcut={store.prefs.keybindings.toggle_mode}
                onChangeDraft={store.setDraftText}
                onChangeAttachments={store.setAttachments}
                onSend={handleSendPrompt}
                queuedFollowUps={store.activeFollowUpQueue?.items ?? []}
                followUpQueuePaused={Boolean(store.activeFollowUpQueue?.paused)}
                onEnqueueFollowUp={store.enqueueFollowUp}
                onRemoveQueuedFollowUp={store.removeQueuedFollowUp}
                onEditQueuedFollowUp={store.editQueuedFollowUp}
                onClearQueuedFollowUps={store.clearQueuedFollowUps}
                onDispatchNextFollowUp={store.dispatchNextFollowUp}
                onInterrupt={() => void store.interruptTurn()}
                onChangeModel={(m) => store.changeModel(m)}
                onChangeEffort={(ef) => store.changeEffort(ef)}
                onChangeModelAndEffort={(m, ef) => store.changeModelAndEffort(m, ef)}
                userDefaultModel={store.prefs.defaultModels[effectiveAgent]?.model}
                userDefaultEffort={store.prefs.defaultModels[effectiveAgent]?.effort}
                onChangeMode={(m) => void store.changeMode(m)}
                onChangeOption={(id, val) => void store.changeOption(id, val)}
                onLoadPermissions={() => void store.loadPermissionProfiles()}
                onChangePermissionProfile={(p) => void store.changePermissionProfile(p)}
                onToggleTerminal={toggleTerminal}
                onToggleInspector={toggleInspector}
                onOpenSettings={() => openSettingsModal('appearance')}
                onOpenSnippets={() => openSettingsModal('snippets')}
                onPreviewImage={handlePreviewImage}
                onOpenAttachment={handleOpenAttachment}
                onToast={store.pushToast}
              />
            )}
          </div>

          {terminalMounted && (
            <Suspense fallback={null}>
              <TerminalDrawer
                key={`terminal:${store.activeHostId}`}
                t={store.t}
                open={store.prefs.terminalOpen}
                client={store.client}
                workspace={effectiveWorkspace}
                palette={store.palette}
                syntax={store.syntax}
                fontSize={Math.max(10, Math.round(store.prefs.terminalFontSize * (store.prefs.zoom / 100)))}
                fontFamily={resolveMonoFontStack(store.prefs.monoFont)}
                onClose={() => store.setPrefs((p) => ({ ...p, terminalOpen: false }))}
                onToast={store.pushToast}
              />
            </Suspense>
          )}
        </main>

        {activeFileTarget && !fileViewerMaximized && (
          <div
            className="mx-preview-splitter"
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize file viewer panel"
            onPointerDown={(e) => {
              const container = bodyWrapRef.current;
              if (!container) return;
              const rect = container.getBoundingClientRect();
              const onMove = (ev: PointerEvent) => {
                if (rect.width <= 0) return;
                const rightW = rect.right - ev.clientX;
                const pct = Math.max(28, Math.min(72, (rightW / rect.width) * 100));
                setFileViewerSplitPct(pct);
              };
              const onUp = () => {
                window.removeEventListener('pointermove', onMove);
                window.removeEventListener('pointerup', onUp);
              };
              e.preventDefault();
              window.addEventListener('pointermove', onMove);
              window.addEventListener('pointerup', onUp);
            }}
          />
        )}

        {activeFileTarget && (
          <Suspense fallback={null}>
            <FileViewerModal
              t={store.t}
              target={activeFileTarget}
              client={store.client}
              variant="pane"
              tabs={fileViewerTabs}
              activeTabIndex={activeFileTabIdx}
              onSelectTab={setActiveFileTabIdx}
              onCloseTab={closeFileViewerTab}
              widthPct={fileViewerSplitPct}
              maximized={fileViewerMaximized}
              onToggleMaximize={() => setFileViewerMaximized((v) => !v)}
              onClose={() => {
                setFileViewerTabs([]);
                setActiveFileTabIdx(0);
                setFileViewerMaximized(false);
              }}
              onInsertMention={handleInsertMention}
              onOpenInEditor={isLocalHost ? handleOpenInEditor : undefined}
            />
          </Suspense>
        )}

        {previewCtrl.previewOpen && !previewCtrl.previewMaximized && (
          <div
            className="mx-preview-splitter"
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize preview panel"
            onPointerDown={(e) => {
              const container = bodyWrapRef.current;
              if (!container) return;
              const rect = container.getBoundingClientRect();
              const onMove = (ev: PointerEvent) => {
                if (rect.width <= 0) return;
                const rightW = rect.right - ev.clientX;
                const pct = Math.max(32, Math.min(68, (rightW / rect.width) * 100));
                previewCtrl.setPreviewSplitPct(pct);
              };
              const onUp = () => {
                window.removeEventListener('pointermove', onMove);
                window.removeEventListener('pointerup', onUp);
              };
              e.preventDefault();
              window.addEventListener('pointermove', onMove);
              window.addEventListener('pointerup', onUp);
            }}
          />
        )}

        {previewMounted && (
          <Suspense fallback={null}>
            <PreviewStudioPane
              key={`preview:${store.activeHostId}`}
              t={store.t}
              lang={store.prefs.lang}
              open={previewCtrl.previewOpen}
              client={store.client}
              connected={store.hubStatus.connected}
              activeThreadId={inspectorThreadId}
              workspace={effectiveWorkspace}
              codeUpdatedNonce={store.previewCodeUpdatedNonce}
              maximized={previewCtrl.previewMaximized}
              widthPct={previewCtrl.previewSplitPct}
              closeSignal={previewCtrl.previewCloseSig}
              openRequest={previewCtrl.previewOpenReq}
              requestedMode={previewModeReq}
              onConsumeOpenRequest={() => previewCtrl.setPreviewOpenReq(null)}
              onToggleMaximize={() => previewCtrl.setPreviewMaximized((v) => !v)}
              onClosePane={() => {
                previewCtrl.setPreviewOpen(false);
                previewCtrl.setPreviewMaximized(false);
              }}
              onTunnelChange={previewCtrl.handleTunnelChange}
              onSendAnnotation={(parts, displayText, att) => {
                if (store.activeOrchRunId) {
                  if (!activeOrchRun || !isOrchestratorRunTerminal(activeOrchRun.status)) {
                    store.pushToast(
                      !activeOrchRun
                        ? 'Orchestrator run is still loading…'
                        : 'Wait for Orchestrator run to finish or switch to a chat',
                      true,
                    );
                    return Promise.resolve(false);
                  }
                  return store.sendOrchestratorFollowUp(activeOrchRun.id, '', false, parts);
                }
                return store.sendStructuredParts({ parts, displayText, attachments: [att] });
              }}
              onSendQuickPrompt={(prompt) => {
                if (store.activeOrchRunId) {
                  if (!activeOrchRun || !isOrchestratorRunTerminal(activeOrchRun.status)) {
                    store.pushToast(
                      !activeOrchRun
                        ? 'Orchestrator run is still loading…'
                        : 'Wait for Orchestrator run to finish or switch to a chat',
                      true,
                    );
                    return Promise.resolve(false);
                  }
                  return store.sendOrchestratorFollowUp(activeOrchRun.id, prompt, false);
                }
                return store.sendQuickPrompt(prompt);
              }}
              onToast={store.pushToast}
            />
          </Suspense>
        )}

        {store.prefs.inspectorOpen && (
          <Suspense fallback={null}>
            <InspectorPane
              key={`inspector:${store.activeHostId}`}
              t={store.t}
              tab={store.prefs.inspectorTab}
              onChangeTab={(inspectorTab) => store.setPrefs((p) => ({ ...p, inspectorTab }))}
              onClose={() => store.setPrefs((p) => ({ ...p, inspectorOpen: false }))}
              client={store.client}
              connected={store.hubStatus.connected}
              activeThreadId={inspectorThreadId}
              activeAgent={effectiveAgent}
              activeWorkspace={effectiveWorkspace}
              repoWorkspace={effectiveRepoWorkspace}
              homeWorkspace={store.homeWorkspace}
              activeModel={effectiveModel}
              activeEffort={effectiveEffort}
              activeMode={effectiveMode}
              permissionState={store.permissionState}
              agents={store.agents}
              subagents={store.subagents}
              usage={store.usage}
              loadingUsage={store.loadingUsage}
              goal={store.goal}
              activeOrchRunId={store.activeOrchRunId}
              orchInitialSubTab={orchInspectorSubTab}
              orchSubTabNonce={orchInspectorNonce}
              onOpenOrchRun={(runId) => void store.openOrchestratorRun(runId)}
              onOpenFile={handleOpenWorkspaceFile}
              onInsertMention={handleInsertMention}
              onOpenInEditor={isLocalHost ? handleOpenInEditor : undefined}
              onGoalChanged={store.setGoal}
              onToast={store.pushToast}
            />
          </Suspense>
        )}

        {store.prefs.sidebarPosition === 'right' && sidebarEl}
      </div>

      {paletteOpen && (
        <Suspense fallback={null}>
          <CommandPalette
            t={store.t}
            open={paletteOpen}
            agents={store.agents}
            sessions={store.sessions}
            orchestratorRuns={store.orchestratorRuns}
            snippets={store.snippets}
            unreadCount={store.unreadThreadIds?.size ?? 0}
            keybindings={store.prefs.keybindings}
            onClose={() => setPaletteOpen(false)}
            onNewChat={(agentId) => {
              store.resetToHome();
              if (agentId) store.setHomeAgent(agentId);
            }}
            onNewProject={() => setProjectModalOpen(true)}
            onNewOrchestratorRun={store.orchestratorSupported ? () => setOrchModalOpen(true) : undefined}
            onSelectSession={(s) => void store.openThread(s.id, { agent: s.agent, workspace: s.workspace })}
            onSelectOrchestratorRun={(runId) => void store.openOrchestratorRun(runId)}
            onInsertSnippet={(s) => {
              store.setDraftText(expandSnippet(s.body, ''));
              store.pushToast(`${store.t.snippetInsertedToast}: /${s.name}`);
            }}
            onMarkAllRead={store.markAllRead}
            onTogglePreview={store.previewSupported ? () => previewCtrl.setPreviewOpen((v) => !v) : undefined}
            onOpenFiles={() => store.setPrefs((p) => ({ ...p, inspectorOpen: true, inspectorTab: 'files' }))}
            onToggleTerminal={toggleTerminal}
            onCycleMode={cycleModeList.length > 0 ? cycleMode : undefined}
            onToggleThemeMode={() =>
              store.setPrefs((p) => ({
                ...p,
                themeMode: p.themeMode === 'light' ? 'dark' : 'light',
              }))
            }
            onOpenSettings={(tab) => openSettingsModal(tab ?? 'appearance')}
          />
        </Suspense>
      )}

      {promptJumpOpen && (
        <Suspense fallback={null}>
          <PromptJumpModal
            t={store.t}
            open={promptJumpOpen}
            messages={store.messages}
            hasOlderHistory={Boolean(store.historyCursor)}
            loadingOlder={store.loadingOlder}
            onLoadOlder={handleLoadOlder}
            onSelectPrompt={handlePromptJumpSelect}
            onClose={() => setPromptJumpOpen(false)}
          />
        </Suspense>
      )}

      {projectModalOpen && (
        <Suspense fallback={null}>
          <ProjectModal
            t={store.t}
            open={projectModalOpen}
            client={store.client}
            defaultWorkspace={store.defaultWorkspace}
            onClose={() => setProjectModalOpen(false)}
            onCreated={() => void store.refreshAll()}
            onToast={store.pushToast}
          />
        </Suspense>
      )}

      {orchModalOpen && (
        <Suspense fallback={null}>
          <NewOrchestratorModal
            t={store.t}
            open={orchModalOpen}
            projects={store.projects}
            defaultWorkspace={effectiveRepoWorkspace}
            busy={store.orchActionBusy}
            onClose={() => setOrchModalOpen(false)}
            onStart={(opts) => store.startOrchestratorRun(opts)}
          />
        </Suspense>
      )}

      {settingsOpen && (
        <Suspense fallback={null}>
          <SettingsModal
            t={store.t}
            open={settingsOpen}
            initialTab={settingsTab}
            workspace={effectiveRepoWorkspace}
            client={store.client}
            hosts={store.hosts}
            activeHostId={store.activeHostId}
            loadingHosts={store.loadingHosts}
            switchingHost={store.switchingHost}
            onConnectHost={store.connectHost}
            onCloudHostConnected={handleCloudHostConnected}
            onCloudStateChanged={handleCloudStateChanged}
            onSaveHost={store.saveHost}
            onDeleteHost={store.deleteHost}
            onTestHost={store.testHost}
            onParsePairUri={store.parsePairUri}
            onDiscoverRelayHosts={store.discoverRelayHosts}
            incomingPairUri={incomingPairUri}
            onConsumeIncomingPairUri={() => setIncomingPairUri('')}
            themeMode={store.prefs.themeMode}
            darkThemeId={store.prefs.darkThemeId}
            lightThemeId={store.prefs.lightThemeId}
            accentId={store.prefs.accentId}
            lang={store.prefs.lang}
            configDir={store.configDir}
            notifications={store.prefs.notifications}
            prefs={store.prefs}
            onUpdatePrefs={store.setPrefs}
            onResetDesktopConfig={store.resetDesktopConfig}
            onChangeThemeMode={(themeMode) => store.setPrefs((p) => ({ ...p, themeMode }))}
            onSelectTheme={(id, isDark) =>
              store.setPrefs((p) =>
                isDark ? { ...p, darkThemeId: id, themeMode: p.themeMode === 'light' ? 'dark' : p.themeMode } : { ...p, lightThemeId: id, themeMode: p.themeMode === 'dark' ? 'light' : p.themeMode },
              )
            }
            onSelectAccent={(accentId) => store.setPrefs((p) => ({ ...p, accentId }))}
            onChangeLang={(lang) => store.setPrefs((p) => ({ ...p, lang }))}
            onChangeNotifications={(notifications) => store.setPrefs((p) => ({ ...p, notifications }))}
            onSendTestNotification={() => void store.sendTestNotification()}
            onPreviewNotificationSound={() => void store.previewNotificationSound()}
            onSelectCustomSoundPath={(path) => store.selectCustomSoundPath(path)}
            onUploadNotificationSound={(file) => store.uploadNotificationSound(file)}
            onAccountsChanged={() => void store.refreshAll()}
            snippets={store.snippets}
            loadingSnippets={store.loadingSnippets}
            onRefreshSnippets={store.refreshSnippets}
            onSaveSnippet={store.saveSnippet}
            onDeleteSnippet={store.deleteSnippet}
            onInsertSnippet={(body, snipName) => {
              store.setDraftText(body);
              store.pushToast(`${store.t.snippetInsertedToast}: /${snipName}`);
            }}
            desktopUpdate={desktopUpdate}
            onDesktopUpdateChecked={(info) => {
              desktopUpdateManualSeqRef.current++;
              setDesktopUpdate(info);
            }}
            onClose={() => setSettingsOpen(false)}
            onToast={store.pushToast}
          />
        </Suspense>
      )}

      <InAppNotificationBanner
        t={store.t}
        items={store.inAppNotifications}
        onOpen={(item) => void store.openInAppNotification(item)}
        onDismiss={store.dismissInAppNotification}
      />

      <ConfirmDialog
        open={takeoverConfirmOpen && Boolean(store.takeoverPrompt)}
        title={store.t.takeoverConfirmTitle}
        message={store.t.takeoverConfirmMessage}
        confirmLabel={store.t.takeoverAction}
        cancelLabel={store.t.cancel}
        busy={takeoverBusy}
        onConfirm={() => {
          const prompt = store.takeoverPrompt;
          if (!prompt) return;
          setTakeoverBusy(true);
          void store
            .takeoverThread(prompt.threadId, { agent: prompt.agent, workspace: prompt.workspace })
            .finally(() => {
              setTakeoverBusy(false);
              setTakeoverConfirmOpen(false);
            });
        }}
        onCancel={() => !takeoverBusy && setTakeoverConfirmOpen(false)}
      />

      <ToastBanner toasts={store.toasts} onDismiss={store.dismissToast} />
    </div>
  );
}
