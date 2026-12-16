package worker

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if resolved, err := filepath.EvalSymlinks(filepath.Dir(dir)); err == nil && resolved != "" {
		dir = filepath.Join(resolved, "state")
	}
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open worker store: %v", err)
	}
	return st, dir
}

func TestWorkerStorePersistenceRecoveryAndPruning(t *testing.T) {
	st, dir := openTestStore(t)
	now := time.Now().Unix()

	r1 := Record{
		ID:                 NewID(),
		Title:              "Backend API",
		Role:               "coder-be",
		Agent:              "codex",
		ThreadID:           "th-1",
		Workspace:          "/tmp/ws",
		EffectiveWorkspace: "/tmp/wt-1",
		WorktreeID:         "wt_111111111111",
		Status:             StatusRunning,
		Prompt:             "Implement API",
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := st.Upsert(r1); err != nil {
		t.Fatalf("Upsert r1: %v", err)
	}
	if st.ActiveCount() != 1 || !st.ActiveInWorktree("wt_111111111111", "") {
		t.Fatalf("expected r1 active in worktree")
	}
	if err := st.Delete(r1.ID); err != ErrWorkerActive {
		t.Fatalf("expected ErrWorkerActive deleting active worker, got %v", err)
	}

	// Reopening marks stale running records interrupted cleanly.
	st2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	got1, ok := st2.Get(r1.ID)
	if !ok || got1.Status != StatusInterrupted || got1.CompletedAt == nil || !strings.Contains(got1.LastError, "host restarted") {
		t.Fatalf("expected crash-recovered interrupted worker, got ok=%v rec=%+v", ok, got1)
	}
	if st2.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount=0 after recovery, got %d", st2.ActiveCount())
	}

	if err := st2.Delete(r1.ID); err != nil {
		t.Fatalf("Delete recovered worker: %v", err)
	}

	// Verify bounded MaxRecords prunes terminal entries past 256.
	for i := 0; i < MaxRecords+10; i++ {
		ts := now + int64(i)
		if err := st2.Upsert(Record{
			ID:                 NewID(),
			Agent:              "codex",
			ThreadID:           "th-" + strconv.Itoa(i),
			Workspace:          "/tmp/ws",
			EffectiveWorkspace: "/tmp/ws",
			Status:             StatusCompleted,
			Prompt:             "p",
			CreatedAt:          ts,
			UpdatedAt:          ts,
		}); err != nil {
			t.Fatalf("Upsert prune %d: %v", i, err)
		}
	}
	if list := st2.List(ListFilter{}); len(list) != MaxRecords {
		t.Fatalf("expected pruned length %d, got %d", MaxRecords, len(list))
	}

	longDelta := strings.Repeat("a", MaxOutputPreview+500)
	trimmed := AppendPreview("head-", longDelta)
	if len(trimmed) != MaxOutputPreview {
		t.Fatalf("expected preview capped at %d bytes, got %d", MaxOutputPreview, len(trimmed))
	}
}
