package clientconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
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
	if bundle := empty.LoadBundle(); bundle.Shared.DarkTheme != "catppuccin-mocha" || bundle.Desktop.Zoom != 100 {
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

	desktopPatch := json.RawMessage(`{
		"zoom": 999,
		"ui_font_size": 4,
		"chat_width": "full",
		"sidebar_position": "right",
		"keybindings": {"palette": "CTRL+K", "toggle_sidebar": "ctrl+c", "toggle_mode": "not-a-key"}
	}`)
	mergedDesk, err := store.MergeDesktopJSON(desktopPatch)
	if err != nil {
		t.Fatalf("MergeDesktopJSON: %v", err)
	}
	if mergedDesk.Zoom != 150 || mergedDesk.UIFontSize != 12 || mergedDesk.ChatWidth != "full" || mergedDesk.SidebarPosition != "right" {
		t.Fatalf("unexpected normalized desktop fields: %+v", mergedDesk)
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
