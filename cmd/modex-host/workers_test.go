package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/runtime"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

type fakeWorkerAdapter struct {
	id         string
	label      string
	ready      bool
	reason     string
	turnErr    error
	syncDone   bool
	mu         sync.Mutex
	calls      []string
	owned      map[string]bool
	pendingDec map[string]bool
}

func (f *fakeWorkerAdapter) Descriptor() runtime.Descriptor {
	return runtime.Descriptor{ID: f.id, Label: f.label, AttachOrder: 40}
}
func (f *fakeWorkerAdapter) Warmup() {}
func (f *fakeWorkerAdapter) Close()  {}
func (f *fakeWorkerAdapter) Readiness(_ context.Context, _ string) map[string]any {
	return map[string]any{"id": f.id, "label": f.label, "ready": f.ready, "reason": f.reason}
}
func (f *fakeWorkerAdapter) ListModels(context.Context, string, map[string]json.RawMessage, func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []map[string]any{{"id": "default-model", "isDefault": true}}}, nil
}
func (f *fakeWorkerAdapter) PrepareDiscovery(map[string]json.RawMessage, string) (string, func(context.Context, bool) (any, error)) {
	return "", nil
}
func (f *fakeWorkerAdapter) ListThreads(context.Context, map[string]json.RawMessage, string, func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []any{}}, nil
}
func (f *fakeWorkerAdapter) MatchesThread(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owned[id]
}
func (f *fakeWorkerAdapter) IsSubagentThread(string) bool { return false }
func (f *fakeWorkerAdapter) MatchesDecision(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pendingDec[id]
}
func (f *fakeWorkerAdapter) Handle(_ context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	f.mu.Lock()
	f.calls = append(f.calls, cmd.Method)
	f.mu.Unlock()

	switch cmd.Method {
	case "threads/start":
		if f.owned == nil {
			f.owned = map[string]bool{}
		}
		f.owned["cc:worker-1"] = true
		return map[string]any{"thread": map[string]any{"id": "cc:worker-1"}}, true, nil
	case "turn/start":
		if f.turnErr != nil {
			return nil, true, f.turnErr
		}
		if f.syncDone && emit != nil {
			emit("turn/started", json.RawMessage(`{"threadId":"cc:worker-1","turnId":"turn-1"}`))
			emit("item/agentMessage/delta", json.RawMessage(`{"threadId":"cc:worker-1","turnId":"turn-1","delta":"done output"}`))
			emit("turn/completed", json.RawMessage(`{"threadId":"cc:worker-1","turn":{"id":"turn-1","status":"completed"}}`))
		}
		return map[string]any{"turn": map[string]any{"id": "turn-1"}}, true, nil
	case "turn/steer":
		return map[string]any{"turn": map[string]any{"id": "turn-1"}}, true, nil
	case "turn/interrupt":
		if emit != nil {
			emit("turn/completed", json.RawMessage(`{"threadId":"cc:worker-1","turn":{"id":"turn-1","status":"interrupted"}}`))
		}
		return map[string]any{"interrupted": true}, true, nil
	}
	return nil, false, nil
}

