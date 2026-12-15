package gitpanel

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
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

func initTestRepo(t *testing.T, initialCommit bool) string {
	t.Helper()
	dir := t.TempDir()
	runTestGit(t, dir, "init", "-b", "main")
	runTestGit(t, dir, "config", "user.name", "Modex Test")
	runTestGit(t, dir, "config", "user.email", "test@modex.local")
	if initialCommit {
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Modex\nline 2\n"), 0644); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "README.md")
		runTestGit(t, dir, "commit", "-m", "initial commit")
	}
	return dir
}

func TestNonGitWorkspaceReturnsUnsupportedReason(t *testing.T) {
	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	st, err := svc.Status(context.Background(), dir)
	if err != nil {
		t.Fatalf("Status on non-git dir failed: %v", err)
	}
	if st.IsRepo || st.UnsupportedReason != "not_git_repo" {
		t.Fatalf("unexpected non-git status: %+v", st)
	}
}

func TestUnbornRepoStageUnstageAndCommit(t *testing.T) {
	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	dir := initTestRepo(t, false)
	if err := os.WriteFile(filepath.Join(dir, "hello world.go"), []byte("package main\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	st, err := svc.Status(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsRepo || !st.Unborn || st.Branch != "main" || len(st.UnstagedFiles) != 1 || !st.UnstagedFiles[0].Untracked {
		t.Fatalf("unexpected initial unborn status: %+v", st)
	}

	diff, err := svc.Diff(ctx, dir, "hello world.go", false)
	if err != nil {
		t.Fatal(err)
	}
	if !diff.Untracked || diff.Added != 2 || !strings.Contains(diff.Diff, "+func main() {}") {
		t.Fatalf("unexpected untracked synthetic diff: %+v", diff)
	}

	st, err = svc.Stage(ctx, dir, []string{"hello world.go"}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.StagedFiles) != 1 || len(st.UnstagedFiles) != 0 {
		t.Fatalf("expected 1 staged file with spaces, got %+v", st)
	}

	st, err = svc.Stage(ctx, dir, []string{"hello world.go"}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.StagedFiles) != 0 || len(st.UnstagedFiles) != 1 || !st.UnstagedFiles[0].Untracked {
		t.Fatalf("expected unstage on unborn repo to restore untracked, got %+v", st)
	}

	if _, err := svc.Stage(ctx, dir, nil, true, false); err != nil {
		t.Fatal(err)
	}
	commitRes, err := svc.Commit(ctx, dir, "feat: initial unborn commit", true)
	if err != nil {
		t.Fatal(err)
	}
	if commitRes.CommitSHA == "" || commitRes.Status.Unborn || len(commitRes.Status.StagedFiles) != 0 {
		t.Fatalf("unexpected commit result on unborn repo: %+v", commitRes)
	}
}

func TestBinaryDiffMixedStagedUnstagedAndValidationGuards(t *testing.T) {
	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	dir := initTestRepo(t, true)
	ctx := context.Background()

	// Modify same file twice (staged + unstaged = MM)
	p := filepath.Join(dir, "README.md")
	if err := os.WriteFile(p, []byte("# Modex\nline 2\nstaged line\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Stage(ctx, dir, []string{"README.md"}, false, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("# Modex\nline 2\nstaged line\nunstaged line\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Add binary untracked file and huge file exceeding MaxDiffBytes
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{0x00, 0x01, 0x02, 0xff}, 0644); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("a := 1\n", (MaxDiffBytes/7)+100)
	if err := os.WriteFile(filepath.Join(dir, "big.go"), []byte(big), 0644); err != nil {
		t.Fatal(err)
	}

	st, err := svc.Status(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.StagedFiles) != 1 || st.StagedFiles[0].Path != "README.md" || st.StagedFiles[0].Added != 1 {
		t.Fatalf("expected README.md in StagedFiles with +1, got %+v", st.StagedFiles)
	}
	if len(st.UnstagedFiles) != 3 {
		t.Fatalf("expected 3 unstaged/untracked files, got %+v", st.UnstagedFiles)
	}

	binDiff, err := svc.Diff(ctx, dir, "blob.bin", false)
	if err != nil || !binDiff.Binary {
		t.Fatalf("expected binary diff detection, got %+v err=%v", binDiff, err)
	}
	bigDiff, err := svc.Diff(ctx, dir, "big.go", false)
	if err != nil || !bigDiff.Truncated {
		t.Fatalf("expected truncated untracked diff, got %+v err=%v", bigDiff, err)
	}

	for _, bad := range []string{"../etc/passwd", "--help", ".git/config", ".GIT/config", "sub/.git/config", "sub/.GiT/HEAD", "/abs/path", "sub\\file", ""} {
		if _, err := svc.Diff(ctx, dir, bad, false); err == nil {
			t.Fatalf("expected invalid path error for %q", bad)
		}
		if _, err := svc.Discard(ctx, dir, bad, false, true); err == nil {
			t.Fatalf("expected discard path validation error for %q", bad)
		}
	}
	if _, err := svc.Discard(ctx, dir, "README.md", false, false); err == nil {
		t.Fatal("expected confirm=false rejection on discard")
	}

	// Discard tracked unstaged change while leaving staged hunk intact
	st, err = svc.Discard(ctx, dir, "README.md", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.StagedFiles) != 1 {
		t.Fatalf("expected staged entry preserved after discard, got %+v", st)
	}
	// Discard untracked file deletes it safely
	if _, err := svc.Discard(ctx, dir, "blob.bin", true, true); err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "blob.bin")); !os.IsNotExist(statErr) {
		t.Fatal("expected untracked blob.bin to be deleted on confirmed discard")
	}
}

