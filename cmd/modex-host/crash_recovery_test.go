package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestReadEngineEndpointDetectsCorruptFilesAndPreservesSymlinkFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
	}{
		{"empty-file", ""},
		{"truncated-json", `{"address":"127.0.0.1:1234","to`},
		{"missing-fields", `{"address":"127.0.0.1:1234"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			engDir := engineDir(dir)
			if err := hoststate.EnsurePrivateDir(engDir); err != nil {
				t.Fatal(err)
			}
			epPath := engineEndpointPath(dir)
			if err := os.WriteFile(epPath, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := readEngineEndpointWaitable(dir)
			if !errors.Is(err, errInvalidEngineEndpoint) {
				t.Fatalf("expected errInvalidEngineEndpoint for %s, got %v", tc.name, err)
			}
			// Simulate unlocked recovery path in ensureEngine.
			release, lockErr := hoststate.Acquire(engDir)
			if lockErr != nil {
				t.Fatalf("expected free engine lock: %v", lockErr)
			}
			if checkPrivatePath(epPath, false) != nil {
				release()
				t.Fatal("expected regular private endpoint file")
			}
			if err := os.Remove(epPath); err != nil {
				release()
				t.Fatal(err)
			}
			release()
			if _, err := os.Lstat(epPath); !os.IsNotExist(err) {
				t.Fatalf("expected corrupt engine.json removed, stat err=%v", err)
			}
		})
	}

	t.Run("symlink-fails-closed", func(t *testing.T) {
		dir := t.TempDir()
		engDir := engineDir(dir)
		if err := hoststate.EnsurePrivateDir(engDir); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "target.json")
		if err := os.WriteFile(target, []byte("not-json"), 0o600); err != nil {
			t.Fatal(err)
		}
		epPath := engineEndpointPath(dir)
		if err := os.Symlink(target, epPath); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		_, err := readEngineEndpointWaitable(dir)
		if err == nil || errors.Is(err, errInvalidEngineEndpoint) {
			t.Fatalf("expected non-sentinel security error for symlink, got %v", err)
		}
		if _, statErr := os.Lstat(epPath); statErr != nil {
			t.Fatalf("expected symlink NOT removed, stat err=%v", statErr)
		}
	})
}
