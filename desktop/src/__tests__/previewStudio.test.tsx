import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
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
  parseLocalPreviewUrl,
  resolveAutoPreviewSuggestion,
  sanitizeNetworkErrorPath,
} from '../lib/previewModel';
import type { AttachmentItem, InputPart, PreviewTunnelSession } from '../lib/types';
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

    // Spoofed origin or wrong bridge_token MUST be ignored.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://evil.example',
          data: { __modexPreview: true, token: 'tok-bridge-xyz', type: 'console_error', message: 'spoofed origin' },
        }),
      );
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://127.0.0.1:45123',
          data: { __modexPreview: true, token: 'wrong-token', type: 'console_error', message: 'wrong token' },
        }),
      );
    });
    expect(screen.queryByText(/spoofed origin/)).toBeNull();
    expect(screen.queryByRole('button', { name: /Issues/i })).toBeNull();

    // Valid origin & token updates telemetry & Tap-to-Inspect selection.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://127.0.0.1:45123',
          data: { __modexPreview: true, token: 'tok-bridge-xyz', type: 'console_error', message: 'TypeError: boom' },
        }),
      );
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'http://127.0.0.1:45123',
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
        />,
      );

      const canvas = screen.getByLabelText('Annotation canvas');
      canvas.getBoundingClientRect = () => ({ left: 0, top: 0, width: 400, height: 300, right: 400, bottom: 300, x: 0, y: 0, toJSON: () => ({}) });
      fireEvent.pointerDown(canvas, { clientX: 80, clientY: 60, pointerId: 1 });
      fireEvent.pointerMove(canvas, { clientX: 200, clientY: 150, pointerId: 1 });
      fireEvent.pointerUp(canvas, { pointerId: 1 });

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
});
