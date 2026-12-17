import type { ITheme } from '@xterm/xterm';
import { lerpHex, rgba, type ModexPalette, type SyntaxPalette } from './catalog';

export function buildXtermTheme(palette: ModexPalette, syntax: SyntaxPalette): ITheme {
  return {
    background: palette.crust,
    foreground: palette.text,
    cursor: palette.accent,
    cursorAccent: palette.crust,
    selectionBackground: rgba(palette.accent, palette.isDark ? 0.28 : 0.22),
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
  const root = document.documentElement;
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
    '--mx-success': palette.success,
    '--mx-warning': palette.warning,
    '--mx-caution': palette.caution,
    '--mx-primary-container': primaryContainer,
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
  root.style.colorScheme = palette.isDark ? 'dark' : 'light';
  document.body.style.backgroundColor = palette.base;
  document.body.style.color = palette.text;
}
