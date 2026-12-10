package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/orchestrator"
	"github.com/warmdev/modex/internal/runtime"
)

type fakeOrchAdapter struct {
	id          string
	label       string
	prefix      string
	attachOrder int
	ready       bool
	mu          sync.Mutex
	seq         int
	interrupted []string
	onTurnStart func(ctx context.Context, threadID, prompt string, emit func(string, json.RawMessage))
}

func (f *fakeOrchAdapter) Descriptor() runtime.Descriptor {
	return runtime.Descriptor{ID: f.id, Label: f.label, AttachOrder: f.attachOrder}
}

func (f *fakeOrchAdapter) Readiness(context.Context, string) map[string]any {
	return map[string]any{"id": f.id, "label": f.label, "ready": f.ready}
}

func (f *fakeOrchAdapter) Warmup() {}
func (f *fakeOrchAdapter) Close()  {}
func (f *fakeOrchAdapter) MatchesThread(id string) bool {
	return f.prefix == "" || strings.HasPrefix(id, f.prefix)
}
func (f *fakeOrchAdapter) IsSubagentThread(string) bool { return false }
func (f *fakeOrchAdapter) MatchesDecision(string) bool  { return false }
func (f *fakeOrchAdapter) PrepareDiscovery(map[string]json.RawMessage, string) (string, func(context.Context, bool) (any, error)) {
	return "", nil
}
func (f *fakeOrchAdapter) ListThreads(context.Context, map[string]json.RawMessage, string, func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []any{}}, nil
}
func (f *fakeOrchAdapter) ListModels(context.Context, string, map[string]json.RawMessage, func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []map[string]any{{"id": f.id + "-default", "isDefault": true}}}, nil
}

