import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { CommandPalette } from '../components/CommandPalette';
import { Composer } from '../components/Composer';
import { Sidebar } from '../components/Sidebar';
import { useDesktopShortcuts } from '../hooks/useDesktopShortcuts';
import { stringsFor } from '../i18n/strings';
import {
  dequeueFollowUp,
  enqueueFollowUp,
  MAX_FOLLOW_UP_QUEUE,
  pruneFollowUpQueues,
  removeFollowUp,
  setFollowUpQueuePaused,
  shouldAutoDispatchFollowUp,
} from '../lib/followUpQueue';
import { DEFAULT_DESKTOP_KEYBINDINGS } from '../lib/keybindings';
import type { AgentInfo, SessionItem } from '../lib/types';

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
    const removed = removeFollowUp(paused, 'q1');
    expect(removed?.items.map((x) => x.id)).toEqual(['q2']);
    expect(removed?.paused).toBe(true);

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
  it('queues on Enter when busy without steer and rejects attachments while busy', () => {
    const onEnqueue = vi.fn().mockReturnValue(true);
    const onToast = vi.fn();
    const { rerender } = render(
      <Composer
        {...baseComposerProps()}
        draftText="follow up later"
        onEnqueueFollowUp={onEnqueue}
        onToast={onToast}
      />,
    );

    const queueBtn = screen.getByRole('button', { name: t.followUpQueueAction });
    fireEvent.click(queueBtn);
    expect(onEnqueue).toHaveBeenCalledWith('follow up later');

    rerender(
      <Composer
        {...baseComposerProps()}
        draftText="with file"
        attachments={[{ name: 'a.png', path: '/tmp/a.png', kind: 'image' }]}
        onEnqueueFollowUp={onEnqueue}
        onToast={onToast}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.followUpQueueAction }));
    expect(onToast).toHaveBeenCalledWith(t.followUpAttachmentsHint, true);
  });

  it('shows queue strip actions and offers non-steering Queue button + Alt+Enter when agent supports steer', () => {
    const onEnqueue = vi.fn().mockReturnValue(true);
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
        queuedFollowUps={[{ id: 'q1', text: 'run tests after', createdAt: 1 }]}
        followUpQueuePaused
        onEnqueueFollowUp={onEnqueue}
        onEditQueuedFollowUp={onEdit}
        onRemoveQueuedFollowUp={onRemove}
        onClearQueuedFollowUps={onClear}
        onDispatchNextFollowUp={onSendNext}
      />,
    );

    expect(screen.getByText(`${t.followUpQueueTitle} (1)`)).toBeTruthy();
    expect(screen.getByText(t.followUpPaused)).toBeTruthy();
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
    expect(onEnqueue).toHaveBeenCalledWith('do not steer');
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
