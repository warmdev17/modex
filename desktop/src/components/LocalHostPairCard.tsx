import { useCallback, useEffect, useState } from 'react';
import { Check, Copy, QrCode, RefreshCw, Smartphone, X } from 'lucide-react';
import { SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import type { PairSessionStatus } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface LocalHostPairCardProps {
  t: Dict;
  client: ModexWSClient;
  onToast: (msg: string, isError?: boolean) => void;
}

function formatCountdown(expiresAt?: string, nowMs = Date.now()): string {
  if (!expiresAt) return '';
  const target = Date.parse(expiresAt);
  if (!Number.isFinite(target)) return '';
  const remSec = Math.max(0, Math.floor((target - nowMs) / 1000));
  const min = Math.floor(remSec / 60);
  const sec = remSec % 60;
  return `${String(min).padStart(2, '0')}:${String(sec).padStart(2, '0')}`;
}

export function LocalHostPairCard({ t, client, onToast }: LocalHostPairCardProps) {
  const [state, setState] = useState<PairSessionStatus>({ status: 'idle' });
  const [loadingStatus, setLoadingStatus] = useState(true);
  const [busy, setBusy] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [errorMsg, setErrorMsg] = useState('');

  const refreshStatus = useCallback(async () => {
    try {
      const next = await client.getPhonePairStatus();
      setState(next);
    } catch {
      // Ignore transient poll errors
    } finally {
      setLoadingStatus(false);
    }
  }, [client]);

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  useEffect(() => {
    if (state.status !== 'waiting') return;
    const pollTimer = window.setInterval(() => {
      void refreshStatus();
    }, 1500);
    const tickTimer = window.setInterval(() => {
      setNowMs(Date.now());
    }, 1000);
    return () => {
      window.clearInterval(pollTimer);
      window.clearInterval(tickTimer);
    };
  }, [refreshStatus, state.status]);

  const handleStart = async () => {
    if (busy) return;
    setBusy(true);
    setErrorMsg('');
    try {
      const started = await client.startPhonePair({});
      setState(started);
      setNowMs(Date.now());
    } catch (err) {
      const msg = err instanceof Error ? err.message : t.pairFailed;
      setErrorMsg(msg);
      onToast(msg, true);
    } finally {
      setBusy(false);
    }
  };

  const handleCancel = async () => {
    if (busy) return;
    setBusy(true);
    try {
      const cancelled = await client.cancelPhonePair();
      setState(cancelled);
    } catch (err) {
      onToast(err instanceof Error ? err.message : t.pairFailed, true);
    } finally {
      setBusy(false);
    }
  };

  const handleCopyUri = async () => {
    if (!state.uri) return;
    try {
      await navigator.clipboard.writeText(state.uri);
      onToast(t.copied);
    } catch {
      onToast(t.copyFailed, true);
    }
  };

  const isWaiting = state.status === 'waiting' && Boolean(state.qr_svg);
  const isTerminalFail =
    state.status === 'expired' || state.status === 'aborted' || state.status === 'error';
  const countdown = formatCountdown(state.expires_at, nowMs);

  return (
    <div className="mx-card" style={{ gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
          <Smartphone size={15} style={{ color: 'var(--mx-accent)' }} />
          <span>{t.pairPhoneTitle}</span>
        </span>
        {isWaiting ? (
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-outlined"
            disabled={busy}
            onClick={() => void handleCancel()}
          >
            <X size={12} />
            <span>{t.cancel}</span>
          </button>
        ) : (
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-primary"
            disabled={busy}
            onClick={() => void handleStart()}
          >
            {busy ? <RefreshCw size={12} className="mx-spin" /> : <QrCode size={12} />}
            <span>{state.status === 'paired' ? t.pairAnotherDevice : isTerminalFail ? t.pairGenerateNewQr : t.pairGenerateQr}</span>
          </button>
        )}
      </div>

      {loadingStatus ? (
        <div className="mx-skeleton-card" aria-busy="true" aria-label="Loading phone pairing status">
          <SkeletonLines widths={['72%', '48%']} height={11} gap={7} />
        </div>
      ) : !isWaiting && state.status !== 'paired' && (
        <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
          {t.pairPhoneDesc}
        </div>
      )}

      {isWaiting && state.qr_svg && (
        <div style={{ display: 'flex', gap: 14, alignItems: 'center', flexWrap: 'wrap' }}>
          <img
            src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(state.qr_svg)}`}
            alt={t.pairPhoneQrAlt}
            style={{
              width: 184,
              height: 184,
              borderRadius: 'var(--mx-r-card)',
              background: '#ffffff',
              border: '1px solid var(--mx-hairline)',
              flexShrink: 0,
            }}
          />
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6, flex: 1, minWidth: 200 }}>
            <div style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--mx-text)' }}>
              {t.pairScanHint}
              {countdown ? (
                <span className="mono tabular" style={{ marginLeft: 8, fontSize: 12, color: 'var(--mx-accent)' }}>
                  {countdown}
                </span>
              ) : null}
            </div>
            {state.payload && (
              <div className="mono" style={{ fontSize: 11.5, color: 'var(--mx-subtext)', wordBreak: 'break-all' }}>
                <div>
                  {state.payload.ssh_user}@{state.payload.host}:{state.payload.ssh_port}
                </div>
                {state.payload.ssh_pin && <div>{state.payload.ssh_pin}</div>}
              </div>
            )}
            {state.uri && (
              <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon mx-btn-outlined"
                  style={{ width: 28, height: 28 }}
                  title={t.pairCopyUri}
                  aria-label={t.pairCopyUri}
                  onClick={() => void handleCopyUri()}
                >
                  <Copy size={12} />
                </button>
              </div>
            )}
          </div>
        </div>
      )}

      {state.status === 'paired' && (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '8px 10px',
            borderRadius: 'var(--mx-r-md)',
            background: 'var(--mx-mantle)',
            border: '1px solid var(--mx-accent)',
            fontSize: 12.5,
          }}
        >
          <Check size={14} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
          <div style={{ minWidth: 0 }}>
            <strong>{t.pairSuccessTitle}</strong>
            <div className="mono" style={{ fontSize: 11.5, color: 'var(--mx-subtext)', wordBreak: 'break-all' }}>
              {[state.result?.device_name, state.result?.key_fingerprint].filter(Boolean).join(' · ')}
            </div>
          </div>
        </div>
      )}

      {(isTerminalFail || errorMsg) && (
        <div style={{ fontSize: 12, color: 'var(--mx-danger)', padding: '6px 9px', borderRadius: 'var(--mx-r-md)', background: 'var(--mx-error-container)' }}>
          {errorMsg || state.error || t.pairFailed}
        </div>
      )}
    </div>
  );
}
