package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

func TestRunnerCancelAtDeployGateThenRetryReturnsToDeployGate(t *testing.T) {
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

	var deployCount atomic.Int32
	exec := &fakeStepExecutor{
		handler: func(_ context.Context, req StepRequest) StepResult {
			switch req.Role {
			case RoleImplementer:
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "Implemented", Status: "completed"}
			case RoleReviewer:
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "Everything verified cleanly.\nVERDICT: APPROVED", Status: "completed"}
			case RoleDeployer:
				deployCount.Add(1)
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "Deployed", Status: "completed"}
			}
			return StepResult{Status: "completed"}
		},
	}

	runner, err := NewRunner(RunnerConfig{StateDir: stateDir, Store: runStore, Executor: exec})
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()

	roles := readyRolesFixture()
	run := Run{
		ID:                    "orch_cccccccc33333333",
		ConversationID:        "conv_deploy_gate_retry",
		EntryMode:             "handoff",
		Workspace:             ws,
		Title:                 "Deploy gate cancel/retry",
		Goal:                  "Ship safely behind deploy gate",
		RequirePlanApproval:   false,
		RequireDeployApproval: true,
		SkipDeployer:          false,
		Brief:                 HandoffBrief{SkipPlanner: true, PlanSummary: "Agreed plan"},
	}

	if _, err := runner.Start(context.Background(), run, roles); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	atGate := waitForRunStatus(t, runStore, run.ID, RunAwaitingDeployApproval)
	if atGate.PendingGate == nil || atGate.PendingGate.Gate != "deploy_approval" {
		t.Fatalf("expected deploy_approval gate, got %+v", atGate.PendingGate)
	}
	if deployCount.Load() != 0 {
		t.Fatalf("expected Deployer not called before approval, got %d", deployCount.Load())
	}

	cancelled, err := runner.Cancel(run.ID)
	if err != nil || cancelled.Status != RunCancelled {
		t.Fatalf("Cancel failed: status=%s err=%v", cancelled.Status, err)
	}

	if _, err := runner.Retry(context.Background(), run.ID, roles); err != nil {
		t.Fatalf("Retry failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := runStore.Get(run.ID)
		if cur.Status == RunAwaitingDeployApproval || cur.Status.IsTerminal() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, _ := runStore.Get(run.ID)
	if got.Status != RunAwaitingDeployApproval {
		t.Fatalf("expected Retry after cancel at deploy gate to return to awaiting_deploy_approval, got %s (deployCount=%d)", got.Status, deployCount.Load())
	}
	if deployCount.Load() != 0 {
		t.Fatalf("expected Deployer NOT invoked unapproved on Retry, got %d", deployCount.Load())
	}
	if got.PendingGate == nil || got.PendingGate.StepID == "" || !strings.Contains(got.PendingGate.Summary, "Everything verified cleanly.") {
		t.Fatalf("expected PendingGate to preserve reviewer StepID and summary, got %+v", got.PendingGate)
	}

	if _, err := runner.Approve(context.Background(), run.ID, "approve", "", roles); err != nil {
		t.Fatalf("Approve after Retry failed: %v", err)
	}
	completed := waitForRunStatus(t, runStore, run.ID, RunCompleted)
	if completed.FinalSummary != "Deployed" || deployCount.Load() != 1 {
		t.Fatalf("expected Deployer invoked once after explicit approval, summary=%q count=%d", completed.FinalSummary, deployCount.Load())
	}
}

func TestRunnerConcurrentCancelRetryCleanupAndApproveRaces(t *testing.T) {
	roles := readyRolesFixture()

	t.Run("cancel_and_retry", func(t *testing.T) {
		stateDir := filepath.Join(t.TempDir(), "state")
		if err := os.Mkdir(stateDir, 0700); err != nil {
			t.Fatal(err)
		}
		ws := filepath.Join(t.TempDir(), "ws")
		_ = os.MkdirAll(ws, 0755)
		runStore, err := OpenRunStore(stateDir)
		if err != nil {
			t.Fatal(err)
		}

		var mu sync.Mutex
		var startedCh chan struct{}
		var once sync.Once
		lateComplete := false
		exec := &fakeStepExecutor{
			handler: func(ctx context.Context, req StepRequest) StepResult {
				mu.Lock()
				ch := startedCh
				late := lateComplete
				mu.Unlock()
				if req.OnLiveUpdate != nil {
					req.OnLiveUpdate("tid-"+req.StepID, "turn-"+req.StepID, StepRunning, "working")
				}
				once.Do(func() {
					if ch != nil {
						close(ch)
					}
				})
				if late {
					<-ctx.Done()
					time.Sleep(3 * time.Millisecond)
					return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "late", Status: "completed"}
				}
				select {
				case <-ctx.Done():
					return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Status: "interrupted", Err: context.Canceled}
				case <-time.After(30 * time.Millisecond):
					return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "turn-1", Output: "done\nVERDICT: APPROVED", Status: "completed"}
				}
			},
		}
		runner, err := NewRunner(RunnerConfig{StateDir: stateDir, Store: runStore, Executor: exec})
		if err != nil {
			t.Fatal(err)
		}
		defer runner.Close()

		for i := 0; i < 12; i++ {
			runID := fmt.Sprintf("orch_%016x", i+1)
			mu.Lock()
			startedCh = make(chan struct{})
			once = sync.Once{}
			lateComplete = i%2 == 0
			mu.Unlock()

			_, err := runner.Start(context.Background(), Run{
				ID:                    runID,
				ConversationID:        fmt.Sprintf("conv_%d", i),
				EntryMode:             "new",
				Workspace:             ws,
				Title:                 "Race cancel/retry",
				Goal:                  "Stress cancel vs retry",
				SkipDeployer:          true,
				RequireDeployApproval: false,
				Brief:                 HandoffBrief{SkipPlanner: true},
			}, roles)
			if err != nil {
				t.Fatalf("iter %d Start: %v", i, err)
			}
			<-startedCh

			var wg sync.WaitGroup
			var cancelErr, retryErr error
			var cancelRes Run
			wg.Add(2)
			go func() {
				defer wg.Done()
				cancelRes, cancelErr = runner.Cancel(runID)
			}()
			go func() {
				defer wg.Done()
				time.Sleep(time.Duration(i%3) * time.Millisecond)
				_, retryErr = runner.Retry(context.Background(), runID, roles)
			}()
			wg.Wait()

			if cancelErr != nil {
				t.Fatalf("iter %d Cancel error: %v", i, cancelErr)
			}
			// Wait for run to settle to a terminal status.
			deadline := time.Now().Add(4 * time.Second)
			for time.Now().Before(deadline) {
				cur, _ := runStore.Get(runID)
				if cur.Status.IsTerminal() {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			finalRun, _ := runStore.Get(runID)
			if !finalRun.Status.IsTerminal() {
				t.Fatalf("iter %d zombie non-terminal status %s (retryErr=%v)", i, finalRun.Status, retryErr)
			}
			if retryErr == nil && finalRun.Status != RunCompleted {
				t.Fatalf("iter %d Retry succeeded but final status is %s (cancelRes=%s)", i, finalRun.Status, cancelRes.Status)
			}
			if retryErr != nil && finalRun.Status != RunCancelled && finalRun.Status != RunCompleted {
				t.Fatalf("iter %d unexpected final status %s when retryErr=%v", i, finalRun.Status, retryErr)
			}
		}
	})

	t.Run("cleanup_and_retry", func(t *testing.T) {
		stateDir := filepath.Join(t.TempDir(), "state")
		if err := os.Mkdir(stateDir, 0700); err != nil {
			t.Fatal(err)
		}
		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0755); err != nil {
			t.Fatal(err)
		}
		initGitRepo(t, repo)
		if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0644); err != nil {
			t.Fatal(err)
		}
		runGitMust(t, repo, "add", ".")
		runGitMust(t, repo, "commit", "-m", "init")

		runStore, err := OpenRunStore(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		var failOnce atomic.Bool
		failOnce.Store(true)
		exec := &fakeStepExecutor{
			handler: func(_ context.Context, req StepRequest) StepResult {
				if info, statErr := os.Stat(req.Workspace); statErr != nil || !info.IsDir() {
					return StepResult{ThreadID: "tid-" + req.StepID, Status: "failed", Err: fmt.Errorf("missing step workspace %s: %v", req.Workspace, statErr)}
				}
				if req.Role == RoleImplementer && failOnce.Swap(false) {
					return StepResult{ThreadID: "tid-" + req.StepID, Status: "failed", Err: errors.New("boom")}
				}
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "t1", Output: "ok\nVERDICT: APPROVED", Status: "completed"}
			},
		}
		runner, err := NewRunner(RunnerConfig{StateDir: stateDir, Store: runStore, Executor: exec})
		if err != nil {
			t.Fatal(err)
		}
		defer runner.Close()

		runID := "orch_dddddddd44444444"
		if _, err := runner.Start(context.Background(), Run{
			ID:                runID,
			ConversationID:    "conv_clean_retry",
			EntryMode:         "new",
			Workspace:         repo,
			Title:             "Cleanup vs Retry",
			Goal:              "Verify worktree cleanup lock",
			WorktreeIsolation: true,
			SkipDeployer:      true,
			Brief:             HandoffBrief{SkipPlanner: true},
		}, roles); err != nil {
			t.Fatalf("Start: %v", err)
		}
		failed := waitForRunStatus(t, runStore, runID, RunFailed)
		if failed.WorktreePath == "" {
			t.Fatal("expected worktree created before first step failure")
		}

		startGate := make(chan struct{})
		var wg sync.WaitGroup
		var cleanRes, retryRes Run
		var cleanErr, retryErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-startGate
			cleanRes, cleanErr = runner.Cleanup(context.Background(), runID)
		}()
		go func() {
			defer wg.Done()
			<-startGate
			retryRes, retryErr = runner.Retry(context.Background(), runID, roles)
		}()
		close(startGate)
		wg.Wait()

		if retryErr == nil {
			completed := waitForRunStatus(t, runStore, runID, RunCompleted)
			if completed.WorktreePath == "" && cleanErr != nil {
				t.Fatalf("expected non-empty worktree when Cleanup errored (%v), got %+v", cleanErr, completed)
			}
			_ = retryRes
		} else {
			if cleanErr != nil {
				t.Fatalf("expected Cleanup to succeed when Retry failed (%v), got cleanErr=%v", retryErr, cleanErr)
			}
			if cleanRes.WorktreePath != "" {
				t.Fatalf("expected empty WorktreePath after Cleanup, got %q", cleanRes.WorktreePath)
			}
		}
	})

	t.Run("approve_reject_and_approve", func(t *testing.T) {
		stateDir := filepath.Join(t.TempDir(), "state")
		if err := os.Mkdir(stateDir, 0700); err != nil {
			t.Fatal(err)
		}
		ws := filepath.Join(t.TempDir(), "ws")
		_ = os.MkdirAll(ws, 0755)
		runStore, err := OpenRunStore(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		var implCount atomic.Int32
		exec := &fakeStepExecutor{
			handler: func(_ context.Context, req StepRequest) StepResult {
				if req.Role == RoleImplementer {
					implCount.Add(1)
				}
				return StepResult{ThreadID: "tid-" + req.StepID, TurnID: "t1", Output: "ok\nVERDICT: APPROVED", Status: "completed"}
			},
		}
		runner, err := NewRunner(RunnerConfig{StateDir: stateDir, Store: runStore, Executor: exec})
		if err != nil {
			t.Fatal(err)
		}
		defer runner.Close()

		for i := 0; i < 10; i++ {
			implCount.Store(0)
			runID := fmt.Sprintf("orch_eeeeeeee%08x", i+1)
			if _, err := runner.Start(context.Background(), Run{
				ID:                  runID,
				ConversationID:      fmt.Sprintf("conv_app_%d", i),
				EntryMode:           "new",
				Workspace:           ws,
				Title:               "Approve vs Reject",
				Goal:                "Atomic gate transition",
				RequirePlanApproval: true,
				SkipDeployer:        true,
			}, roles); err != nil {
				t.Fatalf("iter %d Start: %v", i, err)
			}
			waitForRunStatus(t, runStore, runID, RunAwaitingPlanApproval)

			gate := make(chan struct{})
			var wg sync.WaitGroup
			var errApprove, errReject error
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-gate
				_, errApprove = runner.Approve(context.Background(), runID, "approve", "", roles)
			}()
			go func() {
				defer wg.Done()
				<-gate
				_, errReject = runner.Approve(context.Background(), runID, "reject", "", roles)
			}()
			close(gate)
			wg.Wait()

			if (errApprove == nil) == (errReject == nil) {
				t.Fatalf("iter %d expected exactly one Approve call to win: errApprove=%v errReject=%v", i, errApprove, errReject)
			}
			if errReject == nil {
				got, _ := runStore.Get(runID)
				if got.Status != RunCancelled || implCount.Load() != 0 {
					t.Fatalf("iter %d reject won but status=%s implCount=%d", i, got.Status, implCount.Load())
				}
			} else {
				waitForRunStatus(t, runStore, runID, RunCompleted)
				if implCount.Load() != 1 {
					t.Fatalf("iter %d approve won but implCount=%d", i, implCount.Load())
				}
			}
		}
	})
}
