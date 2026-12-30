// Package clientconfig manages persistent cross-client user preferences under
// ~/.config/modex/{config.json, tui.json, desktop.json}.
package clientconfig

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/warmdev/modex/internal/editor"
	"github.com/warmdev/modex/internal/theme"
)

// SupportedNotificationSoundExtensions lists audio file extensions allowed for custom alerts.
var SupportedNotificationSoundExtensions = []string{".wav", ".mp3", ".ogg", ".oga", ".m4a", ".flac", ".opus", ".aac", ".webm"}

// IsSupportedNotificationSoundExt reports whether ext (with leading dot) is an allowed audio format.
func IsSupportedNotificationSoundExt(ext string) bool {
	return slices.Contains(SupportedNotificationSoundExtensions, strings.ToLower(strings.TrimSpace(ext)))
}

// NormalizeCustomSoundPath trims, expands leading ~/, cleans, and validates an absolute custom sound path.
func NormalizeCustomSoundPath(raw string) string {
	if strings.ContainsAny(raw, "\r\n\x00") {
		return ""
	}
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 1024 {
		return ""
	}
	if strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			s = filepath.Join(home, s[2:])
		} else {
			return ""
		}
	}
	clean := filepath.Clean(s)
	if !filepath.IsAbs(clean) || !IsSupportedNotificationSoundExt(filepath.Ext(clean)) {
		return ""
	}
	return clean
}

const (
	SharedFileName  = "config.json"
	TUIFileName     = "tui.json"
	DesktopFileName = "desktop.json"
)

// NotificationConfig holds shared cross-client alert preferences.
type NotificationConfig struct {
	InApp              bool   `json:"in_app"`
	OS                 bool   `json:"os"`
	OnTurnCompleted    bool   `json:"on_turn_completed"`
	OnTurnFailed       bool   `json:"on_turn_failed"`
	OnDecisionRequired bool   `json:"on_decision_required"`
	Sound              bool   `json:"sound"`
	CustomSoundPath    string `json:"custom_sound_path,omitempty"`
	WhenUnfocusedOnly  bool   `json:"when_unfocused_only"`
}

// DefaultModelChoice stores a user's preferred default model and optional reasoning/thinking effort for an agent runtime.
type DefaultModelChoice struct {
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
}

// SharedConfig holds settings synced across Modex CLI/TUI, Web UI, and Desktop.
type SharedConfig struct {
	Version       int                           `json:"version"`
	ThemeMode     string                        `json:"theme_mode"`
	DarkTheme     string                        `json:"dark_theme"`
	LightTheme    string                        `json:"light_theme"`
	Accent        string                        `json:"accent"`
	Lang          string                        `json:"lang"`
	DetailMode    string                        `json:"detail_mode"`
	DefaultAgent  string                        `json:"default_agent,omitempty"`
	DefaultModels map[string]DefaultModelChoice `json:"default_models,omitempty"`
	Notifications NotificationConfig            `json:"notifications"`
}

// TUIKeybindings defines customizable shortcut combos for Modex TUI.
type TUIKeybindings struct {
	Palette          string `json:"palette"`
	ToggleSidebar    string `json:"toggle_sidebar"`
	ToggleDetail     string `json:"toggle_detail"`
	ToggleExpandStep string `json:"toggle_expand_step"`
	CopyLast         string `json:"copy_last"`
	PasteClipboard   string `json:"paste_clipboard"`
	SwitchMode       string `json:"switch_mode"`
	Newline          string `json:"newline"`
}

// TUIConfig holds Modex TUI-specific visual and shortcut preferences.
type TUIConfig struct {
	ShowHomeRecent     bool           `json:"show_home_recent"`
	TransparentPrompt  bool           `json:"transparent_prompt"`
	SidebarPosition    string         `json:"sidebar_position"`
	SidebarDefault     string         `json:"sidebar_default"`
	SidebarWidth       int            `json:"sidebar_width"`
	ShowHeaderMeta     bool           `json:"show_header_meta"`
	ShowFooterHints    bool           `json:"show_footer_hints"`
	ShowWorkspacePath  bool           `json:"show_workspace_path"`
	ShowQuotaInSidebar bool           `json:"show_quota_in_sidebar"`
	CompactMessages    bool           `json:"compact_messages"`
	OSCNotifications   bool           `json:"osc_notifications"`
	Keybindings        TUIKeybindings `json:"keybindings"`
}

