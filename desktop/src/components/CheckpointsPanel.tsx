import { useCallback, useEffect, useRef, useState } from 'react';
import { Eye, History, RefreshCw, RotateCcw } from 'lucide-react';
import { ConfirmDialog } from './ConfirmDialog';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { parseCheckpointPreview, parseCheckpointsList } from '../lib/parsers';
import type { CheckpointItem, CheckpointPreview } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export function formatCheckpointShortId(id: string): string {
  if (!id) return '';
  if (id.length <= 12) return id;
  if (id.startsWith('chk_')) return `chk_…${id.slice(-6)}`;
  return `…${id.slice(-8)}`;
}

interface CheckpointsPanelProps {
  t: Dict;
  client: ModexWSClient | null;
  activeThreadId: string;
  workspace: string;
  onToast: (msg: string, isError?: boolean) => void;
}

export function CheckpointsPanel({ t, client, activeThreadId, workspace, onToast }: CheckpointsPanelProps) {
  const [items, setItems] = useState<CheckpointItem[]>([]);
  const [currentId, setCurrentId] = useState('');
  const [reason, setReason] = useState('');
  const [loading, setLoading] = useState(Boolean(client && activeThreadId));
  const [loadingPreview, setLoadingPreview] = useState(false);
  const [preview, setPreview] = useState<CheckpointPreview | null>(null);
  const [restoreTarget, setRestoreTarget] = useState<CheckpointItem | null>(null);
  const [busy, setBusy] = useState(false);
  const mountedRef = useRef(true);
  const loadGenRef = useRef(0);
  const scopeRef = useRef({ threadId: activeThreadId, workspace });
  scopeRef.current = { threadId: activeThreadId, workspace };

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      loadGenRef.current++;
    };
  }, []);

  const sameScope = (tid: string, ws: string) =>
    mountedRef.current && scopeRef.current.threadId === tid && scopeRef.current.workspace === ws;

  const loadList = useCallback(async () => {
    if (!client || !activeThreadId) {
      setLoading(false);
      return;
    }
    const gen = ++loadGenRef.current;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    setLoading(true);
    setReason('');
    try {
      const res = await client.call<Record<string, unknown>>('checkpoints/list', {
        thread_id: reqTid,
        workspace: reqWs,
        limit: 30,
      });
      if (gen !== loadGenRef.current || !sameScope(reqTid, reqWs)) return;
      setItems(parseCheckpointsList(res));
      setCurrentId(typeof res.current_checkpoint_id === 'string' ? res.current_checkpoint_id : '');
      if (typeof res.unsupported_reason === 'string' && res.unsupported_reason) {
        setReason(res.unsupported_reason);
      }
    } catch (err) {
      if (gen !== loadGenRef.current || !sameScope(reqTid, reqWs)) return;
      onToast(err instanceof Error ? err.message : 'Checkpoints load failed', true);
    } finally {
      if (gen === loadGenRef.current && sameScope(reqTid, reqWs)) setLoading(false);
    }
  }, [activeThreadId, client, onToast, workspace]);

  useEffect(() => {
    setPreview(null);
    setLoadingPreview(false);
    setItems([]);
    setCurrentId('');
    setReason('');
    setRestoreTarget(null);
    void loadList();
    return () => {
      loadGenRef.current++;
    };
  }, [loadList]);

  const doPreview = async (cp: CheckpointItem) => {
    if (!client || !activeThreadId) return;
    const reqTid = activeThreadId;
    const reqWs = workspace;
    setBusy(true);
    setLoadingPreview(true);
    try {
      const raw = await client.call('checkpoints/preview', {
        thread_id: reqTid,
        workspace: reqWs,
        checkpoint_id: cp.id,
      });
      if (!sameScope(reqTid, reqWs)) return;
      setPreview(parseCheckpointPreview(raw));
    } catch (err) {
      if (sameScope(reqTid, reqWs)) {
        onToast(err instanceof Error ? err.message : 'Preview failed', true);
      }
    } finally {
      if (sameScope(reqTid, reqWs)) {
        setBusy(false);
        setLoadingPreview(false);
      }
    }
  };

  const confirmRestore = async () => {
    if (!client || !activeThreadId || !restoreTarget) return;
    setBusy(true);
    try {
      await client.call('checkpoints/restore', {
        thread_id: activeThreadId,
        workspace,
        checkpoint_id: restoreTarget.id,
      });
      setRestoreTarget(null);
      setPreview(null);
      onToast('Checkpoint restored cleanly');
      await loadList();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Restore failed', true);
    } finally {
      setBusy(false);
    }
  };

  if (!activeThreadId) {
    return <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.checkpointsNoSession}</div>;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
          <History size={13} />
          <span>{t.checkpointsTitle}</span>
        </span>
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 26, height: 26 }}
          title={t.refresh}
          aria-label={t.refresh}
          onClick={loadList}
          disabled={loading}
        >
          <RefreshCw size={12} className={loading ? 'mx-spin' : ''} />
        </button>
      </div>

      {reason && <div className="mx-card" style={{ fontSize: 12, color: 'var(--mx-warning)' }}>{reason}</div>}

      {loadingPreview ? (
        <div className="mx-card mx-skeleton-card" aria-busy="true" aria-label="Loading restore preview" style={{ borderColor: 'var(--mx-accent)' }}>
          <Skeleton width="42%" height={12} />
          <Skeleton width="36%" height={11} />
          <SkeletonLines widths={['78%', '64%', '84%']} height={11} gap={6} />
        </div>
      ) : preview && (
        <div className="mx-card" style={{ borderColor: 'var(--mx-accent)' }}>
          <div style={{ fontSize: 12, fontWeight: 600 }}>{t.restorePreviewTitle}</div>
          <div className="mono tabular" style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
            +{preview.filesAdded} · ~{preview.filesModified} · -{preview.filesDeleted}
          </div>
          {preview.busyReason && <div style={{ fontSize: 11.5, color: 'var(--mx-warning)' }}>{preview.busyReason}</div>}
          <div style={{ maxHeight: 140, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 3 }}>
            {preview.paths.map((p) => (
              <div key={p.path} className="mono" style={{ fontSize: 11.5 }}>
                <span style={{ color: 'var(--mx-accent)' }}>{p.status}</span> {p.path}
              </div>
            ))}
          </div>
        </div>
      )}

      {loading && items.length === 0 ? (
        <div aria-busy="true" aria-label="Loading checkpoints" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          {[0, 1].map((i) => (
            <div key={i} className="mx-card mx-skeleton-card">
              <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                <Skeleton width="58%" height={13} />
                <Skeleton width={48} height={11} />
              </div>
              <SkeletonLines widths={['44%', '82%']} height={11} gap={7} />
            </div>
          ))}
        </div>
      ) : items.length === 0 ? (
        <div className="mx-card" style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.checkpointsEmpty}</div>
      ) : (
        items.map((cp) => (
          <div key={cp.id} className="mx-card" style={{ borderColor: cp.id === currentId ? 'var(--mx-accent)' : undefined }}>
            <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 8 }}>
              <strong style={{ fontSize: 12.5, flex: 1, minWidth: 0 }}>{cp.summary || cp.kind || 'Checkpoint'}</strong>
              <span
                className="mono"
                style={{ fontSize: 11, color: 'var(--mx-subtext)', whiteSpace: 'nowrap', flexShrink: 0 }}
                title={cp.id}
              >
                {formatCheckpointShortId(cp.id)}
              </span>
            </div>
            <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
              {cp.createdAt ? new Date(cp.createdAt).toLocaleString() : ''}
            </div>
            <div style={{ display: 'flex', gap: 6 }}>
              <button
                type="button"
                className="mx-btn mx-btn-icon mx-btn-outlined"
                style={{ width: 28, height: 28 }}
                disabled={busy}
                title={t.previewRestore}
                aria-label={t.previewRestore}
                onClick={() => doPreview(cp)}
              >
                <Eye size={13} />
              </button>
              <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={busy} onClick={() => setRestoreTarget(cp)}>
                <RotateCcw size={12} />
                <span>{t.restoreBtn}</span>
              </button>
            </div>
          </div>
        ))
      )}

      <ConfirmDialog
        open={Boolean(restoreTarget)}
        title={t.restoreConfirmTitle}
        message={t.restoreConfirmMsg.replace('{name}', restoreTarget?.summary || restoreTarget?.id || '')}
        confirmLabel={t.restoreBtn}
        cancelLabel={t.cancel}
        busy={busy}
        onConfirm={confirmRestore}
        onCancel={() => setRestoreTarget(null)}
      />
    </div>
  );
}
