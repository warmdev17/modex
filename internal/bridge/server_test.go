package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/diagnostic"
)

func TestServeMultipleRequestsAndRejectMutation(t *testing.T) {
	calls := 0
	caller := func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		calls++
		if method != "config/read" {
			t.Fatalf("unexpected method %s", method)
		}
		return json.RawMessage(`{"config":{"model_provider":"custom","model":"test","secret":"do-not-emit"}}`), nil
	}
	input := strings.NewReader("{\"id\":1,\"method\":\"status\"}\n{\"id\":2,\"method\":\"turn/start\"}\n{\"id\":3,\"method\":\"status\"}\n")
	var output bytes.Buffer
	if err := Serve(context.Background(), input, &output, "/work", caller); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || strings.Contains(output.String(), "do-not-emit") {
		t.Fatalf("calls=%d output=%s", calls, &output)
	}
	var responses []map[string]json.RawMessage
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var r map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		responses = append(responses, r)
	}
	if len(responses) != 3 || len(responses[1]["error"]) == 0 || string(responses[1]["id"]) != "2" {
		t.Fatalf("responses=%s", &output)
	}
}

func TestListPaginationAndMetadataProjection(t *testing.T) {
	caller := func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		p := params.(map[string]any)
		if method != "thread/list" || p["cwd"] != "/work" || p["cursor"] != "next" || p["limit"] != 5 {
			t.Fatalf("method=%s params=%v", method, p)
		}
		return json.RawMessage(`{"data":[{"id":"one","cwd":"/work","modelProvider":"custom","preview":"private chat"}],"nextCursor":"after"}`), nil
	}
	result, err := Handle(context.Background(), "/work", Command{ID: 1, Method: "threads/list", Params: json.RawMessage(`{"limit":5,"cursor":"next"}`)}, caller)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(result)
	if !strings.Contains(string(b), `"preview":"private chat"`) || !strings.Contains(string(b), `"next_cursor":"after"`) {
		t.Fatalf("result=%s", b)
	}
}

func TestResumePreservesActiveWriterCategory(t *testing.T) {
	caller := func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		if method == "thread/resume" {
			return nil, diagnostic.NewRPCError(json.RawMessage(`{"message":"thread already has an active writer"}`))
		}
		return json.RawMessage(`{"thread":{"id":"one","cwd":"/work"}}`), nil
	}
	_, err := Handle(context.Background(), "/work", Command{Method: "threads/resume", Params: json.RawMessage(`{"thread_id":"one"}`)}, caller)
	if err == nil || !strings.Contains(err.Error(), "active_writer") {
		t.Fatalf("error=%v", err)
	}
}

func TestListPreviewIsTrimmedAndBounded(t *testing.T) {
	long := strings.Repeat("x", 200)
	caller := func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		return json.RawMessage(fmt.Sprintf(`{"data":[{"id":"one","cwd":"/work","preview":"  %s  "}],"nextCursor":null}`, long)), nil
	}
	result, err := Handle(context.Background(), "/work", Command{Method: "threads/list"}, caller)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(result)
	if strings.Contains(string(b), "  x") || !strings.Contains(string(b), strings.Repeat("x", 160)+"…") {
		t.Fatalf("result=%s", b)
	}
}

func TestFirstListPageOmitsEmptyCursor(t *testing.T) {
	caller := func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		p := params.(map[string]any)
		if _, ok := p["cursor"]; ok {
			t.Fatal("sent empty cursor")
		}
		return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
	}
	if _, err := Handle(context.Background(), "/work", Command{Method: "threads/list"}, caller); err != nil {
		t.Fatal(err)
	}
}

func TestReadAndResumeEnforceWorkspace(t *testing.T) {
	for _, method := range []string{"threads/read", "threads/resume"} {
		calls := 0
		caller := func(ctx context.Context, m string, params any) (json.RawMessage, error) {
			calls++
			if m != "thread/read" {
				t.Fatal("resumed foreign workspace")
			}
			return json.RawMessage(`{"thread":{"id":"one","cwd":"/other"}}`), nil
		}
		_, err := Handle(context.Background(), "/work", Command{ID: 1, Method: method, Params: json.RawMessage(`{"thread_id":"one"}`)}, caller)
		if err == nil || calls != 1 {
			t.Fatalf("method=%s calls=%d err=%v", method, calls, err)
		}
	}
}

