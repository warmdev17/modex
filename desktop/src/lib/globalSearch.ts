import { decodeHistoryMessages } from './parsers';
import { findNormalizedMatchRanges, normalizeSearchText } from './searchNormalize';
import type { ChatMessage, SessionItem } from './types';
import type { ModexWSClient } from './wsClient';

export type GlobalSearchMatchSource = 'title' | 'project' | 'message';

export interface GlobalSearchHit {
  id: string;
  threadId: string;
  agent: string;
  workspace: string;
  projectId: string;
  projectName: string;
  title: string;
  messageId?: string;
  role?: ChatMessage['role'];
  source: GlobalSearchMatchSource;
  snippet: string;
  score: number;
  updatedAt: number;
  remote?: boolean;
}

export interface SearchAcrossSessionsInput {
  query: string;
  threads: SessionItem[];
  messagesByThread?: Record<string, ChatMessage[] | undefined>;
  projectNameById?: Record<string, string | undefined>;
  maxHitsPerThread?: number;
  limit?: number;
}

export interface ScanRemoteThreadsInput {
  client: Pick<ModexWSClient, 'call'> | null;
  threadIds: string[];
  threadsById?: Record<string, SessionItem | undefined>;
  projectNameById?: Record<string, string | undefined>;
  query: string;
  signal?: AbortSignal;
  concurrency?: number;
  limit?: number;
  maxHitsPerThread?: number;
  onProgress?: (progress: { scanned: number; total: number; hits: GlobalSearchHit[] }) => void;
}

export interface ScanRemoteThreadsResult {
  hits: GlobalSearchHit[];
  scanned: number;
  total: number;
  aborted: boolean;
  errors: number;
}

const DEFAULT_LIMIT = 60;
const DEFAULT_MAX_HITS_PER_THREAD = 3;
const DEFAULT_REMOTE_CONCURRENCY = 3;
const DEFAULT_REMOTE_LIMIT = 30;
const SNIPPET_MAX_LEN = 180;
const COMBINING_MARK_RE = /^\p{M}/u;

function isLowSurrogate(code: number): boolean {
  return code >= 0xdc00 && code <= 0xdfff;
}

function isHighSurrogate(code: number): boolean {
  return code >= 0xd800 && code <= 0xdbff;
}

function snapClusterStart(text: string, idx: number): number {
  let i = Math.max(0, Math.min(text.length, idx));
  while (i > 0 && isLowSurrogate(text.charCodeAt(i)) && isHighSurrogate(text.charCodeAt(i - 1))) {
    i -= 1;
  }
  while (i > 0 && COMBINING_MARK_RE.test(text.slice(i, i + 2))) {
    i -= 1;
    while (i > 0 && isLowSurrogate(text.charCodeAt(i)) && isHighSurrogate(text.charCodeAt(i - 1))) {
      i -= 1;
    }
  }
  return i;
}

function snapClusterEnd(text: string, idx: number): number {
  let i = Math.max(0, Math.min(text.length, idx));
  if (i > 0 && i < text.length && isHighSurrogate(text.charCodeAt(i - 1)) && isLowSurrogate(text.charCodeAt(i))) {
    i += 1;
  }
  while (i < text.length) {
    const ch = text.charCodeAt(i);
    if (isHighSurrogate(ch) && i + 1 < text.length && isLowSurrogate(text.charCodeAt(i + 1))) {
      const pair = text.slice(i, i + 2);
      if (!COMBINING_MARK_RE.test(pair)) break;
      i += 2;
      continue;
    }
    if (!COMBINING_MARK_RE.test(text[i])) break;
    i += 1;
  }
  return i;
}

function extractSearchSnippet(text: string, query: string, maxLen = SNIPPET_MAX_LEN): string {
  const collapsed = text.replace(/\s+/g, ' ').trim();
  if (!collapsed) return '';
  if (collapsed.length <= maxLen) return collapsed;
  const firstMatch = findNormalizedMatchRanges(collapsed, query)[0];
  if (!firstMatch || firstMatch.start <= maxLen - 40) {
    return `${collapsed.slice(0, snapClusterEnd(collapsed, maxLen))}…`;
  }
  const matchLen = firstMatch.end - firstMatch.start;
  const half = Math.max(0, Math.floor((maxLen - matchLen) / 2));
  const rawStart = Math.max(0, Math.min(collapsed.length - maxLen, firstMatch.start - half));
  const start = snapClusterStart(collapsed, rawStart);
  const end = snapClusterEnd(collapsed, Math.min(collapsed.length, start + maxLen));
  const prefix = start > 0 ? '…' : '';
  const suffix = end < collapsed.length ? '…' : '';
  return `${prefix}${collapsed.slice(start, end)}${suffix}`;
}

