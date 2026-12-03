package checkpoint

import (
	"bytes"
	"context"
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
	if cp1.Summary != "Refactor app.go" || cp1.Kind != KindBeforeTurn {
		t.Fatalf("unexpected checkpoint metadata: %+v", cp1)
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
	res2, err := st.Restore(ctx, "codex-1", "", res.SafetyCheckpoint.ID)
	if err != nil {
		t.Fatalf("undo-of-undo Restore: %v", err)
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
