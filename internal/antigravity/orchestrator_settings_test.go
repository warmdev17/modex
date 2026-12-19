package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/hoststate"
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
	if err := hoststate.Validate(path, false); err != nil {
		t.Fatalf("expected private settings ACL, got err=%v", err)
	}
	sym := filepath.Join(dir, "sym-settings.json")
	if err := os.Symlink(path, sym); err == nil {
		if err := writeOrchestratorConfigFile(sym, orchestratorPlannerOption, "Gemini 4 Neon (High)"); err == nil {
			t.Fatal("expected symlink write to be refused")
		}
	}
}

func TestOrchestratorRoleOptionsExposeEligibleChoicesAndRecycleIdleClient(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	ws := canonicalTestDir(t)
	state := t.TempDir()
	bin := filepath.Join(t.TempDir(), "fake-agy")
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	counterPath := filepath.Join(t.TempDir(), "acp-starts")
	modelsCounterPath := filepath.Join(t.TempDir(), "models-calls")
	closeLog := filepath.Join(t.TempDir(), "closes")
	setLog := filepath.Join(t.TempDir(), "sets")

	script := `#!/bin/sh
if [ "$1" = "models" ]; then
  echo m >> ` + modelsCounterPath + `
  printf 'gemini-4-neon-high\tGemini 4 Neon (High)\ngemini-4-neon-xhigh\tGemini 4 Neon (XHigh)\ngemini-4-carbon-high\tGemini 4 Carbon (High)\ngemini-4-hydrogen-high\tGemini 4 Hydrogen (High)\ngemini-4-hydrogen-low\tGemini 4 Hydrogen (Low)\ngemini-pro-orchestrator-neon\tOrchestrator (Neon)\ngemini-pro-orchestrator\tOrchestrator (Carbon)\ngemini-pro-orchestrator-argon\tOrchestrator (Argon)\nclaude-opus-5-5-high\tClaude Opus 5.5 (High)\nclaude-sonnet-5-5-medium\tClaude Sonnet 5.5 (Medium)\n'
  exit 0
fi
if [ "$1" != "acp" ]; then
  exit 1
fi
echo x >> ` + counterPath + `
exec python3 -u -c '
import json, os, sys
opts = [
    {"id": "model", "type": "select", "name": "Model", "currentValue": "gemini-pro-orchestrator-neon", "options": [
        {"value": "gemini-4-carbon", "name": "Gemini 4 Carbon"},
        {"value": "gemini-pro-orchestrator-neon", "name": "Orchestrator (Neon)"},
        {"value": "gemini-pro-orchestrator", "name": "Orchestrator (Carbon)"},
        {"value": "gemini-pro-orchestrator-argon", "name": "Orchestrator (Argon)"},
    ]},
    {"id": "mode", "type": "select", "name": "Mode", "currentValue": "default", "options": [{"value": "default", "name": "Default"}]},
]
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        resp = {"protocolVersion": 1, "agentInfo": {"name": "Antigravity ACP Server", "version": "1.5.30"}, "agentCapabilities": {"loadSession": True, "promptCapabilities": {"image": True, "audio": True, "embeddedContext": True}, "sessionCapabilities": {"list": {}, "resume": {}, "fork": {}, "close": {}}}}
    elif m == "session/new":
        resp = {"sessionId": "orch-sess-1", "configOptions": opts}
    elif m == "session/list":
        resp = {"sessions": [{"sessionId": "orch-sess-1", "cwd": "` + ws + `", "title": "Orch"}]}
    elif m == "session/load":
        resp = {"configOptions": opts}
    elif m == "session/set_config_option":
        if req["params"]["configId"] == "model":
            opts[0]["currentValue"] = req["params"]["value"]
            with open("` + setLog + `", "a") as f:
                f.write(req["params"]["value"] + "\n")
        resp = {"configOptions": opts}
    elif m == "session/prompt":
        resp = {"stopReason": "end_turn"}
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
	if strings.Contains(string(optBytes), "Orchestrator (Neon)") || strings.Contains(string(optBytes), "Orchestrator (Carbon)") || strings.Contains(string(optBytes), "Orchestrator (Argon)") {
		t.Fatalf("expected raw orchestrator variants collapsed into single Orchestrator option, got: %s", optBytes)
	}
	assertCanonicalOrchestratorModelSnapshot(t, optBytes)
	if !strings.Contains(string(optBytes), `"currentValue":"Gemini 4 Neon (High)"`) || !strings.Contains(string(optBytes), `"currentValue":"Gemini 4 Hydrogen (High)"`) {
		t.Fatalf("unexpected default planner/executor choices: %s", optBytes)
	}

	// Switching planner to Carbon updates settings.json AND syncs internal preset to gemini-pro-orchestrator while model wire value stays canonical.
	carbonRes, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"orchestrator_planner","value":"Gemini 4 Carbon (High)"}`),
	}, nil)
	if err != nil {
		t.Fatalf("set planner Carbon failed: %v", err)
	}
	carbonBytes, _ := json.Marshal(carbonRes)
	assertCanonicalOrchestratorModelSnapshot(t, carbonBytes)
	if !strings.Contains(string(carbonBytes), `"currentValue":"Gemini 4 Carbon (High)"`) {
		t.Fatalf("unexpected snapshot after Carbon planner switch: %s", carbonBytes)
	}
	r.mu.Lock()
	modelAfterCarbon := r.chats[id].Model
	r.mu.Unlock()
	if modelAfterCarbon != "gemini-pro-orchestrator" {
		t.Fatalf("expected internal c.Model synced to gemini-pro-orchestrator, got %q", modelAfterCarbon)
	}

	// Switching to Gemini 4 Neon syncs internal preset back to gemini-pro-orchestrator-neon cleanly.
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"orchestrator_planner","value":"Gemini 4 Neon (High)"}`),
	}, nil); err != nil {
		t.Fatalf("set planner Neon failed: %v", err)
	}
	r.mu.Lock()
	modelAfterNeon := r.chats[id].Model
	r.mu.Unlock()
	if modelAfterNeon != "gemini-pro-orchestrator-neon" {
		t.Fatalf("expected internal c.Model synced to gemini-pro-orchestrator-neon, got %q", modelAfterNeon)
	}

	// Changing orchestrator_planner to Claude Opus + executor switch + repeated threads/options
	// updates settings.json without spawning agy models or eagerly recycling the ACP client.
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
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"orchestrator_executor","value":"Gemini 4 Hydrogen (Low)"}`),
	}, nil); err != nil {
		t.Fatalf("set executor failed: %v", err)
	}
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `}`),
	}, nil); err != nil {
		t.Fatalf("repeat options failed: %v", err)
	}
	modelsRaw, _ := os.ReadFile(modelsCounterPath)
	if strings.Count(string(modelsRaw), "m") != 1 {
		t.Fatalf("expected catalog lookup cached (1 agy models call), got %q", string(modelsRaw))
	}
	startsRaw, _ := os.ReadFile(counterPath)
	if strings.Count(string(startsRaw), "x") != 1 {
		t.Fatalf("expected zero eager ACP client recycles across idle role switches (1 start), got %q", string(startsRaw))
	}
	if closesRaw, _ := os.ReadFile(closeLog); strings.TrimSpace(string(closesRaw)) != "" {
		t.Fatalf("expected 0 session/close calls before turn/start, got %q", string(closesRaw))
	}

	runTurn := func(prompt string) {
		t.Helper()
		complete := make(chan struct{})
		emit := func(method string, _ json.RawMessage) {
			if method == "turn/completed" {
				close(complete)
			}
		}
		if _, _, err := r.Handle(context.Background(), bridge.Command{
			Method: "turn/start",
			Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"text":` + quote(prompt) + `}`),
		}, emit); err != nil {
			t.Fatalf("turn/start failed: %v", err)
		}
		select {
		case <-complete:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for turn completion")
		}
	}
	runTurn("first turn coalesces stale role changes")
	startsAfterTurn1, _ := os.ReadFile(counterPath)
	if strings.Count(string(startsAfterTurn1), "x") != 2 {
		t.Fatalf("expected 1 coalesced ACP client recycle on turn/start (2 starts), got %q", string(startsAfterTurn1))
	}
	closesAfterTurn1, _ := os.ReadFile(closeLog)
	if strings.Count(strings.TrimSpace(string(closesAfterTurn1)), "orch-sess-1") != 1 {
		t.Fatalf("expected 1 session/close call on stale client before turn/start, got %q", string(closesAfterTurn1))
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

	// threads/status must also return canonical gemini-pro-orchestrator rather than leaking -neon.
	statusRes, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/status",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `}`),
	}, nil)
	if err != nil {
		t.Fatalf("threads/status failed: %v", err)
	}
	statusModel := statusRes.(map[string]any)["session"].(map[string]any)["model"]
	if statusModel != canonicalOrchestratorModelID {
		t.Fatalf("expected canonical model in threads/status, got %#v", statusModel)
	}

	// Sibling busy chat defers client recycle via staleClients AND runs needsOptionSync for planner changes.
	r.mu.Lock()
	r.chats[id].active = ""
	sibling := &chat{record: record{ID: "agy-sib", Workspace: ws, Native: "orch-sib"}, active: "sibling-turn"}
	r.chats[sibling.ID] = sibling
	r.mu.Unlock()
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"orchestrator_planner","value":"Gemini 4 Carbon (High)"}`),
	}, nil); err != nil {
		t.Fatalf("expected planner update with busy sibling to succeed via needsOptionSync, got %v", err)
	}
	setsAfterDeferred, _ := os.ReadFile(setLog)
	if !strings.HasSuffix(strings.TrimSpace(string(setsAfterDeferred)), canonicalOrchestratorModelID) {
		t.Fatalf("expected needsOptionSync to set native model to %s, got %q", canonicalOrchestratorModelID, string(setsAfterDeferred))
	}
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
	startsAfterOptions, _ := os.ReadFile(counterPath)
	if strings.Count(string(startsAfterOptions), "x") != 2 {
		t.Fatalf("expected threads/options not to eagerly recycle stale client (2 starts), got %q", string(startsAfterOptions))
	}
	runTurn("second turn after sibling idle recycles cleanly")
	startsAfterTurn2, _ := os.ReadFile(counterPath)
	if strings.Count(string(startsAfterTurn2), "x") != 3 {
		t.Fatalf("expected deferred recycle on next turn/start once sibling idle (3 starts), got %q", string(startsAfterTurn2))
	}

	// Switching from regular model to canonical gemini-pro-orchestrator resolves native preset from saved settings.json (Claude -> fallback Carbon).
	if err := writeOrchestratorConfigFile(settingsPath, orchestratorPlannerOption, "Gemini 4 Neon (High)"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"model","value":"gemini-4-carbon"}`),
	}, nil); err != nil {
		t.Fatalf("set regular model failed: %v", err)
	}
	swRes, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"model","value":"gemini-pro-orchestrator"}`),
	}, nil)
	if err != nil {
		t.Fatalf("switch back to canonical orchestrator failed: %v", err)
	}
	swBytes, _ := json.Marshal(swRes)
	assertCanonicalOrchestratorModelSnapshot(t, swBytes)
	if !strings.Contains(string(swBytes), `"currentValue":"Gemini 4 Neon (High)"`) {
		t.Fatalf("expected canonical Orchestrator + persisted Neon planner after switch, got %s", swBytes)
	}
	r.mu.Lock()
	finalNativeModel := r.chats[id].Model
	r.mu.Unlock()
	if finalNativeModel != "gemini-pro-orchestrator-neon" {
		t.Fatalf("expected native preset resolved to neon, got %q", finalNativeModel)
	}

	// Idempotent repeat threads/options/set with canonical gemini-pro-orchestrator emits zero extra session/set_config_option RPCs.
	beforeIdempotentSets, _ := os.ReadFile(setLog)
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options/set",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `,"id":"model","value":"gemini-pro-orchestrator"}`),
	}, nil); err != nil {
		t.Fatalf("idempotent canonical orchestrator set failed: %v", err)
	}
	afterIdempotentSets, _ := os.ReadFile(setLog)
	if string(beforeIdempotentSets) != string(afterIdempotentSets) {
		t.Fatalf("expected skipSetOption on idempotent canonical set, before=%q after=%q", string(beforeIdempotentSets), string(afterIdempotentSets))
	}
}

