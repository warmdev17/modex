import { useEffect, useState } from 'react';
import { Copy, ExternalLink, Globe, Monitor, OctagonX, Plug, RefreshCw, Trash2 } from 'lucide-react';
import type { Dict } from '../../i18n/strings';
import { AgentIcon, BrowserBrandIcon } from '../icons/BrandIcons';
import {
  formatComputerMcpCommand,
  parseComputerMCPAgents,
  parseComputerStatus,
  type BrowserConnectResult,
  type ComputerUseConfigPatch,
  type ComputerUseMCPRegisterResult,
  type ComputerUseStatus,
} from '../../lib/computerUse';
import type { ModexWSClient } from '../../lib/wsClient';

interface ComputerUseTabProps {
  t: Dict;
  connected: boolean;
  client: ModexWSClient | null;
  computerSupported: boolean;
  onOpenComputerView?: () => void;
  onConfigUpdated?: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function ComputerUseTab({
  t,
  connected,
  client,
  computerSupported,
  onOpenComputerView,
  onConfigUpdated,
  onToast,
}: ComputerUseTabProps) {
  const [status, setStatus] = useState<ComputerUseStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [denyDraft, setDenyDraft] = useState('');
  const [allowDraft, setAllowDraft] = useState('');

  const load = async () => {
    if (!client || !connected || !computerSupported) return;
    setLoading(true);
    try {
      const res = await client.call<unknown>('computer/status', {});
      const parsed = parseComputerStatus(res);
      setStatus(parsed);
      setDenyDraft((parsed?.config?.domain_denylist ?? []).join(', '));
      setAllowDraft((parsed?.config?.domain_allowlist ?? []).join(', '));
      setError('');
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, [client, computerSupported, connected]);

  const applyPatch = async (patch: ComputerUseConfigPatch) => {
    if (!client || !connected || !computerSupported) return;
    setSaving(true);
    try {
      await client.call('computer/config/set', { ...patch });
      await load();
      onConfigUpdated?.();
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      onToast(msg, true);
    } finally {
      setSaving(false);
    }
  };

  const handlePanicStop = async () => {
    if (!client || !connected) return;
    setSaving(true);
    try {
      await client.call('computer/panic_stop', { terminate: true });
      await load();
      onConfigUpdated?.();
    } catch (err) {
      onToast(err instanceof Error ? err.message : String(err), true);
    } finally {
      setSaving(false);
    }
  };

  const [connectingBrowserId, setConnectingBrowserId] = useState('');
  const [reloadingExtension, setReloadingExtension] = useState(false);
  const [registeringAgent, setRegisteringAgent] = useState('');

  const handleReloadExtension = async () => {
    if (!client || !connected || !computerSupported) return;
    setReloadingExtension(true);
    try {
      await client.call('computer/browser/reload_extension', {});
      onToast(t.computerExtReloadedToast);
      window.setTimeout(() => {
        void load();
      }, 1200);
    } catch (err) {
      onToast(err instanceof Error ? err.message : String(err), true);
    } finally {
      setReloadingExtension(false);
    }
  };

  const parseDomainListInput = (raw: string): string[] =>
    raw
      .split(/[,\n;]+/)
      .map((s) => s.trim())
      .filter(Boolean);

  const handleRegisterMcp = async (agent: string, enabled: boolean) => {
    if (!client || !connected || !computerSupported) return;
    setRegisteringAgent(agent);
    try {
      const res = await client.call<ComputerUseMCPRegisterResult>('computer/mcp/register', {
        agent,
        enabled,
      });
      const updatedAgents = parseComputerMCPAgents(res?.agents);
      if (updatedAgents.length > 0) {
        setStatus((prev) => (prev ? { ...prev, mcp_agents: updatedAgents } : prev));
      }
      const targetLabel =
        agent === 'all'
          ? 'all'
          : updatedAgents.find((a) => a.agent === agent)?.label || agent;
      const baseMsg = enabled
        ? t.computerMcpRegisteredToast.replace('{agent}', targetLabel)
        : t.computerMcpRemovedToast.replace('{agent}', targetLabel);
      onToast(res?.note ? `${baseMsg} ${res.note}` : baseMsg);
      await load();
      onConfigUpdated?.();
    } catch (err) {
      onToast(err instanceof Error ? err.message : String(err), true);
    } finally {
      setRegisteringAgent('');
    }
  };

  const handleConnectBrowser = async (browserId: string) => {
    if (!client || !connected || !computerSupported) return;
    setConnectingBrowserId(browserId);
    try {
      const res = await client.call<BrowserConnectResult>('computer/browser/connect', {
        browser_id: browserId,
      });
      if (!res.store_url && res.extension_path) {
        void navigator.clipboard?.writeText(res.extension_path).catch(() => undefined);
      }
      const msg = res.store_url
        ? t.computerBrowserOpenedStoreToast.replace('{browser}', res.browser_name || browserId)
        : t.computerBrowserOpenedUnpackedToast.replace('{browser}', res.browser_name || browserId);
      onToast(msg);
      await load();
      onConfigUpdated?.();
    } catch (err) {
      onToast(err instanceof Error ? err.message : String(err), true);
    } finally {
      setConnectingBrowserId('');
    }
  };

  if (!computerSupported) {
    return (
      <div className="mx-settings-pane">
        <div className="mx-settings-card">
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <Monitor size={18} style={{ color: 'var(--mx-subtext)' }} />
            <div>
              <div style={{ fontWeight: 600 }}>{t.computerViewTitle}</div>
              <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)', marginTop: 2 }}>
                {t.computerUseUnsupportedHost}
              </div>
            </div>
          </div>
        </div>
      </div>
    );
  }

  const cfg = status?.config;
  const diag = status?.diagnostics;
  const sess = status?.session;
  const mcpCmd = formatComputerMcpCommand(status?.mcp_command);
  const mcpAgents = status?.mcp_agents ?? [];
  const installedMcpAgents = mcpAgents.filter((a) => a.installed);
  const readyMcpCount = mcpAgents.filter((a) => a.registered && !a.needs_update && !a.disabled).length;
  const hasPendingMcp = installedMcpAgents.some((a) => !a.registered || a.needs_update || a.disabled);

  return (
    <div className="mx-settings-pane" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <div className="mx-settings-card" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
            <Monitor size={18} style={{ color: cfg?.enabled ? 'var(--mx-accent)' : 'var(--mx-subtext)', flexShrink: 0 }} />
            <div style={{ minWidth: 0 }}>
              <div style={{ fontWeight: 600 }}>{t.computerUseEnableLabel}</div>
              <div style={{ fontSize: 12, color: 'var(--mx-subtext)', marginTop: 2 }}>
                {t.computerUseEnableHint}
              </div>
            </div>
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0 }}>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              onClick={() => void load()}
              disabled={loading || !connected}
              aria-label={t.refresh}
              title={t.refresh}
            >
              <RefreshCw size={15} className={loading ? 'mx-spin' : ''} />
            </button>
            <button
              type="button"
              role="switch"
              aria-checked={Boolean(cfg?.enabled)}
              aria-label={t.computerUseEnableLabel}
              className={`mx-switch${cfg?.enabled ? ' on' : ''}`}
              disabled={!cfg || saving || !connected}
              onClick={() => void applyPatch({ enabled: !cfg?.enabled })}
            >
              <span className="mx-switch-thumb" />
            </button>
          </div>
        </div>

