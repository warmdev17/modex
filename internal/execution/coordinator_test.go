package execution

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

type stubPolicy struct {
	limit int
}

func (p stubPolicy) AllowStart(_ context.Context, _, _ string, activeCount int) error {
	if p.limit > 0 && activeCount >= p.limit {
		return errors.New("concurrency limit reached")
	}
	return nil
}

type recordingHooks struct {
	mu        sync.Mutex
	beforeErr error
	before    []TurnEvent
	after     []TurnEvent
}

func (h *recordingHooks) BeforeTurnStart(_ context.Context, ev TurnEvent) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.before = append(h.before, ev)
	return h.beforeErr
}

func (h *recordingHooks) AfterTurnComplete(_ context.Context, ev TurnEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.after = append(h.after, ev)
}

func TestCoordinatorPhaseTransitionsAndDecisionRestore(t *testing.T) {
	now := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)
	c := NewCoordinator(WithNow(func() time.Time { return now }))

	snap := c.Start("oc:1", "opencode", "turn-1", now)
	if snap.Phase != PhaseWorking || snap.TurnID != "turn-1" || !snap.StartedAt.Equal(now) {
		t.Fatalf("unexpected initial snapshot: %+v", snap)
	}
	if c.ActiveCount() != 1 {
		t.Fatalf("expected ActiveCount=1, got %d", c.ActiveCount())
	}

	// Subagent starts, parent goes idle -> waiting_subagents while preserving StartedAt.
	now = now.Add(15 * time.Second)
	snap, ok := c.SetActiveSubagents("oc:1", []string{"sub-1", "sub-1", "sub-2"})
	if !ok || snap.ActiveSubagents != 2 || snap.Phase != PhaseWorking {
		t.Fatalf("expected working with 2 deduped subagents, got ok=%v snap=%+v", ok, snap)
	}
	snap, ok = c.SetParentBusy("oc:1", false)
	if !ok || snap.Phase != PhaseWaitingSubagents || !snap.StartedAt.Equal(time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)) {
		t.Fatalf("expected waiting_subagents preserving StartedAt, got ok=%v snap=%+v", ok, snap)
	}

	// Pending decision overrides phase -> waiting_decision, resolving restores waiting_subagents.
	snap, ok = c.SetPendingDecisions("oc:1", 1)
	if !ok || snap.Phase != PhaseWaitingDecision || snap.PendingDecisions != 1 {
		t.Fatalf("expected waiting_decision, got ok=%v snap=%+v", ok, snap)
	}
	snap, ok = c.SetPendingDecisions("oc:1", 0)
	if !ok || snap.Phase != PhaseWaitingSubagents || snap.PendingDecisions != 0 {
		t.Fatalf("expected waiting_subagents after decision resolved, got ok=%v snap=%+v", ok, snap)
	}

	// Stale Complete for a mismatched turnID must NOT clear the active turn.
	if _, cleared := c.Complete("oc:1", "turn-stale", "completed"); cleared {
		t.Fatalf("stale turn completion should be ignored")
	}
	if c.ActiveCount() != 1 {
		t.Fatalf("expected ActiveCount still 1 after stale Complete, got %d", c.ActiveCount())
	}

	// Parent wakes up -> working again under same StartedAt.
	snap, ok = c.SetParentBusy("oc:1", true)
	if !ok || snap.Phase != PhaseWorking {
		t.Fatalf("expected working after parent wake, got ok=%v snap=%+v", ok, snap)
	}
	// Matching Complete removes entry cleanly.
	done, cleared := c.Complete("oc:1", "turn-1", "completed")
	if !cleared || done.Phase != PhaseIdle {
		t.Fatalf("expected Complete to clear turn, got cleared=%v done=%+v", cleared, done)
	}
	if c.ActiveCount() != 0 || len(c.ActiveIDs()) != 0 {
		t.Fatalf("expected no active executions after Complete, got %d", c.ActiveCount())
	}
}

func TestCoordinatorBeforeStartPolicyAndHooks(t *testing.T) {
	hooks := &recordingHooks{}
	c := NewCoordinator(WithPolicy(stubPolicy{limit: 1}), WithHooks(hooks))

	ev1 := TurnEvent{ThreadID: "t1", Runtime: "opencode", TurnID: "u1", Workspace: "/ws"}
	if err := c.CheckAndBeforeStart(context.Background(), ev1); err != nil {
		t.Fatalf("expected first start allowed, got %v", err)
	}
	c.Start("t1", "opencode", "u1", time.Now())

	ev2 := TurnEvent{ThreadID: "t2", Runtime: "codex", TurnID: "u2", Workspace: "/ws"}
	if err := c.CheckAndBeforeStart(context.Background(), ev2); err == nil {
		t.Fatalf("expected second start blocked by concurrency policy")
	}

	hooks.beforeErr = errors.New("checkpoint snapshot failed")
	c.Complete("t1", "u1", "completed")
	if err := c.CheckAndBeforeStart(context.Background(), ev2); err == nil {
		t.Fatalf("expected BeforeTurnStart error to abort")
	}
	hooks.mu.Lock()
	afterLen := len(hooks.after)
	afterStatus := ""
	if afterLen > 0 {
		afterStatus = hooks.after[0].Status
	}
	hooks.mu.Unlock()
	if afterLen != 1 || afterStatus != "completed" {
		t.Fatalf("expected 1 AfterTurnComplete(completed), got len=%d status=%q", afterLen, afterStatus)
	}
}

