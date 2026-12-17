package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
)

func TestHostPushEmitterMissingRelayConfigNoopAndHotReload(t *testing.T) {
	dir := t.TempDir()
	var received atomic.Int32
	var mu sync.Mutex
	var events []relayproto.PushEvent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/host/events" || r.Header.Get("Authorization") != "Bearer tok_host" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var ev relayproto.PushEvent
		if json.NewDecoder(r.Body).Decode(&ev) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		received.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	emitter := newHostPushEmitter(context.Background(), dir, "inst-1", "codex")
	emitter.statInterval = 0
	emitter.retryDelay = time.Millisecond
	defer emitter.Close()

	// Without relay.json, Observe is a silent non-blocking no-op.
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"thr_0","turn":{"id":"t0","status":"completed"}}}`))
	if received.Load() != 0 {
		t.Fatalf("expected 0 emissions without relay.json, got %d", received.Load())
	}

	// Write private relay.json; hot-reload activates emission immediately.
	if err := relayclient.SaveConfig(filepath.Join(dir, "relay.json"), relayclient.Config{
		ControlURL: ts.URL,
		HostID:     "h_1",
		HostToken:  "tok_host",
		HostName:   "Workstation",
		TargetAddr: "127.0.0.1:22",
	}); err != nil {
		t.Fatal(err)
	}
	emitter.Observe(json.RawMessage(`{"id":1,"result":{"data":[{"id":"agy:one","name":"Refactor push"}]}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"agy:one","turn":{"id":"t1","status":"completed"}}}`))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && received.Load() < 1 {
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("expected 1 hot-reloaded push event, got %d", len(events))
	}
	if events[0].Agent != "antigravity" || events[0].Title != "Refactor push" || events[0].Kind != relayproto.PushKindTurnCompleted {
		t.Fatalf("unexpected event: %+v", events[0])
	}
}

func TestHostPushEmitterDecisionsReplaySuppressionErrorsAndFiltering(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var events []relayproto.PushEvent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev relayproto.PushEvent
		_ = json.NewDecoder(r.Body).Decode(&ev)
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	if err := relayclient.SaveConfig(filepath.Join(dir, "relay.json"), relayclient.Config{
		ControlURL: ts.URL,
		HostID:     "h_1",
		HostToken:  "tok_host",
		HostName:   "arch",
		TargetAddr: "127.0.0.1:22",
	}); err != nil {
		t.Fatal(err)
	}

	emitter := newHostPushEmitter(context.Background(), dir, "inst-2", "codex")
	emitter.retryDelay = time.Millisecond
	defer emitter.Close()

	// Update thread title via live event.
	emitter.Observe(json.RawMessage(`{"event":"thread/name/updated","params":{"threadId":"oc:ses_1","threadName":"Auth fix\nnext"}}`))
	// First decision/required (question) -> emitted.
	emitter.Observe(json.RawMessage(`{"event":"decision/required","params":{"decision_id":"d1","thread_id":"oc:ses_1","turn_id":"t1","method":"item/tool/requestUserInput"}}`))
	// client/attached sequence emits decision/reset before replaying still-pending decisions -> MUST NOT re-emit d1.
	emitter.Observe(json.RawMessage(`{"event":"decision/reset","params":{}}`))
	emitter.Observe(json.RawMessage(`{"event":"decision/required","params":{"decision_id":"d1","thread_id":"oc:ses_1","turn_id":"t1","method":"item/tool/requestUserInput"}}`))
	// Resolved (without thread_id, matching real host events) -> emitted using remembered thread_id.
	emitter.Observe(json.RawMessage(`{"event":"decision/resolved","params":{"decision_id":"d1"}}`))
	// Ignored: interrupted turn and subagent turn.
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"oc:ses_1","turn":{"id":"t1","status":"interrupted"}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"agy-sub:uuid-1","turn":{"id":"s1","status":"completed"}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"oc-sub:ses_child","turn":{"id":"subagent","status":"completed"}}}`))
	// Ignored: retrying error.
	emitter.Observe(json.RawMessage(`{"event":"error","params":{"threadId":"codex-1","turnId":"t2","willRetry":true,"error":{"message":"SECRET"}}}`))
	// Terminal error followed by failed turn/completed for same turn -> emit ONLY once.
	emitter.Observe(json.RawMessage(`{"event":"error","params":{"threadId":"codex-1","turnId":"t3","willRetry":false,"error":{"message":"SECRET"}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"codex-1","turn":{"id":"t3","status":"failed"}}}`))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 3 {
		t.Fatalf("expected exactly 3 emitted events, got %d: %+v", len(events), events)
	}
	if events[0].Kind != relayproto.PushKindDecisionRequired || events[0].DecisionKind != relayproto.PushDecisionQuestion || events[0].Agent != "opencode" || events[0].Title != "Auth fix next" {
		t.Fatalf("unexpected event[0]: %+v", events[0])
	}
	if events[1].Kind != relayproto.PushKindDecisionResolved || events[1].ThreadID != "oc:ses_1" || events[1].DecisionID != "d1" {
		t.Fatalf("unexpected event[1]: %+v", events[1])
	}
	if events[2].Kind != relayproto.PushKindTurnFailed || events[2].ThreadID != "codex-1" || events[2].Agent != "codex" || events[2].TurnID != "t3" {
		t.Fatalf("unexpected event[2]: %+v", events[2])
	}
}

