export type ComputerSessionState = 'idle' | 'running' | 'takeover' | 'frozen' | 'stopped';
export type BrowserSource = 'extension' | 'internal';
export type BrowserBrand = 'chrome' | 'brave' | 'chromium' | 'edge' | 'vivaldi' | 'opera' | 'internal';
export type ComputerViewSource = 'sandbox' | 'browser';

export interface InstalledBrowser {
  id: string;
  name: string;
  binary: string;
  manifest_installed: boolean;
  connected: boolean;
  tab_count: number;
}

export interface BrowserConnectResult {
  ok: boolean;
  browser_id: string;
  browser_name: string;
  manifest_installed: boolean;
  launched: boolean;
  opened_url?: string;
  extension_path?: string;
  store_url?: string;
  browser?: BrowserStatus;
}

export interface BrowserTab {
  id: string;
  source: BrowserSource;
  brand?: string;
  slug: string;
  marker: string;
  title: string;
  url: string;
  shared: boolean;
  attached: boolean;
  active: boolean;
}

export interface TaggedBrowserTab {
  tabId: string;
  source: string;
  brand: string;
  title: string;
  url: string;
  marker: string;
}

export interface PickedBrowserElement {
  id: string;
  tab_id: string;
  tab_title?: string;
  tab_url?: string;
  brand?: string;
  tag: string;
  role?: string;
  name?: string;
  selector: string;
  text_excerpt?: string;
  x: number;
  y: number;
  width: number;
  height: number;
  thumbnail_base64?: string;
  timestamp_ms?: number;
}

export function pickedElementDisplayLabel(el: PickedBrowserElement): string {
  const cleanName = (el.name || '').trim();
  if (cleanName) return `<${el.tag}> ${cleanName}`;
  const cleanSel = (el.selector || '').trim();
  return cleanSel ? `<${el.tag}> ${cleanSel}` : `<${el.tag}>`;
}

export function parsePickedBrowserElement(raw: unknown): PickedBrowserElement | null {
  if (!raw || typeof raw !== 'object') return null;
  const o = raw as Record<string, unknown>;
  const selector = typeof o.selector === 'string' ? o.selector.trim() : '';
  const tag = typeof o.tag === 'string' ? o.tag.trim().toLowerCase() : '';
  if (!selector && !tag) return null;
  const tabId = typeof o.tab_id === 'string' ? o.tab_id.trim() : '';
  const id = typeof o.id === 'string' && o.id.trim() ? o.id.trim() : `pick-${tabId}-${selector}`;
  return {
    id,
    tab_id: tabId,
    tab_title: typeof o.tab_title === 'string' ? o.tab_title.trim() : undefined,
    tab_url: typeof o.tab_url === 'string' ? o.tab_url.trim() : undefined,
    brand: typeof o.brand === 'string' ? o.brand.trim() : undefined,
    tag: tag || 'el',
    role: typeof o.role === 'string' ? o.role.trim() : undefined,
    name: typeof o.name === 'string' ? o.name.trim() : undefined,
    selector: selector || tag || 'el',
    text_excerpt: typeof o.text_excerpt === 'string' ? o.text_excerpt.trim() : undefined,
    x: typeof o.x === 'number' ? Math.round(o.x) : 0,
    y: typeof o.y === 'number' ? Math.round(o.y) : 0,
    width: typeof o.width === 'number' ? Math.round(o.width) : 0,
    height: typeof o.height === 'number' ? Math.round(o.height) : 0,
    thumbnail_base64: typeof o.thumbnail_base64 === 'string' ? o.thumbnail_base64.trim() : undefined,
    timestamp_ms: typeof o.timestamp_ms === 'number' ? o.timestamp_ms : undefined,
  };
}

export function formatPickedElementsBlock(elements: PickedBrowserElement[]): string {
  if (!elements.length) return '';
  const lines = [
    '[Modex Picked Element]',
    'The user picked these DOM element(s) from the live browser tab(s). Target the exact selector(s) below:',
  ];
  for (const el of elements) {
    const parts = [
      `- tab_id=${el.tab_id || 'unknown'}`,
      `tag=${el.tag || 'el'}`,
    ];
    if (el.role) parts.push(`role=${el.role}`);
    parts.push(`selector=${JSON.stringify(el.selector || '')}`);
    parts.push(`name=${JSON.stringify(el.name || '')}`);
    parts.push(`coords=${el.x},${el.y}`);
    parts.push(`size=${el.width}x${el.height}`);
    if (el.text_excerpt) parts.push(`text=${JSON.stringify(el.text_excerpt.slice(0, 120))}`);
    lines.push(parts.join(' '));
  }
  return lines.join('\n');
}

