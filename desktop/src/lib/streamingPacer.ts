import { useEffect, useLayoutEffect, useRef, useState } from 'react';

export interface StreamingMarkdownSplit {
  stableBlocks: string[];
  activeTail: string;
}

interface StreamingMarkdownSplitWithOffset extends StreamingMarkdownSplit {
  activeTailOffset: number;
}

export interface IncrementalStreamingMarkdownState extends StreamingMarkdownSplit {
  stablePrefixLen: number;
  stablePrefix: string;
}

const STREAM_UNBROKEN_THRESHOLD = 2048;
const STREAM_UNBROKEN_CHUNK_TARGET = 1500;
const TABLE_SEP_LINE_REGEX = /^:?-{2,}:?(?:\s*\|\s*:?-{2,}:?)+$/;

/** Advances visual reveal length smoothly based on backlog and elapsed frame time. */
export function advanceStreamingReveal(target: string, currentLength: number, elapsedMs: number): number {
  if (target.length === 0) return 0;
  const cur = Math.max(0, Math.min(currentLength, target.length));
  if (cur >= target.length) return target.length;

  const backlog = target.length - cur;
  const dt = Math.max(1, Math.min(elapsedMs, 100));
  const frames = dt / 16;

  const minStep = Math.max(3, Math.ceil(3 * frames));
  const proportional = Math.ceil(backlog * (dt / 120));
  const baseCap = Math.ceil(48 * frames);
  const cap = backlog <= 1200 ? baseCap : Math.max(baseCap, Math.ceil(backlog * (dt / 180)));
  const step = Math.min(cap, Math.max(minStep, proportional));

  let next = Math.min(cur + step, target.length);

  if (step >= 4 && next < target.length) {
    const lookahead = Math.min(4, target.length - next);
    for (let offset = 0; offset < lookahead; offset++) {
      const ch = target[next + offset];
      if (ch === ' ' || ch === '\n' || ch === '\t') {
        next = Math.min(next + offset + 1, target.length);
        break;
      }
    }
  }

  while (next < target.length && next > cur) {
    const code = target.charCodeAt(next - 1);
    if (code >= 0xd800 && code <= 0xdbff) {
      next++;
    } else {
      break;
    }
  }

  while (next < target.length) {
    if (next > 0 && target.charCodeAt(next - 1) === 0x200d) {
      const joinedCp = target.codePointAt(next);
      next += joinedCp !== undefined && joinedCp > 0xffff ? 2 : 1;
      continue;
    }
    const cp = target.codePointAt(next);
    if (cp === undefined) break;
    const cpLen = cp > 0xffff ? 2 : 1;
    if (cp === 0x200d) {
      next++;
      if (next < target.length) {
        const joinedCp = target.codePointAt(next);
        next += joinedCp !== undefined && joinedCp > 0xffff ? 2 : 1;
      }
      continue;
    }
    if (/\p{M}/u.test(String.fromCodePoint(cp)) || (cp >= 0x1f3fb && cp <= 0x1f3ff)) {
      next += cpLen;
      continue;
    }
    if (cp >= 0x1f1e6 && cp <= 0x1f1ff && next >= 2) {
      let riBefore = 0;
      let scan = next;
      while (scan >= 2) {
        const prevLow = target.charCodeAt(scan - 1);
        const prevHigh = target.charCodeAt(scan - 2);
        if (prevHigh >= 0xd800 && prevHigh <= 0xdbff && prevLow >= 0xdc00 && prevLow <= 0xdfff) {
          const prevCp = target.codePointAt(scan - 2)!;
          if (prevCp >= 0x1f1e6 && prevCp <= 0x1f1ff) {
            riBefore++;
            scan -= 2;
            continue;
          }
        }
        break;
      }
      if (riBefore % 2 === 1) {
        next += cpLen;
        continue;
      }
    }
    break;
  }

  return Math.min(next, target.length);
}

interface MarkdownLineSpan {
  start: number;
  contentEnd: number;
  end: number;
  blank: boolean;
  leadingIndent: number;
  inFenceAfter: boolean;
  tableLike: boolean;
}

