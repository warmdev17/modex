package main

import (
	"context"
	"encoding/json"
	"github.com/warmdev/modex/internal/bridge"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStatusOwnershipAndBusyMode(t *testing.T) {
	s := newThreadProcesses(context.Background(), nil, nil)
	p := map[string]any{"threadId": "t", "mode": "plan", "model": "model"}
	if _, err := s.Call(context.Background(), "modex/thread/status", p); err == nil || !strings.Contains(err.Error(), "session_not_owned") {
		t.Fatalf("missing owner: %v", err)
	}
	w := &threadWorker{busy: true, session: map[string]json.RawMessage{"thread": json.RawMessage(`{"id":"t"}`)}, decisions: nil}
	s.workers["t"] = w
	if _, err := s.Call(context.Background(), "modex/thread/mode", p); err == nil {
		t.Fatal("busy mode accepted")
	}
	raw, err := s.Call(context.Background(), "modex/thread/status", p)
	if err != nil || !strings.Contains(string(raw), `"token_usage":null`) {
		t.Fatalf("status %s %v", raw, err)
	}
}

func TestModeRequestHasBoundedDeadline(t *testing.T) {
	ctx, cancel := modeRequestContext(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 20*time.Second || time.Until(deadline) < 19*time.Second {
		t.Fatal("mode request is not bounded to 20 seconds")
	}
}
func TestSettingsUpdateClearsUnavailableValues(t *testing.T) {
	state := &sharedSession{settings: map[string]json.RawMessage{"thread": json.RawMessage(`{"id":"t"}`), "effort": json.RawMessage(`"high"`), "approval_policy": json.RawMessage(`"never"`), "sandbox": json.RawMessage(`"readOnly"`)}}
	updateSharedSettings(state, json.RawMessage(`{"threadSettings":{"model":"m","effort":null,"collaborationMode":{"mode":"plan"},"approvalPolicy":{"granular":{}},"sandboxPolicy":null}}`))
	for _, key := range []string{"effort", "approval_policy", "sandbox"} {
		if _, ok := state.settings[key]; ok {
			t.Fatalf("stale %s", key)
		}
	}
}

func TestReacquiredWorkerHasSessionStatus(t *testing.T) {
	t.Setenv("MODEX_SHARED_CHILD", "1")
	t.Setenv("MODEX_SHARED_INTERRUPT", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := bridge.StartProcess(ctx, os.Args[0], []string{"-test.run=^TestSharedCodexChild$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := newThreadProcesses(ctx, p, func(string, json.RawMessage) {})
	defer s.Close()
	if _, err = s.Call(ctx, "turn/start", map[string]any{"threadId": "shared", "input": []any{}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Call(ctx, "modex/thread/status", map[string]any{"threadId": "shared"}); err != nil {
		t.Fatalf("reacquired status: %v", err)
	}
}

func TestRejectedTurnLeavesWorkerIdle(t *testing.T) {
	t.Setenv("MODEX_SHARED_CHILD", "1")
	t.Setenv("MODEX_REJECT_TURN", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := bridge.StartProcess(ctx, os.Args[0], []string{"-test.run=^TestSharedCodexChild$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := newThreadProcesses(ctx, p, func(string, json.RawMessage) {})
	defer s.Close()
	if _, err = s.Call(ctx, "turn/start", map[string]any{"threadId": "shared"}); err == nil {
		t.Fatal("expected rejection")
	}
	if s.workers["shared"].busy {
		t.Fatal("definitive rejection left worker busy")
	}
}

func TestSessionUnloadNotifications(t *testing.T) {
	for _, tc := range []struct {
		method, raw string
		expected    bool
	}{
		{"thread/status/changed", `{"threadId":"t","status":{"type":"notLoaded"}}`, true},
		{"thread/status/changed", `{"threadId":"t","status":{"type":"idle"}}`, false},
		{"thread/archived", `{"threadId":"t"}`, true}, {"thread/closed", `{"threadId":"t"}`, true},
	} {
		if invalidatesSession(tc.method, json.RawMessage(tc.raw)) != tc.expected {
			t.Fatalf("incorrect invalidation: %s %s", tc.method, tc.raw)
		}
	}
}

func TestSubagentUsageChild(t *testing.T) {
	if os.Getenv("MODEX_SUBAGENT_USAGE_CHILD") != "1" {
		return
	}
	d, e := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var r struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	for d.Decode(&r) == nil {
		if r.Method == "initialized" {
			continue
		}
		switch r.Method {
		case "initialize":
			_ = e.Encode(map[string]any{"id": r.ID, "result": map[string]string{"userAgent": "subagent-test", "platformFamily": "unix", "platformOs": "linux"}})
		case "thread/resume":
			_ = e.Encode(map[string]any{"id": r.ID, "result": map[string]any{
				"thread": map[string]any{"id": "parent", "cwd": "/work", "status": map[string]string{"type": "idle"}},
				"model":  "parent-model",
				"effort": "high",
			}})
		case "turn/start":
			_ = e.Encode(map[string]any{"id": r.ID, "result": map[string]any{"turn": map[string]string{"id": "turn-1", "status": "inProgress"}}})
			_ = e.Encode(map[string]any{"method": "thread/tokenUsage/updated", "params": map[string]any{
				"threadId":   "parent",
				"tokenUsage": map[string]any{"last": map[string]any{"totalTokens": 50000}, "modelContextWindow": 200000},
			}})
			_ = e.Encode(map[string]any{"method": "thread/tokenUsage/updated", "params": map[string]any{
				"threadId":   "subagent-1",
				"tokenUsage": map[string]any{"last": map[string]any{"totalTokens": 1200}, "modelContextWindow": 200000},
			}})
			_ = e.Encode(map[string]any{"method": "thread/tokenUsage/updated", "params": map[string]any{
				"tokenUsage": map[string]any{"last": map[string]any{"totalTokens": 999}, "modelContextWindow": 200000},
			}})
			_ = e.Encode(map[string]any{"method": "thread/settings/updated", "params": map[string]any{
				"threadId":       "parent",
				"threadSettings": map[string]any{"model": "parent-model-v2", "effort": "medium"},
			}})
			_ = e.Encode(map[string]any{"method": "thread/settings/updated", "params": map[string]any{
				"threadId":       "subagent-1",
				"threadSettings": map[string]any{"model": "subagent-model", "effort": "low"},
			}})
			_ = e.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{
				"threadId": "parent",
				"turn":     map[string]string{"id": "turn-1", "status": "completed"},
			}})
		default:
			_ = e.Encode(map[string]any{"id": r.ID, "result": map[string]any{}})
		}
	}
	os.Exit(0)
}

func TestWorkerIgnoresSubagentUsageAndSettingsNotifications(t *testing.T) {
	t.Setenv("MODEX_SUBAGENT_USAGE_CHILD", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := bridge.StartProcess(ctx, os.Args[0], []string{"-test.run=^TestSubagentUsageChild$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	completed := make(chan struct{}, 1)
	s := newThreadProcesses(ctx, p, func(method string, _ json.RawMessage) {
		if method == "turn/completed" {
			select {
			case completed <- struct{}{}:
			default:
			}
		}
	})
	defer s.Close()
	if _, err := s.Call(ctx, "thread/resume", map[string]any{"threadId": "parent"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Call(ctx, "turn/start", map[string]any{"threadId": "parent", "input": []any{}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-completed:
	case <-time.After(3 * time.Second):
		t.Fatal("missing turn/completed notification")
	}
	raw, err := s.Call(ctx, "modex/thread/status", map[string]any{"threadId": "parent"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var status struct {
		Session struct {
			Model  string `json:"model"`
			Effort string `json:"effort"`
		} `json:"session"`
		TokenUsage struct {
			Last struct {
				TotalTokens int64 `json:"totalTokens"`
			} `json:"last"`
			ModelContextWindow int64 `json:"modelContextWindow"`
		} `json:"token_usage"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatalf("unmarshal status %s: %v", raw, err)
	}
	if status.TokenUsage.Last.TotalTokens != 50000 || status.TokenUsage.ModelContextWindow != 200000 {
		t.Fatalf("parent usage overwritten by subagent: %s", raw)
	}
	if status.Session.Model != "parent-model-v2" || status.Session.Effort != "medium" {
		t.Fatalf("parent session settings overwritten by subagent: %s", raw)
	}
}
