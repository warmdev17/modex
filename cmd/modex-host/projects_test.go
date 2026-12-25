package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/antigravity"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/projects"
	"github.com/warmdev/modex/internal/runtime"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestUnifiedHostModexProjectLifecycleAndCodexDecoupling(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	codexExistingDir := filepath.Join(t.TempDir(), "codex-existing")
	if err := os.MkdirAll(codexExistingDir, 0755); err != nil {
		t.Fatal(err)
	}
	codexExistingCanon, _ := hoststate.CanonicalPath(codexExistingDir)

	var mu sync.Mutex
	var lastCodexThreadStart map[string]any
	codexProjectCreateCalled := false
	codexThreads := map[string]map[string]any{}
	codexDeletedThreads := []string{}

	codexCall := func(_ context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "project/list":
			return mustJSON(map[string]any{
				"data": []map[string]any{{
					"id":    "cx-proj-1",
					"name":  "Codex Existing",
					"roots": []map[string]string{{"path": codexExistingCanon}},
				}},
				"nextCursor": nil,
			}), nil
		case "project/create":
			codexProjectCreateCalled = true
			return nil, os.ErrInvalid
		case "thread/start":
			p, _ := params.(map[string]any)
			lastCodexThreadStart = p
			cwd, _ := p["cwd"].(string)
			tid := "cx-thread-1"
			if pid, ok := p["projectId"]; ok && pid == "cx-proj-1" {
				tid = "cx-thread-native"
			}
			thread := map[string]any{"id": tid, "cwd": cwd}
			if pid, ok := p["projectId"]; ok && pid != nil {
				thread["projectId"] = pid
			}
			codexThreads[tid] = thread
			return mustJSON(map[string]any{"thread": thread}), nil
		case "thread/list":
			items := make([]map[string]any, 0, len(codexThreads))
			for _, th := range codexThreads {
				items = append(items, th)
			}
			return mustJSON(map[string]any{
				"data":       items,
				"nextCursor": nil,
			}), nil
		case "thread/read":
			p, _ := params.(map[string]any)
			tid, _ := p["threadId"].(string)
			th, ok := codexThreads[tid]
			if !ok {
				return nil, errors.New("thread not found")
			}
			return mustJSON(map[string]any{"thread": th}), nil
		case "thread/delete":
			p, _ := params.(map[string]any)
			tid, _ := p["threadId"].(string)
			delete(codexThreads, tid)
			codexDeletedThreads = append(codexDeletedThreads, tid)
			return json.RawMessage(`{}`), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}

	pm := projects.NewManager(projStore, newCodexProjectProvider(t.TempDir(), codexCall))
	reg := runtime.NewRegistry()
	reg.Register(newCodexAdapterWithHooks(t.TempDir(), codexCall, nil))
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(t.TempDir(), reg, codexCall, convs, nil, nil, nil, pm, nil, nil, nil)

	// 1. Create a brand new project folder + git init through Modex (must NOT call Codex project/create!).
	newTarget := filepath.Join(t.TempDir(), "nested", "my-demo")
	createParams, _ := json.Marshal(map[string]any{
		"name":            "My Demo",
		"workspace":       newTarget,
		"idempotency_key": "req-1",
		"create_dir":      true,
		"init_git":        true,
	})
	rawCreated, err := handler(context.Background(), bridge.Command{ID: 1, Method: "projects/create", Params: createParams}, nil)
	if err != nil {
		t.Fatalf("projects/create failed: %v", err)
	}
	if codexProjectCreateCalled {
		t.Fatalf("projects/create must not delegate to Codex")
	}
	var created struct {
		Project struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Source    string `json:"source"`
			IsGitRepo bool   `json:"is_git_repo"`
			Roots     []struct {
				Path string `json:"path"`
			} `json:"roots"`
		} `json:"project"`
	}
	if err := json.Unmarshal(mustJSON(rawCreated), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Project.ID, "proj_") || !created.Project.IsGitRepo || len(created.Project.Roots) != 1 {
		t.Fatalf("unexpected create result: %+v", created)
	}
	createdRoot := created.Project.Roots[0].Path
	if hoststate.IsStandaloneWorkspace(createdRoot) {
		t.Fatalf("newly created project must not be treated as standalone")
	}

	// 2. Start a Codex thread using a symlinked workspace path -> canonicalized cwd, project_id stripped upstream, response annotated!
	symlinkParent := filepath.Join(t.TempDir(), "link-to-demo")
	if err := os.Symlink(createdRoot, symlinkParent); err != nil {
		t.Fatal(err)
	}
	startParams, _ := json.Marshal(map[string]any{
		"workspace":  symlinkParent,
		"project_id": created.Project.ID,
	})
	rawStarted, err := handler(context.Background(), bridge.Command{ID: 2, Method: "threads/start", Params: startParams}, nil)
	if err != nil {
		t.Fatalf("threads/start for Codex on Modex project failed: %v", err)
	}
	if _, leaked := lastCodexThreadStart["projectId"]; leaked {
		t.Fatalf("Modex proj_* projectId leaked into Codex thread/start: %+v", lastCodexThreadStart)
	}
	if lastCodexThreadStart["cwd"] != createdRoot {
		t.Fatalf("Codex thread/start cwd=%v want canonical %q", lastCodexThreadStart["cwd"], createdRoot)
	}
	// Regression (#5): null project_id is tolerated consistently across runtimes.
	nullStartParams, _ := json.Marshal(map[string]any{"workspace": createdRoot, "project_id": nil})
	if _, err := handler(context.Background(), bridge.Command{ID: 20, Method: "threads/start", Params: nullStartParams}, nil); err != nil {
		t.Fatalf("threads/start with null project_id failed: %v", err)
	}
	var started struct {
		Thread map[string]any `json:"thread"`
	}
	if err := json.Unmarshal(mustJSON(rawStarted), &started); err != nil {
		t.Fatal(err)
	}
	if started.Thread["projectId"] != created.Project.ID {
		t.Fatalf("threads/start response missing Modex projectId: %+v", started.Thread)
	}

	// 3. threads/list annotates Modex projectId onto the Codex thread.
	rawListed, err := handler(context.Background(), bridge.Command{ID: 3, Method: "threads/list", Params: json.RawMessage(`{"all_workspaces":true}`)}, nil)
	if err != nil {
		t.Fatalf("threads/list failed: %v", err)
	}
	if !strings.Contains(string(mustJSON(rawListed)), `"`+created.Project.ID+`"`) {
		t.Fatalf("expected threads/list to include Modex projectId %s, got %s", created.Project.ID, mustJSON(rawListed))
	}

	// 4. Starting a Codex thread in a Codex-native project STILL forwards projectId to Codex.
	startCodexNative, _ := json.Marshal(map[string]any{
		"workspace":  codexExistingCanon,
		"project_id": "cx-proj-1",
	})
	if _, err := handler(context.Background(), bridge.Command{ID: 4, Method: "threads/start", Params: startCodexNative}, nil); err != nil {
		t.Fatalf("threads/start for Codex-native project failed: %v", err)
	}
	if lastCodexThreadStart["projectId"] != "cx-proj-1" {
		t.Fatalf("expected Codex-native projectId forwarded, got %+v", lastCodexThreadStart)
	}

	// 5. Delete Modex project -> deletes threads belonging to that project (keeps other projects' threads & workspace folder on disk!).
	delParams, _ := json.Marshal(map[string]any{"project_id": created.Project.ID, "confirm": true})
	rawDeleted, err := handler(context.Background(), bridge.Command{ID: 5, Method: "projects/delete", Params: delParams}, nil)
	if err != nil {
		t.Fatalf("projects/delete failed: %v", err)
	}
	if info, statErr := os.Stat(createdRoot); statErr != nil || !info.IsDir() {
		t.Fatalf("projects/delete must preserve workspace folder on disk")
	}
	if !strings.Contains(string(mustJSON(rawDeleted)), `"cx-thread-1"`) {
		t.Fatalf("projects/delete response missing deleted thread cx-thread-1: %s", mustJSON(rawDeleted))
	}
	mu.Lock()
	deletedSnapshot := append([]string(nil), codexDeletedThreads...)
	mu.Unlock()
	if len(deletedSnapshot) != 1 || deletedSnapshot[0] != "cx-thread-1" {
		t.Fatalf("expected only cx-thread-1 deleted, got %+v", deletedSnapshot)
	}
	rawListedAfter, err := handler(context.Background(), bridge.Command{ID: 6, Method: "threads/list", Params: json.RawMessage(`{"all_workspaces":true}`)}, nil)
	if err != nil {
		t.Fatalf("threads/list after delete failed: %v", err)
	}
	listedAfterStr := string(mustJSON(rawListedAfter))
	if strings.Contains(listedAfterStr, `"cx-thread-1"`) || strings.Contains(listedAfterStr, `"`+created.Project.ID+`"`) {
		t.Fatalf("deleted thread or projectId still listed: %s", listedAfterStr)
	}
	if !strings.Contains(listedAfterStr, `"cx-thread-native"`) {
		t.Fatalf("unrelated project's thread was deleted: %s", listedAfterStr)
	}

	// 6. Checkpoints sanity: verify newly created project dir supports shadow checkpoint capture.
	if checkpoint.GitAvailable() {
		cpStore, err := checkpoint.OpenGitStore(filepath.Join(stateDir, "checkpoints"))
		if err != nil {
			t.Fatalf("OpenGitStore: %v", err)
		}
		if err := os.WriteFile(filepath.Join(createdRoot, "hello.txt"), []byte("v1\n"), 0644); err != nil {
			t.Fatal(err)
		}
		cp, err := cpStore.CaptureBefore(context.Background(), execution.TurnEvent{
			ThreadID:  "cx-thread-1",
			TurnID:    "turn-1",
			Runtime:   "codex",
			Workspace: createdRoot,
		})
		if err != nil || cp.ID == "" {
			t.Fatalf("checkpoint CaptureBefore on new project failed: cp=%+v err=%v", cp, err)
		}
	}
}

