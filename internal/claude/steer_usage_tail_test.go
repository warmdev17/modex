package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

func writeSteerUsageFakeClaude(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("python shebang fixture requires POSIX execution")
	}
	script := filepath.Join(dir, "fake-claude-steer")
	body := `#!/usr/bin/env python3
import sys, json, os, time

args = sys.argv[1:]
if len(args) >= 2 and args[0] == "auth" and args[1] == "status":
    print(json.dumps({"loggedIn": True, "authMethod": "oauth", "projectsDirectory": os.environ.get("FAKE_CLAUDE_PROJECTS_DIR", "")}))
    sys.exit(0)

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

usage_calls = 0
in_turn_mode = None
current_model = "default"

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    t_type = msg.get("type")
    if t_type == "control_request":
        rid = msg.get("request_id")
        req = msg.get("request", {})
        sub = req.get("subtype")
        if sub == "initialize":
            emit({
                "type": "control_response",
                "response": {
                    "subtype": "success",
                    "request_id": rid,
                    "response": {
                        "claude_code_version": "2.1.332",
                        "models": [
                            {"value": "default", "resolvedModel": "claude-opus-5-5", "displayName": "Default (recommended)", "supportsEffort": True, "supportedEffortLevels": ["low", "high"]},
                            {"value": "sonnet", "resolvedModel": "claude-sonnet-5-5", "displayName": "Sonnet", "supportsEffort": True, "supportedEffortLevels": ["low", "high"]},
                        ],
                        "commands": [],
                    },
                },
            })
        elif sub == "set_model":
            current_model = req.get("model", current_model)
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"model": current_model}}})
        elif sub == "get_usage":
            usage_calls += 1
            mode = os.environ.get("FAKE_USAGE_MODE", "oauth")
            if mode == "apikey":
                emit({
                    "type": "control_response",
                    "response": {
                        "subtype": "success",
                        "request_id": rid,
                        "response": {
                            "subscription_type": None,
                            "rate_limits_available": False,
                            "rate_limits": None,
                            "session": {"model_usage": {"claude-opus-5-5": {"inputTokens": 400, "outputTokens": 100, "contextWindow": 1000000}}},
                        },
                    },
                })
            else:
                emit({
                    "type": "control_response",
                    "response": {
                        "subtype": "success",
                        "request_id": rid,
                        "response": {
                            "subscription_type": "pro",
                            "rate_limits_available": True,
                            "rate_limits": {
                                "five_hour": {"utilization": 0.25 + 0.1 * usage_calls, "resets_at": "2026-12-08T18:00:00Z"},
                                "seven_day": {"usedPercent": 12, "resetsAt": 1796990400},
                            },
                            "session": {"model_usage": {"claude-opus-5-5": {"inputTokens": 600, "outputTokens": 150, "contextWindow": 1000000}}},
                        },
                    },
                })
        elif sub == "get_context_usage":
            emit({
                "type": "control_response",
                "response": {
                    "subtype": "success",
                    "request_id": rid,
                    "response": {
                        "maxTokens": 1000000,
                        "categories": [
                            {"name": "System prompt", "tokens": 4100, "kind": "used", "isDeferred": False},
                            {"name": "Deferred", "tokens": 9999, "kind": "used", "isDeferred": True},
                        ],
                    },
                },
            })
    elif t_type == "user":
        blocks = msg.get("message", {}).get("content", [])
        text = " ".join(b.get("text", "") for b in blocks if isinstance(b, dict) and b.get("type") == "text")
        has_img = any(isinstance(b, dict) and b.get("type") == "image" for b in blocks)
        if "START_STEER_SINGLE" in text:
            in_turn_mode = "single"
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Working on step 1..."}}})
        elif "START_STEER_QUEUED" in text:
            in_turn_mode = "queued"
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "First segment..."}}})
        elif in_turn_mode == "single":
            in_turn_mode = None
            reply = f"Steered({current_model},img={has_img}): {text}"
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": " " + reply}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 80, "result": reply})
        elif in_turn_mode == "queued":
            in_turn_mode = None
            # Emit result for first segment, then immediately stream queued follow-up turn!
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 60, "result": "First segment done"})
            time.sleep(0.05)
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Adopted queued steer: " + text}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 70, "result": "Adopted queued steer: " + text})
        else:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Warm reply"}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 40, "result": "Warm reply"})
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestRouterTurnSteerAndQueuedContinuation(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()
	binDir := t.TempDir()
	pdir := t.TempDir()
	bin := writeSteerUsageFakeClaude(t, binDir)
	t.Setenv("FAKE_CLAUDE_PROJECTS_DIR", pdir)

	r := New(context.Background(), bin, ws, stateDir)
	r.SetProjectsDir(pdir)
	defer r.Close()

	var (
		mu       sync.Mutex
		deltas   []string
		started  = make(chan string, 16)
		doneCh   = make(chan string, 16)
		firstHit = make(chan struct{}, 8)
	)
	emit := func(method string, raw json.RawMessage) {
		if _, err := bridge.EncodeEvent(method, raw); err != nil {
			t.Errorf("bridge.EncodeEvent(%s) failed: %v", method, err)
		}
		switch method {
		case "turn/started":
			started <- string(raw)
		case "turn/completed":
			doneCh <- string(raw)
		case "item/agentMessage/delta":
			var d struct {
				Delta string `json:"delta"`
			}
			_ = json.Unmarshal(raw, &d)
			mu.Lock()
			deltas = append(deltas, d.Delta)
			mu.Unlock()
			if strings.Contains(d.Delta, "Working on step 1") || strings.Contains(d.Delta, "First segment") {
				firstHit <- struct{}{}
			}
		}
	}
	call := func(method string, params map[string]any) (any, error) {
		raw, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		if !handled {
			t.Fatalf("expected %s handled", method)
		}
		return res, err
	}

	startRes, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	tid := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Steer when idle must fail clearly.
	if _, err := call("turn/steer", map[string]any{"thread_id": tid, "workspace": ws, "text": "too early"}); err == nil {
		t.Fatal("expected turn/steer when idle to fail")
	}

	// 1. Single-result mid-turn steer with image attachment + model switch.
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "START_STEER_SINGLE"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstHit:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for active turn delta")
	}
	pngPath := filepath.Join(ws, "shot.png")
	if err := os.WriteFile(pngPath, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	steerRes, err := call("turn/steer", map[string]any{
		"thread_id": tid,
		"workspace": ws,
		"text":      "switch to sonnet",
		"model":     "sonnet",
		"attachments": []map[string]any{
			{"path": pngPath, "kind": "image"},
		},
	})
	if err != nil {
		t.Fatalf("turn/steer failed: %v", err)
	}
	if steerRes.(map[string]any)["turnId"] == "" {
		t.Fatalf("expected turnId in steer response, got %+v", steerRes)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for steered turn completion")
	}
	mu.Lock()
	joined := strings.Join(deltas, "")
	mu.Unlock()
	if !strings.Contains(joined, "Steered(sonnet,img=True): switch to sonnet") {
		t.Fatalf("expected steered reply with sonnet & image, got %q", joined)
	}

	// 2. Two-result queued steer adoption (follow-up turn auto-adopted after first result).
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "START_STEER_QUEUED"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstHit:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for queued turn start")
	}
	if _, err := call("turn/steer", map[string]any{"thread_id": tid, "workspace": ws, "text": "follow up task"}); err != nil {
		t.Fatalf("queued turn/steer failed: %v", err)
	}
	// Expect TWO turn/completed events: segment 1 + adopted queued steer segment 2.
	for i := 0; i < 2; i++ {
		select {
		case <-doneCh:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for completion #%d of queued steer", i+1)
		}
	}
	mu.Lock()
	joined = strings.Join(deltas, "")
	mu.Unlock()
	if !strings.Contains(joined, "Adopted queued steer: follow up task") {
		t.Fatalf("expected adopted queued steer text, got %q", joined)
	}
}

func TestRouterThreadStatusUsageAndContextProbe(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()
	binDir := t.TempDir()
	pdir := t.TempDir()
	bin := writeSteerUsageFakeClaude(t, binDir)
	t.Setenv("FAKE_CLAUDE_PROJECTS_DIR", pdir)
	t.Setenv("FAKE_USAGE_MODE", "oauth")

	r := New(context.Background(), bin, ws, stateDir)
	r.SetProjectsDir(pdir)
	defer r.Close()

	doneCh := make(chan struct{}, 4)
	rlCh := make(chan string, 8)
	emit := func(method string, raw json.RawMessage) {
		if _, err := bridge.EncodeEvent(method, raw); err != nil {
			t.Errorf("bridge.EncodeEvent(%s) failed: %v", method, err)
		}
		if method == "turn/completed" {
			doneCh <- struct{}{}
		}
		if method == "account/rateLimits/updated" {
			rlCh <- string(raw)
		}
	}
	call := func(method string, params map[string]any) (any, error) {
		raw, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		if !handled {
			t.Fatalf("expected %s handled", method)
		}
		return res, err
	}

	startRes, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	tid := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Warm up worker with one short turn.
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "hello warm"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for warm turn")
	}

	// First threads/status probes get_usage (usage_calls=1 -> 35%) + get_context_usage (4100 tokens).
	st1, err := call("threads/status", map[string]any{"thread_id": tid, "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	st1Map := st1.(map[string]any)
	rl1 := st1Map["rate_limits"].(*rateLimitsPayload)
	if rl1 == nil || rl1.PlanType != "pro" || rl1.Primary == nil || rl1.Primary.UsedPercent != 35 {
		t.Fatalf("unexpected first rate_limits: %+v", rl1)
	}
	tu1 := st1Map["token_usage"].(*tokenUsagePayload)
	if tu1 == nil || tu1.Last.TotalTokens != 4100 || tu1.ModelContextWindow != 1000000 {
		t.Fatalf("unexpected context token_usage: %+v", tu1)
	}
	select {
	case ev := <-rlCh:
		if !strings.Contains(ev, `"usedPercent":35`) {
			t.Fatalf("expected emitted rateLimits 35%%, got %s", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected account/rateLimits/updated event")
	}

	// Second call within 30s without force_reload returns cached 35% (no extra probe).
	st2, err := call("threads/status", map[string]any{"thread_id": tid, "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	if st2.(map[string]any)["rate_limits"].(*rateLimitsPayload).Primary.UsedPercent != 35 {
		t.Fatalf("expected cached 35%% within 30s TTL")
	}

	// Third call with force_reload=true probes again (usage_calls=2 -> 45%).
	st3, err := call("threads/status", map[string]any{"thread_id": tid, "workspace": ws, "force_reload": true})
	if err != nil {
		t.Fatal(err)
	}
	if st3.(map[string]any)["rate_limits"].(*rateLimitsPayload).Primary.UsedPercent != 45 {
		t.Fatalf("expected refreshed 45%% on force_reload, got %+v", st3.(map[string]any)["rate_limits"])
	}
}

func TestRouterNativeTailLiveUpdatesAndRelease(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()
	pdir := t.TempDir()
	sid := "22222222-3333-4444-8555-666666666666"

	slugDir := filepath.Join(pdir, encodeProjectSlug(ws))
	if err := os.MkdirAll(slugDir, 0o700); err != nil {
		t.Fatal(err)
	}
	jsonlPath := filepath.Join(slugDir, sid+".jsonl")
	wsJSON, _ := json.Marshal(ws)
	initial := strings.Join([]string{
		`{"type":"user","cwd":` + string(wsJSON) + `,"uuid":"u1","timestamp":"2026-12-08T01:00:00Z","message":{"role":"user","content":"Historical prompt"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-08T01:00:01Z","message":{"role":"assistant","content":[{"type":"text","text":"Historical reply"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(jsonlPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	bin := writeSteerUsageFakeClaude(t, t.TempDir())
	r := New(context.Background(), bin, ws, stateDir)
	r.SetProjectsDir(pdir)
	r.SetNativeTailInterval(40 * time.Millisecond)
	defer r.Close()

	if err := r.DiscoverThreads(context.Background(), ws, true); err != nil {
		t.Fatal(err)
	}
	tid := prefix + sid

	var (
		mu                   sync.Mutex
		emittedText          []string
		emittedCmdOut        bool
		emittedTurnStarted   bool
		emittedTurnCompleted bool
		liveCh               = make(chan string, 16)
	)
	emit := func(method string, raw json.RawMessage) {
		if _, err := bridge.EncodeEvent(method, raw); err != nil {
			t.Errorf("bridge.EncodeEvent(%s) failed: %v", method, err)
		}
		mu.Lock()
		switch method {
		case "turn/started":
			emittedTurnStarted = true
		case "turn/completed":
			emittedTurnCompleted = true
		case "item/commandExecution/outputDelta":
			if strings.Contains(string(raw), "TAIL_CMD_OUT") {
				emittedCmdOut = true
			}
		case "item/agentMessage/delta":
			var d struct {
				Delta string `json:"delta"`
			}
			_ = json.Unmarshal(raw, &d)
			emittedText = append(emittedText, d.Delta)
			mu.Unlock()
			liveCh <- d.Delta
			return
		}
		mu.Unlock()
	}

	// Register emit sink via threads/resume before attaching native TUI.
	rawResume, _ := json.Marshal(map[string]any{"thread_id": tid, "workspace": ws})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/resume", Params: rawResume}, emit); err != nil {
		t.Fatal(err)
	}

	// Attach native CLI (--native mode).
	if _, err := r.NativeCLI(context.Background(), ws, tid); err != nil {
		t.Fatalf("NativeCLI failed: %v", err)
	}

	// Give tail loop one tick to confirm already-persisted lines are NOT re-emitted.
	time.Sleep(120 * time.Millisecond)
	mu.Lock()
	if len(emittedText) != 0 {
		t.Fatalf("expected historical messages not re-emitted on native attach, got %v", emittedText)
	}
	mu.Unlock()

	// Append a new live turn split across TWO polls:
	// Poll 1 writes user + Bash tool_use; Poll 2 writes tool_result + assistant reply + turn_duration.
	poll1 := initial + strings.Join([]string{
		`{"type":"user","cwd":` + string(wsJSON) + `,"uuid":"u2","timestamp":"2026-12-08T01:01:00Z","message":{"role":"user","content":"Live from PC"}}`,
		`{"type":"assistant","uuid":"a2","timestamp":"2026-12-08T01:01:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu_tail_cmd","name":"Bash","input":{"command":"echo hi"}}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(jsonlPath, []byte(poll1), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)

	poll2 := poll1 + strings.Join([]string{
		`{"type":"user","cwd":` + string(wsJSON) + `,"uuid":"u3","timestamp":"2026-12-08T01:01:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_tail_cmd","content":"TAIL_CMD_OUT","is_error":false}]}}`,
		`{"type":"assistant","uuid":"a3","timestamp":"2026-12-08T01:01:03Z","message":{"role":"assistant","content":[{"type":"text","text":"Live native reply"}],"usage":{"input_tokens":1500,"output_tokens":200}}}`,
		`{"type":"system","subtype":"turn_duration","durationMs":2100}`,
	}, "\n") + "\n"
	if err := os.WriteFile(jsonlPath, []byte(poll2), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-liveCh:
		if got != "Live native reply" {
			t.Fatalf("unexpected live tail delta: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for native JSONL live-tail delta")
	}

	// Verify Poll 2 emitted both in-place command outputDelta AND turn/completed.
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	sawCmdOut := emittedCmdOut
	sawTurnStart := emittedTurnStarted
	sawTurnDone := emittedTurnCompleted
	mu.Unlock()
	if !sawCmdOut || !sawTurnStart || !sawTurnDone {
		t.Fatalf("expected live-tail cmdOut=%v turnStart=%v turnDone=%v all true", sawCmdOut, sawTurnStart, sawTurnDone)
	}

	// Release native CLI and confirm tail stops cleanly.
	r.ReleaseNativeCLI(ws, tid)
	r.mu.Lock()
	c := r.chats[tid]
	tailStopped := c.tailCancel == nil && !c.nativeTerminal
	r.mu.Unlock()
	if !tailStopped {
		t.Fatal("expected native tail watcher stopped on ReleaseNativeCLI")
	}
}

func TestConcurrentUsageUpdatesAndThreadStatusNoRace(t *testing.T) {
	ws := t.TempDir()
	r := New(context.Background(), "/bin/true", ws, t.TempDir())
	defer r.Close()
	sid := "33333333-4444-4555-8666-777777777777"
	fakeClient := &Client{}
	c := &chat{
		chatRecord: chatRecord{ID: prefix + sid, Native: sid, Workspace: ws, Model: "claude-opus-5-5"},
		active:     "turn-race",
		worker:     &workerState{client: fakeClient},
		usage:      &tokenUsagePayload{ModelContextWindow: 1000000},
	}
	r.chats[c.ID] = c

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 1; i <= 100; i++ {
			raw, _ := json.Marshal(map[string]any{
				"event": map[string]any{
					"type":  "message_delta",
					"usage": map[string]any{"input_tokens": i * 10, "output_tokens": i},
				},
			})
			r.onStreamEvent(c, fakeClient, raw)
		}
	}()
	go func() {
		defer wg.Done()
		params, _ := json.Marshal(map[string]any{"thread_id": c.ID, "workspace": ws})
		for i := 0; i < 100; i++ {
			res, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/status", Params: params}, func(_ string, b json.RawMessage) {
				_, _ = json.Marshal(b)
			})
			if err == nil {
				_, _ = json.Marshal(res)
			}
		}
	}()
	wg.Wait()
	r.mu.Lock()
	c.worker = nil
	r.mu.Unlock()
}

func TestMultiTurnUsageAccumulationAndBreakdown(t *testing.T) {
	ws := t.TempDir()
	r := New(context.Background(), "/bin/true", ws, t.TempDir())
	defer r.Close()

	sid := "44444444-5555-4666-8777-888888888888"
	fakeClient := &Client{}
	var lastEmitted *tokenUsagePayload
	emit := func(method string, raw json.RawMessage) {
		if method != "thread/tokenUsage/updated" {
			return
		}
		var env struct {
			TokenUsage *tokenUsagePayload `json:"tokenUsage"`
		}
		if json.Unmarshal(raw, &env) == nil && env.TokenUsage != nil {
			lastEmitted = env.TokenUsage
		}
	}

	c := &chat{
		chatRecord: chatRecord{ID: prefix + sid, Native: sid, Workspace: ws, Model: "claude-opus-5-5"},
		active:     "turn-1",
		activeMsgs: []message{{ID: "u1", Role: "user", Text: "first", Turn: "turn-1"}},
		worker:     &workerState{client: fakeClient},
		emit:       emit,
	}
	r.chats[c.ID] = c

	// Turn 1 result: 70,000 input + 8,000 cached + 1,500 cache_write + 500 output = 80,000 total.
	r.onResult(c, fakeClient, parseResultEnvelope([]byte(`{
		"type":"result","subtype":"success","is_error":false,"duration_ms":100,"result":"done 1",
		"usage":{"input_tokens":70000,"cache_read_input_tokens":8000,"cache_creation_input_tokens":1500,"output_tokens":500},
		"modelUsage":{"claude-opus-5-5":{"contextWindow":1000000}}
	}`)))

	if lastEmitted == nil || lastEmitted.Total.TotalTokens != 80000 || lastEmitted.Total.CachedInputTokens != 8000 || lastEmitted.Total.InputTokens != 70000 || lastEmitted.Total.CacheWriteInputTokens != 1500 || lastEmitted.Total.OutputTokens != 500 {
		t.Fatalf("unexpected Turn 1 emitted usage: %+v", lastEmitted)
	}

	// Start Turn 2 on the same chat session (smaller than Turn 1: 30,000 total).
	r.mu.Lock()
	c.active = "turn-2"
	c.activeMsgs = []message{{ID: "u2", Role: "user", Text: "second", Turn: "turn-2"}}
	c.toolMsgIdx = map[string]int{}
	c.streamedTools = map[string]bool{}
	c.streamBlocks = map[int]*streamBlock{}
	r.mu.Unlock()

	liveRaw, _ := json.Marshal(map[string]any{
		"event": map[string]any{
			"type":  "message_delta",
			"usage": map[string]any{"input_tokens": 5000, "cache_read_input_tokens": 20000, "output_tokens": 200},
		},
	})
	r.onStreamEvent(c, fakeClient, liveRaw)
	if lastEmitted == nil || lastEmitted.Total.TotalTokens != 105200 {
		t.Fatalf("expected live mid-turn Total=105200 (80000+25200), got %+v", lastEmitted)
	}

	r.onResult(c, fakeClient, parseResultEnvelope([]byte(`{
		"type":"result","subtype":"success","is_error":false,"duration_ms":90,"result":"done 2",
		"usage":{"input_tokens":6000,"cache_read_input_tokens":22000,"cache_creation_input_tokens":1000,"output_tokens":1000},
		"modelUsage":{"claude-opus-5-5":{"contextWindow":1000000}}
	}`)))

	if lastEmitted == nil ||
		lastEmitted.Total.TotalTokens != 110000 ||
		lastEmitted.Total.InputTokens != 76000 ||
		lastEmitted.Total.CachedInputTokens != 30000 ||
		lastEmitted.Total.CacheWriteInputTokens != 2500 ||
		lastEmitted.Total.OutputTokens != 1500 ||
		lastEmitted.Last.TotalTokens != 29000 ||
		lastEmitted.Last.CachedInputTokens != 22000 {
		t.Fatalf("unexpected Turn 2 accumulated usage: %+v", lastEmitted)
	}

	r.mu.Lock()
	c.worker = nil
	r.mu.Unlock()
}

func TestSetUsageFromHistoryMonotonicAndSettleFoldsPartialUsage(t *testing.T) {
	ws := t.TempDir()
	r := New(context.Background(), "/bin/true", ws, t.TempDir())
	defer r.Close()

	var lastEmitted *tokenUsagePayload
	emit := func(method string, raw json.RawMessage) {
		if method != "thread/tokenUsage/updated" {
			return
		}
		var ev struct {
			TokenUsage *tokenUsagePayload `json:"tokenUsage"`
		}
		if json.Unmarshal(raw, &ev) == nil && ev.TokenUsage != nil {
			lastEmitted = ev.TokenUsage
		}
	}
	sid := "55555555-6666-4777-8888-999999999999"
	fakeClient := &Client{}
	c := &chat{
		chatRecord: chatRecord{ID: prefix + sid, Native: sid, Workspace: ws, Model: "claude-opus-5-5"},
		active:     "turn-err",
		activeMsgs: []message{{ID: "u1", Role: "user", Text: "fail please", Turn: "turn-err"}},
		worker:     &workerState{client: fakeClient},
		emit:       emit,
		usage: &tokenUsagePayload{
			Total: tokenUsageBreakdown{
				TotalTokens:           100_000,
				InputTokens:           60_000,
				CachedInputTokens:     35_000,
				CacheWriteInputTokens: 2_000,
				OutputTokens:          3_000,
			},
			Last:               tokenUsageBreakdown{TotalTokens: 42_000},
			ModelContextWindow: 1_000_000,
		},
		completedUsage: usageStats{
			InputTokens:              60_000,
			CacheReadInputTokens:     35_000,
			CacheCreationInputTokens: 2_000,
			OutputTokens:             3_000,
		},
		curTurnUsage: usageStats{
			InputTokens:          3_000,
			CacheReadInputTokens: 1_500,
			OutputTokens:         500,
		},
	}
	r.chats[c.ID] = c

	// Simulate an interrupted/error result with zero result usage: streamed curTurnUsage must fold cleanly.
	r.onResult(c, fakeClient, parseResultEnvelope([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"duration_ms":50,"result":"boom"}`)))
	r.mu.Lock()
	c.worker = nil
	if got := c.completedUsage.totalTokens(); got != 105_000 {
		r.mu.Unlock()
		t.Fatalf("expected curTurnUsage folded into completedUsage=105000, got %d (%+v)", got, c.completedUsage)
	}
	// Simulate lagging disk JSONL with lower TotalTokens & missing window: must NEVER regress!
	setUsageFromHistoryLocked(c, &tokenUsagePayload{
		Total: tokenUsageBreakdown{TotalTokens: 60_000, InputTokens: 60_000},
		Last:  tokenUsageBreakdown{TotalTokens: 20_000},
	})
	if c.usage.Total.TotalTokens != 105_000 || c.usage.ModelContextWindow != 1_000_000 || c.completedUsage.totalTokens() != 105_000 {
		r.mu.Unlock()
		t.Fatalf("setUsageFromHistoryLocked regressed live totals: usage=%+v completed=%+v", c.usage, c.completedUsage)
	}
	// Simulate /context scalar probedCtx returning equal or lower Total alongside full-breakdown probedTU:
	// probedTU must apply first without being masked by probedCtx!
	probedTU := &tokenUsagePayload{
		Total: tokenUsageBreakdown{
			TotalTokens:           140_000,
			InputTokens:           70_000,
			CachedInputTokens:     62_000,
			CacheWriteInputTokens: 3_000,
			OutputTokens:          5_000,
		},
		ModelContextWindow: 1_000_000,
	}
	probedCtx := &tokenUsagePayload{
		Last:               tokenUsageBreakdown{TotalTokens: 48_000},
		Total:              tokenUsageBreakdown{TotalTokens: 140_000},
		ModelContextWindow: 1_000_000,
	}
	applyThreadStatusProbesLocked(c, probedTU, probedCtx)
	if c.usage.Total.TotalTokens != 140_000 || c.usage.Total.CachedInputTokens != 62_000 || c.usage.Last.TotalTokens != 48_000 || c.completedUsage.totalTokens() != 140_000 {
		r.mu.Unlock()
		t.Fatalf("applyThreadStatusProbesLocked masked breakdown or missed fields: usage=%+v completed=%+v", c.usage, c.completedUsage)
	}
	r.mu.Unlock()
	if lastEmitted == nil || lastEmitted.Total.TotalTokens != 105_000 {
		t.Fatalf("expected emitted usage total=105000 on settled partial error, got %+v", lastEmitted)
	}
}
