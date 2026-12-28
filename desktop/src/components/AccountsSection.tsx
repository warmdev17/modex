import { useCallback, useEffect, useRef, useState } from 'react';
import { Check, Copy, ExternalLink, KeyRound, Plus, RefreshCw, Trash2, Users, X } from 'lucide-react';
import { AgentIcon } from './icons/BrandIcons';
import { ConfirmDialog } from './ConfirmDialog';
import { Skeleton } from './Skeleton';
import {
  parseAccountLoginUpdate,
  parseAccountSummaries,
  parseLoginStartResult,
} from '../lib/parsers';
import type { Dict } from '../i18n/strings';
import type { SettingsStrings } from '../i18n/settingsStrings';
import { isTauriRuntime } from '../lib/bridgeConfig';
import { openExternalUrl, safeBrowserUrl } from '../lib/tauriNative';
import type {
  AccountLoginSession,
  AccountOption,
  AgentAccountSummary,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface AccountsSectionProps {
  t: Dict;
  st: SettingsStrings;
  client: ModexWSClient | null;
  workspace: string;
  onAccountsChanged?: () => void;
  onSubDialogOpenChange?: (open: boolean) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function AccountsSection({
  t,
  st,
  client,
  workspace,
  onAccountsChanged,
  onSubDialogOpenChange,
  onToast,
}: AccountsSectionProps) {
  const [summaries, setSummaries] = useState<AgentAccountSummary[]>([]);
  const [loading, setLoading] = useState(Boolean(client));
  const [busyKey, setBusyKey] = useState('');
  const [createAgent, setCreateAgent] = useState<AgentAccountSummary | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<{
    agent: string;
    agentLabel: string;
    account: AccountOption;
  } | null>(null);
  const [activeLogin, setActiveLogin] = useState<AccountLoginSession | null>(null);
  const mountedRef = useRef(true);
  const loadGenRef = useRef(0);
  const activeLoginRef = useRef<AccountLoginSession | null>(null);
  const onAccountsChangedRef = useRef(onAccountsChanged);
  const onToastRef = useRef(onToast);
  activeLoginRef.current = activeLogin;
  onAccountsChangedRef.current = onAccountsChanged;
  onToastRef.current = onToast;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      loadGenRef.current++;
      onSubDialogOpenChange?.(false);
    };
  }, [onSubDialogOpenChange]);

  useEffect(() => {
    onSubDialogOpenChange?.(Boolean(createAgent || deleteTarget));
  }, [createAgent, deleteTarget, onSubDialogOpenChange]);

  const loadAccounts = useCallback(
    async (refresh = false) => {
      if (!client) {
        setLoading(false);
        return;
      }
      const gen = ++loadGenRef.current;
      setLoading(true);
      try {
        const params: Record<string, unknown> = {};
        if (workspace) params.workspace = workspace;
        if (refresh) params.refresh = true;
        const res = await client.call('accounts/list', params);
        if (!mountedRef.current || gen !== loadGenRef.current) return;
        setSummaries(parseAccountSummaries(res));
      } catch (err) {
        if (!mountedRef.current || gen !== loadGenRef.current) return;
        onToastRef.current(err instanceof Error ? err.message : 'Failed loading accounts', true);
      } finally {
        if (mountedRef.current && gen === loadGenRef.current) setLoading(false);
      }
    },
    [client, workspace],
  );

  useEffect(() => {
    void loadAccounts(false);
  }, [loadAccounts]);

  useEffect(() => {
    if (!client) return;
    return client.onEvent((ev) => {
      if (!mountedRef.current) return;
      if (ev.event === 'accounts/updated') {
        const next = parseAccountSummaries(ev.params);
        if (next.length > 0) setSummaries(next);
        onAccountsChangedRef.current?.();
        return;
      }
      if (ev.event === 'accounts/login/updated') {
        const upd = parseAccountLoginUpdate(ev.params);
        if (!upd) return;
        const cur = activeLoginRef.current;
        if (cur && (!cur.loginId || cur.loginId === upd.loginId || (cur.agent === upd.agent && cur.accountId === upd.accountId))) {
          setActiveLogin(null);
        }
        if (upd.status === 'completed') {
          onToastRef.current('Account sign-in completed');
          void loadAccounts(true);
          onAccountsChangedRef.current?.();
        } else if (upd.status === 'cancelled') {
          onToastRef.current('Account sign-in cancelled');
        } else if (upd.status === 'failed') {
          onToastRef.current(upd.error || 'Account sign-in failed', true);
        }
      }
    });
  }, [client, loadAccounts]);

  const copyText = async (value: string, label = 'Copied') => {
    try {
      await navigator.clipboard.writeText(value);
      onToast(label);
    } catch {
      onToast('Clipboard unavailable', true);
    }
  };

  const handleSwitch = async (agent: string, acc: AccountOption) => {
    if (!client || acc.active) return;
    if (acc.id.startsWith('env:')) {
      onToast('Environment credentials are always active');
      return;
    }
    const key = `switch:${agent}:${acc.id}`;
    setBusyKey(key);
    try {
      const params: Record<string, unknown> = { agent, account_id: acc.id };
      if (acc.integration) params.integration = acc.integration;
      await client.call('accounts/switch', params);
      if (!mountedRef.current) return;
      await loadAccounts(true);
      if (!mountedRef.current) return;
      onAccountsChangedRef.current?.();
      onToastRef.current(`Switched ${agent} to ${acc.label}`);
    } catch (err) {
      if (mountedRef.current) onToastRef.current(err instanceof Error ? err.message : 'Account switch failed', true);
    } finally {
      if (mountedRef.current) setBusyKey('');
    }
  };

  const handleCreate = async (label?: string) => {
    if (!client || !createAgent || !label?.trim()) return;
    const target = createAgent;
    setBusyKey(`create:${target.agent}`);
    try {
      await client.call('accounts/create', {
        agent: target.agent,
        label: label.trim(),
      });
      if (!mountedRef.current) return;
      setCreateAgent(null);
      await loadAccounts(true);
      if (!mountedRef.current) return;
      onAccountsChangedRef.current?.();
      onToastRef.current(`Created ${target.label} profile`);
    } catch (err) {
      if (mountedRef.current) onToastRef.current(err instanceof Error ? err.message : 'Create profile failed', true);
    } finally {
      if (mountedRef.current) setBusyKey('');
    }
  };

  const handleDelete = async () => {
    if (!client || !deleteTarget) return;
    const { agent, account } = deleteTarget;
    setBusyKey(`delete:${agent}:${account.id}`);
    try {
      await client.call('accounts/delete', {
        agent,
        account_id: account.id,
      });
      if (!mountedRef.current) return;
      setDeleteTarget(null);
      await loadAccounts(true);
      if (!mountedRef.current) return;
      onAccountsChangedRef.current?.();
      onToastRef.current(`Deleted ${account.label}`);
    } catch (err) {
      if (mountedRef.current) onToastRef.current(err instanceof Error ? err.message : 'Delete profile failed', true);
    } finally {
      if (mountedRef.current) setBusyKey('');
    }
  };

  const handleStartLogin = async (agent: string, accountId: string) => {
    if (!client) return;
    const key = `login:${agent}:${accountId}`;
    setBusyKey(key);
    try {
      const raw = await client.call('accounts/login/start', {
        agent,
        account_id: accountId,
      });
      if (!mountedRef.current) return;
      const sess = parseLoginStartResult(raw);
      if (sess.mode === 'completed') {
        setActiveLogin(null);
        onToastRef.current(sess.note || 'Profile is already signed in');
        await loadAccounts(true);
        if (mountedRef.current) onAccountsChangedRef.current?.();
      } else if (sess.mode === 'unsupported') {
        setActiveLogin(null);
        onToastRef.current(sess.note || 'Host login is managed externally');
      } else {
        setActiveLogin(sess);
      }
    } catch (err) {
      if (mountedRef.current) onToastRef.current(err instanceof Error ? err.message : 'Failed starting sign-in', true);
    } finally {
      if (mountedRef.current) setBusyKey('');
    }
  };

  const handleCancelLogin = async () => {
    if (!client || !activeLogin?.loginId) {
      setActiveLogin(null);
      return;
    }
    const id = activeLogin.loginId;
    setBusyKey(`cancel:${id}`);
    try {
      await client.call('accounts/login/cancel', { login_id: id });
      if (!mountedRef.current) return;
      setActiveLogin(null);
      onToastRef.current('Sign-in cancelled');
    } catch (err) {
      if (mountedRef.current) onToastRef.current(err instanceof Error ? err.message : 'Cancel sign-in failed', true);
    } finally {
      if (mountedRef.current) setBusyKey('');
    }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
            <Users size={15} style={{ color: 'var(--mx-accent)' }} />
            <span>{t.accountsTab}</span>
          </span>
          <span style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{t.accountsSubtitle}</span>
        </div>
        <button
          type="button"
          className="mx-btn mx-btn-icon mx-btn-outlined"
          style={{ width: 28, height: 28 }}
          disabled={loading || !client}
          title={t.refresh}
          aria-label={t.refresh}
          onClick={() => void loadAccounts(true)}
        >
          <RefreshCw size={13} className={loading ? 'mx-spin' : ''} />
        </button>
      </div>

      {activeLogin && (
        <div className="mx-card" style={{ borderColor: 'var(--mx-accent)' }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 13, fontWeight: 600 }}>
              <KeyRound size={14} style={{ color: 'var(--mx-accent)' }} />
              <span>
                {activeLogin.agent} · {activeLogin.accountId}
              </span>
            </span>
            {activeLogin.mode === 'device_code' ? (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-danger"
                disabled={busyKey === `cancel:${activeLogin.loginId}`}
                onClick={() => void handleCancelLogin()}
              >
                <X size={12} />
                <span>{st.cancelSignIn}</span>
              </button>
            ) : (
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 26, height: 26 }}
                title={t.close}
                aria-label={t.close}
                onClick={() => setActiveLogin(null)}
              >
                <X size={13} />
              </button>
            )}
          </div>

          {activeLogin.mode === 'device_code' && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
                {activeLogin.note || st.deviceCodeNote}
              </div>
              {activeLogin.userCode && (
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                  <code
                    className="mono mx-code-well"
                    style={{
                      fontSize: 16,
                      fontWeight: 700,
                      letterSpacing: '0.08em',
                      padding: '6px 12px',
                      borderColor: 'var(--mx-accent)',
                      color: 'var(--mx-accent)',
                    }}
                  >
                    {activeLogin.userCode}
                  </code>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-btn-outlined"
                    style={{ width: 28, height: 28 }}
                    title={t.copy}
                    aria-label={t.copy}
                    onClick={() => void copyText(activeLogin.userCode || '', t.copied)}
                  >
                    <Copy size={12} />
                  </button>
                </div>
              )}
              {(() => {
                const safeVerifyUrl = safeBrowserUrl(activeLogin.verificationUrl);
                if (!safeVerifyUrl) return null;
                return (
                  <a
                    href={safeVerifyUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12.5, color: 'var(--mx-accent)' }}
                    onClick={(e) => {
                      if (isTauriRuntime()) {
                        e.preventDefault();
                        void openExternalUrl(safeVerifyUrl);
                      }
                    }}
                  >
                  <ExternalLink size={13} />
                  <span style={{ wordBreak: 'break-all' }}>{safeVerifyUrl}</span>
                </a>
                );
              })()}
            </div>
          )}

          {activeLogin.mode === 'host_cli' && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
                {activeLogin.note || st.hostCommandNote}
              </div>
              {activeLogin.command && (
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <code
                    className="mono mx-code-well"
                    style={{
                      flex: 1,
                      fontSize: 12,
                      padding: '6px 10px',
                      overflowX: 'auto',
                    }}
                  >
                    {activeLogin.command}
                  </code>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon mx-btn-outlined"
                    style={{ width: 28, height: 28 }}
                    title={t.copy}
                    aria-label={t.copy}
                    onClick={() => void copyText(activeLogin.command || '', t.copied)}
                  >
                    <Copy size={12} />
                  </button>
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {loading && summaries.length === 0 && (
        <div aria-busy="true" aria-label="Loading accounts" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          {[0, 1, 2].map((i) => (
            <div key={i} className="mx-card mx-skeleton-card" style={{ gap: 10 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flex: 1 }}>
                  <Skeleton circle width={18} height={18} />
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 5, flex: 1 }}>
                    <Skeleton width="34%" height={12} />
                    <Skeleton width="52%" height={10} />
                  </div>
                </div>
                <Skeleton width={76} height={24} radius={999} />
              </div>
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6, borderTop: '1px solid var(--mx-hairline)', paddingTop: 8 }}>
                <Skeleton width="88%" height={12} />
                <Skeleton width="72%" height={12} />
              </div>
            </div>
          ))}
        </div>
      )}

      {summaries.length === 0 && !loading && (
        <div className="mx-card" style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
          No account runtimes reported by modex-host.
        </div>
      )}

      {summaries.map((sum) => {
        const canCreateProfile = sum.multiAccount && (sum.agent === 'codex' || sum.agent === 'claude');
        return (
          <div key={sum.agent} className="mx-card">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                <AgentIcon agent={sum.agent} size={18} />
                <div style={{ minWidth: 0 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <strong style={{ fontSize: 13.5 }}>{sum.label}</strong>
                    <span className={`mx-dot ${sum.ready ? 'ok' : 'err'}`} />
                    <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                      {sum.ready ? sum.authSummary || t.ready : sum.reason || t.unavailable}
                    </span>
                  </div>
                  {sum.note && (
                    <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)', marginTop: 2 }}>{sum.note}</div>
                  )}
                </div>
              </div>

              {canCreateProfile && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  disabled={!client || Boolean(busyKey)}
                  onClick={() => setCreateAgent(sum)}
                >
                  <Plus size={12} />
                  <span>{st.addProfile}</span>
                </button>
              )}
            </div>

            {sum.accounts.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 5, borderTop: '1px solid var(--mx-hairline)', paddingTop: 8 }}>
                {sum.accounts.map((acc) => {
                  const switchable = !acc.active && !acc.id.startsWith('env:') && sum.agent !== 'antigravity';
                  const canSignIn = sum.agent === 'codex' || sum.agent === 'claude' || sum.agent === 'opencode';
                  const loginBusy = busyKey === `login:${sum.agent}:${acc.id}`;
                  const switchBusy = busyKey === `switch:${sum.agent}:${acc.id}`;
                  return (
                    <div
                      key={`${acc.id}-${acc.integration || 'default'}`}
                      className="mx-subcard"
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 8,
                        padding: '6px 8px',
                        ...(acc.active
                          ? {
                              background: 'color-mix(in srgb, var(--mx-accent) 16%, transparent)',
                              borderColor: 'var(--mx-accent)',
                            }
                          : undefined),
                      }}
                    >
                      <div style={{ minWidth: 0, flex: 1 }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                          <span className={`mx-dot ${acc.ready ? 'ok' : 'err'}`} />
                          <span style={{ fontSize: 12.5, fontWeight: acc.active ? 600 : 500 }}>{acc.label}</span>
                          {acc.active && (
                            <span className="mx-pill" style={{ height: 20, fontSize: 10.5, borderColor: 'var(--mx-accent)', color: 'var(--mx-accent)' }}>
                              <Check size={10} />
                              <span>{st.activeAccountBadge}</span>
                            </span>
                          )}
                          {acc.integration && (
                            <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
                              ({acc.integration})
                            </span>
                          )}
                        </div>
                        {acc.authSummary && (
                          <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)', marginTop: 2 }}>{acc.authSummary}</div>
                        )}
                      </div>

                      <div style={{ display: 'flex', alignItems: 'center', gap: 5, flexShrink: 0 }}>
                        {canSignIn && (
                          <button
                            type="button"
                            className="mx-btn mx-btn-sm mx-btn-outlined"
                            style={{ minWidth: 102 }}
                            disabled={!client || Boolean(busyKey)}
                            onClick={() => void handleStartLogin(sum.agent, acc.id)}
                          >
                            <KeyRound size={11} />
                            <span>{loginBusy ? '…' : st.signInAction}</span>
                          </button>
                        )}
                        {switchable && (
                          <button
                            type="button"
                            className="mx-btn mx-btn-sm mx-btn-primary"
                            style={{ minWidth: 72 }}
                            disabled={!client || Boolean(busyKey)}
                            onClick={() => void handleSwitch(sum.agent, acc)}
                          >
                            <span>{switchBusy ? '…' : st.switchAccount}</span>
                          </button>
                        )}
                        {acc.removable && !acc.active && (
                          <button
                            type="button"
                            className="mx-btn mx-btn-icon mx-btn-danger"
                            style={{ width: 26, height: 26 }}
                            disabled={!client || Boolean(busyKey)}
                            title={t.deleteAction}
                            aria-label={`${t.deleteAction} ${acc.label}`}
                            onClick={() => setDeleteTarget({ agent: sum.agent, agentLabel: sum.label, account: acc })}
                          >
                            <Trash2 size={12} />
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        );
      })}

      <ConfirmDialog
        open={Boolean(createAgent)}
        title={`${st.addProfile} · ${createAgent?.label ?? ''}`}
        message="Create an isolated host profile directory without modifying existing credentials."
        confirmLabel={t.create}
        cancelLabel={t.cancel}
        inputValue=""
        inputPlaceholder={st.profileLabelPlaceholder}
        busy={Boolean(busyKey)}
        onConfirm={(val) => void handleCreate(val)}
        onCancel={() => setCreateAgent(null)}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={t.deleteAction}
        message={`Delete ${deleteTarget?.agentLabel ?? ''} profile "${deleteTarget?.account.label ?? ''}" from host?`}
        confirmLabel={t.deleteAction}
        cancelLabel={t.cancel}
        danger
        busy={Boolean(busyKey)}
        onConfirm={() => void handleDelete()}
        onCancel={() => setDeleteTarget(null)}
      />
    </div>
  );
}