func TestHostPushEmitterQueuePrioritizesDecisionsAndNeverBlocks(t *testing.T) {
	dir := t.TempDir()
	gate := make(chan struct{})
	var mu sync.Mutex
	var kinds []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-gate
		var ev relayproto.PushEvent
		_ = json.NewDecoder(r.Body).Decode(&ev)
		mu.Lock()
		kinds = append(kinds, ev.Kind+":"+ev.DecisionID)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	_ = relayclient.SaveConfig(filepath.Join(dir, "relay.json"), relayclient.Config{
		ControlURL: ts.URL,
		HostID:     "h_1",
		HostToken:  "tok_host",
		TargetAddr: "127.0.0.1:22",
	})
	emitter := newHostPushEmitter(context.Background(), dir, "inst-3", "codex")
	defer emitter.Close()

	// Fill with turn events plus decision events beyond queue capacity without blocking.
	doneObserve := make(chan struct{})
	go func() {
		for i := 0; i < pushQueueCap+10; i++ {
			emitter.Observe(json.RawMessage(fmt.Sprintf(`{"event":"turn/completed","params":{"threadId":"t-%d","turn":{"id":"turn-%d","status":"completed"}}}`, i, i)))
		}
		emitter.Observe(json.RawMessage(`{"event":"decision/required","params":{"decision_id":"critical-dec","thread_id":"t-crit","turn_id":"tc"}}`))
		for i := 0; i < 5; i++ {
			emitter.Observe(json.RawMessage(fmt.Sprintf(`{"event":"turn/completed","params":{"threadId":"t-after-%d","turn":{"id":"ta-%d","status":"completed"}}}`, i, i)))
		}
		close(doneObserve)
	}()

	select {
	case <-doneObserve:
	case <-time.After(time.Second):
		t.Fatal("Observe blocked when queue saturated")
	}

	close(gate)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		found := false
		for _, k := range kinds {
			if k == "decision_required:critical-dec" {
				found = true
				break
			}
		}
		mu.Unlock()
		if found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("decision event was dropped on queue overflow")
}

