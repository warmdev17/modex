package gitpanel

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractSingleHunkPatch(t *testing.T) {
	multiDiff := strings.Join([]string{
		"diff --git a/sample.txt b/sample.txt",
		"index 1111111..2222222 100644",
		"--- a/sample.txt",
		"+++ b/sample.txt",
		"@@ -1,3 +1,3 @@ func alpha()",
		" line1",
		"-line2",
		"+line2-updated",
		" line3",
		"@@ -20 +20,2 @@ func beta()",
		"-line20",
		"+line20-a",
		"+line20-b",
		"\\ No newline at end of file",
		"",
	}, "\n")

	h0, err := ExtractSingleHunkPatch(multiDiff, 0)
	if err != nil {
		t.Fatalf("ExtractSingleHunkPatch(0) failed: %v", err)
	}
	for _, want := range []string{
		"diff --git a/sample.txt b/sample.txt\n",
		"--- a/sample.txt\n",
		"+++ b/sample.txt\n",
		"@@ -1,3 +1,3 @@ func alpha()\n",
		"+line2-updated\n",
	} {
		if !strings.Contains(h0, want) {
			t.Fatalf("hunk 0 missing %q:\n%s", want, h0)
		}
	}
	if strings.Contains(h0, "line20") || strings.Contains(h0, "No newline") {
		t.Fatalf("hunk 0 leaked hunk 1 content:\n%s", h0)
	}
	if !strings.HasSuffix(h0, "\n") || strings.HasSuffix(h0, "\n\n") {
		t.Fatalf("hunk 0 must end with a single newline, got %q", h0)
	}

	h1, err := ExtractSingleHunkPatch(multiDiff, 1)
	if err != nil {
		t.Fatalf("ExtractSingleHunkPatch(1) failed: %v", err)
	}
	for _, want := range []string{
		"--- a/sample.txt\n",
		"+++ b/sample.txt\n",
		"@@ -20 +20,2 @@ func beta()\n",
		"+line20-a\n",
		"+line20-b\n",
		"\\ No newline at end of file\n",
	} {
		if !strings.Contains(h1, want) {
			t.Fatalf("hunk 1 missing %q:\n%s", want, h1)
		}
	}
	if strings.Contains(h1, "line2-updated") {
		t.Fatalf("hunk 1 leaked hunk 0 content:\n%s", h1)
	}
	if !strings.HasSuffix(h1, "\n") || strings.HasSuffix(h1, "\n\n") {
		t.Fatalf("hunk 1 must end with a single newline, got %q", h1)
	}

	// CRLF preserves CR bytes on hunk body lines while keeping headers LF and no-newline marker on hunk 0.
	crlfDiff := strings.ReplaceAll(strings.Join([]string{
		"diff --git a/crlf.txt b/crlf.txt",
		"--- a/crlf.txt",
		"+++ b/crlf.txt",
		"@@ -1,2 +1,2 @@",
		"-old",
		"+new",
		"\\ No newline at end of file",
		"@@ -5,1 +5,1 @@",
		"-x",
		"+y",
		"",
	}, "\n"), "\n", "\r\n")
	c0, err := ExtractSingleHunkPatch(crlfDiff, 0)
	if err != nil {
		t.Fatalf("CRLF hunk 0 failed: %v", err)
	}
	if !strings.Contains(c0, "diff --git a/crlf.txt b/crlf.txt\n--- a/crlf.txt\n+++ b/crlf.txt\n@@ -1,2 +1,2 @@\n") {
		t.Fatalf("expected LF-normalized headers in CRLF patch, got %q", c0)
	}
	if !strings.Contains(c0, "-old\r\n+new\r\n") {
		t.Fatalf("expected CRLF preserved on hunk body lines, got %q", c0)
	}
	if !strings.Contains(c0, "\\ No newline at end of file\n") {
		t.Fatalf("expected no-newline marker retained on hunk 0:\n%s", c0)
	}

	// Content lines starting with +Binary files / context GIT binary patch must NOT be rejected.
	textMentioningBinary := strings.Join([]string{
		"diff --git a/doc.md b/doc.md",
		"--- a/doc.md",
		"+++ b/doc.md",
		"@@ -1,2 +1,3 @@",
		" GIT binary patch notes",
		"+Binary files are explained here",
		" end",
		"",
	}, "\n")
	if _, err := ExtractSingleHunkPatch(textMentioningBinary, 0); err != nil {
		t.Fatalf("text diff mentioning binary phrases was falsely rejected: %v", err)
	}

	badCases := []struct {
		name  string
		diff  string
		index int
	}{
		{name: "empty", diff: "", index: 0},
		{name: "whitespace", diff: "  \r\n\t ", index: 0},
		{name: "binary files", diff: "diff --git a/img.png b/img.png\nBinary files a/img.png and b/img.png differ\n", index: 0},
		{name: "git binary patch", diff: "diff --git a/img.png b/img.png\nGIT binary patch\nliteral 0\n", index: 0},
		{name: "missing minus header", diff: "+++ b/a.txt\n@@ -1 +1 @@\n-a\n+b\n", index: 0},
		{name: "missing plus header", diff: "--- a/a.txt\n@@ -1 +1 @@\n-a\n+b\n", index: 0},
		{name: "missing hunk header", diff: "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n", index: 0},
		{name: "negative index", diff: multiDiff, index: -1},
		{name: "out of range", diff: multiDiff, index: 2},
		{
			name: "multi-section typechange",
			diff: strings.Join([]string{
				"diff --git a/link b/link",
				"deleted file mode 100644",
				"index 1111111..0000000",
				"--- a/link",
				"+++ /dev/null",
				"@@ -1 +0,0 @@",
				"-file",
				"diff --git a/link b/link",
				"new file mode 120000",
				"index 0000000..2222222",
				"--- /dev/null",
				"+++ b/link",
				"@@ -0,0 +1 @@",
				"+target",
				"",
			}, "\n"),
			index: 0,
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ExtractSingleHunkPatch(tc.diff, tc.index); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func initHunkTestRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Modex Test"},
		{"config", "user.email", "test@modex.local"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("line-%02d", i))
	}
	content := strings.Join(lines, "\n") + "\n"
	target := filepath.Join(dir, "multi.txt")
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "multi.txt"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir, target
}

func runGitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestServiceStageUnstageDiscardHunk(t *testing.T) {
	repo, target := initHunkTestRepo(t)
	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Modify line 2 and line 28 so git produces 2 distinct hunks at unified=3.
	var lines []string
	for i := 1; i <= 30; i++ {
		switch i {
		case 2:
			lines = append(lines, "line-02-changed")
		case 28:
			lines = append(lines, "line-28-changed")
		default:
			lines = append(lines, fmt.Sprintf("line-%02d", i))
		}
	}
	if err := os.WriteFile(target, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Stage hunk 0 only.
	st, err := svc.StageHunk(ctx, repo, "multi.txt", 0, false)
	if err != nil {
		t.Fatalf("StageHunk(0, stage) failed: %v", err)
	}
	if len(st.StagedFiles) != 1 || len(st.UnstagedFiles) != 1 {
		t.Fatalf("expected file in both staged and unstaged after partial stage, got %+v", st)
	}
	cached := runGitOutput(t, repo, "diff", "--cached", "--", "multi.txt")
	unstaged := runGitOutput(t, repo, "diff", "--", "multi.txt")
	if !strings.Contains(cached, "+line-02-changed") || strings.Contains(cached, "line-28-changed") {
		t.Fatalf("unexpected staged diff:\n%s", cached)
	}
	if !strings.Contains(unstaged, "+line-28-changed") || strings.Contains(unstaged, "line-02-changed") {
		t.Fatalf("unexpected unstaged diff:\n%s", unstaged)
	}

	// Unstage hunk 0.
	st, err = svc.StageHunk(ctx, repo, "multi.txt", 0, true)
	if err != nil {
		t.Fatalf("StageHunk(0, unstage) failed: %v", err)
	}
	if len(st.StagedFiles) != 0 || len(st.UnstagedFiles) != 1 {
		t.Fatalf("expected no staged files after unstaging hunk 0, got %+v", st)
	}
	both := runGitOutput(t, repo, "diff", "--", "multi.txt")
	if !strings.Contains(both, "+line-02-changed") || !strings.Contains(both, "+line-28-changed") {
		t.Fatalf("expected both hunks back in unstaged diff:\n%s", both)
	}

	// Reject discard without confirm=true and preserve file contents.
	if _, err := svc.DiscardHunk(ctx, repo, "multi.txt", 0, false); err == nil || !strings.Contains(err.Error(), "confirm=true") {
		t.Fatalf("expected confirm=true rejection, got %v", err)
	}
	afterNoConfirm, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterNoConfirm), "line-02-changed") {
		t.Fatal("discard with confirm=false modified working tree")
	}

	// Discard hunk 0 while preserving hunk 1.
	st, err = svc.DiscardHunk(ctx, repo, "multi.txt", 0, true)
	if err != nil {
		t.Fatalf("DiscardHunk(0, true) failed: %v", err)
	}
	if len(st.UnstagedFiles) != 1 {
		t.Fatalf("expected hunk 1 still unstaged, got %+v", st)
	}
	afterDiscard := runGitOutput(t, repo, "diff", "--", "multi.txt")
	if strings.Contains(afterDiscard, "line-02-changed") || !strings.Contains(afterDiscard, "+line-28-changed") {
		t.Fatalf("unexpected diff after discarding hunk 0:\n%s", afterDiscard)
	}

	// Reject untracked file for both stage and discard hunk operations.
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StageHunk(ctx, repo, "new.txt", 0, false); err == nil {
		t.Fatal("expected untracked rejection on StageHunk")
	}
	if _, err := svc.DiscardHunk(ctx, repo, "new.txt", 0, true); err == nil {
		t.Fatal("expected untracked rejection on DiscardHunk")
	}

	// Reject invalid index, traversal path, and non-repo directory.
	if _, err := svc.StageHunk(ctx, repo, "multi.txt", -1, false); err == nil {
		t.Fatal("expected negative hunk index rejection")
	}
	if _, err := svc.StageHunk(ctx, repo, "multi.txt", 5, false); err == nil {
		t.Fatal("expected out-of-range hunk index rejection")
	}
	if _, err := svc.StageHunk(ctx, repo, "../outside.txt", 0, false); err == nil {
		t.Fatal("expected path traversal rejection")
	}
	nonRepo := t.TempDir()
	if _, err := svc.StageHunk(ctx, nonRepo, "multi.txt", 0, false); err == nil {
		t.Fatal("expected non-repo rejection")
	}

	// Newly added staged file can be unstaged via StageHunk(..., 0, true).
	runGitOutput(t, repo, "add", "new.txt")
	st, err = svc.StageHunk(ctx, repo, "new.txt", 0, true)
	if err != nil {
		t.Fatalf("expected unstaging newly staged file hunk to succeed, got %v", err)
	}
	if len(st.StagedFiles) != 0 {
		t.Fatalf("expected new.txt unstaged, got staged=%+v", st.StagedFiles)
	}

	// Oversized diff fails closed instead of truncating.
	bigPath := filepath.Join(repo, "big.txt")
	if err := os.WriteFile(bigPath, []byte("start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitOutput(t, repo, "add", "big.txt")
	runGitOutput(t, repo, "commit", "-m", "add big")
	bigContent := strings.Repeat("a"+strings.Repeat("x", 99)+"\n", (MaxHunkDiffBytes/100)+200)
	if err := os.WriteFile(bigPath, []byte(bigContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StageHunk(ctx, repo, "big.txt", 0, false); err == nil || !strings.Contains(err.Error(), "file diff too large for hunk operation") {
		t.Fatalf("expected oversized diff rejection on StageHunk, got %v", err)
	}
	if _, err := svc.DiscardHunk(ctx, repo, "big.txt", 0, true); err == nil || !strings.Contains(err.Error(), "file diff too large for hunk operation") {
		t.Fatalf("expected oversized diff rejection on DiscardHunk, got %v", err)
	}
}

func TestServiceHunkCRLFAndNoPrefixConfig(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Modex Test"},
		{"config", "user.email", "test@modex.local"},
		{"config", "core.autocrlf", "false"},
		{"config", "diff.noprefix", "true"},
	} {
		runGitOutput(t, repo, args...)
	}

	var baseLines []string
	for i := 1; i <= 25; i++ {
		baseLines = append(baseLines, fmt.Sprintf("row-%02d", i))
	}
	target := filepath.Join(repo, "crlf.txt")
	if err := os.WriteFile(target, []byte(strings.Join(baseLines, "\r\n")+"\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitOutput(t, repo, "add", "crlf.txt")
	runGitOutput(t, repo, "commit", "-m", "add crlf file")

	modLines := make([]string, len(baseLines))
	copy(modLines, baseLines)
	modLines[1] = "row-02-edited"
	modLines[23] = "row-24-edited"
	if err := os.WriteFile(target, []byte(strings.Join(modLines, "\r\n")+"\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Stage hunk 0 with core.autocrlf=false and diff.noprefix=true.
	st, err := svc.StageHunk(ctx, repo, "crlf.txt", 0, false)
	if err != nil {
		t.Fatalf("StageHunk(0, stage) on CRLF/noprefix failed: %v", err)
	}
	if len(st.StagedFiles) != 1 || len(st.UnstagedFiles) != 1 {
		t.Fatalf("expected partial stage on CRLF file, got %+v", st)
	}

	// Unstage hunk 0.
	st, err = svc.StageHunk(ctx, repo, "crlf.txt", 0, true)
	if err != nil {
		t.Fatalf("StageHunk(0, unstage) on CRLF/noprefix failed: %v", err)
	}
	if len(st.StagedFiles) != 0 || len(st.UnstagedFiles) != 1 {
		t.Fatalf("expected unstaged CRLF file after unstage, got %+v", st)
	}

	// Discard hunk 0 while preserving hunk 1 and CRLF line endings.
	if _, err := svc.DiscardHunk(ctx, repo, "crlf.txt", 0, true); err != nil {
		t.Fatalf("DiscardHunk(0, true) on CRLF/noprefix failed: %v", err)
	}
	after, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	text := string(after)
	if !strings.Contains(text, "row-02\r\n") || strings.Contains(text, "row-02-edited") {
		t.Fatalf("hunk 0 was not cleanly reverted with CRLF preserved: %q", text)
	}
	if !strings.Contains(text, "row-24-edited\r\n") {
		t.Fatalf("hunk 1 CRLF bytes were lost: %q", text)
	}
}
