package antigravity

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

func writeGoalFakeAgy(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("python shebang fixture requires POSIX execution")
	}
	script := filepath.Join(dir, "fake-agy-goal")
	body := `#!/usr/bin/env python3
import sys, json

args = sys.argv[1:]
if len(args) >= 1 and args[0] == "models":
    print("fixture-default\tDefault")
    sys.exit(0)

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

turn_num = 0
cum_tokens = 0
pending_prompt_id = None
pending_sid = None

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    req = json.loads(raw)
    rid = req.get("id")
    method = req.get("method", "")
    params = req.get("params") or {}
    if method == "initialize":
        emit({
            "jsonrpc": "2.0",
            "id": rid,
            "result": {
                "protocolVersion": 1,
                "agentInfo": {"name": "Antigravity ACP Server", "version": "1.5.17"},
                "agentCapabilities": {
                    "loadSession": True,
                    "promptCapabilities": {"image": True, "embeddedContext": True},
                    "sessionCapabilities": {"list": {}},
                },
            },
        })
    elif method == "session/new":
        emit({
            "jsonrpc": "2.0",
            "id": rid,
            "result": {
                "sessionId": "native-goal-1",
                "configOptions": [{
                    "id": "model",
                    "type": "select",
                    "name": "Model",
                    "category": "model",
                    "currentValue": "fixture-default",
                    "options": [{"value": "fixture-default", "name": "Default"}],
                }],
            },
        })
    elif method == "session/load":
        emit({
            "jsonrpc": "2.0",
            "id": rid,
            "result": {
                "configOptions": [{
                    "id": "model",
                    "type": "select",
                    "name": "Model",
                    "category": "model",
                    "currentValue": "fixture-default",
                    "options": [{"value": "fixture-default", "name": "Default"}],
                }],
            },
        })
    elif method == "session/cancel":
        if pending_prompt_id is not None:
            emit({"jsonrpc": "2.0", "id": pending_prompt_id, "result": {"stopReason": "cancelled"}})
            pending_prompt_id = None
            pending_sid = None
    elif method == "session/prompt":
        sid = params.get("sessionId", "native-goal-1")
        text = " ".join(b.get("text", "") for b in (params.get("prompt") or []) if isinstance(b, dict) and b.get("type") == "text")
        turn_num += 1
        if "WAIT_FOR_INTERRUPT" in text:
            pending_prompt_id = rid
            pending_sid = sid
            emit({
                "jsonrpc": "2.0",
                "method": "session/update",
                "params": {
                    "sessionId": sid,
                    "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "Working..."}},
                },
            })
            continue
        cum_tokens += 500
        reply = f"Step {turn_num} progress"
        if "COMPLETE_ON_2" in text and turn_num >= 2:
            reply = "Verified everything. [GOAL_COMPLETE]"
        elif "BUDGET_TEST" in text and "1500 total" in text:
            reply = "Budget raised and done. [GOAL_COMPLETE]"
        emit({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": sid,
                "update": {"sessionUpdate": "usage_update", "used": cum_tokens, "size": 100000},
            },
        })
        emit({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": sid,
                "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": reply}},
            },
        })
        emit({"jsonrpc": "2.0", "id": rid, "result": {"stopReason": "end_turn"}})
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestAntigravityGoalsLifecycleBudgetInterruptAndCapabilities(t *testing.T) {
	ws := canonicalTestDir(t)
	stateDir := t.TempDir()
	binDir := t.TempDir()
	bin := writeGoalFakeAgy(t, binDir)

	r := New(context.Background(), bin, ws, stateDir)
	defer r.Close()

	// 1. Readiness advertises both "goals" and "archived_list".
	readiness := r.Readiness(context.Background(), ws)
	if readiness["ready"] != true {
		t.Fatalf("expected Antigravity ready, got %+v", readiness)
	}
	caps := strings.Join(readiness["capabilities"].([]string), ",")
	for _, want := range []string{"goals", "archived_list"} {
		if !strings.Contains(caps, want) {
			t.Fatalf("missing capability %q in %q", want, caps)
		}
	}

	var (
		mu          sync.Mutex
		events      []struct{ method string; raw json.RawMessage }
		activeTurn  string
		goalUpdates []map[string]any
		goalCleared int
	)
	emit := func(method string, raw json.RawMessage) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, struct{ method string; raw json.RawMessage }{method, append(json.RawMessage(nil), raw...)})
		if method == "turn/started" {
			var ev struct {
				Turn struct{ ID string `json:"id"` } `json:"turn"`
			}
			if json.Unmarshal(raw, &ev) == nil && ev.Turn.ID != "" {
				activeTurn = ev.Turn.ID
			}
		}
		if method == "thread/goal/updated" {
			var ev map[string]any
			if json.Unmarshal(raw, &ev) == nil {
				goalUpdates = append(goalUpdates, ev)
			}
		}
		if method == "thread/goal/cleared" {
			goalCleared++
		}
	}
	call := func(method string, params map[string]any) (any, error) {
		b, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: b}, emit)
		if !handled {
			t.Fatalf("expected %s to be handled", method)
		}
		return res, err
	}

	startRes, err := call("threads/start", map[string]any{"agent": "antigravity", "workspace": ws})
	if err != nil {
		t.Fatalf("threads/start: %v", err)
	}
	tid := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// 2. Empty get returns null goal.
	getRes, err := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
	if err != nil || getRes.(map[string]any)["goal"] != nil {
		t.Fatalf("expected nil initial goal, got res=%#v err=%v", getRes, err)
	}

	// 3. Set active goal -> auto-kicks off Turn 1, then continues Turn 2 until [GOAL_COMPLETE].
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id": tid,
		"workspace": ws,
		"objective": "COMPLETE_ON_2 ship feature",
	}); err != nil {
		t.Fatalf("threads/goal/set: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, err := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
		if err != nil {
			t.Fatalf("threads/goal/get: %v", err)
		}
		if g, ok := got.(map[string]any)["goal"].(map[string]any); ok && g["status"] == "complete" {
			if tokens, _ := g["tokens_used"].(int64); tokens < 1000 {
				t.Fatalf("expected >=1000 tokens_used across 2 turns, got %v", g["tokens_used"])
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	gotComplete, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
	if g := gotComplete.(map[string]any)["goal"].(map[string]any); g["status"] != "complete" {
		t.Fatalf("expected goal complete, got %+v", g)
	}

	// Verify bridge.EncodeEvent accepts emitted thread/goal/updated frames.
	mu.Lock()
	var checkedBridge bool
	for _, ev := range events {
		if ev.method == "thread/goal/updated" {
			enc, err := bridge.EncodeEvent(ev.method, ev.raw)
			if err != nil || !strings.Contains(string(enc), tid) {
				mu.Unlock()
				t.Fatalf("bridge.EncodeEvent(%s) failed: err=%v enc=%s", ev.method, err, enc)
			}
			checkedBridge = true
		}
	}
	mu.Unlock()
	if !checkedBridge {
		t.Fatal("expected at least one thread/goal/updated event")
	}

	// 4. Clear goal -> emits thread/goal/cleared and persists cleanly.
	if _, err := call("threads/goal/clear", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("threads/goal/clear: %v", err)
	}
	mu.Lock()
	clearedNow := goalCleared
	mu.Unlock()
	if clearedNow == 0 {
		t.Fatal("expected thread/goal/cleared event")
	}

	// 5. Budget limit test: 500-token budget exhausts on turn 1 -> budgetLimited; cannot resume without raising budget.
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id":    tid,
		"workspace":    ws,
		"objective":    "BUDGET_TEST task",
		"token_budget": 500,
	}); err != nil {
		t.Fatalf("threads/goal/set budget: %v", err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
		if g, ok := got.(map[string]any)["goal"].(map[string]any); ok && g["status"] == "budgetLimited" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws}); got.(map[string]any)["goal"].(map[string]any)["status"] != "budgetLimited" {
		t.Fatalf("expected budgetLimited, got %+v", got)
	}
	if _, err := call("threads/goal/set", map[string]any{"thread_id": tid, "workspace": ws, "status": "active"}); err == nil {
		t.Fatal("expected resume without raising budget to fail")
	}

	// 6. Interrupt pauses active goal cleanly.
	if _, err := call("threads/goal/clear", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("clear before interrupt: %v", err)
	}
	mu.Lock()
	activeTurn = ""
	mu.Unlock()
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id": tid,
		"workspace": ws,
		"objective": "WAIT_FOR_INTERRUPT long job",
	}); err != nil {
		t.Fatalf("threads/goal/set interrupt: %v", err)
	}
	var turnToCancel string
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		turnToCancel = activeTurn
		mu.Unlock()
		if turnToCancel != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if turnToCancel == "" {
		t.Fatal("expected goal kickoff turn to start")
	}
	// Archive & fork are rejected while active goal is running.
	if _, err := call("threads/archive", map[string]any{"thread_id": tid, "workspace": ws}); err == nil {
		t.Fatal("expected archive rejected while active goal runs")
	}
	if _, err := call("threads/fork", map[string]any{"thread_id": tid, "workspace": ws}); err == nil {
		t.Fatal("expected fork rejected while active goal runs")
	}
	if _, err := call("turn/interrupt", map[string]any{"thread_id": tid, "workspace": ws, "turn_id": turnToCancel}); err != nil {
		t.Fatalf("turn/interrupt: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
		if g, ok := got.(map[string]any)["goal"].(map[string]any); ok && g["status"] == "paused" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws}); got.(map[string]any)["goal"].(map[string]any)["status"] != "paused" {
		t.Fatalf("expected paused after interrupt, got %+v", got)
	}

	// 7. Persistence across Router restart.
	r.Close()
	r2 := New(context.Background(), bin, ws, stateDir)
	defer r2.Close()
	b, _ := json.Marshal(map[string]any{"thread_id": tid, "workspace": ws})
	persisted, handled, err := r2.Handle(context.Background(), bridge.Command{Method: "threads/goal/get", Params: b}, nil)
	if !handled || err != nil {
		t.Fatalf("persisted goal get failed: handled=%v err=%v", handled, err)
	}
	g2, _ := persisted.(map[string]any)["goal"].(map[string]any)
	if g2 == nil || g2["objective"] != "WAIT_FOR_INTERRUPT long job" || g2["status"] != "paused" {
		t.Fatalf("unexpected persisted goal: %+v", g2)
	}
}
