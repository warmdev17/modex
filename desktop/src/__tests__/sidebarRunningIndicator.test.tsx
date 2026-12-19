import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, renderHook, screen, within } from '@testing-library/react';
import { Sidebar } from '../components/Sidebar';
import { stringsFor } from '../i18n/strings';
import { dispatchHubEvent, type HubEventDeps } from '../state/hubEventReducer';
import { useThreadSessionActions, type UseThreadSessionActionsDeps } from '../state/useThreadSessionActions';
import type { ProjectItem, SessionItem } from '../lib/types';
import type { HubEventMsg, ModexWSClient } from '../lib/wsClient';

function makeSession(overrides: Partial<SessionItem>): SessionItem {
  return {
    id: overrides.id ?? 'thr-1',
    agent: overrides.agent ?? 'codex',
    title: overrides.title ?? 'Session',
    workspace: overrides.workspace ?? '/work/app',
    projectId: overrides.projectId ?? '',
    updatedAt: overrides.updatedAt ?? Date.now(),
    archived: overrides.archived ?? false,
  };
}

function makeReducerHarness(activeThreadId = 'thr-active') {
  let running = new Set<string>();
  const threadTurnEpochRef = { current: new Map<string, number>() };
  const setRunningThreadIds = vi.fn((updater: Set<string> | ((prev: Set<string>) => Set<string>)) => {
    running = typeof updater === 'function' ? updater(running) : updater;
  });
  const setActiveTurnId = vi.fn();
  const setPendingTurn = vi.fn();
  const setStoppingTurn = vi.fn();
  const setTurnStartedAt = vi.fn();

  const deps: HubEventDeps = {
    activeThreadRef: { current: activeThreadId },
    loadingThreadRef: { current: '' },
    activeOrchRunRef: { current: '' },
    activeHostRef: { current: 'local' },
    activeTurnIdRef: { current: '' },
    activeWorkspaceRef: { current: '/work/app' },
    showArchivedRef: { current: false },
    pendingInterruptRef: { current: false },
    messagesRef: { current: [] },
    openGenRef: { current: 1 },
    knownDecisionThreadsRef: { current: new Map() },
    threadTurnEpochRef,
    notifDedupRef: { current: { markResolved: vi.fn() } as unknown as HubEventDeps['notifDedupRef']['current'] },
    pushToastRef: { current: vi.fn() },
    setSessions: vi.fn(),
    setRunningThreadIds,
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
    setActiveTurnId,
    setPendingTurn,
    setStoppingTurn,
    setTurnStartedAt,
    setMessages: vi.fn(),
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
  };

  const wsClient = { call: vi.fn().mockResolvedValue({}) } as unknown as ModexWSClient;
  const emit = (ev: HubEventMsg) => dispatchHubEvent(ev, wsClient, deps);

  return {
    emit,
    getRunning: () => running,
    epochs: threadTurnEpochRef.current,
    setActiveTurnId,
    setPendingTurn,
    setStoppingTurn,
    setTurnStartedAt,
  };
}