        {status?.config_warning && (
          <div className="mx-callout warn" style={{ fontSize: 12 }}>
            {status.config_warning}
          </div>
        )}
        {error && (
          <div className="mx-callout err" style={{ fontSize: 12 }}>
            {error}
          </div>
        )}

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
          <div>
            <div style={{ fontSize: 13, fontWeight: 500 }}>{t.computerUseWmLabel}</div>
            <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{t.computerUseWmHint}</div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={Boolean(cfg?.use_window_manager)}
            aria-label={t.computerUseWmLabel}
            className={`mx-switch${cfg?.use_window_manager ? ' on' : ''}`}
            disabled={!cfg || saving || !connected}
            onClick={() => void applyPatch({ use_window_manager: !cfg?.use_window_manager })}
          >
            <span className="mx-switch-thumb" />
          </button>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
          <div>
            <div style={{ fontSize: 13, fontWeight: 500 }}>{t.computerBrowserPersistLabel}</div>
            <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{t.computerBrowserPersistHint}</div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={cfg?.persistent_browser_profile !== false}
            aria-label={t.computerBrowserPersistLabel}
            className={`mx-switch${cfg?.persistent_browser_profile !== false ? ' on' : ''}`}
            disabled={!cfg || saving || !connected}
            onClick={() => void applyPatch({ persistent_browser_profile: cfg?.persistent_browser_profile === false })}
          >
            <span className="mx-switch-thumb" />
          </button>
        </div>

