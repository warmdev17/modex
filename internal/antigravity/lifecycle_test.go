package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestAntigravityLifecycleRenameArchiveDeleteFork(t *testing.T) {
	ctx := context.Background()
	workspace, binary, state := stage3RouterFixture(t)
	r := New(ctx, binary, workspace, state)
	defer r.Close()

	// Start a session.
	rawStart, _ := json.Marshal(map[string]any{"agent": "antigravity", "workspace": workspace})
	startRes, handled, err := r.Handle(ctx, bridge.Command{ID: 1, Method: "threads/start", Params: rawStart}, nil)
	if !handled || err != nil {
		t.Fatalf("start failed: handled=%v err=%v", handled, err)
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	b, _ := json.Marshal(startRes)
	if json.Unmarshal(b, &started) != nil || !strings.HasPrefix(started.Thread.ID, "agy:") {
		t.Fatalf("invalid start response: %s", b)
	}
	id := started.Thread.ID

	// Rename validates invalid inputs.
	for _, bad := range []string{`""`, `"   "`, `"a\nb"`, `null`} {
		_, _, err := r.Handle(ctx, bridge.Command{ID: 2, Method: "threads/rename", Params: json.RawMessage(`{"thread_id":"` + id + `","workspace":` + mustJSONString(workspace) + `,"name":` + bad + `}`)}, nil)
		if err == nil {
			t.Fatalf("expected rename error for %s", bad)
		}
	}

	// Rename persists and emits thread/name/updated; native auto-title cannot overwrite custom name.
	var emittedName string
	renameParams, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": workspace, "name": "  Custom AGY Title  "})
	renameRes, handled, err := r.Handle(ctx, bridge.Command{ID: 3, Method: "threads/rename", Params: renameParams}, func(method string, raw json.RawMessage) {
		if method == "thread/name/updated" {
			var ev struct {
				ThreadID   string `json:"threadId"`
				ThreadName string `json:"threadName"`
			}
			if json.Unmarshal(raw, &ev) == nil && ev.ThreadID == id {
				emittedName = ev.ThreadName
			}
		}
	})
	if !handled || err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	if emittedName != "Custom AGY Title" {
		t.Fatalf("expected emitted name, got %q", emittedName)
	}
	renameBytes, _ := json.Marshal(renameRes)
	if !strings.Contains(string(renameBytes), `"name":"Custom AGY Title"`) {
		t.Fatalf("unexpected rename response: %s", renameBytes)
	}
	r.mu.Lock()
	r.setTitleLocked(r.chats[id], "Auto Generated Title")
	gotName := r.chats[id].Name
	r.mu.Unlock()
	if gotName != "Custom AGY Title" {
		t.Fatalf("custom name overwritten by native update: %q", gotName)
	}

	// Archive hides from active list and exposes in archived list.
	archParams, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": workspace})
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 4, Method: "threads/archive", Params: archParams}, nil); err != nil {
		t.Fatalf("archive failed: %v", err)
	}
	if active := r.ThreadsFiltered(false); len(active) != 0 {
		t.Fatalf("archived chat still in active list: %+v", active)
	}
	if archived := r.ThreadsFiltered(true); len(archived) != 1 || archived[0]["id"] != id {
		t.Fatalf("archived chat missing from archived list: %+v", archived)
	}

	// Unarchive restores to active list.
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 5, Method: "threads/unarchive", Params: archParams}, nil); err != nil {
		t.Fatalf("unarchive failed: %v", err)
	}
	if active := r.ThreadsFiltered(false); len(active) != 1 || active[0]["id"] != id {
		t.Fatalf("restored chat missing from active list: %+v", active)
	}

	// Seed a message on the source chat so Fork carries context, then fork.
	r.mu.Lock()
	r.chats[id].messages = []message{
		{ID: "u1", Role: "user", Text: "Plan the refactor"},
		{ID: "a1", Role: "assistant", Text: "Here is the refactor plan"},
	}
	r.mu.Unlock()

	forkRes, handled, err := r.Handle(ctx, bridge.Command{ID: 6, Method: "threads/fork", Params: archParams}, nil)
	if !handled || err != nil {
		t.Fatalf("fork failed: %v", err)
	}
	var forked struct {
		Thread struct {
			ID   string `json:"id"`
			Cwd  string `json:"cwd"`
			Name string `json:"name"`
		} `json:"thread"`
	}
	fb, _ := json.Marshal(forkRes)
	if json.Unmarshal(fb, &forked) != nil || forked.Thread.ID == "" || forked.Thread.ID == id || forked.Thread.Cwd != workspace {
		t.Fatalf("unexpected fork response: %s", fb)
	}
	r.mu.Lock()
	fc := r.chats[forked.Thread.ID]
	forkCtx := fc.ForkContext
	forkMsgs := len(fc.messages)
	r.mu.Unlock()
	if forkMsgs != 2 || !strings.Contains(forkCtx, "Plan the refactor") || !strings.Contains(forkCtx, "Here is the refactor plan") {
		t.Fatalf("fork did not carry context: msgs=%d ctx=%q", forkMsgs, forkCtx)
	}

	// Delete requires confirm=true.
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 7, Method: "threads/delete", Params: archParams}, nil); err == nil {
		t.Fatal("delete succeeded without confirm=true")
	}
	delParams, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": workspace, "confirm": true})
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 8, Method: "threads/delete", Params: delParams}, nil); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	for _, list := range [][]map[string]any{r.ThreadsFiltered(false), r.ThreadsFiltered(true)} {
		for _, item := range list {
			if item["id"] == id {
				t.Fatalf("deleted chat still listed: %+v", list)
			}
		}
	}
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 9, Method: "threads/read", Params: archParams}, nil); err == nil {
		t.Fatal("deleted chat remained readable")
	}

	// Reload router from disk: tombstone, custom name on fork, and archive state persist.
	r2 := New(ctx, binary, workspace, state)
	defer r2.Close()
	active2 := r2.ThreadsFiltered(false)
	if len(active2) != 1 || active2[0]["id"] != forked.Thread.ID || active2[0]["name"] != "Custom AGY Title" {
		t.Fatalf("reloaded active list unexpected: %+v", active2)
	}

	// Simulate worktree cleanup deleting workspace on disk: threads/read must still succeed for step inspection.
	if err := os.RemoveAll(workspace); err != nil {
		t.Fatal(err)
	}
	readAfterCleanup, _ := json.Marshal(map[string]any{"thread_id": forked.Thread.ID, "workspace": workspace, "include_turns": false})
	if _, handled, err := r2.Handle(ctx, bridge.Command{ID: 10, Method: "threads/read", Params: readAfterCleanup}, nil); !handled || err != nil {
		t.Fatalf("expected threads/read to succeed after workspace deletion: handled=%v err=%v", handled, err)
	}
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
