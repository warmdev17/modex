import { useRef, useState } from 'react';
import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CommandPalette } from '../components/CommandPalette';
import { Composer } from '../components/Composer';
import { Sidebar } from '../components/Sidebar';
import { useDesktopShortcuts } from '../hooks/useDesktopShortcuts';
import { stringsFor } from '../i18n/strings';
import {
  dequeueFollowUp,
  enqueueFollowUp,
  MAX_FOLLOW_UP_QUEUE,
  moveFollowUp,
  pruneFollowUpQueues,
  removeFollowUp,
  setFollowUpQueuePaused,
  shouldAutoDispatchFollowUp,
  toggleFollowUpQueuePaused,
} from '../lib/followUpQueue';
import { DEFAULT_DESKTOP_KEYBINDINGS } from '../lib/keybindings';
import { useFollowUpQueue } from '../state/useFollowUpQueue';
import type { AgentInfo, DecisionItem, PendingPlanItem, SessionItem } from '../lib/types';

const t = stringsFor('en');

const AGENTS: AgentInfo[] = [
  { id: 'codex', label: 'Codex', ready: true, capabilities: ['steer'] },
  { id: 'antigravity', label: 'Antigravity', ready: true, capabilities: [] },
];

const SESSIONS: SessionItem[] = [
  { id: 's1', agent: 'codex', title: 'Alpha chat', workspace: '/work/a', projectId: '', updatedAt: Date.now() },
];

function baseComposerProps() {
  return {
    t,
    client: null,
    activeThreadId: 's1',
    activeAgent: 'antigravity',
    agents: AGENTS,
    workspace: '/work/a',
    models: [],
    activeModel: '',
    activeEffort: '',
    activeMode: 'default',
    availableModes: ['default', 'plan'],
    modeOptions: [],
    thoughtOptions: [],
    plannerOption: null,
    executorOption: null,
    permissionState: null,
    activeTurnId: 'turn-1',
    pendingTurn: false,
    stoppingTurn: false,
    draftText: '',
    attachments: [],
    slashCommands: [],
    onChangeDraft: vi.fn(),
    onChangeAttachments: vi.fn(),
    onSend: vi.fn(),
    onInterrupt: vi.fn(),
    onChangeModel: vi.fn(),
    onChangeEffort: vi.fn(),
    onChangeMode: vi.fn(),
    onChangeOption: vi.fn(),
    onLoadPermissions: vi.fn(),
    onChangePermissionProfile: vi.fn(),
    onToggleTerminal: vi.fn(),
    onToggleInspector: vi.fn(),
    onOpenSettings: vi.fn(),
    onPreviewImage: vi.fn(),
    onToast: vi.fn(),
  };
}

