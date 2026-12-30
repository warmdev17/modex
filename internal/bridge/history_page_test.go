package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestHistoryPageUsesNativeTurnsAndReturnsChronologicalMessages(t *testing.T) {
	calls := []string{}
	caller := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		calls = append(calls, method)
		p := params.(map[string]any)
		if method == "thread/read" {
			if p["includeTurns"] != false {
				t.Fatal("paged history loaded all turns")
			}
			return json.RawMessage(`{"thread":{"id":"one","cwd":"/work"}}`), nil
		}
		if method != "thread/turns/list" || p["limit"] != 10 || p["itemsView"] != "full" || p["sortDirection"] != "desc" {
			t.Fatalf("unexpected pagination %s %v", method, p)
		}
		return json.RawMessage(`{"data":[{"id":"new","status":"completed","items":[{"id":"b","type":"agentMessage","text":"new"}]},{"id":"old","status":"completed","items":[{"id":"a","type":"agentMessage","text":"old"}]}],"nextCursor":"opaque"}`), nil
	}
	result, err := Handle(context.Background(), "/work", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true,"limit":10}`)}, caller)
	if err != nil {
		t.Fatal(err)
	}
	data := result.(map[string]any)
	messages := data["messages"].([]map[string]any)
	if len(messages) != 2 || messages[0]["text"] != "old" || messages[1]["text"] != "new" || data["next_cursor"] != "opaque" || data["history_revision"] == "" {
		t.Fatalf("bad page metadata or ordering")
	}
	if len(calls) != 2 {
		t.Fatal(calls)
	}
}

func TestHistoryPreservesQueuedQuestions(t *testing.T) {
	caller := func(_ context.Context, _ string, _ any) (json.RawMessage, error) {
		return json.RawMessage(`{"thread":{"id":"one","cwd":"/work","turns":[{"id":"turn","items":[{"id":"call_fixture","type":"agentMessage","text":"","questions":[{"title":"Platform?","options":["Android","Linux"]}]}]}]}}`), nil
	}
	result, err := Handle(context.Background(), "/work", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true}`)}, caller)
	if err != nil {
		t.Fatal(err)
	}
	messages := result.(map[string]any)["messages"].([]map[string]any)
	if len(messages) != 1 || !strings.Contains(fmt.Sprint(messages[0]["questions"]), "Platform?") {
		t.Fatalf("queued question missing from history: %v", messages)
	}
}

func TestHistoryPageRejectsInvalidParametersAndWrongWorkspace(t *testing.T) {
	for _, params := range []string{`"limit":0`, `"limit":51`, `"limit":null`, `"limit":1.5`, `"limit":10,"cursor":123`, `"cursor":"x"`} {
		_, err := Handle(context.Background(), "/work", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true,` + params + `}`)}, func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatal("invalid params reached provider")
			return nil, nil
		})
		if err == nil {
			t.Fatal(params)
		}
	}
	calls := 0
	_, err := Handle(context.Background(), "/work", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true,"limit":10}`)}, func(_ context.Context, m string, _ any) (json.RawMessage, error) {
		calls++
		return json.RawMessage(`{"thread":{"id":"one","cwd":"/elsewhere"}}`), nil
	})
	if err == nil || !strings.Contains(err.Error(), "outside workspace") || calls != 1 {
		t.Fatalf("workspace guard: %v %d", err, calls)
	}
}

func TestHistoryPageCursorContinuationAndRepeatedCursor(t *testing.T) {
	for _, next := range []string{"", "same"} {
		_, cursor, _, err := fetchHistoryPage(func(method string, params any) (json.RawMessage, error) {
			if method == "thread/read" {
				return json.RawMessage(`{"thread":{"id":"one","cwd":"/work"}}`), nil
			}
			if params.(map[string]any)["cursor"] != "same" {
				t.Fatal("continuation cursor lost")
			}
			return json.RawMessage(`{"data":[],"nextCursor":"` + next + `"}`), nil
		}, "/work", "one", 10, "same")
		if next == "same" && err == nil {
			t.Fatal("repeated cursor accepted")
		}
		if next == "" && (err != nil || cursor != "") {
			t.Fatalf("empty last page: %v", err)
		}
	}
}

