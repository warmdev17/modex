import { useCallback, useEffect, useRef, useState } from 'react';
import { ArrowLeft, ArrowRight, ExternalLink, Globe, Maximize2, Minimize2, Monitor, Tablet } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import { PreviewAnnotationOverlay } from './PreviewAnnotationOverlay';
import { SkeletonLines } from './Skeleton';
import {
  ASK_AGENT_START_APP_PROMPT,
  REFERENCE_QUICK_SITES,
  appendConsoleError,
  appendNetworkError,
  explainPreviewError,
  formatCompactPreviewPath,
  formatCompactReferenceUrl,
  formatElementStylesSummary,
  formatNetworkErrorSummary,
  inspectedElementDisplayTitle,
  normalizePreviewRouteInput,
  normalizeReferenceUrlInput,
  parseInspectedElementPayload,
  parsePreviewTargets,
  previewDisplayLabel,
  rewritePreviewUrlToRemote,
  sanitizePreviewPath,
  shortenInspectSource,
} from '../lib/previewModel';
import type { Dict, Lang } from '../i18n/strings';
import type {
  AttachmentItem,
  InputPart,
  PreviewConsoleError,
  PreviewInspectedElement,
  PreviewNetworkError,
  PreviewReferenceSession,
  PreviewStudioMode,
  PreviewTarget,
  PreviewTunnelSession,
  PreviewViewportPreset,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export interface PreviewOpenRequest {
  target: PreviewTarget;
  initialPath?: string;
}

interface PreviewStudioPaneProps {
  t: Dict;
  lang?: Lang;
  open: boolean;
  client: ModexWSClient | null;
  connected: boolean;
  activeThreadId: string;
  workspace: string;
  codeUpdatedNonce: number;
  maximized: boolean;
  widthPct?: number;
  closeSignal?: number;
  openRequest?: PreviewOpenRequest | null;
  requestedMode?: { mode: PreviewStudioMode; nonce: number } | null;
  onConsumeOpenRequest?: () => void;
  onToggleMaximize: () => void;
  onClosePane: () => void;
  onTunnelChange?: (info: { target: PreviewTarget; session: PreviewTunnelSession } | null) => void;
  onSendAnnotation: (parts: InputPart[], displayText: string, attachment: AttachmentItem) => Promise<boolean>;
  onSendQuickPrompt: (prompt: string) => Promise<boolean>;
  onToast: (msg: string, isError?: boolean) => void;
}

function makePlaceholderPreviewImage(title: string, routePath: string): string {
  const c = document.createElement('canvas');
  c.width = 960;
  c.height = 540;
  const ctx = c.getContext('2d');
  if (!ctx) return '';
  ctx.fillStyle = '#1E1E2E';
  ctx.fillRect(0, 0, 960, 540);
  ctx.strokeStyle = '#45475A';
  ctx.strokeRect(20, 20, 920, 500);
  ctx.fillStyle = '#CDD6F4';
  ctx.font = 'bold 20px sans-serif';
  ctx.fillText(title || 'Live Preview', 44, 68);
  ctx.fillStyle = '#89B4FA';
  ctx.font = '15px monospace';
  ctx.fillText(routePath || '/', 44, 102);
  ctx.fillStyle = '#BAC2DE';
  ctx.font = '14px sans-serif';
  ctx.fillText('Circle the area you want changed or attach inspected DOM element.', 44, 146);
  return c.toDataURL('image/png');
}

export function PreviewStudioPane({
  t,
  lang = 'en',
  open,
  client,
  connected,
  activeThreadId,
  workspace,
  codeUpdatedNonce,
  maximized,
  widthPct,
  closeSignal = 0,
  openRequest,
  requestedMode,
  onConsumeOpenRequest,
  onToggleMaximize,
  onClosePane,
  onTunnelChange,
  onSendAnnotation,
  onSendQuickPrompt,
  onToast,
}: PreviewStudioPaneProps) {
  const [studioMode, setStudioMode] = useState<PreviewStudioMode>('live');

  const [targets, setTargets] = useState<PreviewTarget[]>([]);
  const [loadingTargets, setLoadingTargets] = useState(false);
  const [targetsErr, setTargetsErr] = useState('');
  const [serversOpen, setServersOpen] = useState(false);
  const [portInput, setPortInput] = useState('');
  const [labelInput, setLabelInput] = useState('');
  const [registerBusy, setRegisterBusy] = useState(false);
  const [askingStart, setAskingStart] = useState(false);
  const askingStartRef = useRef(false);

  const [activeTarget, setActiveTarget] = useState<PreviewTarget | null>(null);
  const [tunnel, setTunnel] = useState<PreviewTunnelSession | null>(null);
  const [iframeSrc, setIframeSrc] = useState('');
  const [connecting, setConnecting] = useState(false);
  const [tunnelErr, setTunnelErr] = useState('');
  const [routePath, setRoutePath] = useState('/');
  const [routeInput, setRouteInput] = useState('');
  const [reloadNonce, setReloadNonce] = useState(1);

  const [refSession, setRefSession] = useState<PreviewReferenceSession | null>(null);
  const [refIframeSrc, setRefIframeSrc] = useState('');
  const [refUrlInput, setRefUrlInput] = useState('');
  const [refDisplayUrl, setRefDisplayUrl] = useState('');
  const [refConnecting, setRefConnecting] = useState(false);
  const [refErr, setRefErr] = useState('');
  const [refReloadNonce, setRefReloadNonce] = useState(1);
  const [refInspectActive, setRefInspectActive] = useState(false);
  const [refInspectedElement, setRefInspectedElement] = useState<PreviewInspectedElement | null>(null);
  const [pendingRefNavUrl, setPendingRefNavUrl] = useState<string | null>(null);
  const [recentRefUrls, setRecentRefUrls] = useState<string[]>([]);

  const [viewport, setViewport] = useState<PreviewViewportPreset>('desktop');
  const [inspectActive, setInspectActive] = useState(false);
  const [inspectedElement, setInspectedElement] = useState<PreviewInspectedElement | null>(null);
  const [consoleErrors, setConsoleErrors] = useState<PreviewConsoleError[]>([]);
  const [networkErrors, setNetworkErrors] = useState<PreviewNetworkError[]>([]);
  const [issuesOpen, setIssuesOpen] = useState(false);
  const [codeUpdated, setCodeUpdated] = useState(false);
  const [capturing, setCapturing] = useState(false);
  const [annotateState, setAnnotateState] = useState<{
    imageSrc: string;
    pageUrl: string;
    mode: PreviewStudioMode;
    captureFallback: boolean;
  } | null>(null);

  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const refIframeRef = useRef<HTMLIFrameElement | null>(null);
  const serverWrapRef = useRef<HTMLDivElement | null>(null);
  const tunnelRef = useRef<PreviewTunnelSession | null>(null);
  tunnelRef.current = tunnel;
  const refSessionRef = useRef<PreviewReferenceSession | null>(null);
  refSessionRef.current = refSession;
  const openGenRef = useRef(0);
  const refOpenGenRef = useRef(0);
  const captureReqRef = useRef<{
    reqId: string;
    timer: number;
    pageUrl: string;
    mode: PreviewStudioMode;
  } | null>(null);

  const isRefMode = studioMode === 'reference';

  const clearPendingCapture = useCallback(() => {
    if (captureReqRef.current) {
      window.clearTimeout(captureReqRef.current.timer);
      captureReqRef.current = null;
    }
    setCapturing(false);
  }, []);

  useEffect(() => () => clearPendingCapture(), [clearPendingCapture]);

  const totalIssues = consoleErrors.length + networkErrors.length;

  useEffect(() => {
    onTunnelChange?.(activeTarget && tunnel ? { target: activeTarget, session: tunnel } : null);
  }, [activeTarget, onTunnelChange, tunnel]);

  useEffect(() => {
    if (codeUpdatedNonce > 0 && tunnelRef.current) {
      setCodeUpdated(true);
    }
  }, [codeUpdatedNonce]);

  // Dismiss server popover on outside click / global close signal.
  useEffect(() => {
    if (!serversOpen) return;
    const onDown = (e: MouseEvent) => {
      if (e.target instanceof Node && !serverWrapRef.current?.contains(e.target)) {
        setServersOpen(false);
      }
    };
    const onClosePopovers = () => setServersOpen(false);
    document.addEventListener('mousedown', onDown);
    window.addEventListener('modex:close-popovers', onClosePopovers);
    return () => {
      document.removeEventListener('mousedown', onDown);
      window.removeEventListener('modex:close-popovers', onClosePopovers);
    };
  }, [serversOpen]);

  const refreshTargets = useCallback(async () => {
    if (!client || !connected) return;
    setLoadingTargets(true);
    setTargetsErr('');
    try {
      const params: Record<string, unknown> = {};
      if (activeThreadId) params.thread_id = activeThreadId;
      if (workspace) params.workspace = workspace;
      const res = await client.call<Record<string, unknown>>('preview/list', params);
      setTargets(parsePreviewTargets(res));
    } catch (err) {
      setTargetsErr(explainPreviewError(err instanceof Error ? err.message : ''));
    } finally {
      setLoadingTargets(false);
    }
  }, [activeThreadId, client, connected, workspace]);

  useEffect(() => {
    if (open && connected) {
      void refreshTargets();
    }
  }, [connected, open, refreshTargets]);

  const openTargetTunnel = useCallback(
    async (target: PreviewTarget, initialPath = '/') => {
      if (!client || !connected) return;
      const gen = ++openGenRef.current;
      clearPendingCapture();
      setConnecting(true);
      setTunnelErr('');
      setInspectActive(false);
      setInspectedElement(null);
      setConsoleErrors([]);
      setNetworkErrors([]);
      const cleanPath = sanitizePreviewPath(initialPath);
      try {
        const session = await client.openPreview({
          host: target.host || 'localhost',
          port: target.port,
          path: cleanPath,
        });
        if (gen !== openGenRef.current) return;
        setActiveTarget(target);
        setTunnel(session);
        setIframeSrc(`${session.origin}${cleanPath}`);
        setRoutePath(cleanPath);
        setRouteInput(formatCompactPreviewPath(cleanPath, target.port));
        setCodeUpdated(false);
        setReloadNonce((n) => n + 1);
        setServersOpen(false);
      } catch (err) {
        if (gen !== openGenRef.current) return;
        setTunnelErr(explainPreviewError(err instanceof Error ? err.message : ''));
      } finally {
        if (gen === openGenRef.current) setConnecting(false);
      }
    },
    [clearPendingCapture, client, connected],
  );

  useEffect(() => {
    if (!openRequest || !client || !connected) return;
    const req = openRequest;
    onConsumeOpenRequest?.();
    setStudioMode('live');
    void openTargetTunnel(req.target, req.initialPath ?? '/');
  }, [client, connected, onConsumeOpenRequest, openRequest, openTargetTunnel]);

  useEffect(() => {
    if (!requestedMode) return;
    setServersOpen(false);
    setStudioMode(requestedMode.mode);
  }, [requestedMode?.mode, requestedMode?.nonce]);

  const handleAskAgentToStart = useCallback(async () => {
    if (!connected || askingStartRef.current) return;
    askingStartRef.current = true;
    setAskingStart(true);
    setServersOpen(false);
    try {
      const ok = await onSendQuickPrompt(ASK_AGENT_START_APP_PROMPT);
      if (ok) onToast(t.previewAskAgentSent);
    } finally {
      askingStartRef.current = false;
      setAskingStart(false);
    }
  }, [connected, onSendQuickPrompt, onToast, t.previewAskAgentSent]);

  const openReferenceUrl = useCallback(
    async (rawUrl: string) => {
      if (!client || !connected) return;
      const normalized = normalizeReferenceUrlInput(rawUrl);
      if (!normalized) {
        setRefErr(t.previewRefInvalidUrl);
        return;
      }
      const gen = ++refOpenGenRef.current;
      clearPendingCapture();
      setRefConnecting(true);
      setRefErr('');
      setRefInspectActive(false);
      setRefInspectedElement(null);
      try {
        const session = await client.openReferencePreview({ url: normalized });
        if (gen !== refOpenGenRef.current) return;
        setRefSession(session);
        setRefIframeSrc(session.url);
        setRefDisplayUrl(session.target_url);
        setRefUrlInput(session.target_url);
        setRefReloadNonce((n) => n + 1);
        setRecentRefUrls((prev) => [session.target_url, ...prev.filter((u) => u !== session.target_url)].slice(0, 6));
      } catch (err) {
        if (gen !== refOpenGenRef.current) return;
        setRefErr(err instanceof Error ? err.message : t.previewRefInvalidUrl);
      } finally {
        if (gen === refOpenGenRef.current) setRefConnecting(false);
      }
    },
    [clearPendingCapture, client, connected, t.previewRefInvalidUrl],
  );

  const handleCloseReference = useCallback(async () => {
    ++refOpenGenRef.current;
    if (captureReqRef.current?.mode === 'reference') clearPendingCapture();
    setRefConnecting(false);
    if (client) {
      try {
        await client.closeReferencePreview();
      } catch {
        // Ignore close errors
      }
    }
    setRefSession(null);
    setRefIframeSrc('');
    setRefDisplayUrl('');
    setRefInspectActive(false);
    setRefInspectedElement(null);
    setRefErr('');
  }, [clearPendingCapture, client]);

  const postToIframe = useCallback(
    (msg: Record<string, unknown>) => {
      const tun = tunnelRef.current;
      const win = iframeRef.current?.contentWindow;
      if (!tun || !win) return;
      win.postMessage({ __modexPreviewCmd: true, token: tun.bridge_token, ...msg }, tun.origin);
    },
    [],
  );

  const postToRefIframe = useCallback(
    (msg: Record<string, unknown>) => {
      const ses = refSessionRef.current;
      const win = refIframeRef.current?.contentWindow;
      if (!ses || !win) return;
      // Opaque-origin sandbox="allow-scripts" iframes expose origin "null", so target '*'
      // strictly against the verified iframe contentWindow reference.
      win.postMessage({ __modexPreviewCmd: true, token: ses.bridge_token, ...msg }, '*');
    },
    [],
  );

  // Sync Tap-to-Inspect mode cleanly to iframe bridge.
  useEffect(() => {
    if (!tunnel) return;
    postToIframe({ cmd: 'set_inspect', enabled: inspectActive });
  }, [inspectActive, postToIframe, tunnel]);

  useEffect(() => {
    if (!refSession) return;
    postToRefIframe({ cmd: 'set_inspect', enabled: refInspectActive });
  }, [postToRefIframe, refInspectActive, refSession]);

  // Receive strictly authenticated bridge messages from both isolated preview origins.
  useEffect(() => {
    const onMessage = (ev: MessageEvent) => {
      const d = ev.data as Record<string, unknown> | null;
      if (!d || d.__modexPreview !== true) return;
      const typ = String(d.type ?? '');

      const refSes = refSessionRef.current;
      const refWin = refIframeRef.current?.contentWindow;
      if (refSes && refWin && ev.source === refWin && (ev.origin === 'null' || ev.origin === refSes.origin) && d.token === refSes.bridge_token) {
        if (typ === 'route') {
          const nextUrl = typeof d.url === 'string' && d.url.startsWith('https://') ? d.url : refSes.target_url;
          setRefDisplayUrl(nextUrl);
          setRefUrlInput(nextUrl);
        } else if (typ === 'element_picked') {
          const parsed = parseInspectedElementPayload(d.element);
          setRefInspectActive(false);
          if (parsed) setRefInspectedElement({ ...parsed, isReference: true });
        } else if (typ === 'open_reference_url') {
          const rawNext = typeof d.url === 'string' ? d.url : '';
          const norm = normalizeReferenceUrlInput(rawNext);
          if (norm) setPendingRefNavUrl(norm);
        } else if (typ === 'captured') {
          const req = captureReqRef.current;
          if (!req || req.mode !== 'reference' || String(d.reqId ?? '') !== req.reqId) return;
          window.clearTimeout(req.timer);
          captureReqRef.current = null;
          setCapturing(false);
          const dataUrl = typeof d.dataUrl === 'string' ? d.dataUrl : '';
          setAnnotateState({
            imageSrc: dataUrl.startsWith('data:image/')
              ? dataUrl
              : makePlaceholderPreviewImage('UI Reference', formatCompactReferenceUrl(req.pageUrl)),
            pageUrl: req.pageUrl,
            mode: 'reference',
            captureFallback: Boolean(d.fallback),
          });
        }
        return;
      }

      const tun = tunnelRef.current;
      const win = iframeRef.current?.contentWindow;
      if (!tun || !win || ev.source !== win || ev.origin !== tun.origin || d.token !== tun.bridge_token) return;
      if (typ === 'route') {
        const clean = sanitizePreviewPath(String(d.path ?? '/'));
        setRoutePath(clean);
        setRouteInput(formatCompactPreviewPath(clean, tun.target_port));
      } else if (typ === 'console_error') {
        setConsoleErrors((prev) =>
          appendConsoleError(
            prev,
            String(d.message ?? ''),
            String(d.source ?? ''),
            Number(d.line ?? 0),
          ),
        );
      } else if (typ === 'network_error') {
        setNetworkErrors((prev) =>
          appendNetworkError(
            prev,
            String(d.method ?? 'GET'),
            String(d.url ?? ''),
            tun.local_port,
            Number(d.statusCode ?? 0),
            String(d.reason ?? ''),
          ),
        );
      } else if (typ === 'element_picked') {
        const parsed = parseInspectedElementPayload(d.element);
        setInspectActive(false);
        if (parsed) setInspectedElement(parsed);
      } else if (typ === 'captured') {
        const req = captureReqRef.current;
        if (!req || req.mode !== 'live' || String(d.reqId ?? '') !== req.reqId) return;
        window.clearTimeout(req.timer);
        captureReqRef.current = null;
        setCapturing(false);
        const dataUrl = typeof d.dataUrl === 'string' ? d.dataUrl : '';
        if (dataUrl.startsWith('data:image/')) {
          setAnnotateState({ imageSrc: dataUrl, pageUrl: req.pageUrl, mode: 'live', captureFallback: Boolean(d.fallback) });
        } else {
          setAnnotateState({
            imageSrc: makePlaceholderPreviewImage(
              activeTarget ? previewDisplayLabel(activeTarget) : 'Preview',
              routePath,
            ),
            pageUrl: req.pageUrl,
            mode: 'live',
            captureFallback: true,
          });
        }
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [activeTarget, openReferenceUrl, routePath]);

  const handleRegisterPort = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!client || !connected || registerBusy) return;
    const pNum = Number.parseInt(portInput.trim(), 10);
    if (!Number.isFinite(pNum) || pNum < 1 || pNum > 65535) {
      setTargetsErr('Enter a port from 1 to 65535.');
      return;
    }
    setRegisterBusy(true);
    setTargetsErr('');
    try {
      const params: Record<string, unknown> = { port: pNum };
      if (labelInput.trim()) params.label = labelInput.trim().slice(0, 80);
      if (activeThreadId) params.thread_id = activeThreadId;
      if (workspace) params.workspace = workspace;
      const res = await client.call<Record<string, unknown>>('preview/register', params);
      const created = parsePreviewTargets({ targets: [res.target] })[0];
      if (!created) throw new Error('Invalid preview target reply');
      setTargets((prev) => [created, ...prev.filter((x) => x.id !== created.id && x.port !== created.port)]);
      setPortInput('');
      setLabelInput('');
      await openTargetTunnel(created, '/');
    } catch (err) {
      setTargetsErr(explainPreviewError(err instanceof Error ? err.message : ''));
    } finally {
      setRegisterBusy(false);
    }
  };

  const handleDisconnectTunnel = useCallback(async () => {
    ++openGenRef.current;
    clearPendingCapture();
    setConnecting(false);
    if (client) {
      try {
        await client.closePreview();
      } catch {
        // Ignore close error
      }
    }
    setTunnel(null);
    setActiveTarget(null);
    setIframeSrc('');
    setInspectActive(false);
    setInspectedElement(null);
    setCodeUpdated(false);
  }, [clearPendingCapture, client]);

  const handleUnregister = async (id: string) => {
    if (!client || !connected) return;
    const removedTarget = targets.find((x) => x.id === id);
    try {
      await client.call('preview/unregister', { id });
      setTargets((prev) => prev.filter((x) => x.id !== id));
      if (activeTarget && (activeTarget.id === id || (removedTarget && activeTarget.port === removedTarget.port))) {
        await handleDisconnectTunnel();
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed removing preview server', true);
    }
  };

  useEffect(() => {
    if (closeSignal > 0) {
      ++openGenRef.current;
      clearPendingCapture();
      setConnecting(false);
      setTunnel(null);
      setActiveTarget(null);
      setIframeSrc('');
      setInspectActive(false);
      setInspectedElement(null);
      setCodeUpdated(false);
    }
  }, [clearPendingCapture, closeSignal]);

  const startAnnotateCapture = () => {
    if (capturing) return;
    if (isRefMode) {
      if (!refSession) return;
      const pageUrl = refDisplayUrl || refSession.target_url;
      const reqId = `refcap-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
      setCapturing(true);
      const timer = window.setTimeout(() => {
        if (captureReqRef.current?.reqId !== reqId) return;
        captureReqRef.current = null;
        setCapturing(false);
        setAnnotateState({
          imageSrc: makePlaceholderPreviewImage('UI Reference', formatCompactReferenceUrl(pageUrl)),
          pageUrl,
          mode: 'reference',
          captureFallback: true,
        });
      }, 3000);
      captureReqRef.current = { reqId, timer, pageUrl, mode: 'reference' };
      postToRefIframe({ cmd: 'capture', reqId });
      return;
    }
    if (!tunnel || !activeTarget) return;
    const remotePageUrl = rewritePreviewUrlToRemote(routePath, activeTarget);
    const reqId = `cap-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
    setCapturing(true);
    const timer = window.setTimeout(() => {
      if (captureReqRef.current?.reqId !== reqId) return;
      captureReqRef.current = null;
      setCapturing(false);
      setAnnotateState({
        imageSrc: makePlaceholderPreviewImage(previewDisplayLabel(activeTarget), routePath),
        pageUrl: remotePageUrl,
        mode: 'live',
        captureFallback: true,
      });
    }, 3000);
    captureReqRef.current = { reqId, timer, pageUrl: remotePageUrl, mode: 'live' };
    postToIframe({ cmd: 'capture', reqId });
  };

  const handleSendIssuesToAgent = async () => {
    if (totalIssues === 0) return;
    const lines: string[] = [
      `Fix these preview runtime errors on ${activeTarget ? rewritePreviewUrlToRemote(routePath, activeTarget) : routePath}:`,
      '<untrusted_preview_logs>',
    ];
    if (consoleErrors.length > 0) {
      lines.push('Console errors:');
      for (const ce of consoleErrors.slice(0, 5)) lines.push(`- ${ce.message}`);
    }
    if (networkErrors.length > 0) {
      lines.push('Network errors:');
      for (const ne of networkErrors.slice(0, 5)) lines.push(`- ${formatNetworkErrorSummary(ne)}`);
    }
    lines.push('</untrusted_preview_logs>');
    const ok = await onSendQuickPrompt(lines.join('\n'));
    if (ok) {
      setIssuesOpen(false);
      onToast('Sent preview errors to agent');
    }
  };

  const frameClass =
    viewport === 'mobile'
      ? 'mx-preview-device-frame mobile'
      : viewport === 'tablet'
        ? 'mx-preview-device-frame tablet'
        : 'mx-preview-device-frame desktop';

  return (
    <section
      className={`mx-preview-pane ${maximized ? 'maximized' : ''}`}
      style={{
        display: open ? 'flex' : 'none',
        ...(open && !maximized && widthPct ? { width: `${widthPct}%` } : undefined),
      }}
      aria-hidden={!open}
      aria-label={t.previewStudioTitle}
    >
      <div className="mx-preview-toolbar">
        <div className="mx-seg" role="group" aria-label="Preview mode">
          <button
            type="button"
            className={`mx-seg-item ${!isRefMode ? 'active' : ''}`}
            aria-pressed={!isRefMode}
            onClick={() => setStudioMode('live')}
          >
            <span>{t.previewModeLive}</span>
          </button>
          <button
            type="button"
            className={`mx-seg-item ${isRefMode ? 'active' : ''}`}
            aria-pressed={isRefMode}
            onClick={() => {
              setServersOpen(false);
              setStudioMode('reference');
            }}
          >
            <Globe size={12} />
            <span>{t.previewModeReference}</span>
          </button>
        </div>

        {isRefMode ? (
          <>
            <span className="mx-ref-badge">{t.previewRefBadge}</span>
            {refSession && (
              <>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  title="Reference back"
                  aria-label="Reference back"
                  onClick={() => postToRefIframe({ cmd: 'go_back' })}
                >
                  <ArrowLeft size={13} />
                </button>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  title="Reference forward"
                  aria-label="Reference forward"
                  onClick={() => postToRefIframe({ cmd: 'go_forward' })}
                >
                  <ArrowRight size={13} />
                </button>
              </>
            )}
            <form
              style={{ flex: 1, minWidth: 140, display: 'flex', alignItems: 'center', gap: 4 }}
              onSubmit={(e) => {
                e.preventDefault();
                void openReferenceUrl(refUrlInput);
              }}
            >
              <input
                type="text"
                className="mx-input mono"
                style={{ height: 28, fontSize: 12, padding: '0 8px' }}
                placeholder={t.previewRefUrlPlaceholder}
                value={refUrlInput}
                onChange={(e) => {
                  setRefUrlInput(e.target.value);
                  if (refErr) setRefErr('');
                }}
                aria-label="Reference URL"
              />
              <button
                type="submit"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={refConnecting || !refUrlInput.trim() || !connected}
              >
                {t.previewRefOpen}
              </button>
              {refSession && (
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 28, height: 28 }}
                  aria-label={t.previewRefresh}
                  title={t.previewRefresh}
                  onClick={() => setRefReloadNonce((n) => n + 1)}
                >
                  <ChatGlyph name="refresh" size={13} />
                </button>
              )}
            </form>
          </>
        ) : (
        <>
        <div className="mx-preview-server-wrap" ref={serverWrapRef}>
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-outlined"
            onClick={() => {
              const next = !serversOpen;
              setServersOpen(next);
              if (next) void refreshTargets();
            }}
            aria-expanded={serversOpen}
          >
            <ChatGlyph name="computer" size={13} />
            <span>{activeTarget ? `:${activeTarget.port}` : t.previewServers}</span>
          </button>

          {serversOpen && (
            <div className="mx-popover down left" style={{ width: 340, padding: 10, gap: 8 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <strong style={{ fontSize: 12.5 }}>{t.previewServers}</strong>
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 26, height: 26 }}
                  disabled={loadingTargets || !connected}
                  title={t.previewRefresh}
                  aria-label={t.previewRefresh}
                  onClick={() => void refreshTargets()}
                >
                  <ChatGlyph name="refresh" size={12} className={loadingTargets ? 'mx-spin' : ''} />
                </button>
              </div>

              {loadingTargets && targets.length === 0 ? (
                <div className="mx-skeleton-card" aria-busy="true" style={{ padding: 6 }}>
                  <SkeletonLines widths={['72%', '54%']} height={12} gap={8} />
                </div>
              ) : targets.length === 0 ? (
                <div style={{ fontSize: 12, color: 'var(--mx-subtext)', padding: '6px 2px' }}>
                  {t.previewNoServers}
                </div>
              ) : (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 4, maxHeight: 200, overflowY: 'auto' }}>
                  {targets.map((tg) => (
                    <div
                      key={tg.id}
                      className="mx-subcard"
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        gap: 6,
                        padding: '5px 7px',
                        ...(activeTarget?.port === tg.port
                          ? {
                              background: 'color-mix(in srgb, var(--mx-accent) 16%, transparent)',
                              borderColor: 'color-mix(in srgb, var(--mx-accent) 48%, transparent)',
                            }
                          : undefined),
                      }}
                    >
                      <span className={`mx-dot ${tg.listening ? 'ok' : ''}`} />
                      <button
                        type="button"
                        style={{
                          flex: 1,
                          minWidth: 0,
                          textAlign: 'left',
                          border: 'none',
                          background: 'transparent',
                          cursor: 'pointer',
                          padding: 0,
                          display: 'flex',
                          flexDirection: 'column',
                        }}
                        onClick={() => void openTargetTunnel(tg, '/')}
                      >
                        <span style={{ fontSize: 12.5, fontWeight: 500, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {previewDisplayLabel(tg)}
                        </span>
                        <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
                          localhost:{tg.port}
                          {tg.workspaceMatch ? ' · workspace' : ''}
                        </span>
                      </button>
                      {tg.source === 'registered' && (
                        <button
                          type="button"
                          className="mx-btn mx-btn-icon"
                          style={{ width: 22, height: 22 }}
                          aria-label={`Remove ${previewDisplayLabel(tg)}`}
                          title={`Remove ${previewDisplayLabel(tg)}`}
                          onClick={() => void handleUnregister(tg.id)}
                        >
                          <ChatGlyph name="delete" size={12} />
                        </button>
                      )}
                    </div>
                  ))}
                </div>
              )}

              <form onSubmit={(e) => void handleRegisterPort(e)} style={{ display: 'flex', flexDirection: 'column', gap: 6, borderTop: '1px solid var(--mx-hairline)', paddingTop: 8 }}>
                <div style={{ display: 'flex', gap: 6 }}>
                  <input
                    type="text"
                    className="mx-input mono"
                    style={{ height: 30, fontSize: 12, flex: 1 }}
                    placeholder={t.previewPortPlaceholder}
                    value={portInput}
                    onChange={(e) => setPortInput(e.target.value)}
                  />
                  <button
                    type="submit"
                    className="mx-btn mx-btn-sm mx-btn-primary"
                    disabled={registerBusy || !portInput.trim() || !connected}
                  >
                    {t.previewConnect}
                  </button>
                </div>
                <input
                  type="text"
                  className="mx-input"
                  style={{ height: 28, fontSize: 12 }}
                  placeholder={t.previewLabelPlaceholder}
                  value={labelInput}
                  onChange={(e) => setLabelInput(e.target.value)}
                />
              </form>

              {targetsErr && (
                <div style={{ fontSize: 11.5, color: 'var(--mx-danger)' }}>{targetsErr}</div>
              )}

              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                style={{ width: '100%' }}
                disabled={!connected || askingStart}
                onClick={() => void handleAskAgentToStart()}
              >
                <span>{t.previewAskAgentStart}</span>
              </button>
            </div>
          )}
        </div>

        <form
          style={{ flex: 1, minWidth: 110, display: 'flex', alignItems: 'center', gap: 4 }}
          onSubmit={(e) => {
            e.preventDefault();
            if (!tunnel) return;
            const clean = normalizePreviewRouteInput(routeInput);
            if (!clean) {
              onToast('Enter a valid local path (e.g. / or /dashboard)', true);
              return;
            }
            setRoutePath(clean);
            setRouteInput(formatCompactPreviewPath(clean, tunnel.target_port));
            postToIframe({ cmd: 'navigate', path: clean });
          }}
        >
          <input
            type="text"
            className="mx-input mono"
            style={{ height: 28, fontSize: 12, padding: '0 8px' }}
            placeholder=":5173/"
            disabled={!tunnel}
            value={routeInput}
            onChange={(e) => setRouteInput(e.target.value)}
            aria-label="Preview URL path"
          />
          {tunnel && (
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 28, height: 28 }}
              aria-label={t.previewRefresh}
              title={t.previewRefresh}
              onClick={() => {
                setCodeUpdated(false);
                if (tunnel) setIframeSrc(`${tunnel.origin}${sanitizePreviewPath(routePath)}`);
                setReloadNonce((n) => n + 1);
              }}
            >
              <ChatGlyph name="refresh" size={13} />
            </button>
          )}
        </form>

        {codeUpdated && (
          <button
            type="button"
            className="mx-pill"
            style={{ borderColor: 'var(--mx-accent)', color: 'var(--mx-accent)', cursor: 'pointer' }}
            onClick={() => {
              setCodeUpdated(false);
              if (tunnel) setIframeSrc(`${tunnel.origin}${sanitizePreviewPath(routePath)}`);
              setReloadNonce((n) => n + 1);
            }}
          >
            {t.previewCodeUpdated}
          </button>
        )}
        </>
        )}

        <div className="mx-seg" role="group" aria-label="Viewport preset">
          {(
            [
              ['mobile', 'phone' as const, t.previewMobile],
              ['tablet', 'tablet' as const, t.previewTablet],
              ['desktop', 'monitor' as const, t.previewDesktop],
            ] as const
          ).map(([preset, iconKind, label]) => (
            <button
              key={preset}
              type="button"
              className={`mx-seg-item ${viewport === preset ? 'active' : ''}`}
              aria-pressed={viewport === preset}
              aria-label={label}
              title={label}
              style={{ padding: '0 7px' }}
              onClick={() => setViewport(preset)}
            >
              {iconKind === 'phone' ? (
                <ChatGlyph name="phone" size={13} />
              ) : iconKind === 'tablet' ? (
                <Tablet size={13} />
              ) : (
                <Monitor size={13} />
              )}
            </button>
          ))}
        </div>

        <button
          type="button"
          className={`mx-btn mx-btn-sm ${(isRefMode ? refInspectActive : inspectActive) ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
          disabled={isRefMode ? !refSession : !tunnel}
          aria-pressed={isRefMode ? refInspectActive : inspectActive}
          onClick={() => {
            if (isRefMode) setRefInspectActive((v) => !v);
            else setInspectActive((v) => !v);
          }}
        >
          <ChatGlyph name="inspect" size={13} />
          <span>{t.previewInspect}</span>
        </button>

        <button
          type="button"
          className="mx-btn mx-btn-sm mx-btn-primary"
          disabled={(isRefMode ? !refSession : !tunnel) || capturing}
          onClick={startAnnotateCapture}
        >
          {capturing ? <ChatGlyph name="refresh" size={13} className="mx-spin" /> : <ChatGlyph name="annotate" size={13} />}
          <span>{t.previewAnnotate}</span>
        </button>

        {!isRefMode && totalIssues > 0 && (
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-danger"
            onClick={() => setIssuesOpen((v) => !v)}
            aria-expanded={issuesOpen}
          >
            <ChatGlyph name="error" size={12} />
            <span>
              {t.previewIssues} ({totalIssues})
            </span>
          </button>
        )}

        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 28, height: 28 }}
          title={maximized ? 'Restore preview size' : 'Maximize preview'}
          aria-label={maximized ? 'Restore preview size' : 'Maximize preview'}
          onClick={onToggleMaximize}
        >
          {maximized ? <Minimize2 size={13} /> : <Maximize2 size={13} />}
        </button>

        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 28, height: 28 }}
          title={t.close}
          aria-label={t.close}
          onClick={onClosePane}
        >
          <ChatGlyph name="close" size={14} />
        </button>
      </div>

      {isRefMode && refInspectedElement && (() => {
        const title = inspectedElementDisplayTitle(refInspectedElement);
        const summary = formatElementStylesSummary(refInspectedElement.styles);
        return (
          <div className="mx-preview-element-bar">
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0, overflow: 'hidden' }}>
              <span className="mx-ref-badge">{t.previewRefBadge}</span>
              {refInspectedElement.styles?.backgroundColor && (
                <span className="mx-ref-swatch" style={{ backgroundColor: refInspectedElement.styles.backgroundColor }} />
              )}
              {refInspectedElement.styles?.color && (
                <span className="mx-ref-swatch" style={{ backgroundColor: refInspectedElement.styles.color }} />
              )}
              <span className="mono" style={{ fontSize: 11.5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                <strong>{title}</strong>
                {summary ? ` · ${summary}` : ''}
              </span>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
              <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" onClick={startAnnotateCapture}>
                <ChatGlyph name="annotate" size={11} />
                <span>{t.previewAnnotate}</span>
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 22, height: 22 }}
                title="Clear inspected element"
                aria-label="Clear inspected element"
                onClick={() => setRefInspectedElement(null)}
              >
                <ChatGlyph name="close" size={12} />
              </button>
            </div>
          </div>
        );
      })()}

      {!isRefMode && inspectedElement && (() => {
        const title = inspectedElementDisplayTitle(inspectedElement);
        return (
          <div className="mx-preview-element-bar">
            <span className="mono" style={{ fontSize: 11.5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
              <strong>{title}</strong>
              {inspectedElement.source ? ` · ${shortenInspectSource(inspectedElement.source, workspace)}` : ''}
              {inspectedElement.selector && inspectedElement.selector !== title
                ? ` · ${inspectedElement.selector}`
                : ''}
            </span>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
              <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" onClick={startAnnotateCapture}>
                <ChatGlyph name="annotate" size={11} />
                <span>{t.previewAnnotate}</span>
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 22, height: 22 }}
                title="Clear inspected element"
                aria-label="Clear inspected element"
                onClick={() => setInspectedElement(null)}
              >
                <ChatGlyph name="close" size={12} />
              </button>
            </div>
          </div>
        );
      })()}

      {isRefMode && refErr && (
        <div
          className="mx-callout-danger"
          style={{ padding: '8px 12px', fontSize: 12.5, borderRadius: 0, borderWidth: '0 0 1px 0' }}
        >
          {refErr}
        </div>
      )}

      {!isRefMode && tunnelErr && (
        <div
          className="mx-callout-danger"
          style={{ padding: '8px 12px', fontSize: 12.5, borderRadius: 0, borderWidth: '0 0 1px 0' }}
        >
          {tunnelErr}
        </div>
      )}

      <div className="mx-preview-stage">
        {isRefMode ? (
          refConnecting ? (
            <div className="mx-card mx-skeleton-card" style={{ width: 340 }} aria-busy="true">
              <SkeletonLines widths={['60%', '85%', '70%']} height={13} gap={10} />
            </div>
          ) : refSession ? (
            <div className={frameClass} style={{ position: 'relative' }}>
              {pendingRefNavUrl && (
                <div
                  role="alert"
                  style={{
                    position: 'absolute',
                    top: 8,
                    left: 8,
                    right: 8,
                    zIndex: 10,
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 8,
                    padding: '6px 10px',
                    borderRadius: 10,
                    background: 'var(--mx-surface)',
                    border: '0.5px solid var(--mx-border)',
                    fontSize: 12,
                  }}
                >
                  <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {formatCompactReferenceUrl(pendingRefNavUrl)}
                  </span>
                  <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                    <button
                      type="button"
                      className="mx-btn mx-btn-primary"
                      style={{ minHeight: 28, padding: '0 10px', fontSize: 11.5 }}
                      onClick={() => {
                        const target = pendingRefNavUrl;
                        setPendingRefNavUrl(null);
                        void openReferenceUrl(target);
                      }}
                    >
                      {t.previewRefOpen}
                    </button>
                    <button
                      type="button"
                      className="mx-btn"
                      style={{ minHeight: 28, padding: '0 8px', fontSize: 11.5 }}
                      onClick={() => setPendingRefNavUrl(null)}
                    >
                      {t.cancel}
                    </button>
                  </div>
                </div>
              )}
              {open && (
                <iframe
                  key={`${refSession.session_id}-${refReloadNonce}`}
                  ref={refIframeRef}
                  src={refIframeSrc}
                  title={formatCompactReferenceUrl(refDisplayUrl || refSession.target_url) || 'UI Reference'}
                  className="mx-preview-iframe"
                  sandbox="allow-scripts"
                />
              )}
            </div>
          ) : (
            <div className="mx-card" style={{ maxWidth: 440, alignItems: 'center', textAlign: 'center', gap: 10 }}>
              <Globe size={20} style={{ color: 'var(--mx-accent)' }} />
              <strong style={{ fontSize: 14 }}>{t.previewRefTitle}</strong>
              <p style={{ margin: 0, fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.previewRefSubtitle}</p>
              <form
                className="mx-ref-empty-form"
                onSubmit={(e) => {
                  e.preventDefault();
                  void openReferenceUrl(refUrlInput);
                }}
              >
                <input
                  type="text"
                  className="mx-input mono"
                  placeholder={t.previewRefUrlPlaceholder}
                  value={refUrlInput}
                  onChange={(e) => {
                    setRefUrlInput(e.target.value);
                    if (refErr) setRefErr('');
                  }}
                  aria-label="Open reference website URL"
                />
                <button
                  type="submit"
                  className="mx-btn mx-btn-sm mx-btn-primary"
                  disabled={!refUrlInput.trim() || !connected}
                >
                  {t.previewRefOpen}
                </button>
              </form>
              <div className="mx-ref-quick-row" aria-label={t.previewRefQuickPicks}>
                {REFERENCE_QUICK_SITES.map((site) => (
                  <button
                    key={site}
                    type="button"
                    className="mx-pill"
                    style={{ cursor: 'pointer' }}
                    disabled={!connected}
                    onClick={() => void openReferenceUrl(site)}
                  >
                    {formatCompactReferenceUrl(site)}
                  </button>
                ))}
              </div>
              {recentRefUrls.length > 0 && (
                <div className="mx-ref-quick-row" aria-label={t.previewRefRecent}>
                  {recentRefUrls.map((site) => (
                    <button
                      key={`rec-${site}`}
                      type="button"
                      className="mx-pill"
                      style={{ cursor: 'pointer', borderColor: 'var(--mx-accent)' }}
                      disabled={!connected}
                      onClick={() => void openReferenceUrl(site)}
                    >
                      {formatCompactReferenceUrl(site)}
                    </button>
                  ))}
                </div>
              )}
              <span style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>{t.previewRefSecurityNote}</span>
            </div>
          )
        ) : connecting ? (
          <div className="mx-card mx-skeleton-card" style={{ width: 340 }} aria-busy="true">
            <SkeletonLines widths={['60%', '85%', '70%']} height={13} gap={10} />
          </div>
        ) : tunnel ? (
          <div className={frameClass}>
            {open && (
              <iframe
                key={`${tunnel.tunnel_id}-${reloadNonce}`}
                ref={iframeRef}
                src={iframeSrc}
                title={activeTarget ? previewDisplayLabel(activeTarget) : 'Live Preview'}
                className="mx-preview-iframe"
                sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-modals allow-downloads"
              />
            )}
          </div>
        ) : (
          <div className="mx-card" style={{ maxWidth: 420, alignItems: 'center', textAlign: 'center', gap: 10 }}>
            <ExternalLink size={20} style={{ color: 'var(--mx-accent)' }} />
            <strong style={{ fontSize: 14 }}>{t.previewStudioTitle}</strong>
            <p style={{ margin: 0, fontSize: 12.5, color: 'var(--mx-subtext)' }}>
              Connect to a running localhost dev server over your host loopback or SSH tunnel, inspect DOM elements, and annotate UI changes directly to the active agent.
            </p>
            <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', justifyContent: 'center' }}>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-primary"
                onClick={() => {
                  setServersOpen(true);
                  void refreshTargets();
                }}
              >
                <ChatGlyph name="computer" size={13} />
                <span>{t.previewServers}</span>
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={!connected || askingStart}
                onClick={() => void handleAskAgentToStart()}
              >
                <span>{t.previewAskAgentStart}</span>
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                onClick={() => setStudioMode('reference')}
              >
                <Globe size={13} />
                <span>{t.previewRefOpenAction}</span>
              </button>
            </div>
          </div>
        )}
      </div>

      {isRefMode && refSession && (
        <div className="mx-preview-foot">
          <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {t.previewModeReference} · {refDisplayUrl || refSession.target_url} (read-only proxy)
          </span>
          <button type="button" className="mx-btn mx-btn-sm" onClick={() => void handleCloseReference()}>
            {t.previewRefClose}
          </button>
        </div>
      )}

      {!isRefMode && tunnel && (
        <div className="mx-preview-foot">
          <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
            {tunnel.origin} → localhost:{tunnel.target_port}
          </span>
          <button type="button" className="mx-btn mx-btn-sm" onClick={() => void handleDisconnectTunnel()}>
            Disconnect tunnel
          </button>
        </div>
      )}

      {!isRefMode && issuesOpen && totalIssues > 0 && (
        <div className="mx-preview-issues-drawer">
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <strong style={{ fontSize: 12.5, color: 'var(--mx-danger)' }}>
              {t.previewIssues} ({totalIssues})
            </strong>
            <div style={{ display: 'flex', gap: 6 }}>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                onClick={() => {
                  setConsoleErrors([]);
                  setNetworkErrors([]);
                  setIssuesOpen(false);
                }}
              >
                Clear
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-primary"
                onClick={() => void handleSendIssuesToAgent()}
              >
                {t.previewSendErrors}
              </button>
            </div>
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 4, maxHeight: 140, overflowY: 'auto' }}>
            {consoleErrors.map((ce, i) => (
              <div key={`ce-${i}`} className="mono" style={{ fontSize: 11.5, color: 'var(--mx-danger)' }}>
                [console] {ce.message}
              </div>
            ))}
            {networkErrors.map((ne, i) => (
              <div key={`ne-${i}`} className="mono" style={{ fontSize: 11.5, color: 'var(--mx-warning)' }}>
                [network] {formatNetworkErrorSummary(ne)}
              </div>
            ))}
          </div>
        </div>
      )}

      {annotateState && (
        <PreviewAnnotationOverlay
          t={t}
          lang={lang}
          client={client}
          connected={connected}
          workspace={workspace}
          initialImageSrc={annotateState.imageSrc}
          pageUrl={annotateState.pageUrl}
          viewport={viewport}
          mode={annotateState.mode}
          captureFallback={annotateState.captureFallback}
          inspectedElement={annotateState.mode === 'reference' ? refInspectedElement : inspectedElement}
          consoleErrors={annotateState.mode === 'reference' ? [] : consoleErrors}
          networkErrors={annotateState.mode === 'reference' ? [] : networkErrors}
          onClose={() => setAnnotateState(null)}
          onSendAnnotation={async (parts, displayText, att) => {
            const ok = await onSendAnnotation(parts, displayText, att);
            if (ok) {
              if (annotateState.mode === 'reference') setRefInspectedElement(null);
              else setInspectedElement(null);
            }
            return ok;
          }}
        />
      )}
    </section>
  );
}
