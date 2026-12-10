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
	onThreadsRead   func(threadID string) (any, error)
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
