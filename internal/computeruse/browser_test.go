package computeruse

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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
	expectedSock := BrowserBridgeSocketPath(filepath.Join(supDir, "agent-chats"))
	if sockPath != expectedSock || len(sockPath) > maxUnixSocketPathLen {
		t.Fatalf("unexpected sockPath: got %q (len=%d), want %q", sockPath, len(sockPath), expectedSock)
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

type fakePhase1CDP struct {
	screenshotB64 string
	waitMatches   atomic.Bool
	waitCalls     atomic.Int32
	checked       atomic.Bool
	setFiles      []string
	clicks        atomic.Int32
	insertTexts   []string
	onClick       func()
}

func (f *fakePhase1CDP) CallCDP(_ context.Context, _ string, method string, params any) (json.RawMessage, error) {
	pBytes, _ := json.Marshal(params)
	var p map[string]any
	_ = json.Unmarshal(pBytes, &p)
	switch method {
	case "Page.captureScreenshot":
		return json.Marshal(map[string]any{"data": f.screenshotB64})
	case "Runtime.evaluate":
		expr, _ := p["expression"].(string)
		switch {
		case strings.Contains(expr, "interactive") && strings.Contains(expr, "wantSel"):
			n := f.waitCalls.Add(1)
			matched := f.waitMatches.Load() && n >= 2
			return json.Marshal(map[string]any{"result": map[string]any{"value": map[string]any{"matched": matched, "url": "https://example.test/form", "title": "Form Page"}}})
		case strings.Contains(expr, "closest('select')"):
			return json.Marshal(map[string]any{"result": map[string]any{"value": map[string]any{"selected": []string{"pro"}}}})
		case strings.Contains(expr, "aria-checked"):
			return json.Marshal(map[string]any{"result": map[string]any{"value": map[string]any{"ok": true, "checked": f.checked.Load()}}})
		case strings.Contains(expr, "input[type=\"file\"]"):
			return json.Marshal(map[string]any{"result": map[string]any{"objectId": "obj-file-1"}})
		case strings.Contains(expr, "document.readyState"):
			return json.Marshal(map[string]any{"result": map[string]any{"value": map[string]any{"state": "complete", "url": "https://example.test/form", "title": "Form Page"}}})
		case strings.Contains(expr, "browserSnapshotJS") || strings.Contains(expr, "Active dialog"):
			return json.Marshal(map[string]any{"result": map[string]any{"value": map[string]any{
				"title":  "Form Page",
				"url":    "https://example.test/form",
				"width":  1280,
				"height": 720,
				"text":   "Form content",
				"elements": []map[string]any{
					{"ref": "@e1", "role": "textbox", "name": "Email", "x": 100, "y": 100, "width": 200, "height": 36, "center_x": 156, "center_y": 163},
					{"ref": "@e2", "role": "checkbox", "name": "Agree", "x": 100, "y": 150, "width": 24, "height": 24, "center_x": 88, "center_y": 225},
					{"ref": "@e3", "role": "select", "name": "Plan", "x": 100, "y": 200, "width": 200, "height": 36, "center_x": 156, "center_y": 302},
					{"ref": "@e4", "role": "input", "name": "Avatar", "x": 100, "y": 260, "width": 200, "height": 36, "center_x": 156, "center_y": 386},
					{"ref": "@e5", "role": "button", "name": "Submit", "x": 100, "y": 320, "width": 120, "height": 40, "center_x": 125, "center_y": 472, "new_tab": true},
				},
			}}})
		default:
			return json.Marshal(map[string]any{"result": map[string]any{"value": map[string]any{"w": 1280, "h": 720}}})
		}
	case "Input.dispatchMouseEvent":
		if p["type"] == "mouseReleased" {
			f.clicks.Add(1)
			if f.onClick != nil {
				f.onClick()
			}
		}
		return json.RawMessage(`{}`), nil
	case "Input.insertText":
		if txt, ok := p["text"].(string); ok {
			f.insertTexts = append(f.insertTexts, txt)
		}
		return json.RawMessage(`{}`), nil
	case "Input.dispatchKeyEvent":
		return json.RawMessage(`{}`), nil
	case "DOM.enable", "DOM.getDocument":
		return json.RawMessage(`{"root":{"nodeId":1}}`), nil
	case "DOM.requestNode":
		return json.RawMessage(`{"nodeId":42}`), nil
	case "DOM.setFileInputFiles":
		if rawFiles, ok := p["files"].([]any); ok {
			f.setFiles = nil
			for _, rf := range rawFiles {
				if s, ok := rf.(string); ok {
					f.setFiles = append(f.setFiles, s)
				}
			}
		}
		return json.RawMessage(`{}`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}

func TestBrowserWaitSelectFillFormAndUpload(t *testing.T) {
	ws := t.TempDir()
	outsideDir := t.TempDir()
	docsDir := filepath.Join(ws, "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inFile := filepath.Join(docsDir, "note.txt")
	if err := os.WriteFile(inFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outFile, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	symPath := filepath.Join(ws, "escape.txt")
	_ = os.Symlink(outFile, symPath)

	// Encode a small valid JPEG for cached overview thumbnails.
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for y := 0; y < 360; y++ {
		for x := 0; x < 640; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: 110, B: 200, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatal(err)
	}
	fakeCDP := &fakePhase1CDP{screenshotB64: base64.StdEncoding.EncodeToString(jpgBuf.Bytes())}

	mgr := NewManager(ManagerOptions{StateDir: t.TempDir(), Workspace: ws, Backend: &fakeBackend{ready: true}})
	defer mgr.Close()
	en := true
	_, _ = mgr.UpdateConfig(context.Background(), ConfigPatch{Enabled: &en})

	tabID := "int:TAB1"
	mgr.mu.Lock()
	mgr.browserRefs[tabID] = map[string]BrowserElementRef{
		"@e1": {Ref: "@e1", Role: "textbox", Name: "Email", X: 100, Y: 100, Width: 200, Height: 36, CenterX: 156, CenterY: 163},
		"@e2": {Ref: "@e2", Role: "checkbox", Name: "Agree", X: 100, Y: 150, Width: 24, Height: 24, CenterX: 88, CenterY: 225},
		"@e3": {Ref: "@e3", Role: "select", Name: "Plan", X: 100, Y: 200, Width: 200, Height: 36, CenterX: 156, CenterY: 302},
		"@e4": {Ref: "@e4", Role: "input", Name: "Avatar", X: 100, Y: 260, Width: 200, Height: 36, CenterX: 156, CenterY: 386},
		"@e5": {Ref: "@e5", Role: "button", Name: "Submit", X: 100, Y: 320, Width: 120, Height: 40, CenterX: 125, CenterY: 472, NewTab: true},
	}
	mgr.lastFrame = &Frame{
		Seq:        1,
		SessionID:  tabID,
		MimeType:   "image/jpeg",
		Width:      640,
		Height:     360,
		DataBase64: fakeCDP.screenshotB64,
	}
	mgr.mu.Unlock()

	ctx := context.Background()

	// 1. Wait: matched on second poll, timeout returns TimedOut=true.
	fakeCDP.waitMatches.Store(true)
	fakeCDP.waitCalls.Store(0)
	wr, err := cdpWaitForCondition(ctx, fakeCDP, tabID, "done", "#ok", "example.test", "complete", 2000)
	if err != nil || !wr.Matched || wr.TimedOut || fakeCDP.waitCalls.Load() != 2 {
		t.Fatalf("unexpected matched wait result: %+v calls=%d err=%v", wr, fakeCDP.waitCalls.Load(), err)
	}
	fakeCDP.waitMatches.Store(false)
	wrTO, err := cdpWaitForCondition(ctx, fakeCDP, tabID, "never", "", "", "", 120)
	if err != nil || wrTO.Matched || !wrTO.TimedOut {
		t.Fatalf("expected timed out wait result, got %+v err=%v", wrTO, err)
	}

	// 2. Select option returns selected array and uses cached thumbnail.
	sel, err := cdpSelectOption(ctx, fakeCDP, tabID, 200, 218, []string{"pro"}, nil)
	if err != nil || len(sel) != 1 || sel[0] != "pro" {
		t.Fatalf("unexpected select result: %v err=%v", sel, err)
	}

	// 3. Upload confinement: reject traversal, symlink escape, and directory; accept workspace file.
	for _, bad := range []string{"../outside.txt", symPath, docsDir} {
		if _, err := mgr.UploadBrowserFiles(ctx, "agent", tabID, "@e4", []string{bad}); err == nil || !strings.Contains(err.Error(), "forbidden_path:") {
			t.Fatalf("expected forbidden_path for %q, got %v", bad, err)
		}
	}
	realIn, _ := filepath.EvalSymlinks(inFile)
	if err := cdpUploadFiles(ctx, fakeCDP, tabID, 200, 278, []string{realIn}); err != nil {
		t.Fatalf("cdpUploadFiles: %v", err)
	}
	if len(fakeCDP.setFiles) != 1 || fakeCDP.setFiles[0] != realIn {
		t.Fatalf("unexpected DOM.setFileInputFiles payload: %v", fakeCDP.setFiles)
	}

	// 4. Direct workspace-confinement pass check through Manager path validation via fake extension bridge.
	if runtime.GOOS != "windows" {
		dir, err := os.MkdirTemp("/tmp", "mcu-p1-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		mgr2 := NewManager(ManagerOptions{StateDir: dir, Workspace: ws, Backend: &fakeBackend{ready: true}})
		defer mgr2.Close()
		_, _ = mgr2.UpdateConfig(ctx, ConfigPatch{Enabled: &en})
		sock, err := mgr2.StartBrowserBridge()
		if err != nil {
			t.Fatalf("StartBrowserBridge: %v", err)
		}
		cExt, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial bridge: %v", err)
		}
		defer cExt.Close()
		var bridgeFiles []string
		done := make(chan struct{})
		go func() {
			defer close(done)
			enc := json.NewEncoder(cExt)
			_ = enc.Encode(map[string]any{"type": "hello", "version": "0.1.0", "brand": "chrome"})
			_ = enc.Encode(map[string]any{
				"type": "tabs_snapshot", "brand": "chrome",
				"tabs": []map[string]any{{"tab_id": 77, "title": "Form Page", "url": "https://example.test/form", "shared": true, "attached": true, "active": true}},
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
				pMap, _ := req["params"].(map[string]any)
				cdpMethod, _ := pMap["method"].(string)
				cdpParams, _ := pMap["params"]
				res, err := fakeCDP.CallCDP(ctx, "ext:77", cdpMethod, cdpParams)
				if cdpMethod == "DOM.setFileInputFiles" {
					bridgeFiles = append([]string(nil), fakeCDP.setFiles...)
				}
				if err != nil {
					_ = enc.Encode(map[string]any{"id": id, "error": err.Error()})
				} else {
					_ = enc.Encode(map[string]any{"id": id, "result": res})
				}
			}
		}()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if len(mgr2.BrowserStatus(ctx).Tabs) == 1 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		// Seed snapshot & cached frame via ObserveBrowserTab (also emits observe event with overview thumb).
		obs, err := mgr2.ObserveBrowserTab(ctx, "ext:77", true)
		if err != nil || obs.Frame == nil {
			t.Fatalf("ObserveBrowserTab failed: %v", err)
		}
		// Unknown ref in FillBrowserForm fails upfront with zero clicks.
		fakeCDP.clicks.Store(0)
		if _, err := mgr2.FillBrowserForm(ctx, "agent", "ext:77", []BrowserFormField{
			{Ref: "@e1", Text: "a@b.com"},
			{Ref: "@e99", Text: "nope"},
		}, ""); err == nil || fakeCDP.clicks.Load() != 0 {
			t.Fatalf("expected upfront ref failure with 0 clicks, clicks=%d err=%v", fakeCDP.clicks.Load(), err)
		}
		// Valid FillBrowserForm fills text + checks checkbox + submits.
		checkTrue := true
		fakeCDP.checked.Store(false)
		ff, err := mgr2.FillBrowserForm(ctx, "agent", "ext:77", []BrowserFormField{
			{Ref: "@e1", Text: "user@example.test", Clear: true},
			{Ref: "@e2", Check: &checkTrue},
		}, "@e5")
		if err != nil || ff.FilledCount != 2 || !ff.Submitted || ff.Event.TabURL != "https://example.test/form" || ff.Event.Brand != "chrome" || ff.Event.ThumbnailBase64 == "" {
			t.Fatalf("unexpected FillBrowserForm result: %+v err=%v", ff, err)
		}
		// SelectBrowserOption via Manager.
		sr, err := mgr2.SelectBrowserOption(ctx, "agent", "ext:77", "@e3", []string{"pro"}, nil)
		if err != nil || len(sr.Selected) != 1 || sr.Event.ThumbnailBase64 == "" {
			t.Fatalf("unexpected SelectBrowserOption result: %+v err=%v", sr, err)
		}
		// UploadBrowserFiles via Manager with relative workspace path.
		ur, err := mgr2.UploadBrowserFiles(ctx, "agent", "ext:77", "@e4", []string{"docs/note.txt"})
		if err != nil || ur.FileCount != 1 || len(ur.Files) != 1 || ur.Files[0] != "docs/note.txt" || len(bridgeFiles) != 1 || bridgeFiles[0] != realIn {
			t.Fatalf("unexpected UploadBrowserFiles result: %+v bridgeFiles=%v err=%v", ur, bridgeFiles, err)
		}
		// Confirm WaitBrowserTab works end-to-end.
		fakeCDP.waitMatches.Store(true)
		fakeCDP.waitCalls.Store(0)
		wr2, err := mgr2.WaitBrowserTab(ctx, "ext:77", "done", "", "", "complete", 2000)
		if err != nil || !wr2.Matched {
			t.Fatalf("unexpected WaitBrowserTab result: %+v err=%v", wr2, err)
		}
		_ = cExt.Close()
		<-done
	}
}

func TestSanitizeNetworkURL(t *testing.T) {
	got := SanitizeNetworkURL("https://alice:secretpass@api.example.com/v1/items?page=2&api_key=abc123&access_token=xyz&sort=asc&code=999")
	if strings.Contains(got, "alice") || strings.Contains(got, "secretpass") || strings.Contains(got, "abc123") || strings.Contains(got, "xyz") || strings.Contains(got, "999") {
		t.Fatalf("SanitizeNetworkURL leaked secret: %q", got)
	}
	if !strings.Contains(got, "page=2") || !strings.Contains(got, "sort=asc") || !strings.Contains(got, "api_key=[REDACTED]") || !strings.Contains(got, "access_token=[REDACTED]") || !strings.Contains(got, "code=[REDACTED]") {
		t.Fatalf("SanitizeNetworkURL lost expected structure: %q", got)
	}
	longURL := "https://example.com/" + strings.Repeat("a", 700)
	if len(SanitizeNetworkURL(longURL)) > 512 {
		t.Fatalf("expected truncated URL <= 512 bytes")
	}
}

func TestExtensionBridgeNetworkInspector(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-net-*")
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
		t.Fatalf("dial bridge: %v", err)
	}
	defer cExt.Close()

	enc := json.NewEncoder(cExt)
	_ = enc.Encode(map[string]any{"type": "hello", "version": "0.1.0", "brand": "chrome"})
	_ = enc.Encode(map[string]any{
		"type": "tabs_snapshot", "brand": "chrome",
		"tabs": []map[string]any{{"tab_id": 55, "title": "Net", "url": "https://example.test", "shared": true, "attached": true, "active": true}},
	})
	now := time.Now().UnixMilli()
	// Upsert same request_id (responseReceived -> loadingFinished).
	_ = enc.Encode(map[string]any{
		"type": "network_event", "tab_id": 55, "request_id": "req-1", "http_method": "post",
		"url": "https://u:p@example.test/api/data?token=topsecret&page=1", "resource_type": "Fetch",
		"status": 201, "status_text": "Created", "mime_type": "application/json", "timestamp_ms": now,
	})
	_ = enc.Encode(map[string]any{
		"type": "network_event", "tab_id": 55, "request_id": "req-1", "http_method": "POST",
		"url": "https://example.test/api/data?token=topsecret&page=1", "status": 201, "duration_ms": 42, "timestamp_ms": now + 10,
	})
	// Failed request.
	_ = enc.Encode(map[string]any{
		"type": "network_event", "tab_id": 55, "request_id": "req-err", "http_method": "GET",
		"url": "https://example.test/api/boom", "failed": true, "error_text": "net::ERR_FAILED", "timestamp_ms": now + 20,
	})
	// Emit 60 more requests to verify 50-entry per-tab ring buffer bound.
	for i := 0; i < 60; i++ {
		_ = enc.Encode(map[string]any{
			"type": "network_event", "tab_id": 55, "request_id": "flood-" + string(rune('a'+i%26)) + string(rune('0'+i/26)),
			"http_method": "GET", "url": "https://example.test/static/item", "status": 200, "timestamp_ms": now + 100 + int64(i),
		})
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserNetwork(context.Background(), "ext:55", false, "", 50)) == MaxBrowserNetworkEntries {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	all := mgr.BrowserNetwork(context.Background(), "ext:55", false, "", 50)
	if len(all) != MaxBrowserNetworkEntries {
		t.Fatalf("expected capped %d entries, got %d", MaxBrowserNetworkEntries, len(all))
	}
	// Verify redaction on a fresh tab and failed_only/url_contains filtering.
	_ = enc.Encode(map[string]any{
		"type": "network_event", "tab_id": 56, "request_id": "r-secret", "http_method": "GET",
		"url": "https://admin:pw@example.test/api/users?api_key=leakme&page=3", "status": 500, "timestamp_ms": now + 500,
	})
	_ = enc.Encode(map[string]any{
		"type": "network_event", "tab_id": 56, "request_id": "r-ok", "http_method": "GET",
		"url": "https://example.test/api/health", "status": 200, "timestamp_ms": now + 501,
	})
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserNetwork(context.Background(), "ext:56", false, "", 10)) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	failed := mgr.BrowserNetwork(context.Background(), "ext:56", true, "users", 10)
	if len(failed) != 1 || failed[0].Status != 500 || strings.Contains(failed[0].URL, "leakme") || strings.Contains(failed[0].URL, "admin") || !strings.Contains(failed[0].URL, "api_key=[REDACTED]") {
		t.Fatalf("unexpected filtered/sanitized network entries: %+v", failed)
	}
	// Closing ext:56 purges its network buffer.
	_ = enc.Encode(map[string]any{"type": "tab_closed", "tab_id": 56, "was_shared": true, "was_attached": true, "timestamp_ms": now + 600})
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserNetwork(context.Background(), "ext:56", false, "", 10)) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if left := mgr.BrowserNetwork(context.Background(), "ext:56", false, "", 10); len(left) != 0 {
		t.Fatalf("expected ext:56 network buffer purged on tab_closed, got %+v", left)
	}
}

func TestBrowserShadowDOMIframeDedupAndNetworkLiveCDP(t *testing.T) {
	if _, err := findBrowserBinary(); err != nil {
		t.Skip("no Chromium-based browser installed")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ok", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/api/fail", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`boom`))
	})
	mux.HandleFunc("/frame", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body style="margin:0;padding:8px"><button id="fb" onclick="parent.document.title='IframeClicked'">FrameBtn</button></body></html>`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		var likes strings.Builder
		for i := 0; i < 10; i++ {
			likes.WriteString(`<button style="margin:2px">Like</button>`)
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>P2Test</title></head><body>` +
			likes.String() +
			`<div id="host"></div>` +
			`<iframe title="SubFrame" src="/frame" style="width:260px;height:80px;border:4px solid #333;padding:6px"></iframe>` +
			`<script>
const root = document.getElementById('host').attachShadow({mode:'open'});
root.innerHTML = '<button id="sbtn" onclick="document.title=\'ShadowClicked\'">ShadowGo</button>' +
  '<select id="ssel"><option value="free">Free</option><option value="pro">Pro</option></select>' +
  '<input id="schk" type="checkbox">';
fetch('/api/ok?api_key=supersecret&page=2').catch(() => {});
fetch('/api/fail').catch(() => {});
</script></body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(ManagerOptions{StateDir: t.TempDir(), Backend: &fakeBackend{ready: true}})
	defer mgr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

	st, err := mgr.StartInternalBrowser(ctx, "")
	if err != nil {
		t.Fatalf("StartInternalBrowser: %v", err)
	}
	defer func() { _ = mgr.StopInternalBrowser(ctx, "test done") }()
	tabID := st.Tabs[0].ID
	if err := mgr.NavigateBrowserTab(ctx, "agent", tabID, srv.URL); err != nil {
		t.Fatalf("NavigateBrowserTab: %v", err)
	}

	var obs BrowserObservation
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		obs, err = mgr.ObserveBrowserTab(ctx, tabID, false)
		if err == nil && strings.Contains(obs.Snapshot, "ShadowGo") && strings.Contains(obs.Snapshot, "FrameBtn") {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if err != nil || !strings.Contains(obs.Snapshot, "ShadowGo") || !strings.Contains(obs.Snapshot, "FrameBtn") {
		t.Fatalf("expected Shadow DOM + iframe controls in snapshot, err=%v snap=\n%s", err, obs.Snapshot)
	}
	if !strings.Contains(obs.Snapshot, "(+7 more [button] \"Like\")") {
		t.Fatalf("expected 10 repetitive Like buttons collapsed (+7 more), snap=\n%s", obs.Snapshot)
	}
	var selRef, frameRef string
	for _, el := range obs.Elements {
		if el.Role == "select" && el.Context == "shadow" {
			selRef = el.Ref
		}
		if el.Name == "FrameBtn" && strings.HasPrefix(el.Context, "iframe") {
			frameRef = el.Ref
		}
	}
	if selRef == "" || frameRef == "" {
		t.Fatalf("missing shadow select (%q) or iframe btn (%q) in %+v", selRef, frameRef, obs.Elements)
	}
	sr, err := mgr.SelectBrowserOption(ctx, "agent", tabID, selRef, []string{"pro"}, nil)
	if err != nil || len(sr.Selected) != 1 || sr.Selected[0] != "pro" {
		t.Fatalf("SelectBrowserOption inside shadow DOM failed: %+v err=%v", sr, err)
	}
	if _, err := mgr.ClickBrowserTab(ctx, "agent", tabID, frameRef, 0, 0, "left", 1); err != nil {
		t.Fatalf("ClickBrowserTab inside iframe failed: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	obs2, err := mgr.ObserveBrowserTab(ctx, tabID, false)
	if err != nil || obs2.Title != "IframeClicked" {
		t.Fatalf("expected IframeClicked after clicking %s, got %q err=%v", frameRef, obs2.Title, err)
	}

	// Verify browser_network captured sanitized /api/ok and failed /api/fail.
	var okEntries, failEntries []BrowserNetworkEntry
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		okEntries = mgr.BrowserNetwork(ctx, tabID, false, "/api/ok", 20)
		failEntries = mgr.BrowserNetwork(ctx, tabID, true, "/api/fail", 20)
		if len(okEntries) > 0 && len(failEntries) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(okEntries) == 0 || strings.Contains(okEntries[0].URL, "supersecret") || !strings.Contains(okEntries[0].URL, "api_key=[REDACTED]") || !strings.Contains(okEntries[0].URL, "page=2") {
		t.Fatalf("expected sanitized /api/ok network entry, got %+v", okEntries)
	}
	if len(failEntries) == 0 || failEntries[0].Status != 500 {
		t.Fatalf("expected /api/fail 500 network entry, got %+v", failEntries)
	}
}

func TestBrowserDomainGuardAutoTakeoverAndVersionMismatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-p3-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	var takeoverAlert atomic.Bool
	mgr := NewManager(ManagerOptions{
		StateDir: dir,
		Backend:  &fakeBackend{ready: true},
		Emit: func(method string, _ any) {
			if method == "computer/takeover_required" {
				takeoverAlert.Store(true)
			}
		},
	})
	defer mgr.Close()
	ctx := context.Background()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	cExt, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer cExt.Close()

	var sawTakeoverRPC, sawInsertText, sawClick atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		enc := json.NewEncoder(cExt)
		_ = enc.Encode(map[string]any{"type": "hello", "version": "0.1.0", "brand": "chrome"})
		_ = enc.Encode(map[string]any{
			"type": "tabs_snapshot", "brand": "chrome",
			"tabs": []map[string]any{
				{"tab_id": 10, "title": "Safe", "url": "https://app.example.test", "shared": true, "attached": true, "active": true},
				{"tab_id": 11, "title": "Vault", "url": "https://vault.bitwarden.com/", "shared": false, "attached": false, "active": false},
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
			method, _ := req["method"].(string)
			pMap, _ := req["params"].(map[string]any)
			switch method {
			case "set_takeover":
				if active, _ := pMap["active"].(bool); active {
					sawTakeoverRPC.Store(true)
				}
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"ok": true}})
			case "cdp":
				cdpMethod, _ := pMap["method"].(string)
				switch cdpMethod {
				case "Input.insertText":
					sawInsertText.Store(true)
					_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{}})
				case "Input.dispatchMouseEvent":
					sawClick.Store(true)
					_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{}})
				case "Runtime.evaluate":
					cdpParams, _ := pMap["params"].(map[string]any)
					expr, _ := cdpParams["expression"].(string)
					if strings.Contains(expr, "sensitiveInputRe") {
						_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"result": map[string]any{"value": map[string]any{"sensitive": true, "reason": "Password field detected"}}}})
					} else {
						_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"result": map[string]any{"value": map[string]any{
							"title": "Safe", "url": "https://app.example.test", "width": 1280, "height": 720, "text": "Sign in",
							"elements": []map[string]any{
								{"ref": "@e1", "role": "input", "name": "Password", "x": 100, "y": 100, "width": 200, "height": 36, "center_x": 156, "center_y": 163},
								{"ref": "@e2", "role": "button", "name": "Delete Repository", "x": 100, "y": 180, "width": 160, "height": 36, "center_x": 140, "center_y": 275},
							},
						}}}})
					}
				default:
					_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{}})
				}
			default:
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"ok": true}})
			}
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.BrowserStatus(ctx)
		if st.ExtensionConnected && len(st.Tabs) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := mgr.BrowserStatus(ctx)
	if !st.ExtensionVersionMismatch || st.ExtensionVersion != "0.1.0" || st.ExpectedExtensionVersion != ExpectedExtensionVersion {
		t.Fatalf("expected version mismatch (0.1.0 vs %s), got %+v", ExpectedExtensionVersion, st)
	}
	if len(st.Tabs) != 1 || st.Tabs[0].ID != "ext:10" {
		t.Fatalf("expected vault.bitwarden.com filtered from tabs, got %+v", st.Tabs)
	}
	if err := mgr.NavigateBrowserTab(ctx, "agent", "ext:10", "https://secure.chase.com/"); err == nil || !strings.Contains(err.Error(), "domain_blocked:") {
		t.Fatalf("expected domain_blocked on navigate to chase.com, got %v", err)
	}
	if _, err := mgr.ObserveBrowserTab(ctx, "ext:11", false); err == nil || !strings.Contains(err.Error(), "domain_blocked:") {
		t.Fatalf("expected domain_blocked observing vault tab ext:11, got %v", err)
	}
	// Seed refs and verify password typing triggers auto-takeover without typing.
	if _, err := mgr.ObserveBrowserTab(ctx, "ext:10", false); err != nil {
		t.Fatalf("ObserveBrowserTab ext:10: %v", err)
	}
	if _, err := mgr.TypeBrowserTab(ctx, "agent", "ext:10", "@e1", "hunter2", false); err == nil || !strings.Contains(err.Error(), "auto_takeover_triggered:") {
		t.Fatalf("expected auto_takeover_triggered on password input, got %v", err)
	}
	if sawInsertText.Load() || !takeoverAlert.Load() || !sawTakeoverRPC.Load() {
		t.Fatalf("expected no text typed + takeover alert + set_takeover RPC, typed=%v alert=%v rpc=%v", sawInsertText.Load(), takeoverAlert.Load(), sawTakeoverRPC.Load())
	}
	// Hand back and verify destructive button click also triggers auto-takeover without clicking.
	if _, err := mgr.SetTakeover(false, ""); err != nil {
		t.Fatalf("SetTakeover(false) failed: %v", err)
	}
	if _, err := mgr.ClickBrowserTab(ctx, "agent", "ext:10", "@e2", 0, 0, "left", 1); err == nil || !strings.Contains(err.Error(), "auto_takeover_triggered:") {
		t.Fatalf("expected auto_takeover_triggered on Delete Repository click, got %v", err)
	}
	if sawClick.Load() {
		t.Fatal("destructive button must not be clicked when auto-takeover fires")
	}
	_ = cExt.Close()
	<-done
}

func TestRenderElementCropThumbnailAndPickElement(t *testing.T) {
	// Render a crisp 640x360 synthetic JPEG and crop around a button rect.
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for y := 0; y < 360; y++ {
		for x := 0; x < 640; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 60, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	thumbB64, err := RenderElementCropThumbnail(jpg.Bytes(), 200, 120, 120, 44, 1280, 720)
	if err != nil || thumbB64 == "" {
		t.Fatalf("RenderElementCropThumbnail failed: err=%v len=%d", err, len(thumbB64))
	}
	thumbBytes, err := base64.StdEncoding.DecodeString(thumbB64)
	if err != nil || len(thumbBytes) > MaxOverviewThumbnailBytes {
		t.Fatalf("unexpected crop thumb size=%d err=%v", len(thumbBytes), err)
	}
	decoded, _, err := image.Decode(bytes.NewReader(thumbBytes))
	if err != nil || decoded.Bounds().Dx() > 320 || decoded.Bounds().Dx() < 180 {
		t.Fatalf("unexpected crop thumb dims: %v err=%v", decoded.Bounds(), err)
	}

	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-pick-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	pickedCh := make(chan PickedElement, 4)
	mgr := NewManager(ManagerOptions{
		StateDir: dir,
		Backend:  &fakeBackend{ready: true},
		Emit: func(method string, payload any) {
			if method == "computer/element_picked" {
				if el, ok := payload.(PickedElement); ok {
					pickedCh <- el
				}
			}
		},
	})
	defer mgr.Close()
	ctx := context.Background()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	cExt, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer cExt.Close()
	enc := json.NewEncoder(cExt)
	_ = enc.Encode(map[string]any{"type": "hello", "version": ExpectedExtensionVersion, "brand": "chrome"})
	_ = enc.Encode(map[string]any{
		"type": "tabs_snapshot",
		"tabs": []map[string]any{
			{"tab_id": 55, "title": "App", "url": "https://app.example.test", "shared": true, "attached": true, "active": true},
			{"tab_id": 56, "title": "Vault", "url": "https://vault.bitwarden.com", "shared": true, "attached": true, "active": false},
		},
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(cExt)
		for sc.Scan() {
			var req map[string]any
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				continue
			}
			id, _ := req["id"].(float64)
			if id <= 0 {
				continue
			}
			pMap, _ := req["params"].(map[string]any)
			cdpMethod, _ := pMap["method"].(string)
			if cdpMethod == "Runtime.evaluate" {
				cp, _ := pMap["params"].(map[string]any)
				expr, _ := cp["expression"].(string)
				if strings.Contains(expr, "innerWidth") && strings.Contains(expr, "selector") {
					_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"result": map[string]any{"value": map[string]any{
						"tag": "button", "role": "button", "name": "Deploy", "selector": "#deploy-btn", "text_excerpt": "Deploy now",
						"px": 200, "py": 120, "pw": 120, "ph": 44, "vw": 1280, "vh": 720,
					}}}})
					continue
				}
				_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{"result": map[string]any{"value": map[string]any{"width": 1280, "height": 720}}}})
				continue
			}
			_ = enc.Encode(map[string]any{"id": id, "result": map[string]any{}})
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(ctx).Tabs) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Seed cached frame once ext:55 is registered (mirrors live streaming).
	mgr.mu.Lock()
	mgr.lastFrame = &Frame{
		Seq:        1,
		SessionID:  "ext:55",
		MimeType:   "image/jpeg",
		Width:      640,
		Height:     360,
		DataBase64: base64.StdEncoding.EncodeToString(jpg.Bytes()),
	}
	mgr.mu.Unlock()
	// Blocked domain must be rejected.
	if _, err := mgr.PickBrowserElement(ctx, "ext:56", 500, 500); err == nil || !strings.Contains(err.Error(), "domain_blocked:") {
		t.Fatalf("expected domain_blocked picking vault tab, got %v", err)
	}
	// Happy path from Computer View RPC.
	el, err := mgr.PickBrowserElement(ctx, "ext:55", 200, 200)
	if err != nil {
		t.Fatalf("PickBrowserElement: %v", err)
	}
	if el.Selector != "#deploy-btn" || el.Tag != "button" || el.Brand != "chrome" || el.ThumbnailBase64 == "" {
		t.Fatalf("unexpected picked element: %+v", el)
	}
	select {
	case ev := <-pickedCh:
		if ev.ID != el.ID {
			t.Fatalf("event ID mismatch: %s vs %s", ev.ID, el.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for computer/element_picked event")
	}
	// Extension-initiated element_picked event forwarding (and blocked tab suppression).
	_ = enc.Encode(map[string]any{
		"type": "element_picked", "tab_id": 56, "tag": "input", "selector": "#master-pw", "vw": 1280, "vh": 720,
	})
	_ = enc.Encode(map[string]any{
		"type": "element_picked", "tab_id": 55, "tag": "a", "name": "Docs", "selector": "[data-testid=\"docs\"]",
		"px": 100, "py": 80, "pw": 90, "ph": 30, "vw": 1280, "vh": 720,
	})
	select {
	case ev := <-pickedCh:
		if ev.TabID != "ext:55" || ev.Selector != `[data-testid="docs"]` || ev.ThumbnailBase64 == "" {
			t.Fatalf("unexpected extension element_picked event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for extension element_picked event")
	}
	_ = cExt.Close()
	<-done
}

func TestUnsharedTabDoesNotAutoAttachAndAttachBrowserTab(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	jpgB64 := base64.StdEncoding.EncodeToString(jpg.Bytes())

	dir, err := os.MkdirTemp("/tmp", "mcu-noauto-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	mgr := NewManager(ManagerOptions{
		StateDir: dir,
		Backend:  &fakeBackend{ready: true},
	})
	defer mgr.Close()
	ctx := context.Background()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	cExt, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer cExt.Close()

	enc := json.NewEncoder(cExt)
	var mu sync.Mutex
	var methods []string
	var attachAutoVals []any
	var cdpAutoAttachVals []any
	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(cExt)
		for {
			var req map[string]any
			if err := dec.Decode(&req); err != nil {
				return
			}
			if req["type"] == "pong" {
				continue
			}
			method, _ := req["method"].(string)
			if method == "" {
				continue
			}
			params, _ := req["params"].(map[string]any)
			mu.Lock()
			methods = append(methods, method)
			if method == "attach_tab" {
				attachAutoVals = append(attachAutoVals, params["auto"])
			}
			if method == "cdp" {
				cdpAutoAttachVals = append(cdpAutoAttachVals, params["auto_attach"])
			}
			mu.Unlock()
			switch method {
			case "attach_tab":
				_ = enc.Encode(map[string]any{
					"type": "tabs_snapshot",
					"tabs": []map[string]any{
						{"tab_id": 10, "title": "New Tab", "url": "https://example.test", "shared": true, "attached": true, "active": true},
						{"tab_id": 11, "title": "Vault", "url": "https://vault.bitwarden.com", "shared": false, "attached": false, "active": false},
					},
				})
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"tab_id": 10, "shared": true, "attached": true}})
			case "cdp":
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"data": jpgB64}})
			default:
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{}})
			}
		}
	}()

	_ = enc.Encode(map[string]any{"type": "hello", "version": ExpectedExtensionVersion, "brand": "chrome"})
	_ = enc.Encode(map[string]any{
		"type": "tabs_snapshot",
		"tabs": []map[string]any{
			{"tab_id": 10, "title": "New Tab", "url": "https://example.test", "shared": false, "attached": false, "active": true},
			{"tab_id": 11, "title": "Vault", "url": "https://vault.bitwarden.com", "shared": false, "attached": false, "active": false},
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(ctx).Tabs) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Switch to browser mode and enable streaming on an unshared tab.
	if _, err := mgr.SetViewSource(ViewSourceBrowser, "ext:10"); err != nil {
		t.Fatalf("SetViewSource: %v", err)
	}
	mgr.SetStream(true, false)
	time.Sleep(150 * time.Millisecond)

	if _, err := mgr.LatestFrame(ctx, true); !errors.Is(err, ErrTabNotShared) {
		t.Fatalf("expected ErrTabNotShared for unshared tab, got %v", err)
	}
	mu.Lock()
	if len(methods) != 0 {
		mu.Unlock()
		t.Fatalf("expected zero bridge RPCs for unshared tab, got %q", methods)
	}
	mu.Unlock()

	// Blocked domain must be rejected by AttachBrowserTab before hitting bridge.
	if _, err := mgr.AttachBrowserTab(ctx, "ext:11"); err == nil || !strings.Contains(err.Error(), "domain_blocked:") {
		t.Fatalf("expected domain_blocked for vault tab, got %v", err)
	}

	// Explicit attach sends attach_tab with auto=false, then passive frame capture sends auto_attach=false.
	st, err := mgr.AttachBrowserTab(ctx, "ext:10")
	if err != nil {
		t.Fatalf("AttachBrowserTab: %v", err)
	}
	if st.ActiveTabID != "ext:10" {
		t.Fatalf("expected active tab ext:10, got %s", st.ActiveTabID)
	}
	// Wait briefly for tabs_snapshot to mark ext:10 shared/attached.
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.isTabStreamable("ext:10") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	fr, err := mgr.LatestFrame(ctx, true)
	if err != nil || fr.DataBase64 == "" {
		t.Fatalf("expected valid JPEG frame after attach, got err=%v len=%d", err, len(fr.DataBase64))
	}
	mu.Lock()
	gotAttachAuto := append([]any(nil), attachAutoVals...)
	gotCDPAuto := append([]any(nil), cdpAutoAttachVals...)
	mu.Unlock()
	if len(gotAttachAuto) != 1 || gotAttachAuto[0] != false {
		t.Fatalf("expected attach_tab auto=false, got %v", gotAttachAuto)
	}
	if len(gotCDPAuto) == 0 || gotCDPAuto[0] != false {
		t.Fatalf("expected passive capture cdp auto_attach=false, got %v", gotCDPAuto)
	}
	_ = cExt.Close()
	<-done
}

func TestReleaseAgentBrowserControlDetachedAndPanicStopRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-release-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	mgr := NewManager(ManagerOptions{
		StateDir: dir,
		Backend:  &fakeBackend{ready: true},
	})
	defer mgr.Close()
	ctx := context.Background()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	cExt, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer cExt.Close()

	enc := json.NewEncoder(cExt)
	var mu sync.Mutex
	var detachedIDs []float64
	var detachAllCount int
	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(cExt)
		for {
			var req map[string]any
			if err := dec.Decode(&req); err != nil {
				return
			}
			if req["type"] == "pong" {
				continue
			}
			method, _ := req["method"].(string)
			params, _ := req["params"].(map[string]any)
			switch method {
			case "detach_tab":
				mu.Lock()
				if tid, ok := params["tab_id"].(float64); ok {
					detachedIDs = append(detachedIDs, tid)
				}
				mu.Unlock()
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"detached": true}})
			case "detach_all":
				mu.Lock()
				detachAllCount++
				mu.Unlock()
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"detached": 2}})
			case "attach_tab":
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"tab_id": params["tab_id"], "shared": true, "attached": true}})
			default:
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{}})
			}
		}
	}()

	_ = enc.Encode(map[string]any{"type": "hello", "version": ExpectedExtensionVersion, "brand": "chrome"})
	_ = enc.Encode(map[string]any{
		"type": "tabs_snapshot",
		"tabs": []map[string]any{
			{"tab_id": 21, "title": "Agent Tab", "url": "https://agent.test", "shared": true, "attached": true, "active": true},
			{"tab_id": 22, "title": "User Tab", "url": "https://user.test", "shared": true, "attached": true, "active": false},
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(ctx).Tabs) == 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Mark ext:21 agent-controlled; ext:22 is user-only.
	if _, _, err := mgr.requireBrowserCaller("agent", "ext:21", false); err != nil {
		t.Fatalf("requireBrowserCaller agent: %v", err)
	}
	// Viewing/selecting ext:21 via SelectBrowserTab must NOT strip agent ownership.
	if _, err := mgr.SelectBrowserTab("ext:21"); err != nil {
		t.Fatalf("SelectBrowserTab(ext:21): %v", err)
	}
	if !mgr.HasAgentControlledBrowserTabs() {
		t.Fatal("SelectBrowserTab must preserve agentControlledTabs ownership")
	}
	mgr.mu.Lock()
	mgr.lastFrame = &Frame{Seq: 1, SessionID: "ext:21", DataBase64: "AAAA"}
	mgr.hasLastHash = true
	mgr.mu.Unlock()

	// Active user takeover must NOT be detached by ReleaseAgentBrowserControl.
	if _, err := mgr.SetTakeover(true, "user editing"); err != nil {
		t.Fatalf("SetTakeover(true): %v", err)
	}
	mgr.ReleaseAgentBrowserControl(ctx, "turn completed")
	mu.Lock()
	if len(detachedIDs) != 0 {
		mu.Unlock()
		t.Fatalf("expected user takeover to preserve attached tabs, got %v", detachedIDs)
	}
	mu.Unlock()

	// Hand back to agent, re-mark ext:21, then release: only ext:21 detaches and lastFrame clears.
	if _, err := mgr.SetTakeover(false, ""); err != nil {
		t.Fatalf("SetTakeover(false): %v", err)
	}
	if _, _, err := mgr.requireBrowserCaller("agent", "ext:21", false); err != nil {
		t.Fatalf("requireBrowserCaller agent retry: %v", err)
	}
	mgr.ReleaseAgentBrowserControl(ctx, "turn completed")
	mu.Lock()
	gotDetached := append([]float64(nil), detachedIDs...)
	mu.Unlock()
	if len(gotDetached) != 1 || gotDetached[0] != 21 {
		t.Fatalf("expected only agent tab 21 detached, got %v", gotDetached)
	}
	if mgr.HasAgentControlledBrowserTabs() {
		t.Fatal("expected agentControlledTabs empty after successful release")
	}

	mgr.mu.Lock()
	lf := mgr.lastFrame
	mgr.mu.Unlock()
	if lf != nil {
		t.Fatalf("expected lastFrame cleared after release, got %+v", lf)
	}
	if mgr.isTabStreamable("ext:21") {
		t.Fatal("expected ext:21 non-streamable immediately after detach")
	}
	if !mgr.isTabStreamable("ext:22") {
		t.Fatal("expected user-only ext:22 to remain streamable")
	}

	// Explicit AttachBrowserTab makes a tab user-owned and preserves it across ReleaseAgentBrowserControl.
	if _, _, err := mgr.requireBrowserCaller("agent", "ext:21", false); err != nil {
		t.Fatalf("requireBrowserCaller agent before user attach: %v", err)
	}
	if _, err := mgr.AttachBrowserTab(ctx, "ext:21"); err != nil {
		t.Fatalf("AttachBrowserTab(ext:21): %v", err)
	}
	mgr.ReleaseAgentBrowserControl(ctx, "turn completed")
	mu.Lock()
	gotDetachedAfterUserAttach := append([]float64(nil), detachedIDs...)
	mu.Unlock()
	if len(gotDetachedAfterUserAttach) != 1 || gotDetachedAfterUserAttach[0] != 21 {
		t.Fatalf("expected explicit AttachBrowserTab to preserve ext:21 across release, got %v", gotDetachedAfterUserAttach)
	}

	// Extension detached event synchronously clears Shared/Attached and lastFrame.
	mgr.mu.Lock()
	mgr.lastFrame = &Frame{Seq: 2, SessionID: "ext:22", DataBase64: "BBBB"}
	mgr.mu.Unlock()
	_ = enc.Encode(map[string]any{"type": "detached", "tab_id": 22, "reason": "user_stopped"})
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !mgr.isTabStreamable("ext:22") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mgr.isTabStreamable("ext:22") {
		t.Fatal("expected detached event to clear Shared/Attached on ext:22")
	}

	// PanicStop(false) sets BrowserStatus.Frozen=true, detaches all, and clears lastFrame; AttachBrowserTab recovers cleanly.
	mgr.mu.Lock()
	mgr.lastFrame = &Frame{Seq: 3, SessionID: "ext:21", DataBase64: "CCCC"}
	mgr.mu.Unlock()
	if _, err := mgr.PanicStop(ctx, false); err != nil {
		t.Fatalf("PanicStop(false): %v", err)
	}
	if !mgr.BrowserStatus(ctx).Frozen {
		t.Fatal("expected BrowserStatus.Frozen=true after PanicStop(false)")
	}
	mu.Lock()
	gotAll := detachAllCount
	mu.Unlock()
	if gotAll == 0 {
		t.Fatal("expected PanicStop(false) to call detach_all")
	}
	stAfterAttach, err := mgr.AttachBrowserTab(ctx, "ext:21")
	if err != nil {
		t.Fatalf("AttachBrowserTab recovery from frozen failed: %v", err)
	}
	if stAfterAttach.Frozen {
		t.Fatal("expected AttachBrowserTab to clear Frozen state")
	}
	if !mgr.isTabStreamable("ext:21") {
		t.Fatal("expected ext:21 streamable immediately after AttachBrowserTab")
	}
	_ = cExt.Close()
	<-done
}

func TestFastBrowserObserveFullTextSelectorAndAutoSnapshot(t *testing.T) {
	// Part 1: Fake-bridge IPC checks for DOM-first default, parallel screenshot + overview cache,
	// and auto-snapshot returned from browser_navigate, browser_scroll, browser_click.
	if runtime.GOOS != "windows" {
		img := image.NewRGBA(image.Rect(0, 0, 320, 180))
		var jpg bytes.Buffer
		if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 70}); err != nil {
			t.Fatalf("jpeg.Encode: %v", err)
		}
		jpgB64 := base64.StdEncoding.EncodeToString(jpg.Bytes())

		dir, err := os.MkdirTemp("/tmp", "mcu-fast-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })

		mgr := NewManager(ManagerOptions{StateDir: dir, Backend: &fakeBackend{ready: true}})
		defer mgr.Close()
		ctx := context.Background()
		en := true
		_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

		ipcSock, err := mgr.StartIPC()
		if err != nil {
			t.Fatalf("StartIPC: %v", err)
		}
		bridgeSock, err := mgr.StartBrowserBridge()
		if err != nil {
			t.Fatalf("StartBrowserBridge: %v", err)
		}
		cExt, err := net.Dial("unix", bridgeSock)
		if err != nil {
			t.Fatalf("dial bridge: %v", err)
		}
		defer cExt.Close()

		var screenshots atomic.Int32
		enc := json.NewEncoder(cExt)
		done := make(chan struct{})
		go func() {
			defer close(done)
			dec := json.NewDecoder(cExt)
			for {
				var req map[string]any
				if err := dec.Decode(&req); err != nil {
					return
				}
				if req["type"] == "pong" {
					continue
				}
				method, _ := req["method"].(string)
				params, _ := req["params"].(map[string]any)
				if method == "cdp" {
					cdpMethod, _ := params["method"].(string)
					cdpParams, _ := params["params"].(map[string]any)
					if cdpMethod == "Page.captureScreenshot" {
						screenshots.Add(1)
						_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"data": jpgB64}})
						continue
					}
					if cdpMethod == "Runtime.evaluate" {
						expr, _ := cdpParams["expression"].(string)
						if strings.Contains(expr, "browserSnapshotJS") {
							_ = enc.Encode(map[string]any{
								"id": req["id"],
								"result": map[string]any{
									"result": map[string]any{
										"value": map[string]any{
											"title":        "FastDoc",
											"url":          "https://docs.example.test/guide",
											"width":        1280,
											"height":       720,
											"scroll_y":     120,
											"scroll_max_y": 600,
											"scroll_pct":   20,
											"text":         "Article content ready",
											"elements": []map[string]any{
												{"ref": "@e1", "role": "a", "name": "Next", "href": "/next", "x": 10, "y": 10, "width": 80, "height": 28, "center_x": 39, "center_y": 33},
											},
										},
									},
								},
							})
							continue
						}
						if strings.Contains(expr, "document.readyState") {
							_ = enc.Encode(map[string]any{
								"id": req["id"],
								"result": map[string]any{
									"result": map[string]any{
										"value": map[string]any{"state": "complete", "url": "https://docs.example.test/guide", "title": "FastDoc", "textLen": 500},
									},
								},
							})
							continue
						}
					}
				}
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{}})
			}
		}()

		_ = enc.Encode(map[string]any{"type": "hello", "version": ExpectedExtensionVersion, "brand": "chrome"})
		_ = enc.Encode(map[string]any{
			"type": "tabs_snapshot",
			"tabs": []map[string]any{
				{"tab_id": 70, "title": "FastDoc", "url": "https://docs.example.test/guide", "shared": true, "attached": true, "active": true},
			},
		})
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if len(mgr.BrowserStatus(ctx).Tabs) == 1 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		client := NewIPCClient(ipcSock)
		// Default browser_observe is DOM-first: ZERO screenshots!
		var obs BrowserObservation
		if err := client.Call(ctx, "browser_observe", map[string]any{"tab_id": "ext:70"}, &obs); err != nil {
			t.Fatalf("ipc browser_observe: %v", err)
		}
		if screenshots.Load() != 0 {
			t.Fatalf("expected 0 screenshots on default DOM-first observe, got %d", screenshots.Load())
		}
		if !strings.Contains(obs.Snapshot, "Scroll: y=120/600 (20%)") || !strings.Contains(obs.Snapshot, `href="/next"`) {
			t.Fatalf("expected scroll telemetry and href in snapshot, got:\n%s", obs.Snapshot)
		}

		// Explicit include_screenshot=true runs screenshot in parallel and caches overview thumb.
		var obsShot BrowserObservation
		if err := client.Call(ctx, "browser_observe", map[string]any{"tab_id": "ext:70", "include_screenshot": true}, &obsShot); err != nil {
			t.Fatalf("ipc browser_observe screenshot: %v", err)
		}
		if screenshots.Load() != 1 || obsShot.Frame == nil || obsShot.Frame.DataBase64 == "" {
			t.Fatalf("expected 1 parallel screenshot, got count=%d frame=%v", screenshots.Load(), obsShot.Frame != nil)
		}
		mgr.mu.Lock()
		cachedThumb := mgr.lastOverviewThumb
		cachedSeq := mgr.lastOverviewSeq
		mgr.mu.Unlock()
		if cachedThumb == "" || cachedSeq == 0 {
			t.Fatalf("expected lastOverviewThumb cached after screenshot observe")
		}

		// Navigate, scroll, and click automatically return fresh snapshots.
		var navOut map[string]any
		if err := client.Call(ctx, "browser_navigate", map[string]any{"tab_id": "ext:70", "url": "https://docs.example.test/guide"}, &navOut); err != nil {
			t.Fatalf("ipc browser_navigate: %v", err)
		}
		if snap, _ := navOut["snapshot"].(string); !strings.Contains(snap, "Article content ready") {
			t.Fatalf("expected auto-snapshot on browser_navigate, got %#v", navOut)
		}

		var scrollOut map[string]any
		if err := client.Call(ctx, "browser_scroll", map[string]any{"tab_id": "ext:70", "x": 500, "y": 500, "delta_y": 3}, &scrollOut); err != nil {
			t.Fatalf("ipc browser_scroll: %v", err)
		}
		if snap, _ := scrollOut["snapshot"].(string); !strings.Contains(snap, "Article content ready") && !strings.Contains(snap, "DELTA same URL") {
			t.Fatalf("expected auto-snapshot or compact delta on browser_scroll, got %#v", scrollOut)
		}

		var clickOut map[string]any
		if err := client.Call(ctx, "browser_click", map[string]any{"tab_id": "ext:70", "ref": "@e1"}, &clickOut); err != nil {
			t.Fatalf("ipc browser_click: %v", err)
		}
		if snap, _ := clickOut["snapshot"].(string); !strings.Contains(snap, "Article content ready") && !strings.Contains(snap, "DELTA same URL") {
			t.Fatalf("expected auto-snapshot or compact delta on browser_click, got %#v", clickOut)
		}
		_ = cExt.Close()
		<-done
	}

	// Part 2: Live Chromium CDP check for long main-content text, full_text reader, and selector scoping.
	if _, err := findBrowserBinary(); err != nil {
		t.Skip("no Chromium-based browser installed")
	}
	longPara := strings.Repeat("Fast reader body sentence. ", 120)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>ReaderTest</title></head><body>` +
			`<nav><a href="/home">NavBoilerplateHome</a></nav>` +
			`<main><article><h1>Main Heading</h1><p>` + longPara + `</p>` +
			`<ul><li>Item One <a href="https://example.test/doc">DocLink</a></li><li>TAIL_MARKER_END</li></ul></article></main>` +
			`<section id="scoped"><h2>ScopedTitle</h2><p>ONLY_SCOPED_TEXT</p></section>` +
			`<footer>FooterBoilerplateSkipMe</footer>` +
			`<script>window.x = "SCRIPT_NOISE";</script>` +
			`</body></html>`))
	}))
	defer srv.Close()

	mgr := NewManager(ManagerOptions{StateDir: t.TempDir(), Backend: &fakeBackend{ready: true}})
	defer mgr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})
	st, err := mgr.StartInternalBrowser(ctx, srv.URL)
	if err != nil {
		t.Fatalf("StartInternalBrowser: %v", err)
	}
	defer func() { _ = mgr.StopInternalBrowser(ctx, "test done") }()
	tabID := st.Tabs[0].ID

	var obs BrowserObservation
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		obs, err = mgr.ObserveBrowserTabWithOptions(ctx, tabID, BrowserObserveOptions{FullText: true})
		if err == nil && strings.Contains(obs.Snapshot, "Main Heading") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("ObserveBrowserTabWithOptions full_text: %v", err)
	}
	if !strings.Contains(obs.Snapshot, "## Main Heading") || !strings.Contains(obs.Snapshot, "TAIL_MARKER_END") || !strings.Contains(obs.Snapshot, "https://example.test/doc") {
		t.Fatalf("expected structured full_text content with heading/tail/link, got len=%d:\n%.600s", len(obs.Snapshot), obs.Snapshot)
	}
	if strings.Contains(obs.Snapshot, "NavBoilerplateHome") || strings.Contains(obs.Snapshot, "FooterBoilerplateSkipMe") || strings.Contains(obs.Snapshot, "SCRIPT_NOISE") {
		t.Fatalf("expected boilerplate stripped in full_text mode, got:\n%.600s", obs.Snapshot)
	}
	if len(obs.Snapshot) <= 1400 {
		t.Fatalf("expected full_text snapshot > 1400 chars, got %d", len(obs.Snapshot))
	}

	scoped, err := mgr.ObserveBrowserTabWithOptions(ctx, tabID, BrowserObserveOptions{Selector: "#scoped"})
	if err != nil || !strings.Contains(scoped.Snapshot, "ONLY_SCOPED_TEXT") || strings.Contains(scoped.Snapshot, "TAIL_MARKER_END") {
		t.Fatalf("expected selector-scoped output, err=%v snap=%q", err, scoped.Snapshot)
	}
	if _, err := mgr.ObserveBrowserTabWithOptions(ctx, tabID, BrowserObserveOptions{Selector: "#missing-id"}); err == nil || !strings.Contains(err.Error(), "selector_not_found") {
		t.Fatalf("expected selector_not_found for missing selector, got %v", err)
	}
}

