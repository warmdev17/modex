import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Loader2, Monitor, ShieldAlert, WifiOff } from 'lucide-react';
import { AgentIcon } from './components/icons/BrandIcons';
import { ChatGlyph } from './components/icons/ChatGlyph';
import { TopBar } from './components/TopBar';
import { Sidebar } from './components/Sidebar';
import { HomeLaunchView } from './components/HomeLaunchView';
import { ChatTranscript } from './components/ChatTranscript';
import { AppOverlays } from './components/AppOverlays';
import { Composer } from './components/Composer';
import { PreviewReturnBanners } from './components/PreviewReturnBanners';
import { Skeleton, SkeletonLines } from './components/Skeleton';
import type { AttachmentItem, ChatMessage, DesktopUpdateCheck, FileViewerTarget, PreviewStudioMode } from './lib/types';
import type { GlobalSearchHit } from './lib/globalSearch';
import type { SettingsTab } from './components/SettingsModal';
import { useDesktopShortcuts } from './hooks/useDesktopShortcuts';
import { usePreviewAutoSuggest } from './hooks/usePreviewAutoSuggest';
import { useComputerUse } from './hooks/useComputerUse';
import {
  SILENT_RECONNECT_BANNER_GRACE_MS,
  resolveOfflineBannerMode,
} from './lib/connectionBanner';
import {
  appendPickedElementsBlock,
  isComputerUseToolText,
  resolveLiveBrowserPreview,
  resolveTurnBrowserPreviews,
  type BrowserTab,
} from './lib/computerUse';
import { resolveWorkspaceForFileLink, type ParsedFileLink } from './lib/fileLinks';
import { matchesKeySpec } from './lib/keybindings';
import { ANTIGRAVITY_START_MODES, isOrchestratorRunTerminal } from './lib/parsers';
import { findTranscriptMatches } from './lib/transcriptSearch';
import {
  buildTranscriptFilename,
  downloadTranscriptMarkdown,
  formatTranscriptMarkdown,
} from './lib/transcriptExport';
import { extractActiveTurnState, stabilizeActiveTurnState, type ActiveTurnState } from './lib/turnActivity';
import {
  isNewChatDeepLink,
  parseNotificationOpenUri,
  subscribeDeepLinks,
  subscribeWindowVisibility,
} from './lib/tauriNative';
import { SplitChatPaneHost } from './components/SplitChatPane';
import { SPLIT_RATIO_KEY, clampSplitRatio, loadSplitRatio } from './state/useSecondaryPane';
import { useModexStore } from './state/useModexStore';
import { applySessionBackdropState, resolveMonoFontStack } from './theme/applyTheme';

const appendQuoteInline = (currentDraft: string, quote: string): string => {
  const cleanQuote = quote.trim();
  if (!cleanQuote) return currentDraft;
  const trimmedRight = currentDraft.replace(/\s+$/, '');
  return trimmedRight ? `${trimmedRight}\n\n${cleanQuote}\n\n` : `${cleanQuote}\n\n`;
};

const PreviewStudioPane = lazy(() =>
  import('./components/PreviewStudioPane').then((m) => ({ default: m.PreviewStudioPane })),
);
const EMPTY_BROWSER_TABS: BrowserTab[] = [];

const ComputerViewPane = lazy(() =>
  import('./components/ComputerViewPane').then((m) => ({ default: m.ComputerViewPane })),
);
const FileViewerModal = lazy(() =>
  import('./components/FileViewerModal').then((m) => ({ default: m.FileViewerModal })),
);
const OrchestratorView = lazy(() =>
  import('./components/OrchestratorView').then((m) => ({ default: m.OrchestratorView })),
);
const TerminalDrawer = lazy(() =>
  import('./components/TerminalDrawer').then((m) => ({ default: m.TerminalDrawer })),
);
const InspectorPane = lazy(() =>
  import('./components/InspectorPane').then((m) => ({ default: m.InspectorPane })),
);
const TranscriptSearchBar = lazy(() =>
  import('./components/TranscriptSearchBar').then((m) => ({ default: m.TranscriptSearchBar })),
);
const DecisionPanel = lazy(() =>
  import('./components/DecisionPanel').then((m) => ({ default: m.DecisionPanel })),
);

function PaneSuspenseFallback({ label }: { label: string }) {
  return (
    <div
      style={{
        flex: 1,
        minHeight: 0,
        display: 'flex',
        flexDirection: 'column',
        gap: 14,
        padding: '18px 20px',
      }}
      aria-busy="true"
      aria-label={label}
    >
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, flex: 1, minWidth: 0 }}>
          <Skeleton width={28} height={28} radius={8} />
          <Skeleton width="38%" height={18} radius={6} />
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <Skeleton width={76} height={28} radius="999px" />
          <Skeleton width={28} height={28} circle />
        </div>
      </div>
      <div className="mx-card mx-skeleton-card" style={{ padding: 14, gap: 10 }}>
        <Skeleton width="28%" height={12} />
        <SkeletonLines widths={['92%', '74%', '56%']} height={11} gap={8} />
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        {[0, 1, 2].map((idx) => (
          <div
            key={idx}
            className="mx-card mx-skeleton-card"
            style={{ padding: 12, flexDirection: 'row', alignItems: 'center', gap: 12 }}
          >
            <Skeleton width={24} height={24} circle />
            <div style={{ flex: 1, minWidth: 0 }}>
              <SkeletonLines widths={['44%', '72%']} height={11} gap={6} />
            </div>
            <Skeleton width={58} height={20} radius="999px" />
          </div>
        ))}
      </div>
    </div>
  );
}

