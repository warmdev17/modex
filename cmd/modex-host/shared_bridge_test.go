package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/diagnostic"
)

func TestNativeReplyReportsSafeResumeFailure(t *testing.T) {
	for _, tc := range []struct {
		name, message, category, advice string
	}{
		{"writer", "thread already has an active writer; secret-key", "active_writer", "Close"},
		{"auth", "authentication failed; secret-key", "unauthorized", "authentication"},
		{"provider", "model provider unavailable; secret-key", "model_provider_mismatch", "provider"},
		{"unknown", "secret-key", "request_rejected", "refresh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream, _ := json.Marshal(map[string]any{"code": -32600, "message": tc.message})
			client := &nativeClient{out: make(chan []byte, 1)}
			client.reply(json.RawMessage(`42`), nil, fmt.Errorf("resume: %w", diagnostic.NewRPCError(upstream)))
			raw := <-client.out
			var reply struct {
				ID    int `json:"id"`
				Error struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
					Data    struct {
						Category string `json:"category"`
					} `json:"data"`
				} `json:"error"`
			}
			if json.Unmarshal(raw, &reply) != nil || reply.ID != 42 || reply.Error.Code != -32000 || reply.Error.Data.Category != tc.category || !strings.Contains(reply.Error.Message, tc.advice) || strings.Contains(string(raw), "secret-key") {
				t.Fatalf("unsafe or unhelpful reply: %s", raw)
			}
		})
	}
	client := &nativeClient{out: make(chan []byte, 1)}
	client.reply(json.RawMessage(`43`), nil, errors.New("secret-key"))
	if raw := <-client.out; strings.Contains(string(raw), "secret-key") {
		t.Fatalf("raw error leaked: %s", raw)
	}
}

func TestSharedCodexChild(t *testing.T) {
	if os.Getenv("MODEX_SHARED_CHILD") != "1" {
		return
	}
	d, e := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var r struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
	}
	resumeCount := 0
	for d.Decode(&r) == nil {
		if r.Method == "initialized" {
			continue
		}
		if r.Method == "thread/unsubscribe" {
			os.Exit(3)
		}
		if r.Method == "turn/start" && os.Getenv("MODEX_REJECT_TURN") == "1" {
			_ = e.Encode(map[string]any{"id": r.ID, "error": map[string]any{"code": -32600, "message": "rejected"}})
			continue
		}
		if os.Getenv("MODEX_SHARED_INTERRUPT") == "1" {
			if r.Method == "turn/start" {
				_ = e.Encode(map[string]any{"id": r.ID, "result": map[string]any{"turn": map[string]string{"id": "turn", "status": "inProgress"}}})
				_ = e.Encode(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "shared", "turn": map[string]string{"id": "turn", "status": "inProgress"}}})
				continue
			}
			if r.Method == "turn/interrupt" {
				_ = e.Encode(map[string]any{"id": r.ID, "result": map[string]any{}})
				_ = e.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "shared", "turn": map[string]string{"id": "turn", "status": "interrupted"}}})
				_ = e.Encode(map[string]any{"method": "thread/status/changed", "params": map[string]any{"threadId": "shared", "status": map[string]string{"type": "idle"}}})
				continue
			}
		}
		if r.Method == "turn/start" {
			_ = e.Encode(map[string]any{"id": r.ID, "result": map[string]any{"turn": map[string]string{"id": "turn"}}})
			_ = e.Encode(map[string]any{"id": 77, "method": "item/commandExecution/requestApproval", "params": map[string]any{"threadId": "shared", "turnId": "turn", "itemId": "shell", "command": "echo shared"}})
			var answer struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if d.Decode(&answer) != nil || answer.ID != 77 {
				os.Exit(2)
			}
			if os.Getenv("MODEX_SHARED_ERROR") == "1" {
				if string(answer.Error) != `{"code":-32601,"message":"unsupported"}` {
					os.Exit(2)
				}
			} else if string(answer.Result) != `{"decision":"accept"}` {
				os.Exit(2)
			}
			_ = e.Encode(map[string]any{"method": "item/agentMessage/delta", "params": map[string]string{"threadId": "shared", "delta": "still running"}})
			_ = e.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "shared", "turn": map[string]string{"id": "turn", "status": "completed"}}})
			continue
		}
		var result any = map[string]any{}
		if r.Method == "initialize" {
			result = map[string]string{"userAgent": "shared-test", "platformFamily": "unix", "platformOs": "linux"}
		}
		if r.Method == "thread/resume" && os.Getenv("MODEX_LEGACY_RESUME") == "1" {
			resumeCount++
			if resumeCount == 1 {
				_ = e.Encode(map[string]any{"id": r.ID, "error": map[string]any{"code": -32600, "message": "list_turns is not supported"}})
				continue
			}
		}
		if r.Method == "thread/resume" {
			result = map[string]any{"thread": map[string]any{"id": "shared", "cwd": "/work", "status": map[string]string{"type": "idle"}}}
		}
		if r.Method == "config/read" {
			result = map[string]any{"config": map[string]string{"model": "fixture", "model_provider": "fixture"}}
		}
		_ = e.Encode(map[string]any{"id": r.ID, "result": result})
	}
	os.Exit(0)
}

