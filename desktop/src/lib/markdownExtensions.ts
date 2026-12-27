export type CalloutKind = 'note' | 'tip' | 'important' | 'warning' | 'caution';

export interface ParsedCalloutHeader {
  kind: CalloutKind;
  title: string;
  body: string;
}

export type MarkdownSegment =
  | { type: 'markdown'; content: string }
  | { type: 'details'; summary: string; body: string; open: boolean };

export const MAX_DETAILS_DEPTH = 6;

const CALLOUT_TITLES: Record<CalloutKind, string> = {
  note: 'Note',
  tip: 'Tip',
  important: 'Important',
  warning: 'Warning',
  caution: 'Caution',
};

const CALLOUT_PREFIX_RE = /^[ \t]*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]/i;
const DETAILS_QUICK_RE = /<details\b/i;

/**
 * Parses a GitHub-style callout marker (`[!NOTE]`, `[!TIP]`, `[!IMPORTANT]`,
 * `[!WARNING]`, `[!CAUTION]`) at the start of a blockquote paragraph.
 * Strictly linear O(n) with no backtracking risk.
 */
export function parseCalloutHeader(text: string): ParsedCalloutHeader | null {
  const match = CALLOUT_PREFIX_RE.exec(text);
  if (!match) return null;
  const afterMarker = text.slice(match[0].length);
  if (afterMarker.length > 0 && !/^[ \t\r\n]/.test(afterMarker)) {
    return null;
  }
  const nlIdx = afterMarker.indexOf('\n');
  const firstLineRest = nlIdx === -1 ? afterMarker : afterMarker.slice(0, nlIdx);
  const cleanTitle = firstLineRest.replace(/\r$/, '').trim();
  const body = nlIdx === -1 ? '' : afterMarker.slice(nlIdx + 1);
  const kind = match[1].toLowerCase() as CalloutKind;
  return {
    kind,
    title: cleanTitle || CALLOUT_TITLES[kind],
    body,
  };
}

/**
 * Parses a raw Markdown blockquote (`> [!NOTE]\n> body`) into callout metadata.
 */
export function parseCalloutBlockquote(blockquoteMarkdown: string): ParsedCalloutHeader | null {
  const lines = blockquoteMarkdown.split(/\r?\n/);
  const stripped = lines.map((line) => line.replace(/^[ \t]*>[ \t]?/, ''));
  const parsed = parseCalloutHeader(stripped.join('\n'));
  if (!parsed) return null;
  return {
    ...parsed,
    body: parsed.body.replace(/^[ \t]*\r?\n/, ''),
  };
}

function escapeMarkdownCell(raw: string): string {
  return raw.replace(/\r\n|\r|\n/g, '<br>').replace(/\\/g, '\\\\').replace(/\|/g, '\\|').trim();
}

/**
 * Serializes table headers and rows into a valid GFM Markdown table.
 */
export function tableToMarkdown(headers: string[], rows: string[][]): string {
  let colCount = headers.length;
  for (const row of rows) {
    if (row.length > colCount) colCount = row.length;
  }
  if (colCount === 0) return '';

  const formatRow = (cells: string[]): string => {
    const out: string[] = [];
    for (let i = 0; i < colCount; i++) {
      out.push(escapeMarkdownCell(cells[i] ?? ''));
    }
    return `| ${out.join(' | ')} |`;
  };

  const sep = `| ${Array.from({ length: colCount }, () => '---').join(' | ')} |`;
  const lines = [formatRow(headers), sep, ...rows.map(formatRow)];
  return lines.join('\n');
}

/**
 * Escapes a single CSV field following RFC 4180 rules.
 */
export function escapeCsvCell(raw: string): string {
  if (raw.includes('"') || raw.includes(',') || raw.includes('\n') || raw.includes('\r')) {
    return `"${raw.replace(/"/g, '""')}"`;
  }
  return raw;
}

/**
 * Serializes table headers and rows into strict RFC 4180 CSV (CRLF line endings).
 */
export function tableToCsv(headers: string[], rows: string[][]): string {
  let colCount = headers.length;
  for (const row of rows) {
    if (row.length > colCount) colCount = row.length;
  }
  if (colCount === 0) return '';

  const formatRow = (cells: string[]): string => {
    const out: string[] = [];
    for (let i = 0; i < colCount; i++) {
      out.push(escapeCsvCell(cells[i] ?? ''));
    }
    return out.join(',');
  };

  const lines: string[] = [];
  if (headers.length > 0) {
    lines.push(formatRow(headers));
  }
  for (const row of rows) {
    lines.push(formatRow(row));
  }
  return lines.join('\r\n');
}

function isAsciiWhitespace(ch: number): boolean {
  return ch === 32 || ch === 9 || ch === 10 || ch === 13;
}

function isTagBoundaryChar(ch: number): boolean {
  return ch === 62 /* > */ || ch === 47 /* / */ || isAsciiWhitespace(ch);
}