describe('Follow-up prompt queue engine', () => {
  it('enqueues, caps at MAX_FOLLOW_UP_QUEUE, ignores blanks, dequeues, removes, pauses, and prunes', () => {
    const empty = enqueueFollowUp(undefined, '   ');
    expect(empty.added).toBeNull();
    expect(empty.queue.items).toHaveLength(0);

    let q = enqueueFollowUp(undefined, 'first', { id: 'q1', now: 1 }).queue;
    q = enqueueFollowUp(q, 'second', { id: 'q2', now: 2 }).queue;
    expect(q.items.map((x) => x.text)).toEqual(['first', 'second']);

    const paused = setFollowUpQueuePaused(q, true);
    expect(paused?.paused).toBe(true);
    expect(toggleFollowUpQueuePaused(paused)?.paused).toBe(false);
    expect(toggleFollowUpQueuePaused(undefined)).toBeUndefined();
    const removed = removeFollowUp(paused, 'q1');
    expect(removed?.items.map((x) => x.id)).toEqual(['q2']);
    expect(removed?.paused).toBe(true);

    const attOnly = enqueueFollowUp(undefined, '   ', {
      id: 'att-1',
      now: 3,
      attachments: [{ name: 'shot.png', path: '/tmp/shot.png', kind: 'image' }],
    });
    expect(attOnly.added?.text).toBe('');
    expect(attOnly.added?.attachments).toEqual([{ name: 'shot.png', path: '/tmp/shot.png', kind: 'image' }]);

    const dq = dequeueFollowUp(removed);
    expect(dq.item?.text).toBe('second');
    expect(dq.queue).toBeUndefined();

    let full = enqueueFollowUp(undefined, 'p0', { id: 'i0' }).queue;
    for (let i = 1; i < MAX_FOLLOW_UP_QUEUE; i++) {
      full = enqueueFollowUp(full, `p${i}`, { id: `i${i}` }).queue;
    }
    expect(full.items).toHaveLength(MAX_FOLLOW_UP_QUEUE);
    expect(enqueueFollowUp(full, 'overflow').added).toBeNull();

    const pruned = pruneFollowUpQueues({ s1: full, s2: q }, ['s1']);
    expect(Object.keys(pruned)).toEqual(['s2']);
  });

  it('guards auto-dispatch strictly behind connected, idle, unblocked, unpaused, non-empty state', () => {
    const ok = {
      connected: true,
      busy: false,
      hasPendingDecision: false,
      hasPendingPlan: false,
      paused: false,
      queueLength: 1,
    };
    expect(shouldAutoDispatchFollowUp(ok)).toBe(true);
    expect(shouldAutoDispatchFollowUp({ ...ok, connected: false })).toBe(false);
    expect(shouldAutoDispatchFollowUp({ ...ok, busy: true })).toBe(false);
    expect(shouldAutoDispatchFollowUp({ ...ok, hasPendingDecision: true })).toBe(false);
    expect(shouldAutoDispatchFollowUp({ ...ok, hasPendingPlan: true })).toBe(false);
    expect(shouldAutoDispatchFollowUp({ ...ok, paused: true })).toBe(false);
    expect(shouldAutoDispatchFollowUp({ ...ok, queueLength: 0 })).toBe(false);
  });
});

