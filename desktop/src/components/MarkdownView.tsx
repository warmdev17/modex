import {
  Children,
  Suspense,
  cloneElement,
  createContext,
  isValidElement,
  lazy,
  memo,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentType,
  type ReactElement,
  type ReactNode,
} from 'react';
import ReactMarkdown, { defaultUrlTransform, type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  AlertCircle,
  AlertTriangle,
  Check,
  ChevronRight,
  Copy,
  FileCode2,
  Info,
  Lightbulb,
  OctagonAlert,
} from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { parseFileLinkHref, type ParsedFileLink } from '../lib/fileLinks';
import { highlightReactChildren, renderHighlightedText } from '../lib/highlightMatches';
import {
  MAX_DETAILS_DEPTH,
  parseCalloutHeader,
  splitDetailsSegments,
  tableToCsv,
  tableToMarkdown,
  type CalloutKind,
} from '../lib/markdownExtensions';
import { isTauriRuntime } from '../lib/bridgeConfig';
import { parseLocalPreviewUrl } from '../lib/previewModel';
import { includesNormalizedSearch } from '../lib/searchNormalize';
import { roleColorVar, tokenizeCode } from '../lib/syntax';
import { isExternalHttpUrl, openExternalUrl } from '../lib/tauriNative';

export const REMARK_PLUGINS = [remarkGfm];

const MermaidDiagram = lazy(() => import('./MermaidDiagram'));

const CALLOUT_ICONS: Record<CalloutKind, ComponentType<{ size?: number; className?: string; 'aria-hidden'?: boolean | 'true' | 'false' }>> = {
  note: Info,
  tip: Lightbulb,
  important: AlertCircle,
  warning: AlertTriangle,
  caution: OctagonAlert,
};

interface MarkdownComponentsMeta {
  copiedLabel: string;
  tableLabel: string;
  copyMdLabel: string;
  copyCsvLabel: string;
  copyMdAria: string;
  copyCsvAria: string;
  searchQuery: string;
  searchActive: boolean;
}

const COMPONENTS_META = new WeakMap<Components, MarkdownComponentsMeta>();

interface ExtractedCallout {
  kind: CalloutKind;
  title: ReactNode[];
  titleText: string;
  body: ReactNode[];
}

const CALLOUT_PREFIX_RE = /^[ \t]*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]/i;

function isBreakElement(node: ReactNode): boolean {
  return isValidElement(node) && node.type === 'br';
}

function extractPlainText(nodes: ReactNode[]): string {
  let out = '';
  for (let i = 0; i < nodes.length; i += 1) {
    const node = nodes[i];
    if (typeof node === 'string' || typeof node === 'number') {
      out += String(node);
    } else if (isValidElement<{ children?: ReactNode }>(node) && node.props.children !== undefined) {
      out += extractPlainText(Children.toArray(node.props.children));
    }
  }
  return out;
}

function trimEdgeStringWhitespace(nodes: ReactNode[]): ReactNode[] {
  const out = [...nodes];
  while (out.length > 0 && typeof out[0] === 'string') {
    const trimmed = out[0].replace(/^[ \t]+/, '');
    if (trimmed.length === 0) {
      out.shift();
    } else {
      out[0] = trimmed;
      break;
    }
  }
  while (out.length > 0 && typeof out[out.length - 1] === 'string') {
    const trimmed = (out[out.length - 1] as string).replace(/[ \t\r]+$/, '');
    if (trimmed.length === 0) {
      out.pop();
    } else {
      out[out.length - 1] = trimmed;
      break;
    }
  }
  return out;
}

function highlightDirectStrings(children: ReactNode, query: string, active: boolean): ReactNode {
  const q = query.trim();
  if (!q) return children;
  return Children.map(children, (child) =>
    typeof child === 'string' ? renderHighlightedText(child, q, active) : child,
  );
}

