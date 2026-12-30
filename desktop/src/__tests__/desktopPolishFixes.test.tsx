import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Composer } from '../components/Composer';
import { ModexVideoPlayer } from '../components/ModexVideoPlayer';
import {
  SILENT_RECONNECT_BANNER_GRACE_MS,
  resolveOfflineBannerMode,
} from '../lib/connectionBanner';
import { stringsFor } from '../i18n/strings';
import { loadPrefs } from '../state/prefs';
import type { AttachmentItem } from '../lib/types';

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
    versionStr: '0.1.0-dev.128',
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

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('Desktop polish fixes', () => {
  it('ignores Backspace with empty draft when attachments exist and removes only via X button', () => {
    const onChangeAttachments = vi.fn();
    const imgAtt: AttachmentItem = {
      name: 'shot.png',
      kind: 'image',
      path: '/tmp/shot.png',
    };
    render(
      <Composer
        t={EN}
        client={null}
        activeThreadId="t-1"
        activeAgent="codex"
        agents={[]}
        workspace="/work"
        models={[]}
        activeModel=""
        activeEffort=""
        activeMode="default"
        availableModes={['default', 'plan']}
        modeOptions={[]}
        thoughtOptions={[]}
        plannerOption={null}
        executorOption={null}
        permissionState={null}
        activeTurnId=""
        pendingTurn={false}
        stoppingTurn={false}
        draftText=""
        attachments={[imgAtt]}
        slashCommands={[]}
        onChangeDraft={vi.fn()}
        onChangeAttachments={onChangeAttachments}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
        onChangeModel={vi.fn()}
        onChangeEffort={vi.fn()}
        onChangeMode={vi.fn()}
        onChangeOption={vi.fn()}
        onLoadPermissions={vi.fn()}
        onChangePermissionProfile={vi.fn()}
        onToggleTerminal={vi.fn()}
        onToggleInspector={vi.fn()}
        onOpenSettings={vi.fn()}
        onPreviewImage={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    const textarea = screen.getByRole('textbox');
    fireEvent.keyDown(textarea, { key: 'Backspace' });
    expect(onChangeAttachments).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Remove attachment' }));
    expect(onChangeAttachments).toHaveBeenCalledTimes(1);
    const updater = onChangeAttachments.mock.calls[0][0] as (prev: AttachmentItem[]) => AttachmentItem[];
    expect(updater([imgAtt])).toEqual([]);
  });

  it('resolves offline banner modes cleanly and delays quiet reconnect banner until grace timeout', () => {
    expect(
      resolveOfflineBannerMode({
        bridgeError: '',
        isClientOfflineForRemote: false,
        activeHostId: 'local',
        hubStatus: { connected: false, reconnecting: true },
        startingLocalHost: false,
        silentReconnectTimedOut: false,
      }),
    ).toBe('none');
    expect(
      resolveOfflineBannerMode({
        bridgeError: '',
        isClientOfflineForRemote: false,
        activeHostId: 'local',
        hubStatus: { connected: false, reconnecting: true },
        startingLocalHost: false,
        silentReconnectTimedOut: true,
      }),
    ).toBe('offline');
    expect(
      resolveOfflineBannerMode({
        bridgeError: '',
        isClientOfflineForRemote: false,
        activeHostId: 'local',
        hubStatus: { connected: false, reconnecting: true, local_host_starting: true },
        startingLocalHost: false,
        silentReconnectTimedOut: false,
      }),
    ).toBe('starting');
    expect(
      resolveOfflineBannerMode({
        bridgeError: '',
        isClientOfflineForRemote: false,
        activeHostId: 'local',
        hubStatus: { connected: false, reconnecting: true, local_host_error: 'boom' },
        startingLocalHost: false,
        silentReconnectTimedOut: false,
      }),
    ).toBe('offline');

    vi.useFakeTimers();
    mockStoreState.value = makeMockStore({
      hubStatus: { connected: false, reconnecting: true, local_host_available: true, local_host_starting: false },
    });
    render(<App />);
    expect(screen.queryByText(EN.hostOfflineBanner)).toBeNull();

    act(() => {
      vi.advanceTimersByTime(SILENT_RECONNECT_BANNER_GRACE_MS + 10);
    });
    expect(screen.getByText(EN.hostOfflineBanner)).toBeTruthy();
  });

  it('auto-hides ModexVideoPlayer controls during playback and toggles on empty video click', () => {
    vi.useFakeTimers();
    const { container } = render(<ModexVideoPlayer src="http://127.0.0.1:9999/v.mp4" onError={vi.fn()} />);
    const stage = container.querySelector('.mx-video-stage') as HTMLDivElement;
    const video = container.querySelector('video') as HTMLVideoElement;
    expect(stage.getAttribute('data-controls-visible')).toBe('true');

    // Auto-hides after playback starts.
    fireEvent.play(video);
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(stage.getAttribute('data-controls-visible')).toBe('false');

    // Clicking empty video area toggles hidden -> visible -> hidden.
    fireEvent.click(video);
    expect(stage.getAttribute('data-controls-visible')).toBe('true');
    fireEvent.click(video);
    expect(stage.getAttribute('data-controls-visible')).toBe('false');

    // Show controls again, then click Play/Pause inside control bar (must not hide via surface click).
    fireEvent.click(video);
    expect(stage.getAttribute('data-controls-visible')).toBe('true');
    const playPauseSpy = vi.spyOn(video, 'pause').mockImplementation(() => undefined);
    Object.defineProperty(video, 'paused', { value: false, configurable: true });
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    expect(playPauseSpy).toHaveBeenCalledTimes(1);
    expect(stage.getAttribute('data-controls-visible')).toBe('true');
  });
});
