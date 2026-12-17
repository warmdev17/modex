import { useCallback, useEffect, useState } from 'react';
import {
  Check,
  GitBranch,
  Minus,
  Plus,
  RefreshCw,
  RotateCcw,
  Upload,
} from 'lucide-react';
import { ConfirmDialog } from './ConfirmDialog';
import { ModexSelect } from './ModexSelect';
import type { Dict } from '../i18n/strings';
import { parseGitBranches, parseGitStatus } from '../lib/parsers';
import type { GitBranch as GitBranchItem, GitFileEntry, GitStatus } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface GitPanelProps {
  t: Dict;
  client: ModexWSClient | null;
  activeThreadId: string;
  workspace: string;
  onToast: (msg: string, isError?: boolean) => void;
}

export function GitPanel({ t, client, activeThreadId, workspace, onToast }: GitPanelProps) {
  const [status, setStatus] = useState<GitStatus | null>(null);
  const [branches, setBranches] = useState<GitBranchItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [selectedDiff, setSelectedDiff] = useState<{ path: string; staged: boolean; text: string } | null>(null);
  const [commitMsg, setCommitMsg] = useState('');
  const [signoff, setSignoff] = useState(true);
  const [discardTarget, setDiscardTarget] = useState<GitFileEntry | null>(null);
  const [busy, setBusy] = useState(false);

  const loadGit = useCallback(async () => {
    if (!client || !workspace || !activeThreadId) return;
    setLoading(true);
    try {
      const base: Record<string, unknown> = { workspace, thread_id: activeThreadId };
      const stRaw = await client.call('git/status', base);
      const st = parseGitStatus(stRaw);
      setStatus(st);
      if (st.isRepo) {
        const brRaw = await client.call('git/branches', base).catch(() => null);
        if (brRaw) setBranches(parseGitBranches(brRaw));
      } else {
        setBranches([]);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Git status failed', true);
    } finally {
      setLoading(false);
    }
  }, [activeThreadId, client, onToast, workspace]);

  useEffect(() => {
    setSelectedDiff(null);
    void loadGit();
  }, [loadGit]);

  const baseParams = (): Record<string, unknown> => ({
    workspace,
    thread_id: activeThreadId,
  });

  const openDiff = async (f: GitFileEntry) => {
    if (!client) return;
    try {
      const res = await client.call<Record<string, unknown>>('git/diff', {
        ...baseParams(),
        path: f.path,
        staged: f.staged,
      });
      setSelectedDiff({
        path: f.path,
        staged: f.staged,
        text: String(res.diff ?? '') || (res.binary ? '(binary file)' : '(empty diff)'),
      });
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Diff failed', true);
    }
  };

  const stageOp = async (opts: { paths?: string[]; all?: boolean; unstage?: boolean }) => {
    if (!client) return;
    setBusy(true);
    try {
      await client.call('git/stage', { ...baseParams(), ...opts });
      await loadGit();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Stage failed', true);
    } finally {
      setBusy(false);
    }
  };

  const confirmDiscard = async () => {
    if (!client || !discardTarget) return;
    setBusy(true);
    try {
      await client.call('git/discard', {
        ...baseParams(),
        path: discardTarget.path,
        untracked: Boolean(discardTarget.untracked),
        confirm: true,
      });
      if (selectedDiff?.path === discardTarget.path) setSelectedDiff(null);
      setDiscardTarget(null);
      await loadGit();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Discard failed', true);
    } finally {
      setBusy(false);
    }
  };

  const doCommit = async () => {
    if (!client || !commitMsg.trim()) return;
    setBusy(true);
    try {
      await client.call('git/commit', {
        ...baseParams(),
        message: commitMsg.trim(),
        signoff,
      });
      setCommitMsg('');
      setSelectedDiff(null);
      await loadGit();
      onToast('Committed');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Commit failed', true);
    } finally {
      setBusy(false);
    }
  };

  const doPush = async () => {
    if (!client) return;
    setBusy(true);
    try {
      await client.call('git/push', { ...baseParams(), set_upstream: !status?.upstream });
      await loadGit();
      onToast('Pushed to remote');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Push failed', true);
    } finally {
      setBusy(false);
    }
  };

  const checkoutBranch = async (branchName: string) => {
    if (!client || !branchName || branchName === status?.branch) return;
    setBusy(true);
    try {
      await client.call('git/checkout', { ...baseParams(), branch: branchName });
      setSelectedDiff(null);
      await loadGit();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Checkout failed', true);
    } finally {
      setBusy(false);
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
    return <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>Open a workspace to inspect Git changes.</div>;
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
        borderRadius: 7,
        background: selectedDiff?.path === f.path && selectedDiff.staged === f.staged ? 'var(--mx-surface)' : 'transparent',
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

      {!f.staged && (
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 22, height: 22 }}
          disabled={locked}
          title="Discard changes"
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
        onClick={() => stageOp({ paths: [f.path], unstage: f.staged })}
      >
        {f.staged ? <Minus size={12} /> : <Plus size={12} />}
      </button>
    </div>
  );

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
          <button type="button" className="mx-btn mx-btn-icon" style={{ width: 28, height: 28 }} onClick={loadGit} disabled={loading}>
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

      {selectedDiff && (
        <div className="mx-card" style={{ padding: 8 }}>
          <div className="mono" style={{ fontSize: 11.5, color: 'var(--mx-accent)', wordBreak: 'break-all' }}>
            {selectedDiff.path}
          </div>
          <div className="mx-diff-box">
            {selectedDiff.text.split('\n').map((line, i) => {
              const cls = line.startsWith('+') && !line.startsWith('+++')
                ? 'add'
                : line.startsWith('-') && !line.startsWith('---')
                  ? 'del'
                  : line.startsWith('@@')
                    ? 'hunk'
                    : '';
              return (
                <div key={i} className={`mx-diff-line ${cls}`}>
                  {line}
                </div>
              );
            })}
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
          <div style={{ display: 'flex', gap: 6 }}>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-primary"
              style={{ flex: 1 }}
              disabled={locked || !commitMsg.trim() || status.stagedFiles.length === 0}
              onClick={doCommit}
            >
              <Check size={13} />
              <span>{t.gitCommitBtn}</span>
            </button>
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
    </div>
  );
}
