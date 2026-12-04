package projects

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func makePrivateStateDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestStoreCreateNewMultiLevelAndGitInit(t *testing.T) {
	stateDir := makePrivateStateDir(t)
	store, err := Open(stateDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// Poison GIT_* environment variables to prove git init runs with clean env.
	t.Setenv("GIT_DIR", "/nonexistent/bogus-git-dir")
	t.Setenv("GIT_WORK_TREE", "/nonexistent/bogus-work-tree")

	base := t.TempDir()
	target := filepath.Join(base, "level1", "level2", "checkpoint-demo")
	res, err := store.Create(context.Background(), CreateOptions{
		Name:           "Checkpoint Demo",
		Workspace:      target,
		IdempotencyKey: "key-1",
		CreateDir:      true,
		InitGit:        true,
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.HasPrefix(res.Project.ID, "proj_") {
		t.Fatalf("unexpected id %q", res.Project.ID)
	}
	if res.Project.Name != "Checkpoint Demo" {
		t.Fatalf("unexpected name %q", res.Project.Name)
	}
	if !res.IsGitRepo {
		t.Fatalf("expected IsGitRepo=true")
	}
	canonTarget, err := hoststate.CanonicalPath(target)
	if err != nil {
		t.Fatal(err)
	}
	if res.Project.Root != canonTarget {
		t.Fatalf("root=%q want %q", res.Project.Root, canonTarget)
	}
	if info, err := os.Stat(filepath.Join(canonTarget, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("expected .git directory in %s, err=%v", canonTarget, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(stateDir, "projects.json"))
		if err != nil {
			t.Fatalf("stat projects.json: %v", err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("projects.json perm=%#o want 0600", info.Mode().Perm())
		}
	}
	// Reload from disk and verify persistence.
	reloaded, err := Open(stateDir)
	if err != nil {
		t.Fatalf("reload Open: %v", err)
	}
	got, ok := reloaded.Get(res.Project.ID)
	if !ok || got.Root != canonTarget || got.Name != "Checkpoint Demo" {
		t.Fatalf("reloaded project mismatch: ok=%v got=%+v", ok, got)
	}
}

func TestStoreCreatePermissionDeniedAndRollback(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission test requires non-root unix")
	}
	stateDir := makePrivateStateDir(t)
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Read-only parent must surface explicit "permission denied".
	roParent := filepath.Join(t.TempDir(), "readonly")
	if err := os.MkdirAll(roParent, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roParent, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roParent, 0755) })

	_, err = store.Create(context.Background(), CreateOptions{
		Name:           "Blocked",
		Workspace:      filepath.Join(roParent, "nested", "app"),
		IdempotencyKey: "perm-1",
		CreateDir:      true,
		InitGit:        false,
	}, nil)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "permission denied") {
		t.Fatalf("expected permission denied error, got %v", err)
	}

	// 2. Missing git in PATH fails BEFORE creating directories.
	base := t.TempDir()
	noGitTarget := filepath.Join(base, "no-git-parent", "app")
	t.Run("missing-git", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, err := store.Create(context.Background(), CreateOptions{
			Name:           "NoGit",
			Workspace:      noGitTarget,
			IdempotencyKey: "nogit-1",
			CreateDir:      true,
			InitGit:        true,
		}, nil)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "git") {
			t.Fatalf("expected git error, got %v", err)
		}
		if _, statErr := os.Lstat(filepath.Join(base, "no-git-parent")); !os.IsNotExist(statErr) {
			t.Fatalf("directory should not have been created when git is missing")
		}
	})

	// 3. Failing git init after multi-level creation rolls back ONLY newly created dirs.
	t.Run("git-init-failure-rollback", func(t *testing.T) {
		fakeBin := t.TempDir()
		fakeGit := filepath.Join(fakeBin, "git")
		script := "#!/bin/sh\nmkdir -p .git\nexit 1\n"
		if err := os.WriteFile(fakeGit, []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", fakeBin+":/usr/bin:/bin")
		preExisting := filepath.Join(base, "preexisting")
		if err := os.MkdirAll(preExisting, 0755); err != nil {
			t.Fatal(err)
		}
		nested := filepath.Join(preExisting, "new-a", "new-b")
		_, err := store.Create(context.Background(), CreateOptions{
			Name:           "FailGit",
			Workspace:      nested,
			IdempotencyKey: "failgit-1",
			CreateDir:      true,
			InitGit:        true,
		}, nil)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "git init") {
			t.Fatalf("expected git init error, got %v", err)
		}
		if _, statErr := os.Lstat(filepath.Join(preExisting, "new-a")); !os.IsNotExist(statErr) {
			t.Fatalf("expected newly created chain new-a/new-b to be rolled back, statErr=%v", statErr)
		}
		if info, statErr := os.Stat(preExisting); statErr != nil || !info.IsDir() {
			t.Fatalf("pre-existing ancestor must remain intact: err=%v", statErr)
		}
		if len(store.Projects()) != 0 {
			t.Fatalf("failed create must not persist project")
		}
	})
}

