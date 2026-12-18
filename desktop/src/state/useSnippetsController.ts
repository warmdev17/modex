import type React from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { PromptSnippet } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export interface UseSnippetsControllerDeps {
  client: ModexWSClient | null;
  clientRef: React.MutableRefObject<ModexWSClient | null>;
}

const FOCUS_REFRESH_THROTTLE_MS = 3000;

export function useSnippetsController({ client, clientRef }: UseSnippetsControllerDeps) {
  const [snippets, setSnippets] = useState<PromptSnippet[]>([]);
  const [loadingSnippets, setLoadingSnippets] = useState(false);
  const lastFocusRefreshRef = useRef(0);
  const refreshEpochRef = useRef(0);
  const mutSeqRef = useRef(0);

  const refreshSnippets = useCallback(
    async (opts?: { silent?: boolean; explicitClient?: ModexWSClient }) => {
      const c = opts?.explicitClient ?? clientRef.current;
      if (!c) return;
      const epoch = ++refreshEpochRef.current;
      if (!opts?.silent) setLoadingSnippets(true);
      try {
        const res = await c.getSnippets();
        if (epoch === refreshEpochRef.current) {
          setSnippets(Array.isArray(res.snippets) ? res.snippets : []);
        }
      } catch (err) {
        if (!opts?.silent) {
          throw err;
        }
      } finally {
        if (!opts?.silent) {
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
      if (mutSeq === mutSeqRef.current) {
        ++refreshEpochRef.current;
        setSnippets(Array.isArray(res.snippets) ? res.snippets : []);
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
      if (mutSeq === mutSeqRef.current) {
        ++refreshEpochRef.current;
        setSnippets(Array.isArray(res.snippets) ? res.snippets : []);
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
    refreshSnippets,
    refreshSnippetsRef,
    saveSnippet,
    deleteSnippet,
  };
}