func TestHostPushEmitterFourthRuntimeViaMetadataAndCatalog(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var events []relayproto.PushEvent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev relayproto.PushEvent
		_ = json.NewDecoder(r.Body).Decode(&ev)
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	if err := relayclient.SaveConfig(filepath.Join(dir, "relay.json"), relayclient.Config{
		ControlURL: ts.URL,
		HostID:     "h_4",
		HostToken:  "tok_host",
		HostName:   "devbox",
		TargetAddr: "127.0.0.1:22",
	}); err != nil {
		t.Fatal(err)
	}

	emitter := newHostPushEmitter(context.Background(), dir, "inst-4", "codex")
	emitter.retryDelay = time.Millisecond
	defer emitter.Close()

	// Learned via threads/start response + catalog subagent suppression + explicit is_subagent flag.
	emitter.Observe(json.RawMessage(`{"id":7,"result":{"thread":{"id":"cc:99","name":"Claude Code Review","agent":"claude-code"}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"cc-sub:1","turn":{"id":"sub-1","status":"completed"}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"custom-sub-2","is_subagent":true,"turn":{"id":"sub-2","status":"completed"}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"cc:99","turn":{"id":"t-99","status":"completed"}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"gem:7","agent":"gemini-cli","turn":{"id":"t-7","status":"completed"}}}`))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		count := len(events)
		mu.Unlock()
		if count >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 {
		t.Fatalf("expected 2 non-subagent push events, got %d: %+v", len(events), events)
	}
	if events[0].Agent != "claude-code" || events[0].Title != "Claude Code Review" || events[0].ThreadID != "cc:99" {
		t.Fatalf("unexpected first push event: %+v", events[0])
	}
	if events[1].Agent != "gemini-cli" || events[1].ThreadID != "gem:7" {
		t.Fatalf("unexpected second push event: %+v", events[1])
	}
}

func TestHostPushEmitterExcludesNotificationContextPrivateFields(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var rawBodies []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&raw)
		mu.Lock()
		rawBodies = append(rawBodies, string(raw))
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	if err := relayclient.SaveConfig(filepath.Join(dir, "relay.json"), relayclient.Config{
		ControlURL: ts.URL,
		HostID:     "h_priv",
		HostToken:  "tok_host",
		HostName:   "devbox",
		TargetAddr: "127.0.0.1:22",
	}); err != nil {
		t.Fatal(err)
	}

	emitter := newHostPushEmitter(context.Background(), dir, "inst-priv", "codex")
	emitter.retryDelay = time.Millisecond
	defer emitter.Close()

	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"thr_secret","turn":{"id":"t1","status":"completed"},"notification_context":{"workspace":"/secret/repo","reply_supported":true,"preview":"SECRET_ASSISTANT_TEXT","pending_plan":{"turn_id":"t1","item_id":"p1"},"queued_questions":{"item_id":"q1","questions":[{"title":"SECRET_QUESTION","options":["Yes"]}]}}}}`))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(rawBodies)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(rawBodies) != 1 {
		t.Fatalf("expected 1 push payload, got %d", len(rawBodies))
	}
	for _, forbidden := range []string{"SECRET_ASSISTANT_TEXT", "SECRET_QUESTION", "/secret/repo", "notification_context", "pending_plan", "queued_questions"} {
		if containsString(rawBodies[0], forbidden) {
			t.Fatalf("cloud push payload leaked %q: %s", forbidden, rawBodies[0])
		}
	}
}

func TestHostPushEmitterSuppressesCodexBareUuidSubagents(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var events []relayproto.PushEvent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev relayproto.PushEvent
		_ = json.NewDecoder(r.Body).Decode(&ev)
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	if err := relayclient.SaveConfig(filepath.Join(dir, "relay.json"), relayclient.Config{
		ControlURL: ts.URL,
		HostID:     "h_codex",
		HostToken:  "tok_host",
		HostName:   "devbox",
		TargetAddr: "127.0.0.1:22",
	}); err != nil {
		t.Fatal(err)
	}

	emitter := newHostPushEmitter(context.Background(), dir, "inst-codex", "codex")
	emitter.statInterval = 0
	emitter.retryDelay = time.Millisecond
	defer emitter.Close()

	const subActivityID = "01a25e59-7fe1-7b81-a174-cdb836c2b721"
	const subStartedID = "01a25e59-8888-7b81-a174-999999999999"
	const rootID = "01a25e59-1111-7b81-a174-000000000001"

	// Subagent announced via agentActivity item/completed must be suppressed.
	emitter.Observe(json.RawMessage(`{"event":"item/completed","params":{"threadId":"` + rootID + `","item":{"id":"a1","type":"agentActivity","targets":[{"id":"` + subActivityID + `"}]}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"` + subActivityID + `","turn":{"id":"t1","status":"completed"}}}`))

	// Subagent announced via thread/started must be suppressed.
	emitter.Observe(json.RawMessage(`{"event":"thread/started","params":{"thread":{"id":"` + subStartedID + `","source":{"subagent":{"thread_spawn":{"parent_thread_id":"` + rootID + `"}}}}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"` + subStartedID + `","turn":{"id":"t2","status":"completed"}}}`))

	// Root Codex thread still emits normally.
	emitter.Observe(json.RawMessage(`{"event":"thread/started","params":{"thread":{"id":"` + rootID + `","name":"Main Codex Task","source":"cli"}}}`))
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"` + rootID + `","turn":{"id":"t3","status":"completed"}}}`))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 || events[0].ThreadID != rootID {
		t.Fatalf("expected only root Codex thread push event, got %+v", events)
	}
}

