import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Activity,
  Cloud,
  Copy,
  ExternalLink,
  KeyRound,
  Laptop,
  Link2,
  LogOut,
  RefreshCw,
  Server,
  Trash2,
  X,
} from 'lucide-react';
import { ConfirmDialog } from './ConfirmDialog';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { isTauriRuntime } from '../lib/bridgeConfig';
import { openExternalUrl } from '../lib/tauriNative';
import type {
  CloudHostLinkResponse,
  CloudLoginStatusResponse,
  CloudStatusResponse,
  HostProfile,
  HostTestResult,
  RelayDiscoveredHost,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

const DEFAULT_RELAY_URL = 'https://relay.modex.io.vn';

interface CloudAccountSectionProps {
  t: Dict;
  client: ModexWSClient;
  hosts: HostProfile[];
  activeHostId: string;
  switchingHost: boolean;
  onCloudHostConnected?: (res: { host_id: string; host_name: string; host_transport: string }) => Promise<void> | void;
  onCloudStateChanged?: (activeHostId?: string) => Promise<void> | void;
  onSubDialogChange?: (open: boolean) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

function shortenFingerprint(fp?: string): string {
  const clean = (fp ?? '').trim();
  if (clean.length <= 24) return clean;
  return `${clean.slice(0, 16)}…${clean.slice(-6)}`;
}

function safeBrowserUrl(raw?: string): string | undefined {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) return undefined;
  try {
    const u = new URL(trimmed);
    if (u.username || u.password) return undefined;
    const host = u.hostname.toLowerCase().replace(/^\[|\]$/g, '');
    if (u.protocol === 'https:') return u.toString();
    if (u.protocol === 'http:' && (host === '127.0.0.1' || host === 'localhost' || host === '::1')) {
      return u.toString();
    }
    return undefined;
  } catch {
    return undefined;
  }
}

function normalizeControlBase(raw?: string): string {
  return (raw ?? '').trim().replace(/\/+$/, '').toLowerCase();
}

export function CloudAccountSection({
  t,
  client,
  hosts,
  activeHostId,
  switchingHost,
  onCloudHostConnected,
  onCloudStateChanged,
  onSubDialogChange,
  onToast,
}: CloudAccountSectionProps) {
  const [status, setStatus] = useState<CloudStatusResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [serverUrl, setServerUrl] = useState(DEFAULT_RELAY_URL);
  const serverUrlDirtyRef = useRef(false);
  const lastProbedUrlRef = useRef('');
  const [error, setError] = useState('');

  const [loginBusy, setLoginBusy] = useState(false);
  const [pendingLogin, setPendingLogin] = useState<CloudLoginStatusResponse | null>(null);
  const [showPasswordForm, setShowPasswordForm] = useState(false);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');

  const [linkBusy, setLinkBusy] = useState(false);
  const [pendingLink, setPendingLink] = useState<CloudHostLinkResponse | null>(null);

  const [testingHostId, setTestingHostId] = useState('');
  const [connectingHostId, setConnectingHostId] = useState('');
  const [testResults, setTestResults] = useState<Record<string, HostTestResult>>({});

  const [confirmSignOut, setConfirmSignOut] = useState(false);
  const [signingOut, setSigningOut] = useState(false);
  const [unlinkTarget, setUnlinkTarget] = useState<RelayDiscoveredHost | null>(null);
  const [unlinking, setUnlinking] = useState(false);

  const mountedRef = useRef(true);
  const loginPollRef = useRef<number | null>(null);
  const linkPollRef = useRef<number | null>(null);
  const statusGenRef = useRef(0);
  const loginPollGenRef = useRef(0);
  const linkPollGenRef = useRef(0);

  const onCloudStateChangedRef = useRef(onCloudStateChanged);
  onCloudStateChangedRef.current = onCloudStateChanged;
  const onToastRef = useRef(onToast);
  onToastRef.current = onToast;
  const onSubDialogChangeRef = useRef(onSubDialogChange);
  onSubDialogChangeRef.current = onSubDialogChange;
  const cloudTitleRef = useRef(t.cloudTitle);
  cloudTitleRef.current = t.cloudTitle;

  const clearLoginPoll = useCallback(() => {
    loginPollGenRef.current++;
    if (loginPollRef.current !== null) {
      window.clearTimeout(loginPollRef.current);
      loginPollRef.current = null;
    }
  }, []);

  const clearLinkPoll = useCallback(() => {
    linkPollGenRef.current++;
    if (linkPollRef.current !== null) {
      window.clearTimeout(linkPollRef.current);
      linkPollRef.current = null;
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      statusGenRef.current++;
      clearLoginPoll();
      clearLinkPoll();
      onSubDialogChangeRef.current?.(false);
    };
  }, [clearLinkPoll, clearLoginPoll]);

  const setSubDialog = useCallback((open: boolean) => {
    onSubDialogChangeRef.current?.(open);
  }, []);

  const loadStatus = useCallback(
    async (refresh = true, explicitServerUrl?: string) => {
      const seq = ++statusGenRef.current;
      if (refresh) setRefreshing(true);
      try {
        const res = await client.getCloudStatus({
          refresh,
          server_url: explicitServerUrl,
        });
        if (!mountedRef.current || seq !== statusGenRef.current) return;
        setStatus(res);
        if (res.providers) {
          lastProbedUrlRef.current = (explicitServerUrl || res.default_server_url || DEFAULT_RELAY_URL).trim();
        }
        setServerUrl((cur) => {
          if (res.server_url) return res.server_url;
          if (!serverUrlDirtyRef.current && res.default_server_url) return res.default_server_url;
          return cur || res.default_server_url || DEFAULT_RELAY_URL;
        });
        if (res.session_expired && res.hosts_error) {
          setError(res.hosts_error);
          void onCloudStateChangedRef.current?.();
        } else if (res.hosts_error) {
          setError(res.hosts_error);
        } else {
          setError('');
        }
      } catch (err) {
        if (!mountedRef.current || seq !== statusGenRef.current) return;
        setError(err instanceof Error ? err.message : 'Failed loading Modex Cloud status');
      } finally {
        if (mountedRef.current && seq === statusGenRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [client],
  );

  const pollLogin = useCallback(async () => {
    clearLoginPoll();
    const gen = loginPollGenRef.current;
    try {
      const res = await client.getCloudLoginStatus();
      if (!mountedRef.current || gen !== loginPollGenRef.current) return;
      if (res.status === 'pending') {
        setPendingLogin(res);
        loginPollRef.current = window.setTimeout(() => void pollLogin(), 1500);
        return;
      }
      setPendingLogin(null);
      if (res.status === 'approved') {
        if (res.cloud) {
          setStatus(res.cloud);
          setError(res.cloud.hosts_error || '');
        } else {
          await loadStatus(true);
        }
        onToastRef.current(`Signed in to ${cloudTitleRef.current}`);
        void onCloudStateChangedRef.current?.();
        return;
      }
      if (res.status === 'denied' || res.status === 'expired' || res.status === 'error') {
        setError(res.error || 'Cloud sign-in failed.');
      }
    } catch {
      if (mountedRef.current && gen === loginPollGenRef.current) {
        loginPollRef.current = window.setTimeout(() => void pollLogin(), 2000);
      }
    }
  }, [clearLoginPoll, client, loadStatus]);

  const pollHostLink = useCallback(async () => {
    clearLinkPoll();
    const gen = linkPollGenRef.current;
    try {
      const res = await client.getCloudHostLinkStatus();
      if (!mountedRef.current || gen !== linkPollGenRef.current) return;
      if (res.status === 'pending') {
        setPendingLink(res);
        linkPollRef.current = window.setTimeout(() => void pollHostLink(), 1500);
        return;
      }
      setPendingLink(null);
      if (res.status === 'approved') {
        if (res.warnings && res.warnings.length > 0) {
          onToastRef.current(`Linked "${res.local_relay.host_name || 'this computer'}" — ${res.warnings[0]}`, true);
        } else {
          onToastRef.current(`Linked "${res.local_relay.host_name || 'this computer'}" to Modex Cloud`);
        }
        await loadStatus(true);
        return;
      }
      if (res.status === 'denied' || res.status === 'expired' || res.status === 'error') {
        setError(res.error || 'Host link failed.');
      }
    } catch {
      if (mountedRef.current && gen === linkPollGenRef.current) {
        linkPollRef.current = window.setTimeout(() => void pollHostLink(), 2000);
      }
    }
  }, [clearLinkPoll, client, loadStatus]);

  useEffect(() => {
    let active = true;
    void loadStatus(true);
    void (async () => {
      try {
        const [ls, hs] = await Promise.all([client.getCloudLoginStatus(), client.getCloudHostLinkStatus()]);
        if (!active || !mountedRef.current) return;
        if (ls.status === 'pending') {
          setPendingLogin(ls);
          loginPollRef.current = window.setTimeout(() => void pollLogin(), 1500);
        }
        if (hs.status === 'pending') {
          setPendingLink(hs);
          linkPollRef.current = window.setTimeout(() => void pollHostLink(), 1500);
        }
      } catch {
        // Ignore startup check failure
      }
    })();
    return () => {
      active = false;
      clearLoginPoll();
      clearLinkPoll();
    };
  }, [clearLinkPoll, clearLoginPoll, client, loadStatus, pollHostLink, pollLogin]);

  const copyText = (val: string, label: string) => {
    void navigator.clipboard
      ?.writeText(val)
      .then(() => onToast(`${t.copied}: ${label}`))
      .catch(() => onToast(val));
  };

  const handleStartBrowserLogin = async () => {
    if (loginBusy) return;
    setLoginBusy(true);
    setError('');
    try {
      const target = serverUrl.trim() || status?.default_server_url || DEFAULT_RELAY_URL;
      const res = await client.startCloudLogin({ server_url: target });
      if (!mountedRef.current) return;
      setPendingLogin(res);
      if (res.status === 'pending') {
        loginPollRef.current = window.setTimeout(() => void pollLogin(), 1500);
      }
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Failed starting browser sign-in');
      }
    } finally {
      if (mountedRef.current) setLoginBusy(false);
    }
  };

  const handleCancelLogin = async () => {
    clearLoginPoll();
    setPendingLogin(null);
    try {
      await client.cancelCloudLogin();
    } catch {
      // Ignore cancel error
    }
  };

  const handlePasswordLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    if (loginBusy || !email.trim() || !password) return;
    setLoginBusy(true);
    setError('');
    try {
      const target = serverUrl.trim() || status?.default_server_url || DEFAULT_RELAY_URL;
      const nextStatus = await client.loginCloudPassword({
        server_url: target,
        email: email.trim(),
        password,
      });
      if (!mountedRef.current) return;
      clearLoginPoll();
      setPendingLogin(null);
      setPassword('');
      setShowPasswordForm(false);
      setStatus(nextStatus);
      setError(nextStatus.hosts_error || '');
      onToast(`Signed in to ${t.cloudTitle}`);
      void onCloudStateChanged?.();
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Sign-in failed');
      }
    } finally {
      if (mountedRef.current) setLoginBusy(false);
    }
  };

  const handleStartHostLink = async () => {
    if (linkBusy) return;
    setLinkBusy(true);
    setError('');
    try {
      const target = status?.signed_in ? status.server_url : serverUrl.trim() || status?.default_server_url || DEFAULT_RELAY_URL;
      const res = await client.startCloudHostLink({ server_url: target });
      if (!mountedRef.current) return;
      if (res.status === 'approved') {
        setPendingLink(null);
        if (res.warnings && res.warnings.length > 0) {
          onToast(`Linked "${res.local_relay.host_name || 'this computer'}" — ${res.warnings[0]}`, true);
        } else {
          onToast(`Linked "${res.local_relay.host_name || 'this computer'}" to Modex Cloud`);
        }
        await loadStatus(true);
      } else if (res.status === 'pending') {
        setPendingLink(res);
        linkPollRef.current = window.setTimeout(() => void pollHostLink(), 1500);
      }
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Could not link this computer');
      }
    } finally {
      if (mountedRef.current) setLinkBusy(false);
    }
  };

  const handleCancelHostLink = async () => {
    clearLinkPoll();
    setPendingLink(null);
    try {
      await client.cancelCloudHostLink();
    } catch {
      // Ignore
    }
  };

  const handleConnect = async (host: RelayDiscoveredHost) => {
    setConnectingHostId(host.host_id);
    setError('');
    try {
      const res = await client.connectCloudHost(host.host_id);
      if (!mountedRef.current) return;
      onToast(`Connected to ${host.name}`);
      await onCloudHostConnected?.(res);
    } catch (err) {
      if (mountedRef.current) {
        const msg = err instanceof Error ? err.message : 'Could not connect to Cloud host';
        setError(msg);
        onToast(msg, true);
      }
    } finally {
      if (mountedRef.current) setConnectingHostId('');
    }
  };

  const handleTest = async (host: RelayDiscoveredHost) => {
    setTestingHostId(host.host_id);
    try {
      const res = await client.testCloudHost(host.host_id);
      if (!mountedRef.current) return;
      setTestResults((prev) => ({ ...prev, [host.host_id]: res }));
      if (res.ok) {
        onToast(`${res.remote_version || 'Host reachable'} (${res.latency_ms} ms)`);
      } else {
        onToast(res.error || 'Connection test failed', true);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Host test failed', true);
    } finally {
      if (mountedRef.current) setTestingHostId('');
    }
  };

  const doSignOut = async () => {
    if (signingOut) return;
    setSigningOut(true);
    try {
      clearLoginPoll();
      setPendingLogin(null);
      const res = await client.logoutCloud();
      if (!mountedRef.current) return;
      setConfirmSignOut(false);
      setSubDialog(false);
      setTestResults({});
      await loadStatus(true, serverUrl);
      await onCloudStateChanged?.(res.active_host_id);
      onToast(`Signed out of ${t.cloudTitle}`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Sign-out failed', true);
    } finally {
      if (mountedRef.current) setSigningOut(false);
    }
  };

  const doUnlinkHost = async () => {
    if (!unlinkTarget || unlinking) return;
    setUnlinking(true);
    try {
      const target = unlinkTarget;
      const res = await client.unlinkCloudHost(target.host_id);
      if (!mountedRef.current) return;
      setUnlinkTarget(null);
      setSubDialog(false);
      setStatus((cur) => (cur ? { ...cur, hosts: res.hosts ?? [] } : cur));
      await onCloudStateChanged?.(res.active_host_id);
      onToast(`Unlinked "${target.name}"`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Could not unlink host', true);
    } finally {
      if (mountedRef.current) setUnlinking(false);
    }
  };

  const activeProfile = hosts.find((h) => h.id === activeHostId);
  const localRelay = status?.local_relay;
  const localRelayHostRecord = localRelay?.linked
    ? status?.hosts.find((h) => h.host_id === localRelay.host_id)
    : undefined;
  const localRelayOffline = Boolean(
    localRelay?.linked &&
      status?.signed_in &&
      !status.hosts_error &&
      normalizeControlBase(localRelay.control_url) === normalizeControlBase(status.server_url) &&
      (!localRelayHostRecord || !localRelayHostRecord.online),
  );
  const passwordEnabled = Boolean(status?.providers?.password);
  const localPlatform = (hosts.find((h) => h.local)?.platform ?? '').toLowerCase();
  const relayHintCmd = localPlatform.startsWith('windows')
    ? 'modex-host.exe --relay'
    : localPlatform.startsWith('linux')
      ? 'systemctl --user restart modex-relay.service'
      : 'modex-host --relay';

  return (
    <div className="mx-card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
        <div style={{ display: 'flex', alignItems: 'flex-start', gap: 8, minWidth: 0, flex: 1 }}>
          <Cloud size={16} style={{ color: 'var(--mx-accent)', flexShrink: 0, marginTop: 2 }} />
          <div style={{ minWidth: 0 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
              <strong style={{ fontSize: 13.5 }}>{t.cloudTitle}</strong>
              <span className="mx-host-transport-badge">Zero-Trust</span>
            </div>
            <p style={{ margin: '2px 0 0', fontSize: 12, color: 'var(--mx-subtext)' }}>{t.cloudSubtitle}</p>
          </div>
        </div>
        {status?.signed_in && (
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
            <button
              type="button"
              className="mx-btn mx-btn-icon mx-btn-outlined"
              style={{ width: 28, height: 28 }}
              disabled={refreshing}
              title={t.refresh}
              aria-label={t.refresh}
              onClick={() => void loadStatus(true)}
            >
              <RefreshCw size={13} className={refreshing ? 'mx-spin' : ''} />
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-danger"
              onClick={() => {
                setConfirmSignOut(true);
                setSubDialog(true);
              }}
            >
              <LogOut size={12} />
              <span>{t.cloudSignOut}</span>
            </button>
          </div>
        )}
      </div>

      {loading ? (
        <div className="mx-skeleton-card" aria-busy="true" aria-label="Loading Modex Cloud" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <div style={{ padding: '10px 12px', borderRadius: 'var(--mx-r-card)', background: 'var(--mx-mantle)', border: '1px solid var(--mx-hairline)' }}>
            <SkeletonLines widths={['48%', '70%']} height={11} gap={7} />
          </div>
          {[0, 1].map((idx) => (
            <div key={idx} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, padding: '8px 10px', borderRadius: 'var(--mx-r-card)', background: 'var(--mx-mantle)', border: '1px solid var(--mx-hairline)' }}>
              <div style={{ flex: 1 }}>
                <SkeletonLines widths={['42%', '56%']} height={10} gap={6} />
              </div>
              <Skeleton width={68} height={26} radius={999} />
            </div>
          ))}
        </div>
      ) : !status?.signed_in ? (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
            <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.cloudServerUrl}</span>
            <input
              type="url"
              className="mx-input mono"
              value={serverUrl}
              onChange={(e) => {
                serverUrlDirtyRef.current = true;
                setServerUrl(e.target.value);
              }}
              onBlur={() => {
                const trimmed = serverUrl.trim();
                if (!trimmed || trimmed === lastProbedUrlRef.current) return;
                lastProbedUrlRef.current = trimmed;
                void client
                  .getCloudProviders(trimmed)
                  .then((providers) => {
                    if (!mountedRef.current || trimmed !== lastProbedUrlRef.current) return;
                    setStatus((cur) => (cur ? { ...cur, providers } : cur));
                  })
                  .catch(() => {
                    // Best-effort provider probe
                  });
              }}
              placeholder={status?.default_server_url || DEFAULT_RELAY_URL}
            />
          </label>

          {!pendingLogin ? (
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-primary"
                disabled={loginBusy}
                onClick={() => void handleStartBrowserLogin()}
              >
                {loginBusy ? <RefreshCw size={12} className="mx-spin" /> : <Cloud size={12} />}
                <span>{t.cloudSignInBrowser}</span>
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={linkBusy}
                onClick={() => void handleStartHostLink()}
              >
                {linkBusy ? <RefreshCw size={12} className="mx-spin" /> : <Link2 size={12} />}
                <span>{localRelay?.linked ? t.cloudRelinkThisComputer : t.cloudLinkThisComputer}</span>
              </button>
              {passwordEnabled && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm"
                  onClick={() => setShowPasswordForm((v) => !v)}
                >
                  <span>{showPasswordForm ? t.cloudHidePasswordToggle : t.cloudUsePasswordToggle}</span>
                </button>
              )}
            </div>
          ) : (
            <div
              style={{
                padding: '10px 12px',
                borderRadius: 'var(--mx-r-card)',
                background: 'var(--mx-mantle)',
                border: '1px solid var(--mx-hairline)',
                display: 'flex',
                flexDirection: 'column',
                gap: 8,
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12.5, color: 'var(--mx-text)' }}>
                  <RefreshCw size={12} className="mx-spin" />
                  <span>{t.cloudWaitingApproval}</span>
                </span>
                <button type="button" className="mx-btn mx-btn-sm" onClick={() => void handleCancelLogin()}>
                  <X size={12} />
                  <span>{t.cancel}</span>
                </button>
              </div>
              {pendingLogin.user_code && (
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                  <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.cloudVerificationCode}:</span>
                  <strong className="mono" style={{ fontSize: 16, letterSpacing: '0.08em', color: 'var(--mx-accent)' }}>
                    {pendingLogin.user_code}
                  </strong>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-btn-outlined"
                    style={{ width: 26, height: 26 }}
                    title={t.cloudCopyCode}
                    aria-label={t.cloudCopyCode}
                    onClick={() => copyText(pendingLogin.user_code || '', t.cloudVerificationCode)}
                  >
                    <Copy size={12} />
                  </button>
                  {safeBrowserUrl(pendingLogin.verification_url) && (
                    <a
                      href={safeBrowserUrl(pendingLogin.verification_url)}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="mx-btn mx-btn-sm mx-btn-outlined"
                      onClick={(e) => {
                        const url = safeBrowserUrl(pendingLogin.verification_url);
                        if (isTauriRuntime() && url) {
                          e.preventDefault();
                          void openExternalUrl(url);
                        }
                      }}
                    >
                      <ExternalLink size={11} />
                      <span>{t.cloudOpenBrowser}</span>
                    </a>
                  )}
                </div>
              )}
            </div>
          )}

          {passwordEnabled && showPasswordForm && (
            <form
              onSubmit={(e) => void handlePasswordLogin(e)}
              style={{
                display: 'grid',
                gridTemplateColumns: '1fr 1fr auto',
                gap: 8,
                alignItems: 'end',
                paddingTop: 4,
              }}
            >
              <input
                type="email"
                className="mx-input"
                placeholder={t.cloudEmailPlaceholder}
                aria-label={t.cloudEmailPlaceholder}
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                required
              />
              <input
                type="password"
                className="mx-input"
                placeholder={t.cloudPasswordPlaceholder}
                aria-label={t.cloudPasswordPlaceholder}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                required
              />
              <button type="submit" className="mx-btn mx-btn-sm mx-btn-primary" disabled={loginBusy}>
                <span>{t.cloudSignInPassword}</span>
              </button>
            </form>
          )}
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 8,
              flexWrap: 'wrap',
              padding: '8px 10px',
              borderRadius: 'var(--mx-r-card)',
              background: 'var(--mx-mantle)',
              border: '1px solid var(--mx-hairline)',
            }}
          >
            <div style={{ minWidth: 0 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                <strong style={{ fontSize: 13 }}>{status.account?.display_name || status.account?.email || 'Signed in'}</strong>
                {status.account?.email && (
                  <span className="mono" style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                    {status.account.email}
                  </span>
                )}
              </div>
              <div className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)', marginTop: 2, display: 'flex', gap: 10, flexWrap: 'wrap' }}>
                <span>{status.server_url}</span>
                {status.device_key_fingerprint && (
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                    <KeyRound size={11} />
                    <span>
                      {t.cloudSyncedKeyLabel}: {shortenFingerprint(status.device_key_fingerprint)}
                    </span>
                  </span>
                )}
              </div>
            </div>
          </div>

          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 8,
              flexWrap: 'wrap',
              padding: '8px 10px',
              borderRadius: 'var(--mx-r-card)',
              background: 'var(--mx-mantle)',
              border: '1px solid var(--mx-hairline)',
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
              <Laptop size={14} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
              <div style={{ minWidth: 0 }}>
                <div style={{ fontSize: 12.5 }}>
                  {localRelay?.linked
                    ? `${t.cloudLinkedAs} "${localRelay.host_name || localRelay.host_id}"`
                    : t.cloudNotLinked}
                </div>
                {localRelay?.linked && localRelay.host_id && (
                  <div className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
                    {localRelay.host_id}
                  </div>
                )}
              </div>
            </div>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              disabled={linkBusy}
              onClick={() => void handleStartHostLink()}
            >
              {linkBusy ? <RefreshCw size={12} className="mx-spin" /> : <Link2 size={12} />}
              <span>{localRelay?.linked ? t.cloudRelinkThisComputer : t.cloudLinkThisComputer}</span>
            </button>
          </div>

          {localRelayOffline && (
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 8,
                flexWrap: 'wrap',
                padding: '6px 10px',
                borderRadius: 'var(--mx-r-md)',
                background: 'var(--mx-surface)',
                border: '1px solid var(--mx-hairline)',
                fontSize: 11.5,
                color: 'var(--mx-subtext)',
              }}
            >
              <span>
                {t.cloudRelayServiceHint} <code className="mono">{relayHintCmd}</code>
              </span>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 24, height: 24 }}
                title={t.copy}
                aria-label={t.copy}
                onClick={() => copyText(relayHintCmd, 'relay command')}
              >
                <Copy size={12} />
              </button>
            </div>
          )}

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <span style={{ fontSize: 11.5, fontWeight: 600, color: 'var(--mx-subtext)', letterSpacing: '0.03em' }}>
              {t.cloudComputers} ({status.hosts.length})
            </span>
            {status.hosts.length === 0 ? (
              <div style={{ fontSize: 12, color: 'var(--mx-subtext)', padding: '6px 2px' }}>{t.cloudNoComputers}</div>
            ) : (
              status.hosts.map((ch) => {
                const isActive = Boolean(
                  activeProfile?.cloud_managed &&
                    activeProfile.relay_host_id &&
                    activeProfile.relay_host_id === ch.host_id,
                );
                const isThisMachine = Boolean(localRelay?.linked && localRelay.host_id === ch.host_id);
                const canConnect = Boolean(ch.ssh_user && ch.ssh_host_pin);
                const res = testResults[ch.host_id];
                const isTesting = testingHostId === ch.host_id;
                const isConnecting = connectingHostId === ch.host_id;
                return (
                  <div
                    key={ch.host_id}
                    style={{
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 6,
                      padding: '8px 10px',
                      borderRadius: 'var(--mx-r-card)',
                      background: 'var(--mx-mantle)',
                      border: `1px solid ${isActive ? 'var(--mx-accent)' : 'var(--mx-hairline)'}`,
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                        <span className={`mx-dot ${ch.online ? 'ok' : ''}`} style={!ch.online ? { background: 'var(--mx-overlay)' } : undefined} />
                        <Server size={14} style={{ color: isActive ? 'var(--mx-accent)' : 'var(--mx-subtext)', flexShrink: 0 }} />
                        <div style={{ minWidth: 0 }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                            <strong style={{ fontSize: 12.5 }}>{ch.name}</strong>
                            <span className="mx-host-transport-badge">{ch.online ? t.cloudOnline : t.cloudOffline}</span>
                            {isThisMachine && <span className="mx-host-transport-badge">{t.cloudThisComputerBadge}</span>}
                            {isActive && (
                              <span className="mx-pill" style={{ height: 19, fontSize: 10.5, borderColor: 'var(--mx-accent)', color: 'var(--mx-accent)' }}>
                                {t.activeAccountBadge}
                              </span>
                            )}
                          </div>
                          <div className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
                            {[ch.ssh_user, ch.home_pop, ch.host_id].filter(Boolean).join(' · ')}
                          </div>
                          {!canConnect && (
                            <div style={{ fontSize: 11, color: 'var(--mx-warning)', marginTop: 2 }}>{t.cloudMissingSshMetadata}</div>
                          )}
                        </div>
                      </div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                        <button
                          type="button"
                          className="mx-btn mx-btn-icon mx-btn-outlined"
                          style={{ width: 28, height: 28 }}
                          disabled={isTesting || !canConnect}
                          title={t.testHost}
                          aria-label={`${t.testHost} ${ch.name}`}
                          onClick={() => void handleTest(ch)}
                        >
                          {isTesting ? <RefreshCw size={13} className="mx-spin" /> : <Activity size={13} />}
                        </button>
                        {!isActive && (
                          <button
                            type="button"
                            className="mx-btn mx-btn-sm mx-btn-primary"
                            disabled={switchingHost || isConnecting || !canConnect}
                            onClick={() => void handleConnect(ch)}
                          >
                            {isConnecting && <RefreshCw size={12} className="mx-spin" />}
                            <span>{t.connectHost}</span>
                          </button>
                        )}
                        <button
                          type="button"
                          className="mx-btn mx-btn-icon"
                          title={`${t.cloudUnlinkHost} ${ch.name}`}
                          aria-label={`${t.cloudUnlinkHost} ${ch.name}`}
                          onClick={() => {
                            setUnlinkTarget(ch);
                            setSubDialog(true);
                          }}
                        >
                          <Trash2 size={13} style={{ color: 'var(--mx-danger)' }} />
                        </button>
                      </div>
                    </div>
                    {res && (
                      <div
                        className="mono"
                        style={{
                          fontSize: 11,
                          padding: '4px 8px',
                          borderRadius: 'var(--mx-r-md)',
                          background: res.ok ? 'var(--mx-surface)' : 'var(--mx-error-container)',
                          color: res.ok ? 'var(--mx-text)' : 'var(--mx-danger)',
                        }}
                      >
                        {res.ok
                          ? `OK · ${res.transport || 'relay'} · ${res.latency_ms} ms${res.remote_version ? ` · ${res.remote_version}` : ''}`
                          : `FAIL · ${res.error || 'Connection error'}`}
                      </div>
                    )}
                  </div>
                );
              })
            )}
          </div>
        </div>
      )}

      {pendingLink && (
        <div
          style={{
            padding: '10px 12px',
            borderRadius: 'var(--mx-r-card)',
            background: 'var(--mx-mantle)',
            border: '1px solid var(--mx-hairline)',
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12.5 }}>
              <RefreshCw size={12} className="mx-spin" />
              <span>{t.cloudWaitingApproval}</span>
            </span>
            <button type="button" className="mx-btn mx-btn-sm" onClick={() => void handleCancelHostLink()}>
              <X size={12} />
              <span>{t.cancel}</span>
            </button>
          </div>
          {pendingLink.user_code && (
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
              <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.cloudVerificationCode}:</span>
              <strong className="mono" style={{ fontSize: 16, letterSpacing: '0.08em', color: 'var(--mx-accent)' }}>
                {pendingLink.user_code}
              </strong>
              <button
                type="button"
                className="mx-btn mx-btn-icon mx-btn-outlined"
                style={{ width: 26, height: 26 }}
                title={t.cloudCopyCode}
                aria-label={t.cloudCopyCode}
                onClick={() => copyText(pendingLink.user_code || '', t.cloudVerificationCode)}
              >
                <Copy size={12} />
              </button>
              {safeBrowserUrl(pendingLink.verification_url) && (
                <a
                  href={safeBrowserUrl(pendingLink.verification_url)}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  onClick={(e) => {
                    const url = safeBrowserUrl(pendingLink.verification_url);
                    if (isTauriRuntime() && url) {
                      e.preventDefault();
                      void openExternalUrl(url);
                    }
                  }}
                >
                  <ExternalLink size={11} />
                  <span>{t.cloudOpenBrowser}</span>
                </a>
              )}
            </div>
          )}
        </div>
      )}

      {error && (
        <div style={{ fontSize: 12, color: 'var(--mx-danger)', padding: '6px 9px', borderRadius: 'var(--mx-r-md)', background: 'var(--mx-error-container)' }}>
          {error}
        </div>
      )}

      <ConfirmDialog
        open={confirmSignOut}
        title={t.cloudSignOutTitle}
        message={t.cloudSignOutMsg}
        confirmLabel={t.cloudSignOut}
        cancelLabel={t.cancel}
        danger
        busy={signingOut}
        onConfirm={() => void doSignOut()}
        onCancel={() => {
          if (!signingOut) {
            setConfirmSignOut(false);
            setSubDialog(false);
          }
        }}
      />

      <ConfirmDialog
        open={Boolean(unlinkTarget)}
        title={t.cloudUnlinkTitle}
        message={`${t.cloudUnlinkMsg} (${unlinkTarget?.name ?? ''})`}
        confirmLabel={t.cloudUnlinkHost}
        cancelLabel={t.cancel}
        danger
        busy={unlinking}
        onConfirm={() => void doUnlinkHost()}
        onCancel={() => {
          if (!unlinking) {
            setUnlinkTarget(null);
            setSubDialog(false);
          }
        }}
      />
    </div>
  );
}
