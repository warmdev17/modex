package conversation

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestEnsureResolvePersistenceAndMultiExecutionBinding(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	c1, err := store.EnsureForThread("oc:111", "opencode", "/work/modex", "Refactor")
	if err != nil || !strings.HasPrefix(c1.ID, "conv_") || c1.LegacyID != "oc:111" {
		t.Fatalf("unexpected conversation: %+v err=%v", c1, err)
	}
	// Idempotent: second EnsureForThread returns identical neutral ID!
	c1Again, err := store.EnsureForThread("oc:111", "opencode", "/work/modex", "Refactor v2")
	if err != nil || c1Again.ID != c1.ID || c1Again.Title != "Refactor v2" {
		t.Fatalf("expected same conv ID on re-ensure, got %+v err=%v", c1Again, err)
	}

	// Bind a second cross-provider execution (future Modex Orchestrator reviewer!) under the same conversation!
	if err := store.BindExecution(c1.ID, ExecutionBinding{
		ExecID:   "exec-rev-1",
		Runtime:  "antigravity",
		NativeID: "agy:rev-99",
		Role:     "reviewer",
		Status:   "running",
	}); err != nil {
		t.Fatalf("BindExecution failed: %v", err)
	}

	// Reload from disk and verify bidirectional resolution & private ACL!
	if err := hoststate.Validate(filepath.Join(dir, "conversations.json"), false); err != nil {
		t.Fatalf("conversations.json ACL validation failed: %v", err)
	}
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	wire1, got1, ok := reloaded.ResolveThreadID(c1.ID)
	if !ok || wire1 != "oc:111" || len(got1.Executions) != 2 {
		t.Fatalf("ResolveThreadID(conv_id) failed: ok=%v wire=%q got=%+v", ok, wire1, got1)
	}
	wire2, got2, ok := reloaded.ResolveThreadID("oc:111")
	if !ok || wire2 != "oc:111" || got2.ID != c1.ID {
		t.Fatalf("ResolveThreadID(legacy) failed: ok=%v wire=%q got=%+v", ok, wire2, got2)
	}

	// Archive / rename / delete lifecycle sync.
	archived := true
	reloaded.UpdateMetadata("oc:111", "Renamed", &archived)
	_, got3, _ := reloaded.ResolveThreadID(c1.ID)
	if !got3.Archived || got3.Title != "Renamed" {
		t.Fatalf("UpdateMetadata did not sync: %+v", got3)
	}
	if err := reloaded.SetProjectID("oc:111", "proj_abc123"); err != nil {
		t.Fatalf("SetProjectID failed: %v", err)
	}
	reloaded2, err := Open(dir)
	if err != nil {
		t.Fatalf("reload2 failed: %v", err)
	}
	_, gotProj, ok := reloaded2.ResolveThreadID("oc:111")
	if !ok || gotProj.ProjectID != "proj_abc123" {
		t.Fatalf("expected persisted ProjectID proj_abc123, got %+v", gotProj)
	}
	if err := reloaded2.ClearProjectID("proj_abc123"); err != nil {
		t.Fatalf("ClearProjectID failed: %v", err)
	}
	_, gotCleared, _ := reloaded2.ResolveThreadID("oc:111")
	if gotCleared.ProjectID != "" {
		t.Fatalf("expected cleared ProjectID, got %q", gotCleared.ProjectID)
	}
	if err := reloaded2.Delete("oc:111"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, _, ok := reloaded2.ResolveThreadID(c1.ID); ok {
		t.Fatalf("expected deleted conversation removed")
	}
}

func TestRetentionCapPrunesArchivedFirstAndRejectsSymlink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.maxRecords = 3

	c1, _ := store.EnsureForThread("t1", "codex", "/work", "one")
	archived := true
	store.UpdateMetadata("t1", "", &archived)
	c2, _ := store.EnsureForThread("t2", "codex", "/work", "two")
	c3, _ := store.EnsureForThread("t3", "codex", "/work", "three")
	c4, _ := store.EnsureForThread("t4", "codex", "/work", "four")

	if _, _, ok := store.ResolveThreadID(c1.ID); ok {
		t.Fatalf("expected archived c1 evicted first")
	}
	for _, keep := range []Conversation{c2, c3, c4} {
		if _, _, ok := store.ResolveThreadID(keep.ID); !ok {
			t.Fatalf("expected active conversation %s preserved", keep.ID)
		}
	}

	if runtime.GOOS != "windows" {
		badDir := filepath.Join(t.TempDir(), "bad")
		if err := os.Mkdir(badDir, 0700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "target.json")
		_ = os.WriteFile(target, []byte(`[]`), 0600)
		if err := os.Symlink(target, filepath.Join(badDir, "conversations.json")); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(badDir); err == nil {
			t.Fatalf("expected symlinked conversations.json rejected")
		}
	}
}

