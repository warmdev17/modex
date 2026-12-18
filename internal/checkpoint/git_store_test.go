package checkpoint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/execution"
)

func runRealGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(cleanGitEnv("", "", ""),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@local",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func openTestStore(t *testing.T) *GitStore {
	t.Helper()
	if !GitAvailable() {
		t.Skip("git binary not available")
	}
	root := filepath.Join(t.TempDir(), "checkpoints")
	st, err := OpenGitStore(root)
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	return st
}

func TestGitStoreIsolationInGitRepo(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	repo := t.TempDir()
	runRealGit(t, repo, "init")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("ignored.log\n.privates/\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\n// v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runRealGit(t, repo, "add", ".gitignore", "app.go")
	runRealGit(t, repo, "commit", "-m", "initial")

	// Add an ignored secret file & a staged change before capture.
	if err := os.MkdirAll(filepath.Join(repo, ".privates"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".privates", "secret.json"), []byte("TOP_SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "staged.txt"), []byte("staged-content"), 0644); err != nil {
		t.Fatal(err)
	}
	runRealGit(t, repo, "add", "staged.txt")

	headBefore := runRealGit(t, repo, "rev-parse", "HEAD")
	refsBefore := runRealGit(t, repo, "for-each-ref")
	indexBefore, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}

	// Capture before turn 1.
	cp1, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID:  "codex-1",
		Runtime:   "codex",
		Workspace: repo,
		Summary:   "Refactor app.go\nsecond line ignored",
	})
	if err != nil {
		t.Fatalf("CaptureBefore: %v", err)
	}
	if cp1.Kind != KindInitial || cp1.TreeOID == "" {
		t.Fatalf("unexpected initial checkpoint metadata: %+v", cp1)
	}

	// Simulate destructive agent turn: overwrite app.go, delete staged.txt, create new nested file, touch ignored file.
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\n// broken by agent\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "staged.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "newdir", "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "newdir", "nested", "trash.go"), []byte("trash"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "ignored.log"), []byte("runtime log"), 0644); err != nil {
		t.Fatal(err)
	}

	// Preview must accurately reflect restore impact while excluding ignored.log & .privates/.
	preview, err := st.PreviewRestore(ctx, "codex-1", "", cp1.ID)
	if err != nil {
		t.Fatalf("PreviewRestore: %v", err)
	}
	if preview.FilesAdded != 1 || preview.FilesModified != 1 || preview.FilesDeleted != 1 {
		t.Fatalf("unexpected preview counts: %+v", preview)
	}

	// Restore must revert workspace files cleanly AND create a pre_restore safety checkpoint.
	res, err := st.Restore(ctx, "codex-1", "", cp1.ID)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if res.SafetyCheckpoint == nil || res.SafetyCheckpoint.Kind != KindPreRestore {
		t.Fatalf("expected pre_restore safety checkpoint, got %+v", res)
	}
	gotApp, _ := os.ReadFile(filepath.Join(repo, "app.go"))
	if string(gotApp) != "package main\n// v1\n" {
		t.Fatalf("app.go not restored: %q", gotApp)
	}
	gotStaged, _ := os.ReadFile(filepath.Join(repo, "staged.txt"))
	if string(gotStaged) != "staged-content" {
		t.Fatalf("staged.txt not restored: %q", gotStaged)
	}
	if _, err := os.Stat(filepath.Join(repo, "newdir")); !os.IsNotExist(err) {
		t.Fatalf("expected newly-emptied newdir to be pruned, stat err=%v", err)
	}
	// Ignored files MUST remain untouched!
	gotSecret, _ := os.ReadFile(filepath.Join(repo, ".privates", "secret.json"))
	if string(gotSecret) != "TOP_SECRET" {
		t.Fatalf("ignored secret file was altered: %q", gotSecret)
	}
	gotLog, _ := os.ReadFile(filepath.Join(repo, "ignored.log"))
	if string(gotLog) != "runtime log" {
		t.Fatalf("ignored.log was deleted or altered: %q", gotLog)
	}

	// User's own .git MUST be 100% untouched!
	if headAfter := runRealGit(t, repo, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("HEAD mutated: %s -> %s", headBefore, headAfter)
	}
	if refsAfter := runRealGit(t, repo, "for-each-ref"); refsAfter != refsBefore {
		t.Fatalf("user git refs mutated: %q -> %q", refsBefore, refsAfter)
	}
	indexAfter, _ := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("user .git/index was mutated")
	}

	// Undo the undo via the pre_restore safety checkpoint!
	// Because cp1 already captured v1, undoing back to safety must reuse cp1 as UndoCheckpointID
	// and MUST NOT spawn a redundant nested safety backup.
	res2, err := st.Restore(ctx, "codex-1", "", res.SafetyCheckpoint.ID)
	if err != nil {
		t.Fatalf("undo-of-undo Restore: %v", err)
	}
	if res2.SafetyCheckpoint != nil || res2.UndoCheckpointID != cp1.ID {
		t.Fatalf("expected undo-of-undo to reuse %s without nested backup, got %+v", cp1.ID, res2)
	}
	if res2.FilesModified != 1 || res2.FilesAdded != 1 || res2.FilesDeleted != 1 {
		t.Fatalf("unexpected undo-of-undo counts: %+v", res2)
	}
	gotApp2, _ := os.ReadFile(filepath.Join(repo, "app.go"))
	if string(gotApp2) != "package main\n// broken by agent\n" {
		t.Fatalf("app.go not restored to pre-restore state: %q", gotApp2)
	}

	// Zero-diff restore must succeed with 0/0/0 and skip creating a redundant safety backup.
	resNoop, err := st.Restore(ctx, "codex-1", "", res.SafetyCheckpoint.ID)
	if err != nil {
		t.Fatalf("zero-diff Restore: %v", err)
	}
	if resNoop.SafetyCheckpoint != nil || resNoop.FilesAdded+resNoop.FilesModified+resNoop.FilesDeleted != 0 {
		t.Fatalf("expected zero-diff restore to skip redundant backup, got %+v", resNoop)
	}
}

