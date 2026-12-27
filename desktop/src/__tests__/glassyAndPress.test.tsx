import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ModelEffortPopover } from '../components/ModelEffortPopover';
import brandIconsSource from '../components/icons/BrandIcons.tsx?raw';
import { stringsFor } from '../i18n/strings';
import type { ClientConfigBundle } from '../lib/types';
import {
  PREFS_KEY,
  bundleToPrefs,
  loadPrefs,
  normalizeUIStyle,
  normalizeUserGoals,
  prefsToConfigPatch,
} from '../state/prefs';
import {
  applyDesktopDisplaySettings,
  applySessionBackdropState,
  applyThemeVariables,
  auroraBloomPigment,
  computeStackedAuroraComposites,
  normalizeBackdropIntensity,
} from '../theme/applyTheme';
import {
  ACCENT_PRESETS,
  MODEX_THEMES,
  colorHueDegrees,
  contrastRatio,
  deriveAccentHarmony,
  hexToRgb,
  hueDeltaDegrees,
  normalizeCustomAccentHex,
  resolveThemeAndSyntax,
} from '../theme/catalog';
import { AppearanceTab } from '../components/settings/AppearanceTab';

function createMemoryStorage(): Storage {
  const store = new Map<string, string>();
  return {
    get length() {
      return store.size;
    },
    clear() {
      store.clear();
    },
    getItem(key: string) {
      return store.has(key) ? store.get(key)! : null;
    },
    key(index: number) {
      return Array.from(store.keys())[index] ?? null;
    },
    removeItem(key: string) {
      store.delete(key);
    },
    setItem(key: string, value: string) {
      store.set(key, String(value));
    },
  };
}

async function readSrc(relPath: string): Promise<string> {
  const fsSpec = 'node:fs';
  const fsMod = (await import(/* @vite-ignore */ fsSpec)) as {
    readFileSync: (path: URL, encoding: 'utf8') => string;
  };
  return fsMod.readFileSync(new URL(relPath, import.meta.url), 'utf8');
}

function parseRgba(value: string): { r: number; g: number; b: number; a: number } {
  const m = value.match(/rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*(?:,\s*([0-9.]+)\s*)?\)/i);
  if (!m) {
    throw new Error(`Expected rgba() color, got: ${value}`);
  }
  return {
    r: Number(m[1]),
    g: Number(m[2]),
    b: Number(m[3]),
    a: m[4] === undefined ? 1 : Number(m[4]),
  };
}

function compositeOverHex(rgbaStr: string, bgHex: string): string {
  const fg = parseRgba(rgbaStr);
  const [br, bg, bb] = hexToRgb(bgHex);
  const r = Math.round(fg.r * fg.a + br * (1 - fg.a));
  const g = Math.round(fg.g * fg.a + bg * (1 - fg.a));
  const b = Math.round(fg.b * fg.a + bb * (1 - fg.a));
  return `#${((1 << 24) + (r << 16) + (g << 8) + b).toString(16).slice(1).toUpperCase()}`;
}

function makeBaseBundle(overrides: Partial<ClientConfigBundle> = {}): ClientConfigBundle {
  return {
    config_dir: '/tmp/.config/modex',
    shared_exists: false,
    desktop_exists: false,
    tui_exists: false,
    shared: {
      version: 1,
      theme_mode: 'dark',
      dark_theme: 'catppuccin-mocha',
      light_theme: 'catppuccin-latte',
      accent: 'theme',
      lang: 'en',
      detail_mode: 'vibe',
      notifications: {
        in_app: true,
        os: true,
        on_turn_completed: true,
        on_turn_failed: true,
        on_decision_required: true,
        sound: true,
        when_unfocused_only: true,
      },
    },
    desktop: {
      zoom: 100,
      ui_font: 'roboto',
      ui_font_size: 14,
      mono_font: 'jetbrains-mono',
      mono_font_size: 13,
      terminal_font_size: 13,
      chat_width: 'wide',
      density: 'comfortable',
      sidebar_position: 'left',
      sidebar_open: true,
      inspector_open: false,
      inspector_tab: 'session',
      terminal_open: false,
      transparent_composer: false,
      send_on_enter: true,
      show_topbar_usage: false,
      show_topbar_path: true,
      show_composer_hints: true,
      expanded_projects: [],
      keybindings: {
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
      },
    },
    ...overrides,
  };
}