export function appendPickedElementsBlock(text: string, elements: PickedBrowserElement[]): string {
  if (!elements.length) return text;
  const block = formatPickedElementsBlock(elements);
  const trimmed = text.trimEnd();
  return trimmed ? `${trimmed}\n\n${block}` : block;
}

export function compactBrowserHost(url?: string): string {
  const raw = (url || '').trim();
  if (!raw) return '';
  try {
    const u = new URL(raw);
    return u.hostname.replace(/^www\./i, '');
  } catch {
    return '';
  }
}

export function browserTabDisplayName(title?: string, url?: string, fallback?: string): string {
  const cleanTitle = (title || '').trim();
  if (cleanTitle) return cleanTitle;
  const host = compactBrowserHost(url);
  if (host) return host;
  return (fallback || '').trim() || 'Browser tab';
}

function unquoteTargetTitle(rawQuoted: string): string {
  const s = rawQuoted.trim();
  if (!s.startsWith('"') || !s.endsWith('"')) return s;
  try {
    return String(JSON.parse(s));
  } catch {
    return s.slice(1, -1).replace(/\\"/g, '"').replace(/\\\\/g, '\\');
  }
}

const BROWSER_TARGET_BLOCK_RE = /\r?\n*\[Modex Browser Target\]\r?\n([\s\S]*?)(?=\r?\n*\[Modex Picked Element\]\r?\n|$)/g;
const PICKED_ELEMENT_BLOCK_RE = /\r?\n*\[Modex Picked Element\]\r?\n([\s\S]*?)(?=\r?\n*\[Modex Browser Target\]\r?\n|$)/g;
const BROWSER_TARGET_LINE_RE =
  /^- (@tab:[^\s]+)\s*->\s*tab_id=([^\s]+)\s+source=([^\s]+)(?:\s+brand=([^\s]+))?\s+title=("(?:\\.|[^"\\])*")\s+url=(\S*)/gm;
const PICKED_ELEMENT_LINE_RE =
  /^- tab_id=([^\s]+)\s+tag=([^\s]+)(?:\s+role=([^\s]+))?\s+selector=("(?:\\.|[^"\\])*")\s+name=("(?:\\.|[^"\\])*")\s+coords=(-?\d+),(-?\d+)\s+size=(\d+)x(\d+)(?:\s+text=("(?:\\.|[^"\\])*"))?/gm;

function escapeRegexLiteral(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

export function parseBrowserTargetBlock(rawText: string): {
  cleanText: string;
  tabs: TaggedBrowserTab[];
  pickedElements: PickedBrowserElement[];
} {
  const hasTarget = rawText.includes('[Modex Browser Target]');
  const hasPicked = rawText.includes('[Modex Picked Element]');
  if (!rawText || (!hasTarget && !hasPicked)) {
    return { cleanText: rawText, tabs: [], pickedElements: [] };
  }
  let working = rawText;
  const tabs: TaggedBrowserTab[] = [];
  const pickedElements: PickedBrowserElement[] = [];

  if (hasTarget) {
    BROWSER_TARGET_BLOCK_RE.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = BROWSER_TARGET_BLOCK_RE.exec(working)) !== null) {
      const blockBody = match[1] || '';
      BROWSER_TARGET_LINE_RE.lastIndex = 0;
      let lineMatch: RegExpExecArray | null;
      while ((lineMatch = BROWSER_TARGET_LINE_RE.exec(blockBody)) !== null) {
        const marker = lineMatch[1];
        const tabId = lineMatch[2];
        const source = lineMatch[3];
        const explicitBrand = (lineMatch[4] || '').trim().toLowerCase();
        const brand = explicitBrand || (source === 'extension' ? 'chrome' : 'internal');
        const title = unquoteTargetTitle(lineMatch[5]);
        const url = lineMatch[6];
        tabs.push({ tabId, source, brand, title, url, marker });
      }
    }
    if (tabs.length > 0) {
      BROWSER_TARGET_BLOCK_RE.lastIndex = 0;
      working = working.replace(BROWSER_TARGET_BLOCK_RE, '');
    }
  }

  if (hasPicked) {
    PICKED_ELEMENT_BLOCK_RE.lastIndex = 0;
    let bIdx = 0;
    let match: RegExpExecArray | null;
    while ((match = PICKED_ELEMENT_BLOCK_RE.exec(working)) !== null) {
      const blockBody = match[1] || '';
      PICKED_ELEMENT_LINE_RE.lastIndex = 0;
      let lIdx = 0;
      let lineMatch: RegExpExecArray | null;
      while ((lineMatch = PICKED_ELEMENT_LINE_RE.exec(blockBody)) !== null) {
        const tabId = lineMatch[1];
        const tag = lineMatch[2];
        const role = lineMatch[3] || undefined;
        const selector = unquoteTargetTitle(lineMatch[4]);
        const name = unquoteTargetTitle(lineMatch[5]);
        const x = Number.parseInt(lineMatch[6], 10) || 0;
        const y = Number.parseInt(lineMatch[7], 10) || 0;
        const width = Number.parseInt(lineMatch[8], 10) || 0;
        const height = Number.parseInt(lineMatch[9], 10) || 0;
        const text_excerpt = lineMatch[10] ? unquoteTargetTitle(lineMatch[10]) : undefined;
        pickedElements.push({
          id: `parsed-${bIdx}-${lIdx}-${selector}`,
          tab_id: tabId,
          tag,
          role,
          name,
          selector,
          text_excerpt,
          x,
          y,
          width,
          height,
        });
        lIdx += 1;
      }
      bIdx += 1;
    }
    if (pickedElements.length > 0) {
      PICKED_ELEMENT_BLOCK_RE.lastIndex = 0;
      working = working.replace(PICKED_ELEMENT_BLOCK_RE, '');
    }
  }

  if (tabs.length === 0 && pickedElements.length === 0) {
    return { cleanText: rawText, tabs: [], pickedElements: [] };
  }
  let cleanText = working;
  for (const tab of tabs) {
    if (!tab.marker) continue;
    const markerRe = new RegExp(`(^|\\s)${escapeRegexLiteral(tab.marker)}(?=\\s|$)`, 'g');
    cleanText = cleanText.replace(markerRe, '$1');
  }
  cleanText = cleanText.replace(/^[ \t]+/gm, (ws, offset, str) => {
    // Only strip accidental leading spaces on lines where a marker used to sit at start.
    return offset === 0 || str[offset - 1] === '\n' ? '' : ws;
  });
  cleanText = cleanText.replace(/ {2,}/g, ' ').trim();
  return { cleanText, tabs, pickedElements };
}

