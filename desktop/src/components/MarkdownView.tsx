import { Suspense, createContext, lazy, memo, useContext, useMemo, useState } from 'react';
import ReactMarkdown, { defaultUrlTransform, type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { FileCode2 } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { parseFileLinkHref, type ParsedFileLink } from '../lib/fileLinks';
import { highlightReactChildren, renderHighlightedText } from '../lib/highlightMatches';
import { isTauriRuntime } from '../lib/bridgeConfig';
import { parseLocalPreviewUrl } from '../lib/previewModel';
import { roleColorVar, tokenizeCode } from '../lib/syntax';
import { isExternalHttpUrl, openExternalUrl } from '../lib/tauriNative';

export const REMARK_PLUGINS = [remarkGfm];

const MermaidDiagram = lazy(() => import('./MermaidDiagram'));

export function CodeBlock({
  code,
  lang,
  t,
  searchQuery = '',
  searchActive = false,
}: {
  code: string;
  lang: string;
  t: Dict;
  searchQuery?: string;
  searchActive?: boolean;
}) {
  const [copied, setCopied] = useState(false);
  const trimmed = code.replace(/\n$/, '');
  const tokenizedLines = useMemo(() => tokenizeCode(trimmed, lang), [trimmed, lang]);
  const needle = searchQuery.trim();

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
                    {needle ? renderHighlightedText(tok.text, needle, searchActive) : tok.text}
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

const InsideMarkdownLinkContext = createContext(false);

function InlineCodeElement({
  children,
  rawText,
  onOpenFileLink,
  hl,
}: {
  children: React.ReactNode;
  rawText: string;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  hl: (c: React.ReactNode) => React.ReactNode;
}) {
  const insideLink = useContext(InsideMarkdownLinkContext);
  const trimmed = rawText.trim();
  const inlineFile =
    !insideLink && onOpenFileLink && trimmed && !/\s/.test(trimmed)
      ? parseFileLinkHref(trimmed)
      : null;
  if (inlineFile && onOpenFileLink) {
    const lineHint = inlineFile.lineStart
      ? `:${inlineFile.lineStart}${inlineFile.lineEnd && inlineFile.lineEnd !== inlineFile.lineStart ? `-${inlineFile.lineEnd}` : ''}`
      : '';
    return (
      <code
        role="button"
        tabIndex={0}
        className="mx-inline-code mx-file-link"
        title={`${inlineFile.path}${lineHint}`}
        onClick={(e) => {
          e.preventDefault();
          onOpenFileLink(inlineFile);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            onOpenFileLink(inlineFile);
          }
        }}
      >
        {hl(children)}
      </code>
    );
  }
  return <code className="mx-inline-code">{hl(children)}</code>;
}

export function useModexMarkdownComponents(
  t: Dict,
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void,
  onOpenFileLink?: (link: ParsedFileLink) => void,
  searchQuery = '',
  searchActive = false,
): Components {
  const q = searchQuery.trim();
  return useMemo<Components>(() => {
    const hl = (children: React.ReactNode) =>
      q ? highlightReactChildren(children, q, searchActive) : children;
    const base: Components = {
      code({ className, children }) {
        const match = /language-([^\s]+)/.exec(className || '');
        const text = String(children ?? '');
        const isBlock = Boolean(match) || text.includes('\n');
        if (!isBlock) {
          return (
            <InlineCodeElement rawText={text} onOpenFileLink={onOpenFileLink} hl={hl}>
              {children}
            </InlineCodeElement>
          );
        }
        const lang = match?.[1] ?? '';
        if (lang.toLowerCase() === 'mermaid') {
          return (
            <Suspense fallback={<CodeBlock code={text} lang="mermaid" t={t} searchQuery={q} searchActive={searchActive} />}>
              <MermaidDiagram code={text} t={t} searchQuery={q} searchActive={searchActive} />
            </Suspense>
          );
        }
        return <CodeBlock code={text} lang={lang} t={t} searchQuery={q} searchActive={searchActive} />;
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
              {hl(children)}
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
              <InsideMarkdownLinkContext.Provider value={true}>
                <span>{hl(children)}</span>
              </InsideMarkdownLinkContext.Provider>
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
            {hl(children)}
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
    };
    if (!q) return base;
    return {
      ...base,
      p: ({ children }) => <p>{hl(children)}</p>,
      li: ({ children }) => <li>{hl(children)}</li>,
      blockquote: ({ children }) => <blockquote>{hl(children)}</blockquote>,
      h1: ({ children }) => <h1>{hl(children)}</h1>,
      h2: ({ children }) => <h2>{hl(children)}</h2>,
      h3: ({ children }) => <h3>{hl(children)}</h3>,
      h4: ({ children }) => <h4>{hl(children)}</h4>,
      h5: ({ children }) => <h5>{hl(children)}</h5>,
      h6: ({ children }) => <h6>{hl(children)}</h6>,
      td: ({ children }) => <td>{hl(children)}</td>,
      th: ({ children }) => <th>{hl(children)}</th>,
      strong: ({ children }) => <strong>{hl(children)}</strong>,
      em: ({ children }) => <em>{hl(children)}</em>,
      del: ({ children }) => <del>{hl(children)}</del>,
    };
  }, [t, onOpenPreviewLink, onOpenFileLink, q, searchActive]);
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
