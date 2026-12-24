import { useEffect, useRef, useState } from 'react';
import { Loader2 } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { DEFAULT_VISIBLE_FINISHED_SUBAGENTS, formatWorkDuration } from '../lib/parsers';
import type { DetailLevel, ToolEvent } from '../lib/types';

interface ActivityStepsProps {
  t: Dict;
  tools: ToolEvent[];
  detail: DetailLevel;
  streaming?: boolean;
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

export function ActivitySteps({ t, tools, detail, streaming }: ActivityStepsProps) {
  const [expanded, setExpanded] = useState(false);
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

  useEffect(() => {
    if (detail === 'vibe') {
      setExpanded(false);
      setExpandedToolIds({});
      setShowAllCompletedAgents(false);
      setCopiedKey(null);
      setCopyFailedKey(null);
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = null;
      }
    }
  }, [detail]);

  if (tools.length === 0) return null;

  const runningTool = [...tools].reverse().find((x) => x.status === 'running');
  const failedCount = tools.filter((x) => x.status === 'failed').length;
  const completedCount = tools.length - (runningTool ? 1 : 0);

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

  if (detail === 'vibe') {
    if (!runningTool && !streaming) return null;
    const liveTitle = runningTool
      ? runningTool.title || KIND_LABELS[runningTool.kind]
      : t.thoughtLabel;
    return (
      <div className="mx-steps-live" role="status" aria-live="polite">
        <Loader2 size={13} className="mx-spin" style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          {t.working} · {liveTitle}
        </span>
      </div>
    );
  }

  const summaryText = runningTool
    ? `${t.working} · ${runningTool.title || KIND_LABELS[runningTool.kind]}`
    : `${completedCount} ${t.stepsCompleted}${failedCount > 0 ? ` · ${failedCount} failed` : ''}`;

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
    <div className="mx-steps-card">
      <button
        type="button"
        className="mx-steps-summary"
        onClick={() => setExpanded((v) => !v)}
        aria-expanded={expanded}
      >
        {runningTool || streaming ? (
          <Loader2 size={14} className="mx-spin" style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
        ) : expanded ? (
          <ChatGlyph name="chevronDown" size={14} />
        ) : (
          <ChatGlyph name="chevronRight" size={14} />
        )}
        <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          {summaryText}
        </span>
        <span className="tabular" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
          {tools.length}
        </span>
      </button>

      {expanded && (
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
            const detailText = tool.detail?.trim() ?? '';
            const hasDetail = Boolean(detailText && detailText !== tool.title.trim());
            const detailOpen =
              hasDetail &&
              Object.prototype.hasOwnProperty.call(expandedToolIds, toolKey) &&
              Boolean(expandedToolIds[toolKey]);
            const isThought = tool.kind === 'thought';
            const rowContent = (
              <>
                <span className="mx-step-kind mono">{KIND_LABELS[tool.kind]}</span>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <div style={{ wordBreak: 'break-word', color: isThought ? 'var(--mx-subtext)' : 'var(--mx-text)' }}>
                    {tool.title || (isThought ? t.thoughtLabel : tool.kind)}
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
                  {detailOpen && (
                    <div className="mx-step-detail-box">
                      <div className="mx-step-detail-head">
                        <span className="mono" style={{ fontSize: 10.5, color: 'var(--mx-subtext)' }}>
                          {isThought ? t.thoughtLabel : KIND_LABELS[tool.kind].toLowerCase()}
                        </span>
                        <button
                          type="button"
                          className="mx-btn mx-btn-sm"
                          style={{ height: 22, fontSize: 11, color: copyFailedKey === toolKey ? 'var(--mx-danger)' : undefined }}
                          onClick={() => handleCopyDetail(toolKey, detailText)}
                        >
                          {copiedKey === toolKey ? (
                            <ChatGlyph name="check" size={11} />
                          ) : copyFailedKey === toolKey ? (
                            <ChatGlyph name="error" size={11} />
                          ) : (
                            <ChatGlyph name="copy" size={11} />
                          )}
                          <span>
                            {copiedKey === toolKey
                              ? t.copied
                              : copyFailedKey === toolKey
                                ? t.copyFailed
                                : t.copy}
                          </span>
                        </button>
                      </div>
                      <div className="mx-step-detail-content">{tool.detail}</div>
                    </div>
                  )}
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
      )}
    </div>
  );
}
