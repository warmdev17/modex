package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/orchestrator"
	"github.com/warmdev/modex/internal/runtime"
)

type fakeOrchAdapter struct {
	id              string
	label           string
	prefix          string
	attachOrder     int
	ready           bool
	mu              sync.Mutex
	seq             int
	interrupted     []string
	interruptedTurn []string
	busyThreads     map[string]bool
	omitTurnStartID bool
	onThreadsStart  func()
	onThreadsResume func(threadID string) error
	onThreadsRead   func(threadID string) (any, error)
	onThreadsStatus func(threadID string) (any, error)
	onTurnStart     func(ctx context.Context, threadID, prompt string, emit func(string, json.RawMessage))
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

func (f *fakeOrchAdapter) IsThreadBusy(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.busyThreads != nil && f.busyThreads[id]
}

func (f *fakeOrchAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	switch cmd.Method {
	case "threads/start":
		if f.onThreadsStart != nil {
			f.onThreadsStart()
		}
		f.mu.Lock()
		f.seq++
		tid := f.prefix + "thr-" + string(rune('a'+f.seq-1))
		f.mu.Unlock()
		return map[string]any{"thread": map[string]any{"id": tid, "agent": f.id}}, true, nil
	case "threads/resume":
		var p struct {
			ThreadID string `json:"thread_id"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		if f.onThreadsResume != nil {
			if err := f.onThreadsResume(p.ThreadID); err != nil {
				return nil, true, err
			}
			return map[string]any{"thread": map[string]any{"id": p.ThreadID, "agent": f.id}}, true, nil
		}
		return nil, false, nil
	case "threads/status":
		var p struct {
			ThreadID string `json:"thread_id"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		if f.onThreadsStatus != nil {
			res, err := f.onThreadsStatus(p.ThreadID)
			return res, true, err
		}
		return nil, false, nil
	case "turn/start":
		var p struct {
			ThreadID string `json:"thread_id"`
			Text     string `json:"text"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		if f.onTurnStart != nil {
			go f.onTurnStart(ctx, p.ThreadID, p.Text, emit)
		}
		if f.omitTurnStartID {
			return map[string]any{"turn": map[string]any{"status": "inProgress"}}, true, nil
		}
		return map[string]any{"turn": map[string]any{"id": "turn-1", "status": "inProgress"}}, true, nil
	case "turn/interrupt":
		var p struct {
			ThreadID string `json:"thread_id"`
			TurnID   string `json:"turn_id"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		f.mu.Lock()
		f.interrupted = append(f.interrupted, p.ThreadID)
		f.interruptedTurn = append(f.interruptedTurn, p.TurnID)
		f.mu.Unlock()
		return map[string]any{}, true, nil
	case "threads/read":
		var p struct {
			ThreadID string `json:"thread_id"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		if f.onThreadsRead != nil {
			res, err := f.onThreadsRead(p.ThreadID)
			if err != nil {
				return nil, true, err
			}
			return res, true, nil
		}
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

func TestOrchestratorTapTurnStartedDecisionResolvedWithoutThreadIDAndOrchStepFlags(t *testing.T) {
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

	type capturedEvent struct {
		method string
		params map[string]any
	}
	var outMu sync.Mutex
	var events []capturedEvent
	rawEmit := func(method string, params json.RawMessage) {
		var m map[string]any
		_ = json.Unmarshal(params, &m)
		outMu.Lock()
		events = append(events, capturedEvent{method: method, params: m})
		outMu.Unlock()
	}

	var ao *accountsOrchestratorHost
	stepNum := 0
	var stepMu sync.Mutex
	allowFinish := make(chan struct{})
	cancelStepStarted := make(chan struct{})

	reg := runtime.NewRegistry()
	codexAd := &fakeOrchAdapter{
		id: "codex", label: "Codex", attachOrder: 10, ready: true,
		omitTurnStartID: true,
		onTurnStart: func(ctx context.Context, tid, _ string, emit func(string, json.RawMessage)) {
			stepMu.Lock()
			stepNum++
			cur := stepNum
			stepMu.Unlock()

			if cur == 1 {
				emit("thread/started", mustJSON(map[string]any{"thread": map[string]any{"id": tid, "cwd": ws}}))
				emit("turn/started", mustJSON(map[string]any{"thread_id": tid, "turn": map[string]any{"id": "turn-early-42"}}))

				// Wait until Runner populated Step.TurnID from turn/started.
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					runs := ao.runStore.List(ws, "")
					if len(runs) > 0 && len(runs[0].Steps) > 0 && runs[0].Steps[0].TurnID == "turn-early-42" {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}

				emit("decision/required", mustJSON(map[string]any{
					"decision_id": "dec-no-tid",
					"thread_id":   tid,
					"turn_id":     "turn-early-42",
					"method":      "item/commandExecution/requestApproval",
				}))

				deadline = time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					runs := ao.runStore.List(ws, "")
					if len(runs) > 0 && runs[0].Status == orchestrator.RunWaitingDecision {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}

				// Emit decision/resolved WITHOUT thread_id or threadId (matching real host adapters).
				emit("decision/resolved", mustJSON(map[string]any{"decision_id": "dec-no-tid"}))

				deadline = time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					runs := ao.runStore.List(ws, "")
					if len(runs) > 0 && runs[0].Status == orchestrator.RunRunning {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}

				emit("error", mustJSON(map[string]any{
					"threadId":  tid,
					"turnId":    "turn-early-42",
					"willRetry": true,
					"error":     map[string]any{"message": "transient warning"},
				}))
				emit("item/agentMessage/delta", mustJSON(map[string]any{"thread_id": tid, "turn_id": "turn-early-42", "delta": "Implemented\nVERDICT: APPROVED"}))
				emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "turn-early-42", "status": "completed"}}))
				return
			}
			if cur == 2 {
				emit("item/agentMessage/delta", mustJSON(map[string]any{"threadId": tid, "turnId": "t-rev", "delta": "LGTM\nVERDICT: APPROVED"}))
				emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "t-rev", "status": "completed"}}))
				return
			}
			// Run 2 cancel test: emit turn/started then wait for cancellation.
			emit("turn/started", mustJSON(map[string]any{"threadId": tid, "turnId": "turn-cancel-77"}))
			close(cancelStepStarted)
			select {
			case <-ctx.Done():
				emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "turn-cancel-77", "status": "interrupted"}}))
			case <-allowFinish:
				emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "turn-cancel-77", "status": "completed"}}))
			}
		},
	}
	reg.Register(codexAd)

	var hostEmit func(string, json.RawMessage)
	ao = newAccountsOrchestratorHost(stateDir, &hostRuntimeOptions{
		LookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
		RunCommand: func(_ context.Context, _ string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			return []byte("Logged in using ChatGPT\n"), nil, 0, nil
		},
	}, ws, "claude", "opencode", reg, nil, nil, nil, func(method string, payload any) {
		if hostEmit != nil {
			hostEmit(method, mustJSON(payload))
		}
	})
	defer ao.Close()

	wrappedEmit := ao.WrapEmit(enricher.WrapEmit(rawEmit))
	hostEmit = wrappedEmit
	ao.attachOrchestratorServices(convs, coord, func(string) bool { return false }, enricher, func() func(string, json.RawMessage) { return wrappedEmit })

	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 1, Method: "orchestrator/config/set",
		Params: mustJSON(map[string]any{
			"workspace": ws,
			"roles": map[string]any{
				"planner":     map[string]any{"agent": "codex"},
				"implementer": map[string]any{"agent": "codex"},
				"reviewer":    map[string]any{"agent": "codex"},
				"deployer":    map[string]any{"agent": "codex"},
			},
			"worktree_isolation":      false,
			"require_plan_approval":   false,
			"require_deploy_approval": false,
		}),
	}); err != nil {
		t.Fatalf("config/set failed: %v", err)
	}

	res, err := ao.Handle(context.Background(), bridge.Command{
		ID: 2, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{
			"goal":          "Verify tap turn/started and decision/resolved",
			"workspace":     ws,
			"skip_planner":  true,
			"skip_deployer": true,
		}),
	})
	if err != nil {
		t.Fatalf("run/start failed: %v", err)
	}
	run1 := res.(map[string]any)["run"].(orchestrator.Run)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := ao.runStore.Get(run1.ID)
		if got.Status == orchestrator.RunCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	got1, _ := ao.runStore.Get(run1.ID)
	if got1.Status != orchestrator.RunCompleted {
		t.Fatalf("expected run1 completed, got %s err=%q", got1.Status, got1.Error)
	}
	if got1.Steps[0].TurnID != "turn-early-42" {
		t.Fatalf("expected turn-early-42 captured from turn/started, got %q", got1.Steps[0].TurnID)
	}

	// Verify status flipped WaitingDecision -> Running when decision/resolved arrived without thread_id,
	// AND verify is_orch_step vs is_subagent flags on all emitted events.
	var sawWaiting, sawResumedRunning bool
	gotMethods := map[string]map[string]any{}
	outMu.Lock()
	for _, ev := range events {
		if ev.method == "orchestrator/run/updated" {
			if runObj, ok := ev.params["run"].(map[string]any); ok && runObj["id"] == run1.ID {
				switch runObj["status"] {
				case string(orchestrator.RunWaitingDecision):
					sawWaiting = true
				case string(orchestrator.RunRunning):
					if sawWaiting {
						sawResumedRunning = true
					}
				}
			}
			continue
		}
		gotMethods[ev.method] = ev.params
	}
	outMu.Unlock()

	if !sawWaiting || !sawResumedRunning {
		t.Fatalf("expected run to transition WaitingDecision (%v) -> Running (%v) on decision/resolved without thread_id", sawWaiting, sawResumedRunning)
	}
	for _, m := range []string{"thread/started", "turn/started", "decision/required", "decision/resolved", "error", "turn/completed"} {
		p, ok := gotMethods[m]
		if !ok {
			t.Fatalf("expected %s event emitted", m)
		}
		if p["is_orch_step"] != true {
			t.Fatalf("expected %s stamped is_orch_step=true, got %+v", m, p)
		}
		if m == "turn/completed" {
			if p["is_subagent"] != true {
				t.Fatalf("expected turn/completed to keep is_subagent=true, got %+v", p)
			}
		} else if _, hasSub := p["is_subagent"]; hasSub {
			t.Fatalf("%s must NOT be stamped is_subagent for orch step, got %+v", m, p)
		}
	}

	// Verify bridge.EncodeEvent round-trip preserves is_orch_step:true on error events.
	wireErr, err := bridge.EncodeEvent("error", mustJSON(gotMethods["error"]))
	if err != nil {
		t.Fatalf("bridge.EncodeEvent(error): %v", err)
	}
	if !strings.Contains(string(wireErr), `"is_orch_step":true`) {
		t.Fatalf("expected bridge.EncodeEvent(error) to preserve is_orch_step=true, got %s", string(wireErr))
	}

	// Verify Cancel passes turn-cancel-77 captured from turn/started (when turn/start omitted turn ID).
	res2, err := ao.Handle(context.Background(), bridge.Command{
		ID: 3, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{
			"goal":          "Cancel mid-step using turn/started id",
			"workspace":     ws,
			"skip_planner":  true,
			"skip_deployer": true,
		}),
	})
	if err != nil {
		t.Fatalf("run2 start failed: %v", err)
	}
	run2 := res2.(map[string]any)["run"].(orchestrator.Run)
	<-cancelStepStarted
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := ao.runStore.Get(run2.ID)
		if len(got.Steps) > 0 && got.Steps[0].TurnID == "turn-cancel-77" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 4, Method: "orchestrator/run/cancel",
		Params: mustJSON(map[string]any{"run_id": run2.ID}),
	}); err != nil {
		t.Fatalf("run/cancel failed: %v", err)
	}
	codexAd.mu.Lock()
	turns := append([]string(nil), codexAd.interruptedTurn...)
	codexAd.mu.Unlock()
	if len(turns) == 0 || turns[len(turns)-1] != "turn-cancel-77" {
		t.Fatalf("expected turn/interrupt with turn-cancel-77 from turn/started, got %v", turns)
	}
}

func TestOrchestratorDoor2BusyAdapterUnknownSourceAndDoor1Rollback(t *testing.T) {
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

	reg := runtime.NewRegistry()
	codexAd := &fakeOrchAdapter{
		id: "codex", label: "Codex", attachOrder: 10, ready: true,
		onThreadsRead: func(threadID string) (any, error) {
			if threadID == "fabricated-unknown-999" {
				return nil, errors.New("thread not found")
			}
			return map[string]any{"thread": map[string]any{"turns": []any{}}}, nil
		},
		onTurnStart: func(_ context.Context, tid, _ string, emit func(string, json.RawMessage)) {
			emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "t1", "status": "completed"}}))
		},
	}
	claudeAd := &fakeOrchAdapter{
		id: "claude", label: "Claude Code", prefix: "cc:", attachOrder: 28, ready: true,
		busyThreads: map[string]bool{"cc:busy-adapter": true},
	}
	reg.Register(codexAd)
	reg.Register(claudeAd)

	ao := newAccountsOrchestratorHost(stateDir, &hostRuntimeOptions{
		LookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
		RunCommand: func(_ context.Context, _ string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			return []byte("Logged in\n"), nil, 0, nil
		},
	}, ws, "claude", "opencode", reg, nil, nil, nil, nil)
	defer ao.Close()
	ao.attachOrchestratorServices(convs, coord, func(string) bool { return false }, enricher, nil)

	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 1, Method: "orchestrator/config/set",
		Params: mustJSON(map[string]any{
			"workspace": ws,
			"roles": map[string]any{
				"planner":     map[string]any{"agent": "codex"},
				"implementer": map[string]any{"agent": "codex"},
				"reviewer":    map[string]any{"agent": "codex"},
				"deployer":    map[string]any{"agent": "codex"},
			},
			"worktree_isolation": false,
		}),
	}); err != nil {
		t.Fatalf("config/set: %v", err)
	}

	// 1. Busy adapter check (IsThreadBusy == true even when coord is idle)
	if _, err := convs.EnsureForThread("cc:busy-adapter", "claude", ws, "Busy Adapter"); err != nil {
		t.Fatal(err)
	}
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 2, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{"goal": "Handoff", "source_thread_id": "cc:busy-adapter", "workspace": ws}),
	}); err == nil || !strings.Contains(err.Error(), "current turn") {
		t.Fatalf("expected busy adapter rejection, got %v", err)
	}

	// 2. Fabricated unknown source_thread_id fails without creating a conv_ record
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 3, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{"goal": "Handoff unknown", "source_thread_id": "fabricated-unknown-999", "workspace": ws}),
	}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected unknown source thread rejection, got %v", err)
	}
	if _, ok := convs.Get("fabricated-unknown-999"); ok {
		t.Fatal("fabricated unknown thread must not be persisted into conversation store")
	}

	// 2b. Sibling active turn in same workspace blocks when worktree_isolation=false
	if _, err := convs.EnsureForThread("cc:idle-src", "claude", ws, "Idle Src"); err != nil {
		t.Fatal(err)
	}
	coord.StartInWorkspace("cc:sibling-active", "claude", "t-sib", ws, time.Now())
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 31, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{"goal": "Handoff while sibling active", "source_thread_id": "cc:idle-src", "workspace": ws}),
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "active turn") {
		t.Fatalf("expected sibling active-turn rejection when worktree_isolation=false, got %v", err)
	}
	coord.Complete("cc:sibling-active", "t-sib", "completed")

	// 3. Checkpoint restore active in workspace blocks even when worktree_isolation=true
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 4, Method: "orchestrator/config/set",
		Params: mustJSON(map[string]any{
			"workspace": ws,
			"roles": map[string]any{
				"planner":     map[string]any{"agent": "codex"},
				"implementer": map[string]any{"agent": "codex"},
				"reviewer":    map[string]any{"agent": "codex"},
				"deployer":    map[string]any{"agent": "codex"},
			},
			"worktree_isolation": true,
		}),
	}); err != nil {
		t.Fatal(err)
	}
	relRestore, okRestore := coord.AcquireRestore(ws)
	if !okRestore {
		t.Fatal("AcquireRestore failed")
	}
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 5, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{"goal": "Handoff during restore", "source_thread_id": "cc:idle-src", "workspace": ws}),
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "restore") {
		relRestore()
		t.Fatalf("expected checkpoint restore rejection, got %v", err)
	}
	relRestore()

	// 4. Door 1 rollback: when runner.Start fails, no orphaned conv_ record remains in conversations.json
	if _, err := convs.EnsureForThread("cc:marker", "claude", ws, "Marker"); err != nil {
		t.Fatal(err)
	}
	rawBefore, err := os.ReadFile(filepath.Join(stateDir, "conversations.json"))
	if err != nil {
		t.Fatal(err)
	}
	var beforeList []conversation.Conversation
	if err := json.Unmarshal(rawBefore, &beforeList); err != nil {
		t.Fatal(err)
	}

	ao.runner.Close()
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 6, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{"goal": "Door 1 after close", "workspace": ws}),
	}); err == nil {
		t.Fatal("expected Door 1 start to fail after runner.Close()")
	}
	rawAfter, err := os.ReadFile(filepath.Join(stateDir, "conversations.json"))
	if err != nil {
		t.Fatal(err)
	}
	var afterList []conversation.Conversation
	if err := json.Unmarshal(rawAfter, &afterList); err != nil {
		t.Fatal(err)
	}
	if len(afterList) != len(beforeList) {
		t.Fatalf("expected orphaned Door 1 conversation rolled back: before=%d after=%d", len(beforeList), len(afterList))
	}
}

func TestHostStepExecutorSerializesPerProviderSetup(t *testing.T) {
	reg := runtime.NewRegistry()
	var inSetup atomic.Int32
	var maxConcurrent atomic.Int32

	codexAd := &fakeOrchAdapter{
		id: "codex", label: "Codex", attachOrder: 10, ready: true,
		onThreadsStart: func() {
			cur := inSetup.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(25 * time.Millisecond)
			inSetup.Add(-1)
		},
		onTurnStart: func(_ context.Context, tid, _ string, emit func(string, json.RawMessage)) {
			emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "t1", "status": "completed"}}))
		},
	}
	reg.Register(codexAd)

	tap := newOrchEventTap()
	exec := &hostStepExecutor{
		cwd: t.TempDir(),
		reg: reg,
		tap: tap,
	}

	var wg sync.WaitGroup
	results := make([]orchestrator.StepResult, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = exec.ExecuteStep(context.Background(), orchestrator.StepRequest{
				RunID:     "orch_0000000000000001",
				StepID:    "step-1",
				Role:      orchestrator.RoleImplementer,
				Agent:     "codex",
				Workspace: exec.cwd,
				Prompt:    "hi",
			})
		}(i)
	}
	wg.Wait()

	if maxConcurrent.Load() > 1 {
		t.Fatalf("expected same-provider threads/start serialized by providerMu, observed maxConcurrent=%d", maxConcurrent.Load())
	}
	for i, res := range results {
		if res.Status != "completed" || res.Err != nil {
			t.Fatalf("step %d failed: %+v", i, res)
		}
	}
}

func TestThreadsListHidesOrchestratorStepThreadsButPreservesDoor2AndThreadsRead(t *testing.T) {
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

	reg := runtime.NewRegistry()
	codexAd := &fakeListOrchAdapter{
		fakeOrchAdapter: fakeOrchAdapter{id: "codex", label: "Codex", attachOrder: 10, ready: true},
		listedThreads: []map[string]any{
			{"id": "codex-user-1", "cwd": ws, "name": "Normal user chat"},
			{"id": "codex-door2-src", "cwd": ws, "name": "Door 2 source chat"},
			{"id": "codex-step-impl", "cwd": ws, "name": "You are the IMPLEMENTER role"},
			{"id": "codex-step-inflight", "cwd": ws, "name": "In-flight step"},
		},
	}
	claudeAd := &fakeListOrchAdapter{
		fakeOrchAdapter: fakeOrchAdapter{id: "claude", label: "Claude Code", prefix: "cc:", attachOrder: 20, ready: true},
		listedThreads: []map[string]any{
			{"id": "cc:user-chat", "cwd": ws, "name": "Normal Claude chat"},
			{"id": "cc:step-rev-1", "cwd": ws, "name": "You are the REVIEWER role"},
		},
	}
	reg.Register(codexAd)
	reg.Register(claudeAd)

	ao := newAccountsOrchestratorHost(stateDir, nil, ws, "", "", reg, nil, nil, nil, nil)
	ao.attachOrchestratorServices(convs, coord, nil, enricher, func() func(string, json.RawMessage) { return nil })

	// Create neutral Door 2 conversation + ordinary user conversations.
	door2Conv, err := convs.EnsureForThread("codex-door2-src", "codex", ws, "Door 2 source chat")
	if err != nil {
		t.Fatal(err)
	}
	_ = convs.BindExecution(door2Conv.ID, conversation.ExecutionBinding{
		ExecID:   "step-1",
		Runtime:  "codex",
		NativeID: "codex-step-impl",
		Role:     "implementer",
		Status:   "completed",
	})
	_ = ao.runStore.Save(orchestrator.Run{
		ID:             "orch_bbbb000000000001",
		ConversationID: door2Conv.ID,
		SourceThreadID: "codex-door2-src",
		Workspace:      ws,
		Status:         orchestrator.RunCompleted,
		Steps: []orchestrator.RunStep{
			{ID: "step-1", Role: orchestrator.RoleImplementer, ThreadID: "codex-step-impl", Status: orchestrator.StepCompleted},
			{ID: "step-2", Role: orchestrator.RoleReviewer, ThreadID: "cc:step-rev-1", Status: orchestrator.StepCompleted},
		},
		CreatedAt: 100,
		UpdatedAt: 100,
	})
	// Simulate an in-flight step thread not yet flushed to RunStore.
	enricher.RememberOrchestratorThread("codex-step-inflight")

	handler := runtimeRegistryHandlerWithAccountsOrchestrator(ws, reg, nil, convs, coord, nil, nil, nil, nil, nil, ao)

	// 1. Default/Codex threads/list excludes step threads and keeps user + Door 2 source thread.
	codexListRaw, err := handler(context.Background(), bridge.Command{
		ID:     1,
		Method: "threads/list",
		Params: mustJSON(map[string]any{"workspace": ws}),
	}, nil)
	if err != nil {
		t.Fatalf("codex threads/list failed: %v", err)
	}
	codexIDs := extractListedThreadIDs(t, codexListRaw)
	if !codexIDs["codex-user-1"] || !codexIDs["codex-door2-src"] {
		t.Fatalf("expected user & Door 2 source threads preserved, got %+v", codexIDs)
	}
	if codexIDs["codex-step-impl"] || codexIDs["codex-step-inflight"] {
		t.Fatalf("expected orchestrator step threads hidden from codex threads/list, got %+v", codexIDs)
	}
	if _, exists := convs.Get("codex-step-impl"); exists {
		t.Fatalf("hidden step thread must not be ensured into conversations.json")
	}

	// 2. Per-agent threads/list for Claude excludes cc:step-rev-1 cleanly.
	claudeListRaw, err := handler(context.Background(), bridge.Command{
		ID:     2,
		Method: "threads/list",
		Params: mustJSON(map[string]any{"agent": "claude", "workspace": ws}),
	}, nil)
	if err != nil {
		t.Fatalf("claude threads/list failed: %v", err)
	}
	claudeIDs := extractListedThreadIDs(t, claudeListRaw)
	if !claudeIDs["cc:user-chat"] || claudeIDs["cc:step-rev-1"] {
		t.Fatalf("unexpected claude threads/list IDs: %+v", claudeIDs)
	}

	// 3. Background PrepareDiscovery wrapper ALSO filters step threads.
	bg := prepareRegistryBackgroundWithAccountsOrchestrator(reg, ws, convs, nil, nil, nil, ao)
	_, runner := bg(bridge.Command{
		ID:     3,
		Method: "threads/list",
		Params: mustJSON(map[string]any{"agent": "claude", "workspace": ws}),
	})
	if runner != nil {
		bgRes, err := runner(context.Background(), true)
		if err != nil {
			t.Fatalf("background threads/list failed: %v", err)
		}
		bgIDs := extractListedThreadIDs(t, bgRes)
		if !bgIDs["cc:user-chat"] || bgIDs["cc:step-rev-1"] {
			t.Fatalf("unexpected background claude threads/list IDs: %+v", bgIDs)
		}
	}

	// 4. threads/read on an orchestrator step thread still returns full messages for inspection
	// AND does NOT allocate a top-level conversation record.
	claudeAd.onThreadsRead = func(threadID string) (any, error) {
		return map[string]any{
			"thread": map[string]any{"id": threadID, "agent": "claude", "cwd": ws},
			"messages": []map[string]any{
				{"id": "m-1", "role": "assistant", "text": "Reviewed all changes."},
			},
			"active_turn": false,
		}, nil
	}
	readRaw, err := handler(context.Background(), bridge.Command{
		ID:     4,
		Method: "threads/read",
		Params: mustJSON(map[string]any{"thread_id": "cc:step-rev-1", "include_turns": true}),
	}, nil)
	if err != nil {
		t.Fatalf("threads/read on step thread failed: %v", err)
	}
	readMap, _ := readRaw.(map[string]any)
	if _, err := json.Marshal(readMap); err != nil {
		t.Fatal(err)
	}
	if _, created := convs.Get("cc:step-rev-1"); created {
		t.Fatalf("threads/read on step thread must not create standalone conversation in conversations.json")
	}

	// 5. Backfill: when page 1 is 100% hidden orchestrator step threads + next_cursor,
	// threads/list advances cleanly to page 2 and surfaces the user's real chat.
	pagedAd := &fakePagedListOrchAdapter{
		fakeOrchAdapter: fakeOrchAdapter{id: "codex", label: "Codex", attachOrder: 10, ready: true},
		pages: map[string]map[string]any{
			"": {
				"data": []map[string]any{
					{"id": "codex-step-impl", "cwd": ws, "name": "Hidden step 1"},
					{"id": "codex-step-inflight", "cwd": ws, "name": "Hidden step 2"},
				},
				"next_cursor": "cursor-page-2",
			},
			"cursor-page-2": {
				"data": []map[string]any{
					{"id": "codex-older-user", "cwd": ws, "name": "Older user conversation"},
				},
				"next_cursor": nil,
			},
		},
	}
	pagedReg := runtime.NewRegistry()
	pagedReg.Register(pagedAd)
	pagedHandler := runtimeRegistryHandlerWithAccountsOrchestrator(ws, pagedReg, nil, convs, coord, nil, nil, nil, nil, nil, ao)
	backfillRaw, err := pagedHandler(context.Background(), bridge.Command{
		ID:     5,
		Method: "threads/list",
		Params: mustJSON(map[string]any{"workspace": ws}),
	}, nil)
	if err != nil {
		t.Fatalf("paged threads/list failed: %v", err)
	}
	backfillIDs := extractListedThreadIDs(t, backfillRaw)
	if !backfillIDs["codex-older-user"] || backfillIDs["codex-step-impl"] {
		t.Fatalf("expected threads/list backfill to advance past fully-hidden page to codex-older-user, got %+v", backfillIDs)
	}
}

func TestThreadsReadOrchestratorStepAfterWorktreeCleanupAcrossRealAdapters(t *testing.T) {
	baseRoot := t.TempDir()
	realStateParent := filepath.Join(baseRoot, "real-state")
	linkStateParent := filepath.Join(baseRoot, "link-state")
	if err := os.MkdirAll(realStateParent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realStateParent, linkStateParent); err != nil {
		t.Fatal(err)
	}
	runWS := filepath.Join(baseRoot, "repo")
	if err := os.MkdirAll(runWS, 0755); err != nil {
		t.Fatal(err)
	}
	wtLink := filepath.Join(linkStateParent, "wt-1")
	if err := os.MkdirAll(wtLink, 0755); err != nil {
		t.Fatal(err)
	}
	wtReal, err := filepath.EvalSymlinks(wtLink)
	if err != nil {
		t.Fatal(err)
	}

	convs, err := conversation.Open(realStateParent)
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	reg := runtime.NewRegistry()

	// Use real step routers where available (antigravity/claude) via fake step adapter matching canonical wtReal,
	// PLUS test normalized rewrite in agent_chat.go both when client supplies wtLink and when client supplies runWS!
	seenWorkspaces := []string{}
	claudeAd := &fakeStepWSAdapter{
		fakeOrchAdapter: fakeOrchAdapter{id: "claude", label: "Claude Code", prefix: "cc:", attachOrder: 20, ready: true},
		canonicalWS:     wtReal,
		seenWorkspaces:  &seenWorkspaces,
	}
	reg.Register(&fakeOrchAdapter{id: "codex", label: "Codex", attachOrder: 10, ready: true})
	reg.Register(claudeAd)

	ao := newAccountsOrchestratorHost(realStateParent, nil, runWS, "", "", reg, nil, nil, nil, nil)
	ao.attachOrchestratorServices(convs, coord, nil, nil, func() func(string, json.RawMessage) { return nil })
	_ = ao.runStore.Save(orchestrator.Run{
		ID:             "orch_cccc000000000001",
		ConversationID: "conv_wt_test",
		Workspace:      runWS,
		WorktreePath:   "", // cleaned up!
		Status:         orchestrator.RunCompleted,
		Steps: []orchestrator.RunStep{{
			ID:           "step-1",
			Role:         orchestrator.RoleImplementer,
			ThreadID:     "cc:wt-step-1",
			WorktreePath: wtReal,
			Status:       orchestrator.StepCompleted,
		}},
		CreatedAt: 100,
		UpdatedAt: 100,
	})

	// Delete the worktree directory completely from disk!
	if err := os.RemoveAll(wtReal); err != nil {
		t.Fatal(err)
	}

	handler := runtimeRegistryHandlerWithAccountsOrchestrator(runWS, reg, nil, convs, coord, nil, nil, nil, nil, nil, ao)
	// Reading with symlinked deleted worktree path OR parent repo workspace succeeds without "workspace is unavailable"!
	for _, suppliedWS := range []string{wtLink, runWS} {
		if _, err := handler(context.Background(), bridge.Command{
			ID:     10,
			Method: "threads/read",
			Params: mustJSON(map[string]any{"thread_id": "cc:wt-step-1", "workspace": suppliedWS, "include_turns": true}),
		}, nil); err != nil {
			t.Fatalf("threads/read after worktree cleanup failed for ws=%q: %v", suppliedWS, err)
		}
	}
	// Reading with unrelated workspace must still be rejected.
	unrelated := t.TempDir()
	if _, err := handler(context.Background(), bridge.Command{
		ID:     11,
		Method: "threads/read",
		Params: mustJSON(map[string]any{"thread_id": "cc:wt-step-1", "workspace": unrelated, "include_turns": true}),
	}, nil); err == nil {
		t.Fatal("expected unrelated workspace rejected on threads/read")
	}
	if len(seenWorkspaces) != 3 || seenWorkspaces[0] != wtReal || seenWorkspaces[1] != wtReal || seenWorkspaces[2] != unrelated {
		t.Fatalf("expected rewritten step workspaces [%q, %q] and passthrough rejected %q, got %+v", wtReal, wtReal, unrelated, seenWorkspaces)
	}
}

type fakePagedListOrchAdapter struct {
	fakeOrchAdapter
	pages map[string]map[string]any
}

func (f *fakePagedListOrchAdapter) pageFor(paramsRaw json.RawMessage) map[string]any {
	var p struct {
		Cursor string `json:"cursor"`
	}
	_ = json.Unmarshal(paramsRaw, &p)
	if pg, ok := f.pages[p.Cursor]; ok {
		return pg
	}
	return map[string]any{"data": []any{}, "next_cursor": nil}
}

func (f *fakePagedListOrchAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	if cmd.Method == "threads/list" {
		return f.pageFor(cmd.Params), true, nil
	}
	return f.fakeOrchAdapter.Handle(ctx, cmd, emit)
}

type fakeStepWSAdapter struct {
	fakeOrchAdapter
	canonicalWS    string
	seenWorkspaces *[]string
}

func (f *fakeStepWSAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	if cmd.Method == "threads/read" {
		var p struct {
			ThreadID  string `json:"thread_id"`
			Workspace string `json:"workspace"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		*f.seenWorkspaces = append(*f.seenWorkspaces, p.Workspace)
		if filepath.Clean(p.Workspace) != filepath.Clean(f.canonicalWS) {
			return nil, true, errors.New("thread outside workspace")
		}
		return map[string]any{
			"thread":   map[string]any{"id": p.ThreadID, "agent": f.id, "cwd": f.canonicalWS},
			"messages": []map[string]any{{"id": "m1", "role": "assistant", "text": "Post-cleanup ok"}},
		}, true, nil
	}
	return f.fakeOrchAdapter.Handle(ctx, cmd, emit)
}

type fakeListOrchAdapter struct {
	fakeOrchAdapter
	listedThreads []map[string]any
}

func (f *fakeListOrchAdapter) ListThreads(context.Context, map[string]json.RawMessage, string, func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": f.listedThreads}, nil
}

func (f *fakeListOrchAdapter) PrepareDiscovery(map[string]json.RawMessage, string) (string, func(context.Context, bool) (any, error)) {
	return "list:" + f.id, func(context.Context, bool) (any, error) {
		return map[string]any{"data": f.listedThreads}, nil
	}
}

func (f *fakeListOrchAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	if cmd.Method == "threads/list" {
		return map[string]any{"data": f.listedThreads}, true, nil
	}
	return f.fakeOrchAdapter.Handle(ctx, cmd, emit)
}

func extractListedThreadIDs(t *testing.T, raw any) map[string]bool {
	t.Helper()
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatalf("unmarshal threads/list result: %v (%s)", err, string(b))
	}
	out := make(map[string]bool, len(page.Data))
	for _, item := range page.Data {
		out[item.ID] = true
	}
	return out
}

func TestOrchestratorFollowUpRPCAcrossSharedWorkspaceAndGuards(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}

	codex := &fakeOrchAdapter{
		id: "codex", label: "Codex", attachOrder: 10, ready: true,
		onTurnStart: func(_ context.Context, tid, text string, emit func(string, json.RawMessage)) {
			out := "Implemented.\nVERDICT: APPROVED"
			if strings.Contains(text, "DEPLOYER") {
				out = "Follow-up verified OK"
			}
			emit("turn/started", mustJSON(map[string]any{"thread_id": tid, "turn": map[string]any{"id": "turn-1"}}))
			emit("item/completed", mustJSON(map[string]any{"thread_id": tid, "turn_id": "turn-1", "item": map[string]any{"type": "agentMessage", "text": out}}))
			emit("turn/completed", mustJSON(map[string]any{"thread_id": tid, "turn": map[string]any{"id": "turn-1", "status": "completed"}}))
		},
	}
	reg := runtime.NewRegistry()
	reg.Register(codex)
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	enricher := newNotificationContextEnricher(convs)
	var hostEmit func(string, json.RawMessage)
	ao := newAccountsOrchestratorHost(stateDir, &hostRuntimeOptions{
		LookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
		RunCommand: func(_ context.Context, _ string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			return []byte("Logged in using ChatGPT\n"), nil, 0, nil
		},
	}, ws, "claude", "opencode", reg, nil, nil, nil, func(method string, payload any) {
		if hostEmit != nil {
			hostEmit(method, mustJSON(payload))
		}
	})
	defer ao.Close()
	wrappedEmit := ao.WrapEmit(enricher.WrapEmit(func(string, json.RawMessage) {}))
	hostEmit = wrappedEmit
	coord := execution.NewCoordinator()
	ao.attachOrchestratorServices(convs, coord, nil, enricher, func() func(string, json.RawMessage) { return wrappedEmit })

	waitTerminal := func(runID string) orchestrator.Run {
		t.Helper()
		dl := time.Now().Add(5 * time.Second)
		for time.Now().Before(dl) {
			if got, ok := ao.runStore.Get(runID); ok && got.Status.IsTerminal() {
				return got
			}
			time.Sleep(15 * time.Millisecond)
		}
		got, _ := ao.runStore.Get(runID)
		t.Fatalf("timed out waiting for %s terminal, status=%s", runID, got.Status)
		return orchestrator.Run{}
	}

	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 1, Method: "orchestrator/config/set",
		Params: mustJSON(map[string]any{
			"workspace": ws,
			"roles": map[string]any{
				"planner":     map[string]any{"agent": "codex"},
				"implementer": map[string]any{"agent": "codex"},
				"reviewer":    map[string]any{"agent": "codex"},
				"deployer":    map[string]any{"agent": "codex"},
			},
			"worktree_isolation":      false,
			"require_plan_approval":   false,
			"require_deploy_approval": false,
		}),
	}); err != nil {
		t.Fatal(err)
	}

	startRes, err := ao.Handle(context.Background(), bridge.Command{
		ID: 2, Method: "orchestrator/run/start",
		Params: mustJSON(map[string]any{"goal": "Initial feature", "workspace": ws, "skip_planner": true}),
	})
	if err != nil {
		t.Fatalf("run/start failed: %v", err)
	}
	runID := startRes.(map[string]any)["run"].(orchestrator.Run).ID
	if got := waitTerminal(runID); got.Status != orchestrator.RunCompleted {
		t.Fatalf("expected completed initial run, got %+v", got)
	}

	// Shared workspace active turn blocks orchestrator/run/followup cleanly.
	coord.StartInWorkspace("busy-other", "codex", "t-busy", ws, time.Now())
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 3, Method: "orchestrator/run/followup",
		Params: mustJSON(map[string]any{"run_id": runID, "message": "Refine UI", "replan": false}),
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "active turn") {
		coord.Complete("busy-other", "t-busy", "completed")
		t.Fatalf("expected active turn block during followup, got %v", err)
	}
	coord.Complete("busy-other", "t-busy", "completed")

	// Checkpoint restore (ThreadID == "") blocks orchestrator/run/followup too.
	relRestore, okRestore := coord.AcquireRestore(ws)
	if !okRestore {
		t.Fatal("AcquireRestore failed")
	}
	if _, err := ao.Handle(context.Background(), bridge.Command{
		ID: 4, Method: "orchestrator/run/followup",
		Params: mustJSON(map[string]any{"run_id": runID, "message": "Refine UI", "replan": false}),
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "checkpoint restore") {
		relRestore()
		t.Fatalf("expected checkpoint restore block during followup, got %v", err)
	}
	relRestore()

	fuRes, err := ao.Handle(context.Background(), bridge.Command{
		ID: 5, Method: "orchestrator/run/followup",
		Params: mustJSON(map[string]any{"run_id": runID, "message": "Refine UI", "replan": false}),
	})
	if err != nil {
		t.Fatalf("run/followup failed: %v", err)
	}
	fuRun := fuRes.(map[string]any)["run"].(orchestrator.Run)
	if fuRun.Status != orchestrator.RunRunning || fuRun.Goal != "Refine UI" {
		t.Fatalf("unexpected followup run response: %+v", fuRun)
	}
	final := waitTerminal(runID)
	if final.Status != orchestrator.RunCompleted || final.FinalSummary != "Follow-up verified OK" {
		t.Fatalf("unexpected final status/summary after followup: status=%s summary=%q", final.Status, final.FinalSummary)
	}
}

