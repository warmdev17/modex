package bridge

import (
	"context"
	"encoding/json"
	"testing"
)

func TestAllWorkspaceList(t *testing.T) {
	_, err := Handle(context.Background(), "/work", Command{Method: "threads/list", Params: json.RawMessage(`{"all_workspaces":true}`)}, func(_ context.Context, m string, v any) (json.RawMessage, error) {
		p := v.(map[string]any)
		if _, ok := p["cwd"]; ok {
			t.Fatal("still filtered by cwd")
		}
		return json.RawMessage(`{"data":[{"id":"other","cwd":"/other"}],"nextCursor":null}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func TestExplicitWorkspace(t *testing.T) {
	work := testAbsPath("work")
	other := testAbsPath("other")
	otherJSON := testJSONString(other)
	for _, method := range []string{"threads/read", "threads/resume", "turn/start"} {
		calls := 0
		_, err := Handle(context.Background(), work, Command{Method: method, Params: json.RawMessage(`{"workspace":` + otherJSON + `,"thread_id":"one"` + map[bool]string{true: `,"text":"hello"`, false: ""}[method == "turn/start"] + `}`)}, func(_ context.Context, m string, v any) (json.RawMessage, error) {
			calls++
			return json.RawMessage(`{"thread":{"id":"one","cwd":` + otherJSON + `}}`), nil
		})
		if err != nil || calls == 0 {
			t.Fatalf("%s %v", method, err)
		}
	}
	for _, path := range []string{`"relative"`, `null`, testJSONString(testAbsPath("bad\npath"))} {
		_, err := Handle(context.Background(), work, Command{Method: "threads/read", Params: json.RawMessage(`{"workspace":` + path + `,"thread_id":"one"}`)}, func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatal("called upstream")
			return nil, nil
		})
		if err == nil {
			t.Fatal(path)
		}
	}
}

func TestExplicitWorkspaceStillRejectsMismatch(t *testing.T) {
	work := testAbsPath("work")
	otherJSON := testJSONString(testAbsPath("other"))
	wrongJSON := testJSONString(testAbsPath("wrong"))
	for _, method := range []string{"threads/read", "threads/resume", "turn/start"} {
		_, err := Handle(context.Background(), work, Command{Method: method, Params: json.RawMessage(`{"workspace":` + otherJSON + `,"thread_id":"one"` + map[bool]string{true: `,"text":"hello"`, false: ``}[method == "turn/start"] + `}`)}, func(context.Context, string, any) (json.RawMessage, error) {
			return json.RawMessage(`{"thread":{"id":"one","cwd":` + wrongJSON + `}}`), nil
		})
		if err == nil {
			t.Fatalf("%s accepted mismatched project", method)
		}
	}
}

func TestSessionListUsesInteractiveSourcesInEveryWorkspaceMode(t *testing.T) {
	for _, params := range []string{`{}`, `{"all_workspaces":true}`} {
		_, err := Handle(context.Background(), "/work", Command{Method: "threads/list", Params: json.RawMessage(params)}, func(_ context.Context, _ string, v any) (json.RawMessage, error) {
			kinds := v.(map[string]any)["sourceKinds"].([]string)
			if len(kinds) != 3 || kinds[0] != "cli" || kinds[1] != "vscode" || kinds[2] != "appServer" {
				t.Fatalf("internal sources included: %v", kinds)
			}
			return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