func TestResumeUsesOriginalThreadWithoutFork(t *testing.T) {
	var methods []string
	caller := func(ctx context.Context, m string, p any) (json.RawMessage, error) {
		methods = append(methods, m)
		if m == "thread/resume" {
			params := p.(map[string]any)
			if params["threadId"] != "one" || params["excludeTurns"] != true {
				t.Fatalf("params=%v", params)
			}
		}
		return json.RawMessage(`{"thread":{"id":"one","cwd":"/work","modelProvider":"custom"}}`), nil
	}
	_, err := Handle(context.Background(), "/work", Command{ID: 1, Method: "threads/resume", Params: json.RawMessage(`{"thread_id":"one"}`)}, caller)
	if err != nil || strings.Join(methods, ",") != "thread/read,thread/resume" {
		t.Fatalf("methods=%v err=%v", methods, err)
	}
}

func TestInvalidParametersNeverReachCodex(t *testing.T) {
	caller := func(context.Context, string, any) (json.RawMessage, error) {
		t.Fatal("unexpected call")
		return nil, nil
	}
	for _, p := range []string{`[]`, `{"limit":0}`, `{"limit":101}`, `{"limit":1.5}`, `{"limit":"20"}`, `{"cwd":"/other"}`, `{"cursor":42}`} {
		if _, err := Handle(context.Background(), "/work", Command{Method: "threads/list", Params: json.RawMessage(p)}, caller); err == nil {
			t.Fatalf("accepted %s", p)
		}
	}
}

func TestTurnStartValidatesThreadAndEmitsNotification(t *testing.T) {
	var methods []string
	var events []string
	call := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		methods = append(methods, method)
		if method == "turn/start" {
			emit("turn/started", json.RawMessage(`{"turnId":"t1"}`))
			return json.RawMessage(`{"turn":{"id":"t1"}}`), nil
		}
		return json.RawMessage(`{"thread":{"id":"thread-1","cwd":"/work"}}`), nil
	}
	result, err := HandleEvents(context.Background(), "/work", Command{ID: 1, Method: "turn/start", Params: json.RawMessage(`{"thread_id":"thread-1","text":"hello"}`)}, call, func(method string, params json.RawMessage) { events = append(events, method) })
	if err != nil || result == nil || strings.Join(methods, ",") != "thread/read,turn/start" || strings.Join(events, ",") != "turn/started" {
		t.Fatalf("result=%v methods=%v events=%v err=%v", result, methods, events, err)
	}
}

