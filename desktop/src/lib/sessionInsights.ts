import type { ChatMessage, SessionUsage, ToolEvent } from './types';

export type ToolCategory = 'read' | 'edit' | 'shell' | 'search' | 'mcp' | 'other';
export type ToolCategoryCounts = Record<ToolCategory, number>;

export const TOOL_CATEGORY_ORDER: readonly ToolCategory[] = ['read', 'edit', 'shell', 'search', 'mcp', 'other'];

export interface TurnDurationPoint {
  index: number;
  messageId: string;
  durationMs: number;
}

export interface SessionInsights {
  contextPercent: number | null;
  contextTokens: number | null;
  contextWindow: number | null;
  totalTokens: number | null;
  turnCount: number;
  userTurns: number;
  assistantTurns: number;
  turnDurationsMs: TurnDurationPoint[];
  avgTurnDurationMs: number | null;
  maxTurnDurationMs: number | null;
  toolTotal: number;
  toolSucceeded: number;
  toolFailed: number;
  toolOther: number;
  toolCategories: ToolCategoryCounts;
  diffAdded: number;
  diffRemoved: number;
  touchedFilesCount: number;
  touchedFiles: string[];
}

export interface SessionInsightsMarkdownLabels {
  title: string;
  context: string;
  turns: string;
  avg: string;
  max: string;
  tools: string;
  succeeded: string;
  failed: string;
  active: string;
  breakdown: string;
  diff: string;
  files: string;
  fileSingular: string;
  filePlural: string;
  catRead: string;
  catEdit: string;
  catShell: string;
  catSearch: string;
  catMcp: string;
  catOther: string;
}

const DEFAULT_MD_LABELS: SessionInsightsMarkdownLabels = {
  title: 'Session insights',
  context: 'Context',
  turns: 'Turns',
  avg: 'avg {value}',
  max: 'max {value}',
  tools: 'Tools',
  succeeded: 'succeeded',
  failed: 'failed',
  active: 'active',
  breakdown: 'Breakdown',
  diff: 'Diff',
  files: 'Files',
  fileSingular: 'file',
  filePlural: 'files',
  catRead: 'Read',
  catEdit: 'Edit',
  catShell: 'Shell',
  catSearch: 'Search',
  catMcp: 'MCP',
  catOther: 'Other',
};

const DIFF_GIT_RE = /^diff --git a\/.+ b\/(.+)$/;
const DIFF_PLUS_HEADER_RE = /^\+\+\+ (?:b\/)?(.+)$/;
const DIFF_HUNK_RE = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/;

const MCP_TITLE_RE = /^(?:mcp__|\bmcp[:_./\s-])/i;
const EDIT_TOOL_RE = /^(?:edit_file|write_file|apply_patch|replace_file_content|multi_replace_file_content|patch|create_file|delete_file)\b/i;
const READ_TOOL_RE = /^(?:read_file|view_file|view_file_outline|read_resource|open_file|cat\s)/i;
const SEARCH_TOOL_RE = /^(?:grep|ripgrep|rg\s|find_by_name|list_dir|glob|search_web|search_files|find_files)/i;
const SHELL_TOOL_RE = /^(?:run_command|bash|sh\s|zsh\s|shell|exec|terminal)\b/i;

export function classifyToolCategory(tool: Pick<ToolEvent, 'kind' | 'title'>): ToolCategory {
  if (tool.kind === 'read') return 'read';
  if (tool.kind === 'file') return 'edit';
  if (tool.kind === 'command') return 'shell';
  if (tool.kind === 'search') return 'search';

  const title = (tool.title ?? '').trim().toLowerCase();
  if (title) {
    if (MCP_TITLE_RE.test(title) || /\bmcp\b/.test(title)) return 'mcp';
    if (tool.kind === 'tool') {
      if (EDIT_TOOL_RE.test(title)) return 'edit';
      if (READ_TOOL_RE.test(title)) return 'read';
      if (SEARCH_TOOL_RE.test(title)) return 'search';
      if (SHELL_TOOL_RE.test(title)) return 'shell';
    }
  }
  return 'other';
}

