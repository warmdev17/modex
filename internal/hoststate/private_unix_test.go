//go:build !windows

package hoststate

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestValidatePrivateDir(t *testing.T) {
	root := t.TempDir()

	privDir := filepath.Join(root, "priv")
	if err := os.Mkdir(privDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(privDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePrivateDir(privDir, "test state dir"); err != nil {
		t.Fatalf("expected 0700 dir to pass, got %v", err)
	}

	pubDir := filepath.Join(root, "pub")
	if err := os.Mkdir(pubDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pubDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePrivateDir(pubDir, "accounts directory"); err == nil || !strings.Contains(err.Error(), "accounts directory must be private (0700)") {
		t.Fatalf("expected 0755 dir to fail with label, got %v", err)
	}

	regFile := filepath.Join(root, "file")
	if err := os.WriteFile(regFile, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(regFile, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePrivateDir(regFile, "checkpoint directory"); err == nil || !strings.Contains(err.Error(), "checkpoint directory must be private (0700)") {
		t.Fatalf("expected regular file to fail ValidatePrivateDir, got %v", err)
	}

	if err := ValidatePrivateDir(filepath.Join(root, "missing"), "test state dir"); !os.IsNotExist(err) {
		t.Fatalf("expected not-exist error for missing dir, got %v", err)
	}

	linkDir := filepath.Join(root, "link")
	if err := os.Symlink(privDir, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := ValidatePrivateDir(linkDir, "conversation state directory"); err == nil || !strings.Contains(err.Error(), "conversation state directory must be private (0700)") {
		t.Fatalf("expected symlink dir to fail with label, got %v", err)
	}
}

func TestOpenPrivateFile(t *testing.T) {
	root := t.TempDir()

	privFile := filepath.Join(root, "priv.json")
	if err := os.WriteFile(privFile, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(privFile, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenPrivateFile(privFile, "checkpoint file")
	if err != nil {
		t.Fatalf("expected 0600 file to open, got %v", err)
	}
	data, readErr := io.ReadAll(f)
	_ = f.Close()
	if readErr != nil || string(data) != "ok" {
		t.Fatalf("unexpected file read: data=%q err=%v", data, readErr)
	}

	pubFile := filepath.Join(root, "pub.json")
	if err := os.WriteFile(pubFile, []byte("no"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pubFile, 0644); err != nil {
		t.Fatal(err)
	}
	if f, err := OpenPrivateFile(pubFile, "accounts state file"); err == nil || !strings.Contains(err.Error(), "accounts state file must be a private (0600)") {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("expected 0644 file to fail with label, got %v", err)
	}

	if f, err := OpenPrivateFile(filepath.Join(root, "missing.json"), "checkpoint file"); !os.IsNotExist(err) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("expected not-exist error for missing file, got %v", err)
	}

	fifoPath := filepath.Join(root, "fifo")
	if err := syscall.Mkfifo(fifoPath, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(fifoPath, 0600); err != nil {
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	go func() {
		ff, ferr := OpenPrivateFile(fifoPath, "fifo state file")
		if ff != nil {
			_ = ff.Close()
		}
		errCh <- ferr
	}()
	select {
	case err := <-errCh:
		if err == nil || !strings.Contains(err.Error(), "fifo state file must be a private (0600)") {
			t.Fatalf("expected FIFO to fail non-regular check with label, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("OpenPrivateFile blocked on FIFO")
	}

	linkFile := filepath.Join(root, "link.json")
	if err := os.Symlink(privFile, linkFile); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if f, err := OpenPrivateFile(linkFile, "accounts state file"); err == nil {
		_ = f.Close()
		t.Fatal("expected symlink file to fail OpenPrivateFile")
	}
}

func TestWritePrivateFileIfAbsent(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "priv")
	if err := EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(dir, "secret.json")
	if err := WritePrivateFileIfAbsent(target, []byte("first")); err != nil {
		t.Fatalf("first WritePrivateFileIfAbsent failed: %v", err)
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("perm=%#o want 0600", info.Mode().Perm())
	}

	if err := WritePrivateFileIfAbsent(target, []byte("second")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrite err=%v want os.ErrExist", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "first" {
		t.Fatalf("got=%q err=%v want first", got, err)
	}

	linkTarget := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, linkTarget); err == nil {
		if err := WritePrivateFileIfAbsent(linkTarget, []byte("x")); !errors.Is(err, os.ErrExist) {
			t.Fatalf("symlink target err=%v want os.ErrExist", err)
		}
	}

	missingParentFile := filepath.Join(dir, "missing", "secret.json")
	if err := WritePrivateFileIfAbsent(missingParentFile, []byte("x")); !os.IsNotExist(err) || errors.Is(err, os.ErrExist) {
		t.Fatalf("missing parent err=%v want IsNotExist (not ErrExist)", err)
	}

	regParent := filepath.Join(dir, "notadir")
	if err := os.WriteFile(regParent, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivateFileIfAbsent(filepath.Join(regParent, "child"), []byte("x")); !errors.Is(err, syscall.ENOTDIR) || errors.Is(err, os.ErrExist) {
		t.Fatalf("file-as-parent err=%v want ENOTDIR (not ErrExist)", err)
	}
}