function extractCalloutFromChildren(
  children: ReactNode,
  paragraphType: ComponentType<{ children?: ReactNode }> | null,
): ExtractedCallout | null {
  const nodes = Children.toArray(children);
  const firstIdx = nodes.findIndex((node) => !(typeof node === 'string' && node.trim() === ''));
  if (firstIdx === -1) return null;
  const first = nodes[firstIdx];
  if (!isValidElement<{ children?: ReactNode }>(first)) return null;
  if (first.type !== 'p' && (!paragraphType || first.type !== paragraphType)) return null;

  const pChildren = Children.toArray(first.props.children);
  if (pChildren.length === 0 || typeof pChildren[0] !== 'string') return null;

  const match = CALLOUT_PREFIX_RE.exec(pChildren[0]);
  if (!match) return null;
  const afterMarker = pChildren[0].slice(match[0].length);
  const validBoundary =
    afterMarker.length > 0
      ? /^[ \t\r\n]/.test(afterMarker)
      : pChildren.length === 1 || isBreakElement(pChildren[1]);
  if (!validBoundary) return null;

  const markerInfo = parseCalloutHeader(match[0]);
  if (!markerInfo) return null;

  const rawTitleNodes: ReactNode[] = [];
  const rawBodyNodes: ReactNode[] = [];
  let inBody = false;

  const consumeChunk = (chunk: ReactNode) => {
    if (inBody) {
      rawBodyNodes.push(chunk);
      return;
    }
    if (typeof chunk === 'string') {
      const nlIdx = chunk.indexOf('\n');
      if (nlIdx !== -1) {
        const before = chunk.slice(0, nlIdx).replace(/\r$/, '');
        const after = chunk.slice(nlIdx + 1);
        if (before.length > 0) rawTitleNodes.push(before);
        if (after.length > 0) rawBodyNodes.push(after);
        inBody = true;
      } else if (chunk.length > 0) {
        rawTitleNodes.push(chunk);
      }
      return;
    }
    if (isBreakElement(chunk)) {
      inBody = true;
      return;
    }
    rawTitleNodes.push(chunk);
  };

  if (afterMarker.length > 0) consumeChunk(afterMarker);
  for (let i = 1; i < pChildren.length; i++) {
    consumeChunk(pChildren[i]);
  }

  // Strip a single leading newline left right after a `<br />` title break.
  if (rawBodyNodes.length > 0 && typeof rawBodyNodes[0] === 'string') {
    const cleaned = rawBodyNodes[0].replace(/^\r?\n/, '');
    if (cleaned.length > 0) {
      rawBodyNodes[0] = cleaned;
    } else {
      rawBodyNodes.shift();
    }
  }

  const trimmedTitleNodes = trimEdgeStringWhitespace(rawTitleNodes);
  const extractedTitleText = extractPlainText(trimmedTitleNodes).trim();
  const titleText = extractedTitleText || markerInfo.title;
  const title: ReactNode[] = extractedTitleText ? trimmedTitleNodes : [markerInfo.title];

  const hasVisibleParagraphBody = rawBodyNodes.some(
    (child) => !(typeof child === 'string' && child.trim() === ''),
  );

  const body: ReactNode[] = [];
  if (hasVisibleParagraphBody) {
    body.push(
      cloneElement(first as ReactElement<{ children?: ReactNode }>, undefined, ...rawBodyNodes),
    );
  }
  for (let i = firstIdx + 1; i < nodes.length; i++) {
    const node = nodes[i];
    if (typeof node === 'string' && node.trim() === '') continue;
    body.push(node);
  }
  return {
    kind: markerInfo.kind,
    title,
    titleText,
    body,
  };
}

function extractTableData(table: HTMLTableElement): { headers: string[]; rows: string[][] } {
  const headerRow = table.tHead?.rows?.[0] ?? table.rows?.[0];
  if (!headerRow) return { headers: [], rows: [] };
  const headers = Array.from(headerRow.cells).map((cell) => (cell.textContent ?? '').trim());
  const bodyRows: HTMLTableRowElement[] = [];
  if (table.tHead && table.tBodies.length > 0) {
    for (const tbody of Array.from(table.tBodies)) {
      bodyRows.push(...Array.from(tbody.rows));
    }
  } else {
    bodyRows.push(...Array.from(table.rows).slice(1));
  }
  const rows = bodyRows.map((tr) => Array.from(tr.cells).map((cell) => (cell.textContent ?? '').trim()));
  return { headers, rows };
}