func TestStandaloneOpenCodeBridgeSupportsModexProjects(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODEX_AGENT_STATE_DIR", stateDir)

	var createdSessionDir string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/project":
			_ = json.NewEncoder(w).Encode([]any{})
		case r.Method == http.MethodGet && r.URL.Path == "/api/config":
			_ = json.NewEncoder(w).Encode([]any{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			var body struct {
				Location struct {
					Directory string `json:"directory"`
				} `json:"location"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			createdSessionDir = body.Location.Directory
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"id":        "oc-sess-1",
					"projectID": "oc-internal-hash",
					"location":  map[string]any{"directory": createdSessionDir},
					"title":     "New OC chat",
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/oc-sess-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"id":        "oc-sess-1",
					"projectID": "oc-internal-hash",
					"location":  map[string]any{"directory": createdSessionDir},
					"title":     "New OC chat",
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/oc-sess-1/message":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	client := opencode.NewClient(srv.URL, srv.Client(), t.TempDir())
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	pm := projects.NewManager(projStore, newOpenCodeClientProjectProvider(client))
	intercept := newOpenCodeProjectInterceptorWithActivity(pm, t.TempDir(), func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		return client.Call(ctx, method, params, emit)
	}, nil, nil)

	target := filepath.Join(t.TempDir(), "oc-created")
	inBuf := bytes.NewBuffer(nil)
	outBuf := bytes.NewBuffer(nil)

	c1, _ := json.Marshal(map[string]any{
		"id":     1,
		"method": "projects/create",
		"params": map[string]any{
			"name":            "OC Created",
			"workspace":       target,
			"idempotency_key": "oc-k1",
			"create_dir":      true,
			"init_git":        true,
		},
	})
	inBuf.Write(c1)
	inBuf.WriteByte('\n')

	writer := opencode.NewWriter(outBuf)
	if err := opencode.ServeEventsWithInterceptor(context.Background(), inBuf, t.TempDir(), client.Call, writer, nil, intercept); err != nil {
		t.Fatalf("ServeEventsWithInterceptor create: %v", err)
	}
	var createResp struct {
		ID     int `json:"id"`
		Result struct {
			Project struct {
				ID    string `json:"id"`
				Roots []struct {
					Path string `json:"path"`
				} `json:"roots"`
			} `json:"project"`
		} `json:"result"`
		Error *struct{ Message string } `json:"error"`
	}
	var sawProjectCreatedEvent bool
	scOut := bufio.NewScanner(bytes.NewReader(outBuf.Bytes()))
	for scOut.Scan() {
		line := bytes.TrimSpace(scOut.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev struct {
			Event  string `json:"event"`
			Params struct {
				Action string `json:"action"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.Event != "" {
			if ev.Event == "threads/updated" && ev.Params.Action == "project_created" {
				sawProjectCreatedEvent = true
			}
			continue
		}
		if err := json.Unmarshal(line, &createResp); err != nil {
			t.Fatalf("unexpected standalone create line %s: %v", string(line), err)
		}
	}
	if !sawProjectCreatedEvent || createResp.Error != nil || !strings.HasPrefix(createResp.Result.Project.ID, "proj_") {
		t.Fatalf("unexpected standalone create output (%v): %s", sawProjectCreatedEvent, outBuf.String())
	}

	// Start OpenCode thread inside Modex project (must not fail created.ProjectID != proj_*!).
	inBuf.Reset()
	outBuf.Reset()
	c2, _ := json.Marshal(map[string]any{
		"id":     2,
		"method": "threads/start",
		"params": map[string]any{
			"workspace":  createResp.Result.Project.Roots[0].Path,
			"project_id": createResp.Result.Project.ID,
		},
	})
	inBuf.Write(c2)
	inBuf.WriteByte('\n')
	writer2 := opencode.NewWriter(outBuf)
	if err := opencode.ServeEventsWithInterceptor(context.Background(), inBuf, t.TempDir(), client.Call, writer2, nil, intercept); err != nil {
		t.Fatalf("ServeEventsWithInterceptor start: %v", err)
	}
	if !strings.Contains(outBuf.String(), `"projectId":"`+createResp.Result.Project.ID+`"`) {
		t.Fatalf("expected Modex projectId stamped on standalone OC thread/start, got %s", outBuf.String())
	}

	// Regression (#2): threads/resume and threads/read in standalone OpenCode must annotate Modex projectId
	// instead of leaking OpenCode's internal hash ("oc-internal-hash").
	for idx, method := range []string{"threads/resume", "threads/read"} {
		inBuf.Reset()
		outBuf.Reset()
		req, _ := json.Marshal(map[string]any{
			"id":     3 + idx,
			"method": method,
			"params": map[string]any{
				"thread_id": "oc-sess-1",
				"workspace": createResp.Result.Project.Roots[0].Path,
			},
		})
		inBuf.Write(req)
		inBuf.WriteByte('\n')
		w := opencode.NewWriter(outBuf)
		if err := opencode.ServeEventsWithInterceptor(context.Background(), inBuf, t.TempDir(), client.Call, w, nil, intercept); err != nil {
			t.Fatalf("ServeEventsWithInterceptor %s: %v", method, err)
		}
		if !strings.Contains(outBuf.String(), `"projectId":"`+createResp.Result.Project.ID+`"`) || strings.Contains(outBuf.String(), `"oc-internal-hash"`) {
			t.Fatalf("standalone OC %s did not preserve Modex projectId: %s", method, outBuf.String())
		}
	}
}

func TestSupervisorWireCreateListDeleteProject(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	childInR, childInW := io.Pipe()
	childOutR, childOutW := io.Pipe()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	pm := projects.NewManager(projStore)
	reg := runtime.NewRegistry()
	reg.Register(newCodexAdapterWithHooks(t.TempDir(), func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method == "thread/list" {
			return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
		}
		return json.RawMessage(`{}`), nil
	}, nil))
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(t.TempDir(), reg, nil, nil, nil, nil, nil, pm, nil, nil, nil)

	go func() {
		_ = bridge.ServeCommands(ctx, childInR, childOutW, handler)
		_ = childOutW.Close()
	}()

	srv := supervisor.NewServer(ctx, "tok", "inst-1", childInW, cancel)
	srv.Backend = "codex"
	srv.Capabilities = readyCapabilities("codex")
	go func() {
		sc := bufio.NewScanner(childOutR)
		for sc.Scan() {
			_ = srv.Publish(json.RawMessage(sc.Bytes()))
		}
	}()

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr == nil {
			srv.Handle(conn)
		}
	}()

	conn, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	sc := bufio.NewScanner(conn)
	writeLine := func(v any) {
		b, _ := json.Marshal(v)
		if _, err := conn.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	readMsg := func() map[string]any {
		if !sc.Scan() {
			t.Fatalf("unexpected EOF from supervisor: %v", sc.Err())
		}
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	readReply := func(wantID int) (map[string]any, []string) {
		var syncActions []string
		for {
			env := readMsg()
			msg, _ := env["message"].(map[string]any)
			if evName, _ := msg["event"].(string); evName != "" {
				if evName == "threads/updated" {
					if params, _ := msg["params"].(map[string]any); params != nil {
						if act, _ := params["action"].(string); act != "" {
							syncActions = append(syncActions, act)
						}
					}
				}
				continue
			}
			if id, ok := msg["id"].(float64); ok && int(id) == wantID {
				return env, syncActions
			}
			t.Fatalf("unexpected supervisor wire frame while waiting for id=%d: %+v", wantID, env)
		}
	}

	writeLine(map[string]any{"token": "tok", "cursor": 0})
	ready := readMsg()
	if ready["ready"] != true {
		t.Fatalf("expected ready frame, got %+v", ready)
	}

	target := filepath.Join(t.TempDir(), "wire-proj")
	writeLine(map[string]any{
		"id":     10,
		"method": "projects/create",
		"params": map[string]any{
			"name":            "Wire Proj",
			"workspace":       target,
			"idempotency_key": "wire-k1",
			"create_dir":      true,
			"init_git":        true,
		},
	})
	env1, sync1 := readReply(10)
	msg1, _ := env1["message"].(map[string]any)
	res1, _ := msg1["result"].(map[string]any)
	proj1, _ := res1["project"].(map[string]any)
	projID, _ := proj1["id"].(string)
	if !strings.HasPrefix(projID, "proj_") || len(sync1) != 1 || sync1[0] != "project_created" {
		t.Fatalf("wire projects/create failed: env=%+v sync=%v", env1, sync1)
	}

	writeLine(map[string]any{"id": 11, "method": "projects/list", "params": map[string]any{"limit": 100}})
	env2, _ := readReply(11)
	raw2, _ := json.Marshal(env2)
	if !strings.Contains(string(raw2), projID) || !strings.Contains(string(raw2), "default_projects_dir") {
		t.Fatalf("wire projects/list missing project or default_projects_dir: %s", raw2)
	}

	writeLine(map[string]any{"id": 12, "method": "projects/delete", "params": map[string]any{"project_id": projID, "confirm": true}})
	env3, sync3 := readReply(12)
	raw3, _ := json.Marshal(env3)
	if !strings.Contains(string(raw3), `"deleted":true`) || len(sync3) != 1 || sync3[0] != "project_deleted" {
		t.Fatalf("wire projects/delete failed: env=%s sync=%v", raw3, sync3)
	}
}

type fakeCascadeAdapter struct {
	id           string
	prefix       string
	supportsArch bool
	mu           sync.Mutex
	threads      map[string]map[string]any
	archived     map[string]bool
	dependents   map[string]string // parent -> dependent child
	deleted      []string
	busyIDs      map[string]bool
}

func (f *fakeCascadeAdapter) Descriptor() runtime.Descriptor {
	return runtime.Descriptor{
		ID:                   f.id,
		Label:                f.id,
		SupportsArchivedList: f.supportsArch,
		AttachOrder:          20,
	}
}
func (f *fakeCascadeAdapter) Readiness(context.Context, string) map[string]any { return nil }
func (f *fakeCascadeAdapter) Warmup()                                          {}
func (f *fakeCascadeAdapter) Close()                                           {}
func (f *fakeCascadeAdapter) MatchesThread(id string) bool                     { return strings.HasPrefix(id, f.prefix) }
func (f *fakeCascadeAdapter) IsSubagentThread(string) bool                     { return false }
func (f *fakeCascadeAdapter) MatchesDecision(string) bool                      { return false }
func (f *fakeCascadeAdapter) PrepareDiscovery(map[string]json.RawMessage, string) (string, func(context.Context, bool) (any, error)) {
	return "", nil
}
func (f *fakeCascadeAdapter) ListModels(context.Context, string, map[string]json.RawMessage, func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []any{}}, nil
}
func (f *fakeCascadeAdapter) ListThreads(_ context.Context, params map[string]json.RawMessage, _ string, _ func(string, json.RawMessage)) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var wantArch bool
	if raw, ok := params["archived"]; ok {
		_ = json.Unmarshal(raw, &wantArch)
	}
	var out []map[string]any
	for id, th := range f.threads {
		if f.archived[id] != wantArch {
			continue
		}
		cp := make(map[string]any, len(th))
		for k, v := range th {
			cp[k] = v
		}
		out = append(out, cp)
	}
	return map[string]any{"data": out, "next_cursor": nil}, nil
}
func (f *fakeCascadeAdapter) Handle(_ context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, bool, error) {
	if cmd.Method != "threads/delete" {
		return nil, false, nil
	}
	var p struct {
		ThreadID string `json:"thread_id"`
		Confirm  bool   `json:"confirm"`
	}
	if err := json.Unmarshal(cmd.Params, &p); err != nil || !p.Confirm || p.ThreadID == "" {
		return nil, true, errors.New("delete requires explicit confirmation")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.threads[p.ThreadID]; !ok {
		return nil, true, errors.New("thread not found")
	}
	if f.busyIDs[p.ThreadID] {
		return nil, true, errors.New("session busy")
	}
	if dep, ok := f.dependents[p.ThreadID]; ok {
		if _, exists := f.threads[dep]; exists {
			return nil, true, errors.New("Codex request failed: thread_has_dependents")
		}
	}
	delete(f.threads, p.ThreadID)
	delete(f.archived, p.ThreadID)
	f.deleted = append(f.deleted, p.ThreadID)
	return map[string]any{}, true, nil
}

func TestDeleteProjectCascadesAcrossRuntimesArchivedForksAndGuards(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	rootBase := t.TempDir()
	parentDir := filepath.Join(rootBase, "parent")
	childDir := filepath.Join(parentDir, "nested-child")
	otherDir := filepath.Join(rootBase, "other")
	for _, d := range []string{parentDir, childDir, otherDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	parentProj, err := projStore.Create(context.Background(), projects.CreateOptions{Name: "Parent", Workspace: parentDir, IdempotencyKey: "p1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	childProj, err := projStore.Create(context.Background(), projects.CreateOptions{Name: "Child", Workspace: childDir, IdempotencyKey: "p2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	otherProj, err := projStore.Create(context.Background(), projects.CreateOptions{Name: "Other", Workspace: otherDir, IdempotencyKey: "p3"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = childProj
	_ = otherProj

	pRoot := parentProj.Project.Root
	cRoot := childProj.Project.Root
	oRoot := otherProj.Project.Root

	codexAd := &fakeCascadeAdapter{
		id: "codex", prefix: "cx:", supportsArch: true,
		threads: map[string]map[string]any{
			"cx:parent-fork-base": {"id": "cx:parent-fork-base", "cwd": pRoot, "agent": "codex"},
			"cx:parent-fork-leaf": {"id": "cx:parent-fork-leaf", "cwd": pRoot, "agent": "codex"},
			"cx:parent-archived":  {"id": "cx:parent-archived", "cwd": pRoot, "agent": "codex"},
			"cx:child-keep":       {"id": "cx:child-keep", "cwd": cRoot, "agent": "codex"},
			"cx:other-keep":       {"id": "cx:other-keep", "cwd": oRoot, "agent": "codex"},
			"cx:standalone-keep":  {"id": "cx:standalone-keep", "cwd": pRoot, "projectless": true, "agent": "codex"},
		},
		archived:   map[string]bool{"cx:parent-archived": true},
		dependents: map[string]string{"cx:parent-fork-base": "cx:parent-fork-leaf"},
		busyIDs:    map[string]bool{},
	}
	agyAd := &fakeCascadeAdapter{
		id: "antigravity", prefix: "agy:", supportsArch: true,
		threads: map[string]map[string]any{
			"agy:p-1":     {"id": "agy:p-1", "cwd": pRoot, "agent": "antigravity"},
			"agy:p-arch":  {"id": "agy:p-arch", "cwd": pRoot, "agent": "antigravity"},
			"agy:other-1": {"id": "agy:other-1", "cwd": oRoot, "agent": "antigravity"},
		},
		archived: map[string]bool{"agy:p-arch": true},
		busyIDs:  map[string]bool{},
	}
	ocAd := &fakeCascadeAdapter{
		id: "opencode", prefix: "oc:", supportsArch: false,
		threads: map[string]map[string]any{
			"oc:p-1": {"id": "oc:p-1", "cwd": pRoot, "agent": "opencode"},
		},
		archived: map[string]bool{},
		busyIDs:  map[string]bool{},
	}

	_, _ = convs.EnsureForThread("agy:p-1", "antigravity", pRoot, "Agy")
	_ = convs.SetProjectID("agy:p-1", parentProj.Project.ID)
	_, _ = convs.EnsureForThread("oc:p-1", "opencode", pRoot, "OC")
	_ = convs.SetProjectID("oc:p-1", parentProj.Project.ID)

	pm := projects.NewManager(projStore)
	reg := runtime.NewRegistry()
	reg.Register(codexAd)
	reg.Register(agyAd)
	reg.Register(ocAd)
	coord := execution.NewCoordinator()
	pendingID := ""
	hasPending := func(tid string) bool { return pendingID != "" && tid == pendingID }

	handler := runtimeRegistryHandlerWithAccountsOrchestrator(rootBase, reg, nil, convs, coord, nil, hasPending, pm, nil, nil, nil)

	// 1. Busy session in Coordinator rejects BEFORE deleting anything.
	coord.StartInWorkspace("agy:p-1", "antigravity", "turn-1", pRoot, time.Now())
	delParams, _ := json.Marshal(map[string]any{"project_id": parentProj.Project.ID, "confirm": true})
	if _, err := handler(context.Background(), bridge.Command{ID: 1, Method: "projects/delete", Params: delParams}, nil); err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("expected active-turn rejection, got err=%v", err)
	}
	if !pm.KnowsProject(parentProj.Project.ID) || len(codexAd.deleted) != 0 || len(agyAd.deleted) != 0 || len(ocAd.deleted) != 0 {
		t.Fatalf("busy rejection must fail closed without deleting project or threads")
	}
	coord.Complete("agy:p-1", "turn-1", "completed")

	// 2. Pending decision rejects BEFORE deleting anything.
	pendingID = "oc:p-1"
	if _, err := handler(context.Background(), bridge.Command{ID: 2, Method: "projects/delete", Params: delParams}, nil); err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("expected pending-decision rejection, got err=%v", err)
	}
	if !pm.KnowsProject(parentProj.Project.ID) || len(ocAd.deleted) != 0 {
		t.Fatalf("pending-decision rejection must fail closed")
	}
	pendingID = ""

	// 3. External fork dependency outside the project fails closed and keeps the project intact.
	codexAd.mu.Lock()
	codexAd.dependents["cx:parent-fork-leaf"] = "cx:other-keep"
	codexAd.mu.Unlock()
	if _, err := handler(context.Background(), bridge.Command{ID: 3, Method: "projects/delete", Params: delParams}, nil); err == nil {
		t.Fatalf("expected failure when project thread has external fork dependent")
	}
	if !pm.KnowsProject(parentProj.Project.ID) {
		t.Fatalf("project must stay present when not all conversations could be deleted")
	}
	codexAd.mu.Lock()
	delete(codexAd.dependents, "cx:parent-fork-leaf")
	codexAd.mu.Unlock()

	// 4. Retry succeeds cleanly: deletes remaining parent-project threads (including fork chain + archived + all runtimes),
	// preserves nested child project, other project, projectless standalone thread, and folder on disk!
	rawRes, err := handler(context.Background(), bridge.Command{ID: 4, Method: "projects/delete", Params: delParams}, nil)
	if err != nil {
		t.Fatalf("retry projects/delete failed: %v", err)
	}
	var res struct {
		Deleted        bool     `json:"deleted"`
		ProjectID      string   `json:"project_id"`
		DeletedThreads []string `json:"deleted_threads"`
	}
	if err := json.Unmarshal(mustJSON(rawRes), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Deleted || res.ProjectID != parentProj.Project.ID {
		t.Fatalf("unexpected delete result: %+v", res)
	}
	if pm.KnowsProject(parentProj.Project.ID) {
		t.Fatalf("parent project should be deleted")
	}
	for _, mustStay := range []string{"cx:child-keep", "cx:other-keep", "cx:standalone-keep"} {
		if _, ok := codexAd.threads[mustStay]; !ok {
			t.Fatalf("thread %s must NOT be deleted when deleting parent project", mustStay)
		}
	}
	if _, ok := agyAd.threads["agy:other-1"]; !ok {
		t.Fatalf("other project's Antigravity thread must NOT be deleted")
	}
	for _, mustGo := range []string{"cx:parent-fork-base", "cx:parent-fork-leaf", "cx:parent-archived"} {
		if _, ok := codexAd.threads[mustGo]; ok {
			t.Fatalf("parent project thread %s was not deleted", mustGo)
		}
	}
	if _, ok := agyAd.threads["agy:p-1"]; ok {
		t.Fatalf("parent project Antigravity active thread was not deleted")
	}
	if _, ok := agyAd.threads["agy:p-arch"]; ok {
		t.Fatalf("parent project Antigravity archived thread was not deleted")
	}
	if _, ok := ocAd.threads["oc:p-1"]; ok {
		t.Fatalf("parent project OpenCode thread was not deleted")
	}
	if len(convs.ByProjectID(parentProj.Project.ID)) != 0 {
		t.Fatalf("conversation store still holds records for deleted project")
	}
	if info, err := os.Stat(parentDir); err != nil || !info.IsDir() {
		t.Fatalf("projects/delete must preserve workspace folder on disk")
	}
}

func TestDeleteProjectRealAntigravityArchivedAndRemovedFolder(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	rootBase := t.TempDir()
	projDir := filepath.Join(rootBase, "agy-gone-dir")
	otherDir := filepath.Join(rootBase, "agy-keep-dir")
	for _, d := range []string{projDir, otherDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	created, err := projStore.Create(context.Background(), projects.CreateOptions{
		Name: "Agy Proj", Workspace: projDir, IdempotencyKey: "agy-del-1",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	otherCanon, err := hoststate.CanonicalPath(otherDir)
	if err != nil {
		t.Fatal(err)
	}
	// Seed real Antigravity state with an active chat, an archived chat (NOT in conversations.json!),
	// and an unrelated project's chat.
	records := []map[string]any{
		{"id": "agy:p-active", "native_id": "nat-active", "workspace": created.Project.Root},
		{"id": "agy:p-archived", "native_id": "nat-archived", "workspace": created.Project.Root, "archived": true},
		{"id": "agy:other", "native_id": "nat-other", "workspace": otherCanon},
	}
	rawRecords, _ := json.Marshal(records)
	if err := os.WriteFile(filepath.Join(stateDir, "antigravity-threads.json"), rawRecords, 0600); err != nil {
		t.Fatal(err)
	}
	// Delete the project directory on disk BEFORE invoking projects/delete (orphaned project cleanup).
	if err := os.RemoveAll(projDir); err != nil {
		t.Fatal(err)
	}

	agyRouter := antigravity.New(context.Background(), "missing-agy", otherCanon, stateDir)
	defer agyRouter.Close()

	reg := runtime.NewRegistry()
	reg.Register(newAntigravityAdapter(otherCanon, agyRouter))
	pm := projects.NewManager(projStore)
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(otherCanon, reg, nil, nil, execution.NewCoordinator(), nil, nil, pm, nil, nil, nil)

	delParams, _ := json.Marshal(map[string]any{"project_id": created.Project.ID, "confirm": true})
	rawRes, err := handler(context.Background(), bridge.Command{ID: 1, Method: "projects/delete", Params: delParams}, nil)
	if err != nil {
		t.Fatalf("projects/delete failed for real Antigravity archived + removed folder: %v", err)
	}
	var res struct {
		Deleted        bool     `json:"deleted"`
		DeletedThreads []string `json:"deleted_threads"`
	}
	if err := json.Unmarshal(mustJSON(rawRes), &res); err != nil {
		t.Fatal(err)
	}
	deletedSet := map[string]bool{}
	for _, id := range res.DeletedThreads {
		deletedSet[id] = true
	}
	if !res.Deleted || !deletedSet["agy:p-active"] || !deletedSet["agy:p-archived"] || deletedSet["agy:other"] {
		t.Fatalf("unexpected real Antigravity cascade deleted_threads: %+v", res)
	}
	if len(agyRouter.ThreadsFiltered(true)) != 0 {
		t.Fatalf("archived Antigravity thread survived project deletion: %+v", agyRouter.ThreadsFiltered(true))
	}
	remaining := agyRouter.ThreadsFiltered(false)
	if len(remaining) != 1 || remaining[0]["id"] != "agy:other" {
		t.Fatalf("expected only agy:other to remain, got %+v", remaining)
	}
}

func TestDeleteProjectCodexStaleNotFoundAndExternalActivePreflight(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	projDir := filepath.Join(t.TempDir(), "codex-proj")
	if err := os.MkdirAll(projDir, 0755); err != nil {
		t.Fatal(err)
	}
	created, err := projStore.Create(context.Background(), projects.CreateOptions{
		Name: "Codex Proj", Workspace: projDir, IdempotencyKey: "cx-edge-1",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Stale record in conversations.json whose Codex thread was already deleted externally.
	_, _ = convs.EnsureForThread("cx-stale", "codex", created.Project.Root, "Stale")
	_ = convs.SetProjectID("cx-stale", created.Project.ID)

	var mu sync.Mutex
	externalActive := true
	deleted := []string{}
	liveThreads := map[string]map[string]any{
		"cx-idle": {
			"id": "cx-idle", "cwd": created.Project.Root, "status": map[string]any{"type": "idle"}, "turns": []any{},
		},
		"cx-busy": {
			"id": "cx-busy", "cwd": created.Project.Root, "status": map[string]any{"type": "active"}, "turns": []any{},
		},
	}
	codexCall := func(_ context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "thread/list":
			p, _ := params.(map[string]any)
			if arch, _ := p["archived"].(bool); arch {
				return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
			}
			var items []map[string]any
			for id, item := range liveThreads {
				cp := make(map[string]any, len(item))
				for k, v := range item {
					cp[k] = v
				}
				if id == "cx-busy" && !externalActive {
					cp["status"] = map[string]any{"type": "idle"}
				}
				items = append(items, cp)
			}
			return mustJSON(map[string]any{"data": items, "nextCursor": nil}), nil
		case "thread/read":
			p, _ := params.(map[string]any)
			tid, _ := p["threadId"].(string)
			item, ok := liveThreads[tid]
			if !ok {
				return nil, diagnostic.NewRPCError(json.RawMessage(`{"code":-32600,"message":"thread not found"}`))
			}
			cp := make(map[string]any, len(item))
			for k, v := range item {
				cp[k] = v
			}
			if tid == "cx-busy" && !externalActive {
				cp["status"] = map[string]any{"type": "idle"}
			}
			return mustJSON(map[string]any{"thread": cp}), nil
		case "thread/delete":
			p, _ := params.(map[string]any)
			tid, _ := p["threadId"].(string)
			delete(liveThreads, tid)
			deleted = append(deleted, tid)
			return json.RawMessage(`{}`), nil
		case "project/list":
			return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}

	reg := runtime.NewRegistry()
	reg.Register(newCodexAdapterWithHooks(created.Project.Root, codexCall, nil))
	pm := projects.NewManager(projStore)
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(created.Project.Root, reg, nil, convs, execution.NewCoordinator(), nil, nil, pm, nil, nil, nil)
	delParams, _ := json.Marshal(map[string]any{"project_id": created.Project.ID, "confirm": true})

	// 1. External active status must reject in preflight BEFORE deleting cx-idle!
	if _, err := handler(context.Background(), bridge.Command{ID: 1, Method: "projects/delete", Params: delParams}, nil); err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("expected external active preflight rejection, got err=%v", err)
	}
	mu.Lock()
	if len(deleted) != 0 {
		t.Fatalf("preflight failed to stop before deleting idle threads: deleted=%v", deleted)
	}
	externalActive = false
	mu.Unlock()

	// 2. Once idle, stale cx-stale returning Codex `thread_not_found` must NOT brick projects/delete.
	rawRes, err := handler(context.Background(), bridge.Command{ID: 2, Method: "projects/delete", Params: delParams}, nil)
	if err != nil {
		t.Fatalf("expected projects/delete to tolerate stale thread_not_found, got: %v", err)
	}
	var res struct {
		Deleted        bool     `json:"deleted"`
		DeletedThreads []string `json:"deleted_threads"`
	}
	if err := json.Unmarshal(mustJSON(rawRes), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Deleted || len(res.DeletedThreads) != 2 || len(convs.ByProjectID(created.Project.ID)) != 0 {
		t.Fatalf("unexpected codex cascade result: res=%+v remainingConvs=%+v", res, convs.ByProjectID(created.Project.ID))
	}
}

func TestStandaloneOpenCodeProjectDeletePaginatesAndGuardsActivity(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	projDir := filepath.Join(t.TempDir(), "oc-standalone")
	if err := os.MkdirAll(projDir, 0755); err != nil {
		t.Fatal(err)
	}
	created, err := projStore.Create(context.Background(), projects.CreateOptions{
		Name: "OC Standalone", Workspace: projDir, IdempotencyKey: "oc-sa-1",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	deleted := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session":
			cur := r.URL.Query().Get("cursor")
			w.Header().Set("Content-Type", "application/json")
			if cur == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []map[string]any{
						{"id": "oc-p1", "title": "Page 1", "location": map[string]any{"directory": created.Project.Root}},
					},
					"cursor": map[string]any{"next": "page-2"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "oc-p2", "title": "Page 2", "location": map[string]any{"directory": created.Project.Root}},
					{"id": "oc-other", "title": "Other", "location": map[string]any{"directory": t.TempDir()}},
				},
				"cursor": map[string]any{"next": nil},
			})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/session/"):
			mu.Lock()
			deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/api/session/"))
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := opencode.NewClient(srv.URL, srv.Client(), created.Project.Root)
	pm := projects.NewManager(projStore)
	busyID := "oc-p2"
	isActive := func(id string) bool { return busyID != "" && id == busyID }
	listPage := func(ctx context.Context, cursor string) (map[string]any, error) {
		return client.ListAllSessionsPage(ctx, 100, cursor)
	}
	interceptor := newOpenCodeProjectInterceptorWithActivity(pm, created.Project.Root, nil, isActive, client.DeleteSession, listPage)
	delParams, _ := json.Marshal(map[string]any{"project_id": created.Project.ID, "confirm": true})

	// 1. Busy session on page 2 rejects BEFORE deleting page 1's session!
	if _, handled, err := interceptor(context.Background(), bridge.Command{ID: 1, Method: "projects/delete", Params: delParams}, nil); !handled || err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("expected busy rejection on page 2, got handled=%v err=%v", handled, err)
	}
	mu.Lock()
	if len(deleted) != 0 {
		t.Fatalf("standalone preflight deleted before rejecting busy page-2 session: %v", deleted)
	}
	mu.Unlock()

	// 2. Once idle, deletes sessions across BOTH pages and preserves unrelated session!
	busyID = ""
	rawRes, handled, err := interceptor(context.Background(), bridge.Command{ID: 2, Method: "projects/delete", Params: delParams}, nil)
	if !handled || err != nil {
		t.Fatalf("standalone paginated delete failed: handled=%v err=%v", handled, err)
	}
	var res struct {
		Deleted        bool     `json:"deleted"`
		DeletedThreads []string `json:"deleted_threads"`
	}
	if err := json.Unmarshal(mustJSON(rawRes), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Deleted || len(res.DeletedThreads) != 2 {
		t.Fatalf("expected 2 deleted sessions across 2 pages, got %+v", res)
	}
	mu.Lock()
	if len(deleted) != 2 {
		t.Fatalf("expected 2 DELETE HTTP calls, got %v", deleted)
	}
	mu.Unlock()
}

func TestDeleteProjectCascadesOfflineExternalOpenCodeSession(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	projStore, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	projDir := filepath.Join(t.TempDir(), "oc-ext-proj")
	if err := os.MkdirAll(projDir, 0755); err != nil {
		t.Fatal(err)
	}
	created, err := projStore.Create(context.Background(), projects.CreateOptions{
		Name: "OC Ext Proj", Workspace: projDir, IdempotencyKey: "oc-ext-1",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Seed an adopted external OpenCode session on disk for projDir while external service is offline.
	ocDir := filepath.Join(stateDir, "opencode")
	if err := os.MkdirAll(ocDir, 0700); err != nil {
		t.Fatal(err)
	}
	extID := "oc:22222222-2222-4222-8222-222222222222"
	seedRaw, _ := json.Marshal([]map[string]any{{
		"id": extID, "native_id": "ses_ext_proj", "workspace": created.Project.Root,
		"source": "external", "project_id": created.Project.ID, "name": "Offline Ext Chat",
	}})
	if err := os.WriteFile(filepath.Join(ocDir, "opencode-threads.json"), seedRaw, 0600); err != nil {
		t.Fatal(err)
	}
	_, _ = convs.EnsureForThread(extID, "opencode", created.Project.Root, "Offline Ext Chat")
	_ = convs.SetProjectID(extID, created.Project.ID)

	oc := opencode.NewRouter(context.Background(), "missing-opencode", created.Project.Root, stateDir)
	defer oc.Close()
	oc.SetExternalServicePath(filepath.Join(stateDir, "absent-service.json"))

	reg := runtime.NewRegistry()
	reg.Register(newOpenCodeAdapter(oc))
	pm := projects.NewManager(projStore)
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(created.Project.Root, reg, nil, convs, execution.NewCoordinator(), nil, nil, pm, nil, nil, nil)

	delParams, _ := json.Marshal(map[string]any{"project_id": created.Project.ID, "confirm": true})
	rawRes, err := handler(context.Background(), bridge.Command{ID: 1, Method: "projects/delete", Params: delParams}, nil)
	if err != nil {
		t.Fatalf("projects/delete failed on offline external OpenCode session: %v", err)
	}
	var res struct {
		Deleted        bool     `json:"deleted"`
		DeletedThreads []string `json:"deleted_threads"`
	}
	if err := json.Unmarshal(mustJSON(rawRes), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Deleted || len(res.DeletedThreads) != 1 || res.DeletedThreads[0] != extID {
		t.Fatalf("unexpected cascade result: %+v", res)
	}
	if len(oc.Threads()) != 0 || len(convs.ByProjectID(created.Project.ID)) != 0 {
		t.Fatalf("expected offline external OpenCode chat & conv cleaned up: oc=%+v convs=%+v", oc.Threads(), convs.ByProjectID(created.Project.ID))
	}
}

type staticProvider struct {
	source string
	items  []projects.ExternalProject
}

func (s *staticProvider) Source() string { return s.source }
func (s *staticProvider) ListProjects(context.Context) ([]projects.ExternalProject, error) {
	return s.items, nil
}
func (s *staticProvider) DeleteProject(context.Context, string) error { return nil }

func TestCodexCLIWorkspaceDiscoveryDeleteSkipStripAndAnnotationCleanup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	nativeDir := filepath.Join(home, "Workspace", "cx-native")
	cliDir := filepath.Join(home, "Workspace", "cx-cli")
	agyDir := filepath.Join(home, "Workspace", "practice")
	missingDir := filepath.Join(home, "Workspace", "gone")
	for _, d := range []string{nativeDir, cliDir, agyDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	cliCanon, err := hoststate.CanonicalPath(cliDir)
	if err != nil {
		t.Fatal(err)
	}
	agyCanon, err := hoststate.CanonicalPath(agyDir)
	if err != nil {
		t.Fatal(err)
	}
	homeCanon, err := hoststate.CanonicalPath(home)
	if err != nil {
		t.Fatal(err)
	}

	var deletedIDs []string
	var startPayload map[string]any
	codexStub := func(_ context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case "project/list":
			return mustJSON(map[string]any{
				"data":       []map[string]any{{"id": "cx-1", "name": "Native", "roots": []map[string]string{{"path": nativeDir}}}},
				"nextCursor": nil,
			}), nil
		case "thread/list":
			return mustJSON(map[string]any{
				"data": []map[string]any{
					{"id": "t1", "cwd": cliDir},
					{"id": "t2", "cwd": nativeDir},
					{"id": "t3", "cwd": missingDir},
				},
				"nextCursor": nil,
			}), nil
		case "project/delete":
			if m, ok := params.(map[string]any); ok {
				if id, _ := m["id"].(string); id != "" {
					deletedIDs = append(deletedIDs, id)
				}
			}
			return json.RawMessage(`{}`), nil
		case "thread/start":
			raw, _ := json.Marshal(params)
			_ = json.Unmarshal(raw, &startPayload)
			return mustJSON(map[string]any{"thread": map[string]any{"id": "cx-new", "cwd": cliCanon}}), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}

	prov := newCodexProjectProvider(home, codexStub)
	discovered, err := prov.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("codex ListProjects: %v", err)
	}
	if len(discovered) != 2 {
		t.Fatalf("expected 2 codex projects (native + cli), got %+v", discovered)
	}
	if discovered[0].ID != "cx-1" {
		t.Fatalf("expected native cx-1 first, got %+v", discovered[0])
	}
	cliProj := discovered[1]
	if !strings.HasPrefix(cliProj.ID, "codex-ws:") || cliProj.Name != "cx-cli" || cliProj.Roots[0] != cliCanon {
		t.Fatalf("unexpected derived codex CLI project: %+v", cliProj)
	}

	// DeleteProject must NOT forward derived codex-ws: IDs to Codex app-server.
	if err := prov.DeleteProject(context.Background(), cliProj.ID); err != nil {
		t.Fatalf("DeleteProject codex-ws failed: %v", err)
	}
	if len(deletedIDs) != 0 {
		t.Fatalf("derived codex-ws ID leaked to Codex project/delete: %+v", deletedIDs)
	}

	// Manager integration with codex + $HOME opencode + antigravity child project.
	store, err := projects.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	homeProj := &staticProvider{
		source: "opencode",
		items:  []projects.ExternalProject{{ID: "oc-home", Name: "warmdev", Source: "opencode", Roots: []string{homeCanon}}},
	}
	agyProj := &staticProvider{
		source: "antigravity",
		items:  []projects.ExternalProject{{ID: "agy:practice1234", Name: "practice", Source: "antigravity", Roots: []string{agyCanon}}},
	}
	pm := projects.NewManager(store, prov, homeProj, agyProj)
	if _, err := pm.List(context.Background(), 100, ""); err != nil {
		t.Fatal(err)
	}

	// 1. Stale "global" projectId is cleared and replaced by matching child project.
	threadGlobal := map[string]any{"id": "oc-1", "cwd": agyCanon, "projectId": "global"}
	applyProjectAnnotation(context.Background(), pm, "", threadGlobal)
	if threadGlobal["projectId"] != "agy:practice1234" {
		t.Fatalf("expected global projectId replaced with agy:practice1234, got %+v", threadGlobal)
	}

	// 2. Stale $HOME projectId on child directory is replaced by matching child project.
	threadHomeSwallow := map[string]any{"id": "agy-1", "cwd": agyCanon, "projectId": "oc-home"}
	applyProjectAnnotation(context.Background(), pm, "", threadHomeSwallow)
	if threadHomeSwallow["projectId"] != "agy:practice1234" {
		t.Fatalf("expected $HOME projectId replaced with agy:practice1234, got %+v", threadHomeSwallow)
	}

	// 3. Stale $HOME projectId on unmatched child directory is stripped cleanly.
	unmatchedDir := filepath.Join(home, "Workspace", "untracked")
	if err := os.MkdirAll(unmatchedDir, 0755); err != nil {
		t.Fatal(err)
	}
	threadUnmatched := map[string]any{"id": "agy-2", "cwd": unmatchedDir, "projectId": "oc-home"}
	applyProjectAnnotation(context.Background(), pm, "", threadUnmatched)
	if _, leaked := threadUnmatched["projectId"]; leaked {
		t.Fatalf("expected stale $HOME projectId cleared on unmatched child dir, got %+v", threadUnmatched)
	}

	// 4. threads/start strips derived codex-ws: project_id upstream before calling Codex.
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := runtime.NewRegistry()
	reg.Register(newCodexAdapterWithHooks(home, codexStub, nil))
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(home, reg, codexStub, convs, nil, nil, nil, pm, nil, nil, nil)
	startParams, _ := json.Marshal(map[string]any{"workspace": cliCanon, "project_id": cliProj.ID})
	rawRes, err := handler(context.Background(), bridge.Command{ID: 1, Method: "threads/start", Params: startParams}, nil)
	if err != nil {
		t.Fatalf("threads/start codex-ws failed: %v", err)
	}
	if _, leaked := startPayload["projectId"]; leaked {
		t.Fatalf("derived codex-ws ID leaked into Codex thread/start: %+v", startPayload)
	}
	if !strings.Contains(string(mustJSON(rawRes)), `"`+cliProj.ID+`"`) {
		t.Fatalf("expected derived codex-ws projectId re-stamped on response, got %s", mustJSON(rawRes))
	}
}