describe('Desktop Sidebar running indicators', () => {
  const t = stringsFor('en');

  it('renders dot and labeled spinner on active and background running rows only', () => {
    const active = makeSession({ id: 'thr-a', title: 'Active Task' });
    const bgRunning = makeSession({ id: 'thr-b', title: 'Background Task', agent: 'antigravity' });
    const idle = makeSession({ id: 'thr-c', title: 'Idle Task', agent: 'opencode' });

    const { container } = render(
      <Sidebar
        t={t}
        client={null}
        projects={[]}
        sessions={[active, bgRunning, idle]}
        runningThreadIds={new Set(['thr-a', 'thr-b'])}
        activeThreadId="thr-a"
        showArchived={false}
        expandedProjects={[]}
        hostname="arch"
        versionStr="0.1.0"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    const activeRow = screen.getByText('Active Task').closest('.mx-session-row') as HTMLElement;
    const bgRow = screen.getByText('Background Task').closest('.mx-session-row') as HTMLElement;
    const idleRow = screen.getByText('Idle Task').closest('.mx-session-row') as HTMLElement;

    expect(activeRow.querySelector('.mx-session-running-dot')).not.toBeNull();
    expect(within(activeRow).getByRole('status', { name: `Active Task — ${t.working}` })).toBeTruthy();

    expect(bgRow.querySelector('.mx-session-running-dot')).not.toBeNull();
    expect(within(bgRow).getByRole('status', { name: `Background Task — ${t.working}` })).toBeTruthy();

    expect(idleRow.querySelector('.mx-session-running-dot')).toBeNull();
    expect(within(idleRow).queryByRole('status')).toBeNull();
    expect(container.querySelectorAll('.mx-session-spinner')).toHaveLength(2);
  });

  it('shows a compact spinner on a collapsed project with running child and hides it when expanded', () => {
    const project: ProjectItem = {
      id: 'proj-1',
      name: 'modex',
      root: '/work/modex',
      roots: ['/work/modex'],
      source: 'custom',
    };
    const child = makeSession({
      id: 'thr-child',
      title: 'Running Child',
      workspace: '/work/modex',
      projectId: 'proj-1',
    });

    const onToggleProject = vi.fn();
    const { rerender } = render(
      <Sidebar
        t={t}
        client={null}
        projects={[project]}
        sessions={[child]}
        runningThreadIds={new Set(['thr-child'])}
        activeThreadId=""
        showArchived={false}
        expandedProjects={[]}
        hostname="arch"
        versionStr="0.1.0"
        onSetShowArchived={vi.fn()}
        onToggleProject={onToggleProject}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    const projectRow = screen.getByText('modex').closest('.mx-project-row') as HTMLElement;
    expect(within(projectRow).getByRole('status', { name: `modex — ${t.working}` })).toBeTruthy();
    expect(projectRow.querySelector('.mx-session-running-dot')).toBeNull();
    fireEvent.click(projectRow);
    expect(onToggleProject).toHaveBeenCalledWith('proj-1');

    rerender(
      <Sidebar
        t={t}
        client={null}
        projects={[project]}
        sessions={[child]}
        runningThreadIds={new Set(['thr-child'])}
        activeThreadId=""
        showArchived={false}
        expandedProjects={['proj-1']}
        hostname="arch"
        versionStr="0.1.0"
        onSetShowArchived={vi.fn()}
        onToggleProject={onToggleProject}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    const expandedProjectRow = screen.getByText('modex').closest('.mx-project-row') as HTMLElement;
    expect(within(expandedProjectRow).queryByRole('status')).toBeNull();
    const childRow = screen.getByText('Running Child').closest('.mx-session-row') as HTMLElement;
    expect(within(childRow).getByRole('status', { name: `Running Child — ${t.working}` })).toBeTruthy();
  });

  it('tracks background thread activity, guards subagents/snapshots, unifies terminal errors, and bumps epochs', () => {
    const h = makeReducerHarness('thr-active');

    // Background turn/started and mid-turn events (including patchUpdated/summaryPartAdded/plan delta).
    h.emit({ seq: 1, event: 'turn/started', params: { threadId: 'thr-bg-1', turn: { id: 't1' } } });
    h.emit({ seq: 2, event: 'item/agentMessage/delta', params: { threadId: 'thr-bg-2', delta: 'hi' } });
    h.emit({ seq: 3, event: 'item/fileChange/patchUpdated', params: { threadId: 'thr-bg-3' } });
    h.emit({ seq: 4, event: 'item/reasoning/summaryPartAdded', params: { threadId: 'thr-bg-4' } });
    h.emit({ seq: 5, event: 'item/plan/delta', params: { threadId: 'thr-bg-5', delta: 'step' } });
    expect([...h.getRunning()].sort()).toEqual(['thr-bg-1', 'thr-bg-2', 'thr-bg-3', 'thr-bg-4', 'thr-bg-5']);
    expect(h.epochs.get('thr-bg-1')).toBe(1);

    // Subagent/internal and snapshot events are ignored.
    h.emit({ seq: 6, event: 'turn/started', params: { threadId: 'agy-sub:child-1', turn: { id: 's1' } } });
    h.emit({ seq: 7, event: 'turn/started', params: { threadId: 'cc-sub:child-2', turn: { id: 's2' } } });
    h.emit({ seq: 8, event: 'turn/started', params: { threadId: 'oc-sub:child-3', turn: { id: 's3' } } });
    h.emit({ seq: 9, event: 'turn/started', params: { threadId: 'thr-sub', is_subagent: true, turn: { id: 's4' } } });
    h.emit({ seq: 10, event: 'turn/started', params: { threadId: 'thr-orch', is_orch_step: true, turn: { id: 's5' } } });
    h.emit({ seq: 11, event: 'turn/started', params: { threadId: 'thr-child', parent_thread_id: 'thr-parent', turn: { id: 's6' } } });
    h.emit({ seq: 12, snapshot: true, event: 'turn/started', params: { threadId: 'thr-snap', turn: { id: 'sn1' } } });
    expect([...h.getRunning()].sort()).toEqual(['thr-bg-1', 'thr-bg-2', 'thr-bg-3', 'thr-bg-4', 'thr-bg-5']);

    // Errors with willRetry=true or omitted preserve running state; explicit willRetry=false clears.
    h.emit({ seq: 13, event: 'error', params: { threadId: 'thr-bg-1', willRetry: true, message: 'retry' } });
    h.emit({ seq: 14, event: 'error', params: { threadId: 'thr-bg-1', message: 'warning' } });
    expect(h.getRunning().has('thr-bg-1')).toBe(true);
    h.emit({ seq: 15, event: 'error', params: { threadId: 'thr-bg-1', willRetry: false, message: 'fatal' } });
    expect(h.getRunning().has('thr-bg-1')).toBe(false);
    expect(h.epochs.get('thr-bg-1')).toBe(2);

    // Active thread explicit willRetry=false also clears active turn flags symmetrically.
    h.emit({ seq: 16, event: 'turn/started', params: { threadId: 'thr-active', turn: { id: 'ta' } } });
    h.setActiveTurnId.mockClear();
    h.setPendingTurn.mockClear();
    h.emit({ seq: 17, event: 'error', params: { threadId: 'thr-active', willRetry: false, message: 'fatal' } });
    expect(h.getRunning().has('thr-active')).toBe(false);
    expect(h.setActiveTurnId).toHaveBeenCalledWith('');
    expect(h.setPendingTurn).toHaveBeenCalledWith(false);

    // turn/completed clears and late item/completed does NOT resurrect the spinner.
    h.emit({ seq: 18, event: 'turn/completed', params: { threadId: 'thr-bg-2', turn: { id: 't2', status: 'completed' } } });
    expect(h.getRunning().has('thr-bg-2')).toBe(false);
    expect(h.epochs.get('thr-bg-2')).toBe(1);
    h.emit({ seq: 19, event: 'item/completed', params: { threadId: 'thr-bg-2', item: { id: 'i2', type: 'commandExecution' } } });
    expect(h.getRunning().has('thr-bg-2')).toBe(false);

    // thread/closed clears.
    h.emit({ seq: 20, event: 'thread/closed', params: { threadId: 'thr-bg-3' } });
    expect(h.getRunning().has('thr-bg-3')).toBe(false);
    expect(h.epochs.get('thr-bg-3')).toBe(1);

    // threads/updated deleted, archived, and project_deleted all clear and bump epochs.
    h.emit({ seq: 21, event: 'threads/updated', params: { action: 'deleted', thread_id: 'thr-bg-4' } });
    h.emit({ seq: 22, event: 'threads/updated', params: { action: 'archived', thread_id: 'thr-bg-5' } });
    h.emit({ seq: 23, event: 'turn/started', params: { threadId: 'thr-proj' } });
    h.emit({ seq: 24, event: 'threads/updated', params: { action: 'project_deleted', deleted_threads: ['thr-proj'] } });
    expect(h.getRunning().size).toBe(0);
    expect(h.epochs.get('thr-proj')).toBe(2);
  });

  it('clears runningThreadIds and active turn flags on completed turn/start and stale interruptTurn', async () => {
    let running = new Set<string>();
    const setRunningThreadIds = vi.fn((updater: Set<string> | ((prev: Set<string>) => Set<string>)) => {
      running = typeof updater === 'function' ? updater(running) : updater;
    });
    const setActiveTurnId = vi.fn();
    const setPendingTurn = vi.fn();
    const setStoppingTurn = vi.fn();
    const setTurnStartedAt = vi.fn();

    const call = vi.fn(async (method: string) => {
      if (method === 'turn/start') return { turn: { id: 't-fast', status: 'completed' } };
      if (method === 'turn/interrupt') throw new Error('turn is no longer active');
      return {};
    });

    const deps: UseThreadSessionActionsDeps = {
      t,
      clientRef: { current: { call } as unknown as ModexWSClient },
      openGenRef: { current: 1 },
      activeThreadRef: { current: 'thr-1' },
      pendingInterruptRef: { current: false },
      agents: [{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }],
      models: [],
      defaultWorkspace: '/work/app',
      homeAgent: 'codex',
      homeWorkspace: '/work/app',
      homeProjectId: '',
      homeModel: '',
      homeEffort: '',
      homeMode: 'default',
      homePermissionMode: 'host-default',
      activeThreadId: 'thr-1',
      activeAgent: 'codex',
      activeWorkspace: '/work/app',
      activeModel: '',
      activeEffort: '',
      activeMode: 'default',
      activeTurnId: 't-stuck',
      historyCursor: null,
      pendingTurn: false,
      stoppingTurn: false,
      draftText: 'hello',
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
      setPendingTurn,
      setStoppingTurn,
      setTurnStartedAt,
      setActiveTurnId,
      setRunningThreadIds,
      setMessages: vi.fn(),
      setHistoryCursor: vi.fn(),
      setUsage: vi.fn(),
      setLoadingUsage: vi.fn(),
      setTakeoverPrompt: vi.fn(),
      selectHomeModel: vi.fn(),
      applyParsedOptions: vi.fn(),
      scheduleSessionsRefresh: vi.fn(),
      pushToast: vi.fn(),
    };

    const { result, rerender } = renderHook((p: UseThreadSessionActionsDeps) => useThreadSessionActions(p), {
      initialProps: { ...deps, activeTurnId: '' },
    });

    await act(async () => {
      await result.current.sendPrompt();
    });
    expect(running.has('thr-1')).toBe(false);
    expect(setPendingTurn).toHaveBeenLastCalledWith(false);
    expect(setActiveTurnId).toHaveBeenLastCalledWith('');

    running = new Set(['thr-1']);
    setPendingTurn.mockClear();
    setActiveTurnId.mockClear();
    rerender({ ...deps, activeTurnId: 't-stuck' });
    await act(async () => {
      await result.current.interruptTurn();
    });
    expect(running.has('thr-1')).toBe(false);
    expect(setActiveTurnId).toHaveBeenCalledWith('');
    expect(setPendingTurn).toHaveBeenCalledWith(false);
  });
});
