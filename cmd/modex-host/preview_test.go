package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/preview"
	"github.com/warmdev/modex/internal/runtime"
)

func TestBridgeDecodeAllowsPreviewCommands(t *testing.T) {
	for _, method := range []string{"preview/list", "preview/register", "preview/unregister"} {
		cmd, err := bridge.DecodeCommand([]byte(`{"id":1,"method":"` + method + `","params":{}}`))
		if err != nil || cmd.Method != method {
			t.Fatalf("DecodeCommand(%q) failed: cmd=%+v err=%v", method, cmd, err)
		}
	}
}

func TestPreviewCommandHandlersWireAndSecurity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<h1>Vibe Studio</h1>"))
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	state := canonicalTestDir(t)
	_ = os.Chmod(state, 0700)
	convs, err := conversation.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	ws := canonicalTestDir(t)
	otherWS := canonicalTestDir(t)
	conv, _ := convs.EnsureForThread("agy:prev-1", "antigravity", ws, "Preview app")

	prevReg := preview.NewMemoryRegistry()
	exclude := map[int]bool{43210: true}

	// 1. Unknown params, SSRF, reserved ports, and workspace mismatch must be rejected.
	for _, bad := range []bridge.Command{
		{Method: "preview/list", Params: json.RawMessage(`{"bogus":true}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"port":5173,"extra":1}`)},
		{Method: "preview/unregister", Params: json.RawMessage(`{"id":"prev_1","extra":1}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"url":"http://192.168.1.10:3000"}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"url":"https://127.0.0.1:3000"}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"port":43210}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"port":9222}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"port":49374}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"port":70000}`)},
		{Method: "preview/list", Params: mustJSON(map[string]any{"thread_id": "agy:prev-1", "workspace": otherWS})},
		{Method: "preview/unregister", Params: json.RawMessage(`{}`)},
	} {
		if _, err := handlePreviewCommandModeWithOrchestrator(context.Background(), ws, convs, prevReg, exclude, nil, bad, true); err == nil {
			t.Fatalf("expected error for invalid command %s %s", bad.Method, bad.Params)
		}
	}

	// 2. Register live local HTTP server using neutral conv_* thread_id.
	regRes, err := handlePreviewCommandModeWithOrchestrator(context.Background(), ws, convs, prevReg, exclude, nil, bridge.Command{
		Method: "preview/register",
		Params: mustJSON(map[string]any{
			"port":      port,
			"label":     "Local Demo",
			"thread_id": conv.ID,
			"workspace": ws,
		}),
	}, true)
	if err != nil {
		t.Fatalf("preview/register failed: %v", err)
	}
	regMap := regRes.(map[string]any)
	target := regMap["target"].(preview.Target)
	if !target.Listening || target.Port != port || target.Host != "127.0.0.1" || target.Label != "Local Demo" || target.ConversationID != conv.ID {
		t.Fatalf("unexpected registered target: %+v", target)
	}

	// 3. preview/list returns registered target with listening=true and no duplicates for same port.
	listRes, err := handlePreviewCommandModeWithOrchestrator(context.Background(), ws, convs, prevReg, exclude, nil, bridge.Command{
		Method: "preview/list",
		Params: mustJSON(map[string]any{"workspace": ws, "thread_id": conv.ID}),
	}, true)
	if err != nil {
		t.Fatalf("preview/list failed: %v", err)
	}
	targets := listRes.(map[string]any)["targets"].([]preview.Target)
	countPort := 0
	for _, item := range targets {
		if item.Port == port {
			countPort++
			if item.ID != target.ID || !item.Listening {
				t.Fatalf("expected deduplicated registered target %q listening=true, got %+v", target.ID, item)
			}
		}
	}
	if countPort != 1 {
		t.Fatalf("expected port %d once in preview/list, got %d (%+v)", port, countPort, targets)
	}
	if len(targets) > preview.MaxTargets {
		t.Fatalf("expected <= MaxTargets (%d), got %d", preview.MaxTargets, len(targets))
	}

	// 4. preview/unregister removes the registered target.
	unregRes, err := handlePreviewCommandModeWithOrchestrator(context.Background(), ws, convs, prevReg, exclude, nil, bridge.Command{
		Method: "preview/unregister",
		Params: mustJSON(map[string]any{"id": target.ID}),
	}, true)
	if err != nil || unregRes.(map[string]any)["removed"] != true {
		t.Fatalf("preview/unregister failed: res=%+v err=%v", unregRes, err)
	}
	unregAgain, err := handlePreviewCommandModeWithOrchestrator(context.Background(), ws, convs, prevReg, exclude, nil, bridge.Command{
		Method: "preview/unregister",
		Params: mustJSON(map[string]any{"id": target.ID}),
	}, true)
	if err != nil || unregAgain.(map[string]any)["removed"] != false {
		t.Fatalf("expected second unregister removed=false, got res=%+v err=%v", unregAgain, err)
	}
}

