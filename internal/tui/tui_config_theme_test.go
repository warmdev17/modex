package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/theme"
)

func submitComposerLine(m *Model, text string) tea.Cmd {
	m.comp.SetText(text)
	_, cmd := m.submitComposer()
	return cmd
}

func TestTUIThemeAccentAndCollisionPersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m.threadID = "t-theme"
	m.messages = []ChatMessage{
		{ID: "u1", Role: "user", Text: "Show palette"},
		{ID: "a1", Role: "assistant", Text: "# Heading\n\n`code` **bold**"},
	}

	prevProf := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProf)

	// 1. Live preview on Down + Esc revert preserves original config.json.
	submitComposerLine(m, "/theme")
	if m.overlay != OverlayTheme {
		t.Fatalf("expected OverlayTheme on /theme, got %v", m.overlay)
	}
	origTheme := m.sharedCfg.DarkTheme
	beforeView := m.renderTranscript(80, 20, m.p().activeAccent(false))
	m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	if m.sharedCfg.DarkTheme == origTheme && m.sharedCfg.ThemeMode == "dark" {
		t.Fatalf("expected Down in OverlayTheme to live-preview next theme, still %q/%q", m.sharedCfg.ThemeMode, m.sharedCfg.DarkTheme)
	}
	if _, err := os.Stat(filepath.Join(dir, clientconfig.SharedFileName)); !os.IsNotExist(err) {
		t.Fatalf("previewing in OverlayTheme must not write config.json before Enter")
	}
	previewView := m.renderTranscript(80, 20, m.p().activeAccent(false))
	if beforeView == previewView {
		t.Fatal("expected transcript colors to re-render immediately on live theme preview")
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone || m.sharedCfg.DarkTheme != origTheme || m.sharedCfg.ThemeMode != "dark" {
		t.Fatalf("expected Esc to revert live theme preview cleanly, got overlay=%v mode=%q dark=%q", m.overlay, m.sharedCfg.ThemeMode, m.sharedCfg.DarkTheme)
	}

	// 2. /theme tokyo-night persists config.json and updates palette.
	submitComposerLine(m, "/theme tokyo-night")
	if m.sharedCfg.DarkTheme != "tokyo-night" || m.p().ThemeID != "tokyo-night" {
		t.Fatalf("expected /theme tokyo-night applied, got shared=%+v pal=%q", m.sharedCfg, m.p().ThemeID)
	}
	loaded := clientconfig.NewStore(dir).LoadShared()
	if loaded.DarkTheme != "tokyo-night" {
		t.Fatalf("expected tokyo-night persisted to config.json, got %+v", loaded)
	}

	// 3. /accent pink triggers Plan collision avoidance (cool blue plan color) on both dark and light themes.
	submitComposerLine(m, "/accent pink")
	if m.sharedCfg.Accent != "pink" {
		t.Fatalf("expected accent pink saved, got %+v", m.sharedCfg)
	}
	pal := m.p()
	if pal.Accent != "#F472B6" {
		t.Fatalf("expected dark pink accent #F472B6, got %q", pal.Accent)
	}
	if theme.HueDeltaDegrees(string(pal.Accent), string(pal.PlanAccent)) < 55 {
		t.Fatalf("expected Plan collision avoidance hue separation >= 55deg, accent=%s plan=%s", pal.Accent, pal.PlanAccent)
	}
	submitComposerLine(m, "/theme github-light")
	lightPal := m.p()
	if lightPal.IsDark || lightPal.ThemeID != "github-light" {
		t.Fatalf("expected light theme github-light active, got %+v", lightPal)
	}
	if theme.HueDeltaDegrees(string(lightPal.Accent), string(lightPal.PlanAccent)) < 55 {
		t.Fatalf("expected light Plan collision avoidance hue separation >= 55deg, accent=%s plan=%s", lightPal.Accent, lightPal.PlanAccent)
	}
}

