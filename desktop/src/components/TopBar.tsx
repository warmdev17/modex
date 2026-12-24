import { Loader2, PanelLeft, PanelRight, Workflow } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { ModexMark, AgentIcon } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { UsagePopover } from './UsagePopover';
import type { Dict } from '../i18n/strings';
import { formatKeySpecLabel } from '../lib/keybindings';
import { applySubagentConnectionState, formatOrchStatusLabel, isActiveSubagentStatus, orchStatusTone } from '../lib/parsers';
import type { SidebarPositionChoice } from '../theme/applyTheme';
import type { HubStatusMsg } from '../lib/wsClient';
import type { DetailLevel, HostProfile, OrchestratorRun, SessionUsage, SubagentItem } from '../lib/types';

interface TopBarProps {
  t: Dict;
  sidebarOpen: boolean;
  sidebarPosition?: SidebarPositionChoice;
  onToggleSidebar: () => void;
  inspectorOpen: boolean;
  onToggleInspector: () => void;
  previewSupported?: boolean;
  previewOpen?: boolean;
  previewPort?: number | null;
  onTogglePreview?: () => void;
  terminalOpen: boolean;
  onToggleTerminal: () => void;
  detail: DetailLevel;
  onChangeDetail: (next: DetailLevel) => void;
  activeThreadId: string;
  activeOrchRun?: OrchestratorRun | null;
  sessionTitle: string;
  activeAgent: string;
  workspacePath: string;
  showUsage?: boolean;
  showWorkspacePath?: boolean;
  paletteShortcut?: string;
  inspectorShortcut?: string;
  terminalShortcut?: string;
  previewShortcut?: string;
  usage: SessionUsage | null;
  loadingUsage?: boolean;
  onRefreshUsage: () => void;
  subagents?: SubagentItem[];
  onOpenSubagents?: () => void;
  hubStatus: HubStatusMsg;
  hosts?: HostProfile[];
  activeHostId?: string;
  activeHostName?: string;
  activeHostTransport?: string;
  switchingHost?: boolean;
  onSelectHost?: (id: string) => void;
  onManageHosts?: () => void;
  onRetryHub: () => void;
  onOpenPalette: () => void;
  onOpenSettings: () => void;
}