func TestSupervisorExcludedPortsAndMaxTargetsCap(t *testing.T) {
	t.Setenv("MODEX_SUPERVISOR_PORT", "44556")
	base := supervisorExcludedPorts()
	merged := mergeExcludedPorts(base, func() []int { return []int{49123} })
	if !merged[44556] || !merged[49123] {
		t.Fatalf("expected supervisor and dynamic opencode ports excluded, got %+v", merged)
	}

	// Fill registry to MaxTargets and verify preview/list never exceeds MaxTargets.
	reg := preview.NewMemoryRegistry()
	ws := canonicalTestDir(t)
	for i := 0; i < preview.MaxTargets; i++ {
		if _, err := reg.RegisterEndpoint(
			context.Background(),
			ws,
			"",
			"http://127.0.0.1:"+strconv.Itoa(12000+i),
			0,
			"",
			nil,
		); err != nil {
			t.Fatalf("register %d: %v", i, err)
		}
	}
	res, err := handlePreviewCommandModeWithOrchestrator(context.Background(), ws, nil, reg, nil, nil, bridge.Command{
		Method: "preview/list",
		Params: mustJSON(map[string]any{"workspace": ws}),
	}, false)
	if err != nil {
		t.Fatalf("preview/list saturated: %v", err)
	}
	targets := res.(map[string]any)["targets"].([]preview.Target)
	if len(targets) != preview.MaxTargets {
		t.Fatalf("expected exact MaxTargets=%d, got %d", preview.MaxTargets, len(targets))
	}
}

func TestPreviewWireRoundTripThroughServeCommandsAndBackgroundSlot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	state := canonicalTestDir(t)
	_ = os.Chmod(state, 0700)
	ws := canonicalTestDir(t)
	convs, err := conversation.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	reg := runtime.NewRegistry()
	codex := func(_ context.Context, _ string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}
	reg.Register(newCodexAdapterWithHooks(ws, codex, nil))
	previewReg := preview.NewMemoryRegistry()
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(ws, reg, codex, convs, nil, nil, nil, nil, previewReg, nil, nil)
	prep := prepareRegistryBackgroundWithAccountsOrchestrator(reg, ws, convs, nil, previewReg, nil, nil)

	in := strings.NewReader(
		string(mustJSON(map[string]any{"id": 1, "method": "preview/register", "params": map[string]any{"port": port, "workspace": ws, "label": "WireApp"}})) + "\n" +
			string(mustJSON(map[string]any{"id": 2, "method": "preview/list", "params": map[string]any{"workspace": ws}})) + "\n",
	)
	var out bytes.Buffer
	if err := bridge.ServeCommandsWithBackgroundSlots(context.Background(), in, &out, handler, prep); err != nil {
		t.Fatalf("ServeCommandsWithBackgroundSlots failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 wire frames, got %d: %s", len(lines), out.String())
	}
	joined := out.String()
	if !strings.Contains(joined, `"WireApp"`) || !strings.Contains(joined, `"targets"`) {
		t.Fatalf("unexpected wire responses:\n%s", joined)
	}
}