// DesktopKeybindings defines customizable shortcut combos for Desktop / Web UI.
type DesktopKeybindings struct {
	Palette         string `json:"palette"`
	ToggleSidebar   string `json:"toggle_sidebar"`
	ToggleInspector string `json:"toggle_inspector"`
	ToggleTerminal  string `json:"toggle_terminal"`
	TogglePreview   string `json:"toggle_preview"`
	ToggleSplitPane string `json:"toggle_split_pane"`
	ToggleMode      string `json:"toggle_mode"`
	ToggleDetail    string `json:"toggle_detail"`
	ZoomIn          string `json:"zoom_in"`
	ZoomOut         string `json:"zoom_out"`
	ZoomReset       string `json:"zoom_reset"`
}

// DesktopConfig holds Modex Desktop / Web UI layout, typography, and shortcut preferences.
type DesktopConfig struct {
	Zoom                int                `json:"zoom"`
	UIFont              string             `json:"ui_font"`
	UIFontSize          int                `json:"ui_font_size"`
	MonoFont            string             `json:"mono_font"`
	MonoFontSize        int                `json:"mono_font_size"`
	TerminalFontSize    int                `json:"terminal_font_size"`
	ChatWidth           string             `json:"chat_width"`
	Density             string             `json:"density"`
	Editor              string             `json:"editor"`
	SidebarPosition     string             `json:"sidebar_position"`
	SidebarOpen         bool               `json:"sidebar_open"`
	InspectorOpen       bool               `json:"inspector_open"`
	InspectorTab        string             `json:"inspector_tab"`
	TerminalOpen        bool               `json:"terminal_open"`
	TransparentComposer bool               `json:"transparent_composer"`
	SendOnEnter         bool               `json:"send_on_enter"`
	ShowTopbarUsage     bool               `json:"show_topbar_usage"`
	ShowTopbarPath      bool               `json:"show_topbar_path"`
	ShowComposerHints   bool               `json:"show_composer_hints"`
	CloseToTray         bool               `json:"close_to_tray"`
	ExpandedProjects    []string           `json:"expanded_projects"`
	ProjectsCollapsed   bool               `json:"projects_collapsed,omitempty"`
	PinnedThreads       []string           `json:"pinned_threads,omitempty"`
	UIStyle             string             `json:"ui_style"`
	BackdropIntensity   string             `json:"backdrop_intensity"`
	EnhancedEffects     bool               `json:"enhanced_effects"`
	OnboardingCompleted bool               `json:"onboarding_completed"`
	UserGoals           []string           `json:"user_goals,omitempty"`
	Keybindings         DesktopKeybindings `json:"keybindings"`
}

// Bundle returns the full resolved configuration state alongside file existence flags.
type Bundle struct {
	ConfigDir     string        `json:"config_dir"`
	SharedExists  bool          `json:"shared_exists"`
	DesktopExists bool          `json:"desktop_exists"`
	TUIExists     bool          `json:"tui_exists"`
	Shared        SharedConfig  `json:"shared"`
	Desktop       DesktopConfig `json:"desktop"`
	TUI           TUIConfig     `json:"tui"`
}

// DefaultNotificationConfig returns baseline alert preferences matching Modex Android defaults.
func DefaultNotificationConfig() NotificationConfig {
	return NotificationConfig{
		InApp:              true,
		OS:                 true,
		OnTurnCompleted:    true,
		OnTurnFailed:       true,
		OnDecisionRequired: true,
		Sound:              true,
		WhenUnfocusedOnly:  true,
	}
}

// DefaultSharedConfig returns default preferences shared across TUI and Desktop.
func DefaultSharedConfig() SharedConfig {
	return SharedConfig{
		Version:       1,
		ThemeMode:     "dark",
		DarkTheme:     "catppuccin-mocha",
		LightTheme:    "catppuccin-latte",
		Accent:        "theme",
		Lang:          "en",
		DetailMode:    "vibe",
		Notifications: DefaultNotificationConfig(),
	}
}

