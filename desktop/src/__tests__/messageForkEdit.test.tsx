import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { MessageBubble } from '../components/MessageBubble';
import { stringsFor } from '../i18n/strings';
import { decodeHistoryMessages } from '../lib/parsers';
import type { ChatMessage } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';
import { dispatchHubEvent, type HubEventDeps } from '../state/hubEventReducer';
import { useThreadSessionActions } from '../state/useThreadSessionActions';

const t = stringsFor('en');

function makeHubDeps(initialMessages: ChatMessage[] = []) {
  let msgs = initialMessages;
  const setMessages = vi.fn((updater: ChatMessage[] | ((prev: ChatMessage[]) => ChatMessage[])) => {
    msgs = typeof updater === 'function' ? updater(msgs) : updater;
  });
  const deps = {
    activeThreadRef: { current: 'th-1' },
    loadingThreadRef: { current: '' },
    activeOrchRunRef: { current: '' },
    activeHostRef: { current: 'local' },
    activeTurnIdRef: { current: 'turn-1' },
    activeWorkspaceRef: { current: '/repo' },
    showArchivedRef: { current: false },
    pendingInterruptRef: { current: false },
    messagesRef: { current: msgs },
    openGenRef: { current: 1 },
    knownDecisionThreadsRef: { current: new Map<string, string>() },
    notifDedupRef: { current: { markResolved: vi.fn() } },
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
    setMessages,
    setPreviewCodeUpdatedNonce: vi.fn(),
    setPreviewTurnCompletedNonce: vi.fn(),
    resetToHome: vi.fn(),
    scheduleSessionsRefresh: vi.fn(),
    refreshCatalogueAndSessions: vi.fn().mockResolvedValue(undefined),
    dismissNotificationsForTarget: vi.fn(),
    evaluateAndEmitHubNotification: vi.fn(),
    applyParsedOptions: vi.fn(),
    remoteArchivedToast: 'archived',
    remoteDeletedToast: 'deleted',
    remoteProjectDeletedToast: 'project deleted',
  } as unknown as HubEventDeps;

  return { deps, getMessages: () => msgs };
}

describe('nativeMessageId decoding and preservation', () => {
  it('decodes snake_case and camelCase native message IDs and keeps them across tool merge', () => {
    const decoded = decodeHistoryMessages([
      { id: 'cmd-1', role: 'command', command: 'ls', status: 'completed' },
      { id: 'a1', role: 'assistant', text: 'Done', native_message_id: 'native-snake-1' },
      { id: 'a2', role: 'assistant', text: 'Next', nativeMessageId: 'native-camel-2' },
      { id: 'a3', role: 'assistant', text: 'Blank', native_message_id: '   ' },
    ]);
    expect(decoded).toHaveLength(3);
    expect(decoded[0].nativeMessageId).toBe('native-snake-1');
    expect(decoded[1].nativeMessageId).toBe('native-camel-2');
    expect(decoded[2].nativeMessageId).toBeUndefined();
  });

  it('preserves nativeMessageId across streaming delta, item/completed, and turn/completed', () => {
    const { deps, getMessages } = makeHubDeps();
    const ws = { call: vi.fn().mockResolvedValue({}) } as unknown as ModexWSClient;

    dispatchHubEvent(
      {
        seq: 1,
        event: 'item/agentMessage/delta',
        params: { threadId: 'th-1', itemId: 'item-1', delta: 'Hel', nativeMessageId: 'native-99' },
      },
      ws,
      deps,
    );
    expect(getMessages()[0].nativeMessageId).toBe('native-99');

    dispatchHubEvent(
      {
        seq: 2,
        event: 'item/completed',
        params: { threadId: 'th-1', item: { id: 'item-1', type: 'agentMessage', text: 'Hello world' } },
      },
      ws,
      deps,
    );
    expect(getMessages()[0].nativeMessageId).toBe('native-99');

    dispatchHubEvent(
      {
        seq: 3,
        event: 'turn/completed',
        params: { threadId: 'th-1', turn: { id: 'turn-1', status: 'completed' } },
      },
      ws,
      deps,
    );
    expect(getMessages()[0].nativeMessageId).toBe('native-99');
    expect(getMessages()[0].streaming).toBe(false);

    const late = makeHubDeps();
    dispatchHubEvent(
      {
        seq: 10,
        event: 'item/agentMessage/delta',
        params: { threadId: 'th-1', itemId: 'item-2', delta: 'Hi' },
      },
      ws,
      late.deps,
    );
    expect(late.getMessages()[0].nativeMessageId).toBeUndefined();
    dispatchHubEvent(
      {
        seq: 11,
        event: 'item/completed',
        params: {
          threadId: 'th-1',
          item: { id: 'item-2', type: 'agentMessage', text: 'Hi there', native_message_id: 'native-late-4' },
        },
      },
      ws,
      late.deps,
    );
    expect(late.getMessages()[0].nativeMessageId).toBe('native-late-4');
  });
});