function InspectorSuspenseFallback({ label }: { label: string }) {
  return (
    <aside className="mx-inspector" aria-busy="true" aria-label={label}>
      <div className="mx-inspector-head">
        <div className="mx-seg" style={{ flex: 1, alignItems: 'center', gap: 4, padding: 4 }}>
          {[0, 1, 2, 3, 4].map((idx) => (
            <Skeleton key={idx} height={26} radius="999px" style={{ flex: 1 }} />
          ))}
        </div>
        <Skeleton width={28} height={28} circle />
      </div>
      <div className="mx-inspector-body">
        <div className="mx-card mx-skeleton-card" style={{ padding: 12, gap: 10 }}>
          <Skeleton width="36%" height={12} />
          <SkeletonLines widths={['100%', '78%', '54%']} height={11} gap={8} />
        </div>
        <div className="mx-card mx-skeleton-card" style={{ padding: 12, gap: 10 }}>
          <Skeleton width="42%" height={12} />
          <Skeleton width="100%" height={6} radius="999px" />
          <SkeletonLines widths={['66%', '48%']} height={11} gap={7} />
        </div>
        <div className="mx-card mx-skeleton-card" style={{ padding: 12, gap: 10 }}>
          <Skeleton width="32%" height={12} />
          <SkeletonLines widths={['88%', '62%']} height={11} gap={7} />
        </div>
      </div>
    </aside>
  );
}

function TranscriptSearchBarFallback({ label }: { label: string }) {
  return (
    <div className="mx-transcript-search-wrap" aria-busy="true" aria-label={label}>
      <div className="mx-transcript-search-bar">
        <Skeleton width={14} height={14} circle />
        <Skeleton height={16} radius={6} style={{ flex: 1 }} />
        <Skeleton width={24} height={24} circle />
        <Skeleton width={24} height={24} circle />
        <Skeleton width={24} height={24} circle />
      </div>
    </div>
  );
}