// DefaultTUIKeybindings returns the default TUI shortcut map.
func DefaultTUIKeybindings() TUIKeybindings {
	return TUIKeybindings{
		Palette:          "ctrl+p",
		ToggleSidebar:    "ctrl+b",
		ToggleDetail:     "ctrl+d",
		ToggleExpandStep: "ctrl+o",
		CopyLast:         "ctrl+y",
		PasteClipboard:   "ctrl+v",
		SwitchMode:       "shift+tab",
		Newline:          "alt+enter",
	}
}

// DefaultTUIConfig returns default Modex TUI layout and keybinding preferences.
func DefaultTUIConfig() TUIConfig {
	return TUIConfig{
		ShowHomeRecent:     false,
		TransparentPrompt:  false,
		SidebarPosition:    "left",
		SidebarDefault:     "auto",
		SidebarWidth:       32,
		ShowHeaderMeta:     true,
		ShowFooterHints:    true,
		ShowWorkspacePath:  true,
		ShowQuotaInSidebar: true,
		CompactMessages:    false,
		OSCNotifications:   true,
		Keybindings:        DefaultTUIKeybindings(),
	}
}

// DefaultDesktopKeybindings returns default Desktop/Web UI keyboard shortcuts.
func DefaultDesktopKeybindings() DesktopKeybindings {
	return DesktopKeybindings{
		Palette:         "ctrl+k",
		ToggleSidebar:   "ctrl+b",
		ToggleInspector: "ctrl+i",
		ToggleTerminal:  "ctrl+`",
		TogglePreview:   "ctrl+shift+l",
		ToggleSplitPane: `ctrl+\`,
		ToggleMode:      "ctrl+m",
		ToggleDetail:    "ctrl+d",
		ZoomIn:          "ctrl+=",
		ZoomOut:         "ctrl+-",
		ZoomReset:       "ctrl+0",
	}
}

// DefaultDesktopConfig returns default Modex Desktop / Web UI settings.
func DefaultDesktopConfig() DesktopConfig {
	return DesktopConfig{
		Zoom:                100,
		UIFont:              "roboto",
		UIFontSize:          14,
		MonoFont:            "jetbrains-mono",
		MonoFontSize:        13,
		TerminalFontSize:    13,
		ChatWidth:           "wide",
		Density:             "comfortable",
		Editor:              editor.PresetAuto,
		SidebarPosition:     "left",
		SidebarOpen:         true,
		InspectorOpen:       false,
		InspectorTab:        "session",
		TerminalOpen:        false,
		TransparentComposer: false,
		SendOnEnter:         true,
		ShowTopbarUsage:     false,
		ShowTopbarPath:      true,
		ShowComposerHints:   true,
		CloseToTray:         true,
		ExpandedProjects:    []string{},
		UIStyle:             "glassy",
		BackdropIntensity:   "vivid",
		EnhancedEffects:     true,
		OnboardingCompleted: false,
		UserGoals:           []string{},
		Keybindings:         DefaultDesktopKeybindings(),
	}
}

// Normalize clamps and validates all SharedConfig fields against supported values.
func (c SharedConfig) Normalize() SharedConfig {
	def := DefaultSharedConfig()
	c.Version = 1
	switch strings.ToLower(strings.TrimSpace(c.ThemeMode)) {
	case "system", "dark", "light":
		c.ThemeMode = strings.ToLower(strings.TrimSpace(c.ThemeMode))
	default:
		c.ThemeMode = def.ThemeMode
	}
	if spec, ok := theme.ByID(c.DarkTheme); ok && spec.Palette.IsDark {
		c.DarkTheme = spec.ID
	} else {
		c.DarkTheme = def.DarkTheme
	}
	if spec, ok := theme.ByID(c.LightTheme); ok && !spec.Palette.IsDark {
		c.LightTheme = spec.ID
	} else {
		c.LightTheme = def.LightTheme
	}
	if preset, ok := theme.AccentByID(c.Accent); ok {
		c.Accent = preset.ID
	} else if hex, ok := theme.NormalizeCustomAccentHex(c.Accent); ok {
		c.Accent = hex
	} else {
		c.Accent = def.Accent
	}
	if strings.EqualFold(strings.TrimSpace(c.Lang), "vi") {
		c.Lang = "vi"
	} else {
		c.Lang = "en"
	}
	if strings.EqualFold(strings.TrimSpace(c.DetailMode), "tech") {
		c.DetailMode = "tech"
	} else {
		c.DetailMode = "vibe"
	}
	c.DefaultAgent = normalizeRuntimeKey(c.DefaultAgent)
	c.DefaultModels = normalizeDefaultModels(c.DefaultModels)
	c.Notifications.CustomSoundPath = NormalizeCustomSoundPath(c.Notifications.CustomSoundPath)
	return c
}

// Normalize clamps and validates all TUIConfig fields and keybindings.
func (c TUIConfig) Normalize() TUIConfig {
	def := DefaultTUIConfig()
	if strings.EqualFold(strings.TrimSpace(c.SidebarPosition), "right") {
		c.SidebarPosition = "right"
	} else {
		c.SidebarPosition = "left"
	}
	switch strings.ToLower(strings.TrimSpace(c.SidebarDefault)) {
	case "open", "hidden", "auto":
		c.SidebarDefault = strings.ToLower(strings.TrimSpace(c.SidebarDefault))
	default:
		c.SidebarDefault = def.SidebarDefault
	}
	if c.SidebarWidth == 0 {
		c.SidebarWidth = def.SidebarWidth
	} else {
		c.SidebarWidth = clampInt(c.SidebarWidth, 26, 44)
	}
	c.Keybindings = c.Keybindings.Normalize()
	return c
}

// Normalize validates each TUI keybinding against Bubble Tea representable keys.
func (k TUIKeybindings) Normalize() TUIKeybindings {
	def := DefaultTUIKeybindings()
	k.Palette = normalizeTUIOrDefault(k.Palette, def.Palette)
	k.ToggleSidebar = normalizeTUIOrDefault(k.ToggleSidebar, def.ToggleSidebar)
	k.ToggleDetail = normalizeTUIOrDefault(k.ToggleDetail, def.ToggleDetail)
	k.ToggleExpandStep = normalizeTUIOrDefault(k.ToggleExpandStep, def.ToggleExpandStep)
	k.CopyLast = normalizeTUIOrDefault(k.CopyLast, def.CopyLast)
	k.PasteClipboard = normalizeTUIOrDefault(k.PasteClipboard, def.PasteClipboard)
	k.SwitchMode = normalizeTUIOrDefault(k.SwitchMode, def.SwitchMode)
	k.Newline = normalizeTUIOrDefault(k.Newline, def.Newline)
	return k
}

// Normalize clamps and validates all DesktopConfig fields and keybindings.
func (c DesktopConfig) Normalize() DesktopConfig {
	def := DefaultDesktopConfig()
	if c.Zoom == 0 {
		c.Zoom = def.Zoom
	} else {
		c.Zoom = clampInt(c.Zoom, 80, 150)
	}
	switch strings.ToLower(strings.TrimSpace(c.UIFont)) {
	case "roboto", "system", "inter":
		c.UIFont = strings.ToLower(strings.TrimSpace(c.UIFont))
	default:
		c.UIFont = def.UIFont
	}
	if c.UIFontSize == 0 {
		c.UIFontSize = def.UIFontSize
	} else {
		c.UIFontSize = clampInt(c.UIFontSize, 12, 18)
	}
	switch strings.ToLower(strings.TrimSpace(c.MonoFont)) {
	case "jetbrains-mono", "system-mono", "fira-code":
		c.MonoFont = strings.ToLower(strings.TrimSpace(c.MonoFont))
	default:
		c.MonoFont = def.MonoFont
	}
	if c.MonoFontSize == 0 {
		c.MonoFontSize = def.MonoFontSize
	} else {
		c.MonoFontSize = clampInt(c.MonoFontSize, 11, 17)
	}
	if c.TerminalFontSize == 0 {
		c.TerminalFontSize = def.TerminalFontSize
	} else {
		c.TerminalFontSize = clampInt(c.TerminalFontSize, 10, 20)
	}
	switch strings.ToLower(strings.TrimSpace(c.ChatWidth)) {
	case "standard", "wide", "full":
		c.ChatWidth = strings.ToLower(strings.TrimSpace(c.ChatWidth))
	default:
		c.ChatWidth = def.ChatWidth
	}
	if strings.EqualFold(strings.TrimSpace(c.Density), "compact") {
		c.Density = "compact"
	} else {
		c.Density = "comfortable"
	}
	c.Editor = editor.NormalizeEditorPreset(c.Editor)
	if strings.EqualFold(strings.TrimSpace(c.SidebarPosition), "right") {
		c.SidebarPosition = "right"
	} else {
		c.SidebarPosition = "left"
	}
	switch strings.ToLower(strings.TrimSpace(c.InspectorTab)) {
	case "session", "files", "git", "checkpoints", "orch":
		c.InspectorTab = strings.ToLower(strings.TrimSpace(c.InspectorTab))
	default:
		c.InspectorTab = def.InspectorTab
	}
	c.ExpandedProjects = cleanStringSlice(c.ExpandedProjects, 200)
	c.PinnedThreads = cleanStringSlice(c.PinnedThreads, 50)
	if strings.EqualFold(strings.TrimSpace(c.UIStyle), "basic") {
		c.UIStyle = "basic"
	} else {
		c.UIStyle = "glassy"
	}
	switch strings.ToLower(strings.TrimSpace(c.BackdropIntensity)) {
	case "off", "subtle", "vivid":
		c.BackdropIntensity = strings.ToLower(strings.TrimSpace(c.BackdropIntensity))
	default:
		c.BackdropIntensity = def.BackdropIntensity
	}
	c.UserGoals = cleanUserGoals(c.UserGoals, 12, 64)
	c.Keybindings = c.Keybindings.Normalize()
	return c
}

// Normalize validates each Desktop keybinding, falling back to default for invalid specs.
func (k DesktopKeybindings) Normalize() DesktopKeybindings {
	def := DefaultDesktopKeybindings()
	k.Palette = normalizeOrDefault(k.Palette, def.Palette)
	k.ToggleSidebar = normalizeOrDefault(k.ToggleSidebar, def.ToggleSidebar)
	k.ToggleInspector = normalizeOrDefault(k.ToggleInspector, def.ToggleInspector)
	k.ToggleTerminal = normalizeOrDefault(k.ToggleTerminal, def.ToggleTerminal)
	k.TogglePreview = normalizeOrDefault(k.TogglePreview, def.TogglePreview)
	k.ToggleSplitPane = normalizeOrDefault(k.ToggleSplitPane, def.ToggleSplitPane)
	k.ToggleMode = normalizeOrDefault(k.ToggleMode, def.ToggleMode)
	k.ToggleDetail = normalizeOrDefault(k.ToggleDetail, def.ToggleDetail)
	k.ZoomIn = normalizeOrDefault(k.ZoomIn, def.ZoomIn)
	k.ZoomOut = normalizeOrDefault(k.ZoomOut, def.ZoomOut)
	k.ZoomReset = normalizeOrDefault(k.ZoomReset, def.ZoomReset)
	return k
}

// NormalizeKeySpec validates and canonicalizes a shortcut binding string.
// Rejects reserved fatal/core keys (ctrl+c, esc, bare enter/tab) and malformed specs.
func NormalizeKeySpec(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return "", false
	}
	switch s {
	case "shift+tab", "alt+enter":
		return s, true
	case "ctrl+c", "esc", "escape", "enter", "tab":
		return "", false
	}
	if strings.HasPrefix(s, "f") && len(s) >= 2 && len(s) <= 3 {
		switch s {
		case "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
			return s, true
		}
		return "", false
	}
	if strings.HasPrefix(s, "ctrl+shift+") {
		key := strings.TrimPrefix(s, "ctrl+shift+")
		if len(key) == 1 && isAllowedModifiedRune(key[0]) {
			return s, true
		}
		return "", false
	}
	if strings.HasPrefix(s, "ctrl+") {
		key := strings.TrimPrefix(s, "ctrl+")
		if key == "plus" {
			return "ctrl+=", true
		}
		if key == "c" {
			return "", false
		}
		if len(key) == 1 && isAllowedCtrlRune(key[0]) {
			return s, true
		}
		return "", false
	}
	if strings.HasPrefix(s, "alt+") {
		key := strings.TrimPrefix(s, "alt+")
		if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
			return s, true
		}
		return "", false
	}
	return "", false
}

func isAllowedCtrlRune(b byte) bool {
	if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
		return true
	}
	switch b {
	case '[', ']', '`', '=', '-', '/', '\\', ';', '\'', ',', '.':
		return true
	}
	return false
}

