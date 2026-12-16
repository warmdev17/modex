import type { AttachmentItem, BridgeConfig } from './types';

export interface HubStatusMsg {
  connected: boolean;
  reconnecting?: boolean;
  error?: string;
  instance?: string;
  instance_changed?: boolean;
  ready?: Record<string, unknown>;
  workspace?: string;
  hostname?: string;
  version?: string;
}

export interface HubEventMsg {
  seq: number;
  snapshot?: boolean;
  ephemeral?: boolean;
  event: string;
  params: Record<string, unknown>;
}

type StatusListener = (status: HubStatusMsg) => void;
type EventListener = (ev: HubEventMsg) => void;

interface PendingRPC {
  resolve: (value: unknown) => void;
  reject: (err: Error) => void;
  timer: number;
}

export class ModexWSClient {
  private cfg: BridgeConfig;
  private ws: WebSocket | null = null;
  private nextId = 1;
  private pending = new Map<number, PendingRPC>();
  private statusListeners = new Set<StatusListener>();
  private eventListeners = new Set<EventListener>();
  private closed = false;
  private backoffMs = 500;
  private reconnectTimer: number | null = null;
  private authed = false;
  private lastHubStatus: HubStatusMsg = { connected: false, reconnecting: true };

  constructor(cfg: BridgeConfig) {
    this.cfg = cfg;
  }

  get config(): BridgeConfig {
    return this.cfg;
  }

  get hubStatus(): HubStatusMsg {
    return this.lastHubStatus;
  }

  updateConfig(nextCfg: BridgeConfig): void {
    this.cfg = nextCfg;
    this.reconnectNow();
  }

  onStatus(fn: StatusListener): () => void {
    this.statusListeners.add(fn);
    return () => this.statusListeners.delete(fn);
  }

  onEvent(fn: EventListener): () => void {
    this.eventListeners.add(fn);
    return () => this.eventListeners.delete(fn);
  }

  connect(): void {
    if (this.closed || this.ws) return;
    const sock = new WebSocket(this.cfg.ws_url);
    this.ws = sock;
    this.authed = false;

    sock.onopen = () => {
      if (this.ws !== sock) return;
      sock.send(JSON.stringify({ type: 'auth', token: this.cfg.token }));
    };

    sock.onmessage = (msgEv) => {
      if (this.ws !== sock || typeof msgEv.data !== 'string') return;
      let frame: Record<string, unknown>;
      try {
        frame = JSON.parse(msgEv.data) as Record<string, unknown>;
      } catch {
        return;
      }
      const typ = String(frame.type ?? '');
      if (typ === 'auth_ok') {
        this.authed = true;
        this.backoffMs = 500;
        this.emitStatus({
          connected: Boolean(frame.connected),
          reconnecting: !frame.connected,
          error: typeof frame.hub_error === 'string' ? frame.hub_error : undefined,
          ready: (frame.ready as Record<string, unknown>) ?? undefined,
          workspace: typeof frame.workspace === 'string' ? frame.workspace : undefined,
          hostname: typeof frame.hostname === 'string' ? frame.hostname : undefined,
          version: typeof frame.version === 'string' ? frame.version : undefined,
        });
        return;
      }
      if (typ === 'hub_status') {
        this.emitStatus({
          connected: Boolean(frame.connected),
          reconnecting: Boolean(frame.reconnecting),
          error: typeof frame.error === 'string' ? frame.error : undefined,
          instance: typeof frame.instance === 'string' ? frame.instance : undefined,
          instance_changed: Boolean(frame.instance_changed),
          ready: (frame.ready as Record<string, unknown>) ?? undefined,
        });
        return;
      }
      if (typ === 'rpc_res') {
        const id = Number(frame.id);
        const item = this.pending.get(id);
        if (item) {
          this.pending.delete(id);
          window.clearTimeout(item.timer);
          item.resolve(frame.result);
        }
        return;
      }
      if (typ === 'rpc_err') {
        const id = Number(frame.id);
        const item = this.pending.get(id);
        if (item) {
          this.pending.delete(id);
          window.clearTimeout(item.timer);
          item.reject(new Error(String(frame.error ?? 'Request failed')));
        }
        return;
      }
      if (typ === 'event') {
        const ev: HubEventMsg = {
          seq: Number(frame.seq ?? 0),
          snapshot: Boolean(frame.snapshot),
          ephemeral: Boolean(frame.ephemeral),
          event: String(frame.event ?? ''),
          params: (frame.params && typeof frame.params === 'object' ? frame.params : {}) as Record<string, unknown>,
        };
        for (const listener of this.eventListeners) {
          listener(ev);
        }
      }
    };

    sock.onerror = () => {
      // Handled in onclose
    };

    sock.onclose = () => {
      if (this.ws !== sock) return;
      this.ws = null;
      this.authed = false;
      this.rejectAllPending('Bridge connection closed');
      if (!this.closed) {
        this.emitStatus({
          connected: false,
          reconnecting: true,
          error: 'WebSocket connection interrupted; reconnecting…',
        });
        const delay = this.backoffMs;
        this.backoffMs = Math.min(3000, this.backoffMs * 2);
        if (this.reconnectTimer !== null) window.clearTimeout(this.reconnectTimer);
        this.reconnectTimer = window.setTimeout(() => {
          this.reconnectTimer = null;
          this.connect();
        }, delay);
      }
    };
  }

