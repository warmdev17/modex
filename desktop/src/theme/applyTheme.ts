import type { ITheme } from '@xterm/xterm';
import { lerpHex, rgba, type ModexPalette, type SyntaxPalette } from './catalog';

export type UIFontChoice = 'roboto' | 'inter' | 'system';
export type MonoFontChoice = 'jetbrains-mono' | 'fira-code' | 'system-mono';
export type ChatWidthChoice = 'standard' | 'wide' | 'full';
export type DensityChoice = 'comfortable' | 'compact';
export type SidebarPositionChoice = 'left' | 'right';

export interface DesktopDisplaySettings {
  zoom: number;
  uiFont: UIFontChoice;
  uiFontSize: number;
  monoFont: MonoFontChoice;
  monoFontSize: number;
  terminalFontSize: number;
  chatWidth: ChatWidthChoice;
  density: DensityChoice;
  sidebarPosition: SidebarPositionChoice;
  transparentComposer: boolean;
}

function clampNum(v: number, min: number, max: number): number {
  if (!Number.isFinite(v)) return min;
  return Math.max(min, Math.min(max, v));
}

export function resolveUIFontStack(font: UIFontChoice): string {
  switch (font) {
    case 'inter':
      return "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif";
    case 'system':
      return "system-ui, -apple-system, 'Segoe UI', sans-serif";
    case 'roboto':
    default:
      return "'Roboto', system-ui, -apple-system, 'Segoe UI', sans-serif";
  }
}

export function resolveMonoFontStack(font: MonoFontChoice): string {
  switch (font) {
    case 'fira-code':
      return "'Fira Code', ui-monospace, 'Cascadia Mono', 'SF Mono', Menlo, Consolas, monospace";
    case 'system-mono':
      return "ui-monospace, 'SF Mono', Menlo, Consolas, monospace";
    case 'jetbrains-mono':
    default:
      return "'JetBrains Mono', ui-monospace, 'Cascadia Mono', 'SF Mono', Menlo, Consolas, monospace";
  }
}

export function resolveChatMaxWidth(chatWidth: ChatWidthChoice): string {
  switch (chatWidth) {
    case 'standard':
      return '840px';
    case 'full':
      return '100%';
    case 'wide':
    default:
      return '1120px';
  }
}

/**
 * Applies desktop typography, zoom scaling, chat viewport width, density, and
 * shell flags via CSS custom properties and data attributes so portaled popovers'
 * getBoundingClientRect() coordinates remain accurate (avoiding CSS zoom quirks).
 */
export function applyDesktopDisplaySettings(settings: DesktopDisplaySettings): void {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  const zoomPct = clampNum(settings.zoom, 80, 150);
  const scale = zoomPct / 100;
  const uiBase = clampNum(settings.uiFontSize, 12, 18);
  const monoBase = clampNum(settings.monoFontSize, 11, 17);
  const compact = settings.density === 'compact';

  const vars: Record<string, string> = {
    '--mx-zoom-scale': scale.toFixed(3),
    '--mx-font-sans': resolveUIFontStack(settings.uiFont),
    '--mx-font-mono': resolveMonoFontStack(settings.monoFont),
    '--mx-ui-size': `${(uiBase * scale).toFixed(2)}px`,
    '--mx-ui-btn': `${(Math.max(11, uiBase * 0.93) * scale).toFixed(2)}px`,
    '--mx-ui-sm': `${Math.max(10, uiBase * 0.86 * scale).toFixed(2)}px`,
    '--mx-ui-xs': `${Math.max(9.5, uiBase * 0.785 * scale).toFixed(2)}px`,
    '--mx-ui-title': `${(16 * scale).toFixed(2)}px`,
    '--mx-mono-size': `${(monoBase * scale).toFixed(2)}px`,
    '--mx-chat-max-width': resolveChatMaxWidth(settings.chatWidth),
    '--mx-topbar-height': `${Math.round((compact ? 46 : 52) * scale)}px`,
  };

  for (const [key, value] of Object.entries(vars)) {
    root.style.setProperty(key, value);
  }
  root.dataset.mxDensity = settings.density;
  root.dataset.mxSidebarPosition = settings.sidebarPosition;
  root.dataset.mxTransparentComposer = settings.transparentComposer ? 'true' : 'false';
}

export const SELECTION_STYLE_ID = 'mx-selection-style';

export function resolveSelectionBackground(palette: ModexPalette): string {
  return rgba(palette.accent, palette.isDark ? 0.32 : 0.28);
}

