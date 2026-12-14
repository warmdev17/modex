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

func writeGoalFakeClaude(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("python shebang fixture requires POSIX execution")
	}
	script := filepath.Join(dir, "fake-claude-goal")
	body := `#!/usr/bin/env python3
import sys, json, os, time

args = sys.argv[1:]
if len(args) >= 2 and args[0] == "auth" and args[1] == "status":
    print(json.dumps({"loggedIn": True, "authMethod": "api_key", "projectsDirectory": os.environ.get("FAKE_CLAUDE_PROJECTS_DIR", "")}))
    sys.exit(0)

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

turn_num = 0
for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    t_type = msg.get("type")
    if t_type == "control_request":
        rid = msg.get("request_id")
        sub = msg.get("request", {}).get("subtype")
        if sub == "initialize":
            emit({
                "type": "control_response",
                "response": {
                    "subtype": "success",
                    "request_id": rid,
                    "response": {
                        "claude_code_version": "2.1.332",
                        "models": [{"value": "default", "resolvedModel": "claude-opus-5-5", "displayName": "Default"}],
                        "commands": [],
                    },
                },
            })
        elif sub == "interrupt":
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"still_queued": []}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 50, "result": "Stopped"})
    elif t_type == "user":
        turn_num += 1
        blocks = msg.get("message", {}).get("content", [])
        text = " ".join(b.get("text", "") for b in blocks if isinstance(b, dict) and b.get("type") == "text")
        if "WAIT_FOR_INTERRUPT" in text:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Working..."}}})
            continue
        reply = f"Step {turn_num} progress"
        if "COMPLETE_ON_2" in text and turn_num >= 2:
            reply = "All verified. [GOAL_COMPLETE]"
        elif "BUDGET_TEST" in text and turn_num >= 2:
            reply = "Budget increased and finished. [GOAL_COMPLETE]"
        emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
        emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": reply}}})
        emit({
            "type": "result",
            "subtype": "success",
            "is_error": False,
            "duration_ms": 1200,
            "result": reply,
            "usage": {"input_tokens": 300, "output_tokens": 200},
        })
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestGoalsLifecycleContinuationBudgetInterruptAndBridgeEncoding(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()
	binDir := t.TempDir()
	pdir := t.TempDir()
	bin := writeGoalFakeClaude(t, binDir)
	t.Setenv("FAKE_CLAUDE_PROJECTS_DIR", pdir)

	r := New(context.Background(), bin, ws, stateDir)
	r.SetProjectsDir(pdir)
	defer r.Close()

	var (
		mu          sync.Mutex
		goalUpdates []string
		completeCh  = make(chan string, 16)
		deltaCh     = make(chan string, 16)
	)
	emit := func(method string, raw json.RawMessage) {
		if _, err := bridge.EncodeEvent(method, raw); err != nil {
			t.Errorf("bridge.EncodeEvent(%s) failed: %v (raw=%s)", method, err, string(raw))
		}
		if method == "thread/goal/updated" {
			var ev struct {
				Goal struct {
					Status string `json:"status"`
				} `json:"goal"`
			}
			_ = json.Unmarshal(raw, &ev)
			mu.Lock()
			goalUpdates = append(goalUpdates, ev.Goal.Status)
			mu.Unlock()
			completeCh <- ev.Goal.Status
		}
		if method == "item/agentMessage/delta" {
			if strings.Contains(string(raw), "Working...") {
				deltaCh <- string(raw)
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

	// 1. Validation & autonomous continuation until [GOAL_COMPLETE].
	startRes, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	tid := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Empty / null validation checks.
	if _, err := call("threads/goal/set", map[string]any{"thread_id": tid, "workspace": ws}); err == nil {
		t.Fatal("expected empty goal update error")
	}
	if _, err := call("threads/goal/set", map[string]any{"thread_id": tid, "workspace": ws, "objective": "ok", "token_budget": nil}); err == nil {
		t.Fatal("expected null token_budget error")
	}
	if _, err := call("threads/goal/set", map[string]any{"thread_id": tid, "workspace": ws, "objective": "ok", "status": "bogus"}); err == nil {
		t.Fatal("expected invalid status error")
	}

	// Create active goal -> auto turns 1 and 2 -> complete.
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id": tid,
		"workspace": ws,
		"objective": "COMPLETE_ON_2 ship feature",
	}); err != nil {
		t.Fatalf("threads/goal/set: %v", err)
	}

	deadline := time.After(6 * time.Second)
	for {
		select {
		case st := <-completeCh:
			if st == "complete" {
				goto completedGoal
			}
		case <-deadline:
			t.Fatalf("timed out waiting for goal complete; updates=%v", goalUpdates)
		}
	}
completedGoal:
	getRes, err := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	g := getRes.(map[string]any)["goal"].(map[string]any)
	if g["status"] != "complete" || g["tokens_used"].(int64) != 1000 {
		t.Fatalf("expected complete goal with 1000 tokens used, got %+v", g)
	}

	// Verify goal persists across Router reload.
	r2 := New(context.Background(), bin, ws, stateDir)
	r2.SetProjectsDir(pdir)
	rawGet, _ := json.Marshal(map[string]any{"thread_id": tid, "workspace": ws})
	res2, _, err := r2.Handle(context.Background(), bridge.Command{Method: "threads/goal/get", Params: rawGet}, nil)
	r2.Close()
	if err != nil {
		t.Fatal(err)
	}
	if res2.(map[string]any)["goal"].(map[string]any)["status"] != "complete" {
		t.Fatalf("expected persisted goal status=complete, got %+v", res2)
	}

	// Clear goal.
	if _, err := call("threads/goal/clear", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("threads/goal/clear: %v", err)
	}
	afterClear, err := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
	if err != nil || afterClear.(map[string]any)["goal"] != nil {
		t.Fatalf("expected nil goal after clear, got %+v err=%v", afterClear, err)
	}

	// 2. Token budget enforcement -> budgetLimited -> reject low resume -> increase budget & complete.
	startRes2, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	tid2 := startRes2.(map[string]any)["thread"].(map[string]any)["id"].(string)
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id":    tid2,
		"workspace":    ws,
		"objective":    "BUDGET_TEST task",
		"token_budget": 400,
	}); err != nil {
		t.Fatal(err)
	}
	deadline = time.After(6 * time.Second)
	for {
		select {
		case st := <-completeCh:
			if st == "budgetLimited" {
				goto budgetHit
			}
		case <-deadline:
			t.Fatalf("timed out waiting for budgetLimited; updates=%v", goalUpdates)
		}
	}
budgetHit:
	if _, err := call("threads/goal/set", map[string]any{"thread_id": tid2, "workspace": ws, "status": "active"}); err == nil {
		t.Fatal("expected resume without raising token_budget to fail")
	}
	if _, err := call("threads/goal/set", map[string]any{"thread_id": tid2, "workspace": ws, "token_budget": 2000, "status": "active"}); err != nil {
		t.Fatalf("expected budget increase + resume to succeed, got %v", err)
	}
	deadline = time.After(6 * time.Second)
	for {
		select {
		case st := <-completeCh:
			if st == "complete" {
				goto budgetDone
			}
		case <-deadline:
			t.Fatalf("timed out waiting for resumed budget goal complete")
		}
	}
budgetDone:

	// 3. Interrupt during active goal pauses the goal cleanly even if CLI returns subtype=success.
	startRes3, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	tid3 := startRes3.(map[string]any)["thread"].(map[string]any)["id"].(string)
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id": tid3,
		"workspace": ws,
		"objective": "WAIT_FOR_INTERRUPT long task",
	}); err != nil {
		t.Fatal(err)
	}
	// Wait for working delta so turn is live.
	select {
	case <-deltaCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for WAIT_FOR_INTERRUPT turn to start")
	}
	if _, err := call("turn/interrupt", map[string]any{"thread_id": tid3, "workspace": ws}); err != nil {
		t.Fatalf("turn/interrupt on active goal: %v", err)
	}
	deadline = time.After(5 * time.Second)
	for {
		select {
		case st := <-completeCh:
			if st == "paused" {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for paused goal after interrupt")
		}
	}
}