func TestGitStoreNonGitWorkspaceDefaultIgnoresAndEmbeddedSubrepo(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()

	// Plain folder with no .gitignore: create normal file, node_modules artifact, and an embedded subrepo.
	if err := os.WriteFile(filepath.Join(ws, "main.txt"), []byte("orig"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, "node_modules", "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "node_modules", "pkg", "index.js"), []byte("vendor"), 0644); err != nil {
		t.Fatal(err)
	}
	subrepo := filepath.Join(ws, "subrepo")
	if err := os.MkdirAll(subrepo, 0755); err != nil {
		t.Fatal(err)
	}
	runRealGit(t, subrepo, "init")
	if err := os.WriteFile(filepath.Join(subrepo, "nested.go"), []byte("nested-v1"), 0644); err != nil {
		t.Fatal(err)
	}

	cp, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "oc:1", Runtime: "opencode", Workspace: ws, Summary: "edit plain dir",
	})
	if err != nil {
		t.Fatalf("CaptureBefore non-git: %v", err)
	}

	// Mutate main.txt, create new file alongside node_modules, and edit embedded subrepo.
	_ = os.WriteFile(filepath.Join(ws, "main.txt"), []byte("changed"), 0644)
	_ = os.MkdirAll(filepath.Join(ws, "keepdir"), 0755)
	_ = os.WriteFile(filepath.Join(ws, "keepdir", "temp.txt"), []byte("delete-me"), 0644)
	_ = os.MkdirAll(filepath.Join(ws, "keepdir", "node_modules"), 0755)
	_ = os.WriteFile(filepath.Join(ws, "keepdir", "node_modules", "stay.js"), []byte("stay"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "node_modules", "pkg", "new.js"), []byte("new-vendor"), 0644)
	_ = os.WriteFile(filepath.Join(subrepo, "nested.go"), []byte("nested-v2"), 0644)

	if _, err := st.Restore(ctx, "oc:1", "", cp.ID); err != nil {
		t.Fatalf("Restore non-git: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "main.txt")); string(got) != "orig" {
		t.Fatalf("main.txt=%q want orig", got)
	}
	if _, err := os.Stat(filepath.Join(ws, "keepdir", "temp.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected temp.txt removed, err=%v", err)
	}
	// Parent keepdir still holds ignored node_modules/stay.js -> MUST NOT be deleted!
	if got, _ := os.ReadFile(filepath.Join(ws, "keepdir", "node_modules", "stay.js")); string(got) != "stay" {
		t.Fatalf("ignored nested node_modules file lost: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "node_modules", "pkg", "new.js")); string(got) != "new-vendor" {
		t.Fatalf("default ignored node_modules file lost: %q", got)
	}
	// Embedded subrepo must be untouched because it was skipped wholesale.
	if got, _ := os.ReadFile(filepath.Join(subrepo, "nested.go")); string(got) != "nested-v2" {
		t.Fatalf("embedded subrepo was unexpectedly modified: %q", got)
	}
}

func TestGitStoreLargeFileBoundaryAndSidecarProtection(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	st.maxFileSize = 1024 // small threshold for fast deterministic test
	ws := t.TempDir()

	// Create 70 large files (exceeds any 64-entry cap!) + 1 small file.
	for i := 0; i < 70; i++ {
		name := fmt.Sprintf("blob_%02d.bin", i)
		if err := os.WriteFile(filepath.Join(ws, name), bytes.Repeat([]byte("L"), 2048), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "small.txt"), []byte("v1"), 0644); err != nil {
		t.Fatal(err)
	}

	cp, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "agy:1", Runtime: "antigravity", Workspace: ws, Summary: "large files",
	})
	if err != nil {
		t.Fatalf("CaptureBefore: %v", err)
	}
	if cp.SkippedLargeFiles != 70 {
		t.Fatalf("SkippedLargeFiles=%d want 70", cp.SkippedLargeFiles)
	}

	// Case 1: blob_69.bin shrinks below threshold -> Restore must NOT delete it because target sidecar recorded it!
	if err := os.WriteFile(filepath.Join(ws, "blob_69.bin"), []byte("now-small"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "small.txt"), []byte("v2"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Restore(ctx, "agy:1", "", cp.ID); err != nil {
		t.Fatalf("Restore with shrunk previously-skipped file: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "blob_69.bin")); string(got) != "now-small" {
		t.Fatalf("previously skipped file >#64 was deleted or modified: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "small.txt")); string(got) != "v1" {
		t.Fatalf("small.txt not restored: %q", got)
	}

	// Case 2: small.txt grows ABOVE threshold -> Preview flags ConflictPath and Restore refuses with ErrLargeFileConflict!
	if err := os.WriteFile(filepath.Join(ws, "small.txt"), bytes.Repeat([]byte("X"), 2048), 0644); err != nil {
		t.Fatal(err)
	}
	preview, err := st.PreviewRestore(ctx, "agy:1", "", cp.ID)
	if err != nil {
		t.Fatalf("PreviewRestore conflict: %v", err)
	}
	if preview.ConflictPath != "small.txt" {
		t.Fatalf("expected ConflictPath=small.txt, got %+v", preview)
	}
	if _, err := st.Restore(ctx, "agy:1", "", cp.ID); !errors.Is(err, ErrLargeFileConflict) {
		t.Fatalf("expected ErrLargeFileConflict, got %v", err)
	}
	// Verify zero disk mutations occurred on refusal.
	if info, _ := os.Stat(filepath.Join(ws, "small.txt")); info.Size() != 2048 {
		t.Fatalf("large file was clobbered despite conflict refusal: size=%d", info.Size())
	}
}

func TestGitStoreSymlinkTypeSwapAndGitignoreChange(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()

	if err := os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("secret.env\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "secret.env"), []byte("API_KEY=keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "target.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(ws, "link.txt")
	if err := os.Symlink("target.txt", linkPath); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	cp, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "codex-sym", Runtime: "codex", Workspace: ws, Summary: "symlink & gitignore",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Replace symlink with regular file AND delete .gitignore (exposing secret.env to currentTree).
	_ = os.Remove(linkPath)
	_ = os.WriteFile(linkPath, []byte("plain-file-now"), 0644)
	_ = os.Remove(filepath.Join(ws, ".gitignore"))

	if _, err := st.Restore(ctx, "codex-sym", "", cp.ID); err != nil {
		t.Fatalf("Restore type swap + gitignore: %v", err)
	}
	info, err := os.Lstat(linkPath)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected link.txt restored as symlink, info=%v err=%v", info, err)
	}
	dest, _ := os.Readlink(linkPath)
	if dest != "target.txt" {
		t.Fatalf("symlink target=%q want target.txt", dest)
	}
	// secret.env was ignored in target .gitignore -> MUST NOT be deleted even though .gitignore was removed before restore!
	if got, _ := os.ReadFile(filepath.Join(ws, "secret.env")); string(got) != "API_KEY=keep" {
		t.Fatalf("secret.env lost when .gitignore changed: %q", got)
	}
}

func TestGitStoreRetentionStandaloneAndValidation(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	st.maxPerWS = 5
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "a.txt"), []byte("0"), 0644)

	baseTime := time.Unix(1700000000, 0).UTC()
	var ids []string
	for i := 0; i < 8; i++ {
		st.now = func() time.Time { return baseTime.Add(time.Duration(i) * time.Second) }
		_ = os.WriteFile(filepath.Join(ws, "a.txt"), []byte(fmt.Sprintf("v%d", i)), 0644)
		cp, err := st.CaptureBefore(ctx, execution.TurnEvent{
			ThreadID: "t1", ConversationID: "conv_1", Runtime: "codex", Workspace: ws, Summary: fmt.Sprintf("turn %d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, cp.ID)
	}
	list, err := st.List(ctx, "t1", "conv_1", ws, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 {
		t.Fatalf("expected retention cap 5, got %d", len(list))
	}
	if list[0].ID != ids[7] || list[4].ID != ids[3] {
		t.Fatalf("expected newest-first retained IDs [%s..%s], got [%s..%s]", ids[7], ids[3], list[0].ID, list[4].ID)
	}

	// Cross-thread isolation: another thread cannot preview or restore t1's checkpoint.
	if _, err := st.PreviewRestore(ctx, "other-thread", "", list[0].ID); !errors.Is(err, ErrCheckpointNotFound) {
		t.Fatalf("expected ErrCheckpointNotFound for cross-thread access, got %v", err)
	}
	// Invalid checkpoint ID rejected.
	if _, err := st.Restore(ctx, "t1", "conv_1", "../evil"); !errors.Is(err, ErrInvalidCheckpointID) {
		t.Fatalf("expected ErrInvalidCheckpointID, got %v", err)
	}

	// Standalone workspace rejected on capture & list (both Documents/Modex and legacy Documents/Codex).
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, folder := range []string{"Modex", "Codex"} {
		standalone := filepath.Join(home, "Documents", folder)
		_ = os.MkdirAll(standalone, 0700)
		if _, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "s1", Workspace: standalone}); !errors.Is(err, ErrStandaloneWorkspace) {
			t.Fatalf("expected ErrStandaloneWorkspace for %s, got %v", folder, err)
		}
		if _, err := st.List(ctx, "s1", "", standalone, 10); !errors.Is(err, ErrStandaloneWorkspace) {
			t.Fatalf("expected ErrStandaloneWorkspace on List for %s, got %v", folder, err)
		}
	}
}

func TestGitStoreRefusesDirectoryToFileProtectedEntriesAndAncestorConflicts(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	st.maxFileSize = 1024
	ws := t.TempDir()

	if err := os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("*.env\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "foo"), []byte("original-file"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, "bar"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "bar", "nested.txt"), []byte("nested-v1"), 0644); err != nil {
		t.Fatal(err)
	}
	cp, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-dir", Runtime: "codex", Workspace: ws, Summary: "before swap",
	})
	if err != nil {
		t.Fatalf("CaptureBefore: %v", err)
	}

	// Subcase 1: directory replaces file and contains a >maxFileSize file -> MUST refuse without deleting.
	_ = os.Remove(filepath.Join(ws, "foo"))
	_ = os.MkdirAll(filepath.Join(ws, "foo"), 0755)
	_ = os.WriteFile(filepath.Join(ws, "foo", "tracked.txt"), []byte("x"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "foo", "huge.bin"), bytes.Repeat([]byte("H"), 2048), 0644)
	prev, err := st.PreviewRestore(ctx, "t-dir", "", cp.ID)
	if err != nil {
		t.Fatalf("PreviewRestore huge child: %v", err)
	}
	if prev.ConflictPath != "foo/huge.bin" {
		t.Fatalf("expected ConflictPath=foo/huge.bin, got %+v", prev)
	}
	if _, err := st.Restore(ctx, "t-dir", "", cp.ID); !errors.Is(err, ErrLargeFileConflict) {
		t.Fatalf("expected ErrLargeFileConflict, got %v", err)
	}
	if info, statErr := os.Stat(filepath.Join(ws, "foo", "huge.bin")); statErr != nil || info.Size() != 2048 {
		t.Fatalf("foo/huge.bin destroyed despite refusal: info=%v err=%v", info, statErr)
	}

	// Subcase 2: replace huge.bin with a .gitignored file -> STILL refuses without wiping secret.
	_ = os.Remove(filepath.Join(ws, "foo", "huge.bin"))
	_ = os.WriteFile(filepath.Join(ws, "foo", "secret.env"), []byte("SECRET=1"), 0600)
	if _, err := st.Restore(ctx, "t-dir", "", cp.ID); !errors.Is(err, ErrLargeFileConflict) {
		t.Fatalf("expected ErrLargeFileConflict for ignored child in dir-to-file, got %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "foo", "secret.env")); string(got) != "SECRET=1" {
		t.Fatalf("foo/secret.env destroyed: %q", got)
	}

	// Subcase 3: replace secret.env with an embedded .git subrepo -> STILL refuses without wiping subrepo.
	_ = os.Remove(filepath.Join(ws, "foo", "secret.env"))
	_ = os.MkdirAll(filepath.Join(ws, "foo", "sub", ".git"), 0755)
	_ = os.WriteFile(filepath.Join(ws, "foo", "sub", ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0644)
	if _, err := st.Restore(ctx, "t-dir", "", cp.ID); !errors.Is(err, ErrLargeFileConflict) {
		t.Fatalf("expected ErrLargeFileConflict for embedded .git in dir-to-file, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(ws, "foo", "sub", ".git", "HEAD")); statErr != nil {
		t.Fatalf("embedded subrepo .git destroyed: %v", statErr)
	}

	// Subcase 4: inverse file-to-directory ancestor conflict (bar becomes a >maxFileSize file).
	_ = os.RemoveAll(filepath.Join(ws, "foo", "sub"))
	_ = os.RemoveAll(filepath.Join(ws, "bar"))
	_ = os.WriteFile(filepath.Join(ws, "bar"), bytes.Repeat([]byte("B"), 2048), 0644)
	prevAnc, err := st.PreviewRestore(ctx, "t-dir", "", cp.ID)
	if err != nil {
		t.Fatalf("PreviewRestore ancestor conflict: %v", err)
	}
	if prevAnc.ConflictPath != "bar" {
		t.Fatalf("expected ConflictPath=bar, got %+v", prevAnc)
	}
	if _, err := st.Restore(ctx, "t-dir", "", cp.ID); !errors.Is(err, ErrLargeFileConflict) {
		t.Fatalf("expected ErrLargeFileConflict on ancestor conflict, got %v", err)
	}
	if info, statErr := os.Stat(filepath.Join(ws, "bar")); statErr != nil || info.Size() != 2048 {
		t.Fatalf("ancestor large file bar was altered: info=%v err=%v", info, statErr)
	}

	// Subcase 5: once protected entries are removed (only tracked delete + empty nested dir remain), restore succeeds cleanly!
	_ = os.Remove(filepath.Join(ws, "bar"))
	_ = os.MkdirAll(filepath.Join(ws, "foo", "empty_sub"), 0755)
	if _, err := st.Restore(ctx, "t-dir", "", cp.ID); err != nil {
		t.Fatalf("clean directory-to-file restore failed: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "foo")); string(got) != "original-file" {
		t.Fatalf("foo=%q want original-file", got)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "bar", "nested.txt")); string(got) != "nested-v1" {
		t.Fatalf("bar/nested.txt=%q want nested-v1", got)
	}
}

func TestGitStoreNonGitNewGitignorePreservesDefaultExcludes(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()

	// Non-Git workspace with no root .gitignore at T=0; node_modules/, build/, .venv/ exist.
	_ = os.WriteFile(filepath.Join(ws, "app.js"), []byte("console.log('v1')\n"), 0644)
	_ = os.MkdirAll(filepath.Join(ws, "node_modules", "pkg"), 0755)
	_ = os.WriteFile(filepath.Join(ws, "node_modules", "pkg", "index.js"), []byte("module.exports = 1\n"), 0644)
	_ = os.MkdirAll(filepath.Join(ws, "build"), 0755)
	_ = os.WriteFile(filepath.Join(ws, "build", "out.bin"), []byte("artifact"), 0644)
	_ = os.MkdirAll(filepath.Join(ws, ".venv", "bin"), 0755)
	_ = os.WriteFile(filepath.Join(ws, ".venv", "bin", "python"), []byte("py"), 0755)

	cp, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "oc:nongit", Runtime: "opencode", Workspace: ws, Summary: "non-git baseline",
	})
	if err != nil {
		t.Fatalf("CaptureBefore: %v", err)
	}

	// Turn 1: agent creates a root .gitignore and edits app.js.
	_ = os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("*.log\n"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "app.js"), []byte("console.log('v2')\n"), 0644)

	prev, err := st.PreviewRestore(ctx, "oc:nongit", "", cp.ID)
	if err != nil {
		t.Fatalf("PreviewRestore: %v", err)
	}
	for _, entry := range prev.Paths {
		if strings.HasPrefix(entry.Path, "node_modules/") || strings.HasPrefix(entry.Path, "build/") || strings.HasPrefix(entry.Path, ".venv/") {
			t.Fatalf("default non-git excluded path scheduled in restore diff: %+v", entry)
		}
	}

	if _, err := st.Restore(ctx, "oc:nongit", "", cp.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "app.js")); string(got) != "console.log('v1')\n" {
		t.Fatalf("app.js=%q want v1", got)
	}
	if _, err := os.Lstat(filepath.Join(ws, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("expected newly-created .gitignore removed on restore, err=%v", err)
	}
	for _, keep := range []string{
		filepath.Join(ws, "node_modules", "pkg", "index.js"),
		filepath.Join(ws, "build", "out.bin"),
		filepath.Join(ws, ".venv", "bin", "python"),
	} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("default excluded path %s was deleted by Restore: %v", keep, err)
		}
	}
}