export function buildXtermTheme(palette: ModexPalette, syntax: SyntaxPalette): ITheme {
  return {
    background: palette.crust,
    foreground: palette.text,
    cursor: palette.accent,
    cursorAccent: palette.crust,
    selectionBackground: resolveSelectionBackground(palette),
    black: palette.crust,
    red: palette.danger,
    green: palette.success,
    yellow: palette.warning,
    blue: syntax.function,
    magenta: syntax.annotation,
    cyan: syntax.operator,
    white: palette.subtext,
    brightBlack: palette.overlay,
    brightRed: palette.danger,
    brightGreen: palette.success,
    brightYellow: palette.caution,
    brightBlue: palette.accent,
    brightMagenta: palette.planAccent,
    brightCyan: syntax.operator,
    brightWhite: palette.text,
  };
}

export function applyThemeVariables(palette: ModexPalette, syntax: SyntaxPalette): void {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  const selectionBg = resolveSelectionBackground(palette);
  const controlTrack = !palette.isDark
    ? palette.crust
    : palette.crust === palette.base
      ? palette.base
      : palette.crust;
  const controlThumb = !palette.isDark ? palette.base : palette.surface;
  const cardControlSurface = !palette.isDark ? palette.base : palette.surface;
  const primaryContainer = lerpHex(palette.base, palette.accent, palette.isDark ? 0.22 : 0.14);
  const errorContainer = lerpHex(palette.base, palette.danger, palette.isDark ? 0.22 : 0.14);
  const planContainer = lerpHex(palette.base, palette.planAccent, palette.isDark ? 0.20 : 0.14);
  const pressTint = palette.isDark ? 'rgba(255, 255, 255, 0.08)' : 'rgba(0, 0, 0, 0.06)';
  const hoverTint = palette.isDark ? 'rgba(255, 255, 255, 0.04)' : 'rgba(0, 0, 0, 0.04)';
  const surfaceVariant = lerpHex(palette.surface, palette.text, palette.isDark ? 0.08 : 0.06);
  const outlineTint = lerpHex(palette.hairline, palette.overlay, palette.isDark ? 0.45 : 0.35);

  const vars: Record<string, string> = {
    '--mx-base': palette.base,
    '--mx-mantle': palette.mantle,
    '--mx-crust': palette.crust,
    '--mx-surface': palette.surface,
    '--mx-surface1': palette.hairline,
    '--mx-surface-variant': surfaceVariant,
    '--mx-overlay': palette.overlay,
    '--mx-hairline': palette.hairline,
    '--mx-outline': outlineTint,
    '--mx-text': palette.text,
    '--mx-subtext': palette.subtext,
    '--mx-accent': palette.accent,
    '--mx-on-accent': palette.onAccent,
    '--mx-plan': palette.planAccent,
    '--mx-on-plan': palette.isDark ? '#11111B' : '#FFFFFF',
    '--mx-danger': palette.danger,
    '--mx-on-danger': palette.isDark ? '#11111B' : '#FFFFFF',
    '--mx-success': palette.success,
    '--mx-warning': palette.warning,
    '--mx-caution': palette.caution,
    '--mx-primary-container': primaryContainer,
    '--mx-selection-bg': selectionBg,
    '--mx-error-container': errorContainer,
    '--mx-plan-container': planContainer,
    '--mx-diff-add-bg': palette.diffAddBg,
    '--mx-diff-del-bg': palette.diffDelBg,
    '--mx-control-track': controlTrack,
    '--mx-control-thumb': controlThumb,
    '--mx-card-control': cardControlSurface,
    '--mx-hover': hoverTint,
    '--mx-press': pressTint,
    '--mx-syn-keyword': syntax.keyword,
    '--mx-syn-string': syntax.string,
    '--mx-syn-number': syntax.number,
    '--mx-syn-comment': syntax.comment,
    '--mx-syn-type': syntax.type,
    '--mx-syn-diff-add': syntax.diffAdd,
    '--mx-syn-diff-del': syntax.diffDel,
    '--mx-syn-diff-hunk': syntax.diffHunk,
    '--mx-syn-function': syntax.function,
    '--mx-syn-annotation': syntax.annotation,
    '--mx-syn-operator': syntax.operator,
  };

  for (const [key, value] of Object.entries(vars)) {
    root.style.setProperty(key, value);
  }
  if (document.head) {
    const existing = document.getElementById(SELECTION_STYLE_ID);
    let styleEl: HTMLStyleElement | null = null;
    if (existing instanceof HTMLStyleElement) {
      styleEl = existing;
    } else if (!existing) {
      styleEl = document.createElement('style');
      styleEl.id = SELECTION_STYLE_ID;
      document.head.appendChild(styleEl);
    }
    if (styleEl) {
      styleEl.textContent = `::selection, input::selection, textarea::selection { background-color: ${selectionBg}; }`;
    }
  }
  root.style.colorScheme = palette.isDark ? 'dark' : 'light';
  document.body.style.backgroundColor = palette.base;
  document.body.style.color = palette.text;
}
