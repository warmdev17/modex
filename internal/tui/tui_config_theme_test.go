package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/supervisor"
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

func TestTUITransparentOverlaysMenusUsageDecisionAndCode(t *testing.T) {
	prevProf := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProf)

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	cfg := clientconfig.DefaultTUIConfig()
	cfg.TransparentPrompt = true
	if err := saveTUIConfig(cfgPath, cfg); err != nil {
		t.Fatalf("saveTUIConfig: %v", err)
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	defer m.closeHub()

	bgSGR := func(col lipgloss.Color) string {
		s := strings.TrimSuffix(lipgloss.NewStyle().Background(col).Render(" "), " \x1b[0m")
		return strings.TrimPrefix(s, "\x1b[")
	}
	opaqueContainerBgs := []struct {
		name string
		code string
	}{
		{"Surface0", bgSGR(colorSurface0)},
		{"Mantle", bgSGR(colorMantle)},
		{"Surface1", bgSGR(colorSurface1)},
		{"Crust", bgSGR(colorCrust)},
	}
	assertNoOpaqueContainerBg := func(label, out string) {
		t.Helper()
		for _, bg := range opaqueContainerBgs {
			if strings.Contains(out, bg.code) {
				t.Fatalf("%s emitted opaque %s container background %s:\n%q", label, bg.name, bg.code, out)
			}
		}
	}

	// 1. Cold-start Home agent dock uses transparent bone lines (no Surface0 pills).
	coldHome := m.View()
	assertNoOpaqueContainerBg("cold-start Home", coldHome)

	// 2. Centered modals: OverlayPalette, OverlaySettings, OverlayTheme (swatches) use glass border and no container slabs.
	for _, tc := range []struct {
		name    string
		overlay OverlayMode
	}{
		{"OverlayPalette", OverlayPalette},
		{"OverlaySettings", OverlaySettings},
		{"OverlayTheme", OverlayTheme},
	} {
		m.overlay = tc.overlay
		m.ovSelected = 0
		m.ovFilter = ""
		out := m.View()
		plain := ansi.Strip(out)
		if !strings.Contains(plain, "┌") || !strings.Contains(plain, "┘") {
			t.Fatalf("%s transparent modal missing thin glass border:\n%s", tc.name, plain)
		}
		assertNoOpaqueContainerBg(tc.name, out)
	}
	m.overlay = OverlayNone

	// Disabled selected row + wide/CJK subtitles + long tab filter keep invariant height and width <= modalW.
	palTrans := m.p()
	wideOpts := []PickerOption{
		{ID: "disabled", Title: "Unavailable item", Subtitle: "日本語とTiếng Việtの長すぎる説明テキスト", Badge: "LOCKED", Disabled: true},
		{ID: "alpha", Title: "Alpha", Subtitle: "Quá dài với ký tự rộng 日本語テスト và tiếng Việt", Badge: "Ctrl+P", SwatchColors: []string{"#89B4FA", "#F5C2E7"}},
		{ID: "beta", Title: "Beta", Subtitle: "Second active option", Badge: "Alt+1"},
	}
	longFilter := strings.Repeat("フィルター\t", 16)
	for _, tw := range []int{40, 120} {
		modalW := tw - 6
		if modalW > 96 {
			modalW = 96
		}
		if tw < 40 {
			modalW = max(24, tw-2)
		} else if modalW < 36 {
			modalW = 36
		}
		var baseH int
		for sel := 0; sel < len(wideOpts); sel++ {
			rendered := renderModalOverlayWithPalette("Transparent Modal", longFilter, wideOpts, sel, tw, 22, colorBlue, palTrans)
			assertNoOpaqueContainerBg("transparent modal disabled/CJK", rendered)
			if sel == 0 && strings.Contains(rendered, "48;") {
				t.Fatalf("expected disabled selected modal in transparent mode to emit zero background codes, got %q", rendered)
			}
			plain := ansi.Strip(rendered)
			h := lipglossLinesCount(plain)
			if sel == 0 {
				baseH = h
			} else if h != baseH {
				t.Fatalf("transparent modal height jumped at width=%d sel=%d (%d vs %d)\n%s", tw, sel, h, baseH, plain)
			}
			for _, line := range strings.Split(plain, "\n") {
				if lw := ansi.StringWidth(line); lw > modalW {
					t.Fatalf("transparent modal line exceeded modalW=%d (width=%d) at tw=%d: %q", modalW, lw, tw, line)
				}
			}
		}
	}

	// 3. Usage modal (OverlayUsage): glass border, quota text preserved, zero background fills.
	usedPct := 35.0
	ctxTok := int64(32000)
	ctxWin := int64(128000)
	totTok := int64(48000)
	winMins := int64(300)
	m.threadID = "t-usage"
	m.agentID = "antigravity"
	m.agents = []AgentInfo{{ID: "antigravity", Label: "Antigravity", Ready: true}}
	m.usage = &SessionUsage{
		PlanType:      "BYO Host",
		ContextTokens: &ctxTok,
		TotalTokens:   &totTok,
		ContextWindow: &ctxWin,
		Primary:       &RateLimitWindow{UsedPercent: &usedPct, WindowDurationMins: &winMins},
	}
	m.overlay = OverlayUsage
	usageView := m.View()
	usagePlain := ansi.Strip(usageView)
	if !strings.Contains(usagePlain, "┌") || !strings.Contains(usagePlain, "┘") || !strings.Contains(usagePlain, "Usage & Quota") {
		t.Fatalf("expected transparent Usage modal border & title, got:\n%s", usagePlain)
	}
	if strings.Contains(usageView, "48;") {
		t.Fatalf("expected transparent Usage modal to emit zero background codes, got %q", usageView)
	}
	m.overlay = OverlayNone

	// 4. Inline popups (/Commands & @Files) keep exact cardW width and zero container slabs on Home and Chat.
	popupOpts := []PickerOption{
		{Title: "/settings", Subtitle: "Configure layout, transparency, chrome & ~/.config/modex/"},
		{Title: "@internal/tui/overlays.go", Subtitle: "TUI glass overlays"},
	}
	const cardW = 64
	inlineTrans := renderInlinePopupSizedWithPalette("Commands", popupOpts, 1, cardW, 6, true, colorBlue, palTrans)
	assertNoOpaqueContainerBg("transparent inline popup", inlineTrans)
	for _, line := range strings.Split(ansi.Strip(inlineTrans), "\n") {
		if w := ansi.StringWidth(line); w != cardW {
			t.Fatalf("expected inline popup line exact width %d, got %d: %q", cardW, w, line)
		}
	}
	// Verify integrated Home and Chat rendering with active slash popup emits zero container slabs.
	m.comp.SetText("/")
	m.slashMatches = []SlashItem{
		{Name: "theme", Description: "Switch UI theme"},
		{Name: "settings", Description: "TUI Settings"},
	}
	m.slashSel = 0
	m.threadID = ""
	assertNoOpaqueContainerBg("Home slash popup", m.View())
	m.threadID = "t-usage"
	assertNoOpaqueContainerBg("Chat slash popup", m.View())
	m.comp.SetText("")
	m.slashMatches = nil

	// 5. Decision banner: zero 48; backgrounds in transparent mode.
	dec := &DecisionItem{
		ID:      "dec-1",
		Reason:  "Command execution",
		Command: "go test ./internal/tui/...",
	}
	decTrans := renderDecisionBannerWithPalette(dec, 0, "", 72, colorBlue, palTrans)
	if strings.Contains(decTrans, "48;") {
		t.Fatalf("expected transparent decision banner without background codes, got %q", decTrans)
	}

	// 6. Markdown fenced code blocks: glass border glyphs, zero Crust fill, strict width.
	mdTrans := renderMarkdownWithPalette("```go\nfmt.Println(\"hello transparent glass\")\n```", 32, colorBlue, palTrans)
	mdPlain := ansi.Strip(mdTrans)
	if !strings.Contains(mdPlain, "╭─ go") || !strings.Contains(mdPlain, "│ ") {
		t.Fatalf("expected transparent markdown code block glyphs, got:\n%s", mdPlain)
	}
	if strings.Contains(mdTrans, "48;") {
		t.Fatalf("expected transparent markdown code block to emit zero background codes, got %q", mdTrans)
	}
	for _, line := range strings.Split(mdPlain, "\n") {
		if lw := ansi.StringWidth(line); lw > 32 {
			t.Fatalf("transparent markdown line exceeded width 32 (%d): %q", lw, line)
		}
	}

	// 7. Opaque fallback (TransparentPrompt = false) preserves Surface0 / Mantle / Crust slabs.
	palOpaque := defaultTUIPalette()
	palOpaque.Transparent = false
	opaqueModal := renderModalOverlayWithPalette("Opaque Modal", "", wideOpts[1:], 0, 100, 24, colorBlue, palOpaque)
	if !strings.Contains(opaqueModal, bgSGR(colorSurface0)) || !strings.Contains(opaqueModal, bgSGR(colorMantle)) {
		t.Fatalf("expected opaque modal to preserve Surface0 & Mantle backgrounds, got %q", opaqueModal)
	}
	m.cfg.TransparentPrompt = false
	opaqueUsage := renderUsageModalWithPalette(m, 100, 24, colorBlue, m.p())
	if !strings.Contains(opaqueUsage, bgSGR(colorSurface0)) {
		t.Fatalf("expected opaque Usage modal to preserve Surface0 background, got %q", opaqueUsage)
	}
	opaquePopup := renderInlinePopupSizedWithPalette("Commands", popupOpts, 1, cardW, 6, true, colorBlue, palOpaque)
	if !strings.Contains(opaquePopup, bgSGR(colorSurface0)) {
		t.Fatalf("expected opaque inline popup to preserve Surface0 background, got %q", opaquePopup)
	}
	opaqueDec := renderDecisionBannerWithPalette(dec, 0, "", 72, colorBlue, palOpaque)
	if !strings.Contains(opaqueDec, bgSGR(colorMantle)) {
		t.Fatalf("expected opaque decision banner to preserve Mantle background, got %q", opaqueDec)
	}
	opaqueMD := renderMarkdownWithPalette("```go\nfmt.Println(1)\n```", 32, colorBlue, palOpaque)
	if !strings.Contains(opaqueMD, bgSGR(colorCrust)) {
		t.Fatalf("expected opaque markdown code block to preserve Crust background, got %q", opaqueMD)
	}
}