func TestCloseBrowserTabRespectsExtensionTabCloseAction(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-close-action-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	mgr := NewManager(ManagerOptions{StateDir: dir, Backend: &fakeBackend{ready: true}})
	defer mgr.Close()
	ctx := context.Background()
	en := true
	if _, err := mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	cExt, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer cExt.Close()

	enc := json.NewEncoder(cExt)
	var mu sync.Mutex
	var calls []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(cExt)
		for {
			var req map[string]any
			if err := dec.Decode(&req); err != nil {
				return
			}
			if req["type"] == "pong" {
				continue
			}
			method, _ := req["method"].(string)
			params, _ := req["params"].(map[string]any)
			mu.Lock()
			if method == "detach_tab" || method == "close_tab" {
				calls = append(calls, fmt.Sprintf("%s:%v", method, params["tab_id"]))
			}
			mu.Unlock()
			_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"ok": true}})
		}
	}()

	_ = enc.Encode(map[string]any{"type": "hello", "version": ExpectedExtensionVersion, "brand": "chrome"})
	_ = enc.Encode(map[string]any{
		"type": "tabs_snapshot",
		"tabs": []map[string]any{
			{"tab_id": 41, "title": "Docs", "url": "https://docs.test", "shared": true, "attached": true, "active": true},
			{"tab_id": 42, "title": "Video", "url": "https://video.test", "shared": false, "attached": false, "active": false},
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(ctx).Tabs) == 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := len(mgr.BrowserStatus(ctx).Tabs); got != 2 {
		t.Fatalf("expected 2 tabs synced, got %d", got)
	}

	// Default "detach" mode calls detach_tab and keeps the tab listed with Shared=false/Attached=false.
	if err := mgr.CloseBrowserTab(ctx, "ext:41"); err != nil {
		t.Fatalf("CloseBrowserTab detach ext:41: %v", err)
	}
	st := mgr.BrowserStatus(ctx)
	if len(st.Tabs) != 2 {
		t.Fatalf("expected 2 tabs retained in detach mode, got %d", len(st.Tabs))
	}
	for _, tab := range st.Tabs {
		if tab.ID == "ext:41" && (tab.Shared || tab.Attached) {
			t.Fatalf("expected ext:41 detached, got %+v", tab)
		}
	}

	// Switching to "close" dispatches close_tab and synchronously drops ext:42 from BrowserStatus.
	closeMode := ExtensionTabCloseActionClose
	if _, err := mgr.UpdateConfig(ctx, ConfigPatch{ExtensionTabCloseAction: &closeMode}); err != nil {
		t.Fatalf("UpdateConfig close: %v", err)
	}
	if err := mgr.CloseBrowserTab(ctx, "ext:42"); err != nil {
		t.Fatalf("CloseBrowserTab close ext:42: %v", err)
	}
	st = mgr.BrowserStatus(ctx)
	if len(st.Tabs) != 1 || st.Tabs[0].ID != "ext:41" {
		t.Fatalf("expected only ext:41 remaining after close_tab, got %+v", st.Tabs)
	}

	mu.Lock()
	gotCalls := append([]string(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 2 || gotCalls[0] != "detach_tab:41" || gotCalls[1] != "close_tab:42" {
		t.Fatalf("unexpected extension RPC sequence: %v", gotCalls)
	}

	_ = cExt.Close()
	<-done
}

func TestScreencastPushDedupGuardsAndReloadExtension(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-sc-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	mgr := NewManager(ManagerOptions{StateDir: dir, Backend: &fakeBackend{ready: true}})
	defer mgr.Close()
	ctx := context.Background()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	cExt, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer cExt.Close()

	enc := json.NewEncoder(cExt)
	var mu sync.Mutex
	var methods []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(cExt)
		for {
			var req map[string]any
			if err := dec.Decode(&req); err != nil {
				return
			}
			if req["type"] == "pong" {
				continue
			}
			m, _ := req["method"].(string)
			mu.Lock()
			methods = append(methods, m)
			mu.Unlock()
			_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"ok": true}})
		}
	}()

	_ = enc.Encode(map[string]any{"type": "hello", "version": ExpectedExtensionVersion, "brand": "chrome"})
	_ = enc.Encode(map[string]any{
		"type": "tabs_snapshot",
		"tabs": []map[string]any{
			{"tab_id": 77, "title": "Live", "url": "https://live.test", "shared": true, "attached": true, "active": true},
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(ctx).Tabs) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70})
	b64 := base64.StdEncoding.EncodeToString(buf.Bytes())

	// Guard: viewerCount == 0 ignores pushed screencast frames.
	mgr.mu.Lock()
	mgr.viewSource = ViewSourceBrowser
	mgr.activeTabID = "ext:77"
	mgr.viewerCount = 0
	mgr.mu.Unlock()
	mgr.handleScreencastFrame("ext:77", b64, 16, 16)
	mgr.mu.Lock()
	if mgr.lastFrame != nil {
		mgr.mu.Unlock()
		t.Fatal("expected screencast frame ignored when viewerCount==0")
	}
	mgr.viewerCount = 1
	mgr.mu.Unlock()

	// Active viewer accepts pushed frame with passthrough base64 and deduplicates repeats.
	mgr.handleScreencastFrame("ext:77", b64, 16, 16)
	mgr.mu.Lock()
	f1 := mgr.lastFrame
	mgr.mu.Unlock()
	if f1 == nil || f1.DataBase64 != b64 || f1.Seq != 1 {
		t.Fatalf("expected passthrough screencast frame seq=1, got %+v", f1)
	}
	mgr.handleScreencastFrame("ext:77", b64, 16, 16)
	mgr.mu.Lock()
	seqAfterDup := mgr.frameSeq
	mgr.mu.Unlock()
	if seqAfterDup != 1 {
		t.Fatalf("expected duplicate screencast frame deduplicated, seq=%d", seqAfterDup)
	}

	// Frozen / paused guards reject frames.
	mgr.mu.Lock()
	mgr.browserFrozen = true
	mgr.mu.Unlock()
	var buf2 bytes.Buffer
	img2 := image.NewRGBA(image.Rect(0, 0, 24, 24))
	_ = jpeg.Encode(&buf2, img2, &jpeg.Options{Quality: 70})
	b64_2 := base64.StdEncoding.EncodeToString(buf2.Bytes())
	mgr.handleScreencastFrame("ext:77", b64_2, 24, 24)
	mgr.mu.Lock()
	seqFrozen := mgr.frameSeq
	mgr.mu.Unlock()
	if seqFrozen != 1 {
		t.Fatalf("expected frozen state to drop screencast frame, seq=%d", seqFrozen)
	}

	// ReloadBrowserExtension dispatches reload_extension over bridge.
	if err := mgr.ReloadBrowserExtension(ctx); err != nil {
		t.Fatalf("ReloadBrowserExtension: %v", err)
	}
	mu.Lock()
	gotMethods := append([]string(nil), methods...)
	mu.Unlock()
	foundReload := false
	for _, m := range gotMethods {
		if m == "reload_extension" {
			foundReload = true
		}
	}
	if !foundReload {
		t.Fatalf("expected reload_extension dispatched, got %v", gotMethods)
	}

	_ = cExt.Close()
	<-done
}