function countLeadingSpaces(text: string, start: number, contentEnd: number): number {
  let count = 0;
  let i = start;
  while (i < contentEnd && text[i] === ' ') {
    count++;
    i++;
  }
  return count;
}

function isTableLikeLine(trimmed: string): boolean {
  if (!trimmed || !trimmed.includes('|')) return false;
  return trimmed.startsWith('|') || trimmed.endsWith('|') || TABLE_SEP_LINE_REGEX.test(trimmed);
}

function trimEndCrlf(text: string): string {
  let end = text.length;
  while (end > 0 && (text[end - 1] === '\n' || text[end - 1] === '\r')) {
    end--;
  }
  return end === text.length ? text : text.slice(0, end);
}

function scanMarkdownLines(text: string): MarkdownLineSpan[] {
  const lines: MarkdownLineSpan[] = [];
  let inFence = false;
  let fenceChar = '';
  let fenceLen = 0;
  let i = 0;
  const len = text.length;

  while (i < len) {
    const lineStart = i;
    const nlIdx = text.indexOf('\n', i);
    const lineEnd = nlIdx >= 0 ? nlIdx + 1 : len;
    let contentEnd = nlIdx >= 0 ? nlIdx : len;
    if (contentEnd > lineStart && text[contentEnd - 1] === '\r') {
      contentEnd--;
    }

    const spaces = countLeadingSpaces(text, lineStart, contentEnd);
    const firstNonSpace = lineStart + spaces;
    const hasTabIndent = firstNonSpace < contentEnd && text[firstNonSpace] === '\t';
    const effectiveIndent = hasTabIndent ? 4 : spaces;

    const trimmedStart = text.slice(firstNonSpace, contentEnd);
    const blank = trimmedStart.trim().length === 0;

    if (!blank && effectiveIndent <= 3) {
      const ch = trimmedStart[0];
      if (ch === '`' || ch === '~') {
        let run = 0;
        while (run < trimmedStart.length && trimmedStart[run] === ch) {
          run++;
        }
        if (!inFence) {
          if (run >= 3) {
            const info = trimmedStart.slice(run);
            if (ch !== '`' || !info.includes('`')) {
              inFence = true;
              fenceChar = ch;
              fenceLen = run;
            }
          }
        } else if (ch === fenceChar && run >= fenceLen) {
          const trailing = trimmedStart.slice(run);
          if (trailing.trim().length === 0) {
            inFence = false;
            fenceChar = '';
            fenceLen = 0;
          }
        }
      }
    }

    const trimmed = trimmedStart.trimEnd();
    lines.push({
      start: lineStart,
      contentEnd,
      end: lineEnd,
      blank,
      leadingIndent: effectiveIndent,
      inFenceAfter: inFence,
      tableLike: !inFence && !blank && isTableLikeLine(trimmed),
    });
    i = lineEnd;
  }

  return lines;
}

