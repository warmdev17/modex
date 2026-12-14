package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateRemoteProject(t *testing.T) {
	root := t.TempDir()
	params, _ := json.Marshal(map[string]string{"workspace": root, "name": "Mobile project", "idempotency_key": "request-1"})
	cmd, err := DecodeCommand(append(append([]byte(`{"id":1,"method":"projects/create","params":`), params...), '}'))
	if err != nil {
		t.Fatal(err)
	}
	result, err := Handle(context.Background(), "/default", cmd, func(_ context.Context, method string, value any) (json.RawMessage, error) {
		p := value.(map[string]any)
		roots := p["roots"].([]map[string]string)
		if method != "project/create" || p["name"] != "Mobile project" || p["idempotencyKey"] != "request-1" || len(roots) != 1 || roots[0]["path"] != root {
			t.Fatal(method, p)
		}
		return json.Marshal(map[string]any{"project": map[string]any{"id": "p1", "name": "Mobile project", "roots": roots, "metadata": map[string]string{"secret": "hidden"}}})
	})
	raw, _ := json.Marshal(result)
	if err != nil || !strings.Contains(string(raw), `"id":"p1"`) || strings.Contains(string(raw), "hidden") {
		t.Fatal(string(raw), err)
	}
	// Optional create_dir/init_git booleans are allowed by wire/server allowlist; non-booleans rejected.
	flags, _ := json.Marshal(map[string]any{"workspace": root, "name": "Mobile project", "idempotency_key": "request-2", "create_dir": true, "init_git": true})
	cmd2, err := DecodeCommand(append(append([]byte(`{"id":2,"method":"projects/create","params":`), flags...), '}'))
	if err != nil {
		t.Fatalf("DecodeCommand with create_dir/init_git: %v", err)
	}
	if _, err := Handle(context.Background(), "/default", cmd2, func(_ context.Context, _ string, _ any) (json.RawMessage, error) {
		return json.Marshal(map[string]any{"project": map[string]any{"id": "p2", "name": "Mobile project", "roots": []map[string]string{{"path": root}}}})
	}); err != nil {
		t.Fatalf("Handle with boolean create_dir/init_git failed: %v", err)
	}
	badFlags, _ := json.Marshal(map[string]any{"workspace": root, "name": "Mobile project", "idempotency_key": "request-3", "init_git": "yes"})
	if _, err := Handle(context.Background(), "/default", Command{Method: "projects/create", Params: badFlags}, func(context.Context, string, any) (json.RawMessage, error) {
		t.Fatal("non-boolean init_git reached Codex")
		return nil, nil
	}); err == nil {
		t.Fatal("expected error for non-boolean init_git")
	}
}

func TestCreateRemoteProjectRejectsInvalidInput(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	cases := []map[string]string{
		{"name": "ok", "idempotency_key": "k"},
		{"workspace": file, "name": "ok", "idempotency_key": "k"},
		{"workspace": filepath.Join(root, "absent"), "name": "ok", "idempotency_key": "k"},
		{"workspace": root, "name": "  ", "idempotency_key": "k"},
		{"workspace": root, "name": "bad\nname", "idempotency_key": "k"},
		{"workspace": root, "name": "ok"},
	}
	for _, params := range cases {
		b, _ := json.Marshal(params)
		_, err := Handle(context.Background(), "/default", Command{Method: "projects/create", Params: b}, func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatal("invalid project reached Codex")
			return nil, nil
		})
		if err == nil {
			t.Fatal(params)
		}
	}
	if data, _ := os.ReadFile(file); string(data) != "keep" {
		t.Fatal("file modified")
	}
}

