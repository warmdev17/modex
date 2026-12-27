import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Archive,
  Check,
  ExternalLink,
  Eye,
  GitBranch,
  Minus,
  Plus,
  RefreshCw,
  RotateCcw,
  Sparkles,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { ConfirmDialog } from './ConfirmDialog';
import { ModexSelect } from './ModexSelect';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { formatDiffQuote } from '../lib/codeQuote';
import { parseGitBranches, parseGitStashes, parseGitStatus } from '../lib/parsers';
import { parseSideBySideDiff, type SideBySideCell } from '../lib/sideBySideDiff';
import { detectLanguageFromPath, roleColorVar, tokenizeCodeLine } from '../lib/syntax';
import type { GitBranch as GitBranchItem, GitFileEntry, GitStashEntry, GitStatus } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

const MAX_COMMIT_PROMPT_FILES = 25;

function buildAgentCommitPrompt(stagedFiles: GitFileEntry[], branch?: string): string {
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

interface GitPanelProps {
  t: Dict;
  client: ModexWSClient | null;
  activeThreadId: string;
  workspace: string;
  onOpenFile?: (relPath: string, name: string) => void;
  onOpenInEditor?: (relPath: string) => void;
  onQuoteToComposer?: (quote: string) => void;
  onAskAgentCommit?: (prompt: string) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function GitPanel({
  t,
  client,
  activeThreadId,
  workspace,
  onOpenFile,
  onOpenInEditor,
  onQuoteToComposer,
  onAskAgentCommit,
  onToast,
}: GitPanelProps) {
  const [status, setStatus] = useState<GitStatus | null>(null);
  const [branches, setBranches] = useState<GitBranchItem[]>([]);
  const [stashes, setStashes] = useState<GitStashEntry[]>([]);
  const [loading, setLoading] = useState(Boolean(client && workspace && activeThreadId));
  const [loadingDiff, setLoadingDiff] = useState(false);
  const [selectedDiff, setSelectedDiff] = useState<{ path: string; staged: boolean; text: string } | null>(null);
  const [diffViewMode, setDiffViewMode] = useState<'unified' | 'split'>('unified');
  const [diffSelAnchor, setDiffSelAnchor] = useState<number | null>(null);
  const [diffSelRange, setDiffSelRange] = useState<{ start: number; end: number } | null>(null);
  const [commitMsg, setCommitMsg] = useState('');
  const [signoff, setSignoff] = useState(true);
  const [stashMsg, setStashMsg] = useState('');
  const [stashUntracked, setStashUntracked] = useState(true);
  const [discardTarget, setDiscardTarget] = useState<GitFileEntry | null>(null);
  const [dropTarget, setDropTarget] = useState<GitStashEntry | null>(null);
  const [busy, setBusy] = useState(false);
  const loadGenRef = useRef(0);
  const diffGenRef = useRef(0);
  const opGenRef = useRef(0);

  const selectedDiffRows = useMemo(() => {
    if (!selectedDiff || diffViewMode !== 'unified') return [];
    const diffLang = detectLanguageFromPath(selectedDiff.path);
    return selectedDiff.text.split('\n').map((line) => {
      const isAdd = line.startsWith('+') && !line.startsWith('+++');
      const isDel = line.startsWith('-') && !line.startsWith('---');
      const isHunk = line.startsWith('@@');
      const isHeader = line.startsWith('diff ') || line.startsWith('index ') || line.startsWith('+++') || line.startsWith('---');
      const cls = isAdd ? 'add' : isDel ? 'del' : isHunk ? 'hunk' : '';
      if (isHunk || isHeader || diffLang === 'text') {
        return { cls, raw: line, prefix: '', tokens: null };
      }
      const prefix = isAdd || isDel || line.startsWith(' ') ? line[0] : '';
      const codeBody = prefix ? line.slice(1) : line;
      return { cls, raw: line, prefix, tokens: tokenizeCodeLine(codeBody, diffLang) };
    });
  }, [diffViewMode, selectedDiff]);

  const sideBySideRows = useMemo(() => {
    if (!selectedDiff || diffViewMode !== 'split') return [];
    return parseSideBySideDiff(selectedDiff.text, selectedDiff.path);
  }, [diffViewMode, selectedDiff]);

  const commitPromptHandler = onAskAgentCommit ?? onQuoteToComposer;

  const selectedDiffDeleted = Boolean(
    selectedDiff &&
      status &&
      (selectedDiff.staged ? status.stagedFiles : status.unstagedFiles).some(
        (f) => f.path === selectedDiff.path && f.status === 'D',
      ),
  );
  const mountedRef = useRef(true);
  const scopeRef = useRef({ threadId: activeThreadId, workspace });
  scopeRef.current = { threadId: activeThreadId, workspace };

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      loadGenRef.current++;
      diffGenRef.current++;
      opGenRef.current++;
    };
  }, []);

  const sameScope = (tid: string, ws: string) =>
    mountedRef.current && scopeRef.current.threadId === tid && scopeRef.current.workspace === ws;

  useEffect(() => {
    setDiffSelAnchor(null);
    setDiffSelRange(null);
  }, [selectedDiff]);

  const clearDiffSelection = useCallback(() => {
    setDiffSelAnchor(null);
    setDiffSelRange(null);
  }, []);

  const handleDiffLineClick = useCallback(
    (idx: number, shiftKey: boolean) => {
      if (!onQuoteToComposer) return;
      if (shiftKey && diffSelAnchor !== null) {
        setDiffSelRange({ start: Math.min(diffSelAnchor, idx), end: Math.max(diffSelAnchor, idx) });
      } else {
        setDiffSelAnchor(idx);
        setDiffSelRange({ start: idx, end: idx });
      }
    },
    [diffSelAnchor, onQuoteToComposer],
  );

  const loadGit = useCallback(async () => {
    if (!client || !workspace || !activeThreadId) {
      setLoading(false);
      return;
    }
    const gen = ++loadGenRef.current;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    setLoading(true);
    try {
      const base: Record<string, unknown> = { workspace: reqWs, thread_id: reqTid };
      const stRaw = await client.call('git/status', base);
      if (gen !== loadGenRef.current || !sameScope(reqTid, reqWs)) return;
      const st = parseGitStatus(stRaw);
      setStatus(st);
      if (st.isRepo) {
        const [brRaw, stashesRaw] = await Promise.all([
          client.call('git/branches', base).catch(() => null),
          client.call('git/stashes', base).catch(() => null),
        ]);
        if (gen !== loadGenRef.current || !sameScope(reqTid, reqWs)) return;
        if (brRaw) setBranches(parseGitBranches(brRaw));
        if (stashesRaw) setStashes(parseGitStashes(stashesRaw));
      } else {
        setBranches([]);
        setStashes([]);
      }
    } catch (err) {
      if (gen !== loadGenRef.current || !sameScope(reqTid, reqWs)) return;
      onToast(err instanceof Error ? err.message : 'Git status failed', true);
    } finally {
      if (gen === loadGenRef.current && sameScope(reqTid, reqWs)) setLoading(false);
    }
  }, [activeThreadId, client, onToast, workspace]);

  useEffect(() => {
    diffGenRef.current++;
    opGenRef.current++;
    setStatus(null);
    setBranches([]);
    setStashes([]);
    setBusy(false);
    setLoading(Boolean(client && workspace && activeThreadId));
    setLoadingDiff(false);
    setSelectedDiff(null);
    setDiscardTarget(null);
    setDropTarget(null);
    void loadGit();
    return () => {
      loadGenRef.current++;
      opGenRef.current++;
    };
  }, [activeThreadId, client, loadGit, workspace]);

  const baseParams = (): Record<string, unknown> => ({
    workspace,
    thread_id: activeThreadId,
  });

  const openDiff = async (f: GitFileEntry) => {
    if (!client) return;
    const dGen = ++diffGenRef.current;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    setLoadingDiff(true);
    try {
      const res = await client.call<Record<string, unknown>>('git/diff', {
        workspace: reqWs,
        thread_id: reqTid,
        path: f.path,
        staged: f.staged,
      });
      if (dGen !== diffGenRef.current || !sameScope(reqTid, reqWs)) return;
      setSelectedDiff({
        path: f.path,
        staged: f.staged,
        text: String(res.diff ?? '') || (res.binary ? '(binary file)' : '(empty diff)'),
      });
    } catch (err) {
      if (sameScope(reqTid, reqWs)) {
        onToast(err instanceof Error ? err.message : 'Diff failed', true);
      }
    } finally {
      if (dGen === diffGenRef.current && sameScope(reqTid, reqWs)) setLoadingDiff(false);
    }
  };

  const stageOp = async (opts: { paths?: string[]; all?: boolean; unstage?: boolean }) => {
    if (!client) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('git/stage', { ...baseParams(), ...opts });
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) await loadGit();
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(err instanceof Error ? err.message : 'Stage failed', true);
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  const confirmDiscard = async () => {
    if (!client || !discardTarget) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    const targetPath = discardTarget.path;
    const untracked = Boolean(discardTarget.untracked);
    setBusy(true);
    try {
      await client.call('git/discard', {
        ...baseParams(),
        path: targetPath,
        untracked,
        confirm: true,
      });
      if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
      if (selectedDiff?.path === targetPath) setSelectedDiff(null);
      setDiscardTarget(null);
      await loadGit();
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(err instanceof Error ? err.message : 'Discard failed', true);
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  const doCommit = async () => {
    if (!client || !commitMsg.trim()) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('git/commit', {
        ...baseParams(),
        message: commitMsg.trim(),
        signoff,
      });
      if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
      setCommitMsg('');
      setSelectedDiff(null);
      await loadGit();
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast('Committed');
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(err instanceof Error ? err.message : 'Commit failed', true);
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  const doPush = async () => {
    if (!client) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('git/push', { ...baseParams(), set_upstream: !status?.upstream });
      if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
      await loadGit();
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast('Pushed to remote');
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(err instanceof Error ? err.message : 'Push failed', true);
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  const checkoutBranch = async (branchName: string) => {
    if (!client || !branchName || branchName === status?.branch) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('git/checkout', { ...baseParams(), branch: branchName });
      if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
      setSelectedDiff(null);
      await loadGit();
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(err instanceof Error ? err.message : 'Checkout failed', true);
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  const doStashSave = async () => {
    if (!client) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('git/stash', {
        ...baseParams(),
        action: 'save',
        message: stashMsg.trim(),
        include_untracked: stashUntracked,
      });
      if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
      setStashMsg('');
      setSelectedDiff(null);
      await loadGit();
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast('Saved stash');
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(err instanceof Error ? err.message : 'Stash failed', true);
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  const doStashRestore = async (ref: string, action: 'pop' | 'apply') => {
    if (!client || !ref) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('git/stash', {
        ...baseParams(),
        action,
        ref,
      });
      if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
      setSelectedDiff(null);
      await loadGit();
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(action === 'pop' ? `Popped ${ref}` : `Applied ${ref}`);
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(err instanceof Error ? err.message : `Stash ${action} failed`, true);
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  const confirmDropStash = async () => {
    if (!client || !dropTarget) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    const dropped = dropTarget.ref;
    setBusy(true);
    try {
      await client.call('git/stash', {
        ...baseParams(),
        action: 'drop',
        ref: dropped,
        confirm: true,
      });
      if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
      setDropTarget(null);
      await loadGit();
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(`Dropped ${dropped}`);
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) onToast(err instanceof Error ? err.message : 'Drop stash failed', true);
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  if (!activeThreadId) {
    return (
      <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
        Open or start a conversation to inspect workspace Git changes.
      </div>
    );
  }

  if (!workspace) {
    return <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.gitNoWorkspace}</div>;
  }

  if (status && !status.isRepo) {
    return (
      <div className="mx-card">
        <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
          {status.unsupportedReason || 'This workspace is not a Git repository.'}
        </div>
      </div>
    );
  }

  const locked = Boolean(status?.busyReason) || busy;

  const renderFileRow = (f: GitFileEntry) => (
    <div
      key={`${f.staged ? 's' : 'u'}-${f.path}`}
      style={{
        display: 'flex',
        alignItems: 'center',
        gap: 6,
        padding: '4px 6px',
        borderRadius: 'var(--mx-r-sm)',
        background: selectedDiff?.path === f.path && selectedDiff.staged === f.staged
          ? 'color-mix(in srgb, var(--mx-accent) 14%, transparent)'
          : 'transparent',
      }}
    >
      <button
        type="button"
        className="mx-btn mx-btn-sm"
        style={{ flex: 1, justifyContent: 'flex-start', padding: '0 4px', height: 24, overflow: 'hidden' }}
        onClick={() => openDiff(f)}
        title={f.path}
      >
        <span
          className="mono"
          style={{
            fontSize: 11,
            fontWeight: 700,
            color: f.status === 'D' ? 'var(--mx-danger)' : f.status === 'A' || f.untracked ? 'var(--mx-success)' : 'var(--mx-warning)',
          }}
        >
          {f.untracked ? '?' : f.status}
        </span>
        <span className="mono" style={{ fontSize: 12, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          {f.path}
        </span>
      </button>

      {onOpenFile && f.status !== 'D' && (
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 22, height: 22 }}
          title={t.gitViewFile}
          aria-label={`${t.gitViewFile} ${f.path}`}
          onClick={() => onOpenFile(f.path, f.path.split(/[\\/]/).pop() || f.path)}
        >
          <Eye size={12} />
        </button>
      )}

      {onOpenInEditor && f.status !== 'D' && (
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 22, height: 22 }}
          title={t.openInEditor}
          aria-label={`${t.openInEditor} ${f.path}`}
          onClick={() => onOpenInEditor(f.path)}
        >
          <ExternalLink size={12} />
        </button>
      )}

      {!f.staged && (
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 22, height: 22 }}
          disabled={locked}
          title="Discard changes"
          aria-label={`Discard changes ${f.path}`}
          onClick={() => setDiscardTarget(f)}
        >
          <RotateCcw size={12} />
        </button>
      )}
      <button
        type="button"
        className="mx-btn mx-btn-icon"
        style={{ width: 22, height: 22 }}
        disabled={locked}
        title={f.staged ? 'Unstage' : 'Stage'}
        aria-label={`${f.staged ? 'Unstage' : 'Stage'} ${f.path}`}
        onClick={() => stageOp({ paths: [f.path], unstage: f.staged })}
      >
        {f.staged ? <Minus size={12} /> : <Plus size={12} />}
      </button>
    </div>
  );

  if (loading && !status) {
    return (
      <div aria-busy="true" aria-label="Loading git status" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div className="mx-card mx-skeleton-card">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <Skeleton circle width={14} height={14} />
            <Skeleton width="68%" height={28} radius={999} />
          </div>
          <Skeleton width="45%" height={11} />
        </div>
        <div className="mx-card mx-skeleton-card">
          <Skeleton width="38%" height={11} />
          <SkeletonLines widths={['88%', '74%', '82%']} height={12} gap={8} />
        </div>
        <div className="mx-card mx-skeleton-card">
          <Skeleton width="32%" height={11} />
          <SkeletonLines widths={['76%', '64%']} height={12} gap={8} />
        </div>
      </div>
    );
  }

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
    const cellCls = [
      'mx-diff-line',
      cell.kind === 'add' ? 'add' : cell.kind === 'del' ? 'del' : '',
      onQuoteToComposer ? 'clickable' : '',
      selected ? 'selected' : '',
    ]
      .filter(Boolean)
      .join(' ');
    const interactiveProps = onQuoteToComposer
      ? {
          role: 'button' as const,
          tabIndex: 0,
          'aria-pressed': selected,
          onClick: (e: React.MouseEvent<HTMLDivElement>) => handleDiffLineClick(idx, e.shiftKey),
          onKeyDown: (e: React.KeyboardEvent<HTMLDivElement>) => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              handleDiffLineClick(idx, e.shiftKey);
            } else if (e.key === 'Escape' && diffSelRange) {
              e.preventDefault();
              e.stopPropagation();
              clearDiffSelection();
            }
          },
        }
      : {};
    return (
      <div
        key={`${rowKey}-${side}`}
        className={cellCls}
        style={{
          display: 'grid',
          gridTemplateColumns: '34px minmax(0, 1fr)',
          gap: 6,
          padding: '0 6px',
          borderRight,
          minWidth: 0,
        }}
        {...interactiveProps}
      >
        <span
          className="tabular"
          style={{
            textAlign: 'right',
            fontSize: 10.5,
            color: 'var(--mx-subtext)',
            opacity: 0.72,
            userSelect: 'none',
          }}
        >
          {cell.lineNo ?? ''}
        </span>
        <span style={{ whiteSpace: 'pre', minWidth: 0 }}>
          {cell.tokens === null
            ? cell.text
            : cell.tokens.map((tok, tidx) => {
                const color = roleColorVar(tok.role);
                return (
                  <span key={tidx} style={color ? { color } : undefined}>
                    {tok.text}
                  </span>
                );
              })}
        </span>
      </div>
    );
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div className="mx-card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0, flex: 1 }}>
            <GitBranch size={14} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
            {branches.length > 0 ? (
              <div style={{ flex: 1, minWidth: 0 }}>
                <ModexSelect
                  compact
                  mono
                  className="mx-select-full"
                  placement="down"
                  disabled={locked}
                  value={status?.branch || ''}
                  options={branches.map((b) => ({
                    value: b.name,
                    label: b.name,
                    description: b.upstream || undefined,
                  }))}
                  ariaLabel={t.gitBranches}
                  onChange={checkoutBranch}
                />
              </div>
            ) : (
              <span className="mono" style={{ fontSize: 12.5 }}>{status?.branch || 'HEAD'}</span>
            )}
          </div>
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            style={{ width: 28, height: 28 }}
            title={t.refresh}
            aria-label={t.refresh}
            onClick={loadGit}
            disabled={loading}
          >
            <RefreshCw size={13} className={loading ? 'mx-spin' : ''} />
          </button>
        </div>

        {(status?.ahead || status?.behind || status?.upstream) && (
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 11.5, color: 'var(--mx-subtext)' }}>
            <span className="mono">{status.upstream || 'local branch'}</span>
            <span className="mono tabular">
              ↑{status.ahead} ↓{status.behind}
            </span>
          </div>
        )}

        {status?.busyReason && (
          <div style={{ fontSize: 11.5, color: 'var(--mx-warning)' }}>{status.busyReason}</div>
        )}
      </div>

      {status && status.stagedFiles.length > 0 && (
        <div className="mx-card">
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
              {t.gitStaged} ({status.stagedFiles.length})
            </span>
            <button type="button" className="mx-btn mx-btn-sm" disabled={locked} onClick={() => stageOp({ all: true, unstage: true })}>
              {t.gitUnstageAll}
            </button>
          </div>
          {status.stagedFiles.map(renderFileRow)}
        </div>
      )}

      {status && status.unstagedFiles.length > 0 && (
        <div className="mx-card">
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
              {t.gitUnstaged} ({status.unstagedFiles.length})
            </span>
            <button type="button" className="mx-btn mx-btn-sm" disabled={locked} onClick={() => stageOp({ all: true, unstage: false })}>
              {t.gitStageAll}
            </button>
          </div>
          {status.unstagedFiles.map(renderFileRow)}
        </div>
      )}

      {status && status.stagedFiles.length === 0 && status.unstagedFiles.length === 0 && (
        <div className="mx-card" style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
          {t.gitCleanTree}
        </div>
      )}

      {loadingDiff && !selectedDiff ? (
        <div className="mx-card mx-skeleton-card" aria-busy="true" aria-label="Loading diff" style={{ padding: 8 }}>
          <Skeleton width="52%" height={11} />
          <div className="mx-diff-box" style={{ padding: 10 }}>
            <SkeletonLines widths={['64%', '92%', '78%', '86%', '70%', '58%']} height={11} gap={7} />
          </div>
        </div>
      ) : selectedDiff && (
        <div className="mx-card" aria-busy={loadingDiff || undefined} style={{ padding: 8 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6, flexWrap: 'wrap', opacity: loadingDiff ? 0.55 : 1, transition: 'opacity 140ms ease' }}>
            <div className="mono" style={{ fontSize: 11.5, color: 'var(--mx-accent)', wordBreak: 'break-all', flex: '1 1 120px', minWidth: 0 }}>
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
                    onClick={() => setDiffViewMode(mode)}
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
              className="mx-diff-box"
              style={{
                opacity: loadingDiff ? 0.55 : 1,
                transition: 'opacity 140ms ease',
                pointerEvents: loadingDiff ? 'none' : undefined,
              }}
              onKeyDown={(e) => {
                if (e.key === 'Escape' && diffSelRange) {
                  e.preventDefault();
                  e.stopPropagation();
                  clearDiffSelection();
                }
              }}
            >
              {diffViewMode === 'unified' ? (
                selectedDiffRows.map((row, i) => {
                  const selected = Boolean(diffSelRange && i >= diffSelRange.start && i <= diffSelRange.end);
                  const lineCls = [
                    'mx-diff-line',
                    row.cls,
                    onQuoteToComposer ? 'clickable' : '',
                    selected ? 'selected' : '',
                  ]
                    .filter(Boolean)
                    .join(' ');
                  const interactiveProps = onQuoteToComposer
                    ? {
                        role: 'button' as const,
                        tabIndex: 0,
                        'aria-pressed': selected,
                        onClick: (e: React.MouseEvent<HTMLDivElement>) => handleDiffLineClick(i, e.shiftKey),
                        onKeyDown: (e: React.KeyboardEvent<HTMLDivElement>) => {
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault();
                            handleDiffLineClick(i, e.shiftKey);
                          } else if (e.key === 'Escape' && diffSelRange) {
                            e.preventDefault();
                            e.stopPropagation();
                            clearDiffSelection();
                          }
                        },
                      }
                    : {};
                  return row.tokens === null ? (
                    <div key={i} className={lineCls} {...interactiveProps}>
                      {row.raw}
                    </div>
                  ) : (
                    <div key={i} className={lineCls} {...interactiveProps}>
                      {row.prefix && <span style={{ opacity: 0.7 }}>{row.prefix}</span>}
                      {row.tokens.map((tok, tidx) => {
                        const color = roleColorVar(tok.role);
                        return (
                          <span key={tidx} style={color ? { color } : undefined}>
                            {tok.text}
                          </span>
                        );
                      })}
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
                      const cls = [
                        'mx-diff-line',
                        row.type === 'hunk' ? 'hunk' : '',
                        onQuoteToComposer ? 'clickable' : '',
                        selected ? 'selected' : '',
                      ]
                        .filter(Boolean)
                        .join(' ');
                      const interactiveProps = onQuoteToComposer
                        ? {
                            role: 'button' as const,
                            tabIndex: 0,
                            'aria-pressed': selected,
                            onClick: (e: React.MouseEvent<HTMLDivElement>) => handleDiffLineClick(idx, e.shiftKey),
                            onKeyDown: (e: React.KeyboardEvent<HTMLDivElement>) => {
                              if (e.key === 'Enter' || e.key === ' ') {
                                e.preventDefault();
                                handleDiffLineClick(idx, e.shiftKey);
                              } else if (e.key === 'Escape' && diffSelRange) {
                                e.preventDefault();
                                e.stopPropagation();
                                clearDiffSelection();
                              }
                            },
                          }
                        : {};
                      return (
                        <div
                          key={`meta-${i}`}
                          className={cls}
                          style={{
                            gridColumn: '1 / -1',
                            color: row.type === 'hunk' ? 'var(--mx-syn-diff-hunk)' : 'var(--mx-subtext)',
                          }}
                          {...interactiveProps}
                        >
                          {row.raw}
                        </div>
                      );
                    }
                    return [
                      renderSplitCell(row.left, 'left', `r-${i}`),
                      renderSplitCell(row.right, 'right', `r-${i}`),
                    ];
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
                    clearDiffSelection();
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
                  onClick={clearDiffSelection}
                >
                  <X size={13} />
                </button>
              </div>
            )}
          </div>
        </div>
      )}

      {status && status.isRepo && (
        <div className="mx-card">
          <textarea
            rows={2}
            className="mx-input"
            style={{ height: 'auto', padding: '7px 10px', resize: 'vertical' }}
            placeholder={t.gitCommitPlaceholder}
            value={commitMsg}
            onChange={(e) => setCommitMsg(e.target.value)}
          />
          <label style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 12, color: 'var(--mx-subtext)', cursor: 'pointer' }}>
            <input type="checkbox" checked={signoff} onChange={(e) => setSignoff(e.target.checked)} />
            <span>{t.gitCommitSignoff}</span>
          </label>
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-primary"
              style={{ flex: '1 1 auto' }}
              disabled={locked || !commitMsg.trim() || status.stagedFiles.length === 0}
              onClick={doCommit}
            >
              <Check size={13} />
              <span>{t.gitCommitBtn}</span>
            </button>
            {commitPromptHandler && (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={locked || status.stagedFiles.length === 0}
                onClick={() => commitPromptHandler(buildAgentCommitPrompt(status.stagedFiles, status.branch))}
              >
                <Sparkles size={13} />
                <span>{t.gitDraftCommitWithAgent}</span>
              </button>
            )}
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              disabled={locked}
              onClick={doPush}
            >
              <Upload size={13} />
              <span>{t.gitPushBtn}</span>
            </button>
          </div>
        </div>
      )}

      {status && status.isRepo && (
        <div className="mx-card">
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
              <Archive size={13} style={{ color: 'var(--mx-accent)' }} />
              <span>{t.gitStashes}</span>
            </span>
            <span className="mx-pill tabular" style={{ height: 20, fontSize: 10.5 }}>
              {stashes.length || status.stashCount}
            </span>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <input
              type="text"
              className="mx-input"
              style={{ height: 30, fontSize: 12 }}
              placeholder={t.gitStashPlaceholder}
              value={stashMsg}
              onChange={(e) => setStashMsg(e.target.value)}
              disabled={locked}
            />
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
              <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 11.5, color: 'var(--mx-subtext)', cursor: 'pointer' }}>
                <input
                  type="checkbox"
                  checked={stashUntracked}
                  onChange={(e) => setStashUntracked(e.target.checked)}
                  disabled={locked}
                />
                <span>{t.gitStashIncludeUntracked}</span>
              </label>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={locked || status.totalFiles === 0}
                onClick={doStashSave}
              >
                <Archive size={12} />
                <span>{t.gitStashBtn}</span>
              </button>
            </div>
          </div>

          {stashes.length === 0 ? (
            <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{t.gitStashEmpty}</div>
          ) : (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 5, borderTop: '1px solid var(--mx-hairline)', paddingTop: 6 }}>
              {stashes.map((s) => (
                <div
                  key={s.ref}
                  className="mx-subcard"
                  style={{
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 4,
                    padding: '6px 8px',
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
                    <span className="mono" style={{ fontSize: 11, color: 'var(--mx-accent)', flexShrink: 0 }}>{s.ref}</span>
                    {s.createdAt && (
                      <span className="mono" style={{ fontSize: 10.5, color: 'var(--mx-subtext)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        {s.createdAt.slice(0, 16).replace('T', ' ')}
                      </span>
                    )}
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--mx-text)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={s.message}>
                    {s.message}
                  </div>
                  <div style={{ display: 'flex', gap: 5 }}>
                    <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={locked} onClick={() => void doStashRestore(s.ref, 'pop')}>
                      <span>{t.gitStashPop}</span>
                    </button>
                    <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={locked} onClick={() => void doStashRestore(s.ref, 'apply')}>
                      <span>{t.gitStashApply}</span>
                    </button>
                    <button
                      type="button"
                      className="mx-btn mx-btn-icon mx-btn-danger"
                      style={{ width: 24, height: 24, marginLeft: 'auto' }}
                      disabled={locked}
                      title={t.gitStashDrop}
                      aria-label={`${t.gitStashDrop} ${s.ref}`}
                      onClick={() => setDropTarget(s)}
                    >
                      <Trash2 size={12} />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      <ConfirmDialog
        open={Boolean(discardTarget)}
        title="Discard changes"
        message={`Discard local changes in "${discardTarget?.path ?? ''}"?`}
        confirmLabel="Discard"
        cancelLabel={t.cancel}
        danger
        busy={busy}
        onConfirm={confirmDiscard}
        onCancel={() => setDiscardTarget(null)}
      />

      <ConfirmDialog
        open={Boolean(dropTarget)}
        title={t.gitStashDrop}
        message={`Drop "${dropTarget?.ref ?? ''}" (${dropTarget?.message ?? ''}) permanently?`}
        confirmLabel={t.gitStashDrop}
        cancelLabel={t.cancel}
        danger
        busy={busy}
        onConfirm={() => void confirmDropStash()}
        onCancel={() => setDropTarget(null)}
      />
    </div>
  );
}