describe('MessageBubble copy, edit & resend, and fork from here', () => {
  it('renders Edit & resend on user message and Copy Markdown with toast feedback', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    const onEditAndResend = vi.fn();
    const onToast = vi.fn();

    render(
      <MessageBubble
        t={t}
        msg={{ id: 'u1', role: 'user', text: 'Refactor router', attachments: [], tools: [], createdAt: 1 }}
        client={null}
        onPreviewImage={vi.fn()}
        onEditAndResend={onEditAndResend}
        onToast={onToast}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: t.editAndResend }));
    expect(onEditAndResend).toHaveBeenCalledWith('Refactor router');

    fireEvent.click(screen.getByRole('button', { name: t.copy }));
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('Refactor router');
      expect(onToast).toHaveBeenCalledWith(t.copiedMarkdownToast);
    });
  });

  it('shows Fork from here only when nativeMessageId, connected, idle, and handler are satisfied', () => {
    const onForkFromMessage = vi.fn();
    const baseAssistant: ChatMessage = {
      id: 'a1',
      role: 'assistant',
      text: 'Ready to fork',
      attachments: [],
      tools: [],
      nativeMessageId: 'native-42',
      streaming: false,
      createdAt: 1,
    };

    const { rerender } = render(
      <MessageBubble
        t={t}
        msg={baseAssistant}
        connected
        isBusy={false}
        loadingThread={false}
        client={null}
        onPreviewImage={vi.fn()}
        onForkFromMessage={onForkFromMessage}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.forkFromHere }));
    expect(onForkFromMessage).toHaveBeenCalledWith('native-42');

    // Busy hides Fork
    rerender(
      <MessageBubble
        t={t}
        msg={baseAssistant}
        connected
        isBusy
        loadingThread={false}
        client={null}
        onPreviewImage={vi.fn()}
        onForkFromMessage={onForkFromMessage}
      />,
    );
    expect(screen.queryByRole('button', { name: t.forkFromHere })).toBeNull();

    // Disconnected hides Fork
    rerender(
      <MessageBubble
        t={t}
        msg={baseAssistant}
        connected={false}
        isBusy={false}
        loadingThread={false}
        client={null}
        onPreviewImage={vi.fn()}
        onForkFromMessage={onForkFromMessage}
      />,
    );
    expect(screen.queryByRole('button', { name: t.forkFromHere })).toBeNull();

    // Missing nativeMessageId hides Fork
    rerender(
      <MessageBubble
        t={t}
        msg={{ ...baseAssistant, nativeMessageId: undefined }}
        connected
        isBusy={false}
        loadingThread={false}
        client={null}
        onPreviewImage={vi.fn()}
        onForkFromMessage={onForkFromMessage}
      />,
    );
    expect(screen.queryByRole('button', { name: t.forkFromHere })).toBeNull();
  });
});

