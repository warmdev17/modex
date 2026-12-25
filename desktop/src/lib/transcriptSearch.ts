import { findNormalizedMatchRanges, normalizeSearchText } from './searchNormalize';
import type { ChatMessage } from './types';

export interface TranscriptSearchMatch {
  messageId: string;
  matchIndexInMessage: number;
}

export interface TranscriptSearchOptions {
  excludedToolMessageIds?: ReadonlySet<string>;
}

export function findTranscriptMatches(
  messages: ChatMessage[],
  query: string,
  options?: TranscriptSearchOptions,
): TranscriptSearchMatch[] {
  const needle = query.trim();
  if (!normalizeSearchText(needle)) return [];
  const excludedToolMessageIds = options?.excludedToolMessageIds;
  const matches: TranscriptSearchMatch[] = [];
  for (const msg of messages) {
    let matchIndexInMessage = 0;
    if (msg.text) {
      const textRanges = findNormalizedMatchRanges(msg.text, needle);
      for (let i = 0; i < textRanges.length; i += 1) {
        matches.push({ messageId: msg.id, matchIndexInMessage });
        matchIndexInMessage += 1;
      }
    }
    if (excludedToolMessageIds?.has(msg.id)) continue;
    for (const tool of msg.tools) {
      if (tool.title) {
        const titleRanges = findNormalizedMatchRanges(tool.title, needle);
        for (let i = 0; i < titleRanges.length; i += 1) {
          matches.push({ messageId: msg.id, matchIndexInMessage });
          matchIndexInMessage += 1;
        }
      }
      if (tool.detail) {
        const detailRanges = findNormalizedMatchRanges(tool.detail, needle);
        for (let i = 0; i < detailRanges.length; i += 1) {
          matches.push({ messageId: msg.id, matchIndexInMessage });
          matchIndexInMessage += 1;
        }
      }
    }
  }
  return matches;
}
