import { Children, cloneElement, isValidElement, type ReactElement, type ReactNode } from 'react';

export interface TextSegment {
  text: string;
  match: boolean;
}

export function splitHighlightSegments(text: string, query: string): TextSegment[] {
  const needle = query.trim();
  if (!needle || !text) {
    return [{ text, match: false }];
  }
  const lowerText = text.toLowerCase();
  const lowerNeedle = needle.toLowerCase();
  const segments: TextSegment[] = [];
  let cursor = 0;
  let idx = lowerText.indexOf(lowerNeedle, cursor);
  if (idx < 0) {
    return [{ text, match: false }];
  }
  while (idx >= 0) {
    if (idx > cursor) {
      segments.push({ text: text.slice(cursor, idx), match: false });
    }
    const end = idx + needle.length;
    segments.push({ text: text.slice(idx, end), match: true });
    cursor = end;
    idx = lowerText.indexOf(lowerNeedle, cursor);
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

export function buildHighlightedSnippet(text: string, query: string, maxLen = 160): string {
  const collapsed = text.replace(/\s+/g, ' ').trim();
  if (!collapsed) return '';
  if (collapsed.length <= maxLen) return collapsed;
  const needle = query.trim();
  if (!needle) return `${collapsed.slice(0, maxLen)}…`;
  const idx = collapsed.toLowerCase().indexOf(needle.toLowerCase());
  if (idx < 0 || idx <= maxLen - 40) {
    return `${collapsed.slice(0, maxLen)}…`;
  }
  const half = Math.max(0, Math.floor((maxLen - needle.length) / 2));
  const start = Math.max(0, Math.min(collapsed.length - maxLen, idx - half));
  const end = Math.min(collapsed.length, start + maxLen);
  const prefix = start > 0 ? '…' : '';
  const suffix = end < collapsed.length ? '…' : '';
  return `${prefix}${collapsed.slice(start, end)}${suffix}`;
}
