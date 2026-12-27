import { useEffect, useMemo, useRef, useState } from 'react';
import { BarChart3, Check, Copy } from 'lucide-react';
import {
  TOOL_CATEGORY_ORDER,
  computeSessionInsights,
  formatSessionInsightsMarkdown,
  type ToolCategory,
} from '../lib/sessionInsights';
import type { ChatMessage, SessionUsage } from '../lib/types';
import { fmtCompactTokens } from './UsagePopover';

export interface SessionInsightsLabels {
  context: string;
  noWindowData: string;
  turns: string;
  turnsCount: string;
  avg: string;
  max: string;
  tools: string;
  failed: string;
  active: string;
  diffFiles: string;
  fileSingular: string;
  filePlural: string;
  turnDurations: string;
  noTurnTimings: string;
  chartAria: string;
  turnBarTitle: string;
  copySummary: string;
  copied: string;
  toolBreakdown: string;
  catRead: string;
  catEdit: string;
  catShell: string;
  catSearch: string;
  catMcp: string;
  catOther: string;
}

const DEFAULT_LABELS: SessionInsightsLabels = {
  context: 'Context',
  noWindowData: 'No window data',
  turns: 'Turns',
  turnsCount: '{count} turns',
  avg: 'avg {value}',
  max: 'max {value}',
  tools: 'Tools',
  failed: 'failed',
  active: 'active',
  diffFiles: 'Diff & files',
  fileSingular: 'file',
  filePlural: 'files',
  turnDurations: 'Turn durations',
  noTurnTimings: 'No turn timings recorded',
  chartAria: 'Turn duration bar chart for {count} turns',
  turnBarTitle: 'Turn {index}: {duration}',
  copySummary: 'Copy summary',
  copied: 'Copied',
  toolBreakdown: 'Tool breakdown',
  catRead: 'Read',
  catEdit: 'Edit',
  catShell: 'Shell',
  catSearch: 'Search',
  catMcp: 'MCP',
  catOther: 'Other',
};

export interface SessionInsightsCardProps {
  messages: ChatMessage[];
  usage: SessionUsage | null;
  title?: string;
  emptyText?: string;
  labels?: Partial<SessionInsightsLabels>;
}

const MAX_CHART_BARS = 24;

function fmtDurationMs(ms: number | null): string {
  if (ms === null || !Number.isFinite(ms) || ms <= 0) return '—';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const secs = ms / 1000;
  if (secs < 60) return `${secs < 10 ? secs.toFixed(1) : Math.round(secs)}s`;
  const mins = Math.floor(secs / 60);
  const rem = Math.round(secs % 60);
  return rem > 0 ? `${mins}m ${rem}s` : `${mins}m`;
}