export interface BrowserStatus {
  internal_running: boolean;
  extension_connected: boolean;
  extension_clients: number;
  active_tab_id?: string;
  view_source: ComputerViewSource;
  frozen?: boolean;
  tabs: BrowserTab[];
  persistent_profile: boolean;
  profile_exists: boolean;
  extension_path?: string;
  extension_install_cmd?: string;
  installed_browsers?: InstalledBrowser[];
  chrome_web_store_url?: string;
  extension_version?: string;
  expected_extension_version?: string;
  extension_version_mismatch?: boolean;
}

export function isBrowserTabStreamable(tab?: BrowserTab | null): boolean {
  if (!tab) return false;
  return tab.source === 'internal' || tab.shared || tab.attached;
}

export function activeBrowserTab(br?: BrowserStatus | null): BrowserTab | null {
  if (!br || !br.tabs.length) return null;
  return br.tabs.find((tb) => tb.id === br.active_tab_id) ?? br.tabs[0] ?? null;
}

export function browserBrandLabel(brand?: string, source?: BrowserSource): string {
  const norm = (brand || '').trim().toLowerCase();
  switch (norm) {
    case 'chrome':
    case 'google-chrome':
      return 'Chrome';
    case 'brave':
      return 'Brave';
    case 'chromium':
      return 'Chromium';
    case 'edge':
    case 'msedge':
      return 'Edge';
    case 'vivaldi':
      return 'Vivaldi';
    case 'opera':
      return 'Opera';
    case 'internal':
      return 'Internal';
    default:
      return source === 'extension' ? 'Chrome' : 'Internal';
  }
}

export type ExtensionTabCloseAction = 'detach' | 'close';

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
  domain_denylist?: string[];
  domain_allowlist?: string[];
  auto_takeover_sensitive?: boolean;
  extension_tab_close_action?: ExtensionTabCloseAction;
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
  domain_denylist?: string[];
  domain_allowlist?: string[];
  auto_takeover_sensitive?: boolean;
  extension_tab_close_action?: ExtensionTabCloseAction;
}

export function normalizeExtensionTabCloseAction(raw?: string | null): ExtensionTabCloseAction {
  return String(raw ?? '').trim().toLowerCase() === 'close' ? 'close' : 'detach';
}

