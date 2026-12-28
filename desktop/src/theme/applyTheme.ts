import type { ITheme } from '@xterm/xterm';
import type { UIStyle } from '../lib/types';
import { deriveAccentHarmony, hexToRgb, hslToHex, lerpHex, rgbToHsl, rgba, type ModexPalette, type SyntaxPalette } from './catalog';

export type { UIStyle };
export type BackdropIntensity = 'off' | 'subtle' | 'vivid';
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

export function normalizeBackdropIntensity(val: unknown): BackdropIntensity {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  if (s === 'off' || s === 'subtle') return s;
  return 'vivid';
}

const SRGB_LINEAR_LUT = Float64Array.from({ length: 256 }, (_, i) => {
  const s = i / 255;
  return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
});

function relLumRgb(r: number, g: number, b: number): number {
  return 0.2126 * SRGB_LINEAR_LUT[r] + 0.7152 * SRGB_LINEAR_LUT[g] + 0.0722 * SRGB_LINEAR_LUT[b];
}

function contrastLum(la: number, lb: number): number {
  return la >= lb ? (la + 0.05) / (lb + 0.05) : (lb + 0.05) / (la + 0.05);
}

function blendCh(fg: number, bg: number, alpha: number): number {
  return Math.round(fg * alpha + bg * (1 - alpha));
}

function compositeHexOverHex(fgHex: string, bgHex: string, alpha: number): string {
  const [fr, fg, fb] = hexToRgb(fgHex);
  const [br, bg, bb] = hexToRgb(bgHex);
  const r = blendCh(fr, br, alpha);
  const g = blendCh(fg, bg, alpha);
  const b = blendCh(fb, bb, alpha);
  return `#${((1 << 24) + (r << 16) + (g << 8) + b).toString(16).slice(1).toUpperCase()}`;
}

interface LayerFillSpec {
  hex: string;
  alpha: number;
}

interface AuroraHexSet {
  a: string;
  b: string;
  c: string;
  d: string;
  plan: string;
}

interface AuroraAlphaSet {
  a: number;
  b: number;
  c: number;
  d: number;
  plan: number;
}

function floorAlpha3(val: number): number {
  return Math.max(0, Math.floor(val * 1000) / 1000);
}

/**
 * Computes single-pool, overlapping pair, triple, full 4-blob harmonic,
 * and Plan-mode stacked composites in CSS painter order over bgHex.
 */
export function computeStackedAuroraComposites(
  bgHex: string,
  hexes: AuroraHexSet,
  alphas: AuroraAlphaSet,
): string[] {
  const pA = compositeHexOverHex(hexes.a, bgHex, alphas.a);
  const pB = compositeHexOverHex(hexes.b, bgHex, alphas.b);
  const pC = compositeHexOverHex(hexes.c, bgHex, alphas.c);
  const pD = compositeHexOverHex(hexes.d, bgHex, alphas.d);
  const pPlan = compositeHexOverHex(hexes.plan, bgHex, alphas.plan);

  const pAB = compositeHexOverHex(hexes.a, pB, alphas.a);
  const pAC = compositeHexOverHex(hexes.a, pC, alphas.a);
  const pAD = compositeHexOverHex(hexes.a, pD, alphas.a);
  const pBC = compositeHexOverHex(hexes.b, pC, alphas.b);
  const pBD = compositeHexOverHex(hexes.b, pD, alphas.b);
  const pCD = compositeHexOverHex(hexes.c, pD, alphas.c);
  const pPlanB = compositeHexOverHex(hexes.plan, pB, alphas.plan);

  const pABC = compositeHexOverHex(hexes.a, pBC, alphas.a);
  const pABD = compositeHexOverHex(hexes.a, pBD, alphas.a);
  const pACD = compositeHexOverHex(hexes.a, pCD, alphas.a);
  const pBCD = compositeHexOverHex(hexes.b, pCD, alphas.b);
  const pABCD = compositeHexOverHex(hexes.a, pBCD, alphas.a);

  const pPlanBPlan = compositeHexOverHex(
    hexes.plan,
    compositeHexOverHex(hexes.b, pPlan, alphas.b),
    alphas.plan,
  );

  // Plan crossfade: ::before (4 harmonic blobs at opacity 0.42) beneath ::after (plan -> b -> plan at opacity 1).
  const fadedD = compositeHexOverHex(hexes.d, bgHex, alphas.d * 0.42);
  const fadedCD = compositeHexOverHex(hexes.c, fadedD, alphas.c * 0.42);
  const fadedBCD = compositeHexOverHex(hexes.b, fadedCD, alphas.b * 0.42);
  const fadedABCD = compositeHexOverHex(hexes.a, fadedBCD, alphas.a * 0.42);
  const pCrossfade = compositeHexOverHex(
    hexes.plan,
    compositeHexOverHex(hexes.b, compositeHexOverHex(hexes.plan, fadedABCD, alphas.plan), alphas.b),
    alphas.plan,
  );

  return [
    bgHex,
    pA,
    pB,
    pC,
    pD,
    pPlan,
    pAB,
    pAC,
    pAD,
    pBC,
    pBD,
    pCD,
    pPlanB,
    pABC,
    pABD,
    pACD,
    pBCD,
    pABCD,
    pPlanBPlan,
    pCrossfade,
  ];
}