describe('useThreadSessionActions forkFromMessage', () => {
  function setupHook(overrides: {
    call?: ReturnType<typeof vi.fn>;
    connected?: boolean;
    loadingThread?: boolean;
    activeTurnId?: string;
    activeThreadId?: string;
  } = {}) {
    const call = overrides.call ?? vi.fn().mockResolvedValue({ thread: { id: 'forked-1', workspace: '/repo' } });
    const pushToast = vi.fn();
    const openThread = vi.fn().mockResolvedValue(undefined);
    const refreshCatalogueAndSessions = vi.fn().mockResolvedValue(undefined);
    const ws = { call } as unknown as ModexWSClient;

    const hook = renderHook(() =>
      useThreadSessionActions({
        t,
        clientRef: { current: ws },
        openGenRef: { current: 1 },
        activeThreadRef: { current: overrides.activeThreadId ?? 'th-1' },
        pendingInterruptRef: { current: false },
        agents: [],
        models: [],
        defaultWorkspace: '/repo',
        homeAgent: 'codex',
        homeWorkspace: '/repo',
        homeProjectId: '',
        homeModel: '',
        homeEffort: '',
        homeMode: 'default',
        homePermissionMode: 'host-default',
        activeThreadId: overrides.activeThreadId ?? 'th-1',
        activeAgent: 'codex',
        activeWorkspace: '/repo',
        activeModel: '',
        activeEffort: '',
        activeMode: 'default',
        activeTurnId: overrides.activeTurnId ?? '',
        historyCursor: null,
        pendingTurn: false,
        stoppingTurn: false,
        draftText: '',
        attachments: [],
        setHomeModel: vi.fn(),
        setHomeEffort: vi.fn(),
        setHomeMode: vi.fn(),
        setActiveThreadId: vi.fn(),
        setActiveAgent: vi.fn(),
        setActiveWorkspace: vi.fn(),
        setActiveModel: vi.fn(),
        setActiveEffort: vi.fn(),
        setActiveMode: vi.fn(),
        setModeOptions: vi.fn(),
        setPermissionState: vi.fn(),
        setDrafts: vi.fn(),
        setAttachments: vi.fn(),
        setPendingTurn: vi.fn(),
        setStoppingTurn: vi.fn(),
        setTurnStartedAt: vi.fn(),
        setActiveTurnId: vi.fn(),
        setRunningThreadIds: vi.fn(),
        setMessages: vi.fn(),
        setHistoryCursor: vi.fn(),
        setUsage: vi.fn(),
        setLoadingUsage: vi.fn(),
        setTakeoverPrompt: vi.fn(),
        selectHomeModel: vi.fn(),
        applyParsedOptions: vi.fn(),
        scheduleSessionsRefresh: vi.fn(),
        pushToast,
        connected: overrides.connected ?? true,
        loadingThread: overrides.loadingThread ?? false,
        refreshCatalogueAndSessions,
        openThread,
      }),
    );

    return { hook, call, pushToast, openThread, refreshCatalogueAndSessions };
  }

  it('calls threads/fork with message_id, refreshes catalogue, opens forked thread, and toasts', async () => {
    const { hook, call, pushToast, openThread, refreshCatalogueAndSessions } = setupHook();

    let forkedId = '';
    await act(async () => {
      forkedId = await hook.result.current.forkFromMessage('  native-77  ');
    });

    expect(forkedId).toBe('forked-1');
    expect(call).toHaveBeenCalledWith('threads/fork', {
      thread_id: 'th-1',
      workspace: '/repo',
      message_id: 'native-77',
    });
    expect(refreshCatalogueAndSessions).toHaveBeenCalledTimes(1);
    expect(openThread).toHaveBeenCalledWith('forked-1', { agent: 'codex', workspace: '/repo' });
    expect(pushToast).toHaveBeenCalledWith(t.forkedConversationToast);
  });

  it('guards against disconnected, busy, loadingThread, and empty messageId, and reports RPC errors', async () => {
    const disconnected = setupHook({ connected: false });
    await act(async () => {
      expect(await disconnected.hook.result.current.forkFromMessage('native-1')).toBe('');
    });
    expect(disconnected.call).not.toHaveBeenCalled();

    const busy = setupHook({ activeTurnId: 'turn-1' });
    await act(async () => {
      expect(await busy.hook.result.current.forkFromMessage('native-1')).toBe('');
    });
    expect(busy.call).not.toHaveBeenCalled();

    const loading = setupHook({ loadingThread: true });
    await act(async () => {
      expect(await loading.hook.result.current.forkFromMessage('native-1')).toBe('');
    });
    expect(loading.call).not.toHaveBeenCalled();

    const emptyMsg = setupHook();
    await act(async () => {
      expect(await emptyMsg.hook.result.current.forkFromMessage('   ')).toBe('');
    });
    expect(emptyMsg.call).not.toHaveBeenCalled();

    const failing = setupHook({ call: vi.fn().mockRejectedValue(new Error('Fork rejected')) });
    await act(async () => {
      expect(await failing.hook.result.current.forkFromMessage('native-1')).toBe('');
    });
    expect(failing.pushToast).toHaveBeenCalledWith('Fork rejected', true);
    expect(failing.openThread).not.toHaveBeenCalled();

    const flatRes = setupHook({ call: vi.fn().mockResolvedValue({ thread: { id: '' }, id: 'flat-fork-9' }) });
    await act(async () => {
      expect(await flatRes.hook.result.current.forkFromMessage('native-1')).toBe('flat-fork-9');
    });
    expect(flatRes.openThread).toHaveBeenCalledWith('flat-fork-9', { agent: 'codex', workspace: '/repo' });
  });
});
