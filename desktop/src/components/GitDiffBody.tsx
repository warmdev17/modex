import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from 'react';
import { ExternalLink, Eye, MessageSquarePlus, X } from 'lucide-react';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { formatDiffQuote } from '../lib/codeQuote';
import { parseSideBySideDiff, type SideBySideCell } from '../lib/sideBySideDiff';
import { detectLanguageFromPath, roleColorVar, tokenizeCodeLine, type SyntaxToken } from '../lib/syntax';
import type { GitFileEntry } from '../lib/types';
import { computeWordDiff, overlayWordDiffOnTokens, type WordDiffSpan } from '../lib/wordDiff';

const MAX_COMMIT_PROMPT_FILES = 25;
const HUNK_HEADER_RE = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/;

export interface UnifiedDiffRow {
  cls: '' | 'add' | 'del' | 'hunk';
  raw: string;
  body: string;
  prefix: string;
  tokens: SyntaxToken[] | null;
  wordDiff: WordDiffSpan[] | null;
  hunkOrder: number | null;
  oldLine: number | null;
  newLine: number | null;
}

function chooseDynamicBacktickFence(text: string): string {
  const matches = text.match(/`+/g);
  let maxRun = 2;
  if (matches) {
    for (const m of matches) {
      if (m.length > maxRun) maxRun = m.length;
    }
  }
  return '`'.repeat(maxRun + 1);
}

function formatInlineCode(text: string): string {
  const matches = text.match(/`+/g);
  let maxRun = 0;
  if (matches) {
    for (const m of matches) {
      if (m.length > maxRun) maxRun = m.length;
    }
  }
  const delim = '`'.repeat(maxRun + 1);
  const needsPad = text.startsWith('`') || text.endsWith('`') || (text.startsWith(' ') && text.endsWith(' '));
  return needsPad ? `${delim} ${text} ${delim}` : `${delim}${text}${delim}`;
}

export function buildDiffLineCommentQuote(
  filePath: string,
  lineNumber: number | null,
  kind: 'add' | 'del' | 'ctx',
  lineText: string,
): string {
  const cleanPath = filePath.replace(/\\/g, '/').replace(/[\r\n]+/g, ' ').trim() || 'file';
  const cleanLine = lineText.replace(/\r\n?/g, '\n');
  const marker = kind === 'add' ? '+' : kind === 'del' ? '-' : 'context';
  const diffPrefix = kind === 'add' ? '+' : kind === 'del' ? '-' : ' ';
  const location =
    lineNumber !== null && Number.isFinite(lineNumber) && lineNumber > 0
      ? `${cleanPath}:${Math.floor(lineNumber)}`
      : cleanPath;
  const fence = chooseDynamicBacktickFence(cleanLine);
  return `Review ${formatInlineCode(location)} (${formatInlineCode(marker)}):\n${fence}diff\n${diffPrefix}${cleanLine}\n${fence}`;
}

export function buildAgentCommitPrompt(stagedFiles: GitFileEntry[], branch?: string): string {
  const listed = stagedFiles.slice(0, MAX_COMMIT_PROMPT_FILES).map((f) => `- ${f.status} ${f.path}`);
  if (stagedFiles.length > MAX_COMMIT_PROMPT_FILES) {
    listed.push(`- ...and ${stagedFiles.length - MAX_COMMIT_PROMPT_FILES} more staged files`);
  }
  const branchCtx = branch ? ` on branch \`${branch}\`` : '';
  return [
    `Inspect the staged Git changes${branchCtx} (run \`git diff --cached\` if needed) and draft a concise Conventional Commit message (subject <= 72 chars, optional bullet body explaining why). Do not run \`git commit\` yet.`,
    '',
    'Staged files:',
    ...listed,
  ].join('\n');
}

export function isEditableKeyboardTarget(target: EventTarget | null): boolean {
  if (!target || typeof target !== 'object') return false;
  const el = target as HTMLElement;
  const tag = typeof el.tagName === 'string' ? el.tagName.toUpperCase() : '';
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (el.isContentEditable) return true;
  if (typeof el.getAttribute === 'function') {
    const ce = el.getAttribute('contenteditable');
    if (ce !== null && ce !== 'false') return true;
  }
  if (typeof el.closest === 'function') {
    return Boolean(el.closest('input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="textbox"]'));
  }
  return false;
}

export function findHunkLineIndices(diffText: string): number[] {
  if (!diffText) return [];
  const lines = diffText.split('\n');
  const indices: number[] = [];
  for (let i = 0; i < lines.length; i += 1) {
    if (lines[i].startsWith('@@')) {
      indices.push(i);
    }
  }
  return indices;
}

export function stepHunkIndex(hunkCount: number, current: number | null, dir: 1 | -1): number | null {
  if (hunkCount <= 0) return null;
  if (current === null || current < 0 || current >= hunkCount) {
    return dir === 1 ? 0 : hunkCount - 1;
  }
  const next = current + dir;
  if (next < 0) return 0;
  if (next >= hunkCount) return hunkCount - 1;
  return next;
}

export function buildUnifiedDiffRows(diffText: string, filePath: string): UnifiedDiffRow[] {
  if (!diffText) return [];
  const diffLang = detectLanguageFromPath(filePath);
  const lines = diffText.split('\n');
  const rows: UnifiedDiffRow[] = [];

  let inHunk = false;
  let hasHunkCounts = false;
  let oldLine = 0;
  let newLine = 0;
  let oldRemaining = 0;
  let newRemaining = 0;
  let hunkCount = 0;
  let wordDiffPairs = 0;
  const maxWordDiffPairs = 200;
  let pendingDels: number[] = [];
  let pendingAdds: number[] = [];

  const flushPairs = () => {
    const pairCount = Math.min(pendingDels.length, pendingAdds.length);
    for (let k = 0; k < pairCount && wordDiffPairs < maxWordDiffPairs; k += 1) {
      const delRow = rows[pendingDels[k]];
      const addRow = rows[pendingAdds[k]];
      const pair = computeWordDiff(delRow.body, addRow.body);
      wordDiffPairs += 1;
      if (pair) {
        delRow.wordDiff = pair.left;
        addRow.wordDiff = pair.right;
      }
    }
    pendingDels = [];
    pendingAdds = [];
  };

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];

    if (line.startsWith('@@')) {
      flushPairs();
      const match = HUNK_HEADER_RE.exec(line);
      if (match) {
        oldLine = Number.parseInt(match[1], 10);
        oldRemaining = match[2] !== undefined ? Number.parseInt(match[2], 10) : 1;
        newLine = Number.parseInt(match[3], 10);
        newRemaining = match[4] !== undefined ? Number.parseInt(match[4], 10) : 1;
        hasHunkCounts = true;
      } else {
        oldLine = 0;
        newLine = 0;
        oldRemaining = 0;
        newRemaining = 0;
        hasHunkCounts = false;
      }
      inHunk = true;
      rows.push({
        cls: 'hunk',
        raw: line,
        body: line,
        prefix: '',
        tokens: null,
        wordDiff: null,
        hunkOrder: hunkCount,
        oldLine: null,
        newLine: null,
      });
      hunkCount += 1;
      continue;
    }

    if (inHunk) {
      if (line.startsWith('\\ No newline at end of file')) {
        flushPairs();
        rows.push({
          cls: '',
          raw: line,
          body: line,
          prefix: '',
          tokens: null,
          wordDiff: null,
          hunkOrder: null,
          oldLine: null,
          newLine: null,
        });
        continue;
      }
      if (line.startsWith('diff --git ') || line.startsWith('Binary files ')) {
        flushPairs();
        inHunk = false;
        hasHunkCounts = false;
        oldLine = 0;
        newLine = 0;
        oldRemaining = 0;
        newRemaining = 0;
        rows.push({
          cls: '',
          raw: line,
          body: line,
          prefix: '',
          tokens: null,
          wordDiff: null,
          hunkOrder: null,
          oldLine: null,
          newLine: null,
        });
        continue;
      }
      if (hasHunkCounts && oldRemaining === 0 && newRemaining === 0) {
        flushPairs();
        inHunk = false;
        hasHunkCounts = false;
      } else if (line.startsWith('-') && (!hasHunkCounts || oldRemaining > 0)) {
        const body = line.slice(1);
        pendingDels.push(rows.length);
        rows.push({
          cls: 'del',
          raw: line,
          body,
          prefix: '-',
          tokens: diffLang === 'text' ? null : tokenizeCodeLine(body, diffLang),
          wordDiff: null,
          hunkOrder: null,
          oldLine: hasHunkCounts ? oldLine++ : null,
          newLine: null,
        });
        if (hasHunkCounts) oldRemaining -= 1;
        continue;
      } else if (line.startsWith('+') && (!hasHunkCounts || newRemaining > 0)) {
        const body = line.slice(1);
        pendingAdds.push(rows.length);
        rows.push({
          cls: 'add',
          raw: line,
          body,
          prefix: '+',
          tokens: diffLang === 'text' ? null : tokenizeCodeLine(body, diffLang),
          wordDiff: null,
          hunkOrder: null,
          oldLine: null,
          newLine: hasHunkCounts ? newLine++ : null,
        });
        if (hasHunkCounts) newRemaining -= 1;
        continue;
      } else if (line.startsWith(' ')) {
        flushPairs();
        const body = line.slice(1);
        rows.push({
          cls: '',
          raw: line,
          body,
          prefix: ' ',
          tokens: diffLang === 'text' ? null : tokenizeCodeLine(body, diffLang),
          wordDiff: null,
          hunkOrder: null,
          oldLine: hasHunkCounts ? oldLine++ : null,
          newLine: hasHunkCounts ? newLine++ : null,
        });
        if (hasHunkCounts) {
          if (oldRemaining > 0) oldRemaining -= 1;
          if (newRemaining > 0) newRemaining -= 1;
        }
        continue;
      }
    }

    flushPairs();
    const isHeader =
      line.startsWith('diff ') ||
      line.startsWith('index ') ||
      line.startsWith('+++') ||
      line.startsWith('---');
    const isAdd = !isHeader && line.startsWith('+');
    const isDel = !isHeader && line.startsWith('-');
    const cls: UnifiedDiffRow['cls'] = isAdd ? 'add' : isDel ? 'del' : '';
    if (isHeader || diffLang === 'text') {
      rows.push({
        cls,
        raw: line,
        body: line,
        prefix: '',
        tokens: null,
        wordDiff: null,
        hunkOrder: null,
        oldLine: null,
        newLine: null,
      });
    } else {
      const prefix = isAdd || isDel || line.startsWith(' ') ? line[0] : '';
      const body = prefix ? line.slice(1) : line;
      rows.push({
        cls,
        raw: line,
        body,
        prefix,
        tokens: tokenizeCodeLine(body, diffLang),
        wordDiff: null,
        hunkOrder: null,
        oldLine: null,
        newLine: null,
      });
    }
  }

  flushPairs();
  return rows;
}