export function shouldShowBrowserTabCloseButton(
  tab: Pick<BrowserTab, 'source' | 'shared' | 'attached'>,
  action?: string | null,
): boolean {
  if (tab.source !== 'extension') return true;
  if (normalizeExtensionTabCloseAction(action) === 'close') return true;
  return Boolean(tab.shared || tab.attached);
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
  opened_tab_id?: string;
  tab_url?: string;
  tab_title?: string;
  brand?: string;
}

export interface TurnBrowserPreviewState {
  latestAction: ComputerUseAction;
  steps: ComputerUseAction[];
  liveFrame?: ComputerUseFrame | null;
  isLive?: boolean;
  isTakeover?: boolean;
  isFrozen?: boolean;
  title: string;
  host: string;
  brand: string;
  summary: string;
}

export function isBrowserPreviewAction(act: ComputerUseAction): boolean {
  return (
    act.session_id.startsWith('ext:') ||
    act.session_id.startsWith('int:') ||
    Boolean(act.tab_url) ||
    Boolean(act.tab_title) ||
    Boolean(act.brand)
  );
}

export function selectBrowserPreviewFilmstrip(
  actions: readonly ComputerUseAction[],
  maxSteps = 4,
): ComputerUseAction[] {
  if (maxSteps <= 0) return [];
  const withThumbs = actions
    .filter((a) => isBrowserPreviewAction(a) && Boolean(a.thumbnail_base64?.trim()))
    .sort((a, b) => a.timestamp_ms - b.timestamp_ms);
  if (withThumbs.length === 0) return [];
  const deduped: ComputerUseAction[] = [];
  for (const act of withThumbs) {
    const prev = deduped[deduped.length - 1];
    if (
      prev &&
      prev.session_id === act.session_id &&
      prev.kind === act.kind &&
      (prev.tab_url ?? '') === (act.tab_url ?? '') &&
      prev.summary === act.summary &&
      (prev.thumbnail_base64 ?? '') === (act.thumbnail_base64 ?? '')
    ) {
      continue;
    }
    deduped.push(act);
  }
  if (deduped.length <= maxSteps) return deduped;
  if (maxSteps === 1) return [deduped[deduped.length - 1]];
  const lastIdx = deduped.length - 1;
  const picked: ComputerUseAction[] = [];
  const seenSeq = new Set<number>();
  for (let i = 0; i < maxSteps; i++) {
    const idx = Math.max(0, Math.min(lastIdx, Math.round((i * lastIdx) / (maxSteps - 1))));
    const item = deduped[idx];
    if (!seenSeq.has(item.seq)) {
      seenSeq.add(item.seq);
      picked.push(item);
    }
  }
  return picked;
}

function buildBrowserPreviewState(
  matched: readonly ComputerUseAction[],
  browser?: BrowserStatus | null,
  liveFrame?: ComputerUseFrame | null,
  isLive = false,
  isTakeover = false,
  isFrozen = false,
): TurnBrowserPreviewState | null {
  const filmstrip = selectBrowserPreviewFilmstrip(matched, 4);
  const latest = matched[matched.length - 1];
  if (!latest) return null;
  const tab = browser?.tabs?.find((t) => t.id === latest.session_id);
  const rawUrl = (latest.tab_url || tab?.url || '').trim();
  const title = browserTabDisplayName(latest.tab_title || tab?.title || '', rawUrl, latest.session_id);
  const brand =
    (latest.brand || '').trim() ||
    (tab?.brand || '').trim() ||
    (latest.session_id.startsWith('ext:') ? 'chrome' : 'internal');
  return {
    latestAction: latest,
    steps: filmstrip,
    liveFrame: liveFrame ?? null,
    isLive,
    isTakeover,
    isFrozen,
    title,
    host: compactBrowserHost(rawUrl),
    brand,
    summary: latest.summary,
  };
}

const COMPUTER_USE_TOOL_KEYWORDS = [
  'modex-computer',
  '[modex browser target]',
  '[modex picked element]',
  '@tab:',
  'browser_observe',
  'browser_click',
  'browser_type',
  'browser_batch',
  'browser_key',
  'browser_scroll',
  'browser_navigate',
  'browser_wait',
  'browser_select',
  'browser_fill_form',
  'browser_upload',
  'browser_console',
  'browser_network',
  'browser_tabs',
  'browser_open',
  'computer_observe',
  'computer_click',
  'computer_type',
  'computer_key',
  'computer_scroll',
  'computer_start_sandbox',
  'computer_launch_app',
  'computer_request_takeover',
];

