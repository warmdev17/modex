package claude

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestDiscoverProjectsMergesActiveChatsAndFiltersDeletedOrMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	metaActive := filepath.Join(home, "Workspace", "cc-meta")
	chatOnly := filepath.Join(home, "Workspace", "cc-chat")
	allDeleted := filepath.Join(home, "Workspace", "cc-deleted")
	standalone := filepath.Join(home, "Documents", "Modex")
	missing := filepath.Join(home, "Workspace", "cc-missing")
	for _, d := range []string{metaActive, chatOnly, allDeleted, standalone} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	r := New(context.Background(), "/nonexistent/claude", chatOnly, t.TempDir())
	defer r.Close()
	r.mu.Lock()
	r.projectsDir = filepath.Join(t.TempDir(), "empty-projects")
	r.projectsDirSet = true
	r.discoveryTTL = time.Minute
	r.discoveryAt = time.Now()
	r.metas = map[string]sessionMeta{
		"s1": {Workspace: metaActive, UpdatedAt: 100},
		"s2": {Workspace: allDeleted, UpdatedAt: 500},
		"s3": {Workspace: missing, UpdatedAt: 600},
		"s4": {Workspace: standalone, UpdatedAt: 700},
	}
	r.chats = map[string]*chat{
		"cc:1": {chatRecord: chatRecord{ID: "cc:1", Workspace: chatOnly, UpdatedAt: 300}},
		"cc:2": {chatRecord: chatRecord{ID: "cc:2", Workspace: allDeleted, Deleted: true, UpdatedAt: 900}},
	}
	r.mu.Unlock()

	got, err := r.DiscoverProjects(context.Background())
	if err != nil {
		t.Fatalf("DiscoverProjects: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 discovered claude projects, got %+v", got)
	}
	wantChat, err := hoststate.CanonicalPath(chatOnly)
	if err != nil {
		t.Fatal(err)
	}
	wantMeta, err := hoststate.CanonicalPath(metaActive)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Path != wantChat || got[1].Path != wantMeta {
		t.Fatalf("unexpected paths or order: %+v (want %q then %q)", got, wantChat, wantMeta)
	}
}
