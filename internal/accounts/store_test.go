package accounts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestStoreLifecycleSecurityAndReload(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	store, err := Open(stateDir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	if store.ActiveAccountID("codex") != DefaultAccountID {
		t.Fatalf("expected default active codex account, got %q", store.ActiveAccountID("codex"))
	}

	rec1, err := store.CreateProfile("codex", "Work Plus!")
	if err != nil {
		t.Fatalf("CreateProfile failed: %v", err)
	}
	if rec1.ID != "work-plus" || rec1.Label != "Work Plus!" {
		t.Fatalf("unexpected profile record: %+v", rec1)
	}
	rec2, err := store.CreateProfile("codex", "Work Plus!")
	if err != nil {
		t.Fatalf("duplicate label CreateProfile failed: %v", err)
	}
	if rec2.ID != "work-plus-2" {
		t.Fatalf("expected disambiguated ID work-plus-2, got %+v", rec2)
	}

	dir1, err := store.ProfileDir("codex", rec1.ID)
	if err != nil || !strings.HasSuffix(dir1, filepath.Join("accounts", "codex", rec1.ID)) {
		t.Fatalf("unexpected ProfileDir: %q err=%v", dir1, err)
	}
	if err := hoststate.ValidatePrivateDir(dir1, "profile dir"); err != nil {
		t.Fatalf("profile dir ACL validation failed: %v", err)
	}
	if err := hoststate.Validate(filepath.Join(stateDir, accountsDirName, accountsFileName), false); err != nil {
		t.Fatalf("accounts.json ACL validation failed: %v", err)
	}

	// Refuse invalid IDs, unsupported runtimes, deleting default or deleting active profile.
	if _, err := store.ProfileDir("codex", "../escape"); err == nil {
		t.Fatal("accepted traversal profile ID")
	}
	if _, err := store.CreateProfile("antigravity", "Second"); err == nil {
		t.Fatal("accepted unsupported runtime for isolated profiles")
	}
	if err := store.SetActive("codex", rec1.ID); err != nil {
		t.Fatalf("SetActive failed: %v", err)
	}
	if err := store.DeleteProfile("codex", rec1.ID); err == nil {
		t.Fatal("allowed deleting active profile")
	}
	if err := store.DeleteProfile("codex", DefaultAccountID); err == nil {
		t.Fatal("allowed deleting default profile")
	}

	// Reload cleanly from disk.
	reloaded, err := Open(stateDir)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.ActiveAccountID("codex") != rec1.ID || len(reloaded.ListProfiles("codex")) != 2 {
		t.Fatalf("reloaded state mismatch: active=%q len=%d", reloaded.ActiveAccountID("codex"), len(reloaded.ListProfiles("codex")))
	}

	// Deleting inactive rec2 removes both metadata and its folder.
	dir2, err := reloaded.ProfileDir("codex", rec2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := reloaded.DeleteProfile("codex", rec2.ID); err != nil {
		t.Fatalf("DeleteProfile(rec2) failed: %v", err)
	}
	if _, err := os.Stat(dir2); !os.IsNotExist(err) {
		t.Fatalf("expected removed dir2, got err=%v", err)
	}
}
