import type { DesktopKeybindings } from './types';

export type DesktopKeybindingAction = keyof DesktopKeybindings;

export const DESKTOP_KEYBINDING_KEYS: readonly DesktopKeybindingAction[] = [
  'palette',
  'toggle_sidebar',
  'toggle_inspector',
  'toggle_terminal',
  'toggle_preview',
  'toggle_split_pane',
  'toggle_mode',
  'toggle_detail',
  'zoom_in',
  'zoom_out',
  'zoom_reset',
] as const;

export const VISIBLE_DESKTOP_KEYBINDING_KEYS: DesktopKeybindingAction[] =
  DESKTOP_KEYBINDING_KEYS.filter((k) => k !== 'toggle_detail');

export const DEFAULT_DESKTOP_KEYBINDINGS: DesktopKeybindings = {
  palette: 'ctrl+k',
  toggle_sidebar: 'ctrl+b',
  toggle_inspector: 'ctrl+i',
  toggle_terminal: 'ctrl+`',
  toggle_preview: 'ctrl+shift+l',
  toggle_split_pane: 'ctrl+\\',
  toggle_mode: 'ctrl+m',
  toggle_detail: 'ctrl+d',
  zoom_in: 'ctrl+=',
  zoom_out: 'ctrl+-',
  zoom_reset: 'ctrl+0',
};

const ALLOWED_CTRL_RE = /^[a-z0-9[\]`=\-/\\;',.]$/;
const FUNCTION_KEY_RE = /^f([1-9]|1[0-2])$/;

function isAllowedCtrlChar(ch: string): boolean {
  return ch.length === 1 && ALLOWED_CTRL_RE.test(ch);
}

/**
 * Normalizes and validates a Desktop shortcut string identically to Go's
 * internal/clientconfig.NormalizeKeySpec so values always round-trip cleanly.
 */
export function normalizeKeySpec(raw: string): string | null {
  const s = String(raw ?? '').trim().toLowerCase();
  if (!s || /\s/.test(s)) return null;

  if (s === 'shift+tab' || s === 'alt+enter') return s;
  if (s === 'ctrl+c' || s === 'esc' || s === 'escape' || s === 'enter' || s === 'tab') {
    return null;
  }
  if (FUNCTION_KEY_RE.test(s)) return s;

  if (s.startsWith('ctrl+shift+')) {
    const key = s.slice('ctrl+shift+'.length);
    return isAllowedCtrlChar(key) ? `ctrl+shift+${key}` : null;
  }

  if (s.startsWith('ctrl+')) {
    const key = s.slice('ctrl+'.length);
    if (key === 'plus') return 'ctrl+=';
    if (key === 'c') return null;
    return isAllowedCtrlChar(key) ? `ctrl+${key}` : null;
  }

  if (s.startsWith('alt+')) {
    const key = s.slice('alt+'.length);
    return key.length === 1 && key >= 'a' && key <= 'z' ? `alt+${key}` : null;
  }

  return null;
}

export function normalizeDesktopKeybindings(
  raw?: Partial<DesktopKeybindings> | null,
): DesktopKeybindings {
  const src = raw ?? {};
  const out = { ...DEFAULT_DESKTOP_KEYBINDINGS };
  for (const action of DESKTOP_KEYBINDING_KEYS) {
    const val = src[action];
    if (typeof val === 'string') {
      const norm = normalizeKeySpec(val);
      if (norm) out[action] = norm;
    }
  }
  return out;
}

const CODE_CHAR_MAP: Record<string, string> = {
  Equal: '=',
  Minus: '-',
  Backquote: '`',
  BracketLeft: '[',
  BracketRight: ']',
  Backslash: '\\',
  Semicolon: ';',
  Quote: "'",
  Comma: ',',
  Period: '.',
  Slash: '/',
  NumpadAdd: '=',
  NumpadSubtract: '-',
};

function resolveBaseKey(
  e: Pick<KeyboardEvent, 'key' | 'code'>,
): string | null {
  const code = e.code || '';
  if (code.startsWith('Key') && code.length === 4) {
    return code.slice(3).toLowerCase();
  }
  if (code.startsWith('Digit') && code.length === 6) {
    return code.slice(5);
  }
  if (code.startsWith('Numpad') && code.length === 7 && code[6] >= '0' && code[6] <= '9') {
    return code[6];
  }
  if (code in CODE_CHAR_MAP) {
    return CODE_CHAR_MAP[code];
  }

  const key = (e.key || '').toLowerCase();
  if (key === '+') return '=';
  if (key === '_') return '-';
  if (key === '~') return '`';
  if (key.length === 1) return key;
  return null;
}

