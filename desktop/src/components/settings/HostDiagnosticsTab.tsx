import { useCallback, useEffect, useState } from 'react';
import { Download, HardDrive, ShieldCheck } from 'lucide-react';
import { ConfirmDialog } from '../ConfirmDialog';
import { Skeleton, SkeletonLines } from '../Skeleton';
import { ChatGlyph } from '../icons/ChatGlyph';
import type { Dict } from '../../i18n/strings';
import { parseHostUpdateApplyResult, parseHostUpdateCheck } from '../../lib/parsers';
import type { HostUpdateApplyResult, HostUpdateCheck } from '../../lib/types';
import type { ModexWSClient } from '../../lib/wsClient';
import {
  fmtBytes,
  type CleanupReport,
  type DoctorReport,
  type StorageStatusReport,
} from './SettingsControls';

interface HostDiagnosticsTabProps {
  t: Dict;
  open: boolean;
  active: boolean;
  client: ModexWSClient | null;
  onSubDialogOpenChange: (open: boolean) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function HostDiagnosticsTab({
  t,
  open,
  active,
  client,
  onSubDialogOpenChange,
  onToast,
}: HostDiagnosticsTabProps) {
  const [doctor, setDoctor] = useState<DoctorReport | null>(null);
  const [loadingDoctor, setLoadingDoctor] = useState(false);
  const [storage, setStorage] = useState<StorageStatusReport | null>(null);
  const [loadingStorage, setLoadingStorage] = useState(false);
  const [cleanupPreview, setCleanupPreview] = useState<CleanupReport | null>(null);
  const [confirmCleanup, setConfirmCleanup] = useState(false);
  const [cleaning, setCleaning] = useState(false);
  const [updateInfo, setUpdateInfo] = useState<HostUpdateCheck | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [confirmUpdateApply, setConfirmUpdateApply] = useState(false);
  const [applyingUpdate, setApplyingUpdate] = useState(false);
  const [applyResult, setApplyResult] = useState<HostUpdateApplyResult | null>(null);

  useEffect(() => {
    if (!open) {
      setConfirmCleanup(false);
      setConfirmUpdateApply(false);
    }
  }, [open]);

  useEffect(() => {
    onSubDialogOpenChange(confirmCleanup || confirmUpdateApply);
    return () => onSubDialogOpenChange(false);
  }, [confirmCleanup, confirmUpdateApply, onSubDialogOpenChange]);

  const loadStorage = useCallback(async () => {
    if (!client) return;
    setLoadingStorage(true);
    try {
      const res = await client.call<StorageStatusReport>('storage/status', {});
      setStorage(res);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed loading host storage status', true);
    } finally {
      setLoadingStorage(false);
    }
  }, [client, onToast]);

  useEffect(() => {
    if (open && active && !storage) {
      void loadStorage();
    }
  }, [active, loadStorage, open, storage]);

  const runDoctor = async () => {
    if (!client) return;
    setLoadingDoctor(true);
    try {
      const rep = await client.call<DoctorReport>('host/doctor', {});
      setDoctor(rep);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Host doctor failed', true);
    } finally {
      setLoadingDoctor(false);
    }
  };

  const runCleanup = async (dryRun: boolean) => {
    if (!client) return;
    setCleaning(true);
    try {
      const params = dryRun
        ? { dry_run: true, prune_orphan_checkpoints: true }
        : { dry_run: false, prune_orphan_checkpoints: true, run_checkpoint_gc: true };
      const res = await client.call<CleanupReport>('storage/cleanup', params);
      setCleanupPreview(res);
      if (!dryRun) {
        setConfirmCleanup(false);
        await loadStorage();
        onToast(`Freed ${fmtBytes(res.total_bytes_freed)}`);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Storage cleanup failed', true);
    } finally {
      setCleaning(false);
    }
  };

  const checkUpdates = async () => {
    if (!client) return;
    setCheckingUpdate(true);
    setApplyResult(null);
    try {
      const res = await client.call('host/update/check', {});
      setUpdateInfo(parseHostUpdateCheck(res));
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Update check failed', true);
    } finally {
      setCheckingUpdate(false);
    }
  };

  const applyHostUpdate = async () => {
    if (!client || !updateInfo || applyingUpdate) return;
    setApplyingUpdate(true);
    try {
      const params: Record<string, unknown> = { reload: true };
      if (updateInfo.latestVersion) params.version = updateInfo.latestVersion;
      const raw = await client.call('host/update/apply', params, 130_000);
      const res = parseHostUpdateApplyResult(raw);
      setApplyResult(res);
      setConfirmUpdateApply(false);
      onToast(res.reloadNote || (res.updated ? `Updated host to ${res.targetVersion}` : 'Host is already up to date'));
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Host update apply failed', true);
    } finally {
      setApplyingUpdate(false);
    }
  };

  return (
    <>
      <div className="mx-card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
            <ShieldCheck size={15} style={{ color: 'var(--mx-accent)' }} />
            <span>{t.hostDiagnostics}</span>
          </span>
          <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" disabled={loadingDoctor || !client} onClick={runDoctor}>
            <ChatGlyph name="activity" size={13} className={loadingDoctor ? 'mx-spin' : ''} />
            <span>{t.runDoctor}</span>
          </button>
        </div>

        {doctor ? (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <div className="mono tabular" style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
              {doctor.os}/{doctor.arch} · CLI {doctor.modex_version}
              {doctor.host_version ? ` · Host ${doctor.host_version}` : ''} · {doctor.summary.passed} pass /{' '}
              {doctor.summary.warnings} warn / {doctor.summary.failed} fail · {doctor.summary.ready_agents}/
              {doctor.summary.total_agents} agents ready
            </div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4, maxHeight: 170, overflowY: 'auto' }}>
              {doctor.agents.map((ag) => (
                <div key={ag.id} style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, padding: '3px 0' }}>
                  <span>
                    <span className={`mx-dot ${ag.ready ? 'ok' : 'err'}`} style={{ display: 'inline-block', marginRight: 6 }} />
                    <strong>{ag.label}</strong> {ag.version ? <span className="mono" style={{ color: 'var(--mx-subtext)' }}>({ag.version})</span> : null}
                  </span>
                  <span style={{ color: 'var(--mx-subtext)' }}>{ag.ready ? ag.auth_summary || t.ready : ag.reason || t.unavailable}</span>
                </div>
              ))}
              {doctor.checks.map((ck) => (
                <div key={ck.id} style={{ fontSize: 12, color: ck.status === 'fail' ? 'var(--mx-danger)' : ck.status === 'warn' ? 'var(--mx-warning)' : 'var(--mx-subtext)' }}>
                  <strong>[{ck.status}]</strong> {ck.name}: {ck.summary}
                </div>
              ))}
            </div>
          </div>
        ) : loadingDoctor ? (
          <div className="mx-skeleton-card" aria-busy="true" aria-label="Loading host diagnostics" style={{ display: 'flex', flexDirection: 'column', gap: 9, paddingTop: 2 }}>
            <Skeleton width="72%" height={12} />
            {[88, 76, 82, 68].map((w, idx) => (
              <div key={idx} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
                <Skeleton width={`${w * 0.45}%`} height={11} />
                <Skeleton width={92} height={11} />
              </div>
            ))}
          </div>
        ) : (
          <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
            Run diagnostics to inspect CLI, host, and agent readiness.
          </div>
        )}
      </div>

      <div className="mx-card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
            <HardDrive size={15} style={{ color: 'var(--mx-accent)' }} />
            <span>{t.hostStorage}</span>
          </span>
          <div style={{ display: 'flex', gap: 6 }}>
            <button type="button" className="mx-btn mx-btn-icon" style={{ width: 28, height: 28 }} onClick={loadStorage} disabled={loadingStorage}>
              <ChatGlyph name="refresh" size={12} className={loadingStorage ? 'mx-spin' : ''} />
            </button>
            <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={cleaning || !client} onClick={() => runCleanup(true)}>
              {t.pruneStorage}
            </button>
            <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" disabled={cleaning || !client} onClick={() => setConfirmCleanup(true)}>
              <ChatGlyph name="delete" size={12} />
              <span>{t.applyCleanup}</span>
            </button>
          </div>
        </div>

        {storage ? (
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(140px, 1fr))', gap: 8, fontSize: 12, minHeight: 40 }}>
            <div>
              <div style={{ color: 'var(--mx-subtext)' }}>Total State</div>
              <strong className="mono tabular">{fmtBytes(storage.total_bytes)}</strong>
            </div>
            <div>
              <div style={{ color: 'var(--mx-subtext)' }}>Attachments ({storage.attachments.count})</div>
              <strong className="mono tabular">{fmtBytes(storage.attachments.bytes)}</strong>
            </div>
            <div>
              <div style={{ color: 'var(--mx-subtext)' }}>Checkpoints ({storage.checkpoints.checkpoint_count})</div>
              <strong className="mono tabular">{fmtBytes(storage.checkpoints.bytes)}</strong>
            </div>
            <div>
              <div style={{ color: 'var(--mx-subtext)' }}>OpenCode</div>
              <strong className="mono tabular">{fmtBytes(storage.opencode_bytes)}</strong>
            </div>
          </div>
        ) : loadingStorage ? (
          <div
            className="mx-skeleton-card"
            aria-busy="true"
            aria-label="Loading host storage status"
            style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(140px, 1fr))', gap: 8, minHeight: 40, alignItems: 'center' }}
          >
            {[0, 1, 2, 3].map((i) => (
              <div key={i} style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                <Skeleton width={82} height={10} />
                <Skeleton width={56} height={14} />
              </div>
            ))}
          </div>
        ) : (
          <div style={{ fontSize: 12, color: 'var(--mx-subtext)', minHeight: 40, display: 'flex', alignItems: 'center' }}>
            Connect to host to inspect storage usage.
          </div>
        )}

        {cleanupPreview && (
          <div className="mono tabular" style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
            {cleanupPreview.dry_run ? 'Dry-run:' : 'Cleaned:'} {cleanupPreview.attachments_removed} attachments ·{' '}
            {cleanupPreview.checkpoints_removed} checkpoints · {cleanupPreview.orphan_repos_removed} orphan repos ·{' '}
            {fmtBytes(cleanupPreview.total_bytes_freed)}
          </div>
        )}
      </div>

      <div className="mx-card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
            <Download size={15} style={{ color: 'var(--mx-accent)' }} />
            <span>Modex Release Check</span>
          </span>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              disabled={checkingUpdate || applyingUpdate || !client}
              onClick={checkUpdates}
            >
              {checkingUpdate ? <ChatGlyph name="refresh" size={12} className="mx-spin" /> : 'Check updates'}
            </button>
            {updateInfo?.updateAvailable && (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-primary"
                disabled={applyingUpdate || !client}
                onClick={() => setConfirmUpdateApply(true)}
              >
                <Download size={12} />
                <span>{applyingUpdate ? t.hostUpdateApplying : t.hostUpdateApply}</span>
              </button>
            )}
          </div>
        </div>

        {updateInfo ? (
          <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)', display: 'flex', flexDirection: 'column', gap: 6 }}>
            <div className="mono" style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
              <span>
                Current: {updateInfo.currentVersion} · Latest: {updateInfo.latestVersion} ·{' '}
                {updateInfo.updateAvailable ? 'Update available' : 'Up to date'}
              </span>
              {updateInfo.prerelease && (
                <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>prerelease</span>
              )}
              {updateInfo.reloadSupported && (
                <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>live-reload</span>
              )}
            </div>
            {(updateInfo.assetName || updateInfo.publishedAt) && (
              <div className="mono tabular" style={{ fontSize: 11.5 }}>
                {[
                  updateInfo.assetName,
                  updateInfo.assetSize ? fmtBytes(updateInfo.assetSize) : '',
                  updateInfo.publishedAt,
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </div>
            )}
            {updateInfo.releaseNotes && (
              <pre
                style={{
                  margin: 0,
                  padding: '7px 9px',
                  borderRadius: 8,
                  background: 'var(--mx-mantle)',
                  border: '1px solid var(--mx-hairline)',
                  fontSize: 11.5,
                  whiteSpace: 'pre-wrap',
                  maxHeight: 130,
                  overflowY: 'auto',
                }}
              >
                {updateInfo.releaseNotes}
              </pre>
            )}
            {updateInfo.releaseUrl && (
              <a href={updateInfo.releaseUrl} target="_blank" rel="noreferrer" style={{ color: 'var(--mx-accent)' }}>
                {updateInfo.releaseUrl}
              </a>
            )}
          </div>
        ) : checkingUpdate ? (
          <div className="mx-skeleton-card" aria-busy="true" aria-label="Checking host updates">
            <SkeletonLines widths={['78%', '52%']} height={11} gap={7} />
          </div>
        ) : (
          <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
            Check GitHub releases for host updates.
          </div>
        )}

        {applyResult && (
          <div
            className="mono"
            style={{
              fontSize: 12,
              padding: '7px 9px',
              borderRadius: 8,
              background: 'var(--mx-mantle)',
              border: `1px solid ${applyResult.reloadArmed ? 'var(--mx-accent)' : 'var(--mx-hairline)'}`,
              color: 'var(--mx-text)',
            }}
          >
            <div>
              Target: {applyResult.targetVersion || updateInfo?.latestVersion} ·{' '}
              {applyResult.updated ? 'Binaries updated' : 'Unchanged'}
              {applyResult.reloadArmed ? ' · Supervisor reload armed' : ''}
            </div>
            {applyResult.reloadNote && (
              <div style={{ color: 'var(--mx-subtext)', marginTop: 2 }}>{applyResult.reloadNote}</div>
            )}
          </div>
        )}
      </div>

      <ConfirmDialog
        open={confirmCleanup}
        title={t.applyCleanup}
        message="Remove expired attachments, stale checkpoints, and orphan checkpoint repos? In-flight turns and active attachments are preserved."
        confirmLabel={t.applyCleanup}
        cancelLabel={t.cancel}
        danger
        busy={cleaning}
        onConfirm={() => void runCleanup(false)}
        onCancel={() => setConfirmCleanup(false)}
      />

      <ConfirmDialog
        open={confirmUpdateApply}
        title={t.hostUpdateConfirmTitle}
        message={`${t.hostUpdateConfirmMsg}${updateInfo?.latestVersion ? ` (${updateInfo.latestVersion})` : ''}`}
        confirmLabel={applyingUpdate ? t.hostUpdateApplying : t.hostUpdateApply}
        cancelLabel={t.cancel}
        busy={applyingUpdate}
        onConfirm={() => void applyHostUpdate()}
        onCancel={() => !applyingUpdate && setConfirmUpdateApply(false)}
      />
    </>
  );
}
