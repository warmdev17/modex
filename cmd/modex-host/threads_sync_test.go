package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/projects"
	modexruntime "github.com/warmdev/modex/internal/runtime"
	"github.com/warmdev/modex/internal/supervisor"
)

type threadsSyncStubAdapter struct {
	ws         string
	forkProjID string
}

func (a *threadsSyncStubAdapter) Descriptor() modexruntime.Descriptor {
	return modexruntime.Descriptor{
		ID:             "claude-code",
		Label:          "Claude Code",
		Capabilities:   []string{"session_lifecycle", "session_rename", "plan_mode"},
		SubagentPrefix: "cc-sub:",
		AttachOrder:    40,
	}
}

func (a *threadsSyncStubAdapter) Readiness(_ context.Context, workspace string) map[string]any {
	return map[string]any{"id": "claude-code", "label": "Claude Code", "ready": true, "workspace": workspace}
}

func (a *threadsSyncStubAdapter) Warmup()                        {}
func (a *threadsSyncStubAdapter) Close()                         {}
func (a *threadsSyncStubAdapter) MatchesThread(id string) bool   { return strings.HasPrefix(id, "cc:") || strings.HasPrefix(id, "cc-sub:") }
func (a *threadsSyncStubAdapter) IsSubagentThread(id string) bool { return strings.HasPrefix(id, "cc-sub:") }
func (a *threadsSyncStubAdapter) MatchesDecision(string) bool    { return false }

func (a *threadsSyncStubAdapter) PrepareDiscovery(_ map[string]json.RawMessage, _ string) (string, func(context.Context, bool) (any, error)) {
	return "claude-code", func(_ context.Context, _ bool) (any, error) {
		return map[string]any{"data": []any{}, "next_cursor": nil}, nil
	}
}

func (a *threadsSyncStubAdapter) ListThreads(_ context.Context, _ map[string]json.RawMessage, _ string, _ func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []any{}, "next_cursor": nil}, nil
}

func (a *threadsSyncStubAdapter) ListModels(_ context.Context, _ string, _ map[string]json.RawMessage, _ func(string, json.RawMessage)) (any, error) {
	return map[string]any{"data": []any{}}, nil
}

func (a *threadsSyncStubAdapter) Handle(_ context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, bool, error) {
	switch cmd.Method {
	case "threads/start":
		return map[string]any{"thread": map[string]any{"id": "cc:new-1", "cwd": a.ws, "agent": "claude-code"}}, true, nil
	case "threads/fork":
		return map[string]any{"thread": map[string]any{"id": "cc:fork-1", "cwd": a.ws, "agent": "claude-code", "projectId": a.forkProjID}}, true, nil
	case "threads/rename":
		var p struct {
			ThreadID string `json:"thread_id"`
			Name     string `json:"name"`
		}
		_ = json.Unmarshal(cmd.Params, &p)
		if p.Name == "FAIL_RENAME" {
			return nil, true, errors.New("rename failed upstream")
		}
		return map[string]any{"thread": map[string]any{"id": p.ThreadID, "name": strings.TrimSpace(p.Name)}}, true, nil
	case "threads/archive", "threads/unarchive", "threads/delete":
		return map[string]any{"ok": true}, true, nil
	case "plans/respond":
		return map[string]any{
			"thread_id":        "cc:plan-impl-1",
			"source_thread_id": "cc:new-1",
			"session":          map[string]any{"thread": map[string]any{"id": "cc:plan-impl-1", "cwd": a.ws, "projectId": a.forkProjID}},
		}, true, nil
	default:
		return nil, false, nil
	}
}

