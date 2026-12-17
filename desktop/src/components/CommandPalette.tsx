import { useEffect, useMemo, useState } from 'react';
import { ArrowLeftRight, Eye, FolderPlus, MessageSquarePlus, Search, Settings, ShieldCheck, SquareTerminal, SunMoon, Users, Workflow, X } from 'lucide-react';
import { AgentIcon } from './icons/BrandIcons';
import type { SettingsTab } from './SettingsModal';
import type { Dict } from '../i18n/strings';
import { formatOrchStatusLabel } from '../lib/parsers';
import type { AgentInfo, OrchestratorRun, SessionItem } from '../lib/types';

interface PaletteAction {
  id: string;
  label: string;
  subtitle?: string;
  icon: 'chat' | 'project' | 'mode' | 'term' | 'preview' | 'theme' | 'settings' | 'accounts' | 'host' | 'agent' | 'session' | 'orch';
  agent?: string;
  run: () => void;
}

interface CommandPaletteProps {
  t: Dict;
  open: boolean;
  agents: AgentInfo[];
  sessions: SessionItem[];
  orchestratorRuns?: OrchestratorRun[];
  onClose: () => void;
  onNewChat: (agentId?: string) => void;
  onNewProject: () => void;
  onNewOrchestratorRun?: () => void;
  onSelectSession: (s: SessionItem) => void;
  onSelectOrchestratorRun?: (runId: string) => void;
  onTogglePreview?: () => void;
  onToggleTerminal: () => void;
  onCycleMode?: () => void;
  onToggleThemeMode: () => void;
  onOpenSettings: (tab?: SettingsTab) => void;
}

