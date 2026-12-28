import type {
  AttachmentItem,
  BridgeConfig,
  ClientConfigBundle,
  ClientConfigPatch,
  CloudAuthProviders,
  CloudHostLinkResponse,
  CloudLoginStatusResponse,
  CloudStatusResponse,
  DesktopUpdateCheck,
  DesktopUpdateDownloadResult,
  EditorChoice,
  FilePreviewMeta,
  HostListResponse,
  HostProfile,
  HostSaveInput,
  HostTestResult,
  LocalHostLogsResponse,
  PairSessionStatus,
  ParsedPairURI,
  PreviewTunnelSession,
  PromptSnippet,
  RelayDiscoveredHost,
  SnippetsResponse,
} from './types';
import type { NotificationClickPayload } from './notifications';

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
  host_id?: string;
  host_name?: string;
  host_transport?: string;
  local_host_available?: boolean;
  local_host_starting?: boolean;
  local_host_error?: string;
}

export interface LocalHostStatus {
  available: boolean;
  binary_kind?: string;
  binary_path?: string;
  running?: boolean;
  pid?: number;
  instance?: string;
  workspace?: string;
  state_dir?: string;
  starting: boolean;
  stopping?: boolean;
  auto_attempted?: boolean;
  last_error?: string;
}

export interface HostSwitchedMsg {
  host_id: string;
  host_name: string;
  host_transport: string;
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
type HostSwitchedListener = (msg: HostSwitchedMsg) => void;
type NotificationClickListener = (payload: NotificationClickPayload) => void;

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
  private hostSwitchedListeners = new Set<HostSwitchedListener>();
  private notificationClickListeners = new Set<NotificationClickListener>();
  private closed = false;
  private backoffMs = 500;
  private reconnectTimer: number | null = null;
  private authed = false;
  private lastHubStatus: HubStatusMsg = { connected: false, reconnecting: true };
  private uploadedImageBlobs = new Map<string, Blob>();
  private uploadedImageBlobBytes = 0;
  private static readonly MAX_UPLOADED_IMAGE_CACHE_ITEMS = 16;
  private static readonly MAX_UPLOADED_IMAGE_CACHE_BYTES = 24 * 1024 * 1024;
  private static readonly MAX_UPLOADED_IMAGE_SINGLE_BYTES = 10 * 1024 * 1024;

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

  onHostSwitched(fn: HostSwitchedListener): () => void {
    this.hostSwitchedListeners.add(fn);
    return () => this.hostSwitchedListeners.delete(fn);
  }

