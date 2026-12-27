import type { SyntaxRole, SyntaxToken } from './syntax';

export interface WordDiffSpan {
  text: string;
  changed: boolean;
}

export interface WordDiffPair {
  left: WordDiffSpan[];
  right: WordDiffSpan[];
}

export interface StyledDiffSegment {
  text: string;
  role?: SyntaxRole;
  changed: boolean;
}

/** Upper bound on either line length so minified lines skip O(N*M) token diffing. */
export const MAX_WORD_DIFF_LINE_CHARS = 600;

/** Upper bound on trimmed middle-section token product (220 * 220 = 48,400 cells). */
export const MAX_WORD_DIFF_TOKENS = 220;

const TOKEN_RE = /[\p{L}\p{N}_]+|\s+|[^\s\p{L}\p{N}_]/gu;
const MAX_LCS_CELLS = MAX_WORD_DIFF_TOKENS * MAX_WORD_DIFF_TOKENS;

function tokenizeForWordDiff(line: string): string[] {
  if (!line) return [];
  return line.match(TOKEN_RE) ?? [line];
}

function pushSpan(out: WordDiffSpan[], text: string, changed: boolean): void {
  if (!text) return;
  const last = out[out.length - 1];
  if (last && last.changed === changed) {
    last.text += text;
  } else {
    out.push({ text, changed });
  }
}

/**
 * Computes token-level inline diff spans for a paired removed/added line using
 * prefix/suffix trimming plus bounded LCS dynamic programming.
 * Returns `null` when either line exceeds `MAX_WORD_DIFF_LINE_CHARS` or the
 * trimmed token product exceeds `MAX_WORD_DIFF_TOKENS^2`.
 */
export function computeWordDiff(oldLine: string, newLine: string): WordDiffPair | null {
  if (oldLine.length > MAX_WORD_DIFF_LINE_CHARS || newLine.length > MAX_WORD_DIFF_LINE_CHARS) {
    return null;
  }

  if (oldLine === newLine) {
    return {
      left: oldLine ? [{ text: oldLine, changed: false }] : [],
      right: newLine ? [{ text: newLine, changed: false }] : [],
    };
  }

  const oldTokens = tokenizeForWordDiff(oldLine);
  const newTokens = tokenizeForWordDiff(newLine);

  let prefixLen = 0;
  const minLen = Math.min(oldTokens.length, newTokens.length);
  while (prefixLen < minLen && oldTokens[prefixLen] === newTokens[prefixLen]) {
    prefixLen += 1;
  }

  let suffixLen = 0;
  const maxSuffix = minLen - prefixLen;
  while (
    suffixLen < maxSuffix &&
    oldTokens[oldTokens.length - 1 - suffixLen] === newTokens[newTokens.length - 1 - suffixLen]
  ) {
    suffixLen += 1;
  }

  const oldMid = oldTokens.slice(prefixLen, oldTokens.length - suffixLen);
  const newMid = newTokens.slice(prefixLen, newTokens.length - suffixLen);

  const m = oldMid.length;
  const n = newMid.length;
  if (m * n > MAX_LCS_CELLS) {
    return null;
  }

  const prefixText = prefixLen > 0 ? oldTokens.slice(0, prefixLen).join('') : '';
  const suffixText = suffixLen > 0 ? oldTokens.slice(oldTokens.length - suffixLen).join('') : '';

  const left: WordDiffSpan[] = [];
  const right: WordDiffSpan[] = [];
  pushSpan(left, prefixText, false);
  pushSpan(right, prefixText, false);

  if (m === 0) {
    pushSpan(right, newMid.join(''), true);
  } else if (n === 0) {
    pushSpan(left, oldMid.join(''), true);
  } else {
    const cols = n + 1;
    const dp = new Int32Array((m + 1) * cols);

    for (let i = m - 1; i >= 0; i -= 1) {
      const rowOffset = i * cols;
      const nextRowOffset = (i + 1) * cols;
      const a = oldMid[i];
      for (let j = n - 1; j >= 0; j -= 1) {
        if (a === newMid[j]) {
          dp[rowOffset + j] = dp[nextRowOffset + j + 1] + 1;
        } else {
          const down = dp[nextRowOffset + j];
          const rightVal = dp[rowOffset + j + 1];
          dp[rowOffset + j] = down >= rightVal ? down : rightVal;
        }
      }
    }

    let i = 0;
    let j = 0;
    while (i < m && j < n) {
      if (oldMid[i] === newMid[j]) {
        pushSpan(left, oldMid[i], false);
        pushSpan(right, newMid[j], false);
        i += 1;
        j += 1;
      } else if (dp[(i + 1) * cols + j] >= dp[i * cols + (j + 1)]) {
        pushSpan(left, oldMid[i], true);
        i += 1;
      } else {
        pushSpan(right, newMid[j], true);
        j += 1;
      }
    }
    while (i < m) {
      pushSpan(left, oldMid[i], true);
      i += 1;
    }
    while (j < n) {
      pushSpan(right, newMid[j], true);
      j += 1;
    }
  }

  pushSpan(left, suffixText, false);
  pushSpan(right, suffixText, false);

  return { left, right };
}

/**
 * Overlays word-level change spans onto syntax-highlighted tokens covering the
 * same line text so both token colors and inline change markers stay intact.
 */
export function overlayWordDiffOnTokens(
  tokens: SyntaxToken[] | null,
  spans: WordDiffSpan[] | null | undefined,
  fallbackText: string,
): StyledDiffSegment[] {
  if (!spans || spans.length === 0) {
    if (!tokens || tokens.length === 0) {
      return [{ text: fallbackText, changed: false }];
    }
    return tokens.map((tok) => ({ text: tok.text, role: tok.role, changed: false }));
  }

  if (!tokens || tokens.length === 0) {
    return spans.map((sp) => ({ text: sp.text, changed: sp.changed }));
  }

  const out: StyledDiffSegment[] = [];
  let ti = 0;
  let tOff = 0;
  let si = 0;
  let sOff = 0;

  while (ti < tokens.length && si < spans.length) {
    const tok = tokens[ti];
    const sp = spans[si];
    const tRem = tok.text.length - tOff;
    const sRem = sp.text.length - sOff;
    const step = Math.min(tRem, sRem);
    if (step > 0) {
      out.push({
        text: tok.text.slice(tOff, tOff + step),
        role: tok.role,
        changed: sp.changed,
      });
    }
    tOff += step;
    sOff += step;
    if (tOff >= tok.text.length) {
      ti += 1;
      tOff = 0;
    }
    if (sOff >= sp.text.length) {
      si += 1;
      sOff = 0;
    }
  }

  while (ti < tokens.length) {
    const tok = tokens[ti];
    if (tOff < tok.text.length) {
      out.push({ text: tok.text.slice(tOff), role: tok.role, changed: false });
    }
    ti += 1;
    tOff = 0;
  }

  while (si < spans.length) {
    const sp = spans[si];
    if (sOff < sp.text.length) {
      out.push({ text: sp.text.slice(sOff), changed: sp.changed });
    }
    si += 1;
    sOff = 0;
  }

  return out;
}
