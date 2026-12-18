package theme

import (
	"regexp"
	"testing"
)

var hexColorRE = regexp.MustCompile(`^#[0-9A-F]{6}$`)

func TestCatalogCompletenessAndValidHexColors(t *testing.T) {
	all := All()
	if len(all) != 19 {
		t.Fatalf("expected 19 themes, got %d", len(all))
	}
	if len(DarkThemes()) != 12 {
		t.Fatalf("expected 12 dark themes, got %d", len(DarkThemes()))
	}
	if len(LightThemes()) != 7 {
		t.Fatalf("expected 7 light themes, got %d", len(LightThemes()))
	}

	seen := make(map[string]struct{}, len(all))
	for _, spec := range all {
		if _, dup := seen[spec.ID]; dup {
			t.Fatalf("duplicate theme id %q", spec.ID)
		}
		seen[spec.ID] = struct{}{}
		colors := []string{
			spec.Palette.Base, spec.Palette.Mantle, spec.Palette.Crust, spec.Palette.Surface,
			spec.Palette.Overlay, spec.Palette.Hairline, spec.Palette.Text, spec.Palette.Subtext,
			spec.Palette.Accent, spec.Palette.PlanAccent, spec.Palette.Danger, spec.Palette.Success,
			spec.Palette.Warning, spec.Palette.Caution, spec.Palette.OnAccent, spec.Palette.OnPlan,
			spec.Syntax.Keyword, spec.Syntax.String, spec.Syntax.Number, spec.Syntax.Comment,
			spec.Syntax.Type, spec.Syntax.DiffAdd, spec.Syntax.DiffDel, spec.Syntax.DiffHunk,
			spec.Syntax.Function, spec.Syntax.Annotation, spec.Syntax.Operator,
		}
		for _, hex := range colors {
			if !hexColorRE.MatchString(hex) {
				t.Fatalf("theme %q has invalid hex color %q", spec.ID, hex)
			}
		}
	}

	accents := Accents()
	if len(accents) != 9 {
		t.Fatalf("expected 9 accent presets, got %d", len(accents))
	}
	for _, preset := range accents {
		if preset.ID == "theme" {
			continue
		}
		if !hexColorRE.MatchString(preset.DarkColor) || !hexColorRE.MatchString(preset.LightColor) {
			t.Fatalf("accent %q has invalid hex pair (%q, %q)", preset.ID, preset.DarkColor, preset.LightColor)
		}
	}
}

func TestResolveModesFallbackAndPlanCollisionAvoidance(t *testing.T) {
	def := Resolve("dark", "catppuccin-mocha", "catppuccin-latte", "theme", true)
	if def.Spec.ID != "catppuccin-mocha" || def.Palette.Accent != "#89B4FA" || def.Palette.PlanAccent != "#F5C2E7" {
		t.Fatalf("unexpected default mocha resolve: %+v", def)
	}
	if def.Palette.OnAccent != "#11111B" {
		t.Fatalf("expected dark ink on bright #89B4FA accent, got %q", def.Palette.OnAccent)
	}

	sysLight := Resolve("system", "tokyo-night", "github-light", "theme", false)
	if sysLight.Spec.ID != "github-light" || sysLight.Palette.IsDark {
		t.Fatalf("expected system light github-light, got %+v", sysLight.Spec)
	}
	if sysLight.Palette.OnAccent != "#FFFFFF" {
		t.Fatalf("expected white ink on dark #0969DA light-mode accent, got %q", sysLight.Palette.OnAccent)
	}

	fallback := Resolve("dark", "missing-theme", "missing-light", "missing-accent", true)
	if fallback.Spec.ID != "catppuccin-mocha" || fallback.AccentID != "theme" {
		t.Fatalf("expected fallback to mocha/theme, got %s", fallback.String())
	}

	pinkDark := Resolve("dark", "catppuccin-mocha", "catppuccin-latte", "pink", true)
	if pinkDark.Palette.Accent != "#F472B6" {
		t.Fatalf("expected pink accent #F472B6, got %q", pinkDark.Palette.Accent)
	}
	if pinkDark.Palette.PlanAccent == "#F5C2E7" || HueDeltaDegrees(pinkDark.Palette.PlanAccent, pinkDark.Palette.Accent) < 55 {
		t.Fatalf("expected PlanAccent to avoid pink collision, got plan=%q accent=%q", pinkDark.Palette.PlanAccent, pinkDark.Palette.Accent)
	}

	redDracula := Resolve("dark", "dracula", "catppuccin-latte", "red", true)
	if HueDeltaDegrees(redDracula.Palette.PlanAccent, redDracula.Palette.Accent) < 55 {
		t.Fatalf("expected PlanAccent away from red accent, got plan=%q accent=%q", redDracula.Palette.PlanAccent, redDracula.Palette.Accent)
	}
}