func TestMobileAttachmentSnapshotsOnlyPendingReviewableDecisions(t *testing.T) {
	var events []struct {
		Method string
		Params json.RawMessage
	}
	s := &sharedBackend{pending: map[string]bridge.Decision{
		"77": {ID: "approval", Method: "item/commandExecution/requestApproval", ThreadID: "shared", TurnID: "turn", ItemID: "shell", Context: map[string]json.RawMessage{"command": json.RawMessage(`"echo shared"`)}},
		"78": {ID: "question", Method: "item/tool/requestUserInput", ThreadID: "shared", TurnID: "turn", ItemID: "question", Context: map[string]json.RawMessage{"questions": json.RawMessage(`[{"id":"choice","question":"Choose","options":[{"label":"Yes"}]}]`)}},
		"79": {Method: "unsupported/native-only"},
	}}
	emit := func(method string, params json.RawMessage) {
		events = append(events, struct {
			Method string
			Params json.RawMessage
		}{method, append(json.RawMessage(nil), params...)})
	}
	if _, err := s.call(context.Background(), "client/attached", map[string]any{"attached": true}, emit); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].Method != "decision/reset" {
		t.Fatalf("expected authoritative pending snapshot, got %d events", len(events))
	}
	seen := map[string]bool{}
	for _, event := range events[1:] {
		var d bridge.Decision
		if event.Method != "decision/required" || json.Unmarshal(event.Params, &d) != nil || d.ID == "" || d.Context == nil {
			t.Fatal("snapshot lost review context or included an unsupported request")
		}
		seen[d.ID] = true
	}
	if !seen["approval"] || !seen["question"] {
		t.Fatal("missing approval or question")
	}
	delete(s.pending, "77")
	delete(s.pending, "78")
	_, _ = s.call(context.Background(), "client/attached", map[string]any{"attached": false}, emit)
	if len(events) != 3 {
		t.Fatal("detach must not emit a snapshot")
	}
	_, _ = s.call(context.Background(), "client/attached", map[string]any{"attached": true}, emit)
	if len(events) != 4 || events[3].Method != "decision/reset" {
		t.Fatal("empty snapshot must clear decisions resolved while disconnected")
	}
}

