package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/conversation"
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
			thread := map[string]any{"id": "cx-thread-1", "cwd": cwd}
			if pid, ok := p["projectId"]; ok && pid != nil {
				thread["projectId"] = pid
			}
			return mustJSON(map[string]any{"thread": thread}), nil
		case "thread/list":
			cwd, _ := lastCodexThreadStart["cwd"].(string)
			return mustJSON(map[string]any{
				"data":       []map[string]any{{"id": "cx-thread-1", "cwd": cwd, "projectId": nil}},
				"nextCursor": nil,
			}), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}

	pm := projects.NewManager(projStore, newCodexProjectProvider(t.TempDir(), codexCall))
	reg := runtime.NewRegistry()
	reg.Register(newCodexAdapter(t.TempDir(), codexCall))
	handler := runtimeRegistryHandlerWithProjects(t.TempDir(), reg, codexCall, convs, nil, nil, nil, pm)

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

	// 5. Delete Modex project -> clears Conversation.ProjectID so thread moves to Recents, keeps folder on disk!
	delParams, _ := json.Marshal(map[string]any{"project_id": created.Project.ID, "confirm": true})
	if _, err := handler(context.Background(), bridge.Command{ID: 5, Method: "projects/delete", Params: delParams}, nil); err != nil {
		t.Fatalf("projects/delete failed: %v", err)
	}
	if info, statErr := os.Stat(createdRoot); statErr != nil || !info.IsDir() {
		t.Fatalf("projects/delete must preserve workspace folder on disk")
	}
	rawListedAfter, err := handler(context.Background(), bridge.Command{ID: 6, Method: "threads/list", Params: json.RawMessage(`{"all_workspaces":true}`)}, nil)
	if err != nil {
		t.Fatalf("threads/list after delete failed: %v", err)
	}
	if strings.Contains(string(mustJSON(rawListedAfter)), `"`+created.Project.ID+`"`) {
		t.Fatalf("deleted projectId still annotated on thread: %s", mustJSON(rawListedAfter))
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
	intercept := newOpenCodeProjectInterceptor(pm, t.TempDir(), func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		return client.Call(ctx, method, params, emit)
	})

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
	if err := json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &createResp); err != nil || createResp.Error != nil || !strings.HasPrefix(createResp.Result.Project.ID, "proj_") {
		t.Fatalf("unexpected standalone create response: %s (err=%v)", outBuf.String(), err)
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
	reg.Register(newCodexAdapter(t.TempDir(), func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	handler := runtimeRegistryHandlerWithProjects(t.TempDir(), reg, nil, nil, nil, nil, nil, pm)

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
	env1 := readMsg()
	msg1, _ := env1["message"].(map[string]any)
	res1, _ := msg1["result"].(map[string]any)
	proj1, _ := res1["project"].(map[string]any)
	projID, _ := proj1["id"].(string)
	if !strings.HasPrefix(projID, "proj_") {
		t.Fatalf("wire projects/create failed: %+v", env1)
	}

	writeLine(map[string]any{"id": 11, "method": "projects/list", "params": map[string]any{"limit": 100}})
	env2 := readMsg()
	raw2, _ := json.Marshal(env2)
	if !strings.Contains(string(raw2), projID) || !strings.Contains(string(raw2), "default_projects_dir") {
		t.Fatalf("wire projects/list missing project or default_projects_dir: %s", raw2)
	}

	writeLine(map[string]any{"id": 12, "method": "projects/delete", "params": map[string]any{"project_id": projID, "confirm": true}})
	env3 := readMsg()
	raw3, _ := json.Marshal(env3)
	if !strings.Contains(string(raw3), `"deleted":true`) {
		t.Fatalf("wire projects/delete failed: %s", raw3)
	}
}
