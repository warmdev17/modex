import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AtSign,
  Check,
  Code2,
  Copy,
  ExternalLink,
  Eye,
  File as FileIcon,
  FileCode2,
  Film,
  Image as ImageIcon,
  Maximize2,
  RefreshCw,
  WrapText,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import { MarkdownText } from './MarkdownView';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { detectLanguageFromPath, roleColorVar, tokenizeCode } from '../lib/syntax';
import type { FilePreviewMeta, FileViewerTarget } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface FileViewerModalProps {
  t: Dict;
  target: FileViewerTarget | null;
  client: ModexWSClient | null;
  onClose: () => void;
  onInsertMention?: (relativePath: string) => void;
  onOpenInEditor?: (relativePath: string, workspace?: string) => void;
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function FileViewerModal({
  t,
  target,
  client,
  onClose,
  onInsertMention,
  onOpenInEditor,
}: FileViewerModalProps) {
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [meta, setMeta] = useState<FilePreviewMeta | null>(null);
  const [mediaUrl, setMediaUrl] = useState('');
  const [videoError, setVideoError] = useState(false);
  const [wrap, setWrap] = useState(false);
  const [copied, setCopied] = useState(false);
  const [zoom, setZoom] = useState<number | 'fit'>('fit');
  const [viewMode, setViewMode] = useState<'code' | 'preview'>('code');
  const [forceHighlight, setForceHighlight] = useState(false);
  const [reloadNonce, setReloadNonce] = useState(0);
  const copyTimerRef = useRef<number | null>(null);

  useEffect(() => () => {
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
  }, []);

  const load = useCallback(() => {
    setReloadNonce((n) => n + 1);
  }, []);

  useEffect(() => {
    if (!target) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [target, onClose]);

  useEffect(() => {
    setError('');
    setMeta(null);
    setMediaUrl('');
    setVideoError(false);
    setCopied(false);
    setZoom('fit');
    setViewMode('code');
    setForceHighlight(false);

    if (!target) {
      setLoading(false);
      return;
    }

    if (target.source === 'image-url') {
      setMediaUrl(target.src);
      setMeta({
        source: 'attachment',
        kind: 'image',
        name: target.name || 'Image preview',
        path: target.name || '',
        size: 0,
        mime: 'image/*',
      });
      setLoading(false);
      return;
    }

    if (!client) {
      setError('Not connected to Modex bridge');
      setLoading(false);
      return;
    }

    const ctrl = new AbortController();
    let cancelled = false;
    setLoading(true);

    const reqMeta =
      target.source === 'workspace'
        ? client.fetchWorkspaceFile(target.workspace, target.path, ctrl.signal)
        : client.fetchAttachmentFileMeta(target.path, ctrl.signal);

    reqMeta
      .then(async (res) => {
        if (cancelled) return;
        setMeta(res);
        if (res.kind === 'image' || res.kind === 'video' || res.svg_previewable) {
          try {
            const ticket = await client.createMediaTicket(
              target.source === 'workspace'
                ? { source: 'workspace', workspace: target.workspace, path: target.path }
                : { source: 'attachment', path: target.path },
              ctrl.signal,
            );
            if (!cancelled) {
              setMediaUrl(ticket.url);
            }
          } catch (ticketErr) {
            if (!cancelled && !res.svg_previewable) {
              setError(ticketErr instanceof Error ? ticketErr.message : 'Unable to load media stream');
            }
          }
        }
      })
      .catch((err) => {
        if (cancelled || (err instanceof DOMException && err.name === 'AbortError')) return;
        setError(err instanceof Error ? err.message : 'Failed loading file preview');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
      ctrl.abort();
    };
  }, [target, client, reloadNonce]);

  const effectiveLang = useMemo(() => {
    if (!meta) return 'text';
    if (meta.language && meta.language !== 'text') return meta.language;
    return detectLanguageFromPath(meta.name || meta.path);
  }, [meta]);

  const isMarkdown = effectiveLang === 'markdown' || /\.mdx?$/i.test(meta?.name ?? '');
  const canPreview = Boolean(meta && meta.kind === 'code' && (isMarkdown || (meta.svg_previewable && mediaUrl)));

  const normalizedCode = useMemo(() => (meta?.kind === 'code' ? (meta.content ?? '').replace(/\r\n/g, '\n') : ''), [meta]);
  const lineCount = useMemo(() => (normalizedCode ? normalizedCode.split('\n').length : 0), [normalizedCode]);
  const tooLargeForHighlight = lineCount > 2500 && !forceHighlight;

  const tokenizedLines = useMemo(() => {
    if (!meta || meta.kind !== 'code' || tooLargeForHighlight) return [];
    return tokenizeCode(normalizedCode, effectiveLang);
  }, [meta, normalizedCode, effectiveLang, tooLargeForHighlight]);

  if (!target) return null;

  const displayName = meta?.relative_path || meta?.name || target.name || (target.source !== 'image-url' ? target.path : 'Preview');
  const displayTitle = meta?.name || target.name || displayName;

  const doCopy = () => {
    if (!meta?.content) return;
    navigator.clipboard?.writeText(meta.content).catch(() => undefined);
    setCopied(true);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => setCopied(false), 1600);
  };

  const renderIcon = () => {
    if (meta?.kind === 'video') return <Film size={15} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />;
    if (meta?.kind === 'image') return <ImageIcon size={15} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />;
    if (meta?.kind === 'code') return <FileCode2 size={15} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />;
    return <FileIcon size={15} style={{ color: 'var(--mx-subtext)', flexShrink: 0 }} />;
  };

  const imgStyle: React.CSSProperties =
    zoom === 'fit'
      ? { maxWidth: '100%', maxHeight: '68vh', objectFit: 'contain' }
      : { width: `${zoom}%`, maxWidth: 'none', height: 'auto' };

  return (
    <div
      className="mx-lightbox-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={displayTitle}
      onClick={onClose}
    >
      <div className="mx-file-viewer-card" onClick={(e) => e.stopPropagation()}>
        <div className="mx-file-viewer-head">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0, flex: 1 }}>
            {renderIcon()}
            <span className="mono mx-file-viewer-title" title={meta?.path || displayName}>
              {displayName}
            </span>
            {meta && (
              <span className="mx-pill mono" style={{ height: 20, fontSize: 10.5, flexShrink: 0 }}>
                {meta.kind === 'code' ? effectiveLang : meta.mime}
              </span>
            )}
            {meta && meta.size > 0 && (
              <span className="mx-pill tabular" style={{ height: 20, fontSize: 10.5, flexShrink: 0 }}>
                {formatBytes(meta.size)}
              </span>
            )}
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: 5, flexShrink: 0 }}>
            {canPreview && (
              <div className="mx-seg" style={{ height: 26 }}>
                <button
                  type="button"
                  className={`mx-seg-item ${viewMode === 'code' ? 'active' : ''}`}
                  style={{ height: 22, padding: '0 7px', fontSize: 11.5 }}
                  onClick={() => setViewMode('code')}
                >
                  <Code2 size={12} />
                  <span>{t.fileViewerCode}</span>
                </button>
                <button
                  type="button"
                  className={`mx-seg-item ${viewMode === 'preview' ? 'active' : ''}`}
                  style={{ height: 22, padding: '0 7px', fontSize: 11.5 }}
                  onClick={() => setViewMode('preview')}
                >
                  <Eye size={12} />
                  <span>{t.fileViewerPreview}</span>
                </button>
              </div>
            )}

            {meta?.kind === 'code' && viewMode === 'code' && (
              <>
                <button
                  type="button"
                  className={`mx-btn mx-btn-sm ${wrap ? 'mx-btn-outlined' : ''}`}
                  style={{ height: 26, fontSize: 11.5 }}
                  onClick={() => setWrap((w) => !w)}
                  title={t.fileViewerWrap}
                >
                  <WrapText size={13} />
                  <span>{t.fileViewerWrap}</span>
                </button>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm"
                  style={{ height: 26, fontSize: 11.5 }}
                  onClick={doCopy}
                  disabled={!meta.content}
                >
                  {copied ? <Check size={13} /> : <Copy size={13} />}
                  <span>{copied ? t.copied : t.fileViewerCopy}</span>
                </button>
              </>
            )}

            {meta?.kind === 'image' && (
              <div style={{ display: 'flex', alignItems: 'center', gap: 3 }}>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  aria-label="Zoom out"
                  onClick={() => setZoom((z) => Math.max(25, (z === 'fit' ? 100 : z) - 25))}
                >
                  <ZoomOut size={13} />
                </button>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm tabular"
                  style={{ height: 26, minWidth: 48, fontSize: 11.5, justifyContent: 'center' }}
                  onClick={() => setZoom((z) => (z === 'fit' ? 100 : 'fit'))}
                >
                  {zoom === 'fit' ? t.fileViewerFit : `${zoom}%`}
                </button>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  aria-label="Zoom in"
                  onClick={() => setZoom((z) => Math.min(400, (z === 'fit' ? 100 : z) + 25))}
                >
                  <ZoomIn size={13} />
                </button>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  aria-label={t.fileViewerFit}
                  onClick={() => setZoom('fit')}
                >
                  <Maximize2 size={13} />
                </button>
              </div>
            )}

            {target.source === 'workspace' && onOpenInEditor && !loading && !error && (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                style={{ height: 26, fontSize: 11.5 }}
                onClick={() => onOpenInEditor(meta?.relative_path || target.path, target.workspace)}
              >
                <ExternalLink size={12} />
                <span>{t.openInEditor}</span>
              </button>
            )}

            {target.source === 'workspace' && onInsertMention && (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                style={{ height: 26, fontSize: 11.5 }}
                onClick={() => {
                  onInsertMention(meta?.relative_path || target.path);
                  onClose();
                }}
              >
                <AtSign size={12} />
                <span>{t.fileViewerInsertMention}</span>
              </button>
            )}

            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 28, height: 28 }}
              onClick={onClose}
              aria-label={t.close}
            >
              <ChatGlyph name="close" size={14} />
            </button>
          </div>
        </div>

        {meta?.truncated && (
          <div className="mx-file-viewer-notice">
            {t.fileViewerTruncated
              .replace('{shown}', formatBytes(meta.max_bytes || meta.content?.length || 0))
              .replace('{total}', formatBytes(meta.size))}
          </div>
        )}

        <div className="mx-file-viewer-body">
          {loading ? (
            <div style={{ padding: 20, width: '100%', display: 'flex', flexDirection: 'column', gap: 12 }} aria-busy="true">
              <Skeleton width="35%" height={14} />
              <SkeletonLines widths={['92%', '84%', '96%', '70%', '88%', '60%', '82%']} height={12} gap={10} />
            </div>
          ) : error ? (
            <div className="mx-file-viewer-empty">
              <div style={{ color: 'var(--mx-danger)', fontSize: 13 }}>{error}</div>
              {target.source !== 'image-url' && (
                <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={load}>
                  <RefreshCw size={13} />
                  <span>{t.refresh}</span>
                </button>
              )}
            </div>
          ) : meta?.kind === 'image' && mediaUrl ? (
            <div className="mx-file-viewer-media-wrap checker">
              <img src={mediaUrl} alt={displayTitle} style={imgStyle} />
            </div>
          ) : meta?.kind === 'video' && mediaUrl ? (
            <div className="mx-file-viewer-media-wrap">
              {videoError ? (
                <div className="mx-file-viewer-empty">
                  <Film size={28} style={{ color: 'var(--mx-subtext)' }} />
                  <div style={{ fontSize: 13, color: 'var(--mx-subtext)' }}>{t.fileViewerVideoError}</div>
                </div>
              ) : (
                <video
                  className="mx-video-player"
                  controls
                  playsInline
                  preload="metadata"
                  src={mediaUrl}
                  onError={() => setVideoError(true)}
                />
              )}
            </div>
          ) : meta?.kind === 'code' && viewMode === 'preview' && isMarkdown ? (
            <div className="mx-file-viewer-md">
              <MarkdownText text={meta.content ?? ''} t={t} />
            </div>
          ) : meta?.kind === 'code' && viewMode === 'preview' && meta.svg_previewable && mediaUrl ? (
            <div className="mx-file-viewer-media-wrap checker">
              <img src={mediaUrl} alt={displayTitle} style={imgStyle} />
            </div>
          ) : meta?.kind === 'code' && tooLargeForHighlight ? (
            <div style={{ display: 'flex', flexDirection: 'column', flex: 1, minHeight: 0 }}>
              <div className="mx-file-viewer-notice" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <span>Plain view enabled for {lineCount.toLocaleString()} lines to keep scrolling smooth.</span>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  style={{ height: 22, fontSize: 11 }}
                  onClick={() => setForceHighlight(true)}
                >
                  Highlight anyway
                </button>
              </div>
              <pre className={`mx-code-viewer-scroll ${wrap ? 'wrap' : ''}`} style={{ margin: 0, padding: '12px 16px' }}>
                {normalizedCode}
              </pre>
            </div>
          ) : meta?.kind === 'code' ? (
            <div className={`mx-code-viewer-scroll ${wrap ? 'wrap' : ''}`}>
              <table className="mx-code-viewer-table">
                <tbody>
                  {tokenizedLines.map((tokens, idx) => (
                    <tr key={idx}>
                      <td className="mx-code-viewer-ln tabular">{idx + 1}</td>
                      <td className="mx-code-viewer-code">
                        {tokens.map((tok, tidx) => {
                          const color = roleColorVar(tok.role);
                          return (
                            <span key={tidx} style={color ? { color } : undefined}>
                              {tok.text}
                            </span>
                          );
                        })}
                        {tokens.length === 0 || (tokens.length === 1 && tokens[0].text.length === 0) ? '\n' : null}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <div className="mx-file-viewer-empty">
              <FileIcon size={32} style={{ color: 'var(--mx-subtext)' }} />
              <div style={{ fontSize: 13.5, fontWeight: 600 }}>{displayTitle}</div>
              <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
                {t.fileViewerBinary} · {meta?.mime || 'application/octet-stream'} · {formatBytes(meta?.size)}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
