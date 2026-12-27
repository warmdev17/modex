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

func TestNormalizeCustomAccentHex(t *testing.T) {
	valid := []struct {
		raw  string
		want string
	}{
		{raw: "#12ab3f", want: "#12AB3F"},
		{raw: "#ABCDEF", want: "#ABCDEF"},
		{raw: "  #00ff88  ", want: "#00FF88"},
		{raw: "\t#a1b2c3", want: "#A1B2C3"},
	}
	for _, tc := range valid {
		got, ok := NormalizeCustomAccentHex(tc.raw)
		if !ok || got != tc.want {
			t.Fatalf("NormalizeCustomAccentHex(%q) = (%q, %v), want (%q, true)", tc.raw, got, ok, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"#fff",
		"#FFF",
		"#12345",
		"#1234567",
		"#12345678",
		"123456",
		"#gggggg",
		"#12 345",
		"#12 3456",
		"#123456\n",
		"\n#123456",
		"#12\n3456",
		"#123456\r",
		"#123456\x00",
		"cyan",
		"theme",
		"##123456",
	}
	for _, raw := range invalid {
		if got, ok := NormalizeCustomAccentHex(raw); ok || got != "" {
			t.Fatalf("NormalizeCustomAccentHex(%q) = (%q, %v), want (\"\", false)", raw, got, ok)
		}
	}
}

func TestResolveCustomAccentHexAndPlanCollision(t *testing.T) {
	greenDark := Resolve("dark", "catppuccin-mocha", "catppuccin-latte", " #22c55e ", true)
	if greenDark.AccentID != "#22C55E" || greenDark.Palette.Accent != "#22C55E" {
		t.Fatalf("expected custom accent #22C55E, got id=%q accent=%q", greenDark.AccentID, greenDark.Palette.Accent)
	}
	if greenDark.Palette.OnAccent != ContrastInkFor("#22C55E") {
		t.Fatalf("unexpected OnAccent %q for #22C55E", greenDark.Palette.OnAccent)
	}
	if greenDark.Palette.PlanAccent != "#F5C2E7" {
		t.Fatalf("expected default PlanAccent kept for #22C55E, got %q", greenDark.Palette.PlanAccent)
	}

	blueLight := Resolve("light", "catppuccin-mocha", "github-light", "#1d4ed8", false)
	if blueLight.AccentID != "#1D4ED8" || blueLight.Palette.Accent != "#1D4ED8" || blueLight.Palette.OnAccent != "#FFFFFF" {
		t.Fatalf("unexpected light custom resolve: %+v", blueLight.Palette)
	}

	pinkDark := Resolve("dark", "catppuccin-mocha", "catppuccin-latte", "#f472b6", true)
	if pinkDark.AccentID != "#F472B6" || pinkDark.Palette.Accent != "#F472B6" {
		t.Fatalf("expected pink custom accent #F472B6, got id=%q accent=%q", pinkDark.AccentID, pinkDark.Palette.Accent)
	}
	if pinkDark.Palette.PlanAccent == "#F5C2E7" ||
		HueDeltaDegrees(pinkDark.Palette.PlanAccent, pinkDark.Palette.Accent) < 55 ||
		colorRGBDistance(pinkDark.Palette.PlanAccent, pinkDark.Palette.Accent) < 0.45 {
		t.Fatalf("expected PlanAccent to avoid pink custom collision, got plan=%q accent=%q", pinkDark.Palette.PlanAccent, pinkDark.Palette.Accent)
	}

	roseLight := Resolve("light", "catppuccin-mocha", "catppuccin-latte", "#e11d48", false)
	if roseLight.AccentID != "#E11D48" || roseLight.Palette.Accent != "#E11D48" {
		t.Fatalf("expected rose custom accent #E11D48, got id=%q accent=%q", roseLight.AccentID, roseLight.Palette.Accent)
	}
	if HueDeltaDegrees(roseLight.Palette.PlanAccent, roseLight.Palette.Accent) < 55 ||
		colorRGBDistance(roseLight.Palette.PlanAccent, roseLight.Palette.Accent) < 0.45 {
		t.Fatalf("expected PlanAccent to avoid rose custom collision, got plan=%q accent=%q", roseLight.Palette.PlanAccent, roseLight.Palette.Accent)
	}

	for _, bad := range []string{"#fff", "#12345678", "#123456\n"} {
		fb := Resolve("dark", "catppuccin-mocha", "catppuccin-latte", bad, true)
		if fb.AccentID != "theme" || fb.Palette.Accent != "#89B4FA" {
			t.Fatalf("expected fallback for %q, got id=%q accent=%q", bad, fb.AccentID, fb.Palette.Accent)
		}
	}
}
