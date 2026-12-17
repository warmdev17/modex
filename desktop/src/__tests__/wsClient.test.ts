import { afterEach, describe, expect, it, vi } from 'vitest';
import { ModexWSClient, type HubStatusMsg } from '../lib/wsClient';
import { resolveBridgeConfig } from '../lib/bridgeConfig';

class FakeWebSocket {
  static OPEN = 1;
  static instances: FakeWebSocket[] = [];
  readyState = 1;
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onerror: (() => void) | null = null;
  onclose: (() => void) | null = null;
  closed = false;

  constructor(public readonly url: string) {
    FakeWebSocket.instances.push(this);
  }

  send(data: string) {
    this.sent.push(data);
  }

  close() {
    this.closed = true;
    const fn = this.onclose;
    if (fn) {
      queueMicrotask(() => fn());
    }
  }
}

describe('ModexWSClient & BridgeConfig', () => {
  const origWS = globalThis.WebSocket;

  afterEach(() => {
    FakeWebSocket.instances = [];
    globalThis.WebSocket = origWS;
    window.history.replaceState(null, '', '/');
    sessionStorage.clear();
  });

  it('extracts #token from URL hash, clears hash via replaceState, and persists to sessionStorage', async () => {
    window.history.replaceState(null, '', '/#token=tok-secret-123');
    const cfg = await resolveBridgeConfig();
    expect(cfg.token).toBe('tok-secret-123');
    expect(window.location.hash).toBe('');

    const cached = await resolveBridgeConfig();
    expect(cached.token).toBe('tok-secret-123');
  });

  it('ignores stale socket onclose after reconnectNow and does not leak sticky instance_changed', async () => {
    globalThis.WebSocket = FakeWebSocket as unknown as typeof WebSocket;

    const statuses: HubStatusMsg[] = [];
    const client = new ModexWSClient({
      url: 'http://127.0.0.1:1234',
      ws_url: 'ws://127.0.0.1:1234/api/ws',
      token: 'secret-tok',
    });
    client.onStatus((s) => statuses.push({ ...s }));
    client.connect();

    const sock1 = FakeWebSocket.instances[0];
    sock1.onopen?.();
    expect(JSON.parse(sock1.sent[0])).toEqual({ type: 'auth', token: 'secret-tok' });

    sock1.onmessage?.({ data: JSON.stringify({ type: 'auth_ok', connected: true, instance: 'i1' }) });
    sock1.onmessage?.({ data: JSON.stringify({ type: 'hub_status', connected: true, instance: 'i2', instance_changed: true }) });
    expect(statuses[statuses.length - 1].instance_changed).toBe(true);

    const savedOnClose = sock1.onclose;
    client.reconnectNow();
    const sock2 = FakeWebSocket.instances[1];
    sock2.onopen?.();
    sock2.onmessage?.({ data: JSON.stringify({ type: 'auth_ok', connected: true, instance: 'i2' }) });

    // Stale async onclose firing late must NOT clobber sock2 auth or status.
    savedOnClose?.();
    await Promise.resolve();

    expect(statuses[statuses.length - 1].connected).toBe(true);
    expect(statuses[statuses.length - 1].instance_changed).toBe(false);

    const rpcPromise = client.call('status', {});
    const rpcReq = JSON.parse(sock2.sent[1]);
    expect(rpcReq.method).toBe('status');
    sock2.onmessage?.({ data: JSON.stringify({ type: 'rpc_res', id: rpcReq.id, result: { ok: true } }) });
    await expect(rpcPromise).resolves.toEqual({ ok: true });

    client.close();
    vi.restoreAllMocks();
  });
});
