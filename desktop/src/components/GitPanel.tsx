import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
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
} from 'lucide-react';
import { ConfirmDialog } from './ConfirmDialog';
import {
  GitDiffBody,
  buildAgentCommitPrompt,
  findHunkLineIndices,
  isEditableKeyboardTarget,
  stepHunkIndex,
} from './GitDiffBody';
import { ModexSelect } from './ModexSelect';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { parseGitBranches, parseGitStashes, parseGitStatus } from '../lib/parsers';
import type { GitBranch as GitBranchItem, GitFileEntry, GitStashEntry, GitStatus } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface SelectedDiffState {
  path: string;
  staged: boolean;
  text: string;
  untracked?: boolean;
  binary?: boolean;
  truncated?: boolean;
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
  const [selectedDiff, setSelectedDiff] = useState<SelectedDiffState | null>(null);
  const [diffViewMode, setDiffViewMode] = useState<'unified' | 'split'>('unified');
  const [diffSelAnchor, setDiffSelAnchor] = useState<number | null>(null);
  const [diffSelRange, setDiffSelRange] = useState<{ start: number; end: number } | null>(null);
  const [activeHunkIndex, setActiveHunkIndex] = useState<number | null>(null);
  const [commitMsg, setCommitMsg] = useState('');
  const [signoff, setSignoff] = useState(true);
  const [stashMsg, setStashMsg] = useState('');
  const [stashUntracked, setStashUntracked] = useState(true);
  const [discardTarget, setDiscardTarget] = useState<GitFileEntry | null>(null);
  const [dropTarget, setDropTarget] = useState<GitStashEntry | null>(null);
  const [busy, setBusy] = useState(false);
  const [hunkBusy, setHunkBusy] = useState(false);
  const loadGenRef = useRef(0);
  const diffGenRef = useRef(0);
  const opGenRef = useRef(0);
  const mountedRef = useRef(true);
  const scopeRef = useRef({ threadId: activeThreadId, workspace });
  scopeRef.current = { threadId: activeThreadId, workspace };
  const selectedDiffRef = useRef(selectedDiff);
  selectedDiffRef.current = selectedDiff;

  const commitPromptHandler = onAskAgentCommit ?? onQuoteToComposer;

  const allFiles = useMemo(() => {
    if (!status) return [];
    return [...status.stagedFiles, ...status.unstagedFiles];
  }, [status]);

  const hunkCount = useMemo(() => {
    if (!selectedDiff) return 0;
    return findHunkLineIndices(selectedDiff.text).length;
  }, [selectedDiff]);

  const selectedDiffStaged = Boolean(selectedDiff?.staged);
  const selectedDiffUntracked = Boolean(
    selectedDiff &&
      (selectedDiff.untracked ||
        (!selectedDiff.staged &&
          status?.unstagedFiles.some((f) => f.path === selectedDiff.path && f.untracked))),
  );
  const selectedDiffDeleted = Boolean(
    selectedDiff &&
      status &&
      (selectedDiff.staged ? status.stagedFiles : status.unstagedFiles).some(
        (f) => f.path === selectedDiff.path && f.status === 'D',
      ),
  );
  const canShowHunkActions = Boolean(
    selectedDiff &&
      client &&
      !selectedDiffUntracked &&
      !selectedDiff.binary &&
      !selectedDiff.truncated &&
      !status?.busyReason,
  );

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

  const replaceSelectedDiff = useCallback((next: SelectedDiffState | null) => {
    setSelectedDiff(next);
    setDiffSelAnchor(null);
    setDiffSelRange(null);
    setActiveHunkIndex(null);
  }, []);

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
    setHunkBusy(false);
    setLoading(Boolean(client && workspace && activeThreadId));
    setLoadingDiff(false);
    replaceSelectedDiff(null);
    setDiscardTarget(null);
    setDropTarget(null);
    void loadGit();
    return () => {
      loadGenRef.current++;
      opGenRef.current++;
    };
  }, [activeThreadId, client, loadGit, replaceSelectedDiff, workspace]);

  const baseParams = (): Record<string, unknown> => ({
    workspace,
    thread_id: activeThreadId,
  });

  const openDiff = useCallback(
    async (f: { path: string; staged: boolean }, opts?: { clearIfEmpty?: boolean }) => {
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
        const rawDiff = String(res.diff ?? '');
        const binary = Boolean(res.binary);
        const untracked = Boolean(res.untracked);
        const truncated = Boolean(res.truncated);
        if (opts?.clearIfEmpty && !binary && !rawDiff.trim()) {
          replaceSelectedDiff(null);
          return;
        }
        replaceSelectedDiff({
          path: f.path,
          staged: f.staged,
          text: rawDiff || (binary ? '(binary file)' : '(empty diff)'),
          untracked,
          binary,
          truncated,
        });
      } catch (err) {
        if (dGen === diffGenRef.current && sameScope(reqTid, reqWs)) {
          onToast(err instanceof Error ? err.message : 'Diff failed', true);
        }
      } finally {
        if (dGen === diffGenRef.current && sameScope(reqTid, reqWs)) setLoadingDiff(false);
      }
    },
    [activeThreadId, client, onToast, replaceSelectedDiff, workspace],
  );

  const handlePanelKeyDown = useCallback(
    (e: KeyboardEvent<HTMLDivElement>) => {
      if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
      if (isEditableKeyboardTarget(e.target)) return;

      if (e.key === 'j' || e.key === 'k') {
        if (allFiles.length === 0) return;
        e.preventDefault();
        const curIdx = selectedDiff
          ? allFiles.findIndex((f) => f.path === selectedDiff.path && f.staged === selectedDiff.staged)
          : -1;
        const nextIdx =
          e.key === 'j'
            ? curIdx < 0
              ? 0
              : Math.min(allFiles.length - 1, curIdx + 1)
            : curIdx < 0
              ? allFiles.length - 1
              : Math.max(0, curIdx - 1);
        const target = allFiles[nextIdx];
        if (target) {
          void openDiff(target);
        }
        return;
      }

      if (e.key === ']' || e.key === '[') {
        if (hunkCount === 0) return;
        e.preventDefault();
        setActiveHunkIndex((cur) => stepHunkIndex(hunkCount, cur, e.key === ']' ? 1 : -1));
      }
    },
    [allFiles, hunkCount, openDiff, selectedDiff],
  );

  const runGitOp = async (
    op: () => Promise<void>,
    errLabel: string,
    after?: () => void,
    toastMsg?: string,
  ) => {
    if (!client) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await op();
      if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
      after?.();
      await loadGit();
      if (toastMsg && opGen === opGenRef.current && sameScope(reqTid, reqWs)) {
        onToast(toastMsg);
      }
    } catch (err) {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) {
        onToast(err instanceof Error ? err.message : errLabel, true);
      }
    } finally {
      if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) setBusy(false);
    }
  };

  const stageOp = (opts: { paths?: string[]; all?: boolean; unstage?: boolean }) =>
    runGitOp(() => client!.call('git/stage', { ...baseParams(), ...opts }).then(() => undefined), 'Stage failed');

  const runHunkOp = useCallback(
    async (
      method: 'git/stage_hunk' | 'git/discard_hunk',
      hunkIndex: number,
      extraParams: Record<string, unknown>,
      errLabel: string,
    ) => {
      const current = selectedDiffRef.current;
      if (!client || !current || busy || status?.busyReason) return;
      const isUntracked = Boolean(
        current.untracked ||
          (!current.staged && status?.unstagedFiles.some((f) => f.path === current.path && f.untracked)),
      );
      if (isUntracked || current.binary || current.truncated) return;
      const reqTid = activeThreadId;
      const reqWs = workspace;
      const reqPath = current.path;
      const reqStaged = current.staged;
      const opGen = ++opGenRef.current;
      setBusy(true);
      setHunkBusy(true);
      try {
        const res = await client.call<unknown>(method, {
          thread_id: reqTid,
          workspace: reqWs,
          path: reqPath,
          hunk_index: hunkIndex,
          ...extraParams,
        });
        if (opGen !== opGenRef.current || !sameScope(reqTid, reqWs)) return;
        if (res && typeof res === 'object' && !Array.isArray(res) && 'is_repo' in (res as Record<string, unknown>)) {
          setStatus(parseGitStatus(res));
        }
        if (
          selectedDiffRef.current?.path === reqPath &&
          selectedDiffRef.current?.staged === reqStaged
        ) {
          await openDiff({ path: reqPath, staged: reqStaged }, { clearIfEmpty: true });
        }
      } catch (err) {
        if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) {
          const msg = err instanceof Error ? err.message : errLabel;
          const isLegacy = /unsupported modex command/i.test(msg);
          onToast(isLegacy ? t.gitHunkUnsupported : msg, true);
          if (!isLegacy) {
            await loadGit();
            if (
              opGen === opGenRef.current &&
              sameScope(reqTid, reqWs) &&
              selectedDiffRef.current?.path === reqPath &&
              selectedDiffRef.current?.staged === reqStaged
            ) {
              await openDiff({ path: reqPath, staged: reqStaged }, { clearIfEmpty: true });
            }
          }
        }
      } finally {
        if (opGen === opGenRef.current && sameScope(reqTid, reqWs)) {
          setBusy(false);
          setHunkBusy(false);
        }
      }
    },
    [activeThreadId, busy, client, loadGit, onToast, openDiff, status?.busyReason, status?.unstagedFiles, t.gitHunkUnsupported, workspace],
  );

  const handleStageHunk = useCallback(
    (hunkIndex: number) => {
      const current = selectedDiffRef.current;
      if (!current) return;
      void runHunkOp(
        'git/stage_hunk',
        hunkIndex,
        { unstage: current.staged },
        current.staged ? 'Unstage hunk failed' : 'Stage hunk failed',
      );
    },
    [runHunkOp],
  );

  const handleDiscardHunk = useCallback(
    (hunkIndex: number) => {
      const current = selectedDiffRef.current;
      if (!current || current.staged) return;
      void runHunkOp('git/discard_hunk', hunkIndex, { confirm: true }, 'Discard hunk failed');
    },
    [runHunkOp],
  );

  const confirmDiscard = () => {
    if (!discardTarget) return;
    const targetPath = discardTarget.path;
    const untracked = Boolean(discardTarget.untracked);
    return runGitOp(
      () =>
        client!
          .call('git/discard', { ...baseParams(), path: targetPath, untracked, confirm: true })
          .then(() => undefined),
      'Discard failed',
      () => {
        if (selectedDiff?.path === targetPath) replaceSelectedDiff(null);
        setDiscardTarget(null);
      },
    );
  };

  const doCommit = () => {
    if (!commitMsg.trim()) return;
    return runGitOp(
      () =>
        client!
          .call('git/commit', { ...baseParams(), message: commitMsg.trim(), signoff })
          .then(() => undefined),
      'Commit failed',
      () => {
        setCommitMsg('');
        replaceSelectedDiff(null);
      },
      'Committed',
    );
  };

  const doPush = () =>
    runGitOp(
      () => client!.call('git/push', { ...baseParams(), set_upstream: !status?.upstream }).then(() => undefined),
      'Push failed',
      undefined,
      'Pushed to remote',
    );

  const checkoutBranch = (branchName: string) => {
    if (!branchName || branchName === status?.branch) return;
    return runGitOp(
      () => client!.call('git/checkout', { ...baseParams(), branch: branchName }).then(() => undefined),
      'Checkout failed',
      () => replaceSelectedDiff(null),
    );
  };

  const doStashSave = () =>
    runGitOp(
      () =>
        client!
          .call('git/stash', {
            ...baseParams(),
            action: 'save',
            message: stashMsg.trim(),
            include_untracked: stashUntracked,
          })
          .then(() => undefined),
      'Stash failed',
      () => {
        setStashMsg('');
        replaceSelectedDiff(null);
      },
      'Saved stash',
    );

  const doStashRestore = (ref: string, action: 'pop' | 'apply') => {
    if (!ref) return;
    return runGitOp(
      () => client!.call('git/stash', { ...baseParams(), action, ref }).then(() => undefined),
      `Stash ${action} failed`,
      () => replaceSelectedDiff(null),
      action === 'pop' ? `Popped ${ref}` : `Applied ${ref}`,
    );
  };

  const confirmDropStash = () => {
    if (!dropTarget) return;
    const dropped = dropTarget.ref;
    return runGitOp(
      () => client!.call('git/stash', { ...baseParams(), action: 'drop', ref: dropped, confirm: true }).then(() => undefined),
      'Drop stash failed',
      () => setDropTarget(null),
      `Dropped ${dropped}`,
    );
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
        background:
          selectedDiff?.path === f.path && selectedDiff.staged === f.staged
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

  return (
    <div
      data-testid="mx-git-panel"
      tabIndex={-1}
      onKeyDown={handlePanelKeyDown}
      style={{ display: 'flex', flexDirection: 'column', gap: 10, outline: 'none' }}
    >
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

      <GitDiffBody
        t={t}
        selectedDiff={selectedDiff}
        loadingDiff={loadingDiff}
        diffViewMode={diffViewMode}
        onChangeDiffViewMode={setDiffViewMode}
        selectedDiffDeleted={selectedDiffDeleted}
        activeHunkIndex={activeHunkIndex}
        diffSelRange={diffSelRange}
        onDiffLineClick={handleDiffLineClick}
        onClearDiffSelection={clearDiffSelection}
        onOpenFile={onOpenFile}
        onOpenInEditor={onOpenInEditor}
        onQuoteToComposer={onQuoteToComposer}
        onStageHunk={canShowHunkActions ? handleStageHunk : undefined}
        onDiscardHunk={canShowHunkActions && !selectedDiffStaged ? handleDiscardHunk : undefined}
        hunkBusy={hunkBusy || locked}
      />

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
            <input type="checkbox" className="mx-checkbox" checked={signoff} onChange={(e) => setSignoff(e.target.checked)} />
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
            <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={locked} onClick={doPush}>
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
                  className="mx-checkbox"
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
                <div key={s.ref} className="mx-subcard" style={{ display: 'flex', flexDirection: 'column', gap: 4, padding: '6px 8px' }}>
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