function renderDiffSegments(
  tokens: SyntaxToken[] | null,
  wordDiff: WordDiffSpan[] | null | undefined,
  fallbackText: string,
  kind: 'add' | 'del' | 'context',
) {
  if (tokens === null && (!wordDiff || wordDiff.length === 0)) {
    return fallbackText;
  }
  const segments = overlayWordDiffOnTokens(tokens, wordDiff, fallbackText);
  const markClass = kind === 'del' ? 'mx-diff-word-del' : kind === 'add' ? 'mx-diff-word-add' : '';
  return segments.map((seg, idx) => {
    const color = seg.role ? roleColorVar(seg.role) : undefined;
    if (seg.changed && markClass) {
      return (
        <mark key={idx} className={markClass} style={color ? { color } : undefined}>
          {seg.text}
        </mark>
      );
    }
    return (
      <span key={idx} style={color ? { color } : undefined}>
        {seg.text}
      </span>
    );
  });
}

export interface GitDiffBodyProps {
  t: Dict;
  selectedDiff: {
    path: string;
    staged: boolean;
    text: string;
    untracked?: boolean;
    binary?: boolean;
    truncated?: boolean;
  } | null;
  loadingDiff: boolean;
  diffViewMode: 'unified' | 'split';
  onChangeDiffViewMode: (mode: 'unified' | 'split') => void;
  selectedDiffDeleted: boolean;
  activeHunkIndex: number | null;
  diffSelRange: { start: number; end: number } | null;
  onDiffLineClick: (idx: number, shiftKey: boolean) => void;
  onClearDiffSelection: () => void;
  onOpenFile?: (relPath: string, name: string) => void;
  onOpenInEditor?: (relPath: string) => void;
  onQuoteToComposer?: (quote: string) => void;
  onStageHunk?: (hunkIndex: number) => void;
  onDiscardHunk?: (hunkIndex: number) => void;
  hunkBusy?: boolean;
}

