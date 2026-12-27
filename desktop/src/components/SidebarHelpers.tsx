import type { ReactNode } from 'react';
import { CheckCheck, Pin, Workflow } from 'lucide-react';
import { AgentIcon } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { formatOrchStatusLabel, isOrchestratorRunActive, orchStatusTone } from '../lib/parsers';
import type { OrchestratorRun, ProjectItem, SessionItem } from '../lib/types';

export type SidebarStatusFilter = 'all' | 'running' | 'unread';

export function formatRelTime(tsMs: number): string {
  if (!tsMs) return '';
  const diffSec = Math.max(0, Math.floor((Date.now() - tsMs) / 1000));
  if (diffSec < 60) return 'now';
  const min = Math.floor(diffSec / 60);
  if (min < 60) return `${min}m`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h`;
  return `${Math.floor(hr / 24)}d`;
}

export function shortPath(p: string): string {
  if (!p) return '';
  const parts = p.replace(/\\/g, '/').split('/').filter(Boolean);
  return parts.length <= 2 ? p : `…/${parts.slice(-2).join('/')}`;
}

export function filterSidebarProjects(
  projects: ProjectItem[],
  groupedByProject: Map<string, SessionItem[]>,
  opts: { query: string; hasFacetFilter: boolean },
): ProjectItem[] {
  const q = opts.query.trim().toLowerCase();
  if (opts.hasFacetFilter) {
    return projects.filter((p) => (groupedByProject.get(p.id)?.length ?? 0) > 0);
  }
  if (q) {
    return projects.filter(
      (p) =>
        (groupedByProject.get(p.id)?.length ?? 0) > 0 ||
        p.name.toLowerCase().includes(q) ||
        (p.root ?? '').toLowerCase().includes(q) ||
        (p.roots ?? []).some((r) => r.toLowerCase().includes(q)),
    );
  }
  return projects;
}

export interface SidebarFilterChipsProps {
  t: Dict;
  showFilterChips: boolean;
  statusFilter: SidebarStatusFilter;
  agentFilter: string;
  runningCount: number;
  unreadCount: number;
  distinctAgents: string[];
  agentLabelById: Map<string, string>;
  onResetFilters: () => void;
  onToggleStatusFilter: (target: 'running' | 'unread') => void;
  onToggleAgentFilter: (agentId: string) => void;
  onMarkAllRead?: () => void;
}

export function SidebarFilterChips({
  t,
  showFilterChips,
  statusFilter,
  agentFilter,
  runningCount,
  unreadCount,
  distinctAgents,
  agentLabelById,
  onResetFilters,
  onToggleStatusFilter,
  onToggleAgentFilter,
  onMarkAllRead,
}: SidebarFilterChipsProps) {
  return (
    <div
      className="mx-sidebar-chips"
      style={{ minHeight: 26 }}
      role={showFilterChips ? 'group' : undefined}
      aria-label={showFilterChips ? t.searchSessions : undefined}
      aria-hidden={!showFilterChips || undefined}
    >
      {showFilterChips && (
        <>
          <button
            type="button"
            className={`mx-sidebar-chip${statusFilter === 'all' && !agentFilter ? ' active' : ''}`}
            aria-pressed={statusFilter === 'all' && !agentFilter}
            onClick={onResetFilters}
          >
            <span>{t.filterAll}</span>
          </button>
          {(runningCount > 0 || statusFilter === 'running') && (
            <button
              type="button"
              className={`mx-sidebar-chip${statusFilter === 'running' ? ' active' : ''}`}
              aria-pressed={statusFilter === 'running'}
              onClick={() => onToggleStatusFilter('running')}
            >
              <span>{t.filterRunning}</span>
              <span className="mx-sidebar-chip-count tabular">{runningCount}</span>
            </button>
          )}
          {(unreadCount > 0 || statusFilter === 'unread') && (
            <button
              type="button"
              className={`mx-sidebar-chip${statusFilter === 'unread' ? ' active' : ''}`}
              aria-pressed={statusFilter === 'unread'}
              onClick={() => onToggleStatusFilter('unread')}
            >
              <span>{t.filterUnread}</span>
              <span className="mx-sidebar-chip-count tabular">{unreadCount}</span>
            </button>
          )}
          {unreadCount > 0 && onMarkAllRead && (
            <button
              type="button"
              className="mx-sidebar-chip"
              aria-label={t.markAllRead}
              title={t.markAllRead}
              onClick={onMarkAllRead}
            >
              <CheckCheck size={12} aria-hidden="true" />
            </button>
          )}
          {(distinctAgents.length >= 2 || Boolean(agentFilter)) &&
            distinctAgents.map((agId) => {
              const active = agentFilter === agId;
              const label = agentLabelById.get(agId) || agId;
              return (
                <button
                  key={agId}
                  type="button"
                  className={`mx-sidebar-chip${active ? ' active' : ''}`}
                  aria-pressed={active}
                  onClick={() => onToggleAgentFilter(agId)}
                >
                  <AgentIcon agent={agId} size={12} />
                  <span>{label}</span>
                </button>
              );
            })}
        </>
      )}
    </div>
  );
}

export interface SidebarSessionRowProps {
  t: Dict;
  session: SessionItem;
  active: boolean;
  running: boolean;
  unread: boolean;
  pinned: boolean;
  menuOpen: boolean;
  onSelect: (session: SessionItem) => void;
  onOpenMenu: (session: SessionItem, rect: DOMRect) => void;
}

export function SidebarSessionRow({
  t,
  session: s,
  active,
  running,
  unread,
  pinned,
  menuOpen,
  onSelect,
  onOpenMenu,
}: SidebarSessionRowProps) {
  const rel = formatRelTime(s.updatedAt);
  return (
    <div
      className={`mx-session-row${active ? ' active' : ''}${pinned ? ' pinned' : ''}`}
      role="button"
      tabIndex={0}
      onClick={() => onSelect(s)}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onSelect(s);
        }
      }}
    >
      <span className="mx-session-agent-wrap">
        <AgentIcon agent={s.agent} size={16} />
        {running && <span className="mx-session-running-dot" aria-hidden="true" />}
      </span>
      <div className="mx-session-meta">
        <div className="mx-session-title-row">
          {pinned && (
            <Pin size={11} strokeWidth={2} className="mx-session-pin-icon" aria-label={t.pinnedBadge} />
          )}
          <span className="mx-session-title">{s.title}</span>
          {unread && <span className="mx-session-unread-dot" aria-label={t.filterUnread} />}
        </div>
        <div className="mx-session-sub">
          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis' }}>{shortPath(s.workspace)}</span>
          {rel && <span className="tabular">· {rel}</span>}
        </div>
      </div>
      {running && (
        <span
          className="mx-session-spinner"
          role="status"
          aria-label={`${s.title} — ${t.working}`}
          title={t.working}
        />
      )}
      <button
        type="button"
        className="mx-btn mx-btn-icon mx-session-menu-btn"
        style={{ width: 26, height: 26 }}
        aria-label="Session actions"
        aria-expanded={menuOpen}
        onClick={(e) => {
          e.stopPropagation();
          onOpenMenu(s, e.currentTarget.getBoundingClientRect());
        }}
      >
        <ChatGlyph name="more" size={14} />
      </button>
    </div>
  );
}

export interface SidebarOrchestratorRowProps {
  t: Dict;
  run: OrchestratorRun;
  active: boolean;
  onSelect?: (runId: string) => void;
  onRequestDelete?: (run: OrchestratorRun) => void;
}

export function SidebarOrchestratorRow({
  t,
  run,
  active,
  onSelect,
  onRequestDelete,
}: SidebarOrchestratorRowProps) {
  const lastAgent = run.steps[run.steps.length - 1]?.agent ?? '';
  const tone = orchStatusTone(run.status);
  const rel = formatRelTime(run.updatedAt || run.createdAt || 0);
  const activeRun = isOrchestratorRunActive(run.status);
  return (
    <div
      className={`mx-session-row mx-orch-row ${active ? 'active' : ''}`}
      role="button"
      tabIndex={0}
      onClick={() => onSelect?.(run.id)}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onSelect?.(run.id);
        }
      }}
    >
      {lastAgent ? (
        <AgentIcon agent={lastAgent} size={16} />
      ) : (
        <Workflow size={16} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
      )}
      <div className="mx-session-meta">
        <div className="mx-session-title">{run.title || run.goal || run.id}</div>
        <div className="mx-session-sub">
          <span className={`mx-orch-status tone-${tone}`}>{formatOrchStatusLabel(run.status)}</span>
          {rel && <span className="tabular">· {rel}</span>}
        </div>
      </div>
      {activeRun && !run.status.startsWith('awaiting_') && <span className="mx-dot accent" aria-label="Running" />}
      {!activeRun && onRequestDelete && (
        <button
          type="button"
          className="mx-btn mx-btn-icon mx-session-menu-btn"
          style={{ width: 26, height: 26 }}
          aria-label={`${t.orchDeleteRun}: ${run.title || run.goal || run.id}`}
          title={t.orchDeleteRun}
          onClick={(e) => {
            e.stopPropagation();
            onRequestDelete(run);
          }}
        >
          <ChatGlyph name="delete" size={13} />
        </button>
      )}
    </div>
  );
}

export interface SidebarProjectGroupProps {
  t: Dict;
  project: ProjectItem;
  childrenSessions: SessionItem[];
  expanded: boolean;
  hasRunningChild: boolean;
  onToggle: (projectId: string) => void;
  onContextMenu: (project: ProjectItem, clientX: number, clientY: number) => void;
  onRequestDelete: (project: ProjectItem) => void;
  renderSession: (session: SessionItem) => ReactNode;
}

export function SidebarProjectGroup({
  t,
  project: p,
  childrenSessions,
  expanded,
  hasRunningChild,
  onToggle,
  onContextMenu,
  onRequestDelete,
  renderSession,
}: SidebarProjectGroupProps) {
  return (
    <div className="mx-project-group">
      <div
        className="mx-project-row"
        role="button"
        tabIndex={0}
        onClick={() => onToggle(p.id)}
        onContextMenu={(e) => {
          e.preventDefault();
          e.stopPropagation();
          onContextMenu(p, e.clientX, e.clientY);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            onToggle(p.id);
          }
        }}
      >
        {expanded ? <ChatGlyph name="chevronDown" size={14} /> : <ChatGlyph name="chevronRight" size={14} />}
        <ChatGlyph name="folder" size={14} style={{ color: 'var(--mx-accent)' }} />
        <span className="mx-project-name" title={p.root}>
          {p.name}
        </span>
        {hasRunningChild && (
          <span
            className="mx-session-spinner mx-project-spinner"
            role="status"
            aria-label={`${p.name} — ${t.working}`}
            title={`${p.name}: ${t.working}`}
          />
        )}
        <span style={{ fontSize: 11, color: 'var(--mx-subtext)' }} className="tabular">
          {childrenSessions.length}
        </span>
        <button
          type="button"
          className="mx-btn mx-btn-icon mx-project-delete-btn"
          title={t.deleteProjectAction}
          aria-label={`${t.deleteProjectAction} ${p.name}`}
          onClick={(e) => {
            e.stopPropagation();
            onRequestDelete(p);
          }}
        >
          <ChatGlyph name="delete" size={12} />
        </button>
      </div>
      {expanded && (
        <div className="mx-project-children">
          {childrenSessions.length > 0 ? (
            childrenSessions.map(renderSession)
          ) : (
            <div style={{ padding: '6px 8px', fontSize: 12, color: 'var(--mx-subtext)' }}>{t.noSessions}</div>
          )}
        </div>
      )}
    </div>
  );
}