function normalizeDiffPath(raw: string): string {
  const clean = raw.trim().replace(/^"+|"+$/g, '');
  if (!clean || clean === '/dev/null' || clean.toLowerCase() === 'file change') return '';
  return clean;
}

function recordFilePathsFromTitle(title: string, touched: Set<string>): void {
  if (!title) return;
  const parts = title.split(/,\s+/);
  for (let i = 0; i < parts.length; i += 1) {
    const clean = normalizeDiffPath(parts[i]);
    if (clean) touched.add(clean);
  }
}

function scanToolDiff(detail: string, touched: Set<string>): { added: number; removed: number } {
  if (!detail) return { added: 0, removed: 0 };
  const lines = detail.replace(/\r\n/g, '\n').split('\n');
  let sawDiffMarker = false;
  for (let i = 0; i < lines.length; i += 1) {
    if (DIFF_GIT_RE.test(lines[i]) || DIFF_HUNK_RE.test(lines[i])) {
      sawDiffMarker = true;
      break;
    }
  }
  if (!sawDiffMarker) return { added: 0, removed: 0 };

  let added = 0;
  let removed = 0;
  let inHunk = false;
  let inDiffGitSection = false;
  let hasHunkCounts = false;
  let oldRemaining = 0;
  let newRemaining = 0;

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];

    const hunkMatch = DIFF_HUNK_RE.exec(line);
    if (hunkMatch) {
      oldRemaining = hunkMatch[2] !== undefined ? Number.parseInt(hunkMatch[2], 10) : 1;
      newRemaining = hunkMatch[4] !== undefined ? Number.parseInt(hunkMatch[4], 10) : 1;
      hasHunkCounts = true;
      inHunk = true;
      inDiffGitSection = false;
      continue;
    }

    if (inHunk) {
      if (line.startsWith('\\ No newline at end of file')) {
        continue;
      }

      const gitMatch = DIFF_GIT_RE.exec(line);
      if (gitMatch) {
        const p = normalizeDiffPath(gitMatch[1]);
        if (p) touched.add(p);
        inHunk = false;
        hasHunkCounts = false;
        oldRemaining = 0;
        newRemaining = 0;
        inDiffGitSection = true;
        continue;
      }

      if (line.startsWith('Binary files ')) {
        inHunk = false;
        hasHunkCounts = false;
        oldRemaining = 0;
        newRemaining = 0;
        inDiffGitSection = false;
        continue;
      }

      if (hasHunkCounts && oldRemaining === 0 && newRemaining === 0) {
        inHunk = false;
        hasHunkCounts = false;
      } else {
        if (line.startsWith('+') && (!hasHunkCounts || newRemaining > 0)) {
          added += 1;
          if (hasHunkCounts) newRemaining -= 1;
          continue;
        }
        if (line.startsWith('-') && (!hasHunkCounts || oldRemaining > 0)) {
          removed += 1;
          if (hasHunkCounts) oldRemaining -= 1;
          continue;
        }
        if (line.startsWith(' ') || line === '') {
          if (hasHunkCounts) {
            if (oldRemaining > 0) oldRemaining -= 1;
            if (newRemaining > 0) newRemaining -= 1;
          }
          continue;
        }
        continue;
      }
    }

    const gitMatch = DIFF_GIT_RE.exec(line);
    if (gitMatch) {
      const p = normalizeDiffPath(gitMatch[1]);
      if (p) touched.add(p);
      inDiffGitSection = true;
      continue;
    }
    const plusHeader = DIFF_PLUS_HEADER_RE.exec(line);
    if (plusHeader) {
      const p = normalizeDiffPath(plusHeader[1]);
      if (p) touched.add(p);
      continue;
    }
    if (
      line.startsWith('--- ') ||
      line.startsWith('+++ ') ||
      line === '---' ||
      line === '+++' ||
      line.startsWith('index ')
    ) {
      continue;
    }
    if (line.startsWith('Binary files ')) {
      inDiffGitSection = false;
      continue;
    }
    if (inDiffGitSection) {
      if (line.startsWith('+')) {
        added += 1;
      } else if (line.startsWith('-')) {
        removed += 1;
      }
    }
  }
  return { added, removed };
}