function splitStreamingMarkdownWithOffset(text: string): StreamingMarkdownSplitWithOffset {
  if (!text) return { stableBlocks: [], activeTail: '', activeTailOffset: 0 };

  const lines = scanMarkdownLines(text);
  if (lines.length === 0) return { stableBlocks: [], activeTail: text, activeTailOffset: 0 };

  const stableBlocks: string[] = [];
  let regionStart = lines[0].start;
  let regionStartLineIdx = 0;

  const emitBoundedRegion = (
    startLineIdx: number,
    endLineIdxInclusive: number,
    startChar: number,
    endChar: number,
    isFinal: boolean,
  ): { tail: string; offset: number } => {
    let curLineIdx = startLineIdx;
    let curStart = startChar;

    while (endChar - curStart > STREAM_UNBROKEN_THRESHOLD && curLineIdx < endLineIdxInclusive) {
      const targetOffset = curStart + STREAM_UNBROKEN_CHUNK_TARGET;
      let chosenIdx = -1;
      let firstSafeAfterTarget = -1;

      for (let k = curLineIdx; k < endLineIdxInclusive; k++) {
        const curLine = lines[k];
        const nextLine = lines[k + 1];
        const safeBoundary = !curLine.inFenceAfter && !(curLine.tableLike && nextLine.tableLike);
        if (safeBoundary) {
          if (curLine.end <= targetOffset) {
            chosenIdx = k;
          } else if (firstSafeAfterTarget < 0) {
            firstSafeAfterTarget = k;
          }
        }
        if (curLine.end > targetOffset && chosenIdx >= 0) break;
      }

      const splitIdx = chosenIdx >= 0 ? chosenIdx : firstSafeAfterTarget;
      if (splitIdx < 0) break;

      const chunk = trimEndCrlf(text.slice(curStart, lines[splitIdx].contentEnd));
      if (chunk.length > 0) {
        stableBlocks.push(chunk);
      }
      curLineIdx = splitIdx + 1;
      curStart = lines[curLineIdx].start;
    }

    if (isFinal) {
      return { tail: text.slice(curStart, endChar), offset: curStart };
    }
    const block = trimEndCrlf(text.slice(curStart, endChar));
    if (block.length > 0) {
      stableBlocks.push(block);
    }
    return { tail: '', offset: endChar };
  };

  let idx = 0;
  while (idx < lines.length) {
    const line = lines[idx];
    if (line.blank && !line.inFenceAfter && idx > regionStartLineIdx) {
      let prevContentIdx = idx - 1;
      while (prevContentIdx >= regionStartLineIdx && lines[prevContentIdx].blank) {
        prevContentIdx--;
      }
      let nextNonBlankIdx = idx + 1;
      while (nextNonBlankIdx < lines.length && lines[nextNonBlankIdx].blank) {
        nextNonBlankIdx++;
      }
      if (prevContentIdx >= regionStartLineIdx && nextNonBlankIdx < lines.length) {
        const nextLine = lines[nextNonBlankIdx];
        if (nextLine.leadingIndent < 4) {
          emitBoundedRegion(
            regionStartLineIdx,
            prevContentIdx,
            regionStart,
            lines[prevContentIdx].contentEnd,
            false,
          );
          regionStartLineIdx = nextNonBlankIdx;
          regionStart = nextLine.start;
          idx = nextNonBlankIdx;
          continue;
        }
      }
    }
    idx++;
  }

  const finalRes = emitBoundedRegion(
    regionStartLineIdx,
    lines.length - 1,
    regionStart,
    text.length,
    true,
  );
  return {
    stableBlocks,
    activeTail: finalRes.tail,
    activeTailOffset: finalRes.offset,
  };
}

/** Splits streaming Markdown into immutable completed blocks and an active tail. */
export function splitStreamingMarkdown(text: string): StreamingMarkdownSplit {
  const { stableBlocks, activeTail } = splitStreamingMarkdownWithOffset(text);
  return { stableBlocks, activeTail };
}

/**
 * Incrementally splits append-only streaming Markdown while reusing finalized
 * blocks when the previously finalized prefix matches verbatim.
 */
export function splitStreamingMarkdownIncremental(
  text: string,
  prev: IncrementalStreamingMarkdownState | null,
): IncrementalStreamingMarkdownState {
  if (
    prev &&
    prev.stablePrefixLen > 0 &&
    text.length >= prev.stablePrefixLen &&
    text.startsWith(prev.stablePrefix)
  ) {
    const tailRes = splitStreamingMarkdownWithOffset(text.slice(prev.stablePrefixLen));
    if (tailRes.stableBlocks.length === 0) {
      return {
        stableBlocks: prev.stableBlocks,
        activeTail: tailRes.activeTail,
        stablePrefixLen: prev.stablePrefixLen,
        stablePrefix: prev.stablePrefix,
      };
    }
    const nextStablePrefixLen = prev.stablePrefixLen + tailRes.activeTailOffset;
    return {
      stableBlocks: prev.stableBlocks.concat(tailRes.stableBlocks),
      activeTail: tailRes.activeTail,
      stablePrefixLen: nextStablePrefixLen,
      stablePrefix: text.slice(0, nextStablePrefixLen),
    };
  }
  const full = splitStreamingMarkdownWithOffset(text);
  return {
    stableBlocks: full.stableBlocks,
    activeTail: full.activeTail,
    stablePrefixLen: full.activeTailOffset,
    stablePrefix: full.activeTailOffset > 0 ? text.slice(0, full.activeTailOffset) : '',
  };
}