func TestWorkerHostReadinessRollbackLifecycleAndCleanup(t *testing.T) {
	ctx := context.Background()
	repo := initHostTestRepo(t)
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	wtMgr, err := worktree.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	wStore, err := worker.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	dc := newDrainController(defaultDrainSettleGrace, func() (int, []string) {
		n := wStore.ActiveCount()
		if n > 0 {
			return n, []string{"worker_active"}
		}
		return 0, nil
	}, nil)
	defer dc.Close()

	var (
		evMu   sync.Mutex
		events []string
	)
	var wh *workerHost
	rawEmit := func(method string, params json.RawMessage) {
		evMu.Lock()
		events = append(events, method)
		evMu.Unlock()
	}
	getEmit := func() func(string, json.RawMessage) {
		return wh.WrapEmit(rawEmit)
	}

	adapter := &fakeWorkerAdapter{
		id:     "claude",
		label:  "Claude Code",
		ready:  false,
		reason: "run claude login first",
	}
	reg := runtime.NewRegistry()
	reg.Register(adapter)

	wh = newWorkerHost(repo, reg, convs, nil, wtMgr, coord, nil, wStore, dc, getEmit)
	wrapped := wh.WrapEmit(rawEmit)

	// 1. Zero-Trust readiness failure refuses spawn cleanly with concrete reason.
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     1,
		Method: "workers/spawn",
		Params: json.RawMessage(`{"agent":"claude","prompt":"build"}`),
	}, wrapped); err == nil || !strings.Contains(err.Error(), "run claude login first") {
		t.Fatalf("expected readiness refusal, got %v", err)
	}

	// 2. turn/start failure rolls back BOTH isolated worktree AND worker record (ActiveCount stays 0).
	adapter.ready = true
	adapter.turnErr = errors.New("turn boot boom")
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     2,
		Method: "workers/spawn",
		Params: json.RawMessage(`{"agent":"claude","prompt":"build","worktree":true}`),
	}, wrapped); err == nil || !strings.Contains(err.Error(), "turn boot boom") {
		t.Fatalf("expected turn/start failure, got %v", err)
	}
	if wh.ActiveCount() != 0 || len(wStore.List(worker.ListFilter{})) != 0 {
		t.Fatalf("expected failed spawn to clean store completely: active=%d list=%d", wh.ActiveCount(), len(wStore.List(worker.ListFilter{})))
	}
	if listWT, _ := wtMgr.List(ctx, repo); len(listWT.Worktrees) != 1 {
		t.Fatalf("expected failed spawn worktree rollback leaving 1 main worktree, got %d", len(listWT.Worktrees))
	}

	// 3. Full live lifecycle: spawn -> streaming delta -> decision -> steer/stop -> cleanup.
	adapter.turnErr = nil
	spawnRes, err := wh.Handle(ctx, bridge.Command{
		ID:     3,
		Method: "workers/spawn",
		Params: json.RawMessage(`{"agent":"claude","role":"coder-be","prompt":"implement endpoint","worktree":true,"parent_conversation_id":"conv_parent"}`),
	}, wrapped)
	if err != nil {
		t.Fatalf("workers/spawn failed: %v", err)
	}
	rec := spawnRes.(map[string]any)["worker"].(worker.Record)
	if rec.Status != worker.StatusRunning || rec.WorktreeID == "" || rec.ConversationID == "" {
		t.Fatalf("unexpected spawned worker record: %+v", rec)
	}
	if snap := dc.Status(); snap.Active != 1 || snap.Reasons[0] != "worker_active" {
		t.Fatalf("expected dc active worker_active, got %+v", snap)
	}

	// worktrees/remove must refuse while worker is active.
	wtDeps := worktreeHandlerDeps{
		mgr:              wtMgr,
		defaultWorkspace: repo,
		workersBusy:      wh.ActiveInWorktree,
	}
	if _, err := handleWorktreeCommand(ctx, wtDeps, bridge.Command{
		ID:     4,
		Method: "worktrees/remove",
		Params: json.RawMessage(`{"worktree_id":"` + rec.WorktreeID + `"}`),
	}, wrapped); err == nil || !strings.Contains(err.Error(), "worktree_busy") {
		t.Fatalf("expected worktree_busy while worker active, got %v", err)
	}

	// Simulate streaming output + decision gate + steer + turn/stop interrupt.
	wrapped("item/agentMessage/delta", json.RawMessage(`{"threadId":"cc:worker-1","turnId":"turn-1","delta":"working on handler"}`))
	wrapped("decision/required", json.RawMessage(`{"threadId":"cc:worker-1","decision_id":"dec-1"}`))
	got, _ := wStore.Get(rec.ID)
	if got.Status != worker.StatusWaitingDecision {
		t.Fatalf("expected waiting_decision, got %q", got.Status)
	}
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     5,
		Method: "workers/send",
		Params: json.RawMessage(`{"worker_id":"` + rec.ID + `","prompt":"continue","steer":true}`),
	}, wrapped); err == nil {
		t.Fatal("expected workers/send refused while waiting_decision")
	}

	wrapped("decision/resolved", json.RawMessage(`{"decision_id":"dec-1"}`))
	got, _ = wStore.Get(rec.ID)
	if got.Status != worker.StatusRunning {
		t.Fatalf("expected running after decision/resolved, got %q", got.Status)
	}

	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     6,
		Method: "workers/send",
		Params: json.RawMessage(`{"worker_id":"` + rec.ID + `","prompt":"focus tests","steer":true}`),
	}, wrapped); err != nil {
		t.Fatalf("workers/send steer failed: %v", err)
	}

	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     7,
		Method: "workers/stop",
		Params: json.RawMessage(`{"worker_id":"` + rec.ID + `"}`),
	}, wrapped); err != nil {
		t.Fatalf("workers/stop failed: %v", err)
	}
	got, _ = wStore.Get(rec.ID)
	if got.Status != worker.StatusInterrupted || wh.ActiveCount() != 0 {
		t.Fatalf("expected interrupted & active=0, got %+v active=%d", got, wh.ActiveCount())
	}

	// Synchronous completion path & follow-up send.
	adapter.syncDone = true
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     8,
		Method: "workers/send",
		Params: json.RawMessage(`{"worker_id":"` + rec.ID + `","prompt":"finish cleanly"}`),
	}, wrapped); err != nil {
		t.Fatalf("follow-up workers/send failed: %v", err)
	}
	got, _ = wStore.Get(rec.ID)
	if got.Status != worker.StatusCompleted || !strings.Contains(got.OutputPreview, "done output") {
		t.Fatalf("expected completed worker with preview, got %+v", got)
	}

	cleanRes, err := wh.Handle(ctx, bridge.Command{
		ID:     9,
		Method: "workers/cleanup",
		Params: json.RawMessage(`{"worker_id":"` + rec.ID + `","remove_worktree":true,"delete_branch":true,"force":true}`),
	}, wrapped)
	if err != nil {
		t.Fatalf("workers/cleanup failed: %v", err)
	}
	cleanMap := cleanRes.(map[string]any)
	if cleanMap["cleaned"] != true || cleanMap["worktree_removed"] != true || cleanMap["branch_deleted"] != true {
		t.Fatalf("unexpected cleanup result: %+v", cleanMap)
	}
	if _, ok := wStore.Get(rec.ID); ok {
		t.Fatal("cleaned worker still in store")
	}
	if listWT, _ := wtMgr.List(ctx, repo); len(listWT.Worktrees) != 1 {
		t.Fatalf("expected cleanup to remove worktree, got %d", len(listWT.Worktrees))
	}

	_ = events
}
