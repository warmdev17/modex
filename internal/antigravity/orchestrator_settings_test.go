package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestWriteOrchestratorConfigPreservesKeysAndRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	initial := "{\n  \"agentMode\": \"accept-edits\",\n  \"toolPermission\": \"always-proceed\",\n  \"orchestrator\": {\"planner\": \"Gemini 4 Carbon (High)\", \"customKey\": true}\n}\n"
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeOrchestratorConfigFile(path, orchestratorPlannerOption, "Gemini 4 Neon (XHigh)"); err != nil {
		t.Fatalf("write planner: %v", err)
	}
	if err := writeOrchestratorConfigFile(path, orchestratorExecutorOption, "Claude Sonnet 5.5 (High)"); err != nil {
		t.Fatalf("write executor: %v", err)
	}
	cfg := readOrchestratorConfigFile(path)
	if cfg.Planner != "Gemini 4 Neon (XHigh)" || cfg.Executor != "Claude Sonnet 5.5 (High)" {
		t.Fatalf("unexpected orchestrator config: %+v", cfg)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	if root["agentMode"] != "accept-edits" || root["toolPermission"] != "always-proceed" {
		t.Fatalf("lost unrelated keys: %s", raw)
	}
	if orch, _ := root["orchestrator"].(map[string]any); orch["customKey"] != true {
		t.Fatalf("lost nested orchestrator key: %s", raw)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 settings mode, got %v err=%v", info.Mode().Perm(), err)
	}
	sym := filepath.Join(dir, "sym-settings.json")
	if err := os.Symlink(path, sym); err == nil {
		if err := writeOrchestratorConfigFile(sym, orchestratorPlannerOption, "Gemini 4 Neon (High)"); err == nil {
			t.Fatal("expected symlink write to be refused")
		}
	}
}