function MarkdownTable({
  children,
  copiedLabel,
  tableLabel,
  copyMdLabel,
  copyCsvLabel,
  copyMdAria,
  copyCsvAria,
}: {
  children: ReactNode;
  copiedLabel: string;
  tableLabel: string;
  copyMdLabel: string;
  copyCsvLabel: string;
  copyMdAria: string;
  copyCsvAria: string;
}) {
  const tableRef = useRef<HTMLTableElement | null>(null);
  const timerRef = useRef<number | null>(null);
  const [copiedKind, setCopiedKind] = useState<'md' | 'csv' | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
    };
  }, []);

  const handleCopy = (kind: 'md' | 'csv') => {
    const table = tableRef.current;
    if (!table) return;
    const { headers, rows } = extractTableData(table);
    const payload = kind === 'md' ? tableToMarkdown(headers, rows) : tableToCsv(headers, rows);
    if (!payload) return;
    const write = navigator.clipboard?.writeText(payload);
    if (!write) return;
    void write
      .then(() => {
        if (timerRef.current !== null) {
          window.clearTimeout(timerRef.current);
        }
        setCopiedKind(kind);
        timerRef.current = window.setTimeout(() => {
          setCopiedKind(null);
          timerRef.current = null;
        }, 1600);
      })
      .catch(() => undefined);
  };

  const mdCopied = copiedKind === 'md';
  const csvCopied = copiedKind === 'csv';

  return (
    <div className="mx-md-table-wrap">
      <div className="mx-md-table-head">
        <span className="mx-md-table-label">{tableLabel}</span>
        <div className="mx-md-table-actions">
          <button
            type="button"
            className={`mx-md-table-copy-btn${mdCopied ? ' copied' : ''}`}
            aria-label={mdCopied ? copiedLabel : copyMdAria}
            onClick={() => handleCopy('md')}
          >
            {mdCopied ? <Check size={12} aria-hidden="true" /> : <Copy size={12} aria-hidden="true" />}
            <span>{mdCopied ? copiedLabel : copyMdLabel}</span>
          </button>
          <button
            type="button"
            className={`mx-md-table-copy-btn${csvCopied ? ' copied' : ''}`}
            aria-label={csvCopied ? copiedLabel : copyCsvAria}
            onClick={() => handleCopy('csv')}
          >
            {csvCopied ? <Check size={12} aria-hidden="true" /> : <Copy size={12} aria-hidden="true" />}
            <span>{csvCopied ? copiedLabel : copyCsvLabel}</span>
          </button>
        </div>
      </div>
      <div className="mx-md-table-scroll">
        <table ref={tableRef}>{children}</table>
      </div>
    </div>
  );
}

function buildSummaryComponents(searchQuery: string, searchActive: boolean): Components {
  const q = searchQuery.trim();
  const hl = (children: ReactNode) => (q ? highlightReactChildren(children, q, searchActive) : children);
  return {
    p: ({ children }) => <span>{hl(children)}</span>,
    code: ({ children }) => <code className="mx-inline-code">{hl(children)}</code>,
    a: ({ children }) => <span>{hl(children)}</span>,
    strong: ({ children }) => <strong>{hl(children)}</strong>,
    em: ({ children }) => <em>{hl(children)}</em>,
    del: ({ children }) => <del>{hl(children)}</del>,
  };
}

