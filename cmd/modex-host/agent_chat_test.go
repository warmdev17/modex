package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/preview"
	modexruntime "github.com/warmdev/modex/internal/runtime"
)

func agentCommands(cwd string, codex bridge.EventCaller, router agentChatRouter, extra ...*opencode.Router) bridge.CommandHandler {
	reg := modexruntime.NewRegistry()
	reg.Register(newCodexAdapterWithHooks(cwd, codex, nil))
	if router != nil {
		reg.Register(newAntigravityAdapter(cwd, router))
	}
	if len(extra) > 0 && extra[0] != nil {
		reg.Register(newOpenCodeAdapter(extra[0]))
	}
	return runtimeRegistryHandlerWithAccountsOrchestrator(cwd, reg, codex, nil, nil, nil, nil, nil, nil, nil, nil)
}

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
	run := agentCommands(canonicalRoot, codex, r, oc)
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
	if !strings.Contains(encoded, `"model":"gemini-4-neon"`) || !strings.Contains(encoded, testHostJSON(workspace)) {
		t.Fatalf("unexpected models response: %s", encoded)
	}
}

func TestGoalRejectsOtherAgentThreads(t *testing.T) {
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		t.Fatal("sent another agent goal to Codex")
		return nil, nil
	}
	run := agentCommands(testHostAbsPath("work"), codex, &fixtureAgentRouter{})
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

func symlinkWorkspaceOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		var errno syscall.Errno
		if os.IsPermission(err) || (runtime.GOOS == "windows" && errors.As(err, &errno) && errno == 1314) {
			t.Skipf("symlink unavailable without privilege: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(link) })
}

func TestCLIReadinessAndScopedList(t *testing.T) {
	root := canonicalTestDir(t)
	link := root + "-link"
	symlinkWorkspaceOrSkip(t, root, link)
	other := testHostAbsPath("other")
	router := &fixtureAgentRouter{listed: []map[string]any{{"id": "agy:in", "cwd": root}, {"id": "agy:out", "cwd": other}}}
	run := agentCommands(other, nil, router)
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
	symlinkWorkspaceOrSkip(t, root, link)
	router := &readinessFixture{}
	run := agentCommands(testHostAbsPath("other"), nil, router)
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
	symlinkWorkspaceOrSkip(t, root, link)
	params, _ := json.Marshal(map[string]any{"agent": "codex", "workspace": link})
	codex := func(_ context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != "thread/list" || params.(map[string]any)["cwd"] != root {
			t.Fatalf("wrong request %s %v", method, params)
		}
		return json.Marshal(map[string]any{"data": []any{map[string]any{"id": "one", "cwd": root}}, "nextCursor": nil})
	}
	result, err := agentCommands(testHostAbsPath("other"), codex, &fixtureAgentRouter{})(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil || !strings.Contains(string(mustJSON(result)), `"id":"one"`) {
		t.Fatalf("result=%s err=%v", mustJSON(result), err)
	}
}

func TestExplicitOpenCodeListCanonicalWorkspace(t *testing.T) {
	root := canonicalTestDir(t)
	link := root + "-link"
	symlinkWorkspaceOrSkip(t, root, link)
	state := t.TempDir()
	dir := filepath.Join(state, "opencode")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	other := testHostAbsPath("other")
	records, _ := json.Marshal([]map[string]string{{"id": "oc:in", "native_id": "one", "workspace": root}, {"id": "oc:out", "native_id": "two", "workspace": other}})
	if err := os.WriteFile(filepath.Join(dir, "opencode-threads.json"), records, 0600); err != nil {
		t.Fatal(err)
	}
	oc := opencode.NewRouter(context.Background(), "", other, state)
	defer oc.Close()
	params, _ := json.Marshal(map[string]any{"agent": "opencode", "workspace": link})
	result, err := agentCommands(other, nil, &fixtureAgentRouter{}, oc)(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil || !strings.Contains(string(mustJSON(result)), "oc:in") || strings.Contains(string(mustJSON(result)), "oc:out") {
		t.Fatalf("result=%s err=%v", mustJSON(result), err)
	}
}

func TestCombinedListUsesExplicitWorkspaceForAgentChats(t *testing.T) {
	root := canonicalTestDir(t)
	other := testHostAbsPath("other")
	router := &fixtureAgentRouter{listed: []map[string]any{{"id": "agy:in", "cwd": root}, {"id": "agy:out", "cwd": other}}}
	codex := func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
	}
	params, _ := json.Marshal(map[string]any{"workspace": root})
	result, err := agentCommands(other, codex, router)(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil || !strings.Contains(string(mustJSON(result)), "agy:in") || strings.Contains(string(mustJSON(result)), "agy:out") {
		t.Fatalf("result=%s err=%v", mustJSON(result), err)
	}
}

func TestOpenCodeExternalDiscoveryAndUnavailableWarning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("private service.json permissions are unix-specific")
	}
	root := canonicalTestDir(t)
	state := canonicalTestDir(t)
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	svcDir := canonicalTestDir(t)
	if err := os.Chmod(svcDir, 0700); err != nil {
		t.Fatal(err)
	}
	secret := "private-oc-pass-987"
	var healthy atomic.Bool
	healthy.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/info":
			_, _ = w.Write([]byte(`{"version":"2.4.3"}`))
		case "/api/session":
			_, _ = w.Write([]byte(`{"data":[{"id":"ses_cli_ext","title":"Desktop OpenCode Chat","location":{"directory":` + string(mustJSON(root)) + `}}],"cursor":{"next":null}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	descPath := filepath.Join(svcDir, "service.json")
	descRaw, _ := json.Marshal(map[string]any{"id": "svc-1", "version": "2.4.3", "url": srv.URL, "password": secret})
	if err := os.WriteFile(descPath, descRaw, 0600); err != nil {
		t.Fatal(err)
	}

	oc := opencode.NewRouter(context.Background(), "missing-opencode", root, state)
	defer oc.Close()
	oc.SetExternalServicePath(descPath)
	run := agentCommands(root, nil, &fixtureAgentRouter{}, oc)

	// 1. Healthy external service adopts external session without warning or secret leakage.
	res, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: json.RawMessage(`{"agent":"opencode","all_workspaces":true}`)}, nil)
	if err != nil {
		t.Fatalf("threads/list opencode failed: %v", err)
	}
	raw := string(mustJSON(res))
	if !strings.Contains(raw, "Desktop OpenCode Chat") || strings.Contains(raw, "discovery_warning") || strings.Contains(raw, secret) || strings.Contains(raw, "ses_cli_ext") {
		t.Fatalf("unexpected discovery list response: %s", raw)
	}

	// 2. When external service becomes unavailable, saved external chat stays listed with opencode_unavailable warning.
	healthy.Store(false)
	res2, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: json.RawMessage(`{"agent":"opencode","all_workspaces":true}`)}, nil)
	if err != nil {
		t.Fatalf("threads/list opencode fallback failed: %v", err)
	}
	raw2 := string(mustJSON(res2))
	if !strings.Contains(raw2, "Desktop OpenCode Chat") || !strings.Contains(raw2, `"discovery_warning":"opencode_unavailable"`) || strings.Contains(raw2, secret) {
		t.Fatalf("unexpected fallback response: %s", raw2)
	}

	// 3. CLI session page parser recognizes opencode_unavailable safely.
	page, err := parseCLISessionPage(cliAgent{ID: "opencode"}, json.RawMessage(`{"data":[{"id":"oc:1","name":"Saved"}],"discovery_warning":"opencode_unavailable"}`))
	if err != nil || !page.DiscoveryUnavailable || cliDiscoveryMessage("opencode") != "OpenCode discovery unavailable." {
		t.Fatalf("CLI parser did not handle opencode_unavailable: page=%+v err=%v", page, err)
	}
	// 4. Loopback endpoint validator accepts 127.0.0.1, localhost, and [::1] while rejecting remote/malformed URLs.
	for _, okURL := range []string{"http://127.0.0.1:49374", "http://localhost:49374", "http://[::1]:49374"} {
		if !preview.ValidLoopbackURL(okURL) {
			t.Fatalf("expected loopback endpoint %q to be valid", okURL)
		}
	}
	for _, badURL := range []string{"https://127.0.0.1:49374", "http://10.0.0.5:49374", "http://user:pass@127.0.0.1:49374", "http://127.0.0.1:49374/api"} {
		if preview.ValidLoopbackURL(badURL) {
			t.Fatalf("expected invalid endpoint %q to be rejected", badURL)
		}
	}
}

func TestAnnotateConversationListTimestampsAndTouchActivity(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(state); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	reg := modexruntime.NewRegistry()
	reg.Register(newCodexAdapterWithHooks("/work", nil, nil))
	reg.Register(newOpenCodeAdapter(nil))
	reg.Register(newClaudeAdapter("/work", nil))

	// Touch one Codex thread to simulate active turn, while leaving another untouched.
	_, _ = convs.EnsureForThread("codex-touched", "codex", "/work", "Touched")
	convs.TouchActivity("codex-touched")

	rawPage := map[string]any{
		"data": []map[string]any{
			{"id": "codex-touched", "cwd": "/work"},
			{"id": "codex-native", "cwd": "/work", "updatedAt": int64(1700000100)},
			{"id": "codex-passive", "cwd": "/work"},
			{"id": "oc:1", "agent": "opencode", "cwd": "/work", "updated_at": int64(1700000200555)},
			{"id": "cc:1", "agent": "claude", "cwd": "/work", "updated_at": int64(1700000300)},
		},
	}
	res := annotateConversationList(context.Background(), convs, nil, reg, "codex", rawPage, nil).(map[string]any)
	items := res["data"].([]map[string]any)

	if extractTimestampMs(items[0]["updated_at_ms"]) <= 0 || extractTimestampMs(items[0]["updated_at"]) <= 0 {
		t.Fatalf("expected TouchActivity to stamp updated_at_ms & updated_at on codex-touched, got %+v", items[0])
	}
	if items[1]["updated_at_ms"] != int64(1700000100000) || items[1]["updated_at"] != int64(1700000100) {
		t.Fatalf("expected Codex updatedAt seconds normalized to updated_at_ms & updated_at, got %+v", items[1])
	}
	if _, hasTs := items[2]["updated_at_ms"]; hasTs {
		t.Fatalf("passive EnsureBatch must NOT fabricate updated_at_ms: %+v", items[2])
	}
	if items[3]["updated_at_ms"] != int64(1700000200555) || items[3]["updated_at"] != int64(1700000200555) {
		t.Fatalf("expected OpenCode ms unit preserved cleanly, got %+v", items[3])
	}
	if items[4]["updated_at_ms"] != int64(1700000300000) || items[4]["updated_at"] != int64(1700000300) {
		t.Fatalf("expected Claude seconds normalized cleanly, got %+v", items[4])
	}
}

func TestAgentChatPagePreservesRecencyPastPageOne(t *testing.T) {
	listed := make([]map[string]any, 0, 25)
	for i := 0; i < 24; i++ {
		listed = append(listed, map[string]any{
			"id":            fmt.Sprintf("agy:00-%02d", i),
			"cwd":           "/work",
			"agent":         "antigravity",
			"updated_at_ms": int64(1700000000000 + i*1000),
		})
	}
	// Lexicographically largest UUID is ALSO the most recently updated thread.
	listed = append(listed, map[string]any{
		"id":            "agy:zzz-newest",
		"cwd":           "/work",
		"agent":         "antigravity",
		"updated_at_ms": int64(1700000999000),
	})
	router := &fixtureAgentRouter{listed: listed}
	run := agentCommands("/work", nil, router)

	firstRaw, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: json.RawMessage(`{"agent":"antigravity","limit":20}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var firstPage struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Next *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(mustJSON(firstRaw), &firstPage); err != nil {
		t.Fatal(err)
	}
	if len(firstPage.Data) != 20 || firstPage.Data[0].ID != "agy:zzz-newest" || firstPage.Data[1].ID != "agy:00-23" || firstPage.Next == nil {
		t.Fatalf("expected newest high-UUID thread first on page 1, got len=%d first=%+v next=%v", len(firstPage.Data), firstPage.Data[:2], firstPage.Next)
	}

	params, _ := json.Marshal(map[string]any{"agent": "antigravity", "limit": 20, "cursor": *firstPage.Next})
	secondRaw, err := run(context.Background(), bridge.Command{Method: "threads/list", Params: params}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var secondPage struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Next *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(mustJSON(secondRaw), &secondPage); err != nil {
		t.Fatal(err)
	}
	if len(secondPage.Data) != 5 || secondPage.Data[0].ID != "agy:00-04" || secondPage.Data[4].ID != "agy:00-00" || secondPage.Next != nil {
		t.Fatalf("expected remaining 5 oldest threads on page 2, got %+v", secondPage)
	}
}
