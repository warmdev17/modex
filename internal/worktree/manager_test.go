package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(cleanWorkspaceGitEnv(),
		"GIT_AUTHOR_NAME=Modex Test",
		"GIT_AUTHOR_EMAIL=test@modex.local",
		"GIT_COMMITTER_NAME=Modex Test",
		"GIT_COMMITTER_EMAIL=test@modex.local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != "" {
		return resolved
	}
	return dir
}

func initRepo(t *testing.T, withCommit bool) string {
	t.Helper()
	dir := canonicalTempDir(t)
	runTestGit(t, dir, "init", "-b", "main")
	runTestGit(t, dir, "config", "user.name", "Modex Test")
	runTestGit(t, dir, "config", "user.email", "test@modex.local")
	if withCommit {
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Modex Worktree Test\n"), 0644); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "README.md")
		runTestGit(t, dir, "commit", "-m", "initial commit")
	}
	return dir
}

func openTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	stateDir := filepath.Join(canonicalTempDir(t), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(stateDir)
	if err != nil {
		t.Fatalf("Open worktree manager: %v", err)
	}
	return mgr, stateDir
}

func TestWorktreeNonGitAndUnbornHead(t *testing.T) {
	ctx := context.Background()
	mgr, _ := openTestManager(t)

	nonGit := canonicalTempDir(t)
	listRes, err := mgr.List(ctx, nonGit)
	if err != nil {
		t.Fatalf("List non-git: %v", err)
	}
	if listRes.IsRepo || listRes.UnsupportedReason != "not_git_repo" || len(listRes.Worktrees) != 0 {
		t.Fatalf("unexpected non-git ListResult: %+v", listRes)
	}
	if _, err := mgr.Create(ctx, CreateRequest{Workspace: nonGit}); err == nil {
		t.Fatal("expected Create on non-git workspace to fail")
	}

	unborn := initRepo(t, false)
	if _, err := mgr.Create(ctx, CreateRequest{Workspace: unborn}); err != ErrUnbornHEAD {
		t.Fatalf("expected ErrUnbornHEAD, got %v", err)
	}
}

func TestWorktreeCreateListStatusIdempotencyAndRemove(t *testing.T) {
	ctx := context.Background()
	repo := initRepo(t, true)
	mgr, stateDir := openTestManager(t)

	// Invalid branch flags rejected.
	if _, err := mgr.Create(ctx, CreateRequest{Workspace: repo, Branch: "-evil"}); err == nil {
		t.Fatal("accepted leading-hyphen branch")
	}
	if _, err := mgr.Create(ctx, CreateRequest{Workspace: repo, BaseRef: "--orphan"}); err == nil {
		t.Fatal("accepted leading-hyphen base_ref")
	}

	created, err := mgr.Create(ctx, CreateRequest{
		Workspace:      repo,
		Label:          "Feature Backend",
		IdempotencyKey: "req-idem-1",
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if !ValidID(created.WorktreeID) || !created.Managed || created.Main || created.RepoRoot != repo {
		t.Fatalf("unexpected created WorktreeInfo: %+v", created)
	}
	if !strings.HasPrefix(created.Branch, "modex/feature-backend-") {
		t.Fatalf("expected generated branch prefix modex/feature-backend-, got %q", created.Branch)
	}

	// Idempotent retry returns the same worktree instead of creating a second one.
	dup, err := mgr.Create(ctx, CreateRequest{
		Workspace:      repo,
		Label:          "Feature Backend",
		IdempotencyKey: "req-idem-1",
	})
	if err != nil {
		t.Fatalf("idempotent Create failed: %v", err)
	}
	if dup.WorktreeID != created.WorktreeID || dup.Path != created.Path {
		t.Fatalf("idempotency mismatch: %+v vs %+v", dup, created)
	}

	// Reopening Manager from disk preserves metadata cleanly.
	mgr2, err := Open(stateDir)
	if err != nil {
		t.Fatalf("reopen Manager failed: %v", err)
	}
	listRes, err := mgr2.List(ctx, created.Path)
	if err != nil {
		t.Fatalf("List from inside linked worktree failed: %v", err)
	}
	if !listRes.IsRepo || listRes.RepoRoot != repo || len(listRes.Worktrees) != 2 {
		t.Fatalf("unexpected ListResult: %+v", listRes)
	}

	// Modify file inside managed worktree: status sees dirty, normal Remove refuses.
	if err := os.WriteFile(filepath.Join(created.Path, "dirty.txt"), []byte("wip\n"), 0644); err != nil {
		t.Fatal(err)
	}
	st, err := mgr2.Status(ctx, created.WorktreeID, "")
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !st.Dirty || !strings.Contains(st.StatusSummary, "dirty.txt") {
		t.Fatalf("expected dirty status with dirty.txt, got %+v", st)
	}
	if _, err := mgr2.Remove(ctx, created.WorktreeID, false, false); err != ErrDirtyWorktree {
		t.Fatalf("expected ErrDirtyWorktree without force, got %v", err)
	}

	// Force remove + deleteBranch removes directory, branch, and metadata cleanly.
	rem, err := mgr2.Remove(ctx, created.WorktreeID, true, true)
	if err != nil {
		t.Fatalf("force Remove failed: %v", err)
	}
	if !rem.Removed || !rem.BranchDeleted {
		t.Fatalf("unexpected RemoveResult: %+v", rem)
	}
	if _, statErr := os.Stat(created.Path); !os.IsNotExist(statErr) {
		t.Fatalf("worktree directory still exists after Remove: %v", statErr)
	}
	if _, exists := mgr2.Get(created.WorktreeID); exists {
		t.Fatal("removed worktree still present in Get")
	}

	// Refuse arbitrary/non-managed IDs.
	if _, err := mgr2.Remove(ctx, "../outside", true, false); err != ErrWorktreeNotFound {
		t.Fatalf("expected ErrWorktreeNotFound on invalid ID, got %v", err)
	}
}

func TestWorktreeConcurrentCreatesSerializeRepoAccess(t *testing.T) {
	ctx := context.Background()
	repo := initRepo(t, true)
	mgr, _ := openTestManager(t)

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := mgr.Create(ctx, CreateRequest{Workspace: repo})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Create failed: %v", err)
		}
	}
	listRes, err := mgr.List(ctx, repo)
	if err != nil || len(listRes.Worktrees) != 5 {
		t.Fatalf("expected 1 main + 4 worktrees, got len=%d err=%v", len(listRes.Worktrees), err)
	}
}

func TestWorktreeRemoveRefusesSymlinkedSlot(t *testing.T) {
	ctx := context.Background()
	repo := initRepo(t, true)
	mgr, _ := openTestManager(t)

	wt1, err := mgr.Create(ctx, CreateRequest{Workspace: repo, Label: "target"})
	if err != nil {
		t.Fatalf("Create wt1: %v", err)
	}
	wt2, err := mgr.Create(ctx, CreateRequest{Workspace: repo, Label: "victim"})
	if err != nil {
		t.Fatalf("Create wt2: %v", err)
	}
	canary := filepath.Join(wt2.Path, "canary.txt")
	if err := os.WriteFile(canary, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.RemoveAll(wt1.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(wt2.Path, wt1.Path); err != nil {
		t.Skipf("symlinks unavailable in this environment: %v", err)
	}

	if _, err := mgr.Remove(ctx, wt1.WorktreeID, true, false); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected Remove to refuse symlinked worktree slot, got %v", err)
	}
	if data, err := os.ReadFile(canary); err != nil || string(data) != "keep me" {
		t.Fatalf("expected sibling worktree canary untouched, got data=%q err=%v", data, err)
	}
}