func TestBranchesStashesAndPushToLocalRemote(t *testing.T) {
	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	dir := initTestRepo(t, true)
	remote := t.TempDir()
	runTestGit(t, remote, "init", "--bare")
	runTestGit(t, dir, "remote", "add", "origin", remote)
	ctx := context.Background()

	// Create branch and verify checkout cannot overwrite tracked file matching name
	st, err := svc.Checkout(ctx, dir, "feat/panel", true)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "feat/panel" {
		t.Fatalf("expected feat/panel branch, got %+v", st)
	}
	if _, err := svc.Checkout(ctx, dir, "README.md", false); err == nil {
		t.Fatal("expected non-existent branch README.md to fail instead of resetting file")
	}
	// Verify local branch switching works even when an identically named tag exists
	runTestGit(t, dir, "tag", "main-tag-check", "HEAD")
	if st, err = svc.Checkout(ctx, dir, "main", false); err != nil || st.Branch != "main" || st.Detached {
		t.Fatalf("expected checkout back to main branch, got %+v err=%v", st, err)
	}
	runTestGit(t, dir, "tag", "feat/panel", "HEAD")
	if st, err = svc.Checkout(ctx, dir, "feat/panel", false); err != nil || st.Branch != "feat/panel" || st.Detached {
		t.Fatalf("expected switch to feat/panel branch despite identically named tag, got %+v err=%v", st, err)
	}
	runTestGit(t, dir, "tag", "-d", "main-tag-check", "feat/panel")
	for _, badBranch := range []string{"-flag", "bad branch", "a..b", "head\nline"} {
		if _, err := svc.Checkout(ctx, dir, badBranch, true); err == nil {
			t.Fatalf("expected branch validation error for %q", badBranch)
		}
	}

	// Stash dirty file + untracked file, list, apply, pop, and guard drop confirm
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Modified\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("wip\n"), 0644); err != nil {
		t.Fatal(err)
	}
	st, err = svc.Stash(ctx, dir, "save", "wip note", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.StashCount != 1 || len(st.UnstagedFiles) != 0 {
		t.Fatalf("expected clean workspace + 1 stash, got %+v", st)
	}
	stashes, err := svc.Stashes(ctx, dir)
	if err != nil || len(stashes.Stashes) != 1 || !strings.Contains(stashes.Stashes[0].Message, "wip note") {
		t.Fatalf("unexpected stashes list: %+v err=%v", stashes, err)
	}
	if _, err := svc.Stash(ctx, dir, "drop", "", "stash@{0}", false, false); err == nil {
		t.Fatal("expected confirm=false rejection on stash drop")
	}
	if _, err := svc.Stash(ctx, dir, "pop", "", "stash@{0}", false, false); err != nil {
		t.Fatal(err)
	}

	branches, err := svc.Branches(ctx, dir)
	if err != nil || len(branches.Branches) != 2 || branches.Current != "feat/panel" {
		t.Fatalf("unexpected branches: %+v err=%v", branches, err)
	}

	// Commit and publish upstream cleanly via Push(setUpstream=true)
	if _, err := svc.Stage(ctx, dir, nil, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Commit(ctx, dir, "feat: add note", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Push(ctx, dir, false); err == nil {
		t.Fatal("expected push without upstream to require setUpstream=true")
	}
	pushRes, err := svc.Push(ctx, dir, true)
	if err != nil {
		t.Fatalf("push -u failed: %v", err)
	}
	if pushRes.Branch != "feat/panel" || pushRes.Remote != "origin" || pushRes.Status.Upstream != "origin/feat/panel" {
		t.Fatalf("unexpected push result: %+v", pushRes)
	}
}

func TestRepoMutexSerializesConcurrentMutations(t *testing.T) {
	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	dir := initTestRepo(t, true)
	ctx := context.Background()
	for i := 0; i < 6; i++ {
		name := filepath.Join(dir, "f"+string(rune('0'+i))+".txt")
		if err := os.WriteFile(name, []byte("x\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, stageErr := svc.Stage(ctx, dir, []string{"f" + string(rune('0'+idx)) + ".txt"}, false, false)
			errs <- stageErr
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatalf("concurrent Stage hit lock/race error: %v", e)
		}
	}
}