describe('Composer follow-up queue UI', () => {
  it('queues on Enter when busy without steer and accepts text+attachments and attachment-only drafts', () => {
    const onEnqueue = vi.fn().mockReturnValue(true);
    const onChangeAttachments = vi.fn();
    const onToast = vi.fn();
    const { rerender } = render(
      <Composer
        {...baseComposerProps()}
        draftText="follow up later"
        onEnqueueFollowUp={onEnqueue}
        onChangeAttachments={onChangeAttachments}
        onToast={onToast}
      />,
    );

    const queueBtn = screen.getByRole('button', { name: t.followUpQueueAction });
    fireEvent.click(queueBtn);
    expect(onEnqueue).toHaveBeenCalledWith('follow up later', []);

    const sampleAtt = [{ name: 'a.png', path: '/tmp/a.png', kind: 'image' as const }];
    rerender(
      <Composer
        {...baseComposerProps()}
        draftText="with file"
        attachments={sampleAtt}
        onEnqueueFollowUp={onEnqueue}
        onChangeAttachments={onChangeAttachments}
        onToast={onToast}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.followUpQueueAction }));
    expect(onEnqueue).toHaveBeenLastCalledWith('with file', sampleAtt);
    expect(onChangeAttachments).toHaveBeenCalledWith([]);

    rerender(
      <Composer
        {...baseComposerProps()}
        draftText="   "
        attachments={sampleAtt}
        onEnqueueFollowUp={onEnqueue}
        onChangeAttachments={onChangeAttachments}
        onToast={onToast}
      />,
    );
    const attQueueBtn = screen.getByRole('button', { name: t.followUpQueueAction }) as HTMLButtonElement;
    expect(attQueueBtn.disabled).toBe(false);
    fireEvent.click(attQueueBtn);
    expect(onEnqueue).toHaveBeenLastCalledWith('', sampleAtt);
  });

  it('shows queue strip actions including Pause/Resume and attachment badges, plus Alt+Enter on steer-capable agents', () => {
    const onEnqueue = vi.fn().mockReturnValue(true);
    const onTogglePause = vi.fn();
    const onEdit = vi.fn();
    const onRemove = vi.fn();
    const onClear = vi.fn();
    const onSendNext = vi.fn();
    render(
      <Composer
        {...baseComposerProps()}
        activeAgent="codex"
        activeTurnId=""
        draftText="queue me"
        queuedFollowUps={[
          {
            id: 'q1',
            text: 'run tests after',
            createdAt: 1,
            attachments: [{ name: 'shot.png', path: '/tmp/shot.png', kind: 'image' }],
          },
        ]}
        followUpQueuePaused
        onEnqueueFollowUp={onEnqueue}
        onToggleFollowUpQueuePaused={onTogglePause}
        onEditQueuedFollowUp={onEdit}
        onRemoveQueuedFollowUp={onRemove}
        onClearQueuedFollowUps={onClear}
        onDispatchNextFollowUp={onSendNext}
      />,
    );

    expect(screen.getByText(`${t.followUpQueueTitle} (1)`)).toBeTruthy();
    const resumeBtn = screen.getByRole('button', { name: t.followUpResume });
    expect(resumeBtn.getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(resumeBtn);
    expect(onTogglePause).toHaveBeenCalledTimes(1);
    expect(screen.getByTitle('shot.png')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.followUpEdit }));
    expect(onEdit).toHaveBeenCalledWith('q1');
    fireEvent.click(screen.getByRole('button', { name: t.followUpRemove }));
    expect(onRemove).toHaveBeenCalledWith('q1');
    fireEvent.click(screen.getByRole('button', { name: t.followUpClear }));
    expect(onClear).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('button', { name: t.followUpSendNext }));
    expect(onSendNext).toHaveBeenCalledTimes(1);

    const { rerender } = render(
      <Composer
        {...baseComposerProps()}
        activeAgent="codex"
        activeTurnId="turn-9"
        draftText="do not steer"
        onEnqueueFollowUp={onEnqueue}
      />,
    );
    const textarea = screen.getAllByRole('textbox').at(-1) as HTMLTextAreaElement;
    fireEvent.keyDown(textarea, { key: 'Enter', altKey: true });
    expect(onEnqueue).toHaveBeenCalledWith('do not steer', []);
    rerender(
      <Composer
        {...baseComposerProps()}
        activeAgent="codex"
        activeTurnId="turn-9"
        draftText="still typing"
        onEnqueueFollowUp={onEnqueue}
      />,
    );
    expect(screen.getByRole('button', { name: t.followUpQueueAction })).toBeTruthy();
  });
});

