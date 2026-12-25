import { useEffect, useRef } from 'react';
import { ChevronDown, ChevronUp } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import type { ChatMessage } from '../lib/types';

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

interface TranscriptSearchBarProps {
  t: Dict;
  open: boolean;
  query: string;
  matchCount: number;
  activeMatchIndex: number;
  focusNonce?: number;
  onChangeQuery: (query: string) => void;
  onNext: () => void;
  onPrev: () => void;
  onClose: () => void;
}

export function TranscriptSearchBar({
  t,
  open,
  query,
  matchCount,
  activeMatchIndex,
  focusNonce = 0,
  onChangeQuery,
  onNext,
  onPrev,
  onClose,
}: TranscriptSearchBarProps) {
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const el = inputRef.current;
    if (!el) return;
    el.focus();
    if (focusNonce > 0) {
      el.select();
    }
  }, [open, focusNonce]);

  if (!open) return null;

  const hasQuery = query.trim().length > 0;
  const countLabel = !hasQuery
    ? ''
    : matchCount === 0
      ? t.transcriptSearchNoMatches
      : `${Math.min(activeMatchIndex + 1, matchCount)} / ${matchCount}`;

  return (
    <div className="mx-transcript-search-wrap">
      <div
        className="mx-transcript-search-bar"
        role="search"
        aria-label={t.transcriptSearchLabel}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            onClose();
          }
        }}
      >
        <ChatGlyph name="search" size={14} style={{ color: 'var(--mx-subtext)' }} />
        <input
          ref={inputRef}
          type="text"
          className="mx-transcript-search-input"
          placeholder={t.transcriptSearchPlaceholder}
          aria-label={t.transcriptSearchLabel}
          value={query}
          onChange={(e) => onChangeQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              if (matchCount === 0) return;
              if (e.shiftKey) {
                onPrev();
              } else {
                onNext();
              }
            }
          }}
        />
        {countLabel && (
          <span
            className={`mx-transcript-search-count ${matchCount === 0 ? 'empty' : ''}`}
            aria-live="polite"
          >
            {countLabel}
          </span>
        )}
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 28, height: 28 }}
          disabled={matchCount === 0}
          onClick={onPrev}
          title={`${t.transcriptSearchPrev} (Shift+Enter)`}
          aria-label={t.transcriptSearchPrev}
        >
          <ChevronUp size={15} />
        </button>
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 28, height: 28 }}
          disabled={matchCount === 0}
          onClick={onNext}
          title={`${t.transcriptSearchNext} (Enter)`}
          aria-label={t.transcriptSearchNext}
        >
          <ChevronDown size={15} />
        </button>
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 28, height: 28 }}
          onClick={onClose}
          title={`${t.close} (Esc)`}
          aria-label={t.close}
        >
          <ChatGlyph name="close" size={14} />
        </button>
      </div>
    </div>
  );
}