describe('Glassy UI contract, 19-theme press & banner contrast, and ModelEffortPopover skeleton', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    document.documentElement.removeAttribute('data-ui-style');
    document.documentElement.removeAttribute('data-enhanced-effects');
    document.documentElement.removeAttribute('data-backdrop-intensity');
    document.documentElement.removeAttribute('data-session-plan');
    document.documentElement.removeAttribute('data-session-working');
  });

  it('defaults onboardingCompleted=false on fresh install, true on legacy upgrades, and clamps userGoals', () => {
    // Fresh empty install
    const fresh = loadPrefs();
    expect(fresh.uiStyle).toBe('glassy');
    expect(fresh.backdropIntensity).toBe('vivid');
    expect(fresh.enhancedEffects).toBe(true);
    expect(fresh.onboardingCompleted).toBe(false);
    expect(fresh.userGoals).toEqual([]);

    // Legacy localStorage payload missing the new v123 keys
    localStorage.setItem(PREFS_KEY, JSON.stringify({ themeMode: 'dark', lang: 'vi' }));
    const legacyLocal = loadPrefs();
    expect(legacyLocal.uiStyle).toBe('glassy');
    expect(legacyLocal.backdropIntensity).toBe('vivid');
    expect(legacyLocal.enhancedEffects).toBe(true);
    expect(legacyLocal.onboardingCompleted).toBe(true);
    expect(legacyLocal.userGoals).toEqual([]);

    // Fresh disk bundle vs legacy disk bundle missing onboarding_completed / enhanced_effects / backdrop_intensity
    expect(bundleToPrefs(makeBaseBundle()).onboardingCompleted).toBe(false);
    expect(bundleToPrefs(makeBaseBundle(), { hasLegacyLocalPrefs: true }).onboardingCompleted).toBe(true);
    const legacyDisk = bundleToPrefs(makeBaseBundle({ desktop_exists: true }));
    expect(legacyDisk.onboardingCompleted).toBe(true);
    expect(legacyDisk.enhancedEffects).toBe(true);
    expect(legacyDisk.uiStyle).toBe('glassy');
    expect(legacyDisk.backdropIntensity).toBe('vivid');

    // Explicit backdropIntensity normalization
    expect(normalizeBackdropIntensity('off')).toBe('off');
    expect(normalizeBackdropIntensity('  SUBTLE ')).toBe('subtle');
    expect(normalizeBackdropIntensity('vivid')).toBe('vivid');
    expect(normalizeBackdropIntensity('unknown')).toBe('vivid');
    expect(normalizeBackdropIntensity(null)).toBe('vivid');

    // Explicit values & normalization
    expect(normalizeUIStyle('basic')).toBe('basic');
    expect(normalizeUIStyle('  BASIC ')).toBe('basic');
    expect(normalizeUIStyle('unknown')).toBe('glassy');
    const longGoal = 'g'.repeat(90);
    const normalizedGoals = normalizeUserGoals([
      '  Build API  ',
      'Build API',
      '',
      longGoal,
      ...Array.from({ length: 15 }, (_, i) => `goal-${i}`),
    ]);
    expect(normalizedGoals.length).toBe(12);
    expect(normalizedGoals[0]).toBe('Build API');
    expect(normalizedGoals[1].length).toBe(64);

    const patch = prefsToConfigPatch({
      ...fresh,
      uiStyle: 'basic',
      backdropIntensity: 'subtle',
      enhancedEffects: false,
      onboardingCompleted: true,
      userGoals: ['Ship UI'],
    });
    expect(patch.desktop?.ui_style).toBe('basic');
    expect((patch.desktop as { backdrop_intensity?: string })?.backdrop_intensity).toBe('subtle');
    expect(patch.desktop?.enhanced_effects).toBe(false);
    expect(patch.desktop?.onboarding_completed).toBe(true);
    expect(patch.desktop?.user_goals).toEqual(['Ship UI']);
  });

  it('sets data-ui-style and data-enhanced-effects on document.documentElement', () => {
    applyDesktopDisplaySettings({
      zoom: 100,
      uiFont: 'roboto',
      uiFontSize: 14,
      monoFont: 'jetbrains-mono',
      monoFontSize: 13,
      terminalFontSize: 13,
      chatWidth: 'wide',
      density: 'comfortable',
      sidebarPosition: 'left',
      transparentComposer: false,
      uiStyle: 'glassy',
      enhancedEffects: true,
    });
    expect(document.documentElement.getAttribute('data-ui-style')).toBe('glassy');
    expect(document.documentElement.getAttribute('data-enhanced-effects')).toBe('true');

    applyDesktopDisplaySettings({
      zoom: 100,
      uiFont: 'roboto',
      uiFontSize: 14,
      monoFont: 'jetbrains-mono',
      monoFontSize: 13,
      terminalFontSize: 13,
      chatWidth: 'wide',
      density: 'comfortable',
      sidebarPosition: 'left',
      transparentComposer: false,
      uiStyle: 'basic',
      enhancedEffects: false,
    });
    expect(document.documentElement.getAttribute('data-ui-style')).toBe('basic');
    expect(document.documentElement.getAttribute('data-enhanced-effects')).toBe('false');
  });

  it('validates custom hex accents, derives harmonic companions, and resolves Plan-mode collision', () => {
    expect(normalizeCustomAccentHex(' #38bdf8 ')).toBe('#38BDF8');
    expect(normalizeCustomAccentHex('#aAbBcC')).toBe('#AABBCC');
    for (const bad of ['', '   ', '#fff', '#12345', '#123456ff', '38bdf8', '#zzzzzz', '#123456\n', '\n#123456', '#123456\0']) {
      expect(normalizeCustomAccentHex(bad), `expected invalid: ${JSON.stringify(bad)}`).toBeNull();
    }

    for (const hex of ['#FF4D8D', '#00E5FF', '#A855F7', '#1E3A8A', '#89B4FA']) {
      const darkH = deriveAccentHarmony(hex, true);
      const lightH = deriveAccentHarmony(hex, false);
      for (const h of [darkH, lightH]) {
        expect(h.warm).toMatch(/^#[0-9A-F]{6}$/);
        expect(h.cool).toMatch(/^#[0-9A-F]{6}$/);
        expect(h.triadic).toMatch(/^#[0-9A-F]{6}$/);
        const baseHue = colorHueDegrees(hex);
        const dWarm = hueDeltaDegrees(baseHue === 0 && hex === '#808080' ? '#89B4FA' : hex, h.warm);
        const dCool = hueDeltaDegrees(hex, h.cool);
        expect(dWarm, `${hex} warm delta`).toBeGreaterThanOrEqual(27);
        expect(dWarm, `${hex} warm delta`).toBeLessThanOrEqual(53);
        expect(dCool, `${hex} cool delta`).toBeGreaterThanOrEqual(27);
        expect(dCool, `${hex} cool delta`).toBeLessThanOrEqual(53);
        expect(new Set([h.warm, h.cool, h.triadic]).size).toBe(3);
      }
    }

    // Near-neutral and invalid fallback
    const grayH = deriveAccentHarmony('#808080', true);
    expect(grayH.warm).toMatch(/^#[0-9A-F]{6}$/);
    const invalidH = deriveAccentHarmony('nope', false);
    expect(invalidH.warm).toMatch(/^#[0-9A-F]{6}$/);

    // Custom hex resolution + Plan-mode collision avoidance
    const cyan = resolveThemeAndSyntax('catppuccin-mocha', ' #00e5ff ');
    expect(cyan.palette.accent).toBe('#00E5FF');
    expect(cyan.palette.planAccent).toBe('#F5C2E7');

    const pinkCustom = resolveThemeAndSyntax('catppuccin-mocha', '#ff4d8d');
    expect(pinkCustom.palette.accent).toBe('#FF4D8D');
    expect(pinkCustom.palette.planAccent).not.toBe('#F5C2E7');
    expect(hueDeltaDegrees(pinkCustom.palette.planAccent, pinkCustom.palette.accent)).toBeGreaterThanOrEqual(55);

    const invalidCustom = resolveThemeAndSyntax('catppuccin-mocha', '#fff');
    expect(invalidCustom.palette.accent).toBe('#89B4FA');
  });

  it('deterministically applies session backdrop offsets and plan/working attributes', () => {
    const root = document.documentElement;
    applySessionBackdropState({ sessionKey: 'sess-alpha', isPlanMode: true, isWorking: true });
    const sx1 = root.style.getPropertyValue('--mx-aura-shift-x');
    const sy1 = root.style.getPropertyValue('--mx-aura-shift-y');
    const rot1 = root.style.getPropertyValue('--mx-aura-rot');
    expect(root.getAttribute('data-session-plan')).toBe('true');
    expect(root.getAttribute('data-session-working')).toBe('true');

    // Deterministic repeatability
    applySessionBackdropState({ sessionKey: 'sess-alpha', isPlanMode: false, isWorking: false });
    expect(root.style.getPropertyValue('--mx-aura-shift-x')).toBe(sx1);
    expect(root.style.getPropertyValue('--mx-aura-shift-y')).toBe(sy1);
    expect(root.style.getPropertyValue('--mx-aura-rot')).toBe(rot1);
    expect(root.getAttribute('data-session-plan')).toBe('false');
    expect(root.getAttribute('data-session-working')).toBe('false');

    // Bounds check across many session keys
    const seen = new Set<string>();
    for (const key of ['sess-alpha', 'sess-beta', 'sess-gamma', 'thread-12345', 'orch-run-99']) {
      applySessionBackdropState({ sessionKey: key, isPlanMode: false, isWorking: true });
      const sx = parseFloat(root.style.getPropertyValue('--mx-aura-shift-x'));
      const sy = parseFloat(root.style.getPropertyValue('--mx-aura-shift-y'));
      const rot = parseFloat(root.style.getPropertyValue('--mx-aura-rot'));
      expect(sx).toBeGreaterThanOrEqual(-6);
      expect(sx).toBeLessThanOrEqual(6);
      expect(sy).toBeGreaterThanOrEqual(-5);
      expect(sy).toBeLessThanOrEqual(5);
      expect(rot).toBeGreaterThanOrEqual(-18);
      expect(rot).toBeLessThanOrEqual(18);
      seen.add(`${sx}|${sy}|${rot}`);
    }
    expect(seen.size).toBe(5);

    applySessionBackdropState({ sessionKey: '   ', isPlanMode: false, isWorking: false });
    expect(root.style.getPropertyValue('--mx-aura-shift-x')).toBe('0%');
    expect(root.style.getPropertyValue('--mx-aura-shift-y')).toBe('0%');
    expect(root.style.getPropertyValue('--mx-aura-rot')).toBe('0deg');
  });

  it('guarantees WCAG >= 4.5:1 contrast over vivid harmonic aurora across all 19 themes × 9 accents + custom hexes', () => {
    const rootStyle = document.documentElement.style;
    const customHexes = ['#FF4D8D', '#00E5FF', '#A855F7', '#1E3A8A'];
    const allAccentIds = [...ACCENT_PRESETS.map((a) => a.id), ...customHexes];

    let minPressShift = Infinity;
    let minTextContrast = Infinity;
    let minSubtextContrast = Infinity;
    let minGlassSubtextContrast = Infinity;
    let minGlassTierTextContrast = Infinity;
    let minGlassTierSubtextContrast = Infinity;
    let minRawAuraSubtextContrast = Infinity;
    let worstRawAuraInfo = '';
    let worstGlassTierTextInfo = '';
    let worstGlassTierSubtextInfo = '';
    let minDotContrast = Infinity;
    let minBorderContrast = Infinity;
    let minClaudeContrast = Infinity;

    const glassSurfaceVars = [
      '--mx-glass-chrome-bg',
      '--mx-glass-card-bg',
      '--mx-glass-card-well-bg',
      '--mx-glass-control-bg',
      '--mx-glass-control-hover-bg',
      '--mx-glass-active-pill-bg',
      '--mx-glass-surface-bg',
      '--mx-glass-modal-bg',
      '--mx-glass-notif-bg',
    ];

    for (const spec of MODEX_THEMES) {
      // Off & subtle intensity spot-check per theme
      const baseRes = resolveThemeAndSyntax(spec.id, 'theme');
      applyThemeVariables(baseRes.palette, baseRes.syntax, 'off');
      expect(document.documentElement.getAttribute('data-backdrop-intensity')).toBe('off');
      expect(parseRgba(rootStyle.getPropertyValue('--mx-glass-aura-a')).a).toBe(0);
      expect(parseRgba(rootStyle.getPropertyValue('--mx-glass-aura-plan')).a).toBe(0);

      applyThemeVariables(baseRes.palette, baseRes.syntax, 'subtle');
      expect(document.documentElement.getAttribute('data-backdrop-intensity')).toBe('subtle');
      const subtleAlphaA = parseRgba(rootStyle.getPropertyValue('--mx-glass-aura-a')).a;

      for (const accentId of allAccentIds) {
        const { palette, syntax } = resolveThemeAndSyntax(spec.id, accentId);
        applyThemeVariables(palette, syntax, 'vivid');
        expect(document.documentElement.getAttribute('data-backdrop-intensity')).toBe('vivid');

        const getVar = (name: string) => rootStyle.getPropertyValue(name).trim();
        const harmony = deriveAccentHarmony(palette.accent, palette.isDark);
        const auraA = getVar('--mx-glass-aura-a');
        const auraB = getVar('--mx-glass-aura-b');
        const auraC = getVar('--mx-glass-aura-c');
        const auraD = getVar('--mx-glass-aura-d');
        const auraPlan = getVar('--mx-glass-aura-plan');

        const auraAParsed = parseRgba(auraA);
        const auraBParsed = parseRgba(auraB);
        const auraCParsed = parseRgba(auraC);
        const auraDParsed = parseRgba(auraD);
        const auraPlanParsed = parseRgba(auraPlan);

        const bloomA = auroraBloomPigment(palette.accent, palette.isDark);
        const bloomB = auroraBloomPigment(harmony.cool, palette.isDark);
        const bloomC = auroraBloomPigment(harmony.warm, palette.isDark);
        const bloomD = auroraBloomPigment(harmony.triadic, palette.isDark);
        const bloomPlan = auroraBloomPigment(palette.planAccent, palette.isDark);

        expect([auraAParsed.r, auraAParsed.g, auraAParsed.b], `${spec.id}/${accentId} aura-a RGB`).toEqual(hexToRgb(bloomA));
        expect([auraBParsed.r, auraBParsed.g, auraBParsed.b], `${spec.id}/${accentId} aura-b RGB`).toEqual(hexToRgb(bloomB));
        expect([auraCParsed.r, auraCParsed.g, auraCParsed.b], `${spec.id}/${accentId} aura-c RGB`).toEqual(hexToRgb(bloomC));
        expect([auraDParsed.r, auraDParsed.g, auraDParsed.b], `${spec.id}/${accentId} aura-d RGB`).toEqual(hexToRgb(bloomD));
        expect([auraPlanParsed.r, auraPlanParsed.g, auraPlanParsed.b], `${spec.id}/${accentId} aura-plan RGB`).toEqual(hexToRgb(bloomPlan));

        if (accentId === 'theme') {
          expect(auraAParsed.a, `${spec.id} vivid >= subtle`).toBeGreaterThanOrEqual(subtleAlphaA);
        }
        if (spec.id === 'catppuccin-mocha' && accentId === 'theme') {
          expect(auraAParsed.a, 'catppuccin-mocha vivid aura remains visible').toBeGreaterThan(0);
        }

        const auraHexSet = {
          a: bloomA,
          b: bloomB,
          c: bloomC,
          d: bloomD,
          plan: bloomPlan,
        };
        const auraAlphaSet = {
          a: auraAParsed.a,
          b: auraBParsed.a,
          c: auraCParsed.a,
          d: auraDParsed.a,
          plan: auraPlanParsed.a,
        };
        const stackedBasePeaks = computeStackedAuroraComposites(palette.base, auraHexSet, auraAlphaSet);
        const stackedMantlePeaks = computeStackedAuroraComposites(palette.mantle, auraHexSet, auraAlphaSet);
        const stackedSurfacePeaks = computeStackedAuroraComposites(palette.surface, auraHexSet, auraAlphaSet);
        const auraPeaks: Array<[string, string]> = [
          ...stackedBasePeaks.map((hex, idx): [string, string] => [`base#${idx}`, hex]),
          ...stackedMantlePeaks.map((hex, idx): [string, string] => [`mantle#${idx}`, hex]),
          ...stackedSurfacePeaks.map((hex, idx): [string, string] => [`surface#${idx}`, hex]),
        ];

        // Raw text/subtext contrast directly over every stacked vivid aurora composite on base & mantle
        for (const [peakName, peakHex] of [
          ...stackedBasePeaks.map((hex, idx): [string, string] => [`base#${idx}`, hex]),
          ...stackedMantlePeaks.map((hex, idx): [string, string] => [`mantle#${idx}`, hex]),
        ]) {
          const sr = contrastRatio(palette.subtext, peakHex);
          const tr = contrastRatio(palette.text, peakHex);
          if (sr < minRawAuraSubtextContrast) {
            minRawAuraSubtextContrast = sr;
            worstRawAuraInfo = `${spec.id}/${accentId} ${peakName} (${peakHex}) subtext=${sr.toFixed(2)}`;
          }
          expect(tr, `${spec.id}/${accentId} raw text over ${peakName}`).toBeGreaterThanOrEqual(4.5);
        }

        // Glass chrome + Tier-A sheer-glass inner controls over all aurora peaks
        const chromeBg = getVar('--mx-glass-chrome-bg');
        const innerRest = getVar('--mx-glass-inner-control-bg');
        const innerHover = getVar('--mx-glass-inner-control-hover-bg');
        const innerActive = getVar('--mx-glass-inner-control-active-bg');
        for (const [peakName, peakHex] of auraPeaks) {
          const chromeComp = compositeOverHex(chromeBg, peakHex);
          for (const [stateName, fgRgba] of [
            ['inner-rest', innerRest],
            ['inner-hover', innerHover],
            ['inner-active', innerActive],
          ] as const) {
            const composited = compositeOverHex(fgRgba, chromeComp);
            const tr = contrastRatio(palette.text, composited);
            const sr = contrastRatio(palette.subtext, composited);
            if (tr < minGlassTierTextContrast) {
              minGlassTierTextContrast = tr;
              worstGlassTierTextInfo = `${spec.id}/${accentId} ${stateName} over ${peakName} (${composited})`;
            }
            if (sr < minGlassTierSubtextContrast) {
              minGlassTierSubtextContrast = sr;
              worstGlassTierSubtextInfo = `${spec.id}/${accentId} ${stateName} over ${peakName} (${composited})`;
            }
          }
        }

        if (accentId === 'theme') {
          const hexVars = [
            '--mx-surface-press',
            '--mx-mantle-press',
            '--mx-base-press',
            '--mx-card-control-press',
            '--mx-primary-container-press',
            '--mx-plan-container-press',
            '--mx-notif-bg',
            '--mx-notif-hover',
            '--mx-notif-press',
            '--mx-claude-brand',
          ];
          for (const name of hexVars) {
            expect(getVar(name), `${spec.id} ${name}`).toMatch(/^#[0-9A-F]{6}$/i);
          }

          for (const token of [
            '--mx-glass-aura-c',
            '--mx-glass-aura-d',
            '--mx-glass-aura-plan',
            '--mx-glass-inner-control-bg',
            '--mx-glass-inner-control-hover-bg',
            '--mx-glass-inner-control-active-bg',
            '--mx-glass-modal-chrome-bg',
            '--mx-glass-backdrop-scrim',
            '--mx-glass-border-top',
            '--mx-glass-border-accent',
            '--mx-glass-sheen',
            '--mx-glass-btn-sheen',
            '--mx-glass-shadow-xs',
            '--mx-glass-blur-chrome',
            '--mx-glass-blur-float',
            '--mx-glass-blur-modal',
            '--mx-glass-blur-scrim',
            '--mx-glass-notice-bg',
            '--mx-glass-checker',
            '--mx-glass-error-bg',
          ]) {
            expect(getVar(token), `${spec.id} ${token}`).not.toBe('');
          }

          const notifBg = getVar('--mx-notif-bg');
          const notifHover = getVar('--mx-notif-hover');
          const notifPress = getVar('--mx-notif-press');
          const claude = getVar('--mx-claude-brand');
          const glassNotifBg = getVar('--mx-glass-notif-bg');

          minPressShift = Math.min(
            minPressShift,
            contrastRatio(palette.surface, getVar('--mx-surface-press')),
            contrastRatio(palette.mantle, getVar('--mx-mantle-press')),
            contrastRatio(palette.base, getVar('--mx-base-press')),
          );

          for (const bg of [notifBg, notifHover, notifPress]) {
            minTextContrast = Math.min(minTextContrast, contrastRatio(palette.text, bg));
            minSubtextContrast = Math.min(minSubtextContrast, contrastRatio(palette.subtext, bg));
            for (const status of [palette.success, palette.warning, palette.danger]) {
              minDotContrast = Math.min(minDotContrast, contrastRatio(status, bg));
            }
          }

          for (const behind of [palette.base, palette.mantle, palette.surface]) {
            const composited = compositeOverHex(glassNotifBg, behind);
            minGlassSubtextContrast = Math.min(minGlassSubtextContrast, contrastRatio(palette.subtext, composited));
          }

          expect(parseRgba(innerRest).a, `${spec.id} inner rest translucent`).toBeLessThan(0.65);
          if (spec.id === 'catppuccin-latte' || spec.id === 'github-light') {
            const innerComp = compositeOverHex(innerRest, palette.base);
            const surfaceComp = compositeOverHex(getVar('--mx-glass-surface-bg'), palette.base);
            expect(
              contrastRatio(innerComp, palette.base),
              `${spec.id} Light+Glassy inner control separation from base`,
            ).toBeGreaterThanOrEqual(1.08);
            expect(
              contrastRatio(surfaceComp, palette.base),
              `${spec.id} Light+Glassy surface pill separation from base`,
            ).toBeGreaterThanOrEqual(1.08);
          }
          expect(
            contrastRatio(
              compositeOverHex(innerRest, compositeOverHex(chromeBg, palette.base)),
              compositeOverHex(innerActive, compositeOverHex(chromeBg, palette.base)),
            ),
            `${spec.id} inner rest vs active shift`,
          ).toBeGreaterThanOrEqual(1.03);

          for (const varName of glassSurfaceVars) {
            const fgRgba = getVar(varName);
            for (const [peakName, peakHex] of auraPeaks) {
              const composited = compositeOverHex(fgRgba, peakHex);
              const tr = contrastRatio(palette.text, composited);
              const sr = contrastRatio(palette.subtext, composited);
              if (tr < minGlassTierTextContrast) {
                minGlassTierTextContrast = tr;
                worstGlassTierTextInfo = `${spec.id} ${varName} over ${peakName} (${composited})`;
              }
              if (sr < minGlassTierSubtextContrast) {
                minGlassTierSubtextContrast = sr;
                worstGlassTierSubtextInfo = `${spec.id} ${varName} over ${peakName} (${composited})`;
              }
            }
          }

          for (const status of [palette.success, palette.warning, palette.danger]) {
            minBorderContrast = Math.min(
              minBorderContrast,
              contrastRatio(status, palette.base),
              contrastRatio(status, palette.mantle),
            );
          }

          minClaudeContrast = Math.min(
            minClaudeContrast,
            contrastRatio(claude, palette.base),
            contrastRatio(claude, palette.mantle),
            contrastRatio(claude, palette.surface),
            contrastRatio(claude, notifBg),
          );
        }
      }
    }

    expect(minPressShift).toBeGreaterThanOrEqual(1.15);
    expect(minTextContrast).toBeGreaterThanOrEqual(7.0);
    expect(minSubtextContrast).toBeGreaterThanOrEqual(4.5);
    expect(minGlassSubtextContrast).toBeGreaterThanOrEqual(4.5);
    expect(minRawAuraSubtextContrast, worstRawAuraInfo).toBeGreaterThanOrEqual(4.5);
    expect(minGlassTierTextContrast, worstGlassTierTextInfo).toBeGreaterThanOrEqual(7.0);
    expect(minGlassTierSubtextContrast, worstGlassTierSubtextInfo).toBeGreaterThanOrEqual(4.5);
    expect(minDotContrast).toBeGreaterThanOrEqual(3.0);
    expect(minBorderContrast).toBeGreaterThanOrEqual(3.0);
    expect(minClaudeContrast).toBeGreaterThanOrEqual(3.0);
  }, 15000);

  it('wires backdrop intensity segmented control and custom hex accent input in AppearanceTab', () => {
    const t = stringsFor('en');
    const onChangeBackdropIntensity = vi.fn();
    const onSelectAccent = vi.fn();
    render(
      <AppearanceTab
        t={t}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        uiStyle="glassy"
        backdropIntensity="vivid"
        enhancedEffects
        hasResetDesktopConfig={false}
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={onSelectAccent}
        onChangeLang={vi.fn()}
        onChangeBackdropIntensity={onChangeBackdropIntensity}
        onRequestResetDesktop={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    const vividBtn = screen.getByRole('button', { name: 'Vivid' });
    const subtleBtn = screen.getByRole('button', { name: 'Subtle' });
    const offBtn = screen.getByRole('button', { name: 'Off' });
    expect(vividBtn.getAttribute('aria-pressed')).toBe('true');
    expect(subtleBtn.getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(subtleBtn);
    expect(onChangeBackdropIntensity).toHaveBeenCalledWith('subtle');
    fireEvent.click(offBtn);
    expect(onChangeBackdropIntensity).toHaveBeenCalledWith('off');

    const hexInput = screen.getByPlaceholderText('#RRGGBB') as HTMLInputElement;
    fireEvent.change(hexInput, { target: { value: '#12z' } });
    expect(screen.getByRole('alert')).toBeTruthy();
    expect(onSelectAccent).not.toHaveBeenCalled();

    fireEvent.change(hexInput, { target: { value: ' #38bdf8 ' } });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(onSelectAccent).toHaveBeenCalledWith('#38BDF8');

    const colorInput = screen.getByLabelText('Custom accent color picker') as HTMLInputElement;
    fireEvent.change(colorInput, { target: { value: '#a855f7' } });
    expect(onSelectAccent).toHaveBeenCalledWith('#A855F7');
  });

  it('disables backdrop intensity buttons and shows Glassy-only caption when uiStyle is basic', () => {
    const t = stringsFor('en');
    const onChangeBackdropIntensity = vi.fn();
    render(
      <AppearanceTab
        t={t}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        uiStyle="basic"
        backdropIntensity="vivid"
        enhancedEffects={false}
        hasResetDesktopConfig={false}
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onChangeBackdropIntensity={onChangeBackdropIntensity}
        onRequestResetDesktop={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(screen.getByText('Glassy UI style only.')).toBeTruthy();
    for (const label of ['Off', 'Subtle', 'Vivid']) {
      const btn = screen.getByRole('button', { name: label }) as HTMLButtonElement;
      expect(btn.disabled).toBe(true);
      fireEvent.click(btn);
    }
    expect(onChangeBackdropIntensity).not.toHaveBeenCalled();
  });

  it('keeps press fixes, glassy gating, reduced-motion, and theme-aware BrandIcons in CSS/TSX sources', async () => {
    const [appCss, controlsCss, sidebarCss, transcriptCss, glassyCss] = await Promise.all([
      readSrc('../styles/app.css'),
      readSrc('../styles/controls.css'),
      readSrc('../styles/sidebarTools.css'),
      readSrc('../styles/transcriptTools.css'),
      readSrc('../styles/glassy.css'),
    ]);
    // Filled controls no longer turn translucent via --mx-press on :active
    expect(controlsCss).not.toMatch(/\.mx-select-trigger:active:not\(:disabled\)\s*\{\s*background:\s*var\(--mx-press\)/);
    expect(controlsCss).toMatch(/\.mx-effort-pill:active\s*\{\s*background:\s*var\(--mx-mantle-press\)/);
    expect(controlsCss).toMatch(/\.mx-composer-circle-btn:active:not\(:disabled\)\s*\{\s*background:\s*var\(--mx-surface-press\)/);
    expect(controlsCss).toMatch(/\.mx-voice-lang-btn:active\s*\{\s*background:\s*var\(--mx-surface-press\)/);
    expect(controlsCss).toMatch(/\.mx-att-chip\.clickable:active\s*\{\s*background:\s*var\(--mx-surface-press\)/);
    expect(controlsCss).toMatch(/\.mx-host-pill:active\s*\{\s*background:\s*var\(--mx-surface-press\)/);
    expect(appCss).toMatch(/\.mx-btn-outlined:active:not\(:disabled\)\s*\{\s*background:\s*var\(--mx-card-control-press\)/);
    expect(appCss).toMatch(/\.mx-agent-card:active:not\(:disabled\)\s*\{\s*background:\s*var\(--mx-surface-press\)/);
    expect(appCss).toMatch(/\.mx-kbd-btn:active\s*\{\s*background:\s*var\(--mx-base-press\)/);
    expect(transcriptCss).toMatch(/\.mx-transcript-prev-prompt-btn:active\s*\{\s*background:\s*var\(--mx-surface-press\)/);
    expect(transcriptCss).toMatch(/\.mx-jump-latest-btn:active:not\(:disabled\)\s*\{\s*background:\s*var\(--mx-surface-press\)/);

    // Nested :active scoped with :not(:has(button:active))
    expect(appCss).toContain('.mx-project-row:active:not(:has(button:active))');
    expect(appCss).toContain('.mx-session-row:active:not(:has(button:active))');
    expect(appCss).toContain('.mx-notif-banner:active:not(:has(button:active))');
    expect(controlsCss).toContain('.mx-file-viewer-tab:active:not(:has(button:active))');

    // .active precedes :active on controls whose active state previously hid press
    expect(sidebarCss.indexOf('.mx-settings-nav-item.active {')).toBeLessThan(
      sidebarCss.indexOf('.mx-settings-nav-item:active {'),
    );
    expect(sidebarCss.indexOf('.mx-sidebar-chip.active {')).toBeLessThan(
      sidebarCss.indexOf('.mx-sidebar-chip:active {'),
    );
    expect(appCss.indexOf('.mx-term-tab.active {')).toBeLessThan(appCss.indexOf('.mx-term-tab:active {'));

    // Symmetric summary pill padding & theme-aware .mx-file-link + missing :active controls
    expect(appCss).toContain('.mx-steps-summary {');
    expect(appCss).not.toContain('padding: 4px 8px 4px 2px;');
    expect(controlsCss).not.toContain('rgba(137, 180, 250, 0.14)');
    expect(transcriptCss).toContain('.mx-transcript-search-older-btn:active:not(:disabled)');
    expect(controlsCss).toContain('.mx-file-viewer-tab-close:active');
    expect(controlsCss).toContain('.mx-att-tile-remove:active');
    expect(appCss).toContain('.mx-orch-card-toggle:active');
    expect(appCss).toContain('.mx-switch:active:not(:disabled)');

    // Custom Modex checkbox replaces raw GTK/OS squares in both Basic and Glassy modes
    expect(appCss).toContain('.mx-checkbox,');
    expect(appCss).toContain(":where(.mx-shell, .mx-modal-backdrop, .mx-modal-card) input[type='checkbox']");
    expect(appCss).toMatch(/\.mx-checkbox,[\s\S]*?appearance:\s*none;/);
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-checkbox,");

    // Sculpted Liquid Glass pearl-droplet switch thumb & borderless solid danger stop button
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-switch-thumb");
    expect(glassyCss).toMatch(/:root\[data-ui-style='glassy'\]\s*\.mx-switch-thumb\s*\{[^}]*radial-gradient/);
    expect(controlsCss).toMatch(/\.mx-send-icon-btn\.stop-btn\s*\{[^}]*background:\s*var\(--mx-danger\);[^}]*border-color:\s*transparent;/);
    expect(controlsCss).toMatch(/\.mx-voice-btn\.listening\s*\{[^}]*border-color:\s*transparent;/);
    expect(controlsCss).toMatch(/\.mx-voice-stop-btn\s*\{[^}]*border:\s*0\.5px solid transparent;/);
    expect(glassyCss).toMatch(/:root\[data-ui-style='glassy'\]\s*\.mx-send-icon-btn\.stop-btn\s*\{[^}]*background-color:\s*var\(--mx-danger\);[^}]*border-color:\s*transparent;/);
    expect(glassyCss).toMatch(/:root\[data-ui-style='glassy'\]\s*\.mx-voice-stop-btn\s*\{[^}]*border-color:\s*transparent;/);

    // Glassy CSS strictly gated & honors reduced motion
    expect(glassyCss).toContain(":root[data-ui-style='glassy']");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-glass-surface");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-shell");
    expect(glassyCss).toContain(".mx-shell > .mx-ambient-aura");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-shell:has(> .mx-ambient-aura)");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'][data-backdrop-intensity='off'] .mx-ambient-aura");
    expect(glassyCss).toContain(":root[data-ui-style='basic'] .mx-ambient-aura");
    expect(glassyCss).toContain("--mx-glass-aura-a");
    expect(glassyCss).toContain("--mx-glass-aura-b");
    expect(glassyCss).toContain("--mx-glass-aura-c");
    expect(glassyCss).toContain("--mx-glass-aura-d");
    expect(glassyCss).toContain("--mx-glass-aura-plan");
    expect(glassyCss).toContain("animation: mx-aura-drift 16s ease-in-out infinite alternate");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'][data-enhanced-effects='true'][data-session-working='true']:not([data-backdrop-intensity='off'])");
    expect(glassyCss).toMatch(/:root\[data-ui-style='glassy'\]\s*\.mx-topbar\s*\{[^}]*z-index:\s*30/);
    expect(glassyCss).toMatch(/@media\s*\(max-width:\s*960px\)[\s\S]*?:root\[data-ui-style='glassy'\]\s*\.mx-sidebar,[\s\S]*?:root\[data-ui-style='glassy'\]\s*\.mx-inspector/);
    expect(glassyCss).toMatch(/@media\s*\(min-width:\s*961px\)[\s\S]*?:root\[data-ui-style='glassy'\]\s*\.mx-sidebar[\s\S]*?:root\[data-ui-style='glassy'\]\s*\.mx-inspector/);
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-card");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-modal-card .mx-card");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-topbar .mx-btn-icon:not(.mx-btn-primary):not(.mx-btn-danger)");
    expect(glassyCss).toContain('--mx-glass-inner-control-bg');
    expect(glassyCss).toContain('--mx-glass-inner-control-hover-bg');
    expect(glassyCss).toContain('--mx-glass-inner-control-active-bg');
    expect(glassyCss).toContain(":root[data-ui-style='glassy'][data-enhanced-effects='false']");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-composer-outer");
    expect(glassyCss).toContain('--mx-composer-height');
    expect(glassyCss).toContain(":root[data-enhanced-effects='true']");
    expect(glassyCss).toContain(":root[data-enhanced-effects='true'] .mx-subagent-tabpanel-inner");
    expect(glassyCss).toContain('@media (prefers-reduced-motion: reduce)');
    expect(controlsCss).toContain('var(--mx-glass-notice-bg');
    expect(controlsCss).toContain('var(--mx-glass-checker');
    expect(controlsCss).not.toContain('.mx-markdown table');
    expect(appCss).toContain('.mx-subcard {');
    expect(appCss).toContain('.mx-empty-hint {');
    expect(brandIconsSource).toContain('fill="var(--mx-claude-brand, #D97757)"');
  });

  it('omits Loader2 spinner inside ModelEffortPopover Orchestrator skeleton loading state', () => {
    const t = stringsFor('en');
    const onSelectModel = vi.fn(() => new Promise(() => {}));
    const { container } = render(
      <ModelEffortPopover
        t={t}
        hasActiveThread
        models={[
          { id: 'gemini-4-neon', displayName: 'Gemini 4 Neon', isDefault: true },
          { id: 'gemini-pro-orchestrator', displayName: 'Orchestrator' },
        ]}
        selectedModel="gemini-4-neon"
        selectedEffort="high"
        thoughtOptions={[]}
        plannerOption={null}
        executorOption={null}
        onSelectModel={onSelectModel}
        onSelectEffort={vi.fn()}
        onSelectOption={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: `${t.modelLabel} & ${t.effortLabel}` }));
    fireEvent.click(screen.getByRole('menuitemradio', { name: /Orchestrator/i }));
    expect(screen.getByText('Loading roles…')).toBeTruthy();
    const skelCard = container.querySelector('.mx-skeleton-card');
    expect(skelCard).not.toBeNull();
    expect(skelCard?.querySelector('.mx-spin')).toBeNull();
  });
});
