import type { ChatMessage } from '../lib/types';

export const BOOKMARKS_STORAGE_KEY = 'modex.bookmarks.v1';
export const MAX_BOOKMARKS_PER_HOST = 200;

export interface BookmarkEntry {
  id: string;
  threadId: string;
  messageId: string;
  role?: ChatMessage['role'];
  snippet: string;
  threadTitle?: string;
  createdAt: number;
}

export interface BookmarkInput {
  threadId: string;
  messageId: string;
  role?: ChatMessage['role'];
  snippet: string;
  threadTitle?: string;
  createdAt?: number;
}

interface BookmarkStorePayload {
  version: 1;
  hosts: Record<string, BookmarkEntry[]>;
}

const MAX_SNIPPET_LEN = 240;
const VALID_ROLES = new Set<ChatMessage['role']>(['user', 'assistant', 'system', 'error']);
const COMBINING_MARK_RE = /^\p{M}/u;

function isLowSurrogate(code: number): boolean {
  return code >= 0xdc00 && code <= 0xdfff;
}

function isHighSurrogate(code: number): boolean {
  return code >= 0xd800 && code <= 0xdbff;
}

function snapSnippetCutEnd(text: string, idx: number): number {
  let i = Math.max(0, Math.min(text.length, idx));
  if (i > 0 && i < text.length && isHighSurrogate(text.charCodeAt(i - 1)) && isLowSurrogate(text.charCodeAt(i))) {
    i -= 1;
  }
  if (i > 0 && i < text.length && COMBINING_MARK_RE.test(text.slice(i, i + 2))) {
    while (i > 0) {
      const step = i >= 2 && isLowSurrogate(text.charCodeAt(i - 1)) && isHighSurrogate(text.charCodeAt(i - 2)) ? 2 : 1;
      const ch = text.slice(i - step, i);
      i -= step;
      if (!COMBINING_MARK_RE.test(ch)) break;
    }
  }
  if (i === 0 && idx > 0) {
    let f = Math.min(text.length, idx);
    if (f > 0 && f < text.length && isHighSurrogate(text.charCodeAt(f - 1)) && isLowSurrogate(text.charCodeAt(f))) {
      f += 1;
    }
    while (f < text.length && COMBINING_MARK_RE.test(text.slice(f, f + 2))) {
      const step = f + 1 < text.length && isHighSurrogate(text.charCodeAt(f)) && isLowSurrogate(text.charCodeAt(f + 1)) ? 2 : 1;
      f += step;
    }
    return f;
  }
  return i;
}

function getStorage(): Storage | null {
  try {
    if (typeof globalThis === 'undefined' || !('localStorage' in globalThis)) {
      return null;
    }
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

function normalizeHostKey(hostKey: string): string {
  const clean = (hostKey ?? '').trim();
  return clean || 'default';
}

function normalizeSnippet(raw: string): string {
  const collapsed = (raw ?? '').replace(/\s+/g, ' ').trim();
  if (collapsed.length <= MAX_SNIPPET_LEN) return collapsed;
  return `${collapsed.slice(0, snapSnippetCutEnd(collapsed, MAX_SNIPPET_LEN - 1))}…`;
}

function makeBookmarkId(threadId: string, messageId: string): string {
  return `${threadId.length}:${threadId}:${messageId}`;
}

function sanitizeEntry(raw: unknown): BookmarkEntry | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const threadId = typeof obj.threadId === 'string' ? obj.threadId.trim() : '';
  const messageId = typeof obj.messageId === 'string' ? obj.messageId.trim() : '';
  if (!threadId || !messageId) return null;
  const rawRole = typeof obj.role === 'string' ? (obj.role as ChatMessage['role']) : undefined;
  const role = rawRole && VALID_ROLES.has(rawRole) ? rawRole : undefined;
  const snippet = typeof obj.snippet === 'string' ? normalizeSnippet(obj.snippet) : '';
  const threadTitle = typeof obj.threadTitle === 'string' && obj.threadTitle.trim() ? obj.threadTitle.trim() : undefined;
  const createdAt = typeof obj.createdAt === 'number' && Number.isFinite(obj.createdAt) ? obj.createdAt : 0;
  return {
    id: makeBookmarkId(threadId, messageId),
    threadId,
    messageId,
    role,
    snippet,
    threadTitle,
    createdAt,
  };
}

function normalizeList(entries: BookmarkEntry[]): BookmarkEntry[] {
  // Deduplicate by (threadId, messageId), keeping the newest timestamp.
  const byId = new Map<string, BookmarkEntry>();
  for (let i = 0; i < entries.length; i += 1) {
    const clean = sanitizeEntry(entries[i]);
    if (!clean) continue;
    const prev = byId.get(clean.id);
    if (!prev || clean.createdAt >= prev.createdAt) {
      byId.set(clean.id, clean);
    }
  }
  const list = Array.from(byId.values());
  list.sort((a, b) => b.createdAt - a.createdAt);
  if (list.length > MAX_BOOKMARKS_PER_HOST) {
    return list.slice(0, MAX_BOOKMARKS_PER_HOST);
  }
  return list;
}

function readStore(): BookmarkStorePayload {
  const storage = getStorage();
  if (!storage) return { version: 1, hosts: {} };
  let raw: string | null = null;
  try {
    raw = storage.getItem(BOOKMARKS_STORAGE_KEY);
  } catch {
    return { version: 1, hosts: {} };
  }
  if (!raw) return { version: 1, hosts: {} };
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== 'object') {
      return { version: 1, hosts: {} };
    }
    const obj = parsed as Record<string, unknown>;
    if (obj.version !== 1 || !obj.hosts || typeof obj.hosts !== 'object' || Array.isArray(obj.hosts)) {
      return { version: 1, hosts: {} };
    }
    const hosts: Record<string, BookmarkEntry[]> = {};
    for (const [k, v] of Object.entries(obj.hosts as Record<string, unknown>)) {
      if (!Array.isArray(v)) continue;
      hosts[k] = normalizeList(v as BookmarkEntry[]);
    }
    return { version: 1, hosts };
  } catch {
    return { version: 1, hosts: {} };
  }
}

