import { memo, useEffect, useMemo, useState } from 'react';
import ReactMarkdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { Check, Copy, FileText, Image as ImageIcon } from 'lucide-react';
import { ActivitySteps } from './ActivitySteps';
import { Skeleton } from './Skeleton';
import type { Dict } from '../i18n/strings';
import type { AttachmentItem, ChatMessage, DetailLevel } from '../lib/types';
import { parseLocalPreviewUrl } from '../lib/previewModel';
import { splitStreamingMarkdown, useSmoothStreamingText } from '../lib/streamingPacer';
import { roleColorVar, tokenizeCodeLine } from '../lib/syntax';
import type { ModexWSClient } from '../lib/wsClient';

const REMARK_PLUGINS = [remarkGfm];

const MarkdownChunk = memo(function MarkdownChunk({
  content,
  components,
}: {
  content: string;
  components: Components;
}) {
  return (
    <ReactMarkdown remarkPlugins={REMARK_PLUGINS} components={components}>
      {content}
    </ReactMarkdown>
  );
});

interface MessageBubbleProps {
  t: Dict;
  msg: ChatMessage;
  detail: DetailLevel;
  client: ModexWSClient | null;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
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
          <ImageIcon size={18} style={{ color: 'var(--mx-subtext)' }} />
          <span>{caption}</span>
        </>
      ) : (
        <Skeleton width="100%" height="100%" radius={8} />
      )}
    </button>
  );
}

function CodeBlock({
  code,
  lang,
  t,
}: {
  code: string;
  lang: string;
  t: Dict;
}) {
  const [copied, setCopied] = useState(false);
  const lines = code.replace(/\n$/, '').split('\n');

  const doCopy = () => {
    navigator.clipboard?.writeText(code).catch(() => undefined);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1600);
  };

  return (
    <div className="mx-codeblock">
      <div className="mx-codeblock-head">
        <span className="mono">{lang || 'text'}</span>
        <button type="button" className="mx-btn mx-btn-sm" style={{ height: 22, padding: '0 6px', fontSize: 11 }} onClick={doCopy}>
          {copied ? <Check size={12} /> : <Copy size={12} />}
          <span>{copied ? t.copied : t.copy}</span>
        </button>
      </div>
      <pre>
        <code>
          {lines.map((line, idx) => (
            <div key={idx}>
              {tokenizeCodeLine(line, lang).map((tok, tidx) => {
                const color = roleColorVar(tok.role);
                return (
                  <span key={tidx} style={color ? { color } : undefined}>
                    {tok.text}
                  </span>
                );
              })}
              {line.length === 0 ? '\n' : null}
            </div>
          ))}
        </code>
      </pre>
    </div>
  );
}

export const MessageBubble = memo(function MessageBubble({
  t,
  msg,
  detail,
  client,
  onPreviewImage,
  onOpenPreviewLink,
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
  const markdownComponents = useMemo<Components>(
    () => ({
      code({ className, children }) {
        const match = /language-([^\s]+)/.exec(className || '');
        const text = String(children ?? '');
        const isBlock = Boolean(match) || text.includes('\n');
        if (!isBlock) {
          return <code className="mx-inline-code">{children}</code>;
        }
        return <CodeBlock code={text} lang={match?.[1] ?? ''} t={t} />;
      },
      pre({ children }) {
        return <>{children}</>;
      },
      a({ href, children }) {
        const rawHref = typeof href === 'string' ? href.trim() : '';
        const localTarget = rawHref ? parseLocalPreviewUrl(rawHref) : null;
        if (localTarget && onOpenPreviewLink) {
          return (
            <a
              href={rawHref}
              title="Open in Modex Live Preview"
              onClick={(e) => {
                e.preventDefault();
                onOpenPreviewLink(localTarget);
              }}
            >
              {children}
            </a>
          );
        }
        return (
          <a href={rawHref || undefined} target="_blank" rel="noreferrer">
            {children}
          </a>
        );
      },
    }),
    [t, onOpenPreviewLink],
  );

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
            {fileAtts.map((att, idx) => (
              <span key={`${att.path}-${idx}`} className="mx-att-chip" title={att.path || att.name}>
                <FileText size={13} style={{ color: 'var(--mx-accent)' }} />
                <span>{att.name || 'Attachment'}</span>
              </span>
            ))}
          </div>
        )}
        {msg.text && <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{msg.text}</div>}
      </div>
    );
  }

  const hasRunningTool = msg.tools.some((x) => x.status === 'running');
  if (detail === 'vibe' && !msg.text.trim() && msg.attachments.length === 0 && !msg.streaming && !hasRunningTool) {
    return null;
  }

  const markdownText = msg.streaming ? displayedText : msg.text;

  return (
    <div className="mx-msg-assistant">
      <ActivitySteps t={t} tools={msg.tools} detail={detail} streaming={msg.streaming} />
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
            className="mx-btn mx-btn-sm"
            style={{ height: 24, fontSize: 11, color: 'var(--mx-subtext)' }}
            onClick={() => {
              navigator.clipboard?.writeText(msg.text).catch(() => undefined);
              setCopied(true);
              window.setTimeout(() => setCopied(false), 1600);
            }}
          >
            {copied ? <Check size={12} /> : <Copy size={12} />}
            <span>{copied ? t.copied : t.copy}</span>
          </button>
        </div>
      )}
    </div>
  );
});