func TestTUITransparentPromptRightSidebarChromeAndCompact(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	cfg := clientconfig.DefaultTUIConfig()
	cfg.TransparentPrompt = true
	cfg.CompactMessages = true
	cfg.SidebarPosition = "right"
	cfg.SidebarDefault = "open"
	cfg.SidebarWidth = 30
	cfg.ShowQuotaInSidebar = false
	cfg.ShowHeaderMeta = false
	cfg.ShowFooterHints = false
	cfg.ShowWorkspacePath = false
	if err := saveTUIConfig(cfgPath, cfg); err != nil {
		t.Fatalf("saveTUIConfig: %v", err)
	}
	shared := clientconfig.DefaultSharedConfig()
	shared.DetailMode = "tech"
	if _, err := clientconfig.NewStore(dir).SaveShared(shared); err != nil {
		t.Fatalf("SaveShared: %v", err)
	}

	m := NewModel(context.Background(), Options{
		Workspace:      "/repo/modex",
		ConfigPath:     cfgPath,
		Detail:         DetailVibe,
		DetailExplicit: false,
	})
	if m.detail != DetailTech || !m.sidebarOpen {
		t.Fatalf("expected unset --detail to inherit DetailTech from config.json and open sidebar, got detail=%q open=%v", m.detail, m.sidebarOpen)
	}

	prevProf := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProf)

	m.threadID = "s-right"
	m.agentID = "antigravity"
	m.modelID = "gemini-pro"
	m.mode = "plan"
	m.planMode = true
	m.messages = []ChatMessage{
		{ID: "u1", Role: "user", Text: "Transparent user message"},
		{ID: "a1", Role: "assistant", Tools: []ToolEvent{{ID: "t1", Kind: "command", Title: "go test", Status: "completed"}}, Text: "Done."},
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view := m.View()
	stripped := ansi.Strip(view)

	// No Mantle (#181825 -> 48;2;24;24;37) or Surface0 (#313244 -> 48;2;49;50;68) slab fill in composer/user bubbles.
	if strings.Contains(view, "48;2;24;24;37") {
		t.Fatal("TransparentPrompt must not paint Mantle background fill on composer")
	}
	if strings.Contains(view, "48;2;49;50;68") {
		t.Fatal("TransparentPrompt must not paint Surface0 background fill on user bubbles")
	}

	// Chrome toggles hide header meta/detail badges, footer workspace path/hints, and sidebar quota.
	if strings.Contains(stripped, " Antigravity ·") || strings.Contains(stripped, "TECH") {
		t.Fatalf("expected ShowHeaderMeta=false to hide header badges, got:\n%s", stripped)
	}
	if strings.Contains(stripped, "/repo/modex") && strings.Contains(strings.Split(stripped, "\n")[28], "/repo/modex") {
		t.Fatalf("expected ShowWorkspacePath=false to hide workspace footer, got:\n%s", stripped)
	}
	if strings.Contains(stripped, "vibe/tech") || strings.Contains(stripped, "USAGE") {
		t.Fatalf("expected ShowFooterHints=false and ShowQuotaInSidebar=false to hide hints & USAGE, got:\n%s", stripped)
	}

	// Right sidebar divider sits at column mainW = 120 - 30 = 90.
	rows := strings.Split(stripped, "\n")
	if len(rows) != 30 {
		t.Fatalf("expected exact 30 rows, got %d", len(rows))
	}
	sideW := m.sidebarWidth()
	if sideW != 30 {
		t.Fatalf("expected configured SidebarWidth 30, got %d", sideW)
	}
	expectedSepCol := 120 - sideW
	for i, r := range rows {
		runes := []rune(r)
		if len(runes) <= expectedSepCol || runes[expectedSepCol] != '│' {
			t.Fatalf("row %d missing right-sidebar divider at col %d: %q", i, expectedSepCol, r)
		}
	}

	// Mouse click in main column [0..lastMainW) expands step; click in right sidebar [lastMainW..w) ignored.
	stepY := -1
	for y, k := range m.stepHitRows {
		if k != "" {
			stepY = y
			break
		}
	}
	if stepY < 0 {
		t.Fatal("expected Tech step hit row")
	}
	m.Update(tea.MouseMsg{X: expectedSepCol + 3, Y: stepY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.expandedSteps[m.stepHitRows[stepY]] {
		t.Fatal("click inside right sidebar must not expand step")
	}
	m.Update(tea.MouseMsg{X: 10, Y: stepY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if !m.expandedSteps[m.stepHitRows[stepY]] {
		t.Fatal("click inside main pane left of right-sidebar must expand step")
	}

	// Floating toast stays strictly left of right-sidebar divider.
	m.setToast("Toast right bound check")
	toastRows := strings.Split(ansi.Strip(m.View()), "\n")
	for _, tr := range toastRows {
		if strings.Contains(tr, "Toast right") {
			runes := []rune(tr)
			if len(runes) <= expectedSepCol || runes[expectedSepCol] != '│' {
				t.Fatalf("expected floating toast to stay left of right-sidebar divider col %d, got %q", expectedSepCol, tr)
			}
		}
	}
}

func TestTUICustomKeybindingsInteractiveAndLegacyMigration(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	// Legacy partial tui.json should migrate while keeping defaults for missing fields.
	if err := os.WriteFile(cfgPath, []byte("{\n  \"show_home_recent\": true\n}\n"), 0o600); err != nil {
		t.Fatalf("write partial tui.json: %v", err)
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	if !m.cfg.ShowHomeRecent || !m.cfg.ShowHeaderMeta || m.cfg.SidebarWidth != 32 {
		t.Fatalf("expected partial legacy tui.json to preserve ShowHomeRecent=true with new defaults, got %+v", m.cfg)
	}

	// Open /keys and rebind toggle_sidebar -> ctrl+g interactively.
	submitComposerLine(m, "/keys")
	if m.overlay != OverlayKeys {
		t.Fatalf("expected OverlayKeys, got %v", m.overlay)
	}
	// Select row 1 ("Toggle Sidebar": index 1 in tuiKeyActions).
	m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.keyCaptureAction != "toggle_sidebar" {
		t.Fatalf("expected keyCaptureAction=toggle_sidebar, got %q", m.keyCaptureAction)
	}

	// Conflict with palette ("ctrl+p") must be rejected.
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.cfg.Keybindings.ToggleSidebar != "ctrl+b" {
		t.Fatalf("conflicting keybind must be rejected, got %q", m.cfg.Keybindings.ToggleSidebar)
	}

	// Re-arm and capture ctrl+g.
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")}) // invalid bare rune rejected
	if m.cfg.Keybindings.ToggleSidebar != "ctrl+b" {
		t.Fatalf("bare rune must be rejected, got %q", m.cfg.Keybindings.ToggleSidebar)
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlG})
	if m.cfg.Keybindings.ToggleSidebar != "ctrl+g" {
		t.Fatalf("expected toggle_sidebar rebound to ctrl+g, got %q", m.cfg.Keybindings.ToggleSidebar)
	}

	// Exit overlay and test rebound key vs old key.
	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	beforeSidebar := m.sidebarOpen
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlB})
	if m.sidebarOpen != beforeSidebar {
		t.Fatal("old ctrl+b must no longer toggle sidebar after rebind to ctrl+g")
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlG})
	if m.sidebarOpen == beforeSidebar {
		t.Fatal("rebound ctrl+g should toggle sidebar")
	}

	// /keys reset restores default bindings.
	submitComposerLine(m, "/keys reset")
	if m.cfg.Keybindings.ToggleSidebar != "ctrl+b" {
		t.Fatalf("expected /keys reset to restore ctrl+b, got %q", m.cfg.Keybindings.ToggleSidebar)
	}

	// Rebinding toggle_sidebar -> ctrl+k overrides hardcoded palette fallback; moving palette -> ctrl+g allows closing overlays via ctrl+g.
	submitComposerLine(m, "/keys toggle_sidebar ctrl+k")
	if m.cfg.Keybindings.ToggleSidebar != "ctrl+k" {
		t.Fatalf("expected toggle_sidebar=ctrl+k, got %q", m.cfg.Keybindings.ToggleSidebar)
	}
	beforeK := m.sidebarOpen
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlK})
	if m.overlay != OverlayNone || m.sidebarOpen == beforeK {
		t.Fatalf("expected rebound ctrl+k to toggle sidebar without opening palette: overlay=%v open=%v->%v", m.overlay, beforeK, m.sidebarOpen)
	}

	// Terminal-aliased / Desktop-only combos rejected on TUI (/keys ctrl+m, ctrl+i, ctrl+0).
	for _, bad := range []string{"ctrl+m", "ctrl+i", "ctrl+0", "ctrl+="} {
		if _, ok := clientconfig.NormalizeTUIKeySpec(bad); ok {
			t.Fatalf("expected NormalizeTUIKeySpec to reject %q", bad)
		}
		submitComposerLine(m, "/keys toggle_detail "+bad)
		if m.cfg.Keybindings.ToggleDetail != "ctrl+d" {
			t.Fatalf("expected /keys toggle_detail %q rejected, got %q", bad, m.cfg.Keybindings.ToggleDetail)
		}
	}

	// Backspace reset on palette refuses overwrite if toggle_sidebar currently occupies ctrl+p.
	submitComposerLine(m, "/keys palette ctrl+g")
	submitComposerLine(m, "/keys toggle_sidebar ctrl+p")
	submitComposerLine(m, "/keys")
	m.handleKey(tea.KeyMsg{Type: tea.KeyBackspace}) // row 0 is palette
	if m.cfg.Keybindings.Palette != "ctrl+g" {
		t.Fatalf("expected Backspace reset on palette to refuse overwriting ctrl+p owned by toggle_sidebar, got %q", m.cfg.Keybindings.Palette)
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlG}) // rebound palette key must close open overlay
	if m.overlay != OverlayNone {
		t.Fatalf("expected rebound palette ctrl+g to close overlay, still %v", m.overlay)
	}
}

