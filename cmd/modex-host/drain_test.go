package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/execution"
	opencode "github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestDrainControllerBlocksNewWorkAndAllowsContinuation(t *testing.T) {
	dc := newDrainController(10*time.Millisecond, func() (int, []string) {
		return 1, []string{"active_turns"}
	}, nil)
	defer dc.Close()

	// Not draining yet: blocked methods admit cleanly and track inFlightAdmits.
	releaseStart, err := dc.Admit("turn/start", json.RawMessage(`{"thread_id":"t1","text":"hi"}`))
	if err != nil {
		t.Fatalf("expected turn/start admitted before drain: %v", err)
	}
	if snap := dc.Status(); snap.Active != 2 { // 1 probed + 1 in-flight admit
		t.Fatalf("expected Active=2 while Admit held, got %+v", snap)
	}
	releaseStart()

	snap := dc.SetDraining(true)
	if !snap.Draining || snap.Active != 1 {
		t.Fatalf("unexpected draining snapshot: %+v", snap)
	}

	blocked := []struct {
		method string
		params string
	}{
		{"turn/start", `{"thread_id":"t1","text":"hi"}`},
		{"plans/respond", `{"threadId":"t1","turnId":"u1","itemId":"p1","action":"implement"}`},
		{"plans/respond", `{"threadId":"t1","turnId":"u1","itemId":"p1","action":"fresh"}`},
		{"orchestrator/run/start", `{"workspace":"/w"}`},
		{"orchestrator/run/followup", `{"run_id":"orch_0000000000000001"}`},
		{"orchestrator/run/retry", `{"run_id":"orch_0000000000000001"}`},
		{"orchestrator/run/approve", `{"run_id":"orch_0000000000000001","action":"approve"}`},
		{"orchestrator/run/approve", `{"run_id":"orch_0000000000000001","action":"revise"}`},
		{"checkpoints/restore", `{"thread_id":"t1","checkpoint_id":"chk_1"}`},
		{"accounts/switch", `{"agent":"codex","account_id":"work"}`},
		{"accounts/create", `{"agent":"codex","label":"work"}`},
		{"accounts/delete", `{"agent":"codex","account_id":"work"}`},
		{"accounts/login/start", `{"agent":"codex","account_id":"work"}`},
		{"cli/native", `{"thread_id":"cc:1","workspace":"/w"}`},
	}
	for _, tc := range blocked {
		rel, err := dc.Admit(tc.method, json.RawMessage(tc.params))
		if rel != nil || err == nil || !strings.Contains(err.Error(), "host_draining") {
			t.Fatalf("expected host_draining for %s(%s), got rel=%v err=%v", tc.method, tc.params, rel != nil, err)
		}
	}

	allowed := []struct {
		method string
		params string
	}{
		{"turn/steer", `{"thread_id":"t1","text":"fix"}`},
		{"turn/interrupt", `{"thread_id":"t1"}`},
		{"decision/respond", `{"decisionId":"d1"}`},
		{"plans/respond", `{"threadId":"t1","turnId":"u1","itemId":"p1","action":"stay"}`},
		{"orchestrator/run/approve", `{"run_id":"orch_0000000000000001","action":"reject"}`},
		{"orchestrator/run/cancel", `{"run_id":"orch_0000000000000001"}`},
		{"orchestrator/run/cleanup", `{"run_id":"orch_0000000000000001"}`},
		{"orchestrator/run/delete", `{"run_id":"orch_0000000000000001"}`},
		{"cli/native/end", `{"thread_id":"cc:1","workspace":"/w"}`},
		{"threads/list", `{}`},
		{"status", `{}`},
	}
	for _, tc := range allowed {
		rel, err := dc.Admit(tc.method, json.RawMessage(tc.params))
		if err != nil {
			t.Fatalf("expected %s(%s) allowed while draining, got %v", tc.method, tc.params, err)
		}
		rel()
	}
}