func TestHostEmitsThreadsUpdatedForSessionAndProjectMutations(t *testing.T) {
	root := canonicalTestDir(t)
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := projects.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	codexStub := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case "project/list":
			return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
		case "thread/list":
			return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}
	pm := projects.NewManager(store, newCodexProjectProvider(root, codexStub))
	reg := modexruntime.NewRegistry()
	reg.Register(newCodexAdapterWithHooks(root, codexStub, nil))
	stubAdapter := &threadsSyncStubAdapter{ws: root}
	reg.Register(stubAdapter)
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(root, reg, codexStub, convs, nil, nil, nil, pm, nil, nil, nil)

	var (
		mu     sync.Mutex
		events []threadsUpdatedEvent
	)
	emit := func(method string, raw json.RawMessage) {
		if method != "threads/updated" {
			return
		}
		var ev threadsUpdatedEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Fatalf("unmarshal threads/updated: %v", err)
		}
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	call := func(method string, params any) {
		t.Helper()
		raw, _ := json.Marshal(params)
		if _, err := handler(context.Background(), bridge.Command{ID: 1, Method: method, Params: raw}, emit); err != nil {
			t.Fatalf("%s failed: %v", method, err)
		}
	}

	// Nil emit must not panic.
	startRaw, _ := json.Marshal(map[string]any{"agent": "claude-code", "workspace": root})
	if _, err := handler(context.Background(), bridge.Command{ID: 1, Method: "threads/start", Params: startRaw}, nil); err != nil {
		t.Fatalf("nil emit threads/start: %v", err)
	}

	projPath := filepath.Join(t.TempDir(), "sync-proj")
	if err := os.MkdirAll(projPath, 0755); err != nil {
		t.Fatal(err)
	}
	rawProj, _ := json.Marshal(map[string]any{"name": "Sync Proj", "workspace": projPath, "idempotency_key": "k-sync"})
	createdRes, err := handler(context.Background(), bridge.Command{ID: 2, Method: "projects/create", Params: rawProj}, emit)
	if err != nil {
		t.Fatalf("projects/create: %v", err)
	}
	var created struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	_ = json.Unmarshal(mustJSON(createdRes), &created)
	projID := created.Project.ID
	stubAdapter.forkProjID = projID

	call("threads/start", map[string]any{"agent": "claude-code", "workspace": root})
	call("threads/fork", map[string]any{"thread_id": "cc:new-1", "workspace": root})
	call("threads/rename", map[string]any{"thread_id": "cc:new-1", "name": "  Synced\tTitle\n\u202e  "})
	call("threads/archive", map[string]any{"thread_id": "cc:new-1", "workspace": root})
	call("threads/unarchive", map[string]any{"thread_id": "cc:new-1", "workspace": root})
	call("plans/respond", map[string]any{"thread_id": "cc:new-1", "plan_key": "k1", "action": "implement"})

	// Failed command must emit zero threads/updated events.
	badRenameRaw, _ := json.Marshal(map[string]any{"thread_id": "cc:new-1", "name": "FAIL_RENAME"})
	if _, err := handler(context.Background(), bridge.Command{ID: 3, Method: "threads/rename", Params: badRenameRaw}, emit); err == nil {
		t.Fatal("expected failed rename error")
	}

	// Hidden orchestrator step & subagent threads must emit zero threads/updated events.
	conv, err := convs.CreateNeutral(root, "", "Orch", "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if err := convs.BindExecution(conv.ID, conversation.ExecutionBinding{
		ExecID:   "exec-hidden-1",
		Runtime:  "claude-code",
		NativeID: "cc:hidden-step",
		Role:     "reviewer",
	}); err != nil {
		t.Fatal(err)
	}
	call("threads/delete", map[string]any{"thread_id": "cc:hidden-step", "confirm": true})
	call("threads/delete", map[string]any{"thread_id": "cc-sub:helper-1", "confirm": true})

	call("threads/delete", map[string]any{"thread_id": "cc:new-1", "confirm": true})
	call("projects/delete", map[string]any{"project_id": projID, "confirm": true})

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 9 {
		t.Fatalf("expected 9 threads/updated events, got %d: %+v", len(events), events)
	}
	wantActions := []string{"project_created", "started", "forked", "renamed", "archived", "unarchived", "started", "deleted", "project_deleted"}
	for i, want := range wantActions {
		if events[i].Action != want {
			t.Fatalf("event[%d] action=%q != %q (%+v)", i, events[i].Action, want, events[i])
		}
	}
	if events[0].ProjectID != projID {
		t.Fatalf("expected project_created project_id=%q, got %+v", projID, events[0])
	}
	if events[2].ProjectID != projID {
		t.Fatalf("expected threads/fork projectId camelCase extraction=%q, got %+v", projID, events[2])
	}
	if events[3].Title != "Synced Title" || strings.ContainsAny(events[3].Title, "\t\r\n") {
		t.Fatalf("expected sanitized rename title, got %q", events[3].Title)
	}
	if long := sanitizeThreadsEventText(strings.Repeat("a", 600)); len(long) != 512 {
		t.Fatalf("expected 512-byte cap on sanitized title, got %d", len(long))
	}
	if events[6].ThreadID != "cc:plan-impl-1" || events[6].ProjectID != projID {
		t.Fatalf("expected plans/respond new target thread cc:plan-impl-1 with projectId=%q, got %+v", projID, events[6])
	}
	if events[8].ProjectID != projID {
		t.Fatalf("expected project_deleted project_id=%q, got %+v", projID, events[8])
	}
}

