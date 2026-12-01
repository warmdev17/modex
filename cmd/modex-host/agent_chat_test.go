package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/opencode"
)

func TestAgentChatListPreservesCodexPagination(t *testing.T) {
	router := &fixtureAgentRouter{listed: []map[string]any{
		{"id": "agy:in", "cwd": "/work", "agent": "antigravity"},
		{"id": "agy:out", "cwd": "/other", "agent": "antigravity"},
	}}
	codex := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != "thread/list" {
			t.Fatalf("unexpected native RPC %s", method)
		}
		return json.RawMessage(`{"data":[{"id":"codex","cwd":"/work"}],"nextCursor":"native-next"}`), nil
	}
	run := agentCommands("/work", codex, router)
	for _, tc := range []struct {
		params string
		count  int
	}{
		{`{}`, 2},
		{`{"all_workspaces": true}`, 3},
		{`{"cursor":"native-next"}`, 1},
		{`{"archived":true}`, 1},
	} {
		result, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: json.RawMessage(tc.params)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Data []json.RawMessage
			Next string `json:"next_cursor"`
		}
		if err := json.Unmarshal(mustJSON(result), &page); err != nil || len(page.Data) != tc.count || page.Next != "native-next" {
			t.Fatalf("params=%s, result=%s, error=%v", tc.params, mustJSON(result), err)
		}
	}
}

type fixtureAgentRouter struct {
	listed []map[string]any
}

func (r *fixtureAgentRouter) Handle(context.Context, bridge.Command, func(string, json.RawMessage)) (any, bool, error) {
	return nil, false, nil
}

func (r *fixtureAgentRouter) Threads() []map[string]any { return r.listed }

type discoveringAgentRouter struct {
	fixtureAgentRouter
	discover func(context.Context, string, bool) error
}

func (r *discoveringAgentRouter) DiscoverThreads(ctx context.Context, cwd string, all bool) error {
	return r.discover(ctx, cwd, all)
}

func TestAgentChatListDiscoversOnlyValidatedAntigravityFirstPages(t *testing.T) {
	root := t.TempDir()
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	r := &discoveringAgentRouter{}
	r.listed = []map[string]any{{"id": "agy:saved", "cwd": canonicalRoot}}
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.discover = func(received context.Context, workspace string, all bool) error {
		calls++
		if received != ctx || workspace != canonicalRoot || !all {
			t.Errorf("discovery scope: ctx=%v workspace=%q all=%v", received, workspace, all)
		}
		if calls == 1 {
			return errors.New("PRIVATE: native auth failure")
		}
		r.listed = append(r.listed, map[string]any{"id": "agy:adopted", "cwd": canonicalRoot})
		return nil
	}
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
	}
	oc := opencode.NewRouter(ctx, "missing-opencode", canonicalRoot, t.TempDir())
	defer oc.Close()
	run := agentCommandsWithOpenCode(canonicalRoot, codex, r, oc)
	for _, tc := range []struct {
		params, id, warning string
		wantErr             bool
	}{
		{params: `{"agent":"antigravity","limit":0}`, wantErr: true},
		{params: `{"agent":"antigravity","cursor":""}`, wantErr: true},
		{params: `{"agent":"antigravity","archived":true}`, wantErr: true},
		{params: `{"agent":"antigravity","workspace":"relative"}`, wantErr: true},
		{params: `{"agent":"antigravity","all_workspaces":null}`, wantErr: true},
		{params: `{"agent":"antigravity","unexpected":true}`, wantErr: true},
		{params: `{"agent":"codex"}`},
		{params: `{"agent":"opencode"}`},
		{params: `{}`, id: "agy:saved"},
		{params: `{"agent":"antigravity","cursor":"agy:earlier"}`, id: "agy:saved"},
		{params: `{"agent":"antigravity","all_workspaces":true,"workspace":` + string(mustJSON(root)) + `}`, id: "agy:saved", warning: "antigravity_unavailable"},
		{params: `{"agent":"antigravity","all_workspaces":true}`, id: "agy:adopted"},
	} {
		value, err := run(ctx, bridge.Command{Method: "threads/list", Params: json.RawMessage(tc.params)}, nil)
		if (err != nil) != tc.wantErr {
			t.Fatalf("params %s: %v", tc.params, err)
		}
		if tc.wantErr {
			continue
		}
		raw := string(mustJSON(value))
		var page struct {
			Data    []map[string]any
			Warning string `json:"discovery_warning"`
		}
		if json.Unmarshal([]byte(raw), &page) != nil || page.Warning != tc.warning || strings.Contains(raw, "PRIVATE") {
			t.Fatalf("params %s: %s", tc.params, raw)
		}
		if tc.id != "" && (len(page.Data) == 0 || page.Data[0]["id"] != tc.id) {
			t.Fatalf("params %s: expected %s in %s", tc.params, tc.id, raw)
		}
	}
	if calls != 2 {
		t.Fatalf("discovery calls = %d; want 2", calls)
	}
}

