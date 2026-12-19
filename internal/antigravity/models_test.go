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

func TestParseModelsOutputGroupsVariantsAndPreservesNonEffortModels(t *testing.T) {
	raw := `
gemini-4-neon-xhigh	Gemini 4 Neon (XHigh)
gemini-4-neon-low	Gemini 4 Neon (Low)
gemini-4-neon-high	Gemini 4 Neon (High)
gemini-4-neon-medium	Gemini 4 Neon (Medium)
gemini-pro-orchestrator-neon	Orchestrator (Neon)
gemini-pro-orchestrator	Orchestrator (Carbon)
claude-opus-5-5-medium	Claude Opus 5.5 (Medium)
claude-opus-5-5-high	Claude Opus 5.5 (High)
bad	has	control	` + "\x00" + `
`
	got := parseModelsOutput([]byte(raw))
	if len(got) != 3 {
		t.Fatalf("got %d models, want 3: %+v", len(got), got)
	}
	if got[0].Model != "gemini-4-neon" || got[0].DisplayName != "Gemini 4 Neon" || got[0].DefaultReasoningEffort != "high" {
		t.Fatalf("model[0] = %+v", got[0])
	}
	if len(got[0].SupportedReasoningEfforts) != 4 ||
		got[0].SupportedReasoningEfforts[0].Effort != "low" ||
		got[0].SupportedReasoningEfforts[1].Effort != "medium" ||
		got[0].SupportedReasoningEfforts[2].Effort != "high" ||
		got[0].SupportedReasoningEfforts[3].Effort != "xhigh" {
		t.Fatalf("efforts order = %+v", got[0].SupportedReasoningEfforts)
	}
	if got[1].Model != "gemini-pro-orchestrator" || got[1].DisplayName != "Orchestrator" || got[1].DefaultReasoningEffort != "" || len(got[1].SupportedReasoningEfforts) != 0 {
		t.Fatalf("orchestrator variants should collapse to one canonical entry: %+v", got[1])
	}
	if got[2].Model != "claude-opus-5-5" || got[2].DefaultReasoningEffort != "high" || len(got[2].SupportedReasoningEfforts) != 2 {
		t.Fatalf("model[2] = %+v", got[2])
	}
}

func TestRouterModelsCachesAndValidatesWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	root, state := canonicalTestDir(t), t.TempDir()
	bin := filepath.Join(t.TempDir(), "agy")
	script := "#!/bin/sh\nif [ \"$1\" = \"models\" ]; then printf 'fixture-default\\tFixture Default\\ngemini-4-neon-high\\tGemini 4 Neon (High)\\n'; exit 0; fi\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	r.SetModelsCacheTTL(time.Minute)

	res, err := r.Models(context.Background(), root)
	if err != nil {
		t.Fatalf("models failed: %v", err)
	}
	b, _ := json.Marshal(res)
	if !strings.Contains(string(b), `"fixture-default"`) || !strings.Contains(string(b), `"next_cursor":null`) {
		t.Fatalf("unexpected models result: %s", b)
	}
	// Cached call succeeds even if binary path is cleared temporarily.
	r.mu.Lock()
	origBin := r.binary
	r.binary = "/nonexistent/agy"
	r.mu.Unlock()
	if _, err := r.Models(context.Background(), root); err != nil {
		t.Fatalf("expected cached models, got %v", err)
	}
	r.mu.Lock()
	r.binary = origBin
	r.mu.Unlock()

	if _, err := r.Models(context.Background(), "relative"); err == nil {
		t.Fatal("accepted relative workspace")
	}
}