export function SessionInsightsCard({
  messages,
  usage,
  title = 'Session insights',
  emptyText = 'No turn metrics recorded yet.',
  labels,
}: SessionInsightsCardProps) {
  const l = useMemo<SessionInsightsLabels>(() => ({ ...DEFAULT_LABELS, ...labels }), [labels]);
  const insights = useMemo(() => computeSessionInsights(messages, usage), [messages, usage]);
  const hasData = messages.length > 0 || usage !== null;
  const [copied, setCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  const recentDurations = useMemo(() => {
    const pts = insights.turnDurationsMs;
    if (pts.length <= MAX_CHART_BARS) return pts;
    return pts.slice(pts.length - MAX_CHART_BARS);
  }, [insights.turnDurationsMs]);

  const catLabelMap = useMemo<Record<ToolCategory, string>>(
    () => ({
      read: l.catRead,
      edit: l.catEdit,
      shell: l.catShell,
      search: l.catSearch,
      mcp: l.catMcp,
      other: l.catOther,
    }),
    [l.catEdit, l.catMcp, l.catOther, l.catRead, l.catSearch, l.catShell],
  );

  const nonZeroCategories = useMemo(
    () =>
      TOOL_CATEGORY_ORDER.filter((cat) => insights.toolCategories[cat] > 0).map((cat) => ({
        cat,
        label: catLabelMap[cat],
        count: insights.toolCategories[cat],
      })),
    [catLabelMap, insights.toolCategories],
  );

  const handleCopySummary = () => {
    const md = formatSessionInsightsMarkdown(insights, {
      title,
      context: l.context,
      turns: l.turns,
      avg: l.avg,
      max: l.max,
      tools: l.tools,
      failed: l.failed,
      active: l.active,
      breakdown: l.toolBreakdown,
      fileSingular: l.fileSingular,
      filePlural: l.filePlural,
      catRead: l.catRead,
      catEdit: l.catEdit,
      catShell: l.catShell,
      catSearch: l.catSearch,
      catMcp: l.catMcp,
      catOther: l.catOther,
    });
    const write = typeof navigator !== 'undefined' ? navigator.clipboard?.writeText(md) : undefined;
    if (!write) return;
    void write
      .then(() => {
        if (copyTimerRef.current !== null) {
          window.clearTimeout(copyTimerRef.current);
        }
        setCopied(true);
        copyTimerRef.current = window.setTimeout(() => {
          setCopied(false);
          copyTimerRef.current = null;
        }, 1600);
      })
      .catch(() => undefined);
  };

  const contextColor =
    insights.contextPercent === null
      ? 'var(--mx-text)'
      : insights.contextPercent >= 85
        ? 'var(--mx-danger)'
        : insights.contextPercent >= 65
          ? 'var(--mx-warning)'
          : 'var(--mx-accent)';

  const chartWidth = 240;
  const chartHeight = 48;
  const chartPadY = 4;
  const barGap = 3;
  const chartMax = recentDurations.reduce((m, pt) => Math.max(m, pt.durationMs), 1);

  return (
    <div className="mx-card" aria-label={title}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6, flexWrap: 'wrap' }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
          <BarChart3 size={13} style={{ color: 'var(--mx-accent)' }} aria-hidden="true" />
          <span>{title}</span>
        </span>
        <div style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
          {insights.maxTurnDurationMs !== null && (
            <span className="mono tabular" style={{ fontSize: 10.5, color: 'var(--mx-subtext)' }}>
              {l.max.replace('{value}', fmtDurationMs(insights.maxTurnDurationMs))}
            </span>
          )}
          {hasData && (
            <button
              type="button"
              className={`mx-insights-copy-btn${copied ? ' copied' : ''}`}
              aria-label={copied ? l.copied : l.copySummary}
              title={copied ? l.copied : l.copySummary}
              onClick={handleCopySummary}
            >
              {copied ? <Check size={11} aria-hidden="true" /> : <Copy size={11} aria-hidden="true" />}
              <span>{copied ? l.copied : l.copySummary}</span>
            </button>
          )}
        </div>
      </div>

      {!hasData ? (
        <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{emptyText}</div>
      ) : (
        <>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, minmax(0, 1fr))', gap: 6 }}>
            <div className="mx-subcard" style={{ padding: '7px 8px', display: 'flex', flexDirection: 'column', gap: 2 }}>
              <span style={{ fontSize: 10.5, color: 'var(--mx-subtext)' }}>{l.context}</span>
              <span className="mono tabular" style={{ fontSize: 14, fontWeight: 700, color: contextColor }}>
                {insights.contextPercent !== null ? `${insights.contextPercent}%` : '—'}
              </span>
              <span className="mono tabular" style={{ fontSize: 10, color: 'var(--mx-subtext)' }}>
                {insights.contextTokens !== null && insights.contextWindow !== null
                  ? `${fmtCompactTokens(insights.contextTokens)} / ${fmtCompactTokens(insights.contextWindow)}`
                  : insights.totalTokens !== null
                    ? `${fmtCompactTokens(insights.totalTokens)} tok`
                    : l.noWindowData}
              </span>
            </div>

            <div className="mx-subcard" style={{ padding: '7px 8px', display: 'flex', flexDirection: 'column', gap: 2 }}>
              <span style={{ fontSize: 10.5, color: 'var(--mx-subtext)' }}>{l.turns}</span>
              <span className="mono tabular" style={{ fontSize: 14, fontWeight: 700, color: 'var(--mx-text)' }}>
                {insights.turnCount}
              </span>
              <span className="mono tabular" style={{ fontSize: 10, color: 'var(--mx-subtext)' }}>
                {l.avg.replace('{value}', fmtDurationMs(insights.avgTurnDurationMs))}
              </span>
            </div>

            <div className="mx-subcard" style={{ padding: '7px 8px', display: 'flex', flexDirection: 'column', gap: 2 }}>
              <span style={{ fontSize: 10.5, color: 'var(--mx-subtext)' }}>{l.tools}</span>
              <span className="mono tabular" style={{ fontSize: 14, fontWeight: 700, color: 'var(--mx-text)' }}>
                <span style={{ color: insights.toolSucceeded > 0 ? 'var(--mx-success)' : 'var(--mx-text)' }}>
                  {insights.toolSucceeded}
                </span>
                <span style={{ color: 'var(--mx-subtext)', fontWeight: 500 }}> / {insights.toolTotal}</span>
              </span>
              <span
                className="mono tabular"
                style={{
                  fontSize: 10,
                  color: insights.toolFailed > 0 ? 'var(--mx-danger)' : 'var(--mx-subtext)',
                }}
              >
                {insights.toolFailed} {l.failed}
                {insights.toolOther > 0 ? ` · ${insights.toolOther} ${l.active}` : ''}
              </span>
            </div>

            <div className="mx-subcard" style={{ padding: '7px 8px', display: 'flex', flexDirection: 'column', gap: 2 }}>
              <span style={{ fontSize: 10.5, color: 'var(--mx-subtext)' }}>{l.diffFiles}</span>
              <span className="mono tabular" style={{ fontSize: 13.5, fontWeight: 700 }}>
                <span style={{ color: 'var(--mx-success)' }}>+{insights.diffAdded}</span>
                <span style={{ color: 'var(--mx-subtext)', fontWeight: 500 }}> / </span>
                <span style={{ color: 'var(--mx-danger)' }}>-{insights.diffRemoved}</span>
              </span>
              <span className="mono tabular" style={{ fontSize: 10, color: 'var(--mx-subtext)' }}>
                {insights.touchedFilesCount} {insights.touchedFilesCount === 1 ? l.fileSingular : l.filePlural}
              </span>
            </div>
          </div>

          {insights.toolTotal > 0 && nonZeroCategories.length > 0 && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }} aria-label={l.toolBreakdown}>
              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 10.5, color: 'var(--mx-subtext)' }}>
                <span>{l.toolBreakdown}</span>
                <span className="mono tabular">{insights.toolTotal}</span>
              </div>
              <div className="mx-insights-cat-bar" role="presentation">
                {nonZeroCategories.map(({ cat, count }) => (
                  <span
                    key={cat}
                    className={`mx-insights-cat-seg cat-${cat}`}
                    style={{ width: `${(count / insights.toolTotal) * 100}%` }}
                  />
                ))}
              </div>
              <div className="mx-insights-cat-chips">
                {nonZeroCategories.map(({ cat, label, count }) => (
                  <span key={cat} className="mx-insights-cat-chip" data-testid={`insights-cat-${cat}`}>
                    <span className={`mx-insights-cat-dot cat-${cat}`} aria-hidden="true" />
                    <span>{label}</span>
                    <strong style={{ color: 'var(--mx-text)', fontWeight: 600 }}>{count}</strong>
                  </span>
                ))}
              </div>
            </div>
          )}

          {recentDurations.length > 0 ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 10.5, color: 'var(--mx-subtext)' }}>
                <span>{l.turnDurations}</span>
                <span className="mono tabular">{l.turnsCount.replace('{count}', String(recentDurations.length))}</span>
              </div>
              <svg
                viewBox={`0 0 ${chartWidth} ${chartHeight}`}
                width="100%"
                height={chartHeight}
                role="img"
                aria-label={l.chartAria.replace('{count}', String(recentDurations.length))}
                style={{ display: 'block', overflow: 'visible' }}
              >
                <line
                  x1={0}
                  y1={chartHeight - 1}
                  x2={chartWidth}
                  y2={chartHeight - 1}
                  stroke="var(--mx-hairline)"
                  strokeWidth={1}
                />
                {recentDurations.map((pt, i) => {
                  const slotW = (chartWidth - barGap * (recentDurations.length - 1)) / recentDurations.length;
                  const barW = Math.max(2, Math.min(20, slotW));
                  const x =
                    recentDurations.length === 1
                      ? (chartWidth - barW) / 2
                      : i * (slotW + barGap) + (slotW - barW) / 2;
                  const usableH = chartHeight - chartPadY - 2;
                  const barH = Math.max(3, Math.round((pt.durationMs / chartMax) * usableH));
                  const y = chartHeight - 1 - barH;
                  return (
                    <rect
                      key={pt.messageId}
                      x={Number(x.toFixed(1))}
                      y={y}
                      width={Number(barW.toFixed(1))}
                      height={barH}
                      rx={2}
                      fill="var(--mx-accent)"
                      fillOpacity={0.88}
                    >
                      <title>
                        {l.turnBarTitle
                          .replace('{index}', String(pt.index))
                          .replace('{duration}', fmtDurationMs(pt.durationMs))}
                      </title>
                    </rect>
                  );
                })}
              </svg>
            </div>
          ) : (
            <div style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>{l.noTurnTimings}</div>
          )}
        </>
      )}
    </div>
  );
}
