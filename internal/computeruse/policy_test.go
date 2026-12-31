package computeruse

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestConfigLoadSaveAndCorruptRecovery(t *testing.T) {
	dir := t.TempDir()

	// Missing config defaults to disabled with no warning.
	cfg, warn := LoadConfig(dir)
	if cfg.Enabled {
		t.Fatal("expected default Enabled=false")
	}
	if warn != "" {
		t.Fatalf("unexpected warning for missing config: %q", warn)
	}

	// Save clamps values and sets mode 0600.
	saved := DefaultConfig()
	saved.Enabled = true
	saved.Width = 5000 // clamped to 1920
	saved.StreamMaxFPS = 99
	saved.StreamIdleFPS = 50
	if err := SaveConfig(dir, saved); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, configFileName))
	if err != nil {
		t.Fatalf("Stat config: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 config mode, got %o", perm)
		}
	}
	loaded, warn := LoadConfig(dir)
	if warn != "" {
		t.Fatalf("unexpected warning after valid save: %q", warn)
	}
	if !loaded.Enabled || loaded.Width != 1920 || loaded.StreamMaxFPS != 15 || loaded.StreamIdleFPS != 5 {
		t.Fatalf("unexpected clamped config: %+v", loaded)
	}

	// Corrupt config recovers safely to disabled.
	if err := os.WriteFile(filepath.Join(dir, configFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	recovered, warn := LoadConfig(dir)
	if recovered.Enabled {
		t.Fatal("corrupt config must fall back to Enabled=false")
	}
	if warn == "" {
		t.Fatal("expected warning for corrupt config")
	}
}

func TestNormToPixel(t *testing.T) {
	px, py, err := NormToPixel(0, 0, 1280, 720)
	if err != nil || px != 0 || py != 0 {
		t.Fatalf("origin mismatch: (%d,%d) err=%v", px, py, err)
	}
	px, py, err = NormToPixel(1000, 1000, 1280, 720)
	if err != nil || px != 1279 || py != 719 {
		t.Fatalf("corner mismatch: (%d,%d) err=%v", px, py, err)
	}
	px, py, err = NormToPixel(500, 500, 1280, 720)
	if err != nil || px != 639 || py != 359 {
		t.Fatalf("center mismatch: (%d,%d) err=%v", px, py, err)
	}
	for _, tc := range [][2]int{{-1, 10}, {10, -1}, {1001, 500}, {500, 1001}} {
		if _, _, err := NormToPixel(tc[0], tc[1], 1280, 720); err == nil {
			t.Fatalf("expected error for out-of-range coords %v", tc)
		}
	}
}

func TestValidateKeyComboAndURL(t *testing.T) {
	valid := map[string]string{
		"enter":       "Return",
		"esc":         "Escape",
		"ctrl+l":      "ctrl+l",
		"Control+Tab": "ctrl+Tab",
		"shift+F5":    "shift+F5",
		"a":           "a",
	}
	for in, want := range valid {
		got, err := ValidateKeyCombo(in)
		if err != nil || got != want {
			t.Fatalf("ValidateKeyCombo(%q) = (%q, %v), want %q", in, got, err, want)
		}
	}
	invalid := []string{
		"", "ctrl+alt+F1", "ctrl+alt+F12", "XF86PowerOff", "Return;id", "a\nb", "ctrl+alt+shift+super+a", "unknownkey",
	}
	for _, in := range invalid {
		if _, err := ValidateKeyCombo(in); err == nil {
			t.Fatalf("expected ValidateKeyCombo(%q) to fail", in)
		}
	}

	if err := ValidateAppURL(""); err != nil {
		t.Fatalf("empty url should pass: %v", err)
	}
	if err := ValidateAppURL("https://example.com/test"); err != nil {
		t.Fatalf("https url should pass: %v", err)
	}
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "chrome://settings", "http://", "https://a\nb"} {
		if err := ValidateAppURL(bad); err == nil {
			t.Fatalf("expected ValidateAppURL(%q) to fail", bad)
		}
	}
}

