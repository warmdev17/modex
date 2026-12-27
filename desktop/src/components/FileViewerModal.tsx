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
  Minimize2,
  RefreshCw,
  WrapText,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import { MarkdownText } from './MarkdownView';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { formatCodeQuote, formatLineSelectionLabel } from '../lib/codeQuote';
import { detectLanguageFromPath, roleColorVar, tokenizeCode } from '../lib/syntax';
import type { FilePreviewMeta, FileViewerTarget } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface FileViewerModalProps {
  t: Dict;
  target: FileViewerTarget | null;
  client: ModexWSClient | null;
  variant?: 'modal' | 'pane';
  tabs?: FileViewerTarget[];
  activeTabIndex?: number;
  onSelectTab?: (index: number) => void;
  onCloseTab?: (index: number) => void;
  widthPct?: number;
  maximized?: boolean;
  onToggleMaximize?: () => void;
  onClose: () => void;
  onInsertMention?: (relativePath: string) => void;
  onOpenInEditor?: (relativePath: string, workspace?: string) => void;
  onQuoteToComposer?: (quote: string) => void;
}

function tabLabelForTarget(item: FileViewerTarget): string {
  if (item.name) return item.name;
  if (item.source === 'image-url') return 'Image';
  const norm = item.path.replace(/\\/g, '/');
  const idx = norm.lastIndexOf('/');
  return idx >= 0 ? norm.slice(idx + 1) : norm;
}