func TestComputeStepTokenDeltaCumulativeAndEstimated(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }
	win := i64(200_000)

	// 1. Cold cumulative step
	snap1 := &wireTokenUsage{
		Last: &wireTokenBreakdown{TotalTokens: i64(40_000)},
		Total: &wireTokenBreakdown{
			TotalTokens:           i64(80_000),
			InputTokens:           i64(60_000),
			CachedInputTokens:     i64(15_000),
			CacheWriteInputTokens: i64(1_000),
			OutputTokens:          i64(4_000),
		},
		ModelContextWindow: win,
	}
	d1, c1 := computeStepTokenDelta(orchestrator.StepTokenUsage{}, snap1, false)
	if d1 == nil || c1 == nil || d1.TotalTokens != 80_000 || d1.CachedInputTokens != 15_000 || d1.Estimated {
		t.Fatalf("unexpected cold delta: d=%+v c=%+v", d1, c1)
	}

	// 2. Warm cumulative step (subtract prior baseline cleanly)
	snap2 := &wireTokenUsage{
		Last: &wireTokenBreakdown{TotalTokens: i64(45_000)},
		Total: &wireTokenBreakdown{
			TotalTokens:           i64(110_000),
			InputTokens:           i64(65_000),
			CachedInputTokens:     i64(38_000),
			CacheWriteInputTokens: i64(1_500),
			OutputTokens:          i64(5_500),
		},
		ModelContextWindow: win,
	}
	d2, c2 := computeStepTokenDelta(*c1, snap2, true)
	if d2 == nil || c2 == nil || d2.TotalTokens != 30_000 || d2.InputTokens != 5_000 || d2.CachedInputTokens != 23_000 || d2.OutputTokens != 1_500 || c2.TotalTokens != 110_000 {
		t.Fatalf("unexpected warm delta: d=%+v c=%+v", d2, c2)
	}

	// 3. Antigravity context-only delta (Estimated=true)
	agy1 := &wireTokenUsage{Last: &wireTokenBreakdown{TotalTokens: i64(18_400)}, ModelContextWindow: win}
	ad1, ac1 := computeStepTokenDelta(orchestrator.StepTokenUsage{}, agy1, false)
	if ad1 == nil || !ad1.Estimated || ad1.TotalTokens != 18_400 {
		t.Fatalf("unexpected estimated cold delta: %+v", ad1)
	}
	agy2 := &wireTokenUsage{Last: &wireTokenBreakdown{TotalTokens: i64(29_000)}, ModelContextWindow: win}
	ad2, ac2 := computeStepTokenDelta(*ac1, agy2, true)
	if ad2 == nil || !ad2.Estimated || ad2.TotalTokens != 10_600 || ac2.TotalTokens != 29_000 {
		t.Fatalf("unexpected estimated warm delta: d=%+v c=%+v", ad2, ac2)
	}
}