func TestRateLimiterAndStepBudget(t *testing.T) {
	now := time.Unix(1000, 0)
	rl := NewRateLimiter(2)
	rl.nowFn = func() time.Time { return now }
	if !rl.Allow() || !rl.Allow() {
		t.Fatal("first two calls should succeed")
	}
	if rl.Allow() {
		t.Fatal("third call in same second should be rejected")
	}
	now = now.Add(1100 * time.Millisecond)
	if !rl.Allow() {
		t.Fatal("call after window expiry should succeed")
	}

	sb := NewStepBudget(2)
	if n, ok := sb.Take(); !ok || n != 1 {
		t.Fatalf("take 1 failed: %d %v", n, ok)
	}
	if n, ok := sb.Take(); !ok || n != 2 {
		t.Fatalf("take 2 failed: %d %v", n, ok)
	}
	if _, ok := sb.Take(); ok {
		t.Fatal("take 3 should exceed budget")
	}
	sb.Reset()
	if n, ok := sb.Take(); !ok || n != 1 {
		t.Fatalf("take after reset failed: %d %v", n, ok)
	}
}

func TestRenderThumbnailWithDotAndBoundedJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for y := 0; y < 720; y++ {
		for x := 0; x < 1280; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 90, A: 255})
		}
	}

	data, w, h, err := EncodeBoundedJPEG(img, 1280, 68, DefaultMaxFrameBytes)
	if err != nil {
		t.Fatalf("EncodeBoundedJPEG: %v", err)
	}
	if w != 1280 || h != 720 || len(data) == 0 || len(data) > DefaultMaxFrameBytes {
		t.Fatalf("unexpected encoded JPEG: %dx%d %d bytes", w, h, len(data))
	}

	thumbB64, err := RenderThumbnailWithDot(img, 640, 360)
	if err != nil {
		t.Fatalf("RenderThumbnailWithDot: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(thumbB64))
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("jpeg decode: %v", err)
	}
	if decoded.Bounds().Dx() != ThumbnailWidth || decoded.Bounds().Dy() != ThumbnailHeight {
		t.Fatalf("unexpected thumbnail size: %v", decoded.Bounds())
	}
	// Center pixel should be strongly red from target dot.
	r, g, b, _ := decoded.At(ThumbnailWidth/2, ThumbnailHeight/2).RGBA()
	if r <= g || r <= b {
		t.Fatalf("expected red target dot at center, got RGBA=(%d,%d,%d)", r, g, b)
	}

	// Overview thumbnail without dot preserves aspect ratio and stays within budget.
	ovB64, err := RenderOverviewThumbnailFromJPEG(data, OverviewThumbnailWidth, -1, -1)
	if err != nil {
		t.Fatalf("RenderOverviewThumbnailFromJPEG: %v", err)
	}
	ovRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(ovB64))
	if err != nil {
		t.Fatalf("overview base64 decode: %v", err)
	}
	if len(ovRaw) == 0 || len(ovRaw) > MaxOverviewThumbnailBytes {
		t.Fatalf("unexpected overview JPEG size: %d bytes (max %d)", len(ovRaw), MaxOverviewThumbnailBytes)
	}
	ovImg, err := jpeg.Decode(bytes.NewReader(ovRaw))
	if err != nil {
		t.Fatalf("overview jpeg decode: %v", err)
	}
	if ovImg.Bounds().Dx() != OverviewThumbnailWidth || ovImg.Bounds().Dy() != 202 {
		t.Fatalf("unexpected overview dimensions: %v", ovImg.Bounds())
	}

	// Overview thumbnail with normalized dot overlays red dot at center.
	ovDotB64, err := RenderOverviewThumbnail(img, OverviewThumbnailWidth, 500, 500)
	if err != nil {
		t.Fatalf("RenderOverviewThumbnail dot: %v", err)
	}
	ovDotRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(ovDotB64))
	if err != nil {
		t.Fatalf("overview dot base64 decode: %v", err)
	}
	ovDotImg, err := jpeg.Decode(bytes.NewReader(ovDotRaw))
	if err != nil {
		t.Fatalf("overview dot jpeg decode: %v", err)
	}
	dr, dg, db, _ := ovDotImg.At(ovDotImg.Bounds().Dx()/2, ovDotImg.Bounds().Dy()/2).RGBA()
	if dr <= dg || dr <= db {
		t.Fatalf("expected red target dot at overview center, got RGBA=(%d,%d,%d)", dr, dg, db)
	}
}