func TestAntigravityListUsesCanonicalDefaultWorkspace(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "workspace-alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("workspace symlinks are unavailable: %v", err)
	}
	r := &discoveringAgentRouter{}
	r.listed = []map[string]any{{"id": "agy:saved", "cwd": root}}
	r.discover = func(_ context.Context, workspace string, all bool) error {
		if workspace != root || all {
			t.Errorf("unexpected discovery scope: workspace=%q all=%v", workspace, all)
		}
		return nil
	}
	run := agentCommands(alias, nil, r)
	value, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil || !strings.Contains(string(mustJSON(value)), `"id":"agy:saved"`) {
		t.Fatalf("saved conversation missing from default workspace alias: %v, %v", value, err)
	}
}

func TestExplicitAntigravityListPaginatesRegisteredChats(t *testing.T) {
	router := &fixtureAgentRouter{listed: []map[string]any{
		{"id": "agy:c", "cwd": "/work", "agent": "antigravity"},
		{"id": "agy:a", "cwd": "/work", "agent": "antigravity"},
		{"id": "agy:b", "cwd": "/work", "agent": "antigravity"},
	}}
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		t.Fatal("explicit Antigravity list called Codex")
		return nil, nil
	}
	run := agentCommands("/work", codex, router)
	first, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: json.RawMessage(`{"agent":"antigravity","limit":2}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Next *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(mustJSON(first), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 2 || page.Data[0].ID != "agy:a" || page.Data[1].ID != "agy:b" || page.Next == nil {
		t.Fatalf("first page %s", mustJSON(first))
	}
	params, _ := json.Marshal(map[string]any{"agent": "antigravity", "limit": 2, "cursor": *page.Next})
	second, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(mustJSON(second), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 || page.Data[0].ID != "agy:c" || page.Next != nil {
		t.Fatalf("second page %s", mustJSON(second))
	}
}

func TestExplicitCodexListDoesNotIncludeAntigravity(t *testing.T) {
	router := &fixtureAgentRouter{listed: []map[string]any{{"id": "agy:a", "cwd": "/work"}}}
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{"data":[{"id":"codex-1","cwd":"/work"}],"nextCursor":null}`), nil
	}
	result, err := agentCommands("/work", codex, router)(context.Background(), bridge.Command{Method: "threads/list", Params: json.RawMessage(`{"agent":"codex"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(mustJSON(result), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 || page.Data[0]["id"] != "codex-1" || page.Data[0]["agent"] != "codex" {
		t.Fatalf("page: %s", mustJSON(result))
	}
}

type acceptingAgentRouter struct{ fixtureAgentRouter }

func (*acceptingAgentRouter) Handle(context.Context, bridge.Command, func(string, json.RawMessage)) (any, bool, error) {
	return map[string]any{"thread": map[string]any{"id": "agy:test"}}, true, nil
}

func TestAgentStartRejectsProjectOutsideSharedRegistry(t *testing.T) {
	router := &acceptingAgentRouter{}
	workspace := t.TempDir()
	other := t.TempDir()
	codex := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != "project/list" {
			t.Fatalf("unexpected method %s", method)
		}
		raw, _ := json.Marshal(map[string]any{"data": []any{map[string]any{"id": "shared", "roots": []any{map[string]any{"path": other}}}}})
		return raw, nil
	}
	params, _ := json.Marshal(map[string]any{"agent": "antigravity", "project_id": "shared", "workspace": workspace})
	_, err := agentCommands(workspace, codex, router)(context.Background(), bridge.Command{Method: "threads/start", Params: params}, nil)
	if err == nil {
		t.Fatal("accepted workspace outside selected project")
	}
}

func TestExplicitCodexStartLabelsThread(t *testing.T) {
	codex := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != "thread/start" {
			t.Fatalf("unexpected method %s", method)
		}
		return json.RawMessage(`{"thread":{"id":"codex-id","cwd":"/work"}}`), nil
	}
	result, err := agentCommands("/work", codex, &fixtureAgentRouter{})(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"codex"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var value struct {
		Thread map[string]any `json:"thread"`
	}
	if json.Unmarshal(mustJSON(result), &value) != nil || value.Thread["agent"] != "codex" {
		t.Fatalf("result %s", mustJSON(result))
	}
}

func TestAgentStartAcceptsSelectedSharedProjectRoot(t *testing.T) {
	workspace := t.TempDir()
	codex := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != "project/list" {
			t.Fatalf("unexpected method %s", method)
		}
		raw, _ := json.Marshal(map[string]any{"data": []any{map[string]any{"id": "shared", "roots": []any{map[string]any{"path": workspace}}}}})
		return raw, nil
	}
	params, _ := json.Marshal(map[string]any{"agent": "antigravity", "project_id": "shared", "workspace": workspace})
	result, err := agentCommands(workspace, codex, &acceptingAgentRouter{})(context.Background(), bridge.Command{Method: "threads/start", Params: params}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(mustJSON(result)) != `{"thread":{"id":"agy:test"}}` {
		t.Fatalf("unexpected response %s", mustJSON(result))
	}
}

func TestExplicitCodexModelsUsesSelectedWorkspace(t *testing.T) {
	workspace := t.TempDir()
	codex := func(_ context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != "model/list" {
			t.Fatalf("unexpected method %s", method)
		}
		return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
	}
	params, _ := json.Marshal(map[string]any{"agent": "codex", "workspace": workspace})
	_, err := agentCommands(workspace, codex, &fixtureAgentRouter{})(context.Background(), bridge.Command{Method: "models/list", Params: params}, nil)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityModelsReturnsEmptyCatalogueForValidWorkspace(t *testing.T) {
	workspace := t.TempDir()
	params, _ := json.Marshal(map[string]any{"agent": "antigravity", "workspace": workspace})
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		t.Fatal("called Codex for Antigravity models")
		return nil, nil
	}
	result, err := agentCommands(workspace, codex, &fixtureAgentRouter{})(context.Background(), bridge.Command{Method: "models/list", Params: params}, nil)
	if err != nil || string(mustJSON(result)) != `{"data":[],"next_cursor":null}` {
		t.Fatalf("result=%s err=%v", mustJSON(result), err)
	}
	params, _ = json.Marshal(map[string]any{"agent": "antigravity", "workspace": "relative"})
	if _, err = agentCommands(workspace, codex, &fixtureAgentRouter{})(context.Background(), bridge.Command{Method: "models/list", Params: params}, nil); err == nil {
		t.Fatal("accepted relative workspace")
	}
}

type modelsAgentRouter struct{ fixtureAgentRouter }

func (*modelsAgentRouter) Models(_ context.Context, workspace string) (any, error) {
	return map[string]any{"data": []any{map[string]any{"model": "gemini-4-neon", "displayName": "Gemini 4 Neon"}}, "workspace": workspace, "next_cursor": nil}, nil
}

func TestAntigravityModelsUsesRouterListerWhenAvailable(t *testing.T) {
	workspace := t.TempDir()
	params, _ := json.Marshal(map[string]any{"agent": "antigravity", "workspace": workspace})
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		t.Fatal("called Codex for Antigravity models")
		return nil, nil
	}
	result, err := agentCommands(t.TempDir(), codex, &modelsAgentRouter{})(context.Background(), bridge.Command{Method: "models/list", Params: params}, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded := string(mustJSON(result))
	if !strings.Contains(encoded, `"model":"gemini-4-neon"`) || !strings.Contains(encoded, workspace) {
		t.Fatalf("unexpected models response: %s", encoded)
	}
}

func TestGoalRejectsOtherAgentThreads(t *testing.T) {
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		t.Fatal("sent another agent goal to Codex")
		return nil, nil
	}
	run := agentCommands("/work", codex, &fixtureAgentRouter{})
	for _, id := range []string{"agy:one", "oc:one"} {
		for _, method := range []string{"threads/goal/get", "threads/goal/set", "threads/goal/clear"} {
			params, _ := json.Marshal(map[string]string{"thread_id": id})
			if _, err := run(context.Background(), bridge.Command{Method: method, Params: params}, nil); err == nil {
				t.Fatalf("accepted %s %s", method, id)
			}
		}
	}
}

func canonicalTestDir(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCLIReadinessAndScopedList(t *testing.T) {
	root := canonicalTestDir(t)
	link := root + "-link"
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(link) })
	router := &fixtureAgentRouter{listed: []map[string]any{{"id": "agy:in", "cwd": root}, {"id": "agy:out", "cwd": "/other"}}}
	run := agentCommands("/other", nil, router)
	params, _ := json.Marshal(map[string]any{"agent": "antigravity", "workspace": link})
	value, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil || !strings.Contains(string(mustJSON(value)), "agy:in") || strings.Contains(string(mustJSON(value)), "agy:out") {
		t.Fatalf("scoped list: %s %v", mustJSON(value), err)
	}
	params, _ = json.Marshal(map[string]any{"agent": "codex", "workspace": root})
	if _, err := run(context.Background(), bridge.Command{ID: 1, Method: "cli/agents/check", Params: params}, nil); err == nil {
		t.Fatal("public readiness accepted")
	}
	value, err = run(context.Background(), bridge.Command{ID: 2000000000, Method: "cli/agents/check", Params: params}, nil)
	if err != nil || !strings.Contains(string(mustJSON(value)), `"ready":true`) {
		t.Fatalf("codex readiness: %s %v", mustJSON(value), err)
	}
}

type readinessFixture struct {
	fixtureAgentRouter
	called    bool
	workspace string
}

func (r *readinessFixture) Readiness(_ context.Context, workspace string) map[string]any {
	r.called = true
	r.workspace = workspace
	return map[string]any{"id": "antigravity", "ready": true}
}
func TestCLICheckAuthorizationAndCanonicalWorkspace(t *testing.T) {
	root := canonicalTestDir(t)
	link := root + "-link"
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(link) })
	router := &readinessFixture{}
	run := agentCommands("/other", nil, router)
	params, _ := json.Marshal(map[string]any{"agent": "antigravity", "workspace": link})
	if _, err := run(context.Background(), bridge.Command{ID: 1, Method: "cli/agents/check", Params: params}, nil); err == nil || router.called {
		t.Fatal("public client reached probe")
	}
	result, err := run(context.Background(), bridge.Command{ID: 2000000000, Method: "cli/agents/check", Params: params}, nil)
	if err != nil || router.workspace != root || !strings.Contains(string(mustJSON(result)), `"ready":true`) {
		t.Fatalf("result=%s cwd=%s err=%v", mustJSON(result), router.workspace, err)
	}
}

func TestExplicitCodexListCanonicalWorkspace(t *testing.T) {
	root := canonicalTestDir(t)
	link := root + "-link"
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(link) })
	params, _ := json.Marshal(map[string]any{"agent": "codex", "workspace": link})
	codex := func(_ context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != "thread/list" || params.(map[string]any)["cwd"] != root {
			t.Fatalf("wrong request %s %v", method, params)
		}
		return json.Marshal(map[string]any{"data": []any{map[string]any{"id": "one", "cwd": root}}, "nextCursor": nil})
	}
	result, err := agentCommands("/other", codex, &fixtureAgentRouter{})(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil || !strings.Contains(string(mustJSON(result)), `"id":"one"`) {
		t.Fatalf("result=%s err=%v", mustJSON(result), err)
	}
}

func TestExplicitOpenCodeListCanonicalWorkspace(t *testing.T) {
	root := canonicalTestDir(t)
	link := root + "-link"
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(link) })
	state := t.TempDir()
	dir := filepath.Join(state, "opencode")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	records, _ := json.Marshal([]map[string]string{{"id": "oc:in", "native_id": "one", "workspace": root}, {"id": "oc:out", "native_id": "two", "workspace": "/other"}})
	if err := os.WriteFile(filepath.Join(dir, "opencode-threads.json"), records, 0600); err != nil {
		t.Fatal(err)
	}
	oc := opencode.NewRouter(context.Background(), "", "/other", state)
	defer oc.Close()
	params, _ := json.Marshal(map[string]any{"agent": "opencode", "workspace": link})
	result, err := agentCommandsWithOpenCode("/other", nil, &fixtureAgentRouter{}, oc)(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil || !strings.Contains(string(mustJSON(result)), "oc:in") || strings.Contains(string(mustJSON(result)), "oc:out") {
		t.Fatalf("result=%s err=%v", mustJSON(result), err)
	}
}

func TestCombinedListUsesExplicitWorkspaceForAgentChats(t *testing.T) {
	root := canonicalTestDir(t)
	router := &fixtureAgentRouter{listed: []map[string]any{{"id": "agy:in", "cwd": root}, {"id": "agy:out", "cwd": "/other"}}}
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
	}
	params, _ := json.Marshal(map[string]any{"workspace": root})
	result, err := agentCommands("/other", codex, router)(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil || !strings.Contains(string(mustJSON(result)), "agy:in") || strings.Contains(string(mustJSON(result)), "agy:out") {
		t.Fatalf("result=%s err=%v", mustJSON(result), err)
	}
}
