import { memo, useMemo, useState } from 'react';
import ReactMarkdown, { defaultUrlTransform, type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { FileCode2 } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { parseFileLinkHref, type ParsedFileLink } from '../lib/fileLinks';
import { isTauriRuntime } from '../lib/bridgeConfig';
import { parseLocalPreviewUrl } from '../lib/previewModel';
import { roleColorVar, tokenizeCode } from '../lib/syntax';
import { isExternalHttpUrl, openExternalUrl } from '../lib/tauriNative';

export const REMARK_PLUGINS = [remarkGfm];

export function CodeBlock({
  code,
  lang,
  t,
}: {
  code: string;
  lang: string;
  t: Dict;
}) {
  const [copied, setCopied] = useState(false);
  const trimmed = code.replace(/\n$/, '');
  const tokenizedLines = useMemo(() => tokenizeCode(trimmed, lang), [trimmed, lang]);

  const doCopy = () => {
    const write = navigator.clipboard?.writeText(trimmed);
    if (!write) return;
    void write
      .then(() => {
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1600);
      })
      .catch(() => undefined);
  };

  return (
    <div className="mx-codeblock">
      <div className="mx-codeblock-head">
        <span className="mono">{lang || 'text'}</span>
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 24, height: 24 }}
          title={copied ? t.copied : t.copy}
          aria-label={copied ? t.copied : t.copy}
          onClick={doCopy}
        >
          {copied ? <ChatGlyph name="check" size={12} /> : <ChatGlyph name="copy" size={12} />}
        </button>
      </div>
      <pre>
        <code>
          {tokenizedLines.map((tokens, idx) => (
            <div key={idx}>
              {tokens.map((tok, tidx) => {
                const color = roleColorVar(tok.role);
                return (
                  <span key={tidx} style={color ? { color } : undefined}>
                    {tok.text}
                  </span>
                );
              })}
              {tokens.length === 0 || (tokens.length === 1 && tokens[0].text.length === 0) ? '\n' : null}
            </div>
          ))}
        </code>
      </pre>
    </div>
  );
}

export function useModexMarkdownComponents(
  t: Dict,
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void,
  onOpenFileLink?: (link: ParsedFileLink) => void,
): Components {
  return useMemo<Components>(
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
        const fileLink = rawHref && onOpenFileLink ? parseFileLinkHref(rawHref) : null;
        if (fileLink && onOpenFileLink) {
          const lineHint = fileLink.lineStart
            ? `:${fileLink.lineStart}${fileLink.lineEnd && fileLink.lineEnd !== fileLink.lineStart ? `-${fileLink.lineEnd}` : ''}`
            : '';
          return (
            <a
              href={rawHref}
              className="mx-file-link"
              title={`${fileLink.path}${lineHint}`}
              onClick={(e) => {
                e.preventDefault();
                onOpenFileLink(fileLink);
              }}
            >
              <FileCode2 size={12} aria-hidden="true" />
              <span>{children}</span>
            </a>
          );
        }
        return (
          <a
            href={rawHref || undefined}
            target="_blank"
            rel="noopener noreferrer"
            onClick={(e) => {
              if (isTauriRuntime() && rawHref && isExternalHttpUrl(rawHref)) {
                e.preventDefault();
                void openExternalUrl(rawHref);
              }
            }}
          >
            {children}
          </a>
        );
      },
      img({ src, alt }) {
        const raw = typeof src === 'string' ? src.trim() : '';
        const safe = /^(https:|blob:|data:image\/(png|jpeg|jpg|gif|webp|bmp|avif);)/i.test(raw);
        if (!safe) {
          return <span className="mono" style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{alt || '[image blocked]'}</span>;
        }
        return <img src={raw} alt={alt || ''} loading="lazy" style={{ maxWidth: '100%', borderRadius: 'var(--mx-r-md)' }} />;
      },
    }),
    [t, onOpenPreviewLink, onOpenFileLink],
  );
}

export function modexMarkdownUrlTransform(url: string): string {
  const trimmed = url.trim();
  if (/^file:\/\/(?:\/|localhost\/)/i.test(trimmed) && !/[\r\n\0]/.test(trimmed)) {
    return trimmed;
  }
  return defaultUrlTransform(url);
}

export const MarkdownChunk = memo(function MarkdownChunk({
  content,
  components,
}: {
  content: string;
  components: Components;
}) {
  return (
    <ReactMarkdown remarkPlugins={REMARK_PLUGINS} components={components} urlTransform={modexMarkdownUrlTransform}>
      {content}
    </ReactMarkdown>
  );
});

export const MarkdownText = memo(function MarkdownText({
  text,
  t,
  onOpenPreviewLink,
  onOpenFileLink,
  className = 'mx-markdown',
  style,
}: {
  text: string;
  t: Dict;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  className?: string;
  style?: React.CSSProperties;
}) {
  const components = useModexMarkdownComponents(t, onOpenPreviewLink, onOpenFileLink);
  if (!text) return null;
  return (
    <div className={className} style={style}>
      <MarkdownChunk content={text} components={components} />
    </div>
  );
});