describe('Mark all read and MRU quick-switch shortcuts', () => {
  it('exposes Mark all read chip in Sidebar and action in CommandPalette when unread exists', () => {
    const onMarkAllRead = vi.fn();
    const { unmount } = render(
      <Sidebar
        t={t}
        client={null}
        agents={AGENTS}
        projects={[]}
        sessions={SESSIONS}
        unreadThreadIds={new Set(['s1'])}
        activeThreadId=""
        showArchived={false}
        expandedProjects={[]}
        hostname="devbox"
        versionStr="0.1.0-dev.122"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onMarkAllRead={onMarkAllRead}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: t.markAllRead }));
    expect(onMarkAllRead).toHaveBeenCalledTimes(1);
    unmount();

    render(
      <CommandPalette
        t={t}
        open
        agents={AGENTS}
        sessions={SESSIONS}
        unreadCount={1}
        onClose={vi.fn()}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onMarkAllRead={onMarkAllRead}
        onToggleTerminal={vi.fn()}
        onToggleThemeMode={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: new RegExp(t.markAllRead) }));
    expect(onMarkAllRead).toHaveBeenCalledTimes(2);
  });

  it('dispatches Ctrl+Tab and Alt+Left/Right shortcuts to MRU switch and session history', () => {
    const onPrev = vi.fn();
    const onNav = vi.fn();
    function ShortcutHarness() {
      useDesktopShortcuts({
        keybindings: DEFAULT_DESKTOP_KEYBINDINGS,
        previewSupported: false,
        paletteOpen: false,
        projectModalOpen: false,
        orchModalOpen: false,
        settingsOpen: false,
        takeoverConfirmOpen: false,
        lightboxOpen: false,
        activeOrchRunId: '',
        activeTurnId: '',
        pendingTurn: false,
        cycleModeListLength: 0,
        cycleMode: vi.fn(),
        setPaletteOpen: vi.fn(),
        setPreviewOpen: vi.fn(),
        onToggleTerminal: vi.fn(),
        onToggleSidebar: vi.fn(),
        onToggleInspector: vi.fn(),
        onAdjustZoom: vi.fn(),
        onResetZoom: vi.fn(),
        onResetToHome: vi.fn(),
        onInterruptTurn: vi.fn(),
        onSwitchPreviousSession: onPrev,
        onNavigateSessionHistory: onNav,
      });
      return null;
    }
    render(<ShortcutHarness />);

    fireEvent.keyDown(window, { key: 'Tab', ctrlKey: true });
    expect(onPrev).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: 'ArrowLeft', altKey: true });
    expect(onNav).toHaveBeenCalledWith(-1);

    fireEvent.keyDown(window, { key: 'ArrowRight', altKey: true });
    expect(onNav).toHaveBeenCalledWith(1);
  });
});

