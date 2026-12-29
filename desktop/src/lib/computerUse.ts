export type ComputerSessionState = 'idle' | 'running' | 'takeover' | 'frozen' | 'stopped';
export type BrowserSource = 'extension' | 'internal';
export type ComputerViewSource = 'sandbox' | 'browser';

export interface BrowserTab {
  id: string;
  source: BrowserSource;
  slug: string;
  marker: string;
  title: string;
  url: string;
  shared: boolean;
  attached: boolean;
  active: boolean;
}

export interface BrowserStatus {
  internal_running: boolean;
  extension_connected: boolean;
  extension_clients: number;
  active_tab_id?: string;
  view_source: ComputerViewSource;
  tabs: BrowserTab[];
  persistent_profile: boolean;
  profile_exists: boolean;
  extension_path?: string;
  extension_install_cmd?: string;
}

export interface ComputerUseConfig {
  enabled: boolean;
  width: number;
  height: number;
  idle_timeout_sec: number;
  max_steps_per_turn: number;
  rate_limit_per_sec: number;
  use_window_manager: boolean;
  stream_max_fps: number;
  stream_idle_fps: number;
  stream_jpeg_quality: number;
  max_frame_bytes: number;
  persistent_browser_profile?: boolean;
  browser_extension_enabled?: boolean;
}

export interface ComputerUseConfigPatch {
  enabled?: boolean;
  width?: number;
  height?: number;
  idle_timeout_sec?: number;
  max_steps_per_turn?: number;
  rate_limit_per_sec?: number;
  use_window_manager?: boolean;
  stream_max_fps?: number;
  stream_idle_fps?: number;
  stream_jpeg_quality?: number;
  max_frame_bytes?: number;
  persistent_browser_profile?: boolean;
  browser_extension_enabled?: boolean;
}

export interface ComputerUseToolCheck {
  name: string;
  available: boolean;
  path?: string;
  required: boolean;
  install_hint?: string;
}

export interface ComputerUseDiagnostics {
  os: string;
  ready: boolean;
  reason?: string;
  tools: ComputerUseToolCheck[];
}

export interface ComputerUseAppInfo {
  id: string;
  preset: string;
  executable: string;
  label: string;
  pid: number;
  url?: string;
  started_at: number;
}

export interface ComputerUseSession {
  id: string;
  mode: string;
  state: ComputerSessionState;
  display?: string;
  width: number;
  height: number;
  lease_owner: string;
  window_manager?: string;
  started_at: number;
  last_activity_at: number;
  action_count: number;
  step_count: number;
  viewer_count: number;
  stream_paused: boolean;
  takeover_reason?: string;
  apps?: ComputerUseAppInfo[];
}

export interface ComputerUseFrame {
  seq: number;
  session_id: string;
  mime_type: string;
  width: number;
  height: number;
  data_base64: string;
  byte_size: number;
  timestamp_ms: number;
}

export interface ComputerUseAction {
  seq: number;
  session_id: string;
  actor: string;
  kind: string;
  x: number;
  y: number;
  summary: string;
  thumbnail_base64?: string;
  timestamp_ms: number;
}

export interface ComputerUseMCPCommand {
  command: string;
  args: string[];
}

export interface ComputerUseStatus {
  config: ComputerUseConfig;
  config_warning?: string;
  diagnostics: ComputerUseDiagnostics;
  session: ComputerUseSession | null;
  browser?: BrowserStatus;
  mcp_command?: ComputerUseMCPCommand | null;
  recent_actions: ComputerUseAction[];
}

export interface ComputerUseTakeoverAlert {
  session_id: string;
  reason: string;
  timestamp_ms: number;
}

export interface ComputerUseInputRequest {
  kind: 'click' | 'double_click' | 'right_click' | 'move' | 'drag' | 'type' | 'key' | 'scroll';
  x?: number;
  y?: number;
  x2?: number;
  y2?: number;
  button?: 'left' | 'middle' | 'right';
  count?: number;
  text?: string;
  keys?: string;
  delta_x?: number;
  delta_y?: number;
}

