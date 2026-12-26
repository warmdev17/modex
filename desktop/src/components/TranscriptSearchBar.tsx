import { useEffect, useRef } from 'react';
import { ChevronDown, ChevronUp } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';

export { findTranscriptMatches, type TranscriptSearchMatch } from '../lib/transcriptSearch';

interface TranscriptSearchBarProps {
  t: Dict;
  open: boolean;
  query: string;
  matchCount: number;
  activeMatchIndex: number;
  focusNonce?: number;
  hasOlderHistory?: boolean;
  loadingOlder?: boolean;
  onSearchOlder?: () => void;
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
  hasOlderHistory = false,
  loadingOlder = false,
  onSearchOlder,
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
              if (matchCount === 0) {
                if (!e.shiftKey && hasOlderHistory && !loadingOlder && onSearchOlder) {
                  onSearchOlder();
                }
                return;
              }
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
        {hasQuery && matchCount === 0 && (hasOlderHistory || loadingOlder) && onSearchOlder && (
          <button
            type="button"
            className="mx-transcript-search-older-btn"
            disabled={loadingOlder}
            onClick={onSearchOlder}
          >
            {loadingOlder ? t.transcriptSearchingOlder : t.transcriptSearchOlder}
          </button>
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
