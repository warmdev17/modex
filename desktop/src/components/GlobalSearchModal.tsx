import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Loader2, Search, X } from 'lucide-react';
import {
  scanRemoteThreads,
  searchAcrossSessions,
  type GlobalSearchHit,
} from '../lib/globalSearch';
import { renderHighlightedText } from '../lib/highlightMatches';
import type { ChatMessage, SessionItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export interface GlobalSearchLabels {
  title: string;
  placeholder: string;
  close: string;
  clear: string;
  emptyPrompt: string;
  noMatches: string;
  noMatchesHintRemote: string;
  scanRemote: string;
  stopScan: string;
  scanningProgress: string;
  scanErrors: string;
  sourceTitle: string;
  sourceProject: string;
  sourceMessage: string;
  badgeRemote: string;
  resultsCount: string;
}

const DEFAULT_LABELS: GlobalSearchLabels = {
  title: 'Search across sessions',
  placeholder: 'Search titles, projects, or messages…',
  close: 'Close',
  clear: 'Clear search',
  emptyPrompt: 'Type to search session titles, projects, and cached messages.',
  noMatches: 'No matching sessions or messages.',
  noMatchesHintRemote: 'Try scanning uncached sessions to search older message history.',
  scanRemote: 'Scan uncached sessions',
  stopScan: 'Stop scan',
  scanningProgress: 'Scanning {scanned}/{total}…',
  scanErrors: '{count} failed',
  sourceTitle: 'Title',
  sourceProject: 'Project',
  sourceMessage: 'Message',
  badgeRemote: 'Remote',
  resultsCount: '{count} results',
};

const EMPTY_MESSAGES_MAP: Record<string, ChatMessage[] | undefined> = {};
const EMPTY_PROJECT_MAP: Record<string, string | undefined> = {};
const DEFAULT_REMOTE_LIMIT = 30;
const DEFAULT_REMOTE_CONCURRENCY = 3;

export interface GlobalSearchModalProps {
  open: boolean;
  threads: SessionItem[];
  messagesByThread?: Record<string, ChatMessage[] | undefined>;
  projectNameById?: Record<string, string | undefined>;
  client?: Pick<ModexWSClient, 'call'> | null;
  remoteScanLimit?: number;
  remoteScanConcurrency?: number;
  onSelect: (hit: GlobalSearchHit, query?: string) => void;
  onClose: () => void;
  labels?: Partial<GlobalSearchLabels>;
}

function hitDedupKey(hit: GlobalSearchHit): string {
  return `${hit.threadId}:${hit.messageId ?? hit.source}`;
}

export function GlobalSearchModal({
  open,
  threads,
  messagesByThread = EMPTY_MESSAGES_MAP,
  projectNameById = EMPTY_PROJECT_MAP,
  client = null,
  remoteScanLimit = DEFAULT_REMOTE_LIMIT,
  remoteScanConcurrency = DEFAULT_REMOTE_CONCURRENCY,
  onSelect,
  onClose,
  labels,
}: GlobalSearchModalProps) {
  const l = useMemo<GlobalSearchLabels>(() => ({ ...DEFAULT_LABELS, ...labels }), [labels]);
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState(0);
  const [remoteHits, setRemoteHits] = useState<GlobalSearchHit[]>([]);
  const [scanning, setScanning] = useState(false);
  const [scanProgress, setScanProgress] = useState<{ scanned: number; total: number }>({ scanned: 0, total: 0 });
  const [scanErrors, setScanErrors] = useState(0);
  const [scanCompletedForQuery, setScanCompletedForQuery] = useState<string | null>(null);

  const inputRef = useRef<HTMLInputElement | null>(null);
  const rowRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const abortRef = useRef<AbortController | null>(null);
  const scanGenRef = useRef(0);

  const stopRemoteScan = useCallback(() => {
    scanGenRef.current += 1;
    if (abortRef.current) {
      abortRef.current.abort();
      abortRef.current = null;
    }
    setScanning(false);
  }, []);

  useEffect(() => {
    if (!open) {
      stopRemoteScan();
      return;
    }
    setQuery('');
    setSelected(0);
    setRemoteHits([]);
    setScanProgress({ scanned: 0, total: 0 });
    setScanErrors(0);
    setScanCompletedForQuery(null);
    inputRef.current?.focus();
    return () => {
      stopRemoteScan();
    };
  }, [open, stopRemoteScan]);

  useEffect(() => {
    stopRemoteScan();
    setRemoteHits([]);
    setScanProgress({ scanned: 0, total: 0 });
    setScanErrors(0);
    setScanCompletedForQuery(null);
    setSelected(0);
  }, [query, stopRemoteScan]);

  const threadsById = useMemo(() => {
    const map: Record<string, SessionItem> = {};
    for (let i = 0; i < threads.length; i += 1) {
      map[threads[i].id] = threads[i];
    }
    return map;
  }, [threads]);

  const uncachedThreadIds = useMemo(() => {
    const ids: string[] = [];
    for (let i = 0; i < threads.length; i += 1) {
      const th = threads[i];
      const cached = messagesByThread[th.id];
      if (!cached || cached.length === 0) {
        ids.push(th.id);
      }
    }
    return ids;
  }, [messagesByThread, threads]);

  const localHits = useMemo(
    () =>
      searchAcrossSessions({
        query,
        threads,
        messagesByThread,
        projectNameById,
      }),
    [messagesByThread, projectNameById, query, threads],
  );

  const mergedHits = useMemo(() => {
    if (remoteHits.length === 0) return localHits;
    const seen = new Set<string>();
    const combined: GlobalSearchHit[] = [];
    for (let i = 0; i < localHits.length; i += 1) {
      const hit = localHits[i];
      const key = hitDedupKey(hit);
      if (seen.has(key)) continue;
      seen.add(key);
      combined.push(hit);
    }
    for (let i = 0; i < remoteHits.length; i += 1) {
      const hit = remoteHits[i];
      const key = hitDedupKey(hit);
      if (seen.has(key)) continue;
      seen.add(key);
      combined.push(hit);
    }
    combined.sort((a, b) => {
      if (b.score !== a.score) return b.score - a.score;
      if (b.updatedAt !== a.updatedAt) return b.updatedAt - a.updatedAt;
      return a.title.localeCompare(b.title);
    });
    return combined;
  }, [localHits, remoteHits]);

  useEffect(() => {
    if (selected >= mergedHits.length) {
      setSelected(mergedHits.length > 0 ? mergedHits.length - 1 : 0);
    }
  }, [mergedHits.length, selected]);

  useEffect(() => {
    if (!open) return;
    const row = rowRefs.current[selected];
    if (row && typeof row.scrollIntoView === 'function') {
      row.scrollIntoView({ block: 'nearest' });
    }
  }, [mergedHits, open, selected]);

  const handleClose = useCallback(() => {
    stopRemoteScan();
    onClose();
  }, [onClose, stopRemoteScan]);

  const startRemoteScan = useCallback(async () => {
    const trimmed = query.trim();
    if (!client || !trimmed || uncachedThreadIds.length === 0) return;
    stopRemoteScan();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    const gen = ++scanGenRef.current;
    const cappedTotal = Math.min(remoteScanLimit, uncachedThreadIds.length);
    setScanning(true);
    setScanProgress({ scanned: 0, total: cappedTotal });
    setScanErrors(0);
    setRemoteHits([]);

    try {
      const res = await scanRemoteThreads({
        client,
        threadIds: uncachedThreadIds,
        threadsById,
        projectNameById,
        query: trimmed,
        signal: ctrl.signal,
        concurrency: remoteScanConcurrency,
        limit: remoteScanLimit,
        onProgress: ({ scanned, total, hits }) => {
          if (gen !== scanGenRef.current) return;
          setScanProgress({ scanned, total });
          setRemoteHits(hits);
        },
      });
      if (gen !== scanGenRef.current) return;
      setRemoteHits(res.hits);
      setScanProgress({ scanned: res.scanned, total: res.total });
      setScanErrors(res.errors);
      if (!res.aborted) {
        setScanCompletedForQuery(trimmed);
      }
    } finally {
      if (gen === scanGenRef.current) {
        abortRef.current = null;
        setScanning(false);
      }
    }
  }, [
    client,
    projectNameById,
    query,
    remoteScanConcurrency,
    remoteScanLimit,
    stopRemoteScan,
    threadsById,
    uncachedThreadIds,
  ]);

  if (!open) return null;

  const trimmedQuery = query.trim();
  const canScanRemote = Boolean(client && trimmedQuery && uncachedThreadIds.length > 0);
  const scanPct =
    scanProgress.total > 0 ? Math.min(100, Math.round((scanProgress.scanned / scanProgress.total) * 100)) : 0;
  const sourceLabel = (source: GlobalSearchHit['source']) => {
    if (source === 'title') return l.sourceTitle;
    if (source === 'project') return l.sourceProject;
    return l.sourceMessage;
  };

  return (
    <div
      className="mx-modal-backdrop"
      onMouseDown={handleClose}
      role="dialog"
      aria-modal="true"
      aria-label={l.title}
    >
      <div
        className="mx-modal-card"
        style={{ maxWidth: 640 }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div className="mx-modal-head" style={{ gap: 10 }}>
          <Search size={16} style={{ color: 'var(--mx-subtext)', flexShrink: 0 }} aria-hidden="true" />
          <input
            ref={inputRef}
            type="text"
            className="mx-input"
            style={{ border: 'none', background: 'transparent', padding: 0, height: 28, flex: 1, minWidth: 0 }}
            placeholder={l.placeholder}
            aria-label={l.placeholder}
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                handleClose();
              } else if (e.key === 'ArrowDown') {
                e.preventDefault();
                setSelected((i) => (mergedHits.length === 0 ? 0 : Math.min(mergedHits.length - 1, i + 1)));
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                setSelected((i) => Math.max(0, i - 1));
              } else if (e.key === 'Enter' && mergedHits[selected]) {
                e.preventDefault();
                const hit = mergedHits[selected];
                stopRemoteScan();
                onSelect(hit, trimmedQuery);
                onClose();
              }
            }}
          />
          {query && (
            <button
              type="button"
              className="mx-btn mx-btn-outlined"
              style={{
                height: 24,
                minHeight: 24,
                padding: '0 8px',
                fontSize: 11,
                borderRadius: 999,
                flexShrink: 0,
              }}
              onClick={() => {
                setQuery('');
                inputRef.current?.focus();
              }}
              aria-label={l.clear}
              title={l.clear}
            >
              {l.clear}
            </button>
          )}
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            style={{ width: 28, height: 28, flexShrink: 0 }}
            onClick={handleClose}
            aria-label={l.close}
            title={l.close}
          >
            <X size={15} />
          </button>
        </div>

        <div
          style={{
            position: 'relative',
            height: 36,
            minHeight: 36,
            padding: '0 12px',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 8,
            borderBottom: '1px solid var(--mx-hairline)',
            background: 'var(--mx-mantle)',
            fontSize: 11.5,
            color: 'var(--mx-subtext)',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
            <span className="tabular" style={{ minWidth: 68 }}>
              {trimmedQuery ? l.resultsCount.replace('{count}', String(mergedHits.length)) : ''}
            </span>
            {scanning && (
              <span className="tabular" style={{ color: 'var(--mx-accent)', whiteSpace: 'nowrap' }}>
                {l.scanningProgress
                  .replace('{scanned}', String(scanProgress.scanned))
                  .replace('{total}', String(scanProgress.total))}
              </span>
            )}
            {!scanning && scanErrors > 0 && (
              <span className="tabular" style={{ color: 'var(--mx-warning)', whiteSpace: 'nowrap' }}>
                {l.scanErrors.replace('{count}', String(scanErrors))}
              </span>
            )}
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
            {canScanRemote && (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                style={{ height: 24, padding: '0 9px', fontSize: 11.5, gap: 5 }}
                onClick={scanning ? stopRemoteScan : () => void startRemoteScan()}
              >
                <span
                  aria-hidden="true"
                  style={{
                    width: 12,
                    height: 12,
                    display: 'inline-flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                    flexShrink: 0,
                  }}
                >
                  {scanning ? <Loader2 size={12} className="mx-spin" /> : <Search size={11} />}
                </span>
                <span>{scanning ? l.stopScan : l.scanRemote}</span>
              </button>
            )}
          </div>

          {scanning && (
            <div
              aria-hidden="true"
              style={{
                position: 'absolute',
                left: 0,
                right: 0,
                bottom: 0,
                height: 2,
                background: 'var(--mx-hairline)',
                pointerEvents: 'none',
              }}
            >
              <div
                style={{
                  width: `${scanPct}%`,
                  height: '100%',
                  background: 'var(--mx-accent)',
                  transition: 'width 120ms ease',
                }}
              />
            </div>
          )}
        </div>

        <div
          className="mx-modal-body"
          role="listbox"
          aria-label={l.title}
          style={{ padding: 8, gap: 3, maxHeight: 400, minHeight: 180 }}
        >
          {!trimmedQuery ? (
            <div style={{ padding: '28px 16px', textAlign: 'center', color: 'var(--mx-subtext)', fontSize: 13 }}>
              {l.emptyPrompt}
            </div>
          ) : mergedHits.length === 0 ? (
            <div style={{ padding: '28px 16px', textAlign: 'center', color: 'var(--mx-subtext)', fontSize: 13 }}>
              <div>{l.noMatches}</div>
              {canScanRemote && scanCompletedForQuery !== trimmedQuery && !scanning && (
                <div style={{ marginTop: 6, fontSize: 12 }}>{l.noMatchesHintRemote}</div>
              )}
            </div>
          ) : (
            mergedHits.map((hit, idx) => {
              const isSelected = idx === selected;
              return (
                <button
                  key={hit.id}
                  ref={(el) => {
                    rowRefs.current[idx] = el;
                  }}
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  className={`mx-popup-row ${isSelected ? 'selected' : ''}`}
                  style={{
                    flexDirection: 'column',
                    alignItems: 'stretch',
                    gap: 4,
                    padding: '8px 10px',
                    textAlign: 'left',
                  }}
                  onMouseEnter={() => setSelected(idx)}
                  onClick={() => {
                    stopRemoteScan();
                    onSelect(hit, trimmedQuery);
                    onClose();
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                    <span
                      style={{
                        fontSize: 12.5,
                        fontWeight: 600,
                        color: 'var(--mx-text)',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap',
                        flex: 1,
                        minWidth: 0,
                      }}
                    >
                      {renderHighlightedText(hit.title, trimmedQuery, isSelected)}
                    </span>
                    {hit.projectName && (
                      <span
                        className="mx-pill"
                        style={{
                          height: 18,
                          fontSize: 10.5,
                          padding: '0 6px',
                          flexShrink: 0,
                          maxWidth: 130,
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap',
                        }}
                      >
                        {renderHighlightedText(hit.projectName, trimmedQuery, isSelected)}
                      </span>
                    )}
                    <span
                      className="mx-pill"
                      style={{
                        height: 18,
                        fontSize: 10,
                        padding: '0 6px',
                        flexShrink: 0,
                        color: hit.remote ? 'var(--mx-accent)' : 'var(--mx-subtext)',
                      }}
                    >
                      {hit.remote ? `${sourceLabel(hit.source)} · ${l.badgeRemote}` : sourceLabel(hit.source)}
                    </span>
                  </div>
                  {hit.source === 'message' && hit.snippet && (
                    <div
                      style={{
                        fontSize: 12,
                        color: 'var(--mx-subtext)',
                        lineHeight: 1.4,
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        display: '-webkit-box',
                        WebkitLineClamp: 2,
                        WebkitBoxOrient: 'vertical',
                      }}
                    >
                      {renderHighlightedText(hit.snippet, trimmedQuery, isSelected)}
                    </div>
                  )}
                </button>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