func TestTUISessionsSkeletonAndNonJumpingUsageSpinner(t *testing.T) {
	prevProf := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProf)

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.agentID = "antigravity"
	m.agents = []AgentInfo{{ID: "antigravity", Label: "Antigravity", Ready: true}}

	// 1. Opening /sessions before bootstrap finishes shows bone skeleton rows in both transparent & opaque modes.
	submitComposerLine(m, "/sessions")
	if m.overlay != OverlaySessionPicker {
		t.Fatalf("expected OverlaySessionPicker, got %v", m.overlay)
	}
	for _, trans := range []bool{true, false} {
		m.cfg.TransparentPrompt = trans
		out := m.View()
		plain := ansi.Strip(out)
		if !strings.Contains(plain, "Loading… · Esc") || !strings.Contains(plain, "━") || strings.Contains(plain, "No matching items.") {
			t.Fatalf("expected /sessions skeleton (trans=%v) without 'No matching items.', got:\n%s", trans, plain)
		}
		if trans && strings.Contains(out, "48;") {
			t.Fatalf("expected transparent /sessions skeleton without 48; backgrounds, got %q", out)
		}
	}

	// Up/Down/Enter on empty loading picker must not panic or close via fake selection.
	m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	m.handleKey(tea.KeyMsg{Type: tea.KeyUp})
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlaySessionPicker || m.loadingThread != "" {
		t.Fatalf("expected safe no-op navigation on skeleton /sessions, overlay=%v loading=%q", m.overlay, m.loadingThread)
	}

	// Typing a filter cancels skeleton presentation to show normal filter match behavior, clearing restores skeleton until bootstrap.
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("xyz")})
	if strings.Contains(ansi.Strip(m.View()), "Loading… · Esc") || !strings.Contains(ansi.Strip(m.View()), "No matching items.") {
		t.Fatalf("expected non-empty filter to show 'No matching items.', got:\n%s", ansi.Strip(m.View()))
	}
	for i := 0; i < 3; i++ {
		m.handleKey(tea.KeyMsg{Type: tea.KeyBackspace})
	}

	// Bootstrap completes -> skeleton clears and real sessions appear.
	m.Update(bootstrapDataMsg{
		agents: m.agents,
		sessions: []SessionItem{
			{ID: "cx:s1", Agent: "antigravity", Title: "Hydrated Session One", Workspace: "/repo/modex"},
		},
	})
	afterBoot := ansi.Strip(m.View())
	if strings.Contains(afterBoot, "Loading…") || !strings.Contains(afterBoot, "Hydrated Session One") {
		t.Fatalf("expected hydrated sessions after bootstrapDataMsg, got:\n%s", afterBoot)
	}

	// Failed sessionsRefreshedMsg on matching gen clears m.sessionsLoading so skeletons never stall.
	m.sessions = nil
	m.sessionsLoading = true
	m.sessionsRefreshGen++
	m.Update(sessionsRefreshedMsg{gen: m.sessionsRefreshGen, err: errors.New("boom")})
	if m.sessionsLoading {
		t.Fatal("expected matching-gen sessionsRefreshedMsg error to clear sessionsLoading")
	}
	if strings.Contains(ansi.Strip(m.View()), "Loading…") {
		t.Fatalf("expected cleared skeleton after sessionsRefreshedMsg error, got:\n%s", ansi.Strip(m.View()))
	}
	m.overlay = OverlayNone

	// 2. Usage modal: fixed 2-cell header spinner (▲ vs Braille), zero height jump, zero "Refreshing context", and cold skeleton bones.
	m.cfg.TransparentPrompt = true
	m.threadID = "t-usage"
	usedPct := 25.0
	ctxTok := int64(250000)
	ctxWin := int64(1000000)
	win5h := int64(300)
	m.usage = &SessionUsage{
		PlanType:      "Google AI Ultra",
		ContextTokens: &ctxTok,
		ContextWindow: &ctxWin,
		Primary:       &RateLimitWindow{UsedPercent: &usedPct, WindowDurationMins: &win5h},
	}

	// Refresh via /usage starts usageLoading + spinner without setting m.isBusy().
	submitComposerLine(m, "/usage")
	if m.overlay != OverlayUsage || !m.usageLoading || !m.spinnerOn || m.isBusy() {
		t.Fatalf("expected OverlayUsage loading spinner active with isBusy=false, got ov=%v loading=%v spin=%v busy=%v",
			m.overlay, m.usageLoading, m.spinnerOn, m.isBusy())
	}
	startIdx := m.spinnerIdx
	m.Update(spinnerTickMsg{})
	if m.spinnerIdx == startIdx {
		t.Fatal("expected spinnerTickMsg to advance spinnerIdx while OverlayUsage is refreshing")
	}

	for _, tw := range []int{42, 100} {
		m.Update(tea.WindowSizeMsg{Width: tw, Height: 30})
		m.usageLoading = true
		loadingModal := renderUsageModalWithPalette(m, tw, 30, colorBlue, m.p())
		loadingPlain := ansi.Strip(loadingModal)
		wantSpin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
		if strings.Contains(loadingPlain, "Refreshing context") || !strings.Contains(loadingPlain, wantSpin+" Usage") {
			t.Fatalf("tw=%d expected Braille spinner prefix without 'Refreshing context' row, got:\n%s", tw, loadingPlain)
		}

		m.usageLoading = false
		idleModal := renderUsageModalWithPalette(m, tw, 30, colorBlue, m.p())
		idlePlain := ansi.Strip(idleModal)
		if !strings.Contains(idlePlain, "▲ Usage") {
			t.Fatalf("tw=%d expected ▲ Usage when idle, got:\n%s", tw, idlePlain)
		}
		if hL, hI := lipglossLinesCount(loadingPlain), lipglossLinesCount(idlePlain); hL != hI {
			t.Fatalf("tw=%d Usage modal height jumped between loading=%d and idle=%d\nLOADING:\n%s\nIDLE:\n%s",
				tw, hL, hI, loadingPlain, idlePlain)
		}
		// Full View() non-blank line count is also strictly identical.
		countNonBlank := func(s string) int {
			n := 0
			for _, l := range strings.Split(ansi.Strip(s), "\n") {
				if strings.TrimSpace(l) != "" {
					n++
				}
			}
			return n
		}
		m.usageLoading = true
		vLoad := countNonBlank(m.View())
		m.usageLoading = false
		vIdle := countNonBlank(m.View())
		if vLoad != vIdle {
			t.Fatalf("tw=%d m.View() Usage modal non-blank rows jumped: %d vs %d", tw, vLoad, vIdle)
		}
	}

	// Completing load stops spinner ticks cleanly.
	m.usageLoading = true
	m.Update(usageLoadedMsg{threadID: m.threadID, agent: m.agentID, usage: m.usage})
	if m.usageLoading {
		t.Fatal("expected usageLoadedMsg to clear usageLoading")
	}
	m.Update(spinnerTickMsg{})
	if m.spinnerOn {
		t.Fatal("expected spinnerOn to turn false once usageLoading finished")
	}

	// Cold Usage open (m.usage == nil && m.usageLoading == true) renders transparent bone lines with zero 48; codes.
	m.usage = nil
	m.usageLoading = true
	coldUsageOut := m.View()
	coldUsagePlain := ansi.Strip(coldUsageOut)
	if !strings.Contains(coldUsagePlain, "━") || strings.Contains(coldUsagePlain, "Refreshing context") {
		t.Fatalf("expected cold Usage loading bones without extra banner, got:\n%s", coldUsagePlain)
	}
	if strings.Contains(coldUsageOut, "48;") {
		t.Fatalf("expected transparent cold Usage skeleton without 48; codes, got %q", coldUsageOut)
	}
}

