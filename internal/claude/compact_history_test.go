package claude

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/historycompact"
)

func TestClaudeCompactHistoryAndTurnActivity(t *testing.T) {
	ws := t.TempDir()
	wsCanon, err := canonicalPath(ws)
	if err != nil {
		t.Fatal(err)
	}
	exit0 := 0
	r := New(context.Background(), "", wsCanon, t.TempDir())
	c := &chat{
		chatRecord: chatRecord{ID: "cc:test-compact", Workspace: wsCanon, Name: "Compact"},
		messages: []message{
			{ID: "u1", Role: "user", Text: "first task", Turn: "t1"},
			{ID: "r1", Role: "reasoning", Text: "thinking", Turn: "t1", Status: "completed"},
			{ID: "c1", Role: "command", Command: "ls", Text: "a.go", Turn: "t1", Status: "completed", ExitCode: &exit0},
			{ID: "a1", Role: "assistant", Text: "done 1", Turn: "t1", Status: "completed"},
			{ID: "u2", Role: "user", Text: "live task", Turn: "t2"},
			{ID: "c2", Role: "command", Command: "go test", Status: "inProgress", Turn: "t2"},
		},
		active:     "t2",
		activeMsgs: nil,
	}
	r.mu.Lock()
	r.chats[c.ID] = c
	r.mu.Unlock()

	call := func(method string, params map[string]any) map[string]any {
		raw, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, nil)
		if !handled || err != nil {
			t.Fatalf("%s failed: handled=%v err=%v", method, handled, err)
		}
		return res.(map[string]any)
	}

	res := call("threads/read", map[string]any{
		"thread_id":            c.ID,
		"workspace":            wsCanon,
		"include_turns":        true,
		"limit":                2,
		"view":                 "compact",
		"include_prompt_index": true,
	})
	msgs := res["messages"].([]message)
	if len(msgs) != 5 || msgs[1].Role != "turn_summary" || msgs[4].ID != "c2" {
		t.Fatalf("unexpected compact claude msgs: %+v", msgs)
	}
	pidx := res["prompt_index"].([]historycompact.PromptIndexEntry)
	if len(pidx) != 2 || pidx[0].ID != "u1" || pidx[1].ID != "u2" {
		t.Fatalf("unexpected claude prompt_index: %+v", pidx)
	}

	act := call("threads/turn_activity", map[string]any{
		"thread_id": c.ID,
		"workspace": wsCanon,
		"turn_id":   "t1",
	})
	work := act["messages"].([]message)
	if len(work) != 2 || work[0].ID != "r1" || work[1].ID != "c1" {
		t.Fatalf("unexpected claude turn_activity: %+v", work)
	}
}