func TestVersionHistoryLifecycleAndPlanNoOpDedup(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()

	// Empty workspace -> Turn 1 creates KindInitial before work, then KindAfterTurn with Turn 1 summary.
	cpInit, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-hist", Runtime: "codex", Workspace: ws, Summary: "build landing page",
	})
	if err != nil || cpInit.Kind != KindInitial || cpInit.Summary != "" {
		t.Fatalf("expected empty KindInitial, got cp=%+v err=%v", cpInit, err)
	}
	if err := os.WriteFile(filepath.Join(ws, "index.html"), []byte("<h1>v1 rounded</h1>"), 0644); err != nil {
		t.Fatal(err)
	}
	cp1, err := st.CaptureAfter(ctx, execution.TurnEvent{
		ThreadID: "t-hist", Runtime: "codex", Workspace: ws, Status: "completed",
	})
	if err != nil || cp1.Kind != KindAfterTurn || cp1.Summary != "build landing page" {
		t.Fatalf("expected KindAfterTurn with Turn 1 summary, got cp=%+v err=%v", cp1, err)
	}

	// Turn 2: workspace matches cp1 -> CaptureBefore skips duplicate; Turn 2 edits -> CaptureAfter saves v2.
	cpBefore2, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-hist", Runtime: "codex", Workspace: ws, Summary: "square buttons",
	})
	if err != nil || cpBefore2.ID != "" {
		t.Fatalf("expected duplicate before-turn skipped, got cp=%+v err=%v", cpBefore2, err)
	}
	_ = os.WriteFile(filepath.Join(ws, "index.html"), []byte("<h1>v2 square</h1>"), 0644)
	cp2, err := st.CaptureAfter(ctx, execution.TurnEvent{
		ThreadID: "t-hist", Runtime: "codex", Workspace: ws, Status: "completed",
	})
	if err != nil || cp2.Kind != KindAfterTurn || cp2.Summary != "square buttons" {
		t.Fatalf("expected KindAfterTurn v2, got cp=%+v err=%v", cp2, err)
	}

	// Turn 3 (Plan mode / Q&A): 0 file changes -> neither CaptureBefore nor CaptureAfter spawns a checkpoint!
	cpPlanBefore, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-hist", Runtime: "codex", Workspace: ws, Summary: "plan pink palette",
	})
	if err != nil || cpPlanBefore.ID != "" {
		t.Fatalf("expected plan CaptureBefore no-op, got cp=%+v err=%v", cpPlanBefore, err)
	}
	cpPlanAfter, err := st.CaptureAfter(ctx, execution.TurnEvent{
		ThreadID: "t-hist", Runtime: "codex", Workspace: ws, Status: "completed",
	})
	if err != nil || cpPlanAfter.ID != "" {
		t.Fatalf("expected plan CaptureAfter no-op, got cp=%+v err=%v", cpPlanAfter, err)
	}

	// Turn 4 after unsaved manual disk edit -> CaptureBefore creates ONE KindBeforeTurn, Turn 4 edits -> KindAfterTurn.
	_ = os.WriteFile(filepath.Join(ws, "index.html"), []byte("<h1>manual edit</h1>"), 0644)
	cpManual, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-hist", Runtime: "codex", Workspace: ws, Summary: "polish spacing",
	})
	if err != nil || cpManual.Kind != KindBeforeTurn {
		t.Fatalf("expected KindBeforeTurn for manual unsaved edit, got cp=%+v err=%v", cpManual, err)
	}
	_ = os.WriteFile(filepath.Join(ws, "index.html"), []byte("<h1>v4 polished</h1>"), 0644)
	cp4, err := st.CaptureAfter(ctx, execution.TurnEvent{
		ThreadID: "t-hist", Runtime: "codex", Workspace: ws, Status: "completed",
	})
	if err != nil || cp4.Kind != KindAfterTurn || cp4.Summary != "polish spacing" {
		t.Fatalf("expected KindAfterTurn v4, got cp=%+v err=%v", cp4, err)
	}

	list, err := st.List(ctx, "t-hist", "", ws, 50)
	if err != nil || len(list) != 5 {
		t.Fatalf("expected exact 5 version-history checkpoints, got len=%d err=%v items=%+v", len(list), err, list)
	}
	if cur := st.CurrentCheckpointID(ctx, "t-hist", "", ws); cur != cp4.ID {
		t.Fatalf("CurrentCheckpointID=%q want %q", cur, cp4.ID)
	}
}

