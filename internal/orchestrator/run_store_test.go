package orchestrator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestRunStorePersistenceRestartRecoveryAndCloning(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := OpenRunStore(dir)
	if err != nil {
		t.Fatalf("OpenRunStore: %v", err)
	}

	rActive := Run{
		ID:             "orch_1111111111111111",
		ConversationID: "conv_a",
		EntryMode:      "new",
		Workspace:      "/work/repo",
		Title:          "Active run",
		Goal:           "Do stuff",
		Status:         RunRunning,
		Steps: []RunStep{{
			ID:     "step-1",
			Role:   RoleImplementer,
			Round:  1,
			Agent:  "codex",
			Status: StepRunning,
			Output: strings.Repeat("x", maxStepOutputBytes+512),
		}},
		CreatedAt: 100,
		UpdatedAt: 100,
	}
	rGate := Run{
		ID:             "orch_2222222222222222",
		ConversationID: "conv_b",
		EntryMode:      "handoff",
		Workspace:      "/work/repo",
		Title:          "Waiting gate",
		Goal:           "Review plan",
		Status:         RunAwaitingPlanApproval,
		PendingGate: &PendingGate{
			Gate:       "plan_approval",
			StepID:     "step-1",
			Title:      "Approve plan",
			PromptedAt: 200,
		},
		CreatedAt: 200,
		UpdatedAt: 200,
	}
	if err := store.Save(rActive); err != nil {
		t.Fatalf("Save active: %v", err)
	}
	if err := store.Save(rGate); err != nil {
		t.Fatalf("Save gate: %v", err)
	}

	if err := hoststate.Validate(filepath.Join(dir, runStoreFileName), false); err != nil {
		t.Fatalf("expected private store file ACL: %v", err)
	}

	gotGate, ok := store.Get(rGate.ID)
	if !ok || gotGate.PendingGate == nil {
		t.Fatalf("Get gate failed: ok=%v got=%+v", ok, gotGate)
	}
	gotGate.PendingGate.Title = "MUTATED"
	gotGate2, _ := store.Get(rGate.ID)
	if gotGate2.PendingGate.Title == "MUTATED" {
		t.Fatal("PendingGate was aliased across Get callers")
	}

	reopened, err := OpenRunStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	reActive, ok := reopened.Get(rActive.ID)
	if !ok || reActive.Status != RunFailed || !strings.Contains(reActive.Error, "Host restarted") {
		t.Fatalf("expected active run reconciled to failed after restart, got ok=%v status=%s err=%q", ok, reActive.Status, reActive.Error)
	}
	if reActive.Steps[0].Status != StepFailed {
		t.Fatalf("expected active step transitioned to failed, got %s", reActive.Steps[0].Status)
	}
	if len(reActive.Steps[0].Output) > maxStepOutputBytes {
		t.Fatalf("expected truncated step output <= %d, got %d", maxStepOutputBytes, len(reActive.Steps[0].Output))
	}
	reGate, ok := reopened.Get(rGate.ID)
	if !ok || reGate.Status != RunAwaitingPlanApproval || reGate.PendingGate == nil {
		t.Fatalf("expected awaiting_plan_approval run preserved across restart, got %+v", reGate)
	}
}

func TestRunStoreRetentionPrunesTerminalFirst(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := OpenRunStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.maxRuns = 2

	_ = store.Save(Run{ID: "orch_0000000000000001", ConversationID: "c1", Status: RunCompleted, UpdatedAt: 10})
	_ = store.Save(Run{ID: "orch_0000000000000002", ConversationID: "c2", Status: RunAwaitingDeployApproval, PendingGate: &PendingGate{Gate: "deploy_approval", Title: "Deploy"}, UpdatedAt: 5})
	_ = store.Save(Run{ID: "orch_0000000000000003", ConversationID: "c3", Status: RunCompleted, UpdatedAt: 20})

	if _, ok := store.Get("orch_0000000000000001"); ok {
		t.Fatal("expected oldest terminal run evicted before non-terminal gate run")
	}
	if _, ok := store.Get("orch_0000000000000002"); !ok {
		t.Fatal("expected awaiting gate run preserved")
	}
	if _, ok := store.Get("orch_0000000000000003"); !ok {
		t.Fatal("expected newest protected run preserved")
	}
}

func TestRunStoreStepThreadIDsExcludesDoor2SourceThread(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := OpenRunStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = store.Save(Run{
		ID:             "orch_aaaa000000000001",
		ConversationID: "conv_src",
		SourceThreadID: "codex-source-1",
		Status:         RunCompleted,
		Steps: []RunStep{
			{ID: "step-1", Role: RolePlanner, ThreadID: "agy:plan-1", Status: StepCompleted},
			{ID: "step-2", Role: RoleImplementer, ThreadID: "codex-impl-1", Status: StepCompleted},
			{ID: "step-3", Role: RoleReviewer, ThreadID: "", Status: StepSkipped},
		},
		UpdatedAt: 100,
	})
	_ = store.Save(Run{
		ID:             "orch_aaaa000000000002",
		ConversationID: "conv_door1",
		Status:         RunCompleted,
		Steps: []RunStep{
			{ID: "step-1", Role: RoleImplementer, ThreadID: "cc:impl-2", Status: StepCompleted},
			// Defensive: even if a step somehow shared a source thread ID of another run, keep source visible
			{ID: "step-2", Role: RoleReviewer, ThreadID: "codex-source-1", Status: StepCompleted},
		},
		UpdatedAt: 200,
	})

	stepIDs := store.StepThreadIDs()
	for _, want := range []string{"agy:plan-1", "codex-impl-1", "cc:impl-2"} {
		if _, ok := stepIDs[want]; !ok {
			t.Fatalf("expected step thread %q in StepThreadIDs, got %+v", want, stepIDs)
		}
	}
	if _, leaked := stepIDs["codex-source-1"]; leaked {
		t.Fatalf("Door 2 source thread must never be in StepThreadIDs")
	}
	srcIDs := store.SourceThreadIDs()
	if _, ok := srcIDs["codex-source-1"]; !ok || len(srcIDs) != 1 {
		t.Fatalf("unexpected SourceThreadIDs: %+v", srcIDs)
	}
}

