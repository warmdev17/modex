import { useState } from 'react';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Sidebar } from '../components/Sidebar';
import { stringsFor } from '../i18n/strings';
import { dispatchHubEvent, type HubEventDeps } from '../state/hubEventReducer';
import type { AgentInfo, ProjectItem, SessionItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

const t = stringsFor('en');

const AGENTS: AgentInfo[] = [
  { id: 'codex', label: 'Codex', ready: true, capabilities: [] },
  { id: 'claude', label: 'Claude Code', ready: true, capabilities: [] },
];

const PROJECTS: ProjectItem[] = [
  { id: 'p1', name: 'Modex', root: '/work/modex', roots: ['/work/modex'], source: 'modex' },
];

const SESSIONS: SessionItem[] = [
  { id: 's1', agent: 'codex', title: 'Fix sidebar rail', workspace: '/work/modex', projectId: 'p1', updatedAt: Date.now() - 1000 },
  { id: 's2', agent: 'claude', title: 'Audit relay auth', workspace: '/work/relay', projectId: '', updatedAt: Date.now() - 2000 },
  { id: 's3', agent: 'codex', title: 'Polish transcript', workspace: '/work/modex', projectId: 'p1', updatedAt: Date.now() - 3000 },
];

function SidebarHarness({
  initialPinned = [],
  sessions = SESSIONS,
  running = new Set<string>(),
  unread = new Set<string>(),
  showArchived = false,
}: {
  initialPinned?: string[];
  sessions?: SessionItem[];
  running?: Set<string>;
  unread?: Set<string>;
  showArchived?: boolean;
}) {
  const [pinned, setPinned] = useState<string[]>(initialPinned);
  const togglePin = (id: string) =>
    setPinned((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [id, ...prev]));
  return (
    <Sidebar
      t={t}
      client={null}
      agents={AGENTS}
      projects={PROJECTS}
      sessions={sessions}
      runningThreadIds={running}
      unreadThreadIds={unread}
      pinnedThreadIds={pinned}
      activeThreadId="s3"
      showArchived={showArchived}
      expandedProjects={['p1']}
      hostname="devbox"
      versionStr="0.1.0-dev.120"
      onSetShowArchived={vi.fn()}
      onToggleProject={vi.fn()}
      onTogglePinThread={togglePin}
      onNewChat={vi.fn()}
      onNewProject={vi.fn()}
      onSelectSession={vi.fn()}
      onRefresh={vi.fn()}
      onToast={vi.fn()}
    />
  );
}

describe('Sidebar power-filter chips and pin favorite chats', () => {
  it('hides filter chips when single agent and no running/unread sessions', () => {
    render(
      <SidebarHarness
        sessions={[SESSIONS[0], SESSIONS[2]]}
        running={new Set()}
        unread={new Set()}
      />,
    );
    expect(screen.queryByRole('button', { name: t.filterAll })).toBeNull();
    expect(screen.queryByRole('button', { name: new RegExp(t.filterRunning) })).toBeNull();
    expect(screen.queryByRole('button', { name: new RegExp(t.filterUnread) })).toBeNull();
  });

  it('composes Running, Unread, Agent chips with text search and shows empty filtered message', () => {
    render(
      <SidebarHarness
        running={new Set(['s1'])}
        unread={new Set(['s2'])}
      />,
    );

    const runningChip = screen.getByRole('button', { name: new RegExp(`^${t.filterRunning}`) });
    const unreadChip = screen.getByRole('button', { name: new RegExp(`^${t.filterUnread}`) });
    const claudeChip = screen.getByRole('button', { name: 'Claude Code' });
    const allChip = screen.getByRole('button', { name: t.filterAll });

    // Filter Running -> only s1 visible.
    fireEvent.click(runningChip);
    expect(screen.getByText('Fix sidebar rail')).toBeTruthy();
    expect(screen.queryByText('Audit relay auth')).toBeNull();
    expect(screen.queryByText('Polish transcript')).toBeNull();

    // Compose with Claude Code agent chip -> empty filtered state.
    fireEvent.click(claudeChip);
    expect(screen.getByText(t.noFilteredSessions)).toBeTruthy();

    // Clear via All -> everything returns.
    fireEvent.click(allChip);
    expect(screen.getByText('Fix sidebar rail')).toBeTruthy();
    expect(screen.getByText('Audit relay auth')).toBeTruthy();
    expect(screen.getByText('Polish transcript')).toBeTruthy();

    // Unread chip + text search composition.
    fireEvent.click(unreadChip);
    expect(screen.getByText('Audit relay auth')).toBeTruthy();
    expect(screen.queryByText('Fix sidebar rail')).toBeNull();

    const searchInput = screen.getByPlaceholderText(t.searchSessions);
    fireEvent.change(searchInput, { target: { value: 'relay' } });
    expect(screen.getByText('Audit relay auth')).toBeTruthy();
    fireEvent.change(searchInput, { target: { value: 'nonexistent' } });
    expect(screen.getByText(t.noFilteredSessions)).toBeTruthy();
  });

  it('pins and unpins sessions via context menu, groups in PINNED without duplicating rows, and hides on archived', () => {
    const { container, rerender } = render(
      <SidebarHarness initialPinned={['s2']} unread={new Set(['s2'])} />,
    );

    // s2 is in PINNED section and NOT duplicated in Recents.
    expect(screen.getByText(t.pinnedSection)).toBeTruthy();
    expect(screen.getAllByText('Audit relay auth')).toHaveLength(1);
    const pinnedRow = screen.getByText('Audit relay auth').closest('.mx-session-row') as HTMLElement;
    expect(pinnedRow.classList.contains('pinned')).toBe(true);
    expect(within(pinnedRow).getByLabelText(t.pinnedBadge)).toBeTruthy();
    expect(within(pinnedRow).getByLabelText(t.filterUnread)).toBeTruthy();

    // Pin s1 from its project row menu -> moves into PINNED without duplicate.
    const s1Row = screen.getByText('Fix sidebar rail').closest('.mx-session-row') as HTMLElement;
    fireEvent.click(within(s1Row).getByRole('button', { name: 'Session actions' }));
    fireEvent.click(screen.getByRole('button', { name: t.pinSession }));
    expect(screen.getAllByText('Fix sidebar rail')).toHaveLength(1);
    const pinnedRows = container.querySelectorAll('.mx-session-row.pinned');
    expect(pinnedRows).toHaveLength(2);
    expect(pinnedRows[0].textContent).toContain('Fix sidebar rail');
    expect(pinnedRows[1].textContent).toContain('Audit relay auth');

    // Unpin s2 -> moves back to Recents.
    fireEvent.click(within(pinnedRow).getByRole('button', { name: 'Session actions' }));
    fireEvent.click(screen.getByRole('button', { name: t.unpinSession }));
    expect(container.querySelectorAll('.mx-session-row.pinned')).toHaveLength(1);
    expect(screen.getByText('Audit relay auth')).toBeTruthy();

    // Archived view hides chips and PINNED section.
    rerender(
      <SidebarHarness
        initialPinned={['s1']}
        running={new Set(['s1'])}
        unread={new Set(['s2'])}
        showArchived
      />,
    );
    expect(screen.queryByText(t.pinnedSection)).toBeNull();
    expect(screen.queryByRole('button', { name: t.filterAll })).toBeNull();
  });

  it('allows deleting non-custom projects via row button and context menu with cascade confirmation and cleanup', async () => {
    const projects: ProjectItem[] = [
      { id: 'p-modex', name: 'Modex Core', root: '/work/modex', roots: ['/work/modex'], source: 'modex' },
      { id: 'p-agy', name: 'AGY App', root: '/work/agy', roots: ['/work/agy'], source: 'antigravity' },
      { id: 'p-codex', name: 'Codex Lab', root: '/work/codex', roots: ['/work/codex'], source: 'codex' },
    ];
    const sessions: SessionItem[] = [
      { id: 's1', agent: 'codex', title: 'Modex thread', workspace: '/work/modex', projectId: 'p-modex', updatedAt: Date.now() },
      { id: 's2', agent: 'antigravity', title: 'AGY thread', workspace: '/work/agy', projectId: 'p-agy', updatedAt: Date.now() },
    ];
    const call = vi.fn().mockResolvedValue({ deleted: true, project_id: 'p-modex', deleted_threads: ['s1', 's-archived'] });
    const client = { call } as unknown as ModexWSClient;
    const onPrunePinnedThreads = vi.fn();
    const onRemoveExpandedProject = vi.fn();
    const onRefresh = vi.fn();

    render(
      <Sidebar
        t={t}
        client={client}
        agents={AGENTS}
        projects={projects}
        sessions={sessions}
        pinnedThreadIds={['s1', 's2']}
        activeThreadId=""
        showArchived={false}
        expandedProjects={['p-modex', 'p-agy']}
        hostname="devbox"
        versionStr="0.1.0-dev.120"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onPrunePinnedThreads={onPrunePinnedThreads}
        onRemoveExpandedProject={onRemoveExpandedProject}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={onRefresh}
        onToast={vi.fn()}
      />,
    );

    // Every project source exposes a Delete project button.
    expect(screen.getByRole('button', { name: `${t.deleteProjectAction} Modex Core` })).toBeTruthy();
    expect(screen.getByRole('button', { name: `${t.deleteProjectAction} AGY App` })).toBeTruthy();
    expect(screen.getByRole('button', { name: `${t.deleteProjectAction} Codex Lab` })).toBeTruthy();

    // Delete via row button -> bilingual cascade warning + files kept.
    fireEvent.click(screen.getByRole('button', { name: `${t.deleteProjectAction} Modex Core` }));
    expect(screen.getByText(t.deleteProjectTitle)).toBeTruthy();
    expect(screen.getByText(t.deleteProjectConfirm('Modex Core', '/work/modex'))).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: t.deleteProjectAction }));
    await waitFor(() => {
      expect(call).toHaveBeenCalledWith('projects/delete', { project_id: 'p-modex', confirm: true });
    });
    expect(onPrunePinnedThreads).toHaveBeenCalledWith(expect.arrayContaining(['s1', 's-archived']));
    expect(onRemoveExpandedProject).toHaveBeenCalledWith('p-modex');
    expect(onRefresh).toHaveBeenCalledTimes(1);

    // Delete an antigravity project via right-click context menu.
    call.mockResolvedValueOnce({ deleted: true, project_id: 'p-agy', deleted_threads: [] });
    const agyRow = screen.getByText('AGY App').closest('.mx-project-row') as HTMLElement;
    fireEvent.contextMenu(agyRow, { clientX: 120, clientY: 160 });
    const menuBtn = screen.getByRole('button', { name: t.deleteProjectAction });
    fireEvent.click(menuBtn);
    expect(screen.getByText(t.deleteProjectConfirm('AGY App', '/work/agy'))).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.deleteProjectAction }));
    await waitFor(() => {
      expect(call).toHaveBeenCalledWith('projects/delete', { project_id: 'p-agy', confirm: true });
    });
    expect(onPrunePinnedThreads).toHaveBeenCalledWith(['s2']);
    expect(onRemoveExpandedProject).toHaveBeenCalledWith('p-agy');
    expect(onRefresh).toHaveBeenCalledTimes(2);
  });

  it('prunes pinned threads and expanded project state on threads/updated delete events', () => {
    const onPrunePinnedThreads = vi.fn();
    const onRemoveExpandedProject = vi.fn();
    const deps: HubEventDeps = {
      activeThreadRef: { current: '' },
      loadingThreadRef: { current: '' },
      activeOrchRunRef: { current: '' },
      activeHostRef: { current: 'local' },
      activeTurnIdRef: { current: '' },
      activeWorkspaceRef: { current: '/work/modex' },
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
      onPrunePinnedThreads,
      onRemoveExpandedProject,
      applyParsedOptions: vi.fn(),
      remoteArchivedToast: 'archived',
      remoteDeletedToast: 'deleted',
      remoteProjectDeletedToast: 'project deleted',
    };
    const wsClient = { call: vi.fn().mockResolvedValue({}) } as unknown as ModexWSClient;

    dispatchHubEvent(
      { seq: 1, event: 'threads/updated', params: { action: 'deleted', thread_id: 's1' } },
      wsClient,
      deps,
    );
    expect(onPrunePinnedThreads).toHaveBeenCalledWith(['s1']);

    dispatchHubEvent(
      {
        seq: 2,
        event: 'threads/updated',
        params: { action: 'project_deleted', project_id: 'p-agy', deleted_threads: ['s2', 's3'] },
      },
      wsClient,
      deps,
    );
    expect(onPrunePinnedThreads).toHaveBeenCalledWith(['s2', 's3']);
    expect(onRemoveExpandedProject).toHaveBeenCalledWith('p-agy');
  });

  it('filters out empty projects, recents, and orchestrator under active status, agent, search, and pinned filters', () => {
    const projects: ProjectItem[] = [
      { id: 'p-modex', name: 'Modex', root: '/work/modex', roots: ['/work/modex'], source: 'modex' },
      { id: 'p-idle', name: 'IdleApp', root: '/work/idle', roots: ['/work/idle'], source: 'modex' },
      { id: 'p-empty', name: 'EmptyProj', root: '/work/empty', roots: ['/work/empty'], source: 'modex' },
    ];
    const sessions: SessionItem[] = [
      { id: 's1', agent: 'codex', title: 'Live turn', workspace: '/work/modex', projectId: 'p-modex', updatedAt: Date.now() - 1000 },
      { id: 's4', agent: 'codex', title: 'Quiet turn', workspace: '/work/idle', projectId: 'p-idle', updatedAt: Date.now() - 2000 },
      { id: 's2', agent: 'claude', title: 'Claude standalone', workspace: '/work/relay', projectId: '', updatedAt: Date.now() - 3000 },
    ];

    const { container, rerender } = render(
      <Sidebar
        t={t}
        client={null}
        agents={AGENTS}
        projects={projects}
        sessions={sessions}
        runningThreadIds={new Set(['s1'])}
        unreadThreadIds={new Set()}
        pinnedThreadIds={[]}
        orchestratorSupported
        orchestratorRuns={[
          {
            id: 'orch-1',
            title: 'Idle pipeline',
            goal: 'Old run',
            workspace: '/work/modex',
            status: 'completed',
            steps: [],
          },
        ]}
        activeThreadId=""
        showArchived={false}
        expandedProjects={[]}
        hostname="devbox"
        versionStr="0.1.0-dev.121"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(container.querySelectorAll('.mx-project-group')).toHaveLength(3);

    // Filter Running -> hides IdleApp, EmptyProj, empty RECENTS 0, and completed Orchestrator run; auto-expands Modex.
    fireEvent.click(screen.getByRole('button', { name: new RegExp(`^${t.filterRunning}`) }));
    expect(container.querySelectorAll('.mx-project-group')).toHaveLength(1);
    expect(screen.getByText('Modex')).toBeTruthy();
    expect(screen.queryByText('IdleApp')).toBeNull();
    expect(screen.queryByText('EmptyProj')).toBeNull();
    expect(screen.getByText('Live turn')).toBeTruthy();
    expect(screen.queryByText(t.recentsSection)).toBeNull();
    expect(screen.queryByText(t.orchestratorSection)).toBeNull();
    const projectsHeader = screen.getByText(t.projectsSection).closest('.mx-section-label') as HTMLElement;
    expect(within(projectsHeader).getByText('1')).toBeTruthy();

    // Composing Running + search "IdleApp" hides IdleApp (no running session) and shows noFilteredSessions.
    const searchInput = screen.getByPlaceholderText(t.searchSessions);
    fireEvent.change(searchInput, { target: { value: 'IdleApp' } });
    expect(screen.queryByText(t.projectsSection)).toBeNull();
    expect(screen.getByText(t.noFilteredSessions)).toBeTruthy();

    // Clear Running (All), keep search "IdleApp" -> project name matches IdleApp only.
    fireEvent.click(screen.getByRole('button', { name: t.filterAll }));
    expect(container.querySelectorAll('.mx-project-group')).toHaveLength(1);
    expect(screen.getByText('IdleApp')).toBeTruthy();
    expect(screen.queryByText('Modex')).toBeNull();
    expect(screen.queryByText('EmptyProj')).toBeNull();

    // Clear search, filter Claude Code -> 0 matching projects so PROJECTS section hides while Recents shows Claude standalone.
    fireEvent.change(searchInput, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Claude Code' }));
    expect(screen.queryByText(t.projectsSection)).toBeNull();
    expect(screen.getByText('Claude standalone')).toBeTruthy();

    // Reset to All, then pin Modex's sole running chat and filter Running -> Modex MUST NOT render as an empty 0-count folder.
    fireEvent.click(screen.getByRole('button', { name: t.filterAll }));
    rerender(
      <Sidebar
        t={t}
        client={null}
        agents={AGENTS}
        projects={projects}
        sessions={sessions}
        runningThreadIds={new Set(['s1'])}
        unreadThreadIds={new Set()}
        pinnedThreadIds={['s1']}
        activeThreadId=""
        showArchived={false}
        expandedProjects={[]}
        hostname="devbox"
        versionStr="0.1.0-dev.121"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: new RegExp(`^${t.filterRunning}`) }));
    expect(screen.getByText(t.pinnedSection)).toBeTruthy();
    expect(screen.getByText('Live turn')).toBeTruthy();
    expect(screen.queryByText(t.projectsSection)).toBeNull();
    expect(screen.queryByText(t.recentsSection)).toBeNull();
  });

  it('collapses entire PROJECTS section with running indicator, auto-expands on search, and collapses open folders', () => {
    const onCollapseAllProjects = vi.fn();
    const { container, rerender } = render(
      <Sidebar
        t={t}
        client={null}
        agents={AGENTS}
        projects={PROJECTS}
        sessions={[
          { id: 's1', agent: 'codex', title: 'Inside Modex', workspace: '/work/modex', projectId: 'p1', updatedAt: Date.now() },
          { id: 's2', agent: 'claude', title: 'Regular chat', workspace: '/work/misc', projectId: '', updatedAt: Date.now() - 1000 },
        ]}
        runningThreadIds={new Set(['s1'])}
        unreadThreadIds={new Set()}
        activeThreadId=""
        showArchived={false}
        expandedProjects={['p1']}
        hostname="devbox"
        versionStr="0.1.0-dev.128"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onCollapseAllProjects={onCollapseAllProjects}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    const collapseFoldersBtn = screen.getByRole('button', { name: t.collapseAllProjects });
    fireEvent.click(collapseFoldersBtn);
    expect(onCollapseAllProjects).toHaveBeenCalledTimes(1);

    const sectionToggle = screen.getByRole('button', { name: t.collapseProjectsSection });
    expect(sectionToggle.getAttribute('aria-expanded')).toBe('true');
    expect(container.querySelectorAll('.mx-project-group')).toHaveLength(PROJECTS.length);

    // Collapse entire PROJECTS section -> hides all project rows, shows running spinner, keeps RECENTS visible.
    fireEvent.click(sectionToggle);
    expect(container.querySelectorAll('.mx-project-group')).toHaveLength(0);
    expect(screen.getByText('Regular chat')).toBeTruthy();
    const expandedToggle = screen.getByRole('button', { name: t.expandProjectsSection });
    expect(expandedToggle.getAttribute('aria-expanded')).toBe('false');
    expect(within(expandedToggle).getByRole('status')).toBeTruthy();
    expect(screen.queryByRole('button', { name: t.collapseAllProjects })).toBeNull();

    // Active search auto-shows matching projects even while PROJECTS section is collapsed.
    const searchInput = screen.getByPlaceholderText(t.searchSessions);
    fireEvent.change(searchInput, { target: { value: 'Inside Modex' } });
    expect(container.querySelectorAll('.mx-project-group')).toHaveLength(1);
    expect(screen.getByText('Inside Modex')).toBeTruthy();

    // Clearing search returns to collapsed state; with 0 expanded folders, Collapse open folders button stays hidden.
    fireEvent.change(searchInput, { target: { value: '' } });
    rerender(
      <Sidebar
        t={t}
        client={null}
        agents={AGENTS}
        projects={PROJECTS}
        sessions={[
          { id: 's1', agent: 'codex', title: 'Inside Modex', workspace: '/work/modex', projectId: 'p1', updatedAt: Date.now() },
        ]}
        runningThreadIds={new Set()}
        unreadThreadIds={new Set()}
        activeThreadId=""
        showArchived={false}
        expandedProjects={[]}
        projectsCollapsed={false}
        hostname="devbox"
        versionStr="0.1.0-dev.128"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onCollapseAllProjects={onCollapseAllProjects}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect(screen.queryByRole('button', { name: t.collapseAllProjects })).toBeNull();
  });
});
