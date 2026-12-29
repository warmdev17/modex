package computeruse

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildTabSlugAndConfigDefaults(t *testing.T) {
	got := BuildTabSlug(BrowserSourceExtension, "42", "https://www.github.com/warmdev/modex", "Modex")
	if got != "ext-42-github-com" {
		t.Fatalf("unexpected slug: %q", got)
	}
	gotLocal := BuildTabSlug(BrowserSourceInternal, "ABCDEF1234", "http://localhost:3000/app", "App")
	if gotLocal != "int-abcdef-localhost-3000" {
		t.Fatalf("unexpected local slug: %q", gotLocal)
	}

	// Legacy computeruse.json missing new browser bools keeps defaults=true while enabled stays false.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(`{"enabled":false,"width":1024}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, warn := LoadConfig(dir)
	if warn != "" {
		t.Fatalf("unexpected warning: %s", warn)
	}
	if cfg.Enabled || !cfg.PersistentBrowserProfile || !cfg.BrowserExtensionEnabled {
		t.Fatalf("unexpected legacy config recovery: %+v", cfg)
	}
}

func TestExtensionBridgeTabsConsoleCDPAndPanicDetach(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(ManagerOptions{StateDir: dir, Backend: &fakeBackend{ready: true}})
	defer mgr.Close()

	en := true
	_, _ = mgr.UpdateConfig(context.Background(), ConfigPatch{Enabled: &en})

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	cExt, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial browser bridge: %v", err)
	}
	defer cExt.Close()

	var detachAllCalled atomic.Bool
	go func() {
		enc := json.NewEncoder(cExt)
		_ = enc.Encode(map[string]any{"type": "hello", "version": "0.1.0", "brand": "brave"})
		_ = enc.Encode(map[string]any{
			"type":  "tabs_snapshot",
			"brand": "brave",
			"tabs": []map[string]any{
				{"tab_id": 42, "title": "GitHub PR", "url": "https://github.com/warmdev/modex", "shared": true, "attached": true, "active": true},
			},
		})
		_ = enc.Encode(map[string]any{
			"type": "console_event", "tab_id": 42, "level": "error", "text": "boom console", "timestamp_ms": time.Now().UnixMilli(),
		})
		sc := bufio.NewScanner(cExt)
		for sc.Scan() {
			var req map[string]any
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				continue
			}
			id, _ := req["id"].(float64)
			if id == 0 {
				continue
			}
			method, _ := req["method"].(string)
			switch method {
			case "cdp":
				_ = enc.Encode(map[string]any{
					"id": id,
					"result": map[string]any{
						"result": map[string]any{
							"value": map[string]any{
								"title":  "GitHub PR",
								"url":    "https://github.com/warmdev/modex",
								"width":  1280,
								"height": 720,
								"text":   "Hello world",
								"elements": []map[string]any{
									{"ref": "@e1", "role": "button", "name": "Merge", "x": 100, "y": 100, "width": 80, "height": 32, "center_x": 109, "center_y": 161},
								},
							},
						},
					},
				})
			case "detach_all":
				detachAllCalled.Store(true)
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"detached": 1}})
			default:
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"ok": true}})
			}
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(context.Background()).Tabs) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := mgr.BrowserStatus(context.Background())
	if !st.ExtensionConnected || len(st.Tabs) != 1 || st.Tabs[0].Marker != "@tab:ext-42-github-com" || st.Tabs[0].Brand != "brave" {
		t.Fatalf("unexpected extension status/tabs: %+v", st)
	}
	if NormalizeBrowserBrand("Microsoft Edge") != "edge" || NormalizeBrowserBrand("Brave Browser") != "brave" || NormalizeBrowserBrand("unknown") != "" {
		t.Fatal("NormalizeBrowserBrand mismatch")
	}
	// Test InstallExtensionNativeHost writes bridge wrapper targeting agent-chats/browser-bridge.sock.
	tmpHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpHome, ".config"))
	supDir := filepath.Join(tmpHome, "state")
	wrapper, sockPath, written, err := InstallExtensionNativeHost(supDir, "/usr/bin/modex", DefaultExtensionID, "brave")
	if err != nil || len(written) == 0 {
		t.Fatalf("InstallExtensionNativeHost failed: written=%v err=%v", written, err)
	}
	if !strings.HasSuffix(sockPath, filepath.Join("agent-chats", BrowserBridgeSocketName)) {
		t.Fatalf("unexpected sockPath: %q", sockPath)
	}
	rawWrapper, err := os.ReadFile(wrapper)
	if err != nil || !strings.Contains(string(rawWrapper), sockPath) {
		t.Fatalf("wrapper %q missing socket %q (err=%v)", string(rawWrapper), sockPath, err)
	}
	if _, err := mgr.ConnectBrowser(context.Background(), "internal"); err == nil {
		t.Fatal("expected ConnectBrowser to reject internal")
	}
	if !st.ExtensionConnected {
		t.Fatalf("unexpected extension browser status: %+v", st)
	}

	resolved := mgr.ResolveTaggedTabs([]string{"@tab:ext-42-github-com"})
	if len(resolved) != 1 || resolved[0].ID != "ext:42" {
		t.Fatalf("ResolveTaggedTabs failed: %+v", resolved)
	}

	obs, err := mgr.ObserveBrowserTab(context.Background(), "ext:42", false)
	if err != nil {
		t.Fatalf("ObserveBrowserTab: %v", err)
	}
	if !strings.Contains(obs.Snapshot, `@e1 [button] "Merge"`) {
		t.Fatalf("unexpected snapshot: %s", obs.Snapshot)
	}

	logs := mgr.BrowserConsole(context.Background(), "ext:42")
	if len(logs) == 0 || logs[0].Text != "boom console" {
		t.Fatalf("expected captured console error, got %+v", logs)
	}

	if _, err := mgr.PanicStop(context.Background(), false); err != nil {
		t.Fatalf("PanicStop: %v", err)
	}
	if !detachAllCalled.Load() {
		t.Fatal("expected PanicStop to send detach_all to Chrome extension")
	}
}