func TestRestoreOptionsFallsBackAcrossOrchestratorPresets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	ws := canonicalTestDir(t)
	state := t.TempDir()
	bin := filepath.Join(t.TempDir(), "fake-agy")
	setLog := filepath.Join(t.TempDir(), "restore-sets")
	script := `#!/bin/sh
if [ "$1" = "models" ]; then
  printf 'gemini-4-carbon-high\tGemini 4 Carbon (High)\ngemini-pro-orchestrator\tOrchestrator (Carbon)\n'
  exit 0
fi
if [ "$1" != "acp" ]; then
  exit 1
fi
exec python3 -u -c '
import json, sys
opts = [
    {"id": "model", "type": "select", "name": "Model", "currentValue": "gemini-4-carbon", "options": [
        {"value": "gemini-4-carbon", "name": "Gemini 4 Carbon"},
        {"value": "gemini-pro-orchestrator", "name": "Orchestrator (Carbon)"},
    ]},
    {"id": "mode", "type": "select", "name": "Mode", "currentValue": "default", "options": [{"value": "default", "name": "Default"}]},
]
for line in sys.stdin:
    req = json.loads(line)
    m, rid = req.get("method"), req.get("id")
    if m == "initialize":
        resp = {"protocolVersion": 1, "agentInfo": {"name": "Antigravity ACP Server", "version": "1.5.30"}, "agentCapabilities": {"loadSession": True, "sessionCapabilities": {"list": {}, "resume": {}}}}
    elif m == "session/list":
        resp = {"sessions": [{"sessionId": "restore-sess", "cwd": "` + ws + `", "title": "SavedOrch"}]}
    elif m == "session/load":
        resp = {"configOptions": opts}
    elif m == "session/set_config_option":
        if req["params"]["configId"] == "model":
            opts[0]["currentValue"] = req["params"]["value"]
            with open("` + setLog + `", "a") as f:
                f.write(req["params"]["value"] + "\n")
        resp = {"configOptions": opts}
    else:
        resp = {}
    print(json.dumps({"jsonrpc": "2.0", "id": rid, "result": resp}), flush=True)
'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	savedFile := filepath.Join(state, "antigravity-threads.json")
	savedRecords := `[{"id":"agy:restore-1","native_id":"restore-sess","workspace":` + quote(ws) + `,"model":"gemini-pro-orchestrator-argon","mode":"default"}]`
	if err := os.WriteFile(savedFile, []byte(savedRecords), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, ws, state)
	r.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	defer r.Close()

	res, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options",
		Params: json.RawMessage(`{"thread_id":"agy:restore-1","workspace":` + quote(ws) + `}`),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("restore threads/options failed: handled=%v err=%v", handled, err)
	}
	resBytes, _ := json.Marshal(res)
	assertCanonicalOrchestratorModelSnapshot(t, resBytes)
	rawSets, _ := os.ReadFile(setLog)
	if strings.TrimSpace(string(rawSets)) != canonicalOrchestratorModelID {
		t.Fatalf("expected restoreOptions fallback to set %s, got %q", canonicalOrchestratorModelID, string(rawSets))
	}
}

func assertCanonicalOrchestratorModelSnapshot(t *testing.T, raw []byte) {
	t.Helper()
	var snap struct {
		Options []struct {
			ID           string `json:"id"`
			CurrentValue string `json:"currentValue"`
			Options      []struct {
				Value string `json:"value"`
				Name  string `json:"name"`
			} `json:"options"`
		} `json:"options"`
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("decode options snapshot: %v\nraw=%s", err, raw)
	}
	for _, opt := range snap.Options {
		if opt.ID != "model" {
			continue
		}
		if opt.CurrentValue != canonicalOrchestratorModelID {
			t.Fatalf("model currentValue=%q want %q (%s)", opt.CurrentValue, canonicalOrchestratorModelID, raw)
		}
		var orchNames []string
		for _, v := range opt.Options {
			if strings.Contains(strings.ToLower(v.Value), "orchestrator") {
				orchNames = append(orchNames, v.Name+"="+v.Value)
			}
		}
		if len(orchNames) != 1 || orchNames[0] != "Orchestrator=gemini-pro-orchestrator" {
			t.Fatalf("expected exactly one collapsed Orchestrator choice, got %v (%s)", orchNames, raw)
		}
		return
	}
	t.Fatalf("missing model option in snapshot: %s", raw)
}

func TestEnsureOrchestratorCatalogStaleWhileRevalidateIsNonBlocking(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	ws := canonicalTestDir(t)
	state := t.TempDir()
	bin := filepath.Join(t.TempDir(), "fake-agy")
	callsLog := filepath.Join(t.TempDir(), "model-calls")
	script := `#!/bin/sh