export function TopBar({
  t,
  sidebarOpen,
  sidebarPosition = 'left',
  onToggleSidebar,
  inspectorOpen,
  onToggleInspector,
  previewSupported = false,
  previewOpen = false,
  previewPort = null,
  onTogglePreview,
  terminalOpen,
  onToggleTerminal,
  detail,
  onChangeDetail,
  activeThreadId,
  activeOrchRun = null,
  sessionTitle,
  activeAgent,
  workspacePath,
  showUsage = true,
  showWorkspacePath = true,
  paletteShortcut = 'ctrl+k',
  inspectorShortcut = 'ctrl+i',
  terminalShortcut = 'ctrl+`',
  previewShortcut = 'ctrl+shift+l',
  usage,
  loadingUsage = false,
  onRefreshUsage,
  subagents = [],
  onOpenSubagents,
  hubStatus,
  hosts = [],
  activeHostId = 'local',
  activeHostName = '',
  activeHostTransport = 'local',
  switchingHost = false,
  onSelectHost,
  onManageHosts,
  onRetryHub,
  onOpenPalette,
  onOpenSettings,
}: TopBarProps) {
  const [hostMenuOpen, setHostMenuOpen] = useState(false);
  const hostWrapRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!hostMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (e.target instanceof Node && !hostWrapRef.current?.contains(e.target)) {
        setHostMenuOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setHostMenuOpen(false);
      }
    };
    const onExternalClose = () => setHostMenuOpen(false);
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey, true);
    window.addEventListener('modex:close-popovers', onExternalClose);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey, true);
      window.removeEventListener('modex:close-popovers', onExternalClose);
    };
  }, [hostMenuOpen]);

  const dotClass = hubStatus.connected ? 'ok' : hubStatus.reconnecting ? 'warn' : 'err';
  const statusLabel = hubStatus.connected
    ? t.hostConnected
    : hubStatus.reconnecting
      ? t.hostReconnecting
      : t.hostOffline;
  const isRemote = activeHostId !== 'local';
  const pillLabel = isRemote ? activeHostName || t.hostRemoteBadge : hosts.length > 1 ? t.hostLocal : statusLabel;
  const transportTag =
    activeHostTransport === 'relay'
      ? 'Relay'
      : activeHostTransport === 'direct' || activeHostTransport === 'auto'
        ? 'SSH'
        : '';

  const paletteHint = formatKeySpecLabel(paletteShortcut) || 'Ctrl+K';
  const inspectorHint = formatKeySpecLabel(inspectorShortcut) || 'Ctrl+I';
  const terminalHint = formatKeySpecLabel(terminalShortcut) || 'Ctrl+`';
  const previewHint = formatKeySpecLabel(previewShortcut) || 'Ctrl+Shift+L';
  const effectiveSubagents = applySubagentConnectionState(subagents, hubStatus.connected);
  const runningSubagentsCount = effectiveSubagents.filter((s) => isActiveSubagentStatus(s.status)).length;

  return (
    <header className="mx-topbar">
      <div className="mx-topbar-left">
        <button
          type="button"
          className={`mx-btn mx-btn-icon ${sidebarOpen ? 'mx-btn-outlined' : ''}`}
          onClick={onToggleSidebar}
          title={t.sessions}
          aria-label={t.sessions}
          aria-pressed={sidebarOpen}
        >
          {sidebarPosition === 'right' ? <PanelRight size={16} /> : <PanelLeft size={16} />}
        </button>

        <div className="mx-topbar-title-group">
          {activeOrchRun ? (
            <Workflow size={20} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
          ) : activeThreadId ? (
            <AgentIcon agent={activeAgent} size={20} />
          ) : (
            <ModexMark size={22} />
          )}
          <span className="mx-topbar-title">
            {activeOrchRun ? activeOrchRun.title || activeOrchRun.goal || activeOrchRun.id : activeThreadId ? sessionTitle || activeThreadId : t.appTitle}
          </span>
          {activeOrchRun && (
            <span className={`mx-pill mx-orch-status tone-${orchStatusTone(activeOrchRun.status)}`} style={{ height: 22, fontSize: 11, flexShrink: 0 }}>
              {formatOrchStatusLabel(activeOrchRun.status)}
            </span>
          )}
          {showWorkspacePath && workspacePath && (
            <span className="mx-topbar-subtitle mono" title={workspacePath}>
              {workspacePath}
            </span>
          )}
        </div>
      </div>

      <div className="mx-topbar-right">
        {showUsage && (
          <UsagePopover t={t} usage={usage} loading={loadingUsage} activeThreadId={activeThreadId} onRefresh={onRefreshUsage} />
        )}

        <div className="mx-seg" role="group" aria-label="Transcript detail">
          <button
            type="button"
            className={`mx-seg-item ${detail === 'vibe' ? 'active' : ''}`}
            onClick={() => onChangeDetail('vibe')}
            aria-pressed={detail === 'vibe'}
          >
            {t.vibe}
          </button>
          <button
            type="button"
            className={`mx-seg-item ${detail === 'tech' ? 'active' : ''}`}
            onClick={() => onChangeDetail('tech')}
            aria-pressed={detail === 'tech'}
          >
            {t.tech}
          </button>
        </div>

        {!activeOrchRun && activeThreadId && subagents.length > 0 && onOpenSubagents && (
          <button
            type="button"
            className={`mx-btn mx-btn-sm ${runningSubagentsCount > 0 ? 'mx-btn-outlined' : ''}`}
            onClick={onOpenSubagents}
            title={t.subagentActivity}
            aria-label={
              runningSubagentsCount > 0
                ? `${t.subagentActivity}: ${runningSubagentsCount} ${t.subagentsRunning}`
                : `${t.subagentActivity}: ${effectiveSubagents.length}`
            }
          >
            {runningSubagentsCount > 0 ? (
              <Loader2 size={13} className="mx-spin" style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
            ) : (
              <ChatGlyph name="activity" size={14} />
            )}
            <span>
              {runningSubagentsCount > 0
                ? `${t.agentsLabel} ${runningSubagentsCount}`
                : `${t.agentsLabel} ${subagents.length}`}
            </span>
          </button>
        )}

        {previewSupported && onTogglePreview && (
          <button
            type="button"
            className={`mx-btn mx-btn-sm ${previewOpen ? 'mx-btn-outlined' : ''}`}
            onClick={onTogglePreview}
            title={`${t.preview} (${previewHint})`}
            aria-pressed={previewOpen}
          >
            {previewPort ? <span className="mx-dot ok" /> : <ChatGlyph name="preview" size={14} />}
            <span>{previewPort ? `${t.preview} :${previewPort}` : t.preview}</span>
          </button>
        )}

        <button
          type="button"
          className={`mx-btn mx-btn-sm ${terminalOpen ? 'mx-btn-outlined' : ''}`}
          onClick={onToggleTerminal}
          title={`${t.terminal} (${terminalHint})`}
          aria-pressed={terminalOpen}
        >
          <ChatGlyph name="terminal" size={14} />
          <span>{t.terminal}</span>
        </button>

        <button
          type="button"
          className={`mx-btn mx-btn-sm ${inspectorOpen ? 'mx-btn-outlined' : ''}`}
          onClick={onToggleInspector}
          title={`${t.inspector} (${inspectorHint})`}
          aria-pressed={inspectorOpen}
        >
          <PanelRight size={14} />
          <span>{t.inspector}</span>
        </button>

        <button
          type="button"
          className="mx-btn mx-btn-sm mx-btn-outlined"
          onClick={onOpenPalette}
          title={`${t.commandPalette} (${paletteHint})`}
        >
          <ChatGlyph name="search" size={13} />
          <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
            {paletteHint}
          </span>
        </button>

        <div className="mx-host-switch-wrap" ref={hostWrapRef}>
          <button
            type="button"
            className={`mx-host-pill ${isRemote ? 'remote' : ''}`}
            aria-haspopup="menu"
            aria-expanded={hostMenuOpen}
            aria-label={t.hostsTab}
            onClick={() => setHostMenuOpen((v) => !v)}
            title={hubStatus.error || `${pillLabel} — ${statusLabel}`}
          >
            <span className={`mx-dot ${switchingHost ? 'warn' : dotClass}`} />
            <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{pillLabel}</span>
            {isRemote && transportTag && <span className="mx-host-transport-badge">{transportTag}</span>}
            <ChatGlyph name="chevronDown" size={12} style={{ color: 'var(--mx-subtext)' }} />
          </button>

          {hostMenuOpen && (
            <div className="mx-popover down right" role="menu" aria-label={t.hostsTab} style={{ minWidth: 245 }}>
              {(hosts.length > 0 ? hosts : [{ id: 'local', local: true, name: t.hostLocal, mode: 'local' as const, platform: '', key_source: 'none', has_key: false, has_relay_token: false }]).map((h) => {
                const selected = h.id === activeHostId;
                return (
                  <button
                    key={h.id}
                    type="button"
                    role="menuitemradio"
                    aria-checked={selected}
                    className={`mx-popover-item ${selected ? 'active' : ''}`}
                    disabled={switchingHost}
                    onClick={() => {
                      setHostMenuOpen(false);
                      if (!selected && !switchingHost) onSelectHost?.(h.id);
                    }}
                  >
                    {h.local ? <ChatGlyph name="computer" size={14} /> : <ChatGlyph name="cloud" size={14} />}
                    <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {h.local ? t.hostLocal : h.name}
                    </span>
                    {!h.local && (
                      <span className="mx-host-transport-badge">
                        {h.mode === 'relay' ? 'Relay' : h.mode === 'auto' ? 'Auto' : 'SSH'}
                      </span>
                    )}
                    {selected && <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-accent)' }} />}
                  </button>
                );
              })}

              {!hubStatus.connected && (
                <button
                  type="button"
                  role="menuitem"
                  className="mx-popover-item"
                  style={{ justifyContent: 'flex-start', gap: 8 }}
                  onClick={() => {
                    setHostMenuOpen(false);
                    onRetryHub();
                  }}
                >
                  <ChatGlyph name="refresh" size={13} />
                  <span>{statusLabel} — Retry</span>
                </button>
              )}

              <div style={{ height: 1, background: 'var(--mx-hairline)', margin: '2px 4px' }} />

              <button
                type="button"
                role="menuitem"
                className="mx-popover-item"
                style={{ justifyContent: 'flex-start', gap: 8 }}
                onClick={() => {
                  setHostMenuOpen(false);
                  onManageHosts?.();
                }}
              >
                <ChatGlyph name="activity" size={13} />
                <span>{t.manageHosts}</span>
              </button>
            </div>
          )}
        </div>

        <button
          type="button"
          className="mx-btn mx-btn-icon"
          onClick={onOpenSettings}
          title={t.settings}
          aria-label={t.settings}
        >
          <ChatGlyph name="settings" size={16} />
        </button>
      </div>
    </header>
  );
}