/**
 * Pure session telemetry aggregator deriving context utilization, turn counts & timings,
 * tool success/failure & category breakdown, diff line churn, and unique touched files from chat history.
 */
export function computeSessionInsights(messages: ChatMessage[], usage: SessionUsage | null): SessionInsights {
  const contextTokens =
    usage && typeof usage.contextTokens === 'number' && Number.isFinite(usage.contextTokens) && usage.contextTokens >= 0
      ? usage.contextTokens
      : null;
  const contextWindow =
    usage && typeof usage.contextWindow === 'number' && Number.isFinite(usage.contextWindow) && usage.contextWindow > 0
      ? usage.contextWindow
      : null;
  const totalTokens =
    usage && typeof usage.totalTokens === 'number' && Number.isFinite(usage.totalTokens) && usage.totalTokens >= 0
      ? usage.totalTokens
      : null;
  const contextPercent =
    contextTokens !== null && contextWindow !== null
      ? Math.min(100, Math.max(0, Math.round((contextTokens / contextWindow) * 100)))
      : null;

  let userTurns = 0;
  let assistantTurns = 0;
  const turnDurationsMs: TurnDurationPoint[] = [];
  let durationSum = 0;
  let maxTurnDurationMs: number | null = null;
  let toolSucceeded = 0;
  let toolFailed = 0;
  let toolOther = 0;
  const toolCategories: ToolCategoryCounts = {
    read: 0,
    edit: 0,
    shell: 0,
    search: 0,
    mcp: 0,
    other: 0,
  };
  let diffAdded = 0;
  let diffRemoved = 0;
  const touched = new Set<string>();

  for (let i = 0; i < messages.length; i += 1) {
    const msg = messages[i];
    if (msg.role === 'user') {
      userTurns += 1;
    } else if (msg.role === 'assistant') {
      assistantTurns += 1;
      if (typeof msg.durationMs === 'number' && Number.isFinite(msg.durationMs) && msg.durationMs > 0) {
        turnDurationsMs.push({
          index: userTurns > 0 ? userTurns : assistantTurns,
          messageId: msg.id,
          durationMs: msg.durationMs,
        });
        durationSum += msg.durationMs;
        if (maxTurnDurationMs === null || msg.durationMs > maxTurnDurationMs) {
          maxTurnDurationMs = msg.durationMs;
        }
      }
    }

    if (!msg.tools || msg.tools.length === 0) continue;
    for (let j = 0; j < msg.tools.length; j += 1) {
      const tool = msg.tools[j];
      if (tool.status === 'completed') {
        toolSucceeded += 1;
      } else if (tool.status === 'failed') {
        toolFailed += 1;
      } else {
        toolOther += 1;
      }
      toolCategories[classifyToolCategory(tool)] += 1;

      if (tool.kind === 'file') {
        recordFilePathsFromTitle(tool.title, touched);
      }
      if (tool.detail && (tool.kind === 'file' || tool.kind === 'tool')) {
        const diff = scanToolDiff(tool.detail, touched);
        diffAdded += diff.added;
        diffRemoved += diff.removed;
      }
    }
  }

  const touchedFiles = Array.from(touched);
  const turnCount = userTurns > 0 ? userTurns : assistantTurns;
  const avgTurnDurationMs =
    turnDurationsMs.length > 0 ? Math.round(durationSum / turnDurationsMs.length) : null;

  return {
    contextPercent,
    contextTokens,
    contextWindow,
    totalTokens,
    turnCount,
    userTurns,
    assistantTurns,
    turnDurationsMs,
    avgTurnDurationMs,
    maxTurnDurationMs,
    toolTotal: toolSucceeded + toolFailed + toolOther,
    toolSucceeded,
    toolFailed,
    toolOther,
    toolCategories,
    diffAdded,
    diffRemoved,
    touchedFilesCount: touchedFiles.length,
    touchedFiles,
  };
}

