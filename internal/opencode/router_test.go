//go:build !windows

package opencode

import (
	"context"
	"encoding/json"
	"github.com/warmdev/modex/internal/bridge"
	"os"
	"testing"
	"time"
)

func TestManagedEventsRewriteDecisionAndRejectOtherWorkspace(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	registry, err := openRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := registry.add("native", "/work", "p", false)
	if err != nil {
		t.Fatal(err)
	}
	events := []map[string]any{}
	router := &Router{registry: registry}
	router.setEmit(func(_ string, raw json.RawMessage) {
		var v map[string]any
		_ = json.Unmarshal(raw, &v)
		events = append(events, v)
	})
	router.emitEvent("/other", "decision/required", json.RawMessage(`{"thread_id":"native","decision_id":"native/request"}`))
	router.emitEvent("/work", "decision/required", json.RawMessage(`{"thread_id":"native","decision_id":"native/request"}`))
	router.emitEvent("/work", "decision/resolved", json.RawMessage(`{"decision_id":"native/request"}`))
	if len(events) != 2 || events[0]["thread_id"] != chat.ID || events[0]["decision_id"] != chat.ID+"/request" || events[1]["decision_id"] != chat.ID+"/request" {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestManagedUnknownThreadDoesNotFallThrough(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	registry, err := openRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	router := &Router{registry: registry}
	_, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"oc:unknown"}`)}, nil)
	if !handled || err == nil {
		t.Fatalf("unknown ID: handled=%v err=%v", handled, err)
	}
}

func TestManagedTurnExcludesPendingSnapshotsBeforeSubmission(t *testing.T) {
	store := NewDecisions("/work", nil, func(string) string { return "turn" }, nil)
	permissions := json.RawMessage(`{"data":[{"id":"old","sessionID":"ses_1","action":"write"}]}`)
	forms := []nativeForm{{ID: "frm_old", SessionID: "ses_1"}}
	if err := store.excludeExisting("ses_1", permissions, forms); err != nil {
		t.Fatal(err)
	}
	store.Reconcile("ses_1", "/work", json.RawMessage(`{"data":[{"id":"old","sessionID":"ses_1","action":"write"},{"id":"new","sessionID":"ses_1","action":"write"}]}`))
	pending := store.Pending()
	if len(pending) != 1 || pending[0].ID != "ses_1/new" {
		t.Fatalf("stale permission was exposed: %+v", pending)
	}
	if _, ok := store.consumed["ses_1/frm_old"]; !ok {
		t.Fatal("stale form was not excluded")
	}
	if err := store.excludeExisting("ses_1", json.RawMessage(`{}`), nil); err == nil {
		t.Fatal("accepted missing permission snapshot")
	}
	if err := store.excludeExisting("ses_1", json.RawMessage(`{"data":[{"id":"x","sessionID":"ses_other","action":"write"}]}`), nil); err == nil {
		t.Fatal("accepted foreign permission")
	}
}

func TestManagedDecisionRespondUsesMappedNativeIdentity(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	registry, err := openRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := registry.add("ses_1", dir, "", true)
	if err != nil {
		t.Fatal(err)
	}
	synth := NewSynthesizer(dir, nil)
	synth.StartTurn("ses_1", "turn", dir)
	replied := false
	decisions := NewDecisions(dir, nil, synth.TurnID, func(_ context.Context, session, request, answer string) error {
		replied = session == "ses_1" && request == "req_1" && answer == "once"
		return nil
	})
	decisions.Handle("permission.asked", json.RawMessage(`{"id":"req_1","sessionID":"ses_1","action":"bash"}`), dir)
	router := &Router{registry: registry, workspaces: map[string]*managedWorkspace{dir: {synth: synth, decisions: decisions}}}
	params, _ := json.Marshal(map[string]any{"decision_id": chat.ID + "/req_1", "result": map[string]string{"decision": "accept"}})
	_, handled, err := router.Handle(context.Background(), bridge.Command{Method: "decision/respond", Params: params}, nil)
	if err != nil || !handled || !replied {
		t.Fatalf("decision response: handled=%v replied=%v err=%v", handled, replied, err)
	}
	if threads := router.Threads(); len(threads) != 1 || threads[0]["projectless"] != true {
		t.Fatalf("projectless list: %+v", threads)
	}
}

func TestManagedRuntimeRequiresCompatibleVersion(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"2.4.1", true}, {"2.5.0", true}, {"v2.4.0", true}, {"2.3.9", false}, {"1.9.9", false}, {"3.0.0", false}, {"", false}, {"2.4", false}, {"2.4.0-rc1", false},
	} {
		if got := compatibleVersion(tc.version); got != tc.want {
			t.Errorf("version %q: got %v want %v", tc.version, got, tc.want)
		}
	}
}

func TestHasActiveTurnAndReadinessCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	synth := NewSynthesizer(dir, nil)
	r := &Router{
		workspaces:     map[string]*managedWorkspace{dir: {synth: synth}},
		readinessCache: map[string]readinessCacheEntry{dir: {at: time.Now(), entry: map[string]any{"ready": true}}},
	}
	if r.HasActiveTurn() {
		t.Fatal("expected HasActiveTurn() false on idle router")
	}
	synth.StartTurn("ses_1", "turn-1", dir)
	if !r.HasActiveTurn() {
		t.Fatal("expected HasActiveTurn() true when synth has active turn")
	}
	r.InvalidateReadinessCache()
	r.readinessMu.Lock()
	remaining := len(r.readinessCache)
	r.readinessMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected readinessCache empty after InvalidateReadinessCache, got %d", remaining)
	}
}

func TestRouterDrainProbesPendingStartingAndNativeCLI(t *testing.T) {
	var nilRouter *Router
	if nilRouter.HasAnyPendingDecision() || nilRouter.ActiveNativeCLICount() != 0 {
		t.Fatal("expected zero probes on nil OpenCode router")
	}
	dir := t.TempDir()
	synth := NewSynthesizer(dir, nil)
	if synth.HasActiveWork() {
		t.Fatal("expected HasActiveWork=false on idle synthesizer")
	}
	done := synth.BeginStart("ses_1")
	if !synth.HasActiveWork() {
		t.Fatal("expected HasActiveWork=true while BeginStart held")
	}
	done()
	if synth.HasActiveWork() {
		t.Fatal("expected HasActiveWork=false after BeginStart release")
	}
	dec := NewDecisions(dir, nil, nil, nil)
	if dec.HasAnyPending() {
		t.Fatal("expected HasAnyPending=false on fresh decisions")
	}
	dec.mu.Lock()
	dec.pending["d1"] = &Decision{ID: "d1", sessionID: "ses_1"}
	dec.mu.Unlock()
	stream := NewStream(nil, synth, nil)
	stream.nativeMu.Lock()
	stream.native = map[string]*nativeWatch{"ses_1": {refs: 1}}
	stream.nativeMu.Unlock()
	r := &Router{workspaces: map[string]*managedWorkspace{dir: {synth: synth, decisions: dec, stream: stream}}}
	if !r.HasAnyPendingDecision() || r.ActiveNativeCLICount() != 1 {
		t.Fatalf("expected pending=true & native=%d, got pending=%v native=%d", 1, r.HasAnyPendingDecision(), r.ActiveNativeCLICount())
	}

	// Idle reaper must refuse to reap when work/decisions/native leases are active.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.ctx = ctx
	r.process = &Process{cmd: nil, waitDone: make(chan struct{})}
	close(r.process.waitDone)
	r.idleProcessTTL = 50 * time.Millisecond
	r.lastManagedActivity.Store(time.Now().Add(-time.Second).UnixNano())
	if r.ReapIdleProcessNow() {
		t.Fatal("expected ReapIdleProcessNow to block while pending decision and native lease are active")
	}

	// Clearing pending decision & native lease allows idle reaping to detach and clear workspaces.
	dec.mu.Lock()
	delete(dec.pending, "d1")
	dec.mu.Unlock()
	stream.nativeMu.Lock()
	stream.native = map[string]*nativeWatch{}
	stream.nativeMu.Unlock()
	pCtx, pCancel := context.WithCancel(ctx)
	r.processCtx = pCtx
	r.processCancel = pCancel
	if !r.ReapIdleProcessNow() {
		t.Fatal("expected ReapIdleProcessNow to reap idle managed process")
	}
	if r.process != nil || len(r.workspaces) != 0 || pCtx.Err() == nil {
		t.Fatalf("expected process nil, workspaces cleared, and processCtx cancelled after reap")
	}
}

func TestReapIdleProcessConcurrentEmitNoDeadlock(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	registry, err := openRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.add("ses_1", dir, "p", false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &Router{
		ctx:            ctx,
		registry:       registry,
		idleProcessTTL: time.Millisecond,
		process:        &Process{cmd: nil, waitDone: make(chan struct{})},
	}
	close(r.process.waitDone)
	r.setEmit(func(string, json.RawMessage) {})
	synth := NewSynthesizer(dir, func(m string, raw json.RawMessage) {
		r.emitEvent(dir, m, raw)
	})
	dec := NewDecisions(dir, func(m string, raw json.RawMessage) {
		r.emitEvent(dir, m, raw)
	}, synth.TurnID, nil)
	stream := NewStream(nil, synth, nil)
	r.workspaces = map[string]*managedWorkspace{dir: {synth: synth, decisions: dec, stream: stream}}

	done := make(chan struct{})
	go func() {
		defer close(done)
		payload := json.RawMessage(`{"threadId":"ses_1","turnId":"t1"}`)
		for i := 0; i < 200; i++ {
			synth.mu.Lock()
			r.emitEvent(dir, "item/completed", payload)
			synth.mu.Unlock()
			dec.mu.Lock()
			r.emitEvent(dir, "decision/resolved", json.RawMessage(`{"decision_id":"ses_1/req"}`))
			dec.mu.Unlock()
		}
	}()
	reapDone := make(chan struct{})
	go func() {
		defer close(reapDone)
		for i := 0; i < 200; i++ {
			r.lastManagedActivity.Store(time.Now().Add(-time.Second).UnixNano())
			r.ReapIdleProcessNow()
			r.mu.Lock()
			if r.process == nil {
				r.process = &Process{cmd: nil, waitDone: make(chan struct{})}
				close(r.process.waitDone)
				r.workspaces = map[string]*managedWorkspace{dir: {synth: synth, decisions: dec, stream: stream}}
			}
			r.mu.Unlock()
		}
	}()
	deadline := time.After(5 * time.Second)
	for _, ch := range []chan struct{}{done, reapDone} {
		select {
		case <-ch:
		case <-deadline:
			t.Fatal("ABBA deadlock detected between ReapIdleProcessNow and emitEvent")
		}
	}
}