  onNotificationClick(fn: NotificationClickListener): () => void {
    this.notificationClickListeners.add(fn);
    return () => this.notificationClickListeners.delete(fn);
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
          host_id: typeof frame.host_id === 'string' ? frame.host_id : undefined,
          host_name: typeof frame.host_name === 'string' ? frame.host_name : undefined,
          host_transport: typeof frame.host_transport === 'string' ? frame.host_transport : undefined,
          local_host_available: typeof frame.local_host_available === 'boolean' ? frame.local_host_available : undefined,
          local_host_starting: typeof frame.local_host_starting === 'boolean' ? frame.local_host_starting : undefined,
          local_host_error: typeof frame.local_host_error === 'string' ? frame.local_host_error : undefined,
        });
        return;
      }
      if (typ === 'host_switched') {
        const msg: HostSwitchedMsg = {
          host_id: typeof frame.host_id === 'string' ? frame.host_id : 'local',
          host_name: typeof frame.host_name === 'string' ? frame.host_name : 'This computer',
          host_transport: typeof frame.host_transport === 'string' ? frame.host_transport : 'local',
        };
        for (const listener of this.hostSwitchedListeners) {
          listener(msg);
        }
        return;
      }
      if (typ === 'notification_click') {
        const payload: NotificationClickPayload = {
          thread_id: typeof frame.thread_id === 'string' ? frame.thread_id : '',
          orch_run_id: typeof frame.orch_run_id === 'string' ? frame.orch_run_id : '',
          host_id: typeof frame.host_id === 'string' ? frame.host_id : '',
          decision_id: typeof frame.decision_id === 'string' ? frame.decision_id : '',
        };
        for (const listener of this.notificationClickListeners) {
          listener(payload);
        }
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
          host_id: typeof frame.host_id === 'string' ? frame.host_id : undefined,
          host_name: typeof frame.host_name === 'string' ? frame.host_name : undefined,
          host_transport: typeof frame.host_transport === 'string' ? frame.host_transport : undefined,
          local_host_available: typeof frame.local_host_available === 'boolean' ? frame.local_host_available : undefined,
          local_host_starting: typeof frame.local_host_starting === 'boolean' ? frame.local_host_starting : undefined,
          local_host_error: typeof frame.local_host_error === 'string' ? frame.local_host_error : undefined,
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
    this.uploadedImageBlobs.clear();
    this.uploadedImageBlobBytes = 0;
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

  private rememberUploadedImageBlob(path: string, blob: Blob): void {
    if (!path || blob.size <= 0 || blob.size > ModexWSClient.MAX_UPLOADED_IMAGE_SINGLE_BYTES) return;
    const prev = this.uploadedImageBlobs.get(path);
    if (prev) {
      this.uploadedImageBlobBytes -= prev.size;
      this.uploadedImageBlobs.delete(path);
    }
    this.uploadedImageBlobs.set(path, blob);
    this.uploadedImageBlobBytes += blob.size;
    while (
      this.uploadedImageBlobs.size > ModexWSClient.MAX_UPLOADED_IMAGE_CACHE_ITEMS ||
      this.uploadedImageBlobBytes > ModexWSClient.MAX_UPLOADED_IMAGE_CACHE_BYTES
    ) {
      const oldestKey = this.uploadedImageBlobs.keys().next().value as string | undefined;
      if (!oldestKey) break;
      const oldest = this.uploadedImageBlobs.get(oldestKey);
      this.uploadedImageBlobs.delete(oldestKey);
      if (oldest) this.uploadedImageBlobBytes -= oldest.size;
    }
  }

  async uploadAttachment(file: File, signal?: AbortSignal): Promise<AttachmentItem> {
    const fd = new FormData();
    fd.append('file', file, file.name || 'attachment');
    const resp = await fetch(`${this.cfg.url}/api/attachments`, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${this.cfg.token}`,
      },
      body: fd,
      signal,
    });
    if (!resp.ok) {
      const text = await resp.text().catch(() => '');
      throw new Error(text.trim() || `Upload failed (${resp.status})`);
    }
    const data = (await resp.json()) as { path: string; name: string; kind: 'image' | 'file'; size?: number };
    if (data.kind === 'image') {
      this.rememberUploadedImageBlob(data.path, file);
    }
    return {
      path: data.path,
      name: data.name,
      kind: data.kind,
      size: data.size,
    };
  }

  async fetchAttachmentObjectUrl(path: string, signal?: AbortSignal): Promise<string> {
    const cached = this.uploadedImageBlobs.get(path);
    if (cached) {
      this.uploadedImageBlobs.delete(path);
      this.uploadedImageBlobs.set(path, cached);
      return URL.createObjectURL(cached);
    }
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

  async fetchWorkspaceFile(workspace: string, path: string, signal?: AbortSignal): Promise<FilePreviewMeta> {
    const qs = `workspace=${encodeURIComponent(workspace)}&path=${encodeURIComponent(path)}`;
    return this.apiJson<FilePreviewMeta>(`/api/workspace/file?${qs}`, { signal });
  }

  openInEditor(workspace: string, path: string, editor?: EditorChoice): Promise<{ ok: boolean; editor: string; path: string }> {
    return this.apiJson<{ ok: boolean; editor: string; path: string }>('/api/workspace/open-editor', {
      method: 'POST',
      body: JSON.stringify({ workspace, path, editor }),
    });
  }

  async fetchAttachmentFileMeta(path: string, signal?: AbortSignal): Promise<FilePreviewMeta> {
    return this.apiJson<FilePreviewMeta>(`/api/attachment-file?path=${encodeURIComponent(path)}`, { signal });
  }

  async createMediaTicket(
    req: { source: 'workspace' | 'attachment'; workspace?: string; path: string },
    signal?: AbortSignal,
  ): Promise<{ ticket: string; url: string; mime: string; kind: 'image' | 'video'; size: number }> {
    const data = await this.apiJson<{ ticket: string; url: string; mime: string; kind: 'image' | 'video'; size: number }>(
      '/api/media-ticket',
      {
        method: 'POST',
        body: JSON.stringify(req),
        signal,
      },
    );
    if (!data.url || !data.url.startsWith('/api/media/')) {
      throw new Error('Invalid media ticket URL returned by bridge');
    }
    return { ...data, url: `${this.cfg.url}${data.url}` };
  }

  private async apiJson<T>(apiPath: string, init: RequestInit = {}): Promise<T> {
    const headers = new Headers(init.headers);
    headers.set('Authorization', `Bearer ${this.cfg.token}`);
    if (init.body && !headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json');
    }
    const resp = await fetch(`${this.cfg.url}${apiPath}`, { ...init, headers });
    const text = await resp.text();
    let parsed: Record<string, unknown> | null = null;
    try {
      parsed = text ? (JSON.parse(text) as Record<string, unknown>) : null;
    } catch {
      parsed = null;
    }
    if (!resp.ok) {
      const msg = parsed && typeof parsed.error === 'string' ? parsed.error : text.trim() || `Request failed (${resp.status})`;
      throw new Error(msg);
    }
    return (parsed ?? {}) as T;
  }

  listHosts(): Promise<HostListResponse> {
    return this.apiJson<HostListResponse>('/api/hosts');
  }

  saveHost(input: HostSaveInput): Promise<{ host: HostProfile; active_host_id: string }> {
    return this.apiJson<{ host: HostProfile; active_host_id: string }>('/api/hosts', {
      method: 'POST',
      body: JSON.stringify(input),
    });
  }

  deleteHost(id: string): Promise<{ ok: boolean; active_host_id: string }> {
    return this.apiJson<{ ok: boolean; active_host_id: string }>(`/api/hosts/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  connectHost(id: string): Promise<{ ok: boolean; host_id: string; host_name: string; host_transport: string }> {
    return this.apiJson<{ ok: boolean; host_id: string; host_name: string; host_transport: string }>(
      `/api/hosts/${encodeURIComponent(id)}/connect`,
      { method: 'POST' },
    );
  }

  testHost(id: string): Promise<HostTestResult> {
    return this.apiJson<HostTestResult>(`/api/hosts/${encodeURIComponent(id)}/test`, {
      method: 'POST',
    });
  }

  async parsePairUri(uri: string): Promise<ParsedPairURI> {
    const res = await this.apiJson<{ parsed: ParsedPairURI }>('/api/hosts/parse-pair', {
      method: 'POST',
      body: JSON.stringify({ uri }),
    });
    return res.parsed;
  }

  async discoverRelayHosts(req: {
    host_id?: string;
    relay_url: string;
    relay_tls_pin?: string;
    relay_token?: string;
  }): Promise<RelayDiscoveredHost[]> {
    const res = await this.apiJson<{ hosts: RelayDiscoveredHost[] }>('/api/hosts/discover-relay', {
      method: 'POST',
      body: JSON.stringify(req),
    });
    return Array.isArray(res.hosts) ? res.hosts : [];
  }

  getLocalHostStatus(): Promise<LocalHostStatus> {
    return this.apiJson<LocalHostStatus>('/api/local-host/status');
  }

  startLocalHost(): Promise<{ started: boolean; status: LocalHostStatus }> {
    return this.apiJson<{ started: boolean; status: LocalHostStatus }>('/api/local-host/start', {
      method: 'POST',
    });
  }

  stopLocalHost(): Promise<{ stopped: boolean; status: LocalHostStatus }> {
    return this.apiJson<{ stopped: boolean; status: LocalHostStatus }>('/api/local-host/stop', {
      method: 'POST',
    });
  }

  restartLocalHost(): Promise<{ restarted: boolean; status: LocalHostStatus }> {
    return this.apiJson<{ restarted: boolean; status: LocalHostStatus }>('/api/local-host/restart', {
      method: 'POST',
    });
  }

  getLocalHostLogs(lines = 120): Promise<LocalHostLogsResponse> {
    return this.apiJson<LocalHostLogsResponse>(`/api/local-host/logs?lines=${encodeURIComponent(String(lines))}`);
  }

  async checkDesktopUpdate(opts?: { force?: boolean; format?: string }): Promise<DesktopUpdateCheck> {
    const qs = new URLSearchParams();
    if (opts?.force) qs.set('force', '1');
    if (opts?.format) qs.set('format', opts.format);
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    const ctrl = new AbortController();
    const timer = window.setTimeout(() => ctrl.abort(), 25_000);
    try {
      return await this.apiJson<DesktopUpdateCheck>(`/api/desktop/update/check${suffix}`, {
        signal: ctrl.signal,
      });
    } finally {
      window.clearTimeout(timer);
    }
  }

  async downloadDesktopUpdate(opts?: { version?: string; format?: string }): Promise<DesktopUpdateDownloadResult> {
    const ctrl = new AbortController();
    const timer = window.setTimeout(() => ctrl.abort(), 190_000);
    try {
      return await this.apiJson<DesktopUpdateDownloadResult>('/api/desktop/update/download', {
        method: 'POST',
        body: JSON.stringify({
          version: opts?.version || undefined,
          format: opts?.format || undefined,
        }),
        signal: ctrl.signal,
      });
    } finally {
      window.clearTimeout(timer);
    }
  }

  startPhonePair(req: {
    host?: string;
    port?: number;
    user?: string;
    name?: string;
    ssh_pin?: string;
    ttl_seconds?: number;
    no_exchange?: boolean;
  } = {}): Promise<PairSessionStatus> {
    return this.apiJson<PairSessionStatus>('/api/pair/start', {
      method: 'POST',
      body: JSON.stringify(req),
    });
  }

  getPhonePairStatus(): Promise<PairSessionStatus> {
    return this.apiJson<PairSessionStatus>('/api/pair/status');
  }

  cancelPhonePair(): Promise<PairSessionStatus> {
    return this.apiJson<PairSessionStatus>('/api/pair/cancel', {
      method: 'POST',
    });
  }

  getCloudStatus(opts?: { refresh?: boolean; server_url?: string; tls_pin?: string }): Promise<CloudStatusResponse> {
    const params = new URLSearchParams();
    if (opts?.refresh === false) params.set('refresh', '0');
    if (opts?.server_url?.trim()) params.set('server_url', opts.server_url.trim());
    if (opts?.tls_pin?.trim()) params.set('tls_pin', opts.tls_pin.trim());
    const qs = params.toString();
    return this.apiJson<CloudStatusResponse>(`/api/cloud/status${qs ? `?${qs}` : ''}`);
  }

  getCloudProviders(server_url?: string, tls_pin?: string): Promise<CloudAuthProviders> {
    const params = new URLSearchParams();
    if (server_url?.trim()) params.set('server_url', server_url.trim());
    if (tls_pin?.trim()) params.set('tls_pin', tls_pin.trim());
    const qs = params.toString();
    return this.apiJson<CloudAuthProviders>(`/api/cloud/providers${qs ? `?${qs}` : ''}`);
  }

  startCloudLogin(req: {
    server_url?: string;
    tls_pin?: string;
    device_label?: string;
    open_browser?: boolean;
  } = {}): Promise<CloudLoginStatusResponse> {
    return this.apiJson<CloudLoginStatusResponse>('/api/cloud/login/start', {
      method: 'POST',
      body: JSON.stringify(req),
    });
  }

  getCloudLoginStatus(): Promise<CloudLoginStatusResponse> {
    return this.apiJson<CloudLoginStatusResponse>('/api/cloud/login/status');
  }

  cancelCloudLogin(): Promise<{ status: string }> {
    return this.apiJson<{ status: string }>('/api/cloud/login/cancel', {
      method: 'POST',
    });
  }

  loginCloudPassword(req: {
    server_url?: string;
    tls_pin?: string;
    email: string;
    password: string;
    device_label?: string;
  }): Promise<CloudStatusResponse> {
    return this.apiJson<CloudStatusResponse>('/api/cloud/login/password', {
      method: 'POST',
      body: JSON.stringify(req),
    });
  }

  logoutCloud(): Promise<{ ok: boolean; active_host_id: string }> {
    return this.apiJson<{ ok: boolean; active_host_id: string }>('/api/cloud/logout', {
      method: 'POST',
    });
  }

  connectCloudHost(hostId: string): Promise<{ ok: boolean; host_id: string; host_name: string; host_transport: string; profile?: HostProfile }> {
    return this.apiJson<{ ok: boolean; host_id: string; host_name: string; host_transport: string; profile?: HostProfile }>(
      `/api/cloud/hosts/${encodeURIComponent(hostId)}/connect`,
      { method: 'POST' },
    );
  }

  testCloudHost(hostId: string): Promise<HostTestResult> {
    return this.apiJson<HostTestResult>(`/api/cloud/hosts/${encodeURIComponent(hostId)}/test`, {
      method: 'POST',
    });
  }

  unlinkCloudHost(hostId: string): Promise<{ ok: boolean; active_host_id: string; hosts: RelayDiscoveredHost[] }> {
    return this.apiJson<{ ok: boolean; active_host_id: string; hosts: RelayDiscoveredHost[] }>(
      `/api/cloud/hosts/${encodeURIComponent(hostId)}`,
      { method: 'DELETE' },
    );
  }

  startCloudHostLink(req: {
    server_url?: string;
    tls_pin?: string;
    host_name?: string;
    open_browser?: boolean;
  } = {}): Promise<CloudHostLinkResponse> {
    return this.apiJson<CloudHostLinkResponse>('/api/cloud/host-link/start', {
      method: 'POST',
      body: JSON.stringify(req),
    });
  }

  getCloudHostLinkStatus(): Promise<CloudHostLinkResponse> {
    return this.apiJson<CloudHostLinkResponse>('/api/cloud/host-link/status');
  }

  cancelCloudHostLink(): Promise<{ status: string }> {
    return this.apiJson<{ status: string }>('/api/cloud/host-link/cancel', {
      method: 'POST',
    });
  }

  openPreview(req: { host?: string; port: number; path?: string }): Promise<PreviewTunnelSession> {
    return this.apiJson<PreviewTunnelSession>('/api/preview/open', {
      method: 'POST',
      body: JSON.stringify(req),
    });
  }

  closePreview(): Promise<{ ok: boolean }> {
    return this.apiJson<{ ok: boolean }>('/api/preview/close', {
      method: 'POST',
    });
  }

  previewStatus(): Promise<PreviewTunnelSession & { active: boolean }> {
    return this.apiJson<PreviewTunnelSession & { active: boolean }>('/api/preview/status');
  }

  openReferencePreview(req: { url: string }): Promise<import('./types').PreviewReferenceSession> {
    return this.apiJson<import('./types').PreviewReferenceSession>('/api/preview/reference/open', {
      method: 'POST',
      body: JSON.stringify(req),
    });
  }

  closeReferencePreview(): Promise<{ ok: boolean }> {
    return this.apiJson<{ ok: boolean }>('/api/preview/reference/close', {
      method: 'POST',
    });
  }

  referencePreviewStatus(): Promise<import('./types').PreviewReferenceSession & { active: boolean }> {
    return this.apiJson<import('./types').PreviewReferenceSession & { active: boolean }>('/api/preview/reference/status');
  }

  getConfig(): Promise<ClientConfigBundle> {
    return this.apiJson<ClientConfigBundle>('/api/config');
  }

  saveConfig(patch: ClientConfigPatch): Promise<ClientConfigBundle> {
    return this.apiJson<ClientConfigBundle>('/api/config', {
      method: 'PUT',
      body: JSON.stringify(patch),
    });
  }

  resetConfig(scope: 'shared' | 'desktop' | 'tui' | 'all' = 'all'): Promise<ClientConfigBundle> {
    return this.apiJson<ClientConfigBundle>('/api/config/reset', {
      method: 'POST',
      body: JSON.stringify({ scope }),
    });
  }

  async fetchNotificationSound(): Promise<ArrayBuffer | null> {
    const resp = await fetch(`${this.cfg.url}/api/config/notification-sound`, {
      headers: {
        Authorization: `Bearer ${this.cfg.token}`,
      },
      cache: 'no-store',
    });
    if (resp.status === 404 || resp.status === 204) {
      return null;
    }
    if (!resp.ok) {
      const text = await resp.text().catch(() => '');
      throw new Error(text.trim() || `Sound fetch failed (${resp.status})`);
    }
    return resp.arrayBuffer();
  }

  async uploadNotificationSound(file: File): Promise<ClientConfigBundle> {
    const bytes = await file.arrayBuffer();
    const resp = await fetch(`${this.cfg.url}/api/config/notification-sound`, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${this.cfg.token}`,
        'Content-Type': file.type || 'application/octet-stream',
        'X-Modex-Filename': file.name || 'custom.wav',
      },
      body: bytes,
    });
    if (!resp.ok) {
      let msg = `Sound upload failed (${resp.status})`;
      const text = await resp.text().catch(() => '');
      if (text.trim()) {
        try {
          const parsed = JSON.parse(text) as { error?: string };
          msg = parsed.error?.trim() || text.trim();
        } catch {
          msg = text.trim();
        }
      }
      throw new Error(msg);
    }
    return (await resp.json()) as ClientConfigBundle;
  }

  getSnippets(): Promise<SnippetsResponse> {
    return this.apiJson<SnippetsResponse>('/api/snippets');
  }

  saveSnippet(input: {
    name: string;
    title?: string;
    description?: string;
    body: string;
    tags?: string[];
  }): Promise<{ snippet: PromptSnippet; snippets: PromptSnippet[] }> {
    return this.apiJson<{ snippet: PromptSnippet; snippets: PromptSnippet[] }>('/api/snippets', {
      method: 'POST',
      body: JSON.stringify(input),
    });
  }

  deleteSnippet(name: string): Promise<{ ok: boolean; snippets: PromptSnippet[] }> {
    return this.apiJson<{ ok: boolean; snippets: PromptSnippet[] }>(`/api/snippets/${encodeURIComponent(name)}`, {
      method: 'DELETE',
    });
  }

  sendNotification(payload: {
    title: string;
    body: string;
    tag?: string;
    urgency?: 'normal' | 'critical';
    sound?: boolean;
    thread_id?: string;
    orch_run_id?: string;
    host_id?: string;
    decision_id?: string;
  }): Promise<{ ok: boolean; native_os: boolean; backend?: string; in_ssh?: boolean }> {
    return this.apiJson<{ ok: boolean; native_os: boolean; backend?: string; in_ssh?: boolean }>('/api/notify', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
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
