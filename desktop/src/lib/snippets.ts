import type { PromptSnippet } from './types';

export const MAX_SNIPPETS = 200;
export const MAX_SNIPPET_BODY_BYTES = 32 * 1024;
export const SNIPPET_META_STORAGE_KEY = 'modex.snippets.meta.v1';
export const SNIPPET_META_EVENT = 'modex:snippets-meta-changed';

const SNIPPET_NAME_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/;
const SNIPPET_VAR_RE = /\{\{(input|args|branch|workspace|agent)\}\}/g;

export interface SnippetVars {
  branch?: string;
  workspace?: string;
  agent?: string;
}

export interface SnippetMeta {
  pinned: string[];
  order: string[];
}

export function normalizeSnippetName(raw: string): string | null {
  let clean = raw.trim();
  if (clean.startsWith('/')) {
    clean = clean.slice(1);
  }
  clean = clean.trim().toLowerCase();
  if (!SNIPPET_NAME_RE.test(clean)) {
    return null;
  }
  return clean;
}

export function expandSnippet(body: string, arg = '', vars?: SnippetVars): string {
  const cleanArg = arg.trim();
  const hasArgPlaceholder = body.includes('{{input}}') || body.includes('{{args}}');
  const replacements: Record<string, string> = {
    input: cleanArg,
    args: cleanArg,
    branch: vars?.branch ?? '',
    workspace: vars?.workspace ?? '',
    agent: vars?.agent ?? '',
  };
  // Single-pass function replacement keeps `$1`/`$&` literal and avoids nested `{{...}}` expansion.
  const expanded = body.replace(SNIPPET_VAR_RE, (_, key: string) => replacements[key] ?? '');
  if (!hasArgPlaceholder && cleanArg) {
    return `${expanded}\n\n${cleanArg}`;
  }
  return expanded;
}

export function parseSnippetTagsCsv(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(',')) {
    const clean = part.replace(/[\x00\r\n\t]+/g, ' ').trim().toLowerCase().slice(0, 32);
    if (!clean || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
    if (out.length >= 8) break;
  }
  return out;
}

function getSafeStorage(): Storage | null {
  try {
    if (typeof globalThis === 'undefined' || !('localStorage' in globalThis)) {
      return null;
    }
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

function normalizeStringList(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (let i = 0; i < raw.length; i += 1) {
    const item = raw[i];
    if (typeof item !== 'string') continue;
    const clean = item.trim();
    if (!clean || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
    if (out.length >= MAX_SNIPPETS * 2) break;
  }
  return out;
}

export function loadSnippetMeta(): SnippetMeta {
  const storage = getSafeStorage();
  if (!storage) return { pinned: [], order: [] };
  try {
    const raw = storage.getItem(SNIPPET_META_STORAGE_KEY);
    if (!raw) return { pinned: [], order: [] };
    const parsed = JSON.parse(raw) as Partial<SnippetMeta> | null;
    if (!parsed || typeof parsed !== 'object') {
      return { pinned: [], order: [] };
    }
    return {
      pinned: normalizeStringList(parsed.pinned),
      order: normalizeStringList(parsed.order),
    };
  } catch {
    return { pinned: [], order: [] };
  }
}

export function saveSnippetMeta(meta: SnippetMeta): void {
  const safeMeta: SnippetMeta = {
    pinned: normalizeStringList(meta.pinned),
    order: normalizeStringList(meta.order),
  };
  const storage = getSafeStorage();
  if (storage) {
    try {
      storage.setItem(SNIPPET_META_STORAGE_KEY, JSON.stringify(safeMeta));
    } catch {
      // Ignore storage quota or private-mode errors.
    }
  }
  if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
    window.dispatchEvent(new CustomEvent(SNIPPET_META_EVENT));
  }
}

export function subscribeSnippetMeta(listener: () => void): () => void {
  if (typeof window === 'undefined' || typeof window.addEventListener !== 'function') {
    return () => undefined;
  }
  const onLocal = () => listener();
  const onStorage = (e: StorageEvent) => {
    if (e.key === SNIPPET_META_STORAGE_KEY || e.key === null) {
      listener();
    }
  };
  window.addEventListener(SNIPPET_META_EVENT, onLocal);
  window.addEventListener('storage', onStorage);
  return () => {
    window.removeEventListener(SNIPPET_META_EVENT, onLocal);
    window.removeEventListener('storage', onStorage);
  };
}

export function sortSnippetsByMeta(snippets: PromptSnippet[], meta: SnippetMeta): PromptSnippet[] {
  if (snippets.length <= 1) return snippets.slice();
  const pinnedSet = new Set(meta.pinned);
  const orderMap = new Map<string, number>();
  for (let i = 0; i < meta.order.length; i += 1) {
    orderMap.set(meta.order[i], i);
  }
  return snippets
    .map((snippet, index) => ({
      snippet,
      index,
      pinnedRank: pinnedSet.has(snippet.name) ? 0 : 1,
      orderRank: orderMap.get(snippet.name) ?? Number.MAX_SAFE_INTEGER,
    }))
    .sort((a, b) => a.pinnedRank - b.pinnedRank || a.orderRank - b.orderRank || a.index - b.index)
    .map((entry) => entry.snippet);
}

export function togglePinnedInMeta(meta: SnippetMeta, name: string): SnippetMeta {
  const clean = name.trim();
  if (!clean) return meta;
  const pinnedSet = new Set(meta.pinned);
  if (pinnedSet.has(clean)) {
    return {
      pinned: meta.pinned.filter((n) => n !== clean),
      order: meta.order,
    };
  }
  return {
    pinned: [...meta.pinned, clean],
    order: meta.order,
  };
}

export function moveSnippetInMeta(
  meta: SnippetMeta,
  snippets: PromptSnippet[],
  name: string,
  dir: -1 | 1,
): SnippetMeta {
  const clean = name.trim();
  if (!clean) return meta;
  const sorted = sortSnippetsByMeta(snippets, meta);
  const pinnedSet = new Set(meta.pinned);
  const pinnedNames = sorted.filter((s) => pinnedSet.has(s.name)).map((s) => s.name);
  const unpinnedNames = sorted.filter((s) => !pinnedSet.has(s.name)).map((s) => s.name);

  const group = pinnedSet.has(clean) ? pinnedNames : unpinnedNames;
  const idx = group.indexOf(clean);
  const nextIdx = idx + dir;
  if (idx < 0 || nextIdx < 0 || nextIdx >= group.length) {
    return meta;
  }

  const tmp = group[idx];
  group[idx] = group[nextIdx];
  group[nextIdx] = tmp;

  const combined = [...pinnedNames, ...unpinnedNames];
  const seen = new Set(combined);
  for (let i = 0; i < meta.order.length; i += 1) {
    const existing = meta.order[i];
    if (!seen.has(existing)) {
      seen.add(existing);
      combined.push(existing);
    }
  }
  return {
    pinned: meta.pinned,
    order: combined,
  };
}

export function pruneSnippetMeta(meta: SnippetMeta, name: string): SnippetMeta {
  const clean = name.trim();
  const nextPinned = meta.pinned.filter((n) => n !== clean);
  const nextOrder = meta.order.filter((n) => n !== clean);
  if (nextPinned.length === meta.pinned.length && nextOrder.length === meta.order.length) {
    return meta;
  }
  return { pinned: nextPinned, order: nextOrder };
}
