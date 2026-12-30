import { useEffect, useMemo, useState } from 'react';
import { ChevronsDownUp, Columns2, Download, Pin, PinOff, ScanSearch, ShieldAlert } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import { ConfirmDialog } from './ConfirmDialog';
import {
  SidebarFilterChips,
  SidebarOrchestratorRow,
  SidebarProjectGroup,
  SidebarSessionRow,
  filterSidebarProjects,
  type SidebarStatusFilter,
} from './SidebarHelpers';
import { Skeleton } from './Skeleton';
import type { SidebarPositionChoice } from '../theme/applyTheme';
import type { Dict } from '../i18n/strings';
import { isOrchestratorRunActive } from '../lib/parsers';
import type { ModexWSClient } from '../lib/wsClient';
import type { AgentInfo, OrchestratorRun, ProjectItem, SessionItem } from '../lib/types';

export { filterSidebarProjects };

const EMPTY_RUNNING_THREADS: ReadonlySet<string> = new Set();
const EMPTY_PINNED_THREADS: string[] = [];

interface SidebarProps {
  t: Dict;
  client: ModexWSClient | null;
  agents?: AgentInfo[];
  projects: ProjectItem[];
  sessions: SessionItem[];
  runningThreadIds?: ReadonlySet<string>;
  unreadThreadIds?: ReadonlySet<string>;
  pinnedThreadIds?: string[];
  orchestratorRuns?: OrchestratorRun[];
  orchestratorSupported?: boolean;
  loading?: boolean;
  position?: SidebarPositionChoice;
  activeThreadId: string;
  activeOrchRunId?: string;
  showArchived: boolean;
  expandedProjects: string[];
  projectsCollapsed?: boolean;
  hostname: string;
  versionStr: string;
  desktopUpdateVersion?: string;
  onOpenDesktopUpdate?: () => void;
  onSetShowArchived: (val: boolean) => void;
  onToggleProject: (projectId: string) => void;
  onToggleProjectsCollapsed?: () => void;
  onCollapseAllProjects?: () => void;
  onTogglePinThread?: (threadId: string) => void;
  onPrunePinnedThreads?: (threadIds: string[]) => void;
  onRemoveExpandedProject?: (projectId: string) => void;
  onMarkAllRead?: () => void;
  onNewChat: () => void;
  onNewProject: () => void;
  onSelectSession: (session: SessionItem) => void;
  onOpenInSplitPane?: (session: SessionItem) => void;
  onSelectOrchestratorRun?: (runId: string) => void;
  onDeleteOrchestratorRun?: (runId: string) => Promise<boolean | void> | void;
  onNewOrchestratorRun?: () => void;
  onTakeoverSession?: (session: SessionItem) => Promise<boolean>;
  onOpenGlobalSearch?: () => void;
  onRefresh: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function Sidebar({
  t,
  client,
  agents = [],
  projects,
  sessions,
  runningThreadIds = EMPTY_RUNNING_THREADS,
  unreadThreadIds = EMPTY_RUNNING_THREADS,
  pinnedThreadIds = EMPTY_PINNED_THREADS,
  orchestratorRuns = [],
  orchestratorSupported = false,
  loading = false,
  position = 'left',
  activeThreadId,
  activeOrchRunId = '',
  showArchived,
  expandedProjects,
  projectsCollapsed,
  hostname,
  versionStr,
  desktopUpdateVersion,
  onOpenDesktopUpdate,
  onSetShowArchived,
  onToggleProject,
  onToggleProjectsCollapsed,
  onCollapseAllProjects,
  onTogglePinThread,
  onPrunePinnedThreads,
  onRemoveExpandedProject,
  onMarkAllRead,
  onNewChat,
  onNewProject,
  onSelectSession,
  onOpenInSplitPane,
  onSelectOrchestratorRun,
  onDeleteOrchestratorRun,
  onNewOrchestratorRun,
  onTakeoverSession,
  onOpenGlobalSearch,
  onRefresh,
  onToast,
}: SidebarProps) {
  const [filter, setFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState<SidebarStatusFilter>('all');
  const [agentFilter, setAgentFilter] = useState('');
  const [showAllOrch, setShowAllOrch] = useState(false);
  const [localProjectsCollapsed, setLocalProjectsCollapsed] = useState(false);
  const isProjectsCollapsed = projectsCollapsed ?? localProjectsCollapsed;
  const handleToggleProjectsCollapsed = () => {
    if (onToggleProjectsCollapsed) onToggleProjectsCollapsed();
    else setLocalProjectsCollapsed((prev) => !prev);
  };
  const [menuState, setMenuState] = useState<{ session: SessionItem; x: number; y: number } | null>(null);
  const [projMenuState, setProjMenuState] = useState<{ project: ProjectItem; x: number; y: number } | null>(null);
  const [renameTarget, setRenameTarget] = useState<SessionItem | null>(null);
  const [takeoverTarget, setTakeoverTarget] = useState<SessionItem | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<SessionItem | null>(null);
  const [deleteOrchTarget, setDeleteOrchTarget] = useState<OrchestratorRun | null>(null);
  const [deleteProjTarget, setDeleteProjTarget] = useState<ProjectItem | null>(null);
  const [busyAction, setBusyAction] = useState(false);

  useEffect(() => {
    if (!menuState && !projMenuState) return;
    const close = () => {
      setMenuState(null);
      setProjMenuState(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        close();
      }
    };
    window.addEventListener('click', close);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('click', close);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [menuState, projMenuState]);

  const query = filter.trim().toLowerCase();
  const pinnedSet = useMemo(() => new Set(pinnedThreadIds), [pinnedThreadIds]);
  const agentLabelById = useMemo(() => {
    const map = new Map<string, string>();
    for (const ag of agents) map.set(ag.id, ag.label || ag.id);
    return map;
  }, [agents]);
  const runningCount = useMemo(
    () => (showArchived ? 0 : sessions.reduce((acc, s) => acc + (runningThreadIds.has(s.id) ? 1 : 0), 0)),
    [runningThreadIds, sessions, showArchived],
  );
  const unreadCount = useMemo(
    () => (showArchived ? 0 : sessions.reduce((acc, s) => acc + (unreadThreadIds.has(s.id) ? 1 : 0), 0)),
    [sessions, showArchived, unreadThreadIds],
  );
  const distinctAgents = useMemo(() => {
    if (showArchived) return [];
    const seen = new Set<string>();
    for (const s of sessions) {
      if (s.agent) seen.add(s.agent);
    }
    return Array.from(seen).sort();
  }, [sessions, showArchived]);
  const showFilterChips =
    !showArchived &&
    (runningCount > 0 ||
      unreadCount > 0 ||
      distinctAgents.length >= 2 ||
      statusFilter !== 'all' ||
      agentFilter !== '');
  const hasFacetFilter = !showArchived && (statusFilter !== 'all' || Boolean(agentFilter));
  const hasActiveFilter = Boolean(query) || hasFacetFilter;

  const filteredRuns = useMemo(() => {
    if (showArchived || statusFilter === 'unread' || Boolean(agentFilter)) return [];
    return orchestratorRuns.filter((r) => {
      if (statusFilter === 'running' && !isOrchestratorRunActive(r.status)) return false;
      if (!query) return true;
      return (
        (r.title ?? '').toLowerCase().includes(query) ||
        r.goal.toLowerCase().includes(query) ||
        r.workspace.toLowerCase().includes(query) ||
        r.status.toLowerCase().includes(query)
      );
    });
  }, [agentFilter, orchestratorRuns, query, showArchived, statusFilter]);

  const filteredSessions = useMemo(() => {
    return sessions.filter((s) => {
      if (!showArchived) {
        if (statusFilter === 'running' && !runningThreadIds.has(s.id)) return false;
        if (statusFilter === 'unread' && !unreadThreadIds.has(s.id)) return false;
        if (agentFilter && s.agent !== agentFilter) return false;
      }
      if (!query) return true;
      return (
        s.title.toLowerCase().includes(query) ||
        s.workspace.toLowerCase().includes(query) ||
        s.agent.toLowerCase().includes(query)
      );
    });
  }, [agentFilter, query, runningThreadIds, sessions, showArchived, statusFilter, unreadThreadIds]);

  const pinnedSessions = useMemo(() => {
    if (showArchived || pinnedThreadIds.length === 0) return [];
    const byId = new Map<string, SessionItem>();
    for (const s of filteredSessions) {
      if (pinnedSet.has(s.id)) byId.set(s.id, s);
    }
    const ordered: SessionItem[] = [];
    for (const id of pinnedThreadIds) {
      const match = byId.get(id);
      if (match) ordered.push(match);
    }
    return ordered;
  }, [filteredSessions, pinnedSet, pinnedThreadIds, showArchived]);

  const projectIds = useMemo(() => new Set(projects.map((p) => p.id)), [projects]);

  const groupedByProject = useMemo(() => {
    const map = new Map<string, SessionItem[]>();
    for (const p of projects) map.set(p.id, []);
    const recents: SessionItem[] = [];
    for (const s of filteredSessions) {
      if (!showArchived && pinnedSet.has(s.id)) continue;
      if (s.projectId && projectIds.has(s.projectId)) {
        map.get(s.projectId)!.push(s);
      } else {
        const matchedProj = projects.find(
          (p) => p.root && s.workspace && (s.workspace === p.root || p.roots.includes(s.workspace)),
        );
        if (matchedProj) {
          map.get(matchedProj.id)!.push(s);
        } else {
          recents.push(s);
        }
      }
    }
    return { map, recents };
  }, [filteredSessions, pinnedSet, projectIds, projects, showArchived]);

  const visibleProjects = useMemo(
    () => filterSidebarProjects(projects, groupedByProject.map, { query, hasFacetFilter }),
    [groupedByProject.map, hasFacetFilter, projects, query],
  );

  const handleFork = async (s: SessionItem) => {
    if (!client) return;
    setMenuState(null);
    try {
      const res = await client.call<Record<string, unknown>>('threads/fork', {
        thread_id: s.id,
        workspace: s.workspace,
      });
      const th = (res.thread && typeof res.thread === 'object' ? res.thread : {}) as Record<string, unknown>;
      const forkedId = String(th.id ?? '').trim();
      onRefresh();
      if (forkedId) {
        onSelectSession({ ...s, id: forkedId, title: `${s.title} (fork)` });
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Fork failed', true);
    }
  };

  const handleArchiveToggle = async (s: SessionItem) => {
    if (!client) return;
    setMenuState(null);
    const method = s.archived ? 'threads/unarchive' : 'threads/archive';
    try {
      await client.call(method, { thread_id: s.id, workspace: s.workspace });
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Archive toggle failed', true);
    }
  };

  const confirmRename = async (nextTitle?: string) => {
    if (!client || !renameTarget || !nextTitle) return;
    setBusyAction(true);
    try {
      await client.call('threads/rename', {
        thread_id: renameTarget.id,
        workspace: renameTarget.workspace,
        name: nextTitle,
      });
      setRenameTarget(null);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Rename failed', true);
    } finally {
      setBusyAction(false);
    }
  };

  const confirmDeleteSession = async () => {
    if (!client || !deleteTarget) return;
    setBusyAction(true);
    try {
      await client.call('threads/delete', {
        thread_id: deleteTarget.id,
        workspace: deleteTarget.workspace,
        confirm: true,
      });
      onPrunePinnedThreads?.([deleteTarget.id]);
      setDeleteTarget(null);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Delete failed', true);
    } finally {
      setBusyAction(false);
    }
  };

  const confirmTakeover = async () => {
    if (!takeoverTarget || !onTakeoverSession) return;
    setBusyAction(true);
    try {
      const ok = await onTakeoverSession(takeoverTarget);
      if (ok) setTakeoverTarget(null);
    } finally {
      setBusyAction(false);
    }
  };

  const confirmDeleteOrchRun = async () => {
    if (!deleteOrchTarget || !onDeleteOrchestratorRun) return;
    setBusyAction(true);
    try {
      const ok = await onDeleteOrchestratorRun(deleteOrchTarget.id);
      if (ok !== false) setDeleteOrchTarget(null);
    } finally {
      setBusyAction(false);
    }
  };

  const confirmDeleteProject = async () => {
    if (!client || !deleteProjTarget) return;
    setBusyAction(true);
    try {
      const res = await client.call<{ deleted_threads?: unknown }>('projects/delete', {
        project_id: deleteProjTarget.id,
        confirm: true,
      });
      const deletedSet = new Set<string>();
      if (Array.isArray(res?.deleted_threads)) {
        for (const id of res.deleted_threads) {
          if (typeof id === 'string' && id.trim()) deletedSet.add(id.trim());
        }
      }
      for (const s of sessions) {
        if (s.projectId === deleteProjTarget.id) deletedSet.add(s.id);
      }
      if (deletedSet.size > 0) {
        onPrunePinnedThreads?.(Array.from(deletedSet));
      }
      onRemoveExpandedProject?.(deleteProjTarget.id);
      setDeleteProjTarget(null);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Delete project failed', true);
    } finally {
      setBusyAction(false);
    }
  };

  const renderSessionRow = (s: SessionItem) => {
    const active = !activeOrchRunId && s.id === activeThreadId;
    return (
      <SidebarSessionRow
        key={s.id}
        t={t}
        session={s}
        active={active}
        running={runningThreadIds.has(s.id)}
        unread={!active && unreadThreadIds.has(s.id)}
        pinned={pinnedSet.has(s.id)}
        menuOpen={menuState?.session.id === s.id}
        onSelect={onSelectSession}
        onOpenMenu={(session, rect) => {
          setProjMenuState(null);
          setMenuState({
            session,
            x: Math.min(rect.left, window.innerWidth - 210),
            y: Math.min(rect.bottom + 4, window.innerHeight - 240),
          });
        }}
      />
    );
  };

  return (
    <aside className={`mx-sidebar${position === 'right' ? ' right' : ''}`} aria-label={t.sessions}>
      <div className="mx-sidebar-header">
        <div className="mx-sidebar-actions">
          <button type="button" className="mx-btn mx-btn-primary" onClick={onNewChat}>
            <ChatGlyph name="new" size={15} />
            <span>{t.newChat}</span>
          </button>
          <button type="button" className="mx-btn mx-btn-outlined" onClick={onNewProject}>
            <ChatGlyph name="folderPlus" size={15} />
            <span>{t.newProject}</span>
          </button>
        </div>

        <div className="mx-sidebar-controls">
          <div style={{ position: 'relative', flex: 1 }}>
            <ChatGlyph
              name="search"
              size={13}
              style={{
                position: 'absolute',
                left: 9,
                top: '50%',
                transform: 'translateY(-50%)',
                color: 'var(--mx-subtext)',
                pointerEvents: 'none',
              }}
            />
            <input
              type="text"
              className="mx-input"
              style={{ paddingLeft: 28, height: 30, fontSize: 12.5 }}
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder={t.searchSessions}
            />
          </div>
          {onOpenGlobalSearch && (
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 30, height: 30, flexShrink: 0 }}
              onClick={onOpenGlobalSearch}
              aria-label={t.globalSearchTitle}
              title={`${t.globalSearchTitle} (Ctrl+Shift+F)`}
            >
              <ScanSearch size={15} aria-hidden="true" />
            </button>
          )}
          <button
            type="button"
            className={`mx-btn mx-btn-icon ${showArchived ? 'mx-btn-outlined' : ''}`}
            style={{ width: 30, height: 30, flexShrink: 0 }}
            onClick={() => onSetShowArchived(!showArchived)}
            aria-pressed={showArchived}
            aria-label={showArchived ? t.activeTab : t.archivedTab}
            title={showArchived ? `${t.archivedTab} — ${t.activeTab}` : t.archivedTab}
          >
            <ChatGlyph name="archive" size={15} />
          </button>
        </div>

        {!showArchived && sessions.length > 0 && (
          <SidebarFilterChips
            t={t}
            showFilterChips={showFilterChips}
            statusFilter={statusFilter}
            agentFilter={agentFilter}
            runningCount={runningCount}
            unreadCount={unreadCount}
            distinctAgents={distinctAgents}
            agentLabelById={agentLabelById}
            onResetFilters={() => {
              setStatusFilter('all');
              setAgentFilter('');
            }}
            onToggleStatusFilter={(target) => setStatusFilter((cur) => (cur === target ? 'all' : target))}
            onToggleAgentFilter={(agId) => setAgentFilter((cur) => (cur === agId ? '' : agId))}
            onMarkAllRead={onMarkAllRead}
          />
        )}
      </div>

      <div className="mx-sidebar-scroll">
        {loading && projects.length === 0 && sessions.length === 0 ? (
          <div aria-busy="true" aria-label="Loading sessions" style={{ display: 'flex', flexDirection: 'column', gap: 10, padding: '8px 6px' }}>
            <Skeleton width={74} height={10} />
            {[72, 58, 66].map((w, i) => (
              <div key={`p-${i}`} style={{ display: 'flex', alignItems: 'center', gap: 8, padding: '4px 4px' }}>
                <Skeleton circle width={14} height={14} />
                <Skeleton width={`${w}%`} height={12} />
              </div>
            ))}
            <Skeleton width={68} height={10} style={{ marginTop: 6 }} />
            {[84, 70, 90, 62].map((w, i) => (
              <div key={`s-${i}`} style={{ display: 'flex', alignItems: 'center', gap: 8, padding: '4px 4px' }}>
                <Skeleton circle width={14} height={14} />
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5, flex: 1 }}>
                  <Skeleton width={`${w}%`} height={12} />
                  <Skeleton width={`${Math.max(40, w - 26)}%`} height={10} />
                </div>
              </div>
            ))}
          </div>
        ) : (
          <>
            {!showArchived && (orchestratorSupported || orchestratorRuns.length > 0) && (!hasActiveFilter || filteredRuns.length > 0) && (
              <div>
                <div className="mx-section-label">
                  <span>{t.orchestratorSection}</span>
                  <div style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                    {filteredRuns.length > 0 && <span className="tabular">{filteredRuns.length}</span>}
                    {onNewOrchestratorRun && (
                      <button
                        type="button"
                        className="mx-btn mx-btn-icon mx-orch-new-btn"
                        onClick={onNewOrchestratorRun}
                        title={t.newOrchRun}
                        aria-label={t.newOrchRun}
                      >
                        <ChatGlyph name="attach" size={12} />
                      </button>
                    )}
                  </div>
                </div>
                {filteredRuns.length > 0 ? (
                  <>
                    {(showAllOrch || filteredRuns.length <= 5 ? filteredRuns : filteredRuns.slice(0, 5)).map((run) => (
                      <SidebarOrchestratorRow
                        key={`orch-${run.id}`}
                        t={t}
                        run={run}
                        active={Boolean(activeOrchRunId && run.id === activeOrchRunId)}
                        onSelect={onSelectOrchestratorRun}
                        onRequestDelete={onDeleteOrchestratorRun ? setDeleteOrchTarget : undefined}
                      />
                    ))}
                    {filteredRuns.length > 5 && !showAllOrch && (
                      <button
                        type="button"
                        className="mx-btn mx-btn-sm tabular"
                        style={{ width: '100%', justifyContent: 'center', marginTop: 2, color: 'var(--mx-accent)' }}
                        onClick={() => setShowAllOrch(true)}
                      >
                        {t.showAllRuns} ({filteredRuns.length})
                      </button>
                    )}
                  </>
                ) : (
                  <div style={{ padding: '6px 8px', fontSize: 12, color: 'var(--mx-subtext)' }}>{t.orchestratorEmpty}</div>
                )}
              </div>
            )}

            {!showArchived && pinnedSessions.length > 0 && (
              <div>
                <div className="mx-section-label">
                  <span>{t.pinnedSection}</span>
                  <span className="tabular">{pinnedSessions.length}</span>
                </div>
                {pinnedSessions.map(renderSessionRow)}
              </div>
            )}

            {!showArchived && visibleProjects.length > 0 && (() => {
              const effectiveProjectsCollapsed = isProjectsCollapsed && !hasActiveFilter;
              const hasExpandedVisibleProject =
                !effectiveProjectsCollapsed &&
                !hasActiveFilter &&
                visibleProjects.some((p) => expandedProjects.includes(p.id));
              const collapsedHasRunningChild =
                effectiveProjectsCollapsed &&
                visibleProjects.some((p) =>
                  (groupedByProject.map.get(p.id) ?? []).some((c) => runningThreadIds.has(c.id)),
                );
              return (
                <div>
                  <div className="mx-section-label">
                    <button
                      type="button"
                      className="mx-section-toggle"
                      aria-expanded={!effectiveProjectsCollapsed}
                      aria-label={effectiveProjectsCollapsed ? t.expandProjectsSection : t.collapseProjectsSection}
                      title={effectiveProjectsCollapsed ? t.expandProjectsSection : t.collapseProjectsSection}
                      disabled={hasActiveFilter}
                      onClick={handleToggleProjectsCollapsed}
                    >
                      <ChatGlyph name={effectiveProjectsCollapsed ? 'chevronRight' : 'chevronDown'} size={12} />
                      <span>{t.projectsSection}</span>
                      {collapsedHasRunningChild && (
                        <span
                          className="mx-session-spinner mx-project-spinner"
                          role="status"
                          aria-label={`${t.projectsSection} — ${t.working}`}
                          title={`${t.projectsSection}: ${t.working}`}
                        />
                      )}
                    </button>
                    <div style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                      {hasExpandedVisibleProject && onCollapseAllProjects && (
                        <button
                          type="button"
                          className="mx-btn mx-btn-icon mx-orch-new-btn"
                          title={t.collapseAllProjects}
                          aria-label={t.collapseAllProjects}
                          onClick={onCollapseAllProjects}
                        >
                          <ChevronsDownUp size={12} />
                        </button>
                      )}
                      <span className="tabular">{visibleProjects.length}</span>
                    </div>
                  </div>
                  {!effectiveProjectsCollapsed &&
                    visibleProjects.map((p) => {
                      const children = groupedByProject.map.get(p.id) ?? [];
                      const expanded = hasActiveFilter ? children.length > 0 : expandedProjects.includes(p.id);
                      const hasRunningChild = !expanded && children.some((c) => runningThreadIds.has(c.id));
                      return (
                        <SidebarProjectGroup
                          key={p.id}
                          t={t}
                          project={p}
                          childrenSessions={children}
                          expanded={expanded}
                          hasRunningChild={hasRunningChild}
                          onToggle={onToggleProject}
                          onContextMenu={(project, clientX, clientY) => {
                            setMenuState(null);
                            setProjMenuState({
                              project,
                              x: Math.max(8, Math.min(clientX, window.innerWidth - 210)),
                              y: Math.max(8, Math.min(clientY, window.innerHeight - 80)),
                            });
                          }}
                          onRequestDelete={setDeleteProjTarget}
                          renderSession={renderSessionRow}
                        />
                      );
                    })}
                </div>
              );
            })()}

            {showArchived ? (
              <div>
                <div className="mx-section-label">
                  <span>{t.archivedSection}</span>
                  <span className="tabular">{filteredSessions.length}</span>
                </div>
                {filteredSessions.length > 0 ? (
                  filteredSessions.map(renderSessionRow)
                ) : (
                  <div style={{ padding: '10px 8px', fontSize: 12.5, color: 'var(--mx-subtext)' }}>
                    {hasActiveFilter ? t.noFilteredSessions : t.noSessions}
                  </div>
                )}
              </div>
            ) : !hasActiveFilter || groupedByProject.recents.length > 0 ? (
              <div>
                <div className="mx-section-label">
                  <span>{t.recentsSection}</span>
                  <span className="tabular">{groupedByProject.recents.length}</span>
                </div>
                {groupedByProject.recents.length > 0 ? (
                  groupedByProject.recents.map(renderSessionRow)
                ) : (
                  <div style={{ padding: '10px 8px', fontSize: 12.5, color: 'var(--mx-subtext)' }}>
                    {t.noSessions}
                  </div>
                )}
              </div>
            ) : filteredSessions.length === 0 && visibleProjects.length === 0 && filteredRuns.length === 0 ? (
              <div style={{ padding: '10px 8px', fontSize: 12.5, color: 'var(--mx-subtext)' }}>
                {t.noFilteredSessions}
              </div>
            ) : null}
          </>
        )}
      </div>

      <div className="mx-sidebar-footer">
        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', minWidth: 0, flex: 1 }}>
          {hostname || 'localhost'}
        </span>
        <span className="mono tabular" style={{ fontSize: 11, flexShrink: 0 }}>
          {(versionStr || 'modex').replace(/\(([0-9a-f]{7})[0-9a-f]{7,}\)/gi, '($1)')}
        </span>
        {desktopUpdateVersion && onOpenDesktopUpdate && (
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            data-testid="sidebar-desktop-update-badge"
            onClick={onOpenDesktopUpdate}
            style={{
              width: 24,
              height: 24,
              flexShrink: 0,
              color: 'var(--mx-accent)',
              borderColor: 'color-mix(in srgb, var(--mx-accent) 55%, transparent)',
              background: 'color-mix(in srgb, var(--mx-accent) 12%, transparent)',
            }}
            aria-label={`${t.desktopUpdateAvailableBadge}: ${desktopUpdateVersion}`}
            title={`${t.desktopUpdateAvailableBadge}: ${desktopUpdateVersion}`}
          >
            <Download size={12} />
          </button>
        )}
      </div>

      {menuState && (
        <div
          className="mx-menu-popover"
          style={{ left: menuState.x, top: menuState.y }}
          onClick={(e) => e.stopPropagation()}
        >
          {onTogglePinThread && (
            <button
              type="button"
              className="mx-menu-item"
              onClick={() => {
                const targetId = menuState.session.id;
                setMenuState(null);
                onTogglePinThread(targetId);
              }}
            >
              {pinnedSet.has(menuState.session.id) ? <PinOff size={14} /> : <Pin size={14} />}
              <span>{pinnedSet.has(menuState.session.id) ? t.unpinSession : t.pinSession}</span>
            </button>
          )}
          {onOpenInSplitPane && (
            <button
              type="button"
              className="mx-menu-item"
              onClick={() => {
                const target = menuState.session;
                setMenuState(null);
                onOpenInSplitPane(target);
              }}
            >
              <Columns2 size={14} />
              <span>{t.openInSplitPane}</span>
            </button>
          )}
          <button
            type="button"
            className="mx-menu-item"
            onClick={() => {
              const target = menuState.session;
              setMenuState(null);
              setRenameTarget(target);
            }}
          >
            <ChatGlyph name="edit" size={14} />
            <span>{t.rename}</span>
          </button>
          <button type="button" className="mx-menu-item" onClick={() => handleFork(menuState.session)}>
            <ChatGlyph name="fork" size={14} />
            <span>{t.fork}</span>
          </button>
          <button type="button" className="mx-menu-item" onClick={() => handleArchiveToggle(menuState.session)}>
            {menuState.session.archived ? <ChatGlyph name="restore" size={14} /> : <ChatGlyph name="archive" size={14} />}
            <span>{menuState.session.archived ? t.unarchive : t.archive}</span>
          </button>
          {onTakeoverSession && agents.find((a) => a.id === menuState.session.agent)?.capabilities.includes('takeover') && (
            <button
              type="button"
              className="mx-menu-item"
              onClick={() => {
                const target = menuState.session;
                setMenuState(null);
                setTakeoverTarget(target);
              }}
            >
              <ShieldAlert size={14} />
              <span>{t.takeoverAction}</span>
            </button>
          )}
          <button
            type="button"
            className="mx-menu-item danger"
            onClick={() => {
              const target = menuState.session;
              setMenuState(null);
              setDeleteTarget(target);
            }}
          >
            <ChatGlyph name="delete" size={14} />
            <span>{t.deleteAction}</span>
          </button>
        </div>
      )}

      {projMenuState && (
        <div
          className="mx-menu-popover"
          style={{ left: projMenuState.x, top: projMenuState.y }}
          onClick={(e) => e.stopPropagation()}
        >
          <button
            type="button"
            className="mx-menu-item danger"
            onClick={() => {
              const target = projMenuState.project;
              setProjMenuState(null);
              setDeleteProjTarget(target);
            }}
          >
            <ChatGlyph name="delete" size={14} />
            <span>{t.deleteProjectAction}</span>
          </button>
        </div>
      )}

      <ConfirmDialog
        open={Boolean(renameTarget)}
        title={t.rename}
        message={renameTarget?.title ?? ''}
        confirmLabel={t.save}
        cancelLabel={t.cancel}
        inputValue={renameTarget?.title ?? ''}
        busy={busyAction}
        onConfirm={confirmRename}
        onCancel={() => setRenameTarget(null)}
      />

      <ConfirmDialog
        open={Boolean(takeoverTarget)}
        title={t.takeoverConfirmTitle}
        message={`${t.takeoverConfirmMessage} ("${takeoverTarget?.title ?? ''}")`}
        confirmLabel={t.takeoverAction}
        cancelLabel={t.cancel}
        busy={busyAction}
        onConfirm={() => void confirmTakeover()}
        onCancel={() => setTakeoverTarget(null)}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={t.deleteAction}
        message={t.deleteSessionConfirm(deleteTarget?.title ?? '')}
        confirmLabel={t.deleteAction}
        cancelLabel={t.cancel}
        danger
        busy={busyAction}
        onConfirm={confirmDeleteSession}
        onCancel={() => setDeleteTarget(null)}
      />

      <ConfirmDialog
        open={Boolean(deleteOrchTarget)}
        title={t.orchDeleteConfirmTitle}
        message={`${t.orchDeleteConfirmMsg} ("${deleteOrchTarget?.title || deleteOrchTarget?.goal || deleteOrchTarget?.id || ''}")`}
        confirmLabel={t.orchDeleteRun}
        cancelLabel={t.cancel}
        danger
        busy={busyAction}
        onConfirm={() => void confirmDeleteOrchRun()}
        onCancel={() => setDeleteOrchTarget(null)}
      />

      <ConfirmDialog
        open={Boolean(deleteProjTarget)}
        title={t.deleteProjectTitle}
        message={t.deleteProjectConfirm(deleteProjTarget?.name ?? '', deleteProjTarget?.root)}
        confirmLabel={t.deleteProjectAction}
        cancelLabel={t.cancel}
        danger
        busy={busyAction}
        onConfirm={confirmDeleteProject}
        onCancel={() => setDeleteProjTarget(null)}
      />
    </aside>
  );
}
