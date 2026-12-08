package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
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
	convs.EnsureForThread("agy:prev-1", "antigravity", ws, "Preview app")

	prevReg := preview.NewMemoryRegistry()
	exclude := map[int]bool{43210: true}

	// 1. Unknown params and SSRF/non-loopback URLs must be rejected.
	for _, bad := range []bridge.Command{
		{Method: "preview/list", Params: json.RawMessage(`{"bogus":true}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"url":"http://192.168.1.10:3000"}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"url":"https://127.0.0.1:3000"}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"port":43210}`)},
		{Method: "preview/register", Params: json.RawMessage(`{"port":70000}`)},
		{Method: "preview/unregister", Params: json.RawMessage(`{}`)},
	} {
		if _, err := handlePreviewCommand(context.Background(), ws, convs, prevReg, exclude, bad); err == nil {
			t.Fatalf("expected error for invalid command %s %s", bad.Method, bad.Params)
		}
	}

	// 2. Register live local HTTP server by port and verify listening=true.
	regRes, err := handlePreviewCommand(context.Background(), ws, convs, prevReg, exclude, bridge.Command{
		Method: "preview/register",
		Params: mustJSON(map[string]any{
			"port":      port,
			"label":     "Local Demo",
			"thread_id": "agy:prev-1",
			"workspace": ws,
		}),
	})
	if err != nil {
		t.Fatalf("preview/register failed: %v", err)
	}
	regMap := regRes.(map[string]any)
	target := regMap["target"].(preview.Target)
	if !target.Listening || target.Port != port || target.Host != "127.0.0.1" || target.Label != "Local Demo" {
		t.Fatalf("unexpected registered target: %+v", target)
	}

	// 3. preview/list returns registered target cleanly with listening=true and no duplicates for same port.
	listRes, err := handlePreviewCommand(context.Background(), ws, convs, prevReg, exclude, bridge.Command{
		Method: "preview/list",
		Params: mustJSON(map[string]any{"workspace": ws, "thread_id": "agy:prev-1"}),
	})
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

	// 4. preview/unregister removes the registered target.
	unregRes, err := handlePreviewCommand(context.Background(), ws, convs, prevReg, exclude, bridge.Command{
		Method: "preview/unregister",
		Params: mustJSON(map[string]any{"id": target.ID}),
	})
	if err != nil || unregRes.(map[string]any)["removed"] != true {
		t.Fatalf("preview/unregister failed: res=%+v err=%v", unregRes, err)
	}
	unregAgain, err := handlePreviewCommand(context.Background(), ws, convs, prevReg, exclude, bridge.Command{
		Method: "preview/unregister",
		Params: mustJSON(map[string]any{"id": target.ID}),
	})
	if err != nil || unregAgain.(map[string]any)["removed"] != false {
		t.Fatalf("expected second unregister removed=false, got res=%+v err=%v", unregAgain, err)
	}
}

func TestPreviewWireRoundTripThroughServeCommands(t *testing.T) {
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
	reg.Register(newCodexAdapter(ws, codex))
	handler := runtimeRegistryHandlerWithProjects(ws, reg, codex, convs, nil, nil, nil, nil)

	in := strings.NewReader(
		string(mustJSON(map[string]any{"id": 1, "method": "preview/register", "params": map[string]any{"port": port, "workspace": ws, "label": "WireApp"}})) + "\n" +
			string(mustJSON(map[string]any{"id": 2, "method": "preview/list", "params": map[string]any{"workspace": ws}})) + "\n",
	)
	var out bytes.Buffer
	if err := bridge.ServeCommands(context.Background(), in, &out, handler); err != nil {
		t.Fatalf("ServeCommands failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 wire frames, got %d: %s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"WireApp"`) || !strings.Contains(lines[1], `"targets"`) {
		t.Fatalf("unexpected wire responses:\n%s\n%s", lines[0], lines[1])
	}
}
