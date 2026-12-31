package computeruse

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStdioMCPOverUnixIPC(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	fb := &fakeBackend{ready: true}
	mgr := NewManager(ManagerOptions{StateDir: dir, Backend: fb})
	defer mgr.Close()
	sockPath, err := mgr.StartIPC()
	if err != nil {
		t.Fatalf("StartIPC: %v", err)
	}
	en := true
	if _, err := mgr.UpdateConfig(context.Background(), ConfigPatch{Enabled: &en}); err != nil {
		t.Fatal(err)
	}

	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"computer_start_sandbox","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"computer_observe","arguments":{"include_screenshot":true,"include_accessibility":true}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"computer_click","arguments":{"x":500,"y":500,"button":"left","count":1}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"computer_clipboard","arguments":{"action":"set","text":"hello-sandbox"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"computer_clipboard","arguments":{"action":"get"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"computer_request_takeover","arguments":{"reason":"CAPTCHA"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"computer_click","arguments":{"x":200,"y":200}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	client := NewIPCClient(sockPath)
	if err := ServeStdioMCP(context.Background(), strings.NewReader(reqs), &out, client); err != nil {
		t.Fatalf("ServeStdioMCP: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 {
		t.Fatalf("expected 9 JSON-RPC replies (notification skipped), got %d:\n%s", len(lines), out.String())
	}

	// Verify observe returned both text and image content blocks.
	var obsResp struct {
		Result mcpToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[3]), &obsResp); err != nil {
		t.Fatalf("decode observe reply: %v", err)
	}
	if obsResp.Result.IsError || len(obsResp.Result.Content) != 2 || obsResp.Result.Content[1].Type != "image" || obsResp.Result.Content[1].MimeType != "image/jpeg" {
		t.Fatalf("unexpected observe content blocks: %+v", obsResp.Result)
	}

	// Verify clipboard round-trip.
	if !strings.Contains(lines[6], "hello-sandbox") {
		t.Fatalf("expected clipboard text in reply 7: %s", lines[6])
	}

	// Verify post-takeover agent click fails with takeover_active.
	var blockedResp struct {
		Result mcpToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[8]), &blockedResp); err != nil {
		t.Fatalf("decode blocked reply: %v", err)
	}
	if !blockedResp.Result.IsError || !strings.Contains(blockedResp.Result.Content[0].Text, "takeover_active") {
		t.Fatalf("expected takeover_active error after request_takeover, got %+v", blockedResp.Result)
	}
}

func TestShortUnixSocketPath(t *testing.T) {
	shortDir := filepath.Join(filepath.VolumeName(os.TempDir())+string(filepath.Separator)+"m", "s")
	if len(filepath.Join(shortDir, SocketFileName)) <= maxUnixSocketPathLen {
		if got := SocketPath(shortDir); got != filepath.Join(shortDir, SocketFileName) {
			t.Fatalf("expected direct short socket path, got %q", got)
		}
	}

	longDir := filepath.Join(os.TempDir(), strings.Repeat("a", 120))
	got := SocketPath(longDir)
	if len(got) > maxUnixSocketPathLen {
		t.Fatalf("expected shortened socket path <= %d bytes, got len=%d (%q)", maxUnixSocketPathLen, len(got), got)
	}
	if got != SocketPath(longDir) {
		t.Fatalf("expected deterministic shortened socket path, got %q", got)
	}
	if gotBridge := BrowserBridgeSocketPath(longDir); len(gotBridge) > maxUnixSocketPathLen {
		t.Fatalf("expected shortened bridge socket path <= %d bytes, got len=%d (%q)", maxUnixSocketPathLen, len(gotBridge), gotBridge)
	}
	if filepath.Dir(got) != filepath.Dir(BrowserBridgeSocketPath(longDir)) {
		t.Fatalf("expected IPC and bridge sockets to share private short dir")
	}
}
