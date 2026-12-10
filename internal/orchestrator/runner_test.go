package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/conversation"
)

type fakeStepExecutor struct {
	mu       sync.Mutex
	handler  func(ctx context.Context, req StepRequest) StepResult
	requests []StepRequest
	canceled []string
}

func (f *fakeStepExecutor) ExecuteStep(ctx context.Context, req StepRequest) StepResult {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	fn := f.handler
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return StepResult{ThreadID: "thr_" + req.StepID, TurnID: "turn_" + req.StepID, Output: "ok", Status: "completed"}
}

func (f *fakeStepExecutor) InterruptStep(_ context.Context, _ string, threadID, _ string, _ string) {
	f.mu.Lock()
	f.canceled = append(f.canceled, threadID)
	f.mu.Unlock()
}

func readyRolesFixture() map[string]ResolvedRole {
	return map[string]ResolvedRole{
		RolePlanner:     {Role: RolePlanner, Agent: "antigravity", AgentLabel: "Antigravity", AccountID: "default", Ready: true},
		RoleImplementer: {Role: RoleImplementer, Agent: "codex", AgentLabel: "Codex", AccountID: "default", Ready: true},
		RoleReviewer:    {Role: RoleReviewer, Agent: "claude", AgentLabel: "Claude Code", AccountID: "default", Ready: true},
		RoleDeployer:    {Role: RoleDeployer, Agent: "opencode", AgentLabel: "OpenCode", AccountID: "default", Ready: true},
	}
}

func waitForRunStatus(t *testing.T, store *RunStore, runID string, want RunStatus) Run {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r, ok := store.Get(runID); ok && r.Status == want {
			return r
		}
		time.Sleep(15 * time.Millisecond)
	}
	got, _ := store.Get(runID)
	t.Fatalf("timed out waiting for run %s status %s (got %s err=%q)", runID, want, got.Status, got.Error)
	return Run{}
}

