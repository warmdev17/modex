import { useEffect, useState } from 'react';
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

  useEffect(() => {
    if (detail === 'vibe') {
      setExpanded(false);
      setExpandedToolIds({});
      setShowAllCompletedAgents(false);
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
  let emittedFoldControl = false;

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

  const toggleToolDetail = (id: string) => {
    setExpandedToolIds((prev) => ({ ...prev, [id]: !prev[id] }));
  };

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
          {tools.map((tool, toolIdx) => {
            if (hiddenAgentIndices?.has(toolIdx)) {
              if (emittedFoldControl) return null;
              emittedFoldControl = true;
              return (
                <div key="__folded_completed_agents__" className="mx-step-fold-row">
                  <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                    {t.subagentsHiddenInline.replace('{count}', String(hiddenAgentIndices.size))}
                  </span>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm"
                    style={{ height: 22, fontSize: 11 }}
                    onClick={() => setShowAllCompletedAgents(true)}
                  >
                    {t.subagentsShowMore.replace('{count}', String(hiddenAgentIndices.size))}
                  </button>
                </div>
              );
            }
            const toolKey = tool.id ? `${tool.id}:${toolIdx}` : `step-${toolIdx}`;
            const dur = fmtDuration(tool.durationMs);
            const hasDetail = Boolean(tool.detail && tool.detail.trim() && tool.detail.trim() !== tool.title.trim());
            const detailOpen = hasDetail && Object.prototype.hasOwnProperty.call(expandedToolIds, toolKey) && Boolean(expandedToolIds[toolKey]);
            const rowContent = (
              <>
                <span style={{ marginTop: 2, flexShrink: 0 }}>
                  {tool.status === 'running' ? (
                    <Loader2 size={13} className="mx-spin" style={{ color: 'var(--mx-accent)' }} />
                  ) : tool.status === 'failed' ? (
                    <ChatGlyph name="error" size={13} style={{ color: 'var(--mx-danger)' }} />
                  ) : (
                    <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-success)' }} />
                  )}
                </span>
                <span className="mx-step-kind mono">{KIND_LABELS[tool.kind]}</span>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <div style={{ wordBreak: 'break-word', color: tool.kind === 'thought' ? 'var(--mx-subtext)' : 'var(--mx-text)' }}>
                    {tool.title || (tool.kind === 'thought' ? t.thoughtLabel : tool.kind)}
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
              <div key={toolKey} style={{ display: 'flex', flexDirection: 'column' }}>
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
                  <div
                    style={{
                      margin: '3px 0 4px 66px',
                      fontSize: 12,
                      color: 'var(--mx-subtext)',
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-word',
                      maxHeight: 180,
                      overflowY: 'auto',
                      paddingLeft: 8,
                      borderLeft: '2px solid var(--mx-hairline)',
                    }}
                  >
                    {tool.detail}
                  </div>
                )}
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
