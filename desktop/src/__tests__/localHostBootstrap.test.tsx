import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { HomeLaunchView } from '../components/HomeLaunchView';
import { stringsFor } from '../i18n/strings';

const EN = stringsFor('en');

const mockStoreState = vi.hoisted(() => ({
  value: {} as Record<string, unknown>,
}));

vi.mock('../state/useModexStore', () => ({
  useModexStore: () => mockStoreState.value,
}));

vi.mock('../hooks/usePreviewAutoSuggest', () => ({
  usePreviewAutoSuggest: () => ({
    previewOpen: false,
    previewMaximized: false,
    setPreviewOpen: vi.fn(),
    setPreviewMaximized: vi.fn(),
    livePreview: null,
    autoSuggestion: null,
    handleOpenPreviewLink: vi.fn(),
    dismissLivePreview: vi.fn(),
    openAutoSuggestion: vi.fn(),
    dismissAutoSuggestion: vi.fn(),
  }),
}));

import { App } from '../App';
import { loadPrefs } from '../state/prefs';

function makeMockStore(overrides: Record<string, unknown> = {}) {
  return {
    prefs: { ...loadPrefs(), sidebarOpen: false, inspectorOpen: false, terminalOpen: false },
    setPrefs: vi.fn(),
    t: EN,
    client: null,
    bridgeError: '',
    hubStatus: { connected: false, reconnecting: true, local_host_available: true, local_host_starting: false },
    defaultWorkspace: '/work',
    hostname: 'local',
    versionStr: '0.1.0-dev.108',
    agents: [],
    projects: [],
    sessions: [],
    allSessions: [],
    orchestratorRuns: [],
    runningThreadIds: new Set<string>(),
    unreadThreadIds: new Set<string>(),
    recentChats: [],
    activeHostId: 'local',
    activeHostName: 'This computer',
    activeHostTransport: 'local',
    hosts: [],
    switchingHost: false,
    startingLocalHost: false,
    startLocalHost: vi.fn(),
    retryHostConnection: vi.fn(),
    connectHost: vi.fn(),
    applyExternalHostSwitch: vi.fn(),
    refreshHosts: vi.fn(),
    homeAgent: '',
    homeWorkspace: '',
    homeProjectId: '',
    homeModel: '',
    homeEffort: '',
    homeMode: 'default',
    homePermissionMode: 'host-default',
    setHomeAgent: vi.fn(),
    setHomeWorkspace: vi.fn(),
    setHomeProjectId: vi.fn(),
    setHomePermissionMode: vi.fn(),
    activeThreadId: '',
    activeOrchRunId: '',
    activeAgent: '',
    activeWorkspace: '',
    activeModel: '',
    activeEffort: '',
    activeMode: 'default',
    availableModes: ['default', 'plan'],
    modeOptions: [],
    models: [],
    thoughtOptions: [],
    plannerOption: null,
    executorOption: null,
    sessionOptions: [],
    permissionState: null,
    slashCommands: [],
    messages: [],
    loadingCatalogue: false,
    loadingThread: false,
    loadingUsage: false,
    loadingOrchRun: false,
    orchActionBusy: false,
    historyCursor: null,
    activeTurnId: '',
    turnStartedAt: 0,
    pendingTurn: false,
    stoppingTurn: false,
    decisions: [],
    pendingPlan: null,
    usage: null,
    goal: null,
    takeoverPrompt: null,
    draftText: '',
    setDraftText: vi.fn(),
    attachments: [],
    toasts: [],
    pushToast: vi.fn(),
    dismissBanner: vi.fn(),
    inAppNotifications: [],
    dismissInAppNotification: vi.fn(),
    openInAppNotification: vi.fn(),
    snippets: [],
    loadingSnippets: false,
    refreshSnippets: vi.fn(),
    saveSnippet: vi.fn(),
    deleteSnippet: vi.fn(),
    previewSupported: false,
    orchestratorSupported: false,
    openThread: vi.fn(),
    openOrchestratorRun: vi.fn(),
    sendPrompt: vi.fn(),
    interruptTurn: vi.fn(),
    changeModel: vi.fn(),
    changeEffort: vi.fn(),
    changeMode: vi.fn(),
    changePermissionMode: vi.fn(),
    setAttachments: vi.fn(),
    dismissDecision: vi.fn(),
    clearPendingPlan: vi.fn(),
    dismissTakeoverPrompt: vi.fn(),
    takeoverThread: vi.fn(),
    refreshUsage: vi.fn(),
    refreshAll: vi.fn(),
    loadOlderHistory: vi.fn(),
    startNewChat: vi.fn(),
    ...overrides,
  };
}

afterEach(cleanup);

describe('Local host bootstrap & zero-agent guidance', () => {
  it('renders calm starting banner when built-in local host is auto-starting', () => {
    mockStoreState.value = makeMockStore({
      hubStatus: {
        connected: false,
        reconnecting: true,
        local_host_available: true,
        local_host_starting: true,
      },
    });
    render(<App />);
    expect(screen.getByText(EN.localHostStarting)).toBeTruthy();
    expect(screen.queryByText(EN.startLocalHost)).toBeNull();
    expect(screen.queryByText('Retry')).toBeNull();
  });

  it('shows Start local host button on offline local host and invokes action', () => {
    const startLocalHost = vi.fn();
    mockStoreState.value = makeMockStore({
      startLocalHost,
      hubStatus: {
        connected: false,
        reconnecting: true,
        local_host_available: true,
        local_host_starting: false,
        local_host_error: 'lock busy',
      },
    });
    render(<App />);
    expect(screen.getByText('lock busy')).toBeTruthy();
    const btn = screen.getByText(EN.startLocalHost);
    fireEvent.click(btn);
    expect(startLocalHost).toHaveBeenCalledTimes(1);
    expect(screen.getByText(EN.switchHost)).toBeTruthy();
  });

  it('omits Start local host button when active host is remote', () => {
    mockStoreState.value = makeMockStore({
      activeHostId: 'vps-1',
      activeHostName: 'VPS',
      activeHostTransport: 'relay',
      hubStatus: {
        connected: false,
        reconnecting: true,
        error: 'relay unreachable',
      },
    });
    render(<App />);
    expect(screen.getByText('relay unreachable')).toBeTruthy();
    expect(screen.queryByText(EN.startLocalHost)).toBeNull();
    expect(screen.getByText(EN.switchHost)).toBeTruthy();
  });

  it('renders zero-ready-agents guidance card with Manage hosts shortcut', () => {
    const onManageHosts = vi.fn();
    render(
      <HomeLaunchView
        t={EN}
        connected={true}
        loading={false}
        agents={[
          { id: 'codex', label: 'Codex', ready: false, reason: 'not installed', capabilities: [] },
          { id: 'claude', label: 'Claude Code', ready: false, reason: 'not signed in', capabilities: [] },
        ]}
        projects={[]}
        homeAgent="codex"
        homeWorkspace="/work"
        homeProjectId=""
        homePermissionMode="host-default"
        defaultWorkspace="/work"
        onSelectAgent={vi.fn()}
        onSelectProject={vi.fn()}
        onChangeWorkspace={vi.fn()}
        onSelectPermissionMode={vi.fn()}
        onNewProject={vi.fn()}
        onManageHosts={onManageHosts}
      />,
    );
    expect(screen.getByText(EN.noReadyAgentsTitle)).toBeTruthy();
    fireEvent.click(screen.getByText(EN.manageHosts));
    expect(onManageHosts).toHaveBeenCalledTimes(1);
  });
});