func TestTUIResumeLastExitedSessionPersistenceAndFallback(t *testing.T) {
	stateDir := t.TempDir()
	fake := newFakeHubTransport("inst-resume")
	defer fake.Close()
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"data":[{"id":"codex","label":"Codex","ready":true}]}`), nil
		case "threads/list":
			return json.RawMessage(`{"data":[{"id":"cx:last-1","agent":"codex","name":"Last One","workspace":"/repo/modex","updated_at":1000},{"id":"cx:last-2","agent":"codex","name":"Last Two","workspace":"/repo/modex","updated_at":2000}]}`), nil
		case "threads/read":
			tid, _ := params["thread_id"].(string)
			return json.RawMessage(`{"active_turn":false,"mode":"default","messages":[{"id":"u1","role":"user","text":"Hi ` + tid + `"}]}`), nil
		case "orchestrator/run/get":
			rid, _ := params["run_id"].(string)
			return json.RawMessage(`{"run":{"id":"` + rid + `","title":"Orch Resume","goal":"Ship","status":"completed","workspace":"/repo/modex","steps":[]}}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	codex := AgentInfo{ID: "codex", Label: "Codex", Ready: true}
	runAll := func(m *Model, cmd tea.Cmd) {
		for _, msg := range runTeaBatchAndCollect(cmd) {
			_, next := m.Update(msg)
			if next != nil {
				for _, msg2 := range runTeaBatchAndCollect(next) {
					m.Update(msg2)
				}
			}
		}
	}

	// 1. Open cx:last-1, quit via Ctrl+C -> persisted with 0600; restart m2 in same workspace -> /resume opens cx:last-1.
	m1 := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: stateDir})
	m1.hub = fake
	m1.connected = true
	m1.agents = []AgentInfo{codex}
	m1.bootstrapLoaded = true
	m1.sessions = []SessionItem{
		{ID: "cx:last-1", Agent: "codex", Title: "Last One", Workspace: "/repo/modex", UpdatedAt: 1000},
		{ID: "cx:last-2", Agent: "codex", Title: "Last Two", Workspace: "/repo/modex", UpdatedAt: 2000},
	}
	runAll(m1, m1.openThreadCmd(codex, "cx:last-1", "/repo/modex", false))
	if m1.threadID != "cx:last-1" {
		t.Fatalf("expected cx:last-1 opened in m1, got %q", m1.threadID)
	}
	m1.Update(tea.KeyMsg{Type: tea.KeyCtrlC})

	lastPath := lastSessionCachePath(stateDir)
	info, err := os.Stat(lastPath)
	if err != nil {
		t.Fatalf("expected tui-last-session.json written at %s: %v", lastPath, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on %s, got %o", lastPath, info.Mode().Perm())
	}

	mOther := NewModel(context.Background(), Options{Workspace: "/repo/other", StateDir: stateDir})
	defer mOther.closeHub()
	if mOther.lastExitedSession != nil {
		t.Fatalf("expected unrelated workspace /repo/other NOT to load /repo/modex session, got %+v", mOther.lastExitedSession)
	}

	m2 := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: stateDir})
	defer m2.closeHub()
	m2.hub = fake
	m2.connected = true
	m2.agents = []AgentInfo{codex}
	runAll(m2, submitComposerLine(m2, "/resume"))
	if m2.threadID != "cx:last-1" {
		t.Fatalf("expected /resume on restarted m2 to reopen cx:last-1, got %q", m2.threadID)
	}

	// 2. /home remembers cx:last-1 and /resume reopens it; switching to cx:last-2 lets /resume hop back to cx:last-1.
	runAll(m2, submitComposerLine(m2, "/home"))
	if m2.threadID != "" || m2.lastExitedSession == nil || m2.lastExitedSession.ThreadID != "cx:last-1" {
		t.Fatalf("expected /home to save cx:last-1 as lastExitedSession, tid=%q last=%+v", m2.threadID, m2.lastExitedSession)
	}
	runAll(m2, submitComposerLine(m2, "/resume"))
	if m2.threadID != "cx:last-1" {
		t.Fatalf("expected /resume after /home to reopen cx:last-1, got %q", m2.threadID)
	}
	runAll(m2, m2.openThreadCmd(codex, "cx:last-2", "/repo/modex", false))
	if m2.threadID != "cx:last-2" || m2.lastExitedSession == nil || m2.lastExitedSession.ThreadID != "cx:last-1" {
		t.Fatalf("expected switch to cx:last-2 to retain cx:last-1 in lastExitedSession, tid=%q last=%+v", m2.threadID, m2.lastExitedSession)
	}
	runAll(m2, submitComposerLine(m2, "/resume"))
	if m2.threadID != "cx:last-1" || m2.lastExitedSession == nil || m2.lastExitedSession.ThreadID != "cx:last-2" {
		t.Fatalf("expected /resume to hop back to cx:last-1 and remember cx:last-2, tid=%q last=%+v", m2.threadID, m2.lastExitedSession)
	}

	// 3. Remote deletion of active thread does NOT record deleted session as resumable and clears disk store.
	m2.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    1,
		Event:  "threads/updated",
		Params: json.RawMessage(`{"action":"deleted","agent":"codex","thread_id":"cx:last-1"}`),
	}})
	if m2.threadID != "" {
		t.Fatalf("expected deleted thread reset to Home, got %q", m2.threadID)
	}
	if m2.lastExitedSession != nil && m2.lastExitedSession.ThreadID == "cx:last-1" {
		t.Fatalf("deleted thread cx:last-1 must not remain in lastExitedSession: %+v", m2.lastExitedSession)
	}
	if reloaded := loadLastSession(stateDir, "/repo/modex"); reloaded != nil && reloaded.ThreadID == "cx:last-1" {
		t.Fatalf("deleted thread cx:last-1 must be purged from tui-last-session.json: %+v", reloaded)
	}

	// 4. Cold fallback: empty stateDir + !bootstrapLoaded queues pendingResume, then opens newest on bootstrapDataMsg.
	coldDir := t.TempDir()
	m3 := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: coldDir})
	defer m3.closeHub()
	m3.hub = fake
	m3.connected = true
	submitComposerLine(m3, "/resume")
	if !m3.pendingResume {
		t.Fatal("expected pendingResume=true when /resume runs before initial bootstrap")
	}
	_, bootCmd := m3.Update(bootstrapDataMsg{
		agents: []AgentInfo{{ID: "opencode", Label: "OpenCode", Ready: true}},
		sessions: []SessionItem{
			{ID: "oc:older", Agent: "opencode", Title: "Older", Workspace: "/repo/modex", UpdatedAt: 100},
			{ID: "oc:newest", Agent: "opencode", Title: "Newest", Workspace: "/repo/modex", UpdatedAt: 5000},
		},
	})
	runAll(m3, bootCmd)
	if m3.threadID != "oc:newest" {
		t.Fatalf("expected cold /resume fallback to open oc:newest, got %q", m3.threadID)
	}

	// 5. Orchestrator run /home -> /resume reopens the same Orchestrator run.
	m3.orchRuns = []OrchRunSummary{{ID: "run-1", Title: "Orch Resume", Status: "completed", Workspace: "/repo/modex", UpdatedAt: 9000}}
	runAll(m3, m3.openOrchRun("run-1"))
	if m3.activeOrchRunID != "run-1" {
		t.Fatalf("expected run-1 opened, got %q", m3.activeOrchRunID)
	}
	runAll(m3, submitComposerLine(m3, "/home"))
	if m3.activeOrchRunID != "" || m3.lastExitedSession == nil || m3.lastExitedSession.OrchRunID != "run-1" {
		t.Fatalf("expected /home from run-1 to remember orch run-1, active=%q last=%+v", m3.activeOrchRunID, m3.lastExitedSession)
	}
	runAll(m3, submitComposerLine(m3, "/resume"))
	if m3.activeOrchRunID != "run-1" {
		t.Fatalf("expected /resume to reopen orch run-1, got %q", m3.activeOrchRunID)
	}
}

