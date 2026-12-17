import { describe, expect, it } from 'vitest';
import {
  ACCENT_PRESETS,
  MODEX_THEMES,
  contrastRatio,
  resolveActiveThemeId,
  resolveThemeAndSyntax,
} from '../theme/catalog';
import { buildXtermTheme } from '../theme/applyTheme';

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
});