func TestSharedBackendDisconnectDoesNotInterruptApprovalOrTurn(t *testing.T) {
	testSharedBackendDisconnect(t, false)
}
func TestSharedBackendNativeErrorResolvesPendingApproval(t *testing.T) {
	testSharedBackendDisconnect(t, true)
}
func testSharedBackendDisconnect(t *testing.T, nativeError bool) {
	if nativeError {
		t.Setenv("MODEX_SHARED_ERROR", "1")
	}
	t.Setenv("MODEX_SHARED_CHILD", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	p, err := bridge.StartProcess(ctx, os.Args[0], []string{"-test.run=^TestSharedCodexChild$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	events := make(chan string, 16)
	s, err := newSharedBackendWithCoordinator(ctx, p, func(method string, _ json.RawMessage) { events <- method }, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s)
	defer server.Close()
	connect := func() *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws"+server.URL[4:], nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	read := func(c *websocket.Conn, id int) map[string]json.RawMessage {
		for {
			var r map[string]json.RawMessage
			if err := wsjson.Read(ctx, c, &r); err != nil {
				t.Fatal(err)
			}
			var got int
			if json.Unmarshal(r["id"], &got) == nil && got == id && r["method"] == nil {
				return r
			}
		}
	}
	request := func(c *websocket.Conn, id int, method string, params any) map[string]json.RawMessage {
		if err := wsjson.Write(ctx, c, map[string]any{"id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		return read(c, id)
	}
	a, b := connect(), connect()
	if r := request(a, 1, "config/read", nil); r["error"] == nil {
		t.Fatal("uninitialized client accepted")
	}
	for _, c := range []*websocket.Conn{a, b} {
		if r := request(c, 2, "initialize", map[string]any{}); r["error"] != nil {
			t.Fatalf("initialize: %s", r)
		}
		if r := request(c, 3, "thread/resume", map[string]string{"threadId": "shared"}); r["error"] != nil {
			t.Fatalf("resume: %s", r)
		}
	}
	if r := request(a, 5, "thread/unsubscribe", map[string]string{"threadId": "shared"}); r["error"] != nil {
		t.Fatalf("unsubscribe: %s", r)
	}
	if r := request(a, 6, "thread/resume", map[string]string{"threadId": "shared"}); r["error"] != nil {
		t.Fatalf("unsubscribe unloaded shared thread: %s", r)
	}
	if r := request(a, 4, "turn/start", map[string]string{"threadId": "shared"}); r["error"] != nil {
		t.Fatalf("turn: %s", r)
	}
	a.CloseNow()
	for {
		var r struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := wsjson.Read(ctx, b, &r); err != nil {
			t.Fatal(err)
		}
		if r.Method == "item/commandExecution/requestApproval" {
			response := map[string]any{"id": r.ID, "result": map[string]string{"decision": "accept"}}
			if nativeError {
				response = map[string]any{"id": r.ID, "error": map[string]any{"code": -32601, "message": "unsupported"}}
			}
			if err := wsjson.Write(ctx, b, response); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	for {
		select {
		case method := <-events:
			if method == "turn/completed" {
				if len(s.decisions.List()) != 0 {
					t.Fatal("answered decision remains pending")
				}
				if _, err := s.call(ctx, "config/read", nil, nil); err != nil {
					t.Fatalf("backend died: %v", err)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("turn stopped after CLI disconnected")
		}
	}
}

func TestNativeInterruptReachesMobileWithoutSelectingThread(t *testing.T) {
	t.Setenv("MODEX_SHARED_CHILD", "1")
	t.Setenv("MODEX_SHARED_INTERRUPT", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	p, err := bridge.StartProcess(ctx, os.Args[0], []string{"-test.run=^TestSharedCodexChild$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	mobile := make(chan []byte, 16)
	s, err := newSharedBackendWithCoordinator(ctx, p, func(method string, params json.RawMessage) {
		raw, err := bridge.EncodeEvent(method, params)
		if err != nil {
			t.Errorf("encode: %v", err)
			return
		}
		mobile <- raw
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s)
	defer server.Close()
	c, _, err := websocket.Dial(ctx, "ws"+server.URL[4:], nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	nativeCompleted := false
	request := func(id int, method string) {
		t.Helper()
		if err := wsjson.Write(ctx, c, map[string]any{"id": id, "method": method, "params": map[string]any{"threadId": "shared", "turnId": "turn"}}); err != nil {
			t.Fatal(err)
		}
		for {
			var reply map[string]json.RawMessage
			if err := wsjson.Read(ctx, c, &reply); err != nil {
				t.Fatal(err)
			}
			if string(reply["method"]) == `"turn/completed"` {
				var completion struct {
					Thread string `json:"threadId"`
					Turn   struct {
						Status string `json:"status"`
					} `json:"turn"`
				}
				_ = json.Unmarshal(reply["params"], &completion)
				if completion.Thread != "shared" || completion.Turn.Status != "interrupted" {
					t.Fatal("native outcome changed")
				}
				nativeCompleted = true
			}
			if string(reply["id"]) == fmt.Sprint(id) && reply["method"] == nil {
				if reply["error"] != nil {
					t.Fatalf("RPC error: %s", reply["error"])
				}
				break
			}
		}
	}
	request(1, "initialize")
	request(2, "thread/resume")
	request(3, "turn/start")
	request(4, "turn/interrupt")
	completed := false
	for !completed {
		select {
		case raw := <-mobile:
			var event struct {
				Method string `json:"event"`
				Params struct {
					Thread string `json:"threadId"`
					Turn   struct {
						ID     string `json:"id"`
						Status string `json:"status"`
					} `json:"turn"`
				} `json:"params"`
			}
			if json.Unmarshal(raw, &event) != nil {
				t.Fatal("bad event")
			}
			if event.Method == "turn/completed" {
				if event.Params.Thread != "shared" || event.Params.Turn.ID != "turn" || event.Params.Turn.Status != "interrupted" {
					t.Fatalf("wrong outcome: %s", raw)
				}
				completed = true
			}
		case <-ctx.Done():
			t.Fatal("native interruption did not reach mobile")
		}
	}
	// The native subscriber receives the original documented completion too.
	if nativeCompleted {
		return
	}
	for {
		var event struct {
			Method string `json:"method"`
			Params struct {
				Thread string `json:"threadId"`
				Turn   struct {
					Status string `json:"status"`
				} `json:"turn"`
			} `json:"params"`
		}
		if err := wsjson.Read(ctx, c, &event); err != nil {
			t.Fatal(err)
		}
		if event.Method == "turn/completed" {
			if event.Params.Thread != "shared" || event.Params.Turn.Status != "interrupted" {
				t.Fatal("native completion changed")
			}
			return
		}
	}
}

func TestSharedStatusRequiresLoadedSession(t *testing.T) {
	s := &sharedBackend{pending: map[string]bridge.Decision{}, sessions: map[string]*sharedSession{}}
	_, err := s.call(context.Background(), "modex/thread/status", map[string]any{"threadId": "t"}, nil)
	if !errors.Is(err, bridge.ErrSessionNotOwned) {
		t.Fatalf("missing owner: %v", err)
	}
	s.sessions["t"] = &sharedSession{busy: true, settings: map[string]json.RawMessage{"thread": json.RawMessage(`{"id":"t"}`)}}
	_, err = s.call(context.Background(), "modex/thread/mode", map[string]any{"threadId": "t"}, nil)
	if !errors.Is(err, bridge.ErrSessionBusy) {
		t.Fatalf("busy mutation: %v", err)
	}
	s.sessions["t"].busy = false
	s.pending["d"] = bridge.Decision{ThreadID: "t"}
	if _, err := s.call(context.Background(), "modex/thread/mode", map[string]any{"threadId": "t"}, nil); !errors.Is(err, bridge.ErrSessionBusy) {
		t.Fatalf("pending mutation: %v", err)
	}
	updateSharedSettings(s.sessions["t"], json.RawMessage(`{"threadSettings":{"model":"m","collaborationMode":{"mode":"plan","settings":{"developer_instructions":"SECRET"}},"approvalPolicy":"never","sandboxPolicy":{"type":"readOnly","secret":"SECRET"}}}`))
	raw, err := s.call(context.Background(), "modex/thread/status", map[string]any{"threadId": "t"}, nil)
	if err != nil || !strings.Contains(string(raw), `"token_usage":null`) || strings.Contains(string(raw), "SECRET") || !strings.Contains(string(raw), `"collaboration_mode":"plan"`) {
		t.Fatalf("status: %s %v", raw, err)
	}
}

func TestIsolatedSharedModeAndStatus(t *testing.T) {
	binary := os.Getenv("MODEX_ISOLATED_CODEX")
	if binary == "" {
		t.Skip("isolated native probe not requested")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	env := append(os.Environ(), "CODEX_HOME="+root, "HOME="+root)
	p, err := bridge.StartProcess(ctx, binary, []string{"app-server"}, root, env)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s, err := newSharedBackendWithCoordinator(ctx, p, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.call(ctx, "thread/start", map[string]any{"cwd": root, "model": "fixture-model", "approvalPolicy": "never", "sandbox": "read-only"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(result, &started) != nil || started.Thread.ID == "" {
		t.Fatal("missing thread")
	}
	id := started.Thread.ID
	if _, err = s.call(ctx, "thread/inject_items", map[string]any{"threadId": id, "items": []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": "fixture"}}}}}, nil); err != nil {
		t.Fatal(err)
	}
	cmd := bridge.Command{Method: "threads/mode", Params: mustJSON(map[string]string{"workspace": root, "thread_id": id, "mode": "plan", "model": "fixture-model"})}
	got, err := bridge.HandleEvents(ctx, root, cmd, s.call, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	if !strings.Contains(string(raw), `"collaboration_mode":"plan"`) {
		t.Fatalf("mode: %s", raw)
	}
	cmd = bridge.Command{Method: "threads/status", Params: mustJSON(map[string]string{"workspace": root, "thread_id": id})}
	got, err = bridge.HandleEvents(ctx, root, cmd, s.call, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(got)
	if !strings.Contains(string(raw), `"token_usage":null`) || !strings.Contains(string(raw), `"rate_limits":null`) {
		t.Fatalf("status: %s", raw)
	}
	catalog, err := bridge.HandleEvents(ctx, root, bridge.Command{Method: "threads/permissions",
		Params: mustJSON(map[string]string{"thread_id": id})}, s.call, nil)
	if err != nil || !strings.Contains(string(mustJSON(catalog)), `":workspace"`) {
		t.Fatalf("permission catalog: %s %v", mustJSON(catalog), err)
	}
	for _, profile := range []string{":workspace", ":read-only"} {
		_, err = bridge.HandleEvents(ctx, root, bridge.Command{Method: "threads/permissions",
			Params: mustJSON(map[string]string{"thread_id": id, "profile": profile})}, s.call, nil)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			raw, err = s.call(ctx, "modex/thread/status", map[string]any{"threadId": id}, nil)
			if err == nil && strings.Contains(string(raw), `"permission_profile":"`+profile+`"`) && strings.Contains(string(raw), `"collaboration_mode":"plan"`) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("profile %s not confirmed: %s %v", profile, raw, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestLegacyResumeRegistersSession(t *testing.T) {
	t.Setenv("MODEX_SHARED_CHILD", "1")
	t.Setenv("MODEX_LEGACY_RESUME", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := bridge.StartProcess(ctx, os.Args[0], []string{"-test.run=^TestSharedCodexChild$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s, err := newSharedBackendWithCoordinator(ctx, p, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.call(ctx, "thread/resume", map[string]any{"threadId": "shared", "excludeTurns": true}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = s.call(ctx, "modex/thread/status", map[string]any{"threadId": "shared"}, nil); err != nil {
		t.Fatalf("legacy status: %v", err)
	}
}

func TestSharedBackendAutoReloadsWhenCodexBinaryChangesWhileIdle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink fixture")
	}
	dir := t.TempDir()
	cwd := t.TempDir()
	startsLog := filepath.Join(dir, "starts")
	writeFakeCodex := func(name, ver string) string {
		path := filepath.Join(dir, name)
		script := fmt.Sprintf(`#!/bin/sh
echo %s >> %q
exec python3 -u -c '
import json, sys
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if rid is None:
        continue
    if m == "initialize":
        res = {"userAgent": "modex_host/%s", "platformFamily": "unix", "platformOs": "linux"}
    elif m == "thread/resume":
        res = {"thread": {"id": "t1", "cwd": %q, "status": {"type": "idle"}}}
    elif m == "thread/list":
        res = {"data": [], "nextCursor": None}
    else:
        res = {}
    print(json.dumps({"id": rid, "result": res}), flush=True)
'
`, ver, startsLog, ver, cwd)
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	v1 := writeFakeCodex("codex-v1", "0.172.0")
	v2 := writeFakeCodex("codex-v2", "0.177.4")
	v3 := writeFakeCodex("codex-v3", "0.178.0")
	codexLink := filepath.Join(dir, "codex")
	if err := os.Symlink(v1, codexLink); err != nil {
		t.Fatal(err)
	}
	swapSymlink := func(target string) {
		t.Helper()
		tmp := filepath.Join(dir, "codex.tmp")
		_ = os.Remove(tmp)
		if err := os.Symlink(target, tmp); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, codexLink); err != nil {
			t.Fatal(err)
		}
	}

	initID, ok := resolveBinaryIdentity(codexLink)
	if !ok {
		t.Fatal("failed to resolve initial binary identity")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := bridge.StartProcess(ctx, codexLink, []string{"app-server", "--listen", "stdio://"}, cwd, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newSharedBackendWithCoordinator(ctx, p, nil, nil)
	if err != nil {
		p.Close()
		t.Fatal(err)
	}
	defer s.Close()
	s.codexBin = codexLink
	s.codexIdentity = initID
	s.cwd = cwd
	s.binaryCheckInterval = time.Nanosecond

	swapSymlink(v2)

	// Busy session blocks reload on thread/resume.
	s.mu.Lock()
	s.sessions["t1"] = &sharedSession{busy: true, cwd: cwd}
	s.mu.Unlock()
	if _, err := s.call(ctx, "thread/resume", map[string]any{"threadId": "t1"}, nil); err != nil {
		t.Fatalf("busy thread/resume failed: %v", err)
	}
	s.mu.Lock()
	stillP, initDuringBusy := s.p, string(s.initialization)
	s.sessions["t1"].busy = false
	s.mu.Unlock()
	if stillP != p || !strings.Contains(initDuringBusy, "0.172.0") {
		t.Fatalf("expected busy session to keep original process; init=%s", initDuringBusy)
	}

	// thread/list does NOT evict an already-owned non-empty session table.
	if _, err := s.call(ctx, "thread/list", map[string]any{}, nil); err != nil {
		t.Fatalf("thread/list failed: %v", err)
	}
	s.mu.Lock()
	ownedCount := len(s.sessions)
	afterListP := s.p
	s.mu.Unlock()
	if ownedCount != 1 || afterListP != p {
		t.Fatalf("expected thread/list with owned sessions not to reload: count=%d swapped=%v", ownedCount, afterListP != p)
	}

	// Idle thread/resume hot-reloads to v2 seamlessly.
	if _, err := s.call(ctx, "thread/resume", map[string]any{"threadId": "t1"}, nil); err != nil {
		t.Fatalf("idle thread/resume after upgrade failed: %v", err)
	}
	s.mu.Lock()
	v2P, v2Init := s.p, string(s.initialization)
	s.mu.Unlock()
	if v2P == p || !strings.Contains(v2Init, "0.177.4") {
		t.Fatalf("expected swap to 0.177.4 process; init=%s", v2Init)
	}

	// Repeated thread/resume does not spawn a 3rd process when unchanged.
	if _, err := s.call(ctx, "thread/resume", map[string]any{"threadId": "t1"}, nil); err != nil {
		t.Fatalf("second thread/resume failed: %v", err)
	}
	s.mu.Lock()
	sameV2P := s.p
	s.mu.Unlock()
	if sameV2P != v2P {
		t.Fatal("expected unchanged v2 binary not to respawn on repeat thread/resume")
	}

	// thread/list DOES hot-reload when no owned sessions are active.
	swapSymlink(v3)
	s.mu.Lock()
	s.sessions = map[string]*sharedSession{}
	s.mu.Unlock()
	if _, err := s.call(ctx, "thread/list", map[string]any{}, nil); err != nil {
		t.Fatalf("idle empty-sessions thread/list failed: %v", err)
	}
	s.mu.Lock()
	v3P, v3Init := s.p, string(s.initialization)
	s.mu.Unlock()
	if v3P == v2P || !strings.Contains(v3Init, "0.178.0") {
		t.Fatalf("expected swap to 0.178.0 on empty-sessions thread/list; init=%s", v3Init)
	}

	startsRaw, err := os.ReadFile(startsLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(startsRaw)) != "0.172.0\n0.177.4\n0.178.0" {
		t.Fatalf("unexpected codex launch sequence: %q", string(startsRaw))
	}
}

func TestSharedBackendReloadPreservesSiblingsHandlesFailureClientAttachedAndClose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink fixture")
	}
	dir := t.TempDir()
	cwd := t.TempDir()
	writeFakeCodex := func(name, ver string, fail bool) string {
		path := filepath.Join(dir, name)
		body := fmt.Sprintf(`exec python3 -u -c '
import json, sys
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if rid is None:
        continue
    if m == "initialize":
        res = {"userAgent": "modex_host/%s", "platformFamily": "unix", "platformOs": "linux"}
    elif m == "thread/resume":
        res = {"thread": {"id": req.get("params", {}).get("threadId", "t1"), "cwd": %q, "status": {"type": "idle"}}}
    elif m == "thread/list":
        res = {"data": [], "nextCursor": None}
    else:
        res = {}
    print(json.dumps({"id": rid, "result": res}), flush=True)
'`, ver, cwd)
		if fail {
			body = "exit 1"
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	v1 := writeFakeCodex("codex-v1", "0.172.0", false)
	vBroken := writeFakeCodex("codex-broken", "0.0.0", true)
	v2 := writeFakeCodex("codex-v2", "0.179.0", false)
	codexLink := filepath.Join(dir, "codex")
	if err := os.Symlink(v1, codexLink); err != nil {
		t.Fatal(err)
	}
	swapSymlink := func(target string) {
		tmp := filepath.Join(dir, "codex.tmp")
		_ = os.Remove(tmp)
		if err := os.Symlink(target, tmp); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, codexLink); err != nil {
			t.Fatal(err)
		}
	}

	initID, ok := resolveBinaryIdentity(codexLink)
	if !ok {
		t.Fatal("failed to resolve initial binary identity")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := bridge.StartProcess(ctx, codexLink, []string{"app-server", "--listen", "stdio://"}, cwd, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newSharedBackendWithCoordinator(ctx, p, nil, nil)
	if err != nil {
		p.Close()
		t.Fatal(err)
	}
	s.codexBin = codexLink
	s.codexIdentity = initID
	s.cwd = cwd
	s.binaryCheckInterval = time.Nanosecond

	// 1. Sibling idle sessions block single-target reload so sibling t2 is never evicted.
	swapSymlink(v2)
	s.mu.Lock()
	s.sessions["t1"] = &sharedSession{cwd: cwd}
	s.sessions["t2"] = &sharedSession{cwd: cwd}
	s.mu.Unlock()
	if _, err := s.call(ctx, "thread/resume", map[string]any{"threadId": "t1"}, nil); err != nil {
		t.Fatalf("sibling thread/resume failed: %v", err)
	}
	s.mu.Lock()
	if s.p != p || len(s.sessions) != 2 {
		s.mu.Unlock()
		t.Fatalf("expected sibling sessions preserved without reload (swapped=%v count=%d)", s.p != p, len(s.sessions))
	}
	s.sessions = map[string]*sharedSession{}
	s.mu.Unlock()

	// 2. Broken upgrade binary falls back cleanly and keeps existing process operational.
	swapSymlink(vBroken)
	if _, err := s.call(ctx, "thread/list", map[string]any{}, nil); err != nil {
		t.Fatalf("thread/list after failed upgrade reload should keep old backend: %v", err)
	}
	s.mu.Lock()
	keptP := s.p
	s.mu.Unlock()
	if keptP != p {
		t.Fatal("expected failed upgrade swap to preserve original process")
	}

	// 3. client/attached reloads cleanly to valid v2 when no owned sessions exist.
	swapSymlink(v2)
	if _, err := s.call(ctx, "client/attached", map[string]any{"attached": true}, nil); err != nil {
		t.Fatalf("client/attached failed: %v", err)
	}
	s.mu.Lock()
	newP, newInit := s.p, string(s.initialization)
	s.mu.Unlock()
	if newP == p || !strings.Contains(newInit, "0.179.0") {
		t.Fatalf("expected client/attached to reload to 0.179.0; init=%s", newInit)
	}

	// 4. Close guards prevent post-Close SwitchHome or callPersistent dereferences.
	s.Close()
	if err := s.SwitchHome(ctx, t.TempDir()); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("expected closed error from SwitchHome after Close, got %v", err)
	}
	if _, _, err := s.callPersistent(ctx, "thread/list", map[string]any{}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("expected closed error from callPersistent after Close, got %v", err)
	}
}

func TestSharedBackendGracefulWhenCodexAbsent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s, err := newSharedBackendWithCoordinator(ctx, nil, nil, nil)
	if err != nil {
		t.Fatalf("expected nil-process backend init to succeed, got %v", err)
	}
	defer s.Close()

	if _, _, err := s.callPersistent(ctx, "thread/list", map[string]any{}); !errors.Is(err, errCodexUnavailable) {
		t.Fatalf("expected errCodexUnavailable from callPersistent, got %v", err)
	}
	if err := s.answer(ctx, "d-1", json.RawMessage(`{}`)); !errors.Is(err, errCodexUnavailable) {
		t.Fatalf("expected errCodexUnavailable from answer, got %v", err)
	}
	if err := s.answerNative(ctx, json.RawMessage(`1`), json.RawMessage(`{}`), false); !errors.Is(err, errCodexUnavailable) {
		t.Fatalf("expected errCodexUnavailable from answerNative, got %v", err)
	}
	if s.HasPendingDecision("t-1") || s.HasAnyPendingDecision() {
		t.Fatal("expected no pending decisions when codex is absent")
	}

	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	cwd := t.TempDir()
	fakeCodex := filepath.Join(dir, "codex")
	script := `#!/bin/sh
exec python3 -u -c '
import json, sys
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if rid is None:
        continue
    if m == "initialize":
        res = {"userAgent": "modex_host/lazy-1.0", "platformFamily": "unix", "platformOs": "linux"}
    elif m == "thread/list":
        res = {"data": [], "nextCursor": None}
    else:
        res = {}
    print(json.dumps({"id": rid, "result": res}), flush=True)
'
`
	if err := os.WriteFile(fakeCodex, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	s.codexBin = fakeCodex
	s.cwd = cwd
	s.binaryCheckInterval = time.Nanosecond
	s.maybeReloadUpgradedBinary(ctx, false, "", false)

	s.mu.Lock()
	started := s.p != nil
	initRaw := string(s.initialization)
	s.mu.Unlock()
	if !started || !strings.Contains(initRaw, "lazy-1.0") {
		t.Fatalf("expected lazy Codex startup via maybeReloadUpgradedBinary, started=%v init=%s", started, initRaw)
	}

	// Idle reaper must refuse while a session turn is busy.
	s.SetIdleTTL(50 * time.Millisecond)
	s.mu.Lock()
	s.sessions["thr-busy"] = &sharedSession{busy: true}
	s.lastActivity = time.Now().Add(-time.Second)
	s.mu.Unlock()
	if s.reapIdleNow() {
		t.Fatal("expected reapIdleNow to block while session turn is busy")
	}

	// Once idle, reaper shuts down the process and next call transparently respawns it.
	s.mu.Lock()
	s.sessions = map[string]*sharedSession{}
	s.lastActivity = time.Now().Add(-time.Second)
	s.mu.Unlock()
	if !s.reapIdleNow() {
		t.Fatal("expected reapIdleNow to reap idle Codex process")
	}
	s.mu.Lock()
	reaped := s.p == nil
	s.mu.Unlock()
	if !reaped {
		t.Fatal("expected s.p to be nil after reapIdleNow")
	}
	raw, err := s.call(ctx, "thread/list", map[string]any{}, nil)
	if err != nil {
		t.Fatalf("expected lazy respawn on thread/list after reap: %v", err)
	}
	if !strings.Contains(string(raw), `"data"`) {
		t.Fatalf("unexpected thread/list response after respawn: %s", raw)
	}
}
