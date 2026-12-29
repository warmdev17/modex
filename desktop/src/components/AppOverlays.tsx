import { Suspense, lazy, useMemo } from 'react';
import { ConfirmDialog } from './ConfirmDialog';
import { InAppNotificationBanner } from './InAppNotificationBanner';
import { Skeleton } from './Skeleton';
import type { SettingsTab } from './SettingsModal';
import { ToastBanner } from './ToastBanner';
import type { GlobalSearchHit } from '../lib/globalSearch';
import { expandSnippet } from '../lib/snippets';
import type { ChatMessage, DesktopUpdateCheck } from '../lib/types';
import type { useModexStore } from '../state/useModexStore';

const OnboardingModal = lazy(() =>
  import('./OnboardingModal').then((m) => ({ default: m.OnboardingModal })),
);

const SettingsModal = lazy(() =>
  import('./SettingsModal').then((m) => ({ default: m.SettingsModal })),
);
const CommandPalette = lazy(() =>
  import('./CommandPalette').then((m) => ({ default: m.CommandPalette })),
);
const GlobalSearchModal = lazy(() =>
  import('./GlobalSearchModal').then((m) => ({ default: m.GlobalSearchModal })),
);
const ProjectModal = lazy(() =>
  import('./ProjectModal').then((m) => ({ default: m.ProjectModal })),
);
const NewOrchestratorModal = lazy(() =>
  import('./NewOrchestratorModal').then((m) => ({ default: m.NewOrchestratorModal })),
);
const PromptJumpModal = lazy(() =>
  import('./PromptJumpModal').then((m) => ({ default: m.PromptJumpModal })),
);

type ModexStore = ReturnType<typeof useModexStore>;

interface AppOverlaysProps {
  store: ModexStore;
  paletteOpen: boolean;
  setPaletteOpen: (open: boolean) => void;
  globalSearchOpen?: boolean;
  setGlobalSearchOpen?: (open: boolean) => void;
  onSelectGlobalSearchHit?: (hit: GlobalSearchHit, query?: string) => void;
  promptJumpOpen: boolean;
  setPromptJumpOpen: (open: boolean) => void;
  projectModalOpen: boolean;
  setProjectModalOpen: (open: boolean) => void;
  orchModalOpen: boolean;
  setOrchModalOpen: (open: boolean) => void;
  settingsOpen: boolean;
  setSettingsOpen: (open: boolean) => void;
  settingsTab: SettingsTab;
  openSettingsModal: (tab: SettingsTab) => void;
  effectiveRepoWorkspace: string;
  incomingPairUri: string;
  onConsumeIncomingPairUri: () => void;
  onCloudHostConnected: (res: { host_id: string; host_name: string; host_transport: string }) => Promise<void> | void;
  onCloudStateChanged: () => void;
  desktopUpdate: DesktopUpdateCheck | null;
  onDesktopUpdateChecked: (info: DesktopUpdateCheck | null) => void;
  previewSupported: boolean;
  onTogglePreview: () => void;
  onOpenComputerView?: () => void;
  onComputerConfigUpdated?: () => void;
  onToggleTerminal: () => void;
  cycleModeListLength: number;
  onCycleMode: () => void;
  onLoadOlder: () => void | Promise<unknown>;
  onSelectPromptJump: (msgId: string) => void;
  takeoverConfirmOpen: boolean;
  setTakeoverConfirmOpen: (open: boolean) => void;
  takeoverBusy: boolean;
  setTakeoverBusy: (busy: boolean) => void;
  replayOnboarding?: boolean;
  setReplayOnboarding?: (open: boolean) => void;
  onReplayOnboarding?: () => void;
}

