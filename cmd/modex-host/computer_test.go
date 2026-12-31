package main

import (
	"bufio"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"net"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/computeruse"
)

type hostFakeBackend struct{ ready bool }

func (b hostFakeBackend) Diagnose(_ context.Context) computeruse.Diagnostics {
	return computeruse.Diagnostics{OS: "linux", Ready: b.ready}
}
func (hostFakeBackend) CleanupStale(_ string) {}
func (hostFakeBackend) StartVirtual(_ context.Context, opts computeruse.VirtualStartOptions) (computeruse.VirtualHandle, error) {
	return &hostFakeHandle{w: opts.Width, h: opts.Height, alive: true}, nil
}

type hostFakeHandle struct {
	w, h  int
	alive bool
	clip  string
}

func (h *hostFakeHandle) Display() string       { return ":101" }
func (h *hostFakeHandle) Width() int            { return h.w }
func (h *hostFakeHandle) Height() int           { return h.h }
func (h *hostFakeHandle) WindowManager() string { return "i3" }
func (h *hostFakeHandle) LaunchApp(_ context.Context, req computeruse.LaunchAppRequest) (computeruse.AppInfo, error) {
	return computeruse.AppInfo{ID: "app-1", Preset: req.Preset, Executable: "xterm", Label: "xterm"}, nil
}
func (h *hostFakeHandle) Click(_ context.Context, _, _ int, _ string, _ int) error { return nil }
func (h *hostFakeHandle) Move(_ context.Context, _, _ int) error                   { return nil }
func (h *hostFakeHandle) Drag(_ context.Context, _, _, _, _ int) error             { return nil }
func (h *hostFakeHandle) Type(_ context.Context, _ string) error                   { return nil }
func (h *hostFakeHandle) Key(_ context.Context, _ string) error                    { return nil }
func (h *hostFakeHandle) Scroll(_ context.Context, _, _, _, _ int) error           { return nil }
func (h *hostFakeHandle) ClipboardGet(_ context.Context) (string, error)           { return h.clip, nil }
func (h *hostFakeHandle) ClipboardSet(_ context.Context, text string) error {
	h.clip = text
	return nil
}
func (h *hostFakeHandle) CaptureImage(_ context.Context) (image.Image, error) {
	img := image.NewRGBA(image.Rect(0, 0, h.w, h.h))
	c := color.RGBA{R: 30, G: 30, B: 46, A: 255}
	for y := 0; y < h.h; y++ {
		for x := 0; x < h.w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img, nil
}
func (h *hostFakeHandle) ListWindows(_ context.Context) ([]computeruse.WindowInfo, error) {
	return nil, nil
}
func (h *hostFakeHandle) AccessibilitySummary(_ context.Context) (string, error) { return "", nil }
func (h *hostFakeHandle) Alive() bool                                            { return h.alive }
func (h *hostFakeHandle) Close() error                                           { h.alive = false; return nil }

func TestComputerUseRPCsAndDrainPolicy(t *testing.T) {
	// Bridge decode accepts all 12 computer/* methods.
	methods := []string{
		"computer/status", "computer/config/set", "computer/session/start",
		"computer/session/stop", "computer/session/launch", "computer/frame",
		"computer/stream/set", "computer/input", "computer/takeover/set",
		"computer/panic_stop", "computer/clipboard/get", "computer/clipboard/set",
		"computer/tabs/list", "computer/browser/start", "computer/browser/stop",
		"computer/browser/open", "computer/browser/select", "computer/browser/navigate",
		"computer/browser/close_tab", "computer/browser/clear_profile", "computer/browser/connect", "computer/browser/pick", "computer/mcp/register", "computer/view/source",
	}
	for i, m := range methods {
		raw := mustJSON(map[string]any{"id": i + 1, "method": m, "params": map[string]any{}})
		if _, err := bridge.DecodeCommand(raw); err != nil {
			t.Fatalf("DecodeCommand(%s): %v", m, err)
		}
		if !bridge.IsComputerMethod(m) {
			t.Fatalf("expected IsComputerMethod(%s)=true", m)
		}
	}

	// Unified multi-agent host advertises computer_use capability.
	caps := readyCapabilitiesWithFeatures("codex", false, false)
	if !slices.Contains(caps, "computer_use") {
		t.Fatalf("expected computer_use in codex capabilities: %v", caps)
	}

	// Drain blocks mutating starts/inputs while allowing stop/panic_stop/status/takeover.
	dc := newDrainController(50*time.Millisecond, nil, nil)
	defer dc.Close()
	dc.SetDraining(true)
	for _, blocked := range []string{"computer/config/set", "computer/session/start", "computer/session/launch", "computer/input", "computer/clipboard/set", "computer/browser/start", "computer/browser/open", "computer/browser/navigate", "computer/browser/clear_profile", "computer/browser/connect", "computer/mcp/register"} {
		if _, err := dc.Admit(blocked, json.RawMessage(`{}`)); err == nil {
			t.Fatalf("expected %s blocked while draining", blocked)
		}
	}
	for _, allowed := range []string{"computer/status", "computer/frame", "computer/stream/set", "computer/session/stop", "computer/panic_stop", "computer/takeover/set", "computer/clipboard/get", "computer/tabs/list", "computer/browser/stop", "computer/browser/select", "computer/browser/close_tab", "computer/browser/pick", "computer/view/source"} {
		rel, err := dc.Admit(allowed, json.RawMessage(`{}`))
		if err != nil {
			t.Fatalf("expected %s allowed while draining: %v", allowed, err)
		}
		rel()
	}

	// End-to-end strict handler validation.
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	dir := t.TempDir()
	mgr := computeruse.NewManager(computeruse.ManagerOptions{
		StateDir: dir,
		Backend:  hostFakeBackend{ready: true},
		MCPCmd:   computerMCPCommand,
		MCPStatusFn: func(cmd *computeruse.MCPCommandInfo) []computeruse.MCPAgentStatus {
			return computerMCPStatus(dir, cmd)
		},
		MCPRegisterFn: func(agent string, enabled bool, cmd *computeruse.MCPCommandInfo) (computeruse.MCPRegisterResult, error) {
			return computerMCPRegister(dir, agent, enabled, cmd)
		},
	})
	defer mgr.Close()
	ctx := context.Background()

	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/status", Params: json.RawMessage(`{"bogus":1}`)}); err == nil {
		t.Fatal("expected strict JSON rejection for unknown param")
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/session/start"}); err == nil {
		t.Fatal("expected disabled error before opt-in")
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/config/set", Params: json.RawMessage(`{"enabled":true}`)}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/session/start"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/session/launch", Params: json.RawMessage(`{"preset":"terminal"}`)}); err != nil {
		t.Fatalf("launch: %v", err)
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/takeover/set", Params: json.RawMessage(`{"active":true,"reason":"login"}`)}); err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/input", Params: json.RawMessage(`{"kind":"click","x":500,"y":500}`)}); err != nil {
		t.Fatalf("input: %v", err)
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/clipboard/set", Params: json.RawMessage(`{"text":"abc"}`)}); err != nil {
		t.Fatalf("clipboard set: %v", err)
	}
	clipRes, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/clipboard/get"})
	if err != nil || clipRes.(map[string]any)["text"] != "abc" {
		t.Fatalf("clipboard get mismatch: %+v err=%v", clipRes, err)
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/browser/connect", Params: json.RawMessage(`{"browser_id":"internal"}`)}); err == nil {
		t.Fatal("expected unsupported browser error for internal")
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/browser/pick", Params: json.RawMessage(`{"x":500}`)}); err == nil {
		t.Fatal("expected missing y validation error for computer/browser/pick")
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/browser/pick", Params: json.RawMessage(`{"x":1001,"y":200}`)}); err == nil {
		t.Fatal("expected out-of-range x validation error for computer/browser/pick")
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/browser/select", Params: json.RawMessage(`{"tab_id":"ext:10","attach":true}`)}); err == nil || !strings.Contains(err.Error(), "browser_extension_offline") {
		t.Fatalf("expected attach=true to dispatch AttachBrowserTab and fail offline, got %v", err)
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/mcp/register", Params: json.RawMessage(`{"agent":"codex","bogus":1}`)}); err == nil {
		t.Fatal("expected strict JSON rejection for unknown mcp register param")
	}
	regRes, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/mcp/register", Params: json.RawMessage(`{"agent":"codex","enabled":true}`)})
	if err != nil {
		t.Fatalf("computer/mcp/register enable: %v", err)
	}
	rr, ok := regRes.(computeruse.MCPRegisterResult)
	if !ok || !rr.OK || len(rr.Changed) != 1 || rr.Changed[0] != "codex" {
		t.Fatalf("unexpected mcp register result: %#v", regRes)
	}
	rmRes, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/mcp/register", Params: json.RawMessage(`{"agent":"codex","enabled":false}`)})
	if err != nil {
		t.Fatalf("computer/mcp/register disable: %v", err)
	}
	if rr2, ok := rmRes.(computeruse.MCPRegisterResult); !ok || !rr2.OK || len(rr2.Changed) != 1 || rr2.Changed[0] != "codex" {
		t.Fatalf("unexpected mcp unregister result: %#v", rmRes)
	}
	if _, err := handleComputerCommand(ctx, mgr, bridge.Command{Method: "computer/panic_stop", Params: json.RawMessage(`{"terminate":true}`)}); err != nil {
		t.Fatalf("panic_stop: %v", err)
	}
}

