import { Children, cloneElement, isValidElement, type ReactElement, type ReactNode } from 'react';
import { findNormalizedMatchRanges } from './searchNormalize';

export interface TextSegment {
  text: string;
  match: boolean;
}

export function splitHighlightSegments(text: string, query: string): TextSegment[] {
  const needle = query.trim();
  if (!needle || !text) {
    return [{ text, match: false }];
  }
  const ranges = findNormalizedMatchRanges(text, needle);
  if (ranges.length === 0) {
    return [{ text, match: false }];
  }
  const segments: TextSegment[] = [];
  let cursor = 0;
  for (const range of ranges) {
    if (range.start > cursor) {
      segments.push({ text: text.slice(cursor, range.start), match: false });
    }
    segments.push({ text: text.slice(range.start, range.end), match: true });
    cursor = range.end;
  }
  if (cursor < text.length) {
    segments.push({ text: text.slice(cursor), match: false });
  }
  return segments;
}

export function renderHighlightedText(text: string, query: string, active = false): ReactNode {
  const needle = query.trim();
  if (!needle || !text) return text;
  const segments = splitHighlightSegments(text, needle);
  if (segments.length === 1 && !segments[0].match) return text;
  const cls = active ? 'mx-search-hl active' : 'mx-search-hl';
  return segments.map((seg, i) =>
    seg.match ? (
      <mark key={i} className={cls}>
        {seg.text}
      </mark>
    ) : (
      seg.text
    ),
  );
}

export function highlightReactChildren(children: ReactNode, query: string, active = false): ReactNode {
  const needle = query.trim();
  if (!needle) return children;
  return Children.map(children, (child) => {
    if (typeof child === 'string') {
      return renderHighlightedText(child, needle, active);
    }
    if (isValidElement<{ children?: ReactNode }>(child)) {
      if (child.type === 'mark') return child;
      if (child.props.children === undefined) return child;
      const nextChildren = highlightReactChildren(child.props.children, needle, active);
      return cloneElement(child as ReactElement<{ children?: ReactNode }>, undefined, nextChildren);
    }
    return child;
  });
}

const COMBINING_MARK_RE = /^\p{M}/u;

function isLowSurrogate(code: number): boolean {
  return code >= 0xdc00 && code <= 0xdfff;
}

function isHighSurrogate(code: number): boolean {
  return code >= 0xd800 && code <= 0xdbff;
}

function snapClusterStart(text: string, idx: number): number {
  let i = Math.max(0, Math.min(text.length, idx));
  while (i > 0 && isLowSurrogate(text.charCodeAt(i)) && isHighSurrogate(text.charCodeAt(i - 1))) {
    i -= 1;
  }
  while (i > 0 && COMBINING_MARK_RE.test(text.slice(i, i + 2))) {
    i -= 1;
    while (i > 0 && isLowSurrogate(text.charCodeAt(i)) && isHighSurrogate(text.charCodeAt(i - 1))) {
      i -= 1;
    }
  }
  return i;
}

function snapClusterEnd(text: string, idx: number): number {
  let i = Math.max(0, Math.min(text.length, idx));
  if (i > 0 && i < text.length && isHighSurrogate(text.charCodeAt(i - 1)) && isLowSurrogate(text.charCodeAt(i))) {
    i += 1;
  }
  while (i < text.length) {
    const ch = text.charCodeAt(i);
    if (isHighSurrogate(ch) && i + 1 < text.length && isLowSurrogate(text.charCodeAt(i + 1))) {
      const pair = text.slice(i, i + 2);
      if (!COMBINING_MARK_RE.test(pair)) break;
      i += 2;
      continue;
    }
    if (!COMBINING_MARK_RE.test(text[i])) break;
    i += 1;
  }
  return i;
}

export function buildHighlightedSnippet(text: string, query: string, maxLen = 160): string {
  const collapsed = text.replace(/\s+/g, ' ').trim();
  if (!collapsed) return '';
  if (collapsed.length <= maxLen) return collapsed;
  const needle = query.trim();
  if (!needle) return `${collapsed.slice(0, snapClusterEnd(collapsed, maxLen))}…`;
  const firstMatch = findNormalizedMatchRanges(collapsed, needle)[0];
  if (!firstMatch || firstMatch.start <= maxLen - 40) {
    return `${collapsed.slice(0, snapClusterEnd(collapsed, maxLen))}…`;
  }
  const matchLen = firstMatch.end - firstMatch.start;
  const half = Math.max(0, Math.floor((maxLen - matchLen) / 2));
  const rawStart = Math.max(0, Math.min(collapsed.length - maxLen, firstMatch.start - half));
  const start = snapClusterStart(collapsed, rawStart);
  const end = snapClusterEnd(collapsed, Math.min(collapsed.length, start + maxLen));
  const prefix = start > 0 ? '…' : '';
  const suffix = end < collapsed.length ? '…' : '';
  return `${prefix}${collapsed.slice(start, end)}${suffix}`;
}
