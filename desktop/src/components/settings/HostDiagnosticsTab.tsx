import { Download, HardDrive, Laptop, Play, RotateCw, ScrollText, ShieldCheck, Square } from 'lucide-react';
import { ConfirmDialog } from '../ConfirmDialog';
import { Skeleton, SkeletonLines } from '../Skeleton';
import { ChatGlyph } from '../icons/ChatGlyph';
import { DesktopUpdateCard } from './DesktopUpdateCard';
import type { Dict } from '../../i18n/strings';
import type { SettingsStrings } from '../../i18n/settingsStrings';
import { isTauriRuntime } from '../../lib/bridgeConfig';
import { openExternalUrl, safeBrowserUrl } from '../../lib/tauriNative';
import type { DesktopUpdateCheck } from '../../lib/types';
import type { ModexWSClient } from '../../lib/wsClient';
import { fmtBytes } from './SettingsControls';
import type { HostDiagnosticsController } from './useHostDiagnostics';

interface HostDiagnosticsTabProps {
  t: Dict;
  st: SettingsStrings;
  client: ModexWSClient | null;
  activeHostId?: string;
  diag: HostDiagnosticsController;
  desktopUpdate?: DesktopUpdateCheck | null;
  onDesktopUpdateChecked?: (info: DesktopUpdateCheck) => void;
  onToast?: (msg: string, isError?: boolean) => void;
}