func TestDrainControllerSettleGraceCancelAndInFlightAdmitSafety(t *testing.T) {
	var mu sync.Mutex
	activeProbe := 0
	var drained []drainSnapshot
	drainedCh := make(chan drainSnapshot, 4)

	dc := newDrainController(40*time.Millisecond, func() (int, []string) {
		mu.Lock()
		defer mu.Unlock()
		if activeProbe == 0 {
			return 0, nil
		}
		return activeProbe, []string{"active_turns"}
	}, func(snap drainSnapshot) {
		mu.Lock()
		drained = append(drained, snap)
		mu.Unlock()
		drainedCh <- snap
	})
	defer dc.Close()

	// Hold an in-flight admission while arming drain: must NOT fire onDrained until released.
	rel, err := dc.Admit("turn/start", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	snap := dc.SetDraining(true)
	if snap.Active != 1 {
		t.Fatalf("expected Active=1 from inFlightAdmits, got %+v", snap)
	}
	time.Sleep(70 * time.Millisecond)
	select {
	case unexpected := <-drainedCh:
		t.Fatalf("onDrained fired while inFlightAdmits held: %+v", unexpected)
	default:
	}

	// Simulate cancelling drain mid-settle after releasing inFlightAdmits: generation bump stops timer.
	rel()
	dc.SetDraining(false)
	time.Sleep(70 * time.Millisecond)
	select {
	case unexpected := <-drainedCh:
		t.Fatalf("onDrained fired after SetDraining(false): %+v", unexpected)
	default:
	}

	// Re-arm drain while genuinely idle -> settles once and fires exactly one notification.
	dc.SetDraining(true)
	select {
	case got := <-drainedCh:
		if !got.Draining || got.Active != 0 {
			t.Fatalf("unexpected drained snapshot: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for supervisor/drained callback")
	}
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	count := len(drained)
	mu.Unlock()
	if count != 1 {
		t.Fatalf("expected exactly 1 drained callback for settled generation, got %d", count)
	}
}

func TestSyncLineWriterSerializesConcurrentLines(t *testing.T) {
	var buf bytes.Buffer
	w := newSyncLineWriter(&buf)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			msg := strings.Repeat("a", 64)
			if err := w.WriteLine([]byte(`{"seq":` + string(rune('0'+idx%10)) + `,"pad":"` + msg + `"}`)); err != nil {
				t.Errorf("WriteLine failed: %v", err)
			}
		}(i)
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 32 {
		t.Fatalf("expected 32 complete JSON lines, got %d", len(lines))
	}
	for _, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("interleaved/corrupt line %q: %v", line, err)
		}
	}
}

func TestSharedBackendServeHTTPHonorsDrainGateOnTurnStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &sharedBackend{
		ctx:          ctx,
		clients:      map[*nativeClient]bool{},
		pending:      map[string]bridge.Decision{},
		sessions:     map[string]*sharedSession{},
		threadCwd:    map[string]string{},
		nativeParams: map[string]json.RawMessage{},
		initialization: json.RawMessage(`{"userAgent":"modex_host/test"}`),
	}
	dc := newDrainController(20*time.Millisecond, nil, nil)
	defer dc.Close()
	dc.SetDraining(true)
	s.SetDrainGate(dc)

	srv := httptest.NewServer(s)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	if err := wsjson.Write(ctx, conn, map[string]any{"id": 1, "method": "initialize"}); err != nil {
		t.Fatal(err)
	}
	var initResp map[string]any
	if err := wsjson.Read(ctx, conn, &initResp); err != nil {
		t.Fatal(err)
	}

	if err := wsjson.Write(ctx, conn, map[string]any{"id": 2, "method": "turn/start", "params": map[string]any{"threadId": "t1"}}); err != nil {
		t.Fatal(err)
	}
	var turnResp struct {
		Error struct {
			Message string            `json:"message"`
			Data    map[string]string `json:"data"`
		} `json:"error"`
	}
	if err := wsjson.Read(ctx, conn, &turnResp); err != nil {
		t.Fatal(err)
	}
	if turnResp.Error.Data["category"] != "host_draining" || !strings.Contains(turnResp.Error.Message, "host_draining") {
		t.Fatalf("expected host_draining error over codex.sock, got %+v", turnResp.Error)
	}
}