func TestComputeBrowserSnapshotDelta(t *testing.T) {
	url := "https://example.test/docs"
	prev := "Title: Docs\nURL: https://example.test/docs\nViewport: 1280x720\nScroll: top\nInteractive elements:\n  @e1 [link] \"Home\" (10,10)\n  @e2 [button] \"Save\" (20,20)\n\nVisible text excerpt:\nAlpha line\nBeta line\nGamma line\nDelta line\nEpsilon line\nZeta line\n"
	sameElems := "Title: Docs\nURL: https://example.test/docs\nViewport: 1280x720\nScroll: y=200/800 (25%)\nInteractive elements:\n  @e1 [link] \"Home\" (10,10)\n  @e2 [button] \"Save\" (20,20)\n\nVisible text excerpt:\nAlpha line\nBeta line\nGamma line\nDelta line\nEpsilon line\nNew tail line\n"

	delta, ok := computeBrowserSnapshotDelta(url, prev, url, sameElems)
	if !ok {
		t.Fatal("expected delta when URL and elements are unchanged")
	}
	if !strings.Contains(delta, "[DELTA same URL — interactive @eN elements unchanged]") || !strings.Contains(delta, "New tail line") {
		t.Fatalf("unexpected same-elem delta:\n%s", delta)
	}
	if strings.Contains(delta, "Alpha line") {
		t.Fatalf("expected unchanged text lines omitted in delta:\n%s", delta)
	}

	changedElems := "Title: Docs\nURL: https://example.test/docs\nViewport: 1280x720\nScroll: y=200/800 (25%)\nInteractive elements:\n  @e1 [link] \"Home\" (10,10)\n  @e2 [button] \"Saved!\" (20,20)\n\nVisible text excerpt:\nAlpha line\nBeta line\nGamma line\nDelta line\nEpsilon line\nZeta line\n"
	delta2, ok2 := computeBrowserSnapshotDelta(url, prev, url, changedElems)
	if !ok2 || !strings.Contains(delta2, "@e2 [button] \"Saved!\"") || !strings.Contains(delta2, "(page text unchanged)") {
		t.Fatalf("expected full fresh elements block + unchanged text marker, ok=%v:\n%s", ok2, delta2)
	}

	// URL change must always return full snapshot with ok=false.
	full, ok3 := computeBrowserSnapshotDelta(url, prev, "https://example.test/other", changedElems)
	if ok3 || full != changedElems {
		t.Fatalf("expected full snapshot on URL change, ok=%v", ok3)
	}
}