func TestRestoreNoRecursiveSafetyBackupAndCurrentID(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()

	cp0, _ := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "t-undo", Runtime: "codex", Workspace: ws, Summary: "first"})
	_ = os.WriteFile(filepath.Join(ws, "app.txt"), []byte("v1"), 0644)
	cp1, _ := st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "t-undo", Runtime: "codex", Workspace: ws})
	_, _ = st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "t-undo", Runtime: "codex", Workspace: ws, Summary: "second"})
	_ = os.WriteFile(filepath.Join(ws, "app.txt"), []byte("v2"), 0644)
	cp2, _ := st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "t-undo", Runtime: "codex", Workspace: ws})

	// Restoring cp2 -> cp0 when cp2 is already saved must NOT create any safety backup.
	res1, err := st.Restore(ctx, "t-undo", "", cp0.ID)
	if err != nil {
		t.Fatalf("Restore cp0: %v", err)
	}
	if res1.SafetyCheckpoint != nil || res1.UndoCheckpointID != cp2.ID {
		t.Fatalf("expected zero safety backup and UndoCheckpointID=%s, got %+v", cp2.ID, res1)
	}
	if cur := st.CurrentCheckpointID(ctx, "t-undo", "", ws); cur != cp0.ID {
		t.Fatalf("CurrentCheckpointID=%q want %q", cur, cp0.ID)
	}

	// Undo back to cp2 -> zero safety backup created!
	resUndo, err := st.Restore(ctx, "t-undo", "", res1.UndoCheckpointID)
	if err != nil {
		t.Fatalf("Undo cp2: %v", err)
	}
	if resUndo.SafetyCheckpoint != nil || resUndo.UndoCheckpointID != cp0.ID {
		t.Fatalf("expected undo back to cp2 without backup, got %+v", resUndo)
	}
	if cur := st.CurrentCheckpointID(ctx, "t-undo", "", ws); cur != cp2.ID {
		t.Fatalf("CurrentCheckpointID=%q want %q", cur, cp2.ID)
	}

	// Now dirty disk manually before restoring cp1 -> creates ONE clean non-recursive safety backup.
	_ = os.WriteFile(filepath.Join(ws, "app.txt"), []byte("unsaved-manual"), 0644)
	if cur := st.CurrentCheckpointID(ctx, "t-undo", "", ws); cur != "" {
		t.Fatalf("expected empty CurrentCheckpointID when dirty, got %q", cur)
	}
	resDirty, err := st.Restore(ctx, "t-undo", "", cp1.ID)
	if err != nil {
		t.Fatalf("Restore cp1 from dirty: %v", err)
	}
	if resDirty.SafetyCheckpoint == nil || resDirty.SafetyCheckpoint.Summary != "Safety backup before restore" || resDirty.UndoCheckpointID != resDirty.SafetyCheckpoint.ID {
		t.Fatalf("expected single clean Safety backup, got %+v", resDirty)
	}
	// Undoing to that safety backup when already at cp1 must NOT stack another "Safety backup before restoring: Safety backup...".
	resBackToSafety, err := st.Restore(ctx, "t-undo", "", resDirty.UndoCheckpointID)
	if err != nil {
		t.Fatalf("Restore back to safety: %v", err)
	}
	if resBackToSafety.SafetyCheckpoint != nil || resBackToSafety.UndoCheckpointID != cp1.ID {
		t.Fatalf("expected no recursive safety backup, got %+v", resBackToSafety)
	}
	items, _ := st.List(ctx, "t-undo", "", ws, 20)
	for _, it := range items {
		if strings.Contains(it.Summary, "before restoring:") {
			t.Fatalf("found recursive safety backup summary: %q", it.Summary)
		}
	}
}

