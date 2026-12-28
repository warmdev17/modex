package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/warmdev/modex/internal/acp"
)

func TestRouterNativeIndexAndDeferredTitleSave(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	state := t.TempDir()
	r := New(ctx, "/bin/true", ws, state)
	defer r.Close()

	// 1. Helper-registered chat is found via O(1) nativeIndex and removed cleanly.
	indexed := &chat{record: record{ID: "agy:indexed", Native: "nat-1", Workspace: ws}}
	r.mu.Lock()
	r.setChatLocked(indexed)
	if got := r.chatByNativeLocked(ws, "nat-1"); got != indexed {
		r.mu.Unlock()
		t.Fatalf("expected indexed chat lookup hit, got %v", got)
	}
	r.deleteChatLocked(indexed.ID)
	if got := r.chatByNativeLocked(ws, "nat-1"); got != nil {
		r.mu.Unlock()
		t.Fatalf("expected deleted chat removed from nativeIndex, got %v", got)
	}

	// 2. Directly-injected chat (test pattern) falls back and populates nativeIndex.
	injected := &chat{record: record{ID: "agy:direct", Native: "nat-direct", Workspace: ws}}
	r.chats[injected.ID] = injected
	if got := r.chatByNativeLocked(ws, "nat-direct"); got != injected {
		r.mu.Unlock()
		t.Fatalf("expected fallback lookup to find directly injected chat, got %v", got)
	}
	if got := r.nativeIndex[nativeChatKey{workspace: ws, native: "nat-direct"}]; got != injected {
		r.mu.Unlock()
		t.Fatalf("expected fallback lookup to populate nativeIndex")
	}

	// 3. session_info_update via updateResolved persists title outside r.mu and clears titleDirty.
	fakeClient := &acp.Client{}
	r.clients[ws] = fakeClient
	var emitted string
	injected.emit = func(method string, raw json.RawMessage) {
		if method == "thread/name/updated" {
			var ev struct {
				ThreadName string `json:"threadName"`
			}
			if json.Unmarshal(raw, &ev) == nil {
				emitted = ev.ThreadName
			}
		}
	}
	r.mu.Unlock()

	r.updateResolved(ws, fakeClient, acp.Update{
		SessionID: "nat-direct",
		Kind:      "session_info_update",
		Text:      "Streaming Persisted Title",
	})

	r.mu.Lock()
	delete(r.clients, ws)
	gotName := injected.Name
	dirty := injected.titleDirty
	r.mu.Unlock()

	if gotName != "Streaming Persisted Title" || emitted != "Streaming Persisted Title" {
		t.Fatalf("expected updated & emitted title, got name=%q emitted=%q", gotName, emitted)
	}
	if dirty {
		t.Fatal("expected titleDirty cleared after deferred snapshot write")
	}
	raw, err := os.ReadFile(r.state)
	if err != nil {
		t.Fatalf("expected persisted state file, err=%v", err)
	}
	var saved []record
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("invalid saved state JSON: %v", err)
	}
	if len(saved) != 1 || saved[0].Name != "Streaming Persisted Title" {
		t.Fatalf("unexpected persisted records: %+v", saved)
	}
}
