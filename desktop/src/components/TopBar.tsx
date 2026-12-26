import { Columns2, Download, ListOrdered, PanelLeft, PanelRight, TextSearch, Workflow } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { ModexMark, AgentIcon } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { UsagePopover } from './UsagePopover';
import type { Dict } from '../i18n/strings';
import { formatKeySpecLabel } from '../lib/keybindings';
import { applySubagentConnectionState, formatOrchStatusLabel, isActiveSubagentStatus, orchStatusTone } from '../lib/parsers';
import type { SidebarPositionChoice } from '../theme/applyTheme';
import type { HubStatusMsg } from '../lib/wsClient';
import type { HostProfile, OrchestratorRun, SessionUsage, SubagentItem } from '../lib/types';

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
  splitPaneOpen?: boolean;
  splitPaneShortcut?: string;
  onToggleSplitPane?: () => void;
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
  hasMessages?: boolean;
  transcriptSearchOpen?: boolean;
  promptJumpOpen?: boolean;
  onOpenTranscriptSearch?: () => void;
  onOpenPromptJump?: () => void;
  onExportTranscript?: () => void;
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
  splitPaneOpen = false,
  splitPaneShortcut = 'ctrl+\\',
  onToggleSplitPane,
  activeThreadId,
  activeOrchRun = null,
  sessionTitle,
  activeAgent,
  workspacePath,
  showUsage = false,
  showWorkspacePath = true,
  paletteShortcut = 'ctrl+k',
  inspectorShortcut = 'ctrl+i',
  terminalShortcut = 'ctrl+`',
  previewShortcut = 'ctrl+shift+l',
  usage,
  loadingUsage = false,
  onRefreshUsage,
  subagents = [],
  hasMessages = false,
  transcriptSearchOpen = false,
  promptJumpOpen = false,
  onOpenTranscriptSearch,
  onOpenPromptJump,
  onExportTranscript,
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
  const splitHint = formatKeySpecLabel(splitPaneShortcut) || 'Ctrl+\\';
  const previewHint = formatKeySpecLabel(previewShortcut) || 'Ctrl+Shift+L';
  const searchHint = formatKeySpecLabel('ctrl+f') || 'Ctrl+F';
  const promptJumpHint = formatKeySpecLabel('ctrl+g') || 'Ctrl+G';
  const showTranscriptTools = Boolean(activeThreadId) && !activeOrchRun && hasMessages;
  const effectiveSubagents = applySubagentConnectionState(subagents, hubStatus.connected);
  const runningSubagentsCount = effectiveSubagents.filter((s) => isActiveSubagentStatus(s.status)).length;
  const hasRunningSubagents = !activeOrchRun && Boolean(activeThreadId) && runningSubagentsCount > 0;
  const inspectorLabel = hasRunningSubagents
    ? `${t.inspector} (${t.subagentActivity}: ${runningSubagentsCount} ${t.subagentsRunning})`
    : t.inspector;
  const inspectorTitle = hasRunningSubagents
    ? `${t.inspector} · ${t.subagentActivity}: ${runningSubagentsCount} ${t.subagentsRunning} (${inspectorHint})`
    : `${t.inspector} (${inspectorHint})`;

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

        {showTranscriptTools && onOpenTranscriptSearch && (
          <button
            type="button"
            className={`mx-btn mx-btn-icon ${transcriptSearchOpen ? 'mx-btn-outlined' : ''}`}
            onClick={onOpenTranscriptSearch}
            title={`${t.transcriptSearchLabel} (${searchHint})`}
            aria-label={t.transcriptSearchLabel}
            aria-pressed={transcriptSearchOpen}
          >
            <TextSearch size={16} />
          </button>
        )}

        {showTranscriptTools && onOpenPromptJump && (
          <button
            type="button"
            className={`mx-btn mx-btn-icon ${promptJumpOpen ? 'mx-btn-outlined' : ''}`}
            onClick={onOpenPromptJump}
            title={`${t.promptJumpTitle} (${promptJumpHint})`}
            aria-label={t.promptJumpTitle}
            aria-pressed={promptJumpOpen}
          >
            <ListOrdered size={16} />
          </button>
        )}

        {showTranscriptTools && onExportTranscript && (
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            onClick={onExportTranscript}
            title={t.exportMarkdown}
            aria-label={t.exportMarkdown}
          >
            <Download size={16} />
          </button>
        )}

        {previewSupported && onTogglePreview && (
          <button
            type="button"
            className={`mx-btn mx-btn-icon ${previewOpen ? 'mx-btn-outlined' : ''}`}
            style={{ position: 'relative' }}
            onClick={onTogglePreview}
            title={previewPort ? `${t.preview} :${previewPort} (${previewHint})` : `${t.preview} (${previewHint})`}
            aria-label={previewPort ? `${t.preview} :${previewPort}` : t.preview}
            aria-pressed={previewOpen}
          >
            <ChatGlyph name="preview" size={16} />
            {previewPort ? (
              <span
                className="mx-dot ok"
                aria-hidden="true"
                style={{
                  position: 'absolute',
                  top: 4,
                  right: 4,
                  width: 6,
                  height: 6,
                }}
              />
            ) : null}
          </button>
        )}

        <button
          type="button"
          className={`mx-btn mx-btn-icon ${terminalOpen ? 'mx-btn-outlined' : ''}`}
          onClick={onToggleTerminal}
          title={`${t.terminal} (${terminalHint})`}
          aria-label={t.terminal}
          aria-pressed={terminalOpen}
        >
          <ChatGlyph name="terminal" size={16} />
        </button>

        {onToggleSplitPane && (
          <button
            type="button"
            className={`mx-btn mx-btn-icon ${splitPaneOpen ? 'mx-btn-outlined' : ''}`}
            onClick={onToggleSplitPane}
            title={`${t.splitPane} (${splitHint})`}
            aria-label={t.splitPane}
            aria-pressed={splitPaneOpen}
          >
            <Columns2 size={16} />
          </button>
        )}

        <button
          type="button"
          className={`mx-btn mx-btn-icon ${inspectorOpen ? 'mx-btn-outlined' : ''}`}
          style={{ position: 'relative' }}
          onClick={onToggleInspector}
          title={inspectorTitle}
          aria-label={inspectorLabel}
          aria-pressed={inspectorOpen}
        >
          <PanelRight size={16} />
          {hasRunningSubagents && (
            <span
              className="mx-dot accent"
              aria-hidden="true"
              style={{
                position: 'absolute',
                top: 4,
                right: 4,
                width: 7,
                height: 7,
              }}
            />
          )}
        </button>

        <button
          type="button"
          className="mx-btn mx-btn-icon"
          onClick={onOpenPalette}
          title={`${t.commandPalette} (${paletteHint})`}
          aria-label={`${t.commandPalette} (${paletteHint})`}
        >
          <ChatGlyph name="search" size={16} />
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