function matchTagName(input: string, pos: number, targetLower: string): boolean {
  const end = pos + targetLower.length;
  if (end > input.length) return false;
  for (let i = 0; i < targetLower.length; i++) {
    const c = input.charCodeAt(pos + i);
    const lower = c >= 65 && c <= 90 ? c + 32 : c;
    if (lower !== targetLower.charCodeAt(i)) return false;
  }
  if (end < input.length && !isTagBoundaryChar(input.charCodeAt(end))) {
    return false;
  }
  return true;
}

/**
 * Linear forward scan for the closing `>` of an HTML tag, respecting quoted values.
 * Returns -1 if no closing `>` exists before EOF.
 */
function findTagClose(input: string, start: number): number {
  let quote = 0;
  for (let i = start; i < input.length; i++) {
    const c = input.charCodeAt(i);
    if (quote !== 0) {
      if (c === quote) quote = 0;
      continue;
    }
    if (c === 34 /* " */ || c === 39 /* ' */) {
      quote = c;
      continue;
    }
    if (c === 62 /* > */) return i;
  }
  return -1;
}

/**
 * Parses HTML5 boolean `open` attribute from raw tag attribute slice.
 * Ignores partial names like `data-open`, `reopen`, or values like `title="open"`.
 */
function hasBooleanOpenAttribute(attrs: string): boolean {
  let i = 0;
  const len = attrs.length;
  while (i < len) {
    while (i < len && isAsciiWhitespace(attrs.charCodeAt(i))) i++;
    if (i >= len || attrs.charCodeAt(i) === 47 /* / */) break;
    const nameStart = i;
    while (
      i < len &&
      !isAsciiWhitespace(attrs.charCodeAt(i)) &&
      attrs.charCodeAt(i) !== 61 /* = */ &&
      attrs.charCodeAt(i) !== 47 /* / */
    ) {
      i++;
    }
    const name = attrs.slice(nameStart, i).toLowerCase();
    while (i < len && isAsciiWhitespace(attrs.charCodeAt(i))) i++;
    if (i < len && attrs.charCodeAt(i) === 61 /* = */) {
      i++;
      while (i < len && isAsciiWhitespace(attrs.charCodeAt(i))) i++;
      if (i < len && (attrs.charCodeAt(i) === 34 || attrs.charCodeAt(i) === 39)) {
        const q = attrs.charCodeAt(i);
        i++;
        while (i < len && attrs.charCodeAt(i) !== q) i++;
        if (i < len) i++;
      } else {
        while (i < len && !isAsciiWhitespace(attrs.charCodeAt(i))) i++;
      }
    }
    if (name === 'open') return true;
  }
  return false;
}

function isSelfClosingTag(input: string, nameEnd: number, gtIdx: number): boolean {
  let i = gtIdx - 1;
  while (i >= nameEnd && isAsciiWhitespace(input.charCodeAt(i))) i--;
  return i >= nameEnd && input.charCodeAt(i) === 47 /* / */;
}

function trimEdgeBlankLines(text: string): string {
  return text.replace(/^(?:[ \t]*\r?\n)+/, '').replace(/(?:\r?\n[ \t]*)+$/, '');
}

function parseFenceOpen(input: string, lineStart: number): { char: string; len: number; lineEnd: number } | null {
  let i = lineStart;
  let spaces = 0;
  while (i < input.length && input.charCodeAt(i) === 32 && spaces < 3) {
    spaces++;
    i++;
  }
  if (i >= input.length) return null;
  const ch = input[i];
  if (ch !== '`' && ch !== '~') return null;
  let count = 0;
  while (i < input.length && input[i] === ch) {
    count++;
    i++;
  }
  if (count < 3) return null;
  const nlIdx = input.indexOf('\n', i);
  const lineEnd = nlIdx === -1 ? input.length : nlIdx + 1;
  const info = input.slice(i, nlIdx === -1 ? input.length : nlIdx);
  // CommonMark: backtick fence info strings cannot contain backticks.
  if (ch === '`' && info.includes('`')) return null;
  return { char: ch, len: count, lineEnd };
}

function isFenceClose(input: string, lineStart: number, fence: { char: string; len: number }): number | null {
  let i = lineStart;
  let spaces = 0;
  while (i < input.length && input.charCodeAt(i) === 32 && spaces < 3) {
    spaces++;
    i++;
  }
  let count = 0;
  while (i < input.length && input[i] === fence.char) {
    count++;
    i++;
  }
  if (count < fence.len) return null;
  while (i < input.length && (input.charCodeAt(i) === 32 || input.charCodeAt(i) === 9)) i++;
  if (i < input.length && input.charCodeAt(i) === 13) i++;
  if (i === input.length) return input.length;
  if (input.charCodeAt(i) === 10) return i + 1;
  return null;
}