function compareHits(a: GlobalSearchHit, b: GlobalSearchHit): number {
  if (b.score !== a.score) return b.score - a.score;
  if (b.updatedAt !== a.updatedAt) return b.updatedAt - a.updatedAt;
  return a.title.localeCompare(b.title);
}

/**
 * Ranks title, project, and cached message matches across sessions using NFC/NFD
 * and Vietnamese tone-order normalization via `searchNormalize.ts`.
 */
export function searchAcrossSessions({
  query,
  threads,
  messagesByThread = {},
  projectNameById = {},
  maxHitsPerThread = DEFAULT_MAX_HITS_PER_THREAD,
  limit = DEFAULT_LIMIT,
}: SearchAcrossSessionsInput): GlobalSearchHit[] {
  const rawQuery = query.trim();
  const needle = normalizeSearchText(rawQuery);
  if (!needle || threads.length === 0 || limit <= 0) return [];

  const hits: GlobalSearchHit[] = [];

  for (let i = 0; i < threads.length; i += 1) {
    const thread = threads[i];
    const title = thread.title || 'Untitled session';
    const projectName = (thread.projectId ? projectNameById[thread.projectId] : '') || '';
    const normTitle = normalizeSearchText(title);
    const titleRanges = findNormalizedMatchRanges(title, rawQuery);
    const projectRanges = projectName ? findNormalizedMatchRanges(projectName, rawQuery) : [];

    const titleMatched = titleRanges.length > 0;
    const projectMatched = projectRanges.length > 0;

    if (titleMatched || projectMatched) {
      let score = 0;
      if (titleMatched) {
        if (normTitle === needle) score = 120;
        else if (normTitle.startsWith(needle)) score = 100;
        else score = 80;
        if (projectMatched) score += 15;
      } else {
        score = 55;
      }

      hits.push({
        id: `${thread.id}:${titleMatched ? 'title' : 'project'}`,
        threadId: thread.id,
        agent: thread.agent,
        workspace: thread.workspace,
        projectId: thread.projectId,
        projectName,
        title,
        source: titleMatched ? 'title' : 'project',
        snippet: projectMatched && !titleMatched ? projectName : title,
        score,
        updatedAt: thread.updatedAt,
      });
    }

    const messages = messagesByThread[thread.id];
    if (!messages || messages.length === 0 || maxHitsPerThread <= 0) continue;

    let messageHits = 0;
    for (let j = messages.length - 1; j >= 0 && messageHits < maxHitsPerThread; j -= 1) {
      const msg = messages[j];
      if (!msg.text) continue;
      const ranges = findNormalizedMatchRanges(msg.text, rawQuery);
      if (ranges.length === 0) continue;

      messageHits += 1;
      const snippet = extractSearchSnippet(msg.text, rawQuery);
      const baseScore = msg.role === 'user' ? 44 : 40;
      const densityBonus = Math.min(10, ranges.length * 2);
      const contextBonus = (titleMatched ? 8 : 0) + (projectMatched ? 4 : 0);

      hits.push({
        id: `${thread.id}:msg:${msg.id}`,
        threadId: thread.id,
        agent: thread.agent,
        workspace: thread.workspace,
        projectId: thread.projectId,
        projectName,
        title,
        messageId: msg.id,
        role: msg.role,
        source: 'message',
        snippet,
        score: baseScore + densityBonus + contextBonus,
        updatedAt: msg.createdAt || thread.updatedAt,
      });
    }
  }

  hits.sort(compareHits);
  return hits.slice(0, limit);
}