func TestOrchestratorRoleOptionsExposeEligibleChoicesAndRecycleIdleClient(t *testing.T) {
	ws := canonicalTestDir(t)
	state := t.TempDir()
	bin := filepath.Join(t.TempDir(), "fake-agy")
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	counterPath := filepath.Join(t.TempDir(), "acp-starts")
	closeLog := filepath.Join(t.TempDir(), "closes")

	script := `#!/bin/sh
if [ "$1" = "models" ]; then
  printf 'gemini-4-neon-high\tGemini 4 Neon (High)\ngemini-4-neon-xhigh\tGemini 4 Neon (XHigh)\ngemini-4-hydrogen-high\tGemini 4 Hydrogen (High)\ngemini-4-hydrogen-low\tGemini 4 Hydrogen (Low)\ngemini-pro-orchestrator-neon\tOrchestrator (Neon)\nclaude-opus-5-5-high\tClaude Opus 5.5 (High)\nclaude-sonnet-5-5-medium\tClaude Sonnet 5.5 (Medium)\n'
  exit 0
fi
echo x >> ` + counterPath + `
exec python3 -u -c '
import json, os, sys
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        resp = {"protocolVersion": 1, "agentInfo": {"name": "Antigravity ACP Server", "version": "1.5.30"}, "agentCapabilities": {"loadSession": True, "promptCapabilities": {"image": True, "audio": True, "embeddedContext": True}, "sessionCapabilities": {"list": {}, "resume": {}, "fork": {}, "close": {}}}}
    elif m == "session/new":
        resp = {"sessionId": "orch-sess-1", "configOptions": [{"id": "model", "type": "select", "name": "Model", "currentValue": "gemini-pro-orchestrator-neon", "options": [{"value": "gemini-pro-orchestrator-neon", "name": "Orchestrator (Neon)"}]}, {"id": "mode", "type": "select", "name": "Mode", "currentValue": "default", "options": [{"value": "default", "name": "Default"}]}]}
    elif m == "session/list":
        resp = {"sessions": [{"sessionId": "orch-sess-1", "cwd": "` + ws + `", "title": "Orch"}]}
    elif m == "session/load":
        resp = {"configOptions": [{"id": "model", "type": "select", "name": "Model", "currentValue": "gemini-pro-orchestrator-neon", "options": [{"value": "gemini-pro-orchestrator-neon", "name": "Orchestrator (Neon)"}]}, {"id": "mode", "type": "select", "name": "Mode", "currentValue": "default", "options": [{"value": "default", "name": "Default"}]}]}
    elif m == "session/close":
        with open("` + closeLog + `", "a") as f:
            f.write(req["params"]["sessionId"] + "\n")
        resp = {}
    else:
        resp = {}
    print(json.dumps({"jsonrpc": "2.0", "id": rid, "result": resp}), flush=True)
'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, ws, state)
	r.settingsPath = settingsPath
	defer r.Close()

	startRes, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if !handled || err != nil {
		t.Fatalf("start failed: handled=%v err=%v", handled, err)
	}
	id := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	optRes, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `}`),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("options failed: handled=%v err=%v", handled, err)
	}
	optBytes, _ := json.Marshal(optRes)
	if !strings.Contains(string(optBytes), `"id":"orchestrator_planner"`) || !strings.Contains(string(optBytes), `"id":"orchestrator_executor"`) {
		t.Fatalf("expected orchestrator role options, got: %s", optBytes)
	}
	if !strings.Contains(string(optBytes), `"currentValue":"Gemini 4 Neon (High)"`) || !strings.Contains(string(optBytes), `"currentValue":"Gemini 4 Hydrogen (High)"`) {
		t.Fatalf("unexpected default planner/executor choices: %s", optBytes)
	}

	// Changing orchestrator_planner writes settings.json, closes session, and recycles idle ACP client.
	setRes, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"orchestrator_planner","value":"Claude Opus 5.5 (High)"}`),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("set planner failed: handled=%v err=%v", handled, err)
	}
	setBytes, _ := json.Marshal(setRes)
	if !strings.Contains(string(setBytes), `"currentValue":"Claude Opus 5.5 (High)"`) {
		t.Fatalf("updated planner not reflected in snapshot: %s", setBytes)
	}
	cfg := readOrchestratorConfigFile(settingsPath)
	if cfg.Planner != "Claude Opus 5.5 (High)" {
		t.Fatalf("settings.json planner mismatch: %+v", cfg)
	}
	startsRaw, _ := os.ReadFile(counterPath)
	if strings.Count(string(startsRaw), "x") != 2 {
		t.Fatalf("expected idle ACP client recycle (2 starts), got %q", string(startsRaw))
	}
	closesRaw, _ := os.ReadFile(closeLog)
	if strings.TrimSpace(string(closesRaw)) != "orch-sess-1" {
		t.Fatalf("expected session/close on old client, got %q", string(closesRaw))
	}

	// Setting an ineligible or unknown choice fails cleanly; busy turn blocks role updates.
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"orchestrator_executor","value":"Invalid Model"}`),
	}, nil); err == nil {
		t.Fatal("expected unknown executor value to be rejected")
	}
	r.mu.Lock()
	r.chats[id].active = "busy-turn"
	r.mu.Unlock()
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"orchestrator_executor","value":"Claude Sonnet 5.5 (Medium)"}`),
	}, nil); err == nil || !strings.Contains(err.Error(), "unavailable for changing options") {
		t.Fatalf("expected busy role update to fail, got %v", err)
	}

	// Sibling busy chat defers client recycle via staleClients until workspace becomes idle.
	r.mu.Lock()
	r.chats[id].active = ""
	sibling := &chat{record: record{ID: "agy-sib", Workspace: ws, Native: "orch-sib"}, active: "sibling-turn"}
	r.chats[sibling.ID] = sibling
	r.mu.Unlock()
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"orchestrator_executor","value":"Claude Sonnet 5.5 (Medium)"}`),
	}, nil); err != nil {
		t.Fatalf("expected role update with busy sibling to succeed & mark stale, got %v", err)
	}
	startsAfterDeferred, _ := os.ReadFile(counterPath)
	if strings.Count(string(startsAfterDeferred), "x") != 2 {
		t.Fatalf("expected no immediate recycle while sibling busy, got %q", string(startsAfterDeferred))
	}
	r.mu.Lock()
	sibling.active = ""
	r.mu.Unlock()
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `}`),
	}, nil); err != nil {
		t.Fatalf("options after sibling idle failed: %v", err)
	}
	startsAfterIdle, _ := os.ReadFile(counterPath)
	if strings.Count(string(startsAfterIdle), "x") != 3 {
		t.Fatalf("expected deferred recycle once workspace became idle (3 starts), got %q", string(startsAfterIdle))
	}
}
