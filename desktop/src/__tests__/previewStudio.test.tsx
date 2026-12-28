import { StrictMode } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MessageBubble } from '../components/MessageBubble';
import { PreviewAnnotationOverlay } from '../components/PreviewAnnotationOverlay';
import { PreviewStudioPane } from '../components/PreviewStudioPane';
import { stringsFor } from '../i18n/strings';
import {
  appendConsoleError,
  appendNetworkError,
  buildPreviewAnnotationParts,
  computeAnnotationBounds,
  extractLoopbackLinksFromText,
  isAutoPreviewNoiseTarget,
  normalizeReferenceUrlInput,
  parseInspectedElementPayload,
  parseLocalPreviewUrl,
  resolveAutoPreviewSuggestion,
  sanitizeNetworkErrorPath,
} from '../lib/previewModel';
import type { AttachmentItem, InputPart, PreviewReferenceSession, PreviewTunnelSession } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

const t = stringsFor('en');

describe('Live Preview Studio model & components', () => {
  it('validates loopback URLs, filters noise targets, sanitizes error URLs, and builds annotation parts', () => {
    expect(parseLocalPreviewUrl('http://localhost:5173/dashboard?a=1#top')).toEqual({
      host: 'localhost',
      port: 5173,
      path: '/dashboard?a=1#top',
    });
    expect(parseLocalPreviewUrl('http://127.0.0.1:5432/')).toBeNull();
    expect(parseLocalPreviewUrl('https://evil.example:5173/')).toBeNull();
    expect(parseLocalPreviewUrl('http://user:pass@localhost:3000/')).toBeNull();

    const links = extractLoopbackLinksFromText(
      'App running on http://127.0.0.1:3000/app?tab=1, and DB on http://127.0.0.1:5432/',
    );
    expect(links).toEqual([{ host: '127.0.0.1', port: 3000, path: '/app?tab=1' }]);

    const noiseTarget = {
      id: 'd1',
      url: 'http://127.0.0.1:4100',
      host: '127.0.0.1',
      port: 4100,
      label: 'gopls',
      source: 'detected',
      listening: true,
      workspaceMatch: true,
      process: 'gopls',
      workspace: '/ws',
    };
    expect(isAutoPreviewNoiseTarget(noiseTarget)).toBe(true);

    const appTarget = { ...noiseTarget, id: 'd2', port: 5173, label: 'vite', process: 'vite', url: 'http://127.0.0.1:5173' };
    const suggestion = resolveAutoPreviewSuggestion([noiseTarget, appTarget], null, new Set(), []);
    expect(suggestion?.target.port).toBe(5173);

    expect(sanitizeNetworkErrorPath('http://user:secret@127.0.0.1:44001/api/items?token=secret#hash', 44001)).toBe('/api/items');
    expect(sanitizeNetworkErrorPath('https://api.example.com/v1/data?key=leak', 44001)).toBe('https://api.example.com/v1/data');

    let cList = [] as ReturnType<typeof appendConsoleError>;
    for (let i = 0; i < 12; i++) {
      cList = appendConsoleError(cList, `err-${i}`, 'app.tsx', i);
    }
    expect(cList.length).toBe(10);
    expect(cList[0].message).toBe('err-2');

    let nList = appendNetworkError([], 'GET', 'http://127.0.0.1:44001/favicon.ico', 44001, 404);
    expect(nList.length).toBe(0);
    nList = appendNetworkError(nList, 'post', 'http://127.0.0.1:44001/api/save?tok=1', 44001, 500, 'Internal');
    expect(nList[0].path).toBe('/api/save');

    const bounds = computeAnnotationBounds([{ points: [{ x: 0.2, y: 0.3 }, { x: 0.5, y: 0.6 }], colorHex: '#F38BA8' }], 0);
    expect(bounds).toEqual({ x: 0.2, y: 0.3, w: 0.3, h: 0.3 });

    const parts = buildPreviewAnnotationParts({
      uploadedPath: '/ws/.local/att-1.png',
      pageUrl: 'http://127.0.0.1:5173/settings',
      viewport: 'desktop',
      bounds,
      comment: 'Align button spacing',
      voiceTranscript: 'Make padding tighter',
      consoleErrors: ['ReferenceError: x is not defined'],
      inspectedElement: {
        tag: 'button',
        selector: 'button.save-btn',
        component: 'SaveButton',
        source: '/ws/src/SaveButton.tsx:18',
        textSnippet: 'Save',
        bounds: bounds!,
      },
      workspace: '/ws',
    });
    expect(parts[0]).toEqual({ type: 'text', text: 'Align button spacing' });
    expect(parts[1]).toMatchObject({
      type: 'annotation',
      path: '/ws/.local/att-1.png',
      url: 'http://127.0.0.1:5173/settings',
      viewport: 'desktop',
      bounds,
    });
    expect(parts[1].text).toContain('Target element: <SaveButton /> (src/SaveButton.tsx:18)');
    expect(parts[1].text).toContain('ReferenceError: x is not defined');
    expect(parts[2]).toEqual({ type: 'voice_note', transcript: 'Make padding tighter' });
  });

  it('enforces postMessage origin & bridge_token, supports server registration, presets, inspect & issues', async () => {
    const tunnelSession: PreviewTunnelSession = {
      active: true,
      tunnel_id: 'tun_abc',
      host_id: 'local',
      target_host: 'localhost',
      target_port: 5173,
      local_port: 45123,
      origin: 'http://127.0.0.1:45123',
      url: 'http://127.0.0.1:45123/',
      bridge_token: 'tok-bridge-xyz',
    };
    let resolveList!: (v: unknown) => void;
    const call = vi.fn((method: string, params?: Record<string, unknown>) => {
      if (method === 'preview/list') {
        return new Promise((res) => {
          resolveList = res;
        });
      }
      if (method === 'preview/register') {
        return Promise.resolve({
          target: {
            id: 'prev_reg_1',
            url: `http://127.0.0.1:${params?.port}`,
            host: '127.0.0.1',
            port: Number(params?.port ?? 5173),
            label: String(params?.label ?? 'ViteApp'),
            source: 'registered',
            listening: true,
            workspace_match: true,
            process: 'vite',
          },
        });
      }
      if (method === 'preview/unregister') {
        return Promise.resolve({ removed: true });
      }
      return Promise.resolve({});
    });
    const fakeClient = {
      call,
      openPreview: vi.fn(async () => tunnelSession),
      closePreview: vi.fn(async () => ({ ok: true })),
    } as unknown as ModexWSClient;

    const onSendQuickPrompt = vi.fn(async (_prompt: string) => true);

    const view = render(
      <PreviewStudioPane
        t={t}
        open={true}
        client={fakeClient}
        connected={true}
        activeThreadId="th-1"
        workspace="/ws"
        codeUpdatedNonce={0}
        maximized={false}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
        onSendAnnotation={vi.fn(async () => true)}
        onSendQuickPrompt={onSendQuickPrompt}
        onToast={vi.fn()}
      />,
    );

    // Open Servers dropdown while preview/list pending -> shows skeleton.
    fireEvent.click(screen.getAllByRole('button', { name: t.previewServers })[0]);
    expect(view.container.querySelector('.mx-skeleton-card')).toBeTruthy();

    await act(async () => {
      resolveList({ targets: [] });
    });

    // Connect manual port 5173.
    fireEvent.change(screen.getByPlaceholderText(t.previewPortPlaceholder), { target: { value: '5173' } });
    fireEvent.change(screen.getByPlaceholderText(t.previewLabelPlaceholder), { target: { value: 'DemoApp' } });
    fireEvent.click(screen.getByRole('button', { name: t.previewConnect }));
    await waitFor(() => expect((fakeClient.openPreview as ReturnType<typeof vi.fn>)).toHaveBeenCalled());

    const iframe = screen.getByTitle('DemoApp') as HTMLIFrameElement;
    expect(iframe.src).toBe('http://127.0.0.1:45123/');

    // Viewport presets update device frame class.
    fireEvent.click(screen.getByRole('button', { name: t.previewMobile }));
    expect(view.container.querySelector('.mx-preview-device-frame.mobile')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.previewTablet }));
    expect(view.container.querySelector('.mx-preview-device-frame.tablet')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.previewDesktop }));
    expect(view.container.querySelector('.mx-preview-device-frame.desktop')).toBeTruthy();

    // Spoofed origin, wrong bridge_token, OR wrong ev.source MUST be ignored.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://evil.example',
          source: iframe.contentWindow,
          data: { __modexPreview: true, token: 'tok-bridge-xyz', type: 'console_error', message: 'spoofed origin' },
        }),
      );
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://127.0.0.1:45123',
          source: iframe.contentWindow,
          data: { __modexPreview: true, token: 'wrong-token', type: 'console_error', message: 'wrong token' },
        }),
      );
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://127.0.0.1:45123',
          source: window,
          data: { __modexPreview: true, token: 'tok-bridge-xyz', type: 'console_error', message: 'wrong source window' },
        }),
      );
    });
    expect(screen.queryByText(/spoofed origin/)).toBeNull();
    expect(screen.queryByText(/wrong source window/)).toBeNull();
    expect(screen.queryByRole('button', { name: /Issues/i })).toBeNull();

    // Valid origin, ev.source & token updates telemetry & Tap-to-Inspect selection.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://127.0.0.1:45123',
          source: iframe.contentWindow,
          data: { __modexPreview: true, token: 'tok-bridge-xyz', type: 'console_error', message: 'TypeError: boom' },
        }),
      );
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://127.0.0.1:45123',
          source: iframe.contentWindow,
          data: {
            __modexPreview: true,
            token: 'tok-bridge-xyz',
            type: 'network_error',
            method: 'GET',
            url: 'http://127.0.0.1:45123/api/fail?secret=xyz',
            statusCode: 500,
          },
        }),
      );
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://127.0.0.1:45123',
          source: iframe.contentWindow,
          data: {
            __modexPreview: true,
            token: 'tok-bridge-xyz',
            type: 'element_picked',
            element: {
              tag: 'button',
              selector: 'button#pay',
              component: 'PayButton',
              source: '/ws/src/Pay.tsx:12',
              textSnippet: 'Pay',
              bounds: { x: 0.1, y: 0.2, w: 0.3, h: 0.1 },
            },
          },
        }),
      );
    });

    expect(screen.getByText('<PayButton />')).toBeTruthy();
    const issuesBtn = screen.getByRole('button', { name: /Issues \(2\)/i });
    fireEvent.click(issuesBtn);
    expect(screen.getByText(/TypeError: boom/)).toBeTruthy();
    expect(screen.getByText(/GET \/api\/fail -> 500/)).toBeTruthy();
    expect(screen.queryByText(/secret=xyz/)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: t.previewSendErrors }));
    await waitFor(() => expect(onSendQuickPrompt).toHaveBeenCalledTimes(1));
    expect(onSendQuickPrompt.mock.calls[0][0]).toContain('TypeError: boom');
  });

  it('draws strokes on PreviewAnnotationOverlay, supports undo/clear, and uploads + sends parts', async () => {
    const origImage = globalThis.Image;
    const origGetContext = HTMLCanvasElement.prototype.getContext;
    const origToBlob = HTMLCanvasElement.prototype.toBlob;

    class MockImage {
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      naturalWidth = 800;
      naturalHeight = 600;
      width = 800;
      height = 600;
      set src(_v: string) {
        queueMicrotask(() => this.onload?.());
      }
    }
    vi.stubGlobal('Image', MockImage as unknown as typeof Image);
    HTMLCanvasElement.prototype.getContext = vi.fn(
      () =>
        ({
          clearRect: vi.fn(),
          drawImage: vi.fn(),
          beginPath: vi.fn(),
          arc: vi.fn(),
          fill: vi.fn(),
          moveTo: vi.fn(),
          lineTo: vi.fn(),
          stroke: vi.fn(),
          lineCap: 'round',
          lineJoin: 'round',
          strokeStyle: '',
          fillStyle: '',
          lineWidth: 1,
        }) as unknown as CanvasRenderingContext2D,
    ) as unknown as typeof HTMLCanvasElement.prototype.getContext;
    HTMLCanvasElement.prototype.toBlob = function (cb: BlobCallback) {
      cb(new Blob([new Uint8Array([137, 80, 78, 71])], { type: 'image/png' }));
    };

    try {
      const uploaded = { path: '/ws/.local/att-ann.png', name: 'preview-annotation.png', kind: 'image' as const };
      const fakeClient = {
        uploadAttachment: vi.fn(async () => uploaded),
      } as unknown as ModexWSClient;
      const onSendAnnotation = vi.fn(async (_parts: InputPart[], _displayText: string, _att: AttachmentItem) => true);

      render(
        <StrictMode>
          <PreviewAnnotationOverlay
            t={t}
            client={fakeClient}
            connected={true}
            workspace="/ws"
            initialImageSrc="data:image/png;base64,iVBORw0KGgo="
            pageUrl="http://127.0.0.1:5173/cart"
            viewport="mobile"
            inspectedElement={null}
            consoleErrors={[{ message: 'Uncaught crash', source: '', line: 0, timestampMs: 1 }]}
            networkErrors={[]}
            onClose={vi.fn()}
            onSendAnnotation={onSendAnnotation}
          />
        </StrictMode>,
      );

      const canvas = screen.getByLabelText('Annotation canvas');
      canvas.getBoundingClientRect = () => ({ left: 0, top: 0, width: 400, height: 300, right: 400, bottom: 300, x: 0, y: 0, toJSON: () => ({}) });

      // Single draw under StrictMode must commit exactly 1 stroke so 1 Undo disables Undo again.
      fireEvent.pointerDown(canvas, { clientX: 40, clientY: 50, pointerId: 1 });
      fireEvent.pointerMove(canvas, { clientX: 120, clientY: 90, pointerId: 1 });
      fireEvent.pointerUp(canvas, { pointerId: 1 });
      const undoBtn = screen.getByRole('button', { name: /Undo/i }) as HTMLButtonElement;
      expect(undoBtn.disabled).toBe(false);
      fireEvent.click(undoBtn);
      expect(undoBtn.disabled).toBe(true);

      // pointerCancel cleans up active stroke without leaving pointer stuck.
      fireEvent.pointerDown(canvas, { clientX: 50, clientY: 60, pointerId: 2 });
      fireEvent.pointerMove(canvas, { clientX: 90, clientY: 110, pointerId: 2 });
      fireEvent.pointerCancel(canvas, { pointerId: 2 });
      expect(undoBtn.disabled).toBe(false);

      fireEvent.pointerDown(canvas, { clientX: 80, clientY: 60, pointerId: 3 });
      fireEvent.pointerMove(canvas, { clientX: 200, clientY: 150, pointerId: 3 });
      fireEvent.pointerUp(canvas, { pointerId: 3 });

      fireEvent.change(screen.getByPlaceholderText(t.previewAnnotateNotePlaceholder), {
        target: { value: 'Fix button overlap' },
      });
      fireEvent.click(screen.getByRole('button', { name: t.previewSendToAgent }));

      await waitFor(() => expect(onSendAnnotation).toHaveBeenCalledTimes(1));
      const [parts, displayText, att] = onSendAnnotation.mock.calls[0];
      expect(att).toEqual(uploaded);
      expect(displayText).toContain('Fix button overlap');
      expect(parts[0]).toEqual({ type: 'text', text: 'Fix button overlap' });
      expect(parts[1]).toMatchObject({
        type: 'annotation',
        path: '/ws/.local/att-ann.png',
        url: 'http://127.0.0.1:5173/cart',
        viewport: 'mobile',
      });
      expect(parts[1].text).toContain('Uncaught crash');
    } finally {
      vi.stubGlobal('Image', origImage);
      HTMLCanvasElement.prototype.getContext = origGetContext;
      HTMLCanvasElement.prototype.toBlob = origToBlob;
    }
  });

  it('guards stale openTargetTunnel races, clears capture timer on disconnect, disconnects removed active target, and routes localhost chat links', async () => {
    vi.useFakeTimers();
    try {
      let resolveSlowA!: (v: PreviewTunnelSession) => void;
      const openPreview = vi
        .fn()
        .mockImplementationOnce(
          () =>
            new Promise<PreviewTunnelSession>((res) => {
              resolveSlowA = res;
            }),
        )
        .mockResolvedValueOnce({
          active: true,
          tunnel_id: 'tun-B',
          host_id: 'local',
          target_host: 'localhost',
          target_port: 3001,
          local_port: 46002,
          origin: 'http://127.0.0.1:46002',
          url: 'http://127.0.0.1:46002/',
          bridge_token: 'tok-B',
        });

      const fakeClient = {
        call: vi.fn(async (method: string) => {
          if (method === 'preview/list') {
            return {
              targets: [
                { id: 'tA', host: 'localhost', port: 3000, label: 'AppA', source: 'registered', listening: true },
                { id: 'tB', host: 'localhost', port: 3001, label: 'AppB', source: 'detected', listening: true },
              ],
            };
          }
          if (method === 'preview/unregister') return { removed: true };
          return {};
        }),
        openPreview,
        closePreview: vi.fn(async () => ({ ok: true })),
      } as unknown as ModexWSClient;

      render(
        <PreviewStudioPane
          t={t}
          open={true}
          client={fakeClient}
          connected={true}
          activeThreadId="th-1"
          workspace="/ws"
          codeUpdatedNonce={0}
          maximized={false}
          onToggleMaximize={vi.fn()}
          onClosePane={vi.fn()}
          onSendAnnotation={vi.fn(async () => true)}
          onSendQuickPrompt={vi.fn(async () => true)}
          onToast={vi.fn()}
        />,
      );

      // Flush preview/list microtasks and click AppA (slow open) then AppB (fast open).
      await act(async () => {
        await Promise.resolve();
      });
      fireEvent.click(screen.getAllByRole('button', { name: t.previewServers })[0]);
      fireEvent.click(screen.getByText('AppA'));
      fireEvent.click(screen.getByText('AppB'));
      await act(async () => {
        await Promise.resolve();
      });
      expect((screen.getByTitle('AppB') as HTMLIFrameElement).src).toBe('http://127.0.0.1:46002/');

      // Stale openA resolving later MUST NOT clobber AppB.
      await act(async () => {
        resolveSlowA({
          active: true,
          tunnel_id: 'tun-A',
          host_id: 'local',
          target_host: 'localhost',
          target_port: 3000,
          local_port: 46001,
          origin: 'http://127.0.0.1:46001',
          url: 'http://127.0.0.1:46001/',
          bridge_token: 'tok-A',
        });
        await Promise.resolve();
      });
      expect(screen.getByTitle('AppB')).toBeTruthy();
      expect(screen.queryByTitle('AppA')).toBeNull();

      // Start Annotate capture, then disconnect before 3s timer -> overlay MUST NOT open afterward.
      fireEvent.click(screen.getByRole('button', { name: t.previewAnnotate }));
      fireEvent.click(screen.getByRole('button', { name: /Disconnect tunnel/i }));
      await act(async () => {
        vi.advanceTimersByTime(3500);
        await Promise.resolve();
      });
      expect(screen.queryByLabelText('Annotation canvas')).toBeNull();

      // Re-open AppA (registered) via fresh openPreview mock and verify removing AppA disconnects active tunnel.
      openPreview.mockResolvedValueOnce({
        active: true,
        tunnel_id: 'tun-A2',
        host_id: 'local',
        target_host: 'localhost',
        target_port: 3000,
        local_port: 46003,
        origin: 'http://127.0.0.1:46003',
        url: 'http://127.0.0.1:46003/',
        bridge_token: 'tok-A2',
      });
      fireEvent.click(screen.getAllByRole('button', { name: t.previewServers })[0]);
      fireEvent.click(screen.getByText('AppA'));
      await act(async () => {
        await Promise.resolve();
      });
      expect(screen.getByTitle('AppA')).toBeTruthy();

      fireEvent.click(screen.getByRole('button', { name: ':3000' }));
      fireEvent.click(screen.getByRole('button', { name: 'Remove AppA' }));
      await act(async () => {
        await Promise.resolve();
      });
      expect(screen.queryByTitle('AppA')).toBeNull();

      // MessageBubble clickable localhost preview link vs external link.
      const onOpenPreviewLink = vi.fn();
      render(
        <MessageBubble
          t={t}
          detail="vibe"
          client={null}
          onPreviewImage={vi.fn()}
          onOpenPreviewLink={onOpenPreviewLink}
          msg={{
            id: 'm-link',
            role: 'assistant',
            text: 'Check [local app](http://localhost:5173/cart?x=1) or [docs](https://example.com)',
            tools: [],
            attachments: [],
            createdAt: 1,
          }}
        />,
      );
      const localAnchor = screen.getByRole('link', { name: 'local app' });
      const extAnchor = screen.getByRole('link', { name: 'docs' });
      expect(extAnchor.getAttribute('target')).toBe('_blank');
      fireEvent.click(localAnchor);
      expect(onOpenPreviewLink).toHaveBeenCalledWith({ host: 'localhost', port: 5173, path: '/cart?x=1' });
    } finally {
      vi.useRealTimers();
    }
  });

  it('validates reference URLs, parses computed styles, frames reference annotations without error leakage', () => {
    expect(normalizeReferenceUrlInput('linear.app/features#hero')).toBe('https://linear.app/features');
    expect(normalizeReferenceUrlInput('https://stripe.com:443/pricing')).toBe('https://stripe.com/pricing');
    for (const bad of [
      '',
      'http://linear.app',
      'file:///etc/passwd',
      'javascript:alert(1)',
      'https://localhost/',
      'https://127.0.0.1/',
      'https://169.254.169.254/',
      'https://10.0.0.5/',
      'https://printer.local/',
      'https://intranet/',
      'https://linear.app:8443/',
      'https://user:pass@linear.app/',
      'https://[::1]/',
      'https://2130706433/',
    ]) {
      expect(normalizeReferenceUrlInput(bad), `expected reject ${bad}`).toBeNull();
    }

    const parsed = parseInspectedElementPayload({
      tag: 'button',
      selector: 'button.cta-primary',
      textSnippet: 'Get started',
      isReference: true,
      bounds: { x: 0.1, y: 0.2, w: 0.3, h: 0.1 },
      styles: {
        widthPx: 148,
        heightPx: 40,
        backgroundColor: '#5E6AD2',
        color: '#FFFFFF',
        fontFamily: 'Inter, sans-serif',
        fontSize: '14px',
        fontWeight: '600',
        borderRadius: '8px',
        padding: '8px 16px',
      },
    });
    expect(parsed?.isReference).toBe(true);
    expect(parsed?.styles?.backgroundColor).toBe('#5E6AD2');

    const parts = buildPreviewAnnotationParts({
      uploadedPath: '/ws/.local/ref-1.png',
      pageUrl: 'https://linear.app/features',
      viewport: 'desktop',
      bounds: parsed!.bounds,
      comment: 'Match this pill button feel',
      consoleErrors: ['SHOULD NOT LEAK'],
      networkErrors: ['GET /api/x -> 500 SHOULD NOT LEAK'],
      inspectedElement: parsed,
      mode: 'reference',
    });
    const ann = parts.find((p) => p.type === 'annotation')!;
    expect(ann.kind).toBe('reference');
    expect(ann.text).toContain('External UI design reference');
    expect(ann.text).toContain('Computed styles:');
    expect(ann.text).toContain('148x40px');
    expect(ann.text).toContain('#5E6AD2');
    expect(ann.text).not.toContain('SHOULD NOT LEAK');
  });

  it('switches to Reference Mode, opens proxied site, inspects styles, sends reference annotation, and preserves Live tunnel', async () => {
    const liveTunnel: PreviewTunnelSession = {
      active: true,
      tunnel_id: 'tun-live-1',
      host_id: 'local',
      target_host: 'localhost',
      target_port: 5173,
      local_port: 47001,
      origin: 'http://127.0.0.1:47001',
      url: 'http://127.0.0.1:47001/',
      bridge_token: 'tok-live',
    };
    const refSession: PreviewReferenceSession = {
      active: true,
      session_id: 'ref-sess-1',
      target_url: 'https://linear.app/',
      target_origin: 'https://linear.app',
      local_port: 47002,
      origin: 'http://127.0.0.1:47002',
      url: 'http://127.0.0.1:47002/',
      bridge_token: 'tok-ref',
    };
    const openReferencePreview = vi.fn(async () => refSession);
    const closePreview = vi.fn(async () => ({ ok: true }));
    const uploadAttachment = vi.fn(async () => ({
      path: '/ws/.local/ref-shot.png',
      name: 'preview-annotation.png',
      kind: 'image' as const,
    }));
    const onSendAnnotation = vi.fn(async (_parts: InputPart[], _displayText: string, _att: AttachmentItem) => true);

    const fakeClient = {
      call: vi.fn(async (method: string) => {
        if (method === 'preview/list') {
          return {
            targets: [
              {
                id: 'p1',
                url: 'http://127.0.0.1:5173',
                host: '127.0.0.1',
                port: 5173,
                label: 'MyApp',
                source: 'registered',
                listening: true,
                workspace_match: true,
                process: 'vite',
              },
            ],
          };
        }
        return {};
      }),
      openPreview: vi.fn(async () => liveTunnel),
      closePreview,
      openReferencePreview,
      closeReferencePreview: vi.fn(async () => ({ ok: true })),
      uploadAttachment,
    } as unknown as ModexWSClient;

    render(
      <PreviewStudioPane
        t={t}
        open={true}
        client={fakeClient}
        connected={true}
        activeThreadId="th-ref"
        workspace="/ws"
        codeUpdatedNonce={0}
        maximized={false}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
        onSendAnnotation={onSendAnnotation}
        onSendQuickPrompt={vi.fn(async () => true)}
        onToast={vi.fn()}
      />,
    );

    // Connect Live App first.
    fireEvent.click(screen.getAllByRole('button', { name: t.previewServers })[0]);
    await waitFor(() => expect(screen.getByText('MyApp')).toBeTruthy());
    fireEvent.click(screen.getByText('MyApp'));
    await waitFor(() => expect(screen.getByTitle('MyApp')).toBeTruthy());

    // Switch to Reference Mode without closing Live tunnel.
    fireEvent.click(screen.getByRole('button', { name: t.previewModeReference }));
    expect(closePreview).not.toHaveBeenCalled();

    const urlInput = screen.getByLabelText('Open reference website URL');
    fireEvent.change(urlInput, { target: { value: 'linear.app' } });
    fireEvent.click(screen.getAllByRole('button', { name: t.previewRefOpen })[1]);
    await waitFor(() => expect(openReferencePreview).toHaveBeenCalledWith({ url: 'https://linear.app/' }));
    const refFrame = await screen.findByTitle('linear.app') as HTMLIFrameElement;
    expect(refFrame.getAttribute('sandbox')).toBe('allow-scripts');

    // Emit authenticated element_picked with computed styles from opaque null origin.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'null',
          source: refFrame.contentWindow,
          data: {
            __modexPreview: true,
            mode: 'reference',
            token: refSession.bridge_token,
            type: 'element_picked',
            element: {
              tag: 'button',
              selector: 'button.hero-cta',
              textSnippet: 'Start building',
              isReference: true,
              bounds: { x: 0.2, y: 0.3, w: 0.2, h: 0.08 },
              styles: { widthPx: 140, heightPx: 38, backgroundColor: '#5E6AD2', color: '#FFFFFF', fontSize: '14px' },
            },
          },
        }),
      );
    });
    await waitFor(() => expect(screen.getByText(/140x38px/)).toBeTruthy());
    expect(screen.getByText(/#5E6AD2/)).toBeTruthy();

    // open_reference_url from iframe MUST require explicit confirmation instead of auto-opening.
    openReferencePreview.mockClear();
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'null',
          source: refFrame.contentWindow,
          data: {
            __modexPreview: true,
            mode: 'reference',
            token: refSession.bridge_token,
            type: 'open_reference_url',
            url: 'https://vercel.com/',
          },
        }),
      );
    });
    expect(openReferencePreview).not.toHaveBeenCalled();
    const banner = await screen.findByRole('alert');
    expect(banner.textContent).toContain('vercel.com');

    // Switch back to Live App and confirm Live tunnel state is still present!
    fireEvent.click(screen.getByRole('button', { name: t.previewModeLive }));
    expect(screen.getByTitle('MyApp')).toBeTruthy();
    expect(closePreview).not.toHaveBeenCalled();
  });

  it('prevents duplicate preview panes across splitter toggles, honors requestedMode, and guards Ask agent double-clicks', async () => {
    let resolvePrompt!: (ok: boolean) => void;
    const onSendQuickPrompt = vi.fn(() => new Promise<boolean>((res) => { resolvePrompt = res; }));
    const onToast = vi.fn();
    const fakeClient = {
      call: vi.fn(async () => ({ targets: [] })),
      openPreview: vi.fn(),
      closePreview: vi.fn(async () => ({ ok: true })),
    } as unknown as ModexWSClient;

    const renderShell = (open: boolean, maximized: boolean, inspectorOpen: boolean, requestedMode?: { mode: 'live' | 'reference'; nonce: number } | null) => (
      <div>
        <main className="mx-main-col" />
        {open && !maximized && <div className="mx-preview-splitter" />}
        <PreviewStudioPane
          key="preview:local"
          t={t}
          open={open}
          client={fakeClient}
          connected={true}
          activeThreadId="th-dup"
          workspace="/ws"
          codeUpdatedNonce={0}
          maximized={maximized}
          requestedMode={requestedMode}
          onToggleMaximize={vi.fn()}
          onClosePane={vi.fn()}
          onSendAnnotation={vi.fn(async () => true)}
          onSendQuickPrompt={onSendQuickPrompt}
          onToast={onToast}
        />
        {inspectorOpen && <aside key="inspector:local" className="mx-inspector" />}
      </div>
    );

    const { container, rerender } = render(renderShell(false, false, true));
    for (let i = 0; i < 5; i++) {
      rerender(renderShell(true, false, true));
      expect(container.querySelectorAll('.mx-preview-pane').length).toBe(1);
      rerender(renderShell(true, true, true));
      expect(container.querySelectorAll('.mx-preview-pane').length).toBe(1);
      rerender(renderShell(false, false, true));
      expect(container.querySelectorAll('.mx-preview-pane').length).toBe(1);
    }

    // Re-open and test in-flight Ask agent double-click guard + toast feedback.
    rerender(renderShell(true, false, true));
    const askBtn = screen.getByRole('button', { name: t.previewAskAgentStart }) as HTMLButtonElement;
    fireEvent.click(askBtn);
    expect(askBtn.disabled).toBe(true);
    fireEvent.click(askBtn);
    expect(onSendQuickPrompt).toHaveBeenCalledTimes(1);
    await act(async () => {
      resolvePrompt(true);
      await Promise.resolve();
    });
    expect(onToast).toHaveBeenCalledWith(t.previewAskAgentSent);
    expect(askBtn.disabled).toBe(false);

    // requestedMode switches PreviewStudioPane straight to Reference Mode.
    rerender(renderShell(true, false, true, { mode: 'reference', nonce: 1 }));
    expect(screen.getByLabelText('Open reference website URL')).toBeTruthy();
  });

  it('unmounts iframe when preview pane closes and remounts it when reopened', async () => {
    const t = stringsFor('en');
    const tunnelSession = {
      tunnel_id: 'tun-unmount',
      target_port: 5173,
      local_port: 41234,
      origin: 'http://127.0.0.1:41234',
      url: 'http://127.0.0.1:41234/',
      bridge_token: 'tok-unmount',
    };
    const fakeClient = {
      call: vi.fn(async (method: string, params?: Record<string, unknown>) => {
        if (method === 'preview/list') return { targets: [] };
        if (method === 'preview/register') {
          return {
            target: {
              id: 'prev_unmount_1',
              url: `http://127.0.0.1:${params?.port ?? 5173}`,
              host: '127.0.0.1',
              port: Number(params?.port ?? 5173),
              label: String(params?.label ?? 'UnmountApp'),
              source: 'registered',
              listening: true,
              workspace_match: true,
              process: 'vite',
            },
          };
        }
        if (method === 'preview/unregister') return { removed: true };
        return {};
      }),
      openPreview: vi.fn(async () => tunnelSession),
      closePreview: vi.fn(async () => ({ ok: true })),
    } as unknown as ModexWSClient;

    const renderPane = (open: boolean) => (
      <PreviewStudioPane
        t={t}
        lang="en"
        open={open}
        client={fakeClient}
        connected
        activeThreadId="th-1"
        workspace="/repo"
        codeUpdatedNonce={0}
        maximized={false}
        closeSignal={0}
        onToggleMaximize={vi.fn()}
        onClosePane={vi.fn()}
        onSendAnnotation={vi.fn().mockResolvedValue(true)}
        onSendQuickPrompt={vi.fn().mockResolvedValue(true)}
        onToast={vi.fn()}
      />
    );

    const { container, rerender } = render(renderPane(true));
    await act(async () => {
      fireEvent.click(screen.getAllByRole('button', { name: t.previewServers })[0]);
      await Promise.resolve();
    });
    await waitFor(() => expect(screen.getByPlaceholderText(t.previewPortPlaceholder)).toBeTruthy());
    fireEvent.change(screen.getByPlaceholderText(t.previewPortPlaceholder), { target: { value: '5173' } });
    fireEvent.change(screen.getByPlaceholderText(t.previewLabelPlaceholder), { target: { value: 'UnmountApp' } });
    fireEvent.click(screen.getByRole('button', { name: t.previewConnect }));

    await waitFor(() => expect(fakeClient.openPreview as ReturnType<typeof vi.fn>).toHaveBeenCalled());
    const iframe = container.querySelector('.mx-preview-iframe') as HTMLIFrameElement | null;
    expect(iframe).not.toBeNull();
    const firstSrc = iframe!.getAttribute('src');
    expect(firstSrc).toBe('http://127.0.0.1:41234/');

    rerender(renderPane(false));
    expect(container.querySelector('.mx-preview-iframe')).toBeNull();

    rerender(renderPane(true));
    await waitFor(() => {
      const remounted = container.querySelector('.mx-preview-iframe') as HTMLIFrameElement | null;
      expect(remounted).not.toBeNull();
      expect(remounted?.getAttribute('src')).toBe(firstSrc);
    });
  });
});