export function isComputerUseToolText(text?: string): boolean {
  if (!text) return false;
  const low = text.toLowerCase();
  return COMPUTER_USE_TOOL_KEYWORDS.some((kw) => low.includes(kw));
}

export function resolveTurnBrowserPreviews(
  messages: ReadonlyArray<{
    id: string;
    role: string;
    createdAt: number;
    durationMs?: number;
    streaming?: boolean;
    text?: string;
    tools?: ReadonlyArray<{ title?: string }>;
  }>,
  actions: readonly ComputerUseAction[],
  browser?: BrowserStatus | null,
): Map<string, TurnBrowserPreviewState> {
  const out = new Map<string, TurnBrowserPreviewState>();
  if (messages.length === 0 || actions.length === 0) return out;
  const browserActions = actions
    .filter((a) => isBrowserPreviewAction(a) && Boolean(a.thumbnail_base64?.trim()))
    .sort((a, b) => a.timestamp_ms - b.timestamp_ms);
  if (browserActions.length === 0) return out;

  for (let i = 0; i < messages.length; i++) {
    const msg = messages[i];
    if (msg.role !== 'assistant') continue;
    let prevUserAt: number | null = null;
    let prevUserText = '';
    for (let j = i - 1; j >= 0; j--) {
      if (messages[j].role === 'user') {
        prevUserAt = messages[j].createdAt;
        prevUserText = messages[j].text ?? '';
        break;
      }
    }
    const turnUsesComputer =
      isComputerUseToolText(prevUserText) ||
      Boolean(msg.tools?.some((tl) => isComputerUseToolText(tl.title)));
    if (!turnUsesComputer) continue;
    let nextUserAt: number | null = null;
    for (let j = i + 1; j < messages.length; j++) {
      if (messages[j].role === 'user') {
        nextUserAt = messages[j].createdAt;
        break;
      }
    }
    const startMs = prevUserAt ?? (msg.createdAt - (msg.durationMs ?? 0));
    if (!Number.isFinite(startMs) || startMs <= 0) continue;
    const upperMs =
      nextUserAt !== null
        ? nextUserAt - 1
        : msg.streaming
          ? Number.MAX_SAFE_INTEGER
          : Math.max(msg.createdAt, startMs + (msg.durationMs ?? 0)) + 5000;
    const matched = browserActions.filter((a) => a.timestamp_ms >= startMs && a.timestamp_ms <= upperMs);
    const preview = buildBrowserPreviewState(matched, browser);
    if (preview) out.set(msg.id, preview);
  }
  return out;
}

export function resolveLiveBrowserPreview(
  status: ComputerUseStatus | null,
  frame: ComputerUseFrame | null,
  recentActions: readonly ComputerUseAction[],
  turnStartedAt: number,
  turnUsesBrowser = true,
): TurnBrowserPreviewState | null {
  if (!turnUsesBrowser || !turnStartedAt || turnStartedAt <= 0) return null;
  if (status?.browser?.frozen || status?.session?.state === 'frozen') return null;
  const matched = recentActions
    .filter((a) => isBrowserPreviewAction(a) && a.timestamp_ms >= turnStartedAt)
    .sort((a, b) => a.timestamp_ms - b.timestamp_ms);
  if (matched.length === 0) return null;
  const latest = matched[matched.length - 1];
  const stoppedAfter = recentActions.some(
    (a) => a.kind === 'panic_stop' && a.timestamp_ms >= latest.timestamp_ms,
  );
  if (stoppedAfter) return null;
  if (latest.session_id.startsWith('ext:')) {
    const tab = status?.browser?.tabs?.find((t) => t.id === latest.session_id);
    if (!tab || !isBrowserTabStreamable(tab)) return null;
  } else if (latest.session_id.startsWith('int:')) {
    if (!status?.browser?.internal_running) return null;
  }
  const activeFrame =
    frame && (frame.session_id.startsWith('ext:') || frame.session_id.startsWith('int:')) ? frame : null;
  const chosenFrame = activeFrame && activeFrame.session_id === latest.session_id ? activeFrame : activeFrame;
  const isTakeover = status?.session?.state === 'takeover';
  return buildBrowserPreviewState(matched, status?.browser, chosenFrame, true, isTakeover, false);
}

export interface ComputerUseMCPCommand {
  command: string;
  args: string[];
}