function resolveAuroraAlphasForContrast(
  palette: ModexPalette,
  hexes: AuroraHexSet,
  rawTargets: AuroraAlphaSet,
  intensityScale: number,
  chromeFill: LayerFillSpec,
  glassTiers: LayerFillSpec[],
  innerControls: LayerFillSpec[],
): AuroraAlphaSet {
  if (intensityScale <= 0) {
    return { a: 0, b: 0, c: 0, d: 0, plan: 0 };
  }
  const textLum = relLumRgb(...hexToRgb(palette.text));
  const subLum = relLumRgb(...hexToRgb(palette.subtext));
  const hA = hexToRgb(hexes.a);
  const hB = hexToRgb(hexes.b);
  const hC = hexToRgb(hexes.c);
  const hD = hexToRgb(hexes.d);
  const hP = hexToRgb(hexes.plan);
  const baseTuples: Array<{ rgb: [number, number, number]; checkRaw: boolean }> = [
    { rgb: hexToRgb(palette.base), checkRaw: true },
    { rgb: hexToRgb(palette.mantle), checkRaw: true },
    { rgb: hexToRgb(palette.surface), checkRaw: false },
  ];
  const chrRgb = hexToRgb(chromeFill.hex);
  const chrA = chromeFill.alpha;
  const tierTuples = glassTiers.map((t) => ({ rgb: hexToRgb(t.hex), a: t.alpha }));
  const innerTuples = innerControls.map((t) => ({ rgb: hexToRgb(t.hex), a: t.alpha }));

  const blend = (fg: [number, number, number], bg: [number, number, number], a: number): [number, number, number] => [
    blendCh(fg[0], bg[0], a),
    blendCh(fg[1], bg[1], a),
    blendCh(fg[2], bg[2], a),
  ];

  const scaleTargets = (scale: number): AuroraAlphaSet => {
    const s = intensityScale * scale;
    return {
      a: floorAlpha3(rawTargets.a * s),
      b: floorAlpha3(rawTargets.b * s),
      c: floorAlpha3(rawTargets.c * s),
      d: floorAlpha3(rawTargets.d * s),
      plan: floorAlpha3(rawTargets.plan * s),
    };
  };

  const checkPeak = (rgb: [number, number, number], checkRaw: boolean): boolean => {
    if (checkRaw) {
      const pLum = relLumRgb(rgb[0], rgb[1], rgb[2]);
      if (contrastLum(textLum, pLum) < 4.5 || contrastLum(subLum, pLum) < 4.5) return false;
    }
    const cRgb = blend(chrRgb, rgb, chrA);
    for (let i = 0; i < innerTuples.length; i++) {
      const t = innerTuples[i];
      const lum = relLumRgb(...blend(t.rgb, cRgb, t.a));
      if (contrastLum(textLum, lum) < 7.0 || contrastLum(subLum, lum) < 4.5) return false;
    }
    for (let i = 0; i < tierTuples.length; i++) {
      const t = tierTuples[i];
      const lum = relLumRgb(...blend(t.rgb, rgb, t.a));
      if (contrastLum(textLum, lum) < 7.0 || contrastLum(subLum, lum) < 4.5) return false;
    }
    return true;
  };

  const passes = (scale: number): boolean => {
    const { a: aa, b: ab, c: ac, d: ad, plan: ap } = scaleTargets(scale);
    for (let bi = 0; bi < baseTuples.length; bi++) {
      const { rgb: b0, checkRaw } = baseTuples[bi];
      const pB = blend(hB, b0, ab);
      const pC = blend(hC, b0, ac);
      const pD = blend(hD, b0, ad);
      const pP = blend(hP, b0, ap);
      const pBC = blend(hB, pC, ab);
      const pBD = blend(hB, pD, ab);
      const pCD = blend(hC, pD, ac);
      const pBCD = blend(hB, pCD, ab);
      const fABCD = blend(hA, blend(hB, blend(hC, blend(hD, b0, ad * 0.42), ac * 0.42), ab * 0.42), aa * 0.42);
      const peaks: Array<[number, number, number]> = [
        b0,
        blend(hA, b0, aa),
        pB,
        pC,
        pD,
        pP,
        blend(hA, pB, aa),
        blend(hA, pC, aa),
        blend(hA, pD, aa),
        pBC,
        pBD,
        pCD,
        blend(hP, pB, ap),
        blend(hA, pBC, aa),
        blend(hA, pBD, aa),
        blend(hA, pCD, aa),
        pBCD,
        blend(hA, pBCD, aa),
        blend(hP, blend(hB, pP, ab), ap),
        blend(hP, blend(hB, blend(hP, fABCD, ap), ab), ap),
      ];
      for (let pi = 0; pi < peaks.length; pi++) {
        if (!checkPeak(peaks[pi], checkRaw)) return false;
      }
    }
    return true;
  };

  if (passes(1)) return scaleTargets(1);
  if (!passes(0)) return { a: 0, b: 0, c: 0, d: 0, plan: 0 };
  let lo = 0;
  let hi = 1;
  for (let i = 0; i < 12; i++) {
    const mid = (lo + hi) * 0.5;
    if (passes(mid)) lo = mid;
    else hi = mid;
  }
  return scaleTargets(lo);
}

