export interface MatchRange {
  start: number;
  end: number;
}

const VI_TONE_MARKS = new Set(['\u0300', '\u0301', '\u0309', '\u0303', '\u0323']);
const COMBINING_MARK_RE = /^[\u0300-\u036f]$/;
const NON_ASCII_RE = /[^\u0000-\u007f]/;

interface SearchCluster {
  origStart: number;
  origEnd: number;
  nfd: string;
}

interface NormalizedText {
  text: string;
  starts: number[];
  ends: number[];
}

function normalizeClusters(raw: string): NormalizedText {
  const clusters: SearchCluster[] = [];
  let i = 0;
  while (i < raw.length) {
    const origStart = i;
    const cp = raw.codePointAt(i);
    const baseLen = cp !== undefined && cp > 0xffff ? 2 : 1;
    i += baseLen;
    while (i < raw.length) {
      const ch = raw[i];
      if (!COMBINING_MARK_RE.test(ch)) break;
      i += 1;
    }
    clusters.push({
      origStart,
      origEnd: i,
      nfd: raw.slice(origStart, i).normalize('NFD').toLowerCase(),
    });
  }

  for (let k = 0; k < clusters.length - 1; k += 1) {
    const cur = clusters[k];
    const next = clusters[k + 1];
    if (cur.nfd.length !== 2) continue;
    const base = cur.nfd[0];
    const tone = cur.nfd[1];
    if (!VI_TONE_MARKS.has(tone)) continue;
    const isOaOe = base === 'o' && (next.nfd === 'a' || next.nfd === 'e');
    const isUy = base === 'u' && next.nfd === 'y';
    if (!isOaOe && !isUy) continue;
    cur.nfd = base;
    next.nfd = `${next.nfd}${tone}`;
    const spanStart = cur.origStart;
    const spanEnd = next.origEnd;
    cur.origStart = spanStart;
    cur.origEnd = spanEnd;
    next.origStart = spanStart;
    next.origEnd = spanEnd;
  }

  let text = '';
  const starts: number[] = [];
  const ends: number[] = [];
  for (const cluster of clusters) {
    const nfc = cluster.nfd.normalize('NFC');
    for (let j = 0; j < nfc.length; j += 1) {
      text += nfc[j];
      starts.push(cluster.origStart);
      ends.push(cluster.origEnd);
    }
  }
  return { text, starts, ends };
}

export function normalizeSearchText(raw: string): string {
  if (!raw) return '';
  if (!NON_ASCII_RE.test(raw)) return raw.toLowerCase();
  return normalizeClusters(raw).text;
}

export function findNormalizedMatchRanges(text: string, query: string): MatchRange[] {
  const needle = normalizeSearchText(query.trim());
  if (!text || !needle) return [];

  if (!NON_ASCII_RE.test(text) && !NON_ASCII_RE.test(query)) {
    const lowerText = text.toLowerCase();
    const ranges: MatchRange[] = [];
    let cursor = 0;
    while (cursor <= lowerText.length - needle.length) {
      const idx = lowerText.indexOf(needle, cursor);
      if (idx < 0) break;
      const end = idx + needle.length;
      ranges.push({ start: idx, end });
      cursor = end;
    }
    return ranges;
  }

  const normalized = normalizeClusters(text);
  const ranges: MatchRange[] = [];
  let cursor = 0;
  while (cursor <= normalized.text.length - needle.length) {
    const idx = normalized.text.indexOf(needle, cursor);
    if (idx < 0) break;
    const normEnd = idx + needle.length;
    const origStart = normalized.starts[idx];
    const origEnd = normalized.ends[normEnd - 1];
    if (ranges.length > 0 && origStart < ranges[ranges.length - 1].end) {
      ranges[ranges.length - 1].end = Math.max(ranges[ranges.length - 1].end, origEnd);
    } else {
      ranges.push({ start: origStart, end: origEnd });
    }
    cursor = normEnd;
  }
  return ranges;
}

export function includesNormalizedSearch(text: string, query: string): boolean {
  const needle = normalizeSearchText(query.trim());
  if (!needle) return true;
  if (!text) return false;
  return normalizeSearchText(text).includes(needle);
}