export function App() {
  const store = useModexStore();
  const [browserOnline, setBrowserOnline] = useState<boolean>(() =>
    typeof navigator === 'undefined' ? true : navigator.onLine,
  );

  useEffect(() => {
    const handleOnline = () => {
      setBrowserOnline(true);
      if (!storeRef.current.hubStatus.connected && storeRef.current.activeHostId !== 'local') {
        void storeRef.current.retryHostConnection();
      }
    };
    const handleOffline = () => {
      setBrowserOnline(false);
    };
    window.addEventListener('online', handleOnline);
    window.addEventListener('offline', handleOffline);
    return () => {
      window.removeEventListener('online', handleOnline);
      window.removeEventListener('offline', handleOffline);
    };
  }, []);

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

  const chatStageRef = useRef<HTMLDivElement | null>(null);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [globalSearchOpen, setGlobalSearchOpen] = useState(false);
  const [transcriptSearchOpen, setTranscriptSearchOpen] = useState(false);
  const [transcriptSearchQuery, setTranscriptSearchQuery] = useState('');
  const [transcriptSearchIdx, setTranscriptSearchIdx] = useState(0);
  const [transcriptSearchFocusNonce, setTranscriptSearchFocusNonce] = useState(0);
  const [transcriptSearchJumpNonce, setTranscriptSearchJumpNonce] = useState(0);
  const [promptJumpOpen, setPromptJumpOpen] = useState(false);
  const [promptJumpTarget, setPromptJumpTarget] = useState<{ messageId: string; nonce: number } | null>(null);
  const pendingGlobalHitRef = useRef<{ threadId: string; messageId?: string; query: string } | null>(null);
  const [projectModalOpen, setProjectModalOpen] = useState(false);
  const [orchModalOpen, setOrchModalOpen] = useState(false);
  const [orchInspectorSubTab, setOrchInspectorSubTab] = useState<'runs' | 'roles'>('runs');
  const [orchInspectorNonce, setOrchInspectorNonce] = useState(0);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('appearance');
  const [replayOnboarding, setReplayOnboarding] = useState(false);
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
  const [computerOpen, setComputerOpen] = useState(false);
  const [computerSplitPct, setComputerSplitPct] = useState(46);
  const [computerMaximized, setComputerMaximized] = useState(false);
  const computerUse = useComputerUse({
    client: store.client,
    connected: store.hubStatus.connected,
    computerSupported: store.computerSupported,
    activeHostId: store.activeHostId,
    panelOpen: computerOpen,
    subscribeComputerEvents: store.subscribeComputerEvents,
    onToast: store.pushToast,
  });
  const latestComputerAction =
    computerUse.recentActions.length > 0
      ? computerUse.recentActions[computerUse.recentActions.length - 1]
      : null;
  const turnBrowserPreviews = useMemo(
    () =>
      resolveTurnBrowserPreviews(
        store.messages,
        computerUse.recentActions,
        computerUse.status?.browser,
      ),
    [store.messages, computerUse.recentActions, computerUse.status?.browser],
  );
  const activeTurnUsesBrowser = useMemo(() => {
    if (!store.activeTurnId && !store.pendingTurn) return false;
    let lastUserText = '';
    for (let i = store.messages.length - 1; i >= 0; i -= 1) {
      if (store.messages[i].role === 'user') {
        lastUserText = store.messages[i].text ?? '';
        break;
      }
    }
    if (isComputerUseToolText(lastUserText)) return true;
    for (let i = store.messages.length - 1; i >= 0; i -= 1) {
      const m = store.messages[i];
      if (m.role === 'user') break;
      if (m.tools.some((tl) => isComputerUseToolText(tl.title))) return true;
    }
    return false;
  }, [store.activeTurnId, store.pendingTurn, store.messages]);
  const liveBrowserPreview = useMemo(
    () =>
      resolveLiveBrowserPreview(
        computerUse.status,
        computerUse.frame,
        computerUse.recentActions,
        store.turnStartedAt,
        activeTurnUsesBrowser,
      ),
    [computerUse.status, computerUse.frame, computerUse.recentActions, store.turnStartedAt, activeTurnUsesBrowser],
  );
  const handleOpenComputerView = useCallback(() => setComputerOpen(true), []);
  const handleTakeOverComputer = useCallback(() => {
    void computerUse.setTakeover(true);
    setComputerOpen(true);
  }, [computerUse.setTakeover]);
  const handlePanicStopComputer = useCallback(() => {
    const isBrowserOnly = computerUse.status?.browser?.view_source === 'browser' && !computerUse.status?.session;
    void computerUse.panicStop(isBrowserOnly ? false : computerUse.status?.session?.state === 'frozen');
  }, [computerUse.panicStop, computerUse.status?.browser?.view_source, computerUse.status?.session]);
  const bodyWrapRef = useRef<HTMLDivElement | null>(null);
  const splitStageRef = useRef<HTMLDivElement | null>(null);
  const splitterDragCleanupRef = useRef<(() => void) | null>(null);
  const messagesRef = useRef(store.messages);
  messagesRef.current = store.messages;
  const storeRef = useRef(store);
  storeRef.current = store;

  useEffect(() => {
    return () => {
      splitterDragCleanupRef.current?.();
      splitterDragCleanupRef.current = null;
    };
  }, []);

  const startSplitterDrag = useCallback(
    (e: React.PointerEvent, container: HTMLElement | null, onDrag: (ev: PointerEvent, rect: DOMRect) => void) => {
      if (!container) return;
      const rect = container.getBoundingClientRect();
      splitterDragCleanupRef.current?.();
      const onMove = (ev: PointerEvent) => {
        if (rect.width <= 0) return;
        onDrag(ev, rect);
      };
      const cleanup = () => {
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', cleanup);
        window.removeEventListener('pointercancel', cleanup);
        if (splitterDragCleanupRef.current === cleanup) splitterDragCleanupRef.current = null;
      };
      splitterDragCleanupRef.current = cleanup;
      e.preventDefault();
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', cleanup);
      window.addEventListener('pointercancel', cleanup);
    },
    [],
  );

  const [splitOpen, setSplitOpen] = useState(false);
  const [splitRatio, setSplitRatioState] = useState<number>(() => loadSplitRatio());
  const [splitTarget, setSplitTarget] = useState<{ threadId: string; agent?: string; workspace?: string; nonce: number } | null>(null);
  const splitNonceRef = useRef(1);
  const setSplitRatio = useCallback((next: number) => {
    const clamped = clampSplitRatio(next);
    setSplitRatioState(clamped);
    try {
      localStorage.setItem(SPLIT_RATIO_KEY, clamped.toFixed(4));
    } catch {
      // Ignore storage quota/unavailable errors.
    }
  }, []);
  const closeSplitPane = useCallback(() => {
    setSplitOpen(false);
    setSplitTarget(null);
  }, []);
  const openSessionInSplitPane = useCallback((threadId: string, opts?: { agent?: string; workspace?: string }) => {
    setSplitTarget({
      threadId,
      agent: opts?.agent,
      workspace: opts?.workspace,
      nonce: splitNonceRef.current++,
    });
    setSplitOpen(true);
  }, []);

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

  const handleQuoteToComposer = useCallback((quote: string) => {
    storeRef.current.setDraftText((cur) => appendQuoteInline(cur, quote));
    window.requestAnimationFrame(() => {
      const el = document.querySelector<HTMLTextAreaElement>('.mx-composer-textarea, .mx-composer textarea');
      if (el) {
        el.focus();
        el.setSelectionRange(el.value.length, el.value.length);
      }
    });
  }, []);

  const handleAskAgentCommit = useCallback((prompt: string) => {
    storeRef.current.setDraftText((cur) => (cur.trim() ? `${cur.trimEnd()}\n\n${prompt}` : prompt));
    window.requestAnimationFrame(() => {
      const el = document.querySelector<HTMLTextAreaElement>('.mx-composer-textarea, .mx-composer textarea');
      if (el) {
        el.focus();
        el.setSelectionRange(el.value.length, el.value.length);
      }
    });
  }, []);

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

  const pickedElementsRef = useRef(computerUse.pickedElements);
  pickedElementsRef.current = computerUse.pickedElements;
  const browserTabsRef = useRef(computerUse.status?.browser?.tabs ?? EMPTY_BROWSER_TABS);
  browserTabsRef.current = computerUse.status?.browser?.tabs ?? EMPTY_BROWSER_TABS;
  const clearPickedElementsRef = useRef(computerUse.clearPickedElements);
  clearPickedElementsRef.current = computerUse.clearPickedElements;

  const handleSendPrompt = useCallback((text?: string, taggedTabs?: import('./lib/computerUse').BrowserTab[]) => {
    const picked = pickedElementsRef.current;
    if (picked.length === 0) {
      void storeRef.current.sendPrompt(text, undefined, taggedTabs);
      return;
    }
    const baseText = text ?? '';
    const outgoing = appendPickedElementsBlock(baseText, picked);
    const mergedTabs = [...(taggedTabs ?? [])];
    const liveTabs = browserTabsRef.current;
    for (const el of picked) {
      if (!el.tab_id || mergedTabs.some((tb) => tb.id === el.tab_id)) continue;
      const found = liveTabs.find((tb) => tb.id === el.tab_id);
      if (found) mergedTabs.push(found);
    }
    void storeRef.current.sendPrompt(outgoing, undefined, mergedTabs.length > 0 ? mergedTabs : undefined);
    clearPickedElementsRef.current();
  }, []);

  useEffect(() => {
    setFileViewerTabs([]);
    setActiveFileTabIdx(0);
    setFileViewerMaximized(false);
    closeSplitPane();
  }, [closeSplitPane, store.activeHostId]);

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

  useEffect(() => {
    return subscribeWindowVisibility((hidden) => {
      if (hidden) {
        document.documentElement.dataset.windowHidden = 'true';
        storeRef.current.trimCachedMessages();
      } else {
        delete document.documentElement.dataset.windowHidden;
      }
    });
  }, []);

  useEffect(() => {
    return () => {
      delete document.documentElement.dataset.windowHidden;
    };
  }, []);

  const isTurnBusy = Boolean(store.activeTurnId) || store.pendingTurn;
  const activeTurnStateRef = useRef<ActiveTurnState | null>(null);
  const activeTurnState = useMemo(() => {
    const next = stabilizeActiveTurnState(
      activeTurnStateRef.current,
      extractActiveTurnState(store.messages, isTurnBusy),
    );
    activeTurnStateRef.current = next;
    return next;
  }, [store.messages, isTurnBusy]);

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

  const applyGlobalSearchTarget = useCallback((messageId: string | undefined, query: string, msgs: ChatMessage[]) => {
    const trimmed = query.trim();
    if (trimmed) {
      lastTrimmedQueryRef.current = trimmed;
      setTranscriptSearchOpen(true);
      setTranscriptSearchQuery(trimmed);
      const matches = findTranscriptMatches(msgs, trimmed);
      const idx = messageId ? matches.findIndex((m) => m.messageId === messageId) : 0;
      setTranscriptSearchIdx(idx >= 0 ? idx : 0);
      setTranscriptSearchJumpNonce((n) => n + 1);
    }
    if (messageId && msgs.some((m) => m.id === messageId)) {
      setPromptJumpTarget((prev) => ({ messageId, nonce: (prev?.nonce ?? 0) + 1 }));
    }
  }, []);

  const handleSelectGlobalSearchHit = useCallback(
    (hit: GlobalSearchHit, query?: string) => {
      const cleanQuery = hit.source === 'message' ? (query?.trim() ?? '') : '';
      const cur = storeRef.current;
      if (hit.threadId === cur.activeThreadId && !cur.activeOrchRunId) {
        pendingGlobalHitRef.current = null;
        applyGlobalSearchTarget(hit.messageId, cleanQuery, cur.messages);
        return;
      }
      pendingGlobalHitRef.current = { threadId: hit.threadId, messageId: hit.messageId, query: cleanQuery };
      void cur.openThread(hit.threadId, { agent: hit.agent, workspace: hit.workspace });
    },
    [applyGlobalSearchTarget],
  );

  useEffect(() => {
    const pending = pendingGlobalHitRef.current;
    if (!pending) return;
    if (store.activeOrchRunId) {
      pendingGlobalHitRef.current = null;
      return;
    }
    if (store.activeThreadId !== pending.threadId) {
      if (store.activeThreadId) {
        pendingGlobalHitRef.current = null;
      }
      return;
    }
    if (store.loadingThread) return;
    pendingGlobalHitRef.current = null;
    applyGlobalSearchTarget(pending.messageId, pending.query, store.messages);
  }, [applyGlobalSearchTarget, store.activeOrchRunId, store.activeThreadId, store.loadingThread, store.messages]);

  const threadBookmarks = useMemo(
    () => (store.activeThreadId ? store.bookmarks.filter((b) => b.threadId === store.activeThreadId) : []),
    [store.activeThreadId, store.bookmarks],
  );
  const bookmarkedMessageIds = useMemo(
    () => new Set(threadBookmarks.map((b) => b.messageId)),
    [threadBookmarks],
  );

  const handleToggleBookmark = useCallback((msg: ChatMessage) => {
    const cur = storeRef.current;
    if (!cur.activeThreadId || !msg.id) return;
    const sess = cur.allSessions.find((s) => s.id === cur.activeThreadId);
    const saved = cur.toggleMessageBookmark({
      threadId: cur.activeThreadId,
      messageId: msg.id,
      role: msg.role,
      snippet: msg.text,
      threadTitle: sess?.title,
    });
    cur.pushToast(saved ? cur.t.bookmarkAddedToast : cur.t.bookmarkRemovedToast);
  }, []);

  const handleRemoveBookmark = useCallback((threadId: string, messageId: string) => {
    const cur = storeRef.current;
    cur.removeMessageBookmark(threadId, messageId);
    cur.pushToast(cur.t.bookmarkRemovedToast);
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
  const toggleSplitPane = useCallback(() => {
    setSplitOpen((prev) => {
      if (prev) {
        setSplitTarget(null);
        return false;
      }
      setSplitTarget({ threadId: '', nonce: splitNonceRef.current++ });
      return true;
    });
  }, []);
  const splitShortcut = store.prefs.keybindings.toggle_split_pane || 'ctrl+\\';

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (document.body.dataset.mxCapturingShortcut === 'true') return;
      const inTerminal =
        typeof document !== 'undefined' &&
        document.activeElement instanceof Element &&
        Boolean(document.activeElement.closest('.mx-term-drawer, .xterm'));
      if (inTerminal) return;
      const hasDomOverlay = Boolean(
        document.querySelector(
          '.mx-modal-backdrop, .mx-menu-popover, .mx-popup-menu, .mx-popover, .mx-cascade-anchor, .mx-lightbox-backdrop, .mx-mermaid-modal-backdrop, .mx-preview-annotate-overlay',
        ),
      );
      if (
        paletteOpen ||
        globalSearchOpen ||
        promptJumpOpen ||
        projectModalOpen ||
        orchModalOpen ||
        settingsOpen ||
        takeoverConfirmOpen ||
        hasDomOverlay
      ) {
        return;
      }
      if (matchesKeySpec(e, splitShortcut)) {
        e.preventDefault();
        toggleSplitPane();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [
    globalSearchOpen,
    orchModalOpen,
    paletteOpen,
    projectModalOpen,
    promptJumpOpen,
    settingsOpen,
    splitShortcut,
    takeoverConfirmOpen,
    toggleSplitPane,
  ]);

  useEffect(() => {
    applySessionBackdropState({
      sessionKey: store.activeThreadId,
      isPlanMode: effectiveMode === 'plan',
      isWorking: Boolean(store.activeTurnId) || store.pendingTurn,
    });
  }, [effectiveMode, store.activeThreadId, store.activeTurnId, store.pendingTurn]);

  useDesktopShortcuts({
    keybindings: store.prefs.keybindings,
    previewSupported: store.previewSupported,
    paletteOpen,
    globalSearchOpen,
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
    onOpenGlobalSearch: () => setGlobalSearchOpen(true),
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
    globalSearchOpen,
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
        setGlobalSearchOpen(false);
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

  const isClientOfflineForRemote = !browserOnline && store.activeHostId !== 'local';
  const isQuietReconnecting =
    !store.bridgeError &&
    !isClientOfflineForRemote &&
    !store.hubStatus.connected &&
    Boolean(store.hubStatus.reconnecting) &&
    !store.hubStatus.error &&
    !store.hubStatus.local_host_error &&
    !(store.activeHostId === 'local' && (store.hubStatus.local_host_starting || store.startingLocalHost));
  const [silentReconnectTimedOut, setSilentReconnectTimedOut] = useState(false);
  useEffect(() => {
    setSilentReconnectTimedOut(false);
    if (!isQuietReconnecting) return undefined;
    const timer = window.setTimeout(() => {
      setSilentReconnectTimedOut(true);
    }, SILENT_RECONNECT_BANNER_GRACE_MS);
    return () => window.clearTimeout(timer);
  }, [isQuietReconnecting, store.activeHostId]);
  const offlineBannerMode = resolveOfflineBannerMode({
    bridgeError: store.bridgeError,
    isClientOfflineForRemote,
    activeHostId: store.activeHostId,
    hubStatus: store.hubStatus,
    startingLocalHost: store.startingLocalHost,
    silentReconnectTimedOut,
  });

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
      projectsCollapsed={store.prefs.projectsCollapsed}
      hostname={store.hostname}
      versionStr={store.versionStr}
      desktopUpdateVersion={desktopUpdate?.update_available ? desktopUpdate.latest_version : undefined}
      onOpenDesktopUpdate={() => openSettingsModal('host')}
      onSetShowArchived={store.setShowArchived}
      onToggleProject={store.toggleProjectExpanded}
      onToggleProjectsCollapsed={store.toggleProjectsCollapsed}
      onCollapseAllProjects={store.collapseAllProjects}
      onTogglePinThread={store.togglePinThread}
      onPrunePinnedThreads={store.prunePinnedThreads}
      onRemoveExpandedProject={store.removeExpandedProject}
      onMarkAllRead={store.markAllRead}
      onNewChat={() => store.resetToHome()}
      onNewProject={() => setProjectModalOpen(true)}
      onSelectSession={(s) => void store.openThread(s.id, { agent: s.agent, workspace: s.workspace })}
      onOpenInSplitPane={(s) => openSessionInSplitPane(s.id, { agent: s.agent, workspace: s.workspace })}
      onSelectOrchestratorRun={(runId) => void store.openOrchestratorRun(runId)}
      onDeleteOrchestratorRun={(runId) => store.deleteOrchestratorRun(runId)}
      onNewOrchestratorRun={() => setOrchModalOpen(true)}
      onTakeoverSession={(s) => store.takeoverThread(s.id, { agent: s.agent, workspace: s.workspace })}
      onOpenGlobalSearch={() => setGlobalSearchOpen(true)}
      onRefresh={() => void store.refreshAll()}
      onToast={store.pushToast}
    />
  ) : null;

  useEffect(() => {
    const stage = chatStageRef.current;
    if (!stage || typeof ResizeObserver === 'undefined') return;
    const composerEl = stage.querySelector<HTMLElement>('.mx-composer-outer');
    if (!composerEl) {
      stage.style.removeProperty('--mx-composer-height');
      return;
    }
    let lastH = 0;
    const updateHeight = () => {
      const h = Math.ceil(composerEl.getBoundingClientRect().height);
      if (h > 0 && h !== lastH) {
        lastH = h;
        stage.style.setProperty('--mx-composer-height', `${h}px`);
      }
    };
    updateHeight();
    const observer = new ResizeObserver(updateHeight);
    observer.observe(composerEl);
    return () => observer.disconnect();
  }, [store.activeOrchRunId]);

  const hideSplitForMaximize =
    Boolean(previewCtrl.previewOpen && previewCtrl.previewMaximized) ||
    Boolean(activeFileTarget && fileViewerMaximized);

  return (
    <div className="mx-shell">
      <div className="mx-ambient-aura" aria-hidden="true">
        <span className="mx-aura-blob mx-aura-a" />
        <span className="mx-aura-blob mx-aura-b" />
        <span className="mx-aura-blob mx-aura-c" />
        <span className="mx-aura-blob mx-aura-d" />
      </div>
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
        computerSupported={store.computerSupported}
        computerOpen={computerOpen}
        computerState={computerUse.status?.session?.state ?? null}
        computerNeedsTakeover={Boolean(computerUse.takeoverAlert)}
        onToggleComputer={() => setComputerOpen((v) => !v)}
        terminalOpen={store.prefs.terminalOpen}
        onToggleTerminal={toggleTerminal}
        splitPaneOpen={splitOpen}
        splitPaneShortcut={splitShortcut}
        onToggleSplitPane={toggleSplitPane}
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
        threadBookmarks={threadBookmarks}
        onSelectBookmark={handlePromptJumpSelect}
        onRemoveBookmark={handleRemoveBookmark}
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

        <div
          className={`mx-split-stage${splitOpen ? ' is-split' : ''}`}
          ref={splitStageRef}
          style={hideSplitForMaximize ? { display: 'none' } : undefined}
        >
        <main
          className="mx-main-col"
          style={splitOpen ? { flex: `${splitRatio} 1 0%` } : undefined}
        >
          <div className="mx-chat-stage" ref={chatStageRef}>
            {splitOpen && !store.activeOrchRunId && (
              <header className="mx-split-pane-head mx-split-pane-head-primary">
                <div className="mx-split-pane-title-wrap">
                  <span className="mx-split-pane-agent" title={effectiveAgent}>
                    <AgentIcon agent={effectiveAgent} size={14} />
                  </span>
                  <span className="mx-split-pane-primary-title">
                    {activeSession?.title || store.t.newChat}
                  </span>
                  <span className="mx-split-pane-badge">{store.t.splitPanePrimaryBadge}</span>
                </div>
              </header>
            )}
            {offlineBannerMode !== 'none' && (
              offlineBannerMode === 'starting' ? (
                <div
                  className="mx-status-banner starting"
                  style={{
                    padding: '7px 14px',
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
                  className="mx-status-banner offline"
                  style={{
                    padding: '7px 14px',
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
                      {isClientOfflineForRemote
                        ? store.t.clientOfflineBanner
                        : store.bridgeError || store.hubStatus.local_host_error || store.hubStatus.error || store.t.hostOfflineBanner}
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

            {computerUse.takeoverAlert && (
              <div
                className="mx-status-banner warning"
                style={{
                  padding: '8px 14px',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: 10,
                  fontSize: 12.5,
                }}
                role="status"
              >
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                  <Monitor size={14} style={{ flexShrink: 0 }} />
                  <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {store.t.computerTakeoverAlertTitle}: {computerUse.takeoverAlert.reason}
                  </span>
                </span>
                <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-primary"
                    onClick={() => {
                      setComputerOpen(true);
                      computerUse.dismissTakeoverAlert();
                    }}
                  >
                    <span>{store.t.computerTakeoverOpenBtn}</span>
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm"
                    onClick={computerUse.dismissTakeoverAlert}
                  >
                    <span>{store.t.close}</span>
                  </button>
                </div>
              </div>
            )}

            {!computerOpen &&
              !liveBrowserPreview &&
              computerUse.status?.session &&
              computerUse.status.session.state !== 'stopped' &&
              latestComputerAction && (
                <div className="mx-computer-inline-card" role="status">
                  {latestComputerAction.thumbnail_base64 && (
                    <img
                      src={`data:image/jpeg;base64,${latestComputerAction.thumbnail_base64}`}
                      alt={latestComputerAction.summary}
                      className="mx-computer-action-thumb"
                    />
                  )}
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div style={{ fontSize: 11.5, fontWeight: 600 }}>
                      {store.t.computerViewTitle} · {computerUse.status.session.state}
                    </div>
                    <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {latestComputerAction.summary}
                    </div>
                  </div>
                  <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                    <button
                      type="button"
                      className="mx-btn mx-btn-sm mx-btn-primary"
                      onClick={() => setComputerOpen(true)}
                    >
                      <span>{store.t.computerWatching}</span>
                    </button>
                    <button
                      type="button"
                      className="mx-btn mx-btn-sm mx-btn-danger"
                      onClick={() => void computerUse.panicStop(false)}
                    >
                      <span>{store.t.computerPanicStop}</span>
                    </button>
                  </div>
                </div>
              )}

            {store.takeoverPrompt && (
              <div
                className="mx-status-banner warning"
                style={{
                  padding: '8px 14px',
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
              <Suspense fallback={<PaneSuspenseFallback label={store.t.onboardPaneLoading} />}>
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
                    newerHistoryCursor={store.newerHistoryCursor}
                    loadingNewer={store.loadingNewer}
                    onLoadNewer={() => void store.loadNewerHistory()}
                    onReturnToLatest={store.returnToLatestHistory}
                    onLoadTurnActivity={(turnId) => void store.loadTurnActivity(turnId)}
                    detail={store.prefs.detail}
                    connected={store.hubStatus.connected}
                    activeTurnMessageIds={activeTurnState.activeMessageIds}
                    isTurnBusy={Boolean(store.activeTurnId) || store.pendingTurn}
                    activeTurnId={store.activeTurnId}
                    turnStartedAt={store.turnStartedAt}
                    stoppingTurn={store.stoppingTurn}
                    activeTurnTools={activeTurnState.activeTools}
                    activeTurnLiveTitle={activeTurnState.liveTitle}
                    browserPreview={liveBrowserPreview}
                    turnBrowserPreviews={turnBrowserPreviews}
                    onOpenComputerView={handleOpenComputerView}
                    onTakeOverComputer={handleTakeOverComputer}
                    onPanicStopComputer={handlePanicStopComputer}
                    matchingMessageIds={matchingMessageIds}
                    activeSearchMessageId={activeSearchMessageId}
                    searchQuery={transcriptSearchOpen ? transcriptSearchQuery : ''}
                    searchJumpNonce={transcriptSearchJumpNonce}
                    jumpTargetMessageId={promptJumpTarget?.messageId ?? ''}
                    jumpTargetNonce={promptJumpTarget?.nonce ?? 0}
                    topOverlay={
                      transcriptSearchOpen ? (
                        <Suspense fallback={<TranscriptSearchBarFallback label={store.t.transcriptSearchLabel} />}>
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
                    bookmarkedMessageIds={bookmarkedMessageIds}
                    onToggleBookmark={handleToggleBookmark}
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

                {(store.decisions.length > 0 || store.pendingPlan) && (
                  <Suspense fallback={null}>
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
                  </Suspense>
                )}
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
                activeBranch={store.activeBranch}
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
                browserTabs={computerUse.status?.browser?.tabs ?? EMPTY_BROWSER_TABS}
                pickedElements={computerUse.pickedElements}
                onRemovePickedElement={computerUse.removePickedElement}
                snippets={store.snippets}
                pinnedSnippetNames={store.pinnedSnippetNames}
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
                onToggleFollowUpQueuePaused={store.toggleFollowUpPaused}
                onRemoveQueuedFollowUp={store.removeQueuedFollowUp}
                onMoveQueuedFollowUp={store.moveQueuedFollowUp}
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

        {splitOpen && (
            <>
              <div
                className="mx-split-splitter"
                role="separator"
                tabIndex={0}
                aria-orientation="vertical"
                aria-label={store.t.resizeSplitPane}
                aria-valuemin={30}
                aria-valuemax={70}
                aria-valuenow={Math.round(splitRatio * 100)}
                onDoubleClick={() => setSplitRatio(0.5)}
                onKeyDown={(e) => {
                  if (e.key === 'ArrowLeft') {
                    e.preventDefault();
                    setSplitRatio(splitRatio - 0.05);
                  } else if (e.key === 'ArrowRight') {
                    e.preventDefault();
                    setSplitRatio(splitRatio + 0.05);
                  } else if (e.key === 'Home') {
                    e.preventDefault();
                    setSplitRatio(0.5);
                  }
                }}
                onPointerDown={(e) =>
                  startSplitterDrag(e, splitStageRef.current, (ev, rect) =>
                    setSplitRatio((ev.clientX - rect.left) / rect.width),
                  )
                }
              />
              <SplitChatPaneHost
                  key={`split:${store.activeHostId}`}
                  t={store.t}
                  client={store.client}
                  connected={store.hubStatus.connected}
                  compactHistory={store.compactHistorySupported}
                  detail={store.prefs.detail}
                  agents={store.agents}
                  sessions={store.allSessions}
                  primaryThreadId={store.activeThreadId}
                  primaryAgent={store.activeAgent}
                  primaryWorkspace={store.activeWorkspace}
                  requestedTarget={splitTarget}
                  sendOnEnter={store.prefs.sendOnEnter}
                  transparentComposer={store.prefs.transparentComposer}
                  widthStyle={{ flex: `${1 - splitRatio} 1 0%` }}
                  onOpenPrimary={(id, opts) => store.openThread(id, opts)}
                  onClose={closeSplitPane}
                  onPreviewImage={handlePreviewImage}
                  onOpenAttachment={handleOpenAttachment}
                  onOpenPreviewLink={store.previewSupported ? previewCtrl.handleOpenPreviewLink : undefined}
                  onOpenFileLink={handleOpenFileLink}
                  onToast={store.pushToast}
                />
            </>
          )}
        </div>

        {activeFileTarget && !fileViewerMaximized && (
          <div
            className="mx-preview-splitter"
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize file viewer panel"
            onPointerDown={(e) =>
              startSplitterDrag(e, bodyWrapRef.current, (ev, rect) =>
                setFileViewerSplitPct(Math.max(28, Math.min(72, ((rect.right - ev.clientX) / rect.width) * 100))),
              )
            }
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
              onQuoteToComposer={handleQuoteToComposer}
            />
          </Suspense>
        )}

        {previewCtrl.previewOpen && !previewCtrl.previewMaximized && (
          <div
            className="mx-preview-splitter"
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize preview panel"
            onPointerDown={(e) =>
              startSplitterDrag(e, bodyWrapRef.current, (ev, rect) =>
                previewCtrl.setPreviewSplitPct(
                  Math.max(32, Math.min(68, ((rect.right - ev.clientX) / rect.width) * 100)),
                ),
              )
            }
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

        {computerOpen && !computerMaximized && (
          <div
            className="mx-preview-splitter"
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize computer view panel"
            onPointerDown={(e) =>
              startSplitterDrag(e, bodyWrapRef.current, (ev, rect) =>
                setComputerSplitPct(Math.max(32, Math.min(72, ((rect.right - ev.clientX) / rect.width) * 100))),
              )
            }
          />
        )}

        {computerOpen && (
          <Suspense fallback={null}>
            <ComputerViewPane
              t={store.t}
              open={computerOpen}
              connected={store.hubStatus.connected}
              widthPct={computerSplitPct}
              maximized={computerMaximized}
              status={computerUse.status}
              frame={computerUse.frame}
              recentActions={computerUse.recentActions}
              busy={computerUse.busy}
              error={computerUse.error}
              browserTakeover={computerUse.browserTakeover}
              pickingElement={computerUse.pickingElement}
              onStartSandbox={computerUse.startSandbox}
              onStopSandbox={computerUse.stopSandbox}
              onLaunchApp={computerUse.launchApp}
              onSetTakeover={computerUse.setTakeover}
              onPanicStop={computerUse.panicStop}
              onSendInput={computerUse.sendInput}
              onClipboardGet={computerUse.clipboardGet}
              onClipboardSet={computerUse.clipboardSet}
              onStartInternalBrowser={computerUse.startInternalBrowser}
              onStopInternalBrowser={computerUse.stopInternalBrowser}
              onOpenBrowserTab={computerUse.openBrowserTab}
              onSelectBrowserTab={computerUse.selectBrowserTab}
              onAttachBrowserTab={computerUse.attachBrowserTab}
              onNavigateBrowserTab={computerUse.navigateBrowserTab}
              onCloseBrowserTab={computerUse.closeBrowserTab}
              onSetViewSource={computerUse.setViewSource}
              onPickElement={computerUse.pickBrowserElement}
              onOpenSettings={() => openSettingsModal('computer')}
              onToggleMaximize={() => setComputerMaximized((v) => !v)}
              onClosePane={() => {
                setComputerOpen(false);
                setComputerMaximized(false);
              }}
            />
          </Suspense>
        )}

        {store.prefs.inspectorOpen && (
          <Suspense fallback={<InspectorSuspenseFallback label={store.t.inspector} />}>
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
              messages={store.messages}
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
              onQuoteToComposer={handleQuoteToComposer}
              onAskAgentCommit={handleAskAgentCommit}
              onGoalChanged={store.setGoal}
              onToast={store.pushToast}
            />
          </Suspense>
        )}

        {store.prefs.sidebarPosition === 'right' && sidebarEl}
      </div>

      <AppOverlays
        store={store}
        paletteOpen={paletteOpen}
        setPaletteOpen={setPaletteOpen}
        globalSearchOpen={globalSearchOpen}
        setGlobalSearchOpen={setGlobalSearchOpen}
        onSelectGlobalSearchHit={handleSelectGlobalSearchHit}
        promptJumpOpen={promptJumpOpen}
        setPromptJumpOpen={setPromptJumpOpen}
        projectModalOpen={projectModalOpen}
        setProjectModalOpen={setProjectModalOpen}
        orchModalOpen={orchModalOpen}
        setOrchModalOpen={setOrchModalOpen}
        settingsOpen={settingsOpen}
        setSettingsOpen={setSettingsOpen}
        settingsTab={settingsTab}
        openSettingsModal={openSettingsModal}
        effectiveRepoWorkspace={effectiveRepoWorkspace}
        incomingPairUri={incomingPairUri}
        onConsumeIncomingPairUri={() => setIncomingPairUri('')}
        onCloudHostConnected={handleCloudHostConnected}
        onCloudStateChanged={handleCloudStateChanged}
        desktopUpdate={desktopUpdate}
        onDesktopUpdateChecked={(info) => {
          desktopUpdateManualSeqRef.current++;
          setDesktopUpdate(info);
        }}
        previewSupported={store.previewSupported}
        onTogglePreview={() => previewCtrl.setPreviewOpen((v) => !v)}
        onOpenComputerView={() => {
          setSettingsOpen(false);
          setComputerOpen(true);
        }}
        onComputerConfigUpdated={() => void computerUse.refreshStatus()}
        onToggleTerminal={toggleTerminal}
        cycleModeListLength={cycleModeList.length}
        onCycleMode={cycleMode}
        onLoadOlder={handleLoadOlder}
        onSelectPromptJump={handlePromptJumpSelect}
        takeoverConfirmOpen={takeoverConfirmOpen}
        setTakeoverConfirmOpen={setTakeoverConfirmOpen}
        takeoverBusy={takeoverBusy}
        setTakeoverBusy={setTakeoverBusy}
        replayOnboarding={replayOnboarding}
        setReplayOnboarding={setReplayOnboarding}
        onReplayOnboarding={() => setReplayOnboarding(true)}
      />
    </div>
  );
}