func TestTUIAccentPreviewRevertSystemLightDetectionAndSettingsReset(t *testing.T) {
	t.Setenv("COLORFGBG", "0;15")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	shared := clientconfig.DefaultSharedConfig()
	shared.ThemeMode = "system"
	shared.LightTheme = "catppuccin-latte"
	if _, err := clientconfig.NewStore(dir).SaveShared(shared); err != nil {
		t.Fatalf("SaveShared: %v", err)
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	if m.systemDark || m.p().IsDark || m.p().ThemeID != "catppuccin-latte" {
		t.Fatalf("expected COLORFGBG 0;15 system mode to select catppuccin-latte light palette, got sysDark=%v pal=%+v", m.systemDark, m.p())
	}

	// /accent Down live-previews next preset; Esc reverts cleanly.
	submitComposerLine(m, "/accent")
	if m.overlay != OverlayAccent {
		t.Fatalf("expected OverlayAccent, got %v", m.overlay)
	}
	origAccent := m.sharedCfg.Accent
	m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	if m.sharedCfg.Accent == origAccent {
		t.Fatal("expected Down in OverlayAccent to preview next accent")
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone || m.sharedCfg.Accent != origAccent {
		t.Fatalf("expected Esc in OverlayAccent to revert to %q, got overlay=%v accent=%q", origAccent, m.overlay, m.sharedCfg.Accent)
	}

	// /settings reset restores defaults cleanly.
	submitComposerLine(m, "/settings transparent on")
	if !m.cfg.TransparentPrompt {
		t.Fatal("expected transparent prompt enabled")
	}
	submitComposerLine(m, "/settings reset")
	if m.cfg.TransparentPrompt || m.sharedCfg.ThemeMode != "dark" {
		t.Fatalf("expected /settings reset to restore defaults, got tui=%+v shared=%+v", m.cfg, m.sharedCfg)
	}
}