function writeStore(payload: BookmarkStorePayload): void {
  const storage = getStorage();
  if (!storage) return;
  try {
    storage.setItem(BOOKMARKS_STORAGE_KEY, JSON.stringify(payload));
  } catch {
    // Ignore quota / security errors gracefully.
  }
}

export function loadBookmarks(hostKey: string): BookmarkEntry[] {
  const key = normalizeHostKey(hostKey);
  const store = readStore();
  return store.hosts[key] ? [...store.hosts[key]] : [];
}

export function saveBookmarks(hostKey: string, entries: BookmarkEntry[]): BookmarkEntry[] {
  const key = normalizeHostKey(hostKey);
  const normalized = normalizeList(entries);
  const store = readStore();
  if (normalized.length === 0) {
    delete store.hosts[key];
  } else {
    store.hosts[key] = normalized;
  }
  writeStore(store);
  return [...normalized];
}

export function isBookmarked(hostKey: string, threadId: string, messageId: string): boolean {
  const tid = threadId.trim();
  const mid = messageId.trim();
  if (!tid || !mid) return false;
  const targetId = makeBookmarkId(tid, mid);
  return loadBookmarks(hostKey).some((b) => b.id === targetId);
}

export function toggleBookmark(
  hostKey: string,
  entry: BookmarkInput,
): { bookmarks: BookmarkEntry[]; bookmarked: boolean } {
  const tid = entry.threadId.trim();
  const mid = entry.messageId.trim();
  if (!tid || !mid) {
    return { bookmarks: loadBookmarks(hostKey), bookmarked: false };
  }
  const current = loadBookmarks(hostKey);
  const targetId = makeBookmarkId(tid, mid);
  const existingIdx = current.findIndex((b) => b.id === targetId);
  if (existingIdx >= 0) {
    const next = current.filter((b) => b.id !== targetId);
    return { bookmarks: saveBookmarks(hostKey, next), bookmarked: false };
  }
  const added: BookmarkEntry = {
    id: targetId,
    threadId: tid,
    messageId: mid,
    role: entry.role && VALID_ROLES.has(entry.role) ? entry.role : undefined,
    snippet: normalizeSnippet(entry.snippet),
    threadTitle: entry.threadTitle?.trim() || undefined,
    createdAt: typeof entry.createdAt === 'number' && Number.isFinite(entry.createdAt) ? entry.createdAt : Date.now(),
  };
  return { bookmarks: saveBookmarks(hostKey, [added, ...current]), bookmarked: true };
}

export function removeBookmark(hostKey: string, threadId: string, messageId: string): BookmarkEntry[] {
  const tid = threadId.trim();
  const mid = messageId.trim();
  if (!tid || !mid) return loadBookmarks(hostKey);
  const targetId = makeBookmarkId(tid, mid);
  const current = loadBookmarks(hostKey);
  const next = current.filter((b) => b.id !== targetId);
  if (next.length === current.length) return current;
  return saveBookmarks(hostKey, next);
}

export function listThreadBookmarks(hostKey: string, threadId: string): BookmarkEntry[] {
  const tid = threadId.trim();
  if (!tid) return [];
  return loadBookmarks(hostKey).filter((b) => b.threadId === tid);
}

export function pruneThreadBookmarks(hostKey: string, validThreadIds: Iterable<string>): BookmarkEntry[] {
  const valid = validThreadIds instanceof Set ? validThreadIds : new Set(validThreadIds);
  const current = loadBookmarks(hostKey);
  const next = current.filter((b) => valid.has(b.threadId));
  if (next.length === current.length) return current;
  return saveBookmarks(hostKey, next);
}
