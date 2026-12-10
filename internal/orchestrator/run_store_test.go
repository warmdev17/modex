package orchestrator

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunStorePersistenceRestartRecoveryAndCloning(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0700); err != nil {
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

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, runStoreFileName))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("expected 0600 store file, got err=%v mode=%v", err, info.Mode())
		}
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
	if err := os.Mkdir(dir, 0700); err != nil {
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