func TestHostPushEmitterSnapshotPreservesDecisionsTitlesAgentsAcrossGatewaySwap(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var events []relayproto.PushEvent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev relayproto.PushEvent
		_ = json.NewDecoder(r.Body).Decode(&ev)
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	if err := relayclient.SaveConfig(filepath.Join(dir, "relay.json"), relayclient.Config{
		ControlURL: ts.URL,
		HostID:     "h_swap",
		HostToken:  "tok_host",
		HostName:   "devbox",
		TargetAddr: "127.0.0.1:22",
	}); err != nil {
		t.Fatal(err)
	}

	e1 := newHostPushEmitter(context.Background(), dir, "gw-v1", "codex")
	e1.statInterval = 0
	e1.retryDelay = time.Millisecond

	e1.Observe(json.RawMessage(`{"event":"thread/started","params":{"thread":{"id":"cc:thr1","name":"Swap Thread","agent":"claude-code"}}}`))
	e1.Observe(json.RawMessage(`{"event":"thread/started","params":{"thread":{"id":"sub-hidden","source":{"subagent":{"thread_spawn":{"parent_thread_id":"cc:thr1"}}}}}}`))
	e1.Observe(json.RawMessage(`{"event":"decision/required","params":{"decision_id":"d1","thread_id":"cc:thr1","turn_id":"turn1"}}`))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	snap := e1.ExportSnapshot()
	e1.Close()

	// Gateway v2 restores snapshot before client/attached replays decision/reset + d1.
	e2 := newHostPushEmitter(context.Background(), dir, "gw-v2", "codex")
	e2.statInterval = 0
	e2.retryDelay = time.Millisecond
	e2.RestoreSnapshot(snap)
	defer e2.Close()

	// Replayed decision d1 must NOT duplicate push; subagent remains suppressed; completion keeps title & agent.
	e2.Observe(json.RawMessage(`{"event":"decision/reset","params":{}}`))
	e2.Observe(json.RawMessage(`{"event":"decision/required","params":{"decision_id":"d1","thread_id":"cc:thr1","turn_id":"turn1"}}`))
	e2.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"sub-hidden","turn":{"id":"ts","status":"completed"}}}`))
	e2.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"cc:thr1","turn":{"id":"turn1","status":"completed"}}}`))

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 {
		t.Fatalf("expected 2 pushes (1 initial d1, 1 turn_completed; zero dup d1, zero subagent), got %d: %+v", len(events), events)
	}
	if events[1].Kind != relayproto.PushKindTurnCompleted || events[1].Title != "Swap Thread" || events[1].Agent != "claude-code" {
		t.Fatalf("expected restored title/agent on completed push, got %+v", events[1])
	}
}

func containsString(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && func() bool {
		for i := 0; i <= len(haystack)-len(needle); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	}())
}