func TestHostStepExecutorWarmResumeFallbackAndLiveTokenTap(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var resumeAttempts []string
	var startCalls int
	var failResume bool
	var sentPrompts []string
	var hostEmit func(string, json.RawMessage)

	codex := &fakeOrchAdapter{
		id: "codex", label: "Codex", attachOrder: 10, ready: true,
		onThreadsStart: func() {
			mu.Lock()
			startCalls++
			mu.Unlock()
		},
		onThreadsResume: func(tid string) error {
			mu.Lock()
			resumeAttempts = append(resumeAttempts, tid)
			shouldFail := failResume
			mu.Unlock()
			if shouldFail {
				return errors.New("stale upstream thread")
			}
			return nil
		},
		onTurnStart: func(_ context.Context, tid, prompt string, emit func(string, json.RawMessage)) {
			mu.Lock()
			sentPrompts = append(sentPrompts, prompt)
			isSecond := strings.Contains(prompt, "WARM_PROMPT_ONLY")
			mu.Unlock()
			emit("turn/started", mustJSON(map[string]any{"thread_id": tid, "turn": map[string]any{"id": "turn-1"}}))
			// Emit tokenUsage matching cumulative counters (Turn 1=80k, Turn 2=110k).
			totalTok := int64(80_000)
			cachedTok := int64(10_000)
			if isSecond {
				totalTok = 110_000
				cachedTok = 35_000
			}
			emit("thread/tokenUsage/updated", mustJSON(map[string]any{
				"threadId": tid,
				"turnId":   "turn-1",
				"tokenUsage": map[string]any{
					"last":               map[string]any{"totalTokens": 30_000},
					"total":              map[string]any{"totalTokens": totalTok, "cachedInputTokens": cachedTok, "inputTokens": totalTok - cachedTok - 2_000, "outputTokens": 2_000},
					"modelContextWindow": 200_000,
				},
			}))
			emit("item/completed", mustJSON(map[string]any{"thread_id": tid, "turn_id": "turn-1", "item": map[string]any{"type": "agentMessage", "text": "Step complete"}}))
			emit("turn/completed", mustJSON(map[string]any{"thread_id": tid, "turn": map[string]any{"id": "turn-1", "status": "completed"}}))
		},
	}

	reg := runtime.NewRegistry()
	reg.Register(codex)
	ao := newAccountsOrchestratorHost(stateDir, &hostRuntimeOptions{
		LookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
		RunCommand: func(_ context.Context, _ string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			return []byte("Logged in\n"), nil, 0, nil
		},
	}, ws, "claude", "opencode", reg, nil, nil, nil, nil)
	defer ao.Close()
	hostEmit = ao.WrapEmit(func(string, json.RawMessage) {})
	ao.exec.getEmit = func() func(string, json.RawMessage) { return hostEmit }

	// Step 1: Cold start captures 80k usage.
	res1 := ao.exec.ExecuteStep(context.Background(), orchestrator.StepRequest{
		RunID:      "orch_1111111111111111",
		StepID:     "step-1",
		Role:       orchestrator.RoleImplementer,
		Agent:      "codex",
		Workspace:  ws,
		Prompt:     "COLD_1",
		ColdPrompt: "COLD_1",
	})
	if res1.Status != "completed" || res1.ReusedThread || res1.Usage == nil || res1.Usage.TotalTokens != 80_000 {
		t.Fatalf("unexpected cold step result: %+v", res1)
	}

	// Step 2: Warm reuse calls threads/resume, sends warm prompt, and subtracts baseline -> 30k delta!
	res2 := ao.exec.ExecuteStep(context.Background(), orchestrator.StepRequest{
		RunID:         "orch_1111111111111111",
		StepID:        "step-2",
		Role:          orchestrator.RoleImplementer,
		Agent:         "codex",
		Workspace:     ws,
		Prompt:        "WARM_PROMPT_ONLY",
		ColdPrompt:    "COLD_FALLBACK_2",
		ReuseThreadID: res1.ThreadID,
		BaselineUsage: *res1.ThreadCumulative,
	})
	if res2.Status != "completed" || !res2.ReusedThread || res2.ThreadID != res1.ThreadID || res2.Usage == nil || res2.Usage.TotalTokens != 30_000 || res2.Usage.CachedInputTokens != 25_000 {
		t.Fatalf("unexpected warm step result: %+v", res2)
	}

	// Step 3: threads/resume fails -> automatically falls back to threads/start + ColdPrompt!
	mu.Lock()
	failResume = true
	mu.Unlock()
	res3 := ao.exec.ExecuteStep(context.Background(), orchestrator.StepRequest{
		RunID:         "orch_1111111111111111",
		StepID:        "step-3",
		Role:          orchestrator.RoleImplementer,
		Agent:         "codex",
		Workspace:     ws,
		Prompt:        "WARM_SKIPPED",
		ColdPrompt:    "COLD_FALLBACK_3",
		ReuseThreadID: res1.ThreadID,
		BaselineUsage: *res2.ThreadCumulative,
	})
	if res3.Status != "completed" || res3.ReusedThread || res3.ThreadID == res1.ThreadID || res3.Usage == nil || res3.Usage.TotalTokens != 80_000 {
		t.Fatalf("unexpected fallback step result: %+v", res3)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(resumeAttempts) != 2 || startCalls != 2 {
		t.Fatalf("resumeAttempts=%v startCalls=%d", resumeAttempts, startCalls)
	}
	if sentPrompts[1] != "WARM_PROMPT_ONLY" || sentPrompts[2] != "COLD_FALLBACK_3" {
		t.Fatalf("unexpected prompts sent: %v", sentPrompts)
	}

	// Verify orchestrator/config/set & get persist reuse_role_threads & soft_token_budget.
	cfgSet, err := ao.Handle(context.Background(), bridge.Command{
		ID: 1, Method: "orchestrator/config/set",
		Params: mustJSON(map[string]any{
			"workspace":          ws,
			"roles":              map[string]any{"implementer": map[string]any{"agent": "codex"}},
			"reuse_role_threads": false,
			"soft_token_budget":  500_000,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	resolved := cfgSet.(orchestrator.ResolvedConfig)
	if resolved.ReuseRoleThreads || resolved.SoftTokenBudget != 500_000 {
		t.Fatalf("unexpected config/set response: %+v", resolved)
	}
}

func TestHostStepExecutorProbesWhenStreamedUsageMissingTotalOrZeroDelta(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var stepIdx int
	var hostEmit func(string, json.RawMessage)

	oc := &fakeOrchAdapter{
		id: "opencode", label: "OpenCode", attachOrder: 20, ready: true,
		onThreadsResume: func(string) error { return nil },
		onTurnStart: func(_ context.Context, tid, _ string, emit func(string, json.RawMessage)) {
			mu.Lock()
			cur := stepIdx
			stepIdx++
			mu.Unlock()
			emit("turn/started", mustJSON(map[string]any{"thread_id": tid, "turn": map[string]any{"id": "turn-1"}}))
			if cur == 0 {
				// Step 1 mimics session.step.ended without Total (Last only).
				emit("thread/tokenUsage/updated", mustJSON(map[string]any{
					"threadId": tid, "turnId": "turn-1",
					"tokenUsage": map[string]any{
						"last":               map[string]any{"totalTokens": int64(12_000)},
						"modelContextWindow": int64(200_000),
					},
				}))
			} else {
				// Step 2 mimics cached Total == baseline before reconciled session.usage.updated lands.
				emit("thread/tokenUsage/updated", mustJSON(map[string]any{
					"threadId": tid, "turnId": "turn-1",
					"tokenUsage": map[string]any{
						"last": map[string]any{"totalTokens": int64(14_000)},
						"total": map[string]any{
							"totalTokens":        int64(35_000),
							"inputTokens":        int64(12_000),
							"cachedInputTokens":  int64(20_000),
							"outputTokens":       int64(3_000),
						},
						"modelContextWindow": int64(200_000),
					},
				}))
			}
			emit("item/agentMessage/delta", mustJSON(map[string]any{"threadId": tid, "turnId": "turn-1", "delta": "ok"}))
			emit("turn/completed", mustJSON(map[string]any{"threadId": tid, "turn": map[string]any{"id": "turn-1", "status": "completed"}}))
		},
		onThreadsStatus: func(string) (any, error) {
			mu.Lock()
			cur := stepIdx
			mu.Unlock()
			if cur == 1 {
				return map[string]any{
					"token_usage": map[string]any{
						"last": map[string]any{"totalTokens": int64(12_000)},
						"total": map[string]any{
							"totalTokens":        int64(35_000),
							"inputTokens":        int64(12_000),
							"cachedInputTokens":  int64(20_000),
							"outputTokens":       int64(3_000),
						},
						"modelContextWindow": int64(200_000),
					},
				}, nil
			}
			return map[string]any{
				"token_usage": map[string]any{
					"last": map[string]any{"totalTokens": int64(14_000)},
					"total": map[string]any{
						"totalTokens":        int64(55_000),
						"inputTokens":        int64(15_000),
						"cachedInputTokens":  int64(35_000),
						"outputTokens":       int64(5_000),
					},
					"modelContextWindow": int64(200_000),
				},
			}, nil
		},
	}

	reg := runtime.NewRegistry()
	reg.Register(oc)
	ao := newAccountsOrchestratorHost(stateDir, &hostRuntimeOptions{}, ws, "claude", "opencode", reg, nil, nil, nil, func(method string, payload any) {
		if hostEmit != nil {
			hostEmit(method, mustJSON(payload))
		}
	})
	defer ao.Close()
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	enricher := newNotificationContextEnricher(convs)
	wrappedEmit := ao.WrapEmit(enricher.WrapEmit(func(string, json.RawMessage) {}))
	hostEmit = wrappedEmit
	ao.attachOrchestratorServices(convs, coord, func(string) bool { return false }, enricher, func() func(string, json.RawMessage) { return wrappedEmit })

	res1 := ao.exec.ExecuteStep(context.Background(), orchestrator.StepRequest{
		RunID:      "orch_2222222222222222",
		StepID:     "step-1",
		Role:       orchestrator.RoleImplementer,
		Agent:      "opencode",
		Workspace:  ws,
		Prompt:     "STEP_1",
		ColdPrompt: "STEP_1",
	})
	if res1.Status != "completed" || res1.Usage == nil || res1.Usage.Estimated || res1.Usage.TotalTokens != 35_000 || res1.Usage.CachedInputTokens != 20_000 {
		t.Fatalf("expected cold step probe breakdown, got %+v", res1)
	}

	res2 := ao.exec.ExecuteStep(context.Background(), orchestrator.StepRequest{
		RunID:         "orch_2222222222222222",
		StepID:        "step-2",
		Role:          orchestrator.RoleImplementer,
		Agent:         "opencode",
		Workspace:     ws,
						Prompt:        "STEP_2",
		ColdPrompt:    "STEP_2_COLD",
		ReuseThreadID: res1.ThreadID,
		BaselineUsage: *res1.ThreadCumulative,
	})
	if res2.Status != "completed" || !res2.ReusedThread || res2.Usage == nil || res2.Usage.TotalTokens != 20_000 || res2.Usage.CachedInputTokens != 15_000 {
		t.Fatalf("expected warm step probe delta 20k/15k cached, got %+v", res2)
	}
}
