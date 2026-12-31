package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/computeruse"
)

func TestNativeMessagingFramingRoundTrip(t *testing.T) {
	payload := []byte(`{"type":"hello","version":"0.1.0"}`)
	var wire bytes.Buffer
	if err := writeNativeMessage(&wire, payload); err != nil {
		t.Fatalf("writeNativeMessage: %v", err)
	}
	got, err := readNativeMessage(&wire)
	if err != nil {
		t.Fatalf("readNativeMessage: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("mismatch: got %q want %q", got, payload)
	}
}

func TestBridgeNativeMessagingDuplex(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	stdinR, stdinW := io.Pipe()
	defer stdinW.Close()
	stdoutR, stdoutW := io.Pipe()
	defer stdoutR.Close()

	req := []byte(`{"type":"tabs_snapshot","tabs":[]}`)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		defer stdoutW.Close()
		done <- bridgeNativeMessaging(ctx, stdinR, stdoutW, c1)
	}()

	go func() {
		_ = writeNativeMessage(stdinW, req)
	}()

	buf := make([]byte, 256)
	n, err := c2.Read(buf)
	if err != nil {
		t.Fatalf("peer read: %v", err)
	}
	if string(buf[:n]) != string(req)+"\n" {
		t.Fatalf("expected newline-delimited req, got %q", string(buf[:n]))
	}
	reply := []byte(`{"type":"pong"}`)
	go func() {
		_, _ = c2.Write(append(reply, '\n'))
		_ = c2.Close()
	}()

	outMsg, err := readNativeMessage(stdoutR)
	if err != nil || !bytes.Equal(outMsg, reply) {
		t.Fatalf("unexpected stdout frame: %q err=%v", outMsg, err)
	}
	_ = stdinW.Close()
	<-done
}

func TestResolveComputerUseStateDirAndWrapper(t *testing.T) {
	want := filepath.Join("/tmp", "modex-phone", "agent-chats")
	if got := resolveComputerUseStateDir(filepath.Join("/tmp", "modex-phone")); got != want {
		t.Fatalf("supervisor dir: got %q want %q", got, want)
	}
	if got := resolveComputerUseStateDir(want); got != want {
		t.Fatalf("agent-chats dir: got %q want %q", got, want)
	}

	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, ".config"))
	wrapper, sock, written, err := computeruse.InstallExtensionNativeHost(tmp, "/usr/local/bin/modex", computeruse.DefaultExtensionID, "brave")
	if err != nil || len(written) == 0 {
		t.Fatalf("InstallExtensionNativeHost: written=%v err=%v", written, err)
	}
	raw, err := os.ReadFile(wrapper)
	if err != nil {
		t.Fatalf("read wrapper: %v", err)
	}
	wantSock := computeruse.BrowserBridgeSocketPath(filepath.Join(tmp, "agent-chats"))
	if !strings.Contains(string(raw), sock) || sock != wantSock {
		t.Fatalf("wrapper %q missing expected socket path %q (want %q)", string(raw), sock, wantSock)
	}
}

func TestComputerInstallMCPCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	stateDir := filepath.Join(t.TempDir(), "modex-phone")

	var out bytes.Buffer
	deps := wrapperDeps{
		stdout: &out,
		stateDirFn: func(flagStateDir string) (string, error) {
			if flagStateDir != "" {
				return flagStateDir, nil
			}
			return stateDir, nil
		},
	}

	if err := runArgs(context.Background(), []string{"computer", "install-mcp", "--agent", "codex", "--state-dir", stateDir}, deps); err != nil {
		t.Fatalf("install-mcp codex: %v", err)
	}
	cxPath := filepath.Join(home, ".codex", "config.toml")
	raw, err := os.ReadFile(cxPath)
	if err != nil {
		t.Fatalf("read codex config: %v", err)
	}
	wantSock := computeruse.SocketPath(filepath.Join(stateDir, "agent-chats"))
	if !strings.Contains(string(raw), "[mcp_servers.modex-computer]") || !strings.Contains(string(raw), strconv.Quote(wantSock)) {
		t.Fatalf("unexpected codex config:\n%s", string(raw))
	}

	out.Reset()
	if err := runArgs(context.Background(), []string{"computer", "install-mcp", "--agent", "codex", "--uninstall", "--state-dir", stateDir}, deps); err != nil {
		t.Fatalf("uninstall codex: %v", err)
	}
	after, err := os.ReadFile(cxPath)
	if err != nil {
		t.Fatalf("read codex config after uninstall: %v", err)
	}
	if strings.Contains(string(after), "modex-computer") {
		t.Fatalf("expected modex-computer removed, got:\n%s", string(after))
	}
}
