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

func TestWorktreeShadowTreeCaptureAndDeltaDiffWithoutTouchingGitIndex(t *testing.T) {
	ctx := context.Background()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("base-a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitMust(t, repo, "add", ".")
	runGitMust(t, repo, "commit", "-m", "init")

	// Stage a pre-existing change intentionally? Better: keep clean index and ensure untracked new.txt stays untracked in real index.
	// Round 1 edit on a.txt.
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("round1-a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	diff1, tree1, usedDelta1 := WorkspaceDeltaDiffSummary(ctx, repo, "", 4096)
	if usedDelta1 || !validTreeOID(tree1) || !strings.Contains(diff1, "round1-a") {
		t.Fatalf("round 1 diff failed: usedDelta=%v tree1=%q diff1=%s", usedDelta1, tree1, diff1)
	}

	// Round 2: leave a.txt at round1 state and add a brand-new untracked file new.txt.
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("round2-new\n"), 0644); err != nil {
		t.Fatal(err)
	}
	diff2, tree2, usedDelta2 := WorkspaceDeltaDiffSummary(ctx, repo, tree1, 4096)
	if !usedDelta2 || !validTreeOID(tree2) || tree2 == tree1 {
		t.Fatalf("expected delta tree2 != tree1, got usedDelta=%v tree1=%q tree2=%q", usedDelta2, tree1, tree2)
	}
	if !strings.Contains(diff2, "new.txt") || !strings.Contains(diff2, "+round2-new") {
		t.Fatalf("expected new untracked file in delta diff, got: %s", diff2)
	}
	if strings.Contains(diff2, "base-a") || strings.Contains(diff2, "a.txt") {
		t.Fatalf("expected round 1 unchanged edits excluded from round 2 delta, got: %s", diff2)
	}

	// Real git index must NOT have staged new.txt (`git status --short` should still show `?? new.txt`).
	statusOut, err := runGit(ctx, repo, "status", "--short")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statusOut, "?? new.txt") {
		t.Fatalf("CaptureWorktreeTree mutated real git index! status=%q", statusOut)
	}

	// Unchanged Round 3 reports clean no-op delta.
	diff3, tree3, usedDelta3 := WorkspaceDeltaDiffSummary(ctx, repo, tree2, 4096)
	if !usedDelta3 || tree3 != tree2 || !strings.Contains(diff3, "No file changes") {
		t.Fatalf("expected unchanged delta message, got usedDelta=%v tree3=%q diff3=%q", usedDelta3, tree3, diff3)
	}

	// Non-git fallback stays safe.
	nonGit := filepath.Join(t.TempDir(), "plain")
	_ = os.MkdirAll(nonGit, 0755)
	diffNG, treeNG, usedNG := WorkspaceDeltaDiffSummary(ctx, nonGit, tree2, 4096)
	if usedNG || treeNG != "" || !strings.Contains(diffNG, "not a Git repository") {
		t.Fatalf("unexpected non-git delta fallback: used=%v tree=%q diff=%q", usedNG, treeNG, diffNG)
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

func TestWorkspaceDiffSummaryBoundsLargeDiffs(t *testing.T) {
	repo := t.TempDir()
	initGitRepo(t, repo)
	bigFile := filepath.Join(repo, "large.txt")
	if err := os.WriteFile(bigFile, []byte("seed\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitMust(t, repo, "add", ".")
	runGitMust(t, repo, "commit", "-m", "init")

	payload := strings.Repeat("MODEX_BOUNDED_LINE_0123456789abcdef\n", 40000) // ~1.4 MiB
	if err := os.WriteFile(bigFile, []byte(payload), 0644); err != nil {
		t.Fatal(err)
	}
	bounded, err := runGitBounded(context.Background(), repo, 8192, "diff", "HEAD")
	if err != nil {
		t.Fatalf("runGitBounded diff: %v", err)
	}
	if len(bounded) != 8192 {
		t.Fatalf("expected runGitBounded output capped at 8192 bytes, got %d", len(bounded))
	}
	summary := WorkspaceDiffSummary(context.Background(), repo, 4096)
	if len(summary) > 4096 || !strings.Contains(summary, "large.txt") {
		t.Fatalf("unexpected bounded summary len=%d summary=%q", len(summary), summary)
	}
}