describe('useFollowUpQueue real hook integration', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('enqueues synchronously, reorders, caps at 10 without false full toast, pauses on failure, and auto-dispatches', async () => {
    vi.useFakeTimers();
    const activeThreadRef = { current: 's1' };
    const activeTurnIdRef = { current: 'turn-1' };
    const pendingTurnRef = { current: false };
    const hubConnectedRef = { current: true };
    const decisionsRef = { current: [] as DecisionItem[] };
    const pendingPlanRef = { current: null as PendingPlanItem | null };
    const sendPrompt = vi.fn(async () => undefined);
    const sendPromptRef = { current: sendPrompt };
    const pushToast = vi.fn();
    const pushToastRef = { current: pushToast };
    const onRestoreDraft = vi.fn();

    const { result, rerender } = renderHook(
      ({ decisions, pendingPlan }: { decisions: DecisionItem[]; pendingPlan: PendingPlanItem | null }) =>
        useFollowUpQueue({
          activeThreadId: 's1',
          activeThreadRef,
          activeTurnIdRef,
          pendingTurnRef,
          hubConnectedRef,
          decisions,
          decisionsRef,
          pendingPlan,
          pendingPlanRef,
          sendPromptRef,
          pushToastRef,
          onRestoreDraft,
          queuedToast: t.followUpQueuedToast,
          queueFullToast: t.followUpQueueFullToast,
          settleDelayMs: 60,
        }),
      { initialProps: { decisions: [] as DecisionItem[], pendingPlan: null as PendingPlanItem | null } },
    );

    // Regression guard: item #1 returns true synchronously & NEVER emits full toast
    let added = false;
    act(() => {
      added = result.current.enqueueFollowUp('first');
    });
    expect(added).toBe(true);
    expect(pushToast).toHaveBeenLastCalledWith(t.followUpQueuedToast);
    expect(result.current.activeFollowUpQueue.items.map((x) => x.text)).toEqual(['first']);

    // Enqueue 2nd & reorder synchronously
    act(() => {
      result.current.enqueueFollowUp('second');
    });
    const secondId = result.current.activeFollowUpQueue.items[1].id;
    act(() => {
      result.current.moveQueuedFollowUp(secondId, 'up');
    });
    expect(result.current.activeFollowUpQueue.items.map((x) => x.text)).toEqual(['second', 'first']);

    // Pure moveFollowUp boundary guards
    const moved = moveFollowUp(result.current.activeFollowUpQueue, result.current.activeFollowUpQueue.items[0].id, 'up');
    expect(moved).toBe(result.current.activeFollowUpQueue);

    // Edit restores draft & attachments & removes item synchronously
    act(() => {
      result.current.editQueuedFollowUp(result.current.activeFollowUpQueue.items[0].id);
    });
    expect(onRestoreDraft).toHaveBeenCalledWith('s1', 'second', undefined);
    expect(result.current.activeFollowUpQueue.items.map((x) => x.text)).toEqual(['first']);

    // Fill to MAX_FOLLOW_UP_QUEUE (10) -> only item #11 triggers full toast
    act(() => {
      for (let i = 2; i <= MAX_FOLLOW_UP_QUEUE; i++) {
        expect(result.current.enqueueFollowUp(`msg-${i}`)).toBe(true);
      }
      expect(result.current.enqueueFollowUp('overflow')).toBe(false);
    });
    expect(result.current.activeFollowUpQueue.items).toHaveLength(MAX_FOLLOW_UP_QUEUE);
    expect(pushToast).toHaveBeenLastCalledWith(t.followUpQueueFullToast, true);

    // Clear and re-enqueue for failure pause + completed auto-dispatch check
    act(() => {
      result.current.clearQueuedFollowUps();
    });
    expect(result.current.activeFollowUpQueue.items).toHaveLength(0);
    act(() => {
      result.current.enqueueFollowUp('run-me-next');
      result.current.handleTurnSettled('s1', 'failed');
    });
    expect(result.current.activeFollowUpQueue.paused).toBe(true);

    // Unpause via new clear+enqueue & simulate decision block pause
    act(() => {
      result.current.clearQueuedFollowUps();
      result.current.enqueueFollowUp('after-decision');
    });
    decisionsRef.current = [{ id: 'd1', threadId: 's1', method: 'approval', reason: 'Approve', command: '', choices: [], questions: [] }];
    rerender({ decisions: decisionsRef.current, pendingPlan: null });
    expect(result.current.activeFollowUpQueue.paused).toBe(true);

    // Clear block & verify auto-dispatch after settleDelayMs
    decisionsRef.current = [];
    rerender({ decisions: [], pendingPlan: null });
    act(() => {
      result.current.clearQueuedFollowUps();
      result.current.enqueueFollowUp('auto-go');
      activeTurnIdRef.current = '';
      result.current.handleTurnSettled('s1', 'completed');
    });
    expect(sendPrompt).not.toHaveBeenCalled();
    await act(async () => {
      vi.advanceTimersByTime(65);
    });
    expect(sendPrompt).toHaveBeenCalledWith('auto-go', []);
    expect(result.current.activeFollowUpQueue.items).toHaveLength(0);

    // Pause toggle + attachment restoration on edit
    const sampleAtt = [{ name: 'plan.png', path: '/tmp/plan.png', kind: 'image' as const }];
    act(() => {
      activeTurnIdRef.current = 'turn-2';
      result.current.enqueueFollowUp('with-pic', sampleAtt);
      result.current.toggleFollowUpPaused();
    });
    expect(result.current.activeFollowUpQueue.paused).toBe(true);
    act(() => {
      result.current.toggleFollowUpPaused();
    });
    expect(result.current.activeFollowUpQueue.paused).toBe(false);
    act(() => {
      result.current.editQueuedFollowUp(result.current.activeFollowUpQueue.items[0].id);
    });
    expect(onRestoreDraft).toHaveBeenLastCalledWith('s1', 'with-pic', sampleAtt);
  });

  it('supports Ctrl+Shift+Enter queue shortcut on steer-capable runtime and Move Up/Down buttons', () => {
    const onEnqueue = vi.fn(() => true);
    const onMove = vi.fn();
    render(
      <Composer
        {...baseComposerProps()}
        activeAgent="codex"
        activeTurnId="turn-9"
        draftText="queued via shortcut"
        queuedFollowUps={[
          { id: 'q1', text: 'First queued', createdAt: 1 },
          { id: 'q2', text: 'Second queued', createdAt: 2 },
        ]}
        onEnqueueFollowUp={onEnqueue}
        onMoveQueuedFollowUp={onMove}
      />,
    );
    const textarea = screen.getByRole('textbox');
    fireEvent.keyDown(textarea, { key: 'Enter', ctrlKey: true, shiftKey: true });
    expect(onEnqueue).toHaveBeenCalledWith('queued via shortcut', []);

    const upBtns = screen.getAllByRole('button', { name: t.followUpMoveUp });
    const downBtns = screen.getAllByRole('button', { name: t.followUpMoveDown });
    expect((upBtns[0] as HTMLButtonElement).disabled).toBe(true);
    expect((downBtns[1] as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(upBtns[1]);
    expect(onMove).toHaveBeenCalledWith('q2', 'up');
    fireEvent.click(downBtns[0]);
    expect(onMove).toHaveBeenCalledWith('q1', 'down');
  });

  it('syncs edited follow-up prompt text into the Composer textarea synchronously', () => {
    function StatefulHarness() {
      const [drafts, setDrafts] = useState<Record<string, string>>({});
      const activeThreadRef = useRef('s1');
      const activeTurnIdRef = useRef('turn-1');
      const pendingTurnRef = useRef(false);
      const hubConnectedRef = useRef(true);
      const decisionsRef = useRef<DecisionItem[]>([]);
      const pendingPlanRef = useRef<PendingPlanItem | null>(null);
      const sendPromptRef = useRef(async () => undefined);
      const pushToastRef = useRef(() => undefined);
      const queue = useFollowUpQueue({
        activeThreadId: 's1',
        activeThreadRef,
        activeTurnIdRef,
        pendingTurnRef,
        hubConnectedRef,
        decisions: [],
        decisionsRef,
        pendingPlan: null,
        pendingPlanRef,
        sendPromptRef,
        pushToastRef,
        onRestoreDraft: (tid, text) => setDrafts((prev) => ({ ...prev, [tid]: text })),
        queuedToast: t.followUpQueuedToast,
        queueFullToast: t.followUpQueueFullToast,
      });
      return (
        <Composer
          {...baseComposerProps()}
          draftText={drafts.s1 ?? ''}
          onChangeDraft={(next) => setDrafts((prev) => ({ ...prev, s1: next }))}
          queuedFollowUps={queue.activeFollowUpQueue.items}
          followUpQueuePaused={queue.activeFollowUpQueue.paused}
          onEnqueueFollowUp={queue.enqueueFollowUp}
          onMoveQueuedFollowUp={queue.moveQueuedFollowUp}
          onEditQueuedFollowUp={queue.editQueuedFollowUp}
        />
      );
    }

    render(<StatefulHarness />);
    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;

    fireEvent.change(textarea, { target: { value: 'first' } });
    fireEvent.click(screen.getByRole('button', { name: t.followUpQueueAction }));
    fireEvent.change(textarea, { target: { value: 'second' } });
    fireEvent.click(screen.getByRole('button', { name: t.followUpQueueAction }));

    const upBtns = screen.getAllByRole('button', { name: t.followUpMoveUp });
    fireEvent.click(upBtns[1]);

    const editBtns = screen.getAllByRole('button', { name: t.followUpEdit });
    fireEvent.click(editBtns[0]);

    expect(textarea.value).toBe('second');
    const queuedTexts = Array.from(document.querySelectorAll('.mx-followup-text')).map((el) => el.textContent);
    expect(queuedTexts).toEqual(['first']);
  });
});