export function GitDiffBody({
  t,
  selectedDiff,
  loadingDiff,
  diffViewMode,
  onChangeDiffViewMode,
  selectedDiffDeleted,
  activeHunkIndex,
  diffSelRange,
  onDiffLineClick,
  onClearDiffSelection,
  onOpenFile,
  onOpenInEditor,
  onQuoteToComposer,
  onStageHunk,
  onDiscardHunk,
  hunkBusy,
}: GitDiffBodyProps) {
  const diffBoxRef = useRef<HTMLDivElement | null>(null);
  const [pendingDiscardHunk, setPendingDiscardHunk] = useState<number | null>(null);

  const allowHunkActions = Boolean(
    selectedDiff && !selectedDiff.untracked && !selectedDiff.binary && !selectedDiff.truncated,
  );
  const showHunkStage = allowHunkActions && Boolean(onStageHunk);
  const showHunkDiscard = allowHunkActions && Boolean(selectedDiff && !selectedDiff.staged && onDiscardHunk);
  const hasHunkActions = showHunkStage || showHunkDiscard;

  const selectedDiffRows = useMemo(() => {
    if (!selectedDiff || diffViewMode !== 'unified') return [];
    return buildUnifiedDiffRows(selectedDiff.text, selectedDiff.path);
  }, [diffViewMode, selectedDiff]);

  const sideBySideRows = useMemo(() => {
    if (!selectedDiff || diffViewMode !== 'split') return [];
    return parseSideBySideDiff(selectedDiff.text, selectedDiff.path);
  }, [diffViewMode, selectedDiff]);

  useEffect(() => {
    setPendingDiscardHunk(null);
  }, [selectedDiff?.path, selectedDiff?.staged, selectedDiff?.text, hasHunkActions, loadingDiff, diffViewMode]);

  useEffect(() => {
    if (pendingDiscardHunk === null) return;
    const onWinKeyDown = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setPendingDiscardHunk(null);
      }
    };
    window.addEventListener('keydown', onWinKeyDown);
    return () => window.removeEventListener('keydown', onWinKeyDown);
  }, [pendingDiscardHunk]);

  useEffect(() => {
    if (activeHunkIndex === null || !diffBoxRef.current) return;
    const el = diffBoxRef.current.querySelector<HTMLElement>(`[data-diff-hunk-order="${activeHunkIndex}"]`);
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ block: 'nearest' });
    }
  }, [activeHunkIndex, diffViewMode, selectedDiff?.path]);

  if (loadingDiff && !selectedDiff) {
    return (
      <div className="mx-card mx-skeleton-card" aria-busy="true" aria-label="Loading diff" style={{ padding: 8 }}>
        <Skeleton width="52%" height={11} />
        <div className="mx-diff-box" style={{ padding: 10 }}>
          <SkeletonLines widths={['64%', '92%', '78%', '86%', '70%', '58%']} height={11} gap={7} />
        </div>
      </div>
    );
  }

  if (!selectedDiff) return null;

  const makeInteractiveProps = (idx: number, selected: boolean) =>
    onQuoteToComposer
      ? {
          role: 'button' as const,
          tabIndex: 0,
          'aria-pressed': selected,
          onClick: (e: MouseEvent<HTMLDivElement>) => onDiffLineClick(idx, e.shiftKey),
          onKeyDown: (e: KeyboardEvent<HTMLDivElement>) => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              onDiffLineClick(idx, e.shiftKey);
            } else if (e.key === 'Escape' && diffSelRange) {
              e.preventDefault();
              e.stopPropagation();
              onClearDiffSelection();
            }
          },
        }
      : {};

  const renderSplitCell = (cell: SideBySideCell | undefined, side: 'left' | 'right', rowKey: string) => {
    const borderRight = side === 'left' ? '1px solid var(--mx-hairline)' : undefined;
    if (!cell) {
      return (
        <div
          key={`${rowKey}-${side}`}
          aria-hidden="true"
          style={{
            display: 'grid',
            gridTemplateColumns: '34px 1fr',
            borderRight,
            background: 'color-mix(in srgb, var(--mx-surface) 35%, transparent)',
            minWidth: 0,
          }}
        >
          <span />
          <span />
        </div>
      );
    }
    const idx = cell.sourceIndex;
    const selected = Boolean(diffSelRange && idx >= diffSelRange.start && idx <= diffSelRange.end);
    const cellWrapCls = [
      'mx-diff-split-cell',
      cell.kind === 'add' ? 'add' : cell.kind === 'del' ? 'del' : '',
      selected ? 'selected' : '',
    ]
      .filter(Boolean)
      .join(' ');
    const cellCls = [
      'mx-diff-line',
      cell.kind === 'add' ? 'add' : cell.kind === 'del' ? 'del' : '',
      onQuoteToComposer ? 'clickable' : '',
      selected ? 'selected' : '',
    ]
      .filter(Boolean)
      .join(' ');
    const segKind = cell.kind === 'add' ? 'add' : cell.kind === 'del' ? 'del' : 'context';
    const commentKind: 'add' | 'del' | 'ctx' =
      cell.kind === 'add' ? 'add' : cell.kind === 'del' ? 'del' : 'ctx';
    return (
      <div
        key={`${rowKey}-${side}`}
        className={cellWrapCls}
        style={{ borderRight }}
      >
        {onQuoteToComposer ? (
          <button
            type="button"
            className="mx-diff-gutter-btn"
            disabled={loadingDiff}
            aria-label={t.gitCommentLine(cell.lineNo)}
            title={t.gitCommentLine(cell.lineNo)}
            onClick={(e) => {
              e.stopPropagation();
              onQuoteToComposer(
                buildDiffLineCommentQuote(selectedDiff.path, cell.lineNo, commentKind, cell.text),
              );
            }}
          >
            <span className="mx-diff-gutter-num tabular">{cell.lineNo ?? ''}</span>
            <span className="mx-diff-gutter-icon" aria-hidden="true">
              <MessageSquarePlus size={11} />
            </span>
          </button>
        ) : (
          <span className="mx-diff-gutter-num-static tabular" aria-hidden="true">
            {cell.lineNo ?? ''}
          </span>
        )}
        <div
          className={cellCls}
          style={{ padding: '0 6px 0 4px', whiteSpace: 'pre', minWidth: 0 }}
          {...makeInteractiveProps(idx, selected)}
        >
          {renderDiffSegments(cell.tokens, cell.wordDiff, cell.text, segKind)}
        </div>
      </div>
    );
  };

  const renderHunkActions = (hunkIndex: number) => {
    const confirming = pendingDiscardHunk === hunkIndex;
    const controlsDisabled = Boolean(hunkBusy || loadingDiff);
    const stageLabel = selectedDiff.staged ? t.gitUnstageHunk : t.gitStageHunk;
    const stageAria = selectedDiff.staged
      ? t.gitUnstageHunkAria(hunkIndex + 1)
      : t.gitStageHunkAria(hunkIndex + 1);
    const discardLabel = confirming ? t.gitDiscardHunkConfirm : t.gitDiscardHunk;
    const discardAria = confirming
      ? t.gitDiscardHunkConfirmAria(hunkIndex + 1)
      : t.gitDiscardHunkAria(hunkIndex + 1);

    return (
      <div className="mx-diff-hunk-actions">
        {showHunkStage && onStageHunk && (
          <button
            type="button"
            className="mx-diff-hunk-btn stage"
            disabled={controlsDisabled}
            aria-label={stageAria}
            title={stageAria}
            onClick={(e) => {
              e.stopPropagation();
              setPendingDiscardHunk(null);
              onStageHunk(hunkIndex);
            }}
            onKeyDown={(e) => {
              if (e.key === 'Escape' && pendingDiscardHunk !== null) {
                e.preventDefault();
                e.stopPropagation();
                setPendingDiscardHunk(null);
                return;
              }
              if (e.key === 'Enter' || e.key === ' ') {
                e.stopPropagation();
              }
            }}
          >
            {stageLabel}
          </button>
        )}
        {showHunkDiscard && onDiscardHunk && (
          <button
            type="button"
            className={`mx-diff-hunk-btn discard${confirming ? ' confirming' : ''}`}
            disabled={controlsDisabled}
            aria-label={discardAria}
            aria-pressed={confirming || undefined}
            title={discardAria}
            onClick={(e) => {
              e.stopPropagation();
              if (confirming) {
                setPendingDiscardHunk(null);
                onDiscardHunk(hunkIndex);
              } else {
                setPendingDiscardHunk(hunkIndex);
              }
            }}
            onKeyDown={(e) => {
              if (e.key === 'Escape' && confirming) {
                e.preventDefault();
                e.stopPropagation();
                setPendingDiscardHunk(null);
                return;
              }
              if (e.key === 'Enter' || e.key === ' ') {
                e.stopPropagation();
              }
            }}
          >
            {discardLabel}
          </button>
        )}
      </div>
    );
  };

  let splitHunkCounter = 0;

  return (
    <div className="mx-card" aria-busy={loadingDiff || undefined} style={{ padding: 8 }}>
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 6,
          flexWrap: 'wrap',
          opacity: loadingDiff ? 0.55 : 1,
          transition: 'opacity 140ms ease',
        }}
      >
        <div
          className="mono"
          style={{ fontSize: 11.5, color: 'var(--mx-accent)', wordBreak: 'break-all', flex: '1 1 120px', minWidth: 0 }}
        >
          {selectedDiff.path}
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
          <div
            className="mx-seg"
            role="group"
            aria-label={t.gitDiffViewMode}
            style={{ padding: 2, gap: 2, flexShrink: 0 }}
          >
            {(['unified', 'split'] as const).map((mode) => (
              <button
                key={mode}
                type="button"
                aria-pressed={diffViewMode === mode}
                className={`mx-seg-item ${diffViewMode === mode ? 'active' : ''}`}
                style={{ height: 22, padding: '0 8px', fontSize: 11 }}
                onClick={() => onChangeDiffViewMode(mode)}
              >
                {mode === 'unified' ? t.gitDiffUnified : t.gitDiffSplit}
              </button>
            ))}
          </div>
          {onOpenInEditor && !selectedDiffDeleted && (
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 24, height: 24, flexShrink: 0 }}
              onClick={() => onOpenInEditor(selectedDiff.path)}
              title={t.openInEditor}
              aria-label={`${t.openInEditor} ${selectedDiff.path}`}
            >
              <ExternalLink size={12} />
            </button>
          )}
          {onOpenFile && !selectedDiffDeleted && (
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 24, height: 24, flexShrink: 0 }}
              title={t.gitViewFile}
              aria-label={`${t.gitViewFile} ${selectedDiff.path}`}
              onClick={() => onOpenFile(selectedDiff.path, selectedDiff.path.split(/[\\/]/).pop() || selectedDiff.path)}
            >
              <Eye size={12} />
            </button>
          )}
        </div>
      </div>

      <div className="mx-diff-box-wrap">
        <div
          ref={diffBoxRef}
          className="mx-diff-box"
          style={{
            opacity: loadingDiff ? 0.55 : 1,
            transition: 'opacity 140ms ease',
            pointerEvents: loadingDiff ? 'none' : undefined,
          }}
          onKeyDown={(e) => {
            if (e.key === 'Escape') {
              if (pendingDiscardHunk !== null) {
                e.preventDefault();
                e.stopPropagation();
                setPendingDiscardHunk(null);
                return;
              }
              if (diffSelRange) {
                e.preventDefault();
                e.stopPropagation();
                onClearDiffSelection();
              }
            }
          }}
        >
          {diffViewMode === 'unified' ? (
            selectedDiffRows.map((row, i) => {
              const selected = Boolean(diffSelRange && i >= diffSelRange.start && i <= diffSelRange.end);
              const isHunk = row.hunkOrder !== null;
              const isHunkActive = isHunk && activeHunkIndex === row.hunkOrder;
              const lineCls = [
                'mx-diff-line',
                row.cls,
                onQuoteToComposer ? 'clickable' : '',
                selected ? 'selected' : '',
                isHunkActive ? 'hunk-active' : '',
              ]
                .filter(Boolean)
                .join(' ');
              const segKind = row.cls === 'add' ? 'add' : row.cls === 'del' ? 'del' : 'context';
              const hunkProps = isHunk
                ? {
                    'data-diff-hunk': 'true',
                    'data-diff-hunk-order': row.hunkOrder as number,
                    'data-hunk-active': isHunkActive ? 'true' : undefined,
                  }
                : {};
              const isCodeRow =
                row.cls !== 'hunk' &&
                (row.oldLine !== null ||
                  row.newLine !== null ||
                  row.prefix === '+' ||
                  row.prefix === '-' ||
                  row.prefix === ' ');
              const lineContent =
                row.tokens === null && (!row.wordDiff || row.wordDiff.length === 0) ? (
                  row.raw
                ) : (
                  <>
                    {row.prefix && <span style={{ opacity: 0.7 }}>{row.prefix}</span>}
                    {renderDiffSegments(row.tokens, row.wordDiff, row.body, segKind)}
                  </>
                );
              if (!isCodeRow) {
                if (isHunk && hasHunkActions && row.hunkOrder !== null) {
                  const hunkWrapCls = ['mx-diff-hunk-row', isHunkActive ? 'hunk-active' : '']
                    .filter(Boolean)
                    .join(' ');
                  const hunkTextCls = [
                    'mx-diff-line',
                    'hunk',
                    onQuoteToComposer ? 'clickable' : '',
                    selected ? 'selected' : '',
                  ]
                    .filter(Boolean)
                    .join(' ');
                  return (
                    <div key={i} className={hunkWrapCls} {...hunkProps}>
                      <div className={hunkTextCls} title={row.raw} {...makeInteractiveProps(i, selected)}>
                        {lineContent}
                      </div>
                      {renderHunkActions(row.hunkOrder)}
                    </div>
                  );
                }
                return (
                  <div key={i} className={lineCls} {...hunkProps} {...makeInteractiveProps(i, selected)}>
                    {lineContent}
                  </div>
                );
              }
              const commentLineNo =
                row.cls === 'del' ? row.oldLine : row.cls === 'add' ? row.newLine : (row.newLine ?? row.oldLine);
              const commentKind: 'add' | 'del' | 'ctx' =
                row.cls === 'add' ? 'add' : row.cls === 'del' ? 'del' : 'ctx';
              const rowWrapCls = ['mx-diff-row', row.cls, selected ? 'selected' : '', isHunkActive ? 'hunk-active' : '']
                .filter(Boolean)
                .join(' ');
              return (
                <div key={i} className={rowWrapCls}>
                  {onQuoteToComposer ? (
                    <button
                      type="button"
                      className="mx-diff-gutter-btn"
                      disabled={loadingDiff}
                      aria-label={t.gitCommentLine(commentLineNo)}
                      title={t.gitCommentLine(commentLineNo)}
                      onClick={(e) => {
                        e.stopPropagation();
                        onQuoteToComposer(
                          buildDiffLineCommentQuote(selectedDiff.path, commentLineNo, commentKind, row.body),
                        );
                      }}
                    >
                      <span className="mx-diff-gutter-num tabular">{commentLineNo ?? ''}</span>
                      <span className="mx-diff-gutter-icon" aria-hidden="true">
                        <MessageSquarePlus size={11} />
                      </span>
                    </button>
                  ) : (
                    <span className="mx-diff-gutter-num-static tabular" aria-hidden="true">
                      {commentLineNo ?? ''}
                    </span>
                  )}
                  <div
                    className={lineCls}
                    style={{ padding: '0 10px 0 6px' }}
                    {...hunkProps}
                    {...makeInteractiveProps(i, selected)}
                  >
                    {lineContent}
                  </div>
                </div>
              );
            })
          ) : (
            <div
              data-testid="mx-diff-split-grid"
              style={{
                display: 'grid',
                gridTemplateColumns: 'minmax(240px, 1fr) minmax(240px, 1fr)',
                minWidth: 480,
              }}
            >
              {sideBySideRows.map((row, i) => {
                if (row.type === 'hunk' || row.type === 'header') {
                  const idx = row.sourceIndex ?? i;
                  const selected = Boolean(diffSelRange && idx >= diffSelRange.start && idx <= diffSelRange.end);
                  const isHunk = row.type === 'hunk';
                  const hunkOrder = isHunk ? splitHunkCounter++ : null;
                  const isHunkActive = hunkOrder !== null && activeHunkIndex === hunkOrder;
                  const cls = [
                    'mx-diff-line',
                    isHunk ? 'hunk' : '',
                    onQuoteToComposer ? 'clickable' : '',
                    selected ? 'selected' : '',
                    isHunkActive ? 'hunk-active' : '',
                  ]
                    .filter(Boolean)
                    .join(' ');
                  const hunkProps =
                    hunkOrder !== null
                      ? {
                          'data-diff-hunk': 'true',
                          'data-diff-hunk-order': hunkOrder,
                          'data-hunk-active': isHunkActive ? 'true' : undefined,
                        }
                      : {};
                  if (isHunk && hasHunkActions && hunkOrder !== null) {
                    const hunkWrapCls = ['mx-diff-hunk-row', 'split', isHunkActive ? 'hunk-active' : '']
                      .filter(Boolean)
                      .join(' ');
                    const hunkTextCls = [
                      'mx-diff-line',
                      'hunk',
                      onQuoteToComposer ? 'clickable' : '',
                      selected ? 'selected' : '',
                    ]
                      .filter(Boolean)
                      .join(' ');
                    return (
                      <div key={`meta-${i}`} className={hunkWrapCls} {...hunkProps}>
                        <div className={hunkTextCls} title={row.raw} {...makeInteractiveProps(idx, selected)}>
                          {row.raw}
                        </div>
                        {renderHunkActions(hunkOrder)}
                      </div>
                    );
                  }
                  return (
                    <div
                      key={`meta-${i}`}
                      className={cls}
                      style={{
                        gridColumn: '1 / -1',
                        color: isHunk ? 'var(--mx-syn-diff-hunk)' : 'var(--mx-subtext)',
                      }}
                      {...hunkProps}
                      {...makeInteractiveProps(idx, selected)}
                    >
                      {row.raw}
                    </div>
                  );
                }
                return [renderSplitCell(row.left, 'left', `r-${i}`), renderSplitCell(row.right, 'right', `r-${i}`)];
              })}
            </div>
          )}
        </div>

        {!loadingDiff && onQuoteToComposer && diffSelRange && (
          <div className="mx-quote-pill-bar diff-overlay" role="toolbar" aria-label={t.askAboutDiff}>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-primary mx-quote-ask-btn"
              onClick={() => {
                const quote = formatDiffQuote({
                  path: selectedDiff.path,
                  staged: selectedDiff.staged,
                  text: selectedDiff.text,
                  startIdx: diffSelRange.start,
                  endIdx: diffSelRange.end,
                });
                onClearDiffSelection();
                onQuoteToComposer(quote);
              }}
            >
              {t.askAboutDiff}
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 26, height: 26 }}
              aria-label={t.clearSelection}
              title={t.clearSelection}
              onClick={onClearDiffSelection}
            >
              <X size={13} />
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