function breadcrumbParts(fullPath: string): string[] {
  const parts = fullPath.replace(/\\/g, '/').split('/').filter(Boolean);
  if (parts.length <= 5) return parts;
  return ['…', ...parts.slice(parts.length - 4)];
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
  variant = 'modal',
  tabs,
  activeTabIndex = 0,
  onSelectTab,
  onCloseTab,
  widthPct,
  maximized = false,
  onToggleMaximize,
  onClose,
  onInsertMention,
  onOpenInEditor,
  onQuoteToComposer,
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
  const [selAnchor, setSelAnchor] = useState<number | null>(null);
  const [selRange, setSelRange] = useState<{ start: number; end: number } | null>(null);
  const copyTimerRef = useRef<number | null>(null);
  const hlRowRef = useRef<HTMLTableRowElement | null>(null);
  const paneRef = useRef<HTMLElement | null>(null);
  const selRangeRef = useRef<{ start: number; end: number } | null>(null);
  selRangeRef.current = selRange;

  const clearSelection = useCallback(() => {
    setSelAnchor(null);
    setSelRange(null);
  }, []);

  useEffect(() => () => {
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
  }, []);

  const load = useCallback(() => {
    setReloadNonce((n) => n + 1);
  }, []);

  useEffect(() => {
    if (!target) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      if (variant === 'pane') {
        if (document.querySelector('.mx-modal-backdrop')) return;
        const active = document.activeElement;
        if (!paneRef.current || !active || !paneRef.current.contains(active)) return;
        const tag = active.tagName.toUpperCase();
        if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (active as HTMLElement).isContentEditable) {
          return;
        }
      }
      if (selRangeRef.current) {
        e.preventDefault();
        e.stopPropagation();
        clearSelection();
        return;
      }
      e.preventDefault();
      e.stopPropagation();
      onClose();
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [target, variant, onClose, clearSelection]);

  useEffect(() => {
    setError('');
    setMeta(null);
    setMediaUrl('');
    setVideoError(false);
    setCopied(false);
    setZoom('fit');
    setViewMode('code');
    setForceHighlight(false);
    setSelAnchor(null);
    setSelRange(null);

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
  const codeLines = useMemo(() => (normalizedCode ? normalizedCode.split('\n') : []), [normalizedCode]);
  const lineCount = codeLines.length;
  const tooLargeForHighlight = lineCount > 2500 && !forceHighlight;

  const handleLineClick = useCallback(
    (lineNo: number, shiftKey: boolean) => {
      if (!onQuoteToComposer) return;
      if (shiftKey && selAnchor !== null) {
        setSelRange({ start: Math.min(selAnchor, lineNo), end: Math.max(selAnchor, lineNo) });
      } else {
        setSelAnchor(lineNo);
        setSelRange({ start: lineNo, end: lineNo });
      }
    },
    [onQuoteToComposer, selAnchor],
  );

  const tokenizedLines = useMemo(() => {
    if (!meta || meta.kind !== 'code' || tooLargeForHighlight) return [];
    return tokenizeCode(normalizedCode, effectiveLang);
  }, [meta, normalizedCode, effectiveLang, tooLargeForHighlight]);

  const hlStart = target && target.source !== 'image-url' && target.lineStart && target.lineStart > 0 ? target.lineStart : 0;
  const hlEnd = hlStart > 0 && target && target.source !== 'image-url'
    ? Math.max(hlStart, target.lineEnd ?? hlStart)
    : 0;

  useEffect(() => {
    if (hlStart > 0 && hlRowRef.current && typeof hlRowRef.current.scrollIntoView === 'function') {
      hlRowRef.current.scrollIntoView({ block: 'center' });
    }
  }, [target, meta, tokenizedLines.length, hlStart, hlEnd]);

  if (!target) return null;

  const displayName = meta?.relative_path || meta?.name || target.name || (target.source !== 'image-url' ? target.path : 'Preview');
  const displayTitle = meta?.name || target.name || displayName;
  const crumbs = breadcrumbParts(meta?.relative_path || meta?.path || displayName);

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

  const innerContent = (
    <>
      {variant === 'pane' && tabs && tabs.length > 0 && (
        <div className="mx-file-viewer-tabs" role="tablist" aria-label="Open files">
          <div className="mx-file-viewer-tabs-scroll">
            {tabs.map((item, idx) => {
              const active = idx === activeTabIndex;
              const label = tabLabelForTarget(item);
              return (
                <div
                  key={`${item.source}:${item.source === 'image-url' ? item.src : item.path}:${idx}`}
                  role="tab"
                  aria-selected={active}
                  tabIndex={0}
                  className={`mx-file-viewer-tab ${active ? 'active' : ''}`}
                  onClick={() => onSelectTab?.(idx)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      onSelectTab?.(idx);
                    }
                  }}
                >
                  <FileCode2 size={12} style={{ color: active ? 'var(--mx-accent)' : 'var(--mx-subtext)', flexShrink: 0 }} />
                  <span className="mono">{label}</span>
                  {onCloseTab && (
                    <button
                      type="button"
                      className="mx-file-viewer-tab-close"
                      aria-label={`Close ${label}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        onCloseTab(idx);
                      }}
                    >
                      <X size={11} />
                    </button>
                  )}
                </div>
              );
            })}
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 3, flexShrink: 0 }}>
            {onToggleMaximize && (
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 26, height: 26 }}
                onClick={onToggleMaximize}
                title={maximized ? 'Restore file pane' : 'Maximize file pane'}
                aria-label={maximized ? 'Restore file pane' : 'Maximize file pane'}
              >
                {maximized ? <Minimize2 size={13} /> : <Maximize2 size={13} />}
              </button>
            )}
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 26, height: 26 }}
              onClick={onClose}
              title={t.close}
              aria-label={t.close}
            >
              <ChatGlyph name="close" size={14} />
            </button>
          </div>
        </div>
      )}

      <div className="mx-file-viewer-head">
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0, flex: 1 }}>
          {renderIcon()}
          {variant === 'pane' ? (
            <div className="mx-file-viewer-breadcrumb mono" title={meta?.path || displayName}>
              {crumbs.map((seg, i) => (
                <span key={`${seg}-${i}`} style={{ display: 'inline-flex', alignItems: 'center', gap: 5, minWidth: 0 }}>
                  {i > 0 && <span style={{ color: 'var(--mx-overlay)' }}>›</span>}
                  <span style={i === crumbs.length - 1 ? { color: 'var(--mx-text)', fontWeight: 600 } : undefined}>
                    {seg}
                  </span>
                </span>
              ))}
            </div>
          ) : (
            <span className="mono mx-file-viewer-title" title={meta?.path || displayName}>
              {displayName}
            </span>
          )}
          {hlStart > 0 && (
            <span className="mx-pill mono tabular" style={{ height: 20, fontSize: 10.5, flexShrink: 0, color: 'var(--mx-accent)' }}>
              {hlEnd > hlStart ? `L${hlStart}-${hlEnd}` : `L${hlStart}`}
            </span>
          )}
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
                  className={`mx-btn mx-btn-icon ${wrap ? 'mx-btn-outlined' : ''}`}
                  style={{ width: 26, height: 26 }}
                  onClick={() => setWrap((w) => !w)}
                  title={t.fileViewerWrap}
                  aria-label={t.fileViewerWrap}
                  aria-pressed={wrap}
                >
                  <WrapText size={13} />
                </button>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  onClick={doCopy}
                  disabled={!meta.content}
                  title={copied ? t.copied : t.fileViewerCopy}
                  aria-label={copied ? t.copied : t.fileViewerCopy}
                >
                  {copied ? <Check size={13} /> : <Copy size={13} />}
                </button>
              </>
            )}

            {meta?.kind === 'image' && (
              <div style={{ display: 'flex', alignItems: 'center', gap: 3 }}>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  title="Zoom out"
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
                  title="Zoom in"
                  aria-label="Zoom in"
                  onClick={() => setZoom((z) => Math.min(400, (z === 'fit' ? 100 : z) + 25))}
                >
                  <ZoomIn size={13} />
                </button>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  title={t.fileViewerFit}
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
                className="mx-btn mx-btn-icon mx-btn-outlined"
                style={{ width: 26, height: 26 }}
                title={t.openInEditor}
                aria-label={t.openInEditor}
                onClick={() => onOpenInEditor(meta?.relative_path || target.path, target.workspace)}
              >
                <ExternalLink size={13} />
              </button>
            )}

            {target.source === 'workspace' && onInsertMention && (
              <button
                type="button"
                className="mx-btn mx-btn-icon mx-btn-outlined"
                style={{ width: 26, height: 26 }}
                title={t.fileViewerInsertMention}
                aria-label={t.fileViewerInsertMention}
                onClick={() => {
                  onInsertMention(meta?.relative_path || target.path);
                  onClose();
                }}
              >
                <AtSign size={13} />
              </button>
            )}

            {variant === 'modal' && (
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 28, height: 28 }}
                title={t.close}
                onClick={onClose}
                aria-label={t.close}
              >
                <ChatGlyph name="close" size={14} />
              </button>
            )}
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
            <div className="mx-code-viewer-wrap">
              <div className={`mx-code-viewer-scroll ${wrap ? 'wrap' : ''}`}>
                <table className="mx-code-viewer-table">
                  <tbody>
                    {tokenizedLines.map((tokens, idx) => {
                      const lineNo = idx + 1;
                      const highlighted = hlStart > 0 && lineNo >= hlStart && lineNo <= hlEnd;
                      const selected = Boolean(selRange && lineNo >= selRange.start && lineNo <= selRange.end);
                      const rowCls = [
                        highlighted ? 'mx-code-line-highlight' : '',
                        selected ? 'mx-code-line-selected' : '',
                      ]
                        .filter(Boolean)
                        .join(' ');
                      return (
                        <tr
                          key={idx}
                          ref={lineNo === hlStart ? hlRowRef : undefined}
                          className={rowCls || undefined}
                        >
                          <td className="mx-code-viewer-ln tabular">
                            {onQuoteToComposer ? (
                              <button
                                type="button"
                                className="mx-code-ln-btn"
                                aria-label={`Line ${lineNo}`}
                                aria-pressed={selected}
                                onClick={(e) => handleLineClick(lineNo, e.shiftKey)}
                              >
                                {lineNo}
                              </button>
                            ) : (
                              lineNo
                            )}
                          </td>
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
                      );
                    })}
                  </tbody>
                </table>
              </div>
              {onQuoteToComposer && selRange && (
                <div className="mx-quote-pill-bar" role="toolbar" aria-label={t.askAboutLines.replace('{range}', formatLineSelectionLabel(selRange.start, selRange.end))}>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-primary mx-quote-ask-btn"
                    onClick={() => {
                      const snippet = codeLines.slice(selRange.start - 1, selRange.end).join('\n');
                      const quote = formatCodeQuote({
                        path: meta.relative_path || meta.path || displayName,
                        startLine: selRange.start,
                        endLine: selRange.end,
                        text: snippet,
                        language: effectiveLang,
                      });
                      clearSelection();
                      onQuoteToComposer(quote);
                      if (variant === 'modal') onClose();
                    }}
                  >
                    {t.askAboutLines.replace('{range}', formatLineSelectionLabel(selRange.start, selRange.end))}
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon"
                    style={{ width: 26, height: 26 }}
                    aria-label={t.clearSelection}
                    title={t.clearSelection}
                    onClick={clearSelection}
                  >
                    <X size={13} />
                  </button>
                </div>
              )}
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
    </>
  );

  if (variant === 'pane') {
    return (
      <aside
        ref={paneRef}
        tabIndex={-1}
        className={`mx-file-viewer-pane ${maximized ? 'maximized' : ''}`}
        style={maximized ? undefined : { width: `${widthPct ?? 48}%` }}
        aria-label={displayTitle}
      >
        {innerContent}
      </aside>
    );
  }

  return (
    <div
      className="mx-lightbox-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={displayTitle}
      onClick={onClose}
    >
      <div className="mx-file-viewer-card" onClick={(e) => e.stopPropagation()}>
        {innerContent}
      </div>
    </div>
  );
}
