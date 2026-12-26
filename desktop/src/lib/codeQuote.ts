export const MAX_QUOTE_LINES = 40;
export const MAX_QUOTE_CHARS = 4000;

export interface CodeQuoteInput {
  path: string;
  startLine: number;
  endLine?: number;
  text: string;
  language?: string;
}

export interface DiffQuoteInput {
  path: string;
  staged?: boolean;
  text: string;
  startIdx?: number;
  endIdx?: number;
}

interface ClampedBody {
  text: string;
  truncated: boolean;
  omittedLines: number;
}

function normalizePath(raw: string): string {
  const clean = raw.replace(/\\/g, '/').replace(/[\r\n]+/g, ' ').trim();
  return clean || 'file';
}

function normalizeLanguage(raw?: string): string {
  const clean = (raw ?? '').trim().toLowerCase().replace(/[^a-z0-9_+#.-]/g, '');
  if (!clean || clean === 'text' || clean === 'plaintext') return '';
  return clean;
}

function chooseFence(body: string): string {
  const matches = body.match(/`{3,}/g);
  if (!matches) return '```';
  let maxLen = 2;
  for (const m of matches) {
    if (m.length > maxLen) maxLen = m.length;
  }
  return '`'.repeat(maxLen + 1);
}

function clampQuoteBody(
  rawText: string,
  maxLines = MAX_QUOTE_LINES,
  maxChars = MAX_QUOTE_CHARS,
): ClampedBody {
  const normalized = rawText.replace(/\r\n/g, '\n');
  const lines = normalized.split('\n');
  let truncated = false;
  let omittedLines = 0;

  let bodyLines = lines;
  if (lines.length > maxLines) {
    bodyLines = lines.slice(0, maxLines);
    omittedLines = lines.length - maxLines;
    truncated = true;
  }

  let body = bodyLines.join('\n');
  if (body.length > maxChars) {
    const sliced = body.slice(0, maxChars);
    const remaining = lines.join('\n').slice(maxChars);
    const extraNewlines = remaining ? remaining.split('\n').length - 1 : 0;
    body = sliced;
    omittedLines = Math.max(omittedLines, extraNewlines);
    truncated = true;
  }

  return { text: body, truncated, omittedLines };
}

export function normalizeLineRange(startLine: number, endLine?: number): { start: number; end: number } {
  const a = Number.isFinite(startLine) ? Math.max(1, Math.floor(startLine)) : 1;
  const b = endLine !== undefined && Number.isFinite(endLine) ? Math.max(1, Math.floor(endLine)) : a;
  return a <= b ? { start: a, end: b } : { start: b, end: a };
}

export function formatLineSelectionLabel(startLine: number, endLine?: number): string {
  const { start, end } = normalizeLineRange(startLine, endLine);
  return start === end ? `L${start}` : `L${start}–L${end}`;
}

export function formatCodeQuote({
  path,
  startLine,
  endLine,
  text,
  language,
}: CodeQuoteInput): string {
  const cleanPath = normalizePath(path);
  const { start, end } = normalizeLineRange(startLine, endLine);
  const rangeLabel = start === end ? `L${start}` : `L${start}-L${end}`;
  const lang = normalizeLanguage(language);
  const clamped = clampQuoteBody(text);
  const fence = chooseFence(clamped.text);
  const suffix = clamped.truncated
    ? clamped.omittedLines > 0
      ? `\n_(truncated — ${clamped.omittedLines} more lines)_`
      : '\n_(truncated)_'
    : '';
  return `@${cleanPath}#${rangeLabel}\n${fence}${lang}\n${clamped.text}\n${fence}${suffix}`;
}

export function formatDiffQuote({
  path,
  staged = false,
  text,
  startIdx,
  endIdx,
}: DiffQuoteInput): string {
  const cleanPath = normalizePath(path);
  const normalized = text.replace(/\r\n/g, '\n');
  let selectedText = normalized;
  if (startIdx !== undefined) {
    const lines = normalized.split('\n');
    if (lines.length > 0) {
      const a = Math.max(0, Math.min(lines.length - 1, Math.floor(startIdx)));
      const b =
        endIdx !== undefined
          ? Math.max(0, Math.min(lines.length - 1, Math.floor(endIdx)))
          : a;
      const lo = Math.min(a, b);
      const hi = Math.max(a, b);
      selectedText = lines.slice(lo, hi + 1).join('\n');
    }
  }
  const header = staged ? `@${cleanPath} (diff, staged)` : `@${cleanPath} (diff)`;
  const clamped = clampQuoteBody(selectedText);
  const fence = chooseFence(clamped.text);
  const suffix = clamped.truncated
    ? clamped.omittedLines > 0
      ? `\n_(truncated — ${clamped.omittedLines} more lines)_`
      : '\n_(truncated)_'
    : '';
  return `${header}\n${fence}diff\n${clamped.text}\n${fence}${suffix}`;
}

export function appendQuoteToDraft(currentDraft: string, quote: string): string {
  const cleanQuote = quote.trim();
  if (!cleanQuote) return currentDraft;
  const trimmedRight = currentDraft.replace(/\s+$/, '');
  if (!trimmedRight) return `${cleanQuote}\n\n`;
  return `${trimmedRight}\n\n${cleanQuote}\n\n`;
}
