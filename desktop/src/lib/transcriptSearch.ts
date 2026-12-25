import type { ChatMessage } from './types';

export interface TranscriptSearchMatch {
  messageId: string;
  matchIndexInMessage: number;
}

export function findTranscriptMatches(
  messages: ChatMessage[],
  query: string,
): TranscriptSearchMatch[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [];
  const matches: TranscriptSearchMatch[] = [];
  for (const msg of messages) {
    if (!msg.text) continue;
    const haystack = msg.text.toLowerCase();
    let offset = 0;
    let matchIndexInMessage = 0;
    while (offset <= haystack.length - needle.length) {
      const found = haystack.indexOf(needle, offset);
      if (found < 0) break;
      matches.push({ messageId: msg.id, matchIndexInMessage });
      matchIndexInMessage += 1;
      offset = found + needle.length;
    }
  }
  return matches;
}
