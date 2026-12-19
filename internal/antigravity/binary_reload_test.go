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

	"github.com/warmdev/modex/internal/bridge"
)

func writeFakeAgyBinary(t *testing.T, target, versionTag, modelsOut, startsLog string) {
	t.Helper()
	script := `#!/bin/sh
if [ "$1" = "models" ]; then
  printf '` + modelsOut + `'
  exit 0
fi
if [ "$1" != "acp" ]; then
  exit 1
fi
echo ` + versionTag + ` >> ` + quote(startsLog) + `
exec python3 -u -c '
import json, sys
opts = [
    {"id": "model", "type": "select", "name": "Model", "currentValue": "gemini-pro-orchestrator", "options": [
        {"value": "gemini-pro-orchestrator", "name": "Orchestrator (Carbon)"},
        {"value": "gemini-helium", "name": "Gemini Helium"},
    ]},
    {"id": "mode", "type": "select", "name": "Mode", "currentValue": "default", "options": [{"value": "default", "name": "Default"}]},
]
for line in sys.stdin:
    req = json.loads(line)
    m, rid = req.get("method"), req.get("id")
    if m == "initialize":
        resp = {"protocolVersion": 1, "agentInfo": {"name": "Antigravity ACP Server", "version": "` + versionTag + `"}, "agentCapabilities": {"loadSession": True, "sessionCapabilities": {"list": {}, "resume": {}, "close": {}}}}
    elif m == "session/new":
        resp = {"sessionId": "reload-sess-1", "configOptions": opts}
    elif m == "session/list":
        resp = {"sessions": [{"sessionId": "reload-sess-1", "cwd": "` + filepath.Dir(startsLog) + `", "title": "Reload"}]}
    elif m == "session/load":
        resp = {"configOptions": opts}
    elif m == "session/set_config_option":
        resp = {"configOptions": opts}
    else:
        resp = {}
    print(json.dumps({"jsonrpc": "2.0", "id": rid, "result": resp}), flush=True)
'
`
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, target); err != nil {
		t.Fatal(err)
	}
}

func TestBinaryReloadFlushesCacheAndRecyclesIdleOnlyWithoutKillingBusyTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	ws := canonicalTestDir(t)
	state := t.TempDir()
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "agy")
	startsLog := filepath.Join(ws, "starts.log")

	writeFakeAgyBinary(t, bin, "v1", `gemini-4-neon-high\tGemini 4 Neon (High)\ngemini-pro-orchestrator\tOrchestrator\n`, startsLog)

	r := New(context.Background(), bin, ws, state)
	r.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	r.SetModelsCacheTTL(10 * time.Minute)
	r.SetBinaryCheckInterval(0)
	defer r.Close()

	// Warm v1 model cache + live ACP client.
	res1, err := r.Models(context.Background(), ws)
	if err != nil {
		t.Fatalf("v1 Models failed: %v", err)
	}
	b1, _ := json.Marshal(res1)
	if !strings.Contains(string(b1), `"Gemini 4 Neon"`) || strings.Contains(string(b1), `"gemini-helium"`) {
		t.Fatalf("unexpected v1 catalog: %s", b1)
	}
	startRes, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/start failed: handled=%v err=%v", handled, err)
	}
	id := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Mark chat busy before replacing agy binary with v2 (renamed Neon + new Helium + extra padding for distinct size).
	r.mu.Lock()
	r.chats[id].active = "active-turn-1"
	r.mu.Unlock()
	writeFakeAgyBinary(t, bin, "v2-upgraded", `gemini-4-neon-high\tGemini Neon (High)\ngemini-helium-high\tGemini Helium (High)\ngemini-pro-orchestrator\tOrchestrator\n`, startsLog)

	// Models() immediately detects upgraded binary and bypasses 10m TTL.
	res2, err := r.Models(context.Background(), ws)
	if err != nil {
		t.Fatalf("v2 Models failed: %v", err)
	}
	b2, _ := json.Marshal(res2)
	if !strings.Contains(string(b2), `"Gemini Neon"`) || !strings.Contains(string(b2), `"gemini-helium"`) {
		t.Fatalf("expected v2 catalog immediately after binary swap, got: %s", b2)
	}

	// While turn is busy, existing v1 client MUST NOT be recycled.
	if _, err := r.client(ws); err != nil {
		t.Fatalf("client() while busy failed: %v", err)
	}
	startsBusy, _ := os.ReadFile(startsLog)
	if strings.TrimSpace(string(startsBusy)) != "v1" {
		t.Fatalf("expected busy v1 client kept alive mid-turn, got starts=%q", string(startsBusy))
	}

	// Once workspace goes idle, next threads/options automatically recycles to v2 without restarting Router.
	r.mu.Lock()
	r.chats[id].active = ""
	r.mu.Unlock()
	optRes, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/options",
		Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"workspace":` + quote(ws) + `}`),
	}, nil)
	if err != nil {
		t.Fatalf("threads/options after idle failed: %v", err)
	}
	optBytes, _ := json.Marshal(optRes)
	if !strings.Contains(string(optBytes), `"Gemini Helium (High)"`) {
		t.Fatalf("expected v2 Helium model in options after idle recycle, got: %s", optBytes)
	}
	startsIdle, _ := os.ReadFile(startsLog)
	lines := strings.Fields(string(startsIdle))
	if len(lines) != 2 || lines[0] != "v1" || lines[1] != "v2-upgraded" {
		t.Fatalf("expected [v1 v2-upgraded] ACP starts after idle recycle, got %v", lines)
	}
}