if [ "$1" = "models" ]; then
  echo call >> ` + quote(callsLog) + `
  printf 'gemini-4-neon-high\tGemini 4 Neon (High)\ngemini-pro-orchestrator\tOrchestrator\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, ws, state)
	defer r.Close()
	r.mu.Lock()
	r.modelsTTL = time.Millisecond
	r.lastModels = []modelEntry{{Model: "gemini-4-carbon", DisplayName: "Gemini 4 Carbon"}}
	r.lastModelsWS = ws
	r.mu.Unlock()
	r.modelsMu.Lock()
	r.modelsAt = time.Now().Add(-time.Hour)
	ctx := context.Background()
	done := make(chan []modelEntry, 1)
	go func() {
		models, _ := r.ensureOrchestratorCatalog(ctx, ws, canonicalOrchestratorModelID)
		done <- models
	}()
	select {
	case models := <-done:
		if len(models) != 1 || models[0].Model != "gemini-4-carbon" {
			t.Fatalf("expected immediate stale cached models while modelsMu locked, got %+v", models)
		}
	case <-time.After(300 * time.Millisecond):
		r.modelsMu.Unlock()
		t.Fatal("ensureOrchestratorCatalog blocked waiting on modelsMu")
	}
	r.modelsMu.Unlock()

	// Once unlocked, expired cache triggers one async refresh and returns cached immediately.
	models, _ := r.ensureOrchestratorCatalog(ctx, ws, canonicalOrchestratorModelID)
	if len(models) != 1 || models[0].Model != "gemini-4-carbon" {
		t.Fatalf("expected stale cached models immediately before async refresh completes, got %+v", models)
	}
	r.modelsWG.Wait()
	r.mu.Lock()
	refreshed := cloneModelEntries(r.lastModels)
	r.mu.Unlock()
	if len(refreshed) < 2 || refreshed[0].Model != "gemini-4-neon" {
		t.Fatalf("expected refreshed models in background, got %+v", refreshed)
	}
	rawCalls, _ := os.ReadFile(callsLog)
	if strings.TrimSpace(string(rawCalls)) != "call" {
		t.Fatalf("expected exactly 1 background refresh call, got %q", string(rawCalls))
	}
}