func TestRunStoreCloningAndSanitizingUsageAndLeases(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := OpenRunStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := Run{
		ID:               "orch_bbbb000000000001",
		ConversationID:   "conv_usage",
		Status:           RunAwaitingBudgetApproval,
		ReuseRoleThreads: true,
		SoftTokenBudget:  250_000,
		BudgetAlertCount: 1,
		PendingGate: &PendingGate{
			Gate:           "budget_approval",
			Title:          "Token budget",
			ResumeStage:    "implement",
			ResumeRound:    2,
			ResumeFeedback: "fix edge case",
			PromptedAt:     100,
		},
		RoleThreads: map[string]RoleThreadState{
			RoleImplementer: {
				ThreadID:          "thr-impl-1",
				Agent:             "codex",
				AccountID:         "default",
				Workspace:         "/tmp/ws",
				TurnCount:         2,
				LastContextTokens: 45_000,
				ContextWindow:     200_000,
				CumulativeUsage:   StepTokenUsage{TotalTokens: 120_000, CachedInputTokens: 60_000},
			},
		},
		Steps: []RunStep{
			{ID: "step-1", Role: RoleUser, Status: StepCompleted},
			{
				ID:           "step-2",
				Role:         RoleImplementer,
				Agent:        "codex",
				Status:       StepCompleted,
				ReusedThread: false,
				Usage:        &StepTokenUsage{InputTokens: 50_000, CachedInputTokens: 10_000, OutputTokens: 5_000, TotalTokens: 65_000},
			},
			{
				ID:           "step-3",
				Role:         RoleReviewer,
				Agent:        "claude",
				Status:       StepCompleted,
				ReusedThread: true,
				Usage:        &StepTokenUsage{InputTokens: 20_000, CachedInputTokens: 15_000, OutputTokens: 2_000, TotalTokens: 37_000},
			},
		},
		CreatedAt: 100,
		UpdatedAt: 200,
	}
	if err := store.Save(r); err != nil {
		t.Fatal(err)
	}
	got, ok := store.Get(r.ID)
	if !ok {
		t.Fatal("missing saved run")
	}
	if !got.Status.IsAwaitingApproval() || got.TokenUsage.TotalTokens != 102_000 || got.TokenUsage.CachedInputTokens != 25_000 {
		t.Fatalf("unexpected aggregated run usage/status: status=%s usage=%+v", got.Status, got.TokenUsage)
	}
	got.RoleThreads[RoleImplementer] = RoleThreadState{ThreadID: "MUTATED"}
	got.Steps[1].Usage.TotalTokens = 999
	again, _ := store.Get(r.ID)
	if again.RoleThreads[RoleImplementer].ThreadID != "thr-impl-1" || again.Steps[1].Usage.TotalTokens != 65_000 {
		t.Fatalf("cloneRun leaked aliasing across Get: %+v", again)
	}
}

func TestRunStoreDeletePersistsAndRollsBackOnSaveFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := OpenRunStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	keep := Run{ID: "orch_cccc000000000001", ConversationID: "c1", Status: RunCompleted, UpdatedAt: 100}
	drop := Run{ID: "orch_cccc000000000002", ConversationID: "c2", Status: RunFailed, Workspace: "/gone/ws", UpdatedAt: 200}
	if err := store.Save(keep); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(drop); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Delete("bad-id"); err == nil {
		t.Fatal("expected invalid run id error")
	}
	if _, ok, err := store.Delete("orch_dddd000000000001"); err != nil || ok {
		t.Fatalf("expected missing run delete -> (false, nil), got ok=%v err=%v", ok, err)
	}

	deleted, ok, err := store.Delete(drop.ID)
	if err != nil || !ok || deleted.ID != drop.ID {
		t.Fatalf("Delete failed: deleted=%+v ok=%v err=%v", deleted, ok, err)
	}
	reopened, err := OpenRunStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := reopened.Get(drop.ID); exists {
		t.Fatal("deleted run reappeared after reload")
	}
	if _, exists := reopened.Get(keep.ID); !exists {
		t.Fatal("unrelated run disappeared after delete")
	}

	// Simulate saveLocked failure by replacing store file with a non-empty directory.
	storePath := filepath.Join(dir, runStoreFileName)
	if err := os.Remove(storePath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(storePath, "block"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Delete(keep.ID); err == nil {
		t.Fatal("expected save failure when target path is a directory")
	}
	if _, exists := store.Get(keep.ID); !exists {
		t.Fatal("expected in-memory rollback when Delete persistence fails")
	}
}
