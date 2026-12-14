//go:build windows

package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestCLITerminalWidthNonTerminalWindows(t *testing.T) {
	var buf bytes.Buffer
	if w := cliTerminalWidth(&buf); w != 0 {
		t.Fatalf("expected 0 width for buffer, got %d", w)
	}
	f, err := os.CreateTemp(t.TempDir(), "non-tty-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if w := cliTerminalWidth(f); w != 0 {
		t.Fatalf("expected 0 width for regular file, got %d", w)
	}
}

func TestCodexSupportsUnixRemoteWindows(t *testing.T) {
	root := t.TempDir()
	privDir := filepath.Join(root, "priv")
	if err := hoststate.EnsurePrivateDir(privDir); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(privDir, "native.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen AF_UNIX on Windows: %v", err)
	}
	defer ln.Close()

	if err := hoststate.Validate(privDir, true); err != nil {
		t.Fatalf("Validate(%s): %v", privDir, err)
	}
	if err := hoststate.ValidateUnixSocket(socket); err != nil {
		t.Fatalf("ValidateUnixSocket(%s): %v", socket, err)
	}

	// Empty socket must fail.
	if codexSupportsUnixRemote(context.Background(), "codex", "") {
		t.Fatal("expected empty socket to fail")
	}

	// Regular file must fail ValidateUnixSocket.
	regular := filepath.Join(privDir, "not-a-socket")
	if err := hoststate.WritePrivateFileAtomic(regular, []byte("nope")); err != nil {
		t.Fatal(err)
	}
	if codexSupportsUnixRemote(context.Background(), "codex", regular) {
		t.Fatal("expected regular file to be rejected as native socket")
	}

	origProbe := probeWindowsCodexHelp
	defer func() { probeWindowsCodexHelp = origProbe }()

	// Missing --remote / unix:// in help text must fail.
	probeWindowsCodexHelp = func(context.Context, string) ([]byte, error) {
		return []byte("Usage: codex [OPTIONS]"), nil
	}
	if codexSupportsUnixRemote(context.Background(), "codex", socket) {
		t.Fatal("expected Codex without --remote unix:// help flag to return false")
	}

	// Both --remote and unix:// present must succeed.
	probeWindowsCodexHelp = func(context.Context, string) ([]byte, error) {
		return []byte("  --remote <ADDR>  Attach to unix:// or ws://"), nil
	}
	if !codexSupportsUnixRemote(context.Background(), "codex", socket) {
		t.Fatal("expected valid AF_UNIX socket + --remote unix:// support to return true")
	}

	// Env overrides take precedence cleanly.
	t.Setenv("MODEX_WINDOWS_CODEX_REMOTE", "0")
	if codexSupportsUnixRemote(context.Background(), "codex", socket) {
		t.Fatal("expected MODEX_WINDOWS_CODEX_REMOTE=0 to disable native remote")
	}
	probeWindowsCodexHelp = func(context.Context, string) ([]byte, error) {
		return []byte("Usage: codex [OPTIONS]"), nil
	}
	t.Setenv("MODEX_WINDOWS_CODEX_REMOTE", "1")
	if !codexSupportsUnixRemote(context.Background(), "codex", socket) {
		t.Fatal("expected MODEX_WINDOWS_CODEX_REMOTE=1 with valid socket to return true")
	}
}

func TestSharedCLIWindowsGuards(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(state); err != nil {
		t.Fatal(err)
	}
	if err := writeEndpoint(state, supervisorEndpoint{Address: "127.0.0.1:1234", Token: "fixture", Instance: "fixture"}); err != nil {
		t.Fatal(err)
	}

	// Empty NativeSocket + no CLIRelay -> predates shared CLI error.
	err := runSharedCLI(state, "missing-codex", "", "01a1b731-2a1a-79e0-80fa-c6f24b2bd3b6", state, false)
	if err == nil || !strings.Contains(err.Error(), "predates shared CLI") {
		t.Fatalf("expected predates shared CLI error, got %v", err)
	}

	// Valid AF_UNIX socket + no CLIRelay + Codex lacks unix:// support -> explicit relay upgrade message.
	socket := filepath.Join(state, "native.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen AF_UNIX: %v", err)
	}
	defer ln.Close()
	_ = os.Remove(filepath.Join(state, "endpoint.json"))
	if err := writeEndpoint(state, supervisorEndpoint{Address: "127.0.0.1:1234", Token: "fixture", Instance: "fixture", NativeSocket: socket}); err != nil {
		t.Fatal(err)
	}
	origProbe := probeWindowsCodexHelp
	probeWindowsCodexHelp = func(context.Context, string) ([]byte, error) {
		return []byte("Usage: codex"), nil
	}
	defer func() { probeWindowsCodexHelp = origProbe }()

	err = runSharedCLI(state, "codex", "", "01a1b731-2a1a-79e0-80fa-c6f24b2bd3b6", state, false)
	if err == nil || !strings.Contains(err.Error(), "native Codex --remote unix:// is unavailable") {
		t.Fatalf("expected unavailable native Codex remote error when CLIRelay is false, got %v", err)
	}

	// --native rejects non-TTY cleanly.
	err = runSharedCLI(state, "codex", "", "cc:11111111-2222-4333-8444-555555555555", state, true)
	if err == nil || !strings.Contains(err.Error(), "--native requires an interactive terminal") {
		t.Fatalf("expected --native non-TTY rejection, got %v", err)
	}
}
