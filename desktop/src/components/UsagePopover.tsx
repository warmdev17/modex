import { useEffect, useRef, useState } from 'react';
import { ChatGlyph } from './icons/ChatGlyph';
import { Skeleton } from './Skeleton';
import type { Dict } from '../i18n/strings';
import type { RateLimitWindow, SessionUsage } from '../lib/types';

export function fmtCompactTokens(n?: number): string {
  if (!n || n <= 0) return '0';
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

export function fmtResetTime(secOrMs?: number): string {
  if (!secOrMs || secOrMs <= 0) return '';
  const ms = secOrMs < 1_000_000_000_000 ? secOrMs * 1000 : secOrMs;
  const diffMin = Math.max(0, Math.round((ms - Date.now()) / 60_000));
  if (diffMin < 60) return `resets ${diffMin}m`;
  const hrs = Math.floor(diffMin / 60);
  if (hrs < 48) return `resets ${hrs}h`;
  return `resets ${Math.round(hrs / 24)}d`;
}

export function remainingPercent(win: RateLimitWindow): number {
  return Math.max(0, Math.min(100, Math.round(100 - win.usedPercent)));
}

export function QuotaWindowBar({ label, window: win }: { label: string; window: RateLimitWindow }) {
  const remaining = remainingPercent(win);
  const low = remaining <= 15;
  const reset = fmtResetTime(win.resetsAt);
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontSize: 11.5, color: 'var(--mx-subtext)', gap: 8 }}>
        <span>{label}</span>
        <span className="mono tabular" style={{ color: low ? 'var(--mx-danger)' : 'var(--mx-text)' }}>
          {remaining}% left{reset ? ` · ${reset}` : ''}
        </span>
      </div>
      <div className="mx-progress-track">
        <div
          className="mx-progress-fill"
          style={{
            width: `${remaining}%`,
            background: low ? 'var(--mx-danger)' : 'var(--mx-accent)',
          }}
        />
      </div>
    </div>
  );
}

interface UsagePopoverProps {
  t: Dict;
  usage: SessionUsage | null;
  loading?: boolean;
  activeThreadId: string;
  onRefresh: () => void;
}

export function UsagePopover({ t, usage, loading = false, activeThreadId, onRefresh }: UsagePopoverProps) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onMouseDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open]);

  const ctxPct =
    usage?.contextTokens && usage?.contextWindow && usage.contextWindow > 0
      ? Math.min(100, Math.round((usage.contextTokens / usage.contextWindow) * 100))
      : null;

  const firstWindow =
    usage?.groups[0]?.primary ??
    usage?.groups[0]?.secondary ??
    usage?.primary ??
    usage?.secondary ??
    null;
  const minRemaining = (() => {
    const wins: RateLimitWindow[] = [];
    if (usage?.primary) wins.push(usage.primary);
    if (usage?.secondary) wins.push(usage.secondary);
    for (const g of usage?.groups ?? []) {
      if (g.primary) wins.push(g.primary);
      if (g.secondary) wins.push(g.secondary);
    }
    if (wins.length === 0) return null;
    return Math.min(...wins.map(remainingPercent));
  })();

  const pillText =
    minRemaining !== null
      ? `${minRemaining}%`
      : ctxPct !== null
        ? `${ctxPct}% ctx`
        : t.usageLabel;
  const lowQuota = minRemaining !== null && minRemaining <= 15;

  return (
    <div ref={rootRef} className="mx-control-wrap">
      <button
        type="button"
        className={`mx-pill ${open ? 'mx-btn-outlined' : ''}`}
        style={{
          cursor: 'pointer',
          color: lowQuota ? 'var(--mx-danger)' : undefined,
          borderColor: open ? 'var(--mx-accent)' : lowQuota ? 'var(--mx-danger)' : undefined,
        }}
        onClick={() => setOpen((v) => !v)}
        title={`${t.contextWindow} & ${t.quotaUsage}`}
        aria-expanded={open}
      >
        <ChatGlyph name="activity" size={13} style={{ color: lowQuota ? 'var(--mx-danger)' : 'var(--mx-accent)' }} />
        <span className="tabular">{pillText}</span>
      </button>

      {open && (
        <div className="mx-popover down right" style={{ width: 320, padding: 12, gap: 10 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <span style={{ fontSize: 12.5, fontWeight: 600 }}>
              {t.contextWindow} & {t.quotaUsage}
            </span>
            {activeThreadId && (
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 24, height: 24 }}
                onClick={onRefresh}
                title={t.refresh}
                aria-label={t.refresh}
              >
                <ChatGlyph name="refresh" size={12} />
              </button>
            )}
          </div>

          {loading && !usage ? (
            <div aria-busy="true" aria-label="Loading usage" style={{ display: 'flex', flexDirection: 'column', gap: 10, padding: '4px 0' }}>
              {[0, 1].map((i) => (
                <div key={i} style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                    <Skeleton width="42%" height={11} />
                    <Skeleton width="28%" height={11} />
                  </div>
                  <Skeleton width="100%" height={6} radius={99} />
                </div>
              ))}
            </div>
          ) : !usage || (ctxPct === null && usage.groups.length === 0 && !usage.primary && !usage.secondary && firstWindow === null) ? (
            <div style={{ fontSize: 12, color: 'var(--mx-subtext)', padding: '6px 0' }}>{t.noQuotaYet}</div>
          ) : (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 9 }}>
              {ctxPct !== null && (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12 }}>
                    <span>{t.contextWindow}</span>
                    <span className="mono tabular">
                      {fmtCompactTokens(usage.contextTokens)} / {fmtCompactTokens(usage.contextWindow)} ({ctxPct}%)
                    </span>
                  </div>
                  <div className="mx-progress-track">
                    <div
                      className="mx-progress-fill"
                      style={{
                        width: `${ctxPct}%`,
                        background: ctxPct >= 85 ? 'var(--mx-danger)' : ctxPct >= 65 ? 'var(--mx-warning)' : 'var(--mx-accent)',
                      }}
                    />
                  </div>
                </div>
              )}

              {usage.groups.length > 0
                ? usage.groups.map((grp) => (
                    <div key={grp.name} style={{ display: 'flex', flexDirection: 'column', gap: 6, paddingTop: 2 }}>
                      <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-text)' }}>{grp.name}</div>
                      {grp.primary && <QuotaWindowBar label="5h window" window={grp.primary} />}
                      {grp.secondary && <QuotaWindowBar label="Weekly" window={grp.secondary} />}
                    </div>
                  ))
                : (usage.primary || usage.secondary) && (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                      {usage.primary && <QuotaWindowBar label="Primary quota" window={usage.primary} />}
                      {usage.secondary && <QuotaWindowBar label="Secondary quota" window={usage.secondary} />}
                    </div>
                  )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