func TestActiveInWorkspaceCanonicalizesSymlinksAndIgnoresIdle(t *testing.T) {
	c := NewCoordinator()
	realDir := t.TempDir()
	otherDir := t.TempDir()
	linkDir := t.TempDir() + "/repo-link"
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	c.StartInWorkspace("codex-1", "codex", "turn-1", realDir, time.Now())
	snap, busy := c.ActiveInWorkspace(linkDir)
	if !busy || snap.ThreadID != "codex-1" || snap.Runtime != "codex" {
		t.Fatalf("expected symlinked workspace to detect active execution, got busy=%v snap=%+v", busy, snap)
	}
	if _, otherBusy := c.ActiveInWorkspace(otherDir); otherBusy {
		t.Fatal("unrelated workspace must not report busy")
	}

	c.Complete("codex-1", "turn-1", "completed")
	if _, stillBusy := c.ActiveInWorkspace(realDir); stillBusy {
		t.Fatal("completed execution must not keep workspace busy")
	}
}

func TestCoordinatorConcurrentAccess(t *testing.T) {
	c := NewCoordinator()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("oc:%d", idx)
			turn := fmt.Sprintf("turn-%d", idx)
			c.Start(id, "opencode", turn, time.Now())
			c.SetActiveSubagents(id, []string{"c1", "c2"})
			c.SetParentBusy(id, false)
			c.AddPendingDecision(id)
			_, _ = c.Snapshot(id)
			_ = c.ActiveIDs()
			c.RemovePendingDecision(id)
			c.SetParentBusy(id, true)
			c.Complete(id, turn, "completed")
		}(i)
	}
	wg.Wait()
	if c.ActiveCount() != 0 {
		t.Fatalf("expected 0 active executions after concurrent stress, got %d", c.ActiveCount())
	}
}

func TestAnnotateReadResultAndExecutionUpdatedParams(t *testing.T) {
	res := map[string]any{"thread": map[string]any{"id": "oc:1"}}
	elapsed := int64(42000)
	AnnotateReadResult(res, true, "turn-1", &elapsed, PhaseWaitingSubagents)
	if res["active_turn"] != true || res["active_turn_id"] != "turn-1" || res["active_turn_elapsed_ms"] != int64(42000) || res["execution_phase"] != string(PhaseWaitingSubagents) {
		t.Fatalf("unexpected annotated active result: %#v", res)
	}

	AnnotateReadResult(res, false, "", nil, PhaseIdle)
	if res["active_turn"] != false || res["active_turn_id"] != "" || res["execution_phase"] != string(PhaseIdle) {
		t.Fatalf("unexpected annotated idle result: %#v", res)
	}
	if _, has := res["active_turn_elapsed_ms"]; has {
		t.Fatalf("expected active_turn_elapsed_ms removed when idle")
	}

	start := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)
	params := ExecutionUpdatedParams("oc:1", Snapshot{
		ThreadID:        "oc:1",
		TurnID:          "turn-1",
		Phase:           PhaseWaitingSubagents,
		StartedAt:       start,
		ActiveSubagents: 2,
	}, start.Add(5*time.Second))
	if params["threadId"] != "oc:1" || params["turnId"] != "turn-1" || params["phase"] != "waiting_subagents" || params["activeSubagents"] != 2 || params["elapsedMs"] != int64(5000) {
		t.Fatalf("unexpected ExecutionUpdatedParams: %#v", params)
	}
}

func TestCoordinatorRestoreLockExcludesTurnsAndFailsClosedOnUnknownWorkspace(t *testing.T) {
	c := NewCoordinator()
	ws := t.TempDir()

	// Active turn with empty workspace fails closed and blocks AcquireRestore.
	c.Start("codex-unknown", "codex", "turn-1", time.Now())
	if _, ok := c.AcquireRestore(ws); ok {
		t.Fatalf("expected AcquireRestore blocked while active turn has unknown workspace")
	}
	c.Complete("codex-unknown", "turn-1", "completed")

	// Idle workspace acquires restore lock, blocking new turns and concurrent restores.
	if got := c.RestoringCount(); got != 0 {
		t.Fatalf("expected RestoringCount=0 before AcquireRestore, got %d", got)
	}
	release, ok := c.AcquireRestore(ws)
	if !ok {
		t.Fatalf("expected AcquireRestore to succeed on idle workspace")
	}
	if got := c.RestoringCount(); got != 1 {
		t.Fatalf("expected RestoringCount=1 while restore lock held, got %d", got)
	}
	if _, ok2 := c.AcquireRestore(ws); ok2 {
		t.Fatalf("expected second concurrent AcquireRestore to fail")
	}
	if _, active := c.ActiveInWorkspace(ws); !active {
		t.Fatalf("expected ActiveInWorkspace true while restore lock is held")
	}
	if err := c.CheckWorkspaceIdleForStart(ws); err != ErrWorkspaceRestoreInProgress {
		t.Fatalf("expected ErrWorkspaceRestoreInProgress, got %v", err)
	}
	if err := c.CheckAndBeforeStart(context.Background(), TurnEvent{ThreadID: "oc:1", Runtime: "opencode", Workspace: ws}); err != ErrWorkspaceRestoreInProgress {
		t.Fatalf("expected CheckAndBeforeStart blocked during restore, got %v", err)
	}
	release()
	if got := c.RestoringCount(); got != 0 {
		t.Fatalf("expected RestoringCount=0 after release, got %d", got)
	}

	if err := c.CheckWorkspaceIdleForStart(ws); err != nil {
		t.Fatalf("expected workspace idle after release, got %v", err)
	}
}