func TestRestoreGitRepoDeletedGitignoreDoesNotLeakIgnoredArtifacts(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()
	// Reproduce checkpoint-demo: real `git init` with 0 commits.
	runRealGit(t, ws, "init")

	// Turn 1 starts from empty workspace -> KindInitial.
	cp0, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "t-gi", Runtime: "codex", Workspace: ws, Summary: "init site"})
	if err != nil {
		t.Fatal(err)
	}
	// Turn 1 writes .gitignore + source files + ignored build/tool artifacts.
	_ = os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("dist/\n.playwright-mcp/\n.taste-skill/\n"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "index.html"), []byte("<h1>forme.</h1>"), 0644)
	_ = os.MkdirAll(filepath.Join(ws, "dist"), 0755)
	_ = os.WriteFile(filepath.Join(ws, "dist", "bundle.js"), []byte("built"), 0644)
	_ = os.MkdirAll(filepath.Join(ws, ".playwright-mcp"), 0755)
	_ = os.WriteFile(filepath.Join(ws, ".playwright-mcp", "shot.png"), []byte("png"), 0644)
	_ = os.MkdirAll(filepath.Join(ws, ".taste-skill"), 0755)
	_ = os.WriteFile(filepath.Join(ws, ".taste-skill", "report.json"), []byte("{}"), 0644)

	cp1, err := st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "t-gi", Runtime: "codex", Workspace: ws})
	if err != nil || cp1.ID == "" {
		t.Fatalf("CaptureAfter: cp=%+v err=%v", cp1, err)
	}

	// Restore to empty cp0 -> removes .gitignore and index.html, keeps dist/.playwright-mcp/.taste-skill intact.
	res0, err := st.Restore(ctx, "t-gi", "", cp0.ID)
	if err != nil {
		t.Fatalf("Restore cp0: %v", err)
	}
	if res0.SafetyCheckpoint != nil || res0.UndoCheckpointID != cp1.ID {
		t.Fatalf("expected clean restore without backup, got %+v", res0)
	}
	if cur := st.CurrentCheckpointID(ctx, "t-gi", "", ws); cur != cp0.ID {
		t.Fatalf("after restore cp0 with preserved ignored dirs, CurrentCheckpointID=%q want %q", cur, cp0.ID)
	}
	for _, keep := range []string{"dist/bundle.js", ".playwright-mcp/shot.png", ".taste-skill/report.json"} {
		if _, statErr := os.Stat(filepath.Join(ws, filepath.FromSlash(keep))); statErr != nil {
			t.Fatalf("ignored artifact %s lost on restore: %v", keep, statErr)
		}
	}

	// Preview + Undo back to cp1 MUST NOT capture any of those 3 ignored dirs into a safety backup!
	prev1, err := st.PreviewRestore(ctx, "t-gi", "", res0.UndoCheckpointID)
	if err != nil {
		t.Fatalf("PreviewRestore cp1: %v", err)
	}
	if prev1.FilesDeleted != 0 || prev1.FilesAdded != 2 {
		t.Fatalf("expected only .gitignore + index.html added and 0 ignored deletes, got %+v", prev1)
	}
	res1, err := st.Restore(ctx, "t-gi", "", res0.UndoCheckpointID)
	if err != nil {
		t.Fatalf("Undo cp1: %v", err)
	}
	if res1.SafetyCheckpoint != nil {
		t.Fatalf("expected ZERO safety backup created when undoing cp0->cp1, got %+v", res1.SafetyCheckpoint)
	}
	if cur := st.CurrentCheckpointID(ctx, "t-gi", "", ws); cur != cp1.ID {
		t.Fatalf("after undo to cp1, CurrentCheckpointID=%q want %q", cur, cp1.ID)
	}
}

func TestLegacyIndexWithoutTreeOIDBackfillsAndMatchesCurrent(t *testing.T) {
	ctx := context.Background()
	if !GitAvailable() {
		t.Skip("git binary not available")
	}
	root := filepath.Join(t.TempDir(), "checkpoints")
	st, err := OpenGitStore(root)
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "app.txt"), []byte("legacy\n"), 0644)

	cp, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-legacy", Runtime: "codex", Workspace: ws, Summary: "legacy baseline",
	})
	if err != nil || cp.ID == "" || cp.TreeOID == "" {
		t.Fatalf("CaptureBefore: cp=%+v err=%v", cp, err)
	}

	raw, err := os.ReadFile(filepath.Join(root, "index.json"))
	if err != nil {
		t.Fatalf("read index.json: %v", err)
	}
	var idx struct {
		Checkpoints []Checkpoint `json:"checkpoints"`
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatalf("unmarshal index.json: %v", err)
	}
	for i := range idx.Checkpoints {
		idx.Checkpoints[i].TreeOID = ""
	}
	stripped, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.json"), stripped, 0600); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenGitStore(root)
	if err != nil {
		t.Fatalf("reopen GitStore: %v", err)
	}
	items, currentID, err := reopened.ListWithCurrent(ctx, "t-legacy", "", ws, 10)
	if err != nil {
		t.Fatalf("ListWithCurrent: %v", err)
	}
	if len(items) != 1 || currentID != cp.ID {
		t.Fatalf("expected backfilled match currentID=%q (len=%d), got currentID=%q", cp.ID, len(items), currentID)
	}
	itemsAfter, err := reopened.List(ctx, "t-legacy", "", ws, 10)
	if err != nil || len(itemsAfter) != 1 || itemsAfter[0].TreeOID != cp.TreeOID {
		t.Fatalf("expected TreeOID backfilled to %q in store, got %+v (err=%v)", cp.TreeOID, itemsAfter, err)
	}
}

