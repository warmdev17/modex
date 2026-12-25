import { useState } from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Sidebar } from '../components/Sidebar';
import { stringsFor } from '../i18n/strings';
import type { AgentInfo, ProjectItem, SessionItem } from '../lib/types';

const t = stringsFor('en');

const AGENTS: AgentInfo[] = [
  { id: 'codex', label: 'Codex', ready: true, capabilities: [] },
  { id: 'claude', label: 'Claude Code', ready: true, capabilities: [] },
];

const PROJECTS: ProjectItem[] = [
  { id: 'p1', name: 'Modex', root: '/work/modex', roots: ['/work/modex'], source: 'custom' },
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
});
