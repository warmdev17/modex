package antigravity

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/historycompact"
)

func TestCompactHistoryTurnPagingJumpAndActivity(t *testing.T) {
	wsCanon, bin, state := stage3RouterFixture(t)
	exit0 := 0
	r := New(context.Background(), bin, wsCanon, state)
	t.Cleanup(r.Close)

	startRes, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/start",
		Params: json.RawMessage(`{"agent":"antigravity"}`),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/start: handled=%v err=%v", handled, err)
	}
	id := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	r.mu.Lock()
	c := r.chats[id]
	c.loaded = true
	c.messages = []message{
		{ID: "u1", Role: "user", Text: "first prompt", Turn: "t1"},
		{ID: "r1", Role: "reasoning", Text: "plan 1", Turn: "t1", Status: "completed"},
		{ID: "c1", Role: "command", Command: "cat main.go", Text: "pkg", Turn: "t1", Status: "completed", ExitCode: &exit0},
		{ID: "c2", Role: "command", Command: "go test", Text: "ok", Turn: "t1", Status: "completed", ExitCode: &exit0},
		{ID: "a1", Role: "assistant", Text: "done 1", Turn: "t1", Status: "completed"},
		{ID: "u2", Role: "user", Text: "second prompt", Turn: "t2"},
		{ID: "a2", Role: "assistant", Text: "done 2", Turn: "t2", Status: "completed"},
		{ID: "u3", Role: "user", Text: "third prompt", Turn: "t3"},
		{ID: "c3", Role: "command", Command: "rg foo", Text: "hit", Turn: "t3", Status: "completed", ExitCode: &exit0},
		{ID: "a3", Role: "assistant", Text: "done 3", Turn: "t3", Status: "completed"},
	}
	r.mu.Unlock()

	call := func(method string, params map[string]any) map[string]any {
		raw, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, nil)
		if !handled || err != nil {
			t.Fatalf("%s failed: handled=%v err=%v", method, handled, err)
		}
		return res.(map[string]any)
	}

	latest := call("threads/read", map[string]any{
		"thread_id":            c.ID,
		"workspace":            wsCanon,
		"include_turns":        true,
		"limit":                1,
		"view":                 "compact",
		"include_prompt_index": true,
	})
	msgs := latest["messages"].([]message)
	if len(msgs) != 3 || msgs[0].ID != "u3" || msgs[1].Role != "turn_summary" || msgs[2].ID != "a3" {
		t.Fatalf("unexpected latest compact page: %+v", msgs)
	}
	pidx := latest["prompt_index"].([]historycompact.PromptIndexEntry)
	if len(pidx) != 3 || pidx[0].Cursor != "turn:0" || pidx[2].Cursor != "turn:7" {
		t.Fatalf("unexpected prompt_index: %+v", pidx)
	}

	jumped := call("threads/read", map[string]any{
		"thread_id":     c.ID,
		"workspace":     wsCanon,
		"include_turns": true,
		"limit":         1,
		"view":          "compact",
		"cursor":        pidx[0].Cursor,
	})
	jmsgs := jumped["messages"].([]message)
	if len(jmsgs) != 3 || jmsgs[0].ID != "u1" || jmsgs[1].Role != "turn_summary" || jmsgs[2].ID != "a1" {
		t.Fatalf("unexpected jumped page: %+v", jmsgs)
	}
	if jmsgs[1].TurnSummary == nil || jmsgs[1].TurnSummary.TotalSteps != 3 {
		t.Fatalf("expected 3 summarized steps in t1, got %+v", jmsgs[1].TurnSummary)
	}
	if jumped["after_cursor"] != "5" {
		t.Fatalf("expected after_cursor=5, got %v", jumped["after_cursor"])
	}

	fwd := call("threads/read", map[string]any{
		"thread_id":     c.ID,
		"workspace":     wsCanon,
		"include_turns": true,
		"limit":         2,
		"view":          "compact",
		"after_cursor":  jumped["after_cursor"],
	})
	if fwd["after_cursor"] != nil {
		t.Fatalf("expected after_cursor nil at tail, got %v", fwd["after_cursor"])
	}

	act := call("threads/turn_activity", map[string]any{
		"thread_id": c.ID,
		"workspace": wsCanon,
		"turn_id":   "t1",
	})
	work := act["messages"].([]message)
	if len(work) != 3 || work[0].ID != "r1" || work[1].ID != "c1" || work[2].ID != "c2" {
		t.Fatalf("unexpected turn_activity: %+v", work)
	}
}
