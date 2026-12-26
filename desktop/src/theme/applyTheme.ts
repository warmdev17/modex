import type { ITheme } from '@xterm/xterm';
import type { UIStyle } from '../lib/types';
import { lerpHex, rgba, type ModexPalette, type SyntaxPalette } from './catalog';

export type { UIStyle };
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
  uiStyle?: UIStyle;
  enhancedEffects?: boolean;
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
  root.dataset.uiStyle = settings.uiStyle === 'basic' ? 'basic' : 'glassy';
  root.dataset.enhancedEffects = settings.enhancedEffects === false ? 'false' : 'true';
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
  const surfacePress = palette.isDark ? lerpHex(palette.surface, palette.text, 0.14) : lerpHex(palette.surface, '#000000', 0.11);
  const mantlePress = palette.isDark ? lerpHex(palette.mantle, palette.text, 0.09) : lerpHex(palette.mantle, '#000000', 0.10);
  const basePress = palette.isDark ? lerpHex(palette.base, palette.text, 0.09) : lerpHex(palette.base, '#000000', 0.09);
  const cardControlPress = palette.isDark ? surfacePress : basePress;
  const primaryContainerPress = palette.isDark
    ? lerpHex(primaryContainer, palette.text, 0.12)
    : lerpHex(primaryContainer, '#000000', 0.09);
  const planContainerPress = palette.isDark
    ? lerpHex(planContainer, palette.text, 0.12)
    : lerpHex(planContainer, '#000000', 0.09);
  const notifBg = palette.isDark ? palette.mantle : palette.base;
  const notifHover = palette.isDark ? lerpHex(notifBg, palette.text, 0.06) : lerpHex(notifBg, '#000000', 0.04);
  const notifPress = palette.isDark ? mantlePress : basePress;
  const outlineTint = lerpHex(palette.hairline, palette.overlay, palette.isDark ? 0.45 : 0.35);
  const claudeBrand = palette.isDark ? '#D97757' : '#B54925';
  const isOled = palette.id === 'oled-black' || palette.base.toUpperCase() === '#000000';
  const glassAuraA = rgba(palette.accent, isOled ? 0.10 : palette.isDark ? 0.14 : 0.12);
  const glassAuraB = rgba(syntax.operator, isOled ? 0.07 : palette.isDark ? 0.10 : 0.09);
  const glassAuraC = rgba(palette.overlay, palette.isDark ? 0.08 : 0.05);
  const glassChromeBg = palette.isDark ? rgba(palette.mantle, 0.68) : rgba(palette.base, 0.72);
  const glassCardBg = palette.isDark
    ? rgba(lerpHex(palette.surface, palette.mantle, 0.5), 0.62)
    : rgba(palette.base, 0.78);
  const glassCardWellBg = palette.isDark ? rgba(palette.crust, 0.56) : rgba(palette.mantle, 0.66);
  const glassControlBg = palette.isDark ? rgba(palette.surface, 0.62) : rgba(palette.base, 0.82);
  const glassControlHoverBg = palette.isDark
    ? rgba(lerpHex(palette.surface, palette.text, 0.04), 0.82)
    : rgba(lerpHex(palette.base, '#FFFFFF', 0.35), 0.90);
  const glassInnerControlBg = palette.isDark
    ? rgba(lerpHex(palette.surface, '#FFFFFF', 0.08), 0.20)
    : rgba('#FFFFFF', 0.54);
  const glassInnerControlHoverBg = palette.isDark
    ? rgba(lerpHex(palette.surface, '#FFFFFF', 0.14), 0.28)
    : rgba('#FFFFFF', 0.76);
  const glassInnerControlActiveBg = palette.isDark
    ? rgba(lerpHex(palette.surface, '#FFFFFF', 0.08), 0.44)
    : rgba(lerpHex(palette.base, '#000000', 0.08), 0.68);
  const glassActivePillBg = palette.isDark
    ? rgba(lerpHex(palette.surface, palette.text, 0.04), 0.86)
    : rgba('#FFFFFF', 0.88);
  const glassSurfaceBg = palette.isDark ? rgba(palette.surface, 0.82) : rgba(palette.base, 0.88);
  const glassModalBg = rgba(palette.base, palette.isDark ? 0.86 : 0.90);
  const glassModalChromeBg = rgba(palette.mantle, palette.isDark ? 0.38 : 0.42);
  const glassNotifBg = palette.isDark ? rgba(palette.mantle, 0.84) : rgba(palette.base, 0.88);
  const glassBackdropScrim = palette.isDark ? 'rgba(0, 0, 0, 0.44)' : 'rgba(15, 23, 42, 0.24)';
  const glassBorder = palette.isDark ? rgba(palette.text, 0.14) : rgba(palette.text, 0.11);
  const glassBorderTop = palette.isDark ? 'rgba(255, 255, 255, 0.20)' : 'rgba(255, 255, 255, 0.92)';
  const glassBorderAccent = rgba(palette.accent, palette.isDark ? 0.48 : 0.42);
  const glassHighlight = palette.isDark ? 'rgba(255, 255, 255, 0.14)' : 'rgba(255, 255, 255, 0.78)';
  const glassHighlightSoft = palette.isDark ? 'rgba(255, 255, 255, 0.06)' : 'rgba(255, 255, 255, 0.48)';
  const glassSheen = palette.isDark
    ? 'linear-gradient(180deg, rgba(255, 255, 255, 0.075) 0%, rgba(255, 255, 255, 0.015) 42%, rgba(255, 255, 255, 0) 100%)'
    : 'linear-gradient(180deg, rgba(255, 255, 255, 0.50) 0%, rgba(255, 255, 255, 0.12) 48%, rgba(255, 255, 255, 0) 100%)';
  const glassBtnSheen = palette.isDark
    ? 'linear-gradient(180deg, rgba(255, 255, 255, 0.22) 0%, rgba(255, 255, 255, 0.04) 48%, rgba(0, 0, 0, 0.06) 100%)'
    : 'linear-gradient(180deg, rgba(255, 255, 255, 0.28) 0%, rgba(255, 255, 255, 0.06) 50%, rgba(0, 0, 0, 0.05) 100%)';
  const glassShadow = palette.isDark ? '0 10px 30px rgba(0, 0, 0, 0.34)' : '0 10px 28px rgba(15, 23, 42, 0.12)';
  const glassShadowSm = palette.isDark ? '0 4px 14px rgba(0, 0, 0, 0.28)' : '0 4px 14px rgba(15, 23, 42, 0.10)';
  const glassShadowXs = palette.isDark ? '0 1px 3px rgba(0, 0, 0, 0.24)' : '0 1px 3px rgba(15, 23, 42, 0.08)';
  const glassNoticeBg = rgba(palette.warning, palette.isDark ? 0.14 : 0.12);
  const glassChecker = palette.isDark ? 'rgba(255, 255, 255, 0.045)' : 'rgba(15, 23, 42, 0.06)';
  const glassErrorBg = rgba(errorContainer, palette.isDark ? 0.88 : 0.92);

  const vars: Record<string, string> = {
    '--mx-base': palette.base,
    '--mx-mantle': palette.mantle,
    '--mx-crust': palette.crust,
    '--mx-surface': palette.surface,
    '--mx-surface1': palette.hairline,
    '--mx-surface-variant': surfaceVariant,
    '--mx-surface-press': surfacePress,
    '--mx-mantle-press': mantlePress,
    '--mx-base-press': basePress,
    '--mx-card-control-press': cardControlPress,
    '--mx-primary-container-press': primaryContainerPress,
    '--mx-plan-container-press': planContainerPress,
    '--mx-notif-bg': notifBg,
    '--mx-notif-hover': notifHover,
    '--mx-notif-press': notifPress,
    '--mx-claude-brand': claudeBrand,
    '--mx-glass-aura-a': glassAuraA,
    '--mx-glass-aura-b': glassAuraB,
    '--mx-glass-aura-c': glassAuraC,
    '--mx-glass-chrome-bg': glassChromeBg,
    '--mx-glass-card-bg': glassCardBg,
    '--mx-glass-card-well-bg': glassCardWellBg,
    '--mx-glass-control-bg': glassControlBg,
    '--mx-glass-control-hover-bg': glassControlHoverBg,
    '--mx-glass-inner-control-bg': glassInnerControlBg,
    '--mx-glass-inner-control-hover-bg': glassInnerControlHoverBg,
    '--mx-glass-inner-control-active-bg': glassInnerControlActiveBg,
    '--mx-glass-active-pill-bg': glassActivePillBg,
    '--mx-glass-surface-bg': glassSurfaceBg,
    '--mx-glass-modal-bg': glassModalBg,
    '--mx-glass-modal-chrome-bg': glassModalChromeBg,
    '--mx-glass-notif-bg': glassNotifBg,
    '--mx-glass-backdrop-scrim': glassBackdropScrim,
    '--mx-glass-border': glassBorder,
    '--mx-glass-border-top': glassBorderTop,
    '--mx-glass-border-accent': glassBorderAccent,
    '--mx-glass-highlight': glassHighlight,
    '--mx-glass-highlight-soft': glassHighlightSoft,
    '--mx-glass-sheen': glassSheen,
    '--mx-glass-btn-sheen': glassBtnSheen,
    '--mx-glass-shadow': glassShadow,
    '--mx-glass-shadow-sm': glassShadowSm,
    '--mx-glass-shadow-xs': glassShadowXs,
    '--mx-glass-blur-chrome': 'blur(16px) saturate(1.28)',
    '--mx-glass-blur-float': 'blur(20px) saturate(1.34)',
    '--mx-glass-blur-modal': 'blur(22px) saturate(1.30)',
    '--mx-glass-blur-scrim': 'blur(10px) saturate(1.14)',
    '--mx-glass-notice-bg': glassNoticeBg,
    '--mx-glass-checker': glassChecker,
    '--mx-glass-error-bg': glassErrorBg,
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