func TestTUIFocusAndCtrlLResyncsWindowSizeAndClearsScreen(t *testing.T) {
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()

	// 1. First WindowSizeMsg initializes dimensions without emitting ClearScreen.
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if !m.hasWindowSize || m.width != 100 || m.height != 30 {
		t.Fatalf("expected initial window size 100x30 recorded, got %dx%d has=%v", m.width, m.height, m.hasWindowSize)
	}
	if cmd != nil {
		t.Fatalf("expected nil cmd on first WindowSizeMsg, got %v", cmd)
	}

	// 2. Repeating the identical size without focusResyncPending is a no-op.
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if cmd != nil {
		t.Fatalf("expected nil cmd on duplicate WindowSizeMsg, got %v", cmd)
	}

	// 3. Changing size emits ClearScreen to erase stale layout artifacts.
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	if cmd == nil {
		t.Fatal("expected ClearScreen cmd on changed WindowSizeMsg")
	}
	if msgType := fmt.Sprintf("%T", cmd()); !strings.Contains(msgType, "clearScreenMsg") {
		t.Fatalf("expected clearScreenMsg on resize, got %s", msgType)
	}

	// 4. Switching back into TUI pane emits WindowSize() query and arms focusResyncPending.
	_, focusCmd := m.Update(tea.FocusMsg{})
	if !m.windowFocused || !m.focusResyncPending || focusCmd == nil {
		t.Fatalf("expected FocusMsg to arm focusResyncPending and request WindowSize, focused=%v pending=%v cmd=%v", m.windowFocused, m.focusResyncPending, focusCmd)
	}
	if msgType := fmt.Sprintf("%T", focusCmd()); !strings.Contains(msgType, "windowSizeMsg") {
		t.Fatalf("expected WindowSize() request msg on FocusMsg, got %s", msgType)
	}

	// 5. Same-size WindowSizeMsg after FocusMsg clears focusResyncPending without ClearScreen flicker.
	_, resyncCmd := m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	if m.focusResyncPending {
		t.Fatal("expected focusResyncPending to clear after WindowSizeMsg")
	}
	if resyncCmd != nil {
		t.Fatalf("expected nil cmd on same-size post-FocusMsg WindowSizeMsg, got %v", resyncCmd)
	}

	// 5b. Changed-size WindowSizeMsg after FocusMsg DOES emit ClearScreen to recover pane drift.
	_, _ = m.Update(tea.FocusMsg{})
	_, resyncChangedCmd := m.Update(tea.WindowSizeMsg{Width: 124, Height: 36})
	if resyncChangedCmd == nil {
		t.Fatal("expected ClearScreen cmd on changed-size post-FocusMsg WindowSizeMsg")
	}
	if msgType := fmt.Sprintf("%T", resyncChangedCmd()); !strings.Contains(msgType, "clearScreenMsg") {
		t.Fatalf("expected clearScreenMsg after changed-size FocusMsg resync, got %s", msgType)
	}

	// 6. Ctrl+L triggers full ClearScreen + WindowSize batch when unbound, and defers if rebound.
	_, ctrlLCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
	if !m.focusResyncPending || ctrlLCmd == nil {
		t.Fatalf("expected Ctrl+L to trigger resync batch, pending=%v cmd=%v", m.focusResyncPending, ctrlLCmd)
	}
	var gotClear, gotSize bool
	for _, msg := range runTeaBatchAndCollect(ctrlLCmd) {
		switch msgName := fmt.Sprintf("%T", msg); {
		case strings.Contains(msgName, "clearScreenMsg"):
			gotClear = true
		case strings.Contains(msgName, "windowSizeMsg"):
			gotSize = true
		}
	}
	if !gotClear || !gotSize {
		t.Fatalf("expected Ctrl+L batch to emit clearScreenMsg + windowSizeMsg, got clear=%v size=%v", gotClear, gotSize)
	}

	// Reset pending flag, rebind toggle_sidebar -> ctrl+l, and confirm Ctrl+L does not trigger resync.
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m.cfg.Keybindings.ToggleSidebar = "ctrl+l"
	wasSidebar := m.sidebarOpen
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
	if m.focusResyncPending || m.sidebarOpen == wasSidebar {
		t.Fatalf("expected rebound ctrl+l to toggle sidebar without resync, pending=%v sidebar=%v", m.focusResyncPending, m.sidebarOpen)
	}
}