func TestDomainGuardAndSensitiveActionPhrases(t *testing.T) {
	norm := NormalizeDomainPatterns([]string{"https://MyBank.COM/login", "  *.Chase.com ", "*", "bad host", "mybank.com"})
	if len(norm) != 2 || norm[0] != "mybank.com" || norm[1] != "*.chase.com" {
		t.Fatalf("unexpected normalized patterns: %v", norm)
	}
	if !MatchDomainPattern("secure.chase.com", "*.chase.com") || !MatchDomainPattern("chase.com", "*.chase.com") {
		t.Fatal("expected wildcard match for chase.com and subdomain")
	}
	if MatchDomainPattern("notchase.com", "*.chase.com") {
		t.Fatal("must not match suffix without dot boundary")
	}
	// Denylist overrides allowlist.
	if err := CheckDomainAllowed("https://secure.chase.com/home", []string{"*.chase.com"}, []string{"*.chase.com"}); !errors.Is(err, ErrDomainBlocked) {
		t.Fatalf("expected ErrDomainBlocked (denylist wins), got %v", err)
	}
	// Allowlist blocks non-matching hosts.
	if err := CheckDomainAllowed("https://example.com/", nil, []string{"github.com"}); !errors.Is(err, ErrDomainBlocked) {
		t.Fatalf("expected ErrDomainBlocked outside allowlist, got %v", err)
	}
	if err := CheckDomainAllowed("https://github.com/warmdev17/modex", DefaultDomainDenylist(), nil); err != nil {
		t.Fatalf("expected github.com allowed by default denylist, got %v", err)
	}
	if err := CheckDomainAllowed("http://localhost:3000/app", DefaultDomainDenylist(), nil); err != nil {
		t.Fatalf("expected localhost allowed by default denylist, got %v", err)
	}
	if err := CheckDomainAllowed("https://vault.bitwarden.com/", DefaultDomainDenylist(), nil); !errors.Is(err, ErrDomainBlocked) {
		t.Fatalf("expected bitwarden blocked by default denylist, got %v", err)
	}
	if _, ok := DetectSensitiveActionPhrase("Confirm Payment ($49)"); !ok {
		t.Fatal("expected sensitive phrase detection for Confirm Payment")
	}
	if _, ok := DetectSensitiveActionPhrase("Delete Repository"); !ok {
		t.Fatal("expected sensitive phrase detection for Delete Repository")
	}
	if _, ok := DetectSensitiveActionPhrase("Search docs"); ok {
		t.Fatal("unexpected sensitive phrase hit for Search docs")
	}
}

func TestExtensionTabCloseActionConfig(t *testing.T) {
	def := DefaultConfig()
	if def.ExtensionTabCloseAction != ExtensionTabCloseActionDetach {
		t.Fatalf("expected default detach, got %q", def.ExtensionTabCloseAction)
	}

	upperClose := " CLOSE "
	applied := def.Apply(ConfigPatch{ExtensionTabCloseAction: &upperClose})
	if applied.ExtensionTabCloseAction != ExtensionTabCloseActionClose {
		t.Fatalf("expected normalized close, got %q", applied.ExtensionTabCloseAction)
	}

	bogus := "yeet"
	fallback := applied.Apply(ConfigPatch{ExtensionTabCloseAction: &bogus})
	if fallback.ExtensionTabCloseAction != ExtensionTabCloseActionDetach {
		t.Fatalf("expected bogus value to normalize to detach, got %q", fallback.ExtensionTabCloseAction)
	}

	// Legacy computeruse.json without extension_tab_close_action loads safely as detach.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(`{"enabled":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, warn := LoadConfig(dir)
	if warn != "" {
		t.Fatalf("unexpected warn: %q", warn)
	}
	if !loaded.Enabled || loaded.ExtensionTabCloseAction != ExtensionTabCloseActionDetach {
		t.Fatalf("expected legacy config to load enabled+detach, got %+v", loaded)
	}
}
