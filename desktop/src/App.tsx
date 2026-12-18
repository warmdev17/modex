import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ShieldAlert, WifiOff } from 'lucide-react';
import { ChatGlyph } from './components/icons/ChatGlyph';
import { TopBar } from './components/TopBar';
import { Sidebar } from './components/Sidebar';
import { HomeLaunchView } from './components/HomeLaunchView';
import { ChatTranscript } from './components/ChatTranscript';
import { DecisionPanel } from './components/DecisionPanel';
import { Composer } from './components/Composer';
import { ConfirmDialog } from './components/ConfirmDialog';
import { InspectorPane } from './components/InspectorPane';
import { NewOrchestratorModal } from './components/NewOrchestratorModal';
import { OrchestratorView } from './components/OrchestratorView';
import { PreviewStudioPane, type PreviewOpenRequest } from './components/PreviewStudioPane';
import { TerminalDrawer } from './components/TerminalDrawer';
import { CommandPalette } from './components/CommandPalette';
import { ImageLightbox } from './components/ImageLightbox';
import { ProjectModal } from './components/ProjectModal';
import { InAppNotificationBanner } from './components/InAppNotificationBanner';
import { SettingsModal, type SettingsTab } from './components/SettingsModal';
import { ToastBanner } from './components/ToastBanner';
import { ANTIGRAVITY_START_MODES, isOrchestratorRunTerminal } from './lib/parsers';
import {
  latestAssistantPreviewLinks,
  parsePreviewTargets,
  previewDisplayLabel,
  resolveAutoPreviewSuggestion,
  type PreviewSuggestion,
} from './lib/previewModel';
import { useModexStore } from './state/useModexStore';
import { eventToKeySpec, matchesKeySpec } from './lib/keybindings';
import { resolveMonoFontStack } from './theme/applyTheme';
import type { PreviewTarget, PreviewTunnelSession } from './lib/types';