func TestParseReviewVerdict(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Looks solid.\nVERDICT: APPROVED", "approved"},
		{"Issues found.\n**VERDICT:** `CHANGES_REQUESTED`", "changes_requested"},
		{"All good?\nVERDICT: NOT APPROVED", "changes_requested"},
		{"No explicit marker", "changes_requested"},
	}
	for _, tc := range cases {
		if got := ParseReviewVerdict(tc.in); got != tc.want {
			t.Fatalf("ParseReviewVerdict(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRunnerFullDAGReviewLoopApprovalGatesAndRetry(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	runStore, err := OpenRunStore(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	conv, err := convs.CreateNeutral(ws, "", "DAG Test", "orchestrator")
	if err != nil {
		t.Fatal(err)
	}

	var bindings []conversation.ExecutionBinding
	var eventsMu sync.Mutex
	var bindingsMu sync.Mutex
	var events []string
	revCount := 0
	failDeployOnce := true

	exec := &fakeStepExecutor{
		handler: func(_ context.Context, req StepRequest) StepResult {
			if req.OnLiveUpdate != nil {
				req.OnLiveUpdate("tid-"+req.StepID, "turn-"+req.StepID, StepRunning, "streaming "+req.Role)
			}
			switch req.Role {
			case RolePlanner:
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "1. Build core\n2. Verify", Status: "completed"}
			case RoleImplementer:
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "Implemented round", Status: "completed"}
			case RoleReviewer:
				revCount++
				if revCount == 1 {
					return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "Missing test\nVERDICT: CHANGES_REQUESTED", Status: "completed"}
				}
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "Clean now\nVERDICT: APPROVED", Status: "completed"}
			case RoleDeployer:
				if failDeployOnce {
					failDeployOnce = false
					return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Status: "failed", Err: errors.New("temporary deploy flake")}
				}
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "Verified & packaged", Status: "completed"}
			}
			return StepResult{Status: "completed"}
		},
	}

	runner, err := NewRunner(RunnerConfig{
		StateDir: stateDir,
		Store:    runStore,
		Executor: exec,
		Emit: func(method string, _ any) {
			eventsMu.Lock()
			events = append(events, method)
			eventsMu.Unlock()
		},
		BindExec: func(cid string, b conversation.ExecutionBinding) {
			_ = convs.BindExecution(cid, b)
			bindingsMu.Lock()
			bindings = append(bindings, b)
			bindingsMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()

	roles := readyRolesFixture()
	run := Run{
		ID:                    "orch_aaaaaaaa11111111",
		ConversationID:        conv.ID,
		EntryMode:             "new",
		Workspace:             ws,
		Title:                 "DAG Test",
		Goal:                  "Implement Feature X",
		MaxReviewRounds:       3,
		WorktreeIsolation:     false,
		RequirePlanApproval:   true,
		RequireDeployApproval: true,
	}

	started, err := runner.Start(context.Background(), run, roles)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if started.ID != run.ID {
		t.Fatalf("unexpected run ID %q", started.ID)
	}

	// Gate 1: plan approval
	atPlanGate := waitForRunStatus(t, runStore, run.ID, RunAwaitingPlanApproval)
	if atPlanGate.PendingGate == nil || atPlanGate.PendingGate.Gate != "plan_approval" || atPlanGate.PlanText == "" {
		t.Fatalf("expected plan gate, got %+v", atPlanGate)
	}
	if _, err := runner.Approve(context.Background(), run.ID, "approve", "", roles); err != nil {
		t.Fatalf("Approve(plan) failed: %v", err)
	}

	// Implementer <-> Reviewer loop (round 1 changes_requested -> round 2 approved) -> Deploy gate
	atDeployGate := waitForRunStatus(t, runStore, run.ID, RunAwaitingDeployApproval)
	if atDeployGate.ReviewRound != 2 || atDeployGate.PendingGate == nil || atDeployGate.PendingGate.Gate != "deploy_approval" {
		t.Fatalf("expected deploy gate after round 2, got round=%d gate=%+v", atDeployGate.ReviewRound, atDeployGate.PendingGate)
	}
	if _, err := runner.Approve(context.Background(), run.ID, "approve", "", roles); err != nil {
		t.Fatalf("Approve(deploy) failed: %v", err)
	}

	// Deploy fails once -> retry succeeds
	failed := waitForRunStatus(t, runStore, run.ID, RunFailed)
	if failed.Error == "" {
		t.Fatal("expected deploy error recorded")
	}
	if _, err := runner.Retry(context.Background(), run.ID, roles); err != nil {
		t.Fatalf("Retry failed: %v", err)
	}
	completed := waitForRunStatus(t, runStore, run.ID, RunCompleted)
	if completed.FinalSummary != "Verified & packaged" {
		t.Fatalf("unexpected final summary %q", completed.FinalSummary)
	}
	updatedConv, ok := convs.Get(conv.ID)
	bindingsMu.Lock()
	bindCount := len(bindings)
	bindingsMu.Unlock()
	if !ok || len(updatedConv.Executions) < 5 || bindCount == 0 {
		t.Fatalf("expected multi-role Executions bound under neutral conv_, got %+v", updatedConv)
	}
	eventsMu.Lock()
	evCount := len(events)
	eventsMu.Unlock()
	if evCount == 0 {
		t.Fatal("expected orchestrator/run/updated events emitted")
	}
}

func TestRunnerDoor2SkipPlannerAndCancel(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "ws")
	_ = os.MkdirAll(ws, 0755)
	runStore, _ := OpenRunStore(stateDir)

	blockCh := make(chan struct{})
	exec := &fakeStepExecutor{
		handler: func(ctx context.Context, req StepRequest) StepResult {
			if req.OnLiveUpdate != nil {
				req.OnLiveUpdate("tid-block", "turn-block", StepRunning, "working")
			}
			select {
			case <-ctx.Done():
				return StepResult{ThreadID: "tid-block", TurnID: "turn-block", Status: "interrupted", Err: context.Canceled}
			case <-blockCh:
				return StepResult{ThreadID: "tid-block", Status: "completed"}
			}
		},
	}
	runner, err := NewRunner(RunnerConfig{StateDir: stateDir, Store: runStore, Executor: exec})
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()

	roles := readyRolesFixture()
	run := Run{
		ID:             "orch_bbbbbbbb22222222",
		ConversationID: "conv_handoff_1",
		SourceThreadID: "agy:orig-1",
		SourceAgent:    "antigravity",
		EntryMode:      "handoff",
		Workspace:      ws,
		Title:          "Handoff run",
		Goal:           "Execute existing plan",
		Brief:          HandoffBrief{SourceThreadID: "agy:orig-1", PlanSummary: "Pre-agreed plan", SkipPlanner: true},
	}
	if _, err := runner.Start(context.Background(), run, roles); err != nil {
		t.Fatalf("Start Door 2 failed: %v", err)
	}

	// Wait until step thread registered, then cancel.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := runStore.Get(run.ID)
		if len(got.Steps) > 0 && got.Steps[0].Role == RoleImplementer && got.Steps[0].ThreadID == "tid-block" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancelled, err := runner.Cancel(run.ID)
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if cancelled.Status != RunCancelled {
		t.Fatalf("expected cancelled, got %s", cancelled.Status)
	}
	exec.mu.Lock()
	if len(exec.canceled) == 0 || exec.requests[0].Role != RoleImplementer {
		t.Fatalf("expected SkipPlanner to start with Implementer and Cancel to call InterruptStep: reqs=%+v canceled=%v", exec.requests, exec.canceled)
	}
	exec.mu.Unlock()
}
