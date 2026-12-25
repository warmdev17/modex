import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import cloudTsx from '../components/CloudAccountSection.tsx?raw';
import { ActivitySteps } from '../components/ActivitySteps';
import { ChatTranscript } from '../components/ChatTranscript';
import { Composer } from '../components/Composer';
import { MessageBubble } from '../components/MessageBubble';
import { SessionInspector } from '../components/SessionInspector';
import { TopBar } from '../components/TopBar';
import { stringsFor } from '../i18n/strings';
import { isClearableTerminalSubagentStatus } from '../lib/parsers';
import { dispatchHubEvent, type HubEventDeps } from '../state/hubEventReducer';
import { bundleToPrefs, defaultDesktopPrefsSlice } from '../state/prefs';
import {
  DISMISSED_SUBAGENTS_STORAGE_KEY,
  RECENT_CHATS_STORAGE_KEY,
  dismissedSubagentKey,
  loadDismissedSubagents,
  loadStoredRecentChats,
  mergeRecentChatsCache,
  partitionClearableSubagents,
  saveDismissedSubagents,
  saveStoredRecentChats,
} from '../state/useModexStore';
import type { ChatMessage, ClientConfigBundle, SessionItem, SubagentItem, ToolEvent } from '../lib/types';
import type { HubEventMsg, ModexWSClient } from '../lib/wsClient';

const t = stringsFor('en');

const memoryStorage = new Map<string, string>();

beforeEach(() => {
  memoryStorage.clear();
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => memoryStorage.get(k) ?? null,
    setItem: (k: string, v: string) => {
      memoryStorage.set(k, v);
    },
    removeItem: (k: string) => {
      memoryStorage.delete(k);
    },
    clear: () => {
      memoryStorage.clear();
    },
  });
});