func TestRestoreSymlinkGitignoreNotFollowedAndTrackedPathsNotMasked(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	// 1. Line-boundary truncation helper checks.
	if got := truncateGitignore([]byte("short\n")); string(got) != "short\n" {
		t.Fatalf("unexpected short truncate: %q", string(got))
	}
	longOneLine := bytes.Repeat([]byte("a"), maxGitignoreBytes+10)
	if got := truncateGitignore(longOneLine); got != nil {
		t.Fatalf("expected nil when single line exceeds maxGitignoreBytes without newline, got len=%d", len(got))
	}
	multiLine := append(bytes.Repeat([]byte("a/\n"), maxGitignoreBytes/3), []byte("keep/\n")...)
	if len(multiLine) <= maxGitignoreBytes {
		multiLine = append(multiLine, bytes.Repeat([]byte("b"), 20)...)
	}
	trunc := truncateGitignore(multiLine)
	if len(trunc) == 0 || len(trunc) > maxGitignoreBytes || trunc[len(trunc)-1] != '\n' {
		t.Fatalf("expected newline-aligned truncation <= %d, got len=%d", maxGitignoreBytes, len(trunc))
	}

	// 2. Symlink root .gitignore must NOT dereference host files into modex-preserved-excludes.
	wsSym := t.TempDir()
	secretPath := filepath.Join(t.TempDir(), "host-secret.txt")
	_ = os.WriteFile(secretPath, []byte("secret-ignore-pattern\n"), 0644)
	_ = os.WriteFile(filepath.Join(wsSym, "code.txt"), []byte("v1\n"), 0644)
	cpSym0, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "t-sym", Runtime: "codex", Workspace: wsSym})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(wsSym, ".gitignore")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	_ = os.WriteFile(filepath.Join(wsSym, "code.txt"), []byte("v2\n"), 0644)
	if _, err := st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "t-sym", Runtime: "codex", Workspace: wsSym, Summary: "add symlink"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Restore(ctx, "t-sym", "", cpSym0.ID); err != nil {
		t.Fatalf("Restore over symlink .gitignore: %v", err)
	}
	shadowSym := st.shadowRepoPath(func() string { c, _ := resolveProjectWorkspace(wsSym); return c }())
	if preserved := st.readPreservedExcludes(shadowSym); bytes.Contains(preserved, []byte("secret-ignore-pattern")) {
		t.Fatalf("symlink .gitignore target leaked into preserved excludes: %q", string(preserved))
	}

	// 3. Previously-tracked paths (generated/data.json) stay unmasked after restoring past added .gitignore.
	ws := t.TempDir()
	_ = os.MkdirAll(filepath.Join(ws, "generated"), 0755)
	_ = os.WriteFile(filepath.Join(ws, "generated", "data.json"), []byte(`{"ok":true}`), 0644)
	_ = os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n"), 0644)
	cp0, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "t-mask", Runtime: "codex", Workspace: ws, Summary: "turn 1"})
	if err != nil {
		t.Fatal(err)
	}
	// Turn 1 adds .gitignore ignoring generated/, and removes data.json from tracked view (or leaves new ignored artifact).
	_ = os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("generated/\n"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "generated", "ignored.js"), []byte("build artifact"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n// edited\n"), 0644)
	cp1, err := st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "t-mask", Runtime: "codex", Workspace: ws})
	if err != nil || cp1.ID == "" {
		t.Fatalf("CaptureAfter: cp=%+v err=%v", cp1, err)
	}

	res0, err := st.Restore(ctx, "t-mask", "", cp0.ID)
	if err != nil {
		t.Fatalf("Restore cp0: %v", err)
	}
	if res0.UndoCheckpointID != cp1.ID {
		t.Fatalf("expected undo ID %s, got %+v", cp1.ID, res0)
	}
	// CurrentCheckpointID must still match cp0 even though modex-preserved-excludes contains "generated/".
	_, curID, err := st.ListWithCurrent(ctx, "t-mask", "", ws, 10)
	if err != nil || curID != cp0.ID {
		t.Fatalf("expected ListWithCurrent currentID=%q with unmasked generated/data.json, got %q (err=%v)", cp0.ID, curID, err)
	}
	// Newly ignored artifact generated/ignored.js stays on disk without forcing a spurious safety backup on undo.
	if _, err := os.Stat(filepath.Join(ws, "generated", "ignored.js")); err != nil {
		t.Fatalf("expected generated/ignored.js preserved on disk: %v", err)
	}
	resUndo, err := st.Restore(ctx, "t-mask", "", res0.UndoCheckpointID)
	if err != nil {
		t.Fatalf("Undo back to cp1: %v", err)
	}
	if resUndo.SafetyCheckpoint != nil {
		t.Fatalf("expected ZERO spurious safety backup on undo, got %+v", resUndo.SafetyCheckpoint)
	}
}

func TestDiscardPendingPreventsStalePreStartSummaryLeak(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "file.txt"), []byte("v1\n"), 0644)

	ev := execution.TurnEvent{
		ThreadID:  "t-abort",
		Runtime:   "opencode",
		Workspace: ws,
		Summary:   "Aborted turn prompt that failed before start",
	}
	cpInit, err := st.CaptureBefore(ctx, ev)
	if err != nil || cpInit.Kind != KindInitial {
		t.Fatalf("initial CaptureBefore: cp=%+v err=%v", cpInit, err)
	}
	st.DiscardPending(ev)

	// Simulate subsequent out-of-band edit finishing without hitting BeforeTurnStart.
	_ = os.WriteFile(filepath.Join(ws, "file.txt"), []byte("v2\n"), 0644)
	cpAfter, err := st.CaptureAfter(ctx, execution.TurnEvent{
		ThreadID:  "t-abort",
		Runtime:   "opencode",
		Workspace: ws,
		Status:    "completed",
	})
	if err != nil || cpAfter.ID == "" {
		t.Fatalf("CaptureAfter: cp=%+v err=%v", cpAfter, err)
	}
	if cpAfter.Summary != "" {
		t.Fatalf("expected discarded failed-turn summary not to leak onto after_turn, got %q", cpAfter.Summary)
	}
}

