package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/antigravity"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/claude"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/projects"
	"github.com/warmdev/modex/internal/runtime"
)

type syntheticFourthAdapter struct {
	cwd            string
	attachLog      *[]string
	lastTurnParams map[string]json.RawMessage
	threads        []map[string]any
}

func (a *syntheticFourthAdapter) Descriptor() runtime.Descriptor {
	return runtime.Descriptor{
		ID:               "claude-code",
		Label:            "Claude Code",
		Capabilities:     []string{"session_lifecycle", "session_rename", "session_status", "attachments", "steer", "subagents"},
		DiscoveryWarning: "claude_code_unavailable",
		SubagentPrefix:   "cc-sub:",
		AttachOrder:      40,
	}
}

func (a *syntheticFourthAdapter) Readiness(_ context.Context, workspace string) map[string]any {
	return map[string]any{
		"id":           "claude-code",
		"label":        "Claude Code",
		"ready":        true,
		"workspace":    workspace,
		"capabilities": a.Descriptor().Capabilities,
	}
}

func (a *syntheticFourthAdapter) Warmup()                        {}
func (a *syntheticFourthAdapter) Close()                         {}
func (a *syntheticFourthAdapter) MatchesThread(id string) bool   { return strings.HasPrefix(id, "cc:") || strings.HasPrefix(id, "cc-sub:") }
func (a *syntheticFourthAdapter) IsSubagentThread(id string) bool { return strings.HasPrefix(id, "cc-sub:") }
func (a *syntheticFourthAdapter) MatchesDecision(id string) bool { return strings.HasPrefix(id, "cc:") }

func (a *syntheticFourthAdapter) PrepareDiscovery(_ map[string]json.RawMessage, _ string) (string, func(context.Context, bool) (any, error)) {
	return "claude-code", func(_ context.Context, _ bool) (any, error) {
		return map[string]any{"data": a.threads, "next_cursor": nil}, nil
	}
}

func (a *syntheticFourthAdapter) ListThreads(_ context.Context, _ map[string]json.RawMessage, _ string, _ func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": a.threads, "next_cursor": nil}, nil
}

func (a *syntheticFourthAdapter) ListModels(_ context.Context, _ string, _ map[string]json.RawMessage, _ func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []map[string]any{{"id": "claude-opus-4-6", "displayName": "Claude Opus 4.6"}}}, nil
}