func isAllowedModifiedRune(b byte) bool {
	return isAllowedCtrlRune(b)
}

// NormalizeTUIKeySpec validates and canonicalizes a shortcut binding representable in Bubble Tea terminals.
// Excludes fatal/core keys (ctrl+c, esc, enter, tab), terminal aliases (ctrl+m=Enter, ctrl+i=Tab, ctrl+[=Esc),
// and Desktop-only combos not emitted reliably in ANSI terminals (ctrl+0..9, ctrl+=, ctrl+-, ctrl+shift+*).
func NormalizeTUIKeySpec(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return "", false
	}
	switch s {
	case "shift+tab", "alt+enter":
		return s, true
	}
	if strings.HasPrefix(s, "f") && len(s) >= 2 && len(s) <= 3 {
		switch s {
		case "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
			return s, true
		}
		return "", false
	}
	if strings.HasPrefix(s, "ctrl+") {
		key := strings.TrimPrefix(s, "ctrl+")
		if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
			switch key[0] {
			case 'c', 'i', 'm':
				return "", false
			default:
				return s, true
			}
		}
		return "", false
	}
	if strings.HasPrefix(s, "alt+") {
		key := strings.TrimPrefix(s, "alt+")
		if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
			return s, true
		}
		return "", false
	}
	return "", false
}