function MarkdownDetails({
  summary,
  body,
  defaultOpen,
  components,
  depth,
}: {
  summary: string;
  body: string;
  defaultOpen: boolean;
  components: Components;
  depth: number;
}) {
  const meta = COMPONENTS_META.get(components);
  const q = meta?.searchQuery ?? '';
  const searchActive = meta?.searchActive ?? false;
  const hasSearchMatch = Boolean(
    q && (includesNormalizedSearch(summary, q) || includesNormalizedSearch(body, q)),
  );
  const [open, setOpen] = useState(() => defaultOpen || hasSearchMatch);
  const prevMatchRef = useRef(hasSearchMatch);

  useEffect(() => {
    if (hasSearchMatch && !prevMatchRef.current) {
      setOpen(true);
    }
    prevMatchRef.current = hasSearchMatch;
  }, [hasSearchMatch]);

  const summaryComponents = useMemo(
    () => buildSummaryComponents(q, searchActive),
    [q, searchActive],
  );

  return (
    <details
      className="mx-md-details"
      open={open}
      onToggle={(e) => {
        setOpen(e.currentTarget.open);
      }}
    >
      <summary className="mx-md-details-summary">
        <ChevronRight size={14} className="mx-md-details-chevron" aria-hidden="true" />
        <span className="mx-md-details-summary-text">
          <ReactMarkdown
            remarkPlugins={REMARK_PLUGINS}
            components={summaryComponents}
            urlTransform={modexMarkdownUrlTransform}
          >
            {summary}
          </ReactMarkdown>
        </span>
      </summary>
      {body && (
        <div className="mx-md-details-body">
          <MarkdownChunk content={body} components={components} depth={depth + 1} />
        </div>
      )}
    </details>
  );
}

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
  const copiedLabel = t.copied || 'Copied';
  const tableLabel = t.markdownTable || 'Table';
  const copyMdLabel = t.markdownCopyMd || 'Copy MD';
  const copyCsvLabel = t.markdownCopyCsv || 'Copy CSV';
  const copyMdAria = t.markdownCopyMdAria || 'Copy table as Markdown';
  const copyCsvAria = t.markdownCopyCsvAria || 'Copy table as CSV';
  return useMemo<Components>(() => {
    const hl = (children: ReactNode) =>
      q ? highlightReactChildren(children, q, searchActive) : children;
    const paragraphComponent: ComponentType<{ children?: ReactNode }> | null = q
      ? ({ children }) => <p>{hl(children)}</p>
      : null;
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
      blockquote({ children }) {
        const callout = extractCalloutFromChildren(children, paragraphComponent);
        if (callout) {
          const Icon = CALLOUT_ICONS[callout.kind];
          return (
            <aside
              className="mx-md-callout"
              data-callout={callout.kind}
              role="note"
              aria-label={callout.titleText}
            >
              <div className="mx-md-callout-head">
                <Icon size={15} className="mx-md-callout-icon" aria-hidden="true" />
                <span className="mx-md-callout-title">
                  {highlightDirectStrings(callout.title, q, searchActive)}
                </span>
              </div>
              {callout.body.length > 0 && (
                <div className="mx-md-callout-body">{callout.body}</div>
              )}
            </aside>
          );
        }
        return <blockquote>{q ? highlightDirectStrings(children, q, searchActive) : children}</blockquote>;
      },
      table({ children }) {
        return (
          <MarkdownTable
            copiedLabel={copiedLabel}
            tableLabel={tableLabel}
            copyMdLabel={copyMdLabel}
            copyCsvLabel={copyCsvLabel}
            copyMdAria={copyMdAria}
            copyCsvAria={copyCsvAria}
          >
            {children}
          </MarkdownTable>
        );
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
        if (/^file:\/\/(?:\/|localhost\/)/i.test(rawHref)) {
          return <span>{hl(children)}</span>;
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
    const result: Components = q && paragraphComponent
      ? {
          ...base,
          p: paragraphComponent,
          li: ({ children }) => <li>{hl(children)}</li>,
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
        }
      : base;
    COMPONENTS_META.set(result, {
      copiedLabel,
      tableLabel,
      copyMdLabel,
      copyCsvLabel,
      copyMdAria,
      copyCsvAria,
      searchQuery: q,
      searchActive,
    });
    return result;
  }, [t, copiedLabel, tableLabel, copyMdLabel, copyCsvLabel, copyMdAria, copyCsvAria, onOpenPreviewLink, onOpenFileLink, q, searchActive]);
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
  depth = 0,
}: {
  content: string;
  components: Components;
  depth?: number;
}) {
  const segments = useMemo(
    () =>
      depth < MAX_DETAILS_DEPTH
        ? splitDetailsSegments(content)
        : [{ type: 'markdown' as const, content }],
    [content, depth],
  );
  if (segments.length === 0) return null;
  if (segments.length === 1 && segments[0].type === 'markdown') {
    return (
      <ReactMarkdown remarkPlugins={REMARK_PLUGINS} components={components} urlTransform={modexMarkdownUrlTransform}>
        {segments[0].content}
      </ReactMarkdown>
    );
  }
  return (
    <>
      {segments.map((seg, idx) =>
        seg.type === 'details' ? (
          <MarkdownDetails
            key={`details-${idx}`}
            summary={seg.summary}
            body={seg.body}
            defaultOpen={seg.open}
            components={components}
            depth={depth}
          />
        ) : (
          <ReactMarkdown
            key={`md-${idx}`}
            remarkPlugins={REMARK_PLUGINS}
            components={components}
            urlTransform={modexMarkdownUrlTransform}
          >
            {seg.content}
          </ReactMarkdown>
        ),
      )}
    </>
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