function fnv1aHash(input: string, seed = 0x811c9dc5): number {
  let hash = seed >>> 0;
  for (let i = 0; i < input.length; i++) {
    hash ^= input.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash >>> 0;
}

/**
 * Deterministically maps the active session key to gentle ambient aurora offsets
 * and sets live session mode/activity flags on document.documentElement.
 */
export function applySessionBackdropState({
  sessionKey,
  isPlanMode,
  isWorking,
}: {
  sessionKey: string;
  isPlanMode: boolean;
  isWorking: boolean;
}): void {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  const cleanKey = sessionKey.trim();
  if (!cleanKey) {
    root.style.setProperty('--mx-aura-shift-x', '0%');
    root.style.setProperty('--mx-aura-shift-y', '0%');
    root.style.setProperty('--mx-aura-rot', '0deg');
  } else {
    const hx = fnv1aHash(cleanKey, 0x811c9dc5);
    const hy = fnv1aHash(`${cleanKey}#y`, 0x9e3779b1);
    const hr = fnv1aHash(`${cleanKey}#r`, 0x85ebca6b);
    const shiftX = ((hx % 1201) / 100 - 6).toFixed(2);
    const shiftY = ((hy % 1001) / 100 - 5).toFixed(2);
    const rot = ((hr % 3601) / 100 - 18).toFixed(2);
    root.style.setProperty('--mx-aura-shift-x', `${shiftX}%`);
    root.style.setProperty('--mx-aura-shift-y', `${shiftY}%`);
    root.style.setProperty('--mx-aura-rot', `${rot}deg`);
  }
  root.dataset.sessionPlan = isPlanMode ? 'true' : 'false';
  root.dataset.sessionWorking = isWorking ? 'true' : 'false';
}

export function auroraBloomPigment(hex: string, isDark: boolean): string {
  const [h, s, l] = rgbToHsl(hex);
  if (s < 0.08) {
    return hslToHex(218, isDark ? 0.24 : 0.20, isDark ? 0.36 : 0.62);
  }
  if (isDark) {
    const sat = Math.max(0.76, Math.min(0.96, s * 1.18));
    const lig = Math.max(0.32, Math.min(0.44, l));
    return hslToHex(h, sat, lig);
  }
  const sat = Math.max(0.58, Math.min(0.84, s * 1.05));
  const lig = Math.max(0.54, Math.min(0.66, l));
  return hslToHex(h, sat, lig);
}

export function applyThemeVariables(
  palette: ModexPalette,
  syntax: SyntaxPalette,
  backdropIntensity: BackdropIntensity = 'vivid',
): void {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  const intensity = normalizeBackdropIntensity(backdropIntensity);
  root.dataset.backdropIntensity = intensity;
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
  const harmony = deriveAccentHarmony(palette.accent, palette.isDark);
  const chromeAlpha = palette.isDark ? 0.46 : 0.56;
  const intensityScale = intensity === 'off' ? 0 : intensity === 'subtle' ? 0.36 : 1;
  const vividTargets: AuroraAlphaSet = isOled
    ? { a: 0.50, b: 0.42, c: 0.34, d: 0.16, plan: 0.48 }
    : palette.isDark
      ? { a: 0.46, b: 0.38, c: 0.30, d: 0.14, plan: 0.44 }
      : { a: 0.32, b: 0.26, c: 0.20, d: 0.12, plan: 0.30 };
  const chromeFill: LayerFillSpec = {
    hex: palette.isDark ? palette.mantle : palette.base,
    alpha: chromeAlpha,
  };
  const cardFill: LayerFillSpec = {
    hex: palette.isDark ? lerpHex(palette.surface, palette.mantle, 0.5) : palette.base,
    alpha: palette.isDark ? 0.44 : 0.62,
  };
  const cardWellFill: LayerFillSpec = {
    hex: palette.isDark ? palette.crust : palette.mantle,
    alpha: palette.isDark ? 0.38 : 0.52,
  };
  const controlFill: LayerFillSpec = {
    hex: palette.isDark ? palette.surface : palette.base,
    alpha: palette.isDark ? 0.44 : 0.66,
  };
  const controlHoverFill: LayerFillSpec = {
    hex: palette.isDark ? lerpHex(palette.surface, palette.text, 0.04) : lerpHex(palette.base, '#FFFFFF', 0.35),
    alpha: palette.isDark ? 0.64 : 0.78,
  };
  const innerRestFill: LayerFillSpec = {
    hex: palette.isDark ? lerpHex(palette.surface, '#FFFFFF', 0.08) : palette.surface,
    alpha: palette.isDark ? 0.20 : 0.48,
  };
  const innerHoverFill: LayerFillSpec = {
    hex: palette.isDark ? lerpHex(palette.surface, '#FFFFFF', 0.14) : palette.surface,
    alpha: palette.isDark ? 0.28 : 0.58,
  };
  const innerActiveFill: LayerFillSpec = {
    hex: palette.isDark ? lerpHex(palette.surface, '#FFFFFF', 0.08) : palette.surface,
    alpha: palette.isDark ? 0.44 : 0.74,
  };
  const activePillFill: LayerFillSpec = {
    hex: palette.isDark ? lerpHex(palette.surface, palette.text, 0.04) : '#FFFFFF',
    alpha: palette.isDark ? 0.68 : 0.76,
  };
  const surfaceFill: LayerFillSpec = {
    hex: palette.isDark ? palette.surface : lerpHex(palette.base, palette.surface, 0.72),
    alpha: palette.isDark ? 0.56 : 0.78,
  };
  const modalFill: LayerFillSpec = {
    hex: palette.base,
    alpha: palette.isDark ? 0.72 : 0.78,
  };
  const notifFill: LayerFillSpec = {
    hex: palette.isDark ? palette.mantle : palette.base,
    alpha: palette.isDark ? 0.84 : 0.88,
  };
  const auraHexes: AuroraHexSet = {
    a: auroraBloomPigment(palette.accent, palette.isDark),
    b: auroraBloomPigment(harmony.cool, palette.isDark),
    c: auroraBloomPigment(harmony.warm, palette.isDark),
    d: auroraBloomPigment(harmony.triadic, palette.isDark),
    plan: auroraBloomPigment(palette.planAccent, palette.isDark),
  };
  const auraAlphas = resolveAuroraAlphasForContrast(
    palette,
    auraHexes,
    vividTargets,
    intensityScale,
    chromeFill,
    [chromeFill, cardFill, cardWellFill, controlFill, controlHoverFill, activePillFill, surfaceFill, modalFill, notifFill],
    [innerRestFill, innerHoverFill, innerActiveFill],
  );
  const glassAuraA = rgba(auraHexes.a, auraAlphas.a);
  const glassAuraB = rgba(auraHexes.b, auraAlphas.b);
  const glassAuraC = rgba(auraHexes.c, auraAlphas.c);
  const glassAuraD = rgba(auraHexes.d, auraAlphas.d);
  const glassAuraPlan = rgba(auraHexes.plan, auraAlphas.plan);
  const glassChromeBg = rgba(chromeFill.hex, chromeFill.alpha);
  const glassCardBg = rgba(cardFill.hex, cardFill.alpha);
  const glassCardWellBg = rgba(cardWellFill.hex, cardWellFill.alpha);
  const glassControlBg = rgba(controlFill.hex, controlFill.alpha);
  const glassControlHoverBg = rgba(controlHoverFill.hex, controlHoverFill.alpha);
  const glassInnerControlBg = rgba(innerRestFill.hex, innerRestFill.alpha);
  const glassInnerControlHoverBg = rgba(innerHoverFill.hex, innerHoverFill.alpha);
  const glassInnerControlActiveBg = rgba(innerActiveFill.hex, innerActiveFill.alpha);
  const glassActivePillBg = rgba(activePillFill.hex, activePillFill.alpha);
  const glassSurfaceBg = rgba(surfaceFill.hex, surfaceFill.alpha);
  const glassModalBg = rgba(modalFill.hex, modalFill.alpha);
  const glassModalChromeBg = rgba(palette.mantle, palette.isDark ? 0.38 : 0.42);
  const glassNotifBg = rgba(notifFill.hex, notifFill.alpha);
  const glassBackdropScrim = palette.isDark ? 'rgba(8, 10, 18, 0.42)' : 'rgba(15, 23, 42, 0.22)';
  const glassBorder = palette.isDark ? rgba(palette.text, 0.14) : rgba(palette.text, 0.11);
  const glassBorderTop = palette.isDark ? 'rgba(255, 255, 255, 0.28)' : 'rgba(255, 255, 255, 0.96)';
  const glassBorderAccent = rgba(palette.accent, palette.isDark ? 0.48 : 0.42);
  const glassHighlight = palette.isDark ? 'rgba(255, 255, 255, 0.20)' : 'rgba(255, 255, 255, 0.88)';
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
    '--mx-glass-aura-d': glassAuraD,
    '--mx-glass-aura-plan': glassAuraPlan,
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
    '--mx-glass-blur-chrome': 'blur(16px) saturate(1.55)',
    '--mx-glass-blur-float': 'blur(20px) saturate(1.65)',
    '--mx-glass-blur-modal': 'blur(24px) saturate(1.70)',
    '--mx-glass-blur-scrim': 'blur(10px) saturate(1.20)',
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