func TestDrainOutOfBandThroughBlockedBridgeAndOpenCodeServers(t *testing.T) {
	readLines := func(r io.Reader) <-chan string {
		ch := make(chan string, 16)
		go func() {
			sc := bufio.NewScanner(r)
			for sc.Scan() {
				ch <- sc.Text()
			}
			close(ch)
		}()
		return ch
	}

	t.Run("bridge", func(t *testing.T) {
		dc := newDrainController(10*time.Millisecond, nil, nil)
		defer dc.Close()
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		lines := readLines(outR)
		slowStarted := make(chan struct{})
		releaseSlow := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			defer outW.Close()
			done <- bridge.ServeCommandsWithBackgroundSlots(context.Background(), inR, outW,
				func(_ context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, error) {
					if cmd.ID == supervisor.DrainCommandID && cmd.Method == "supervisor/drain" {
						return handleDrainControlCommand(dc, cmd.Params)
					}
					close(slowStarted)
					<-releaseSlow
					return map[string]any{"ok": true}, nil
				}, nil)
		}()

		_, _ = inW.Write([]byte(`{"id":1,"method":"threads/start","params":{}}` + "\n"))
		<-slowStarted
		drainReq, _ := json.Marshal(map[string]any{"id": supervisor.DrainCommandID, "method": "supervisor/drain", "params": map[string]any{"draining": true}})
		_, _ = inW.Write(append(drainReq, '\n'))

		select {
		case line := <-lines:
			if !strings.Contains(line, `"draining":true`) {
				t.Fatalf("expected out-of-band drain reply, got %q", line)
			}
		case <-time.After(300 * time.Millisecond):
			close(releaseSlow)
			t.Fatal("supervisor/drain blocked behind slow sequential command")
		}
		close(releaseSlow)
		_ = inW.Close()
		if err := <-done; err != nil {
			t.Fatalf("ServeCommandsWithBackgroundSlots error: %v", err)
		}
		for range lines {
		}
	})

	t.Run("opencode", func(t *testing.T) {
		dc := newDrainController(10*time.Millisecond, nil, nil)
		defer dc.Close()
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		lines := readLines(outR)
		writer := opencode.NewWriter(newSyncLineWriter(outW))
		synth := opencode.NewSynthesizer(t.TempDir(), writer.Emit)
		slowStarted := make(chan struct{})
		releaseSlow := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			defer outW.Close()
			done <- opencode.ServeEventsWithInterceptor(context.Background(), inR, t.TempDir(), nil, writer, synth,
				func(_ context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, bool, error) {
					if cmd.ID == supervisor.DrainCommandID && cmd.Method == "supervisor/drain" {
						snap, err := handleDrainControlCommand(dc, cmd.Params)
						return snap, true, err
					}
					close(slowStarted)
					<-releaseSlow
					return map[string]any{"ok": true}, true, nil
				})
		}()

		_, _ = inW.Write([]byte(`{"id":1,"method":"threads/read","params":{}}` + "\n"))
		<-slowStarted
		drainReq, _ := json.Marshal(map[string]any{"id": supervisor.DrainCommandID, "method": "supervisor/drain", "params": map[string]any{"draining": true}})
		_, _ = inW.Write(append(drainReq, '\n'))

		select {
		case line := <-lines:
			if !strings.Contains(line, `"draining":true`) {
				t.Fatalf("expected out-of-band opencode drain reply, got %q", line)
			}
		case <-time.After(300 * time.Millisecond):
			close(releaseSlow)
			t.Fatal("opencode supervisor/drain blocked behind slow sequential command")
		}
		close(releaseSlow)
		_ = inW.Close()
		if err := <-done; err != nil {
			t.Fatalf("ServeEventsWithInterceptor error: %v", err)
		}
		for range lines {
		}
	})
}

func TestTurnSteerFallbackBlockedWhenDrainingAndGoalsHandled(t *testing.T) {
	dc := newDrainController(10*time.Millisecond, nil, nil)
	defer dc.Close()
	dc.SetDraining(true)

	if _, err := dc.Admit("threads/goal/set", json.RawMessage(`{"status":"active"}`)); err == nil || !strings.Contains(err.Error(), "host_draining") {
		t.Fatalf("expected active threads/goal/set blocked while draining, got %v", err)
	}
	relPaused, err := dc.Admit("threads/goal/set", json.RawMessage(`{"status":"PAUSED"}`))
	if err != nil {
		t.Fatalf("expected paused threads/goal/set allowed, got %v", err)
	}
	relPaused()

	relReject, err := dc.Admit("orchestrator/run/approve", json.RawMessage(`{"action":"REJECT"}`))
	if err != nil {
		t.Fatalf("expected uppercase reject allowed while draining, got %v", err)
	}
	relReject()

	coord := execution.NewCoordinator()
	coord.SetDrainGate(dc.IsDraining, func() (func(), error) {
		return dc.Admit("turn/start", nil)
	})
	hooks := newCoordinatorTurnHooks(coord, nil, nil)
	ws := t.TempDir()
	turnStartCalled := false
	_, err = bridge.HandleEventsWithHooks(context.Background(), ws, bridge.Command{
		ID:     9,
		Method: "turn/steer",
		Params: json.RawMessage(`{"workspace":` + mustJSONString(ws) + `,"thread_id":"thr-1","turn_id":"t-1","text":"hi"}`),
	}, func(_ context.Context, method string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case "thread/read":
			return json.RawMessage(`{"thread":{"id":"thr-1","cwd":` + mustJSONString(ws) + `}}`), nil
		case "turn/steer":
			return nil, diagnostic.NewRPCError(json.RawMessage(`{"code":-32600,"message":"no active turn to steer"}`))
		case "turn/start":
			turnStartCalled = true
			return json.RawMessage(`{"turn":{"id":"t-2"}}`), nil
		default:
			return nil, nil
		}
	}, nil, hooks)
	if err == nil || !strings.Contains(err.Error(), "host_draining") {
		t.Fatalf("expected turn/steer fallback blocked with host_draining, got %v", err)
	}
	if turnStartCalled {
		t.Fatal("upstream turn/start was called despite host_draining")
	}
}

