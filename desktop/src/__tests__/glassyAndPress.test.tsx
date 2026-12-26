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
import { applyDesktopDisplaySettings, applyThemeVariables } from '../theme/applyTheme';
import { MODEX_THEMES, contrastRatio, hexToRgb, resolveThemeAndSyntax } from '../theme/catalog';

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
  });

  it('defaults onboardingCompleted=false on fresh install, true on legacy upgrades, and clamps userGoals', () => {
    // Fresh empty install
    const fresh = loadPrefs();
    expect(fresh.uiStyle).toBe('glassy');
    expect(fresh.enhancedEffects).toBe(true);
    expect(fresh.onboardingCompleted).toBe(false);
    expect(fresh.userGoals).toEqual([]);

    // Legacy localStorage payload missing the new v123 keys
    localStorage.setItem(PREFS_KEY, JSON.stringify({ themeMode: 'dark', lang: 'vi' }));
    const legacyLocal = loadPrefs();
    expect(legacyLocal.uiStyle).toBe('glassy');
    expect(legacyLocal.enhancedEffects).toBe(true);
    expect(legacyLocal.onboardingCompleted).toBe(true);
    expect(legacyLocal.userGoals).toEqual([]);

    // Fresh disk bundle vs legacy disk bundle missing onboarding_completed / enhanced_effects
    expect(bundleToPrefs(makeBaseBundle()).onboardingCompleted).toBe(false);
    expect(bundleToPrefs(makeBaseBundle(), { hasLegacyLocalPrefs: true }).onboardingCompleted).toBe(true);
    const legacyDisk = bundleToPrefs(makeBaseBundle({ desktop_exists: true }));
    expect(legacyDisk.onboardingCompleted).toBe(true);
    expect(legacyDisk.enhancedEffects).toBe(true);
    expect(legacyDisk.uiStyle).toBe('glassy');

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
      enhancedEffects: false,
      onboardingCompleted: true,
      userGoals: ['Ship UI'],
    });
    expect(patch.desktop?.ui_style).toBe('basic');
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

  it('guarantees opaque press shifts, 3-tier glassy aura contrast, and WCAG contrast across all 19 themes (12 Dark + 7 Light)', () => {
    const rootStyle = document.documentElement.style;
    let minPressShift = Infinity;
    let minTextContrast = Infinity;
    let minSubtextContrast = Infinity;
    let minGlassSubtextContrast = Infinity;
    let minGlassTierTextContrast = Infinity;
    let minGlassTierSubtextContrast = Infinity;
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
      const { palette, syntax } = resolveThemeAndSyntax(spec.id, 'theme');
      applyThemeVariables(palette, syntax);

      const getVar = (name: string) => rootStyle.getPropertyValue(name).trim();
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

      // Aura B must derive from syntax.operator (cool teal/cyan/blue), never pink planAccent.
      const auraA = getVar('--mx-glass-aura-a');
      const auraB = getVar('--mx-glass-aura-b');
      const auraAParsed = parseRgba(auraA);
      const auraBParsed = parseRgba(auraB);
      const [accR, accG, accB] = hexToRgb(palette.accent);
      const [opR, opG, opB] = hexToRgb(syntax.operator);
      expect([auraAParsed.r, auraAParsed.g, auraAParsed.b], `${spec.id} aura-a RGB`).toEqual([accR, accG, accB]);
      expect([auraBParsed.r, auraBParsed.g, auraBParsed.b], `${spec.id} aura-b RGB`).toEqual([opR, opG, opB]);
      if (palette.planAccent.toUpperCase() !== syntax.operator.toUpperCase()) {
        const [plR, plG, plB] = hexToRgb(palette.planAccent);
        expect([auraBParsed.r, auraBParsed.g, auraBParsed.b], `${spec.id} aura-b != planAccent`).not.toEqual([plR, plG, plB]);
      }

      // Required 3-tier glassy tokens exist
      for (const token of [
        '--mx-glass-aura-c',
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

      // Opaque press deltas (including OLED Pure Black)
      minPressShift = Math.min(
        minPressShift,
        contrastRatio(palette.surface, getVar('--mx-surface-press')),
        contrastRatio(palette.mantle, getVar('--mx-mantle-press')),
        contrastRatio(palette.base, getVar('--mx-base-press')),
      );

      // Notification banner text & subtext contrast across resting, hover, active
      for (const bg of [notifBg, notifHover, notifPress]) {
        minTextContrast = Math.min(minTextContrast, contrastRatio(palette.text, bg));
        minSubtextContrast = Math.min(minSubtextContrast, contrastRatio(palette.subtext, bg));
        for (const status of [palette.success, palette.warning, palette.danger]) {
          minDotContrast = Math.min(minDotContrast, contrastRatio(status, bg));
        }
      }

      // Glassy translucent banner over worst canvas tier still meets AA 4.5:1 subtext
      for (const behind of [palette.base, palette.mantle, palette.surface]) {
        const composited = compositeOverHex(glassNotifBg, behind);
        minGlassSubtextContrast = Math.min(minGlassSubtextContrast, contrastRatio(palette.subtext, composited));
      }

      // All 3 glass tiers composited over ambient aura peaks
      const auraPeaks: Array<[string, string]> = [
        ['base', palette.base],
        ['mantle', palette.mantle],
        ['surface', palette.surface],
        ['accent@aura+base', compositeOverHex(auraA, palette.base)],
        ['operator@aura+base', compositeOverHex(auraB, palette.base)],
        ['accent@aura+surface', compositeOverHex(auraA, palette.surface)],
      ];
      // Tier-A sheer-glass inner controls composited over --mx-glass-chrome-bg over aura peaks
      const chromeBg = getVar('--mx-glass-chrome-bg');
      const innerRest = getVar('--mx-glass-inner-control-bg');
      const innerHover = getVar('--mx-glass-inner-control-hover-bg');
      const innerActive = getVar('--mx-glass-inner-control-active-bg');
      expect(parseRgba(innerRest).a, `${spec.id} inner rest translucent`).toBeLessThan(0.65);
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
            worstGlassTierTextInfo = `${spec.id} ${stateName} over ${peakName} (${composited})`;
          }
          if (sr < minGlassTierSubtextContrast) {
            minGlassTierSubtextContrast = sr;
            worstGlassTierSubtextInfo = `${spec.id} ${stateName} over ${peakName} (${composited})`;
          }
        }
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

      // Opaque semantic status border contrast against base & mantle >= 3.0:1
      for (const status of [palette.success, palette.warning, palette.danger]) {
        minBorderContrast = Math.min(
          minBorderContrast,
          contrastRatio(status, palette.base),
          contrastRatio(status, palette.mantle),
        );
      }

      // Claude brand icon >= 3.0:1 across base, mantle, surface, and notifBg
      minClaudeContrast = Math.min(
        minClaudeContrast,
        contrastRatio(claude, palette.base),
        contrastRatio(claude, palette.mantle),
        contrastRatio(claude, palette.surface),
        contrastRatio(claude, notifBg),
      );
    }

    expect(minPressShift).toBeGreaterThanOrEqual(1.15);
    expect(minTextContrast).toBeGreaterThanOrEqual(7.0);
    expect(minSubtextContrast).toBeGreaterThanOrEqual(4.5);
    expect(minGlassSubtextContrast).toBeGreaterThanOrEqual(4.5);
    expect(minGlassTierTextContrast, worstGlassTierTextInfo).toBeGreaterThanOrEqual(7.0);
    expect(minGlassTierSubtextContrast, worstGlassTierSubtextInfo).toBeGreaterThanOrEqual(4.5);
    expect(minDotContrast).toBeGreaterThanOrEqual(3.0);
    expect(minBorderContrast).toBeGreaterThanOrEqual(3.0);
    expect(minClaudeContrast).toBeGreaterThanOrEqual(3.0);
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

    // Glassy CSS strictly gated & honors reduced motion
    expect(glassyCss).toContain(":root[data-ui-style='glassy']");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-glass-surface");
    expect(glassyCss).toContain(":root[data-ui-style='glassy'] .mx-shell");
    expect(glassyCss).toContain('--mx-glass-aura-a');
    expect(glassyCss).toContain('--mx-glass-aura-b');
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
