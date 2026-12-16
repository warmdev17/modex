package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/antigravity"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/projects"
	modexruntime "github.com/warmdev/modex/internal/runtime"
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

func (f *fakeWorkerAdapter) Descriptor() modexruntime.Descriptor {
	return modexruntime.Descriptor{ID: f.id, Label: f.label, AttachOrder: 40}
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
	reg := modexruntime.NewRegistry()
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
	if resolved, _, ok := convs.ResolveThreadID("cc:worker-1"); ok || resolved != "" {
		t.Fatalf("expected failed spawn to remove orphaned conversation binding, still resolved to %q (ok=%v)", resolved, ok)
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

func writeWorkerFakeAgy(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("python shebang fixture requires POSIX execution")
	}
	script := filepath.Join(dir, "fake-agy-worker")
	body := `#!/usr/bin/env python3
import sys, json

args = sys.argv[1:]
if len(args) >= 1 and args[0] == "models":
    print("fixture-default\tDefault")
    print("alt-model\tAlt")
    sys.exit(0)

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

model_val = "fixture-default"
effort_val = "medium"
mode_val = "code"
pending_ids = []

def current_opts():
    return [
        {
            "id": "model",
            "type": "select",
            "name": "Model",
            "category": "model",
            "currentValue": model_val,
            "options": [
                {"value": "fixture-default", "name": "Default"},
                {"value": "alt-model", "name": "Alt"},
            ],
        },
        {
            "id": "thought_level",
            "type": "select",
            "name": "Thinking Effort",
            "category": "thought_level",
            "currentValue": effort_val,
            "options": [
                {"value": "low", "name": "Low"},
                {"value": "medium", "name": "Medium"},
                {"value": "high", "name": "High"},
            ],
        },
        {
            "id": "mode",
            "type": "select",
            "name": "Mode",
            "category": "mode",
            "currentValue": mode_val,
            "options": [{"value": "code", "name": "Code"}],
        },
    ]

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    req = json.loads(raw)
    rid = req.get("id")
    method = req.get("method", "")
    params = req.get("params") or {}
    if method == "initialize":
        emit({
            "jsonrpc": "2.0",
            "id": rid,
            "result": {
                "protocolVersion": 1,
                "agentInfo": {"name": "Antigravity ACP Server", "version": "1.5.17"},
                "agentCapabilities": {
                    "loadSession": True,
                    "promptCapabilities": {"image": True, "embeddedContext": True},
                    "sessionCapabilities": {"list": {}},
                },
            },
        })
    elif method == "session/new":
        emit({"jsonrpc": "2.0", "id": rid, "result": {"sessionId": "native-agy-worker-1", "configOptions": current_opts()}})
    elif method == "session/load":
        emit({"jsonrpc": "2.0", "id": rid, "result": {"configOptions": current_opts()}})
    elif method == "session/set_config_option":
        oid = params.get("configId", "")
        val = params.get("value", "")
        if oid == "model":
            model_val = val
        elif oid == "thought_level":
            effort_val = val
        elif oid == "mode":
            mode_val = val
        emit({"jsonrpc": "2.0", "id": rid, "result": {"configOptions": current_opts()}})
    elif method == "session/cancel":
        for pid in list(pending_ids):
            emit({"jsonrpc": "2.0", "id": pid, "result": {"stopReason": "cancelled"}})
        pending_ids.clear()
    elif method == "session/prompt":
        sid = params.get("sessionId", "native-agy-worker-1")
        text = " ".join(b.get("text", "") for b in (params.get("prompt") or []) if isinstance(b, dict) and b.get("type") == "text")
        if "WAIT_FOR_STEER" in text or pending_ids:
            pending_ids.append(rid)
            emit({
                "jsonrpc": "2.0",
                "method": "session/update",
                "params": {
                    "sessionId": sid,
                    "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "active:" + text}},
                },
            })
            if "STEER_DONE" in text:
                for pid in list(pending_ids):
                    emit({"jsonrpc": "2.0", "id": pid, "result": {"stopReason": "end_turn"}})
                pending_ids.clear()
            continue
        emit({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": sid,
                "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": f"reply({model_val}/{effort_val}):{text}"}},
            },
        })
        emit({"jsonrpc": "2.0", "id": rid, "result": {"stopReason": "end_turn"}})
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestWorkerHostAntigravityParametersAndLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repo := initHostTestRepo(t)
	if canon, err := filepath.EvalSymlinks(repo); err == nil {
		repo = canon
	}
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
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	pm := projects.NewManager(projStore)
	dc := newDrainController(defaultDrainSettleGrace, func() (int, []string) {
		if n := wStore.ActiveCount(); n > 0 {
			return n, []string{"worker_active"}
		}
		return 0, nil
	}, nil)
	defer dc.Close()

	bin := writeWorkerFakeAgy(t, t.TempDir())
	agyRouter := antigravity.New(ctx, bin, repo, stateDir)
	defer agyRouter.Close()

	reg := modexruntime.NewRegistry()
	reg.Register(newAntigravityAdapter(repo, agyRouter))

	var wh *workerHost
	rawEmit := func(string, json.RawMessage) {}
	getEmit := func() func(string, json.RawMessage) { return wh.WrapEmit(rawEmit) }
	wh = newWorkerHost(repo, reg, convs, pm, wtMgr, nil, nil, wStore, dc, getEmit)
	wrapped := wh.WrapEmit(rawEmit)

	// 1. Upfront validation: Antigravity rejects permission_mode BEFORE creating a worktree.
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     1,
		Method: "workers/spawn",
		Params: json.RawMessage(`{"agent":"antigravity","prompt":"hi","permission_mode":"auto","worktree":true}`),
	}, wrapped); err == nil || !strings.Contains(err.Error(), "permission_mode") {
		t.Fatalf("expected upfront permission_mode refusal, got %v", err)
	}
	if listWT, _ := wtMgr.List(ctx, repo); len(listWT.Worktrees) != 1 {
		t.Fatalf("expected permission_mode rejection before creating worktree, got %d worktrees", len(listWT.Worktrees))
	}

	// 2. Upfront validation: invalid project_id is rejected BEFORE creating a worktree.
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     2,
		Method: "workers/spawn",
		Params: json.RawMessage(`{"agent":"antigravity","prompt":"hi","project_id":"missing-project","worktree":true}`),
	}, wrapped); err == nil {
		t.Fatal("expected invalid project_id refusal before worktree creation")
	}
	if listWT, _ := wtMgr.List(ctx, repo); len(listWT.Worktrees) != 1 {
		t.Fatalf("expected project_id rejection before creating worktree, got %d worktrees", len(listWT.Worktrees))
	}

	// 3. Real Antigravity worker spawn forwards model + effort to threads/start while omitting them from turn/start.
	spawnRes, err := wh.Handle(ctx, bridge.Command{
		ID:     3,
		Method: "workers/spawn",
		Params: json.RawMessage(`{"agent":"antigravity","prompt":"hello antigravity","model":"fixture-default","effort":"high"}`),
	}, wrapped)
	if err != nil {
		t.Fatalf("real antigravity workers/spawn failed: %v", err)
	}
	rec := spawnRes.(map[string]any)["worker"].(worker.Record)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if latest, ok := wStore.Get(rec.ID); ok && latest.Status == worker.StatusCompleted {
			rec = latest
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rec.Status != worker.StatusCompleted || !strings.Contains(rec.OutputPreview, "reply(fixture-default/high):hello antigravity") {
		t.Fatalf("expected completed Antigravity worker using model+effort from threads/start, got %+v", rec)
	}

	// 4. Mid-worker model/effort change rejected cleanly without corrupting worker record.
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     4,
		Method: "workers/send",
		Params: json.RawMessage(`{"worker_id":"` + rec.ID + `","prompt":"switch","model":"alt-model"}`),
	}, wrapped); err == nil || !strings.Contains(err.Error(), "changing model or effort") {
		t.Fatalf("expected Antigravity mid-worker model override refusal, got %v", err)
	}

	// 5. Follow-up workers/send with matching model/effort starts active turn and turn/steer works without model/effort keys.
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     5,
		Method: "workers/send",
		Params: json.RawMessage(`{"worker_id":"` + rec.ID + `","prompt":"WAIT_FOR_STEER task","model":"fixture-default","effort":"high"}`),
	}, wrapped); err != nil {
		t.Fatalf("real antigravity follow-up workers/send failed: %v", err)
	}

	steerDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(steerDeadline) {
		if latest, ok := wStore.Get(rec.ID); ok && latest.Status == worker.StatusRunning && latest.TurnID != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, err := wh.Handle(ctx, bridge.Command{
		ID:     6,
		Method: "workers/send",
		Params: json.RawMessage(`{"worker_id":"` + rec.ID + `","prompt":"STEER_DONE finish","steer":true,"model":"fixture-default","effort":"high"}`),
	}, wrapped); err != nil {
		t.Fatalf("real antigravity workers/send steer failed: %v", err)
	}

	finishDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(finishDeadline) {
		if latest, ok := wStore.Get(rec.ID); ok && latest.Status == worker.StatusCompleted {
			rec = latest
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rec.Status != worker.StatusCompleted || !strings.Contains(rec.OutputPreview, "STEER_DONE") {
		t.Fatalf("expected completed Antigravity worker after steer, got %+v", rec)
	}
}