function extractLeadingSummary(inner: string): { summary: string; body: string } {
  let i = 0;
  while (i < inner.length && isAsciiWhitespace(inner.charCodeAt(i))) i++;
  if (i < inner.length && inner.charCodeAt(i) === 60 /* < */ && matchTagName(inner, i + 1, 'summary')) {
    const openGt = findTagClose(inner, i + 8);
    if (openGt !== -1 && !isSelfClosingTag(inner, i + 8, openGt)) {
      let pos = openGt + 1;
      while (pos < inner.length) {
        const lt = inner.indexOf('<', pos);
        if (lt === -1) break;
        if (lt + 1 < inner.length && inner.charCodeAt(lt + 1) === 47 /* / */ && matchTagName(inner, lt + 2, 'summary')) {
          const closeGt = findTagClose(inner, lt + 9);
          if (closeGt !== -1) {
            const rawSummary = inner.slice(openGt + 1, lt).trim();
            const rawBody = inner.slice(closeGt + 1);
            return {
              summary: rawSummary || 'Details',
              body: trimEdgeBlankLines(rawBody),
            };
          }
          break;
        }
        pos = lt + 1;
      }
    }
  }
  return {
    summary: 'Details',
    body: trimEdgeBlankLines(inner),
  };
}

interface OpenDetailsFrame {
  start: number;
  bodyStart: number;
  open: boolean;
}

/**
 * Splits top-level balanced `<details>...</details>` blocks out of Markdown
 * without injecting raw HTML or using backtracking regexes.
 *
 * Guarantees linear O(n) worst-case runtime, respects fenced code blocks and
 * inline code spans, tracks nested `<details>` with an explicit stack, and
 * leaves unclosed tags intact as plain Markdown (safe while streaming).
 */
export function splitDetailsSegments(input: string): MarkdownSegment[] {
  if (!input || !DETAILS_QUICK_RE.test(input)) {
    return input ? [{ type: 'markdown', content: input }] : [];
  }

  const segments: MarkdownSegment[] = [];
  const stack: OpenDetailsFrame[] = [];
  const missingTickLens = new Set<number>();
  let fence: { char: string; len: number } | null = null;
  let atLineStart = true;
  let cursor = 0;
  let i = 0;

  while (i < input.length) {
    if (atLineStart) {
      if (fence) {
        const closeEnd = isFenceClose(input, i, fence);
        if (closeEnd !== null) {
          fence = null;
          i = closeEnd;
          atLineStart = true;
          continue;
        }
        const nlIdx = input.indexOf('\n', i);
        i = nlIdx === -1 ? input.length : nlIdx + 1;
        atLineStart = true;
        continue;
      }
      const openedFence = parseFenceOpen(input, i);
      if (openedFence) {
        fence = { char: openedFence.char, len: openedFence.len };
        i = openedFence.lineEnd;
        atLineStart = true;
        continue;
      }
    }

    const code = input.charCodeAt(i);
    if (code === 10 /* \n */) {
      atLineStart = true;
      i++;
      continue;
    }

    // Inline code span: skip matching run of backticks so `<details>` in code stays literal.
    if (code === 96 /* ` */) {
      let tickLen = 0;
      while (i + tickLen < input.length && input.charCodeAt(i + tickLen) === 96) tickLen++;
      if (!missingTickLens.has(tickLen)) {
        let j = i + tickLen;
        let foundEnd = -1;
        while (j < input.length) {
          if (input.charCodeAt(j) === 96) {
            let run = 0;
            while (j + run < input.length && input.charCodeAt(j + run) === 96) run++;
            if (run === tickLen) {
              foundEnd = j + run;
              break;
            }
            j += run;
            continue;
          }
          j++;
        }
        if (foundEnd !== -1) {
          const spanNl = input.lastIndexOf('\n', foundEnd - 1);
          atLineStart = false;
          if (spanNl === foundEnd - 1) atLineStart = true;
          i = foundEnd;
          continue;
        }
        missingTickLens.add(tickLen);
      }
      atLineStart = false;
      i += tickLen;
      continue;
    }

    if (code === 60 /* < */) {
      if (i + 1 < input.length && input.charCodeAt(i + 1) === 47 /* / */ && matchTagName(input, i + 2, 'details')) {
        const gtIdx = findTagClose(input, i + 9);
        if (gtIdx === -1) break;
        const closeEnd = gtIdx + 1;
        if (stack.length > 0) {
          const top = stack.pop()!;
          if (stack.length === 0) {
            if (top.start > cursor) {
              segments.push({ type: 'markdown', content: input.slice(cursor, top.start) });
            }
            const inner = input.slice(top.bodyStart, i);
            const { summary, body } = extractLeadingSummary(inner);
            segments.push({ type: 'details', summary, body, open: top.open });
            cursor = closeEnd;
          }
        }
        atLineStart = false;
        i = closeEnd;
        continue;
      }

      if (matchTagName(input, i + 1, 'details')) {
        const gtIdx = findTagClose(input, i + 8);
        if (gtIdx === -1) break;
        if (!isSelfClosingTag(input, i + 8, gtIdx)) {
          const attrs = input.slice(i + 8, gtIdx);
          stack.push({
            start: i,
            bodyStart: gtIdx + 1,
            open: hasBooleanOpenAttribute(attrs),
          });
        }
        atLineStart = false;
        i = gtIdx + 1;
        continue;
      }
    }

    atLineStart = false;
    i++;
  }

  if (cursor < input.length) {
    segments.push({ type: 'markdown', content: input.slice(cursor) });
  }
  return segments;
}
