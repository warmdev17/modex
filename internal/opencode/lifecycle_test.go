package opencode

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestOpenCodeRouterLifecycleRenameArchiveForkDelete(t *testing.T) {
	ctx := context.Background()
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()

	var patchedTitle string
	var deletedID string
	var forkedFrom string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/api/session/ses_orig":
			var body struct {
				Title string `json:"title"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			patchedTitle = body.Title
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_orig/fork":
			forkedFrom = "ses_orig"
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"id":"ses_fork","title":"Renamed OpenCode"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_orig":
			deletedID = "ses_orig"
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	router := NewRouter(ctx, "missing-opencode", ws, state)
	defer router.Close()

	chat, err := router.registry.add("ses_orig", ws, "proj-1", false)
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(srv.URL, srv.Client(), ws)
	router.mu.Lock()
	router.workspaces[ws] = &managedWorkspace{
		client: client,
		synth:  NewSynthesizer(ws, func(string, json.RawMessage) {}),
	}
	router.mu.Unlock()

	// Rename
	var emittedName string
	renameParams, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "name": "  Renamed OpenCode  "})
	res, handled, err := router.Handle(ctx, bridge.Command{ID: 1, Method: "threads/rename", Params: renameParams}, func(method string, raw json.RawMessage) {
		if method == "thread/name/updated" {
			var ev struct {
				ThreadID   string `json:"threadId"`
				ThreadName string `json:"threadName"`
			}
			if json.Unmarshal(raw, &ev) == nil && ev.ThreadID == chat.ID {
				emittedName = ev.ThreadName
			}
		}
	})
	if !handled || err != nil {
		t.Fatalf("rename failed: handled=%v err=%v", handled, err)
	}
	if patchedTitle != "Renamed OpenCode" || emittedName != "Renamed OpenCode" {
		t.Fatalf("rename mismatch: patched=%q emitted=%q", patchedTitle, emittedName)
	}
	rawRes, _ := json.Marshal(res)
	if !strings.Contains(string(rawRes), `"name":"Renamed OpenCode"`) {
		t.Fatalf("unexpected rename res: %s", rawRes)
	}

	// Archive / Unarchive
	baseParams, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws})
	if _, _, err := router.Handle(ctx, bridge.Command{ID: 2, Method: "threads/archive", Params: baseParams}, nil); err != nil {
		t.Fatalf("archive failed: %v", err)
	}
	if got := router.ThreadsFiltered(false); len(got) != 0 {
		t.Fatalf("expected 0 active threads, got %+v", got)
	}
	if got := router.ThreadsFiltered(true); len(got) != 1 || got[0]["id"] != chat.ID || got[0]["name"] != "Renamed OpenCode" {
		t.Fatalf("expected archived thread, got %+v", got)
	}
	if _, _, err := router.Handle(ctx, bridge.Command{ID: 3, Method: "threads/unarchive", Params: baseParams}, nil); err != nil {
		t.Fatalf("unarchive failed: %v", err)
	}
	if got := router.ThreadsFiltered(false); len(got) != 1 || got[0]["id"] != chat.ID {
		t.Fatalf("expected restored active thread, got %+v", got)
	}

	// Fork
	forkRes, handled, err := router.Handle(ctx, bridge.Command{ID: 4, Method: "threads/fork", Params: baseParams}, nil)
	if !handled || err != nil {
		t.Fatalf("fork failed: %v", err)
	}
	if forkedFrom != "ses_orig" {
		t.Fatalf("fork did not hit native endpoint")
	}
	var forked struct {
		Thread struct {
			ID        string `json:"id"`
			Cwd       string `json:"cwd"`
			Name      string `json:"name"`
			ProjectID string `json:"projectId"`
		} `json:"thread"`
	}
	fb, _ := json.Marshal(forkRes)
	if json.Unmarshal(fb, &forked) != nil || !strings.HasPrefix(forked.Thread.ID, "oc:") || forked.Thread.ID == chat.ID || forked.Thread.Cwd != ws || forked.Thread.ProjectID != "proj-1" {
		t.Fatalf("unexpected fork result: %s", fb)
	}

	// Delete requires confirm=true
	if _, _, err := router.Handle(ctx, bridge.Command{ID: 5, Method: "threads/delete", Params: baseParams}, nil); err == nil {
		t.Fatal("delete succeeded without confirm=true")
	}
	delParams, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "confirm": true})
	if _, _, err := router.Handle(ctx, bridge.Command{ID: 6, Method: "threads/delete", Params: delParams}, nil); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if deletedID != "ses_orig" {
		t.Fatalf("delete did not call native DELETE")
	}
	if got := router.ThreadsFiltered(false); len(got) != 1 || got[0]["id"] != forked.Thread.ID {
		t.Fatalf("unexpected active threads after delete: %+v", got)
	}
}

func TestOpenCodeDeleteToleratesUpstream404(t *testing.T) {
	ctx := context.Background()
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	router := NewRouter(ctx, "missing-opencode", ws, state)
	defer router.Close()
	chat, err := router.registry.add("ses_already_gone", ws, "", false)
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(srv.URL, srv.Client(), ws)
	router.mu.Lock()
	router.workspaces[ws] = &managedWorkspace{
		client: client,
		synth:  NewSynthesizer(ws, func(string, json.RawMessage) {}),
	}
	router.mu.Unlock()

	delParams, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "confirm": true})
	if _, handled, err := router.Handle(ctx, bridge.Command{ID: 1, Method: "threads/delete", Params: delParams}, nil); !handled || err != nil {
		t.Fatalf("expected 404 delete to clean up registry, got handled=%v err=%v", handled, err)
	}
	if len(router.ThreadsFiltered(false)) != 0 {
		t.Fatalf("expected deleted 404 chat removed from registry, got %+v", router.ThreadsFiltered(false))
	}

	// Non-404 (HTTP 500) must still fail and retain the chat in registry.
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv500.Close()
	chat500, err := router.registry.add("ses_err500", ws, "", false)
	if err != nil {
		t.Fatal(err)
	}
	router.mu.Lock()
	router.workspaces[ws] = &managedWorkspace{
		client: NewClient(srv500.URL, srv500.Client(), ws),
		synth:  NewSynthesizer(ws, func(string, json.RawMessage) {}),
	}
	router.mu.Unlock()
	del500, _ := json.Marshal(map[string]any{"thread_id": chat500.ID, "workspace": ws, "confirm": true})
	if _, _, err := router.Handle(ctx, bridge.Command{ID: 2, Method: "threads/delete", Params: del500}, nil); err == nil {
		t.Fatal("expected HTTP 500 delete to fail")
	}
	if len(router.ThreadsFiltered(false)) != 1 {
		t.Fatalf("expected HTTP 500 chat preserved in registry, got %+v", router.ThreadsFiltered(false))
	}
}