func (f *fakeOrchAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	switch cmd.Method {
	case "threads/start":
		f.mu.Lock()
		f.seq++
		tid := f.prefix + "thr-" + string(rune('a'+f.seq-1))
		f.mu.Unlock()
		return map[string]any{"thread": map[string]any{"id": tid, "agent": f.id}}, true, nil
	case "turn/start":
		var p struct {
			ThreadID string `json:"thread_id"`
			Text     string `json:"text"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		if f.onTurnStart != nil {
			go f.onTurnStart(ctx, p.ThreadID, p.Text, emit)
		}
		return map[string]any{"turn": map[string]any{"id": "turn-1", "status": "inProgress"}}, true, nil
	case "turn/interrupt":
		var p struct {
			ThreadID string `json:"thread_id"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		f.mu.Lock()
		f.interrupted = append(f.interrupted, p.ThreadID)
		f.mu.Unlock()
		return map[string]any{}, true, nil
	case "threads/read":
		return map[string]any{"thread": map[string]any{"turns": []any{
			map[string]any{"items": []any{
				map[string]any{"type": "agentMessage", "text": "Latest plan from single-agent chat"},
			}},
		}}}, true, nil
	}
	return nil, false, nil
}

func TestHostOrchestratorDoor1Door2BusyGuardAndTapIsolation(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	enricher := newNotificationContextEnricher(convs)

	var outMu sync.Mutex
	var emittedEvents []string
	var completedTurnPayload string
	rawEmit := func(method string, params json.RawMessage) {
		outMu.Lock()
		emittedEvents = append(emittedEvents, method)
		if method == "turn/completed" {
			completedTurnPayload = string(params)
		}
		outMu.Unlock()
	}

	reg := runtime.NewRegistry()
	codexAd := &fakeOrchAdapter{
		id: "codex", label: "Codex", attachOrder: 10, ready: true,
		onTurnStart: func(_ context.Context, tid, _ string, emit func(string, json.RawMessage)) {
			emit("item/agentMessage/delta", mustJSON(map[string]any{"threadId": tid, "turnId": "t1", "delta": "1. Plan\n2. Ship"}))
			emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "t1", "status": "completed"}}))
		},
	}
	claudeAd := &fakeOrchAdapter{
		id: "claude", label: "Claude Code", prefix: "cc:", attachOrder: 28, ready: true,
		onTurnStart: func(_ context.Context, tid, prompt string, emit func(string, json.RawMessage)) {
			if strings.Contains(prompt, "REVIEWER") {
				emit("item/agentMessage/delta", mustJSON(map[string]any{"threadId": tid, "turnId": "t1", "delta": "LGTM\nVERDICT: APPROVED"}))
			} else {
				emit("item/agentMessage/delta", mustJSON(map[string]any{"threadId": tid, "turnId": "t1", "delta": "Code done"}))
			}
			emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "t1", "status": "completed"}}))
		},
	}
	reg.Register(codexAd)
	reg.Register(claudeAd)

	var hostEmit func(string, json.RawMessage)
	ao := newAccountsOrchestratorHost(stateDir, &hostRuntimeOptions{
		LookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
		RunCommand: func(_ context.Context, binary string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			if strings.Contains(binary, "codex") {
				return []byte("Logged in using ChatGPT\n"), nil, 0, nil
			}
			return []byte(`{"loggedIn":true,"email":"dev@example.com"}`), nil, 0, nil
		},
	}, ws, "claude", "opencode", reg, nil, nil, nil, func(method string, payload any) {
		if hostEmit != nil {
			hostEmit(method, mustJSON(payload))
		}
	})
	defer ao.Close()

	wrappedEmit := ao.WrapEmit(enricher.WrapEmit(rawEmit))
	hostEmit = wrappedEmit
	pendingCheck := func(string) bool { return false }
	ao.attachOrchestratorServices(convs, coord, pendingCheck, enricher, func() func(string, json.RawMessage) { return wrappedEmit })

	// Save orchestrator config explicitly across codex & claude.
	_, err = ao.Handle(context.Background(), bridge.Command{
		ID: 1, Method: "orchestrator/config/set",
		Params: mustJSON(map[string]any{
			"workspace": ws,
			"roles": map[string]any{
				"planner":     map[string]any{"agent": "codex"},
				"implementer": map[string]any{"agent": "claude"},
				"reviewer":    map[string]any{"agent": "claude"},
				"deployer":    map[string]any{"agent": "codex"},
			},
			"worktree_isolation":      false,
			"require_plan_approval":   true,
			"require_deploy_approval": false,
		}),
	})
	if err != nil {
		t.Fatalf("orchestrator/config/set failed: %v", err)
	}

	// 1. Door 1: fresh neutral conversation
	res1, err := ao.Handle(context.Background(), bridge.Command{
		ID: 2, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{"goal": "Build Door 1 test", "workspace": ws}),
	})
	if err != nil {
		t.Fatalf("Door 1 orchestrator/run/start failed: %v", err)
	}
	run1Map := res1.(map[string]any)["run"].(orchestrator.Run)
	if run1Map.EntryMode != "new" || !strings.HasPrefix(run1Map.ConversationID, "conv_") {
		t.Fatalf("unexpected Door 1 run metadata: %+v", run1Map)
	}

	// Wait for awaiting_plan_approval
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := ao.runStore.Get(run1Map.ID)
		if got.Status == orchestrator.RunAwaitingPlanApproval {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	atPlan, _ := ao.runStore.Get(run1Map.ID)
	if atPlan.Status != orchestrator.RunAwaitingPlanApproval {
		t.Fatalf("expected awaiting_plan_approval, got %+v", atPlan)
	}

	// Approve plan and let implementer -> reviewer -> deployer complete
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 3, Method: "orchestrator/run/approve",
		Params: mustJSON(map[string]any{"run_id": run1Map.ID, "action": "approve"}),
	}); err != nil {
		t.Fatalf("orchestrator/run/approve failed: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := ao.runStore.Get(run1Map.ID)
		if got.Status == orchestrator.RunCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	completed1, _ := ao.runStore.Get(run1Map.ID)
	if completed1.Status != orchestrator.RunCompleted || len(completed1.Steps) != 4 {
		t.Fatalf("expected completed Door 1 run with 4 steps, got status=%s steps=%d err=%q", completed1.Status, len(completed1.Steps), completed1.Error)
	}

	outMu.Lock()
	if !strings.Contains(completedTurnPayload, `"is_subagent":true`) {
		t.Fatalf("expected internal orchestrator turn/completed tagged is_subagent:true, got %s", completedTurnPayload)
	}
	outMu.Unlock()

	// Normal single-agent tap non-interference check: unrelated thread turn/completed goes out WITHOUT is_subagent:true
	wrappedEmit("turn/completed", mustJSON(map[string]any{"threadId": "unrelated-single-chat", "turn": map[string]any{"id": "u1", "status": "completed"}}))
	outMu.Lock()
	if strings.Contains(completedTurnPayload, `"is_subagent":true`) {
		t.Fatalf("expected normal single chat turn/completed not tagged is_subagent, got %s", completedTurnPayload)
	}
	outMu.Unlock()

	// 2. Door 2: Busy guard rejects handoff while existing thread is running
	singleConv, err := convs.EnsureForThread("cc:single-1", "claude", ws, "Single Chat")
	if err != nil {
		t.Fatal(err)
	}
	coord.StartInWorkspace("cc:single-1", "claude", "turn-busy", ws, time.Now())
	_, busyErr := ao.Handle(context.Background(), bridge.Command{
		ID: 4, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{"goal": "Handoff", "source_thread_id": "cc:single-1", "workspace": ws}),
	})
	if busyErr == nil || !strings.Contains(busyErr.Error(), "current turn") {
		t.Fatalf("expected busy handoff rejection, got %v", busyErr)
	}

	// Idle Door 2 handoff preserves existing conv_ ID & extracts assistant plan summary
	coord.Complete("cc:single-1", "turn-busy", "completed")
	res2, err := ao.Handle(context.Background(), bridge.Command{
		ID: 5, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{
			"goal":             "Execute approved plan",
			"source_thread_id": "cc:single-1",
			"workspace":        ws,
			"skip_planner":     true,
		}),
	})
	if err != nil {
		t.Fatalf("Door 2 handoff failed: %v", err)
	}
	run2 := res2.(map[string]any)["run"].(orchestrator.Run)
	if run2.EntryMode != "handoff" || run2.ConversationID != singleConv.ID || run2.Brief.PlanSummary != "Latest plan from single-agent chat" {
		t.Fatalf("unexpected Door 2 run metadata: %+v", run2)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := ao.runStore.Get(run2.ID)
		if got.Status == orchestrator.RunCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	listRes, err := ao.Handle(context.Background(), bridge.Command{ID: 6, Method: "orchestrator/run/list", Params: mustJSON(map[string]any{"workspace": ws})})
	if err != nil {
		t.Fatalf("run/list failed: %v", err)
	}
	runsList := listRes.(map[string]any)["data"].([]orchestrator.Run)
	if len(runsList) != 2 {
		t.Fatalf("expected 2 runs listed, got %d", len(runsList))
	}
	if _, err := ao.Handle(context.Background(), bridge.Command{ID: 7, Method: "orchestrator/run/get", Params: mustJSON(map[string]any{"run_id": run2.ID})}); err != nil {
		t.Fatalf("run/get failed: %v", err)
	}
	if _, err := ao.Handle(context.Background(), bridge.Command{ID: 8, Method: "orchestrator/run/cleanup", Params: mustJSON(map[string]any{"run_id": run2.ID})}); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("run/cleanup failed: %v", err)
	}
}
