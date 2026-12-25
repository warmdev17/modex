import { useEffect, useMemo, useRef, useState } from 'react';
import { Loader2 } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { DEFAULT_VISIBLE_FINISHED_SUBAGENTS, formatWorkDuration } from '../lib/parsers';
import type { DetailLevel, ToolEvent } from '../lib/types';

interface ActivityStepsProps {
  t: Dict;
  tools: ToolEvent[];
  detail?: DetailLevel;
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

interface ActivityWave {
  key: string;
  isFileWave: boolean;
  items: Array<{ tool: ToolEvent; toolIdx: number }>;
}

function splitChronologicalWaves(tools: ToolEvent[]): ActivityWave[] {
  const waves: ActivityWave[] = [];
  for (let i = 0; i < tools.length; i++) {
    const tool = tools[i];
    const isFileWave = tool.kind === 'file';
    const prev = waves[waves.length - 1];
    if (prev && prev.isFileWave === isFileWave) {
      prev.items.push({ tool, toolIdx: i });
    } else {
      waves.push({
        key: `wave-${i}-${isFileWave ? 'file' : 'work'}`,
        isFileWave,
        items: [{ tool, toolIdx: i }],
      });
    }
  }
  return waves;
}

export function ActivitySteps({ t, tools, streaming }: ActivityStepsProps) {
  const [expandedWaves, setExpandedWaves] = useState<Record<string, boolean>>({});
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

  const waves = useMemo(() => splitChronologicalWaves(tools), [tools]);

  if (tools.length === 0) return null;

  const toggleWave = (waveKey: string) => {
    setExpandedWaves((prev) => ({ ...prev, [waveKey]: !prev[waveKey] }));
  };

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

  const anyRunning = tools.some((x) => x.status === 'running');
  const activeTool = [...tools].reverse().find((x) => x.status === 'running');

  return (
    <div className="mx-steps-card">
      {streaming && anyRunning && (
        <div className="mx-live-thinking" role="status" aria-live="polite">
          <span className="mx-live-thinking-dots" aria-hidden="true">
            <span />
            <span />
            <span />
            <span />
          </span>
          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {t.working} · {activeTool?.title || KIND_LABELS[activeTool?.kind ?? 'thought']}
          </span>
        </div>
      )}

      {waves.map((wave) => {
        const waveRunning = wave.items.find((x) => x.tool.status === 'running')?.tool;
        const failedCount = wave.items.filter((x) => x.tool.status === 'failed').length;
        const completedCount = wave.items.length - (waveRunning ? 1 : 0);
        const expanded = Boolean(expandedWaves[wave.key]);

        const completedAgentIndices: number[] = [];
        for (const entry of wave.items) {
          if (entry.tool.kind === 'agent' && entry.tool.status !== 'running' && entry.tool.status !== 'failed') {
            completedAgentIndices.push(entry.toolIdx);
          }
        }
        const canFoldAgents = completedAgentIndices.length > DEFAULT_VISIBLE_FINISHED_SUBAGENTS;
        const hiddenAgentIndices =
          canFoldAgents && !showAllCompletedAgents
            ? new Set(completedAgentIndices.slice(0, completedAgentIndices.length - DEFAULT_VISIBLE_FINISHED_SUBAGENTS))
            : null;

        const summaryText = waveRunning
          ? `${t.working} · ${waveRunning.title || KIND_LABELS[waveRunning.kind]}`
          : wave.isFileWave
            ? `${wave.items.length} file${wave.items.length === 1 ? '' : 's'} changed${failedCount > 0 ? ` · ${failedCount} failed` : ''}`
            : `${completedCount} ${t.stepsCompleted}${failedCount > 0 ? ` · ${failedCount} failed` : ''}`;

        type RenderRow =
          | { kind: 'fold'; count: number }
          | { kind: 'tool'; tool: ToolEvent; toolIdx: number };

        const visibleRows: RenderRow[] = [];
        let emittedFoldControl = false;
        for (const entry of wave.items) {
          if (hiddenAgentIndices?.has(entry.toolIdx)) {
            if (!emittedFoldControl) {
              emittedFoldControl = true;
              visibleRows.push({ kind: 'fold', count: hiddenAgentIndices.size });
            }
            continue;
          }
          visibleRows.push({ kind: 'tool', tool: entry.tool, toolIdx: entry.toolIdx });
        }

        return (
          <div key={wave.key} className="mx-steps-wave">
            <button
              type="button"
              className="mx-steps-summary"
              onClick={() => toggleWave(wave.key)}
              aria-expanded={expanded}
            >
              {waveRunning || (streaming && wave.key === waves[waves.length - 1]?.key && !anyRunning) ? (
                <span className="mx-live-thinking-dots" aria-hidden="true">
                  <span />
                  <span />
                  <span />
                  <span />
                </span>
              ) : wave.isFileWave ? (
                <ChatGlyph name="file" size={13} style={{ flexShrink: 0, color: 'var(--mx-accent)' }} />
              ) : expanded ? (
                <ChatGlyph name="chevronDown" size={13} />
              ) : (
                <ChatGlyph name="chevronRight" size={13} />
              )}
              <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {summaryText}
              </span>
              <span className="tabular" style={{ fontSize: 11, color: 'var(--mx-subtext)', opacity: 0.78 }}>
                {wave.items.length}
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
                                onClick={() => handleCopyDetail(toolKey, detailText)}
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
      })}
    </div>
  );
}