func TestPruneNeverSelfEvictsAndRollsBackOnSaveFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.maxRecords = 2
	// Insert two existing active entries at capacity.
	c1, err := store.EnsureForThread("t1", "codex", "/work", "one")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := store.EnsureForThread("t2", "codex", "/work", "two")
	if err != nil {
		t.Fatal(err)
	}
	// Even under rapid same-ms insertions, the newly ensured record must NEVER be self-evicted.
	for i := 0; i < 16; i++ {
		leg := "burst-" + string(rune('a'+i))
		rec, err := store.EnsureForThread(leg, "codex", "/work", leg)
		if err != nil {
			t.Fatalf("EnsureForThread(%s): %v", leg, err)
		}
		if _, _, ok := store.ResolveThreadID(rec.ID); !ok {
			t.Fatalf("newly inserted record %s was self-evicted!", rec.ID)
		}
	}
	_ = c1
	_ = c2

	// Simulate save failure by pointing store.path into a non-existent directory;
	// evicted records must be rolled back into memory intact!
	beforeIDs := make([]string, 0, len(store.byID))
	for id := range store.byID {
		beforeIDs = append(beforeIDs, id)
	}
	store.path = filepath.Join(dir, "missing-subdir", "conversations.json")
	if _, err := store.EnsureForThread("will-fail", "codex", "/work", "fail"); err == nil {
		t.Fatal("expected save failure")
	}
	if _, _, ok := store.ResolveThreadID("will-fail"); ok {
		t.Fatal("failed insert leaked into memory")
	}
	for _, id := range beforeIDs {
		if _, _, ok := store.ResolveThreadID(id); !ok {
			t.Fatalf("evicted record %s was not rolled back on save failure", id)
		}
	}
	if err := store.Delete(beforeIDs[0]); err == nil {
		t.Fatal("expected Delete save failure")
	}
	if _, _, ok := store.ResolveThreadID(beforeIDs[0]); !ok {
		t.Fatalf("expected record %s rolled back on Delete save failure", beforeIDs[0])
	}
}

func TestStoreByProjectID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureForThread("t1", "codex", "/work/a", "A1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureForThread("t2", "antigravity", "/work/a", "A2"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureForThread("t3", "codex", "/work/b", "B1"); err != nil {
		t.Fatal(err)
	}
	_ = store.SetProjectID("t1", "proj_a")
	_ = store.SetProjectID("t2", "proj_a")
	_ = store.SetProjectID("t3", "proj_b")

	matched := store.ByProjectID("proj_a")
	if len(matched) != 2 {
		t.Fatalf("expected 2 records for proj_a, got %+v", matched)
	}
	got := map[string]bool{}
	for _, rec := range matched {
		got[rec.LegacyID] = true
	}
	if !got["t1"] || !got["t2"] || got["t3"] {
		t.Fatalf("unexpected ByProjectID set: %+v", got)
	}
	if len(store.ByProjectID("")) != 0 || len(store.ByProjectID("proj_missing")) != 0 {
		t.Fatalf("expected empty slice for blank/missing project")
	}
}

