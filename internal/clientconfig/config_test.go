package clientconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDefaultsPermsAndModexConfigDirEnv(t *testing.T) {
	customDir := filepath.Join(t.TempDir(), "nested", "modex")
	t.Setenv("MODEX_CONFIG_DIR", customDir)
	if got := DefaultDir(); got != customDir {
		t.Fatalf("expected MODEX_CONFIG_DIR %q, got %q", customDir, got)
	}

	empty := NewStore("")
	if _, err := empty.Reset("all"); err != nil {
		t.Fatalf("empty store Reset must no-op cleanly, got %v", err)
	}
	if bundle := empty.LoadBundle(); bundle.Shared.DarkTheme != "catppuccin-mocha" || bundle.Desktop.Zoom != 100 || bundle.Desktop.ShowTopbarUsage || bundle.Shared.DetailMode != "vibe" || !bundle.TUI.ShowQuotaInSidebar {
		t.Fatalf("unexpected empty store defaults: %+v", bundle)
	}

	store := NewStore(customDir)
	saved, err := store.SaveShared(DefaultSharedConfig())
	if err != nil {
		t.Fatalf("SaveShared: %v", err)
	}
	if saved.DarkTheme != "catppuccin-mocha" || !saved.Notifications.InApp {
		t.Fatalf("unexpected saved shared config: %+v", saved)
	}
	if runtime.GOOS != "windows" {
		dInfo, err := os.Stat(customDir)
		if err != nil || dInfo.Mode().Perm() != 0o700 {
			t.Fatalf("expected 0700 dir perm, got %v err=%v", dInfo.Mode().Perm(), err)
		}
		fInfo, err := os.Stat(filepath.Join(customDir, SharedFileName))
		if err != nil || fInfo.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 file perm, got %v err=%v", fInfo.Mode().Perm(), err)
		}
	}
}