/**
 * Smoothly reveals newly streamed assistant text at display refresh rate while
 * mounting existing text without replay and snapping immediately on completion.
 */
export function useSmoothStreamingText(
  messageKey: string,
  targetText: string,
  streaming: boolean,
  onAdvance?: () => void,
): string {
  const [displayedLen, setDisplayedLen] = useState<number>(() => targetText.length);
  const displayedLenRef = useRef<number>(targetText.length);
  const prevKeyRef = useRef<string>(messageKey);
  const prevPrefixRef = useRef<string>(targetText);
  const targetRef = useRef<string>(targetText);
  const streamingRef = useRef<boolean>(streaming);
  const onAdvanceRef = useRef<(() => void) | undefined>(onAdvance);
  const rafIdRef = useRef<number>(0);
  const lastFrameTimeRef = useRef<number | null>(null);
  const lastNotifiedLenRef = useRef<number>(targetText.length);

  targetRef.current = targetText;
  streamingRef.current = streaming;
  onAdvanceRef.current = onAdvance;

  const keyChanged = prevKeyRef.current !== messageKey;
  const curLen = displayedLenRef.current;
  const safeCur = Math.max(0, Math.min(curLen, targetText.length));
  const prefixMismatch =
    safeCur > 0 &&
    (prevPrefixRef.current.length < safeCur ||
      !targetText.startsWith(prevPrefixRef.current.slice(0, safeCur)));
  const shrunk = targetText.length < curLen;
  const needsSnap = !streaming || keyChanged || shrunk || prefixMismatch;

  const cancelPendingFrame = () => {
    if (rafIdRef.current !== 0) {
      cancelAnimationFrame(rafIdRef.current);
      rafIdRef.current = 0;
    }
    lastFrameTimeRef.current = null;
  };

  useEffect(() => {
    return () => {
      cancelPendingFrame();
    };
  }, [messageKey, streaming]);

  useEffect(() => {
    prevKeyRef.current = messageKey;
    if (needsSnap) {
      cancelPendingFrame();
      displayedLenRef.current = targetText.length;
      prevPrefixRef.current = targetText;
      setDisplayedLen(targetText.length);
      return;
    }
    if (streaming && displayedLenRef.current < targetText.length && rafIdRef.current === 0) {
      const tick = (now: number) => {
        rafIdRef.current = 0;
        const latest = targetRef.current;
        if (!streamingRef.current) {
          displayedLenRef.current = latest.length;
          prevPrefixRef.current = latest;
          lastFrameTimeRef.current = null;
          setDisplayedLen(latest.length);
          return;
        }
        const dt = lastFrameTimeRef.current === null ? 16 : Math.max(1, now - lastFrameTimeRef.current);
        lastFrameTimeRef.current = now;
        const cur = Math.max(0, Math.min(displayedLenRef.current, latest.length));
        if (cur >= latest.length) {
          lastFrameTimeRef.current = null;
          return;
        }
        const next = advanceStreamingReveal(latest, cur, dt);
        displayedLenRef.current = next;
        prevPrefixRef.current = latest.slice(0, next);
        setDisplayedLen(next);
        if (next < latest.length) {
          rafIdRef.current = requestAnimationFrame(tick);
        } else {
          lastFrameTimeRef.current = null;
        }
      };
      rafIdRef.current = requestAnimationFrame(tick);
    }
  }, [messageKey, streaming, targetText, needsSnap]);

  useLayoutEffect(() => {
    if (streaming && displayedLen !== lastNotifiedLenRef.current) {
      lastNotifiedLenRef.current = displayedLen;
      onAdvanceRef.current?.();
    } else if (!streaming || needsSnap) {
      lastNotifiedLenRef.current = targetText.length;
    }
  }, [displayedLen, streaming, needsSnap, targetText.length]);

  const effectiveLen = needsSnap ? targetText.length : safeCur;
  return targetText.slice(0, effectiveLen);
}