func TestCreateNeutralGetAndResolveMultipleExecutions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	conv, err := store.CreateNeutral("/work/modex", "proj_1", "Phase 4B Orchestrator", "orchestrator")
	if err != nil {
		t.Fatalf("CreateNeutral failed: %v", err)
	}
	if !strings.HasPrefix(conv.ID, "conv_") || conv.LegacyID != "" || conv.PrimaryRuntime != "orchestrator" {
		t.Fatalf("unexpected neutral conversation: %+v", conv)
	}
	got, ok := store.Get(conv.ID)
	if !ok || got.ID != conv.ID || got.ProjectID != "proj_1" {
		t.Fatalf("Get failed: ok=%v got=%+v", ok, got)
	}
	wire, resolved, ok := store.ResolveThreadID(conv.ID)
	if !ok || wire != conv.ID || resolved.ID != conv.ID {
		t.Fatalf("ResolveThreadID on neutral conv_ failed: ok=%v wire=%q resolved=%+v", ok, wire, resolved)
	}
	if err := store.BindExecution(conv.ID, ExecutionBinding{
		ExecID:   "step-1",
		Runtime:  "antigravity",
		NativeID: "agy:plan-1",
		Role:     "planner",
		Status:   "completed",
	}); err != nil {
		t.Fatalf("BindExecution planner failed: %v", err)
	}
	if err := store.BindExecution(conv.ID, ExecutionBinding{
		ExecID:       "step-2",
		Runtime:      "codex",
		NativeID:     "thr_impl_1",
		Role:         "implementer",
		ParentExecID: "step-1",
		Worktree:     "/tmp/wt-1",
		Status:       "running",
	}); err != nil {
		t.Fatalf("BindExecution implementer failed: %v", err)
	}
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	after, ok := reloaded.Get(conv.ID)
	if !ok || len(after.Executions) != 2 || after.Executions[1].ParentExecID != "step-1" || after.Executions[1].Worktree != "/tmp/wt-1" {
		t.Fatalf("unexpected reloaded neutral conversation: ok=%v after=%+v", ok, after)
	}

	stepNative := reloaded.StepNativeIDs()
	if _, ok := stepNative["agy:plan-1"]; !ok {
		t.Fatalf("expected agy:plan-1 in StepNativeIDs, got %+v", stepNative)
	}
	if _, ok := stepNative["thr_impl_1"]; !ok {
		t.Fatalf("expected thr_impl_1 in StepNativeIDs, got %+v", stepNative)
	}
	// Primary/legacy chat thread IDs must never appear in StepNativeIDs.
	_, _ = reloaded.EnsureForThread("user-primary-1", "codex", "/work/modex", "User chat")
	_ = reloaded.BindExecution("conv_does_not_exist", ExecutionBinding{ExecID: "ignored", Role: "reviewer", NativeID: "ignored"})
	if _, leaked := reloaded.StepNativeIDs()["user-primary-1"]; leaked {
		t.Fatalf("primary chat must not be included in StepNativeIDs")
	}
}

func TestTouchActivityWithoutFabricatingPassiveTimestamps(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ensured := store.EnsureBatch([]EnsureItem{
		{LegacyID: "legacy-passive", RuntimeID: "codex", Workspace: "/work/modex", Title: "Passive"},
	})
	passive, ok := ensured["legacy-passive"]
	if !ok {
		t.Fatalf("expected EnsureBatch record")
	}
	if passive.LastActiveAt != 0 {
		t.Fatalf("expected passive EnsureBatch LastActiveAt=0, got %d", passive.LastActiveAt)
	}
	if _, _, resolvedOK := store.ResolveThreadID("legacy-passive"); !resolvedOK {
		t.Fatal("expected passive thread to resolve")
	}

	store.TouchActivity("legacy-passive")
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.Get(passive.ID)
	if !ok || got.LastActiveAt <= 0 {
		t.Fatalf("expected TouchActivity to persist LastActiveAt > 0 across reload, got ok=%v rec=%+v", ok, got)
	}
}