function callWithAbort<T>(promise: Promise<T>, signal?: AbortSignal): Promise<{ aborted: true } | { aborted: false; value: T }> {
  if (!signal) {
    return promise.then((value) => ({ aborted: false as const, value }));
  }
  if (signal.aborted) {
    // Avoid unhandled rejection if the underlying call fails after cancellation.
    promise.catch(() => {});
    return Promise.resolve({ aborted: true as const });
  }
  return new Promise((resolve, reject) => {
    const onAbort = () => {
      resolve({ aborted: true });
    };
    signal.addEventListener('abort', onAbort, { once: true });
    promise.then(
      (value) => {
        signal.removeEventListener('abort', onAbort);
        resolve({ aborted: false, value });
      },
      (err) => {
        signal.removeEventListener('abort', onAbort);
        if (signal.aborted) {
          resolve({ aborted: true });
        } else {
          reject(err);
        }
      },
    );
  });
}

/**
 * Bounded remote scan calling `threads/read` across uncached sessions with AbortSignal
 * support and partial-result cancellation.
 */
export async function scanRemoteThreads({
  client,
  threadIds,
  threadsById = {},
  projectNameById = {},
  query,
  signal,
  concurrency = DEFAULT_REMOTE_CONCURRENCY,
  limit = DEFAULT_REMOTE_LIMIT,
  maxHitsPerThread = DEFAULT_MAX_HITS_PER_THREAD,
  onProgress,
}: ScanRemoteThreadsInput): Promise<ScanRemoteThreadsResult> {
  const rawQuery = query.trim();
  const safeLimit = Math.max(0, Math.floor(limit));
  const seen = new Set<string>();
  const queue: string[] = [];

  for (let i = 0; i < threadIds.length && queue.length < safeLimit; i += 1) {
    const id = threadIds[i]?.trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    queue.push(id);
  }

  if (!client || !rawQuery || queue.length === 0) {
    return { hits: [], scanned: 0, total: queue.length, aborted: Boolean(signal?.aborted), errors: 0 };
  }
  if (signal?.aborted) {
    return { hits: [], scanned: 0, total: queue.length, aborted: true, errors: 0 };
  }

  const workerCount = Math.max(1, Math.min(8, Math.floor(concurrency || DEFAULT_REMOTE_CONCURRENCY), queue.length));
  const allHits: GlobalSearchHit[] = [];
  let cursor = 0;
  let scanned = 0;
  let errors = 0;
  let aborted = false;

  const runWorker = async () => {
    while (true) {
      if (signal?.aborted) {
        aborted = true;
        return;
      }
      const idx = cursor++;
      if (idx >= queue.length) return;
      const threadId = queue[idx];
      const thread = threadsById[threadId] ?? {
        id: threadId,
        agent: '',
        title: threadId,
        workspace: '',
        projectId: '',
        updatedAt: 0,
      };
      const params: Record<string, unknown> = {
        thread_id: threadId,
        include_turns: true,
        limit: 50,
      };
      if (thread.workspace) {
        params.workspace = thread.workspace;
      }

      try {
        const res = await callWithAbort(
          client.call<Record<string, unknown>>('threads/read', params),
          signal,
        );
        if (res.aborted || signal?.aborted) {
          aborted = true;
          return;
        }
        const messages = decodeHistoryMessages(res.value?.messages);
        const found = searchAcrossSessions({
          query: rawQuery,
          threads: [thread],
          messagesByThread: { [threadId]: messages },
          projectNameById,
          maxHitsPerThread,
          limit: maxHitsPerThread + 1,
        })
          .filter((hit) => hit.source === 'message')
          .map((hit) => ({ ...hit, remote: true, updatedAt: thread.updatedAt }));
        if (found.length > 0) {
          allHits.push(...found);
        }
        scanned += 1;
        onProgress?.({ scanned, total: queue.length, hits: [...allHits].sort(compareHits) });
      } catch {
        if (signal?.aborted) {
          aborted = true;
          return;
        }
        errors += 1;
        scanned += 1;
        onProgress?.({ scanned, total: queue.length, hits: [...allHits].sort(compareHits) });
      }
    }
  };

  await Promise.all(Array.from({ length: workerCount }, () => runWorker()));
  allHits.sort(compareHits);
  return {
    hits: allHits,
    scanned,
    total: queue.length,
    aborted: aborted || Boolean(signal?.aborted),
    errors,
  };
}
