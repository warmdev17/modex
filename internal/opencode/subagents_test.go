//go:build !windows

package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

func TestClientListChildSessions(t *testing.T) {
	var seenQueries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/session" {
			http.NotFound(w, r)
			return
		}
		seenQueries = append(seenQueries, r.URL.RawQuery)
		switch r.URL.Query().Get("cursor") {
		case "":
			jsonResponse(w, http.StatusOK, `{"data":[
				{"id":"ses_c1","parentID":"ses_p1","agent":"explore","title":"Scan repo","location":{"directory":"/work"}},
				{"id":"ses_wrong","parentID":"ses_other","agent":"explore","title":"Foreign","location":{"directory":"/work"}}
			],"cursor":{"next":"cur_2"}}`)
		case "cur_2":
			jsonResponse(w, http.StatusOK, `{"data":[
				{"id":"ses_c2","parentID":"ses_p1","agent":"review","title":"Check diff","outcome":"succeeded","location":{"directory":"/work"}}
			],"cursor":{"next":null}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client(), "/work")
	children, err := client.ListChildSessions(context.Background(), "ses_p1")
	if err != nil {
		t.Fatalf("ListChildSessions failed: %v", err)
	}
	if len(children) != 2 || children[0].ID != "ses_c1" || children[1].ID != "ses_c2" {
		t.Fatalf("unexpected children: %+v", children)
	}
	if len(seenQueries) != 2 || !strings.Contains(seenQueries[0], "parentID=ses_p1") || !strings.Contains(seenQueries[0], "order=asc") {
		t.Fatalf("unexpected queries: %v", seenQueries)
	}
}

func TestHandleEventsThreadsReadProjectsParentSubagentsAndStampsChildTurnID(t *testing.T) {
	call := func(_ context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		m, _ := params.(map[string]any)
		switch method {
		case callSessionRead:
			id, _ := m["id"].(string)
			if id == "ses_child" {
				return json.RawMessage(`{"id":"ses_child","parentID":"ses_parent","agent":"explore","title":"Inspect auth","time":{"busy":2000,"idle":1500},"location":{"directory":"/work"}}`), nil
			}
			return json.RawMessage(`{"id":"ses_parent","title":"Main task","location":{"directory":"/work"}}`), nil
		case callSessionMessages:
			id, _ := m["id"].(string)
			if id == "ses_child" {
				return json.RawMessage(`{"data":[
					{"id":"cm2","type":"assistant","content":[{"type":"text","text":"found token check"}]},
					{"id":"cm1","type":"user","text":"audit auth"}
				]}`), nil
			}
			return json.RawMessage(`{"data":[{"id":"pm1","type":"user","text":"delegate audit"}]}`), nil
		case callSessionChildren:
			return json.RawMessage(`[
				{"id":"ses_c_run","parentID":"ses_parent","agent":"explore","title":"Inspect auth","time":{"busy":2000,"idle":1500},"location":{"directory":"/work"}},
				{"id":"ses_c_done","parentID":"ses_parent","agent":"review","title":"Check tests","outcome":"succeeded","time":{"idle":3000},"location":{"directory":"/work"}},
				{"id":"ses_c_foreign","parentID":"ses_parent","agent":"explore","title":"Other workspace","location":{"directory":"/elsewhere"}}
			]`), nil
		default:
			t.Fatalf("unexpected call method: %s", method)
			return nil, nil
		}
	}

	synth := NewSynthesizer("/work", nil)
	synth.StartTurn("ses_parent", "turn_parent_1", "/work")

	raw, err := handleEvents(context.Background(), "/work", bridge.Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"ses_parent","include_turns":true,"limit":10}`),
	}, call, nil, synth)
	if err != nil {
		t.Fatalf("parent threads/read failed: %v", err)
	}
	res := raw.(map[string]any)
	entries := res["messages"].([]map[string]any)
	var activities []map[string]any
	for _, e := range entries {
		if e["role"] == "agent_activity" {
			activities = append(activities, e)
		}
	}
	if len(activities) != 2 {
		t.Fatalf("expected 2 same-workspace agent_activity entries, got %d: %+v", len(activities), activities)
	}
	if activities[0]["turn_id"] != "turn_parent_1" {
		t.Fatalf("running subagent should carry active parent turn_id, got %+v", activities[0])
	}
	if _, hasTurn := activities[1]["turn_id"]; hasTurn {
		t.Fatalf("completed subagent should not stamp active parent turn_id: %+v", activities[1])
	}

	// Older page (cursor != "") must not duplicate agent_activity entries.
	olderRaw, err := handleEvents(context.Background(), "/work", bridge.Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"ses_parent","include_turns":true,"limit":10,"cursor":"cur_prev"}`),
	}, call, nil, synth)
	if err != nil {
		t.Fatalf("older parent threads/read failed: %v", err)
	}
	for _, e := range olderRaw.(map[string]any)["messages"].([]map[string]any) {
		if e["role"] == "agent_activity" {
			t.Fatalf("older cursor page must not append agent_activity entries: %+v", e)
		}
	}

	// Parent history_revision must change when subagent status changes even if parent messages are unchanged.
	revRunning, _ := res["history_revision"].(string)
	doneCall := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		if method == callSessionChildren {
			return json.RawMessage(`[
				{"id":"ses_c_run","parentID":"ses_parent","agent":"explore","title":"Inspect auth","outcome":"succeeded","time":{"idle":3500},"location":{"directory":"/work"}},
				{"id":"ses_c_done","parentID":"ses_parent","agent":"review","title":"Check tests","outcome":"succeeded","time":{"idle":3000},"location":{"directory":"/work"}}
			]`), nil
		}
		return call(ctx, method, params, emit)
	}
	rawDone, err := handleEvents(context.Background(), "/work", bridge.Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"ses_parent","include_turns":true,"limit":10}`),
	}, doneCall, nil, synth)
	if err != nil {
		t.Fatalf("second parent threads/read failed: %v", err)
	}
	if revDone, _ := rawDone.(map[string]any)["history_revision"].(string); revRunning == "" || revDone == "" || revRunning == revDone {
		t.Fatalf("history_revision must change when subagent status changes: before=%q after=%q", revRunning, revDone)
	}

	// Child session read stamps turn_id="subagent" and marks busy child active.
	childRaw, err := handleEvents(context.Background(), "/work", bridge.Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"ses_child","include_turns":true,"limit":10}`),
	}, call, nil, synth)
	if err != nil {
		t.Fatalf("child threads/read failed: %v", err)
	}
	childRes := childRaw.(map[string]any)
	if childRes["active_turn"] != true || childRes["active_turn_id"] != subagentTurnID {
		t.Fatalf("expected active busy child turn, got active=%v id=%v", childRes["active_turn"], childRes["active_turn_id"])
	}
	childEntries := childRes["messages"].([]map[string]any)
	if len(childEntries) != 2 {
		t.Fatalf("expected 2 child entries, got %d", len(childEntries))
	}
	for _, e := range childEntries {
		if e["turn_id"] != subagentTurnID {
			t.Fatalf("expected stamped turn_id=%q, got %+v", subagentTurnID, e)
		}
	}
}

func TestStreamReconcileSubagentsLiveTransitionTranscriptAndCleanup(t *testing.T) {
	var stage atomic.Int32
	var failChildMessages atomic.Bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session":
			if r.URL.Query().Get("parentID") != "ses_parent" {
				jsonResponse(w, http.StatusOK, `{"data":[]}`)
				return
			}
			if stage.Load() == 0 {
				jsonResponse(w, http.StatusOK, `{"data":[{"id":"ses_c1","parentID":"ses_parent","agent":"explore","title":"Check logs","time":{"busy":2000},"location":{"directory":"/work"}}]}`)
			} else {
				jsonResponse(w, http.StatusOK, `{"data":[{"id":"ses_c1","parentID":"ses_parent","agent":"explore","title":"Check logs","outcome":"succeeded","time":{"busy":2000,"idle":3000},"location":{"directory":"/work"}}]}`)
			}
		case "/api/session/ses_c1/message":
			if failChildMessages.Load() {
				http.Error(w, "temporary error", http.StatusServiceUnavailable)
				return
			}
			if stage.Load() == 0 {
				jsonResponse(w, http.StatusOK, `{"data":[
					{"id":"m2","type":"assistant","content":[{"type":"reasoning","text":"reading files"},{"type":"tool","id":"call_1","name":"bash","state":{"status":"running"}}]},
					{"id":"m1","type":"user","text":"scan logs"}
				]}`)
			} else {
				jsonResponse(w, http.StatusOK, `{"data":[
					{"id":"m2","type":"assistant","content":[{"type":"reasoning","text":"reading files"},{"type":"tool","id":"call_1","name":"bash","state":{"status":"completed","output":"all clear"}},{"type":"text","text":"No errors found."}]},
					{"id":"m1","type":"user","text":"scan logs"}
				]}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	collector := &eventCollector{}
	synth := NewSynthesizer("/work", collector.emit)
	client := NewClient(server.URL, server.Client(), "/work")
	stream := NewStream(client, synth)

	decodeParams := func(raw json.RawMessage) map[string]any {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return m
	}

	// Tick 1: parent active, child running.
	stream.reconcileSubagents(context.Background(), "ses_parent", "/work", "turn_p1", true)
	ev1 := collector.snapshot()
	if len(ev1) < 5 {
		t.Fatalf("expected parent agentActivity + child turn/items, got %d events: %v", len(ev1), eventMethods(ev1))
	}
	p0 := decodeParams(ev1[0].params)
	if ev1[0].method != "item/started" || p0["threadId"] != "ses_parent" || p0["turnId"] != "turn_p1" {
		t.Fatalf("unexpected first event: %+v %+v", ev1[0], p0)
	}

	// Tick 2: identical state must emit zero duplicate events.
	before := len(collector.snapshot())
	stream.reconcileSubagents(context.Background(), "ses_parent", "/work", "turn_p1", true)
	if after := len(collector.snapshot()); after != before {
		t.Fatalf("idempotent reconcile emitted %d extra events", after-before)
	}

	// Tick 3: parent turn finished (parentTurnID=""), child transitions to succeeded,
	// but child message fetch fails transiently -> watchParents MUST stay alive for retry!
	stage.Store(1)
	failChildMessages.Store(true)
	before = len(collector.snapshot())
	stream.reconcileSubagents(context.Background(), "ses_parent", "/work", "", false)
	ev3 := collector.snapshot()[before:]
	if len(ev3) != 1 || ev3[0].method != "item/completed" || decodeParams(ev3[0].params)["turnId"] != subagentTurnID {
		t.Fatalf("expected fallback non-blank turnId on parent completion event, got %+v", ev3)
	}
	if len(stream.watchedParentsSnapshot()) != 1 {
		t.Fatalf("watchParents must remain active until child turn/completed succeeds")
	}

	// Tick 4: child message fetch recovers -> emits updated tool/assistant + turn/completed, then prunes maps cleanly.
	failChildMessages.Store(false)
	before = len(collector.snapshot())
	stream.reconcileSubagents(context.Background(), "ses_parent", "/work", "", false)
	ev4 := collector.snapshot()[before:]
	sawCompleted := false
	for _, ev := range ev4 {
		if ev.method == "turn/completed" && decodeParams(ev.params)["threadId"] == "ses_c1" {
			sawCompleted = true
		}
	}
	if !sawCompleted {
		t.Fatalf("expected child turn/completed event, got %+v", ev4)
	}
	if len(stream.watchedParentsSnapshot()) != 0 {
		t.Fatalf("watchParents should be pruned after all children finish")
	}
	stream.subMu.Lock()
	remaining := len(stream.subagents)
	stream.subMu.Unlock()
	if remaining != 0 {
		t.Fatalf("subagents state leaked %d entries after completion", remaining)
	}

	// Tick 5 (Turn 2 on same parent): already-settled ses_c1 must NOT be re-emitted or re-fetched.
	before = len(collector.snapshot())
	stream.reconcileSubagents(context.Background(), "ses_parent", "/work", "turn_p2", true)
	if after := len(collector.snapshot()); after != before {
		t.Fatalf("Turn 2 re-emitted %d events for already-settled child: %+v", after-before, collector.snapshot()[before:])
	}
	stream.reconcileSubagents(context.Background(), "ses_parent", "/work", "turn_p2", false)
	if len(stream.watchedParentsSnapshot()) != 0 {
		t.Fatalf("Turn 2 watchParent should prune cleanly once idle with only settled children")
	}

	// Abandoned child with unknown status when parent is idle must emit item/completed once and not hold watchParents.
	unknownServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/session" {
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"ses_unk","parentID":"ses_p_idle","agent":"explore","title":"Stale","location":{"directory":"/work"}}]}`)
			return
		}
		t.Errorf("unexpected fetch for unknown child: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer unknownServer.Close()
	unkCollector := &eventCollector{}
	unkStream := NewStream(NewClient(unknownServer.URL, unknownServer.Client(), "/work"), NewSynthesizer("/work", unkCollector.emit))
	unkStream.WatchParentSubagents("ses_p_idle", "/work", "")
	unkStream.reconcileSubagents(context.Background(), "ses_p_idle", "/work", "", false)
	unkEvs := unkCollector.snapshot()
	if len(unkEvs) != 1 || unkEvs[0].method != "item/completed" {
		t.Fatalf("unknown child should emit single item/completed without turn/started, got %+v", unkEvs)
	}
	if len(unkStream.watchedParentsSnapshot()) != 0 {
		t.Fatalf("unknown child must not keep watchParents alive")
	}

	// TTL expiry cleans up watched parent even when ListChildSessions fails.
	stream.WatchParentSubagents("ses_expired", "/work", "")
	stream.subMu.Lock()
	pw := stream.watchParents["ses_expired"]
	pw.updatedAt = time.Now().Add(-subagentWatchTTL - time.Second)
	stream.watchParents["ses_expired"] = pw
	stream.subagents["ses_stale_child"] = &subagentStreamState{parentID: "ses_expired", status: "running"}
	stream.subMu.Unlock()
	stream.pruneExpiredParentWatch("ses_expired", time.Now())
	if len(stream.watchedParentsSnapshot()) != 0 {
		t.Fatalf("expired watchParent was not pruned")
	}
	stream.subMu.Lock()
	remaining = len(stream.subagents)
	stream.subMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expired child subagent state leaked %d entries", remaining)
	}
}

func TestRouterSubagentReadOnlyWorkspaceIsolationLazyLookupAndEventRewriting(t *testing.T) {
	wsA := canonicalTestDir(t)
	wsB := canonicalTestDir(t)
	regDir := t.TempDir()
	if err := os.Chmod(regDir, 0700); err != nil {
		t.Fatal(err)
	}
	registry, err := openRegistry(regDir)
	if err != nil {
		t.Fatal(err)
	}
	parentChat, err := registry.add("ses_p1", wsA, "projA", false)
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session":
			if r.URL.Query().Get("parentID") == "ses_p1" {
				jsonResponse(w, http.StatusOK, `{"data":[{"id":"ses_c1","parentID":"ses_p1","agent":"explore","title":"Read codebase","time":{"busy":2000},"location":{"directory":"`+wsA+`"}}]}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case "/api/session/ses_p1":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_p1","title":"Parent","location":{"directory":"`+wsA+`"}}}`)
		case "/api/session/ses_p1/message":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"mp1","type":"user","text":"start"}]}`)
		case "/api/session/ses_c1":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_c1","parentID":"ses_p1","agent":"explore","title":"Read codebase","time":{"busy":2000},"location":{"directory":"`+wsA+`"}}}`)
		case "/api/session/ses_c1/message":
			if r.URL.Query().Get("cursor") == "page2" {
				jsonResponse(w, http.StatusOK, `{"data":[{"id":"mc0","type":"user","text":"older"}],"cursor":{"next":null}}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"mc1","type":"assistant","content":[{"type":"text","text":"latest"}]}],"cursor":{"next":"page2"}}`)
		case "/api/session/ses_orphan":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_orphan","parentID":"ses_unregistered","agent":"explore","title":"Orphan","location":{"directory":"`+wsA+`"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client(), wsA)
	synth := NewSynthesizer(wsA, nil)
	stream := NewStream(client, synth)
	var emitted []map[string]any
	router := &Router{
		cwd:      wsB,
		registry: registry,
		workspaces: map[string]*managedWorkspace{
			wsA: {client: client, synth: synth, stream: stream},
			wsB: {client: NewClient(server.URL, server.Client(), wsB), synth: NewSynthesizer(wsB, nil)},
		},
		emit: func(_ string, raw json.RawMessage) {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			emitted = append(emitted, m)
		},
	}

	// 1. Parent threads/read rewrites targets to oc-sub:<child> and starts watching active child.
	parentParams, _ := json.Marshal(map[string]any{"thread_id": parentChat.ID, "workspace": wsA, "include_turns": true, "limit": 10})
	parentRaw, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: parentParams}, router.emit)
	if !handled || err != nil {
		t.Fatalf("parent threads/read failed: handled=%v err=%v", handled, err)
	}
	parentMsgs := parentRaw.(map[string]any)["messages"].([]map[string]any)
	foundRewritten := false
	for _, m := range parentMsgs {
		if m["role"] == "agent_activity" {
			targets := m["activity_item"].(map[string]any)["targets"].([]map[string]any)
			if targets[0]["id"] == "oc-sub:ses_c1" {
				foundRewritten = true
			}
		}
	}
	if !foundRewritten {
		t.Fatalf("expected rewritten oc-sub:ses_c1 target, got %+v", parentMsgs)
	}
	if len(stream.watchedParentsSnapshot()) != 1 {
		t.Fatalf("expected WatchParentSubagents to be armed for active child")
	}

	// 2. Reading oc-sub:ses_c1 succeeds, rewrites thread id/agent, and supports pagination.
	subParams, _ := json.Marshal(map[string]any{"thread_id": "oc-sub:ses_c1", "workspace": wsA, "include_turns": true, "limit": 10})
	subRaw, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: subParams}, router.emit)
	if !handled || err != nil {
		t.Fatalf("subagent threads/read failed: handled=%v err=%v", handled, err)
	}
	subRes := subRaw.(map[string]any)
	subThread := subRes["thread"].(map[string]any)
	if subThread["id"] != "oc-sub:ses_c1" || subThread["agent"] != "opencode" || subRes["next_cursor"] != "page2" {
		t.Fatalf("unexpected subagent threads/read result: %+v", subRes)
	}

	// 3. Mutations (including decision/respond) on oc-sub:ses_c1 are strictly rejected.
	for _, method := range []string{"turn/start", "turn/steer", "turn/interrupt", "threads/mode", "threads/delete", "threads/rename", "threads/archive"} {
		_, handled, err := router.Handle(context.Background(), bridge.Command{Method: method, Params: subParams}, router.emit)
		if !handled || err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Fatalf("%s on subagent must fail read-only: handled=%v err=%v", method, handled, err)
		}
	}
	if _, handled, err := router.Handle(context.Background(), bridge.Command{
		Method: "decision/respond",
		Params: json.RawMessage(`{"decision_id":"oc-sub:ses_c1/req_1","result":{"decision":"accept"}}`),
	}, router.emit); !handled || err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("decision/respond on oc-sub must fail read-only: handled=%v err=%v", handled, err)
	}

	// 4. Adversarial/invalid IDs and cross-workspace read are rejected.
	for _, bad := range []string{
		`{"thread_id":"oc-sub:../escape"}`,
		`{"thread_id":"oc-sub:a/b"}`,
		`{"thread_id":"oc-sub:."}`,
		`{"thread_id":"oc-sub:.."}`,
		`{"thread_id":"oc-sub:a..b"}`,
		`{"thread_id":"oc-sub:a?x=1"}`,
		`{"thread_id":"oc-sub:a#frag"}`,
		`{"thread_id":"oc-sub:a%20b"}`,
		`{"thread_id":"oc-sub:bad\u001bctrl"}`,
	} {
		_, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: json.RawMessage(bad)}, router.emit)
		if !handled || err == nil {
			t.Fatalf("invalid id %s must fail: handled=%v err=%v", bad, handled, err)
		}
	}
	wrongWS, _ := json.Marshal(map[string]any{"thread_id": "oc-sub:ses_c1", "workspace": wsB})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: wrongWS}, router.emit); !handled || err == nil {
		t.Fatalf("cross-workspace read must fail: handled=%v err=%v", handled, err)
	}

	// 5. Post-restart lazy re-verification: empty subagents map, even with workspace omitted!
	router.mu.Lock()
	router.subagents = nil
	router.mu.Unlock()
	noWSParams, _ := json.Marshal(map[string]any{"thread_id": "oc-sub:ses_c1", "include_turns": true, "limit": 10})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: noWSParams}, router.emit); !handled || err != nil {
		t.Fatalf("post-restart lazy lookup without workspace failed: handled=%v err=%v", handled, err)
	}
	// Orphan child (whose parentID is not in registry) must still be rejected.
	orphanParams, _ := json.Marshal(map[string]any{"thread_id": "oc-sub:ses_orphan", "workspace": wsA})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: orphanParams}, router.emit); !handled || err == nil {
		t.Fatalf("orphan subagent must be rejected: handled=%v err=%v", handled, err)
	}

	// 6. Live emitEvent rewrites parent agentActivity target and forwards child events as oc-sub:<native>.
	router.pruneSubagentsForParent(parentChat.ID)
	router.emitEvent(wsA, "item/started", json.RawMessage(`{"threadId":"ses_p1","turnId":"t1","item":{"id":"oc-sub:ses_c1:running","type":"agentActivity","action":"started","targets":[{"id":"ses_c1","label":"explore","status":"running"}]}}`))
	router.emitEvent(wsA, "item/completed", json.RawMessage(`{"threadId":"ses_c1","turnId":"subagent","item":{"id":"mc1","type":"agentMessage","text":"done"}}`))
	if len(emitted) != 2 {
		t.Fatalf("expected 2 rewritten events, got %d: %+v", len(emitted), emitted)
	}
	evTargets := emitted[0]["item"].(map[string]any)["targets"].([]any)
	if emitted[0]["threadId"] != parentChat.ID || evTargets[0].(map[string]any)["id"] != "oc-sub:ses_c1" {
		t.Fatalf("parent agentActivity event not rewritten: %+v", emitted[0])
	}
	if emitted[1]["threadId"] != "oc-sub:ses_c1" {
		t.Fatalf("child live event not forwarded with oc-sub id: %+v", emitted[1])
	}

	// 7. Deleting parent rejects cached subagent reads, blocks re-registration, and unwatches stream.
	if err := registry.remove(parentChat.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := router.registerSubagent(parentChat, "ses_c_after_delete"); ok {
		t.Fatalf("deleted parent must not allow subagent registration")
	}
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: subParams}, router.emit); !handled || err == nil {
		t.Fatalf("cached subagent of deleted parent must be rejected: handled=%v err=%v", handled, err)
	}
	router.pruneSubagentsForParent(parentChat.ID)
	stream.UnwatchParentSubagents(parentChat.Native)
	if _, ok := router.getSubagent("oc-sub:ses_c1"); ok {
		t.Fatalf("expected subagent pruned after parent deletion")
	}
	if len(stream.watchedParentsSnapshot()) != 0 {
		t.Fatalf("expected stream watchParents cleared after parent deletion")
	}
}

