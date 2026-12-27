import type { ChatMessage, SessionUsage } from './types';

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
  diffAdded: number;
  diffRemoved: number;
  touchedFilesCount: number;
  touchedFiles: string[];
}

const DIFF_GIT_RE = /^diff --git a\/.+ b\/(.+)$/;
const DIFF_PLUS_HEADER_RE = /^\+\+\+ (?:b\/)?(.+)$/;
const DIFF_HUNK_RE = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/;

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
 * tool success/failure breakdown, diff line churn, and unique touched files from chat history.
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
    diffAdded,
    diffRemoved,
    touchedFilesCount: touchedFiles.length,
    touchedFiles,
  };
}