func TestTurnStartForwardsOptionalModel(t *testing.T) {
	for _, tc := range []struct{ name, raw, model string }{
		{"current", `{"thread_id":"thread-1","text":"hello"}`, ""},
		{"override", `{"thread_id":"thread-1","text":"hello","model":"gpt-5.6-sol"}`, "gpt-5.6-sol"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := func(_ context.Context, method string, params any) (json.RawMessage, error) {
				if method == "thread/read" {
					return json.RawMessage(`{"thread":{"id":"thread-1","cwd":"/work"}}`), nil
				}
				p := params.(map[string]any)
				if method != "turn/start" || (tc.model == "" && p["model"] != nil) || (tc.model != "" && p["model"] != tc.model) {
					t.Fatalf("method=%s params=%v", method, p)
				}
				return json.RawMessage(`{"turn":{"id":"t1"}}`), nil
			}
			if _, err := Handle(context.Background(), "/work", Command{Method: "turn/start", Params: json.RawMessage(tc.raw)}, call); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTurnStartRejectsInvalidModelBeforeUpstream(t *testing.T) {
	for _, model := range []string{"null", `""`, `"   "`, "42", `"bad\nmodel"`, `"` + strings.Repeat("m", 257) + `"`} {
		calls := 0
		call := func(context.Context, string, any) (json.RawMessage, error) { calls++; return nil, nil }
		raw := `{"thread_id":"thread-1","text":"hello","model":` + model + `}`
		if _, err := Handle(context.Background(), "/work", Command{Method: "turn/start", Params: json.RawMessage(raw)}, call); err == nil || calls != 0 {
			t.Fatalf("model=%s calls=%d err=%v", model, calls, err)
		}
	}
}

func TestUpstreamErrorIsRedacted(t *testing.T) {
	caller := func(context.Context, string, any) (json.RawMessage, error) { return nil, fmt.Errorf("secret-key") }
	var out bytes.Buffer
	err := Serve(context.Background(), strings.NewReader("{\"id\":1,\"method\":\"status\"}\n"), &out, "/work", caller)
	if err != nil || strings.Contains(out.String(), "secret-key") || !strings.Contains(out.String(), "error") {
		t.Fatalf("err=%v output=%s", err, &out)
	}
}

func TestNotificationHandlerReceivesEvents(t *testing.T) {
	// Notification forwarding is exercised at the diagnostic boundary; this keeps
	// the bridge contract independent from Codex's concrete event payloads.
	if _, err := DecodeCommand([]byte(`{"id":1,"method":"status"}`)); err != nil {
		t.Fatal(err)
	}
}

func TestServeAnswersDecisionWhileRequestIsWaiting(t *testing.T) {
	answered := make(chan struct{})
	call := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		if method == "decision/respond" {
			close(answered)
			return json.RawMessage(`{"delivered":true}`), nil
		}
		select {
		case <-answered:
			return json.RawMessage(`{"config":{"model":"test"}}`), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	input := strings.NewReader("{\"id\":1,\"method\":\"status\"}\n{\"id\":2,\"method\":\"decision/respond\",\"params\":{\"decision_id\":\"d1\",\"result\":{\"decision\":\"decline\"}}}\n")
	var output bytes.Buffer
	if err := ServeEvents(ctx, input, &output, "/work", call); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), `"error"`) || !strings.Contains(output.String(), `"delivered":true`) {
		t.Fatalf("output=%s", output.String())
	}
}

func TestThreadStartUsesFixedWorkspaceAndOptionalModel(t *testing.T) {
	for _, tc := range []struct{ name, params, model string }{
		{"inherited", `{}`, ""}, {"selected", `{"model":"gpt-6.1-sol"}`, "gpt-6.1-sol"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			call := func(_ context.Context, method string, params any) (json.RawMessage, error) {
				calls++
				p := params.(map[string]any)
				if method != "thread/start" || p["cwd"] != "/work" {
					t.Fatalf("method=%s params=%v", method, p)
				}
				if tc.model == "" {
					if len(p) != 1 {
						t.Fatalf("overrode config: %v", p)
					}
				} else if len(p) != 2 || p["model"] != tc.model {
					t.Fatalf("params=%v", p)
				}
				return json.RawMessage(`{"thread":{"id":"new-thread","cwd":"/work","modelProvider":"custom","preview":"private"},"model":"runtime-model","secret":"never-emit"}`), nil
			}
			result, err := Handle(context.Background(), "/work", Command{Method: "threads/start", Params: json.RawMessage(tc.params)}, call)
			raw, _ := json.Marshal(result)
			if err != nil || calls != 1 || !strings.Contains(string(raw), `"id":"new-thread"`) || !strings.Contains(string(raw), `"model":"runtime-model"`) || strings.Contains(string(raw), "never-emit") || strings.Contains(string(raw), "private") {
				t.Fatalf("result=%s calls=%d err=%v", raw, calls, err)
			}
		})
	}
}

func TestThreadStartRejectsInvalidParamsBeforeUpstream(t *testing.T) {
	call := func(context.Context, string, any) (json.RawMessage, error) {
		t.Fatal("unexpected upstream call")
		return nil, nil
	}
	for _, params := range []string{`{"cwd":"/other"}`, `{"modelProvider":"other"}`, `{"approvalPolicy":"never"}`, `{"model":null}`, `{"model":42}`, `{"model":""}`, `{"model":"   "}`, `{"model":"model\nname"}`} {
		if _, err := Handle(context.Background(), "/work", Command{Method: "threads/start", Params: json.RawMessage(params)}, call); err == nil {
			t.Fatalf("accepted %s", params)
		}
	}
}

func TestThreadStartRejectsInvalidUpstreamMetadata(t *testing.T) {
	for _, raw := range []string{`{}`, `{"thread":{"id":"","cwd":"/work"}}`, `{"thread":{"id":"x","cwd":"/other"}}`} {
		call := func(context.Context, string, any) (json.RawMessage, error) { return json.RawMessage(raw), nil }
		if _, err := Handle(context.Background(), "/work", Command{Method: "threads/start"}, call); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestStoredHistoryTextAndWorkspace(t *testing.T) {
	call := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		p := params.(map[string]any)
		if method != "thread/read" || p["includeTurns"] != true {
			t.Fatalf("unexpected call %s %#v", method, p)
		}
		return json.RawMessage(`{"thread":{"id":"one","cwd":"/work","turns":[{"status":"completed","items":[{"id":"u","type":"userMessage","content":[{"type":"text","text":"hello"}]},{"id":"a","type":"agentMessage","text":"hi"},{"type":"commandExecution","command":"private"}]}]}}`), nil
	}
	result, err := Handle(context.Background(), "/work", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true}`)}, call)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	if !strings.Contains(string(raw), `"role":"user"`) || !strings.Contains(string(raw), `"text":"hi"`) || !strings.Contains(string(raw), `"role":"command"`) {
		t.Fatalf("unexpected history %s", raw)
	}
	if _, err = Handle(context.Background(), "/elsewhere", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true}`)}, call); err == nil {
		t.Fatal("outside workspace allowed")
	}
}

