import { useCallback, useEffect, useMemo, useState } from 'react';
import { RefreshCw, ShieldAlert, WifiOff, X } from 'lucide-react';
import { TopBar } from './components/TopBar';
import { Sidebar } from './components/Sidebar';
import { HomeLaunchView } from './components/HomeLaunchView';
import { ChatTranscript } from './components/ChatTranscript';
import { DecisionPanel } from './components/DecisionPanel';
import { Composer } from './components/Composer';
import { ConfirmDialog } from './components/ConfirmDialog';
import { InspectorPane } from './components/InspectorPane';
import { TerminalDrawer } from './components/TerminalDrawer';
import { CommandPalette } from './components/CommandPalette';
import { ImageLightbox } from './components/ImageLightbox';
import { ProjectModal } from './components/ProjectModal';
import { SettingsModal, type SettingsTab } from './components/SettingsModal';
import { ToastBanner } from './components/ToastBanner';
import { ANTIGRAVITY_START_MODES } from './lib/parsers';
import { useModexStore } from './state/useModexStore';

export function App() {
  const store = useModexStore();
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [projectModalOpen, setProjectModalOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('appearance');
  const [takeoverBusy, setTakeoverBusy] = useState(false);
  const [takeoverConfirmOpen, setTakeoverConfirmOpen] = useState(false);
  const [lightbox, setLightbox] = useState<{ src: string; alt: string } | null>(null);

  const openSettingsModal = (tab: SettingsTab = 'appearance') => {
    setSettingsTab(tab);
    setSettingsOpen(true);
  };

  const activeSession = useMemo(
    () => store.sessions.find((s) => s.id === store.activeThreadId),
    [store.activeThreadId, store.sessions],
  );

  const effectiveAgent = store.activeThreadId ? store.activeAgent : store.homeAgent;
  const effectiveWorkspace = store.activeWorkspace || store.homeWorkspace || store.defaultWorkspace;
  const effectiveMode = store.activeThreadId ? store.activeMode : store.homeMode;
  const effectiveModel = store.activeThreadId ? store.activeModel : store.homeModel;
  const effectiveEffort = store.activeThreadId ? store.activeEffort : store.homeEffort;
  const effectiveAgentInfo = store.agents.find((a) => a.id === effectiveAgent);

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
      const mod = e.ctrlKey || e.metaKey;
      const hasDomOverlay = Boolean(
        document.querySelector('.mx-modal-backdrop, .mx-menu-popover, .mx-popup-menu, .mx-popover, .mx-cascade-anchor, .mx-lightbox-backdrop'),
      );
      const anyModalOpen = paletteOpen || projectModalOpen || settingsOpen || takeoverConfirmOpen || Boolean(lightbox) || hasDomOverlay;

      const inTerminal =
        typeof document !== 'undefined' &&
        document.activeElement instanceof Element &&
        Boolean(document.activeElement.closest('.mx-term-drawer'));
      const isCtrlM = e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && (e.code === 'KeyM' || e.key.toLowerCase() === 'm');
      const isAltM = e.altKey && !e.ctrlKey && !e.metaKey && (e.code === 'KeyM' || e.key.toLowerCase() === 'm');
      const isShiftTab = (e.key === 'Tab' || e.key === 'ISO_Left_Tab') && e.shiftKey;

      if (isCtrlM || isAltM || isShiftTab) {
        if (anyModalOpen || inTerminal) return;
        if (cycleModeList.length > 0) {
          e.preventDefault();
          e.stopPropagation();
          cycleMode();
        }
        return;
      }

      if (mod && (e.key.toLowerCase() === 'k' || e.key.toLowerCase() === 'p')) {
        e.preventDefault();
        setPaletteOpen((v) => !v);
        return;
      }
      if (mod && e.key.toLowerCase() === 'b') {
        e.preventDefault();
        store.setPrefs((p) => ({ ...p, sidebarOpen: !p.sidebarOpen }));
        return;
      }
      if (mod && e.key.toLowerCase() === 'i') {
        e.preventDefault();
        store.setPrefs((p) => ({ ...p, inspectorOpen: !p.inspectorOpen }));
        return;
      }
      if (mod && e.key === '`') {
        e.preventDefault();
        store.setPrefs((p) => ({ ...p, terminalOpen: !p.terminalOpen }));
        return;
      }
      if (mod && e.key.toLowerCase() === 'n' && !anyModalOpen) {
        e.preventDefault();
        store.resetToHome();
        return;
      }
      if (e.key === 'Escape' && !anyModalOpen && !e.defaultPrevented && (store.activeTurnId || store.pendingTurn)) {
        e.preventDefault();
        void store.interruptTurn();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [cycleMode, cycleModeList.length, lightbox, paletteOpen, projectModalOpen, settingsOpen, store, takeoverConfirmOpen]);

  useEffect(() => {
    window.dispatchEvent(new Event('modex:close-popovers'));
  }, [
    paletteOpen,
    projectModalOpen,
    settingsOpen,
    takeoverConfirmOpen,
    lightbox,
    store.prefs.sidebarOpen,
    store.prefs.inspectorOpen,
    store.prefs.terminalOpen,
  ]);

  const showOfflineBanner = Boolean(store.bridgeError) || !store.hubStatus.connected;

  return (
    <div className="mx-shell">
      <TopBar
        t={store.t}
        sidebarOpen={store.prefs.sidebarOpen}
        onToggleSidebar={() => store.setPrefs((p) => ({ ...p, sidebarOpen: !p.sidebarOpen }))}
        inspectorOpen={store.prefs.inspectorOpen}
        onToggleInspector={() => store.setPrefs((p) => ({ ...p, inspectorOpen: !p.inspectorOpen }))}
        terminalOpen={store.prefs.terminalOpen}
        onToggleTerminal={() => store.setPrefs((p) => ({ ...p, terminalOpen: !p.terminalOpen }))}
        detail={store.prefs.detail}
        onChangeDetail={(detail) => store.setPrefs((p) => ({ ...p, detail }))}
        activeThreadId={store.activeThreadId}
        sessionTitle={activeSession?.title ?? ''}
        activeAgent={effectiveAgent}
        workspacePath={effectiveWorkspace}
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

      <div className="mx-workspace-body">
        {store.prefs.sidebarOpen && (
          <Sidebar
            t={store.t}
            client={store.client}
            agents={store.agents}
            projects={store.projects}
            sessions={store.sessions}
            loading={store.loadingCatalogue}
            activeThreadId={store.activeThreadId}
            showArchived={store.showArchived}
            expandedProjects={store.prefs.expandedProjects}
            hostname={store.hostname}
            versionStr={store.versionStr}
            onSetShowArchived={store.setShowArchived}
            onToggleProject={store.toggleProjectExpanded}
            onNewChat={() => store.resetToHome()}
            onNewProject={() => setProjectModalOpen(true)}
            onSelectSession={(s) => void store.openThread(s.id, { agent: s.agent, workspace: s.workspace })}
            onTakeoverSession={(s) => store.takeoverThread(s.id, { agent: s.agent, workspace: s.workspace })}
            onRefresh={() => void store.refreshAll()}
            onToast={store.pushToast}
          />
        )}

        <main className="mx-main-col">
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
                  <RefreshCw size={12} />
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
                    <X size={13} />
                  </button>
                </div>
              </div>
            )}

            {store.activeThreadId ? (
              <ChatTranscript
                t={store.t}
                threadId={store.activeThreadId}
                messages={store.messages}
                loadingThread={store.loadingThread}
                historyCursor={store.historyCursor}
                detail={store.prefs.detail}
                client={store.client}
                onLoadOlder={() => void store.loadOlderHistory()}
                onPreviewImage={(src, alt) => setLightbox({ src, alt })}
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
              onDecisionResolved={store.dismissDecision}
              onPlanResolved={(nextThreadId) => {
                store.clearPendingPlan();
                if (nextThreadId) {
                  void store.openThread(nextThreadId, { agent: store.activeAgent, workspace: effectiveWorkspace });
                }
              }}
              onToast={store.pushToast}
            />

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
              onPreviewImage={(src, alt) => setLightbox({ src, alt })}
              onToast={store.pushToast}
            />
          </div>

          <TerminalDrawer
            key={store.activeHostId}
            t={store.t}
            open={store.prefs.terminalOpen}
            client={store.client}
            workspace={effectiveWorkspace}
            palette={store.palette}
            syntax={store.syntax}
            onClose={() => store.setPrefs((p) => ({ ...p, terminalOpen: false }))}
            onToast={store.pushToast}
          />
        </main>

        {store.prefs.inspectorOpen && (
          <InspectorPane
            key={store.activeHostId}
            t={store.t}
            tab={store.prefs.inspectorTab}
            onChangeTab={(inspectorTab) => store.setPrefs((p) => ({ ...p, inspectorTab }))}
            onClose={() => store.setPrefs((p) => ({ ...p, inspectorOpen: false }))}
            client={store.client}
            activeThreadId={store.activeThreadId}
            activeAgent={effectiveAgent}
            activeWorkspace={effectiveWorkspace}
            homeWorkspace={store.homeWorkspace}
            activeModel={effectiveModel}
            activeEffort={effectiveEffort}
            activeMode={effectiveMode}
            permissionState={store.permissionState}
            agents={store.agents}
            usage={store.usage}
            loadingUsage={store.loadingUsage}
            goal={store.goal}
            onGoalChanged={store.setGoal}
            onToast={store.pushToast}
          />
        )}
      </div>

      <CommandPalette
        t={store.t}
        open={paletteOpen}
        agents={store.agents}
        sessions={store.sessions}
        onClose={() => setPaletteOpen(false)}
        onNewChat={(agentId) => {
          store.resetToHome();
          if (agentId) store.setHomeAgent(agentId);
        }}
        onNewProject={() => setProjectModalOpen(true)}
        onSelectSession={(s) => void store.openThread(s.id, { agent: s.agent, workspace: s.workspace })}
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

      <SettingsModal
        t={store.t}
        open={settingsOpen}
        initialTab={settingsTab}
        workspace={effectiveWorkspace}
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
        onChangeThemeMode={(themeMode) => store.setPrefs((p) => ({ ...p, themeMode }))}
        onSelectTheme={(id, isDark) =>
          store.setPrefs((p) =>
            isDark ? { ...p, darkThemeId: id, themeMode: p.themeMode === 'light' ? 'dark' : p.themeMode } : { ...p, lightThemeId: id, themeMode: p.themeMode === 'dark' ? 'light' : p.themeMode },
          )
        }
        onSelectAccent={(accentId) => store.setPrefs((p) => ({ ...p, accentId }))}
        onChangeLang={(lang) => store.setPrefs((p) => ({ ...p, lang }))}
        onAccountsChanged={() => void store.refreshAll()}
        onClose={() => setSettingsOpen(false)}
        onToast={store.pushToast}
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