afterEach(() => {
  cleanup();
  memoryStorage.clear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

async function readTextAsset(relFromTestFile: string): Promise<string> {
  const fsSpecifier = 'node:fs';
  const fsMod = (await import(/* @vite-ignore */ fsSpecifier)) as {
    readFileSync: (url: URL, enc: string) => string;
  };
  return fsMod.readFileSync(new URL(relFromTestFile, import.meta.url), 'utf8');
}

describe('Phase 3 Full-Pill tokens, single activity UX, and default showTopbarUsage=false', () => {
  it('defines DESIGN.md Full-Pill radius tokens, zero popover drop shadows, modal mantle layering, and no undefined CSS vars', async () => {
    const appCss = await readTextAsset('../styles/app.css');
    const controlsCss = await readTextAsset('../styles/controls.css');

    expect(appCss).toContain('--mx-r-sm: 10px;');
    expect(appCss).toContain('--mx-r-md: 14px;');
    expect(appCss).toContain('--mx-r-card: 16px;');
    expect(appCss).toContain('--mx-r-dialog: 20px;');
    expect(appCss).toContain('--mx-r-sheet: 22px;');
    expect(appCss).toContain('--mx-r-pill: 999px;');
    expect(appCss).toContain('.mx-modal-card .mx-card');
    expect(appCss).not.toContain('filter: brightness(');

    expect(controlsCss).not.toContain('--mx-surface-high');
    expect(controlsCss).toContain('var(--mx-surface1)');
    expect(controlsCss).not.toMatch(/box-shadow:\s*0\s+10px\s+28px/);

    expect(cloudTsx).not.toContain('--mx-surface0');
    expect(cloudTsx).not.toContain('--mx-overlay0');
  });

  it('defaults showTopbarUsage to false in defaultDesktopPrefsSlice and bundleToPrefs fallback', () => {
    expect(defaultDesktopPrefsSlice().showTopbarUsage).toBe(false);
    const partialBundle = {
      config_dir: '/tmp/cfg',
      shared_exists: true,
      desktop_exists: true,
      tui_exists: false,
      shared: {
        version: 1,
        theme_mode: 'dark',
        dark_theme: 'catppuccin-mocha',
        light_theme: 'catppuccin-latte',
        accent: 'theme',
        lang: 'en',
        detail_mode: 'vibe',
        notifications: {
          in_app: true,
          os: true,
          on_turn_completed: true,
          on_turn_failed: true,
          on_decision_required: true,
          sound: false,
          when_unfocused_only: true,
        },
      },
      desktop: {
        zoom: 100,
        ui_font: 'roboto',
        ui_font_size: 14,
        mono_font: 'jetbrains-mono',
        mono_font_size: 13,
        terminal_font_size: 13,
        chat_width: 'wide',
        density: 'comfortable',
        sidebar_position: 'left',
        sidebar_open: true,
        inspector_open: false,
        inspector_tab: 'session',
        terminal_open: false,
        transparent_composer: false,
        send_on_enter: true,
        show_topbar_path: true,
        show_composer_hints: true,
        expanded_projects: [],
        keybindings: {},
      },
    } as unknown as ClientConfigBundle;
    expect(bundleToPrefs(partialBundle).showTopbarUsage).toBe(false);
  });

  it('removes Vibe/Tech toggle from TopBar, /vibe & /tech from Composer, and keeps tool-only completed turns visible', () => {
    const tools: ToolEvent[] = [
      { id: 'c1', kind: 'command', title: 'go test', status: 'completed' },
      { id: 'f1', kind: 'file', title: 'a.ts', status: 'completed' },
      { id: 'c2', kind: 'command', title: 'pnpm build', status: 'completed' },
    ];
    const msg: ChatMessage = {
      id: 'm-tool-only',
      role: 'assistant',
      text: '',
      attachments: [],
      tools,
      streaming: false,
      createdAt: 1,
    };

    const { container } = render(
      <>
        <TopBar
          t={t}
          sidebarOpen={false}
          onToggleSidebar={vi.fn()}
          inspectorOpen={false}
          onToggleInspector={vi.fn()}
          terminalOpen={false}
          onToggleTerminal={vi.fn()}
          activeThreadId="th-1"
          sessionTitle="Single UX"
          activeAgent="codex"
          workspacePath="/repo"
          usage={null}
          onRefreshUsage={vi.fn()}
          subagents={[{ id: 's-done', label: 'Done Agent', status: 'completed' }]}
          onOpenSubagents={vi.fn()}
          hubStatus={{ connected: true, reconnecting: false }}
          onRetryHub={vi.fn()}
          onOpenPalette={vi.fn()}
          onOpenSettings={vi.fn()}
        />
        <Composer
          t={t}
          client={null}
          activeThreadId="th-1"
          activeAgent="codex"
          agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: ['permission_profiles'] }]}
          workspace="/repo"
          models={[]}
          loadingModels
          loadingPermissions
          activeModel=""
          activeEffort=""
          activeMode="default"
          availableModes={['default']}
          modeOptions={[]}
          thoughtOptions={[]}
          plannerOption={null}
          executorOption={null}
          permissionState={null}
          activeTurnId=""
          turnStartedAt={0}
          pendingTurn={false}
          stoppingTurn={false}
          draftText="/"
          attachments={[]}
          slashCommands={[]}
          onChangeDraft={vi.fn()}
          onChangeAttachments={vi.fn()}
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
        />
        <MessageBubble t={t} msg={msg} detail="vibe" client={null} onPreviewImage={vi.fn()} />
        <ActivitySteps t={t} tools={tools} />
      </>,
    );

    expect(screen.queryByRole('button', { name: 'Vibe' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Tech' })).toBeNull();
    // Agents button hidden when only completed subagents exist
    expect(screen.queryByRole('button', { name: /Subagent Activity/i })).toBeNull();
    // /vibe and /tech slash commands removed
    expect(screen.queryByText('/vibe')).toBeNull();
    expect(screen.queryByText('/tech')).toBeNull();
    // Loading skeletons shown for model pill and circular permission button
    expect(container.querySelectorAll('.mx-composer-left .mx-skeleton').length).toBeGreaterThanOrEqual(2);
    // Completed tool-only assistant message collapses into 1 unified Turn Activity summary row
    expect(container.querySelectorAll('.mx-msg-assistant .mx-steps-summary').length).toBe(1);
  });

  it('shows TopBar Agents button only when a subagent is actively running', () => {
    const { rerender } = render(
      <TopBar
        t={t}
        sidebarOpen={false}
        onToggleSidebar={vi.fn()}
        inspectorOpen={false}
        onToggleInspector={vi.fn()}
        terminalOpen={false}
        onToggleTerminal={vi.fn()}
        activeThreadId="th-1"
        sessionTitle="Subagents"
        activeAgent="codex"
        workspacePath="/repo"
        usage={null}
        onRefreshUsage={vi.fn()}
        subagents={[{ id: 's-1', label: 'Done', status: 'completed' }]}
        onOpenSubagents={vi.fn()}
        hubStatus={{ connected: true, reconnecting: false }}
        onRetryHub={vi.fn()}
        onOpenPalette={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );
    expect(screen.queryByRole('button', { name: /Subagent Activity/i })).toBeNull();

    rerender(
      <TopBar
        t={t}
        sidebarOpen={false}
        onToggleSidebar={vi.fn()}
        inspectorOpen={false}
        onToggleInspector={vi.fn()}
        terminalOpen={false}
        onToggleTerminal={vi.fn()}
        activeThreadId="th-1"
        sessionTitle="Subagents"
        activeAgent="codex"
        workspacePath="/repo"
        usage={null}
        onRefreshUsage={vi.fn()}
        subagents={[
          { id: 's-1', label: 'Done', status: 'completed' },
          { id: 's-2', label: 'Running', status: 'running', live: true },
        ]}
        onOpenSubagents={vi.fn()}
        hubStatus={{ connected: true, reconnecting: false }}
        onRetryHub={vi.fn()}
        onOpenPalette={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );
    expect(screen.getByRole('button', { name: /Subagent Activity: 1 Running/i })).toBeTruthy();
  });
});

describe('Phase 3 clearCompletedSubagents, unreadThreadIds, recentChats MRU, and smooth Load older', () => {
  it('clears ONLY explicit terminal statuses and persists dismissed IDs keyed by hostId:threadId', () => {
    expect(isClearableTerminalSubagentStatus('completed')).toBe(true);
    expect(isClearableTerminalSubagentStatus('invocationCompleted')).toBe(true);
    expect(isClearableTerminalSubagentStatus('failed')).toBe(true);
    expect(isClearableTerminalSubagentStatus('error')).toBe(true);
    expect(isClearableTerminalSubagentStatus('errored')).toBe(true);
    expect(isClearableTerminalSubagentStatus('interrupted')).toBe(true);
    expect(isClearableTerminalSubagentStatus('cancelled')).toBe(true);
    expect(isClearableTerminalSubagentStatus('shutdown')).toBe(true);
    expect(isClearableTerminalSubagentStatus('notFound')).toBe(true);
    expect(isClearableTerminalSubagentStatus('unknown')).toBe(false);
    expect(isClearableTerminalSubagentStatus('running')).toBe(false);
    expect(isClearableTerminalSubagentStatus('pendingInit')).toBe(false);
    expect(isClearableTerminalSubagentStatus('inProgress')).toBe(false);

    const items: SubagentItem[] = [
      { id: 's-run', label: 'Run', status: 'running', live: true },
      { id: 's-unk', label: 'Offline', status: 'unknown' },
      { id: 's-ok', label: 'Done', status: 'completed' },
      { id: 's-agy', label: 'Agy', status: 'invocationCompleted' },
      { id: 's-fail', label: 'Fail', status: 'failed' },
      { id: 's-err', label: 'Err', status: 'errored' },
      { id: 's-int', label: 'Int', status: 'interrupted' },
      { id: 's-can', label: 'Can', status: 'cancelled' },
      { id: 's-shut', label: 'Shut', status: 'shutdown' },
      { id: 's-nf', label: 'NF', status: 'notFound' },
    ];
    const { kept, clearedIds } = partitionClearableSubagents(items);
    expect(kept.map((x) => x.id)).toEqual(['s-run', 's-unk']);
    expect(clearedIds).toEqual(['s-ok', 's-agy', 's-fail', 's-err', 's-int', 's-can', 's-shut', 's-nf']);

    const key = dismissedSubagentKey('vps-1', 'thr-9');
    saveDismissedSubagents({ [key]: clearedIds });
    expect(window.localStorage.getItem(DISMISSED_SUBAGENTS_STORAGE_KEY)).toBeTruthy();
    expect(loadDismissedSubagents()[key]).toEqual(clearedIds);

    const onClear = vi.fn();
    const { rerender } = render(
      <SessionInspector
        t={t}
        client={null}
        connected
        activeThreadId="thr-9"
        activeAgent="codex"
        activeWorkspace="/repo"
        activeModel="m"
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        subagents={items}
        onClearCompletedSubagents={onClear}
        usage={null}
        goal={null}
        onGoalChanged={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    const clearBtn = screen.getByRole('button', { name: t.clearCompletedSubagents }) as HTMLButtonElement;
    expect(clearBtn.disabled).toBe(false);
    fireEvent.click(clearBtn);
    expect(onClear).toHaveBeenCalledTimes(1);

    // Antigravity invocationCompleted alone enables the Clear completed button
    rerender(
      <SessionInspector
        t={t}
        client={null}
        connected
        activeThreadId="thr-9"
        activeAgent="antigravity"
        activeWorkspace="/repo"
        activeModel="m"
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        subagents={[{ id: 's-agy', label: 'Reviewer', status: 'invocationCompleted' }]}
        onClearCompletedSubagents={onClear}
        usage={null}
        goal={null}
        onGoalChanged={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect((screen.getByRole('button', { name: t.clearCompletedSubagents }) as HTMLButtonElement).disabled).toBe(false);

    // Offline-only unknown items keep the button disabled (never cleared)
    rerender(
      <SessionInspector
        t={t}
        client={null}
        connected={false}
        activeThreadId="thr-9"
        activeAgent="codex"
        activeWorkspace="/repo"
        activeModel="m"
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        subagents={[{ id: 's-unk', label: 'Offline', status: 'unknown' }]}
        onClearCompletedSubagents={onClear}
        usage={null}
        goal={null}
        onGoalChanged={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect((screen.getByRole('button', { name: t.clearCompletedSubagents }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('triggers onMarkUnread on background turn/completed, turn/failed, and decision/required and caps MRU recentChats at 8', () => {
    const marked: string[] = [];
    const deps: HubEventDeps = {
      activeThreadRef: { current: 'th-active' },
      loadingThreadRef: { current: '' },
      activeOrchRunRef: { current: '' },
      activeHostRef: { current: 'local' },
      activeTurnIdRef: { current: '' },
      activeWorkspaceRef: { current: '/repo' },
      showArchivedRef: { current: false },
      pendingInterruptRef: { current: false },
      messagesRef: { current: [] },
      openGenRef: { current: 1 },
      knownDecisionThreadsRef: { current: new Map() },
      notifDedupRef: { current: { markResolved: vi.fn() } as unknown as HubEventDeps['notifDedupRef']['current'] },
      pushToastRef: { current: vi.fn() },
      setSessions: vi.fn(),
      setRunningThreadIds: vi.fn(),
      setDecisions: vi.fn(),
      setInAppNotifications: vi.fn(),
      setPendingPlan: vi.fn(),
      setUsage: vi.fn(),
      setOrchestratorRuns: vi.fn(),
      setActiveWorkspace: vi.fn(),
      setActiveModel: vi.fn(),
      setActiveEffort: vi.fn(),
      setActiveMode: vi.fn(),
      setPermissionState: vi.fn(),
      setGoal: vi.fn(),
      setActiveTurnId: vi.fn(),
      setPendingTurn: vi.fn(),
      setStoppingTurn: vi.fn(),
      setTurnStartedAt: vi.fn(),
      setMessages: vi.fn(),
      setPreviewCodeUpdatedNonce: vi.fn(),
      setPreviewTurnCompletedNonce: vi.fn(),
      resetToHome: vi.fn(),
      scheduleSessionsRefresh: vi.fn(),
      refreshCatalogueAndSessions: vi.fn().mockResolvedValue(undefined),
      dismissNotificationsForTarget: vi.fn(),
      evaluateAndEmitHubNotification: vi.fn(),
      onMarkUnread: (tid) => marked.push(tid),
      applyParsedOptions: vi.fn(),
      remoteArchivedToast: 'archived',
      remoteDeletedToast: 'deleted',
      remoteProjectDeletedToast: 'proj',
    };
    const ws = { call: vi.fn().mockResolvedValue({}) } as unknown as ModexWSClient;
    const emit = (ev: HubEventMsg) => dispatchHubEvent(ev, ws, deps);

    emit({ seq: 1, event: 'turn/completed', params: { threadId: 'th-bg-1', turn: { status: 'completed' } } });
    emit({ seq: 2, event: 'turn/failed', params: { threadId: 'th-bg-2' } });
    emit({ seq: 3, event: 'decision/required', params: { decision_id: 'd-1', thread_id: 'th-bg-3', method: 'approval' } });
    // Snapshot events must NOT mark unread
    emit({ seq: 4, snapshot: true, event: 'turn/completed', params: { threadId: 'th-snap' } });

    expect(marked).toEqual(['th-bg-1', 'th-bg-2', 'th-bg-3']);

    const sessions: SessionItem[] = Array.from({ length: 10 }, (_, idx) => ({
      id: `s-${idx}`,
      agent: 'codex',
      title: `Chat ${idx}`,
      workspace: '/repo',
      projectId: '',
      updatedAt: 1000 + idx,
      archived: idx === 9, // archived excluded!
    }));
    const merged = mergeRecentChatsCache([], 'vps-1', 'VPS 1', sessions);
    expect(merged).toHaveLength(8);
    expect(merged.some((x) => x.thread_id === 's-9')).toBe(false);
    expect(merged[0].thread_id).toBe('s-8');
    saveStoredRecentChats(merged);
    expect(window.localStorage.getItem(RECENT_CHATS_STORAGE_KEY)).toBeTruthy();
    expect(loadStoredRecentChats()).toHaveLength(8);
  });

  it('auto-prefetches Load older when scrollTop < 400 and restores scrollTop synchronously on prepend', () => {
    const onLoadOlder = vi.fn();
    const initial: ChatMessage[] = [
      { id: 'm-2', role: 'assistant', text: 'two', attachments: [], tools: [], createdAt: 2 },
      { id: 'm-3', role: 'assistant', text: 'three', attachments: [], tools: [], createdAt: 3 },
    ];
    const { container, rerender } = render(
      <ChatTranscript
        t={t}
        threadId="thr-scroll"
        messages={initial}
        loadingThread={false}
        loadingOlder={false}
        historyCursor="cur-1"
        client={null}
        onLoadOlder={onLoadOlder}
        onPreviewImage={vi.fn()}
      />,
    );

    const scroller = container.querySelector('.mx-transcript-scroll') as HTMLDivElement;
    expect(scroller.style.overflowAnchor).toBe('none');
    let sh = 1200;
    let st = 250;
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, get: () => sh });
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, get: () => 500 });
    Object.defineProperty(scroller, 'scrollTop', {
      configurable: true,
      get: () => st,
      set: (v: number) => {
        st = v;
      },
    });

    fireEvent.scroll(scroller);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    // Repeating scroll on the same cursor must NOT spam prefetch
    fireEvent.scroll(scroller);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    // Loading state renders fixed-height skeleton inside 40px top container
    rerender(
      <ChatTranscript
        t={t}
        threadId="thr-scroll"
        messages={initial}
        loadingThread={false}
        loadingOlder={true}
        historyCursor="cur-1"
        client={null}
        onLoadOlder={onLoadOlder}
        onPreviewImage={vi.fn()}
      />,
    );
    expect(screen.getByRole('status', { name: t.loadOlder }).querySelector('.mx-skeleton')).toBeTruthy();

    // Simulate prepending older message increasing scrollHeight by +600px
    sh = 1800;
    const prepended: ChatMessage[] = [
      { id: 'm-1', role: 'user', text: 'one', attachments: [], tools: [], createdAt: 1 },
      ...initial,
    ];
    act(() => {
      rerender(
        <ChatTranscript
          t={t}
          threadId="thr-scroll"
          messages={prepended}
          loadingThread={false}
          loadingOlder={false}
          historyCursor="cur-2"
          client={null}
          onLoadOlder={onLoadOlder}
          onPreviewImage={vi.fn()}
        />,
      );
    });

    // prevScrollTop (250) + (1800 - 1200) = 850
    expect(st).toBe(850);
  });

  it('preserves live scrollTop mid-fetch and restores scroll when older tools merge into head message', () => {
    const onLoadOlder = vi.fn();
    const initial: ChatMessage[] = [
      {
        id: 'm-head',
        role: 'assistant',
        text: 'Head answer',
        attachments: [],
        tools: [{ id: 't-2', kind: 'command', title: 'cmd 2', status: 'completed' }],
        createdAt: 2,
      },
    ];
    const { container, rerender } = render(
      <ChatTranscript
        t={t}
        threadId="thr-merge"
        messages={initial}
        loadingThread={false}
        loadingOlder={false}
        historyCursor="cur-1"
        client={null}
        onLoadOlder={onLoadOlder}
        onPreviewImage={vi.fn()}
      />,
    );

    const scroller = container.querySelector('.mx-transcript-scroll') as HTMLDivElement;
    let sh = 1000;
    let st = 240;
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, get: () => sh });
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, get: () => 500 });
    Object.defineProperty(scroller, 'scrollTop', {
      configurable: true,
      get: () => st,
      set: (v: number) => {
        st = v;
      },
    });

    // Trigger load at scrollTop=240, then user scrolls further up to 120 mid-fetch
    fireEvent.scroll(scroller);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    st = 120;
    fireEvent.scroll(scroller);

    // Prepending older message adds +400px -> live scrollTop (120) + 400 = 520 (no snap to 240)
    sh = 1400;
    const prepended: ChatMessage[] = [
      { id: 'u-0', role: 'user', text: 'Prompt', attachments: [], tools: [], createdAt: 1 },
      ...initial,
    ];
    act(() => {
      rerender(
        <ChatTranscript
          t={t}
          threadId="thr-merge"
          messages={prepended}
          loadingThread={false}
          loadingOlder={false}
          historyCursor="cur-2"
          client={null}
          onLoadOlder={onLoadOlder}
          onPreviewImage={vi.fn()}
        />,
      );
    });
    expect(st).toBe(520);

    // Now older tools merge into the existing head message (same id, tools.length 0 -> 1) adding +300px
    sh = 1700;
    const mergedHead: ChatMessage[] = [
      {
        ...prepended[0],
        tools: [{ id: 't-1', kind: 'command', title: 'cmd 1', status: 'completed' }],
      },
      prepended[1],
    ];
    act(() => {
      rerender(
        <ChatTranscript
          t={t}
          threadId="thr-merge"
          messages={mergedHead}
          loadingThread={false}
          loadingOlder={false}
          historyCursor="cur-3"
          client={null}
          onLoadOlder={onLoadOlder}
          onPreviewImage={vi.fn()}
        />,
      );
    });
    expect(st).toBe(820);
  });
});