func TestTUIHistoryBackfillSkipsToolOnlyPagesAndMergesCrossPageTools(t *testing.T) {
	fake := newFakeHubTransport("inst-hist")
	defer fake.Close()

	var requestedCursors []string
	var requestedLimits []int
	makeToolItems := func(prefix string, count int) []map[string]any {
		items := make([]map[string]any, 0, count)
		for i := 0; i < count; i++ {
			if i%5 == 0 {
				items = append(items, map[string]any{
					"id":   fmt.Sprintf("%s-th-%d", prefix, i),
					"role": "reasoning",
					"text": fmt.Sprintf("Thought step %s %d", prefix, i),
				})
				continue
			}
			items = append(items, map[string]any{
				"id":      fmt.Sprintf("%s-cmd-%d", prefix, i),
				"role":    "command",
				"command": fmt.Sprintf("echo %s-%d", prefix, i),
				"status":  "completed",
			})
		}
		return items
	}

	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/open":
			return json.RawMessage(`{"thread":{"id":"agy:long","agent":"antigravity","workspace":"/repo/modex","mode":"default"}}`), nil
		case "threads/read":
			cur, _ := params["cursor"].(string)
			limFloat, _ := params["limit"].(float64)
			requestedCursors = append(requestedCursors, cur)
			requestedLimits = append(requestedLimits, int(limFloat))
			switch cur {
			case "":
				return json.Marshal(map[string]any{
					"active_turn": true,
					"next_cursor": "p2",
					"messages":    makeToolItems("p1", 50),
				})
			case "p2":
				return json.Marshal(map[string]any{
					"active_turn": true,
					"next_cursor": "p3",
					"messages":    makeToolItems("p2", 50),
				})
			case "p3":
				return json.Marshal(map[string]any{
					"active_turn": false,
					"next_cursor": "p4",
					"messages": append(
						[]map[string]any{
							{"id": "u1", "role": "user", "text": "Fix TUI history pagination"},
							{"id": "a1", "role": "assistant", "text": "Working through the codebase checks."},
						},
						makeToolItems("p3", 4)...,
					),
				})
			case "p4":
				t.Fatal("backfill should stop once page p3 provides conversational text")
				return nil, nil
			case "older-tools":
				return json.Marshal(map[string]any{
					"active_turn": false,
					"next_cursor": "older-end",
					"messages":    makeToolItems("older", 3),
				})
			case "older-end":
				return json.Marshal(map[string]any{
					"active_turn": false,
					"next_cursor": "",
					"messages": []map[string]any{
						{"id": "u0", "role": "user", "text": "Earlier user prompt"},
						{"id": "a0", "role": "assistant", "text": "Earlier reply before tools"},
						{"id": "older-tail-cmd", "role": "command", "command": "git status", "status": "completed"},
					},
				})
			default:
				return json.Marshal(map[string]any{"active_turn": false, "messages": []any{}})
			}
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	// Part A: openThreadStage1 raises limit to 50 and auto-backfills tool-only pages until conversational text arrives.
	ag := AgentInfo{ID: "antigravity", Label: "Antigravity", Ready: true}
	opened := openThreadStage1(context.Background(), fake, ag, "agy:long", "/repo/modex", false, "", "", nil, nil, nil)
	if opened.err != nil {
		t.Fatalf("unexpected openThreadStage1 error: %v", opened.err)
	}
	if len(requestedCursors) != 3 || requestedCursors[0] != "" || requestedCursors[1] != "p2" || requestedCursors[2] != "p3" {
		t.Fatalf("expected cursors [\"\", p2, p3], got %v", requestedCursors)
	}
	for i, lim := range requestedLimits {
		if lim != defaultHistoryReadLimit {
			t.Fatalf("expected request %d limit=%d, got %d", i, defaultHistoryReadLimit, lim)
		}
	}
	if opened.historyCursor != "p4" {
		t.Fatalf("expected final historyCursor=p4, got %q", opened.historyCursor)
	}
	if !hasConversationText(opened.messages) || len(opened.messages) != 3 {
		t.Fatalf("expected [user u1, assistant a1, assistant(104 tools)], got %d msgs: %+v", len(opened.messages), opened.messages)
	}
	if len(opened.messages[2].Tools) != 104 {
		t.Fatalf("expected 104 tools merged into trailing assistant turn block, got %d", len(opened.messages[2].Tools))
	}

	// Part B: loadOlderHistoryCmd backfills tool-only page + prependOlderMessages folds trailing tools into m.messages[0].
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.threadID = "agy:long"
	m.agentID = "antigravity"
	m.workspace = "/repo/modex"
	m.historyCursor = "older-tools"
	m.messages = []ChatMessage{
		{
			ID:    "a-current",
			Role:  "assistant",
			Text:  "Continuing from tool sequence",
			Tools: []ToolEvent{{ID: "cur-cmd-1", Kind: "command", Title: "$ go test ./...", Status: "completed"}},
		},
	}

	cmd := m.loadOlderHistoryCmd()
	if cmd == nil {
		t.Fatal("expected loadOlderHistoryCmd")
	}
	olderMsg := cmd().(olderHistoryLoadedMsg)
	if olderMsg.err != nil {
		t.Fatalf("unexpected olderHistoryLoadedMsg error: %v", olderMsg.err)
	}
	if olderMsg.nextCursor != "" {
		t.Fatalf("expected empty nextCursor after backfilling through older-end, got %q", olderMsg.nextCursor)
	}
	m.Update(olderMsg)
	if m.toast == "Reached start of conversation" {
		t.Fatalf("did not expect false 'Reached start of conversation' toast after backfilled prepend")
	}
	// Expected transcript: [u0, a0, a-current(with older-tail-cmd + 3 older-tools + cur-cmd-1)].
	if len(m.messages) != 3 {
		t.Fatalf("expected 3 grouped messages after cross-page tool merge, got %d: %+v", len(m.messages), m.messages)
	}
	if m.messages[0].ID != "u0" || m.messages[1].ID != "a0" || m.messages[2].ID != "a-current" {
		t.Fatalf("unexpected message order after prepend: [%s, %s, %s]", m.messages[0].ID, m.messages[1].ID, m.messages[2].ID)
	}
	if gotTools := len(m.messages[2].Tools); gotTools != 5 {
		t.Fatalf("expected 5 tools merged onto a-current (1 older-tail + 3 older-page + 1 cur), got %d", gotTools)
	}
	if m.messages[2].Tools[0].ID != "older-tail-cmd" || m.messages[2].Tools[4].ID != "cur-cmd-1" {
		t.Fatalf("unexpected chronological tool order: %+v", m.messages[2].Tools)
	}
}