func TestStoreExcludesOwnRootAndConfiguredStateDirInsideWorkspace(t *testing.T) {
	ctx := context.Background()
	if !GitAvailable() {
		t.Skip("git binary not available")
	}
	ws := t.TempDir()
	stateDir := filepath.Join(ws, "state")
	storeRoot := filepath.Join(stateDir, "agent-chats", "checkpoints")
	st, err := OpenGitStore(storeRoot)
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	st.AddExcludedDir(stateDir)

	_ = os.WriteFile(filepath.Join(ws, "app.txt"), []byte("v1\n"), 0644)
	_ = os.MkdirAll(stateDir, 0700)
	_ = os.WriteFile(filepath.Join(stateDir, "owner.lock"), []byte("modex-flock-v1\n"), 0600)

	cpInit, err := st.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "t-self", Runtime: "codex", Workspace: ws, Summary: "check self exclude",
	})
	if err != nil || cpInit.Kind != KindInitial {
		t.Fatalf("CaptureBefore: cp=%+v err=%v", cpInit, err)
	}

	// Mutate nested Modex host state inside workspace without touching project files.
	_ = os.WriteFile(filepath.Join(stateDir, "endpoint.json"), []byte(`{"token":"abc"}`), 0600)

	cpNoop, err := st.CaptureAfter(ctx, execution.TurnEvent{
		ThreadID: "t-self", Runtime: "codex", Workspace: ws, Status: "completed",
	})
	if err != nil {
		t.Fatalf("CaptureAfter noop: %v", err)
	}
	if cpNoop.ID != "" {
		t.Fatalf("expected zero spurious after_turn when only nested state dir changed, got %+v", cpNoop)
	}
	if cur := st.CurrentCheckpointID(ctx, "t-self", "", ws); cur != cpInit.ID {
		t.Fatalf("CurrentCheckpointID=%q want %q", cur, cpInit.ID)
	}

	// Real workspace edit -> after_turn captures it while state dir remains excluded and safe during Restore.
	_ = os.WriteFile(filepath.Join(ws, "app.txt"), []byte("v2\n"), 0644)
	cp1, err := st.CaptureAfter(ctx, execution.TurnEvent{
		ThreadID: "t-self", Runtime: "codex", Workspace: ws, Summary: "real edit", Status: "completed",
	})
	if err != nil || cp1.ID == "" {
		t.Fatalf("CaptureAfter real edit: cp=%+v err=%v", cp1, err)
	}

	if _, err := st.Restore(ctx, "t-self", "", cpInit.ID); err != nil {
		t.Fatalf("Restore initial: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "app.txt")); string(got) != "v1\n" {
		t.Fatalf("app.txt=%q want v1", got)
	}
	if got, err := os.ReadFile(filepath.Join(stateDir, "owner.lock")); err != nil || string(got) != "modex-flock-v1\n" {
		t.Fatalf("owner.lock corrupted or removed during restore: err=%v data=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(stateDir, "endpoint.json")); err != nil || string(got) != `{"token":"abc"}` {
		t.Fatalf("endpoint.json corrupted or removed during restore: err=%v data=%q", err, got)
	}
}

func TestGitStoreStorageStatsAndCleanup(t *testing.T) {
	ctx := context.Background()
	if !GitAvailable() {
		t.Skip("git binary not available")
	}

	baseTime := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	nowMu := baseTime
	st, err := OpenGitStore(filepath.Join(t.TempDir(), "checkpoints"))
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	st.now = func() time.Time { return nowMu }

	wsActive := t.TempDir()
	wsBusy := t.TempDir()
	wsDeleted := filepath.Join(t.TempDir(), "deleted-ws")
	if err := os.MkdirAll(wsDeleted, 0755); err != nil {
		t.Fatal(err)
	}

	// Seed 4 chronological checkpoints in wsActive: initial (0d), before+after 40d -> old, and fresh edits.
	nowMu = baseTime.Add(-45 * 24 * time.Hour)
	_ = os.WriteFile(filepath.Join(wsActive, "f.txt"), []byte("v1\n"), 0644)
	cp0, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "ta", Runtime: "codex", Workspace: wsActive, Summary: "t1"})
	if err != nil {
		t.Fatalf("cp0: %v", err)
	}
	nowMu = baseTime.Add(-44 * 24 * time.Hour)
	_ = os.WriteFile(filepath.Join(wsActive, "f.txt"), []byte("v2\n"), 0644)
	if _, err := st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "ta", Runtime: "codex", Workspace: wsActive, Summary: "t1", Status: "completed"}); err != nil {
		t.Fatalf("cp1: %v", err)
	}
	nowMu = baseTime.Add(-2 * 24 * time.Hour)
	_ = os.WriteFile(filepath.Join(wsActive, "f.txt"), []byte("v3\n"), 0644)
	cp2, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "ta", Runtime: "codex", Workspace: wsActive, Summary: "t2"})
	if err != nil {
		t.Fatalf("cp2: %v", err)
	}
	nowMu = baseTime.Add(-1 * 24 * time.Hour)
	_ = os.WriteFile(filepath.Join(wsActive, "f.txt"), []byte("v4\n"), 0644)
	if _, err := st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "ta", Runtime: "codex", Workspace: wsActive, Summary: "t2", Status: "completed"}); err != nil {
		t.Fatalf("cp3: %v", err)
	}
	_ = cp0

	// Busy workspace: completed old checkpoint, reported busy by caller's active turn checker.
	nowMu = baseTime.Add(-60 * 24 * time.Hour)
	_ = os.WriteFile(filepath.Join(wsBusy, "b.txt"), []byte("b1\n"), 0644)
	if _, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "tb", Runtime: "codex", Workspace: wsBusy, Summary: "busy"}); err != nil {
		t.Fatalf("busy capture: %v", err)
	}
	_, _ = st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "tb", Runtime: "codex", Workspace: wsBusy, Summary: "busy", Status: "completed"})

	// Deleted workspace: completed capture then remove directory on disk.
	nowMu = baseTime.Add(-10 * 24 * time.Hour)
	_ = os.WriteFile(filepath.Join(wsDeleted, "d.txt"), []byte("gone\n"), 0644)
	if _, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "td", Runtime: "codex", Workspace: wsDeleted, Summary: "gone"}); err != nil {
		t.Fatalf("deleted capture: %v", err)
	}
	_, _ = st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "td", Runtime: "codex", Workspace: wsDeleted, Summary: "gone", Status: "completed"})
	if err := os.RemoveAll(wsDeleted); err != nil {
		t.Fatal(err)
	}

	// Orphan shadow repo directory + outside symlink decoy (must never follow or delete symlink target).
	nowMu = baseTime
	orphanRepo := filepath.Join(st.reposDir, "deadbeef0011223344556677.git")
	if err := os.MkdirAll(orphanRepo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphanRepo, "pack.bin"), bytes.Repeat([]byte("x"), 4096), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "keep.txt")
	_ = os.WriteFile(outside, []byte("precious"), 0600)
	_ = os.Symlink(filepath.Dir(outside), filepath.Join(st.reposDir, "abcdef0123456789abcdef01.git"))

	isBusy := func(canonWS string) bool {
		return filepath.Base(canonWS) == filepath.Base(wsBusy)
	}

	stats, err := st.StorageStats()
	if err != nil {
		t.Fatalf("StorageStats: %v", err)
	}
	if stats.CheckpointCount != 6 || stats.WorkspaceCount != 3 || stats.OrphanRepoCount != 1 || stats.OrphanRepoBytes != 4096 || stats.MissingWorkspaceCount != 1 || stats.MissingWorkspaceBytes == 0 {
		t.Fatalf("unexpected StorageStats: %+v", stats)
	}

	// 1. Dry-run: computes deletions accurately without mutating disk or index.
	dry, err := st.Cleanup(ctx, CleanupOptions{
		DryRun:           true,
		PruneOrphans:     true,
		MaxAgeDays:       30,
		KeepPerWorkspace: 1,
		RunGC:            true,
		OrphanMinAge:     -1,
	}, isBusy)
	if err != nil {
		t.Fatalf("DryRun Cleanup: %v", err)
	}
	if dry.SkippedBusyWorkspaces != 1 || dry.MissingWorkspacesRemoved != 1 || dry.OrphanReposRemoved != 1 || dry.CheckpointsRemoved != 4 || dry.BytesFreed == 0 || !dry.GCNotesEstimated {
		t.Fatalf("unexpected DryRun result: %+v", dry)
	}
	if _, err := os.Stat(orphanRepo); err != nil {
		t.Fatalf("DryRun unexpectedly deleted orphan repo: %v", err)
	}
	afterDryStats, _ := st.StorageStats()
	if afterDryStats.CheckpointCount != 6 {
		t.Fatalf("DryRun mutated index count: %d", afterDryStats.CheckpointCount)
	}

	// 2. Apply cleanup: deletes orphan repo, missing workspace, and trims wsActive to newest 1 checkpoint, while preserving wsBusy.
	applied, err := st.Cleanup(ctx, CleanupOptions{
		DryRun:           false,
		PruneOrphans:     true,
		MaxAgeDays:       30,
		KeepPerWorkspace: 1,
		RunGC:            true,
		OrphanMinAge:     -1,
	}, isBusy)
	if err != nil {
		t.Fatalf("Applied Cleanup: %v", err)
	}
	if applied.SkippedBusyWorkspaces != 1 || applied.MissingWorkspacesRemoved != 1 || applied.OrphanReposRemoved != 1 || applied.CheckpointsRemoved != 4 || applied.GCReposRun == 0 || applied.BytesFreed == 0 {
		t.Fatalf("unexpected Applied result: %+v", applied)
	}
	if _, err := os.Stat(orphanRepo); !os.IsNotExist(err) {
		t.Fatalf("orphanRepo still exists after cleanup: %v", err)
	}
	if _, err := os.ReadFile(outside); err != nil {
		t.Fatalf("symlink target outside store was harmed: %v", err)
	}
	finalStats, err := st.StorageStats()
	if err != nil {
		t.Fatalf("final StorageStats: %v", err)
	}
	// Remaining: 1 newest checkpoint in wsActive + 1 in wsBusy.
	if finalStats.CheckpointCount != 2 || finalStats.WorkspaceCount != 2 || finalStats.OrphanRepoCount != 0 || finalStats.MissingWorkspaceCount != 0 {
		t.Fatalf("unexpected finalStats: %+v", finalStats)
	}
	remainingActive, err := st.List(ctx, "ta", "", wsActive, 10)
	if err != nil || len(remainingActive) != 1 || remainingActive[0].Summary != "t2" || remainingActive[0].ID == cp2.ID {
		t.Fatalf("expected newest t2 after_turn retained on wsActive, got %+v err=%v", remainingActive, err)
	}
	remainingBusy, err := st.List(ctx, "tb", "", wsBusy, 10)
	if err != nil || len(remainingBusy) != 1 {
		t.Fatalf("expected busy workspace untouched, got %+v err=%v", remainingBusy, err)
	}
}

