export type ComputerSessionState = 'idle' | 'running' | 'takeover' | 'frozen' | 'stopped';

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