func TestStartWithInitialModelEffortAndMode(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()

	// Reject permission_mode and empty model.
	for _, bad := range []map[string]any{
		{"agent": "antigravity", "permission_mode": "read-only"},
		{"agent": "antigravity", "model": ""},
		{"agent": "antigravity", "model": "unknown-model"},
		{"agent": "antigravity", "mode": "unknown-mode"},
	} {
		raw, _ := json.Marshal(bad)
		if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: raw}, nil); err == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}

	params, _ := json.Marshal(map[string]any{
		"agent":     "antigravity",
		"workspace": root,
		"model":     "fixture-alt",
		"effort":    "low",
		"mode":      "plan",
	})
	res, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: params}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/start failed: handled=%v err=%v", handled, err)
	}
	sess := res.(map[string]any)
	if sess["model"] != "fixture-alt" || sess["effort"] != "low" || sess["collaboration_mode"] != "plan" {
		t.Fatalf("unexpected session options on start: %#v", sess)
	}
	id := sess["thread"].(map[string]any)["id"].(string)

	saved, err := os.ReadFile(filepath.Join(state, "antigravity-threads.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), `"model":"fixture-alt"`) || !strings.Contains(string(saved), `"thinking":"low"`) || !strings.Contains(string(saved), `"mode":"plan"`) {
		t.Fatalf("persisted record missing initial options: %s", saved)
	}

	optsParams, _ := json.Marshal(map[string]string{"thread_id": id})
	optsRes, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options", Params: optsParams}, nil)
	if err != nil {
		t.Fatal(err)
	}
	optsBytes, _ := json.Marshal(optsRes)
	if !strings.Contains(string(optsBytes), `"currentValue":"plan"`) || !strings.Contains(string(optsBytes), `"currentValue":"fixture-alt"`) {
		t.Fatalf("unexpected threads/options after start: %s", optsBytes)
	}
}