export function AppOverlays({
  store,
  paletteOpen,
  setPaletteOpen,
  globalSearchOpen = false,
  setGlobalSearchOpen,
  onSelectGlobalSearchHit,
  promptJumpOpen,
  setPromptJumpOpen,
  projectModalOpen,
  setProjectModalOpen,
  orchModalOpen,
  setOrchModalOpen,
  settingsOpen,
  setSettingsOpen,
  settingsTab,
  openSettingsModal,
  effectiveRepoWorkspace,
  incomingPairUri,
  onConsumeIncomingPairUri,
  onCloudHostConnected,
  onCloudStateChanged,
  desktopUpdate,
  onDesktopUpdateChecked,
  previewSupported,
  onTogglePreview,
  onOpenComputerView,
  onComputerConfigUpdated,
  onToggleTerminal,
  cycleModeListLength,
  onCycleMode,
  onLoadOlder,
  onSelectPromptJump,
  takeoverConfirmOpen,
  setTakeoverConfirmOpen,
  takeoverBusy,
  setTakeoverBusy,
  replayOnboarding = false,
  setReplayOnboarding,
  onReplayOnboarding,
}: AppOverlaysProps) {
  const showOnboarding = store.prefs.onboardingCompleted === false || Boolean(replayOnboarding);

  const globalSearchLabels = useMemo(
    () => ({
      title: store.t.globalSearchTitle,
      placeholder: store.t.globalSearchPlaceholder,
      close: store.t.close,
      clear: store.t.globalSearchClear,
      emptyPrompt: store.t.globalSearchEmptyPrompt,
      noMatches: store.t.globalSearchNoMatches,
      noMatchesHintRemote: store.t.globalSearchNoMatchesHintRemote,
      scanRemote: store.t.globalSearchScanRemote,
      stopScan: store.t.globalSearchStopScan,
      scanningProgress: store.t.globalSearchScanningProgress,
      scanErrors: store.t.globalSearchScanErrors,
      sourceTitle: store.t.globalSearchSourceTitle,
      sourceProject: store.t.globalSearchSourceProject,
      sourceMessage: store.t.globalSearchSourceMessage,
      badgeRemote: store.t.globalSearchBadgeRemote,
      resultsCount: store.t.globalSearchResultsCount,
    }),
    [store.t],
  );

  const projectNameById = useMemo(() => {
    const map: Record<string, string | undefined> = {};
    if (!globalSearchOpen) return map;
    for (const p of store.projects ?? []) {
      map[p.id] = p.name;
    }
    return map;
  }, [globalSearchOpen, store.projects]);

  const messagesByThread = useMemo<Record<string, ChatMessage[] | undefined>>(() => {
    if (!globalSearchOpen) return {};
    const snapshot = store.getMessagesSnapshot();
    if (store.activeThreadId && store.messages.length > 0) {
      snapshot[store.activeThreadId] = store.messages;
    }
    return snapshot;
  }, [globalSearchOpen, store.activeThreadId, store.getMessagesSnapshot, store.messages]);

  return (
    <>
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
            onOpenGlobalSearch={setGlobalSearchOpen ? () => setGlobalSearchOpen(true) : undefined}
            onTogglePreview={previewSupported ? onTogglePreview : undefined}
            onOpenFiles={() => store.setPrefs((p) => ({ ...p, inspectorOpen: true, inspectorTab: 'files' }))}
            onToggleTerminal={onToggleTerminal}
            onCycleMode={cycleModeListLength > 0 ? onCycleMode : undefined}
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

      {globalSearchOpen && setGlobalSearchOpen && onSelectGlobalSearchHit && (
        <Suspense fallback={null}>
          <GlobalSearchModal
            open={globalSearchOpen}
            threads={store.allSessions}
            messagesByThread={messagesByThread}
            projectNameById={projectNameById}
            client={store.client}
            onSelect={onSelectGlobalSearchHit}
            onClose={() => setGlobalSearchOpen(false)}
            labels={globalSearchLabels}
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
            onLoadOlder={onLoadOlder}
            onSelectPrompt={onSelectPromptJump}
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
        <Suspense
          fallback={
            <div className="mx-modal-backdrop" aria-busy="true">
              <div
                className="mx-modal-card mx-glass-surface"
                aria-busy="true"
                style={{
                  width: 'min(780px, calc(100vw - 32px))',
                  height: 'min(540px, calc(100vh - 48px))',
                  padding: 24,
                  display: 'grid',
                  gap: 14,
                  alignContent: 'start',
                }}
              >
                <Skeleton height={22} width="32%" radius={8} />
                <Skeleton height={14} width="64%" radius={6} />
                <Skeleton height={180} width="100%" radius={14} />
                <Skeleton height={140} width="100%" radius={14} />
              </div>
            </div>
          }
        >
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
            onCloudHostConnected={onCloudHostConnected}
            onCloudStateChanged={onCloudStateChanged}
            onSaveHost={store.saveHost}
            onDeleteHost={store.deleteHost}
            onTestHost={store.testHost}
            onParsePairUri={store.parsePairUri}
            onDiscoverRelayHosts={store.discoverRelayHosts}
            incomingPairUri={incomingPairUri}
            onConsumeIncomingPairUri={onConsumeIncomingPairUri}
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
                isDark
                  ? { ...p, darkThemeId: id, themeMode: p.themeMode === 'light' ? 'dark' : p.themeMode }
                  : { ...p, lightThemeId: id, themeMode: p.themeMode === 'dark' ? 'light' : p.themeMode },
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
            pinnedSnippetNames={store.pinnedSnippetNames}
            snippetVars={{
              branch: store.activeBranch,
              workspace: effectiveRepoWorkspace,
              agent: store.activeAgent,
            }}
            onTogglePinSnippet={store.togglePinSnippet}
            onMoveSnippet={store.moveSnippet}
            onRefreshSnippets={store.refreshSnippets}
            onSaveSnippet={store.saveSnippet}
            onDeleteSnippet={store.deleteSnippet}
            onInsertSnippet={(body, snipName) => {
              store.setDraftText(body);
              store.pushToast(`${store.t.snippetInsertedToast}: /${snipName}`);
            }}
            desktopUpdate={desktopUpdate}
            onDesktopUpdateChecked={onDesktopUpdateChecked}
            connected={store.hubStatus.connected}
            computerSupported={store.computerSupported}
            onOpenComputerView={onOpenComputerView}
            onComputerConfigUpdated={onComputerConfigUpdated}
            onReplayOnboarding={onReplayOnboarding ?? (setReplayOnboarding ? () => setReplayOnboarding(true) : undefined)}
            onClose={() => setSettingsOpen(false)}
            onToast={store.pushToast}
          />
        </Suspense>
      )}

      {showOnboarding && (
        <Suspense
          fallback={
            <div className="mx-modal-backdrop" aria-busy="true">
              <div
                className="mx-modal-card mx-glass-surface"
                style={{ width: 'min(640px, calc(100vw - 32px))', padding: 24, display: 'grid', gap: 14 }}
              >
                <Skeleton height={22} width="42%" radius={8} />
                <Skeleton height={14} width="76%" radius={6} />
                <Skeleton height={120} width="100%" radius={14} />
                <div style={{ display: 'flex', justifyContent: 'space-between', marginTop: 6 }}>
                  <Skeleton height={34} width={72} radius={999} />
                  <Skeleton height={34} width={104} radius={999} />
                </div>
              </div>
            </div>
          }
        >
          <OnboardingModal
            t={store.t}
            open={showOnboarding}
            prefs={store.prefs}
            agents={store.agents}
            snippets={store.snippets}
            onUpdatePrefs={store.setPrefs}
            onUseStarterPrompt={(text) => {
              store.setDraftText(text);
            }}
            onComplete={(userGoals) => {
              store.setPrefs((p) => ({
                ...p,
                onboardingCompleted: true,
                userGoals,
              }));
              setReplayOnboarding?.(false);
            }}
            onSkip={() => {
              store.setPrefs((p) => ({
                ...p,
                onboardingCompleted: true,
              }));
              setReplayOnboarding?.(false);
            }}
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
    </>
  );
}