func TestHistoryRevisionInvalidatesPreAgentCache(t *testing.T) {
	const meta = `{"thread":{"id":"one","cwd":"/work"}}`
	const page = `{"data":[],"nextCursor":""}`
	_, _, revision, err := fetchHistoryPage(func(method string, _ any) (json.RawMessage, error) {
		if method == "thread/read" {
			return json.RawMessage(meta), nil
		}
		return json.RawMessage(page), nil
	}, "/work", "one", 10, "")
	old := fmt.Sprintf("%x", sha256.Sum256([]byte(meta+page)))
	if err != nil || revision == old {
		t.Fatalf("history revision may reuse a cache with no agent activities: %q (%v)", revision, err)
	}
}

func TestHistoryPageHalvesLimitAndFallsBackToSummaryOnOversizedFrame(t *testing.T) {
	const meta = `{"thread":{"id":"one","cwd":"/work"}}`

	t.Run("halves full limit until page succeeds", func(t *testing.T) {
		var calls []string
		turns, cursor, _, err := fetchHistoryPage(func(method string, params any) (json.RawMessage, error) {
			if method == "thread/read" {
				return json.RawMessage(meta), nil
			}
			p := params.(map[string]any)
			calls = append(calls, fmt.Sprintf("%v:%v", p["itemsView"], p["limit"]))
			if p["limit"].(int) > 2 {
				return nil, errUpstreamFrameTooLarge
			}
			return json.RawMessage(`{"data":[{"id":"turn-2"}],"nextCursor":"c2"}`), nil
		}, "/work", "one", 10, "")
		if err != nil {
			t.Fatalf("expected halved limit fetch to succeed, got %v", err)
		}
		var gotResp struct {
			Thread struct {
				Turns []json.RawMessage `json:"turns"`
			} `json:"thread"`
		}
		if err := json.Unmarshal(turns, &gotResp); err != nil {
			t.Fatalf("unmarshal turns %s: %v", turns, err)
		}
		if len(gotResp.Thread.Turns) != 1 || cursor != "c2" {
			t.Fatalf("unexpected result turns=%d (%s) cursor=%q", len(gotResp.Thread.Turns), turns, cursor)
		}
		want := "full:10,full:5,full:2"
		if got := fmt.Sprintf("%s", stringsJoin(calls, ",")); got != want {
			t.Fatalf("attempt sequence = %q, want %q", got, want)
		}
	})

	t.Run("falls back to summary at original limit after limit 1 fails", func(t *testing.T) {
		var calls []string
		turns, cursor, _, err := fetchHistoryPage(func(method string, params any) (json.RawMessage, error) {
			if method == "thread/read" {
				return json.RawMessage(meta), nil
			}
			p := params.(map[string]any)
			calls = append(calls, fmt.Sprintf("%v:%v", p["itemsView"], p["limit"]))
			if p["itemsView"] == "full" {
				return nil, errUpstreamFrameTooLarge
			}
			return json.RawMessage(`{"data":[{"id":"turn-1"},{"id":"turn-2"}],"nextCursor":"c-sum"}`), nil
		}, "/work", "one", 10, "")
		if err != nil {
			t.Fatalf("expected summary fallback to succeed, got %v", err)
		}
		var gotResp struct {
			Thread struct {
				Turns []json.RawMessage `json:"turns"`
			} `json:"thread"`
		}
		if err := json.Unmarshal(turns, &gotResp); err != nil {
			t.Fatalf("unmarshal summary turns %s: %v", turns, err)
		}
		if len(gotResp.Thread.Turns) != 2 || cursor != "c-sum" {
			t.Fatalf("unexpected summary result turns=%d (%s) cursor=%q", len(gotResp.Thread.Turns), turns, cursor)
		}
		want := "full:10,full:5,full:2,full:1,summary:10"
		if got := fmt.Sprintf("%s", stringsJoin(calls, ",")); got != want {
			t.Fatalf("attempt sequence = %q, want %q", got, want)
		}
	})
}

