import type {
  ChatMessage,
  InputPart,
  PreviewAnnotationStroke,
  PreviewConsoleError,
  PreviewElementStyles,
  PreviewInspectedElement,
  PreviewNetworkError,
  PreviewNormalizedBounds,
  PreviewStudioMode,
  PreviewTarget,
} from './types';

export const ASK_AGENT_START_APP_PROMPT =
  'Start the local dev server for this project in the background on a localhost port and tell me the URL when it is ready.';

export const REFERENCE_QUICK_SITES = [
  'https://linear.app',
  'https://stripe.com',
  'https://vercel.com',
  'https://tailwindcss.com',
] as const;

const DEFAULT_REFERENCE_FALLBACK =
  'Use the highlighted UI region in this external reference screenshot as visual design inspiration for our app.';
const REFERENCE_FRAMING_PREFIX =
  "External UI design reference (NOT the user's local app — use the highlighted element/layout strictly as visual/style inspiration; do not search the local codebase for this URL or selector).";
const MAX_REFERENCE_URL_CHARS = 2048;
const REF_SCHEME_PREFIX_RE = /^[A-Za-z][A-Za-z0-9+.-]*:/;
const IPV4_LITERAL_RE = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/;

export const PREVIEW_EXCLUDED_PORTS = new Set([5037, 5432, 6379, 3306, 27017, 11434, 9222, 49374]);

const MAX_CONSOLE_ERRORS = 10;
const MAX_CONSOLE_ERROR_CHARS = 240;
const MAX_NETWORK_ERRORS = 10;
const MAX_NETWORK_ERROR_CHARS = 240;
const MAX_PREVIEW_PATH_CHARS = 384;
const MAX_ANNOTATION_EDGE_PX = 1440;
const MAX_PNG_BYTES = 2 * 1024 * 1024;
const DEFAULT_ANNOTATION_FALLBACK = 'Inspect the highlighted region in the preview screenshot.';
const EPHEMERAL_PREVIEW_PORT_START = 32768;

const AUTO_PREVIEW_NOISE_PROCESSES = new Set([
  'netsimd',
  'emulator',
  'emulator-check',
  'crashpad_handler',
  'crashpad_handle',
  'adb',
  'sshd',
  'sshd-session',
  'ssh',
  'socat',
  'gradle',
  'kotlinc',
  'javac',
  'cloudflared',
  'kdeconnectd',
  'prettierd',
  'eslint_d',
  'tsserver',
  'gopls',
  'rust-analyzer',
]);