export function CommandPalette({
  t,
  open,
  agents,
  sessions,
  orchestratorRuns = [],
  onClose,
  onNewChat,
  onNewProject,
  onNewOrchestratorRun,
  onSelectSession,
  onSelectOrchestratorRun,
  onTogglePreview,
  onToggleTerminal,
  onCycleMode,
  onToggleThemeMode,
  onOpenSettings,
}: CommandPaletteProps) {
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState(0);

  useEffect(() => {
    if (open) {
      setQuery('');
      setSelected(0);
    }
  }, [open]);

  const actions = useMemo<PaletteAction[]>(() => {
    const base: PaletteAction[] = [
      { id: 'act-new', label: t.newChat, subtitle: 'Start fresh launchpad', icon: 'chat', run: () => onNewChat() },
      { id: 'act-proj', label: t.newProject, subtitle: 'Add workspace folder', icon: 'project', run: onNewProject },
      ...(onNewOrchestratorRun ? [{ id: 'act-orch-new', label: `${t.orchestratorSection}: ${t.newOrchRun}`, subtitle: t.startOrchRun, icon: 'orch' as const, run: onNewOrchestratorRun }] : []),
      ...(onCycleMode ? [{ id: 'act-mode', label: `Switch ${t.modeLabel.toLowerCase()}`, subtitle: 'Ctrl+M', icon: 'mode' as const, run: onCycleMode }] : []),
      ...(onTogglePreview ? [{ id: 'act-preview', label: t.previewStudioTitle, subtitle: 'Ctrl+Shift+L', icon: 'preview' as const, run: onTogglePreview }] : []),
      { id: 'act-term', label: `Toggle ${t.terminal}`, subtitle: 'Ctrl+`', icon: 'term', run: onToggleTerminal },
      { id: 'act-theme', label: `Toggle ${t.modeDark} / ${t.modeLight}`, subtitle: t.themeMode, icon: 'theme', run: onToggleThemeMode },
      { id: 'act-accounts', label: t.accountsTab, subtitle: t.accountsSubtitle, icon: 'accounts', run: () => onOpenSettings('accounts') },
      { id: 'act-hosts', label: t.hostsTab, subtitle: t.hostsSubtitle, icon: 'host', run: () => onOpenSettings('hosts') },
      { id: 'act-host', label: `${t.hostDiagnostics} & Updates`, subtitle: 'Doctor, storage, host updates', icon: 'host', run: () => onOpenSettings('host') },
      { id: 'act-settings', label: t.settings, subtitle: 'Themes, language, host diagnostics', icon: 'settings', run: () => onOpenSettings('appearance') },
    ];
    for (const ag of agents) {
      if (ag.ready) {
        base.push({
          id: `ag-${ag.id}`,
          label: `${t.newChat}: ${ag.label}`,
          subtitle: ag.authSummary || t.ready,
          icon: 'agent',
          agent: ag.id,
          run: () => onNewChat(ag.id),
        });
      }
    }
    for (const r of orchestratorRuns.slice(0, 15)) {
      if (!onSelectOrchestratorRun) break;
      base.push({
        id: `orch-${r.id}`,
        label: r.title || r.goal || r.id,
        subtitle: `${t.orchestratorSection} · ${formatOrchStatusLabel(r.status)}`,
        icon: 'orch',
        run: () => onSelectOrchestratorRun(r.id),
      });
    }
    for (const s of sessions.slice(0, 30)) {
      base.push({
        id: `sess-${s.id}`,
        label: s.title,
        subtitle: s.workspace,
        icon: 'session',
        agent: s.agent,
        run: () => onSelectSession(s),
      });
    }
    const q = query.trim().toLowerCase();
    if (!q) return base;
    return base.filter((a) => a.label.toLowerCase().includes(q) || (a.subtitle ?? '').toLowerCase().includes(q));
  }, [agents, onCycleMode, onNewChat, onNewOrchestratorRun, onNewProject, onOpenSettings, onSelectOrchestratorRun, onSelectSession, onTogglePreview, onToggleTerminal, onToggleThemeMode, orchestratorRuns, query, sessions, t]);

  useEffect(() => {
    setSelected(0);
  }, [query]);

  if (!open) return null;

  const list = actions.slice(0, 14);

  return (
    <div className="mx-modal-backdrop" onMouseDown={onClose} role="dialog" aria-modal="true" aria-label={t.commandPalette}>
      <div className="mx-modal-card" style={{ maxWidth: 560 }} onMouseDown={(e) => e.stopPropagation()}>
        <div className="mx-modal-head" style={{ gap: 10 }}>
          <Search size={16} style={{ color: 'var(--mx-subtext)' }} />
          <input
            type="text"
            className="mx-input"
            style={{ border: 'none', background: 'transparent', padding: 0, height: 28 }}
            placeholder={`${t.commandPalette}…`}
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                onClose();
              } else if (e.key === 'ArrowDown') {
                e.preventDefault();
                setSelected((i) => Math.min(list.length - 1, i + 1));
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                setSelected((i) => Math.max(0, i - 1));
              } else if (e.key === 'Enter' && list[selected]) {
                e.preventDefault();
                list[selected].run();
                onClose();
              }
            }}
          />
          <button type="button" className="mx-btn mx-btn-icon" onClick={onClose}>
            <X size={15} />
          </button>
        </div>

        <div className="mx-modal-body" style={{ padding: 8, gap: 3, maxHeight: 380 }}>
          {list.map((act, idx) => (
            <button
              key={act.id}
              type="button"
              className={`mx-popup-row ${idx === selected ? 'selected' : ''}`}
              onClick={() => {
                act.run();
                onClose();
              }}
            >
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 9, minWidth: 0 }}>
                {act.agent ? (
                  <AgentIcon agent={act.agent} size={15} />
                ) : act.icon === 'chat' ? (
                  <MessageSquarePlus size={15} />
                ) : act.icon === 'project' ? (
                  <FolderPlus size={15} />
                ) : act.icon === 'mode' ? (
                  <ArrowLeftRight size={15} />
                ) : act.icon === 'term' ? (
                  <SquareTerminal size={15} />
                ) : act.icon === 'preview' ? (
                  <Eye size={15} />
                ) : act.icon === 'theme' ? (
                  <SunMoon size={15} />
                ) : act.icon === 'accounts' ? (
                  <Users size={15} />
                ) : act.icon === 'host' ? (
                  <ShieldCheck size={15} />
                ) : act.icon === 'orch' ? (
                  <Workflow size={15} style={{ color: 'var(--mx-accent)' }} />
                ) : (
                  <Settings size={15} />
                )}
                <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: 13 }}>
                  {act.label}
                </span>
              </span>
              {act.subtitle && (
                <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', maxWidth: 220 }}>
                  {act.subtitle}
                </span>
              )}
            </button>
          ))}
          {list.length === 0 && (
            <div style={{ padding: 18, textAlign: 'center', color: 'var(--mx-subtext)', fontSize: 13 }}>
              No matching commands or sessions.
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
