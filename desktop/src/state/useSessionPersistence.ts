import { useCallback, useEffect, useRef, useState } from 'react';
import type { AttachmentItem, ChatMessage } from '../lib/types';
import {
  loadBookmarks,
  removeBookmark,
  saveBookmarks,
  toggleBookmark,
  type BookmarkEntry,
  type BookmarkInput,
} from './bookmarks';

export const DRAFTS_STORAGE_KEY = 'modex.desktop.drafts.v1';
export const ATTACHMENTS_STORAGE_KEY = 'modex.desktop.attachments.v1';
const MAX_STORED_COMPOSER_KEYS = 64;
const MAX_STORED_DRAFT_CHARS = 32768;
const MAX_CACHED_MESSAGE_THREADS = 30;
export const MAX_CACHED_MESSAGE_BYTES = 12 * 1024 * 1024;
const CACHE_STREAM_DEBOUNCE_MS = 300;

function estimateMessagesBytes(messages: ChatMessage[]): number {
  let total = 0;
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    total += 256 + m.text.length * 2;
    for (let j = 0; j < m.tools.length; j += 1) {
      const tl = m.tools[j];
      total += (tl.title?.length ?? 0) * 2 + (tl.detail?.length ?? 0) * 2;
    }
  }
  return total;
}

export function loadStoredDrafts(): Record<string, string> {
  try {
    const raw = localStorage.getItem(DRAFTS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, string> = {};
    const entries = Object.entries(parsed as Record<string, unknown>);
    for (const [key, val] of entries.slice(-MAX_STORED_COMPOSER_KEYS)) {
      if (!key || typeof val !== 'string' || val.length === 0) continue;
      out[key] = val.slice(0, MAX_STORED_DRAFT_CHARS);
    }
    return out;
  } catch {
    return {};
  }
}

export function saveStoredDrafts(drafts: Record<string, string>): void {
  try {
    const entries = Object.entries(drafts).filter(([k, v]) => Boolean(k) && typeof v === 'string' && v.length > 0);
    const bounded = Object.fromEntries(
      entries.slice(-MAX_STORED_COMPOSER_KEYS).map(([k, v]) => [k, v.slice(0, MAX_STORED_DRAFT_CHARS)]),
    );
    localStorage.setItem(DRAFTS_STORAGE_KEY, JSON.stringify(bounded));
  } catch {
    // Ignore storage quota/unavailable errors.
  }
}

export function loadStoredAttachments(): Record<string, AttachmentItem[]> {
  try {
    const raw = localStorage.getItem(ATTACHMENTS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, AttachmentItem[]> = {};
    for (const [key, val] of Object.entries(parsed as Record<string, unknown>).slice(-MAX_STORED_COMPOSER_KEYS)) {
      if (!key || !Array.isArray(val)) continue;
      const items: AttachmentItem[] = [];
      for (const item of val.slice(0, 32)) {
        if (!item || typeof item !== 'object') continue;
        const rec = item as Record<string, unknown>;
        if (typeof rec.path !== 'string' || !rec.path.trim()) continue;
        if (typeof rec.name !== 'string') continue;
        const kind = rec.kind === 'image' ? 'image' : 'file';
        items.push({
          path: rec.path,
          name: rec.name,
          kind,
          size: typeof rec.size === 'number' ? rec.size : undefined,
        });
      }
      if (items.length > 0) out[key] = items;
    }
    return out;
  } catch {
    return {};
  }
}

export function saveStoredAttachments(byThread: Record<string, AttachmentItem[]>): void {
  try {
    const entries = Object.entries(byThread).filter(([k, v]) => Boolean(k) && Array.isArray(v) && v.length > 0);
    const bounded = Object.fromEntries(entries.slice(-MAX_STORED_COMPOSER_KEYS).map(([k, v]) => [k, v.slice(0, 32)]));
    localStorage.setItem(ATTACHMENTS_STORAGE_KEY, JSON.stringify(bounded));
  } catch {
    // Ignore storage quota/unavailable errors.
  }
}

export function useSessionPersistence(onBeforeUnmount?: () => void) {
  const [drafts, setDrafts] = useState<Record<string, string>>(loadStoredDrafts);
  const [attachmentsByThread, setAttachmentsByThread] = useState<Record<string, AttachmentItem[]>>(loadStoredAttachments);

  const draftsRef = useRef<Record<string, string>>(drafts);
  draftsRef.current = drafts;
  const attachmentsByThreadRef = useRef<Record<string, AttachmentItem[]>>(attachmentsByThread);
  attachmentsByThreadRef.current = attachmentsByThread;
  const onBeforeUnmountRef = useRef(onBeforeUnmount);
  onBeforeUnmountRef.current = onBeforeUnmount;

  useEffect(() => {
    const timer = window.setTimeout(() => {
      saveStoredDrafts(drafts);
      saveStoredAttachments(attachmentsByThread);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [attachmentsByThread, drafts]);

  useEffect(() => {
    const flushComposerStorage = () => {
      saveStoredDrafts(draftsRef.current);
      saveStoredAttachments(attachmentsByThreadRef.current);
    };
    window.addEventListener('beforeunload', flushComposerStorage);
    window.addEventListener('pagehide', flushComposerStorage);
    return () => {
      flushComposerStorage();
      window.removeEventListener('beforeunload', flushComposerStorage);
      window.removeEventListener('pagehide', flushComposerStorage);
      onBeforeUnmountRef.current?.();
    };
  }, []);

  return {
    drafts,
    setDrafts,
    draftsRef,
    attachmentsByThread,
    setAttachmentsByThread,
    attachmentsByThreadRef,
  };
}

export function useHostBookmarks(hostKey: string) {
  const [bookmarks, setBookmarks] = useState<BookmarkEntry[]>(() => loadBookmarks(hostKey));
  const hostKeyRef = useRef(hostKey);
  hostKeyRef.current = hostKey;

  useEffect(() => {
    setBookmarks(loadBookmarks(hostKey));
  }, [hostKey]);

  const toggleMessageBookmark = useCallback((entry: BookmarkInput): boolean => {
    const res = toggleBookmark(hostKeyRef.current, entry);
    setBookmarks(res.bookmarks);
    return res.bookmarked;
  }, []);

  const removeMessageBookmark = useCallback((threadId: string, messageId: string): void => {
    const next = removeBookmark(hostKeyRef.current, threadId, messageId);
    setBookmarks(next);
  }, []);

  const pruneBookmarksForRemovedThreads = useCallback((removedThreadIds: string[]): void => {
    if (removedThreadIds.length === 0) return;
    const removed = new Set(removedThreadIds.map((id) => id.trim()).filter(Boolean));
    if (removed.size === 0) return;
    const current = loadBookmarks(hostKeyRef.current);
    const next = current.filter((b) => !removed.has(b.threadId));
    if (next.length === current.length) return;
    setBookmarks(saveBookmarks(hostKeyRef.current, next));
  }, []);

  return {
    bookmarks,
    toggleMessageBookmark,
    removeMessageBookmark,
    pruneBookmarksForRemovedThreads,
  };
}

export function useMessagesSearchCache(activeHostId: string, activeThreadId: string, messages: ChatMessage[]) {
  const cacheRef = useRef<Map<string, ChatMessage[]>>(new Map());
  const bytesRef = useRef<Map<string, number>>(new Map());
  const totalBytesRef = useRef<number>(0);
  const hostRef = useRef(activeHostId);
  const pendingRef = useRef<{ threadId: string; messages: ChatMessage[] } | null>(null);
  const timerRef = useRef<number | null>(null);
  const lastThreadRef = useRef<string>(activeThreadId);

  const upsertEntry = useCallback((threadId: string, msgs: ChatMessage[]) => {
    if (!threadId || msgs.length === 0) return;
    const map = cacheRef.current;
    const bytesMap = bytesRef.current;
    const prevBytes = bytesMap.get(threadId) ?? 0;
    const nextBytes = estimateMessagesBytes(msgs);
    if (map.has(threadId)) {
      map.delete(threadId);
    }
    map.set(threadId, msgs);
    bytesMap.set(threadId, nextBytes);
    totalBytesRef.current += nextBytes - prevBytes;

    while (map.size > MAX_CACHED_MESSAGE_THREADS || (map.size > 1 && totalBytesRef.current > MAX_CACHED_MESSAGE_BYTES)) {
      const oldestKey = map.keys().next().value;
      if (oldestKey === undefined || oldestKey === threadId) break;
      map.delete(oldestKey);
      const evicted = bytesMap.get(oldestKey) ?? 0;
      bytesMap.delete(oldestKey);
      totalBytesRef.current = Math.max(0, totalBytesRef.current - evicted);
    }
  }, []);

  const flushPending = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    const pending = pendingRef.current;
    pendingRef.current = null;
    if (pending) {
      upsertEntry(pending.threadId, pending.messages);
    }
  }, [upsertEntry]);

  useEffect(() => {
    if (hostRef.current !== activeHostId) {
      hostRef.current = activeHostId;
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      pendingRef.current = null;
      cacheRef.current.clear();
      bytesRef.current.clear();
      totalBytesRef.current = 0;
    }
  }, [activeHostId]);

  useEffect(() => {
    if (lastThreadRef.current !== activeThreadId) {
      flushPending();
      lastThreadRef.current = activeThreadId;
    }
    if (!activeThreadId || messages.length === 0) return;
    if (!cacheRef.current.has(activeThreadId)) {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      pendingRef.current = null;
      upsertEntry(activeThreadId, messages);
      return;
    }
    pendingRef.current = { threadId: activeThreadId, messages };
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
    }
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      const pending = pendingRef.current;
      pendingRef.current = null;
      if (pending) {
        upsertEntry(pending.threadId, pending.messages);
      }
    }, CACHE_STREAM_DEBOUNCE_MS);
  }, [activeThreadId, flushPending, messages, upsertEntry]);

  useEffect(() => () => flushPending(), [flushPending]);

  const pruneCachedMessages = useCallback((removedThreadIds: string[]) => {
    const map = cacheRef.current;
    const bytesMap = bytesRef.current;
    for (const id of removedThreadIds) {
      if (pendingRef.current?.threadId === id) {
        pendingRef.current = null;
      }
      map.delete(id);
      const removed = bytesMap.get(id) ?? 0;
      bytesMap.delete(id);
      totalBytesRef.current = Math.max(0, totalBytesRef.current - removed);
    }
  }, []);

  const clearCachedMessages = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    pendingRef.current = null;
    cacheRef.current.clear();
    bytesRef.current.clear();
    totalBytesRef.current = 0;
  }, []);

  const trimCachedMessages = useCallback(
    (keepThreadId?: string) => {
      flushPending();
      const map = cacheRef.current;
      const bytesMap = bytesRef.current;
      if (!keepThreadId || !map.has(keepThreadId)) {
        map.clear();
        bytesMap.clear();
        totalBytesRef.current = 0;
        return;
      }
      const keptMsgs = map.get(keepThreadId)!;
      const keptBytes = bytesMap.get(keepThreadId) ?? estimateMessagesBytes(keptMsgs);
      map.clear();
      bytesMap.clear();
      map.set(keepThreadId, keptMsgs);
      bytesMap.set(keepThreadId, keptBytes);
      totalBytesRef.current = keptBytes;
    },
    [flushPending],
  );

  const getCachedMessages = useCallback(
    (threadId: string): ChatMessage[] | undefined => {
      if (pendingRef.current?.threadId === threadId) {
        return pendingRef.current.messages;
      }
      return cacheRef.current.get(threadId);
    },
    [],
  );

  const getMessagesSnapshot = useCallback((): Record<string, ChatMessage[] | undefined> => {
    flushPending();
    const out: Record<string, ChatMessage[] | undefined> = {};
    cacheRef.current.forEach((msgs, id) => {
      out[id] = msgs;
    });
    return out;
  }, [flushPending]);

  return {
    pruneCachedMessages,
    clearCachedMessages,
    trimCachedMessages,
    getCachedMessages,
    getMessagesSnapshot,
  };
}
