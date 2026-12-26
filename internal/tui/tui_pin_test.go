package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/clientconfig"
)

func TestTUIPinSlashSharedDesktopPersistenceAndOrdering(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "tui.json")
	store := clientconfig.NewStore(cfgDir)
	seed := clientconfig.DefaultDesktopConfig()
	seed.Zoom = 125
	seed.CloseToTray = false
	if _, err := store.SaveDesktop(seed); err != nil {
		t.Fatalf("SaveDesktop seed: %v", err)
	}

	m := NewModel(context.Background(), Options{ConfigPath: cfgPath, StateDir: t.TempDir()})
	m.sessions = []SessionItem{
		{ID: "cx:a", Agent: "codex", Title: "Alpha", Workspace: "/repo/a"},
		{ID: "cx:b", Agent: "codex", Title: "Beta", Workspace: "/repo/b"},
		{ID: "cx:c", Agent: "claude", Title: "Gamma", Workspace: "/repo/c"},
	}

	// Guard: empty threadID.
	m.threadID = ""
	if _, _ = m.handlePinSlash(); m.toastToneOverride != toastToneError {
		t.Fatalf("expected error toast when no thread is open, got tone=%q toast=%q", m.toastToneOverride, m.toast)
	}

	// Guard: active orchestrator run.
	m.threadID = "cx:c"
	m.activeOrchRunID = "orch-1"
	if _, _ = m.handlePinSlash(); m.toastToneOverride != toastToneError {
		t.Fatalf("expected error toast when orchestrator run is active, got tone=%q toast=%q", m.toastToneOverride, m.toast)
	}
	m.activeOrchRunID = ""

	// Pin Gamma first, then Beta -> Beta should be first in pinned order.
	m.threadID = "cx:c"
	submitComposerLine(m, "/pin")
	if !m.isPinnedThread("cx:c") {
		t.Fatal("expected cx:c to be pinned")
	}
	m.threadID = "cx:b"
	submitComposerLine(m, "/pin")

	vis := m.visibleSessions()
	if got := []string{vis[0].ID, vis[1].ID, vis[2].ID}; strings.Join(got, ",") != "cx:b,cx:c,cx:a" {
		t.Fatalf("expected pinned-first order [cx:b cx:c cx:a], got %v", got)
	}

	// Sidebar and /sessions picker both show ★ indicator.
	m.bootstrapLoaded = true
	m.width = 120
	m.height = 36
	m.sidebarOpen = true
	sidebar := ansi.Strip(renderSidebar(m, 36, 30))
	if !strings.Contains(sidebar, "★ Beta") || !strings.Contains(sidebar, "★ Gamma") {
		t.Fatalf("expected sidebar to show ★ for pinned sessions, got:\n%s", sidebar)
	}
	m.overlay = OverlaySessionPicker
	opts := m.activeOverlayOptions()
	var sawBetaStar bool
	for _, opt := range opts {
		if opt.ID == "cx:b" {
			sawBetaStar = strings.HasPrefix(opt.Title, "★ ") && strings.Contains(opt.Badge, "pinned")
		}
	}
	if !sawBetaStar {
		t.Fatalf("expected /sessions picker to mark pinned session with ★ and pinned badge, got %+v", opts)
	}

	// Desktop config preserves unrelated settings and persists pins for a fresh TUI model.
	loadedDesktop := store.LoadDesktop()
	if loadedDesktop.Zoom != 125 || loadedDesktop.CloseToTray {
		t.Fatalf("expected unrelated desktop prefs preserved (zoom=125 close_to_tray=false), got zoom=%d close_to_tray=%v", loadedDesktop.Zoom, loadedDesktop.CloseToTray)
	}
	if strings.Join(loadedDesktop.PinnedThreads, ",") != "cx:b,cx:c" {
		t.Fatalf("expected desktop.json pinned_threads=[cx:b cx:c], got %v", loadedDesktop.PinnedThreads)
	}

	reloaded := NewModel(context.Background(), Options{ConfigPath: cfgPath, StateDir: t.TempDir()})
	if !reloaded.isPinnedThread("cx:b") || !reloaded.isPinnedThread("cx:c") {
		t.Fatalf("expected fresh TUI model to load pinned_threads, got %v", reloaded.pinnedThreads)
	}

	// Unpin both and verify desktop.json clears pinned_threads while preserving unrelated fields.
	reloaded.threadID = "cx:b"
	_, _ = reloaded.handlePinSlash()
	reloaded.threadID = "cx:c"
	_, _ = reloaded.handlePinSlash()
	cleared := store.LoadDesktop()
	if len(cleared.PinnedThreads) != 0 {
		t.Fatalf("expected pinned_threads cleared after unpinning all, got %v", cleared.PinnedThreads)
	}
	if cleared.Zoom != 125 || cleared.CloseToTray {
		t.Fatalf("expected unrelated desktop prefs preserved after clearing pins, got zoom=%d close_to_tray=%v", cleared.Zoom, cleared.CloseToTray)
	}
}