func TestGitStoreCleanupConcurrentRaceSafe(t *testing.T) {
	ctx := context.Background()
	if !GitAvailable() {
		t.Skip("git binary not available")
	}
	st, err := OpenGitStore(filepath.Join(t.TempDir(), "checkpoints"))
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	ws1 := t.TempDir()
	ws2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws1, "a.txt"), []byte("1\n"), 0644)
	_ = os.WriteFile(filepath.Join(ws2, "b.txt"), []byte("1\n"), 0644)

	errCh := make(chan error, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 6; i++ {
			_ = os.WriteFile(filepath.Join(ws1, "a.txt"), []byte(strings.Repeat("x", i+1)), 0644)
			if _, cErr := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "t1", Runtime: "codex", Workspace: ws1, Summary: "c"}); cErr != nil {
				errCh <- cErr
				return
			}
		}
	}()
	for i := 0; i < 4; i++ {
		if _, cErr := st.Cleanup(ctx, CleanupOptions{DryRun: false, PruneOrphans: true, KeepPerWorkspace: 2, OrphanMinAge: -1}, nil); cErr != nil {
			t.Fatalf("concurrent Cleanup: %v", cErr)
		}
		if _, sErr := st.StorageStats(); sErr != nil {
			t.Fatalf("concurrent StorageStats: %v", sErr)
		}
	}
	<-done
	select {
	case cErr := <-errCh:
		t.Fatalf("concurrent CaptureBefore: %v", cErr)
	default:
	}
}

func TestCaptureAfterDeletedWorkspaceReleasesPendingTurnForCleanup(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git binary not available")
	}
	ctx := context.Background()
	st, err := OpenGitStore(filepath.Join(t.TempDir(), "cp"))
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}

	wsParent := t.TempDir()
	ws := filepath.Join(wsParent, "ephemeral-ws")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ev := execution.TurnEvent{ThreadID: "t-del", ConversationID: "c-del", Runtime: "codex", Workspace: ws, Summary: "turn"}
	if _, err := st.CaptureBefore(ctx, ev); err != nil {
		t.Fatalf("CaptureBefore: %v", err)
	}

	// Simulate workspace directory deletion before turn completes.
	if err := os.RemoveAll(ws); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CaptureAfter(ctx, ev); err == nil {
		t.Fatal("expected CaptureAfter error on deleted workspace")
	}

	// Because CaptureAfter released pendingTurns, Cleanup(PruneOrphans: true) must reclaim
	// the deleted workspace's checkpoints and shadow repo without treating it as busy.
	res, err := st.Cleanup(ctx, CleanupOptions{DryRun: false, PruneOrphans: true, OrphanMinAge: -1}, nil)
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if res.MissingWorkspacesRemoved != 1 || res.SkippedBusyWorkspaces != 0 {
		t.Fatalf("expected deleted workspace reclaimed without busy skip, got %+v", res)
	}
	if st.hasPendingTurnInWorkspace(ws) {
		t.Fatal("expected pendingTurn cleared for deleted workspace")
	}
}

func TestRestoreOldestAtCapacityDoesNotSelfEvictTarget(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git binary not available")
	}
	ctx := context.Background()
	st, err := OpenGitStore(filepath.Join(t.TempDir(), "cp"))
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	st.maxPerWS = 2

	ws := t.TempDir()
	filePath := filepath.Join(ws, "state.txt")
	if err := os.WriteFile(filePath, []byte("v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CaptureBefore(ctx, execution.TurnEvent{ThreadID: "t1", ConversationID: "c1", Runtime: "codex", Workspace: ws, Summary: "initial"}); err != nil {
		t.Fatalf("CaptureBefore 1: %v", err)
	}
	if err := os.WriteFile(filePath, []byte("v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CaptureAfter(ctx, execution.TurnEvent{ThreadID: "t1", ConversationID: "c1", Runtime: "codex", Workspace: ws, Summary: "second"}); err != nil {
		t.Fatalf("CaptureAfter 2: %v", err)
	}

	cps, err := st.List(ctx, "t1", "c1", ws, 50)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(cps) != 2 {
		t.Fatalf("expected 2 checkpoints at cap, got %d", len(cps))
	}
	oldest := cps[len(cps)-1]

	// Dirty workspace so Restore persists a pre-restore safety backup while at maxPerWS=2.
	if err := os.WriteFile(filePath, []byte("v3-unsaved\n"), 0644); err != nil {
		t.Fatal(err)
	}
	res, err := st.Restore(ctx, "t1", "c1", oldest.ID)
	if err != nil {
		t.Fatalf("Restore oldest at capacity: %v", err)
	}
	if res.SafetyCheckpoint == nil {
		t.Fatalf("expected pre_restore safety checkpoint at capacity, got %+v", res)
	}
	gotContent, err := os.ReadFile(filePath)
	if err != nil || string(gotContent) != "v1\n" {
		t.Fatalf("restored file=%q (err=%v), want %q", string(gotContent), err, "v1\n")
	}
	afterCps, err := st.List(ctx, "t1", "c1", ws, 50)
	if err != nil {
		t.Fatalf("List after restore: %v", err)
	}
	foundOldest := false
	for _, cp := range afterCps {
		if cp.ID == oldest.ID {
			foundOldest = true
		}
	}
	if !foundOldest {
		t.Fatalf("expected restored oldest checkpoint %s not to be self-evicted; got %+v", oldest.ID, afterCps)
	}
}

