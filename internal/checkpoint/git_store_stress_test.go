package checkpoint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/warmdev/modex/internal/execution"
)

func writeFileAtomicStress(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".stress-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func assertNoLeakedTempOrLocks(t *testing.T, root string) {
	t.Helper()
	var leaked []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, "idx-") ||
			strings.HasPrefix(name, "gi-") ||
			strings.HasSuffix(name, ".lock") ||
			strings.Contains(name, ".tmp") {
			leaked = append(leaked, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk checkpoint root %s: %v", root, err)
	}
	if len(leaked) > 0 {
		t.Fatalf("leaked temp or lock entries under %s: %v", root, leaked)
	}
}

func TestGitStoreShadowRepoConcurrentSnapshotPreviewPrune(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git binary not available")
	}
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "checkpoints")
	st, err := OpenGitStore(root)
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	st.maxPerWS = 5

	gitWS := t.TempDir()
	runRealGit(t, gitWS, "init")
	if err := os.WriteFile(filepath.Join(gitWS, ".gitignore"), []byte("*.log\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitWS, "app.txt"), []byte("init\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runRealGit(t, gitWS, "add", ".gitignore", "app.txt")
	runRealGit(t, gitWS, "commit", "-m", "initial")

	headBefore := runRealGit(t, gitWS, "rev-parse", "HEAD")
	refsBefore := runRealGit(t, gitWS, "for-each-ref")
	indexBefore, err := os.ReadFile(filepath.Join(gitWS, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}

	plainWS := t.TempDir()
	if err := os.WriteFile(filepath.Join(plainWS, "notes.txt"), []byte("plain-init\n"), 0644); err != nil {
		t.Fatal(err)
	}

	orphanRepo := filepath.Join(st.reposDir, "deadbeefdeadbeefdeadbeef.git")
	if err := os.MkdirAll(orphanRepo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphanRepo, "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}

	targets := []struct {
		threadID string
		ws       string
		file     string
	}{
		{"t-git", gitWS, "app.txt"},
		{"t-plain", plainWS, "notes.txt"},
	}

	for _, tgt := range targets {
		if _, err := st.CaptureBefore(ctx, execution.TurnEvent{
			ThreadID: tgt.threadID, Runtime: "codex", Workspace: tgt.ws, Summary: "seed",
		}); err != nil {
			t.Fatalf("seed CaptureBefore(%s): %v", tgt.threadID, err)
		}
	}

	errCh := make(chan error, 64)
	var done atomic.Bool
	var mutatorWG sync.WaitGroup
	var readerWG sync.WaitGroup

	for _, tgt := range targets {
		tgt := tgt
		// Snapshotter + periodic DiscardPending per workspace.
		mutatorWG.Add(1)
		go func() {
			defer mutatorWG.Done()
			for i := 0; i < 12; i++ {
				ev := execution.TurnEvent{
					ThreadID: tgt.threadID, Runtime: "codex", Workspace: tgt.ws,
					TurnID: fmt.Sprintf("%s-turn-%d", tgt.threadID, i), Summary: fmt.Sprintf("step %d", i),
				}
				p := filepath.Join(tgt.ws, tgt.file)
				if err := writeFileAtomicStress(p, []byte(fmt.Sprintf("before-%d\n", i))); err != nil {
					errCh <- err
					return
				}
				if _, err := st.CaptureBefore(ctx, ev); err != nil {
					errCh <- fmt.Errorf("CaptureBefore(%s,%d): %w", tgt.threadID, i, err)
					return
				}
				if i%4 == 0 {
					st.DiscardPending(ev)
					continue
				}
				if err := writeFileAtomicStress(p, []byte(fmt.Sprintf("after-%d\n", i))); err != nil {
					errCh <- err
					return
				}
				if _, err := st.CaptureAfter(ctx, ev); err != nil {
					errCh <- fmt.Errorf("CaptureAfter(%s,%d): %w", tgt.threadID, i, err)
					return
				}
			}
		}()

		// Parallel diff/preview and current-ID readers.
		for r := 0; r < 2; r++ {
			readerWG.Add(1)
			go func() {
				defer readerWG.Done()
				for !done.Load() {
					items, _, err := st.ListWithCurrent(ctx, tgt.threadID, "", tgt.ws, 10)
					if err != nil {
						errCh <- fmt.Errorf("ListWithCurrent(%s): %w", tgt.threadID, err)
						return
					}
					for _, cp := range items {
						if _, err := st.PreviewRestore(ctx, tgt.threadID, "", cp.ID); err != nil && !errors.Is(err, ErrCheckpointNotFound) {
							errCh <- fmt.Errorf("PreviewRestore(%s,%s): %w", tgt.threadID, cp.ID, err)
							return
						}
					}
					_ = st.CurrentCheckpointID(ctx, tgt.threadID, "", tgt.ws)
				}
			}()
		}
	}

	// Concurrent store-wide prune, dry-run, GC, and stats loops.
	mutatorWG.Add(1)
	go func() {
		defer mutatorWG.Done()
		for i := 0; i < 6; i++ {
			if _, err := st.Cleanup(ctx, CleanupOptions{
				DryRun: true, PruneOrphans: true, KeepPerWorkspace: 3, MaxAgeDays: 1, OrphanMinAge: -1,
			}, nil); err != nil {
				errCh <- fmt.Errorf("Cleanup dry-run %d: %w", i, err)
				return
			}
			if _, err := st.Cleanup(ctx, CleanupOptions{
				DryRun: false, PruneOrphans: true, KeepPerWorkspace: 4, OrphanMinAge: -1, RunGC: i == 5,
			}, nil); err != nil {
				errCh <- fmt.Errorf("Cleanup prune %d: %w", i, err)
				return
			}
			if _, err := st.StorageStats(); err != nil {
				errCh <- fmt.Errorf("StorageStats %d: %w", i, err)
				return
			}
		}
	}()

	mutatorWG.Wait()
	done.Store(true)
	readerWG.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// Real Git repo metadata must remain byte-for-byte untouched.
	if headAfter := runRealGit(t, gitWS, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("user HEAD mutated: %s -> %s", headBefore, headAfter)
	}
	if refsAfter := runRealGit(t, gitWS, "for-each-ref"); refsAfter != refsBefore {
		t.Fatalf("user refs mutated: %q -> %q", refsBefore, refsAfter)
	}
	indexAfter, err := os.ReadFile(filepath.Join(gitWS, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("user .git/index mutated")
	}

	// Orphan shadow repo must have been pruned.
	if _, err := os.Stat(orphanRepo); !os.IsNotExist(err) {
		t.Fatalf("expected orphan shadow repo removed, stat err=%v", err)
	}

	// Re-open store from disk to verify index.json integrity and every surviving checkpoint.
	reopened, err := OpenGitStore(root)
	if err != nil {
		t.Fatalf("reopen GitStore: %v", err)
	}
	for _, tgt := range targets {
		items, err := reopened.List(ctx, tgt.threadID, "", tgt.ws, 50)
		if err != nil {
			t.Fatalf("reopened.List(%s): %v", tgt.threadID, err)
		}
		if len(items) == 0 || len(items) > st.maxPerWS {
			t.Fatalf("unexpected surviving checkpoint count for %s: %d (max=%d)", tgt.threadID, len(items), st.maxPerWS)
		}
		for _, cp := range items {
			if _, err := reopened.PreviewRestore(ctx, tgt.threadID, "", cp.ID); err != nil {
				t.Fatalf("reopened.PreviewRestore(%s,%s): %v", tgt.threadID, cp.ID, err)
			}
		}
	}
	assertNoLeakedTempOrLocks(t, root)
}

func TestGitStoreConcurrentRestorePreviewAndMultiWorkspaceContention(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git binary not available")
	}
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "checkpoints")
	st, err := OpenGitStore(root)
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	st.maxPerWS = 4

	wsRestore := t.TempDir()
	wsActive := t.TempDir()
	wsEphemeral := filepath.Join(t.TempDir(), "ephemeral")
	if err := os.MkdirAll(wsEphemeral, 0755); err != nil {
		t.Fatal(err)
	}
	for _, ws := range []string{wsRestore, wsActive, wsEphemeral} {
		if err := os.WriteFile(filepath.Join(ws, "work.txt"), []byte("v0\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cpRestoreBase, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-restore", Runtime: "codex", Workspace: wsRestore, Summary: "base",
	})
	if err != nil {
		t.Fatalf("seed restore workspace: %v", err)
	}
	if _, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-active", Runtime: "codex", Workspace: wsActive, Summary: "base",
	}); err != nil {
		t.Fatalf("seed active workspace: %v", err)
	}
	evEph := execution.TurnEvent{
		ThreadID: "t-eph", ConversationID: "c-eph", Runtime: "codex", Workspace: wsEphemeral, Summary: "eph",
	}
	if _, err := st.CaptureBefore(ctx, evEph); err != nil {
		t.Fatalf("seed ephemeral workspace: %v", err)
	}
	if _, err := st.CaptureAfter(ctx, evEph); err != nil {
		t.Fatalf("finish ephemeral turn: %v", err)
	}

	var restoreBusy atomic.Bool
	var stopReaders atomic.Bool
	errCh := make(chan error, 32)
	var mutatorWG sync.WaitGroup
	var readerWG sync.WaitGroup

	// Worker 1: snapshot + restore + undo-of-undo on wsRestore with busy flag toggling.
	mutatorWG.Add(1)
	go func() {
		defer mutatorWG.Done()
		workFile := filepath.Join(wsRestore, "work.txt")
		for i := 0; i < 4; i++ {
			restoreBusy.Store(true)
			ev := execution.TurnEvent{
				ThreadID: "t-restore", Runtime: "codex", Workspace: wsRestore, Summary: fmt.Sprintf("r-%d", i),
			}
			if err := writeFileAtomicStress(workFile, []byte(fmt.Sprintf("mod-%d\n", i))); err != nil {
				restoreBusy.Store(false)
				errCh <- err
				return
			}
			if _, err := st.CaptureBefore(ctx, ev); err != nil {
				restoreBusy.Store(false)
				errCh <- fmt.Errorf("restore CaptureBefore %d: %w", i, err)
				return
			}
			if err := writeFileAtomicStress(workFile, []byte(fmt.Sprintf("done-%d\n", i))); err != nil {
				restoreBusy.Store(false)
				errCh <- err
				return
			}
			if _, err := st.CaptureAfter(ctx, ev); err != nil {
				restoreBusy.Store(false)
				errCh <- fmt.Errorf("restore CaptureAfter %d: %w", i, err)
				return
			}
			restoreBusy.Store(false)

			res, err := st.Restore(ctx, "t-restore", "", cpRestoreBase.ID)
			if err != nil && !errors.Is(err, ErrCheckpointNotFound) {
				errCh <- fmt.Errorf("Restore %d: %w", i, err)
				return
			}
			if err == nil && res.UndoCheckpointID != "" {
				if _, err := st.Restore(ctx, "t-restore", "", res.UndoCheckpointID); err != nil && !errors.Is(err, ErrCheckpointNotFound) {
					errCh <- fmt.Errorf("Undo Restore %d: %w", i, err)
					return
				}
			}
		}
	}()

	// Worker 2: high-churn snapshot + prune on wsActive contending on index.json.
	mutatorWG.Add(1)
	go func() {
		defer mutatorWG.Done()
		workFile := filepath.Join(wsActive, "work.txt")
		for i := 0; i < 8; i++ {
			ev := execution.TurnEvent{
				ThreadID: "t-active", Runtime: "codex", Workspace: wsActive, Summary: fmt.Sprintf("a-%d", i),
			}
			if err := writeFileAtomicStress(workFile, []byte(fmt.Sprintf("active-%d\n", i))); err != nil {
				errCh <- err
				return
			}
			if _, err := st.CaptureBefore(ctx, ev); err != nil {
				errCh <- fmt.Errorf("active CaptureBefore %d: %w", i, err)
				return
			}
			if _, err := st.PreviewRestore(ctx, "t-active", "", cpRestoreBase.ID); !errors.Is(err, ErrCheckpointNotFound) {
				errCh <- fmt.Errorf("expected ownership isolation ErrCheckpointNotFound, got %v", err)
				return
			}
		}
	}()

	// Worker 3: delete ephemeral workspace and run concurrent Cleanup with busy callback.
	mutatorWG.Add(1)
	go func() {
		defer mutatorWG.Done()
		if err := os.RemoveAll(wsEphemeral); err != nil {
			errCh <- err
			return
		}
		for i := 0; i < 4; i++ {
			if _, err := st.Cleanup(ctx, CleanupOptions{
				DryRun: false, PruneOrphans: true, KeepPerWorkspace: 3, OrphanMinAge: -1,
			}, func(canonWS string) bool {
				return canonWS == cpRestoreBase.Workspace && restoreBusy.Load()
			}); err != nil {
				errCh <- fmt.Errorf("Cleanup %d: %w", i, err)
				return
			}
		}
	}()

	// Worker 4: concurrent PreviewRestore & ListWithCurrent reader on wsRestore.
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for !stopReaders.Load() {
			items, _, err := st.ListWithCurrent(ctx, "t-restore", "", wsRestore, 10)
			if err != nil {
				errCh <- fmt.Errorf("reader ListWithCurrent: %w", err)
				return
			}
			for _, cp := range items {
				if _, err := st.PreviewRestore(ctx, "t-restore", "", cp.ID); err != nil && !errors.Is(err, ErrCheckpointNotFound) {
					errCh <- fmt.Errorf("reader PreviewRestore(%s): %w", cp.ID, err)
					return
				}
			}
		}
	}()

	mutatorWG.Wait()
	stopReaders.Store(true)
	readerWG.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// Final cleanup guarantees deleted ephemeral workspace is reclaimed.
	if _, err := st.Cleanup(ctx, CleanupOptions{
		DryRun: false, PruneOrphans: true, KeepPerWorkspace: 3, OrphanMinAge: -1,
	}, nil); err != nil {
		t.Fatalf("final Cleanup: %v", err)
	}

	reopened, err := OpenGitStore(root)
	if err != nil {
		t.Fatalf("reopen GitStore: %v", err)
	}
	stats, err := reopened.StorageStats()
	if err != nil {
		t.Fatalf("StorageStats: %v", err)
	}
	if stats.OrphanRepoCount != 0 || stats.MissingWorkspaceCount != 0 {
		t.Fatalf("expected 0 orphan/missing repos after cleanup, got %+v", stats)
	}
	for _, pair := range []struct{ tid, ws string }{
		{"t-restore", wsRestore},
		{"t-active", wsActive},
	} {
		items, err := reopened.List(ctx, pair.tid, "", pair.ws, 50)
		if err != nil {
			t.Fatalf("reopened.List(%s): %v", pair.tid, err)
		}
		for _, cp := range items {
			if _, err := reopened.PreviewRestore(ctx, pair.tid, "", cp.ID); err != nil {
				t.Fatalf("reopened.PreviewRestore(%s,%s): %v", pair.tid, cp.ID, err)
			}
		}
	}
	assertNoLeakedTempOrLocks(t, root)
}