func TestSubagentHistoryLiveFlagLongWatchAndParentWakeup(t *testing.T) {
	busy := int64(2000)
	idle := int64(3000)
	runningChild := session{ID: "ses_run", ParentID: "ses_p", Agent: "reviewer", Title: "Deep review"}
	runningChild.Location.Directory = "/work"
	runningChild.Time.Busy = &busy
	doneChild := session{ID: "ses_done", ParentID: "ses_p", Agent: "reviewer", Title: "Quick review", Outcome: "completed"}
	doneChild.Location.Directory = "/work"
	doneChild.Time.Idle = &idle

	// Parent is idle (parentActive=false, parentTurnID=""), but running child must carry live=true.
	entries := projectSubagentHistoryEntries([]session{runningChild, doneChild}, "/work", false, "")
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	runItem := entries[0]["activity_item"].(map[string]any)
	if runItem["live"] != true {
		t.Fatalf("expected live=true on active subagent history item, got %+v", runItem)
	}
	doneItem := entries[1]["activity_item"].(map[string]any)
	if _, hasLive := doneItem["live"]; hasLive {
		t.Fatalf("completed subagent must not carry live flag: %+v", doneItem)
	}

	// Long-running subagent (>5m past idle TTL, <60m max cap) must stay watched.
	collector := &eventCollector{}
	synth := NewSynthesizer("/work", collector.emit)
	stream := NewStream(nil, synth)
	stream.WatchParentSubagents("ses_p", "/work", "turn_1")
	now := time.Now()
	stream.subMu.Lock()
	pw := stream.watchParents["ses_p"]
	pw.createdAt = now.Add(-10 * time.Minute)
	pw.updatedAt = now.Add(-10 * time.Minute)
	stream.watchParents["ses_p"] = pw
	stream.subagents = map[string]*subagentStreamState{
		"ses_run": {parentID: "ses_p", status: "running"},
	}
	stream.subMu.Unlock()
	stream.pruneFinishedParentWatch("ses_p", now)
	if len(stream.watchedParentsSnapshot()) != 1 {
		t.Fatalf("active 10m subagent watch was prematurely pruned")
	}
	// Past 60m hard cap, even an active watch is reclaimed.
	stream.pruneFinishedParentWatch("ses_p", now.Add(subagentActiveMaxTTL))
	if len(stream.watchedParentsSnapshot()) != 0 {
		t.Fatalf("active watch past 60m cap was not pruned")
	}

	// Autonomous parent wake-up via SSE session.execution.started adopts new turn and emits thread/status/changed.
	wakeBusy := time.Now().Add(2 * time.Second).UnixMilli()
	wakeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session/ses_p":
			jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":{"id":"ses_p","title":"Parent","location":{"directory":"/work"},"time":{"busy":%d}}}`, wakeBusy))
		case "/api/session/ses_p/message":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"a_wake","type":"assistant","content":[{"type":"text","text":"Subagent reported back."}]},{"id":"idle_1","type":"idle","outcome":"completed"},{"id":"u1","type":"user","text":"launch review"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer wakeSrv.Close()

	wakeCollector := &eventCollector{}
	wakeSynth := NewSynthesizer("/work", wakeCollector.emit)
	wakeSynth.StartTurn("ses_p", "u1", "/work")
	wakeSynth.CompleteIdleTurn("ses_p", "u1", 0)
	wakeStream := NewStream(NewClient(wakeSrv.URL, wakeSrv.Client(), "/work"), wakeSynth)
	wakeStream.dispatch(`{"id":"ev-wake-1","type":"session.execution.started","data":{"sessionID":"ses_p"},"location":{"directory":"/work"}}`)
	queued := wakeStream.takeWakeSessions()
	if len(queued) != 1 {
		t.Fatalf("expected 1 queued wake session, got %+v", queued)
	}
	before := len(wakeCollector.snapshot())
	wakeStream.reconcileWakeSession(context.Background(), "ses_p", "/work")
	wakeTurnID, active := wakeSynth.ActiveTurn("ses_p")
	if !active || !strings.HasPrefix(wakeTurnID, "oc-wake:") {
		t.Fatalf("expected active oc-wake turn after parent wakeup, got active=%v id=%q", active, wakeTurnID)
	}
	evs := wakeCollector.snapshot()[before:]
	sawStart, sawChanged := false, false
	for _, ev := range evs {
		if ev.method == "turn/started" {
			sawStart = true
		}
		if ev.method == "thread/status/changed" {
			sawChanged = true
		}
	}
	if !sawStart || !sawChanged {
		t.Fatalf("expected turn/started and thread/status/changed on parent wakeup, got %+v", evs)
	}

	// Post-restart watched parent (empty synth.turns) and 2nd wake-up must NOT re-adopt pre-idle u1.
	postRestartSynth := NewSynthesizer("/work", wakeCollector.emit)
	postRestartStream := NewStream(NewClient(wakeSrv.URL, wakeSrv.Client(), "/work"), postRestartSynth)
	postRestartStream.WatchParentSubagents("ses_p", "/work", "")
	postRestartStream.reconcileWakeSession(context.Background(), "ses_p", "/work")
	prTurnID, prActive := postRestartSynth.ActiveTurn("ses_p")
	if !prActive || !strings.HasPrefix(prTurnID, "oc-wake:") {
		t.Fatalf("post-restart wakeup must adopt oc-wake turn (not pre-idle u1), got active=%v id=%q", prActive, prTurnID)
	}

	// Fast wake-up occurring within the 1s poll window (before idle_1 was polled) must trigger needsWakeCheck.
	fastSynth := NewSynthesizer("/work", wakeCollector.emit)
	fastSynth.StartTurn("ses_fast", "u1", "/work")
	fastIdle := int64(200)
	fastBusy := int64(400)
	fastSess := session{ID: "ses_fast"}
	fastSess.Time.Idle = &fastIdle
	fastSess.Time.Busy = &fastBusy
	var fastMsgs []message
	_ = json.Unmarshal([]byte(`[{"id":"u1","type":"user","text":"go"},{"id":"idle_1","type":"idle","outcome":"completed"},{"id":"a_fast","type":"assistant","content":[{"type":"text","text":"woke up"}]}]`), &fastMsgs)
	if !fastSynth.reconcile(fastSess, fastMsgs, nil) {
		t.Fatalf("expected reconcile to signal needsWakeCheck when fast wake-up overlaps 1s poll window")
	}
	if _, active := fastSynth.ActiveTurn("ses_fast"); active {
		t.Fatalf("expected Turn 1 to close before queuing wake-up")
	}
	if got := fastSynth.CompletedAt("ses_fast").UnixMilli(); got != fastIdle {
		t.Fatalf("expected completedAt to preserve fastIdle=%d, got %d", fastIdle, got)
	}
}
