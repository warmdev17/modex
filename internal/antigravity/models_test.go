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
	if len(got) != 4 {
		t.Fatalf("got %d models, want 4: %+v", len(got), got)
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
	if got[1].Model != "gemini-pro-orchestrator-neon" || got[1].DisplayName != "Orchestrator (Neon)" || got[1].DefaultReasoningEffort != "" || len(got[1].SupportedReasoningEfforts) != 0 {
		t.Fatalf("orchestrator should not strip non-effort label suffix: %+v", got[1])
	}
	if got[2].Model != "gemini-pro-orchestrator" || len(got[2].SupportedReasoningEfforts) != 0 {
		t.Fatalf("model[2] = %+v", got[2])
	}
	if got[3].Model != "claude-opus-5-5" || got[3].DefaultReasoningEffort != "high" || len(got[3].SupportedReasoningEfforts) != 2 {
		t.Fatalf("model[3] = %+v", got[3])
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
