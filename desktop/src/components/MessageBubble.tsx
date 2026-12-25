import { memo, useEffect, useMemo, useState } from 'react';
import { FileCode2, Film } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import { ActivitySteps } from './ActivitySteps';
import { MarkdownChunk, useModexMarkdownComponents } from './MarkdownView';
import { Skeleton } from './Skeleton';
import type { Dict } from '../i18n/strings';
import type { ParsedFileLink } from '../lib/fileLinks';
import { detectLanguageFromPath, isVideoExtension } from '../lib/syntax';
import type { AttachmentItem, ChatMessage, DetailLevel } from '../lib/types';
import { splitStreamingMarkdown, useSmoothStreamingText } from '../lib/streamingPacer';
import type { ModexWSClient } from '../lib/wsClient';

interface MessageBubbleProps {
  t: Dict;
  msg: ChatMessage;
  detail?: DetailLevel;
  hideActivity?: boolean;
  client: ModexWSClient | null;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenAttachment?: (att: AttachmentItem) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  onStreamingAdvance?: () => void;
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
  client,
  onPreviewImage,
  onOpenAttachment,
  onOpenPreviewLink,
  onOpenFileLink,
  onStreamingAdvance,
}: MessageBubbleProps) {
  const [copied, setCopied] = useState(false);
  const isAssistant = msg.role !== 'system' && msg.role !== 'error' && msg.role !== 'user';
  const displayedText = useSmoothStreamingText(
    msg.id,
    msg.text,
    Boolean(isAssistant && msg.streaming),
    onStreamingAdvance,
  );
  const markdownSplit = useMemo(
    () => (isAssistant && msg.streaming && displayedText ? splitStreamingMarkdown(displayedText) : null),
    [isAssistant, msg.streaming, displayedText],
  );
  const markdownComponents = useModexMarkdownComponents(t, onOpenPreviewLink, onOpenFileLink);

  if (msg.role === 'system' || msg.role === 'error') {
    return (
      <div
        className="mx-msg-system"
        style={
          msg.role === 'error'
            ? { background: 'var(--mx-error-container)', borderColor: 'var(--mx-danger)', color: 'var(--mx-danger)' }
            : undefined
        }
      >
        {msg.text}
      </div>
    );
  }

  if (msg.role === 'user') {
    const imgAtts = msg.attachments.filter((a) => a.kind === 'image');
    const fileAtts = msg.attachments.filter((a) => a.kind !== 'image');
    return (
      <div className="mx-msg-user">
        {imgAtts.length > 0 && (
          <div className="mx-msg-img-grid" style={{ marginBottom: fileAtts.length > 0 || msg.text ? 8 : 0 }}>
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
          <div className="mx-att-row" style={{ marginBottom: msg.text ? 8 : 0 }}>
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
        {msg.text && <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{msg.text}</div>}
      </div>
    );
  }

  const markdownText = msg.streaming ? displayedText : msg.text;
  if (hideActivity && !markdownText.trim()) {
    return null;
  }

  return (
    <div className="mx-msg-assistant">
      {!hideActivity && (
        <ActivitySteps
          t={t}
          tools={msg.tools}
          durationMs={msg.durationMs}
          detail={detail}
          streaming={msg.streaming}
        />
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
      {msg.text && !msg.streaming && (
        <div className="mx-msg-actions">
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            style={{ width: 26, height: 26, color: 'var(--mx-subtext)' }}
            title={copied ? t.copied : t.copy}
            aria-label={copied ? t.copied : t.copy}
            onClick={() => {
              const write = navigator.clipboard?.writeText(msg.text);
              if (!write) return;
              void write
                .then(() => {
                  setCopied(true);
                  window.setTimeout(() => setCopied(false), 1600);
                })
                .catch(() => undefined);
            }}
          >
            {copied ? <ChatGlyph name="check" size={13} /> : <ChatGlyph name="copy" size={13} />}
          </button>
        </div>
      )}
    </div>
  );
});
