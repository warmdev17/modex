import { memo, useEffect, useMemo, useRef, useState } from 'react';
import { Crosshair, FileCode2, Film, Star } from 'lucide-react';
import { BrowserBrandIcon } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { ActivitySteps } from './ActivitySteps';
import { MarkdownChunk, useModexMarkdownComponents } from './MarkdownView';
import { Skeleton } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { browserTabDisplayName, parseBrowserTargetBlock, pickedElementDisplayLabel, type TurnBrowserPreviewState } from '../lib/computerUse';
import type { ParsedFileLink } from '../lib/fileLinks';
import { detectLanguageFromPath, isVideoExtension } from '../lib/syntax';
import { renderHighlightedText } from '../lib/highlightMatches';
import type { AttachmentItem, ChatMessage, DetailLevel } from '../lib/types';
import {
  splitStreamingMarkdownIncremental,
  useSmoothStreamingText,
  type IncrementalStreamingMarkdownState,
} from '../lib/streamingPacer';
import type { ModexWSClient } from '../lib/wsClient';

interface MessageBubbleProps {
  t: Dict;
  msg: ChatMessage;
  detail?: DetailLevel;
  hideActivity?: boolean;
  connected?: boolean;
  isBusy?: boolean;
  loadingThread?: boolean;
  searchMatch?: boolean;
  searchActive?: boolean;
  searchQuery?: string;
  client: ModexWSClient | null;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenAttachment?: (att: AttachmentItem) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  onStreamingAdvance?: () => void;
  onEditAndResend?: (text: string) => void;
  onForkFromMessage?: (nativeMessageId: string) => void;
  bookmarked?: boolean;
  onToggleBookmark?: (msg: ChatMessage) => void;
  browserPreview?: TurnBrowserPreviewState | null;
  onOpenComputerView?: () => void;
  onLoadTurnActivity?: (turnId: string) => void;
  onToast?: (text: string, isError?: boolean) => void;
}

function ImageAttachmentTile({
  att,
  index,
  client,
  onPreviewImage,
}: {
  att: AttachmentItem;
  index: number;
  client: ModexWSClient | null;
  onPreviewImage: (src: string, alt: string) => void;
}) {
  const [blobUrl, setBlobUrl] = useState<string>('');
  const [failed, setFailed] = useState<boolean>(!client || !att.path);

  useEffect(() => {
    setBlobUrl('');
    if (!client || !att.path) {
      setFailed(true);
      return;
    }
    setFailed(false);
    let cancelled = false;
    let createdUrl = '';
    const ctrl = new AbortController();
    client
      .fetchAttachmentObjectUrl(att.path, ctrl.signal)
      .then((u) => {
        if (cancelled) {
          URL.revokeObjectURL(u);
          return;
        }
        createdUrl = u;
        setBlobUrl(u);
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      });
    return () => {
      cancelled = true;
      ctrl.abort();
      if (createdUrl) URL.revokeObjectURL(createdUrl);
    };
  }, [att.path, client]);

  const caption = att.name && !att.name.startsWith('clip-') ? att.name : `Image #${index + 1}`;

  return (
    <button
      type="button"
      className="mx-msg-img-tile"
      title={caption}
      disabled={!blobUrl}
      onClick={() => {
        if (blobUrl) onPreviewImage(blobUrl, caption);
      }}
    >
      {blobUrl ? (
        <img src={blobUrl} alt={caption} />
      ) : failed ? (
        <>
          <ChatGlyph name="image" size={18} style={{ color: 'var(--mx-subtext)' }} />
          <span>{caption}</span>
        </>
      ) : (
        <Skeleton width="100%" height="100%" radius={8} />
      )}
    </button>
  );
}

