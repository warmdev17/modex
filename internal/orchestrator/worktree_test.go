package orchestrator

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeLifecycleFallbackAndContainment(t *testing.T) {
	ctx := context.Background()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}

	// Non-git workspace falls back cleanly.
	nonGitWS := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(nonGitWS, 0755); err != nil {
		t.Fatal(err)
	}
	wtRoot, stepWS, branch, note, err := CreateIsolatedWorktree(ctx, stateDir, "orch_abcdef0123456789", nonGitWS)
	if err != nil {
		t.Fatalf("non-git fallback failed: %v", err)
	}
	if wtRoot != "" || stepWS != nonGitWS || branch != "" || note == "" {
		t.Fatalf("unexpected non-git fallback: wt=%q step=%q br=%q note=%q", wtRoot, stepWS, branch, note)
	}

	// Containment check refuses external paths.
	outside := filepath.Join(t.TempDir(), "outside")
	_ = os.MkdirAll(outside, 0755)
	if err := CleanupWorktree(ctx, stateDir, nonGitWS, outside); err == nil {
		t.Fatal("expected CleanupWorktree to reject external path")
	}

	// Real git repository with subdir & uncommitted dirty file stays untouched.
	repo := filepath.Join(t.TempDir(), "repo")
	sub := filepath.Join(repo, "apps", "web")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, repo)
	if err := os.WriteFile(filepath.Join(sub, "index.txt"), []byte("v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitMust(t, repo, "add", ".")
	runGitMust(t, repo, "commit", "-m", "init")
	// Dirty main workspace edit must stay intact.
	dirtyPath := filepath.Join(repo, "dirty.txt")
	if err := os.WriteFile(dirtyPath, []byte("uncommitted"), 0644); err != nil {
		t.Fatal(err)
	}

	runID := "orch_1234567890abcdef"
	wtRoot, stepWS, branch, note, err = CreateIsolatedWorktree(ctx, stateDir, runID, sub)
	if err != nil {
		t.Fatalf("CreateIsolatedWorktree failed: %v", err)
	}
	if wtRoot == "" || !strings.HasPrefix(branch, "modex/orch-12345678") {
		t.Fatalf("unexpected worktree outputs: wt=%q branch=%q", wtRoot, branch)
	}
	if !strings.HasSuffix(stepWS, filepath.Join("apps", "web")) {
		t.Fatalf("expected monorepo subdir preserved in stepWS, got %q", stepWS)
	}
	if !strings.Contains(note, "uncommitted changes") {
		t.Fatalf("expected dirty-workspace note, got %q", note)
	}
	if _, err := os.Stat(dirtyPath); err != nil {
		t.Fatalf("main workspace dirty file was lost: %v", err)
	}

	// Modify file inside worktree & inspect diff summary.
	if err := os.WriteFile(filepath.Join(stepWS, "index.txt"), []byte("v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	diffSummary := WorkspaceDiffSummary(ctx, stepWS, 4096)
	if !strings.Contains(diffSummary, "index.txt") || !strings.Contains(diffSummary, "+v2") {
		t.Fatalf("unexpected diff summary: %s", diffSummary)
	}

	if err := CleanupWorktree(ctx, stateDir, sub, wtRoot); err != nil {
		t.Fatalf("CleanupWorktree failed: %v", err)
	}
	if _, err := os.Stat(wtRoot); !os.IsNotExist(err) {
		t.Fatalf("expected worktree dir removed, got err=%v", err)
	}
	if _, err := os.Stat(dirtyPath); err != nil {
		t.Fatalf("main workspace dirty file disturbed by cleanup: %v", err)
	}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	runGitMust(t, dir, "init")
	runGitMust(t, dir, "config", "user.email", "test@example.com")
	runGitMust(t, dir, "config", "user.name", "Modex Test")
}

func runGitMust(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}