func TestBuildOrchestratorOptionsExposesFullCatalogAndResolvesLegacyAliases(t *testing.T) {
	rawCatalog := strings.Join([]string{
		"gemini-4-neon-xhigh\tGemini Neon (XHigh)",
		"gemini-4-neon-high\tGemini Neon (High)",
		"gemini-4-neon-medium\tGemini Neon (Medium)",
		"gemini-4-neon-low\tGemini Neon (Low)",
		"gemini-4-carbon-high\tGemini Carbon (High)",
		"gemini-helium-xhigh\tGemini Helium (XHigh)",
		"gemini-helium-high\tGemini Helium (High)",
		"gemini-4-hydrogen-high\tGemini Hydrogen (High)",
		"gemini-4-hydrogen-low\tGemini Hydrogen (Low)",
		"claude-opus-5-5-high\tClaude Opus 5.5 (High)",
		"claude-sonnet-5-5-medium\tClaude Sonnet 5.5 (Medium)",
		"gemini-5-nova-high\tGemini Nova (High)",
		"gemini-pro-orchestrator-neon\tOrchestrator (Neon)",
		"gemini-pro-orchestrator\tOrchestrator (Carbon)",
	}, "\n")
	models := parseModelsOutput([]byte(rawCatalog))

	for _, tc := range []struct {
		name        string
		saved       string
		wantCurrent string
		wantGroup   string
		wantCount   int
	}{
		{name: "renamed legacy generation label", saved: "Gemini 4 Neon (XHigh)", wantCurrent: "Gemini Neon (XHigh)", wantGroup: "Gemini Neon", wantCount: 4},
		{name: "renamed legacy extra high synonym", saved: "Gemini 4 Neon (Extra High)", wantCurrent: "Gemini Neon (XHigh)", wantGroup: "Gemini Neon", wantCount: 4},
		{name: "raw native variant id", saved: "gemini-4-neon-xhigh", wantCurrent: "Gemini Neon (XHigh)", wantGroup: "Gemini Neon", wantCount: 4},
		{name: "bare base model id", saved: "gemini-4-neon", wantCurrent: "Gemini Neon (High)", wantGroup: "Gemini Neon", wantCount: 4},
		{name: "missing effort falls back to live family default", saved: "Gemini 4 Neon (Ultra)", wantCurrent: "Gemini Neon (High)", wantGroup: "Gemini Neon", wantCount: 4},
		{name: "unknown custom model stays visible", saved: "Custom Ghost (High)", wantCurrent: "Custom Ghost (High)", wantGroup: "Custom Ghost", wantCount: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := buildOrchestratorOptions(models, canonicalOrchestratorModelID, agyOrchestratorConfig{
				Planner:  tc.saved,
				Executor: "Gemini Helium (High)",
			})
			if len(opts) != 2 {
				t.Fatalf("expected Planner + Executor options, got %d", len(opts))
			}
			planner, executor := opts[0], opts[1]
			if planner.CurrentValue != tc.wantCurrent {
				t.Fatalf("planner.CurrentValue=%q want %q", planner.CurrentValue, tc.wantCurrent)
			}
			var plannerGroupCount int
			plannerGroups := map[string]bool{}
			for _, v := range planner.Values {
				plannerGroups[v.Group] = true
				if v.Group == tc.wantGroup {
					plannerGroupCount++
				}
			}
			if plannerGroupCount != tc.wantCount {
				t.Fatalf("group %q count=%d want %d (values=%+v)", tc.wantGroup, plannerGroupCount, tc.wantCount, planner.Values)
			}
			if tc.name != "unknown custom model stays visible" && plannerGroups["Gemini 4 Neon"] {
				t.Fatalf("expected zero orphan 'Gemini 4 Neon' group, got groups=%v", plannerGroups)
			}
			// BOTH Planner and Executor expose ALL 7 non-orchestrator families (including Gemini Helium & Gemini Nova).
			execGroups := map[string]bool{}
			for _, v := range executor.Values {
				execGroups[v.Group] = true
			}
			for _, wantFam := range []string{"Gemini Neon", "Gemini Carbon", "Gemini Helium", "Gemini Hydrogen", "Claude Opus 5.5", "Claude Sonnet 5.5", "Gemini Nova"} {
				if !plannerGroups[wantFam] || !execGroups[wantFam] {
					t.Fatalf("expected full catalog family %q in both Planner (%v) and Executor (%v)", wantFam, plannerGroups, execGroups)
				}
			}
		})
	}

	// Distinct live generations must not collide before exact-normalized matching.
	coexist := parseModelsOutput([]byte("gemini-4-neon-high\tGemini 4 Neon (High)\ngemini-5-neon-high\tGemini 5 Neon (High)\ngemini-5-neon-xhigh\tGemini 5 Neon (XHigh)\n"))
	opts := buildOrchestratorOptions(coexist, canonicalOrchestratorModelID, agyOrchestratorConfig{Planner: "Gemini 4 Neon (High)"})
	if opts[0].CurrentValue != "Gemini 4 Neon (High)" {
		t.Fatalf("expected exact generation match, got %q", opts[0].CurrentValue)
	}

	// Retired explicit generation ("Gemini 2 Pro") must NOT silently rebind to different explicit live generation ("Gemini 3 Pro").
	gen3Only := parseModelsOutput([]byte("gemini-3-pro-high\tGemini 3 Pro (High)\n"))
	genOpts := buildOrchestratorOptions(gen3Only, canonicalOrchestratorModelID, agyOrchestratorConfig{Planner: "Gemini 2 Pro (High)"})
	if genOpts[0].CurrentValue != "Gemini 2 Pro (High)" {
		t.Fatalf("expected retired Gemini 2 Pro preserved as unmatched instead of rebinding to Gemini 3 Pro, got %q", genOpts[0].CurrentValue)
	}

	// Decimal minor versions ("Claude 4.5") must NOT collide with integer generation ("Claude 4").
	claude45Only := parseModelsOutput([]byte("claude-4.5-high\tClaude 4.5 (High)\n"))
	cOpts := buildOrchestratorOptions(claude45Only, canonicalOrchestratorModelID, agyOrchestratorConfig{Planner: "Claude 4 (High)"})
	if cOpts[0].CurrentValue != "Claude 4 (High)" {
		t.Fatalf("expected Claude 4 preserved instead of colliding with Claude 4.5, got %q", cOpts[0].CurrentValue)
	}
}

