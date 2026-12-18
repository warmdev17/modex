import { useCallback, useEffect, useRef, useState } from 'react';
import type { PreviewOpenRequest } from '../components/PreviewStudioPane';
import {
  latestAssistantPreviewLinks,
  parsePreviewTargets,
  resolveAutoPreviewSuggestion,
  type PreviewSuggestion,
} from '../lib/previewModel';
import type { ChatMessage, PreviewTarget, PreviewTunnelSession } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export interface UsePreviewAutoSuggestDeps {
  client: ModexWSClient | null;
  connected: boolean;
  previewSupported: boolean;
  activeHostId: string;
  activeThreadId: string;
  effectiveWorkspace: string;
  previewTurnCompletedNonce: number;
  messagesRef: React.MutableRefObject<ChatMessage[]>;
}

export function usePreviewAutoSuggest({
  client,
  connected,
  previewSupported,
  activeHostId,
  activeThreadId,
  effectiveWorkspace,
  previewTurnCompletedNonce,
  messagesRef,
}: UsePreviewAutoSuggestDeps) {
  const [previewOpen, setPreviewOpen] = useState(false);
  const [previewMaximized, setPreviewMaximized] = useState(false);
  const [previewSplitPct, setPreviewSplitPct] = useState(48);
  const [livePreview, setLivePreview] = useState<{ target: PreviewTarget; session: PreviewTunnelSession } | null>(null);
  const [previewOpenReq, setPreviewOpenReq] = useState<PreviewOpenRequest | null>(null);
  const [previewCloseSig, setPreviewCloseSig] = useState(0);
  const [dismissedPreviewPorts, setDismissedPreviewPorts] = useState<Set<number>>(() => new Set());
  const [autoSuggestion, setAutoSuggestion] = useState<PreviewSuggestion | null>(null);

  const dismissedPreviewPortsRef = useRef(dismissedPreviewPorts);
  dismissedPreviewPortsRef.current = dismissedPreviewPorts;
  const lastProbedTurnNonceRef = useRef(0);

  useEffect(() => {
    setPreviewOpen(false);
    setPreviewMaximized(false);
    setLivePreview(null);
    setPreviewOpenReq(null);
    setAutoSuggestion(null);
    setDismissedPreviewPorts(new Set());
    lastProbedTurnNonceRef.current = previewTurnCompletedNonce;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeHostId]);

  useEffect(() => {
    const nonce = previewTurnCompletedNonce;
    if (
      nonce === 0 ||
      nonce <= lastProbedTurnNonceRef.current ||
      !previewSupported ||
      !connected ||
      !client ||
      livePreview
    ) {
      return;
    }
    const c = client;
    const threadId = activeThreadId;
    const ws = effectiveWorkspace;
    const timer = window.setTimeout(() => {
      lastProbedTurnNonceRef.current = nonce;
      const params: Record<string, unknown> = {};
      if (threadId) params.thread_id = threadId;
      if (ws) params.workspace = ws;
      void c
        .call<Record<string, unknown>>('preview/list', params)
        .then((res) => {
          const parsed = parsePreviewTargets(res);
          const recentLinks = latestAssistantPreviewLinks(messagesRef.current);
          setAutoSuggestion(resolveAutoPreviewSuggestion(parsed, null, dismissedPreviewPortsRef.current, recentLinks));
        })
        .catch(() => undefined);
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [
    activeThreadId,
    client,
    connected,
    effectiveWorkspace,
    livePreview,
    messagesRef,
    previewSupported,
    previewTurnCompletedNonce,
  ]);

  const handleOpenPreviewLink = useCallback(
    (link: { host: string; port: number; path: string }) => {
      if (!previewSupported) return;
      setPreviewOpenReq({
        target: {
          id: `link-${link.host}-${link.port}`,
          url: `http://${link.host === '::1' ? '[::1]' : link.host}:${link.port}`,
          host: link.host,
          port: link.port,
          label: `localhost:${link.port}`,
          source: 'link',
          listening: true,
          workspaceMatch: true,
          process: '',
          workspace: effectiveWorkspace,
        },
        initialPath: link.path,
      });
      setAutoSuggestion(null);
      setPreviewOpen(true);
    },
    [effectiveWorkspace, previewSupported],
  );

  const dismissLivePreview = useCallback(() => {
    if (!livePreview) return;
    const p = livePreview.target.port;
    setDismissedPreviewPorts((prev) => new Set(prev).add(p));
    setLivePreview(null);
    setPreviewCloseSig((n) => n + 1);
    void client?.closePreview().catch(() => undefined);
  }, [client, livePreview]);

  const openAutoSuggestion = useCallback(() => {
    if (!autoSuggestion) return;
    setPreviewOpenReq({
      target: autoSuggestion.target,
      initialPath: autoSuggestion.initialPath,
    });
    setAutoSuggestion(null);
    setPreviewOpen(true);
  }, [autoSuggestion]);

  const dismissAutoSuggestion = useCallback(() => {
    if (!autoSuggestion) return;
    const p = autoSuggestion.target.port;
    setDismissedPreviewPorts((prev) => new Set(prev).add(p));
    setAutoSuggestion(null);
  }, [autoSuggestion]);

  const handleTunnelChange = useCallback(
    (info: { target: PreviewTarget; session: PreviewTunnelSession } | null) => {
      setLivePreview(info);
      if (info) setAutoSuggestion(null);
    },
    [],
  );

  return {
    previewOpen,
    setPreviewOpen,
    previewMaximized,
    setPreviewMaximized,
    previewSplitPct,
    setPreviewSplitPct,
    livePreview,
    handleTunnelChange,
    previewOpenReq,
    setPreviewOpenReq,
    previewCloseSig,
    autoSuggestion,
    handleOpenPreviewLink,
    dismissLivePreview,
    openAutoSuggestion,
    dismissAutoSuggestion,
  };
}