const LOOPBACK_URL_EXTRACT_RE = /\bhttp:\/\/(?:localhost|127\.0\.0\.1|\[::1\]):\d{1,5}(?:[/?#][^\s`'"<>)\]]*)?/gi;
const BARE_LOOPBACK_PREFIX_RE = /^(?:localhost|127\.0\.0\.1|\[::1\]):\d{1,5}(?:[/?#].*)?$/i;
const CONTROL_CHARS_RE = /[\r\n\t\x00-\x1f\x7f]+/g;

function cleanInlineField(raw: unknown, maxLen: number): string {
  return String(raw ?? '')
    .replace(CONTROL_CHARS_RE, ' ')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, maxLen);
}

export function isValidLoopbackHost(host: string): boolean {
  const norm = host.replace(/^\[/, '').replace(/\]$/, '').toLowerCase().trim();
  return norm === '127.0.0.1' || norm === 'localhost' || norm === '::1';
}

export function previewDisplayLabel(target: Pick<PreviewTarget, 'label' | 'process' | 'port'>): string {
  const lbl = target.label.trim();
  if (lbl) return lbl;
  const proc = target.process.trim();
  if (proc) return `${proc} · :${target.port}`;
  return `localhost:${target.port}`;
}

export function parsePreviewTarget(raw: unknown): PreviewTarget | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const o = raw as Record<string, unknown>;
  const port = typeof o.port === 'number' ? Math.trunc(o.port) : Number.parseInt(String(o.port ?? ''), 10);
  if (!Number.isFinite(port) || port < 1 || port > 65535) return null;
  const rawHost = String(o.host ?? '127.0.0.1').trim() || '127.0.0.1';
  if (!isValidLoopbackHost(rawHost)) return null;
  const id = String(o.id ?? '').trim() || `prev_${rawHost}_${port}`;
  return {
    id,
    url: String(o.url ?? '').trim() || `http://127.0.0.1:${port}`,
    host: rawHost,
    port,
    label: cleanInlineField(o.label ?? '', 80),
    source: String(o.source ?? 'detected').trim() || 'detected',
    listening: Boolean(o.listening),
    workspaceMatch: Boolean(o.workspace_match ?? o.workspaceMatch),
    process: cleanInlineField(o.process ?? '', 48),
    workspace: String(o.workspace ?? '').trim(),
  };
}

export function parsePreviewTargets(raw: unknown): PreviewTarget[] {
  if (!raw || typeof raw !== 'object') return [];
  const arr = (raw as Record<string, unknown>).targets;
  if (!Array.isArray(arr)) return [];
  const out: PreviewTarget[] = [];
  for (const item of arr) {
    const parsed = parsePreviewTarget(item);
    if (parsed) out.push(parsed);
  }
  return out;
}

export function sanitizePreviewPath(rawPath: string | null | undefined): string {
  const clean = String(rawPath ?? '')
    .replace(CONTROL_CHARS_RE, '')
    .trim();
  if (!clean) return '/';
  const collapsed = clean.startsWith('//') ? '/' + clean.replace(/^\/+/, '') : clean;
  const withSlash = collapsed.startsWith('/') ? collapsed : '/' + collapsed;
  return withSlash.slice(0, MAX_PREVIEW_PATH_CHARS);
}

export interface PreviewLoopbackLink {
  host: string;
  port: number;
  path: string;
}

export function parseLocalPreviewUrl(raw: string): PreviewLoopbackLink | null {
  const trimmed = raw.trim();
  if (!trimmed || trimmed.length > 512 || /[\x00-\x1f\x7f\s]/.test(trimmed)) return null;
  const candidate = trimmed.includes('://')
    ? trimmed
    : BARE_LOOPBACK_PREFIX_RE.test(trimmed)
      ? `http://${trimmed}`
      : '';
  if (!candidate) return null;
  try {
    const u = new URL(candidate);
    if (u.protocol !== 'http:' || u.username || u.password) return null;
    const host = u.hostname.replace(/^\[/, '').replace(/\]$/, '').toLowerCase();
    if (!isValidLoopbackHost(host)) return null;
    const port = Number.parseInt(u.port, 10);
    if (!Number.isFinite(port) || port < 1 || port > 65535 || PREVIEW_EXCLUDED_PORTS.has(port)) {
      return null;
    }
    const pathPart = u.pathname || '/';
    const fullPath = sanitizePreviewPath(`${pathPart}${u.search || ''}${u.hash || ''}`);
    return { host, port, path: fullPath };
  } catch {
    return null;
  }
}

export function extractLoopbackLinksFromText(text: string): PreviewLoopbackLink[] {
  if (!text.trim()) return [];
  const tail = text.length > 8192 ? text.slice(-8192) : text;
  const seen = new Set<string>();
  const out: PreviewLoopbackLink[] = [];
  LOOPBACK_URL_EXTRACT_RE.lastIndex = 0;
  let m: RegExpExecArray | null;
  while ((m = LOOPBACK_URL_EXTRACT_RE.exec(tail)) !== null) {
    const cleaned = m[0].replace(/[.,;:!?)\]`]+$/, '');
    const parsed = parseLocalPreviewUrl(cleaned);
    if (!parsed) continue;
    const key = `${parsed.port}:${parsed.path}`;
    if (!seen.has(key)) {
      seen.add(key);
      out.push(parsed);
    }
  }
  return out;
}

export function latestAssistantPreviewLinks(messages: ChatMessage[]): PreviewLoopbackLink[] {
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i];
    if (m.role === 'assistant' && m.text.trim()) {
      return extractLoopbackLinksFromText(m.text);
    }
  }
  return [];
}

export function isAutoPreviewNoiseTarget(target: PreviewTarget): boolean {
  if (target.source === 'registered') return false;
  if (target.port >= EPHEMERAL_PREVIEW_PORT_START) return true;
  const proc = target.process.trim().toLowerCase();
  if (!proc) return false;
  return (
    AUTO_PREVIEW_NOISE_PROCESSES.has(proc) ||
    proc.startsWith('qemu-system') ||
    proc.startsWith('emulator') ||
    proc.startsWith('language_server')
  );
}

export interface PreviewSuggestion {
  target: PreviewTarget;
  initialPath: string;
  mentionedByAgent: boolean;
}

export function resolveAutoPreviewSuggestion(
  targets: PreviewTarget[],
  activeRemotePort: number | null,
  dismissedPorts: Set<number>,
  recentLinks: PreviewLoopbackLink[],
): PreviewSuggestion | null {
  if (activeRemotePort !== null || targets.length === 0) return null;
  const mentionedPaths = new Map<number, string>();
  const mentionOrder: number[] = [];
  for (const link of recentLinks) {
    mentionedPaths.set(link.port, link.path);
    const idx = mentionOrder.indexOf(link.port);
    if (idx >= 0) mentionOrder.splice(idx, 1);
    mentionOrder.push(link.port);
  }
  const eligible = targets.filter((target) => {
    const mentioned = mentionedPaths.has(target.port);
    return (
      target.listening &&
      !dismissedPorts.has(target.port) &&
      (target.workspaceMatch || mentioned) &&
      (mentioned || !isAutoPreviewNoiseTarget(target))
    );
  });
  if (eligible.length === 0) return null;
  let chosen: PreviewTarget | undefined;
  for (let i = mentionOrder.length - 1; i >= 0; i--) {
    chosen = eligible.find((t) => t.port === mentionOrder[i]);
    if (chosen) break;
  }
  if (!chosen) chosen = eligible[0];
  return {
    target: chosen,
    initialPath: mentionedPaths.get(chosen.port) ?? '/',
    mentionedByAgent: mentionedPaths.has(chosen.port),
  };
}

export function normalizePreviewRouteInput(raw: string): string | null {
  const trimmed = raw.trim();
  if (/[\x00-\x1f\x7f]/.test(trimmed)) return null;
  if (!trimmed) return '/';
  if (trimmed.includes('://') || BARE_LOOPBACK_PREFIX_RE.test(trimmed)) {
    const parsed = parseLocalPreviewUrl(trimmed);
    return parsed ? parsed.path : null;
  }
  if (trimmed.startsWith('//') || /^[A-Za-z][A-Za-z0-9+.-]*:/.test(trimmed)) {
    return null;
  }
  return sanitizePreviewPath(trimmed);
}

export function formatCompactPreviewPath(routePath: string, remotePort: number): string {
  const path = sanitizePreviewPath(routePath);
  const suffix = path === '/' ? '' : path;
  return `:${remotePort}${suffix}`;
}

export function rewritePreviewUrlToRemote(routePath: string, target: Pick<PreviewTarget, 'url'>): string {
  const fallback = target.url.replace(/\/+$/, '');
  const clean = sanitizePreviewPath(routePath);
  const suffix = clean === '/' ? '' : clean;
  return `${fallback}${suffix}`.replace(/[\x00-\x1f\x7f]/g, '').slice(0, 512);
}

export function sanitizeNetworkErrorPath(rawUrl: string | null | undefined, activeLocalPort: number): string {
  const clean = String(rawUrl ?? '').replace(CONTROL_CHARS_RE, '').trim();
  if (!clean) return '';
  const withoutQuery = clean.split('?')[0].split('#')[0];
  const schemeSep = withoutQuery.indexOf('://');
  if (schemeSep < 0) {
    const colon = withoutQuery.indexOf(':');
    if (colon > 0) {
      const opaque = withoutQuery.slice(0, colon).toLowerCase();
      if (['data', 'blob', 'javascript', 'file', 'content', 'about', 'mailto'].includes(opaque)) {
        return `${opaque}:`;
      }
    }
    return sanitizePreviewPath(withoutQuery).slice(0, 160);
  }
  const scheme = withoutQuery.slice(0, schemeSep).toLowerCase();
  if (!['http', 'https', 'ws', 'wss'].includes(scheme)) {
    return `${scheme}:`;
  }
  const afterScheme = withoutQuery.slice(schemeSep + 3);
  const slashIdx = afterScheme.indexOf('/');
  const rawAuth = slashIdx >= 0 ? afterScheme.slice(0, slashIdx) : afterScheme;
  const rawPath = (slashIdx >= 0 ? afterScheme.slice(slashIdx) : '') || '/';
  const atIdx = rawAuth.lastIndexOf('@');
  const cleanAuth = atIdx >= 0 ? rawAuth.slice(atIdx + 1) : rawAuth;
  const scrubbed = `${scheme}://${cleanAuth}${rawPath}`;
  try {
    const u = new URL(scrubbed);
    const host = u.hostname.replace(/^\[/, '').replace(/\]$/, '').toLowerCase();
    const portNum = u.port ? Number.parseInt(u.port, 10) : 0;
    const sameOriginLoopback =
      u.protocol === 'http:' && (host === '127.0.0.1' || host === 'localhost') && portNum === activeLocalPort;
    const path = u.pathname || '/';
    if (sameOriginLoopback) return path.slice(0, 160);
    if (u.protocol && host) {
      const portSuffix = portNum > 0 ? `:${portNum}` : '';
      return `${u.protocol}//${host}${portSuffix}${path}`.slice(0, 160);
    }
    return path.slice(0, 160);
  } catch {
    return scrubbed.slice(0, 160);
  }
}

export function appendConsoleError(
  existing: PreviewConsoleError[],
  message: string,
  source = '',
  line = 0,
  nowMs = Date.now(),
): PreviewConsoleError[] {
  const cleanMsg = cleanInlineField(message, MAX_CONSOLE_ERROR_CHARS);
  if (!cleanMsg) return existing;
  const cleanSource = cleanInlineField(source, 120);
  const prev = existing[existing.length - 1];
  if (prev && prev.message === cleanMsg && prev.source === cleanSource) return existing;
  const next = [...existing, { message: cleanMsg, source: cleanSource, line: Math.max(0, Math.trunc(line)), timestampMs: nowMs }];
  return next.length > MAX_CONSOLE_ERRORS ? next.slice(-MAX_CONSOLE_ERRORS) : next;
}

export function appendNetworkError(
  existing: PreviewNetworkError[],
  method: string,
  rawUrl: string | null | undefined,
  activeLocalPort: number,
  statusCode: number,
  reason = '',
  nowMs = Date.now(),
): PreviewNetworkError[] {
  const cleanPath = sanitizeNetworkErrorPath(rawUrl, activeLocalPort);
  if (!cleanPath) return existing;
  const code = Math.max(0, Math.trunc(statusCode));
  if (code === 404 && cleanPath.toLowerCase() === '/favicon.ico') return existing;
  const cleanMethod = method.trim().toUpperCase().replace(/[^A-Z]/g, '').slice(0, 12) || 'GET';
  const cleanReason = cleanInlineField(reason, 80);
  const prev = existing[existing.length - 1];
  if (prev && prev.method === cleanMethod && prev.path === cleanPath && prev.statusCode === code) {
    return existing;
  }
  const next = [...existing, { method: cleanMethod, path: cleanPath, statusCode: code, reason: cleanReason, timestampMs: nowMs }];
  return next.length > MAX_NETWORK_ERRORS ? next.slice(-MAX_NETWORK_ERRORS) : next;
}

export function formatNetworkErrorSummary(err: PreviewNetworkError): string {
  const method = err.method || 'GET';
  if (err.statusCode > 0) {
    const suffix = err.reason.trim() ? ` ${err.reason.trim()}` : '';
    return `${method} ${err.path} -> ${err.statusCode}${suffix}`;
  }
  const suffix = err.reason.trim() ? ` (${err.reason.trim()})` : '';
  return `${method} ${err.path} -> Network error${suffix}`;
}

export function shortenInspectSource(source: string, workspace = ''): string {
  let clean = cleanInlineField(source, 200);
  if (!clean) return '';
  if (clean.startsWith('file://')) clean = clean.slice('file://'.length);
  clean = clean.replace(/^webpack-internal:\/\/\/[^/]+\/\.\//, '');
  clean = clean.replace(/^\([^)]+\)\/\.\//, '');
  const ws = workspace.trim().replace(/\/+$/, '');
  if (ws && clean.startsWith(`${ws}/`)) {
    clean = clean.slice(ws.length + 1);
  }
  return clean.replace(/^\.\//, '');
}

function isBlockedIPv4Literal(host: string): boolean {
  const m = IPV4_LITERAL_RE.exec(host);
  if (!m) return false;
  const octets = m.slice(1).map((n) => Number.parseInt(n, 10));
  if (octets.some((n) => !Number.isFinite(n) || n < 0 || n > 255)) return true;
  const [a, b, c] = octets;
  if (a === 0 || a === 10 || a === 127 || a >= 224) return true;
  if (a === 100 && b >= 64 && b <= 127) return true;
  if (a === 169 && b === 254) return true;
  if (a === 172 && b >= 16 && b <= 31) return true;
  if (a === 192 && b === 168) return true;
  if (a === 192 && b === 0 && (c === 0 || c === 2)) return true;
  if (a === 198 && (b === 18 || b === 19)) return true;
  if (a === 198 && b === 51 && c === 100) return true;
  if (a === 203 && b === 0 && c === 113) return true;
  return false;
}

export function isBlockedReferenceHost(rawHost: string): boolean {
  const host = rawHost.trim().replace(/^\[/, '').replace(/\]$/, '').replace(/\.$/, '').toLowerCase();
  if (!host) return true;
  if (
    host === 'localhost' ||
    host.endsWith('.localhost') ||
    host.endsWith('.local') ||
    host.endsWith('.internal') ||
    host.endsWith('.home.arpa') ||
    host.endsWith('.lan') ||
    host.endsWith('.localdomain')
  ) {
    return true;
  }
  // Reject non-canonical integer/hex/octal IPv4 tricks and any IPv6 literal client-side.
  if (host.includes(':')) return true;
  if (IPV4_LITERAL_RE.test(host)) return isBlockedIPv4Literal(host);
  if (/^(?:0x[0-9a-f]+|\d+)$/i.test(host)) return true;
  if (!host.includes('.')) return true;
  return false;
}

export function normalizeReferenceUrlInput(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed || trimmed.length > MAX_REFERENCE_URL_CHARS || /[\x00-\x20\x7f]/.test(trimmed)) {
    return null;
  }
  let candidate = trimmed;
  if (!trimmed.includes('://')) {
    if (trimmed.startsWith('//') || REF_SCHEME_PREFIX_RE.test(trimmed)) return null;
    candidate = `https://${trimmed}`;
  }
  try {
    const u = new URL(candidate);
    if (u.protocol !== 'https:' || u.username || u.password) return null;
    if (u.port && u.port !== '443') return null;
    const host = u.hostname.replace(/^\[/, '').replace(/\]$/, '').replace(/\.$/, '').toLowerCase();
    if (isBlockedReferenceHost(host)) return null;
    u.protocol = 'https:';
    u.hostname = host;
    u.port = '';
    u.hash = '';
    if (!u.pathname) u.pathname = '/';
    return u.toString();
  } catch {
    return null;
  }
}

export function formatCompactReferenceUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) return '';
  try {
    const u = new URL(trimmed);
    const host = u.hostname.replace(/^www\./i, '');
    const path = u.pathname === '/' && !u.search ? '' : `${u.pathname}${u.search}`;
    return `${host}${path}`.slice(0, 80);
  } catch {
    return trimmed.replace(/^https?:\/\//i, '').slice(0, 80);
  }
}

export function formatElementStylesSummary(styles?: PreviewElementStyles | null): string {
  if (!styles) return '';
  const parts: string[] = [];
  if (styles.widthPx && styles.heightPx) {
    parts.push(`${Math.round(styles.widthPx)}x${Math.round(styles.heightPx)}px`);
  }
  if (styles.fontFamily || styles.fontSize || styles.fontWeight) {
    const typo = [styles.fontFamily, styles.fontSize, styles.fontWeight ? `w${styles.fontWeight}` : '']
      .filter(Boolean)
      .join(' ');
    if (typo) parts.push(`font: ${typo}`);
  }
  if (styles.lineHeight) parts.push(`lh: ${styles.lineHeight}`);
  if (styles.letterSpacing) parts.push(`ls: ${styles.letterSpacing}`);
  if (styles.color) parts.push(`color: ${styles.color}`);
  if (styles.backgroundColor) parts.push(`bg: ${styles.backgroundColor}`);
  if (styles.backgroundImage) parts.push(`bg-img: ${styles.backgroundImage}`);
  if (styles.borderRadius) parts.push(`radius: ${styles.borderRadius}`);
  if (styles.border) parts.push(`border: ${styles.border}`);
  if (styles.padding) parts.push(`pad: ${styles.padding}`);
  if (styles.boxShadow) parts.push(`shadow: ${styles.boxShadow}`);
  if (styles.display) {
    const layout = styles.gap ? `${styles.display} gap ${styles.gap}` : styles.display;
    parts.push(`layout: ${layout}`);
  } else if (styles.gap) {
    parts.push(`gap: ${styles.gap}`);
  }
  return parts.join(' · ');
}

function parseElementStyles(raw: unknown): PreviewElementStyles | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const o = raw as Record<string, unknown>;
  const widthPx = Number(o.widthPx);
  const heightPx = Number(o.heightPx);
  const styles: PreviewElementStyles = {};
  if (Number.isFinite(widthPx) && widthPx > 0) styles.widthPx = Math.round(widthPx);
  if (Number.isFinite(heightPx) && heightPx > 0) styles.heightPx = Math.round(heightPx);
  const pick = (k: keyof PreviewElementStyles, maxLen: number) => {
    const v = cleanInlineField(o[k], maxLen);
    if (v) (styles as Record<string, string>)[k] = v;
  };
  pick('color', 40);
  pick('backgroundColor', 40);
  pick('backgroundImage', 120);
  pick('fontFamily', 60);
  pick('fontSize', 24);
  pick('fontWeight', 16);
  pick('lineHeight', 24);
  pick('letterSpacing', 24);
  pick('borderRadius', 48);
  pick('border', 64);
  pick('padding', 48);
  pick('boxShadow', 120);
  pick('display', 24);
  pick('gap', 24);
  return Object.keys(styles).length > 0 ? styles : undefined;
}

export function parseInspectedElementPayload(raw: unknown): PreviewInspectedElement | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const obj = raw as Record<string, unknown>;
  const b = obj.bounds && typeof obj.bounds === 'object' ? (obj.bounds as Record<string, unknown>) : null;
  if (!b) return null;
  const x = Number(b.x);
  const y = Number(b.y);
  const w = Number(b.w);
  const h = Number(b.h);
  if (!Number.isFinite(x) || !Number.isFinite(y) || !Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0) {
    return null;
  }
  const left = Math.max(0, Math.min(0.99, x));
  const top = Math.max(0, Math.min(0.99, y));
  const clampedW = Math.max(0.01, Math.min(1 - left, w));
  const clampedH = Math.max(0.01, Math.min(1 - top, h));
  const tag = cleanInlineField(obj.tag, 24);
  const selector = cleanInlineField(obj.selector, 180);
  const component = cleanInlineField(obj.component, 80);
  const source = cleanInlineField(obj.source, 200);
  const textSnippet = cleanInlineField(obj.textSnippet ?? obj.text_snippet, 80);
  const isReference = Boolean(obj.isReference);
  const styles = parseElementStyles(obj.styles);
  if (!tag && !selector && !component) return null;
  return {
    tag,
    selector,
    component,
    source,
    textSnippet,
    bounds: { x: left, y: top, w: clampedW, h: clampedH },
    ...(isReference ? { isReference: true } : {}),
    ...(styles ? { styles } : {}),
  };
}

export function inspectedElementDisplayTitle(el: PreviewInspectedElement): string {
  if (el.isReference && el.tag) return `<${el.tag}>`;
  if (el.component) return `<${el.component} />`;
  if (el.selector) return el.selector;
  if (el.tag) return `<${el.tag}>`;
  return 'Selected element';
}

export function formatInspectedElementLine(el: PreviewInspectedElement, workspace = ''): string {
  if (el.isReference) {
    let out = `Reference element: ${inspectedElementDisplayTitle(el)}`;
    if (el.selector && el.selector !== inspectedElementDisplayTitle(el)) {
      out += ` · selector: ${el.selector}`;
    }
    if (el.textSnippet) {
      out += ` · untrusted_text: <<<${el.textSnippet.replace(/>>>|<<</g, '')}>>>`;
    }
    const styleSummary = formatElementStylesSummary(el.styles);
    if (styleSummary) {
      out += `\nComputed styles: ${styleSummary}`;
    }
    return out;
  }
  const shortSource = shortenInspectSource(el.source, workspace);
  let out = `Target element: ${inspectedElementDisplayTitle(el)}`;
  if (shortSource) out += ` (${shortSource})`;
  if (el.selector && el.selector !== inspectedElementDisplayTitle(el)) {
    out += ` · selector: ${el.selector}`;
  }
  if (el.textSnippet) {
    out += ` · untrusted_text: <<<${el.textSnippet.replace(/>>>|<<</g, '')}>>>`;
  }
  return out;
}

export function computeAnnotationBounds(
  strokes: PreviewAnnotationStroke[],
  padding = 0.015,
): PreviewNormalizedBounds | null {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  let count = 0;
  for (const stroke of strokes) {
    for (const pt of stroke.points) {
      if (!Number.isFinite(pt.x) || !Number.isFinite(pt.y)) continue;
      const cx = Math.max(0, Math.min(1, pt.x));
      const cy = Math.max(0, Math.min(1, pt.y));
      minX = Math.min(minX, cx);
      minY = Math.min(minY, cy);
      maxX = Math.max(maxX, cx);
      maxY = Math.max(maxY, cy);
      count++;
    }
  }
  if (count === 0) return null;
  const pad = Math.max(0, Math.min(0.1, padding));
  const left = Math.max(0, Math.min(0.99, minX - pad));
  const top = Math.max(0, Math.min(0.99, minY - pad));
  const right = Math.max(Math.min(1, left + 0.01), Math.min(1, maxX + pad));
  const bottom = Math.max(Math.min(1, top + 0.01), Math.min(1, maxY + pad));
  return {
    x: left,
    y: top,
    w: Math.max(0.01, Math.min(1 - left, right - left)),
    h: Math.max(0.01, Math.min(1 - top, bottom - top)),
  };
}

export interface PreviewAnnotationPayload {
  uploadedPath: string;
  pageUrl: string;
  viewport: string;
  bounds: PreviewNormalizedBounds | null;
  comment: string;
  voiceTranscript?: string;
  consoleErrors?: string[];
  networkErrors?: string[];
  inspectedElement?: PreviewInspectedElement | null;
  workspace?: string;
  mode?: PreviewStudioMode;
}

function buildAnnotationContextText(payload: PreviewAnnotationPayload): string {
  const isRef = payload.mode === 'reference';
  const blocks: string[] = [];
  if (isRef) {
    blocks.push(REFERENCE_FRAMING_PREFIX);
    if (payload.inspectedElement) {
      const refEl = payload.inspectedElement.isReference
        ? payload.inspectedElement
        : { ...payload.inspectedElement, isReference: true };
      blocks.push(formatInspectedElementLine(refEl, payload.workspace));
    } else if (!payload.comment.trim() && !(payload.voiceTranscript ?? '').trim()) {
      blocks.push(DEFAULT_REFERENCE_FALLBACK);
    }
    return blocks.join('\n\n');
  }
  if (payload.inspectedElement) {
    blocks.push(formatInspectedElementLine(payload.inspectedElement, payload.workspace));
  }
  const cErrs = (payload.consoleErrors ?? []).slice(0, 5).map((s) => `- ${s.trim().slice(0, MAX_CONSOLE_ERROR_CHARS)}`);
  if (cErrs.length > 0) {
    blocks.push(`Console errors:\n${cErrs.join('\n')}`);
  }
  const nErrs = (payload.networkErrors ?? []).slice(0, 5).map((s) => `- ${s.trim().slice(0, MAX_NETWORK_ERROR_CHARS)}`);
  if (nErrs.length > 0) {
    blocks.push(`Network errors:\n${nErrs.join('\n')}`);
  }
  if (blocks.length > 0) return blocks.join('\n\n');
  if (!payload.comment.trim() && !(payload.voiceTranscript ?? '').trim()) {
    return DEFAULT_ANNOTATION_FALLBACK;
  }
  return '';
}

export function buildPreviewAnnotationParts(payload: PreviewAnnotationPayload): InputPart[] {
  const parts: InputPart[] = [];
  const trimmedComment = payload.comment.trim();
  const cleanVoice = (payload.voiceTranscript ?? '').trim();
  if (trimmedComment) {
    parts.push({ type: 'text', text: trimmedComment });
  } else if (cleanVoice) {
    parts.push({ type: 'voice_note', transcript: cleanVoice });
  }
  const contextNote = buildAnnotationContextText(payload);
  const effectiveBounds = payload.bounds ?? payload.inspectedElement?.bounds ?? null;
  const annotationPart: InputPart = {
    type: 'annotation',
    path: payload.uploadedPath,
    ...(payload.mode === 'reference' ? { kind: 'reference' as const } : {}),
  };
  if (contextNote) annotationPart.text = contextNote;
  const cleanUrl = payload.pageUrl.replace(/[\x00-\x1f\x7f]/g, '').trim().slice(0, 512);
  if (cleanUrl) annotationPart.url = cleanUrl;
  const cleanViewport = payload.viewport.replace(/[\x00-\x1f\x7f]/g, '').trim().slice(0, 64);
  if (cleanViewport) annotationPart.viewport = cleanViewport;
  if (effectiveBounds) annotationPart.bounds = effectiveBounds;
  parts.push(annotationPart);

  if (trimmedComment && cleanVoice) {
    parts.push({ type: 'voice_note', transcript: cleanVoice });
  }
  return parts;
}

export function formatLocalPreviewDisplayText(payload: PreviewAnnotationPayload): string {
  const blocks: string[] = [];
  const trimmedComment = payload.comment.trim();
  const cleanVoice = (payload.voiceTranscript ?? '').trim();
  if (trimmedComment) {
    blocks.push(trimmedComment);
  } else if (cleanVoice) {
    blocks.push(`[Voice note] ${cleanVoice}`);
  }
  const effectiveBounds = payload.bounds ?? payload.inspectedElement?.bounds ?? null;
  const headerParts = [payload.mode === 'reference' ? '[UI Reference annotation' : '[Visual annotation'];
  const cleanUrl = payload.pageUrl.trim();
  if (cleanUrl) headerParts.push(`url=${cleanUrl}`);
  if (effectiveBounds) {
    headerParts.push(
      `region=(${effectiveBounds.x.toFixed(2)},${effectiveBounds.y.toFixed(2)},${effectiveBounds.w.toFixed(2)},${effectiveBounds.h.toFixed(2)})`,
    );
  }
  const cleanViewport = payload.viewport.trim();
  if (cleanViewport) headerParts.push(`viewport=${cleanViewport}`);
  const header = `${headerParts.join(' ')}]`;
  const note = buildAnnotationContextText(payload);
  blocks.push(note ? `${header} ${note}` : header);
  if (trimmedComment && cleanVoice) {
    blocks.push(`[Voice note] ${cleanVoice}`);
  }
  return blocks.join('\n\n');
}

export function explainPreviewError(detail: string): string {
  const d = detail.toLowerCase();
  if (d.includes('reserved by modex') || d.includes('system daemons')) {
    return 'That port is reserved by Modex or local host services. Choose your app dev-server port instead.';
  }
  if (d.includes('loopback')) {
    return 'Preview only supports local host loopback servers (127.0.0.1, localhost, or ::1).';
  }
  if (d.includes('registry limit')) {
    return 'Preview target limit reached (32). Remove an unused server before adding another.';
  }
  if (d.includes('forwarding') || d.includes('administratively prohibited')) {
    return 'SSH local port forwarding was refused by the host. Check AllowTcpForwarding in sshd_config.';
  }
  if (d.includes('disconnected') || d.includes('not ready')) {
    return 'Reconnect to the host before opening live preview.';
  }
  return detail.trim() || 'Preview request failed. Check that your dev server is running on the host and try again.';
}

export async function composeAnnotatedCanvasBlob(
  imageSrc: string,
  strokes: PreviewAnnotationStroke[],
): Promise<{ blob: Blob; filename: string; width: number; height: number }> {
  const img = await new Promise<HTMLImageElement>((resolve, reject) => {
    const el = new Image();
    el.onload = () => resolve(el);
    el.onerror = () => reject(new Error('Failed loading captured preview frame'));
    el.src = imageSrc;
  });
  const srcW = Math.max(1, img.naturalWidth || img.width || 1280);
  const srcH = Math.max(1, img.naturalHeight || img.height || 720);
  const maxEdge = Math.max(srcW, srcH);
  const scale = maxEdge > MAX_ANNOTATION_EDGE_PX ? MAX_ANNOTATION_EDGE_PX / maxEdge : 1;
  const outW = Math.max(1, Math.round(srcW * scale));
  const outH = Math.max(1, Math.round(srcH * scale));

  const canvas = document.createElement('canvas');
  canvas.width = outW;
  canvas.height = outH;
  const ctx = canvas.getContext('2d');
  if (!ctx) throw new Error('Canvas 2D context unavailable');
  ctx.drawImage(img, 0, 0, outW, outH);

  const refDim = Math.max(outW, outH);
  for (const stroke of strokes) {
    if (stroke.points.length === 0) continue;
    const widthPx = Math.max(4, Math.min(18, (stroke.strokeWidthFraction ?? 0.008) * refDim));
    ctx.lineCap = 'round';
    ctx.lineJoin = 'round';
    if (stroke.points.length === 1) {
      const cx = Math.max(0, Math.min(1, stroke.points[0].x)) * outW;
      const cy = Math.max(0, Math.min(1, stroke.points[0].y)) * outH;
      ctx.fillStyle = 'rgba(17, 17, 27, 0.8)';
      ctx.beginPath();
      ctx.arc(cx, cy, widthPx * 0.85 + 2.5, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = stroke.colorHex;
      ctx.beginPath();
      ctx.arc(cx, cy, widthPx * 0.85, 0, Math.PI * 2);
      ctx.fill();
      continue;
    }
    const drawPath = () => {
      ctx.beginPath();
      stroke.points.forEach((pt, idx) => {
        const px = Math.max(0, Math.min(1, pt.x)) * outW;
        const py = Math.max(0, Math.min(1, pt.y)) * outH;
        if (idx === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      });
    };
    ctx.strokeStyle = 'rgba(17, 17, 27, 0.8)';
    ctx.lineWidth = widthPx + 5;
    drawPath();
    ctx.stroke();

    ctx.strokeStyle = stroke.colorHex;
    ctx.lineWidth = widthPx;
    drawPath();
    ctx.stroke();
  }

  const toBlob = (type: string, quality?: number) =>
    new Promise<Blob>((resolve, reject) => {
      canvas.toBlob(
        (b) => (b ? resolve(b) : reject(new Error(`Failed encoding ${type}`))),
        type,
        quality,
      );
    });

  const pngBlob = await toBlob('image/png');
  if (pngBlob.size <= MAX_PNG_BYTES) {
    return { blob: pngBlob, filename: 'preview-annotation.png', width: outW, height: outH };
  }
  const jpgBlob = await toBlob('image/jpeg', 0.9);
  return { blob: jpgBlob, filename: 'preview-annotation.jpg', width: outW, height: outH };
}