func TestResolveNativeOrchestratorIDMatchesFuturePresetsDynamically(t *testing.T) {
	offered := []acp.OptionValue{
		{Value: "gemini-pro-orchestrator", Name: "Orchestrator (Carbon)"},
		{Value: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)"},
		{Value: "gemini-pro-orchestrator-helium", Name: "Orchestrator (Helium)"},
	}
	if got := resolveNativeOrchestratorID(offered, "Gemini Helium (High)", "gemini-pro-orchestrator"); got != "gemini-pro-orchestrator-helium" {
		t.Fatalf("helium preset got %q", got)
	}
	if got := resolveNativeOrchestratorID(offered, "Gemini 4 Neon (XHigh)", "gemini-pro-orchestrator"); got != "gemini-pro-orchestrator-neon" {
		t.Fatalf("neon preset got %q", got)
	}
	if got := resolveNativeOrchestratorID(offered, "Gemini 4 Neon (Deep)", "gemini-pro-orchestrator"); got != "gemini-pro-orchestrator-neon" {
		t.Fatalf("neon unseen-effort label got %q", got)
	}
	if got := resolveNativeOrchestratorID(offered, "Gemini Carbon (High)", "gemini-pro-orchestrator-neon"); got != "gemini-pro-orchestrator" {
		t.Fatalf("carbon display-name preset got %q", got)
	}
	if got := resolveNativeOrchestratorID(offered, "Claude Opus 5.5 (High)", "gemini-pro-orchestrator-neon"); got != "gemini-pro-orchestrator-neon" {
		t.Fatalf("unmatched planner should preserve fallbackCurrent, got %q", got)
	}
}
