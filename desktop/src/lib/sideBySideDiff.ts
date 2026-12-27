import { detectLanguageFromPath, tokenizeCodeLine, type SyntaxToken } from './syntax';

export type SideBySideCellKind = 'context' | 'del' | 'add' | 'hunk' | 'header';

export interface SideBySideCell {
  lineNo: number | null;
  text: string;
  kind: SideBySideCellKind;
  tokens: SyntaxToken[] | null;
  sourceIndex: number;
}

export interface SideBySideDiffRow {
  type: 'hunk' | 'header' | 'context' | 'change';
  left?: SideBySideCell;
  right?: SideBySideCell;
  raw?: string;
  sourceIndex?: number;
}

const HUNK_HEADER_RE = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/;

const HEADER_PREFIXES = [
  'diff ',
  'index ',
  '+++',
  '---',
  'new file mode',
  'deleted file mode',
  'similarity index',
  'dissimilarity index',
  'rename from',
  'rename to',
  'copy from',
  'copy to',
  'old mode',
  'new mode',
  'Binary files ',
  '\\ No newline at end of file',
];

function isHeaderLine(line: string): boolean {
  for (let i = 0; i < HEADER_PREFIXES.length; i += 1) {
    if (line.startsWith(HEADER_PREFIXES[i])) return true;
  }
  return false;
}

interface PendingDiffLine {
  text: string;
  idx: number;
}

/**
 * Parses a unified diff string into paired side-by-side rows with old/new line numbers,
 * optional syntax tokens via `syntax.ts`, and 0-based `sourceIndex` entries matching
 * `diffText.replace(/\r\n/g, '\n').split('\n')` so diff quoting stays aligned across views.
 */
export function parseSideBySideDiff(diffText: string, filePath?: string): SideBySideDiffRow[] {
  if (!diffText) return [];
  const lines = diffText.replace(/\r\n/g, '\n').split('\n');
  const lang = filePath ? detectLanguageFromPath(filePath) : 'text';
  const rows: SideBySideDiffRow[] = [];

  let oldLine = 1;
  let newLine = 1;
  let inHunk = false;
  let dels: PendingDiffLine[] = [];
  let adds: PendingDiffLine[] = [];

  const tokenize = (text: string): SyntaxToken[] | null => {
    if (lang === 'text' || !text) return null;
    return tokenizeCodeLine(text, lang);
  };

  const flushChanges = () => {
    if (dels.length === 0 && adds.length === 0) return;
    const count = Math.max(dels.length, adds.length);
    for (let k = 0; k < count; k += 1) {
      const del = dels[k];
      const add = adds[k];
      const left: SideBySideCell | undefined = del
        ? {
            lineNo: oldLine++,
            text: del.text,
            kind: 'del',
            tokens: tokenize(del.text),
            sourceIndex: del.idx,
          }
        : undefined;
      const right: SideBySideCell | undefined = add
        ? {
            lineNo: newLine++,
            text: add.text,
            kind: 'add',
            tokens: tokenize(add.text),
            sourceIndex: add.idx,
          }
        : undefined;
      rows.push({ type: 'change', left, right });
    }
    dels = [];
    adds = [];
  };

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];

    // Skip the synthetic trailing empty segment produced by a terminating newline.
    if (i === lines.length - 1 && line === '' && rows.length > 0) {
      break;
    }

    if (line.startsWith('@@')) {
      flushChanges();
      const match = HUNK_HEADER_RE.exec(line);
      if (match) {
        oldLine = Number.parseInt(match[1], 10);
        newLine = Number.parseInt(match[2], 10);
      }
      inHunk = true;
      rows.push({ type: 'hunk', raw: line, sourceIndex: i });
      continue;
    }

    if (isHeaderLine(line)) {
      flushChanges();
      if (line.startsWith('diff ')) {
        inHunk = false;
      }
      rows.push({ type: 'header', raw: line, sourceIndex: i });
      continue;
    }

    if (inHunk && line.startsWith('-')) {
      dels.push({ text: line.slice(1), idx: i });
      continue;
    }

    if (inHunk && line.startsWith('+')) {
      adds.push({ text: line.slice(1), idx: i });
      continue;
    }

    if (inHunk && line.startsWith(' ')) {
      flushChanges();
      const code = line.slice(1);
      const tokens = tokenize(code);
      rows.push({
        type: 'context',
        sourceIndex: i,
        left: { lineNo: oldLine++, text: code, kind: 'context', tokens, sourceIndex: i },
        right: { lineNo: newLine++, text: code, kind: 'context', tokens, sourceIndex: i },
      });
      continue;
    }

    if (inHunk && line === '') {
      flushChanges();
      rows.push({
        type: 'context',
        sourceIndex: i,
        left: { lineNo: oldLine++, text: '', kind: 'context', tokens: null, sourceIndex: i },
        right: { lineNo: newLine++, text: '', kind: 'context', tokens: null, sourceIndex: i },
      });
      continue;
    }

    // Outside hunk headers or non-diff status text such as "(binary file)" or "(empty diff)".
    flushChanges();
    rows.push({ type: 'header', raw: line, sourceIndex: i });
  }

  flushChanges();
  return rows;
}
