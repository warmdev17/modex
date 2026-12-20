import { memo, useMemo, useState } from 'react';
import ReactMarkdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { parseLocalPreviewUrl } from '../lib/previewModel';
import { roleColorVar, tokenizeCode } from '../lib/syntax';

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
    navigator.clipboard?.writeText(code).catch(() => undefined);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1600);
  };

  return (
    <div className="mx-codeblock">
      <div className="mx-codeblock-head">
        <span className="mono">{lang || 'text'}</span>
        <button type="button" className="mx-btn mx-btn-sm" style={{ height: 22, padding: '0 6px', fontSize: 11 }} onClick={doCopy}>
          {copied ? <ChatGlyph name="check" size={12} /> : <ChatGlyph name="copy" size={12} />}
          <span>{copied ? t.copied : t.copy}</span>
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
        return (
          <a href={rawHref || undefined} target="_blank" rel="noreferrer">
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
        return <img src={raw} alt={alt || ''} loading="lazy" style={{ maxWidth: '100%', borderRadius: 8 }} />;
      },
    }),
    [t, onOpenPreviewLink],
  );
}

export const MarkdownChunk = memo(function MarkdownChunk({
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

export const MarkdownText = memo(function MarkdownText({
  text,
  t,
  onOpenPreviewLink,
  className = 'mx-markdown',
  style,
}: {
  text: string;
  t: Dict;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  className?: string;
  style?: React.CSSProperties;
}) {
  const components = useModexMarkdownComponents(t, onOpenPreviewLink);
  if (!text) return null;
  return (
    <div className={className} style={style}>
      <MarkdownChunk content={text} components={components} />
    </div>
  );
});
