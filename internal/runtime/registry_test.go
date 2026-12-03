package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

type fakeAdapter struct {
	desc             Descriptor
	prefix           string
	catchAllDecision bool
}

func (f *fakeAdapter) Descriptor() Descriptor { return f.desc }
func (f *fakeAdapter) Readiness(_ context.Context, _ string) map[string]any {
	return map[string]any{"id": f.desc.ID, "label": f.desc.Label, "ready": true, "capabilities": f.desc.Capabilities}
}
func (f *fakeAdapter) Warmup() {}
func (f *fakeAdapter) Close()  {}
func (f *fakeAdapter) MatchesThread(id string) bool {
	if f.prefix == "" {
		return id != ""
	}
	return strings.HasPrefix(id, f.prefix) || (f.desc.SubagentPrefix != "" && strings.HasPrefix(id, f.desc.SubagentPrefix))
}
func (f *fakeAdapter) IsSubagentThread(id string) bool {
	return f.desc.SubagentPrefix != "" && strings.HasPrefix(id, f.desc.SubagentPrefix)
}
func (f *fakeAdapter) MatchesDecision(id string) bool {
	if f.catchAllDecision {
		return id != ""
	}
	return f.prefix != "" && strings.HasPrefix(id, f.prefix)
}
func (f *fakeAdapter) PrepareDiscovery(_ map[string]json.RawMessage, _ string) (string, func(context.Context, bool) (any, error)) {
	return "", nil
}
func (f *fakeAdapter) ListThreads(_ context.Context, _ map[string]json.RawMessage, _ string, _ func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []any{}, "next_cursor": nil}, nil
}
func (f *fakeAdapter) ListModels(_ context.Context, _ string, _ map[string]json.RawMessage, _ func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []any{}, "next_cursor": nil}, nil
}
func (f *fakeAdapter) Handle(_ context.Context, _ bridge.Command, _ func(string, json.RawMessage)) (any, bool, error) {
	return nil, false, nil
}

func TestRegistryRoutingAttachOrderAndDynamicFourthRuntime(t *testing.T) {
	reg := NewRegistry()
	reg.Register(&fakeAdapter{desc: Descriptor{ID: "antigravity", Label: "Antigravity", SubagentPrefix: "agy-sub:", AttachOrder: 20}, prefix: "agy:"})
	reg.Register(&fakeAdapter{desc: Descriptor{ID: "codex", Label: "Codex", AttachOrder: 10}, prefix: ""})
	reg.Register(&fakeAdapter{desc: Descriptor{ID: "opencode", Label: "OpenCode", SubagentPrefix: "oc-sub:", AttachOrder: 30}, prefix: "oc:"})
	reg.Register(&fakeAdapter{desc: Descriptor{ID: "claude-code", Label: "Claude Code", SubagentPrefix: "cc-sub:", AttachOrder: 40}, prefix: "cc:"})

	ids := reg.RuntimeIDs()
	if len(ids) != 4 || ids[3] != "claude-code" {
		t.Fatalf("expected 4 runtime IDs ending with claude-code, got %v", ids)
	}
	ordered := reg.AttachOrdered()
	if ordered[0].Descriptor().ID != "codex" {
		t.Fatalf("expected codex AttachOrder first, got %s", ordered[0].Descriptor().ID)
	}
	if a, ok := reg.ForThread("cc:123"); !ok || a.Descriptor().ID != "claude-code" {
		t.Fatalf("expected claude-code for cc:123, got ok=%v a=%v", ok, a)
	}
	if a, ok := reg.ForThread("raw-codex-uuid"); !ok || a.Descriptor().ID != "codex" {
		t.Fatalf("expected fallback codex for unprefixed uuid, got ok=%v a=%v", ok, a)
	}
	if !reg.IsSubagent("cc-sub:abc") || !reg.IsSubagent("oc-sub:xyz") || reg.IsSubagent("cc:123") {
		t.Fatalf("unexpected IsSubagent classification")
	}
	if got := reg.InferAgent("cc-sub:abc", "codex"); got != "claude-code" {
		t.Fatalf("expected InferAgent claude-code, got %q", got)
	}
	// Catch-all decision matcher on codex must not shadow secondary adapters.
	reg2 := NewRegistry()
	reg2.Register(&fakeAdapter{desc: Descriptor{ID: "codex", Label: "Codex", AttachOrder: 10}, prefix: "", catchAllDecision: true})
	reg2.Register(&fakeAdapter{desc: Descriptor{ID: "claude-code", Label: "Claude Code", AttachOrder: 40}, prefix: "cc:"})
	if a, ok := reg2.ForDecision("cc:dec-1"); !ok || a.Descriptor().ID != "claude-code" {
		t.Fatalf("expected claude-code for cc:dec-1, got ok=%v a=%v", ok, a)
	}
	if a, ok := reg2.ForDecision("raw-codex-dec"); !ok || a.Descriptor().ID != "codex" {
		t.Fatalf("expected fallback codex for raw-codex-dec, got ok=%v a=%v", ok, a)
	}
}