func TestStartThreadInSelectedProject(t *testing.T) {
	other := testAbsPath("other")
	otherJSON := testJSONString(other)
	_, err := Handle(context.Background(), testAbsPath("default"), Command{Method: "threads/start", Params: json.RawMessage(`{"workspace":` + otherJSON + `,"project_id":"p1"}`)}, func(_ context.Context, method string, value any) (json.RawMessage, error) {
		p := value.(map[string]any)
		if method != "thread/start" || p["cwd"] != other || p["projectId"] != "p1" {
			t.Fatal(method, p)
		}
		return json.RawMessage(`{"thread":{"id":"t1","cwd":` + otherJSON + `}}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStartThreadRejectsInvalidProjectIdentity(t *testing.T) {
	for _, value := range []string{`null`, `42`, `""`, `"bad\nproject"`, `[]`} {
		_, err := Handle(context.Background(), "/default", Command{Method: "threads/start", Params: json.RawMessage(`{"project_id":` + value + `}`)}, func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatal("invalid project reached Codex")
			return nil, nil
		})
		if err == nil {
			t.Fatal(value)
		}
	}
}

func TestStandaloneThreadUsesModexHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	want := filepath.Join(home, "Documents", "Modex")
	_, err := Handle(context.Background(), "/selected-project", Command{Method: "threads/start", Params: json.RawMessage(`{"standalone":true}`)}, func(_ context.Context, method string, value any) (json.RawMessage, error) {
		p := value.(map[string]any)
		if method != "thread/start" || p["cwd"] != want {
			t.Fatalf("%s: %v", method, p)
		}
		if project, present := p["projectId"]; !present || project != nil {
			t.Fatalf("project inherited: %v", p)
		}
		if info, err := os.Stat(want); err != nil || !info.IsDir() {
			t.Fatal("missing Codex folder", err)
		}
		return json.Marshal(map[string]any{"thread": map[string]any{"id": "standalone", "cwd": want}})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStandaloneThreadRejectsConflictingSelection(t *testing.T) {
	for _, params := range []string{`{"standalone":true,"project_id":"p1"}`, `{"standalone":true,"workspace":` + testJSONString(testAbsPath("other")) + `}`, `{"standalone":null}`, `{"standalone":"true"}`} {
		_, err := Handle(context.Background(), testAbsPath("work"), Command{Method: "threads/start", Params: json.RawMessage(params)}, func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatal("invalid request reached Codex")
			return nil, nil
		})
		if err == nil {
			t.Fatal(params)
		}
	}
}

func TestDeleteRemoteProject(t *testing.T) {
	cmd, err := DecodeCommand([]byte(`{"id":1,"method":"projects/delete","params":{"project_id":"p1","confirm":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	called := false
	result, err := Handle(context.Background(), "/default", cmd, func(_ context.Context, method string, value any) (json.RawMessage, error) {
		called = true
		p := value.(map[string]any)
		if method != "project/delete" || p["projectId"] != "p1" || len(p) != 1 {
			t.Fatalf("%s: %v", method, p)
		}
		return json.RawMessage(`{}`), nil
	})
	if err != nil || !called {
		t.Fatalf("called=%v err=%v", called, err)
	}
	raw, _ := json.Marshal(result)
	if !strings.Contains(string(raw), `"deleted":true`) || !strings.Contains(string(raw), `"project_id":"p1"`) {
		t.Fatalf("result=%s", raw)
	}
}

func TestDeleteRemoteProjectRejectsInvalidOrUnconfirmedInput(t *testing.T) {
	cases := []string{
		`{"project_id":"p1"}`,
		`{"project_id":"p1","confirm":false}`,
		`{"project_id":"p1","confirm":null}`,
		`{"confirm":true}`,
		`{"project_id":"","confirm":true}`,
		`{"project_id":" p1 ","confirm":true}`,
		`{"project_id":"bad\nid","confirm":true}`,
		`{"project_id":"p1","confirm":true,"extra":"nope"}`,
	}
	for _, params := range cases {
		_, err := Handle(context.Background(), "/default", Command{Method: "projects/delete", Params: json.RawMessage(params)}, func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatalf("invalid delete %s reached Codex", params)
			return nil, nil
		})
		if err == nil {
			t.Fatalf("expected error for %s", params)
		}
	}
}
