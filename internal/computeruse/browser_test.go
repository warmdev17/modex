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
	"runtime"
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
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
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

type fakeScrollCaller struct {
	blockWheel bool
	sawWheel   atomic.Bool
	sawEval    atomic.Bool
	lastExpr   string
}

func (f *fakeScrollCaller) CallCDP(ctx context.Context, _, method string, params any) (json.RawMessage, error) {
	if method == "Input.dispatchMouseEvent" {
		f.sawWheel.Store(true)
		if f.blockWheel {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return json.RawMessage(`{}`), nil
	}
	if method == "Runtime.evaluate" {
		f.sawEval.Store(true)
		if m, ok := params.(map[string]any); ok {
			if expr, ok := m["expression"].(string); ok {
				f.lastExpr = expr
			}
		}
		return json.RawMessage(`{"result":{"value":true}}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func TestCDPMouseWheelFallsBackToJSScrollOnTimeout(t *testing.T) {
	prev := cdpWheelTimeout
	cdpWheelTimeout = 30 * time.Millisecond
	t.Cleanup(func() { cdpWheelTimeout = prev })

	fc := &fakeScrollCaller{blockWheel: true}
	if err := cdpMouseWheel(context.Background(), fc, "ext:1", 400, 300, 0, 5); err != nil {
		t.Fatalf("expected JS scroll fallback to succeed, got %v", err)
	}
	if !fc.sawWheel.Load() || !fc.sawEval.Load() {
		t.Fatalf("expected both wheel attempt and JS fallback, wheel=%v eval=%v", fc.sawWheel.Load(), fc.sawEval.Load())
	}
	if !strings.Contains(fc.lastExpr, "scrollBy") || !strings.Contains(fc.lastExpr, "500") {
		t.Fatalf("unexpected scroll fallback JS: %s", fc.lastExpr)
	}
}

func TestBrowserSnapshotPrioritizesActiveDialogAndInputs(t *testing.T) {
	if _, err := findBrowserBinary(); err != nil {
		t.Skip("no Chromium-based browser installed")
	}
	var links strings.Builder
	for i := 0; i < 90; i++ {
		links.WriteString(`<a href="#x">Feed Link</a> `)
	}
	html := `<!doctype html><html><head><title>ModalTest</title></head><body>` +
		links.String() +
		`<div role="dialog" aria-modal="true" style="position:fixed;left:80px;top:60px;width:500px;height:360px;z-index:100;background:#fff">` +
		`<p>Dialog headline here</p>` +
		`<div role="textbox" contenteditable="true" aria-label="Write a comment" style="width:300px;height:40px"></div>` +
		`<button style="width:80px;height:32px">Post</button>` +
		`</div></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(html))
	}))
	defer srv.Close()

	stateDir := filepath.Join(t.TempDir(), "agent-chats")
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
	tabID := st.Tabs[0].ID

	var obs BrowserObservation
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		obs, err = mgr.ObserveBrowserTab(ctx, tabID, false)
		if err == nil && strings.Contains(obs.Snapshot, "Write a comment") {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if err != nil || len(obs.Elements) < 2 {
		t.Fatalf("expected prioritized modal elements, err=%v obs=%s", err, obs.Snapshot)
	}
	if obs.Elements[0].Ref != "@e1" || obs.Elements[0].Name != "Write a comment" {
		t.Fatalf("expected modal textbox as @e1, got %+v", obs.Elements[0])
	}
	if obs.Elements[1].Ref != "@e2" || obs.Elements[1].Name != "Post" {
		t.Fatalf("expected modal button as @e2, got %+v", obs.Elements[1])
	}
	if !strings.Contains(obs.Snapshot, "[Active dialog] Dialog headline here") {
		t.Fatalf("expected [Active dialog] excerpt, got:\n%s", obs.Snapshot)
	}
	_ = mgr.StopInternalBrowser(ctx, "test done")
}