  reconnectNow(): void {
    if (this.reconnectTimer !== null) {
      window.clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.backoffMs = 500;
    if (this.ws) {
      const old = this.ws;
      this.ws = null;
      old.onopen = null;
      old.onmessage = null;
      old.onerror = null;
      old.onclose = null;
      try {
        old.close();
      } catch {
        // Ignore
      }
    }
    this.authed = false;
    this.rejectAllPending('Reconnecting to bridge');
    this.connect();
  }

  close(): void {
    this.closed = true;
    if (this.reconnectTimer !== null) {
      window.clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.rejectAllPending('Client closed');
    if (this.ws) {
      const old = this.ws;
      this.ws = null;
      old.onopen = null;
      old.onmessage = null;
      old.onerror = null;
      old.onclose = null;
      try {
        old.close();
      } catch {
        // Ignore
      }
    }
  }

  call<T = Record<string, unknown>>(method: string, params: Record<string, unknown> = {}, timeoutMs = 45000): Promise<T> {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN || !this.authed) {
      return Promise.reject(new Error('Not connected to Modex bridge'));
    }
    const id = this.nextId++;
    return new Promise<T>((resolve, reject) => {
      const timer = window.setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`${method} timed out`));
      }, timeoutMs);
      this.pending.set(id, {
        resolve: resolve as (v: unknown) => void,
        reject,
        timer,
      });
      this.ws!.send(JSON.stringify({ type: 'rpc', id, method, params }));
    });
  }

  async uploadAttachment(file: File): Promise<AttachmentItem> {
    const fd = new FormData();
    fd.append('file', file, file.name || 'attachment');
    const resp = await fetch(`${this.cfg.url}/api/attachments`, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${this.cfg.token}`,
      },
      body: fd,
    });
    if (!resp.ok) {
      const text = await resp.text().catch(() => '');
      throw new Error(text.trim() || `Upload failed (${resp.status})`);
    }
    const data = (await resp.json()) as { path: string; name: string; kind: 'image' | 'file'; size?: number };
    return {
      path: data.path,
      name: data.name,
      kind: data.kind,
      size: data.size,
    };
  }

  async fetchAttachmentObjectUrl(path: string, signal?: AbortSignal): Promise<string> {
    const resp = await fetch(`${this.cfg.url}/api/attachment-preview?path=${encodeURIComponent(path)}`, {
      headers: {
        Authorization: `Bearer ${this.cfg.token}`,
      },
      signal,
    });
    if (!resp.ok) {
      throw new Error(`Preview failed (${resp.status})`);
    }
    const blob = await resp.blob();
    return URL.createObjectURL(blob);
  }

  private emitStatus(status: HubStatusMsg): void {
    this.lastHubStatus = {
      ...this.lastHubStatus,
      ...status,
      instance_changed: Boolean(status.instance_changed),
    };
    for (const listener of this.statusListeners) {
      listener(this.lastHubStatus);
    }
  }

  private rejectAllPending(reason: string): void {
    for (const [id, item] of this.pending.entries()) {
      window.clearTimeout(item.timer);
      item.reject(new Error(reason));
      this.pending.delete(id);
    }
  }
}
