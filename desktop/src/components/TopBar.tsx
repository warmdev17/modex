import { Activity, ChevronDown, Check, Command, Eye, Laptop, PanelLeft, PanelRight, RefreshCw, Server, Settings, SquareTerminal, Workflow } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { ModexMark, AgentIcon } from './icons/BrandIcons';
import { UsagePopover } from './UsagePopover';
import type { Dict } from '../i18n/strings';
import { formatOrchStatusLabel, orchStatusTone } from '../lib/parsers';
import type { HubStatusMsg } from '../lib/wsClient';
import type { DetailLevel, HostProfile, OrchestratorRun, SessionUsage } from '../lib/types';

interface TopBarProps {
  t: Dict;
  sidebarOpen: boolean;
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
  usage: SessionUsage | null;
  loadingUsage?: boolean;
  onRefreshUsage: () => void;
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
  usage,
  loadingUsage = false,
  onRefreshUsage,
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
          <PanelLeft size={16} />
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
          {workspacePath && (
            <span className="mx-topbar-subtitle mono" title={workspacePath}>
              {workspacePath}
            </span>
          )}
        </div>
      </div>

      <div className="mx-topbar-right">
        <UsagePopover t={t} usage={usage} loading={loadingUsage} activeThreadId={activeThreadId} onRefresh={onRefreshUsage} />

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

        {previewSupported && onTogglePreview && (
          <button
            type="button"
            className={`mx-btn mx-btn-sm ${previewOpen ? 'mx-btn-outlined' : ''}`}
            onClick={onTogglePreview}
            title={`${t.preview} (Ctrl+Shift+L)`}
            aria-pressed={previewOpen}
          >
            {previewPort ? <span className="mx-dot ok" /> : <Eye size={14} />}
            <span>{previewPort ? `${t.preview} :${previewPort}` : t.preview}</span>
          </button>
        )}

        <button
          type="button"
          className={`mx-btn mx-btn-sm ${terminalOpen ? 'mx-btn-outlined' : ''}`}
          onClick={onToggleTerminal}
          title={`${t.terminal} (Ctrl+\`)`}
          aria-pressed={terminalOpen}
        >
          <SquareTerminal size={14} />
          <span>{t.terminal}</span>
        </button>

        <button
          type="button"
          className={`mx-btn mx-btn-sm ${inspectorOpen ? 'mx-btn-outlined' : ''}`}
          onClick={onToggleInspector}
          title={`${t.inspector} (Ctrl+I)`}
          aria-pressed={inspectorOpen}
        >
          <PanelRight size={14} />
          <span>{t.inspector}</span>
        </button>

        <button
          type="button"
          className="mx-btn mx-btn-sm mx-btn-outlined"
          onClick={onOpenPalette}
          title={`${t.commandPalette} (Ctrl+K)`}
        >
          <Command size={13} />
          <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
            Ctrl+K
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
            <ChevronDown size={12} style={{ color: 'var(--mx-subtext)', flexShrink: 0 }} />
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
                    {h.local ? <Laptop size={14} style={{ flexShrink: 0 }} /> : <Server size={14} style={{ flexShrink: 0 }} />}
                    <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {h.local ? t.hostLocal : h.name}
                    </span>
                    {!h.local && (
                      <span className="mx-host-transport-badge">
                        {h.mode === 'relay' ? 'Relay' : h.mode === 'auto' ? 'Auto' : 'SSH'}
                      </span>
                    )}
                    {selected && <Check size={13} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />}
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
                  <RefreshCw size={13} />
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
                <Activity size={13} />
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
          <Settings size={16} />
        </button>
      </div>
    </header>
  );
}
