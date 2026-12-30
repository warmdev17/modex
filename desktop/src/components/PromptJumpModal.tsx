import { useEffect, useMemo, useRef, useState } from 'react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { buildHighlightedSnippet, renderHighlightedText } from '../lib/highlightMatches';
import { includesNormalizedSearch } from '../lib/searchNormalize';
import type { ChatMessage, PromptIndexEntry } from '../lib/types';

interface PromptEntry {
  messageId: string;
  index: number;
  fullText: string;
  preview: string;
  remote?: PromptIndexEntry;
}

interface PromptJumpModalProps {
  t: Dict;
  open: boolean;
  messages: ChatMessage[];
  promptIndex?: PromptIndexEntry[];
  hasOlderHistory?: boolean;
  loadingOlder?: boolean;
  onLoadOlder?: () => void;
  onSelectPrompt: (messageId: string) => void;
  onSelectRemotePrompt?: (entry: PromptIndexEntry) => void;
  onClose: () => void;
}

function collapsePromptText(msg: ChatMessage): string {
  const collapsed = msg.text.replace(/\s+/g, ' ').trim();
  if (collapsed) return collapsed;
  if (msg.attachments.length > 0) {
    return msg.attachments.map((a) => a.name || a.path).filter(Boolean).join(', ');
  }
  return '';
}

export function PromptJumpModal({
  t,
  open,
  messages,
  promptIndex = [],
  hasOlderHistory = false,
  loadingOlder = false,
  onLoadOlder,
  onSelectPrompt,
  onSelectRemotePrompt,
  onClose,
}: PromptJumpModalProps) {
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState(0);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const rowRefs = useRef<Array<HTMLButtonElement | null>>([]);

  useEffect(() => {
    if (!open) return;
    setQuery('');
    setSelected(0);
    inputRef.current?.focus();
  }, [open]);

  const prompts = useMemo<PromptEntry[]>(() => {
    const localById = new Map<string, ChatMessage>();
    for (const msg of messages) {
      if (msg.role === 'user' && msg.id) localById.set(msg.id, msg);
    }
    const entries: PromptEntry[] = [];
    const seenIds = new Set<string>();
    for (const idxItem of promptIndex) {
      if (!idxItem.id && !idxItem.preview) continue;
      if (idxItem.id && seenIds.has(idxItem.id)) continue;
      if (idxItem.id) seenIds.add(idxItem.id);
      const local = idxItem.id ? localById.get(idxItem.id) : undefined;
      const fullText = local ? collapsePromptText(local) || idxItem.preview : idxItem.preview;
      if (!fullText) continue;
      entries.push({
        messageId: idxItem.id || `remote-${entries.length}`,
        index: entries.length + 1,
        fullText,
        preview: buildHighlightedSnippet(fullText, '', 160),
        remote: !local && idxItem.cursor ? idxItem : undefined,
      });
    }
    for (const msg of messages) {
      if (msg.role !== 'user' || (msg.id && seenIds.has(msg.id))) continue;
      const fullText = collapsePromptText(msg);
      if (!fullText) continue;
      if (msg.id) seenIds.add(msg.id);
      entries.push({
        messageId: msg.id,
        index: entries.length + 1,
        fullText,
        preview: buildHighlightedSnippet(fullText, '', 160),
      });
    }
    return entries;
  }, [messages, promptIndex]);

  const selectEntry = (entry: PromptEntry) => {
    if (entry.remote && onSelectRemotePrompt) {
      onSelectRemotePrompt(entry.remote);
    } else {
      onSelectPrompt(entry.messageId);
    }
    onClose();
  };

  const filtered = useMemo(() => {
    const q = query.trim();
    if (!q) return prompts;
    const qLower = q.toLowerCase();
    return prompts.filter(
      (entry) =>
        includesNormalizedSearch(entry.fullText, q) ||
        `#${entry.index}`.includes(qLower) ||
        String(entry.index) === q,
    );
  }, [prompts, query]);

  useEffect(() => {
    setSelected(0);
  }, [query]);

  useEffect(() => {
    if (!open) return;
    const row = rowRefs.current[selected];
    if (row && typeof row.scrollIntoView === 'function') {
      row.scrollIntoView({ block: 'nearest' });
    }
  }, [open, selected, filtered]);

  if (!open) return null;

  return (
    <div
      className="mx-modal-backdrop"
      onMouseDown={onClose}
      role="dialog"
      aria-modal="true"
      aria-label={t.promptJumpTitle}
    >
      <div
        className="mx-modal-card"
        style={{ maxWidth: 560 }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div className="mx-modal-head" style={{ gap: 10 }}>
          <ChatGlyph name="search" size={16} style={{ color: 'var(--mx-subtext)' }} />
          <input
            ref={inputRef}
            type="text"
            className="mx-input mx-prompt-jump-input"
            style={{ border: 'none', background: 'transparent', padding: 0, height: 28 }}
            placeholder={t.promptJumpPlaceholder}
            aria-label={t.promptJumpPlaceholder}
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                onClose();
              } else if (e.key === 'ArrowDown') {
                e.preventDefault();
                setSelected((i) => (filtered.length === 0 ? 0 : Math.min(filtered.length - 1, i + 1)));
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                setSelected((i) => Math.max(0, i - 1));
              } else if (e.key === 'Enter' && filtered[selected]) {
                e.preventDefault();
                selectEntry(filtered[selected]);
              }
            }}
          />
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            onClick={onClose}
            aria-label={t.close}
          >
            <ChatGlyph name="close" size={15} />
          </button>
        </div>

        <div className="mx-modal-body" style={{ padding: 8, gap: 3, maxHeight: 380 }}>
          {filtered.map((entry, idx) => (
            <button
              key={entry.messageId}
              ref={(el) => {
                rowRefs.current[idx] = el;
              }}
              type="button"
              className={`mx-popup-row mx-prompt-jump-row ${idx === selected ? 'selected' : ''}`}
              onClick={() => selectEntry(entry)}
            >
              <span className="mx-prompt-jump-idx">
                {renderHighlightedText(`#${entry.index}`, query, idx === selected)}
              </span>
              <span className="mx-prompt-jump-text">
                {renderHighlightedText(
                  query.trim() ? buildHighlightedSnippet(entry.fullText, query, 160) : entry.preview,
                  query,
                  idx === selected,
                )}
              </span>
            </button>
          ))}
          {filtered.length === 0 && (
            <div style={{ padding: 18, textAlign: 'center', color: 'var(--mx-subtext)', fontSize: 13 }}>
              {prompts.length === 0 ? t.promptJumpEmpty : t.promptJumpNoMatches}
            </div>
          )}
          {hasOlderHistory && onLoadOlder && (
            <div style={{ display: 'flex', justifyContent: 'center', padding: '6px 0 4px' }}>
              <button
                type="button"
                className="mx-transcript-search-older-btn"
                disabled={loadingOlder}
                onClick={onLoadOlder}
              >
                {loadingOlder ? t.transcriptSearchingOlder : t.loadOlder}
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