func TestStartCanonicalOrchestratorResolvesNativePresetFromSettings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	ws, state := canonicalTestDir(t), t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	if err := writeOrchestratorConfigFile(settingsPath, orchestratorPlannerOption, "Gemini 4 Neon (High)"); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "fake-agy")
	script := `#!/bin/sh
exec python3 -u -c '
import json, sys
opts = [
    {"id": "model", "type": "select", "name": "Model", "currentValue": "gemini-4-hydrogen", "options": [
        {"value": "gemini-4-hydrogen", "name": "Gemini 4 Hydrogen"},
        {"value": "gemini-pro-orchestrator-neon", "name": "Orchestrator (Neon)"},
        {"value": "gemini-pro-orchestrator", "name": "Orchestrator (Carbon)"},
    ]},
    {"id": "mode", "type": "select", "name": "Mode", "currentValue": "default", "options": [{"value": "default", "name": "Default"}]},
]
for line in sys.stdin:
    req = json.loads(line)
    m, rid = req.get("method"), req.get("id")
    if m == "initialize":
        resp = {"protocolVersion": 1, "agentInfo": {"name": "Antigravity ACP Server", "version": "1.5.30"}, "agentCapabilities": {"loadSession": True, "sessionCapabilities": {"list": {}, "resume": {}}}}
    elif m == "session/new":
        resp = {"sessionId": "start-orch-1", "configOptions": opts}
    elif m == "session/set_config_option":
        if req["params"]["configId"] == "model":
            opts[0]["currentValue"] = req["params"]["value"]
        resp = {"configOptions": opts}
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

	params, _ := json.Marshal(map[string]any{
		"agent":     "antigravity",
		"workspace": ws,
		"model":     "gemini-pro-orchestrator",
	})
	res, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: params}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/start canonical orchestrator failed: handled=%v err=%v", handled, err)
	}
	sess := res.(map[string]any)
	if sess["model"] != "gemini-pro-orchestrator" {
		t.Fatalf("expected canonical model in session response, got %#v", sess["model"])
	}
	id := sess["thread"].(map[string]any)["id"].(string)
	r.mu.Lock()
	storedModel := r.chats[id].Model
	r.mu.Unlock()
	if storedModel != "gemini-pro-orchestrator-neon" {
		t.Fatalf("expected native preset resolved to neon from settings.json, got %q", storedModel)
	}
}

func TestParseModelsOutputSupportsAgy161TiersGenericSuffixAndSpaces(t *testing.T) {
	raw := strings.Join([]string{
		"gemini-4-neon-xhigh\tGemini Neon (XHigh)",
		"gemini-4-neon-high\tGemini Neon (High)",
		"gemini-4-neon-medium\tGemini Neon (Medium)",
		"gemini-4-neon-low\tGemini Neon (Low)",
		"gemini-helium-xhigh\tGemini Helium (Extra High)",
		"gemini-helium-high\tGemini Helium (High)",
		"gemini-helium-none\tGemini Helium (None)",
		"gemini-helium-minimal\tGemini Helium (Minimal)",
		"gemini-5-extra-extra\tGemini Extra (Extra)",
		"gemini-5-extra-max\tGemini Extra (Max)",
		"gemini-5-extra-ultra\tGemini Extra (Ultra)",
		"gemini-5-next-deep\tGemini Next (Deep)",
		"gemini-5-space-high   Gemini Space (High)",
		"gemini-pro-orchestrator-neon\tOrchestrator (Neon)",
		"gemini-pro-orchestrator\tOrchestrator (Carbon)",
	}, "\n")
	got := parseModelsOutput([]byte(raw))
	byID := map[string]modelEntry{}
	for _, e := range got {
		byID[e.Model] = e
	}
	if neon, ok := byID["gemini-4-neon"]; !ok || neon.DisplayName != "Gemini Neon" || len(neon.SupportedReasoningEfforts) != 4 {
		t.Fatalf("unexpected gemini-4-neon entry: %+v", neon)
	} else if neon.SupportedReasoningEfforts[3].nativeID != "gemini-4-neon-xhigh" || neon.SupportedReasoningEfforts[3].nativeLabel != "Gemini Neon (XHigh)" {
		t.Fatalf("expected verbatim native metadata preserved, got %+v", neon.SupportedReasoningEfforts[3])
	}
	if hel, ok := byID["gemini-helium"]; !ok || hel.DisplayName != "Gemini Helium" || len(hel.SupportedReasoningEfforts) != 4 {
		t.Fatalf("unexpected gemini-helium entry: %+v", hel)
	} else if hel.SupportedReasoningEfforts[0].Effort != "none" ||
		hel.SupportedReasoningEfforts[1].Effort != "minimal" ||
		hel.SupportedReasoningEfforts[2].Effort != "high" ||
		hel.SupportedReasoningEfforts[3].Effort != "xhigh" ||
		hel.SupportedReasoningEfforts[3].nativeLabel != "Gemini Helium (Extra High)" {
		t.Fatalf("unexpected helium efforts order/labels: %+v", hel.SupportedReasoningEfforts)
	}
	if extra, ok := byID["gemini-5-extra"]; !ok || len(extra.SupportedReasoningEfforts) != 3 ||
		extra.SupportedReasoningEfforts[0].Effort != "xhigh" ||
		extra.SupportedReasoningEfforts[1].Effort != "max" ||
		extra.SupportedReasoningEfforts[2].Effort != "ultra" {
		t.Fatalf("unexpected extra/max/ultra grouping: %+v", extra)
	}
	if deep, ok := byID["gemini-5-next"]; !ok || len(deep.SupportedReasoningEfforts) != 1 || deep.SupportedReasoningEfforts[0].Effort != "deep" {
		t.Fatalf("expected generic unseen effort suffix grouped under gemini-5-next: %+v", deep)
	}
	if sp, ok := byID["gemini-5-space"]; !ok || sp.DisplayName != "Gemini Space" || len(sp.SupportedReasoningEfforts) != 1 || sp.SupportedReasoningEfforts[0].Effort != "high" {
		t.Fatalf("expected double-space fallback parsed cleanly: %+v", sp)
	}

	// Wire JSON must omit unexported nativeID/nativeLabel fields.
	wireBytes, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wireBytes), "nativeID") || strings.Contains(string(wireBytes), "nativeLabel") {
		t.Fatalf("expected unexported metadata omitted from wire JSON: %s", wireBytes)
	}

	// Non-effort qualifiers must NOT be folded into fake reasoning efforts.
	nonEff := parseModelsOutput([]byte(strings.Join([]string{
		"gemini-4-pro-preview\tGemini 4 Pro (Preview)",
		"claude-sonnet-4-thinking\tClaude Sonnet 4 (Thinking)",
		"gemini-2-flash-lite\tGemini 2 Flash (Lite)",
	}, "\n")))
	if len(nonEff) != 3 {
		t.Fatalf("expected 3 separate non-effort models, got %+v", nonEff)
	}
	for _, m := range nonEff {
		if len(m.SupportedReasoningEfforts) != 0 {
			t.Fatalf("expected no fake effort tier for %s, got %+v", m.Model, m.SupportedReasoningEfforts)
		}
	}
}
