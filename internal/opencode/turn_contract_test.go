package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

func TestFinalHistorySteerKeepsOriginalTurn(t *testing.T) {
	var messages []message
	_ = json.Unmarshal([]byte(`[{"id":"u1","type":"user","text":"start"},{"id":"a1","type":"assistant"},{"id":"u2","type":"user","text":"steer","metadata":{"modex_turn_id":"u1"}},{"id":"a2","type":"assistant"}]`), &messages)
	_, active, id := projectMessages("s", "/work", messages)
	if !active || id != "u1" {
		t.Fatalf("active=%v id=%q", active, id)
	}
}

func TestPagedHistoryRetainsLiveTurnWithoutUserAnchor(t *testing.T) {
	work := testAbsPath("work")
	synth := NewSynthesizer(work, nil)
	synth.StartTurn("ses_1", "msg_start", work)
	call := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		if method == callSessionRead {
			return json.RawMessage(testSessionBody()), nil
		}
		return json.RawMessage(`{"data":[{"id":"msg_assistant","type":"assistant"}],"cursor":{"next":"older"}}`), nil
	}
	cmd := bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"ses_1","include_turns":true,"limit":1}`)}
	result, err := handleEvents(context.Background(), work, cmd, call, nil, synth)
	if err != nil {
		t.Fatal(err)
	}
	fields := result.(map[string]any)
	if fields["active_turn"] != true || fields["active_turn_id"] != "msg_start" {
		t.Fatalf("history returned wrong turn: %+v", fields)
	}
}

func TestFinalReconcileRejectsMissingAnchor(t *testing.T) {
	c := &eventCollector{}
	s := NewSynthesizer("/work", c.emit)
	s.StartTurn("s", "new", "/work")
	var session session
	session.ID = "s"
	session.Outcome = "succeeded"
	var messages []message
	_ = json.Unmarshal([]byte(`[{"id":"old","type":"user"},{"id":"answer","type":"assistant","text":"stale"}]`), &messages)
	s.Reconcile(session, messages)
	if _, active := s.ActiveTurn("s"); !active || c.hasMethod("item/agentMessage/delta") {
		t.Fatalf("stale snapshot applied: %+v", c.snapshot())
	}
}

func TestTurnWorkspaceMismatchRejectsMutation(t *testing.T) {
	work := testAbsPath("work")
	otherJSON := jsonString(testAbsPath("other"))
	for _, method := range []string{"turn/start", "turn/steer", "turn/interrupt"} {
		t.Run(method, func(t *testing.T) {
			server, req := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
				if r.Method == "GET" {
					jsonResponse(w, 200, `{"data":{"id":"ses_1","location":{"directory":`+otherJSON+`}}}`)
				} else {
					jsonResponse(w, 200, `{"data":{"id":"u"},"interrupted":true}`)
				}
			})
			params := map[string]any{"thread_id": "ses_1"}
			if method != "turn/start" {
				params["turn_id"] = "turn_1"
			}
			if method != "turn/interrupt" {
				params["text"] = "hello"
			}
			_, err := runCommand(t, NewClient(server.URL, server.Client(), work), work, method, params)
			if err == nil || err.Error() != "thread outside workspace" {
				t.Fatalf("err=%v", err)
			}
			for _, r := range *req {
				if r.Method != "GET" {
					t.Fatalf("mutation: %+v", r)
				}
			}
		})
	}
}

func TestSteerProjectsConfirmedUserMessage(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	for _, status := range []int{200, 409} {
		server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			if r.Method == "GET" {
				jsonResponse(w, 200, `{"data":{"id":"ses_1","location":{"directory":`+workJSON+`}}}`)
				return
			}
			jsonResponse(w, status, `{"data":{"id":"msg_followup"}}`)
		})
		client := NewClient(server.URL, server.Client(), work)
		var events []json.RawMessage
		_, err := HandleEvents(context.Background(), work, bridge.Command{Method: "turn/steer", Params: json.RawMessage(`{"thread_id":"ses_1","turn_id":"msg_start","text":"follow up"}`)}, client.Call, func(method string, raw json.RawMessage) {
			if method == "item/completed" {
				events = append(events, raw)
			}
		})
		if status == 409 {
			if err == nil || len(events) != 0 {
				t.Fatalf("rejected steer: err=%v events=%s", err, events)
			}
			continue
		}
		if err != nil || len(events) != 1 {
			t.Fatalf("accepted steer: err=%v events=%s", err, events)
		}
		assertJSON(t, events[0], `{"threadId":"ses_1","turnId":"msg_start","item":{"id":"msg_followup","type":"userMessage","content":[{"type":"text","text":"follow up"}]}}`)
	}
}

func TestFinalConsumedDecisionNeverReoffered(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[failure], func(t *testing.T) {
			var replies []decisionReply
			var replyErr error
			if failure {
				replyErr = errors.New("uncertain")
			}
			store, c := decisionStore(t, &replies, replyErr)
			raw := json.RawMessage(`{"id":"per_1","sessionID":"ses_1","action":"bash"}`)
			store.Handle("permission.asked", raw, "/work")
			_ = store.Answer(context.Background(), "ses_1/per_1", json.RawMessage(`{"decision":"accept"}`))
			store.Reconcile("ses_1", "/work", json.RawMessage(`{"data":[{"id":"per_1","sessionID":"ses_1","action":"bash"}]}`))
			store.Handle("permission.asked", raw, "/work")
			store.Replay(true)
			if len(store.Pending()) != 0 {
				t.Fatalf("reoffered: %+v events=%+v", store.Pending(), c.snapshot())
			}
		})
	}
}

func TestFinalAttachmentURIEncodesPath(t *testing.T) {
	work := testAbsPath("work")
	attach := testAbsPath("tmp", "a #?% b.txt")
	wantURI := testFileURI(attach)
	server, req := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		if r.URL.Path == "/api/session/ses_1" {
			jsonResponse(w, 200, `{"data":{"id":"ses_1","location":{"directory":`+jsonString(work)+`}}}`)
			return
		}
		jsonResponse(w, 200, `{"data":{"id":"u"}}`)
	})
	_, err := runCommand(t, NewClient(server.URL, server.Client(), work), work, "turn/start", map[string]any{"thread_id": "ses_1", "text": "hi", "attachments": []map[string]string{{"path": attach}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range *req {
		if strings.HasSuffix(r.Path, "/prompt") && strings.Contains(r.Body, wantURI) {
			return
		}
	}
	t.Fatalf("requests=%+v want %q", *req, wantURI)
}

func TestUntrackedThreadsReadReconcilesSessionBusyState(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	t.Run("idle session clears phantom active assistant and orphaned inProgress tools", func(t *testing.T) {
		synth := NewSynthesizer(work, nil)
		call := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
			if method == callSessionRead {
				return json.RawMessage(`{"id":"ses_1","outcome":"failed","location":{"directory":` + workJSON + `},"time":{"created":1,"updated":5,"busy":2,"idle":5}}`), nil
			}
			return json.RawMessage(`{"data":[{"id":"a1","type":"assistant","content":[{"type":"tool","id":"q1","name":"question","state":{"status":"running"}}]},{"id":"u1","type":"user","text":"clean"}]}`), nil
		}
		cmd := bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"ses_1","include_turns":true}`)}
		result, err := handleEvents(context.Background(), work, cmd, call, nil, synth)
		if err != nil {
			t.Fatal(err)
		}
		fields := result.(map[string]any)
		if fields["active_turn"] != false || fields["active_turn_id"] != "" {
			t.Fatalf("expected idle session to clear active_turn, got %+v", fields)
		}
		msgs := fields["messages"].([]map[string]any)
		if len(msgs) != 2 || msgs[1]["status"] != "failed" {
			t.Fatalf("expected orphaned inProgress tool to settle as failed, got %+v", msgs)
		}
	})

	t.Run("externally busy session prefers latest turn and stamps inProgress tool turn_id", func(t *testing.T) {
		synth := NewSynthesizer(work, nil)
		call := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
			if method == callSessionRead {
				return json.RawMessage(`{"id":"ses_1","location":{"directory":` + workJSON + `},"time":{"created":1,"updated":5,"busy":10,"idle":5}}`), nil
			}
			// Desc order: newer synthetic turn follows an earlier unclosed assistant.
			return json.RawMessage(`{"data":[{"id":"a2","type":"assistant","content":[{"type":"tool","id":"t1","name":"bash","state":{"status":"running"}}]},{"id":"syn_2","type":"synthetic","text":"goal run"},{"id":"a1","type":"assistant"},{"id":"u1","type":"user","text":"old"}]}`), nil
		}
		cmd := bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"ses_1","include_turns":true}`)}
		result, err := handleEvents(context.Background(), work, cmd, call, nil, synth)
		if err != nil {
			t.Fatal(err)
		}
		fields := result.(map[string]any)
		if fields["active_turn"] != true || fields["active_turn_id"] != "syn_2" {
			t.Fatalf("expected externally busy turn syn_2, got %+v", fields)
		}
		msgs := fields["messages"].([]map[string]any)
		var foundTool map[string]any
		for _, m := range msgs {
			if m["id"] == "t1" {
				foundTool = m
			}
		}
		if foundTool == nil || foundTool["turn_id"] != "syn_2" {
			t.Fatalf("expected inProgress tool to carry turn_id=syn_2, got %+v", foundTool)
		}
	})
}

func TestRouterInterruptRecoversUntrackedAndIdleTurns(t *testing.T) {
	t.Run("untracked post-restart interrupt forwards and clears subsequent reads", func(t *testing.T) {
		for _, interrupted := range []bool{true, false} {
			name := "already_idle"
			wantStatus := "completed"
			if interrupted {
				name = "interrupted_live"
				wantStatus = "interrupted"
			}
			t.Run(name, func(t *testing.T) {
				var interruptCalls atomic.Int32
				ws := canonicalTestDir(t)
				srv, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
					switch {
					case r.URL.Path == "/api/session/ses_1" && r.Method == http.MethodGet:
						// Stale busy timestamp simulates a crashed/unfinished session after restart.
						jsonResponse(w, 200, `{"data":{"id":"ses_1","location":{"directory":`+jsonString(ws)+`},"time":{"created":1,"updated":5,"busy":10}}}`)
					case r.URL.Path == "/api/session/ses_1/message" && r.Method == http.MethodGet:
						jsonResponse(w, 200, `{"data":[{"id":"a1","type":"assistant"},{"id":"u1","type":"user","text":"hello"}]}`)
					case r.URL.Path == "/api/session/ses_1/interrupt" && r.Method == http.MethodPost:
						interruptCalls.Add(1)
						if interrupted {
							jsonResponse(w, 200, `{"interrupted":true}`)
						} else {
							jsonResponse(w, 200, `{"interrupted":false}`)
						}
					default:
						jsonResponse(w, 200, `{"data":[]}`)
					}
				})
				var completions []string
				router := NewRouter(context.Background(), "", ws, t.TempDir())
				defer router.Close()
				router.setEmit(func(method string, params json.RawMessage) {
					if method == "turn/completed" {
						completions = append(completions, string(params))
					}
				})
				chat, err := router.registry.add("ses_1", ws, "", false)
				if err != nil {
					t.Fatal(err)
				}
				router.workspaces[ws] = &managedWorkspace{
					client: NewClient(srv.URL, srv.Client(), ws),
					synth: NewSynthesizer(ws, func(method string, params json.RawMessage) {
						router.emitEvent(ws, method, params)
					}),
				}
				_, handled, err := router.Handle(context.Background(), bridge.Command{
					Method: "turn/interrupt",
					Params: json.RawMessage(`{"thread_id":"` + chat.ID + `","turn_id":"u1"}`),
				}, router.getEmit())
				if !handled || err != nil {
					t.Fatalf("handled=%v err=%v", handled, err)
				}
				if interruptCalls.Load() != 1 {
					t.Fatalf("interruptCalls=%d want 1", interruptCalls.Load())
				}
				if len(completions) != 1 || !strings.Contains(completions[0], `"threadId":"`+chat.ID+`"`) || !strings.Contains(completions[0], `"status":"`+wantStatus+`"`) {
					t.Fatalf("completions=%v want threadId=%s status=%s", completions, chat.ID, wantStatus)
				}
				// Re-reading the thread stays unstuck even when DB busy timestamp is stale.
				res, handled, err := router.Handle(context.Background(), bridge.Command{
					Method: "threads/read",
					Params: json.RawMessage(`{"thread_id":"` + chat.ID + `","include_turns":true}`),
				}, router.getEmit())
				if !handled || err != nil {
					t.Fatalf("read handled=%v err=%v", handled, err)
				}
				fields := res.(map[string]any)
				if fields["active_turn"] != false {
					t.Fatalf("re-read resurrected active_turn: %+v", fields)
				}
			})
		}
	})

	t.Run("tracked interrupt with interrupted=false closes idle or stale turn", func(t *testing.T) {
		ws := canonicalTestDir(t)
		var sessionBusy atomic.Bool
		srv, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch r.URL.Path {
			case "/api/session/ses_1":
				if sessionBusy.Load() {
					jsonResponse(w, 200, `{"data":{"id":"ses_1","location":{"directory":`+jsonString(ws)+`},"time":{"created":1,"updated":5,"busy":10}}}`)
				} else {
					jsonResponse(w, 200, `{"data":{"id":"ses_1","location":{"directory":`+jsonString(ws)+`},"outcome":"failed","time":{"created":1,"updated":5,"busy":2,"idle":5}}}`)
				}
			case "/api/session/ses_1/interrupt":
				jsonResponse(w, 200, `{"interrupted":false}`)
			default:
				jsonResponse(w, 200, `{"data":[]}`)
			}
		})
		var completions []string
		router := NewRouter(context.Background(), "", ws, t.TempDir())
		defer router.Close()
		router.setEmit(func(method string, params json.RawMessage) {
			if method == "turn/completed" {
				completions = append(completions, string(params))
			}
		})
		chat, err := router.registry.add("ses_1", ws, "", false)
		if err != nil {
			t.Fatal(err)
		}
		synth := NewSynthesizer(ws, func(method string, params json.RawMessage) {
			router.emitEvent(ws, method, params)
		})
		router.workspaces[ws] = &managedWorkspace{
			client: NewClient(srv.URL, srv.Client(), ws),
			synth:  synth,
		}
		// Case 1: session already idle -> completes immediately.
		synth.StartTurn("ses_1", "t1", ws)
		if _, handled, err := router.Handle(context.Background(), bridge.Command{
			Method: "turn/interrupt",
			Params: json.RawMessage(`{"thread_id":"` + chat.ID + `","turn_id":"t1"}`),
		}, router.getEmit()); !handled || err != nil {
			t.Fatalf("t1 interrupt: handled=%v err=%v", handled, err)
		}
		if _, active := synth.ActiveTurn("ses_1"); active || len(completions) != 1 {
			t.Fatalf("expected t1 closed, active=%v completions=%v", active, completions)
		}

		// Case 2: stale busy DB timestamp on brand-new turn returns transient retry error; past 3s grace window closes.
		sessionBusy.Store(true)
		synth.StartTurn("ses_1", "t2", ws)
		if _, handled, err := router.Handle(context.Background(), bridge.Command{
			Method: "turn/interrupt",
			Params: json.RawMessage(`{"thread_id":"` + chat.ID + `","turn_id":"t2"}`),
		}, router.getEmit()); !handled || err == nil || strings.Contains(strings.ToLower(err.Error()), "no longer active") {
			t.Fatalf("t2 fresh interrupt should return transient retry error, got handled=%v err=%v", handled, err)
		}
		if _, active := synth.ActiveTurn("ses_1"); !active {
			t.Fatalf("brand-new busy turn should not close prematurely before grace window")
		}
		synth.mu.Lock()
		synth.turns["ses_1"].startedAt = time.Now().Add(-5 * time.Second)
		synth.mu.Unlock()
		if _, handled, err := router.Handle(context.Background(), bridge.Command{
			Method: "turn/interrupt",
			Params: json.RawMessage(`{"thread_id":"` + chat.ID + `","turn_id":"t2"}`),
		}, router.getEmit()); !handled || err != nil {
			t.Fatalf("t2 stale interrupt: handled=%v err=%v", handled, err)
		}
		if _, active := synth.ActiveTurn("ses_1"); active || len(completions) != 2 {
			t.Fatalf("expected stale t2 closed, active=%v completions=%v", active, completions)
		}
	})

	t.Run("untracked interrupt rejects stale turn_id and concurrent turn/start", func(t *testing.T) {
		var interruptCalls atomic.Int32
		ws := canonicalTestDir(t)
		srv, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch r.URL.Path {
			case "/api/session/ses_1":
				jsonResponse(w, 200, `{"data":{"id":"ses_1","location":{"directory":`+jsonString(ws)+`},"time":{"created":1,"updated":5,"busy":10}}}`)
			case "/api/session/ses_1/message":
				jsonResponse(w, 200, `{"data":[{"id":"u2","type":"user","text":"newer"},{"id":"u1","type":"user","text":"older"}]}`)
			case "/api/session/ses_1/interrupt":
				interruptCalls.Add(1)
				jsonResponse(w, 200, `{"interrupted":true}`)
			default:
				jsonResponse(w, 200, `{"data":[]}`)
			}
		})
		router := NewRouter(context.Background(), "", ws, t.TempDir())
		defer router.Close()
		chat, err := router.registry.add("ses_1", ws, "", false)
		if err != nil {
			t.Fatal(err)
		}
		synth := NewSynthesizer(ws, nil)
		router.workspaces[ws] = &managedWorkspace{
			client: NewClient(srv.URL, srv.Client(), ws),
			synth:  synth,
		}
		// Stale u1 must be rejected without calling /interrupt (never abort newer external u2).
		if _, handled, err := router.Handle(context.Background(), bridge.Command{
			Method: "turn/interrupt",
			Params: json.RawMessage(`{"thread_id":"` + chat.ID + `","turn_id":"u1"}`),
		}, nil); !handled || err == nil || err.Error() != "turn is no longer active" {
			t.Fatalf("stale untracked interrupt: handled=%v err=%v", handled, err)
		}
		if interruptCalls.Load() != 0 {
			t.Fatalf("stale untracked interrupt called /interrupt %d times", interruptCalls.Load())
		}
		// Concurrent in-flight turn/start must also reject untracked interrupt without calling /interrupt.
		release := synth.BeginStart("ses_1")
		if _, handled, err := router.Handle(context.Background(), bridge.Command{
			Method: "turn/interrupt",
			Params: json.RawMessage(`{"thread_id":"` + chat.ID + `","turn_id":"u2"}`),
		}, nil); !handled || err == nil || err.Error() != "turn is no longer active" {
			t.Fatalf("in-flight start interrupt: handled=%v err=%v", handled, err)
		}
		release()
		if interruptCalls.Load() != 0 {
			t.Fatalf("in-flight start interrupt called /interrupt %d times", interruptCalls.Load())
		}
	})
}

func TestReconcileCompletesMissingIdleOnFailedSessionAndInterruptedFallback(t *testing.T) {
	t.Run("session time.idle >= anchorCreated completes failed turn without idle message", func(t *testing.T) {
		c := &eventCollector{}
		s := NewSynthesizer("/work", c.emit)
		s.StartTurn("ses_1", "u1", "/work")
		busy := int64(100)
		idle := int64(250)
		sess := session{ID: "ses_1", Outcome: "failed"}
		sess.Time.Busy = &busy
		sess.Time.Idle = &idle
		var msgs []message
		_ = json.Unmarshal([]byte(`[{"id":"u1","type":"user","text":"hi","time":{"created":100}},{"id":"a1","type":"assistant","content":[{"type":"tool","id":"q1","name":"question","state":{"status":"error"}}]}]`), &msgs)
		s.Reconcile(sess, msgs)
		if _, active := s.ActiveTurn("ses_1"); active {
			t.Fatalf("expected session time.idle >= anchorCreated to complete failed turn")
		}
		if !c.hasMethod("turn/completed") {
			t.Fatalf("expected turn/completed; events=%+v", c.snapshot())
		}
	})

	t.Run("MarkInterrupted completes without idle message once session is not busy past 2s", func(t *testing.T) {
		c := &eventCollector{}
		s := NewSynthesizer("/work", c.emit)
		s.StartTurn("ses_1", "u1", "/work")
		s.MarkInterrupted("ses_1", "u1")
		s.mu.Lock()
		s.turns["ses_1"].interruptedAt = time.Now().Add(-3 * time.Second)
		s.mu.Unlock()
		sess := session{ID: "ses_1"}
		var msgs []message
		_ = json.Unmarshal([]byte(`[{"id":"u1","type":"user","text":"hi"},{"id":"a1","type":"assistant","text":"partial"}]`), &msgs)
		s.Reconcile(sess, msgs)
		if _, active := s.ActiveTurn("ses_1"); active {
			t.Fatalf("expected interrupted turn to settle once not busy past 2s")
		}
		if !c.hasMethod("turn/completed") {
			t.Fatalf("expected turn/completed; events=%+v", c.snapshot())
		}
	})
}

func TestReconcileCompletesEmptyOutcomeIdleMessage(t *testing.T) {
	c := &eventCollector{}
	s := NewSynthesizer("/work", c.emit)
	s.StartTurn("ses_1", "u1", "/work")
	var sess session
	sess.ID = "ses_1"
	var msgs []message
	_ = json.Unmarshal([]byte(`[{"id":"u1","type":"user","text":"hi"},{"id":"a1","type":"assistant","text":"done"},{"id":"i1","type":"idle"}]`), &msgs)
	s.Reconcile(sess, msgs)
	if _, active := s.ActiveTurn("ses_1"); active {
		t.Fatalf("expected empty-outcome idle message to complete turn; events=%+v", c.snapshot())
	}
	if !c.hasMethod("turn/completed") {
		t.Fatalf("expected turn/completed; events=%+v", c.snapshot())
	}
}

func TestCompleteUntrackedTurnLateToolEventsDoNotPanic(t *testing.T) {
	c := &eventCollector{}
	s := NewSynthesizer("/work", c.emit)
	if !s.CompleteUntrackedTurn("ses_recovered", "u_old", "interrupted") {
		t.Fatal("expected CompleteUntrackedTurn to succeed")
	}
	// Late tool completion events arriving after recovery must not panic on nil maps.
	s.Handle("session.tool.success", json.RawMessage(`{"sessionID":"ses_recovered","id":"tool_1","name":"bash","content":[{"type":"text","text":"ok"}]}`))
	s.Handle("session.tool.failed", json.RawMessage(`{"sessionID":"ses_recovered","id":"tool_2","name":"question","content":[{"type":"text","text":"err"}]}`))
	if !c.hasMethod("item/completed") {
		t.Fatalf("expected late tool completion events to be emitted safely, got %+v", c.snapshot())
	}
}

func TestThreadsReadActiveTurnElapsedAndParentWakeup(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	c := &eventCollector{}
	s := NewSynthesizer(work, c.emit)
	s.StartTurn("ses_1", "u1", work)
	s.mu.Lock()
	s.turns["ses_1"].startedAt = time.Now().Add(-5 * time.Second)
	s.mu.Unlock()

	call := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case callSessionRead:
			return json.RawMessage(`{"id":"ses_1","title":"Demo","location":{"directory":` + workJSON + `}}`), nil
		case callSessionMessages:
			return json.RawMessage(`{"data":[{"id":"u1","type":"user","text":"hello"}],"cursor":{"next":null}}`), nil
		case callSessionChildren:
			return json.RawMessage(`[]`), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	}
	raw, err := handleEvents(context.Background(), work, bridge.Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"ses_1","include_turns":true,"limit":10}`),
	}, call, nil, s)
	if err != nil {
		t.Fatal(err)
	}
	res := raw.(map[string]any)
	elapsed, ok := res["active_turn_elapsed_ms"].(int64)
	if !ok || elapsed < 4000 {
		t.Fatalf("expected active_turn_elapsed_ms >= 4000, got %#v", res["active_turn_elapsed_ms"])
	}

	// Complete the tracked turn, then simulate OpenCode waking up the parent later (e.g. async subagent callback).
	s.CompleteIdleTurn("ses_1", "u1", 0)
	futureBusy := time.Now().Add(2 * time.Second).UnixMilli()
	wakeCall := func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case callSessionRead:
			return json.RawMessage(fmt.Sprintf(`{"id":"ses_1","title":"Demo","location":{"directory":%s},"time":{"busy":%d}}`, workJSON, futureBusy)), nil
		case callSessionMessages:
			return json.RawMessage(`{"data":[{"id":"syn_wake","type":"synthetic","text":"subagent finished"},{"id":"u1","type":"user","text":"hello"}],"cursor":{"next":null}}`), nil
		case callSessionChildren:
			return json.RawMessage(`[]`), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	}
	wakeRaw, err := handleEvents(context.Background(), work, bridge.Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"ses_1","include_turns":true,"limit":10}`),
	}, wakeCall, nil, s)
	if err != nil {
		t.Fatal(err)
	}
	wakeRes := wakeRaw.(map[string]any)
	if wakeRes["active_turn"] != true || wakeRes["active_turn_id"] != "syn_wake" {
		t.Fatalf("expected parent wake-up after completedAt to report active_turn=true id=syn_wake, got %+v", wakeRes)
	}
}

func TestOpenCodeTurnSteerForwardsModelAndEffort(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	var captured map[string]any
	call := func(_ context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case callSessionRead:
			return json.RawMessage(`{"id":"ses_1","title":"Demo","location":{"directory":` + workJSON + `},"model":{"providerID":"anthropic","id":"claude-sonnet"}}`), nil
		case "turn/steer":
			captured, _ = params.(map[string]any)
			return json.RawMessage(`{"userMessageId":"u2","turn":{"id":"turn_1","status":"inProgress"}}`), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	}
	_, err := handleEvents(context.Background(), work, bridge.Command{
		Method: "turn/steer",
		Params: json.RawMessage(`{"thread_id":"ses_1","turn_id":"turn_1","text":"switch model","model":"openai/gpt-5.4","effort":"high"}`),
	}, call, nil, nil)
	if err != nil {
		t.Fatalf("turn/steer failed: %v", err)
	}
	if captured["providerID"] != "openai" || captured["modelID"] != "gpt-5.4" || captured["variant"] != "high" {
		t.Fatalf("expected turn/steer to forward model+variant, got %#v", captured)
	}

	// End-to-end through Client.Call("turn/steer") -> POST /api/session/{id}/model + POST /api/session/{id}/prompt (delivery=steer).
	var modelHit, promptHit string
	srv, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			jsonResponse(w, 200, `{"data":{"id":"ses_1","title":"Demo","location":{"directory":`+workJSON+`},"model":{"providerID":"anthropic","id":"claude-sonnet"}}}`)
		case "/api/session/ses_1/model":
			modelHit = body
			jsonResponse(w, 200, `{"data":{"providerID":"openai","modelID":"gpt-5.4"}}`)
		case "/api/session/ses_1/prompt":
			promptHit = body
			jsonResponse(w, 200, `{"data":{"id":"u2","turn":{"id":"turn_1","status":"inProgress"}}}`)
		default:
			jsonResponse(w, 200, `{"data":[]}`)
		}
	})
	client := NewClient(srv.URL, srv.Client(), work)
	if _, err := handleEvents(context.Background(), work, bridge.Command{
		Method: "turn/steer",
		Params: json.RawMessage(`{"thread_id":"ses_1","turn_id":"turn_1","text":"steer with new model","model":"openai/gpt-5.4","effort":"high"}`),
	}, client.Call, nil, nil); err != nil {
		t.Fatalf("Client.Call turn/steer failed: %v", err)
	}
	if !strings.Contains(modelHit, `"providerID":"openai"`) || !strings.Contains(modelHit, `"id":"gpt-5.4"`) || !strings.Contains(modelHit, `"variant":"high"`) {
		t.Fatalf("expected /model POST with new model+variant, got %q", modelHit)
	}
	if !strings.Contains(promptHit, `"delivery":"steer"`) {
		t.Fatalf("expected /prompt POST with delivery=steer, got %q", promptHit)
	}
}
