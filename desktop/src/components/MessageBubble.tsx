import { useEffect, useState } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { Check, Copy, FileText } from 'lucide-react';
import { ActivitySteps } from './ActivitySteps';
import type { Dict } from '../i18n/strings';
import type { AttachmentItem, ChatMessage, DetailLevel } from '../lib/types';
import { roleColorVar, tokenizeCodeLine } from '../lib/syntax';
import type { ModexWSClient } from '../lib/wsClient';

interface MessageBubbleProps {
  t: Dict;
  msg: ChatMessage;
  detail: DetailLevel;
  client: ModexWSClient | null;
}

function AttachmentPreviewChip({
  att,
  client,
}: {
  att: AttachmentItem;
  client: ModexWSClient | null;
}) {
  const [blobUrl, setBlobUrl] = useState<string>('');

  useEffect(() => {
    if (att.kind !== 'image' || !client || !att.path) return;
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
      .catch(() => undefined);
    return () => {
      cancelled = true;
      ctrl.abort();
      if (createdUrl) URL.revokeObjectURL(createdUrl);
    };
  }, [att.kind, att.path, client]);

  return (
    <span className="mx-att-chip" title={att.path || att.name}>
      {att.kind === 'image' && blobUrl ? (
        <img className="mx-att-thumb" src={blobUrl} alt={att.name || 'image'} />
      ) : (
        <FileText size={13} style={{ color: 'var(--mx-accent)' }} />
      )}
      <span>{att.name || 'Attachment'}</span>
    </span>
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

export function MessageBubble({ t, msg, detail, client }: MessageBubbleProps) {
  const [copied, setCopied] = useState(false);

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
    return (
      <div className="mx-msg-user">
        {msg.attachments.length > 0 && (
          <div className="mx-att-row" style={{ marginBottom: msg.text ? 8 : 0 }}>
            {msg.attachments.map((att, idx) => (
              <AttachmentPreviewChip key={`${att.path}-${idx}`} att={att} client={client} />
            ))}
          </div>
        )}
        {msg.text && <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{msg.text}</div>}
      </div>
    );
  }

  return (
    <div className="mx-msg-assistant">
      <ActivitySteps t={t} tools={msg.tools} detail={detail} streaming={msg.streaming} />
      {msg.text && (
        <div className="mx-markdown">
          <ReactMarkdown
            remarkPlugins={[remarkGfm]}
            components={{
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
            }}
          >
            {msg.text}
          </ReactMarkdown>
        </div>
      )}
      {msg.text && !msg.streaming && (
        <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 4 }}>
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
}
