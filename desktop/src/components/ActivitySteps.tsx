import { useEffect, useState } from 'react';
import { Check, ChevronDown, ChevronRight, Loader2, XCircle } from 'lucide-react';
import type { Dict } from '../i18n/strings';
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
  tool: 'TOOL',
};

function fmtDuration(ms?: number): string {
  if (!ms || ms < 50) return '';
  if (ms < 1000) return `${ms}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

export function ActivitySteps({ t, tools, detail, streaming }: ActivityStepsProps) {
  const [expanded, setExpanded] = useState(detail === 'tech');

  useEffect(() => {
    setExpanded(detail === 'tech');
  }, [detail]);

  if (tools.length === 0) return null;

  const runningTool = [...tools].reverse().find((x) => x.status === 'running');
  const failedCount = tools.filter((x) => x.status === 'failed').length;
  const completedCount = tools.length - (runningTool ? 1 : 0);

  const summaryText = runningTool
    ? `${t.working} · ${runningTool.title || KIND_LABELS[runningTool.kind]}`
    : `${completedCount} ${t.stepsCompleted}${failedCount > 0 ? ` · ${failedCount} failed` : ''}`;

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
          <ChevronDown size={14} style={{ flexShrink: 0 }} />
        ) : (
          <ChevronRight size={14} style={{ flexShrink: 0 }} />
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
          {tools.map((tool) => {
            const dur = fmtDuration(tool.durationMs);
            return (
              <div key={tool.id} className="mx-step-row">
                <span style={{ marginTop: 2, flexShrink: 0 }}>
                  {tool.status === 'running' ? (
                    <Loader2 size={13} className="mx-spin" style={{ color: 'var(--mx-accent)' }} />
                  ) : tool.status === 'failed' ? (
                    <XCircle size={13} style={{ color: 'var(--mx-danger)' }} />
                  ) : (
                    <Check size={13} style={{ color: 'var(--mx-success)' }} />
                  )}
                </span>
                <span className="mx-step-kind mono">{KIND_LABELS[tool.kind]}</span>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <div style={{ wordBreak: 'break-word', color: tool.kind === 'thought' ? 'var(--mx-subtext)' : 'var(--mx-text)' }}>
                    {tool.title || (tool.kind === 'thought' ? t.thoughtLabel : tool.kind)}
                  </div>
                  {detail === 'tech' && tool.detail && tool.detail.trim() && tool.detail.trim() !== tool.title.trim() && (
                    <div
                      style={{
                        marginTop: 4,
                        fontSize: 12,
                        color: 'var(--mx-subtext)',
                        whiteSpace: 'pre-wrap',
                        wordBreak: 'break-word',
                        maxHeight: 160,
                        overflowY: 'auto',
                        paddingLeft: 8,
                        borderLeft: '2px solid var(--mx-hairline)',
                      }}
                    >
                      {tool.detail}
                    </div>
                  )}
                </div>
                {tool.exitCode !== undefined && tool.exitCode !== null && tool.exitCode !== 0 && (
                  <span className="mono tabular" style={{ fontSize: 11, color: 'var(--mx-danger)' }}>
                    exit {tool.exitCode}
                  </span>
                )}
                {dur && (
                  <span className="mono tabular" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
                    {dur}
                  </span>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