func (a *syntheticFourthAdapter) Handle(_ context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, bool, error) {
	switch cmd.Method {
	case "client/attached":
		if a.attachLog != nil {
			*a.attachLog = append(*a.attachLog, "claude-code")
		}
		return map[string]any{"attached": true}, true, nil
	case "threads/start":
		t := map[string]any{"id": "cc:1", "cwd": a.cwd, "agent": "claude-code", "name": "Fourth runtime chat"}
		a.threads = append(a.threads, t)
		return map[string]any{"thread": t}, true, nil
	case "threads/read":
		var p struct {
			ThreadID string `json:"thread_id"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		return map[string]any{
			"thread":   map[string]any{"id": p.ThreadID, "cwd": a.cwd, "agent": "claude-code", "name": "Fourth runtime chat"},
			"messages": []any{},
		}, true, nil
	case "turn/start":
		var p map[string]json.RawMessage
		_ = json.Unmarshal(cmd.Params, &p)
		a.lastTurnParams = p
		return map[string]any{"turn": map[string]any{"id": "cc-turn-1"}}, true, nil
	case "threads/rename", "threads/archive", "threads/unarchive", "threads/delete":
		return map[string]any{"ok": true}, true, nil
	default:
		return nil, false, nil
	}
}

func TestFourthPluggableRuntimeEndToEndWithoutEditingAgentChat(t *testing.T) {
	root := canonicalTestDir(t)
	state := canonicalTestDir(t)
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(state)
	if err != nil {
		t.Fatal(err)
	}

	var attachLog []string
	codex := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method == "thread/list" {
			return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	fourth := &syntheticFourthAdapter{cwd: root, attachLog: &attachLog}

	reg := runtime.NewRegistry()
	reg.Register(fourth)
	reg.Register(&attachLoggingCodexAdapter{codexAdapter: newCodexAdapterWithHooks(root, codex, nil), attachLog: &attachLog})

	run := runtimeRegistryHandlerWithAccountsOrchestrator(root, reg, codex, convs, nil, nil, nil, nil, nil, nil, nil)

	// 1. client/attached runs codex (AttachOrder 10) BEFORE claude-code (AttachOrder 40).
	if _, err := run(context.Background(), bridge.Command{Method: "client/attached", Params: json.RawMessage(`{"attached":true}`)}, nil); err != nil {
		t.Fatalf("client/attached failed: %v", err)
	}
	if len(attachLog) != 2 || attachLog[0] != "codex" || attachLog[1] != "claude-code" {
		t.Fatalf("unexpected attach order: %v", attachLog)
	}

	// 2. agents/list and cli/agents/check discover the 4th runtime dynamically.
	agentsRes, err := run(context.Background(), bridge.Command{Method: "agents/list", Params: mustJSON(map[string]string{"workspace": root})}, nil)
	if err != nil || !strings.Contains(string(mustJSON(agentsRes)), `"id":"claude-code"`) {
		t.Fatalf("agents/list missing claude-code: res=%s err=%v", mustJSON(agentsRes), err)
	}
	cliCheckRes, err := run(context.Background(), bridge.Command{ID: 2000000000, Method: "cli/agents/check", Params: mustJSON(map[string]string{"workspace": root, "agent": "claude-code"})}, nil)
	if err != nil || !strings.Contains(string(mustJSON(cliCheckRes)), `"id":"claude-code"`) {
		t.Fatalf("cli/agents/check failed: res=%s err=%v", mustJSON(cliCheckRes), err)
	}

	// 3. models/list routes to claude-code.
	modelsRes, err := run(context.Background(), bridge.Command{Method: "models/list", Params: json.RawMessage(`{"agent":"claude-code"}`)}, nil)
	if err != nil || !strings.Contains(string(mustJSON(modelsRes)), "claude-opus-4-6") {
		t.Fatalf("models/list failed: res=%s err=%v", mustJSON(modelsRes), err)
	}

	// 4. threads/start keeps wire id "cc:1" and adds neutral conversation_id "conv_*".
	startRes, err := run(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"claude-code"}`)}, nil)
	if err != nil {
		t.Fatalf("threads/start failed: %v", err)
	}
	var started struct {
		ConversationID string `json:"conversation_id"`
		Thread         struct {
			ID             string `json:"id"`
			ConversationID string `json:"conversation_id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(mustJSON(startRes), &started); err != nil {
		t.Fatal(err)
	}
	if started.Thread.ID != "cc:1" || !strings.HasPrefix(started.ConversationID, "conv_") || started.Thread.ConversationID != started.ConversationID {
		t.Fatalf("unexpected start response: %+v", started)
	}

	// 5. threads/list and background discovery slot preserve the exact same conversation_id.
	listRes, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: json.RawMessage(`{"agent":"claude-code"}`)}, nil)
	if err != nil || !strings.Contains(string(mustJSON(listRes)), started.ConversationID) {
		t.Fatalf("threads/list missing conversation_id: %s err=%v", mustJSON(listRes), err)
	}
	bgSlot, bgFn := prepareRegistryBackgroundWithAccountsOrchestrator(reg, root, convs, nil, nil, nil, nil)(bridge.Command{Method: "threads/list", Params: json.RawMessage(`{"agent":"claude-code"}`)})
	if bgSlot != "claude-code" || bgFn == nil {
		t.Fatalf("expected background discovery slot for claude-code, got %q", bgSlot)
	}
	bgRes, err := bgFn(context.Background(), true)
	if err != nil || !strings.Contains(string(mustJSON(bgRes)), started.ConversationID) {
		t.Fatalf("background discovery missing conversation_id: %s err=%v", mustJSON(bgRes), err)
	}

	// 6. Inbound conv_* alias resolves transparently on threads/read and turn/start, and lowers structured InputParts!
	readRes, err := run(context.Background(), bridge.Command{Method: "threads/read", Params: mustJSON(map[string]any{"thread_id": started.ConversationID})}, nil)
	if err != nil || !strings.Contains(string(mustJSON(readRes)), `"id":"cc:1"`) {
		t.Fatalf("threads/read via conv_* failed: %s err=%v", mustJSON(readRes), err)
	}
	// Subagent threads/read must NOT create a top-level conversation record.
	subRes, err := run(context.Background(), bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"cc-sub:worker-1"}`)}, nil)
	if err != nil || strings.Contains(string(mustJSON(subRes)), `"conversation_id"`) {
		t.Fatalf("subagent threads/read should not allocate conversation_id: %s err=%v", mustJSON(subRes), err)
	}

	// Structured multimodal prompt (visual circle annotation + voice note) lowered to legacy text+attachments.
	screenShot := filepath.Join(t.TempDir(), "screen.png")
	turnParams := mustJSON(map[string]any{
		"thread_id": started.ConversationID,
		"parts": []map[string]any{
			{"type": "text", "text": "Fix this button spacing"},
			{"type": "annotation", "path": screenShot, "bounds": map[string]float64{"x": 0.1, "y": 0.2, "w": 0.3, "h": 0.4}, "viewport": "390x844", "text": "overlap here"},
			{"type": "voice_note", "transcript": "make it 12dp padding"},
		},
	})
	if _, err := run(context.Background(), bridge.Command{Method: "turn/start", Params: turnParams}, nil); err != nil {
		t.Fatalf("structured turn/start failed: %v", err)
	}
	var gotThread, gotText string
	_ = json.Unmarshal(fourth.lastTurnParams["thread_id"], &gotThread)
	_ = json.Unmarshal(fourth.lastTurnParams["text"], &gotText)
	if gotThread != "cc:1" || !strings.Contains(gotText, "Fix this button spacing") || !strings.Contains(gotText, "overlap here") || !strings.Contains(gotText, "12dp padding") {
		t.Fatalf("unexpected lowered turn params: thread=%q text=%q raw=%v", gotThread, gotText, fourth.lastTurnParams)
	}
	if _, hasParts := fourth.lastTurnParams["parts"]; hasParts {
		t.Fatal("lowered turn/start must strip raw parts field before adapter delivery")
	}
	if !strings.Contains(string(fourth.lastTurnParams["attachments"]), string(mustJSON(screenShot))) {
		t.Fatalf("expected annotation image attachment, got %s", fourth.lastTurnParams["attachments"])
	}

	// Invalid annotation bounds rejected cleanly before adapter invocation.
	badTurn := mustJSON(map[string]any{
		"thread_id": started.ConversationID,
		"parts":     []map[string]any{{"type": "annotation", "bounds": map[string]float64{"x": 1.5, "y": 0.1, "w": 0.2, "h": 0.2}}},
	})
	if _, err := run(context.Background(), bridge.Command{Method: "turn/start", Params: badTurn}, nil); err == nil {
		t.Fatal("expected out-of-range annotation bounds to be rejected")
	}

	// 7. Goals rejected for non-GoalCapable 4th runtime.
	if _, err := run(context.Background(), bridge.Command{Method: "threads/goal/get", Params: mustJSON(map[string]string{"thread_id": started.ConversationID})}, nil); err == nil {
		t.Fatal("expected goals to be rejected for non-GoalCapable runtime")
	}

	// 8. Lifecycle sync: rename -> archive -> unarchive -> delete updates conversation.Store.
	if _, err := run(context.Background(), bridge.Command{Method: "threads/rename", Params: mustJSON(map[string]string{"thread_id": started.ConversationID, "name": "Renamed Fourth"})}, nil); err != nil {
		t.Fatal(err)
	}
	if _, conv, ok := convs.ResolveThreadID("cc:1"); !ok || conv.Title != "Renamed Fourth" {
		t.Fatalf("rename did not sync to conversation store: ok=%v conv=%+v", ok, conv)
	}
	if _, err := run(context.Background(), bridge.Command{Method: "threads/archive", Params: mustJSON(map[string]string{"thread_id": started.ConversationID})}, nil); err != nil {
		t.Fatal(err)
	}
	if _, conv, ok := convs.ResolveThreadID(started.ConversationID); !ok || !conv.Archived {
		t.Fatalf("archive did not sync to conversation store: ok=%v conv=%+v", ok, conv)
	}
	if _, err := run(context.Background(), bridge.Command{Method: "threads/delete", Params: mustJSON(map[string]string{"thread_id": started.ConversationID})}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := convs.ResolveThreadID(started.ConversationID); ok {
		t.Fatal("delete did not remove conversation from store")
	}
}

