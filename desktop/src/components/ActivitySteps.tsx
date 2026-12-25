import { useEffect, useMemo, useRef, useState } from 'react';
import { Loader2 } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { DEFAULT_VISIBLE_FINISHED_SUBAGENTS, formatWorkDuration } from '../lib/parsers';
import { formatTurnActivityHeadline } from '../lib/turnActivity';
import type { DetailLevel, ToolEvent } from '../lib/types';

interface ActivityStepsProps {
  t: Dict;
  tools: ToolEvent[];
  durationMs?: number;
  detail?: DetailLevel;
  streaming?: boolean;
}

interface TurnActivityTimelineProps {
  t: Dict;
  tools: ToolEvent[];
}

const KIND_LABELS: Record<ToolEvent['kind'], string> = {
  thought: 'THOUGHT',
  read: 'READ',
  search: 'SEARCH',
  command: 'CMD',
  file: 'FILE',
  agent: 'AGENT',
  tool: 'TOOL',
};

function fmtDuration(ms?: number): string {
  if (!ms || ms < 50) return '';
  if (ms < 1000) return `${ms}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  return formatWorkDuration(ms);
}

function leadIconName(kind: ToolEvent['kind']) {
  switch (kind) {
    case 'file':
      return 'file' as const;
    case 'search':
      return 'search' as const;
    case 'agent':
      return 'activity' as const;
    case 'read':
      return 'folder' as const;
    default:
      return 'terminal' as const;
  }
}

export function TurnActivityTimeline({ t, tools }: TurnActivityTimelineProps) {
  const [expandedToolIds, setExpandedToolIds] = useState<Record<string, boolean>>({});
  const [showAllCompletedAgents, setShowAllCompletedAgents] = useState(false);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [copyFailedKey, setCopyFailedKey] = useState<string | null>(null);
  const copyTimerRef = useRef<number | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  const toggleToolDetail = (key: string) => {
    setExpandedToolIds((prev) => ({
      ...prev,
      [key]: !(Object.prototype.hasOwnProperty.call(prev, key) && prev[key]),
    }));
  };

  const handleCopyDetail = (key: string, text: string) => {
    const scheduleClear = (isError: boolean) => {
      if (!mountedRef.current) return;
      if (isError) {
        setCopiedKey(null);
        setCopyFailedKey(key);
      } else {
        setCopyFailedKey(null);
        setCopiedKey(key);
      }
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
      copyTimerRef.current = window.setTimeout(() => {
        copyTimerRef.current = null;
        if (!mountedRef.current) return;
        setCopiedKey((cur) => (cur === key ? null : cur));
        setCopyFailedKey((cur) => (cur === key ? null : cur));
      }, 1600);
    };
    const writeFn = navigator.clipboard?.writeText;
    if (!writeFn) {
      scheduleClear(true);
      return;
    }
    try {
      void writeFn.call(navigator.clipboard, text).then(
        () => scheduleClear(false),
        () => scheduleClear(true),
      );
    } catch {
      scheduleClear(true);
    }
  };

  const completedAgentIndices: number[] = [];
  for (let i = 0; i < tools.length; i++) {
    const tool = tools[i];
    if (tool.kind === 'agent' && tool.status !== 'running' && tool.status !== 'failed') {
      completedAgentIndices.push(i);
    }
  }
  const canFoldAgents = completedAgentIndices.length > DEFAULT_VISIBLE_FINISHED_SUBAGENTS;
  const hiddenAgentIndices =
    canFoldAgents && !showAllCompletedAgents
      ? new Set(completedAgentIndices.slice(0, completedAgentIndices.length - DEFAULT_VISIBLE_FINISHED_SUBAGENTS))
      : null;

  type RenderRow =
    | { kind: 'fold'; count: number }
    | { kind: 'tool'; tool: ToolEvent; toolIdx: number };

  const visibleRows: RenderRow[] = [];
  let emittedFoldControl = false;
  for (let toolIdx = 0; toolIdx < tools.length; toolIdx++) {
    if (hiddenAgentIndices?.has(toolIdx)) {
      if (!emittedFoldControl) {
        emittedFoldControl = true;
        visibleRows.push({ kind: 'fold', count: hiddenAgentIndices.size });
      }
      continue;
    }
    visibleRows.push({ kind: 'tool', tool: tools[toolIdx], toolIdx });
  }

  return (
    <div className="mx-steps-list">
      {visibleRows.map((row, rowIdx) => {
        if (row.kind === 'fold') {
          return (
            <div key="__folded_completed_agents__" className="mx-step-fold-row">
              <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                {t.subagentsHiddenInline.replace('{count}', String(row.count))}
              </span>
              <button
                type="button"
                className="mx-btn mx-btn-sm"
                style={{ height: 22, fontSize: 11 }}
                onClick={() => setShowAllCompletedAgents(true)}
              >
                {t.subagentsShowMore.replace('{count}', String(row.count))}
              </button>
            </div>
          );
        }
        const { tool, toolIdx } = row;
        const prevIsTool = rowIdx > 0 && visibleRows[rowIdx - 1].kind === 'tool';
        const nextIsTool = rowIdx < visibleRows.length - 1 && visibleRows[rowIdx + 1].kind === 'tool';
        const isFirst = !prevIsTool;
        const isLast = !nextIsTool;
        const toolKey = tool.id ? `${tool.id}:${toolIdx}` : `step-${toolIdx}`;
        const dur = fmtDuration(tool.durationMs);
        const isThought = tool.kind === 'thought';
        const fullTitle = (tool.title || (isThought ? t.thoughtLabel : tool.kind)).trim();
        const detailText = tool.detail?.trim() ?? '';
        const isLongTitle = fullTitle.length > 88 || fullTitle.includes('\n');
        const hasSeparateDetail = Boolean(detailText && detailText !== fullTitle);
        const expandableDetail = hasSeparateDetail
          ? (tool.kind === 'command' && isLongTitle && !detailText.includes(fullTitle)
              ? `$ ${fullTitle}\n\n${detailText}`
              : detailText)
          : (isLongTitle ? fullTitle : '');
        const hasDetail = Boolean(expandableDetail);
        const detailOpen =
          hasDetail &&
          Object.prototype.hasOwnProperty.call(expandedToolIds, toolKey) &&
          Boolean(expandedToolIds[toolKey]);
        const rowContent = (
          <>
            <span className="mx-step-kind mono">{KIND_LABELS[tool.kind]}</span>
            <div style={{ flex: 1, minWidth: 0 }}>
              <div className="mx-step-title" title={fullTitle} style={{ color: isThought ? 'var(--mx-subtext)' : 'var(--mx-text)' }}>
                {fullTitle}
              </div>
            </div>
            {tool.exitCode !== undefined && tool.exitCode !== null && tool.exitCode !== 0 && (
              <span className="mono tabular" style={{ fontSize: 11, color: 'var(--mx-danger)', flexShrink: 0 }}>
                exit {tool.exitCode}
              </span>
            )}
            {dur && (
              <span className="mono tabular" style={{ fontSize: 11, color: 'var(--mx-subtext)', flexShrink: 0 }}>
                {dur}
              </span>
            )}
            {hasDetail && (
              detailOpen ? (
                <ChatGlyph name="chevronDown" size={13} style={{ marginTop: 2, color: 'var(--mx-subtext)' }} />
              ) : (
                <ChatGlyph name="chevronRight" size={13} style={{ marginTop: 2, color: 'var(--mx-subtext)' }} />
              )
            )}
          </>
        );

        return (
          <div key={toolKey} className="mx-step-item">
            <div className="mx-step-rail" aria-hidden="true">
              <span className={`mx-step-rail-seg top ${isFirst ? 'hidden' : ''}`} />
              <span className="mx-step-rail-node">
                {tool.status === 'running' ? (
                  <Loader2 size={12} className="mx-spin" style={{ color: 'var(--mx-accent)' }} />
                ) : tool.status === 'failed' ? (
                  <ChatGlyph name="error" size={12} style={{ color: 'var(--mx-danger)' }} />
                ) : isThought ? (
                  <span className="mx-step-thought-dot" />
                ) : (
                  <ChatGlyph name="check" size={12} style={{ color: 'var(--mx-success)' }} />
                )}
              </span>
              <span className={`mx-step-rail-seg bottom ${isLast ? 'hidden' : ''}`} />
            </div>
            <div className="mx-step-body">
              {hasDetail ? (
                <button
                  type="button"
                  className="mx-step-toggle"
                  aria-expanded={detailOpen}
                  onClick={() => toggleToolDetail(toolKey)}
                >
                  {rowContent}
                </button>
              ) : (
                <div className="mx-step-row">{rowContent}</div>
              )}
              <div className={`mx-steps-collapse ${detailOpen ? 'open' : ''}`} aria-hidden={!detailOpen}>
                <div className="mx-steps-collapse-inner">
                  {detailOpen && (
                    <div className="mx-step-detail-box">
                      <div className="mx-step-detail-head">
                        <span className="mono" style={{ fontSize: 10.5, color: 'var(--mx-subtext)' }}>
                          {isThought ? t.thoughtLabel : KIND_LABELS[tool.kind].toLowerCase()}
                        </span>
                        <button
                          type="button"
                          className="mx-btn mx-btn-icon"
                          style={{
                            width: 24,
                            height: 24,
                            color: copyFailedKey === toolKey ? 'var(--mx-danger)' : undefined,
                          }}
                          aria-label={
                            copiedKey === toolKey
                              ? t.copied
                              : copyFailedKey === toolKey
                                ? t.copyFailed
                                : t.copy
                          }
                          title={
                            copiedKey === toolKey
                              ? t.copied
                              : copyFailedKey === toolKey
                                ? t.copyFailed
                                : t.copy
                          }
                          onClick={() => handleCopyDetail(toolKey, expandableDetail)}
                        >
                          {copiedKey === toolKey ? (
                            <ChatGlyph name="check" size={12} />
                          ) : copyFailedKey === toolKey ? (
                            <ChatGlyph name="error" size={12} />
                          ) : (
                            <ChatGlyph name="copy" size={12} />
                          )}
                        </button>
                      </div>
                      <div className={`mx-step-detail-content ${isThought ? 'thought' : ''}`}>
                        {expandableDetail}
                      </div>
                    </div>
                  )}
                </div>
              </div>
            </div>
          </div>
        );
      })}
      {canFoldAgents && showAllCompletedAgents && (
        <div className="mx-step-fold-row" style={{ justifyContent: 'flex-end' }}>
          <button
            type="button"
            className="mx-btn mx-btn-sm"
            style={{ height: 22, fontSize: 11 }}
            onClick={() => setShowAllCompletedAgents(false)}
          >
            {t.subagentsHideOlder}
          </button>
        </div>
      )}
    </div>
  );
}

export function ActivitySteps({ t, tools, durationMs, streaming }: ActivityStepsProps) {
  const [expanded, setExpanded] = useState(false);

  const summary = useMemo(() => formatTurnActivityHeadline(tools, t), [tools, t]);
  if (tools.length === 0) return null;

  const anyRunning = tools.some((x) => x.status === 'running');
  const activeTool = [...tools].reverse().find((x) => x.status === 'running');
  const showLive = Boolean(streaming && anyRunning);
  const formattedTotalDur = !showLive && durationMs && durationMs >= 50 ? formatWorkDuration(durationMs) : '';

  return (
    <div className="mx-steps-card">
      <button
        type="button"
        className="mx-steps-summary"
        onClick={() => setExpanded((v) => !v)}
        aria-expanded={expanded}
      >
        {showLive ? (
          <span className="mx-live-thinking-dots" aria-hidden="true">
            <span />
            <span />
            <span />
            <span />
          </span>
        ) : summary.failedCount > 0 ? (
          <ChatGlyph name="error" size={13} style={{ flexShrink: 0, color: 'var(--mx-danger)' }} />
        ) : summary.leadKind === 'thought' ? (
          <span className="mx-step-thought-dot" aria-hidden="true" style={{ flexShrink: 0 }} />
        ) : (
          <ChatGlyph
            name={leadIconName(summary.leadKind)}
            size={13}
            style={{ flexShrink: 0, color: 'var(--mx-subtext)' }}
          />
        )}
        <span
          style={{
            overflow: 'hidden',
            textOverflow: 'ellipsis',
            whiteSpace: 'nowrap',
            color: summary.failedCount > 0 && !showLive ? 'var(--mx-danger)' : undefined,
          }}
        >
          {showLive
            ? `${t.working} · ${activeTool?.title || KIND_LABELS[activeTool?.kind ?? 'thought']}`
            : summary.headline}
        </span>
        {!showLive && summary.failedCount > 0 && (
          <span style={{ fontSize: 11.5, color: 'var(--mx-danger)', flexShrink: 0 }}>
            · {summary.failedCount} failed
          </span>
        )}
        {formattedTotalDur && (
          <span className="tabular" style={{ fontSize: 11.5, color: 'var(--mx-subtext)', opacity: 0.78, flexShrink: 0 }}>
            · {t.worked} {formattedTotalDur}
          </span>
        )}
        <span className="tabular" style={{ fontSize: 11, color: 'var(--mx-subtext)', opacity: 0.72, flexShrink: 0 }}>
          {tools.length}
        </span>
        {expanded ? (
          <ChatGlyph name="chevronDown" size={13} style={{ flexShrink: 0, color: 'var(--mx-subtext)' }} />
        ) : (
          <ChatGlyph name="chevronRight" size={13} style={{ flexShrink: 0, color: 'var(--mx-subtext)' }} />
        )}
      </button>

      <div className={`mx-steps-collapse ${expanded ? 'open' : ''}`} aria-hidden={!expanded}>
        <div className="mx-steps-collapse-inner">
          {expanded && <TurnActivityTimeline t={t} tools={tools} />}
        </div>
      </div>
    </div>
  );
}

interface LiveTurnActivityProps {
  t: Dict;
  tools: ToolEvent[];
  liveTitle?: string;
  turnStartedAt?: number;
  stoppingTurn?: boolean;
  turnKey?: string;
}

export function LiveTurnActivity({
  t,
  tools,
  liveTitle = '',
  turnStartedAt = 0,
  stoppingTurn = false,
  turnKey = '',
}: LiveTurnActivityProps) {
  const [expanded, setExpanded] = useState(false);
  const [elapsedMs, setElapsedMs] = useState(0);

  useEffect(() => {
    setExpanded(false);
  }, [turnKey]);

  useEffect(() => {
    const base = turnStartedAt || Date.now();
    const tick = () => setElapsedMs(Math.max(0, Date.now() - base));
    tick();
    const id = window.setInterval(tick, 1000);
    return () => window.clearInterval(id);
  }, [turnStartedAt, turnKey]);

  const rawLabel = (stoppingTurn ? t.stoppingTurn : liveTitle || t.working).trim() || t.working;
  const displayLabel =
    rawLabel.endsWith('…') || rawLabel.endsWith('.') ? rawLabel : `${rawLabel}…`;

  return (
    <div className="mx-live-activity-inline">
      {tools.length > 0 ? (
        <button
          type="button"
          className="mx-live-activity-bar clickable"
          aria-expanded={expanded}
          aria-label={`${t.turnActivity}: ${rawLabel}`}
          onClick={() => setExpanded((v) => !v)}
        >
          <span className="mx-live-thinking-dots" aria-hidden="true">
            <span />
            <span />
            <span />
            <span />
          </span>
          <span className="mx-live-activity-title">{displayLabel}</span>
          <span className="tabular mx-live-activity-meta">
            {formatWorkDuration(elapsedMs)}
          </span>
          {expanded ? (
            <ChatGlyph name="chevronDown" size={13} style={{ flexShrink: 0, color: 'var(--mx-subtext)' }} />
          ) : (
            <ChatGlyph name="chevronRight" size={13} style={{ flexShrink: 0, color: 'var(--mx-subtext)' }} />
          )}
        </button>
      ) : (
        <div className="mx-live-activity-bar" role="status" aria-live="polite">
          <span className="mx-live-thinking-dots" aria-hidden="true">
            <span />
            <span />
            <span />
            <span />
          </span>
          <span className="mx-live-activity-title">{displayLabel}</span>
          <span className="tabular mx-live-activity-meta">
            {formatWorkDuration(elapsedMs)}
          </span>
        </div>
      )}

      {tools.length > 0 && (
        <div className={`mx-steps-collapse ${expanded ? 'open' : ''}`} aria-hidden={!expanded}>
          <div className="mx-steps-collapse-inner">
            {expanded && (
              <div className="mx-live-activity-inline-body" role="region" aria-label={t.turnActivity}>
                <TurnActivityTimeline t={t} tools={tools} />
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
