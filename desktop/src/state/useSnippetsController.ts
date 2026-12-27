import type React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  loadSnippetMeta,
  moveSnippetInMeta,
  pruneSnippetMeta,
  saveSnippetMeta,
  sortSnippetsByMeta,
  subscribeSnippetMeta,
  togglePinnedInMeta,
  type SnippetMeta,
} from '../lib/snippets';
import type { PromptSnippet } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export interface UseSnippetsControllerDeps {
  client: ModexWSClient | null;
  clientRef: React.MutableRefObject<ModexWSClient | null>;
}

const FOCUS_REFRESH_THROTTLE_MS = 3000;

export function useSnippetsController({ client, clientRef }: UseSnippetsControllerDeps) {
  const [rawSnippets, setRawSnippets] = useState<PromptSnippet[]>([]);
  const [snippetMeta, setSnippetMeta] = useState<SnippetMeta>(() => loadSnippetMeta());
  const snippetMetaRef = useRef(snippetMeta);
  snippetMetaRef.current = snippetMeta;
  const [loadingSnippets, setLoadingSnippets] = useState(false);
  const lastFocusRefreshRef = useRef(0);
  const refreshEpochRef = useRef(0);
  const mutSeqRef = useRef(0);
  const rawSnippetsRef = useRef(rawSnippets);
  rawSnippetsRef.current = rawSnippets;

  useEffect(() => {
    return subscribeSnippetMeta(() => {
      setSnippetMeta(loadSnippetMeta());
    });
  }, []);

  const snippets = useMemo(() => sortSnippetsByMeta(rawSnippets, snippetMeta), [rawSnippets, snippetMeta]);
  const pinnedSnippetNames = useMemo(() => new Set(snippetMeta.pinned), [snippetMeta.pinned]);

  const togglePinSnippet = useCallback((name: string) => {
    const prev = snippetMetaRef.current;
    const next = togglePinnedInMeta(prev, name);
    if (next !== prev) {
      snippetMetaRef.current = next;
      setSnippetMeta(next);
      saveSnippetMeta(next);
    }
  }, []);

  const moveSnippet = useCallback((name: string, dir: -1 | 1) => {
    const prev = snippetMetaRef.current;
    const next = moveSnippetInMeta(prev, rawSnippetsRef.current, name, dir);
    if (next !== prev) {
      snippetMetaRef.current = next;
      setSnippetMeta(next);
      saveSnippetMeta(next);
    }
  }, []);

  const refreshSnippets = useCallback(
    async (opts?: { silent?: boolean; explicitClient?: ModexWSClient }) => {
      const c = opts?.explicitClient ?? clientRef.current;
      if (!c) return;
      const epoch = ++refreshEpochRef.current;
      if (!opts?.silent) setLoadingSnippets(true);
      try {
        const res = await c.getSnippets();
        if (epoch === refreshEpochRef.current && c === clientRef.current) {
          setRawSnippets(Array.isArray(res.snippets) ? res.snippets : []);
        }
      } catch (err) {
        if (!opts?.silent && c === clientRef.current) {
          throw err;
        }
      } finally {
        if (!opts?.silent && epoch === refreshEpochRef.current) {
          setLoadingSnippets(false);
        }
      }
    },
    [clientRef],
  );

  useEffect(() => {
    if (!client) return;
    const onFocus = () => {
      const now = Date.now();
      if (now - lastFocusRefreshRef.current < FOCUS_REFRESH_THROTTLE_MS) return;
      lastFocusRefreshRef.current = now;
      void refreshSnippets({ silent: true, explicitClient: client });
    };
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [client, refreshSnippets]);

  const saveSnippet = useCallback(
    async (input: { name: string; title?: string; description?: string; body: string; tags?: string[] }) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      const mutSeq = ++mutSeqRef.current;
      const res = await c.saveSnippet(input);
      if (mutSeq === mutSeqRef.current && c === clientRef.current) {
        ++refreshEpochRef.current;
        setRawSnippets(Array.isArray(res.snippets) ? res.snippets : []);
      }
      return res.snippet;
    },
    [clientRef],
  );

  const deleteSnippet = useCallback(
    async (name: string) => {
      const c = clientRef.current;
      if (!c) throw new Error('Bridge is unavailable');
      const mutSeq = ++mutSeqRef.current;
      const res = await c.deleteSnippet(name);
      if (mutSeq === mutSeqRef.current && c === clientRef.current) {
        ++refreshEpochRef.current;
        setRawSnippets(Array.isArray(res.snippets) ? res.snippets : []);
        const prev = snippetMetaRef.current;
        const next = pruneSnippetMeta(prev, name);
        if (next !== prev) {
          snippetMetaRef.current = next;
          setSnippetMeta(next);
          saveSnippetMeta(next);
        }
      }
      return res.ok;
    },
    [clientRef],
  );

  const refreshSnippetsRef = useRef(refreshSnippets);
  refreshSnippetsRef.current = refreshSnippets;

  return {
    snippets,
    loadingSnippets,
    pinnedSnippetNames,
    snippetOrder: snippetMeta.order,
    togglePinSnippet,
    moveSnippet,
    refreshSnippets,
    refreshSnippetsRef,
    saveSnippet,
    deleteSnippet,
  };
}