export const MessageBubble = memo(function MessageBubble({
  t,
  msg,
  detail,
  hideActivity = false,
  connected = false,
  isBusy = false,
  loadingThread = false,
  searchMatch = false,
  searchActive = false,
  searchQuery = '',
  client,
  onPreviewImage,
  onOpenAttachment,
  onOpenPreviewLink,
  onOpenFileLink,
  onStreamingAdvance,
  onEditAndResend,
  onForkFromMessage,
  bookmarked = false,
  onToggleBookmark,
  browserPreview = null,
  onOpenComputerView,
  onLoadTurnActivity,
  onToast,
}: MessageBubbleProps) {
  const [copied, setCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  const handleCopyMarkdown = () => {
    const textToCopy = msg.role === 'user' ? parseBrowserTargetBlock(msg.text).cleanText : msg.text;
    if (!textToCopy) return;
    const write = navigator.clipboard?.writeText(textToCopy);
    if (!write) {
      onToast?.(t.copyFailed, true);
      return;
    }
    void write
      .then(() => {
        setCopied(true);
        onToast?.(t.copiedMarkdownToast);
        if (copyTimerRef.current !== null) {
          window.clearTimeout(copyTimerRef.current);
        }
        copyTimerRef.current = window.setTimeout(() => {
          copyTimerRef.current = null;
          setCopied(false);
        }, 1600);
      })
      .catch(() => {
        onToast?.(t.copyFailed, true);
      });
  };

  const searchCls = searchActive
    ? ' mx-msg-search-active'
    : searchMatch
      ? ' mx-msg-search-match'
      : '';
  const nativeMessageId = msg.nativeMessageId?.trim() || '';
  const canFork =
    !msg.streaming &&
    Boolean(nativeMessageId) &&
    connected &&
    !isBusy &&
    !loadingThread &&
    Boolean(onForkFromMessage);
  const isAssistant = msg.role !== 'system' && msg.role !== 'error' && msg.role !== 'user';
  const displayedText = useSmoothStreamingText(
    msg.id,
    msg.text,
    Boolean(isAssistant && msg.streaming),
    onStreamingAdvance,
  );
  const markdownSplitRef = useRef<{ msgId: string; state: IncrementalStreamingMarkdownState } | null>(null);
  const markdownSplit = useMemo(() => {
    if (!isAssistant || !msg.streaming || !displayedText) {
      markdownSplitRef.current = null;
      return null;
    }
    const prev = markdownSplitRef.current?.msgId === msg.id ? markdownSplitRef.current.state : null;
    const next = splitStreamingMarkdownIncremental(displayedText, prev);
    markdownSplitRef.current = { msgId: msg.id, state: next };
    return next;
  }, [isAssistant, msg.id, msg.streaming, displayedText]);
  const activeQuery = (searchMatch || searchActive) ? searchQuery.trim() : '';
  const markdownComponents = useModexMarkdownComponents(t, onOpenPreviewLink, onOpenFileLink, activeQuery, searchActive);

  if (msg.role === 'system' || msg.role === 'error') {
    return (
      <div
        data-message-id={msg.id}
        className={`mx-msg-system${msg.role === 'error' ? ' mx-callout-danger' : ''}${searchCls}`}
      >
        {activeQuery ? renderHighlightedText(msg.text, activeQuery, searchActive) : msg.text}
      </div>
    );
  }

  if (msg.role === 'user') {
    const imgAtts = msg.attachments.filter((a) => a.kind === 'image');
    const fileAtts = msg.attachments.filter((a) => a.kind !== 'image');
    const parsedBrowser = parseBrowserTargetBlock(msg.text);
    const mergedTabs = [...(msg.browserTabs ?? []), ...parsedBrowser.tabs].filter(
      (tab, idx, arr) =>
        arr.findIndex((other) => (other.tabId || other.marker || other.title) === (tab.tabId || tab.marker || tab.title)) === idx,
    );
    const cleanUserText = parsedBrowser.cleanText;
    return (
      <div data-message-id={msg.id} className="mx-msg-user-wrap">
        <div className={`mx-msg-user${searchCls}`}>
          {(mergedTabs.length > 0 || parsedBrowser.pickedElements.length > 0) && (
            <div className="mx-att-row" style={{ marginBottom: imgAtts.length > 0 || fileAtts.length > 0 || cleanUserText ? 8 : 0 }}>
              {mergedTabs.map((tab) => {
                const label = browserTabDisplayName(tab.title, tab.url, tab.tabId);
                return (
                  <span
                    key={tab.tabId || tab.marker || label}
                    className="mx-att-chip"
                    title={tab.url || label}
                    style={{ maxWidth: 260, display: 'inline-flex', alignItems: 'center', gap: 6 }}
                  >
                    <BrowserBrandIcon brand={tab.brand} size={13} />
                    <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{label}</span>
                  </span>
                );
              })}
              {parsedBrowser.pickedElements.map((el) => {
                const label = pickedElementDisplayLabel(el);
                return (
                  <span
                    key={el.id}
                    className="mx-att-chip"
                    title={`${el.selector}${el.width > 0 ? ` · ${el.width}×${el.height}` : ''}`}
                    style={{ maxWidth: 260, display: 'inline-flex', alignItems: 'center', gap: 5 }}
                  >
                    <Crosshair size={12} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
                    <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{label}</span>
                  </span>
                );
              })}
            </div>
          )}
          {imgAtts.length > 0 && (
            <div className="mx-msg-img-grid" style={{ marginBottom: fileAtts.length > 0 || cleanUserText ? 8 : 0 }}>
              {imgAtts.map((att, idx) => (
                <ImageAttachmentTile
                  key={`${att.path}-${idx}`}
                  att={att}
                  index={idx}
                  client={client}
                  onPreviewImage={onPreviewImage}
                />
              ))}
            </div>
          )}
          {fileAtts.length > 0 && (
            <div className="mx-att-row" style={{ marginBottom: cleanUserText ? 8 : 0 }}>
              {fileAtts.map((att, idx) => {
                const targetName = att.name || att.path || 'Attachment';
                const isVid = isVideoExtension(targetName);
                const isCode = !isVid && detectLanguageFromPath(targetName) !== 'text';
                const icon = isVid ? (
                  <Film size={13} style={{ color: 'var(--mx-warning)' }} />
                ) : isCode ? (
                  <FileCode2 size={13} style={{ color: 'var(--mx-accent)' }} />
                ) : (
                  <ChatGlyph name="file" size={13} style={{ color: 'var(--mx-accent)' }} />
                );
                if (onOpenAttachment && att.path) {
                  return (
                    <button
                      key={`${att.path}-${idx}`}
                      type="button"
                      className="mx-att-chip clickable"
                      title={att.path || att.name}
                      onClick={() => onOpenAttachment(att)}
                    >
                      {icon}
                      <span>{att.name || 'Attachment'}</span>
                    </button>
                  );
                }
                return (
                  <span key={`${att.path}-${idx}`} className="mx-att-chip" title={att.path || att.name}>
                    {icon}
                    <span>{att.name || 'Attachment'}</span>
                  </span>
                );
              })}
            </div>
          )}
          {cleanUserText && (
            <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>
              {activeQuery ? renderHighlightedText(cleanUserText, activeQuery, searchActive) : cleanUserText}
            </div>
          )}
        </div>
        {(cleanUserText || mergedTabs.length > 0) && (
          <div className="mx-msg-actions mx-msg-user-actions">
            <div className="mx-msg-user-actions-pill">
              {onToggleBookmark && (
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26, color: bookmarked ? 'var(--mx-warning)' : 'var(--mx-subtext)' }}
                  title={bookmarked ? t.bookmarkRemove : t.bookmarkAdd}
                  aria-label={bookmarked ? t.bookmarkRemove : t.bookmarkAdd}
                  aria-pressed={bookmarked}
                  onClick={() => onToggleBookmark(msg)}
                >
                  <Star size={13} fill={bookmarked ? 'currentColor' : 'none'} aria-hidden="true" />
                </button>
              )}
              {onEditAndResend && (
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26, color: 'var(--mx-subtext)' }}
                  title={t.editAndResend}
                  aria-label={t.editAndResend}
                  onClick={() => onEditAndResend(cleanUserText)}
                >
                  <ChatGlyph name="edit" size={13} />
                </button>
              )}
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 26, height: 26, color: 'var(--mx-subtext)' }}
                title={copied ? t.copied : t.copyMarkdown}
                aria-label={copied ? t.copied : t.copy}
                onClick={handleCopyMarkdown}
              >
                {copied ? <ChatGlyph name="check" size={13} /> : <ChatGlyph name="copy" size={13} />}
              </button>
            </div>
          </div>
        )}
      </div>
    );
  }

  const markdownText = msg.streaming ? displayedText : msg.text;
  if (hideActivity && !markdownText.trim()) {
    return null;
  }

  return (
    <div data-message-id={msg.id} className={`mx-msg-assistant${searchCls}`}>
      {!hideActivity && (
        <ActivitySteps
          t={t}
          tools={msg.tools}
          turnSummary={msg.turnSummary}
          onLoadTurnActivity={onLoadTurnActivity}
          durationMs={msg.durationMs}
          detail={detail}
          streaming={msg.streaming}
          searchQuery={searchQuery}
          searchActive={searchActive}
          browserPreview={browserPreview}
          onOpenComputerView={onOpenComputerView}
        />
      )}
      {!hideActivity && !msg.streaming && !markdownText.trim() && (msg.tools.some((tool) => tool.kind !== 'agent') || Boolean(msg.turnSummary)) && (
        <div className="mx-empty-reply-hint" role="note">
          {t.emptyTurnNoTextHint}
        </div>
      )}
      {markdownText && (
        <div className="mx-markdown">
          {markdownSplit ? (
            <>
              {markdownSplit.stableBlocks.map((block, idx) => (
                <MarkdownChunk key={idx} content={block} components={markdownComponents} />
              ))}
              {markdownSplit.activeTail && (
                <MarkdownChunk key="tail" content={markdownSplit.activeTail} components={markdownComponents} />
              )}
            </>
          ) : (
            <MarkdownChunk content={msg.text} components={markdownComponents} />
          )}
        </div>
      )}
      {!msg.streaming && (msg.text || canFork) && (
        <div className="mx-msg-actions">
          {msg.text && onToggleBookmark && (
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 26, height: 26, color: bookmarked ? 'var(--mx-warning)' : 'var(--mx-subtext)' }}
              title={bookmarked ? t.bookmarkRemove : t.bookmarkAdd}
              aria-label={bookmarked ? t.bookmarkRemove : t.bookmarkAdd}
              aria-pressed={bookmarked}
              onClick={() => onToggleBookmark(msg)}
            >
              <Star size={13} fill={bookmarked ? 'currentColor' : 'none'} aria-hidden="true" />
            </button>
          )}
          {canFork && (
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 26, height: 26, color: 'var(--mx-subtext)' }}
              title={t.forkFromHere}
              aria-label={t.forkFromHere}
              onClick={() => onForkFromMessage?.(nativeMessageId)}
            >
              <ChatGlyph name="fork" size={13} />
            </button>
          )}
          {msg.text && (
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 26, height: 26, color: 'var(--mx-subtext)' }}
              title={copied ? t.copied : t.copyMarkdown}
              aria-label={copied ? t.copied : t.copy}
              onClick={handleCopyMarkdown}
            >
              {copied ? <ChatGlyph name="check" size={13} /> : <ChatGlyph name="copy" size={13} />}
            </button>
          )}
        </div>
      )}
    </div>
  );
});