func normalizeTUIOrDefault(raw, fallback string) string {
	if norm, ok := NormalizeTUIKeySpec(raw); ok {
		return norm
	}
	return fallback
}

func normalizeOrDefault(raw, fallback string) string {
	if norm, ok := NormalizeKeySpec(raw); ok {
		return norm
	}
	return fallback
}

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func cleanStringSlice(in []string, maxLen int) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, 0, min(len(in), maxLen))
	for _, raw := range in {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || slices.Contains(out, trimmed) {
			continue
		}
		out = append(out, trimmed)
		if len(out) >= maxLen {
			break
		}
	}
	return out
}

func cleanUserGoals(in []string, maxLen, maxRunes int) []string {
	if len(in) == 0 {
		return []string{}
	}
	bounded := make([]string, len(in))
	for i, raw := range in {
		trimmed := strings.TrimSpace(raw)
		if maxRunes > 0 {
			trimmed = strings.TrimSpace(truncateRunes(trimmed, maxRunes))
		}
		bounded[i] = trimmed
	}
	return cleanStringSlice(bounded, maxLen)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

const maxDefaultModels = 16

func normalizeRuntimeKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) == 0 || len(s) > 32 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-' {
			continue
		}
		return ""
	}
	return s
}

func cleanConfigToken(raw string, maxLen int) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxLen {
		return ""
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	return s
}

func normalizeDefaultModels(in map[string]DefaultModelChoice) map[string]DefaultModelChoice {
	if len(in) == 0 {
		return nil
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make(map[string]DefaultModelChoice, min(len(keys), maxDefaultModels))
	for _, rawKey := range keys {
		key := normalizeRuntimeKey(rawKey)
		if key == "" {
			continue
		}
		if _, exists := out[key]; exists {
			continue
		}
		choice := in[rawKey]
		model := cleanConfigToken(choice.Model, 256)
		if model == "" {
			continue
		}
		out[key] = DefaultModelChoice{
			Model:  model,
			Effort: cleanConfigToken(choice.Effort, 64),
		}
		if len(out) >= maxDefaultModels {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
