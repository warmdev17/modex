import { useEffect, useState } from 'react';
import {
  Activity,
  Check,
  Edit3,
  FolderOpen,
  Globe,
  KeyRound,
  Laptop,
  Link2,
  Plus,
  RefreshCw,
  Server,
  Trash2,
} from 'lucide-react';
import { CloudAccountSection } from './CloudAccountSection';
import { ConfirmDialog } from './ConfirmDialog';
import { LocalHostPairCard } from './LocalHostPairCard';
import { Skeleton, SkeletonLines } from './Skeleton';
import { isTauriRuntime } from '../lib/bridgeConfig';
import { pickNativeFile } from '../lib/tauriNative';
import type { Dict } from '../i18n/strings';
import type {
  HostPlatform,
  HostProfile,
  HostSaveInput,
  HostTestResult,
  ParsedPairURI,
  RelayDiscoveredHost,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface HostsSectionProps {
  t: Dict;
  client?: ModexWSClient | null;
  hosts: HostProfile[];
  activeHostId: string;
  loading: boolean;
  switchingHost: boolean;
  onConnectHost: (id: string) => Promise<void>;
  onCloudHostConnected?: (res: { host_id: string; host_name: string; host_transport: string }) => Promise<void> | void;
  onCloudStateChanged?: (activeHostId?: string) => Promise<void> | void;
  onSaveHost: (input: HostSaveInput) => Promise<HostProfile>;
  onDeleteHost: (id: string) => Promise<{ ok: boolean; active_host_id: string }>;
  onTestHost: (id: string) => Promise<HostTestResult>;
  onParsePairUri: (uri: string) => Promise<ParsedPairURI>;
  onDiscoverRelayHosts: (req: {
    host_id?: string;
    relay_url: string;
    relay_tls_pin?: string;
    relay_token?: string;
  }) => Promise<RelayDiscoveredHost[]>;
  incomingPairUri?: string;
  onConsumeIncomingPairUri?: () => void;
  onSubDialogChange?: (open: boolean) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

interface HostDraft {
  id?: string;
  name: string;
  mode: 'direct' | 'relay' | 'auto';
  platform: HostPlatform;
  host: string;
  port: string;
  user: string;
  host_fingerprint: string;
  host_binary: string;
  state_dir: string;
  keyMode: 'path' | 'paste';
  identity_path: string;
  private_key_pem: string;
  relay_url: string;
  relay_tls_pin: string;
  relay_host_id: string;
  relay_token: string;
  has_key: boolean;
  has_relay_token: boolean;
}

function emptyDraft(): HostDraft {
  return {
    name: '',
    mode: 'direct',
    platform: 'posix',
    host: '',
    port: '22',
    user: '',
    host_fingerprint: '',
    host_binary: '',
    state_dir: '',
    keyMode: 'path',
    identity_path: '~/.ssh/id_ed25519',
    private_key_pem: '',
    relay_url: 'https://relay.modex.io.vn',
    relay_tls_pin: '',
    relay_host_id: '',
    relay_token: '',
    has_key: false,
    has_relay_token: false,
  };
}

function draftFromProfile(p: HostProfile): HostDraft {
  const mode: 'direct' | 'relay' | 'auto' =
    p.mode === 'relay' || p.mode === 'auto' ? p.mode : 'direct';
  const platform: HostPlatform = p.platform === 'windows' ? 'windows' : 'posix';
  return {
    id: p.id,
    name: p.name,
    mode,
    platform,
    host: p.host ?? '',
    port: p.port ? String(p.port) : '22',
    user: p.user ?? '',
    host_fingerprint: p.host_fingerprint ?? '',
    host_binary: p.host_binary ?? '',
    state_dir: p.state_dir ?? '',
    keyMode: p.key_source === 'managed' ? 'paste' : 'path',
    identity_path: p.identity_path ?? '',
    private_key_pem: '',
    relay_url: p.relay_url ?? 'https://relay.modex.io.vn',
    relay_tls_pin: p.relay_tls_pin ?? '',
    relay_host_id: p.relay_host_id ?? '',
    relay_token: '',
    has_key: p.has_key,
    has_relay_token: p.has_relay_token,
  };
}

function modeBadge(t: Dict, mode: string): string {
  switch (mode) {
    case 'local':
      return 'Local';
    case 'relay':
      return t.hostModeRelay;
    case 'auto':
      return t.hostModeAuto;
    default:
      return t.hostModeDirect;
  }
}

export function HostsSection({
  t,
  client,
  hosts,
  activeHostId,
  loading,
  switchingHost,
  onConnectHost,
  onCloudHostConnected,
  onCloudStateChanged,
  onSaveHost,
  onDeleteHost,
  onTestHost,
  onParsePairUri,
  onDiscoverRelayHosts,
  incomingPairUri,
  onConsumeIncomingPairUri,
  onSubDialogChange,
  onToast,
}: HostsSectionProps) {
  const [editing, setEditing] = useState<HostDraft | null>(null);
  const [pairUriInput, setPairUriInput] = useState('');
  const [pairBusy, setPairBusy] = useState(false);
  const [discoverBusy, setDiscoverBusy] = useState(false);
  const [discovered, setDiscovered] = useState<RelayDiscoveredHost[]>([]);
  const [saving, setSaving] = useState(false);
  const [formErr, setFormErr] = useState('');
  const [testingId, setTestingId] = useState<string>('');
  const [testResults, setTestResults] = useState<Record<string, HostTestResult>>({});
  const [deleteTarget, setDeleteTarget] = useState<HostProfile | null>(null);
  const [deleting, setDeleting] = useState(false);

  const openConfirmDelete = (prof: HostProfile | null) => {
    setDeleteTarget(prof);
    onSubDialogChange?.(Boolean(prof));
  };

  const runTest = async (id: string) => {
    setTestingId(id);
    try {
      const res = await onTestHost(id);
      setTestResults((prev) => ({ ...prev, [id]: res }));
      if (res.ok) {
        onToast(`${res.remote_version || 'Host reachable'} (${res.latency_ms} ms)`);
      } else {
        onToast(res.error || 'Connection test failed', true);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Host test failed', true);
    } finally {
      setTestingId('');
    }
  };

  const handleImportPair = async (explicitUri?: string) => {
    const uri = (explicitUri ?? pairUriInput).trim();
    if (!uri) return;
    setPairBusy(true);
    setFormErr('');
    try {
      const p = await onParsePairUri(uri);
      setEditing((cur) => {
        const base = cur ?? emptyDraft();
        return {
          ...base,
          name: base.name || p.name || p.host,
          host: p.host,
          port: String(p.port || 22),
          user: p.user,
          host_fingerprint: p.host_fingerprint,
          platform: p.platform,
          host_binary: p.host_binary ?? base.host_binary,
          state_dir: p.state_dir ?? base.state_dir,
        };
      });
      setPairUriInput('');
      onToast('Imported modex://pair host parameters');
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Invalid modex://pair URI';
      setFormErr(msg);
      if (explicitUri) onToast(msg, true);
    } finally {
      setPairBusy(false);
    }
  };

  useEffect(() => {
    const clean = incomingPairUri?.trim();
    if (!clean) return;
    setEditing((cur) => cur ?? emptyDraft());
    onConsumeIncomingPairUri?.();
    void handleImportPair(clean);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [incomingPairUri]);

  const handleDiscoverRelay = async () => {
    if (!editing) return;
    setDiscoverBusy(true);
    setFormErr('');
    try {
      const list = await onDiscoverRelayHosts({
        host_id: editing.id,
        relay_url: editing.relay_url.trim(),
        relay_tls_pin: editing.relay_tls_pin.trim() || undefined,
        relay_token: editing.relay_token.trim() || undefined,
      });
      setDiscovered(list);
      if (list.length === 0) {
        onToast('No hosts found for this Cloud Relay token');
      }
    } catch (err) {
      setFormErr(err instanceof Error ? err.message : 'Relay discovery failed');
    } finally {
      setDiscoverBusy(false);
    }
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editing || saving) return;
    setSaving(true);
    setFormErr('');
    try {
      const portNum = Number.parseInt(editing.port.trim() || '22', 10);
      const payload: HostSaveInput = {
        id: editing.id,
        name: editing.name.trim(),
        mode: editing.mode,
        platform: editing.platform,
        host: editing.host.trim() || undefined,
        port: Number.isFinite(portNum) ? portNum : 22,
        user: editing.user.trim(),
        host_fingerprint: editing.host_fingerprint.trim(),
        host_binary: editing.host_binary.trim() || undefined,
        state_dir: editing.state_dir.trim() || undefined,
        identity_path: editing.keyMode === 'path' ? editing.identity_path.trim() || undefined : '',
        private_key_pem:
          editing.keyMode === 'paste' && editing.private_key_pem.trim()
            ? editing.private_key_pem.trim()
            : undefined,
        clear_managed_key: editing.keyMode === 'path',
        relay_url: editing.relay_url.trim() || undefined,
        relay_tls_pin: editing.relay_tls_pin.trim() || undefined,
        relay_host_id: editing.relay_host_id.trim() || undefined,
        relay_token: editing.relay_token.trim() || undefined,
      };
      const saved = await onSaveHost(payload);
      setEditing(null);
      setPairUriInput('');
      setDiscovered([]);
      onToast(`Saved host "${saved.name}"`);
    } catch (err) {
      setFormErr(err instanceof Error ? err.message : 'Failed saving host profile');
    } finally {
      setSaving(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget || deleting) return;
    setDeleting(true);
    try {
      await onDeleteHost(deleteTarget.id);
      onToast(`Removed host "${deleteTarget.name}"`);
      openConfirmDelete(null);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed deleting host', true);
    } finally {
      setDeleting(false);
    }
  };

  const visibleHosts = client ? hosts.filter((h) => !h.cloud_managed) : hosts;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      {client && !editing && activeHostId === 'local' && (
        <LocalHostPairCard t={t} client={client} onToast={onToast} />
      )}

      {client && !editing && (
        <CloudAccountSection
          t={t}
          client={client}
          hosts={hosts}
          activeHostId={activeHostId}
          switchingHost={switchingHost}
          onCloudHostConnected={onCloudHostConnected}
          onCloudStateChanged={onCloudStateChanged}
          onSubDialogChange={onSubDialogChange}
          onToast={onToast}
        />
      )}

      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
        <p style={{ margin: 0, fontSize: 12.5, color: 'var(--mx-subtext)' }}>
          {client ? t.cloudManualHostsHeader : t.hostsSubtitle}
        </p>
        {!editing && (
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-primary"
            onClick={() => {
              setFormErr('');
              setPairUriInput('');
              setDiscovered([]);
              setEditing(emptyDraft());
            }}
          >
            <Plus size={13} />
            <span>{t.addHost}</span>
          </button>
        )}
      </div>

      {editing ? (
        <form onSubmit={(e) => void handleSave(e)} className="mx-card" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <strong style={{ fontSize: 13 }}>
              {editing.id ? t.hostEditTitle.replace('{name}', editing.name) : t.addHost}
            </strong>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              onClick={() => {
                setEditing(null);
                setPairUriInput('');
                setFormErr('');
                setDiscovered([]);
              }}
            >
              {t.cancel}
            </button>
          </div>

          <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
            <input
              type="text"
              className="mx-input"
              placeholder="modex://pair/v1?..."
              value={pairUriInput}
              onChange={(e) => setPairUriInput(e.target.value)}
              aria-label={t.importPairUri}
            />
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              disabled={!pairUriInput.trim() || pairBusy}
              onClick={() => void handleImportPair()}
            >
              <Link2 size={12} />
              <span>{t.importPairUri}</span>
            </button>
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: '1fr auto', gap: 10, alignItems: 'end' }}>
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostDisplayName}</span>
              <input
                type="text"
                className="mx-input"
                placeholder="Workstation"
                value={editing.name}
                onChange={(e) => setEditing({ ...editing, name: e.target.value })}
              />
            </label>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostPlatform}</span>
              <div className="mx-seg" role="group" aria-label={t.hostPlatform}>
                {(
                  [
                    ['posix', 'Linux / macOS'],
                    ['windows', 'Windows'],
                  ] as Array<[HostPlatform, string]>
                ).map(([val, label]) => (
                  <button
                    key={val}
                    type="button"
                    className={`mx-seg-item ${editing.platform === val ? 'active' : ''}`}
                    onClick={() => setEditing({ ...editing, platform: val })}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
            <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostTransportMode}</span>
            <div className="mx-seg" role="group" aria-label={t.hostTransportMode} style={{ alignSelf: 'flex-start' }}>
              {(
                [
                  ['direct', t.hostModeDirect],
                  ['relay', t.hostModeRelay],
                  ['auto', t.hostModeAuto],
                ] as Array<['direct' | 'relay' | 'auto', string]>
              ).map(([val, label]) => (
                <button
                  key={val}
                  type="button"
                  className={`mx-seg-item ${editing.mode === val ? 'active' : ''}`}
                  onClick={() => setEditing({ ...editing, mode: val })}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>

          {(editing.mode === 'relay' || editing.mode === 'auto') && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8, padding: 10, borderRadius: 'var(--mx-r-card)', background: 'var(--mx-mantle)', border: '1px solid var(--mx-hairline)' }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12, fontWeight: 600 }}>
                  <Globe size={13} style={{ color: 'var(--mx-accent)' }} />
                  <span>Zero-Trust Cloud Relay</span>
                </span>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  disabled={discoverBusy || !editing.relay_url.trim() || (!editing.relay_token.trim() && !editing.has_relay_token)}
                  onClick={() => void handleDiscoverRelay()}
                >
                  {discoverBusy ? <RefreshCw size={12} className="mx-spin" /> : <Server size={12} />}
                  <span>{t.discoverRelay}</span>
                </button>
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostRelayUrl}</span>
                  <input
                    type="text"
                    className="mx-input mono"
                    value={editing.relay_url}
                    onChange={(e) => setEditing({ ...editing, relay_url: e.target.value })}
                  />
                </label>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostRelayHostId}</span>
                  <input
                    type="text"
                    className="mx-input mono"
                    placeholder="host-id"
                    value={editing.relay_host_id}
                    onChange={(e) => setEditing({ ...editing, relay_host_id: e.target.value })}
                  />
                </label>
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                    {t.hostRelayToken} {editing.has_relay_token ? t.hostRelayTokenKeepHint : ''}
                  </span>
                  <input
                    type="password"
                    className="mx-input mono"
                    placeholder={editing.has_relay_token ? 'Saved on local host' : 'Bearer token'}
                    value={editing.relay_token}
                    onChange={(e) => setEditing({ ...editing, relay_token: e.target.value })}
                  />
                </label>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostRelayTlsPin}</span>
                  <input
                    type="text"
                    className="mx-input mono"
                    placeholder="SHA256:..."
                    value={editing.relay_tls_pin}
                    onChange={(e) => setEditing({ ...editing, relay_tls_pin: e.target.value })}
                  />
                </label>
              </div>
              {discovered.length > 0 && (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  {discovered.map((dh) => (
                    <button
                      key={dh.host_id}
                      type="button"
                      className="mx-popover-item"
                      style={{ justifyContent: 'space-between', border: '1px solid var(--mx-hairline)' }}
                      onClick={() =>
                        setEditing({
                          ...editing,
                          name: editing.name || dh.name || dh.host_id,
                          relay_host_id: dh.host_id,
                          user: dh.ssh_user || editing.user,
                          host_fingerprint: dh.ssh_host_pin || editing.host_fingerprint,
                          state_dir: dh.state_dir || editing.state_dir,
                          platform:
                            dh.kind === 'windows' || /^[A-Za-z]:[\\/]/.test(dh.state_dir || '')
                              ? 'windows'
                              : editing.platform,
                        })
                      }
                    >
                      <span>
                        <strong>{dh.name || dh.host_id}</strong>{' '}
                        <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
                          ({dh.host_id})
                        </span>
                      </span>
                      <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>
                        <span className={`mx-dot ${dh.online ? 'ok' : 'err'}`} />
                        <span>{dh.online ? 'online' : 'offline'}</span>
                      </span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}

          <div style={{ display: 'grid', gridTemplateColumns: editing.mode === 'relay' ? '1fr 1fr' : '1.4fr 0.6fr 1fr', gap: 8 }}>
            {editing.mode !== 'relay' && (
              <>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostSshHost}</span>
                  <input
                    type="text"
                    className="mx-input mono"
                    placeholder="100.80.1.2"
                    value={editing.host}
                    onChange={(e) => setEditing({ ...editing, host: e.target.value })}
                  />
                </label>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostSshPort}</span>
                  <input
                    type="number"
                    className="mx-input mono"
                    value={editing.port}
                    onChange={(e) => setEditing({ ...editing, port: e.target.value })}
                  />
                </label>
              </>
            )}
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostSshUser}</span>
              <input
                type="text"
                className="mx-input mono"
                placeholder="warmdev"
                value={editing.user}
                onChange={(e) => setEditing({ ...editing, user: e.target.value })}
              />
            </label>
          </div>

          <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
            <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostFingerprint}</span>
            <input
              type="text"
              className="mx-input mono"
              placeholder="SHA256:..."
              value={editing.host_fingerprint}
              onChange={(e) => setEditing({ ...editing, host_fingerprint: e.target.value })}
            />
          </label>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                <KeyRound size={12} />
                <span>{t.hostPrivateKeyLabel}</span>
              </span>
              <div className="mx-seg" role="group" aria-label={t.hostPrivateKeyLabel}>
                {(
                  [
                    ['path', t.hostKeyModePath],
                    ['paste', t.hostKeyModePaste],
                  ] as Array<['path' | 'paste', string]>
                ).map(([val, label]) => (
                  <button
                    key={val}
                    type="button"
                    className={`mx-seg-item ${editing.keyMode === val ? 'active' : ''}`}
                    onClick={() => setEditing({ ...editing, keyMode: val })}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>
            {editing.keyMode === 'path' ? (
              <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                <input
                  type="text"
                  className="mx-input mono"
                  style={{ flex: 1, minWidth: 0 }}
                  placeholder="~/.ssh/id_ed25519"
                  value={editing.identity_path}
                  onChange={(e) => setEditing({ ...editing, identity_path: e.target.value })}
                />
                {isTauriRuntime() && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-btn-outlined"
                    title={t.browseFile}
                    aria-label={t.browseFile}
                    style={{ width: 34, height: 34, flexShrink: 0 }}
                    onClick={() => {
                      void pickNativeFile({
                        title: t.browseFile,
                        defaultPath: editing.identity_path,
                      }).then((picked) => {
                        if (picked) {
                          setEditing((cur) => (cur ? { ...cur, identity_path: picked } : cur));
                        }
                      });
                    }}
                  >
                    <FolderOpen size={14} />
                  </button>
                )}
              </div>
            ) : (
              <textarea
                rows={3}
                className="mx-input mono"
                style={{ minHeight: 72, resize: 'vertical' }}
                placeholder={
                  editing.has_key
                    ? 'Managed key saved locally — paste only to replace'
                    : '-----BEGIN OPENSSH PRIVATE KEY-----'
                }
                value={editing.private_key_pem}
                onChange={(e) => setEditing({ ...editing, private_key_pem: e.target.value })}
              />
            )}
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostRemoteBin}</span>
              <input
                type="text"
                className="mx-input mono"
                placeholder="Default (~/.local/bin/modex-host)"
                value={editing.host_binary}
                onChange={(e) => setEditing({ ...editing, host_binary: e.target.value })}
              />
            </label>
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.hostRemoteStateDir}</span>
              <input
                type="text"
                className="mx-input mono"
                placeholder="Default (~/.local/state/modex-phone)"
                value={editing.state_dir}
                onChange={(e) => setEditing({ ...editing, state_dir: e.target.value })}
              />
            </label>
          </div>

          {formErr && (
            <div style={{ fontSize: 12.5, color: 'var(--mx-danger)', padding: '6px 9px', borderRadius: 'var(--mx-r-md)', background: 'var(--mx-error-container)' }}>
              {formErr}
            </div>
          )}

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
            <button type="submit" className="mx-btn mx-btn-sm mx-btn-primary" disabled={saving}>
              {saving ? <RefreshCw size={12} className="mx-spin" /> : <Check size={12} />}
              <span>{t.save}</span>
            </button>
          </div>
        </form>
      ) : loading && visibleHosts.length === 0 ? (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }} aria-busy="true" aria-label="Loading hosts">
          {[0, 1].map((idx) => (
            <div key={idx} className="mx-card mx-skeleton-card" style={{ gap: 8 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flex: 1 }}>
                  <Skeleton circle width={16} height={16} />
                  <div style={{ flex: 1 }}>
                    <SkeletonLines widths={['48%', '32%']} height={11} gap={6} />
                  </div>
                </div>
                <div style={{ display: 'flex', gap: 6 }}>
                  <Skeleton circle width={28} height={28} />
                  <Skeleton width={68} height={28} radius={999} />
                </div>
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          {visibleHosts.map((h) => {
            const isActive = h.id === activeHostId;
            const res = testResults[h.id];
            const isTesting = testingId === h.id;
            return (
              <div key={h.id} className="mx-card" style={{ gap: 8 }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                    {h.local ? (
                      <Laptop size={15} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
                    ) : (
                      <Server size={15} style={{ color: isActive ? 'var(--mx-accent)' : 'var(--mx-subtext)', flexShrink: 0 }} />
                    )}
                    <div style={{ minWidth: 0 }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                        <strong style={{ fontSize: 13 }}>{h.local ? t.hostLocal : h.name}</strong>
                        <span className="mx-host-transport-badge">{modeBadge(t, h.mode)}</span>
                        {isActive && (
                          <span className="mx-pill" style={{ height: 20, fontSize: 10.5, borderColor: 'var(--mx-accent)', color: 'var(--mx-accent)' }}>
                            {t.activeAccountBadge}
                          </span>
                        )}
                      </div>
                      <div className="mono" style={{ fontSize: 11.5, color: 'var(--mx-subtext)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        {h.local
                          ? h.platform
                          : (() => {
                              const target = h.user ? `${h.user}@${h.host || h.relay_host_id || ''}` : h.host || h.relay_host_id;
                              const endpoint = target && h.port && h.mode !== 'relay' ? `${target}:${h.port}` : target;
                              return [endpoint, h.platform].filter(Boolean).join(' · ');
                            })()}
                      </div>
                    </div>
                  </div>

                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                    <button
                      type="button"
                      className="mx-btn mx-btn-icon mx-btn-outlined"
                      style={{ width: 28, height: 28 }}
                      disabled={isTesting}
                      title={t.testHost}
                      aria-label={`${t.testHost} ${h.name}`}
                      onClick={() => void runTest(h.id)}
                    >
                      {isTesting ? <RefreshCw size={13} className="mx-spin" /> : <Activity size={13} />}
                    </button>
                    {!isActive && (
                      <button
                        type="button"
                        className="mx-btn mx-btn-sm mx-btn-primary"
                        disabled={switchingHost}
                        onClick={() => void onConnectHost(h.id)}
                      >
                        <span>{t.connectHost}</span>
                      </button>
                    )}
                    {!h.local && (
                      <>
                        <button
                          type="button"
                          className="mx-btn mx-btn-icon"
                          title={`Edit ${h.name}`}
                          aria-label={`Edit ${h.name}`}
                          onClick={() => {
                            setFormErr('');
                            setPairUriInput('');
                            setDiscovered([]);
                            setEditing(draftFromProfile(h));
                          }}
                        >
                          <Edit3 size={14} />
                        </button>
                        <button
                          type="button"
                          className="mx-btn mx-btn-icon"
                          title={`Delete ${h.name}`}
                          aria-label={`Delete ${h.name}`}
                          onClick={() => openConfirmDelete(h)}
                        >
                          <Trash2 size={14} style={{ color: 'var(--mx-danger)' }} />
                        </button>
                      </>
                    )}
                  </div>
                </div>

                {res && (
                  <div
                    className="mono"
                    style={{
                      fontSize: 11.5,
                      padding: '5px 8px',
                      borderRadius: 'var(--mx-r-md)',
                      background: res.ok ? 'var(--mx-mantle)' : 'var(--mx-error-container)',
                      color: res.ok ? 'var(--mx-text)' : 'var(--mx-danger)',
                      border: `1px solid ${res.ok ? 'var(--mx-hairline)' : 'var(--mx-danger)'}`,
                    }}
                  >
                    {res.ok
                      ? `OK · ${res.transport || h.mode} · ${res.latency_ms} ms${res.remote_version ? ` · ${res.remote_version}` : ''}`
                      : `FAIL · ${res.error || 'Connection error'}`}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={`Remove host "${deleteTarget?.name ?? ''}"?`}
        message="Remove this saved remote profile and its locally stored SSH key? Files on the remote computer are untouched."
        confirmLabel={t.deleteAction}
        cancelLabel={t.cancel}
        danger
        busy={deleting}
        onConfirm={() => void confirmDelete()}
        onCancel={() => !deleting && openConfirmDelete(null)}
      />
    </div>
  );
}