func TestInternalPersistentBrowserLiveCDP(t *testing.T) {
	if _, err := findBrowserBinary(); err != nil {
		t.Skip("no Chromium-based browser installed")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>ModexCDP</title></head><body><input id="q" aria-label="Search"><button onclick="document.title='Clicked'">GoBtn</button></body></html>`))
	}))
	defer srv.Close()

	stateDir := filepath.Join(t.TempDir(), "deep-path", ".local", "state", "modex-phone", "agent-chats")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(ManagerOptions{StateDir: stateDir, Backend: &fakeBackend{ready: true}})
	defer mgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

	st, err := mgr.StartInternalBrowser(ctx, srv.URL)
	if err != nil {
		t.Fatalf("StartInternalBrowser: %v", err)
	}
	if !st.InternalRunning || !st.ProfileExists || len(st.Tabs) == 0 {
		t.Fatalf("unexpected internal browser status: %+v", st)
	}
	tabID := st.Tabs[0].ID

	// Wait briefly for HTML load.
	var obs BrowserObservation
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		obs, err = mgr.ObserveBrowserTab(ctx, tabID, true)
		if err == nil && strings.Contains(obs.Snapshot, "GoBtn") {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if err != nil || !strings.Contains(obs.Snapshot, "GoBtn") || obs.Frame == nil || obs.Frame.ByteSize == 0 {
		t.Fatalf("expected snapshot with GoBtn + JPEG frame, err=%v obs=%+v", err, obs.Snapshot)
	}

	// Click @e2 ("GoBtn") and verify title mutated.
	var btnRef string
	for _, el := range obs.Elements {
		if strings.Contains(el.Name, "GoBtn") {
			btnRef = el.Ref
			break
		}
	}
	if btnRef == "" {
		t.Fatalf("missing GoBtn element ref in %+v", obs.Elements)
	}
	if _, err := mgr.ClickBrowserTab(ctx, "agent", tabID, btnRef, 0, 0, "left", 1); err != nil {
		t.Fatalf("ClickBrowserTab: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	obs2, err := mgr.ObserveBrowserTab(ctx, tabID, false)
	if err != nil || obs2.Title != "Clicked" {
		t.Fatalf("expected title=Clicked after clicking %s, got %q err=%v", btnRef, obs2.Title, err)
	}
	if err := mgr.StopInternalBrowser(ctx, "test done"); err != nil {
		t.Fatalf("StopInternalBrowser: %v", err)
	}
}