/**
 * Converts a live KeyboardEvent into a canonical shortcut spec accepted by
 * normalizeKeySpec, or null if the key combination is modifier-only or disallowed.
 */
export function eventToKeySpec(
  e: Pick<KeyboardEvent, 'key' | 'code' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey'>,
): string | null {
  const rawKey = (e.key || '').trim();
  if (
    rawKey === 'Control' ||
    rawKey === 'Meta' ||
    rawKey === 'Shift' ||
    rawKey === 'Alt' ||
    rawKey === 'AltGraph' ||
    rawKey === 'CapsLock' ||
    rawKey === 'OS' ||
    rawKey === 'Super'
  ) {
    return null;
  }

  if (
    e.shiftKey &&
    !e.ctrlKey &&
    !e.metaKey &&
    !e.altKey &&
    (rawKey === 'Tab' || rawKey === 'ISO_Left_Tab' || e.code === 'Tab')
  ) {
    return 'shift+tab';
  }

  if (
    e.altKey &&
    !e.ctrlKey &&
    !e.metaKey &&
    !e.shiftKey &&
    (rawKey === 'Enter' || e.code === 'Enter')
  ) {
    return 'alt+enter';
  }

  if (!e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && FUNCTION_KEY_RE.test(rawKey.toLowerCase())) {
    return rawKey.toLowerCase();
  }

  const base = resolveBaseKey(e);
  if (!base) return null;

  if (e.ctrlKey || e.metaKey) {
    if (e.altKey) return null;
    if (e.shiftKey) return normalizeKeySpec(`ctrl+shift+${base}`);
    return normalizeKeySpec(`ctrl+${base}`);
  }

  if (e.altKey && !e.shiftKey) {
    return normalizeKeySpec(`alt+${base}`);
  }

  return null;
}

export function matchesKeySpec(
  e: Pick<KeyboardEvent, 'key' | 'code' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey'>,
  spec: string,
  allowShiftedPlus = false,
): boolean {
  const norm = normalizeKeySpec(spec);
  if (!norm) return false;
  const evSpec = eventToKeySpec(e);
  if (evSpec === norm) return true;
  // On US keyboards pressing Ctrl++ requires Shift+= (key === '+'); opt in when ctrl+shift+= is unbound.
  if (allowShiftedPlus && norm === 'ctrl+=' && (e.ctrlKey || e.metaKey) && !e.altKey && (e.key === '+' || e.code === 'NumpadAdd')) {
    return true;
  }
  return false;
}

export function isMacPlatform(): boolean {
  if (typeof navigator === 'undefined') return false;
  const info = `${navigator.platform ?? ''} ${navigator.userAgent ?? ''}`;
  return /mac|iphone|ipad|ipod/i.test(info);
}

export function formatKeySpecLabel(spec: string, mac = isMacPlatform()): string {
  const norm = normalizeKeySpec(spec) ?? spec.trim().toLowerCase();
  if (!norm) return '';
  return norm
    .split('+')
    .map((part) => {
      if (part === 'ctrl') return mac ? 'Cmd' : 'Ctrl';
      if (part === 'shift') return 'Shift';
      if (part === 'alt') return 'Alt';
      if (part === 'tab') return 'Tab';
      if (part === 'enter') return 'Enter';
      if (FUNCTION_KEY_RE.test(part)) return part.toUpperCase();
      return part.length === 1 ? part.toUpperCase() : part;
    })
    .join('+');
}

export function findKeybindingConflict(
  bindings: DesktopKeybindings,
  action: DesktopKeybindingAction,
  candidateSpec: string,
): DesktopKeybindingAction | null {
  const norm = normalizeKeySpec(candidateSpec);
  if (!norm) return null;
  for (const key of DESKTOP_KEYBINDING_KEYS) {
    if (key === action) continue;
    if (normalizeKeySpec(bindings[key]) === norm) {
      return key;
    }
  }
  return null;
}