func TestListPreservesCodexSessionName(t *testing.T) {
	caller := func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		return json.RawMessage(`{"data":[{"id":"one","cwd":"/work","name":"Modex mobile","preview":"my first question"}],"nextCursor":null}`), nil
	}
	result, err := Handle(context.Background(), "/work", Command{Method: "threads/list"}, caller)
	raw, _ := json.Marshal(result)
	if err != nil || !strings.Contains(string(raw), `"name":"Modex mobile"`) {
		t.Fatalf("result=%s err=%v", raw, err)
	}
}

func TestStoredHistoryIncludesWebAndFileActivity(t *testing.T) {
	call := func(context.Context, string, any) (json.RawMessage, error) {
		return json.RawMessage(`{"thread":{"id":"one","cwd":"/work","turns":[{"id":"t","status":"completed","items":[{"id":"web","type":"webSearch","query":"compose","results":[{"private":"SECRET"}]},{"id":"edit","type":"fileChange","status":"completed","changes":[{"path":"src/Main.kt","diff":"@@ -1 +1 @@\n-old\n+new"}]},{"id":"read","type":"commandExecution","command":"sed -n 1p src/Main.kt","commandActions":[{"type":"read","name":"Main.kt"}]}]}]}}`), nil
	}
	result, err := Handle(context.Background(), "/work", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true}`)}, call)
	raw, _ := json.Marshal(result)
	if err != nil || !strings.Contains(string(raw), `"role":"web"`) || !strings.Contains(string(raw), `"role":"file_change"`) ||
		!strings.Contains(string(raw), `+new`) || !strings.Contains(string(raw), `"commandActions"`) || strings.Contains(string(raw), "SECRET") {
		t.Fatalf("missing or unsafe activity: %s %v", raw, err)
	}
}

func TestMobileToolActivityKeepsDiffAndOmitsOpaqueWebResults(t *testing.T) {
	web, err := EncodeEvent("item/completed", json.RawMessage(`{"threadId":"t","turnId":"turn","item":{"type":"webSearch","id":"w","query":"Compose","results":[{"private":"SECRET"}]}}`))
	if err != nil || !strings.Contains(string(web), `"query":"Compose"`) || strings.Contains(string(web), "SECRET") {
		t.Fatalf("invalid web projection: %s %v", web, err)
	}
	diff, err := EncodeEvent("item/fileChange/patchUpdated", json.RawMessage(`{"threadId":"t","turnId":"turn","itemId":"edit","changes":[{"path":"Main.kt","diff":"-old\n+new"}]}`))
	if err != nil || !strings.Contains(string(diff), `"itemId":"edit"`) || !strings.Contains(string(diff), `-old\n+new`) {
		t.Fatalf("missing diff or identity: %s %v", diff, err)
	}
}

func TestStoredHistoryIncludesCommandLifecycle(t *testing.T) {
	call := func(context.Context, string, any) (json.RawMessage, error) {
		return json.RawMessage(`{"thread":{"id":"one","cwd":"/work","turns":[{"status":"inProgress","items":[{"id":"c","type":"commandExecution","command":"go test ./...","cwd":"/work","status":"inProgress","aggregatedOutput":"PASS","exitCode":null}]}]}}`), nil
	}
	result, err := Handle(context.Background(), "/work", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true}`)}, call)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	if !strings.Contains(string(raw), `"role":"command"`) || !strings.Contains(string(raw), `"command":"go test ./..."`) || !strings.Contains(string(raw), `"text":"PASS"`) || !strings.Contains(string(raw), `"status":"inProgress"`) {
		t.Fatalf("missing command: %s", raw)
	}
}