func TestStoreCreateValidationAndSecurity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(home, "existing")
	if err := os.MkdirAll(existing, 0755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		opts CreateOptions
	}{
		{"blank name", CreateOptions{Name: "  ", Workspace: filepath.Join(home, "a"), IdempotencyKey: "k", CreateDir: true}},
		{"control name", CreateOptions{Name: "a\nb", Workspace: filepath.Join(home, "a"), IdempotencyKey: "k", CreateDir: true}},
		{"relative workspace", CreateOptions{Name: "a", Workspace: "rel/dir", IdempotencyKey: "k", CreateDir: true}},
		{"traversal", CreateOptions{Name: "a", Workspace: home + "/sub/../evil", IdempotencyKey: "k", CreateDir: true}},
		{"tilde traversal", CreateOptions{Name: "a", Workspace: "~/sub/../evil", IdempotencyKey: "k", CreateDir: true}},
		{"tilde other user", CreateOptions{Name: "a", Workspace: "~root/evil", IdempotencyKey: "k", CreateDir: true}},
		{"root dir", CreateOptions{Name: "a", Workspace: "/", IdempotencyKey: "k", CreateDir: false}},
		{"home create_dir", CreateOptions{Name: "a", Workspace: home, IdempotencyKey: "k", CreateDir: true}},
		{"home init_git", CreateOptions{Name: "a", Workspace: home, IdempotencyKey: "k", CreateDir: false, InitGit: true}},
		{"standalone modex", CreateOptions{Name: "a", Workspace: filepath.Join(home, "Documents", "Modex"), IdempotencyKey: "k", CreateDir: true}},
		{"standalone codex", CreateOptions{Name: "a", Workspace: filepath.Join(home, "Documents", "Codex"), IdempotencyKey: "k", CreateDir: true}},
		{"existing target when create_dir", CreateOptions{Name: "a", Workspace: existing, IdempotencyKey: "k", CreateDir: true}},
		{"missing target when existing mode", CreateOptions{Name: "a", Workspace: filepath.Join(home, "missing"), IdempotencyKey: "k", CreateDir: false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := store.Create(context.Background(), tc.opts, nil); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// Valid ~/... shorthand expands against HOME.
	res, err := store.Create(context.Background(), CreateOptions{
		Name:           "Tilde Demo",
		Workspace:      "~/labs/tilde-demo",
		IdempotencyKey: "tilde-1",
		CreateDir:      true,
		InitGit:        false,
	}, nil)
	if err != nil {
		t.Fatalf("expected ~/... to succeed, got %v", err)
	}
	wantRoot, _ := hoststate.CanonicalPath(filepath.Join(home, "labs", "tilde-demo"))
	if res.Project.Root != wantRoot {
		t.Fatalf("root=%q want %q", res.Project.Root, wantRoot)
	}
}

func TestStoreIdempotencyAndConflict(t *testing.T) {
	stateDir := makePrivateStateDir(t)
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "idem-app")
	opts := CreateOptions{
		Name:           "Idem App",
		Workspace:      target,
		IdempotencyKey: "uuid-123",
		CreateDir:      true,
		InitGit:        true,
	}
	first, err := store.Create(context.Background(), opts, nil)
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	// Exact retry succeeds idempotently instead of failing "folder already exists".
	second, err := store.Create(context.Background(), opts, nil)
	if err != nil {
		t.Fatalf("idempotent retry failed: %v", err)
	}
	if second.Project.ID != first.Project.ID || !second.IsGitRepo {
		t.Fatalf("idempotent retry returned different project: %+v vs %+v", second, first)
	}
	// Conflict with different params must fail.
	conflict := opts
	conflict.Name = "Different Name"
	if _, err := store.Create(context.Background(), conflict, nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "idempotency") {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}
	// Delete project, then retry same key -> must reject cleanly.
	if _, ok, err := store.Delete(first.Project.ID); err != nil || !ok {
		t.Fatalf("Delete: ok=%v err=%v", ok, err)
	}
	if _, err := store.Create(context.Background(), opts, nil); err == nil {
		t.Fatalf("expected deleted idempotency key error")
	}
}

func TestStoreDuplicateVisibleAndUnhideReadd(t *testing.T) {
	stateDir := makePrivateStateDir(t)
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	canon, _ := hoststate.CanonicalPath(dir)

	// External visible project blocks duplicate creation.
	_, err = store.Create(context.Background(), CreateOptions{
		Name:           "Repo",
		Workspace:      dir,
		IdempotencyKey: "dup-ext",
		CreateDir:      false,
	}, func(root string) bool { return root == canon })
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "already exists") {
		t.Fatalf("expected duplicate visible project error, got %v", err)
	}

	// Create succeeds when not externally visible.
	created, err := store.Create(context.Background(), CreateOptions{
		Name:           "Repo",
		Workspace:      dir,
		IdempotencyKey: "add-1",
		CreateDir:      false,
	}, func(string) bool { return false })
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Delete removes from store AND unconditionally hides root, NEVER touches disk!
	deleted, ok, err := store.Delete(created.Project.ID)
	if err != nil || !ok || deleted.Root != canon {
		t.Fatalf("Delete: ok=%v deleted=%+v err=%v", ok, deleted, err)
	}
	if !store.IsHidden(canon) {
		t.Fatalf("expected canon root to be unconditionally hidden after Delete")
	}
	if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
		t.Fatalf("Delete must never delete workspace on disk")
	}

	// Re-adding clears hidden_roots and creates a fresh proj_*.
	readded, err := store.Create(context.Background(), CreateOptions{
		Name:           "Repo Readded",
		Workspace:      dir,
		IdempotencyKey: "add-2",
		CreateDir:      false,
	}, func(string) bool { return false })
	if err != nil {
		t.Fatalf("Re-add Create: %v", err)
	}
	if store.IsHidden(canon) {
		t.Fatalf("expected hidden_roots to be cleared on re-add")
	}
	if readded.Project.ID == created.Project.ID {
		t.Fatalf("expected new project ID on re-add")
	}
}

func TestStoreConcurrentAccess(t *testing.T) {
	stateDir := makePrivateStateDir(t)
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, createErr := store.Create(context.Background(), CreateOptions{
				Name:           fmt.Sprintf("App %d", idx),
				Workspace:      filepath.Join(base, fmt.Sprintf("app-%d", idx)),
				IdempotencyKey: fmt.Sprintf("key-%d", idx),
				CreateDir:      true,
				InitGit:        false,
			}, nil)
			if createErr != nil {
				t.Errorf("concurrent create %d: %v", idx, createErr)
			}
			_ = store.Projects()
		}(i)
	}
	wg.Wait()
	if got := len(store.Projects()); got != 8 {
		t.Fatalf("expected 8 projects, got %d", got)
	}
}
