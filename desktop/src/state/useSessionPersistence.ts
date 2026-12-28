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
  const hostRef = useRef(activeHostId);

  useEffect(() => {
    if (hostRef.current !== activeHostId) {
      hostRef.current = activeHostId;
      cacheRef.current.clear();
    }
  }, [activeHostId]);

  useEffect(() => {
    if (!activeThreadId || messages.length === 0) return;
    const map = cacheRef.current;
    if (map.has(activeThreadId)) {
      map.delete(activeThreadId);
    }
    map.set(activeThreadId, messages);
    while (map.size > MAX_CACHED_MESSAGE_THREADS) {
      const oldestKey = map.keys().next().value;
      if (oldestKey === undefined) break;
      map.delete(oldestKey);
    }
  }, [activeThreadId, messages]);

  const pruneCachedMessages = useCallback((removedThreadIds: string[]) => {
    const map = cacheRef.current;
    for (const id of removedThreadIds) {
      map.delete(id);
    }
  }, []);

  const clearCachedMessages = useCallback(() => {
    cacheRef.current.clear();
  }, []);

  const getCachedMessages = useCallback(
    (threadId: string): ChatMessage[] | undefined => cacheRef.current.get(threadId),
    [],
  );

  const getMessagesSnapshot = useCallback((): Record<string, ChatMessage[] | undefined> => {
    const out: Record<string, ChatMessage[] | undefined> = {};
    cacheRef.current.forEach((msgs, id) => {
      out[id] = msgs;
    });
    return out;
  }, []);

  return {
    pruneCachedMessages,
    clearCachedMessages,
    getCachedMessages,
    getMessagesSnapshot,
  };
}