func TestTypeSubmitAndBatchBrowserActions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mcu-batch-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	mgr := NewManager(ManagerOptions{StateDir: dir, Backend: &fakeBackend{ready: true}})
	defer mgr.Close()
	ctx := context.Background()
	en := true
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en})

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	cExt, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer cExt.Close()

	enc := json.NewEncoder(cExt)
	var mu sync.Mutex
	var inserted []string
	var pressedKeys []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(cExt)
		for {
			var req map[string]any
			if err := dec.Decode(&req); err != nil {
				return
			}
			if req["type"] == "pong" {
				continue
			}
			params, _ := req["params"].(map[string]any)
			cdpMethod, _ := params["method"].(string)
			cdpParams, _ := params["params"].(map[string]any)
			switch cdpMethod {
			case "Input.insertText":
				mu.Lock()
				inserted = append(inserted, fmt.Sprint(cdpParams["text"]))
				mu.Unlock()
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{}})
			case "Input.dispatchKeyEvent":
				if cdpParams["type"] == "keyDown" {
					mu.Lock()
					pressedKeys = append(pressedKeys, fmt.Sprint(cdpParams["key"]))
					mu.Unlock()
				}
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{}})
			case "Runtime.evaluate":
				expr, _ := cdpParams["expression"].(string)
				switch {
				case strings.Contains(expr, "deepElementFromPoint"):
					_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"result": map[string]any{"value": map[string]any{"sensitive": false}}}})
				case strings.Contains(expr, "innerWidth") && strings.Contains(expr, "w:"):
					_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"result": map[string]any{"value": map[string]any{"w": 1280, "h": 720}}}})
				case strings.Contains(expr, "textLen"):
					_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"result": map[string]any{"value": map[string]any{"state": "complete", "url": "https://batch.test", "title": "Batch", "textLen": 50}}}})
				case strings.Contains(expr, "matchText") || strings.Contains(expr, "readyWant"):
					_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"result": map[string]any{"value": map[string]any{"ok": true, "url": "https://batch.test", "title": "Batch", "state": "complete"}}}})
				default:
					_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{"result": map[string]any{"value": map[string]any{"title": "Batch", "url": "https://batch.test", "width": 1280, "height": 720, "text": "Search results ready", "elements": []map[string]any{}}}}})
				}
			default:
				_ = enc.Encode(map[string]any{"id": req["id"], "result": map[string]any{}})
			}
		}
	}()

	_ = enc.Encode(map[string]any{"type": "hello", "version": ExpectedExtensionVersion, "brand": "chrome"})
	_ = enc.Encode(map[string]any{
		"type": "tabs_snapshot",
		"tabs": []map[string]any{
			{"tab_id": 88, "title": "Batch", "url": "https://batch.test", "shared": true, "attached": true, "active": true},
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(ctx).Tabs) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Happy path batch: type with submit=true + key + wait, returning 1 final snapshot.
	res, err := mgr.BatchBrowserActions(ctx, "agent", "ext:88", []BrowserBatchStep{
		{Action: "type", Text: "modex fast", Submit: true},
		{Action: "key", Keys: "Escape"},
		{Action: "wait", ReadyState: "complete", TimeoutMs: 500},
	}, true)
	if err != nil {
		t.Fatalf("BatchBrowserActions: %v", err)
	}
	if res.CompletedSteps != 3 || res.FailedStep != 0 || !strings.Contains(res.Snapshot, "Search results ready") {
		t.Fatalf("unexpected batch result: %+v", res)
	}
	mu.Lock()
	gotIns := append([]string(nil), inserted...)
	gotKeys := append([]string(nil), pressedKeys...)
	mu.Unlock()
	if len(gotIns) != 1 || gotIns[0] != "modex fast" {
		t.Fatalf("expected inserted text 'modex fast', got %v", gotIns)
	}
	if len(gotKeys) < 2 || gotKeys[0] != "Enter" || gotKeys[1] != "Escape" {
		t.Fatalf("expected Enter then Escape keys, got %v", gotKeys)
	}

	// Unsupported step aborts cleanly with FailedStep=2 and CompletedSteps=1.
	badRes, err := mgr.BatchBrowserActions(ctx, "agent", "ext:88", []BrowserBatchStep{
		{Action: "key", Keys: "Tab"},
		{Action: "bogus"},
		{Action: "key", Keys: "Enter"},
	}, false)
	if err != nil {
		t.Fatalf("BatchBrowserActions bad step returned fatal err: %v", err)
	}
	if badRes.CompletedSteps != 1 || badRes.FailedStep != 2 || badRes.Error == "" {
		t.Fatalf("expected abort at step 2, got %+v", badRes)
	}

	_ = cExt.Close()
	<-done
}

type spaSettleCaller struct {
	mu    sync.Mutex
	calls int
}

func (c *spaSettleCaller) CallCDP(_ context.Context, _, method string, params any) (json.RawMessage, error) {
	if method != "Runtime.evaluate" {
		return json.RawMessage(`{}`), nil
	}
	pm, _ := params.(map[string]any)
	expr, _ := pm["expression"].(string)
	if !strings.Contains(expr, "document.body.innerText") {
		return nil, fmt.Errorf("expected cdpReadPageState to measure innerText, got expression: %s", expr)
	}
	c.mu.Lock()
	c.calls++
	n := c.calls
	c.mu.Unlock()
	if n <= 2 {
		return json.RawMessage(`{"result":{"value":{"state":"complete","url":"https://spa.test/watch","title":"","textLen":0}}}`), nil
	}
	return json.RawMessage(`{"result":{"value":{"state":"complete","url":"https://spa.test/watch","title":"Loaded SPA","textLen":250}}}`), nil
}

func TestSPASettleAndSnapshotFilterScriptText(t *testing.T) {
	js := buildBrowserSnapshotJS(BrowserObserveOptions{})
	if !strings.Contains(js, "const cleanElementText = (el) =>") {
		t.Fatal("expected cleanElementText helper in buildBrowserSnapshotJS")
	}
	if strings.Contains(js, "(node.textContent || '').replace") {
		t.Fatal("expected pieces.length===0 fallback to avoid raw node.textContent")
	}
	if !strings.Contains(js, "typeof node.innerText === 'string' ? node.innerText : ''") {
		t.Fatal("expected pieces.length===0 fallback to use node.innerText")
	}

	caller := &spaSettleCaller{}
	start := time.Now()
	cdpSettleAfterActionWithWake(context.Background(), caller, "ext:1", "https://prev.test/", 900*time.Millisecond, true, nil)
	elapsed := time.Since(start)
	caller.mu.Lock()
	calls := caller.calls
	caller.mu.Unlock()
	if calls < 3 {
		t.Fatalf("expected cdpSettleAfterActionWithWake to keep polling past blank SPA shell, got calls=%d", calls)
	}
	if elapsed < 80*time.Millisecond {
		t.Fatalf("expected settle to wait past blank shell polls, elapsed=%v", elapsed)
	}
}
