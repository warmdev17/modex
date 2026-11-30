package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestListWorkspaceFilesRanksBasenameAndSkipsIgnoredDirs(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("src/ChatWorkspace.kt", "package dev.modex\n")
	mustWrite("docs/chatworkspace/notes.md", "notes")
	mustWrite("node_modules/pkg/index.js", "ignored")
	mustWrite(".git/HEAD", "ref: refs/heads/main")

	params, _ := json.Marshal(map[string]any{"workspace": root, "query": "chatworkspace", "limit": 20})
	raw, err := ListWorkspaceFiles(context.Background(), root, params)
	if err != nil {
		t.Fatalf("ListWorkspaceFiles: %v", err)
	}
	res := raw.(map[string]any)
	files := res["files"].([]WorkspaceFileEntry)
	if len(files) != 2 {
		t.Fatalf("expected 2 matches, got %#v", files)
	}
	if files[0].RelativePath != "src/ChatWorkspace.kt" {
		t.Fatalf("expected basename match first, got %#v", files)
	}

	allRaw, err := ListWorkspaceFiles(context.Background(), root, json.RawMessage(`{"limit":50}`))
	if err != nil {
		t.Fatalf("ListWorkspaceFiles all: %v", err)
	}
	for _, f := range allRaw.(map[string]any)["files"].([]WorkspaceFileEntry) {
		if f.RelativePath == "node_modules/pkg/index.js" || f.RelativePath == ".git/HEAD" {
			t.Fatalf("ignored dir leaked: %#v", f)
		}
	}
}
