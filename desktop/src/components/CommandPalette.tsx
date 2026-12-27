import { useEffect, useMemo, useState } from 'react';
import { ArrowLeftRight, CheckCheck, FileText, ShieldCheck, SunMoon, Users, Workflow } from 'lucide-react';
import { AgentIcon } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import type { SettingsTab } from './SettingsModal';
import type { Dict } from '../i18n/strings';
import { DEFAULT_DESKTOP_KEYBINDINGS, formatKeySpecLabel } from '../lib/keybindings';
import { formatOrchStatusLabel } from '../lib/parsers';
import type { AgentInfo, DesktopKeybindings, OrchestratorRun, PromptSnippet, SessionItem } from '../lib/types';

interface PaletteAction {
  id: string;
  label: string;
  subtitle?: string;
  icon: 'chat' | 'project' | 'mode' | 'term' | 'preview' | 'theme' | 'settings' | 'accounts' | 'host' | 'agent' | 'session' | 'orch' | 'snippets' | 'read' | 'search';
  agent?: string;
  run: () => void;
}

interface CommandPaletteProps {
  t: Dict;
  open: boolean;
  agents: AgentInfo[];
  sessions: SessionItem[];
  orchestratorRuns?: OrchestratorRun[];
  snippets?: PromptSnippet[];
  unreadCount?: number;
  keybindings?: DesktopKeybindings;
  onClose: () => void;
  onNewChat: (agentId?: string) => void;
  onNewProject: () => void;
  onNewOrchestratorRun?: () => void;
  onSelectSession: (s: SessionItem) => void;
  onSelectOrchestratorRun?: (runId: string) => void;
  onInsertSnippet?: (s: PromptSnippet) => void;
  onMarkAllRead?: () => void;
  onOpenGlobalSearch?: () => void;
  onTogglePreview?: () => void;
  onOpenFiles?: () => void;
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
  snippets = [],
  unreadCount = 0,
  keybindings = DEFAULT_DESKTOP_KEYBINDINGS,
  onClose,
  onNewChat,
  onNewProject,
  onNewOrchestratorRun,
  onSelectSession,
  onSelectOrchestratorRun,
  onInsertSnippet,
  onMarkAllRead,
  onOpenGlobalSearch,
  onTogglePreview,
  onOpenFiles,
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
      { id: 'act-new', label: t.newChat, subtitle: t.paletteNewChatHint, icon: 'chat', run: () => onNewChat() },
      ...(unreadCount > 0 && onMarkAllRead
        ? [{ id: 'act-mark-read', label: t.markAllRead, subtitle: `${unreadCount}`, icon: 'read' as const, run: onMarkAllRead }]
        : []),
      ...(onOpenGlobalSearch
        ? [{ id: 'act-global-search', label: t.globalSearchTitle, subtitle: formatKeySpecLabel('ctrl+shift+f'), icon: 'search' as const, run: onOpenGlobalSearch }]
        : []),
      { id: 'act-proj', label: t.newProject, subtitle: t.paletteNewProjectHint, icon: 'project', run: onNewProject },
      ...(onNewOrchestratorRun ? [{ id: 'act-orch-new', label: `${t.orchestratorSection}: ${t.newOrchRun}`, subtitle: t.startOrchRun, icon: 'orch' as const, run: onNewOrchestratorRun }] : []),
      ...(onCycleMode ? [{ id: 'act-mode', label: t.paletteSwitchMode, subtitle: formatKeySpecLabel(keybindings.toggle_mode), icon: 'mode' as const, run: onCycleMode }] : []),
      ...(onTogglePreview ? [{ id: 'act-preview', label: t.previewStudioTitle, subtitle: formatKeySpecLabel(keybindings.toggle_preview), icon: 'preview' as const, run: onTogglePreview }] : []),
      ...(onOpenFiles ? [{ id: 'act-files', label: `${t.inspector}: ${t.tabFiles}`, subtitle: t.filesSearchPlaceholder, icon: 'snippets' as const, run: onOpenFiles }] : []),
      { id: 'act-term', label: `${t.kbToggleTerminal}`, subtitle: formatKeySpecLabel(keybindings.toggle_terminal), icon: 'term', run: onToggleTerminal },
      { id: 'act-theme', label: t.paletteToggleTheme, subtitle: t.themeMode, icon: 'theme', run: onToggleThemeMode },
      { id: 'act-accounts', label: t.accountsTab, subtitle: t.accountsSubtitle, icon: 'accounts', run: () => onOpenSettings('accounts') },
      { id: 'act-hosts', label: t.hostsTab, subtitle: t.hostsSubtitle, icon: 'host', run: () => onOpenSettings('hosts') },
      { id: 'act-snippets', label: t.snippetsTab, subtitle: t.snippetsSubtitle, icon: 'snippets', run: () => onOpenSettings('snippets') },
      { id: 'act-host', label: t.paletteHostTitle, subtitle: t.paletteHostHint, icon: 'host', run: () => onOpenSettings('host') },
      { id: 'act-settings', label: t.settings, subtitle: t.paletteSettingsHint, icon: 'settings', run: () => onOpenSettings('appearance') },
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
    for (const sn of snippets.slice(0, 20)) {
      if (!onInsertSnippet) break;
      base.push({
        id: `snip-${sn.name}`,
        label: `/${sn.name}${sn.title ? ` · ${sn.title}` : ''}`,
        subtitle: sn.description || sn.body.replace(/\s+/g, ' ').slice(0, 64),
        icon: 'snippets',
        run: () => onInsertSnippet(sn),
      });
    }
    const q = query.trim().toLowerCase();
    if (!q) return base;
    return base.filter((a) => a.label.toLowerCase().includes(q) || (a.subtitle ?? '').toLowerCase().includes(q));
  }, [agents, keybindings.toggle_mode, keybindings.toggle_preview, keybindings.toggle_terminal, onCycleMode, onInsertSnippet, onMarkAllRead, onNewChat, onNewOrchestratorRun, onNewProject, onOpenFiles, onOpenGlobalSearch, onOpenSettings, onSelectOrchestratorRun, onSelectSession, onTogglePreview, onToggleTerminal, onToggleThemeMode, orchestratorRuns, query, sessions, snippets, t, unreadCount]);

  useEffect(() => {
    setSelected(0);
  }, [query]);

  if (!open) return null;

  const list = actions.slice(0, 14);

  return (
    <div className="mx-modal-backdrop" onMouseDown={onClose} role="dialog" aria-modal="true" aria-label={t.commandPalette}>
      <div className="mx-modal-card" style={{ maxWidth: 560 }} onMouseDown={(e) => e.stopPropagation()}>
        <div className="mx-modal-head" style={{ gap: 10 }}>
          <ChatGlyph name="search" size={16} style={{ color: 'var(--mx-subtext)' }} />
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
          <button type="button" className="mx-btn mx-btn-icon" onClick={onClose} title={t.close} aria-label={t.close}>
            <ChatGlyph name="close" size={15} />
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
                  <ChatGlyph name="new" size={15} />
                ) : act.icon === 'project' ? (
                  <ChatGlyph name="folderPlus" size={15} />
                ) : act.icon === 'mode' ? (
                  <ArrowLeftRight size={15} />
                ) : act.icon === 'term' ? (
                  <ChatGlyph name="terminal" size={15} />
                ) : act.icon === 'preview' ? (
                  <ChatGlyph name="preview" size={15} />
                ) : act.icon === 'theme' ? (
                  <SunMoon size={15} />
                ) : act.icon === 'accounts' ? (
                  <Users size={15} />
                ) : act.icon === 'host' ? (
                  <ShieldCheck size={15} />
                ) : act.icon === 'orch' ? (
                  <Workflow size={15} style={{ color: 'var(--mx-accent)' }} />
                ) : act.icon === 'snippets' ? (
                  <FileText size={15} style={{ color: 'var(--mx-accent)' }} />
                ) : act.icon === 'read' ? (
                  <CheckCheck size={15} style={{ color: 'var(--mx-accent)' }} />
                ) : act.icon === 'search' ? (
                  <ChatGlyph name="search" size={15} style={{ color: 'var(--mx-accent)' }} />
                ) : (
                  <ChatGlyph name="settings" size={15} />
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
              {t.paletteEmpty}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