func TestInjectBrowserTabReferencesStripsUnknownKindAndAppendsContext(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket browser bridge is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "mhost-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	mgr := computeruse.NewManager(computeruse.ManagerOptions{
		StateDir: dir,
		Backend:  hostFakeBackend{ready: true},
	})
	defer mgr.Close()

	sock, err := mgr.StartBrowserBridge()
	if err != nil {
		t.Fatalf("StartBrowserBridge: %v", err)
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer conn.Close()

	enc := json.NewEncoder(conn)
	_ = enc.Encode(map[string]any{
		"type": "tabs_snapshot",
		"tabs": []map[string]any{
			{"tab_id": 7, "title": "Docs", "url": "https://example.com/docs", "shared": true, "attached": true, "active": true},
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.BrowserStatus(context.Background()).Tabs) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	go func() {
		sc := bufio.NewScanner(conn)
		for sc.Scan() {
		}
	}()

	raw := mustJSON(map[string]any{
		"thread_id": "t1",
		"text":      "Check @tab:ext-7-example-com for errors",
		"references": []map[string]any{
			{"kind": "browser_tab", "name": "ext-7-example-com", "path": "tab://ext:7"},
			{"kind": "skill", "name": "my-skill", "path": "/tmp/skill"},
		},
	})
	out := injectBrowserTabReferences(mgr, raw)
	var p struct {
		Text       string           `json:"text"`
		References []map[string]any `json:"references"`
	}
	if err := json.Unmarshal(out, &p); err != nil {
		t.Fatalf("unmarshal injected params: %v", err)
	}
	if len(p.References) != 1 || p.References[0]["kind"] != "skill" {
		t.Fatalf("expected browser_tab stripped and skill retained, got %+v", p.References)
	}
	if !strings.Contains(p.Text, "[Modex Browser Target]") || !strings.Contains(p.Text, "tab_id=ext:7") || !strings.Contains(p.Text, "brand=chrome") {
		t.Fatalf("expected target block with brand injected into text, got %q", p.Text)
	}

	// Chip-only reference (no @tab marker in text) resolves cleanly and strips browser_tab.
	chipOnly := mustJSON(map[string]any{
		"thread_id": "t1",
		"text":      "Check this page for errors",
		"references": []map[string]any{
			{"kind": "browser_tab", "name": "ext-7-example-com", "path": "tab://ext:7"},
		},
	})
	chipOut := injectBrowserTabReferences(mgr, chipOnly)
	var cp struct {
		Text       string           `json:"text"`
		References []map[string]any `json:"references"`
	}
	if err := json.Unmarshal(chipOut, &cp); err != nil {
		t.Fatalf("unmarshal chip-only params: %v", err)
	}
	if len(cp.References) != 0 {
		t.Fatalf("expected browser_tab stripped completely, got %+v", cp.References)
	}
	if !strings.HasPrefix(cp.Text, "Check this page for errors\n\n[Modex Browser Target]\n") || !strings.Contains(cp.Text, "tab_id=ext:7") || !strings.Contains(cp.Text, "brand=chrome") {
		t.Fatalf("unexpected chip-only target injection: %q", cp.Text)
	}
}

func TestTurnBrowserTrackerConcurrentIsolation(t *testing.T) {
	tr := newTurnBrowserTracker()
	tr.MarkTurnStarted("claude-1", false)
	tr.MarkTurnStarted("agy-1", false)
	if !payloadUsesComputerTools(mustJSON(map[string]any{"item": map[string]any{"tool": "mcp__modex-computer__browser_click"}})) {
		t.Fatal("expected payloadUsesComputerTools to detect modex-computer tool")
	}
	tr.MarkThreadUsedBrowser("claude-1")

	// Antigravity finishing while Claude drives browser must NOT release Chrome.
	if tr.MarkTurnEnded("agy-1") {
		t.Fatal("unrelated Antigravity turn ending must not release Claude's browser control")
	}
	// Start another non-browser turn, then finish Claude: Claude MUST release immediately.
	tr.MarkTurnStarted("agy-2", false)
	if !tr.MarkTurnEnded("claude-1") {
		t.Fatal("Claude browser turn ending must immediately release browser control even while agy-2 runs")
	}
	if got := extractTurnThreadID(mustJSON(map[string]any{"threadId": "t-camel"})); got != "t-camel" {
		t.Fatalf("extractTurnThreadID camel mismatch: %q", got)
	}
	if got := extractTurnThreadID(mustJSON(map[string]any{"session_id": "s-snake"})); got != "s-snake" {
		t.Fatalf("extractTurnThreadID session_id mismatch: %q", got)
	}
}

func TestTurnBrowserTrackerIgnoresProseAndPrunesStaleEntries(t *testing.T) {
	// Prose mentioning browser_tabs or modex-computer must NOT poison browser tracking.
	if itemEventUsesComputerTools(mustJSON(map[string]any{
		"threadId": "agy-1",
		"item":     map[string]any{"type": "agentMessage", "text": "Checking browser_tabs and modex-computer"},
	})) {
		t.Fatal("agentMessage prose must not trigger computer-use tracking")
	}
	if itemEventUsesComputerTools(mustJSON(map[string]any{
		"threadId": "agy-1",
		"item":     map[string]any{"type": "userMessage", "text": "Why did browser_click fail?"},
	})) {
		t.Fatal("userMessage prose must not trigger computer-use tracking")
	}
	if itemEventUsesComputerTools(mustJSON(map[string]any{
		"threadId": "agy-1",
		"item":     map[string]any{"type": "reasoning", "text": "Let me think about browser_observe"},
	})) {
		t.Fatal("reasoning prose must not trigger computer-use tracking")
	}
	if !itemEventUsesComputerTools(mustJSON(map[string]any{
		"threadId": "cc-1",
		"item":     map[string]any{"type": "commandExecution", "command": "mcp__modex-computer__browser_open"},
	})) {
		t.Fatal("commandExecution running browser_open must trigger computer-use tracking")
	}
	if promptRequestsBrowserControl(mustJSON(map[string]any{"text": "Why is browser_tabs showing shared=true?"})) {
		t.Fatal("plain user prose mentioning browser_tabs must not trigger browser control")
	}
	if !promptRequestsBrowserControl(mustJSON(map[string]any{"text": "Open @tab:ext-116862-youtube-com"})) {
		t.Fatal("@tab mention must trigger browser control")
	}
	if !promptRequestsBrowserControl(mustJSON(map[string]any{"text": "Hi\n\n[Modex Browser Target]\n- tab_id=ext:1"})) {
		t.Fatal("[Modex Browser Target] block must trigger browser control")
	}

	now := time.Unix(1000, 0)
	busy := map[string]bool{}
	tr := newTurnBrowserTrackerWithLiveness(
		func(id string) bool { return busy[id] },
		func() int { return len(busy) },
	)
	tr.nowFn = func() time.Time { return now }

	// Late item/completed on an already-idle thread must NOT resurrect it into browserThreads/activeThreads.
	tr.MarkThreadUsedBrowser("ghost-idle")
	if len(tr.activeThreads) != 0 || len(tr.browserThreads) != 0 {
		t.Fatalf("late item on idle thread poisoned tracker: active=%v browser=%v", tr.activeThreads, tr.browserThreads)
	}

	// MarkTurnFailed cleans up a failed turn/start.
	tr.MarkTurnStarted("failed-start", true)
	tr.MarkTurnFailed("failed-start")
	if len(tr.activeThreads) != 0 || len(tr.browserThreads) != 0 {
		t.Fatalf("MarkTurnFailed did not clean up entry: active=%v browser=%v", tr.activeThreads, tr.browserThreads)
	}

	// A stale thread older than 2s that is no longer busy must be pruned on MarkTurnEnded.
	tr.MarkTurnStarted("stale-ghost", true)
	now = now.Add(3 * time.Second)
	busy["cc-live"] = true
	tr.MarkTurnStarted("cc-live", true)
	delete(busy, "cc-live")
	if !tr.MarkTurnEnded("cc-live") {
		t.Fatal("expected stale non-busy thread to be pruned so cc-live end releases Chrome")
	}

	// A concurrently running busy thread started with browser must still prevent release.
	busy["cc-a"] = true
	busy["cc-b"] = true
	tr.MarkTurnStarted("cc-a", true)
	tr.MarkTurnStarted("cc-b", true)
	delete(busy, "cc-a")
	if tr.MarkTurnEnded("cc-a") {
		t.Fatal("active busy browser thread cc-b must keep Chrome attached")
	}
	delete(busy, "cc-b")
	if !tr.MarkTurnEnded("cc-b") {
		t.Fatal("last browser thread ending must release Chrome")
	}
}

func TestComputerReloadExtensionRPCOfflineAndStrict(t *testing.T) {
	mgr := computeruse.NewManager(computeruse.ManagerOptions{StateDir: t.TempDir()})
	defer mgr.Close()

	// Strict JSON rejects unexpected params.
	if _, err := handleComputerCommand(context.Background(), mgr, bridge.Command{
		ID:     1,
		Method: "computer/browser/reload_extension",
		Params: json.RawMessage(`{"bogus":true}`),
	}); err == nil {
		t.Fatal("expected strict JSON rejection for unknown field")
	}

	// Valid call routes cleanly to ReloadBrowserExtension and surfaces offline error.
	_, err := handleComputerCommand(context.Background(), mgr, bridge.Command{
		ID:     2,
		Method: "computer/browser/reload_extension",
		Params: json.RawMessage(`{}`),
	})
	if err == nil || !strings.Contains(err.Error(), "browser_extension_offline") {
		t.Fatalf("expected browser_extension_offline error, got %v", err)
	}
}
