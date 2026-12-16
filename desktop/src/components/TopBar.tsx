import {
  Command,
  PanelLeft,
  PanelRight,
  RefreshCw,
  Settings,
  SquareTerminal,
} from 'lucide-react';
import { ModexMark, AgentIcon } from './icons/BrandIcons';
import type { Dict } from '../i18n/strings';
import type { HubStatusMsg } from '../lib/wsClient';
import type { DetailLevel } from '../lib/types';

interface TopBarProps {
  t: Dict;
  sidebarOpen: boolean;
  onToggleSidebar: () => void;
  inspectorOpen: boolean;
  onToggleInspector: () => void;
  terminalOpen: boolean;
  onToggleTerminal: () => void;
  detail: DetailLevel;
  onChangeDetail: (next: DetailLevel) => void;
  activeThreadId: string;
  sessionTitle: string;
  activeAgent: string;
  workspacePath: string;
  activeMode: string;
  availableModes: string[];
  supportsPlanMode: boolean;
  onChangeMode: (nextMode: string) => void;
  hubStatus: HubStatusMsg;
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
  terminalOpen,
  onToggleTerminal,
  detail,
  onChangeDetail,
  activeThreadId,
  sessionTitle,
  activeAgent,
  workspacePath,
  activeMode,
  availableModes,
  supportsPlanMode,
  onChangeMode,
  hubStatus,
  onRetryHub,
  onOpenPalette,
  onOpenSettings,
}: TopBarProps) {
  const isPlan = activeMode === 'plan';
  const showModeSeg = supportsPlanMode || availableModes.includes('plan');
  const dotClass = hubStatus.connected ? 'ok' : hubStatus.reconnecting ? 'warn' : 'err';
  const statusLabel = hubStatus.connected
    ? t.hostConnected
    : hubStatus.reconnecting
      ? t.hostReconnecting
      : t.hostOffline;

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
          {activeThreadId ? <AgentIcon agent={activeAgent} size={20} /> : <ModexMark size={22} />}
          <span className="mx-topbar-title">
            {activeThreadId ? sessionTitle || activeThreadId : t.appTitle}
          </span>
          {workspacePath && (
            <span className="mx-topbar-subtitle mono" title={workspacePath}>
              {workspacePath}
            </span>
          )}
        </div>
      </div>

      <div className="mx-topbar-right">
        {showModeSeg && (
          <div className="mx-seg" role="group" aria-label={t.modeLabel}>
            <button
              type="button"
              className={`mx-seg-item ${!isPlan ? 'active' : ''}`}
              onClick={() => onChangeMode(availableModes.find((m) => m !== 'plan') || 'default')}
              aria-pressed={!isPlan}
            >
              {t.defaultMode}
            </button>
            <button
              type="button"
              className={`mx-seg-item ${isPlan ? 'active-plan' : ''}`}
              onClick={() => onChangeMode('plan')}
              aria-pressed={isPlan}
            >
              {t.plan}
            </button>
          </div>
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

        <button
          type="button"
          className="mx-pill"
          style={{ cursor: hubStatus.connected ? 'default' : 'pointer' }}
          onClick={() => {
            if (!hubStatus.connected) onRetryHub();
          }}
          title={hubStatus.error || statusLabel}
        >
          <span className={`mx-dot ${dotClass}`} />
          <span>{statusLabel}</span>
          {!hubStatus.connected && <RefreshCw size={12} />}
        </button>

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