func stringsJoin(items []string, sep string) string {
	out := ""
	for i, item := range items {
		if i > 0 {
			out += sep
		}
		out += item
	}
	return out
}

func TestCompactHistoryViewAndTurnActivity(t *testing.T) {
	caller := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case "thread/read":
			p := params.(map[string]any)
			if p["includeTurns"] == false {
				return json.RawMessage(`{"thread":{"id":"one","cwd":"/work"}}`), nil
			}
			return json.RawMessage(`{"thread":{"id":"one","cwd":"/work","turns":[{"id":"t1","status":"completed","items":[{"id":"u1","type":"userMessage","content":[{"type":"text","text":"build it"}]},{"id":"r1","type":"reasoning","summary":["plan"]},{"id":"c1","type":"commandExecution","command":"go test","aggregatedOutput":"PASS","status":"completed","exitCode":0},{"id":"a1","type":"agentMessage","text":"all green"}]},{"id":"t2","status":"inProgress","items":[{"id":"u2","type":"userMessage","content":[{"type":"text","text":"live step"}]},{"id":"c2","type":"commandExecution","command":"go build","status":"inProgress"}]}]}}`), nil
		case "thread/turns/list":
			return json.RawMessage(`{"data":[{"id":"t2","status":"inProgress","items":[{"id":"u2","type":"userMessage","content":[{"type":"text","text":"live step"}]},{"id":"c2","type":"commandExecution","command":"go build","status":"inProgress"}]},{"id":"t1","status":"completed","items":[{"id":"u1","type":"userMessage","content":[{"type":"text","text":"build it"}]},{"id":"r1","type":"reasoning","summary":["plan"]},{"id":"c1","type":"commandExecution","command":"go test","aggregatedOutput":"PASS","status":"completed","exitCode":0},{"id":"a1","type":"agentMessage","text":"all green"}]}],"nextCursor":""}`), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	}

	compactRes, err := Handle(context.Background(), "/work", Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"one","include_turns":true,"limit":10,"view":"compact","include_prompt_index":true}`),
	}, caller)
	if err != nil {
		t.Fatal(err)
	}
	data := compactRes.(map[string]any)
	msgs := data["messages"].([]map[string]any)
	if len(msgs) != 5 {
		t.Fatalf("expected 5 compact msgs (u1, summary, a1, u2, c2), got %d: %+v", len(msgs), msgs)
	}
	if msgs[1]["role"] != "turn_summary" || msgs[1]["turn_id"] != "t1" {
		t.Fatalf("expected turn_summary for t1, got %+v", msgs[1])
	}
	if !strings.HasPrefix(data["history_revision"].(string), "compact-v1:") {
		t.Fatalf("expected compact revision prefix, got %q", data["history_revision"])
	}
	pidx, ok := data["prompt_index"]
	if !ok || !strings.Contains(fmt.Sprint(pidx), "build it") {
		t.Fatalf("expected prompt_index with build it, got %+v", pidx)
	}

	actRes, err := Handle(context.Background(), "/work", Command{
		Method: "threads/turn_activity",
		Params: json.RawMessage(`{"thread_id":"one","turn_id":"t1"}`),
	}, caller)
	if err != nil {
		t.Fatal(err)
	}
	actMsgs := actRes.(map[string]any)["messages"].([]map[string]any)
	if len(actMsgs) != 2 || actMsgs[0]["role"] != "reasoning" || actMsgs[1]["role"] != "command" {
		t.Fatalf("unexpected turn_activity msgs: %+v", actMsgs)
	}
}