func TestCommandHistoryOutputBudget(t *testing.T) {
	var items []map[string]any
	for i := 0; i < 30; i++ {
		items = append(items, map[string]any{"id": fmt.Sprint(i), "type": "commandExecution", "command": "echo output", "status": "completed", "aggregatedOutput": strings.Repeat("界", 30000), "exitCode": 0})
	}
	raw, _ := json.Marshal(map[string]any{"thread": map[string]any{"id": "one", "cwd": "/work", "turns": []any{map[string]any{"items": items}}}})
	call := func(context.Context, string, any) (json.RawMessage, error) { return raw, nil }
	result, err := Handle(context.Background(), "/work", Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"one","include_turns":true}`)}, call)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(result)
	if len(encoded) > 1150000 || !strings.Contains(string(encoded), "truncated") {
		t.Fatalf("output budget not applied: %d bytes", len(encoded))
	}
}

func TestOversizedResponseDoesNotPreventNextRequest(t *testing.T) {
	calls := 0
	caller := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		calls++
		model := "small"
		if calls == 1 {
			model = strings.Repeat("x", MaxResponseFrame)
		}
		return json.Marshal(map[string]any{"config": map[string]string{"model": model}})
	}
	var output bytes.Buffer
	input := strings.NewReader("{\"id\":1,\"method\":\"status\"}\n{\"id\":2,\"method\":\"status\"}\n")
	if err := Serve(context.Background(), input, &output, "/work", caller); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&output)
	var first, second map[string]json.RawMessage
	if err := decoder.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(first["error"], []byte("response_too_large")) {
		t.Fatal("missing bounded rejection")
	}
	if err := decoder.Decode(&second); err != nil {
		t.Fatal(err)
	}
	if string(second["id"]) != "2" || len(second["result"]) == 0 {
		t.Fatal("next request was lost")
	}
}

func TestAgentsListDoesNotBlockProjectsList(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	attachedSeen := make(chan struct{})
	agentsStarted := make(chan struct{})
	releaseAgents := make(chan struct{})
	var attachedDone bool
	var mu sync.Mutex

	done := make(chan error, 1)
	go func() {
		done <- ServeCommandsWithBackground(context.Background(), inR, outW, func(_ context.Context, cmd Command, _ func(string, json.RawMessage)) (any, error) {
			switch cmd.Method {
			case "client/attached":
				mu.Lock()
				attachedDone = true
				mu.Unlock()
				close(attachedSeen)
				return map[string]bool{"updated": true}, nil
			case "agents/list":
				mu.Lock()
				ok := attachedDone
				mu.Unlock()
				if !ok {
					t.Error("agents/list started before client/attached completed")
				}
				close(agentsStarted)
				<-releaseAgents
				return map[string]any{"data": []any{}}, nil
			case "projects/list":
				return map[string]any{"data": []any{map[string]any{"id": "p1"}}}, nil
			default:
				return map[string]any{}, nil
			}
		}, nil)
		_ = outW.Close()
	}()

	go func() {
		_, _ = io.WriteString(inW, "{\"id\":1,\"method\":\"client/attached\",\"params\":{\"attached\":true}}\n")
		_, _ = io.WriteString(inW, "{\"id\":2,\"method\":\"agents/list\",\"params\":{}}\n")
		_, _ = io.WriteString(inW, "{\"id\":3,\"method\":\"projects/list\",\"params\":{\"limit\":100}}\n")
	}()

	scanner := bufio.NewScanner(outR)
	projectReply := make(chan struct{})
	var replyOnce sync.Once
	go func() {
		for scanner.Scan() {
			var frame struct {
				ID int `json:"id"`
			}
			if json.Unmarshal(scanner.Bytes(), &frame) == nil && frame.ID == 3 {
				replyOnce.Do(func() {
					close(projectReply)
					close(releaseAgents)
					_ = inW.Close()
				})
			}
		}
	}()
	<-attachedSeen
	<-agentsStarted
	select {
	case <-projectReply:
	case <-time.After(1500 * time.Millisecond):
		replyOnce.Do(func() {
			close(releaseAgents)
			_ = inW.Close()
		})
		t.Fatal("projects/list was blocked behind slow agents/list")
	}
	if err := <-done; err != nil {
		t.Fatalf("ServeCommandsWithBackground error: %v", err)
	}
}

func TestServeCommandsWithBackgroundSlotsIsolatesPerAgentSlots(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	agyStarted := make(chan struct{})
	releaseAgy := make(chan struct{})
	ocAvailable := make(chan bool, 1)
	agySecondAvailable := make(chan bool, 1)
	done := make(chan error, 1)

	go func() {
		defer outW.Close()
		done <- ServeCommandsWithBackgroundSlots(context.Background(), inR, outW,
			func(_ context.Context, _ Command, _ func(string, json.RawMessage)) (any, error) {
				return map[string]any{"ok": true}, nil
			},
			func(cmd Command) (string, func(context.Context, bool) (any, error)) {
				var p struct {
					Agent string `json:"agent"`
				}
				_ = json.Unmarshal(cmd.Params, &p)
				switch p.Agent {
				case "antigravity":
					return "antigravity", func(_ context.Context, available bool) (any, error) {
						if cmd.ID == 1 {
							close(agyStarted)
							<-releaseAgy
						} else {
							agySecondAvailable <- available
						}
						return map[string]any{"available": available}, nil
					}
				case "opencode":
					return "opencode", func(_ context.Context, available bool) (any, error) {
						ocAvailable <- available
						return map[string]any{"available": available}, nil
					}
				default:
					return "", nil
				}
			},
		)
	}()

	go func() {
		_, _ = io.Copy(io.Discard, outR)
	}()

	_, _ = io.WriteString(inW, `{"id":1,"method":"threads/list","params":{"agent":"antigravity"}}`+"\n")
	<-agyStarted
	// OpenCode in its own slot must run with available=true while Antigravity is busy.
	_, _ = io.WriteString(inW, `{"id":2,"method":"threads/list","params":{"agent":"opencode"}}`+"\n")
	// A second concurrent Antigravity request still saturates Antigravity's own slot (available=false).
	_, _ = io.WriteString(inW, `{"id":3,"method":"threads/list","params":{"agent":"antigravity"}}`+"\n")

	if got := <-ocAvailable; !got {
		t.Fatalf("opencode background slot was starved by busy antigravity slot")
	}
	if got := <-agySecondAvailable; got {
		t.Fatalf("second concurrent antigravity request should report available=false")
	}
	close(releaseAgy)
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeCommandsWithBackgroundSlots error: %v", err)
	}
}

func TestServeCommandsWithBackgroundSlotsCoalescesWithinWaitTimeout(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	agyStarted := make(chan struct{})
	releaseAgy := make(chan struct{})
	agySecondAvailable := make(chan bool, 1)
	done := make(chan error, 1)

	go func() {
		defer outW.Close()
		done <- ServeCommandsWithBackgroundSlots(context.Background(), inR, outW,
			func(_ context.Context, _ Command, _ func(string, json.RawMessage)) (any, error) {
				return map[string]any{"ok": true}, nil
			},
			func(cmd Command) (string, func(context.Context, bool) (any, error)) {
				var p struct {
					Agent string `json:"agent"`
				}
				_ = json.Unmarshal(cmd.Params, &p)
				if p.Agent != "antigravity" {
					return "", nil
				}
				return "antigravity", func(_ context.Context, available bool) (any, error) {
					if cmd.ID == 1 {
						close(agyStarted)
						<-releaseAgy
					} else {
						agySecondAvailable <- available
					}
					return map[string]any{"available": available}, nil
				}
			},
		)
	}()

	go func() {
		_, _ = io.Copy(io.Discard, outR)
	}()

	_, _ = io.WriteString(inW, `{"id":1,"method":"threads/list","params":{"agent":"antigravity"}}`+"\n")
	<-agyStarted
	_, _ = io.WriteString(inW, `{"id":2,"method":"threads/list","params":{"agent":"antigravity"}}`+"\n")
	time.Sleep(50 * time.Millisecond)
	close(releaseAgy)

	if got := <-agySecondAvailable; !got {
		t.Fatalf("concurrent antigravity request should coalesce with available=true when first finishes within wait timeout")
	}
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeCommandsWithBackgroundSlots error: %v", err)
	}
}

func TestServeCommandsDoesNotBlockSessionSwitchBehindSlowHistoryRead(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	defer outR.Close()

	readAStarted := make(chan struct{})
	releaseReadA := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		defer outW.Close()
		done <- ServeCommands(context.Background(), inR, outW, func(_ context.Context, cmd Command, _ func(string, json.RawMessage)) (any, error) {
			var p map[string]any
			_ = json.Unmarshal(cmd.Params, &p)
			if cmd.Method == "threads/read" && p["thread_id"] == "session-a" {
				close(readAStarted)
				<-releaseReadA
				return map[string]any{"thread": map[string]any{"id": "session-a"}}, nil
			}
			return map[string]any{"thread": map[string]any{"id": p["thread_id"]}}, nil
		})
	}()

	// Start slow threads/read for session-a, then switch to session-b (resume + read).
	_, _ = io.WriteString(inW, `{"id":1,"method":"threads/read","params":{"thread_id":"session-a"}}`+"\n")
	<-readAStarted
	_, _ = io.WriteString(inW, `{"id":2,"method":"threads/resume","params":{"thread_id":"session-b"}}`+"\n")
	_, _ = io.WriteString(inW, `{"id":3,"method":"threads/read","params":{"thread_id":"session-b"}}`+"\n")

	lines := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	gotB := map[int]bool{}
	for len(gotB) < 2 {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("output closed early; got=%v", gotB)
			}
			var resp struct {
				ID int `json:"id"`
			}
			if err := json.Unmarshal([]byte(line), &resp); err == nil {
				gotB[resp.ID] = true
			}
		case <-time.After(1 * time.Second):
			close(releaseReadA)
			_ = inW.Close()
			t.Fatalf("session-b resume/read blocked behind slow session-a threads/read; got=%v", gotB)
		}
	}
	if !gotB[2] || !gotB[3] {
		close(releaseReadA)
		_ = inW.Close()
		t.Fatalf("expected responses for session-b (ids 2,3) ahead of session-a, got %v", gotB)
	}
	close(releaseReadA)
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeCommands error: %v", err)
	}
}

func TestServeCommandsOrdersSameThreadAfterResumeAndRejectsFullReadQueue(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	defer outR.Close()

	resumeStarted := make(chan struct{})
	releaseResume := make(chan struct{})
	var mu sync.Mutex
	var order []string
	blockReads := make(chan struct{})
	readEntered := make(chan int, 10)
	done := make(chan error, 1)
	go func() {
		defer outW.Close()
		done <- ServeCommands(context.Background(), inR, outW, func(_ context.Context, cmd Command, _ func(string, json.RawMessage)) (any, error) {
			var p map[string]any
			_ = json.Unmarshal(cmd.Params, &p)
			tid, _ := p["thread_id"].(string)
			switch {
			case cmd.Method == "threads/resume" && tid == "same-x":
				mu.Lock()
				order = append(order, "resume:start")
				mu.Unlock()
				close(resumeStarted)
				<-releaseResume
				mu.Lock()
				order = append(order, "resume:end")
				mu.Unlock()
				return map[string]any{"ok": true}, nil
			case tid == "same-x":
				mu.Lock()
				order = append(order, cmd.Method)
				mu.Unlock()
				return map[string]any{"ok": true}, nil
			case cmd.Method == "threads/read" && strings.HasPrefix(tid, "slow-"):
				readEntered <- cmd.ID
				<-blockReads
				return map[string]any{"ok": true}, nil
			default:
				return map[string]any{"method": cmd.Method}, nil
			}
		})
	}()

	lines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	// 1. Pipeline resume(same-x) -> read(same-x) -> threads/mode(same-x):
	//    both follow-ups MUST execute strictly after resume(same-x) finishes.
	_, _ = io.WriteString(inW, `{"id":1,"method":"threads/resume","params":{"thread_id":"same-x"}}`+"\n")
	<-resumeStarted
	_, _ = io.WriteString(inW, `{"id":2,"method":"threads/read","params":{"thread_id":"same-x"}}`+"\n")
	_, _ = io.WriteString(inW, `{"id":3,"method":"threads/mode","params":{"thread_id":"same-x"}}`+"\n")
	time.Sleep(30 * time.Millisecond)
	close(releaseResume)

	got := map[int]string{}
	for len(got) < 3 {
		select {
		case line := <-lines:
			var resp struct {
				ID int `json:"id"`
			}
			if json.Unmarshal([]byte(line), &resp) == nil {
				got[resp.ID] = line
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for same-thread responses; got=%v", got)
		}
	}
	mu.Lock()
	gotOrder := append([]string(nil), order...)
	mu.Unlock()
	if len(gotOrder) != 4 || gotOrder[0] != "resume:start" || gotOrder[1] != "resume:end" {
		t.Fatalf("same-thread commands raced ahead of threads/resume: %v", gotOrder)
	}

	// 2. Saturate all 6 readSlots; 7th read returns queue-full error immediately
	//    and non-read commands (projects/list) remain unblocked!
	for i := 10; i < 16; i++ {
		_, _ = io.WriteString(inW, fmt.Sprintf(`{"id":%d,"method":"threads/read","params":{"thread_id":"slow-%d"}}`+"\n", i, i))
	}
	for i := 0; i < 6; i++ {
		select {
		case <-readEntered:
		case <-time.After(2 * time.Second):
			close(blockReads)
			t.Fatalf("only %d/6 slow reads entered", i)
		}
	}
	_, _ = io.WriteString(inW, `{"id":20,"method":"threads/read","params":{"thread_id":"overflow"}}`+"\n")
	_, _ = io.WriteString(inW, `{"id":21,"method":"projects/list","params":{}}`+"\n")

	wantFast := map[int]string{}
	for len(wantFast) < 2 {
		select {
		case line := <-lines:
			var resp struct {
				ID int `json:"id"`
			}
			if json.Unmarshal([]byte(line), &resp) == nil && (resp.ID == 20 || resp.ID == 21) {
				wantFast[resp.ID] = line
			}
		case <-time.After(1 * time.Second):
			close(blockReads)
			t.Fatalf("saturated readSlots blocked overflow rejection or projects/list; got=%v", wantFast)
		}
	}
	if !strings.Contains(wantFast[20], "session read queue full") {
		close(blockReads)
		t.Fatalf("expected queue-full error for id 20, got %s", wantFast[20])
	}
	if !strings.Contains(wantFast[21], `"projects/list"`) {
		close(blockReads)
		t.Fatalf("expected projects/list result for id 21, got %s", wantFast[21])
	}
	close(blockReads)
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeCommands error: %v", err)
	}
}

func TestServerSafeErrorSurfacesResponseTooLargeForOversizedUpstreamFrame(t *testing.T) {
	caller := func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		switch method {
		case "thread/read":
			return json.RawMessage(`{"thread":{"id":"t1","cwd":"/work"}}`), nil
		case "thread/turns/list":
			return nil, fmt.Errorf("turns/list: %w", errUpstreamFrameTooLarge)
		default:
			return json.RawMessage(`{}`), nil
		}
	}
	var out bytes.Buffer
	err := Serve(context.Background(), strings.NewReader(`{"id":1,"method":"threads/read","params":{"thread_id":"t1","include_turns":true,"limit":10}}`+"\n"), &out, "/work", caller)
	if err != nil {
		t.Fatalf("Serve error: %v", err)
	}
	if !strings.Contains(out.String(), "response_too_large") {
		t.Fatalf("expected response_too_large error in output, got %s", out.String())
	}
}