export function App() {
  const store = useModexStore();
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [projectModalOpen, setProjectModalOpen] = useState(false);
  const [orchModalOpen, setOrchModalOpen] = useState(false);
  const [orchInspectorSubTab, setOrchInspectorSubTab] = useState<'runs' | 'roles'>('runs');
  const [orchInspectorNonce, setOrchInspectorNonce] = useState(0);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('appearance');
  const [takeoverBusy, setTakeoverBusy] = useState(false);
  const [takeoverConfirmOpen, setTakeoverConfirmOpen] = useState(false);
  const [lightbox, setLightbox] = useState<{ src: string; alt: string } | null>(null);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [previewMaximized, setPreviewMaximized] = useState(false);
  const [previewSplitPct, setPreviewSplitPct] = useState(48);
  const [livePreview, setLivePreview] = useState<{ target: PreviewTarget; session: PreviewTunnelSession } | null>(null);
  const [previewOpenReq, setPreviewOpenReq] = useState<PreviewOpenRequest | null>(null);
  const [previewCloseSig, setPreviewCloseSig] = useState(0);
  const [dismissedPreviewPorts, setDismissedPreviewPorts] = useState<Set<number>>(() => new Set());
  const [autoSuggestion, setAutoSuggestion] = useState<PreviewSuggestion | null>(null);
  const bodyWrapRef = useRef<HTMLDivElement | null>(null);
  const messagesRef = useRef(store.messages);
  messagesRef.current = store.messages;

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

  const handlePreviewImage = useCallback((src: string, alt: string) => {
    setLightbox({ src, alt });
  }, []);

  const loadOlderRef = useRef(store.loadOlderHistory);
  loadOlderRef.current = store.loadOlderHistory;
  const handleLoadOlder = useCallback(() => {
    void loadOlderRef.current();
  }, []);

  const handleOpenPreviewLink = useCallback(
    (link: { host: string; port: number; path: string }) => {
      if (!store.previewSupported) return;
      setPreviewOpenReq({
        target: {
          id: `link-${link.host}-${link.port}`,
          url: `http://${link.host === '::1' ? '[::1]' : link.host}:${link.port}`,
          host: link.host,
          port: link.port,
          label: `localhost:${link.port}`,
          source: 'link',
          listening: true,
          workspaceMatch: true,
          process: '',
          workspace: effectiveWorkspace,
        },
        initialPath: link.path,
      });
      setAutoSuggestion(null);
      setPreviewOpen(true);
    },
    [effectiveWorkspace, store.previewSupported],
  );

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
  }, [cycleModeList, effectiveMode, store]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (document.body.dataset.mxCapturingShortcut === 'true') return;

      const hasDomOverlay = Boolean(
        document.querySelector('.mx-modal-backdrop, .mx-menu-popover, .mx-popup-menu, .mx-popover, .mx-cascade-anchor, .mx-lightbox-backdrop, .mx-preview-annotate-overlay'),
      );
      const anyModalOpen = paletteOpen || projectModalOpen || orchModalOpen || settingsOpen || takeoverConfirmOpen || Boolean(lightbox) || hasDomOverlay;

      const inTerminal =
        typeof document !== 'undefined' &&
        document.activeElement instanceof Element &&
        Boolean(document.activeElement.closest('.mx-term-drawer'));

      const kb = store.prefs.keybindings;
      const evSpec = eventToKeySpec(e);
      const boundSpecs = new Set(Object.values(kb));
      const blockingModalOpen = projectModalOpen || orchModalOpen || settingsOpen || takeoverConfirmOpen || Boolean(lightbox);

      if (matchesKeySpec(e, kb.toggle_terminal) && !anyModalOpen) {
        if (inTerminal && (evSpec === 'shift+tab' || evSpec === 'alt+enter')) return;
        e.preventDefault();
        store.setPrefs((p) => ({ ...p, terminalOpen: !p.terminalOpen }));
        return;
      }

      if (inTerminal) return;

      if ((matchesKeySpec(e, kb.palette) || (!boundSpecs.has('ctrl+p') && evSpec === 'ctrl+p')) && !blockingModalOpen) {
        if (!anyModalOpen || paletteOpen) {
          e.preventDefault();
          setPaletteOpen((v) => !v);
          return;
        }
      }

      if (anyModalOpen) return;

      const isAltM = e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && (e.code === 'KeyM' || e.key.toLowerCase() === 'm');
      const isShiftTab = (e.key === 'Tab' || e.key === 'ISO_Left_Tab') && e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey;

      if (
        matchesKeySpec(e, kb.toggle_mode) ||
        (kb.toggle_mode === 'ctrl+m' && ((!boundSpecs.has('alt+m') && isAltM) || (!boundSpecs.has('shift+tab') && isShiftTab)))
      ) {
        if (store.activeOrchRunId) return;
        if (cycleModeList.length > 0) {
          e.preventDefault();
          e.stopPropagation();
          cycleMode();
        }
        return;
      }

      if (matchesKeySpec(e, kb.toggle_sidebar)) {
        e.preventDefault();
        store.setPrefs((p) => ({ ...p, sidebarOpen: !p.sidebarOpen }));
        return;
      }
      if (matchesKeySpec(e, kb.toggle_preview) && store.previewSupported) {
        e.preventDefault();
        setPreviewOpen((v) => !v);
        return;
      }
      if (matchesKeySpec(e, kb.toggle_inspector)) {
        e.preventDefault();
        store.setPrefs((p) => ({ ...p, inspectorOpen: !p.inspectorOpen }));
        return;
      }
      if (matchesKeySpec(e, kb.toggle_detail)) {
        e.preventDefault();
        store.setPrefs((p) => ({ ...p, detail: p.detail === 'tech' ? 'vibe' : 'tech' }));
        return;
      }

      if (matchesKeySpec(e, kb.zoom_in, !boundSpecs.has('ctrl+shift+='))) {
        e.preventDefault();
        store.adjustZoom(10);
        return;
      }
      if (matchesKeySpec(e, kb.zoom_out)) {
        e.preventDefault();
        store.adjustZoom(-10);
        return;
      }
      if (matchesKeySpec(e, kb.zoom_reset)) {
        e.preventDefault();
        store.resetZoom();
        return;
      }

      const mod = e.ctrlKey || e.metaKey;
      if (mod && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'n' && !anyModalOpen) {
        e.preventDefault();
        store.resetToHome();
        return;
      }
      if (e.key === 'Escape' && !anyModalOpen && !e.defaultPrevented && !store.activeOrchRunId && (store.activeTurnId || store.pendingTurn)) {
        e.preventDefault();
        void store.interruptTurn();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [cycleMode, cycleModeList.length, lightbox, orchModalOpen, paletteOpen, projectModalOpen, settingsOpen, store, takeoverConfirmOpen]);

  useEffect(() => {
    window.dispatchEvent(new Event('modex:close-popovers'));
  }, [
    paletteOpen,
    projectModalOpen,
    orchModalOpen,
    settingsOpen,
    takeoverConfirmOpen,
    lightbox,
    store.prefs.sidebarOpen,
    store.prefs.inspectorOpen,
    store.prefs.terminalOpen,
    previewOpen,
  ]);

  const dismissedPreviewPortsRef = useRef(dismissedPreviewPorts);
  dismissedPreviewPortsRef.current = dismissedPreviewPorts;
  const lastProbedTurnNonceRef = useRef(0);

  useEffect(() => {
    setPreviewOpen(false);
    setPreviewMaximized(false);
    setLivePreview(null);
    setPreviewOpenReq(null);
    setAutoSuggestion(null);
    setDismissedPreviewPorts(new Set());
    lastProbedTurnNonceRef.current = store.previewTurnCompletedNonce;
  }, [store.activeHostId]);

  useEffect(() => {
    const nonce = store.previewTurnCompletedNonce;
    if (
      nonce === 0 ||
      nonce <= lastProbedTurnNonceRef.current ||
      !store.previewSupported ||
      !store.hubStatus.connected ||
      !store.client ||
      livePreview
    ) {
      return;
    }
    const c = store.client;
    const threadId = store.activeThreadId;
    const ws = effectiveWorkspace;
    const timer = window.setTimeout(() => {
      lastProbedTurnNonceRef.current = nonce;
      const params: Record<string, unknown> = {};
      if (threadId) params.thread_id = threadId;
      if (ws) params.workspace = ws;
      void c
        .call<Record<string, unknown>>('preview/list', params)
        .then((res) => {
          const parsed = parsePreviewTargets(res);
          const recentLinks = latestAssistantPreviewLinks(messagesRef.current);
          setAutoSuggestion(resolveAutoPreviewSuggestion(parsed, null, dismissedPreviewPortsRef.current, recentLinks));
        })
        .catch(() => undefined);
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [
    effectiveWorkspace,
    livePreview,
    store.activeThreadId,
    store.client,
    store.hubStatus.connected,
    store.previewSupported,
    store.previewTurnCompletedNonce,
  ]);

  const showOfflineBanner = Boolean(store.bridgeError) || !store.hubStatus.connected;

  const sidebarEl = store.prefs.sidebarOpen ? (
    <Sidebar
      t={store.t}
      client={store.client}
      agents={store.agents}
      projects={store.projects}
      sessions={store.sessions}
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
      onSetShowArchived={store.setShowArchived}
      onToggleProject={store.toggleProjectExpanded}
      onNewChat={() => store.resetToHome()}
      onNewProject={() => setProjectModalOpen(true)}
      onSelectSession={(s) => void store.openThread(s.id, { agent: s.agent, workspace: s.workspace })}
      onSelectOrchestratorRun={(runId) => void store.openOrchestratorRun(runId)}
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
        onToggleSidebar={() => store.setPrefs((p) => ({ ...p, sidebarOpen: !p.sidebarOpen }))}
        inspectorOpen={store.prefs.inspectorOpen}
        onToggleInspector={() => store.setPrefs((p) => ({ ...p, inspectorOpen: !p.inspectorOpen }))}
        previewSupported={store.previewSupported}
        previewOpen={previewOpen}
        previewPort={livePreview?.target.port ?? null}
        onTogglePreview={() => setPreviewOpen((v) => !v)}
        terminalOpen={store.prefs.terminalOpen}
        onToggleTerminal={() => store.setPrefs((p) => ({ ...p, terminalOpen: !p.terminalOpen }))}
        detail={store.prefs.detail}
        onChangeDetail={(detail) => store.setPrefs((p) => ({ ...p, detail }))}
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

        <main className="mx-main-col" style={previewOpen && previewMaximized ? { display: 'none' } : undefined}>
          <div className="mx-chat-stage">
            {showOfflineBanner && (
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
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
                  <WifiOff size={14} />
                  <span>{store.bridgeError || store.hubStatus.error || store.t.hostOfflineBanner}</span>
                </span>
                <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" onClick={() => void store.retryHostConnection()}>
                  <ChatGlyph name="refresh" size={12} />
                  <span>Retry</span>
                </button>
              </div>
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
                onOpenPreview={store.previewSupported ? () => setPreviewOpen(true) : undefined}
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
                onOpenPreviewLink={store.previewSupported ? handleOpenPreviewLink : undefined}
                onApproveGate={(action, feedback) =>
                  store.approveOrchestratorGate(store.activeOrchRunId, action, feedback)
                }
                onCancelRun={() => store.cancelOrchestratorRun(store.activeOrchRunId)}
                onRetryRun={() => store.retryOrchestratorRun(store.activeOrchRunId)}
                onSendFollowUp={(msg, replan) =>
                  store.sendOrchestratorFollowUp(store.activeOrchRunId, msg, replan)
                }
                onCleanupWorktree={() => store.cleanupOrchestratorWorktree(store.activeOrchRunId)}
                onDecisionResolved={store.dismissDecision}
                onToast={store.pushToast}
              />
            ) : (
              <>
                {store.activeThreadId ? (
                  <ChatTranscript
                    t={store.t}
                    threadId={store.activeThreadId}
                    messages={store.messages}
                    loadingThread={store.loadingThread}
                    historyCursor={store.historyCursor}
                    detail={store.prefs.detail}
                    client={store.client}
                    onLoadOlder={handleLoadOlder}
                    onPreviewImage={handlePreviewImage}
                    onOpenPreviewLink={store.previewSupported ? handleOpenPreviewLink : undefined}
                  />
                ) : (
                  <HomeLaunchView
                    t={store.t}
                    agents={store.agents}
                    projects={store.projects}
                    loading={store.loadingCatalogue}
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
                  onToast={store.pushToast}
                />
              </>
            )}

            {!previewOpen && livePreview && (
              <div className="mx-preview-return-bar" role="status">
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                  <span className="mx-dot ok" />
                  <span>
                    {store.t.previewReturnBar}{' '}
                    <strong className="mono">:{livePreview.target.port}</strong>
                  </span>
                </span>
                <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-primary"
                    onClick={() => setPreviewOpen(true)}
                  >
                    <ChatGlyph name="preview" size={12} />
                    <span>{store.t.previewOpenAction}</span>
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm"
                    onClick={() => {
                      const p = livePreview.target.port;
                      setDismissedPreviewPorts((prev) => new Set(prev).add(p));
                      setLivePreview(null);
                      setPreviewCloseSig((n) => n + 1);
                      void store.client?.closePreview().catch(() => undefined);
                    }}
                  >
                    {store.t.close}
                  </button>
                </div>
              </div>
            )}

            {!previewOpen && !livePreview && autoSuggestion && store.previewSupported && (
              <div className="mx-preview-return-bar" role="status">
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                  <span className="mx-dot ok" />
                  <span>
                    {store.t.previewOpenBanner}{' '}
                    <strong className="mono">:{autoSuggestion.target.port}</strong> (
                    {previewDisplayLabel(autoSuggestion.target)})
                  </span>
                </span>
                <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-primary"
                    onClick={() => {
                      setPreviewOpenReq({
                        target: autoSuggestion.target,
                        initialPath: autoSuggestion.initialPath,
                      });
                      setAutoSuggestion(null);
                      setPreviewOpen(true);
                    }}
                  >
                    <ChatGlyph name="preview" size={12} />
                    <span>{store.t.previewOpenAction}</span>
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm"
                    onClick={() => {
                      const p = autoSuggestion.target.port;
                      setDismissedPreviewPorts((prev) => new Set(prev).add(p));
                      setAutoSuggestion(null);
                    }}
                  >
                    {store.t.close}
                  </button>
                </div>
              </div>
            )}

            {!store.activeOrchRunId && (
              <Composer
                t={store.t}
                client={store.client}
                activeThreadId={store.activeThreadId}
                activeAgent={effectiveAgent}
                agents={store.agents}
                workspace={effectiveWorkspace}
                models={store.models}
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
                transparentComposer={store.prefs.transparentComposer}
                sendOnEnter={store.prefs.sendOnEnter}
                showComposerHints={store.prefs.showComposerHints}
                modeShortcut={store.prefs.keybindings.toggle_mode}
                onChangeDraft={store.setDraftText}
                onChangeAttachments={store.setAttachments}
                onSend={() => void store.sendPrompt()}
                onInterrupt={() => void store.interruptTurn()}
                onChangeModel={(m) => store.changeModel(m)}
                onChangeEffort={(ef) => store.changeEffort(ef)}
                onChangeModelAndEffort={(m, ef) => store.changeModelAndEffort(m, ef)}
                onChangeMode={(m) => void store.changeMode(m)}
                onChangeOption={(id, val) => void store.changeOption(id, val)}
                onLoadPermissions={() => void store.loadPermissionProfiles()}
                onChangePermissionProfile={(p) => void store.changePermissionProfile(p)}
                onChangeDetail={(detail) => store.setPrefs((p) => ({ ...p, detail }))}
                onToggleTerminal={() => store.setPrefs((p) => ({ ...p, terminalOpen: !p.terminalOpen }))}
                onToggleInspector={() => store.setPrefs((p) => ({ ...p, inspectorOpen: !p.inspectorOpen }))}
                onOpenSettings={() => openSettingsModal('appearance')}
                onPreviewImage={handlePreviewImage}
                onToast={store.pushToast}
              />
            )}
          </div>

          <TerminalDrawer
            key={store.activeHostId}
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
        </main>

        {previewOpen && !previewMaximized && (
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
                setPreviewSplitPct(pct);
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

        <PreviewStudioPane
          key={store.activeHostId}
          t={store.t}
          open={previewOpen}
          client={store.client}
          connected={store.hubStatus.connected}
          activeThreadId={inspectorThreadId}
          workspace={effectiveWorkspace}
          codeUpdatedNonce={store.previewCodeUpdatedNonce}
          maximized={previewMaximized}
          widthPct={previewSplitPct}
          closeSignal={previewCloseSig}
          openRequest={previewOpenReq}
          onConsumeOpenRequest={() => setPreviewOpenReq(null)}
          onToggleMaximize={() => setPreviewMaximized((v) => !v)}
          onClosePane={() => {
            setPreviewOpen(false);
            setPreviewMaximized(false);
          }}
          onTunnelChange={(info) => {
            setLivePreview(info);
            if (info) setAutoSuggestion(null);
          }}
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
              return store.sendOrchestratorFollowUp(activeOrchRun.id, displayText, false, parts);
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

        {store.prefs.inspectorOpen && (
          <InspectorPane
            key={store.activeHostId}
            t={store.t}
            tab={store.prefs.inspectorTab}
            onChangeTab={(inspectorTab) => store.setPrefs((p) => ({ ...p, inspectorTab }))}
            onClose={() => store.setPrefs((p) => ({ ...p, inspectorOpen: false }))}
            client={store.client}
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
            usage={store.usage}
            loadingUsage={store.loadingUsage}
            goal={store.goal}
            activeOrchRunId={store.activeOrchRunId}
            orchInitialSubTab={orchInspectorSubTab}
            orchSubTabNonce={orchInspectorNonce}
            onOpenOrchRun={(runId) => void store.openOrchestratorRun(runId)}
            onGoalChanged={store.setGoal}
            onToast={store.pushToast}
          />
        )}

        {store.prefs.sidebarPosition === 'right' && sidebarEl}
      </div>

      <CommandPalette
        t={store.t}
        open={paletteOpen}
        agents={store.agents}
        sessions={store.sessions}
        orchestratorRuns={store.orchestratorRuns}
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
        onTogglePreview={store.previewSupported ? () => setPreviewOpen((v) => !v) : undefined}
        onToggleTerminal={() => store.setPrefs((p) => ({ ...p, terminalOpen: !p.terminalOpen }))}
        onCycleMode={cycleModeList.length > 0 ? cycleMode : undefined}
        onToggleThemeMode={() =>
          store.setPrefs((p) => ({
            ...p,
            themeMode: p.themeMode === 'light' ? 'dark' : 'light',
          }))
        }
        onOpenSettings={(tab) => openSettingsModal(tab ?? 'appearance')}
      />

      <ProjectModal
        t={store.t}
        open={projectModalOpen}
        client={store.client}
        defaultWorkspace={store.defaultWorkspace}
        onClose={() => setProjectModalOpen(false)}
        onCreated={() => void store.refreshAll()}
        onToast={store.pushToast}
      />

      <NewOrchestratorModal
        t={store.t}
        open={orchModalOpen}
        projects={store.projects}
        defaultWorkspace={effectiveRepoWorkspace}
        busy={store.orchActionBusy}
        onClose={() => setOrchModalOpen(false)}
        onStart={(opts) => store.startOrchestratorRun(opts)}
      />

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
        onSaveHost={store.saveHost}
        onDeleteHost={store.deleteHost}
        onTestHost={store.testHost}
        onParsePairUri={store.parsePairUri}
        onDiscoverRelayHosts={store.discoverRelayHosts}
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
        onAccountsChanged={() => void store.refreshAll()}
        onClose={() => setSettingsOpen(false)}
        onToast={store.pushToast}
      />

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

      <ToastBanner toasts={store.toasts} />
      <ImageLightbox
        open={Boolean(lightbox)}
        src={lightbox?.src ?? ''}
        alt={lightbox?.alt ?? ''}
        onClose={() => setLightbox(null)}
      />
    </div>
  );
}