export interface ComputerUseMCPAgentStatus {
  agent: string;
  label: string;
  installed: boolean;
  registered: boolean;
  disabled?: boolean;
  needs_update?: boolean;
  config_path?: string;
  error?: string;
}

export interface ComputerUseMCPRegisterResult {
  ok: boolean;
  agent: string;
  enabled: boolean;
  changed: string[];
  note: string;
  agents: ComputerUseMCPAgentStatus[];
}

export interface ComputerUseStatus {
  config: ComputerUseConfig;
  config_warning?: string;
  diagnostics: ComputerUseDiagnostics;
  session: ComputerUseSession | null;
  browser?: BrowserStatus;
  mcp_command?: ComputerUseMCPCommand | null;
  mcp_agents?: ComputerUseMCPAgentStatus[];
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
      const brand =
        typeof t.brand === 'string' && t.brand.trim()
          ? t.brand.trim().toLowerCase()
          : source === 'extension'
            ? 'chrome'
            : 'internal';
      return {
        id,
        source,
        brand,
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
  const rawBrowsers = Array.isArray(obj.installed_browsers) ? obj.installed_browsers : [];
  const installed_browsers: InstalledBrowser[] = rawBrowsers
    .filter((b): b is Record<string, unknown> => Boolean(b && typeof b === 'object'))
    .map((b) => ({
      id: typeof b.id === 'string' ? b.id : '',
      name: typeof b.name === 'string' ? b.name : '',
      binary: typeof b.binary === 'string' ? b.binary : '',
      manifest_installed: Boolean(b.manifest_installed),
      connected: Boolean(b.connected),
      tab_count: typeof b.tab_count === 'number' ? b.tab_count : 0,
    }))
    .filter((b) => Boolean(b.id && b.name));
  return {
    internal_running: Boolean(obj.internal_running),
    extension_connected: Boolean(obj.extension_connected),
    extension_clients: typeof obj.extension_clients === 'number' ? obj.extension_clients : 0,
    active_tab_id: typeof obj.active_tab_id === 'string' ? obj.active_tab_id : undefined,
    view_source: obj.view_source === 'browser' ? 'browser' : 'sandbox',
    frozen: Boolean(obj.frozen),
    tabs,
    persistent_profile: obj.persistent_profile !== false,
    profile_exists: Boolean(obj.profile_exists),
    extension_path: typeof obj.extension_path === 'string' ? obj.extension_path : undefined,
    extension_install_cmd:
      typeof obj.extension_install_cmd === 'string' ? obj.extension_install_cmd : undefined,
    installed_browsers,
    chrome_web_store_url:
      typeof obj.chrome_web_store_url === 'string' && obj.chrome_web_store_url.trim()
        ? obj.chrome_web_store_url.trim()
        : undefined,
    extension_version:
      typeof obj.extension_version === 'string' && obj.extension_version.trim()
        ? obj.extension_version.trim()
        : undefined,
    expected_extension_version:
      typeof obj.expected_extension_version === 'string' && obj.expected_extension_version.trim()
        ? obj.expected_extension_version.trim()
        : undefined,
    extension_version_mismatch: Boolean(obj.extension_version_mismatch),
  };
}

export function parseComputerMCPAgents(raw: unknown): ComputerUseMCPAgentStatus[] {
  if (!Array.isArray(raw)) return [];
  return raw
    .filter((item): item is Record<string, unknown> => Boolean(item && typeof item === 'object'))
    .map((item) => ({
      agent: typeof item.agent === 'string' ? item.agent : '',
      label: typeof item.label === 'string' ? item.label : '',
      installed: Boolean(item.installed),
      registered: Boolean(item.registered),
      disabled: Boolean(item.disabled),
      needs_update: Boolean(item.needs_update),
      config_path: typeof item.config_path === 'string' ? item.config_path : undefined,
      error: typeof item.error === 'string' ? item.error : undefined,
    }))
    .filter((item) => Boolean(item.agent && item.label));
}

export function parseComputerStatus(raw: unknown): ComputerUseStatus | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const cfg = obj.config as ComputerUseConfig | undefined;
  const diag = obj.diagnostics as ComputerUseDiagnostics | undefined;
  if (!cfg || !diag) return null;
  const rawActions = Array.isArray(obj.recent_actions) ? obj.recent_actions : [];
  return {
    config: {
      ...cfg,
      extension_tab_close_action: normalizeExtensionTabCloseAction(cfg.extension_tab_close_action),
    },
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
    mcp_agents: parseComputerMCPAgents(obj.mcp_agents),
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
