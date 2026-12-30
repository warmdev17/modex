package opencode

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestOpenCodeCompactHistoryAndTurnActivity(t *testing.T) {
	caller := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case callSessionRead:
			return json.RawMessage(`{"id":"ses_1","location":{"directory":"/work"},"time":{"created":1,"updated":2,"idle":2}}`), nil
		case callSessionMessages:
			return json.RawMessage(`{"data":[
				{"id":"a1","type":"assistant","metadata":{"turnID":"t1"},"parts":[{"type":"text","text":"done"}]},
				{"id":"c1","type":"tool","metadata":{"turnID":"t1","tool":"bash","status":"completed","command":"ls"}},
				{"id":"u1","type":"user","metadata":{"turnID":"t1"},"parts":[{"type":"text","text":"list files"}]}
			],"cursor":{"next":null}}`), nil
		default:
			return json.RawMessage(`[]`), nil
		}
	}

	res, err := handleEvents(context.Background(), "/work", bridge.Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"ses_1","include_turns":true,"limit":10,"view":"compact","include_prompt_index":true}`),
	}, caller, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data := res.(map[string]any)
	rev, _ := data["history_revision"].(string)
	if len(rev) < 12 || rev[:11] != "compact-v1:" {
		t.Fatalf("expected compact-v1 revision prefix, got %q", rev)
	}
	if _, ok := data["prompt_index"]; !ok {
		t.Fatalf("expected prompt_index present in %+v", data)
	}

	act, err := handleEvents(context.Background(), "/work", bridge.Command{
		Method: "threads/turn_activity",
		Params: json.RawMessage(`{"thread_id":"ses_1","turn_id":"t1"}`),
	}, caller, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := act.(map[string]any)["messages"].([]map[string]any); !ok {
		t.Fatalf("expected messages slice in turn_activity: %+v", act)
	}
}