func TestExtensionChildTabFollowClosedTabAndHideOverlay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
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

	enc := json.NewEncoder(cExt)
	var sawHideOverlay atomic.Bool
	var sawFrameHideOverlay atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = enc.Encode(map[string]any{"type": "hello", "version": "0.1.0", "brand": "chrome"})
		_ = enc.Encode(map[string]any{
			"type":  "tabs_snapshot",
			"brand": "chrome",
			"tabs": []map[string]any{
				{"tab_id": 10, "title": "Home", "url": "https://modex.io.vn/", "shared": true, "attached": true, "active": true},
			},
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
			params, _ := req["params"].(map[string]any)
			cdpMethod, _ := params["method"].(string)
			hideFlag, _ := params["hide_overlay"].(bool)
			switch cdpMethod {
			case "Page.captureScreenshot":
				if hideFlag {
					sawHideOverlay.Store(true)
				} else {
					sawFrameHideOverlay.Store(true)
				}
				// Minimal valid 1x1 JPEG base64.
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"data": "/9j/4AAQSkZJRgABAQEASABIAAD/2wBDAP//////////////////////////////////////////////////////////////////////////////////////wgALCAABAAEBAREA/8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQABPxA="}})
			case "Input.dispatchMouseEvent":
				kind, _ := params["params"].(map[string]any)["type"].(string)
				if kind == "mousePressed" {
					// Simulate target="_blank" spawning tab 20 from tab 10.
					go func() {
						time.Sleep(25 * time.Millisecond)
						_ = enc.Encode(map[string]any{
							"type":          "tab_opened",
							"tab_id":        20,
							"opener_tab_id": 10,
							"title":         "Docs",
							"url":           "https://modex.io.vn/docs",
							"timestamp_ms":  time.Now().UnixMilli(),
						})
					}()
				}
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{}})
			case "Runtime.evaluate":
				_ = enc.Encode(map[string]any{
					"id": id,
					"result": map[string]any{
						"result": map[string]any{
							"value": map[string]any{
								"title":  "Home",
								"url":    "https://modex.io.vn/",
								"width":  1280,
								"height": 720,
								"text":   "Modex Home",
								"elements": []map[string]any{
									{"ref": "@e1", "role": "a", "name": "Docs", "new_tab": true, "x": 100, "y": 100, "width": 80, "height": 30, "center_x": 109, "center_y": 160},
								},
							},
						},
					},
				})
			default:
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{}})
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

	ctx := context.Background()
	obs, err := mgr.ObserveBrowserTab(ctx, "ext:10", true)
	if err != nil {
		t.Fatalf("ObserveBrowserTab: %v", err)
	}
	if !sawHideOverlay.Load() {
		t.Fatal("expected ObserveBrowserTab screenshot to send hide_overlay=true")
	}
	if !strings.Contains(obs.Snapshot, "[opens new tab]") {
		t.Fatalf("expected [opens new tab] marker in snapshot:\n%s", obs.Snapshot)
	}

	// Stream frame capture must NOT set hide_overlay.
	if _, _, err := mgr.captureActiveBrowserFrame(ctx, false); err != nil {
		t.Fatalf("captureActiveBrowserFrame: %v", err)
	}
	if !sawFrameHideOverlay.Load() {
		t.Fatal("expected captureActiveBrowserFrame to send hide_overlay=false")
	}

	// Click @e1 -> spawns ext:20 and auto-switches active tab.
	evt, err := mgr.ClickBrowserTab(ctx, "agent", "ext:10", "@e1", 0, 0, "left", 1)
	if err != nil {
		t.Fatalf("ClickBrowserTab: %v", err)
	}
	if evt.OpenedTabID != "ext:20" || evt.OpenedTabURL != "https://modex.io.vn/docs" || evt.OpenedTabTitle != "Docs" {
		t.Fatalf("expected OpenedTab ext:20 Docs, got %+v", evt)
	}
	if st := mgr.BrowserStatus(ctx); st.ActiveTabID != "ext:20" {
		t.Fatalf("expected activeTabID switched to ext:20, got %q", st.ActiveTabID)
	}

	// Re-observing parent tab surfaces the recent child tab hint.
	obsParent, err := mgr.ObserveBrowserTab(ctx, "ext:10", false)
	if err != nil {
		t.Fatalf("ObserveBrowserTab parent: %v", err)
	}
	if !strings.Contains(obsParent.Snapshot, "recently opened child tab ext:20") {
		t.Fatalf("expected child-tab hint on parent observe, got:\n%s", obsParent.Snapshot)
	}

	// Cache a frame on ext:20, then simulate user closing ext:20.
	_, _ = mgr.ObserveBrowserTab(ctx, "ext:20", true)
	_ = enc.Encode(map[string]any{"type": "tab_closed", "tab_id": 20, "was_shared": true, "was_attached": true, "timestamp_ms": time.Now().UnixMilli()})
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(ctx).Tabs) == 1 && mgr.BrowserStatus(ctx).ActiveTabID == "ext:10" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mgr.mu.Lock()
	_, hasClosedRefs := mgr.browserRefs["ext:20"]
	lastFr := mgr.lastFrame
	mgr.mu.Unlock()
	if hasClosedRefs {
		t.Fatal("expected browserRefs pruned for closed tab ext:20")
	}
	if lastFr != nil && lastFr.SessionID == "ext:20" {
		t.Fatalf("expected stale lastFrame cleared for closed tab ext:20, got %+v", lastFr)
	}

	if _, err := mgr.ObserveBrowserTab(ctx, "ext:20", false); err == nil || !strings.Contains(err.Error(), "tab_closed:") {
		t.Fatalf("expected tab_closed error targeting closed ext:20, got %v", err)
	}
	_ = cExt.Close()
	<-done
}