function fmtCompactCount(n: number): string {
  if (!Number.isFinite(n)) return '0';
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, '')}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(n >= 100_000 ? 0 : 1).replace(/\.0$/, '')}k`;
  return String(Math.round(n));
}

function fmtSummaryDuration(ms: number | null): string {
  if (ms === null || !Number.isFinite(ms) || ms <= 0) return '—';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const secs = ms / 1000;
  if (secs < 60) return `${secs < 10 ? secs.toFixed(1) : Math.round(secs)}s`;
  const mins = Math.floor(secs / 60);
  const rem = Math.round(secs % 60);
  return rem > 0 ? `${mins}m ${rem}s` : `${mins}m`;
}

export function formatSessionInsightsMarkdown(
  insights: SessionInsights,
  labels?: Partial<SessionInsightsMarkdownLabels>,
): string {
  const l: SessionInsightsMarkdownLabels = { ...DEFAULT_MD_LABELS, ...labels };
  const contextLine =
    insights.contextPercent !== null && insights.contextTokens !== null && insights.contextWindow !== null
      ? `${insights.contextPercent}% (${fmtCompactCount(insights.contextTokens)} / ${fmtCompactCount(insights.contextWindow)})`
      : insights.totalTokens !== null
        ? `${fmtCompactCount(insights.totalTokens)} tok`
        : '—';

  const timingParts: string[] = [];
  if (insights.avgTurnDurationMs !== null) {
    timingParts.push(l.avg.replace('{value}', fmtSummaryDuration(insights.avgTurnDurationMs)));
  }
  if (insights.maxTurnDurationMs !== null) {
    timingParts.push(l.max.replace('{value}', fmtSummaryDuration(insights.maxTurnDurationMs)));
  }
  const turnsLine = timingParts.length > 0 ? `${insights.turnCount} (${timingParts.join(', ')})` : String(insights.turnCount);

  const toolParts = [`${insights.toolSucceeded}/${insights.toolTotal} ${l.succeeded}`];
  if (insights.toolFailed > 0) toolParts.push(`${insights.toolFailed} ${l.failed}`);
  if (insights.toolOther > 0) toolParts.push(`${insights.toolOther} ${l.active}`);

  const lines: string[] = [
    `## ${l.title}`,
    `- ${l.context}: ${contextLine}`,
    `- ${l.turns}: ${turnsLine}`,
    `- ${l.tools}: ${toolParts.join(' · ')}`,
  ];

  const catLabelMap: Record<ToolCategory, string> = {
    read: l.catRead,
    edit: l.catEdit,
    shell: l.catShell,
    search: l.catSearch,
    mcp: l.catMcp,
    other: l.catOther,
  };
  const breakdownParts = TOOL_CATEGORY_ORDER.filter((cat) => insights.toolCategories[cat] > 0).map(
    (cat) => `${catLabelMap[cat]} ${insights.toolCategories[cat]}`,
  );
  if (breakdownParts.length > 0) {
    lines.push(`- ${l.breakdown}: ${breakdownParts.join(' · ')}`);
  }

  const fileWord = insights.touchedFilesCount === 1 ? l.fileSingular : l.filePlural;
  lines.push(`- ${l.diff}: +${insights.diffAdded} / -${insights.diffRemoved} (${insights.touchedFilesCount} ${fileWord})`);

  if (insights.touchedFiles.length > 0) {
    const shown = insights.touchedFiles.slice(0, 20).map((f) => `\`${f}\``);
    const extra = insights.touchedFiles.length - shown.length;
    lines.push(`- ${l.files}: ${shown.join(', ')}${extra > 0 ? `, ... (+${extra})` : ''}`);
  }

  return lines.join('\n');
}