        {status?.browser?.profile_exists && (
          <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
            <button
              type="button"
              className="mx-btn mx-btn-sm"
              disabled={saving || !connected}
              onClick={async () => {
                if (!client) return;
                setSaving(true);
                try {
                  await client.call('computer/browser/clear_profile', {});
                  await load();
                  onConfigUpdated?.();
                } catch (err) {
                  onToast(err instanceof Error ? err.message : String(err), true);
                } finally {
                  setSaving(false);
                }
              }}
            >
              <Trash2 size={13} />
              <span>{t.computerBrowserClearProfile}</span>
            </button>
          </div>
        )}

        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12 }}>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12, color: 'var(--mx-subtext)' }}>
            {t.computerUseIdleTimeout}
            <select
              className="mx-input"
              aria-label={t.computerUseIdleTimeout}
              value={cfg?.idle_timeout_sec ?? 900}
              disabled={!cfg || saving}
              onChange={(e) => void applyPatch({ idle_timeout_sec: Number(e.target.value) })}
            >
              <option value={300}>5m</option>
              <option value={900}>15m</option>
              <option value={1800}>30m</option>
              <option value={3600}>60m</option>
            </select>
          </label>

          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12, color: 'var(--mx-subtext)' }}>
            {t.computerUseStreamFps}
            <select
              className="mx-input"
              aria-label={t.computerUseStreamFps}
              value={cfg?.stream_max_fps ?? 6}
              disabled={!cfg || saving}
              onChange={(e) => void applyPatch({ stream_max_fps: Number(e.target.value) })}
            >
              <option value={2}>2 FPS</option>
              <option value={4}>4 FPS</option>
              <option value={6}>6 FPS</option>
              <option value={8}>8 FPS</option>
            </select>
          </label>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
          <span style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
            {sess
              ? `${sess.display || 'sandbox'} · ${sess.width}×${sess.height} · ${sess.state}`
              : t.computerStateStopped}
          </span>
          <div style={{ display: 'flex', gap: 8 }}>
            {onOpenComputerView && (
              <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" onClick={onOpenComputerView}>
                <ExternalLink size={13} />
                <span>{t.computerViewOpen}</span>
              </button>
            )}
            {sess && (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-danger"
                disabled={saving}
                onClick={() => void handlePanicStop()}
              >
                <OctagonX size={13} />
                <span>{t.computerPanicStop}</span>
              </button>
            )}
          </div>
        </div>
      </div>

      <div className="mx-settings-card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <Globe size={16} style={{ color: status?.browser?.extension_connected ? 'var(--mx-accent)' : 'var(--mx-subtext)' }} />
            <span style={{ fontSize: 13, fontWeight: 600 }}>{t.computerBrowserConnectTitle}</span>
          </div>
          <span className="mx-pill" style={{ fontSize: 11 }}>
            <span className={`mx-dot ${status?.browser?.extension_connected ? 'ok' : 'warn'}`} />
            {status?.browser?.extension_connected ? t.computerBrowserExtConnected : t.computerBrowserExtWaiting}
          </span>
        </div>
        <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
          {t.computerBrowserConnectHint}
        </div>
        {(status?.browser?.installed_browsers ?? []).length > 0 ? (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            {(status?.browser?.installed_browsers ?? []).map((br) => {
              const isConnecting = connectingBrowserId === br.id;
              const sub = br.connected
                ? `${t.computerBrowserExtConnected} · ${br.tab_count} ${t.computerBrowserConnectedTabs}`
                : br.manifest_installed
                  ? t.computerBrowserReadyToLoad
                  : t.computerBrowserExtWaiting;
              return (
                <div
                  key={br.id}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 10,
                    padding: '8px 10px',
                    borderRadius: 12,
                    background: 'var(--mx-surface-soft)',
                  }}
                >
                  <BrowserBrandIcon brand={br.id} size={18} />
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <div style={{ fontSize: 12.5, fontWeight: 600 }}>{br.name}</div>
                    <div style={{ fontSize: 11.5, color: br.connected ? 'var(--mx-accent)' : 'var(--mx-subtext)' }}>
                      {sub}
                    </div>
                  </div>
                  <button
                    type="button"
                    className={`mx-btn mx-btn-sm${br.connected ? '' : ' mx-btn-primary'}`}
                    disabled={!connected || Boolean(connectingBrowserId)}
                    onClick={() => void handleConnectBrowser(br.id)}
                  >
                    {br.connected || br.manifest_installed
                      ? (isConnecting ? '…' : t.computerBrowserOpenBtn)
                      : (isConnecting ? '…' : t.computerBrowserConnectBtn)}
                  </button>
                </div>
              );
            })}
          </div>
        ) : (
          <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
            {t.computerBrowserNotInstalled}
          </div>
        )}
        {status?.browser?.extension_path && (
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, paddingTop: 2 }}>
            <code className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)', wordBreak: 'break-all' }}>
              {status.browser.extension_path}
            </code>
            <button
              type="button"
              className="mx-btn mx-btn-sm"
              onClick={() => {
                void navigator.clipboard?.writeText(status?.browser?.extension_path || '');
                onToast(t.copied);
              }}
            >
              <Copy size={13} />
              <span>{t.computerBrowserCopyPath}</span>
            </button>
          </div>
        )}
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <code className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
            {status?.browser?.extension_install_cmd || 'modex browser install-extension'}
          </code>
          <button
            type="button"
            className="mx-btn mx-btn-sm"
            onClick={() => {
              void navigator.clipboard?.writeText(status?.browser?.extension_install_cmd || 'modex browser install-extension');
              onToast(t.copied);
            }}
          >
            <Copy size={13} />
            <span>{t.copy}</span>
          </button>
        </div>
        {status?.browser?.extension_version_mismatch && (
          <div className="mx-callout warn" role="alert" style={{ fontSize: 12 }}>
            {t.computerExtVersionMismatch
              .replace('{got}', status.browser.extension_version || '?')
              .replace('{want}', status.browser.expected_extension_version || '?')}
          </div>
        )}
        {status?.browser?.extension_connected && (
          <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
            <button
              type="button"
              className="mx-btn mx-btn-sm"
              disabled={!connected || reloadingExtension}
              onClick={() => void handleReloadExtension()}
            >
              <RefreshCw size={13} />
              <span>{t.computerExtReloadBtn}</span>
            </button>
          </div>
        )}
      </div>

      <div className="mx-settings-card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div style={{ fontSize: 13, fontWeight: 600 }}>{t.computerGuardTitle}</div>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
          <div>
            <div style={{ fontSize: 13, fontWeight: 500 }}>{t.computerAutoTakeoverLabel}</div>
            <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{t.computerAutoTakeoverHint}</div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={cfg?.auto_takeover_sensitive !== false}
            aria-label={t.computerAutoTakeoverLabel}
            className={`mx-switch${cfg?.auto_takeover_sensitive !== false ? ' on' : ''}`}
            disabled={!cfg || saving || !connected}
            onClick={() => void applyPatch({ auto_takeover_sensitive: cfg?.auto_takeover_sensitive === false })}
          >
            <span className="mx-switch-thumb" />
          </button>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
          <div>
            <div style={{ fontSize: 13, fontWeight: 500 }}>{t.computerExtTabCloseLabel}</div>
            <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{t.computerExtTabCloseHint}</div>
          </div>
          <div className="mx-seg" role="group" aria-label={t.computerExtTabCloseLabel}>
            {(['detach', 'close'] as const).map((mode) => {
              const active = (cfg?.extension_tab_close_action ?? 'detach') === mode;
              return (
                <button
                  key={mode}
                  type="button"
                  aria-pressed={active}
                  className={`mx-seg-item${active ? ' active' : ''}`}
                  disabled={!cfg || saving || !connected}
                  onClick={() => {
                    if (!active) void applyPatch({ extension_tab_close_action: mode });
                  }}
                >
                  {mode === 'detach' ? t.computerExtTabCloseDetach : t.computerExtTabCloseClose}
                </button>
              );
            })}
          </div>
        </div>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
          <span style={{ color: 'var(--mx-subtext)' }}>{t.computerDenylistLabel}</span>
          <input
            type="text"
            className="mx-input"
            aria-label={t.computerDenylistLabel}
            placeholder="*.bank.com, vault.bitwarden.com"
            value={denyDraft}
            disabled={!cfg || saving || !connected}
            onChange={(e) => setDenyDraft(e.target.value)}
          />
        </label>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
          <span style={{ color: 'var(--mx-subtext)' }}>{t.computerAllowlistLabel}</span>
          <input
            type="text"
            className="mx-input"
            aria-label={t.computerAllowlistLabel}
            placeholder="localhost, github.com"
            value={allowDraft}
            disabled={!cfg || saving || !connected}
            onChange={(e) => setAllowDraft(e.target.value)}
          />
        </label>
        <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-primary"
            disabled={!cfg || saving || !connected}
            onClick={() =>
              void applyPatch({
                domain_denylist: parseDomainListInput(denyDraft),
                domain_allowlist: parseDomainListInput(allowDraft),
              })
            }
          >
            <span>{t.computerGuardSaveBtn}</span>
          </button>
        </div>
      </div>

      {(mcpAgents.length > 0 || mcpCmd) && (
        <div className="mx-settings-card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <Plug size={16} style={{ color: readyMcpCount > 0 ? 'var(--mx-accent)' : 'var(--mx-subtext)' }} />
              <span style={{ fontSize: 13, fontWeight: 600 }}>{t.computerMcpAgentsTitle}</span>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              {installedMcpAgents.length > 0 && (
                <span className="mx-pill" style={{ fontSize: 11 }}>
                  <span className={`mx-dot ${readyMcpCount > 0 ? 'ok' : 'warn'}`} />
                  {t.computerMcpConnectedSummary
                    .replace('{ready}', String(readyMcpCount))
                    .replace('{total}', String(installedMcpAgents.length))}
                </span>
              )}
              {hasPendingMcp && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-primary"
                  disabled={!connected || Boolean(registeringAgent)}
                  onClick={() => void handleRegisterMcp('all', true)}
                >
                  {registeringAgent === 'all' ? '…' : t.computerMcpRegisterAll}
                </button>
              )}
            </div>
          </div>
          <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
            {t.computerMcpAgentsHint}
          </div>
          {mcpAgents.length > 0 && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              {mcpAgents.map((ag) => {
                const isBusy = registeringAgent === ag.agent || registeringAgent === 'all';
                const statusLabel = ag.error
                  ? ag.error
                  : ag.needs_update
                    ? t.computerMcpOutdated
                    : ag.registered
                      ? t.computerMcpRegistered
                      : ag.disabled
                        ? t.computerMcpDisabled
                        : ag.installed
                          ? t.computerMcpNotConnected
                          : t.computerMcpNotInstalled;
                const actionLabel = ag.needs_update
                  ? t.computerMcpUpdateBtn
                  : ag.disabled
                    ? t.computerMcpEnableBtn
                    : ag.registered
                      ? t.computerMcpDisconnectBtn
                      : t.computerMcpConnectBtn;
                const nextEnabled = !ag.registered || Boolean(ag.needs_update) || Boolean(ag.disabled);
                const statusColor = ag.error
                  ? 'var(--mx-danger)'
                  : ag.needs_update
                    ? 'var(--mx-warn)'
                    : ag.registered
                      ? 'var(--mx-accent)'
                      : 'var(--mx-subtext)';
                return (
                  <div
                    key={ag.agent}
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 10,
                      padding: '8px 10px',
                      borderRadius: 12,
                      background: 'var(--mx-surface-soft)',
                    }}
                  >
                    <AgentIcon agent={ag.agent} size={18} />
                    <div style={{ minWidth: 0, flex: 1 }}>
                      <div style={{ fontSize: 12.5, fontWeight: 600 }}>{ag.label}</div>
                      <div
                        style={{
                          fontSize: 11.5,
                          color: statusColor,
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap',
                        }}
                        title={ag.config_path ? `${statusLabel} · ${ag.config_path}` : statusLabel}
                      >
                        {ag.config_path ? `${statusLabel} · ${ag.config_path}` : statusLabel}
                      </div>
                    </div>
                    <button
                      type="button"
                      className={`mx-btn mx-btn-sm${nextEnabled && ag.installed ? ' mx-btn-primary' : ''}`}
                      disabled={!connected || Boolean(registeringAgent) || (!ag.installed && !ag.registered && !ag.disabled)}
                      onClick={() => void handleRegisterMcp(ag.agent, nextEnabled)}
                    >
                      {isBusy ? '…' : actionLabel}
                    </button>
                  </div>
                );
              })}
            </div>
          )}
          {mcpCmd && (
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, paddingTop: 2 }}>
              <code className="mono" style={{ fontSize: 11, wordBreak: 'break-all', color: 'var(--mx-subtext)' }}>
                {mcpCmd}
              </code>
              <button
                type="button"
                className="mx-btn mx-btn-sm"
                onClick={() => {
                  void navigator.clipboard?.writeText(mcpCmd);
                  onToast(t.copied);
                }}
              >
                <Copy size={13} />
                <span>{t.copy}</span>
              </button>
            </div>
          )}
        </div>
      )}

      <div className="mx-settings-card" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <div style={{ fontSize: 13, fontWeight: 600 }}>{t.computerUseDiagnostics}</div>
        {diag?.reason && <div style={{ fontSize: 12, color: 'var(--mx-warn)' }}>{diag.reason}</div>}
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(220px, 1fr))', gap: 8 }}>
          {(diag?.tools ?? []).map((tool) => (
            <div
              key={tool.name}
              style={{
                display: 'flex',
                flexDirection: 'column',
                gap: 2,
                padding: '8px 10px',
                borderRadius: 12,
                background: 'var(--mx-surface-soft)',
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12.5, fontWeight: 600 }}>
                <span className={`mx-dot ${tool.available ? 'ok' : tool.required ? 'err' : 'warn'}`} />
                <span>{tool.name}</span>
                {tool.required && (
                  <span style={{ marginLeft: 'auto', fontSize: 10.5, color: 'var(--mx-subtext)' }}>req</span>
                )}
              </div>
              <div
                className="mono"
                style={{ fontSize: 11, color: 'var(--mx-subtext)', overflow: 'hidden', textOverflow: 'ellipsis' }}
                title={tool.available ? tool.path : tool.install_hint}
              >
                {tool.available ? tool.path || 'ok' : tool.install_hint || t.unavailable}
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
