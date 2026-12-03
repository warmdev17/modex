package hoststate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStandaloneDirAndWorkspaceDetection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	got, err := StandaloneDir()
	if err != nil {
		t.Fatalf("StandaloneDir: %v", err)
	}
	want := filepath.Join(home, "Documents", "Modex")
	if got != want {
		t.Fatalf("StandaloneDir=%q want %q", got, want)
	}
	legacy, err := LegacyStandaloneDir()
	if err != nil {
		t.Fatalf("LegacyStandaloneDir: %v", err)
	}
	wantLegacy := filepath.Join(home, "Documents", "Codex")
	if legacy != wantLegacy {
		t.Fatalf("LegacyStandaloneDir=%q want %q", legacy, wantLegacy)
	}

	// Works even before directories exist on disk.
	if !IsStandaloneWorkspace(want) {
		t.Fatalf("expected %q to be recognized as standalone before creation", want)
	}
	if !IsStandaloneWorkspace(wantLegacy) {
		t.Fatalf("expected legacy %q to be recognized as standalone", wantLegacy)
	}

	// Works across symlinks once created.
	if err := os.MkdirAll(want, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "modex-link")
	if err := os.Symlink(want, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if !IsStandaloneWorkspace(link) {
		t.Fatalf("expected symlink %q -> %q to be recognized as standalone", link, want)
	}

	projectDir := filepath.Join(home, "Workspace", "demo")
	if err := os.MkdirAll(projectDir, 0700); err != nil {
		t.Fatal(err)
	}
	if IsStandaloneWorkspace(projectDir) {
		t.Fatalf("real project dir %q must not be treated as standalone", projectDir)
	}
	if IsStandaloneWorkspace("") {
		t.Fatal("empty path must not be standalone")
	}
}
