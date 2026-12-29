//go:build !windows

package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/computeruse"
)

func TestRunArgsComputerMCPDispatch(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mmcp-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	mgr := computeruse.NewManager(computeruse.ManagerOptions{StateDir: dir})
	defer mgr.Close()
	sockPath, err := mgr.StartIPC()
	if err != nil {
		t.Fatalf("StartIPC: %v", err)
	}

	origStdin := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = origStdin
		_ = r.Close()
	})
	go func() {
		_, _ = w.WriteString(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n")
		_, _ = w.WriteString(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"computer_status","arguments":{}}}` + "\n")
		_ = w.Close()
	}()

	var out bytes.Buffer
	deps := defaultWrapperDeps()
	deps.stdout = &out
	if err := runArgs(context.Background(), []string{"__computer-mcp", "--socket", sockPath}, deps); err != nil {
		t.Fatalf("runArgs(__computer-mcp): %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "modex-computer-use") || !strings.Contains(got, `\"enabled\": false`) {
		t.Fatalf("unexpected MCP output:\n%s", got)
	}
}
