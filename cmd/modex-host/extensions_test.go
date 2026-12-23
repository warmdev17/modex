package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/extensions"
)

func TestExtensionsDecodeDrainAndHandlers(t *testing.T) {
	for _, raw := range []string{
		`{"id":1,"method":"extensions/list","params":{}}`,
		`{"id":2,"method":"extensions/mcp/toggle","params":{"id":"codex:user:gitnexus","enabled":false}}`,
		`{"id":3,"method":"extensions/skill/toggle","params":{"id":"shared:demo","enabled":true}}`,
	} {
		if _, err := bridge.DecodeCommand([]byte(raw)); err != nil {
			t.Fatalf("DecodeCommand(%s): %v", raw, err)
		}
	}

	// Drain admission: list is allowed while draining; toggles are blocked with host_draining.
	dc := newDrainController(15*time.Millisecond, func() (int, []string) { return 0, nil }, nil)
	defer dc.Close()
	dc.SetDraining(true)
	if rel, err := dc.Admit("extensions/list", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("expected extensions/list admitted while draining: %v", err)
	} else {
		rel()
	}
	for _, m := range []string{"extensions/mcp/toggle", "extensions/skill/toggle"} {
		if _, err := dc.Admit(m, json.RawMessage(`{"id":"x","enabled":false}`)); err == nil || !strings.Contains(err.Error(), "host_draining") {
			t.Fatalf("expected %s blocked while draining, got %v", m, err)
		}
	}

	home := t.TempDir()
	ws := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("[mcp_servers.gitnexus]\ncommand = \"/usr/bin/gitnexus\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(home, ".agents", "skills", "demo")
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: Demo\ndescription: Test skill\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}

	deps := extensionsDeps{HomeDir: home}
	// Reject unknown fields and relative workspaces.
	if _, err := handleExtensionsCommand(ws, bridge.Command{Method: "extensions/list", Params: json.RawMessage(`{"bogus":1}`)}, deps); err == nil {
		t.Fatal("expected unknown field rejected")
	}
	if _, err := handleExtensionsCommand("", bridge.Command{Method: "extensions/list", Params: json.RawMessage(`{"workspace":"relative/path"}`)}, deps); err == nil {
		t.Fatal("expected relative workspace rejected")
	}
	if _, err := handleExtensionsCommand(ws, bridge.Command{Method: "extensions/mcp/toggle", Params: json.RawMessage(`{"id":"codex:user:gitnexus"}`)}, deps); err == nil {
		t.Fatal("expected missing enabled rejected")
	}

	listed, err := handleExtensionsCommand(ws, bridge.Command{Method: "extensions/list", Params: json.RawMessage(`{}`)}, deps)
	if err != nil {
		t.Fatalf("extensions/list: %v", err)
	}
	snap := listed.(extensions.Snapshot)
	if len(snap.MCPServers) != 1 || len(snap.Skills) != 1 {
		t.Fatalf("expected 1 MCP and 1 skill, got %+v", snap)
	}

	mcpRes, err := handleExtensionsCommand(ws, bridge.Command{Method: "extensions/mcp/toggle", Params: json.RawMessage(`{"id":"codex:user:gitnexus","enabled":false}`)}, deps)
	if err != nil || mcpRes.(extensions.ToggleMCPResult).Item.Enabled {
		t.Fatalf("extensions/mcp/toggle failed: res=%+v err=%v", mcpRes, err)
	}
	skillRes, err := handleExtensionsCommand(ws, bridge.Command{Method: "extensions/skill/toggle", Params: json.RawMessage(`{"id":"shared:demo","enabled":false}`)}, deps)
	if err != nil || skillRes.(extensions.ToggleSkillResult).Item.Enabled {
		t.Fatalf("extensions/skill/toggle failed: res=%+v err=%v", skillRes, err)
	}
}