func TestSupervisorBroadcastsThreadsUpdatedToBothLegacyAndHubClients(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := supervisor.NewServer(ctx, "tok-sync", "inst-sync", nopWriteCloser{}, cancel)

	dialPipe := func(hello supervisor.Hello) (net.Conn, *bufio.Reader) {
		a, b := net.Pipe()
		go s.Handle(b)
		rawHello, _ := json.Marshal(hello)
		if _, err := a.Write(append(rawHello, '\n')); err != nil {
			t.Fatal(err)
		}
		rd := bufio.NewReader(a)
		line, err := rd.ReadString('\n')
		if err != nil || !strings.Contains(line, `"ready":true`) {
			t.Fatalf("handshake failed: line=%q err=%v", line, err)
		}
		return a, rd
	}

	legacyConn, legacyRD := dialPipe(supervisor.Hello{Token: "tok-sync", ClientID: "android-legacy-01"})
	defer legacyConn.Close()
	hubConn, hubRD := dialPipe(supervisor.Hello{Token: "tok-sync", Hub: true, ClientKind: "tui", ClientID: "tui-hub-00000001"})
	defer hubConn.Close()

	// Drain initial decision/reset frame sent to attached clients if any.
	drainInitial := func(rd *bufio.Reader) string {
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				t.Fatalf("read failed: %v", err)
			}
			if strings.Contains(line, `"decision/reset"`) {
				continue
			}
			return line
		}
	}

	payload := mustJSON(threadsUpdatedEvent{Action: "started", Agent: "claude", ThreadID: "cc:shared-99", Workspace: "/repo/modex"})
	frame := mustJSON(map[string]any{"event": "threads/updated", "params": payload})
	if err := s.Publish(frame); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}

	type readRes struct {
		line string
	}
	chLegacy := make(chan readRes, 1)
	chHub := make(chan readRes, 1)
	go func() { chLegacy <- readRes{line: drainInitial(legacyRD)} }()
	go func() { chHub <- readRes{line: drainInitial(hubRD)} }()

	var legacyLine, hubLine string
	for i := 0; i < 2; i++ {
		select {
		case r := <-chLegacy:
			legacyLine = r.line
		case r := <-chHub:
			hubLine = r.line
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for threads/updated on both legacy and Hub clients")
		}
	}
	if !strings.Contains(legacyLine, `"threads/updated"`) || !strings.Contains(legacyLine, `"cc:shared-99"`) {
		t.Fatalf("legacy client missed threads/updated: %q", legacyLine)
	}
	if !strings.Contains(hubLine, `"threads/updated"`) || !strings.Contains(hubLine, `"cc:shared-99"`) {
		t.Fatalf("hub client missed threads/updated: %q", hubLine)
	}
	_ = slices.Clip([]string{legacyLine, hubLine})
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (nopWriteCloser) Close() error                { return nil }