func TestHostPushEmitterCloseFlushesQueuedEvents(t *testing.T) {
	dir := t.TempDir()
	var delivered atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(40 * time.Millisecond)
		delivered.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	if err := relayclient.SaveConfig(dir+"/relay.json", relayclient.Config{
		ControlURL: ts.URL,
		HostID:     "h_flush",
		HostToken:  "tok_host",
		TargetAddr: "127.0.0.1:22",
	}); err != nil {
		t.Fatal(err)
	}
	emitter := newHostPushEmitter(context.Background(), dir, "inst-flush", "codex")
	emitter.statInterval = 0
	emitter.Observe(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"thr_flush","turn":{"id":"t1","status":"completed"}}}`))
	emitter.Close()
	if delivered.Load() != 1 {
		t.Fatalf("expected queued push event to flush before Close returns, got delivered=%d", delivered.Load())
	}
}

func TestDrainControllerNotifyChangeDoesNotDeadlockReentrantly(t *testing.T) {
	var adapterMu sync.Mutex
	active := 1
	drainedCh := make(chan drainSnapshot, 1)

	dc := newDrainController(20*time.Millisecond, func() (int, []string) {
		adapterMu.Lock()
		defer adapterMu.Unlock()
		if active == 0 {
			return 0, nil
		}
		return active, []string{"active_turns"}
	}, func(snap drainSnapshot) {
		drainedCh <- snap
	})
	defer dc.Close()

	snap := dc.SetDraining(true)
	if !snap.Draining || snap.Active != 1 {
		t.Fatalf("expected draining=true active=1, got %+v", snap)
	}

	// Simulate an adapter (e.g. Antigravity router) emitting turn/completed while holding its own mutex.
	// Calling NotifyChange() on the same goroutine must return without synchronously re-entering probeFn().
	notifyDone := make(chan struct{})
	go func() {
		adapterMu.Lock()
		active = 0
		dc.NotifyChange()
		adapterMu.Unlock()
		close(notifyDone)
	}()

	select {
	case <-notifyDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("NotifyChange deadlocked re-entrantly while caller held adapter mutex")
	}

	select {
	case got := <-drainedCh:
		if !got.Draining || got.Active != 0 {
			t.Fatalf("unexpected drained snapshot: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for supervisor/drained after async NotifyChange")
	}
}

func TestDrainControllerMidProbeCoalescesNotifyBurst(t *testing.T) {
	var mu sync.Mutex
	active := 1
	probeEntered := make(chan struct{}, 1)
	releaseProbe := make(chan struct{})
	drainedCh := make(chan drainSnapshot, 2)
	var gateFirstProbe atomic.Bool
	gateFirstProbe.Store(true)

	dc := newDrainController(15*time.Millisecond, func() (int, []string) {
		if gateFirstProbe.Swap(false) {
			select {
			case probeEntered <- struct{}{}:
			default:
			}
			<-releaseProbe
		}
		mu.Lock()
		defer mu.Unlock()
		if active == 0 {
			return 0, nil
		}
		return active, []string{"active_turns"}
	}, func(snap drainSnapshot) {
		drainedCh <- snap
	})
	defer dc.Close()

	// Synchronous SetDraining sees gated probe -> wait, let's NOT gate SetDraining itself;
	// instead arm SetDraining cleanly first while active=1, then gate checkAndArmSettle's probe.
	gateFirstProbe.Store(false)
	if snap := dc.SetDraining(true); !snap.Draining || snap.Active != 1 {
		t.Fatalf("expected active=1, got %+v", snap)
	}

	gateFirstProbe.Store(true)
	dc.NotifyChange()
	<-probeEntered

	// While notifyLoop's probe is still blocked observing active=1, work completes and bursts NotifyChange().
	mu.Lock()
	active = 0
	mu.Unlock()
	for i := 0; i < 8; i++ {
		dc.NotifyChange()
	}
	close(releaseProbe)

	select {
	case got := <-drainedCh:
		if !got.Draining || got.Active != 0 {
			t.Fatalf("expected coalesced follow-up wake to emit active=0, got %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("lost NotifyChange wakeup while probeFn was in-flight")
	}
}

func TestDrainControllerCloseWaitsForInFlightSettleAndIgnoresLateNotify(t *testing.T) {
	var inProbe atomic.Bool
	probeStarted := make(chan struct{}, 1)
	releaseProbe := make(chan struct{})
	var probeCalls atomic.Int32
	var drainedCalls atomic.Int32

	dc := newDrainController(10*time.Millisecond, func() (int, []string) {
		if probeCalls.Add(1) == 3 { // 1=SetDraining, 2=checkAndArmSettle, 3=finishSettle
			inProbe.Store(true)
			select {
			case probeStarted <- struct{}{}:
			default:
			}
			<-releaseProbe
			inProbe.Store(false)
		}
		return 0, nil
	}, func(_ drainSnapshot) {
		drainedCalls.Add(1)
	})

	dc.SetDraining(true)
	<-probeStarted

	closedCh := make(chan struct{})
	go func() {
		dc.Close()
		close(closedCh)
	}()

	time.Sleep(30 * time.Millisecond)
	select {
	case <-closedCh:
		t.Fatal("Close returned while finishSettle probeFn was still active")
	default:
	}

	close(releaseProbe)
	select {
	case <-closedCh:
	case <-time.After(time.Second):
		t.Fatal("Close timed out waiting for settle callback")
	}
	if inProbe.Load() {
		t.Fatal("probe still running after Close returned")
	}
	if drainedCalls.Load() != 0 {
		t.Fatalf("expected closed drainController not to emit onDrained, got %d", drainedCalls.Load())
	}

	// Idempotent Close() + post-Close() NotifyChange/SetDraining must not panic or block.
	dc.NotifyChange()
	dc.SetDraining(true)
	dc.Close()
}

func TestOpenCodeDecisionResolvedNotifiesDrainWithoutDeadlock(t *testing.T) {
	var emittedMu sync.Mutex
	var emitted []string
	var dc *drainController
	var decisions *opencode.Decisions

	emitDecision := wrapOpenCodeDecisionEmit(func(method string, _ json.RawMessage) {
		emittedMu.Lock()
		emitted = append(emitted, method)
		emittedMu.Unlock()
	}, func() {
		if dc != nil {
			dc.NotifyChange()
		}
	})

	decisions = opencode.NewDecisions("/srv/work", emitDecision, func(string) string { return "turn_1" }, nil)
	drainedCh := make(chan drainSnapshot, 1)
	dc = newDrainController(15*time.Millisecond, func() (int, []string) {
		if decisions.HasAnyPending() {
			return 1, []string{"pending_decision"}
		}
		return 0, nil
	}, func(snap drainSnapshot) {
		select {
		case drainedCh <- snap:
		default:
		}
	})
	defer dc.Close()

	decisions.Handle(
		"permission.asked",
		json.RawMessage(`{"id":"per_1","sessionID":"ses_1","action":"bash","resources":["echo hi"]}`),
		"/srv/work",
	)
	if !decisions.HasAnyPending() {
		t.Fatal("expected pending decision after permission.asked")
	}

	snap := dc.SetDraining(true)
	if !snap.Draining || snap.Active != 1 {
		t.Fatalf("expected active=1 while pending decision exists, got %+v", snap)
	}

	// permission.replied triggers Decisions.resolve while holding decisions.mu;
	// wrapOpenCodeDecisionEmit must wake drain asynchronously without deadlocking HasAnyPending.
	done := make(chan struct{})
	go func() {
		decisions.Handle(
			"permission.replied",
			json.RawMessage(`{"sessionID":"ses_1","requestID":"per_1"}`),
			"/srv/work",
		)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Handle(permission.replied) deadlocked emitting decision/resolved")
	}

	select {
	case got := <-drainedCh:
		if !got.Draining || got.Active != 0 {
			t.Fatalf("unexpected drained snapshot: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for drain settle after OpenCode decision/resolved")
	}

	emittedMu.Lock()
	methods := strings.Join(emitted, ",")
	emittedMu.Unlock()
	if !strings.Contains(methods, "decision/resolved") {
		t.Fatalf("expected decision/resolved to be emitted, got %v", methods)
	}
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