func TestTUIReviewFixesLastSessionOrderingResumeCancelCtrlLCaptureAndWorktree(t *testing.T) {
	// 1. Ordered save vs delete tombstones + concurrent burst under -race.
	stateDir := t.TempDir()
	ws := "/repo/modex"
	entryA := tuiLastSessionEntry{Kind: "thread", ThreadID: "cx:a", Agent: "codex", Workspace: ws, Title: "A"}
	entryB := tuiLastSessionEntry{Kind: "thread", ThreadID: "cx:b", Agent: "codex", Workspace: ws, Title: "B"}

	cmdA := saveLastSessionCmd(stateDir, entryA)
	if err := clearLastSessionForIDs(stateDir, []string{"cx:a"}); err != nil {
		t.Fatalf("clearLastSessionForIDs(a) error: %v", err)
	}
	cmdA()
	if got := loadLastSession(stateDir, ws); got != nil {
		t.Fatalf("expected deleted thread cx:a NOT to be resurrected by stale saveLastSessionCmd, got %+v", got)
	}

	// Out-of-order saves: B commits before A -> A must not overwrite B.
	cmdA2 := saveLastSessionCmd(stateDir, entryA)
	cmdB := saveLastSessionCmd(stateDir, entryB)
	cmdB()
	cmdA2()
	if got := loadLastSession(stateDir, ws); got == nil || got.ThreadID != "cx:b" {
		t.Fatalf("expected cx:b preserved when earlier cx:a command ran later, got %+v", got)
	}

	// Unrelated deletion of cx:b must NOT drop pending save of cx:a.
	cmdA3 := saveLastSessionCmd(stateDir, entryA)
	if err := clearLastSessionForIDs(stateDir, []string{"cx:b"}); err != nil {
		t.Fatalf("clearLastSessionForIDs(b) error: %v", err)
	}
	cmdA3()
	if got := loadLastSession(stateDir, ws); got == nil || got.ThreadID != "cx:a" {
		t.Fatalf("expected unrelated clear of cx:b not to drop cx:a save, got %+v", got)
	}

	// Concurrent burst under -race.
	raceDir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("cx:r-%d", idx%4)
			if cmd := saveLastSessionCmd(raceDir, tuiLastSessionEntry{
				Kind:      "thread",
				ThreadID:  id,
				Agent:     "codex",
				Workspace: ws,
				Title:     id,
			}); cmd != nil {
				cmd()
			}
			_ = clearLastSessionForIDs(raceDir, []string{"cx:r-0"})
			_ = loadLastSession(raceDir, ws)
		}()
	}
	wg.Wait()

	// 2. pendingResume cancels on /home, /sessions, /new, /orch, Esc, and bootstrapDataMsg error.
	var openWorkspaces []string
	var openThreads []string
	fake := newFakeHubTransport("inst-fix")
	defer fake.Close()
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/open":
			tid, _ := params["thread_id"].(string)
			pws, _ := params["workspace"].(string)
			openThreads = append(openThreads, tid)
			openWorkspaces = append(openWorkspaces, pws)
			return json.RawMessage(`{"thread":{"id":"` + tid + `","agent":"codex","workspace":"` + pws + `","mode":"default"}}`), nil
		case "threads/read":
			tid, _ := params["thread_id"].(string)
			pws, _ := params["workspace"].(string)
			openThreads = append(openThreads, tid)
			openWorkspaces = append(openWorkspaces, pws)
			return json.RawMessage(`{"active_turn":false,"mode":"default","messages":[{"id":"u1","role":"user","text":"Hi"}]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	checkCancel := func(name string, trigger func(m *Model)) {
		t.Run("pendingResume_cancel_"+name, func(t *testing.T) {
			m := NewModel(context.Background(), Options{Workspace: ws, StateDir: t.TempDir()})
			defer m.closeHub()
			m.hub = fake
			m.connected = true
			submitComposerLine(m, "/resume")
			if !m.pendingResume {
				t.Fatalf("%s: expected pendingResume=true before bootstrap", name)
			}
			trigger(m)
			if m.pendingResume {
				t.Fatalf("%s: expected pendingResume=false after action", name)
			}
			beforeCount := len(openThreads)
			_, bootCmd := m.Update(bootstrapDataMsg{
				agents:   []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}},
				sessions: []SessionItem{{ID: "cx:should-not-open", Agent: "codex", Workspace: ws, UpdatedAt: 999}},
			})
			for _, msg := range runTeaBatchAndCollect(bootCmd) {
				m.Update(msg)
			}
			if len(openThreads) != beforeCount || m.threadID != "" {
				t.Fatalf("%s: delayed bootstrap unexpectedly opened thread: open=%v tid=%q", name, openThreads, m.threadID)
			}
		})
	}
	checkCancel("home", func(m *Model) { submitComposerLine(m, "/home") })
	checkCancel("sessions", func(m *Model) { submitComposerLine(m, "/sessions") })
	checkCancel("new", func(m *Model) { submitComposerLine(m, "/new") })
	checkCancel("orch", func(m *Model) { submitComposerLine(m, "/orch") })
	checkCancel("esc", func(m *Model) { m.Update(tea.KeyMsg{Type: tea.KeyEsc}) })
	checkCancel("bootstrap_err", func(m *Model) { m.Update(bootstrapDataMsg{err: errors.New("boom")}) })

	// 3. Ctrl+L inside OverlayKeys interactive key capture assigns toggle_sidebar without triggering resync.
	mk := NewModel(context.Background(), Options{Workspace: ws, StateDir: t.TempDir()})
	defer mk.closeHub()
	mk.overlay = OverlayKeys
	mk.keyCaptureAction = "toggle_sidebar"
	_, capCmd := mk.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
	if mk.focusResyncPending || mk.keyCaptureAction != "" || mk.cfg.Keybindings.ToggleSidebar != "ctrl+l" {
		t.Fatalf("expected interactive Ctrl+L capture onto toggle_sidebar without resync, pending=%v capture=%q bind=%q",
			mk.focusResyncPending, mk.keyCaptureAction, mk.cfg.Keybindings.ToggleSidebar)
	}
	for _, rmsg := range runTeaBatchAndCollect(capCmd) {
		if strings.Contains(fmt.Sprintf("%T", rmsg), "clearScreenMsg") {
			t.Fatalf("did not expect ClearScreen during OverlayKeys capture")
		}
	}

	// 4. Orchestrator isolated worktree child step thread persists ExecWorkspace across /resume.
	orchDir := t.TempDir()
	runWS := "/repo/.worktrees/step-1"
	mo := NewModel(context.Background(), Options{Workspace: ws, StateDir: orchDir})
	defer mo.closeHub()
	mo.hub = fake
	mo.connected = true
	mo.bootstrapLoaded = true
	mo.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	mo.orchRuns = []OrchRunSummary{{
		ID:           "run-wt",
		Title:        "Worktree Run",
		Workspace:    ws,
		WorktreePath: runWS,
		Steps:        []OrchRunStep{{ID: "step-1", ThreadID: "cx:child-wt"}},
	}}
	// Simulate opening child step in worktree while repoWorkspace stays canonical /repo/modex.
	mo.repoWorkspace = ws
	mo.Update(threadOpenedMsg{
		threadID:  "cx:child-wt",
		agent:     "codex",
		workspace: runWS,
		mode:      "default",
		readOK:    true,
	})
	if mo.workspace != runWS {
		t.Fatalf("expected active workspace %q, got %q", runWS, mo.workspace)
	}
	mo.Update(tea.KeyMsg{Type: tea.KeyCtrlC})

	// Restart in canonical repo root /repo/modex -> /resume must open cx:child-wt with WorktreePath, NOT repo root.
	mo2 := NewModel(context.Background(), Options{Workspace: ws, StateDir: orchDir})
	defer mo2.closeHub()
	mo2.hub = fake
	mo2.connected = true
	mo2.bootstrapLoaded = true
	mo2.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	openWorkspaces = nil
	openThreads = nil
	for _, msg := range runTeaBatchAndCollect(submitComposerLine(mo2, "/resume")) {
		mo2.Update(msg)
	}
	if len(openThreads) == 0 || openThreads[0] != "cx:child-wt" || openWorkspaces[0] != cleanWorkspaceKey(runWS) {
		t.Fatalf("expected resumed worktree child thread cx:child-wt with workspace %q, got threads=%v workspaces=%v", cleanWorkspaceKey(runWS), openThreads, openWorkspaces)
	}
}

func TestTUIHistoryEdgeCasesCursorCycleDuplicateToolsAndAttachments(t *testing.T) {
	// 1. hasConversationText recognizes attachments, error/system messages, and ignores tool-only blocks.
	if hasConversationText([]ChatMessage{{Role: "assistant", Tools: []ToolEvent{{ID: "t1", Kind: "command", Title: "$ ls"}}}}) {
		t.Fatal("expected hasConversationText=false for tool-only assistant message")
	}
	if !hasConversationText([]ChatMessage{{Role: "user", Attachments: []AttachmentItem{{Path: "/tmp/shot.png", Kind: "image"}}}}) {
		t.Fatal("expected hasConversationText=true for image-only user attachment message")
	}
	if !hasConversationText([]ChatMessage{{Role: "error", Text: "runtime error"}}) {
		t.Fatal("expected hasConversationText=true for error message")
	}
	if !hasConversationText([]ChatMessage{{Role: "system", Text: "notice"}}) {
		t.Fatal("expected hasConversationText=true for system message")
	}

	// 2. Oscillating cursor cycle pA -> pB -> pA terminates promptly with empty final cursor.
	fake := newFakeHubTransport("inst-cycle")
	defer fake.Close()
	calls := 0
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "threads/read" {
			calls++
			cur, _ := params["cursor"].(string)
			next := "pB"
			if cur == "pB" {
				next = "pA"
			}
			return json.Marshal(map[string]any{
				"active_turn": false,
				"next_cursor": next,
				"messages": []map[string]any{
					{"id": fmt.Sprintf("cmd-%d", calls), "role": "command", "command": "echo loop", "status": "completed"},
				},
			})
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.threadID = "agy:cyc"
	m.agentID = "antigravity"
	m.workspace = "/repo/modex"
	m.historyCursor = "pA"
	olderMsg := m.loadOlderHistoryCmd()().(olderHistoryLoadedMsg)
	if olderMsg.nextCursor != "" || calls != 2 {
		t.Fatalf("expected pA->pB->pA cycle to stop in 2 reads with empty cursor, calls=%d cursor=%q", calls, olderMsg.nextCursor)
	}

	// 3. prependOlderMessages deduplicates overlapping ToolEvent IDs and returns 0 when all overlap.
	mp := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer mp.closeHub()
	mp.messages = []ChatMessage{{
		ID:    "a1",
		Role:  "assistant",
		Text:  "Reply",
		Tools: []ToolEvent{{ID: "t-shared", Kind: "command", Title: "$ shared", Status: "completed"}},
	}}
	// All tools duplicate m.messages[0] -> 0 added and no duplicate assistant block created.
	if added := mp.prependOlderMessages([]ChatMessage{{
		Role:  "assistant",
		Tools: []ToolEvent{{ID: "t-shared", Kind: "command", Title: "$ shared", Status: "completed"}},
	}}); added != 0 || len(mp.messages) != 1 || len(mp.messages[0].Tools) != 1 {
		t.Fatalf("expected 0 added on all-duplicate tool slice, got added=%d msgs=%d tools=%d", added, len(mp.messages), len(mp.messages[0].Tools))
	}
	// Mixed new + duplicate tools -> only t-new prepended before t-shared.
	if added := mp.prependOlderMessages([]ChatMessage{{
		Role: "assistant",
		Tools: []ToolEvent{
			{ID: "t-new", Kind: "command", Title: "$ new", Status: "completed"},
			{ID: "t-shared", Kind: "command", Title: "$ shared", Status: "completed"},
		},
	}}); added != 1 || len(mp.messages) != 1 || len(mp.messages[0].Tools) != 2 || mp.messages[0].Tools[0].ID != "t-new" {
		t.Fatalf("expected only t-new merged before t-shared, got added=%d msgs=%d tools=%+v", added, len(mp.messages), mp.messages[0].Tools)
	}
}