func TestLegacyPartialTUIUpgradeAndCorruptRecovery(t *testing.T) {
	dir := t.TempDir()
	tuiPath := filepath.Join(dir, TUIFileName)
	if err := os.WriteFile(tuiPath, []byte(`{"show_home_recent": true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(dir)
	tui := store.LoadTUI()
	if !tui.ShowHomeRecent {
		t.Fatal("expected legacy show_home_recent=true preserved")
	}
	if !tui.ShowHeaderMeta || !tui.ShowFooterHints || !tui.ShowWorkspacePath || !tui.ShowQuotaInSidebar || tui.SidebarWidth != 32 || tui.Keybindings.Palette != "ctrl+p" {
		t.Fatalf("legacy partial tui.json clobbered default fields: %+v", tui)
	}

	if err := os.WriteFile(tuiPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	recovered := store.LoadTUI()
	if recovered.ShowHomeRecent || recovered.SidebarPosition != "left" || recovered.Keybindings.ToggleSidebar != "ctrl+b" {
		t.Fatalf("corrupt JSON recovery failed: %+v", recovered)
	}
}

func TestMergePatchClampingKeyValidationAndReset(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	mergedShared, err := store.MergeSharedJSON(json.RawMessage(`{"dark_theme":"tokyo-night","notifications":{"sound":true}}`))
	if err != nil {
		t.Fatalf("MergeSharedJSON 1: %v", err)
	}
	if mergedShared.DarkTheme != "tokyo-night" || !mergedShared.Notifications.Sound || !mergedShared.Notifications.InApp {
		t.Fatalf("expected sound=true while preserving in_app=true, got %+v", mergedShared)
	}
	mergedShared, err = store.MergeSharedJSON(json.RawMessage(`{"accent":"cyan"}`))
	if err != nil {
		t.Fatalf("MergeSharedJSON 2: %v", err)
	}
	if mergedShared.DarkTheme != "tokyo-night" || mergedShared.Accent != "cyan" {
		t.Fatalf("expected dark_theme preserved across partial merge, got %+v", mergedShared)
	}

	if !DefaultDesktopConfig().CloseToTray {
		t.Fatalf("expected DefaultDesktopConfig().CloseToTray to default to true")
	}
	desktopPatch := json.RawMessage(`{
		"zoom": 999,
		"ui_font_size": 4,
		"chat_width": "full",
		"sidebar_position": "right",
		"close_to_tray": false,
		"projects_collapsed": true,
		"keybindings": {"palette": "CTRL+K", "toggle_sidebar": "ctrl+c", "toggle_mode": "not-a-key"}
	}`)
	mergedDesk, err := store.MergeDesktopJSON(desktopPatch)
	if err != nil {
		t.Fatalf("MergeDesktopJSON: %v", err)
	}
	if mergedDesk.Zoom != 150 || mergedDesk.UIFontSize != 12 || mergedDesk.ChatWidth != "full" || mergedDesk.SidebarPosition != "right" || mergedDesk.CloseToTray || !mergedDesk.ProjectsCollapsed {
		t.Fatalf("unexpected normalized desktop fields: %+v", mergedDesk)
	}
	if reloaded := store.LoadDesktop(); reloaded.CloseToTray || !reloaded.ProjectsCollapsed {
		t.Fatalf("expected explicit close_to_tray=false and projects_collapsed=true persisted on reload, got %+v", reloaded)
	}
	if mergedDesk.Keybindings.Palette != "ctrl+k" || mergedDesk.Keybindings.ToggleSidebar != "ctrl+b" || mergedDesk.Keybindings.ToggleMode != "ctrl+m" {
		t.Fatalf("expected ctrl+c / invalid keybindings rejected cleanly, got %+v", mergedDesk.Keybindings)
	}

	bundle, err := store.Reset("desktop")
	if err != nil {
		t.Fatalf("Reset desktop: %v", err)
	}
	if bundle.Desktop.Zoom != 100 || bundle.Desktop.ChatWidth != "wide" {
		t.Fatalf("expected desktop reset to defaults, got %+v", bundle.Desktop)
	}
	if bundle.Shared.DarkTheme != "tokyo-night" {
		t.Fatalf("expected shared preserved during desktop-only reset, got %+v", bundle.Shared)
	}

	if _, ok := NormalizeKeySpec("ctrl+c"); ok {
		t.Fatal("ctrl+c must not be overridable")
	}
	if norm, ok := NormalizeKeySpec(" CTRL+PLUS "); !ok || norm != "ctrl+=" {
		t.Fatalf("expected ctrl+plus canonicalized to ctrl+=, got %q %v", norm, ok)
	}
}

func TestDefaultAgentAndDefaultModelsRoundTripAndPatchReplace(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	cfg := DefaultSharedConfig()
	cfg.DefaultAgent = " Codex "
	cfg.DefaultModels = map[string]DefaultModelChoice{
		"CODEX":     {Model: " gpt-5.4 ", Effort: " high "},
		"claude":    {Model: "claude-sonnet-4-6", Effort: "bad\neffort"},
		"invalid!":  {Model: "x"},
		"empty":     {Model: "   ", Effort: "low"},
		"bad_model": {Model: "m\x00x", Effort: "low"},
	}
	saved, err := store.SaveShared(cfg)
	if err != nil {
		t.Fatalf("SaveShared: %v", err)
	}
	if saved.DefaultAgent != "codex" {
		t.Fatalf("expected normalized default_agent codex, got %q", saved.DefaultAgent)
	}
	if len(saved.DefaultModels) != 2 {
		t.Fatalf("expected 2 valid default_models entries, got %+v", saved.DefaultModels)
	}
	if saved.DefaultModels["codex"] != (DefaultModelChoice{Model: "gpt-5.4", Effort: "high"}) {
		t.Fatalf("unexpected codex default: %+v", saved.DefaultModels["codex"])
	}
	if saved.DefaultModels["claude"] != (DefaultModelChoice{Model: "claude-sonnet-4-6", Effort: ""}) {
		t.Fatalf("expected control-char effort stripped, got %+v", saved.DefaultModels["claude"])
	}

	reloaded := store.LoadShared()
	if reloaded.DefaultAgent != "codex" || reloaded.DefaultModels["codex"].Model != "gpt-5.4" {
		t.Fatalf("round-trip load mismatch: %+v", reloaded)
	}

	// Unrelated patch must preserve default_models.
	bundle, err := store.ApplyPatchJSON(json.RawMessage(`{"accent":"cyan"}`), nil)
	if err != nil {
		t.Fatalf("ApplyPatchJSON unrelated: %v", err)
	}
	if len(bundle.Shared.DefaultModels) != 2 || bundle.Shared.Accent != "cyan" {
		t.Fatalf("expected default_models preserved on unrelated patch, got %+v", bundle.Shared)
	}

	// Explicit default_models patch must replace instead of merging keys.
	bundle, err = store.ApplyPatchJSON(json.RawMessage(`{"default_models":{"codex":{"model":"gpt-5.5"}}}`), nil)
	if err != nil {
		t.Fatalf("ApplyPatchJSON replace: %v", err)
	}
	if len(bundle.Shared.DefaultModels) != 1 || bundle.Shared.DefaultModels["codex"] != (DefaultModelChoice{Model: "gpt-5.5"}) {
		t.Fatalf("expected default_models replaced wholesale, got %+v", bundle.Shared.DefaultModels)
	}

	// Empty object clears default_models completely.
	bundle, err = store.ApplyPatchJSON(json.RawMessage(`{"default_agent":"","default_models":{}}`), nil)
	if err != nil {
		t.Fatalf("ApplyPatchJSON clear: %v", err)
	}
	if bundle.Shared.DefaultAgent != "" || bundle.Shared.DefaultModels != nil {
		t.Fatalf("expected default_agent and default_models cleared, got agent=%q models=%+v", bundle.Shared.DefaultAgent, bundle.Shared.DefaultModels)
	}
}

func TestPinnedThreadsNormalizePreserveReplaceAndReload(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	// Build 55 unique IDs plus duplicates and blank/whitespace entries.
	raw := []string{"  th-1 ", "th-1", "  ", "th-2"}
	for i := 3; i <= 55; i++ {
		raw = append(raw, "th-"+string(rune('a'+(i%26)))+"-"+string(rune('0'+(i/10)))+string(rune('0'+(i%10))))
	}
	patchBytes, err := json.Marshal(map[string]any{"pinned_threads": raw})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := store.MergeDesktopJSON(patchBytes)
	if err != nil {
		t.Fatalf("MergeDesktopJSON pinned_threads: %v", err)
	}
	if len(merged.PinnedThreads) != 50 {
		t.Fatalf("expected pinned_threads capped at 50, got %d", len(merged.PinnedThreads))
	}
	if merged.PinnedThreads[0] != "th-1" || merged.PinnedThreads[1] != "th-2" {
		t.Fatalf("expected trimmed deduped order preserved, got %v", merged.PinnedThreads[:3])
	}

	// Unrelated desktop patch must preserve pinned_threads.
	merged, err = store.MergeDesktopJSON(json.RawMessage(`{"zoom":110}`))
	if err != nil {
		t.Fatalf("MergeDesktopJSON unrelated: %v", err)
	}
	if len(merged.PinnedThreads) != 50 || merged.Zoom != 110 {
		t.Fatalf("expected pinned_threads preserved across unrelated patch, got len=%d zoom=%d", len(merged.PinnedThreads), merged.Zoom)
	}

	// Reload from disk preserves pinned_threads.
	reloaded := store.LoadDesktop()
	if len(reloaded.PinnedThreads) != 50 || reloaded.PinnedThreads[0] != "th-1" {
		t.Fatalf("expected pinned_threads preserved on reload, got %v", reloaded.PinnedThreads)
	}

	// Explicit empty array clears pinned_threads and omits it on disk.
	cleared, err := store.MergeDesktopJSON(json.RawMessage(`{"pinned_threads":[]}`))
	if err != nil {
		t.Fatalf("MergeDesktopJSON clear: %v", err)
	}
	if len(cleared.PinnedThreads) != 0 {
		t.Fatalf("expected pinned_threads cleared, got %v", cleared.PinnedThreads)
	}
	rawDisk, err := os.ReadFile(filepath.Join(dir, DesktopFileName))
	if err != nil {
		t.Fatal(err)
	}
	if json.Valid(rawDisk) {
		var m map[string]any
		if err := json.Unmarshal(rawDisk, &m); err != nil {
			t.Fatal(err)
		}
		if _, exists := m["pinned_threads"]; exists {
			t.Fatalf("expected empty pinned_threads omitted from desktop.json, got %s", string(rawDisk))
		}
	}
}

func TestCustomSoundPathNormalizeSaveAndExplicitClear(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	wavPath := filepath.Join(t.TempDir(), "noti.wav")
	mp3Path := filepath.Join(t.TempDir(), "alert.MP3")

	cfg := DefaultSharedConfig()
	cfg.Notifications.CustomSoundPath = wavPath
	saved, err := store.SaveShared(cfg)
	if err != nil {
		t.Fatalf("SaveShared valid wav: %v", err)
	}
	if saved.Notifications.CustomSoundPath != wavPath {
		t.Fatalf("expected custom sound path %q preserved, got %q", wavPath, saved.Notifications.CustomSoundPath)
	}
	if reloaded := store.LoadShared(); reloaded.Notifications.CustomSoundPath != wavPath {
		t.Fatalf("expected custom sound path reloaded as %q, got %q", wavPath, reloaded.Notifications.CustomSoundPath)
	}

	// Reject relative paths, unsupported extensions, and control chars.
	for _, bad := range []string{"", "../evil.wav", "relative/noti.wav", "/etc/passwd", "/tmp/script.sh", wavPath + "\n"} {
		if got := NormalizeCustomSoundPath(bad); got != "" {
			t.Fatalf("expected invalid custom sound path %q normalized to empty, got %q", bad, got)
		}
	}
	if got := NormalizeCustomSoundPath(mp3Path); got != mp3Path {
		t.Fatalf("expected uppercase .MP3 accepted, got %q", got)
	}

	// Unrelated patch must preserve custom_sound_path.
	bundle, err := store.ApplyPatchJSON(json.RawMessage(`{"accent":"cyan"}`), nil)
	if err != nil {
		t.Fatalf("ApplyPatchJSON unrelated: %v", err)
	}
	if bundle.Shared.Notifications.CustomSoundPath != wavPath {
		t.Fatalf("expected custom_sound_path preserved on unrelated patch, got %q", bundle.Shared.Notifications.CustomSoundPath)
	}

	// Explicit empty string clears persisted custom_sound_path back to "".
	cleared, err := store.ApplyPatchJSON(json.RawMessage(`{"notifications":{"custom_sound_path":""}}`), nil)
	if err != nil {
		t.Fatalf("ApplyPatchJSON clear custom_sound_path: %v", err)
	}
	if cleared.Shared.Notifications.CustomSoundPath != "" {
		t.Fatalf("expected custom_sound_path cleared, got %q", cleared.Shared.Notifications.CustomSoundPath)
	}
	if reloaded := store.LoadShared(); reloaded.Notifications.CustomSoundPath != "" {
		t.Fatalf("expected cleared custom_sound_path persisted on reload, got %q", reloaded.Notifications.CustomSoundPath)
	}
}

func TestDesktopUIStyleEffectsOnboardingFreshDefaults(t *testing.T) {
	def := DefaultDesktopConfig()
	if def.UIStyle != "glassy" || !def.EnhancedEffects || def.OnboardingCompleted || len(def.UserGoals) != 0 {
		t.Fatalf("unexpected DefaultDesktopConfig visual/onboarding defaults: %+v", def)
	}

	emptyBundle := NewStore("").LoadBundle().Desktop
	if emptyBundle.UIStyle != "glassy" || !emptyBundle.EnhancedEffects || emptyBundle.OnboardingCompleted || len(emptyBundle.UserGoals) != 0 {
		t.Fatalf("unexpected empty store defaults: %+v", emptyBundle)
	}

	dir := t.TempDir()
	missing := NewStore(dir).LoadDesktop()
	if missing.UIStyle != "glassy" || !missing.EnhancedEffects || missing.OnboardingCompleted || len(missing.UserGoals) != 0 {
		t.Fatalf("missing desktop.json must use fresh defaults, got %+v", missing)
	}

	nullPath := filepath.Join(dir, DesktopFileName)
	if err := os.WriteFile(nullPath, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	nullLoaded := LoadDesktopFile(nullPath)
	if nullLoaded.UIStyle != "glassy" || !nullLoaded.EnhancedEffects || nullLoaded.OnboardingCompleted {
		t.Fatalf("JSON null desktop.json must use fresh defaults, got %+v", nullLoaded)
	}
}

func TestDesktopLegacyJSONUpgradeDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, DesktopFileName)
	if err := os.WriteFile(path, []byte(`{"zoom": 115}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(dir)
	legacy := store.LoadDesktop()
	if legacy.Zoom != 115 || legacy.UIStyle != "glassy" || !legacy.EnhancedEffects || !legacy.OnboardingCompleted {
		t.Fatalf("legacy desktop.json missing new keys must default enhanced_effects=true, onboarding_completed=true, ui_style=glassy, got %+v", legacy)
	}

	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	emptyObj := store.LoadDesktop()
	if emptyObj.UIStyle != "glassy" || !emptyObj.EnhancedEffects || !emptyObj.OnboardingCompleted {
		t.Fatalf("empty object desktop.json must default enhanced_effects=true, onboarding_completed=true, ui_style=glassy, got %+v", emptyObj)
	}

	if err := os.WriteFile(path, []byte(`{"enhanced_effects": null, "onboarding_completed": null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	nullFields := store.LoadDesktop()
	if !nullFields.EnhancedEffects || !nullFields.OnboardingCompleted {
		t.Fatalf("explicit null booleans must resolve to legacy/default true, got %+v", nullFields)
	}

	if err := os.WriteFile(path, []byte(`{"ENHANCED_EFFECTS": false, "ONBOARDING_COMPLETED": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	caseFolded := store.LoadDesktop()
	if caseFolded.EnhancedEffects || caseFolded.OnboardingCompleted {
		t.Fatalf("case-insensitive explicit false must be preserved, got %+v", caseFolded)
	}

	if err := os.WriteFile(path, []byte(`{"zoom": 115}`), 0o600); err != nil {
		t.Fatal(err)
	}
	merged, err := store.MergeDesktopJSON(json.RawMessage(`{"zoom": 120}`))
	if err != nil {
		t.Fatalf("MergeDesktopJSON on legacy file: %v", err)
	}
	if merged.Zoom != 120 || merged.UIStyle != "glassy" || !merged.EnhancedEffects || !merged.OnboardingCompleted {
		t.Fatalf("expected legacy defaults persisted across patch, got %+v", merged)
	}

	if err := os.WriteFile(path, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	corrupt := store.LoadDesktop()
	if corrupt.UIStyle != "glassy" || !corrupt.EnhancedEffects || corrupt.OnboardingCompleted {
		t.Fatalf("corrupt desktop.json must recover to fresh defaults, got %+v", corrupt)
	}
}

func TestDesktopExplicitFalseBasicAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	patch := json.RawMessage(`{
		"ui_style": " BASIC ",
		"enhanced_effects": false,
		"onboarding_completed": false,
		"user_goals": ["ship faster", "review diffs"]
	}`)
	merged, err := store.MergeDesktopJSON(patch)
	if err != nil {
		t.Fatalf("MergeDesktopJSON: %v", err)
	}
	if merged.UIStyle != "basic" || merged.EnhancedEffects || merged.OnboardingCompleted {
		t.Fatalf("expected explicit basic/false/false preserved, got %+v", merged)
	}

	reloaded := store.LoadDesktop()
	if reloaded.UIStyle != "basic" || reloaded.EnhancedEffects || reloaded.OnboardingCompleted || len(reloaded.UserGoals) != 2 {
		t.Fatalf("expected explicit values persisted across reload, got %+v", reloaded)
	}

	afterUnrelated, err := store.MergeDesktopJSON(json.RawMessage(`{"zoom": 110}`))
	if err != nil {
		t.Fatalf("MergeDesktopJSON unrelated: %v", err)
	}
	if afterUnrelated.UIStyle != "basic" || afterUnrelated.EnhancedEffects || afterUnrelated.OnboardingCompleted || len(afterUnrelated.UserGoals) != 2 {
		t.Fatalf("unrelated patch must preserve explicit values, got %+v", afterUnrelated)
	}

	for _, badStyle := range []string{"", "   ", "neumorphic", "GLASSY"} {
		norm := DesktopConfig{UIStyle: badStyle}.Normalize()
		if norm.UIStyle != "glassy" {
			t.Fatalf("expected ui_style %q normalized to glassy, got %q", badStyle, norm.UIStyle)
		}
	}

	saveCfg := DefaultDesktopConfig()
	saveCfg.UIStyle = "basic"
	saveCfg.EnhancedEffects = false
	saveCfg.OnboardingCompleted = true
	if _, err := store.SaveDesktop(saveCfg); err != nil {
		t.Fatalf("SaveDesktop: %v", err)
	}
	roundTrip := store.LoadDesktop()
	if roundTrip.UIStyle != "basic" || roundTrip.EnhancedEffects || !roundTrip.OnboardingCompleted {
		t.Fatalf("SaveDesktop round-trip mismatch: %+v", roundTrip)
	}
}

func TestDesktopUserGoalsNormalizeAndOmitEmpty(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	longASCII := strings.Repeat("b", 64)
	longVN := strings.Repeat("ế", 70)
	spacedCutoff := strings.Repeat("a", 63) + "   z"

	raw := []string{
		"  ship faster  ",
		"",
		"   ",
		"ship faster",
		longASCII + "1",
		longASCII + "2",
		longVN,
		spacedCutoff,
		"g5", "g6", "g7", "g8", "g9", "g10", "g11", "g12", "g13", "g14",
	}
	patchBytes, err := json.Marshal(map[string]any{"user_goals": raw})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := store.MergeDesktopJSON(patchBytes)
	if err != nil {
		t.Fatalf("MergeDesktopJSON user_goals: %v", err)
	}
	if len(merged.UserGoals) != 12 {
		t.Fatalf("expected user_goals capped at 12, got %d (%v)", len(merged.UserGoals), merged.UserGoals)
	}
	if merged.UserGoals[0] != "ship faster" {
		t.Fatalf("expected trimmed first goal, got %q", merged.UserGoals[0])
	}
	if merged.UserGoals[1] != longASCII {
		t.Fatalf("expected 64-char collisions deduped after truncation, got %v", merged.UserGoals[:4])
	}
	if !utf8.ValidString(merged.UserGoals[2]) || utf8.RuneCountInString(merged.UserGoals[2]) != 64 {
		t.Fatalf("expected valid UTF-8 64-rune truncation for Vietnamese text, got valid=%v runes=%d", utf8.ValidString(merged.UserGoals[2]), utf8.RuneCountInString(merged.UserGoals[2]))
	}
	if merged.UserGoals[3] != strings.Repeat("a", 63) {
		t.Fatalf("expected trailing space after 64-rune cutoff trimmed, got %q", merged.UserGoals[3])
	}
	if merged.UserGoals[11] != "g12" {
		t.Fatalf("expected 12th item to be g12, got %q", merged.UserGoals[11])
	}

	cleared, err := store.MergeDesktopJSON(json.RawMessage(`{"user_goals": []}`))
	if err != nil {
		t.Fatalf("MergeDesktopJSON clear user_goals: %v", err)
	}
	if len(cleared.UserGoals) != 0 {
		t.Fatalf("expected user_goals cleared, got %v", cleared.UserGoals)
	}
	rawDisk, err := os.ReadFile(filepath.Join(dir, DesktopFileName))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(rawDisk, &m); err != nil {
		t.Fatal(err)
	}
	if _, exists := m["user_goals"]; exists {
		t.Fatalf("expected empty user_goals omitted from desktop.json, got %s", string(rawDisk))
	}
}

func TestSharedAccentCustomHexRoundTripAndFallback(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	cfg := DefaultSharedConfig()
	cfg.Accent = " #38bdf8 "
	saved, err := store.SaveShared(cfg)
	if err != nil {
		t.Fatalf("SaveShared custom accent: %v", err)
	}
	if saved.Accent != "#38BDF8" {
		t.Fatalf("expected canonical #38BDF8, got %q", saved.Accent)
	}
	if reloaded := store.LoadShared(); reloaded.Accent != "#38BDF8" {
		t.Fatalf("expected reloaded accent #38BDF8, got %q", reloaded.Accent)
	}

	patched, err := store.MergeSharedJSON(json.RawMessage(`{"accent":"cyan"}`))
	if err != nil {
		t.Fatalf("MergeSharedJSON preset accent: %v", err)
	}
	if patched.Accent != "cyan" {
		t.Fatalf("expected preset accent cyan, got %q", patched.Accent)
	}

	patched, err = store.MergeSharedJSON(json.RawMessage(`{"accent":"#a1b2c3"}`))
	if err != nil {
		t.Fatalf("MergeSharedJSON custom hex patch: %v", err)
	}
	if patched.Accent != "#A1B2C3" {
		t.Fatalf("expected canonical #A1B2C3, got %q", patched.Accent)
	}

	for _, bad := range []string{"", "#fff", "#123456ff", "#zzzzzz", "#123456\n", "not-a-color"} {
		norm := SharedConfig{Accent: bad}.Normalize()
		if norm.Accent != "theme" {
			t.Fatalf("expected invalid accent %q normalized to theme, got %q", bad, norm.Accent)
		}
		raw, err := json.Marshal(map[string]string{"accent": bad})
		if err != nil {
			t.Fatal(err)
		}
		merged, err := store.MergeSharedJSON(raw)
		if err != nil {
			t.Fatalf("MergeSharedJSON(%q): %v", bad, err)
		}
		if merged.Accent != "theme" {
			t.Fatalf("expected invalid patched accent %q fallback to theme, got %q", bad, merged.Accent)
		}
	}
}

func TestDesktopBackdropIntensityLegacyExplicitAndInvalid(t *testing.T) {
	if got := DefaultDesktopConfig().BackdropIntensity; got != "vivid" {
		t.Fatalf("expected default BackdropIntensity vivid, got %q", got)
	}
	if got := NewStore("").LoadBundle().Desktop.BackdropIntensity; got != "vivid" {
		t.Fatalf("expected empty store BackdropIntensity vivid, got %q", got)
	}

	dir := t.TempDir()
	store := NewStore(dir)
	if got := store.LoadDesktop().BackdropIntensity; got != "vivid" {
		t.Fatalf("expected missing file BackdropIntensity vivid, got %q", got)
	}

	path := filepath.Join(dir, DesktopFileName)
	for _, content := range []string{
		`null`,
		`{corrupt`,
		`{"zoom": 115}`,
		`{}`,
		`{"backdrop_intensity": null}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := store.LoadDesktop().BackdropIntensity; got != "vivid" {
			t.Fatalf("for %s expected BackdropIntensity vivid, got %q", content, got)
		}
	}

	if err := os.WriteFile(path, []byte(`{"BACKDROP_INTENSITY": "off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := store.LoadDesktop().BackdropIntensity; got != "off" {
		t.Fatalf("expected case-folded explicit off preserved, got %q", got)
	}

	for _, tc := range []struct {
		raw  string
		want string
	}{
		{raw: "off", want: "off"},
		{raw: " SUBTLE ", want: "subtle"},
		{raw: "vivid", want: "vivid"},
		{raw: "", want: "vivid"},
		{raw: "   ", want: "vivid"},
		{raw: "high", want: "vivid"},
	} {
		patch, err := json.Marshal(map[string]string{"backdrop_intensity": tc.raw})
		if err != nil {
			t.Fatal(err)
		}
		merged, err := store.MergeDesktopJSON(patch)
		if err != nil {
			t.Fatalf("MergeDesktopJSON(%q): %v", tc.raw, err)
		}
		if merged.BackdropIntensity != tc.want {
			t.Fatalf("patch %q -> BackdropIntensity %q, want %q", tc.raw, merged.BackdropIntensity, tc.want)
		}
		afterUnrelated, err := store.MergeDesktopJSON(json.RawMessage(`{"zoom": 120}`))
		if err != nil {
			t.Fatalf("MergeDesktopJSON unrelated: %v", err)
		}
		if afterUnrelated.BackdropIntensity != tc.want {
			t.Fatalf("after unrelated patch, BackdropIntensity %q, want %q", afterUnrelated.BackdropIntensity, tc.want)
		}
	}
}

func TestDesktopToggleSplitPaneKeybinding(t *testing.T) {
	if got := DefaultDesktopKeybindings().ToggleSplitPane; got != `ctrl+\` {
		t.Fatalf(`expected default ToggleSplitPane ctrl+\, got %q`, got)
	}
	if norm, ok := NormalizeKeySpec(` CTRL+\ `); !ok || norm != `ctrl+\` {
		t.Fatalf(`NormalizeKeySpec(CTRL+\) = (%q, %v), want (ctrl+\, true)`, norm, ok)
	}
	if norm, ok := NormalizeKeySpec(`CTRL+SHIFT+\`); !ok || norm != `ctrl+shift+\` {
		t.Fatalf(`NormalizeKeySpec(CTRL+SHIFT+\) = (%q, %v), want (ctrl+shift+\, true)`, norm, ok)
	}

	dir := t.TempDir()
	store := NewStore(dir)

	// Legacy file omitting toggle_split_pane defaults to ctrl+\.
	if err := os.WriteFile(filepath.Join(dir, DesktopFileName), []byte(`{"keybindings":{"palette":"ctrl+k"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := store.LoadDesktop().Keybindings.ToggleSplitPane; got != `ctrl+\` {
		t.Fatalf(`expected legacy default ctrl+\, got %q`, got)
	}

	merged, err := store.MergeDesktopJSON(json.RawMessage(`{"keybindings":{"toggle_split_pane":" CTRL+SHIFT+\\ "}}`))
	if err != nil {
		t.Fatalf("MergeDesktopJSON custom toggle_split_pane: %v", err)
	}
	if merged.Keybindings.ToggleSplitPane != `ctrl+shift+\` {
		t.Fatalf(`expected ctrl+shift+\, got %q`, merged.Keybindings.ToggleSplitPane)
	}
	if reloaded := store.LoadDesktop().Keybindings.ToggleSplitPane; reloaded != `ctrl+shift+\` {
		t.Fatalf(`expected reloaded ctrl+shift+\, got %q`, reloaded)
	}

	for _, bad := range []string{"ctrl+c", `ctrl+\\`, "not-a-key", ""} {
		patch, err := json.Marshal(map[string]any{"keybindings": map[string]string{"toggle_split_pane": bad}})
		if err != nil {
			t.Fatal(err)
		}
		res, err := store.MergeDesktopJSON(patch)
		if err != nil {
			t.Fatalf("MergeDesktopJSON(%q): %v", bad, err)
		}
		if res.Keybindings.ToggleSplitPane != `ctrl+\` {
			t.Fatalf(`expected invalid %q fallback to ctrl+\, got %q`, bad, res.Keybindings.ToggleSplitPane)
		}
	}
}
