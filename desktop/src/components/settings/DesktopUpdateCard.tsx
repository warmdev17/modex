import { useCallback, useEffect, useRef, useState } from 'react';
import { CheckCircle2, Download, FolderOpen, Laptop } from 'lucide-react';
import { SkeletonLines } from '../Skeleton';
import { ChatGlyph } from '../icons/ChatGlyph';
import type { SettingsStrings } from '../../i18n/settingsStrings';
import { isTauriRuntime } from '../../lib/bridgeConfig';
import { openDownloadedInstaller, openExternalUrl, safeBrowserUrl } from '../../lib/tauriNative';
import type { DesktopUpdateCheck, DesktopUpdateDownloadResult } from '../../lib/types';
import type { ModexWSClient } from '../../lib/wsClient';
import { fmtBytes } from './SettingsControls';

interface DesktopUpdateCardProps {
  st: SettingsStrings;
  client: ModexWSClient | null;
  initialInfo?: DesktopUpdateCheck | null;
  onChecked?: (info: DesktopUpdateCheck) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

function errorMessage(err: unknown, fallback: string): string {
  if (err instanceof Error && err.message.trim()) return err.message;
  if (typeof err === 'string' && err.trim()) return err;
  return fallback;
}

export function DesktopUpdateCard({ st, client, initialInfo = null, onChecked, onToast }: DesktopUpdateCardProps) {
  const [info, setInfo] = useState<DesktopUpdateCheck | null>(initialInfo);
  const [selectedFormat, setSelectedFormat] = useState<string>(initialInfo?.selected_format ?? '');
  const [checking, setChecking] = useState(false);
  const [downloading, setDownloading] = useState(false);
  const [opening, setOpening] = useState(false);
  const [downloaded, setDownloaded] = useState<DesktopUpdateDownloadResult | null>(null);
  const mountedRef = useRef(true);
  const checkSeqRef = useRef(0);
  const downloadSeqRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      checkSeqRef.current++;
      downloadSeqRef.current++;
    };
  }, []);

  useEffect(() => {
    if (initialInfo && !info) {
      setInfo(initialInfo);
      if (initialInfo.selected_format) setSelectedFormat(initialInfo.selected_format);
    }
  }, [info, initialInfo]);

  const handleCheck = useCallback(
    async (opts?: { force?: boolean; format?: string }) => {
      if (!client) return;
      const reqId = ++checkSeqRef.current;
      const reqFormat = opts?.format ?? (selectedFormat || undefined);
      setChecking(true);
      try {
        const res = await client.checkDesktopUpdate({
          force: opts?.force ?? true,
          format: reqFormat,
        });
        if (!mountedRef.current || checkSeqRef.current !== reqId) return;
        setInfo(res);
        setSelectedFormat(res.selected_format ?? '');
        setDownloaded((prev) =>
          prev && prev.version === res.latest_version && prev.format === res.selected_format ? prev : null,
        );
        onChecked?.(res);
      } catch (err) {
        if (!mountedRef.current || checkSeqRef.current !== reqId) return;
        onToast(errorMessage(err, 'Desktop update check failed'), true);
      } finally {
        if (mountedRef.current && checkSeqRef.current === reqId) {
          setChecking(false);
        }
      }
    },
    [client, onChecked, onToast, selectedFormat],
  );

  const handleFormatChange = useCallback(
    (fmt: string) => {
      if (fmt === (selectedFormat || info?.selected_format)) return;
      // Do not mutate selectedFormat until check succeeds so displayed asset and download target stay in sync.
      void handleCheck({ force: false, format: fmt });
    },
    [handleCheck, info?.selected_format, selectedFormat],
  );

  const handleDownload = useCallback(async () => {
    if (!client || !info || !info.supported || downloading) return;
    const reqId = ++downloadSeqRef.current;
    setDownloading(true);
    try {
      const res = await client.downloadDesktopUpdate({
        version: info.latest_version || undefined,
        format: selectedFormat || info.selected_format || undefined,
      });
      if (!mountedRef.current || downloadSeqRef.current !== reqId) return;
      setDownloaded(res);
      onToast(`${st.desktopUpdateVerified}: ${res.asset_name}`);
    } catch (err) {
      if (!mountedRef.current || downloadSeqRef.current !== reqId) return;
      onToast(errorMessage(err, 'Desktop update download failed'), true);
    } finally {
      if (mountedRef.current && downloadSeqRef.current === reqId) {
        setDownloading(false);
      }
    }
  }, [client, downloading, info, onToast, selectedFormat, st.desktopUpdateVerified]);

  const handleOpen = useCallback(
    async (revealOnly: boolean) => {
      if (!downloaded || opening) return;
      setOpening(true);
      try {
        const ok = await openDownloadedInstaller(downloaded.file_path, revealOnly);
        if (!ok && mountedRef.current) {
          onToast('Could not open downloaded installer', true);
        }
      } catch (err) {
        if (mountedRef.current) {
          onToast(errorMessage(err, 'Could not open downloaded installer'), true);
        }
      } finally {
        if (mountedRef.current) setOpening(false);
      }
    },
    [downloaded, onToast, opening],
  );

  const formats = info?.available_formats ?? [];
  const tauri = isTauriRuntime();

  return (
    <div className="mx-card" data-testid="desktop-update-card">
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600, minWidth: 0 }}>
          <Laptop size={15} style={{ color: 'var(--mx-accent)' }} />
          <span>{st.desktopUpdateTitle}</span>
          {info?.update_available && (
            <span className="mx-pill" style={{ height: 20, fontSize: 10.5, color: 'var(--mx-accent)', borderColor: 'var(--mx-accent)' }}>
              {info.latest_version}
            </span>
          )}
        </span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap', marginLeft: 'auto' }}>
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-outlined"
            style={{ minWidth: 176 }}
            disabled={checking || downloading || !client}
            onClick={() => void handleCheck({ force: true })}
          >
            {checking && <ChatGlyph name="refresh" size={12} className="mx-spin" aria-hidden />}
            <span>{st.desktopUpdateCheck}</span>
          </button>
          {info?.update_available && info.supported && (
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-primary"
              disabled={downloading || checking || !client}
              onClick={() => void handleDownload()}
            >
              <Download size={12} className={downloading ? 'mx-spin' : ''} />
              <span>{downloading ? st.desktopUpdateDownloading : st.desktopUpdateDownload}</span>
            </button>
          )}
        </div>
      </div>

      {info ? (
        <div
          aria-busy={checking || undefined}
          style={{
            fontSize: 12.5,
            color: 'var(--mx-subtext)',
            display: 'flex',
            flexDirection: 'column',
            gap: 6,
            opacity: checking ? 0.58 : 1,
            transition: 'opacity 140ms ease',
          }}
        >
          <div className="mono" style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
            <span>
              {st.updateCurrentLabel}: {info.current_version} · {st.updateLatestLabel}: {info.latest_version || '—'} ·{' '}
              {info.update_available ? st.updateAvailableLabel : st.updateUpToDateLabel}
            </span>
            {info.prerelease && (
              <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>prerelease</span>
            )}
            <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>{info.platform}</span>
          </div>

          {formats.length > 1 && (
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
              {formats.map((fmt) => {
                const active = (selectedFormat || info.selected_format) === fmt;
                return (
                  <button
                    key={fmt}
                    type="button"
                    className={`mx-btn mx-btn-sm ${active ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
                    disabled={checking || downloading}
                    onClick={() => handleFormatChange(fmt)}
                  >
                    .{fmt}
                  </button>
                );
              })}
            </div>
          )}

          {!info.supported && (
            <div style={{ fontSize: 12, color: 'var(--mx-warning)' }}>{st.desktopUpdateUnsupported}</div>
          )}

          {(info.asset_name || info.published_at) && (
            <div className="mono tabular" style={{ fontSize: 11.5 }}>
              {[info.asset_name, info.asset_size ? fmtBytes(info.asset_size) : '', info.published_at].filter(Boolean).join(' · ')}
            </div>
          )}

          {info.release_notes && (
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
              {info.release_notes}
            </pre>
          )}

          {(() => {
            const safeRelUrl = safeBrowserUrl(info.release_url);
            if (!safeRelUrl) return null;
            return (
              <a
                href={safeRelUrl}
                target="_blank"
                rel="noopener noreferrer"
                style={{ color: 'var(--mx-accent)' }}
                onClick={(e) => {
                  if (tauri) {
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
      ) : checking ? (
        <div className="mx-skeleton-card" aria-busy="true" aria-label="Checking desktop updates">
          <SkeletonLines widths={['76%', '48%']} height={11} gap={7} />
        </div>
      ) : (
        <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{st.desktopUpdateIdleHint}</div>
      )}

      {downloaded && (
        <div
          className="mono mx-code-well"
          style={{
            fontSize: 11.5,
            padding: '8px 10px',
            borderColor: 'var(--mx-accent)',
            color: 'var(--mx-text)',
            display: 'flex',
            flexDirection: 'column',
            gap: 6,
            opacity: checking ? 0.58 : 1,
            transition: 'opacity 140ms ease',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, color: 'var(--mx-accent)', fontWeight: 600 }}>
            <CheckCircle2 size={13} />
            <span>
              {st.desktopUpdateVerified} · {downloaded.sha256.slice(0, 12)}… · {fmtBytes(downloaded.size)}
            </span>
          </div>
          <div style={{ wordBreak: 'break-all', color: 'var(--mx-subtext)' }}>{downloaded.file_path}</div>
          <div style={{ color: 'var(--mx-subtext)' }}>{downloaded.install_hint}</div>
          {tauri && (
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', paddingTop: 2 }}>
              <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" disabled={opening} onClick={() => void handleOpen(false)}>
                <Download size={12} />
                <span>{st.desktopUpdateOpenInstaller}</span>
              </button>
              <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={opening} onClick={() => void handleOpen(true)}>
                <FolderOpen size={12} />
                <span>{st.desktopUpdateRevealFolder}</span>
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