type attachLoggingCodexAdapter struct {
	*codexAdapter
	attachLog *[]string
}

func (a *attachLoggingCodexAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	if cmd.Method == "client/attached" && a.attachLog != nil {
		*a.attachLog = append(*a.attachLog, "codex")
		return map[string]any{"attached": true}, true, nil
	}
	return a.codexAdapter.Handle(ctx, cmd, emit)
}

func TestServeAgentChatsEmptyStateDirDisablesConversationStore(t *testing.T) {
	t.Setenv("MODEX_AGENT_STATE_DIR", "")
	codex := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method == "thread/list" {
			return json.RawMessage(`{"data":[{"id":"codex-1","cwd":"/work"}],"nextCursor":null}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	in := strings.NewReader(`{"id":1,"method":"threads/list","params":{}}` + "\n")
	var out bytes.Buffer
	if err := serveAgentChatsWithHostOptions(context.Background(), in, &out, "/work", "missing-agy", "missing-oc", "claude", codex, false, nil, nil, nil); err != nil {
		t.Fatalf("serveAgentChatsWithHostOptions pure-codex fallback failed: %v", err)
	}
	if strings.Contains(out.String(), `"conversation_id"`) {
		t.Fatalf("expected conversation_id omitted when MODEX_AGENT_STATE_DIR is empty, got %s", out.String())
	}
}

func TestStructuredPartsNullAndMixedLegacyRejectedAndNumberTypesPreserved(t *testing.T) {
	// 1. "parts": null is stripped cleanly instead of forwarding unknown field.
	stripped, err := lowerStructuredPromptParams(json.RawMessage(`{"thread_id":"t1","text":"hi","parts":null}`))
	if err != nil || strings.Contains(string(stripped), `"parts"`) || !strings.Contains(string(stripped), `"text":"hi"`) {
		t.Fatalf("unexpected null parts lowering: stripped=%s err=%v", stripped, err)
	}
	// 2. Mixing "parts" with legacy "text"/"attachments"/"references" or empty parts is rejected.
	for _, bad := range []string{
		`{"thread_id":"t1","text":"legacy","parts":[{"type":"text","text":"new"}]}`,
		`{"thread_id":"t1","attachments":[],"parts":[{"type":"text","text":"new"}]}`,
		`{"thread_id":"t1","parts":[]}`,
	} {
		if _, err := lowerStructuredPromptParams(json.RawMessage(bad)); err == nil {
			t.Fatalf("expected rejection for %s", bad)
		}
	}
	// 3. Fast-path map[string]any preserves int64 fields without float64 drift.
	state := canonicalTestDir(t)
	_ = os.Chmod(state, 0700)
	convs, err := conversation.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	reg := runtime.NewRegistry()
	reg.Register(&syntheticFourthAdapter{cwd: "/work"})
	rawRes := map[string]any{
		"thread":               map[string]any{"id": "cc:intcheck", "cwd": "/work", "agent": "claude-code"},
		"active_turn_elapsed_ms": int64(9007199254740993),
	}
	annotated := attachConversationToThreadResultWithProjects(context.Background(), convs, nil, reg, "claude-code", rawRes, true, "").(map[string]any)
	gotInt, ok := annotated["active_turn_elapsed_ms"].(int64)
	if !ok || gotInt != int64(9007199254740993) {
		t.Fatalf("expected exact int64 preserved, got %T %v", annotated["active_turn_elapsed_ms"], annotated["active_turn_elapsed_ms"])
	}
}

func TestRuntimeCatalogMatchesRouterReadinessCapabilities(t *testing.T) {
	root := canonicalTestDir(t)
	state := canonicalTestDir(t)
	_ = os.Chmod(state, 0700)
	agy := antigravity.New(context.Background(), "missing-agy", root, state)
	defer agy.Close()
	oc := opencode.NewRouter(context.Background(), "missing-oc", root, state)
	defer oc.Close()

	checkEqual := func(id string, routerCaps []string) {
		t.Helper()
		want := strings.Join(runtimeCapabilitiesForID(id), ",")
		got := strings.Join(routerCaps, ",")
		if got != want {
			t.Fatalf("%s readiness capabilities mismatch:\n got: %s\nwant: %s", id, got, want)
		}
	}
	checkEqual("antigravity", agy.Readiness(context.Background(), root)["capabilities"].([]string))
	checkEqual("opencode", oc.Readiness(context.Background(), root)["capabilities"].([]string))
	cc := claude.New(context.Background(), "missing-claude", root, state)
	defer cc.Close()
	ccAdapter := newClaudeAdapter(root, cc)
	checkEqual("claude", ccAdapter.Readiness(context.Background(), root)["capabilities"].([]string))
}

func TestClaudeAdapterThroughHostSPIAndProjects(t *testing.T) {
	root := canonicalTestDir(t)
	state := canonicalTestDir(t)
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	projStore, err := projects.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	cc := claude.New(context.Background(), "missing-claude", root, state)
	defer cc.Close()
	cc.SetProjectsDir(t.TempDir())

	codex := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method == "thread/list" || method == "project/list" {
			return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	reg := runtime.NewRegistry()
	reg.Register(newCodexAdapterWithHooks(root, codex, nil))
	reg.Register(newClaudeAdapter(root, cc))
	pm := projects.NewManager(projStore, newCodexProjectProvider(root, codex), newClaudeProjectProvider(cc))
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(root, reg, codex, convs, nil, nil, cc.HasPendingDecision, pm, nil, nil, nil)

	call := func(method string, params any) (any, error) {
		raw, _ := json.Marshal(params)
		return handler(context.Background(), bridge.Command{Method: method, Params: raw}, nil)
	}

	// Create a project, start a Claude chat inside it, verify threads/list + projects/delete cascade!
	projRes, err := call("projects/create", map[string]any{"workspace": root, "name": "demo", "idempotency_key": "cc-spi-test-1"})
	if err != nil {
		t.Fatalf("projects/create: %v", err)
	}
	pb, _ := json.Marshal(projRes)
	var createdProj struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	_ = json.Unmarshal(pb, &createdProj)

	startRes, err := call("threads/start", map[string]any{"agent": "claude", "workspace": root, "project_id": createdProj.Project.ID})
	if err != nil {
		t.Fatalf("threads/start claude: %v", err)
	}
	sb, _ := json.Marshal(startRes)
	var started struct {
		Thread struct {
			ID    string `json:"id"`
			Agent string `json:"agent"`
		} `json:"thread"`
	}
	_ = json.Unmarshal(sb, &started)
	if !strings.HasPrefix(started.Thread.ID, "cc:") || started.Thread.Agent != "claude" {
		t.Fatalf("unexpected claude thread start: %s", sb)
	}

	// List Claude threads.
	listRes, err := call("threads/list", map[string]any{"agent": "claude", "workspace": root})
	if err != nil {
		t.Fatalf("threads/list claude: %v", err)
	}
	lb, _ := json.Marshal(listRes)
	if !strings.Contains(string(lb), started.Thread.ID) {
		t.Fatalf("expected claude thread in threads/list: %s", lb)
	}

	// Cascade project deletion deletes the Claude session cleanly.
	delRes, err := call("projects/delete", map[string]any{"project_id": createdProj.Project.ID, "confirm": true})
	if err != nil {
		t.Fatalf("projects/delete: %v", err)
	}
	db, _ := json.Marshal(delRes)
	if !strings.Contains(string(db), started.Thread.ID) {
		t.Fatalf("expected cascade delete to remove claude session: %s", db)
	}
}

func TestClaudeProjectProviderLongPathUsesHashedID(t *testing.T) {
	base := canonicalTestDir(t)
	// Build a deeply nested workspace path > 260 bytes so raw "claude:"+path would exceed validProjectText (256).
	longWS := base
	for len(longWS) < 270 {
		longWS = filepath.Join(longWS, "nested-workspace-segment-0123456789")
	}
	if err := os.MkdirAll(longWS, 0o700); err != nil {
		t.Fatal(err)
	}
	projectsDir := t.TempDir()
	slugDir := filepath.Join(projectsDir, "long-slug")
	if err := os.MkdirAll(slugDir, 0o700); err != nil {
		t.Fatal(err)
	}
	jsonl := `{"type":"user","cwd":` + string(mustJSON(longWS)) + `,"uuid":"u1","timestamp":"2026-12-08T01:00:00Z","message":{"role":"user","content":"hi"}}` + "\n"
	if err := os.WriteFile(filepath.Join(slugDir, "11111111-2222-4333-8444-555555555555.jsonl"), []byte(jsonl), 0o600); err != nil {
		t.Fatal(err)
	}
	state := canonicalTestDir(t)
	_ = os.Chmod(state, 0700)
	cc := claude.New(context.Background(), "missing-claude", base, state)
	defer cc.Close()
	cc.SetProjectsDir(projectsDir)

	provider := newClaudeProjectProvider(cc)
	items, err := provider.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 discovered long-path Claude project, got %+v", items)
	}
	if len(items[0].ID) != len("claude:")+24 || !strings.HasPrefix(items[0].ID, "claude:") {
		t.Fatalf("expected fixed-length hashed claude project ID, got %q (len=%d)", items[0].ID, len(items[0].ID))
	}
	projStore, err := projects.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	pm := projects.NewManager(projStore, provider)
	merged, err := pm.List(context.Background(), 50, "")
	if err != nil {
		t.Fatalf("projects.Manager.List: %v", err)
	}
	if len(merged.Data) != 1 || merged.Data[0].ID != items[0].ID {
		t.Fatalf("expected projects.Manager to retain hashed long-path Claude project, got %+v", merged.Data)
	}
}

func TestClaudeAdapter100PercentCapabilitiesGoalsSubagentsAndCLIStatus(t *testing.T) {
	// 1. Verify runtime catalog exposes 100% Claude capabilities, cc-sub: prefix, and SupportsGoals.
	entry, ok := runtimeCatalogEntryByID("claude")
	if !ok {
		t.Fatal("claude missing from builtinRuntimeCatalog")
	}
	if entry.SubagentPrefix != "cc-sub:" || !entry.SupportsGoals {
		t.Fatalf("unexpected claude catalog entry: subagent=%q goals=%v", entry.SubagentPrefix, entry.SupportsGoals)
	}
	for _, wantCap := range []string{"goals", "steer", "steer_attachments", "subagents", "plan_mode", "permission_profiles"} {
		if !catalogHasCapability("claude", wantCap) {
			t.Fatalf("claude catalog missing capability %q", wantCap)
		}
	}
	if !catalogIsSubagent("cc-sub:11111111-2222-4333-8444-555555555555:tu_1") {
		t.Fatal("expected catalogIsSubagent true for cc-sub:")
	}

	// 2. Verify claudeAdapter routes cc-sub: and supports threads/goal/* through runtimeRegistryHandlerWithAccountsOrchestrator.
	ws := canonicalTestDir(t)
	state := canonicalTestDir(t)
	_ = os.Chmod(state, 0700)
	cc := claude.New(context.Background(), "missing-claude", ws, state)
	defer cc.Close()
	cc.SetProjectsDir(t.TempDir())

	adapter := newClaudeAdapter(ws, cc)
	if !adapter.SupportsGoals() || !adapter.MatchesThread("cc-sub:11111111-2222-4333-8444-555555555555:tu_1") || !adapter.IsSubagentThread("cc-sub:11111111-2222-4333-8444-555555555555:tu_1") {
		t.Fatal("claudeAdapter must support goals and match cc-sub: subagents")
	}

	reg := runtime.NewRegistry()
	codex := newCodexAdapterWithHooks(ws, func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}, nil)
	reg.Register(codex)
	reg.Register(adapter)
	convs, err := conversation.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(ws, reg, nil, convs, nil, nil, nil, nil, nil, nil, nil)

	startRaw, err := handler(context.Background(), bridge.Command{
		Method: "threads/start",
		Params: mustJSON(map[string]any{"agent": "claude", "workspace": ws}),
	}, nil)
	if err != nil {
		t.Fatalf("threads/start claude: %v", err)
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	_ = json.Unmarshal(mustJSON(startRaw), &started)
	if !strings.HasPrefix(started.Thread.ID, "cc:") {
		t.Fatalf("unexpected thread ID: %q", started.Thread.ID)
	}

	// Goal set/get/clear through registry handler succeeds (not rejected by threadSupportsGoals).
	if _, err := handler(context.Background(), bridge.Command{
		Method: "threads/goal/set",
		Params: mustJSON(map[string]any{"thread_id": started.Thread.ID, "workspace": ws, "objective": "Ship 100%", "status": "paused", "token_budget": 5000}),
	}, nil); err != nil {
		t.Fatalf("threads/goal/set claude failed: %v", err)
	}
	gotGoal, err := handler(context.Background(), bridge.Command{
		Method: "threads/goal/get",
		Params: mustJSON(map[string]any{"thread_id": started.Thread.ID, "workspace": ws}),
	}, nil)
	if err != nil || !strings.Contains(string(mustJSON(gotGoal)), "Ship 100%") {
		t.Fatalf("threads/goal/get claude failed: %s err=%v", mustJSON(gotGoal), err)
	}
	if _, err := handler(context.Background(), bridge.Command{
		Method: "threads/goal/clear",
		Params: mustJSON(map[string]any{"thread_id": started.Thread.ID, "workspace": ws}),
	}, nil); err != nil {
		t.Fatalf("threads/goal/clear claude failed: %v", err)
	}

	// 3. Verify formatCLIStatus renders top-level primary/secondary quota windows (Claude OAuth).
	statusLines := formatCLIStatus(json.RawMessage(`{
		"token_usage":{"last":{"totalTokens":50000},"modelContextWindow":1000000},
		"rate_limits":{"limitName":"Claude Code","planType":"max","primary":{"usedPercent":30},"secondary":{"usedPercent":15}}
	}`))
	joined := strings.Join(statusLines, "\n")
	if !strings.Contains(joined, "5% used") || !strings.Contains(joined, "Claude Code (max)") || !strings.Contains(joined, "5h: 70% left") || !strings.Contains(joined, "Weekly: 85% left") {
		t.Fatalf("unexpected formatCLIStatus output:\n%s", joined)
	}

	// 4. Verify validateBackendFlags rejects --native on opencode backend.
	if err := validateBackendFlags(backendFlags{backend: "opencode", nativeCLI: true, serve: true}); err == nil {
		t.Fatal("expected validateBackendFlags to reject --native for opencode backend")
	}
}

func TestAllFourRuntimes100PercentParityCatalogAndGoalRouting(t *testing.T) {
	for _, id := range []string{"codex", "antigravity", "opencode", "claude"} {
		entry, ok := runtimeCatalogEntryByID(id)
		if !ok {
			t.Fatalf("missing runtime %q in builtinRuntimeCatalog", id)
		}
		if !entry.SupportsGoals || !entry.SupportsArchivedList {
			t.Fatalf("runtime %q must support goals and archived list: %+v", id, entry)
		}
		for _, capName := range []string{"goals", "archived_list", "subagents", "steer", "workspace_files"} {
			if !catalogHasCapability(id, capName) {
				t.Fatalf("runtime %q missing capability %q", id, capName)
			}
		}
	}
	for _, id := range []string{"codex", "opencode", "claude"} {
		if !catalogHasCapability(id, "permission_profiles") {
			t.Fatalf("runtime %q missing permission_profiles capability", id)
		}
	}

	// Verify Antigravity and OpenCode adapters implement GoalCapable and route threads/goal/* cleanly.
	ws := canonicalTestDir(t)
	state := canonicalTestDir(t)
	_ = os.Chmod(state, 0700)

	agyRouter := antigravity.New(context.Background(), "missing-agy", ws, state)
	defer agyRouter.Close()
	ocRouter := opencode.NewRouter(context.Background(), "missing-oc", ws, state)
	defer ocRouter.Close()

	// Seed one persisted Antigravity and one persisted OpenCode session so goal CRUD routes end-to-end without spawning binaries.
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(`[{"id":"agy:goal-spi","native_id":"native-spi","workspace":`+string(mustJSON(ws))+`}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	agyRouter.Close()
	agyRouter = antigravity.New(context.Background(), "missing-agy", ws, state)
	defer agyRouter.Close()

	ocDir := filepath.Join(state, "opencode")
	if err := os.MkdirAll(ocDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "opencode-threads.json"), []byte(`[{"id":"oc:goal-spi","native_id":"ses_spi","workspace":`+string(mustJSON(ws))+`}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	ocRouter.Close()
	ocRouter = opencode.NewRouter(context.Background(), "missing-oc", ws, state)
	defer ocRouter.Close()

	agyAdapter := newAntigravityAdapter(ws, agyRouter)
	ocAdapter := newOpenCodeAdapter(ocRouter)
	if !agyAdapter.SupportsGoals() || !ocAdapter.SupportsGoals() {
		t.Fatal("antigravity and opencode adapters must report SupportsGoals() == true")
	}

	reg := runtime.NewRegistry()
	codex := newCodexAdapterWithHooks(ws, func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		t.Fatal("goal command leaked to codex adapter")
		return nil, nil
	}, nil)
	reg.Register(codex)
	reg.Register(agyAdapter)
	reg.Register(ocAdapter)
	convs, err := conversation.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(ws, reg, nil, convs, nil, nil, nil, nil, nil, nil, nil)

	for _, tid := range []string{"agy:goal-spi", "oc:goal-spi"} {
		if _, err := handler(context.Background(), bridge.Command{
			Method: "threads/goal/set",
			Params: mustJSON(map[string]any{"thread_id": tid, "workspace": ws, "objective": "Reach 100%", "status": "paused", "token_budget": 1000}),
		}, nil); err != nil {
			t.Fatalf("threads/goal/set %s failed: %v", tid, err)
		}
		got, err := handler(context.Background(), bridge.Command{
			Method: "threads/goal/get",
			Params: mustJSON(map[string]any{"thread_id": tid, "workspace": ws}),
		}, nil)
		if err != nil || !strings.Contains(string(mustJSON(got)), "Reach 100%") {
			t.Fatalf("threads/goal/get %s failed: %s err=%v", tid, mustJSON(got), err)
		}
		if _, err := handler(context.Background(), bridge.Command{
			Method: "threads/goal/clear",
			Params: mustJSON(map[string]any{"thread_id": tid, "workspace": ws}),
		}, nil); err != nil {
			t.Fatalf("threads/goal/clear %s failed: %v", tid, err)
		}
	}
}
