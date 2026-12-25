package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

type fakeProvider struct {
	source    string
	mu        sync.Mutex
	items     []ExternalProject
	listErr   error
	delay     time.Duration
	deleted   []string
	deleteErr error
}

func (f *fakeProvider) Source() string { return f.source }

func (f *fakeProvider) ListProjects(ctx context.Context) ([]ExternalProject, error) {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]ExternalProject, len(f.items))
	copy(out, f.items)
	return out, nil
}

func (f *fakeProvider) DeleteProject(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deleted = append(f.deleted, id)
	return nil
}

func TestManagerPriorityDedupPaginationAndDefaultDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ws := filepath.Join(home, "Workspace")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	dirModex := filepath.Join(ws, "shared")
	dirCodex := filepath.Join(ws, "codex-only")
	dirOC := filepath.Join(ws, "oc-only")
	for _, d := range []string{dirModex, dirCodex, dirOC} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	store, err := Open(makePrivateStateDir(t))
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(context.Background(), CreateOptions{
		Name:           "Modex Wins",
		Workspace:      dirModex,
		IdempotencyKey: "k1",
		CreateDir:      false,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	codex := &fakeProvider{
		source: "codex",
		items: []ExternalProject{
			{ID: "cx-dup", Name: "Codex Dup", Source: "codex", Roots: []string{dirModex}},
			{ID: "cx-1", Name: "Codex Only", Source: "codex", Roots: []string{dirCodex}},
			{ID: "cx-standalone", Name: "Standalone", Source: "codex", Roots: []string{filepath.Join(home, "Documents", "Modex")}},
		},
	}
	oc := &fakeProvider{
		source: "opencode",
		items: []ExternalProject{
			{ID: "oc-dup-codex", Name: "OC Dup Codex", Source: "opencode", Roots: []string{dirCodex}},
			{ID: "oc-1", Name: "OC Only", Source: "opencode", Roots: []string{dirOC}},
		},
	}

	mgr := NewManager(store, codex, oc)
	page1, err := mgr.List(context.Background(), 2, "")
	if err != nil {
		t.Fatalf("List page 1: %v", err)
	}
	wantDefault, _ := hoststate.CanonicalPath(ws)
	if page1.DefaultProjectsDir != wantDefault {
		t.Fatalf("DefaultProjectsDir=%q want %q", page1.DefaultProjectsDir, wantDefault)
	}
	if len(page1.Data) != 2 || page1.NextCursor == nil {
		t.Fatalf("unexpected page1: len=%d next=%v", len(page1.Data), page1.NextCursor)
	}
	page2, err := mgr.List(context.Background(), 2, *page1.NextCursor)
	if err != nil {
		t.Fatalf("List page 2: %v", err)
	}
	if page2.NextCursor != nil {
		t.Fatalf("expected nil next_cursor on final page, got %q", *page2.NextCursor)
	}

	all := append(page1.Data, page2.Data...)
	if len(all) != 3 {
		t.Fatalf("expected 3 deduplicated projects, got %+v", all)
	}
	if all[0].ID != created.Project.ID || all[0].Source != "modex" {
		t.Fatalf("first entry should be Modex project, got %+v", all[0])
	}
	if all[1].ID != "cx-1" || all[1].Source != "codex" {
		t.Fatalf("second entry should be Codex project, got %+v", all[1])
	}
	if all[2].ID != "oc-1" || all[2].Source != "opencode" {
		t.Fatalf("third entry should be OpenCode project, got %+v", all[2])
	}
}

func TestManagerProviderFailureDoesNotBreakList(t *testing.T) {
	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "local-app")
	if _, err := store.Create(context.Background(), CreateOptions{
		Name:           "Local",
		Workspace:      dir,
		IdempotencyKey: "k1",
		CreateDir:      true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	brokenCodex := &fakeProvider{source: "codex", listErr: errors.New("codex offline")}
	brokenOC := &fakeProvider{source: "opencode", listErr: errors.New("opencode offline")}
	mgr := NewManager(store, brokenCodex, brokenOC)

	res, err := mgr.List(context.Background(), 100, "")
	if err != nil {
		t.Fatalf("List should degrade gracefully on provider error, got %v", err)
	}
	if len(res.Data) != 1 || res.Data[0].Name != "Local" {
		t.Fatalf("unexpected data: %+v", res.Data)
	}
}

func TestManagerDuplicateRejectAndCrossRestartZombiePrevention(t *testing.T) {
	stateDir := makePrivateStateDir(t)
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	dirCodex := filepath.Join(t.TempDir(), "codex-repo")
	dirModex := filepath.Join(t.TempDir(), "modex-repo")
	if err := os.MkdirAll(dirCodex, 0755); err != nil {
		t.Fatal(err)
	}

	codex := &fakeProvider{
		source: "codex",
		items:  []ExternalProject{{ID: "cx-1", Name: "Codex Repo", Source: "codex", Roots: []string{dirCodex}}},
	}
	oc := &fakeProvider{source: "opencode"} // Initially offline / empty (lazy process not started)
	mgr := NewManager(store, codex, oc)

	// 1. Existing folder already visible via Codex must be rejected (no shadowing!).
	_, err = mgr.Create(context.Background(), CreateOptions{
		Name:           "Shadow Attempt",
		Workspace:      dirCodex,
		IdempotencyKey: "dup-codex",
		CreateDir:      false,
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "already exists") {
		t.Fatalf("expected duplicate rejection for visible Codex project, got %v", err)
	}

	// 2. Create Modex project, delete while OpenCode is offline -> then OpenCode comes online with that root!
	created, err := mgr.Create(context.Background(), CreateOptions{
		Name:           "Modex Repo",
		Workspace:      dirModex,
		IdempotencyKey: "modex-1",
		CreateDir:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Delete(context.Background(), created.Project.ID); err != nil {
		t.Fatalf("Delete Modex project: %v", err)
	}
	// Simulate OpenCode starting later and surfacing dirModex from its DB.
	oc.mu.Lock()
	oc.items = []ExternalProject{{ID: "oc-zombie", Name: "Zombie", Source: "opencode", Roots: []string{dirModex}}}
	oc.mu.Unlock()

	listed, err := mgr.List(context.Background(), 100, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range listed.Data {
		if item.ID == "oc-zombie" || item.ID == created.Project.ID {
			t.Fatalf("deleted project reappeared as zombie: %+v", item)
		}
	}

	// 3. Explicitly re-adding hidden folder via Existing folder succeeds and unhides it.
	readded, err := mgr.Create(context.Background(), CreateOptions{
		Name:           "Modex Reborn",
		Workspace:      dirModex,
		IdempotencyKey: "modex-2",
		CreateDir:      false,
	})
	if err != nil {
		t.Fatalf("re-add failed: %v", err)
	}
	if readded.Project.Name != "Modex Reborn" {
		t.Fatalf("unexpected readded project: %+v", readded)
	}

	// 4. Delete Codex project calls Codex provider AND hides root; Delete OpenCode-only hides root cleanly.
	if err := mgr.Delete(context.Background(), "cx-1"); err != nil {
		t.Fatalf("Delete Codex project: %v", err)
	}
	if len(codex.deleted) != 1 || codex.deleted[0] != "cx-1" {
		t.Fatalf("expected Codex DeleteProject('cx-1'), got %+v", codex.deleted)
	}
	// Even if Codex still returned cx-1 (e.g. stale cache), hidden_roots keeps it gone.
	listedAfter, err := mgr.List(context.Background(), 100, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range listedAfter.Data {
		if item.ID == "cx-1" {
			t.Fatalf("deleted Codex project still listed")
		}
	}
}

func TestManagerValidateAndMatchWorkspace(t *testing.T) {
	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	appDir := filepath.Join(parent, "app")
	nestedDir := filepath.Join(appDir, "sub")
	if err := os.MkdirAll(nestedDir, 0755); err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(context.Background(), CreateOptions{
		Name:           "App",
		Workspace:      appDir,
		IdempotencyKey: "v1",
		CreateDir:      false,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store)

	src, root, err := mgr.ValidateWorkspace(context.Background(), created.Project.ID, appDir)
	if err != nil || src != "modex" || root != created.Project.Root {
		t.Fatalf("ValidateWorkspace mismatch: src=%q root=%q err=%v", src, root, err)
	}
	if _, _, err := mgr.ValidateWorkspace(context.Background(), created.Project.ID, parent); err == nil {
		t.Fatalf("expected mismatch error for wrong workspace")
	}
	matched, ok := mgr.MatchWorkspace(context.Background(), nestedDir)
	if !ok || matched != created.Project.ID {
		t.Fatalf("MatchWorkspace for nested dir: ok=%v id=%q want %q", ok, matched, created.Project.ID)
	}

	// Regression (#3): deleting a project must immediately strip m.ordered so subdirectory cwd
	// does NOT match the deleted project even before any List() refresh.
	extParent := filepath.Join(parent, "ext-mono")
	extSub := filepath.Join(extParent, "apps", "web")
	if err := os.MkdirAll(extSub, 0755); err != nil {
		t.Fatal(err)
	}
	extProv := &fakeProvider{
		source: "codex",
		items:  []ExternalProject{{ID: "cx-mono", Name: "Mono", Source: "codex", Roots: []string{extParent}}},
	}
	mgr2 := NewManager(store, extProv)
	if _, err := mgr2.List(context.Background(), 100, ""); err != nil {
		t.Fatal(err)
	}
	if id, ok := mgr2.MatchWorkspace(context.Background(), extSub); !ok || id != "cx-mono" {
		t.Fatalf("expected cx-mono before delete, got ok=%v id=%q", ok, id)
	}
	if err := mgr2.Delete(context.Background(), "cx-mono"); err != nil {
		t.Fatal(err)
	}
	if id, ok := mgr2.MatchWorkspace(context.Background(), extSub); ok {
		t.Fatalf("deleted project still matched subdirectory via stale m.ordered: %q", id)
	}
	if !mgr2.IsHiddenWorkspace(extSub) {
		t.Fatalf("expected subdirectory of deleted project to report hidden workspace")
	}
}

func TestManagerLookupModexAndExternal(t *testing.T) {
	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	modexDir := filepath.Join(parent, "modex-app")
	nestedExtDir := filepath.Join(modexDir, "nested-ext")
	if err := os.MkdirAll(nestedExtDir, 0755); err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(context.Background(), CreateOptions{
		Name:           "Modex App",
		Workspace:      modexDir,
		IdempotencyKey: "lk-1",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	extProv := &fakeProvider{
		source: "codex",
		items:  []ExternalProject{{ID: "cx-ext", Name: "Nested Ext", Source: "codex", Roots: []string{nestedExtDir}}},
	}
	mgr := NewManager(store, extProv)

	// Cold-start Lookup on a Modex parent MUST refresh the external overlay so
	// MatchWorkspace attributes nested external child paths to the child, not parent.
	roots, ok := mgr.Lookup(context.Background(), created.Project.ID)
	if !ok || len(roots) != 1 || roots[0] != created.Project.Root {
		t.Fatalf("Lookup modex failed: ok=%v roots=%+v", ok, roots)
	}
	if matched, ok := mgr.MatchWorkspace(context.Background(), nestedExtDir); !ok || matched != "cx-ext" {
		t.Fatalf("expected nested external child to win after cold-start Lookup, got ok=%v matched=%q", ok, matched)
	}
	extRoots, ok := mgr.Lookup(context.Background(), "cx-ext")
	if !ok || len(extRoots) != 1 {
		t.Fatalf("Lookup external failed: ok=%v roots=%+v", ok, extRoots)
	}
	if _, ok := mgr.Lookup(context.Background(), "does-not-exist"); ok {
		t.Fatalf("expected Lookup false for unknown project")
	}
}

func TestHomeProjectMatchesExactOnlyAndDoesNotSwallowChildren(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	child := filepath.Join(home, "Workspace", "practice")
	childSub := filepath.Join(child, "cmd")
	mono := filepath.Join(home, "Workspace", "modex")
	monoSub := filepath.Join(mono, "internal", "projects")
	for _, d := range []string{childSub, monoSub} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	extProv := &fakeProvider{
		source: "opencode",
		items: []ExternalProject{
			{ID: "oc-home", Name: "home", Source: "opencode", Roots: []string{home}},
			{ID: "oc-mono", Name: "modex", Source: "opencode", Roots: []string{mono}},
		},
	}
	mgr := NewManager(store, extProv)

	// Cold-start MatchWorkspace refreshes external overlay automatically.
	if id, ok := mgr.MatchWorkspace(context.Background(), home); !ok || id != "oc-home" {
		t.Fatalf("expected exact $HOME match oc-home, got ok=%v id=%q", ok, id)
	}
	if id, ok := mgr.MatchWorkspace(context.Background(), child); ok {
		t.Fatalf("expected $HOME NOT to swallow child dir %s, got %q", child, id)
	}
	if mgr.ProjectMatchesWorkspace("oc-home", child) {
		t.Fatalf("ProjectMatchesWorkspace must return false for $HOME on child dir")
	}
	if !mgr.ProjectMatchesWorkspace("oc-home", home) {
		t.Fatalf("ProjectMatchesWorkspace must return true for exact $HOME")
	}
	// Non-home monorepo project still matches nested subdirs.
	if id, ok := mgr.MatchWorkspace(context.Background(), monoSub); !ok || id != "oc-mono" {
		t.Fatalf("expected monorepo subdir match oc-mono, got ok=%v id=%q", ok, id)
	}

	// Hiding $HOME must NOT hide child projects.
	if err := mgr.Delete(context.Background(), "oc-home"); err != nil {
		t.Fatal(err)
	}
	if mgr.IsHiddenWorkspace(child) {
		t.Fatalf("hiding $HOME must not hide child dir %s", child)
	}
	if id, ok := mgr.MatchWorkspace(context.Background(), monoSub); !ok || id != "oc-mono" {
		t.Fatalf("hiding $HOME must not break monorepo child match, got ok=%v id=%q", ok, id)
	}
}