export function mapClientPointToNorm(
  offsetX: number,
  offsetY: number,
  rectWidth: number,
  rectHeight: number,
): { x: number; y: number } | null {
  if (!Number.isFinite(offsetX) || !Number.isFinite(offsetY) || rectWidth <= 0 || rectHeight <= 0) {
    return null;
  }
  const rx = Math.max(0, Math.min(1, offsetX / rectWidth));
  const ry = Math.max(0, Math.min(1, offsetY / rectHeight));
  return {
    x: Math.round(rx * 1000),
    y: Math.round(ry * 1000),
  };
}

export function formatComputerMcpCommand(cmd?: ComputerUseMCPCommand | null): string {
  if (!cmd || !cmd.command) return '';
  return [cmd.command, ...(cmd.args ?? [])].join(' ');
}

export function parseBrowserStatus(raw: unknown): BrowserStatus | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const obj = raw as Record<string, unknown>;
  const rawTabs = Array.isArray(obj.tabs) ? obj.tabs : [];
  const tabs: BrowserTab[] = rawTabs
    .filter((t): t is Record<string, unknown> => Boolean(t && typeof t === 'object'))
    .map((t): BrowserTab => {
      const id = typeof t.id === 'string' ? t.id : '';
      const slug = typeof t.slug === 'string' ? t.slug : '';
      const source: BrowserSource = t.source === 'extension' ? 'extension' : 'internal';
      return {
        id,
        source,
        slug,
        marker: typeof t.marker === 'string' && t.marker ? t.marker : `@tab:${slug}`,
        title: typeof t.title === 'string' ? t.title : '',
        url: typeof t.url === 'string' ? t.url : '',
        shared: Boolean(t.shared),
        attached: Boolean(t.attached),
        active: Boolean(t.active),
      };
    })
    .filter((t) => Boolean(t.id && t.slug));
  return {
    internal_running: Boolean(obj.internal_running),
    extension_connected: Boolean(obj.extension_connected),
    extension_clients: typeof obj.extension_clients === 'number' ? obj.extension_clients : 0,
    active_tab_id: typeof obj.active_tab_id === 'string' ? obj.active_tab_id : undefined,
    view_source: obj.view_source === 'browser' ? 'browser' : 'sandbox',
    tabs,
    persistent_profile: obj.persistent_profile !== false,
    profile_exists: Boolean(obj.profile_exists),
    extension_path: typeof obj.extension_path === 'string' ? obj.extension_path : undefined,
    extension_install_cmd:
      typeof obj.extension_install_cmd === 'string' ? obj.extension_install_cmd : undefined,
  };
}

export function parseComputerStatus(raw: unknown): ComputerUseStatus | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const cfg = obj.config as ComputerUseConfig | undefined;
  const diag = obj.diagnostics as ComputerUseDiagnostics | undefined;
  if (!cfg || !diag) return null;
  const rawActions = Array.isArray(obj.recent_actions) ? obj.recent_actions : [];
  return {
    config: cfg,
    config_warning: typeof obj.config_warning === 'string' ? obj.config_warning : undefined,
    diagnostics: {
      os: typeof diag.os === 'string' ? diag.os : '',
      ready: Boolean(diag.ready),
      reason: typeof diag.reason === 'string' ? diag.reason : undefined,
      tools: Array.isArray(diag.tools) ? diag.tools : [],
    },
    session: obj.session && typeof obj.session === 'object' ? (obj.session as ComputerUseSession) : null,
    browser: parseBrowserStatus(obj.browser),
    mcp_command:
      obj.mcp_command && typeof obj.mcp_command === 'object' ? (obj.mcp_command as ComputerUseMCPCommand) : null,
    recent_actions: rawActions.slice(-40) as ComputerUseAction[],
  };
}

export const COMPUTER_QUICK_KEYS: ReadonlyArray<{ label: string; keys: string }> = [
  { label: 'Esc', keys: 'Escape' },
  { label: 'Tab', keys: 'Tab' },
  { label: 'Enter', keys: 'Return' },
  { label: 'Bksp', keys: 'BackSpace' },
  { label: 'Ctrl+C', keys: 'ctrl+c' },
  { label: 'Ctrl+L', keys: 'ctrl+l' },
];