export function HostDiagnosticsTab({
  t,
  st,
  client,
  activeHostId = 'local',
  diag,
  desktopUpdate = null,
  onDesktopUpdateChecked,
  onToast,
}: HostDiagnosticsTabProps) {
  const {
    doctor,
    loadingDoctor,
    storage,
    loadingStorage,
    cleanupPreview,
    confirmCleanup,
    setConfirmCleanup,
    cleaning,
    updateInfo,
    checkingUpdate,
    confirmUpdateApply,
    setConfirmUpdateApply,
    applyingUpdate,
    applyResult,
    localHostStatus,
    loadingLocalHost,
    localHostBusy,
    confirmLocalHostAction,
    setConfirmLocalHostAction,
    localHostLogs,
    logsOpen,
    loadingLogs,
    loadLocalHostStatus,
    loadLocalHostLogs,
    toggleLogs,
    runLocalHostAction,
    loadStorage,
    runDoctor,
    runCleanup,
    checkUpdates,
    applyHostUpdate,
  } = diag;

  return (
    <>
      {activeHostId === 'local' && (
        <div className="mx-card" style={{ gap: 8 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600, minWidth: 0 }}>
              <Laptop size={15} style={{ color: 'var(--mx-accent)' }} />
              <span>{st.localHostControlTitle}</span>
              {localHostStatus && (
                <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>
                  <span
                    className={`mx-dot ${localHostStatus.running ? 'ok' : localHostStatus.starting || localHostStatus.stopping ? 'warn' : 'err'}`}
                  />
                  <span>
                    {localHostStatus.stopping
                      ? st.localHostStopping
                      : localHostStatus.starting
                        ? t.startingLocalHost
                        : localHostStatus.running
                          ? st.localHostRunning
                          : st.localHostStopped}
                  </span>
                </span>
              )}
            </span>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap', marginLeft: 'auto' }}>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 28, height: 28 }}
                disabled={loadingLocalHost || !client}
                onClick={() => void loadLocalHostStatus()}
                title={t.refresh}
                aria-label={t.refresh}
              >
                <ChatGlyph name="refresh" size={12} className={loadingLocalHost ? 'mx-spin' : ''} />
              </button>
              {!localHostStatus?.running && localHostStatus?.available && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-primary"
                  disabled={Boolean(localHostBusy) || !client}
                  onClick={() => void runLocalHostAction('start')}
                >
                  <Play size={12} />
                  <span>{t.startLocalHost}</span>
                </button>
              )}
              {localHostStatus?.available && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  disabled={Boolean(localHostBusy) || !client}
                  onClick={() => setConfirmLocalHostAction('restart')}
                >
                  <RotateCw size={12} className={localHostBusy === 'restart' ? 'mx-spin' : ''} />
                  <span>{st.localHostRestart}</span>
                </button>
              )}
              {localHostStatus?.running && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-danger"
                  disabled={Boolean(localHostBusy) || !client}
                  onClick={() => setConfirmLocalHostAction('stop')}
                >
                  <Square size={11} />
                  <span>{st.localHostStop}</span>
                </button>
              )}
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={!client}
                onClick={toggleLogs}
              >
                <ScrollText size={12} />
                <span>{st.localHostLogs}</span>
              </button>
            </div>
          </div>

          {loadingLocalHost && !localHostStatus ? (
            <div className="mx-skeleton-card" aria-busy="true" aria-label="Loading local host status">
              <SkeletonLines widths={['58%', '42%']} height={11} gap={7} />
            </div>
          ) : localHostStatus ? (
            <div className="mono tabular" style={{ fontSize: 11.5, color: 'var(--mx-subtext)', wordBreak: 'break-all' }}>
              {[
                localHostStatus.binary_kind ? `bin: ${localHostStatus.binary_kind}` : '',
                localHostStatus.pid ? `PID ${localHostStatus.pid}` : '',
                localHostStatus.workspace || '',
              ]
                .filter(Boolean)
                .join(' · ')}
            </div>
          ) : null}
          {localHostStatus?.last_error && (
            <div style={{ fontSize: 12, color: 'var(--mx-danger)' }}>{localHostStatus.last_error}</div>
          )}

          {logsOpen && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                <span className="mono">
                  {localHostLogs?.source ? `source: ${localHostLogs.source}` : st.localHostLogs}
                </span>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 24, height: 24 }}
                  disabled={loadingLogs}
                  title={t.refresh}
                  aria-label={t.refresh}
                  onClick={() => void loadLocalHostLogs()}
                >
                  <ChatGlyph name="refresh" size={11} className={loadingLogs ? 'mx-spin' : ''} />
                </button>
              </div>
              {loadingLogs && !localHostLogs ? (
                <div
                  className="mx-skeleton-card mx-subcard"
                  aria-busy="true"
                  aria-label="Loading local host logs"
                  style={{
                    padding: '10px 12px',
                  }}
                >
                  <SkeletonLines widths={['88%', '72%', '94%', '64%']} height={10} gap={8} />
                </div>
              ) : (
                <pre
                  className="mono mx-code-well"
                  style={{
                    margin: 0,
                    padding: '8px 10px',
                    fontSize: 11,
                    lineHeight: 1.45,
                    whiteSpace: 'pre-wrap',
                    wordBreak: 'break-word',
                    maxHeight: 180,
                    overflowY: 'auto',
                  }}
                >
                  {localHostLogs && localHostLogs.lines.length > 0
                    ? localHostLogs.lines.join('\n')
                    : st.localHostNoLogs}
                </pre>
              )}
            </div>
          )}
        </div>
      )}
      <div className="mx-card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
            <ShieldCheck size={15} style={{ color: 'var(--mx-accent)' }} />
            <span>{st.hostDiagnostics}</span>
          </span>
          <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" disabled={loadingDoctor || !client} onClick={() => void runDoctor()}>
            <ChatGlyph name="activity" size={13} className={loadingDoctor ? 'mx-spin' : ''} />
            <span>{st.runDoctor}</span>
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
            {st.hostDoctorEmpty}
          </div>
        )}
      </div>

      <div className="mx-card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
            <HardDrive size={15} style={{ color: 'var(--mx-accent)' }} />
            <span>{st.hostStorage}</span>
          </span>
          <div style={{ display: 'flex', gap: 6 }}>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 28, height: 28 }}
              title={t.refresh}
              aria-label={t.refresh}
              onClick={() => void loadStorage()}
              disabled={loadingStorage}
            >
              <ChatGlyph name="refresh" size={12} className={loadingStorage ? 'mx-spin' : ''} />
            </button>
            <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={cleaning || !client} onClick={() => void runCleanup(true)}>
              {st.pruneStorage}
            </button>
            <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" disabled={cleaning || !client} onClick={() => setConfirmCleanup(true)}>
              <ChatGlyph name="delete" size={12} />
              <span>{st.applyCleanup}</span>
            </button>
          </div>
        </div>

        {storage ? (
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(140px, 1fr))', gap: 8, fontSize: 12, minHeight: 40 }}>
            <div>
              <div style={{ color: 'var(--mx-subtext)' }}>{st.hostStorageTotal}</div>
              <strong className="mono tabular">{fmtBytes(storage.total_bytes)}</strong>
            </div>
            <div>
              <div style={{ color: 'var(--mx-subtext)' }}>{st.hostStorageAttachments} ({storage.attachments.count})</div>
              <strong className="mono tabular">{fmtBytes(storage.attachments.bytes)}</strong>
            </div>
            <div>
              <div style={{ color: 'var(--mx-subtext)' }}>{st.hostStorageCheckpoints} ({storage.checkpoints.checkpoint_count})</div>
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
            {st.hostStorageOffline}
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

      <DesktopUpdateCard
        st={st}
        client={client}
        initialInfo={desktopUpdate}
        onChecked={onDesktopUpdateChecked}
        onToast={onToast ?? (() => undefined)}
      />

      <div className="mx-card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
            <Download size={15} style={{ color: 'var(--mx-accent)' }} />
            <span>{st.hostReleaseCheckTitle}</span>
          </span>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginLeft: 'auto' }}>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              style={{ minWidth: 148 }}
              disabled={checkingUpdate || applyingUpdate || !client}
              onClick={() => void checkUpdates()}
            >
              {checkingUpdate && <ChatGlyph name="refresh" size={12} className="mx-spin" aria-hidden />}
              <span>{st.hostReleaseCheckBtn}</span>
            </button>
            {updateInfo?.updateAvailable && (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-primary"
                disabled={applyingUpdate || !client}
                onClick={() => setConfirmUpdateApply(true)}
              >
                <Download size={12} />
                <span>{applyingUpdate ? st.hostUpdateApplying : st.hostUpdateApply}</span>
              </button>
            )}
          </div>
        </div>

        {updateInfo ? (
          <div
            aria-busy={checkingUpdate || undefined}
            style={{
              fontSize: 12.5,
              color: 'var(--mx-subtext)',
              display: 'flex',
              flexDirection: 'column',
              gap: 6,
              opacity: checkingUpdate ? 0.58 : 1,
              transition: 'opacity 140ms ease',
            }}
          >
            <div className="mono" style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
              <span>
                {st.updateCurrentLabel}: {updateInfo.currentVersion} · {st.updateLatestLabel}: {updateInfo.latestVersion} ·{' '}
                {updateInfo.updateAvailable ? st.updateAvailableLabel : st.updateUpToDateLabel}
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
                className="mx-code-well"
                style={{
                  margin: 0,
                  padding: '7px 9px',
                  fontSize: 11.5,
                  whiteSpace: 'pre-wrap',
                  maxHeight: 130,
                  overflowY: 'auto',
                }}
              >
                {updateInfo.releaseNotes}
              </pre>
            )}
            {(() => {
              const safeRelUrl = safeBrowserUrl(updateInfo.releaseUrl);
              if (!safeRelUrl) return null;
              return (
                <a
                  href={safeRelUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  style={{ color: 'var(--mx-accent)' }}
                  onClick={(e) => {
                    if (isTauriRuntime()) {
                      e.preventDefault();
                      void openExternalUrl(safeRelUrl);
                    }
                  }}
                >
                {safeRelUrl}
              </a>
              );
            })()}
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
            className="mono mx-code-well"
            style={{
              fontSize: 12,
              padding: '7px 9px',
              borderColor: applyResult.reloadArmed ? 'var(--mx-accent)' : undefined,
              color: 'var(--mx-text)',
              opacity: checkingUpdate ? 0.58 : 1,
              transition: 'opacity 140ms ease',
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
        title={st.applyCleanup}
        message="Remove expired attachments, stale checkpoints, and orphan checkpoint repos? In-flight turns and active attachments are preserved."
        confirmLabel={st.applyCleanup}
        cancelLabel={t.cancel}
        danger
        busy={cleaning}
        onConfirm={() => void runCleanup(false)}
        onCancel={() => setConfirmCleanup(false)}
      />

      <ConfirmDialog
        open={confirmUpdateApply}
        title={st.hostUpdateConfirmTitle}
        message={`${st.hostUpdateConfirmMsg}${updateInfo?.latestVersion ? ` (${updateInfo.latestVersion})` : ''}`}
        confirmLabel={applyingUpdate ? st.hostUpdateApplying : st.hostUpdateApply}
        cancelLabel={t.cancel}
        busy={applyingUpdate}
        onConfirm={() => void applyHostUpdate()}
        onCancel={() => !applyingUpdate && setConfirmUpdateApply(false)}
      />

      <ConfirmDialog
        open={confirmLocalHostAction !== null}
        title={confirmLocalHostAction === 'stop' ? st.localHostStopConfirmTitle : st.localHostRestartConfirmTitle}
        message={confirmLocalHostAction === 'stop' ? st.localHostStopConfirmMsg : st.localHostRestartConfirmMsg}
        confirmLabel={confirmLocalHostAction === 'stop' ? st.localHostStop : st.localHostRestart}
        cancelLabel={t.cancel}
        danger={confirmLocalHostAction === 'stop'}
        busy={Boolean(localHostBusy)}
        onConfirm={() => {
          if (confirmLocalHostAction) void runLocalHostAction(confirmLocalHostAction);
        }}
        onCancel={() => !localHostBusy && setConfirmLocalHostAction(null)}
      />
    </>
  );
}
