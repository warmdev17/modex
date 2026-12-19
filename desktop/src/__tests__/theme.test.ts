import { describe, expect, it } from 'vitest';
import {
  ACCENT_PRESETS,
  MODEX_THEMES,
  contrastRatio,
  resolveActiveThemeId,
  resolveThemeAndSyntax,
} from '../theme/catalog';
import {
  SELECTION_STYLE_ID,
  applyThemeVariables,
  buildXtermTheme,
  resolveSelectionBackground,
} from '../theme/applyTheme';

describe('Modex Theme Catalog', () => {
  it('provides all 19 curated dark and light themes with readable accent contrast', () => {
    const dark = MODEX_THEMES.filter((t) => t.palette.isDark);
    const light = MODEX_THEMES.filter((t) => !t.palette.isDark);
    expect(MODEX_THEMES.length).toBe(19);
    expect(dark.length).toBe(12);
    expect(light.length).toBe(7);

    for (const spec of MODEX_THEMES) {
      const ratio = contrastRatio(spec.palette.accent, spec.palette.onAccent);
      expect(ratio, `low contrast on ${spec.id}`).toBeGreaterThanOrEqual(4.5);
    }
  });

  it('avoids pink collision between primary accent override and Plan mode pink accent', () => {
    const basePink = resolveThemeAndSyntax('catppuccin-mocha', 'theme').palette.planAccent;
    const resolvedPinkOverride = resolveThemeAndSyntax('catppuccin-mocha', 'pink');
    expect(resolvedPinkOverride.palette.accent).toBe('#F472B6');
    expect(resolvedPinkOverride.palette.planAccent).not.toBe(basePink);
    expect(resolvedPinkOverride.palette.planAccent).toBe('#7AA2F7');

    const resolvedLight = resolveThemeAndSyntax('catppuccin-latte', 'pink');
    expect(resolvedLight.palette.planAccent).toBe('#1D4ED8');
    expect(ACCENT_PRESETS.length).toBe(9);
  });

  it('resolves system theme fallback cleanly and produces hex xterm theme', () => {
    expect(resolveActiveThemeId('system', 'nord', 'rose-pine-dawn', true)).toBe('nord');
    expect(resolveActiveThemeId('system', 'nord', 'rose-pine-dawn', false)).toBe('rose-pine-dawn');

    const { palette, syntax } = resolveThemeAndSyntax('catppuccin-mocha', 'blue');
    const xt = buildXtermTheme(palette, syntax);
    expect(xt.background).toBe(palette.crust);
    expect(xt.foreground).toBe(palette.text);
    expect(xt.cursor).toBe(palette.accent);
  });

  it('uses translucent accent selection colors without overriding foreground syntax colors', () => {
    const dark = resolveThemeAndSyntax('catppuccin-mocha', 'theme');
    const light = resolveThemeAndSyntax('catppuccin-latte', 'theme');
    const pink = resolveThemeAndSyntax('catppuccin-mocha', 'pink');

    expect(resolveSelectionBackground(dark.palette)).toBe('rgba(137, 180, 250, 0.32)');
    expect(resolveSelectionBackground(light.palette)).toBe('rgba(30, 102, 245, 0.28)');
    expect(resolveSelectionBackground(pink.palette)).toBe('rgba(244, 114, 182, 0.32)');
    expect(buildXtermTheme(dark.palette, dark.syntax).selectionBackground).toBe(
      resolveSelectionBackground(dark.palette),
    );
    expect(buildXtermTheme(light.palette, light.syntax).selectionBackground).toBe(
      resolveSelectionBackground(light.palette),
    );

    try {
      applyThemeVariables(dark.palette, dark.syntax);
      expect(document.documentElement.style.getPropertyValue('--mx-selection-bg')).toBe(
        'rgba(137, 180, 250, 0.32)',
      );
      let styles = document.querySelectorAll(`#${SELECTION_STYLE_ID}`);
      expect(styles.length).toBe(1);
      expect(styles[0].textContent).toContain('background-color: rgba(137, 180, 250, 0.32)');
      expect(styles[0].textContent).not.toContain('var(');
      expect(styles[0].textContent).not.toMatch(/(^|[\s;{])color\s*:/);

      applyThemeVariables(pink.palette, pink.syntax);
      expect(document.documentElement.style.getPropertyValue('--mx-selection-bg')).toBe(
        'rgba(244, 114, 182, 0.32)',
      );
      styles = document.querySelectorAll(`#${SELECTION_STYLE_ID}`);
      expect(styles.length).toBe(1);
      expect(styles[0].textContent).toContain('background-color: rgba(244, 114, 182, 0.32)');
      expect(styles[0].textContent).not.toContain('var(');
      expect(styles[0].textContent).not.toMatch(/(^|[\s;{])color\s*:/);
    } finally {
      document.getElementById(SELECTION_STYLE_ID)?.remove();
    }
  });
});
