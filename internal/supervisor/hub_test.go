package supervisor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type linePipe struct {
	mu    sync.Mutex
	lines []string
	notify chan struct{}
}

func newLinePipe() *linePipe {
	return &linePipe{notify: make(chan struct{}, 64)}
}

func (p *linePipe) Write(data []byte) (int, error) {
	p.mu.Lock()
	for _, part := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(part) != "" {
			p.lines = append(p.lines, part)
		}
	}
	p.mu.Unlock()
	select {
	case p.notify <- struct{}{}:
	default:
	}
	return len(data), nil
}

func (p *linePipe) pop(t *testing.T) map[string]any {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		if len(p.lines) > 0 {
			line := p.lines[0]
			p.lines = p.lines[1:]
			p.mu.Unlock()
			var msg map[string]any
			if err := json.Unmarshal([]byte(line), &msg); err != nil {
				t.Fatalf("invalid line from child pipe %q: %v", line, err)
			}
			return msg
		}
		p.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for child pipe line")
		}
		select {
		case <-p.notify:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestHubConcurrentClientsLegacyCompatibilityAndReplyIsolation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	child := newLinePipe()
	s := NewServer(ctx, "token", "instance", child, cancel)

	legacy, legacyDec := connect(t, s, Hello{Token: "token", ClientID: "legacy-phone-00001"})
	defer legacy.Close()
	var ready map[string]any
	if err := legacyDec.Decode(&ready); err != nil || ready["ready"] != true || ready["hub"] != nil {
		t.Fatalf("unexpected legacy ready=%v err=%v", ready, err)
	}

	// Single legacy writer invariant must hold even with Hub enabled.
	dupLegacy, dupDec := connect(t, s, Hello{Token: "token"})
	defer dupLegacy.Close()
	var errAck map[string]any
	if err := dupDec.Decode(&errAck); err != nil || !strings.Contains(errAck["error"].(string), "another client is attached") {
		t.Fatalf("expected legacy duplicate rejection, got %v err=%v", errAck, err)
	}

	hDesktop, hDesktopDec := connect(t, s, Hello{Token: "token", Hub: true, ClientKind: "desktop", ClientID: "desktop-client-001"})
	defer hDesktop.Close()
	ready = nil
	if err := hDesktopDec.Decode(&ready); err != nil || ready["ready"] != true || ready["hub"] != true {
		t.Fatalf("desktop hub ready=%v err=%v", ready, err)
	}

	hTUI, hTUIDec := connect(t, s, Hello{Token: "token", Hub: true, CLI: true, ClientKind: "tui", ClientID: "tui-client-000001"})
	defer hTUI.Close()
	ready = nil
	if err := hTUIDec.Decode(&ready); err != nil || ready["ready"] != true || ready["hub"] != true {
		t.Fatalf("tui hub ready=%v err=%v", ready, err)
	}

	hWeb, hWebDec := connect(t, s, Hello{Token: "token", Hub: true, ClientKind: "web", ClientID: "web-client-000001"})
	defer hWeb.Close()
	ready = nil
	if err := hWebDec.Decode(&ready); err != nil || ready["ready"] != true || ready["hub"] != true {
		t.Fatalf("web hub ready=%v err=%v", ready, err)
	}

	// Colliding caller IDs (id=1) across Hub clients and Legacy Primary must route independently.
	if _, err := hDesktop.Write([]byte(`{"id":1,"method":"threads/list","params":{"client":"desktop"}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := hTUI.Write([]byte(`{"id":1,"method":"threads/list","params":{"client":"tui"}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := hWeb.Write([]byte(`{"id":1,"method":"threads/list","params":{"client":"web"}}` + "\n")); err != nil {
		t.Fatal(err)
	}

	muxed := map[string]int{}
	for len(muxed) < 3 {
		msg := child.pop(t)
		muxID := int(msg["id"].(float64))
		client := msg["params"].(map[string]any)["client"].(string)
		if !HubRequest(muxID) {
			t.Fatalf("expected HubRequest mux ID, got %d", muxID)
		}
		if client == "tui" && !CLIRequest(muxID) {
			t.Fatalf("local Hub TUI mux ID %d should satisfy CLIRequest", muxID)
		}
		if (client == "desktop" || client == "web") && CLIRequest(muxID) {
			t.Fatalf("remote Hub %s mux ID %d must not satisfy CLIRequest", client, muxID)
		}
		muxed[client] = muxID
	}

	for client, muxID := range muxed {
		rep, _ := json.Marshal(map[string]any{"id": muxID, "result": map[string]string{"owner": client}})
		if err := s.Publish(rep); err != nil {
			t.Fatal(err)
		}
	}
	if s.Journal.Checkpoint() != 0 {
		t.Fatalf("private Hub replies must not advance Journal checkpoint, got %d", s.Journal.Checkpoint())
	}

	checkReply := func(name string, dec *json.Decoder) {
		t.Helper()
		var msg map[string]any
		if err := dec.Decode(&msg); err != nil {
			t.Fatalf("%s decode reply failed: %v", name, err)
		}
		if msg["id"] != float64(1) {
			t.Fatalf("%s expected restored id=1, got %v", name, msg)
		}
		if got := msg["result"].(map[string]any)["owner"]; got != name {
			t.Fatalf("%s received wrong owner reply %q", name, got)
		}
	}
	checkReply("desktop", hDesktopDec)
	checkReply("tui", hTUIDec)
	checkReply("web", hWebDec)

	// Shared journaled events fan out to Legacy Primary AND all Hub clients identically.
	if err := s.Publish(json.RawMessage(`{"event":"turn/started","params":{"turn_id":"t1"}}`)); err != nil {
		t.Fatal(err)
	}
	var legEntry Entry
	if err := legacyDec.Decode(&legEntry); err != nil || legEntry.Seq != 1 {
		t.Fatalf("legacy entry=%+v err=%v", legEntry, err)
	}
	for name, dec := range map[string]*json.Decoder{"desktop": hDesktopDec, "tui": hTUIDec, "web": hWebDec} {
		var env struct {
			Seq     uint64          `json:"seq"`
			Message json.RawMessage `json:"message"`
		}
		if err := dec.Decode(&env); err != nil || env.Seq != 1 || !strings.Contains(string(env.Message), `"turn/started"`) {
			t.Fatalf("%s hub event=%+v err=%v", name, env, err)
		}
	}
}

func TestHubEphemeralTermOutputBypassesJournalAndOnPublish(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &lockedBuffer{}, cancel)

	published := make(chan string, 4)
	s.OnPublish = func(raw json.RawMessage) {
		published <- string(raw)
	}

	legacy, legacyDec := connect(t, s, Hello{Token: "token"})
	defer legacy.Close()
	var ack map[string]any
	_ = legacyDec.Decode(&ack)

	h1, h1Dec := connect(t, s, Hello{Token: "token", Hub: true, ClientKind: "desktop"})
	defer h1.Close()
	_ = h1Dec.Decode(&ack)

	h2, h2Dec := connect(t, s, Hello{Token: "token", Hub: true, ClientKind: "tui"})
	defer h2.Close()
	_ = h2Dec.Decode(&ack)

	// Flood ephemeral PTY frames past hubEphemeralQueueCap without reading from a stalled third client;
	// Publish must never block or enter Journal/OnPublish.
	stalled, stalledDec := connect(t, s, Hello{Token: "token", Hub: true, ClientKind: "web"})
	defer stalled.Close()
	_ = stalledDec.Decode(&ack)

	for i := 0; i < hubEphemeralQueueCap+32; i++ {
		raw := json.RawMessage(`{"event":"term/output","params":{"term_id":"tm-1","offset":` + strconv.Itoa(i) + `,"data_b64":"aGk="}}`)
		done := make(chan error, 1)
		go func() { done <- s.Publish(raw) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("publish %d failed: %v", i, err)
			}
		case <-time.After(300 * time.Millisecond):
			t.Fatalf("Publish stalled on ephemeral fanout at %d", i)
		}
	}

	if s.Journal.Checkpoint() != 0 {
		t.Fatalf("term/output entered Journal: seq=%d", s.Journal.Checkpoint())
	}
	select {
	case raw := <-published:
		t.Fatalf("term/output leaked into OnPublish: %s", raw)
	default:
	}

	// h1 and h2 receive ephemeral envelope cleanly.
	var env struct {
		Ephemeral bool            `json:"ephemeral"`
		Message   json.RawMessage `json:"message"`
	}
	if err := h1Dec.Decode(&env); err != nil || !env.Ephemeral || !strings.Contains(string(env.Message), `"term/output"`) {
		t.Fatalf("h1 expected ephemeral term/output, got %+v err=%v", env, err)
	}
	if err := h2Dec.Decode(&env); err != nil || !env.Ephemeral || !strings.Contains(string(env.Message), `"term/output"`) {
		t.Fatalf("h2 expected ephemeral term/output, got %+v err=%v", env, err)
	}

	// Legacy Primary only sees journaled events, never term/output.
	if err := s.Publish(json.RawMessage(`{"event":"after/ephemeral","params":{}}`)); err != nil {
		t.Fatal(err)
	}
	var legEntry Entry
	if err := legacyDec.Decode(&legEntry); err != nil || legEntry.Seq != 1 || !strings.Contains(string(legEntry.Message), `"after/ephemeral"`) {
		t.Fatalf("legacy client saw unexpected frame: %+v err=%v", legEntry, err)
	}
}

func TestHubPerClientIDPreemptionDoesNotAffectOtherClients(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &lockedBuffer{}, cancel)

	cA, cADec := connect(t, s, Hello{Token: "token", Hub: true, ClientID: "aaaaaaaaaaaaaaaa", ClientKind: "desktop"})
	defer cA.Close()
	var ack map[string]any
	if err := cADec.Decode(&ack); err != nil || ack["ready"] != true {
		t.Fatalf("cA ready=%v err=%v", ack, err)
	}

	cB, cBDec := connect(t, s, Hello{Token: "token", Hub: true, ClientID: "bbbbbbbbbbbbbbbb", ClientKind: "tui"})
	defer cB.Close()
	if err := cBDec.Decode(&ack); err != nil || ack["ready"] != true {
		t.Fatalf("cB ready=%v err=%v", ack, err)
	}

	// Reconnecting with A's ClientID preempts A alone; B remains healthy.
	cA2, cA2Dec := connect(t, s, Hello{Token: "token", Hub: true, ClientID: "aaaaaaaaaaaaaaaa", ClientKind: "desktop"})
	defer cA2.Close()
	if err := cA2Dec.Decode(&ack); err != nil || ack["ready"] != true {
		t.Fatalf("cA2 ready=%v err=%v", ack, err)
	}

	var eof map[string]any
	if err := cADec.Decode(&eof); err != io.EOF && err == nil {
		t.Fatalf("expected preempted cA to close, decoded %v", eof)
	}

	if err := s.Publish(json.RawMessage(`{"event":"ping/after-preempt","params":{}}`)); err != nil {
		t.Fatal(err)
	}
	var envA2, envB map[string]any
	if err := cA2Dec.Decode(&envA2); err != nil {
		t.Fatalf("cA2 missed event after preempt: %v", err)
	}
	if err := cBDec.Decode(&envB); err != nil {
		t.Fatalf("cB disrupted by unrelated preemption: %v", err)
	}
}

func TestHubRefCountedAttachmentAndLegacyReplay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &lockedBuffer{}, cancel)

	var evMu sync.Mutex
	var attachEvents []bool
	s.OnAttachment = func(attached bool, _ string) error {
		evMu.Lock()
		attachEvents = append(attachEvents, attached)
		evMu.Unlock()
		return nil
	}
	snapshotEvents := func() []bool {
		evMu.Lock()
		defer evMu.Unlock()
		return append([]bool(nil), attachEvents...)
	}

	h1, h1Dec := connect(t, s, Hello{Token: "token", Hub: true, ClientKind: "tui"})
	var ack map[string]any
	_ = h1Dec.Decode(&ack)
	if got := snapshotEvents(); len(got) != 1 || !got[0] {
		t.Fatalf("expected 0->1 OnAttachment(true), got %v", got)
	}

	h2, h2Dec := connect(t, s, Hello{Token: "token", Hub: true, ClientKind: "desktop"})
	_ = h2Dec.Decode(&ack)
	if got := snapshotEvents(); len(got) != 1 {
		t.Fatalf("second Hub attach must not emit duplicate OnAttachment(true), got %v", got)
	}

	// Fresh Legacy Primary at Cursor: 0 triggers decision replay attach(true), preserving dev.98 replay.
	legacy, legacyDec := connect(t, s, Hello{Token: "token"})
	_ = legacyDec.Decode(&ack)
	if got := snapshotEvents(); len(got) != 2 || !got[1] {
		t.Fatalf("expected fresh legacy connect to trigger OnAttachment(true), got %v", got)
	}

	legacy.Close()
	time.Sleep(30 * time.Millisecond)
	if got := snapshotEvents(); len(got) != 2 {
		t.Fatalf("legacy disconnect while Hub clients active must not emit OnAttachment(false), got %v", got)
	}

	h1.Close()
	time.Sleep(30 * time.Millisecond)
	if got := snapshotEvents(); len(got) != 2 {
		t.Fatalf("first Hub disconnect while second Hub active must not emit OnAttachment(false), got %v", got)
	}

	h2.Close()
	deadline := time.Now().Add(time.Second)
	for len(snapshotEvents()) < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := snapshotEvents(); len(got) != 3 || got[2] {
		t.Fatalf("expected 1->0 OnAttachment(false) after final client closed, got %v", got)
	}
}

func TestHubClientsControlReplyOmitsSecretsAndGuardsCLI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	child := newLinePipe()
	s := NewServer(ctx, "secret-tok", "inst-1", child, cancel)

	legacy, lDec := connect(t, s, Hello{Token: "secret-tok", ClientID: "legacyphone000001", SSHConnection: "192.0.2.1 100 192.0.2.2 22"})
	defer legacy.Close()
	var ack map[string]any
	_ = lDec.Decode(&ack)

	cli, cDec := connect(t, s, Hello{Token: "secret-tok", CLI: true, SSHConnection: "192.0.2.3 101 192.0.2.4 22"})
	defer cli.Close()
	_ = cDec.Decode(&ack)

	hubRemote, hDec := connect(t, s, Hello{Token: "secret-tok", Hub: true, ClientID: "desktop0000000001", ClientKind: "desktop", Heartbeat: true, SSHConnection: "192.0.2.5 102 192.0.2.6 22"})
	defer hubRemote.Close()
	_ = hDec.Decode(&ack)

	// Invalid client_kind rejected.
	badKind, badDec := connect(t, s, Hello{Token: "secret-tok", Hub: true, ClientKind: "invalid-kind"})
	defer badKind.Close()
	var errAck map[string]any
	if err := badDec.Decode(&errAck); err != nil || !strings.Contains(errAck["error"].(string), "client_kind") {
		t.Fatalf("expected invalid client_kind rejection, got %v err=%v", errAck, err)
	}

	// Remote Hub cannot execute cli/native.
	if _, err := hubRemote.Write([]byte(`{"id":9,"method":"cli/native","params":{"thread_id":"t1","workspace":"/tmp"}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	var eof map[string]any
	if err := hDec.Decode(&eof); err != io.EOF && err == nil {
		t.Fatalf("expected remote Hub sending cli/native to close, got %v", eof)
	}

	ctrl, ctrlDec := connect(t, s, Hello{Token: "secret-tok", HubClients: true})
	defer ctrl.Close()
	var raw rawJSONCatch
	var reply json.RawMessage
	if err := ctrlDec.Decode(&reply); err != nil {
		t.Fatal(err)
	}
	_ = raw
	text := string(reply)
	if strings.Contains(text, "secret-tok") || strings.Contains(text, "192.0.2.") {
		t.Fatalf("HubClients leaked sensitive field: %s", text)
	}
	var parsed struct {
		Instance string       `json:"instance"`
		Count    int          `json:"count"`
		Clients  []ClientInfo `json:"clients"`
	}
	if err := json.Unmarshal(reply, &parsed); err != nil {
		t.Fatalf("decode HubClients=%v err=%v", text, err)
	}
	if parsed.Instance != "inst-1" || parsed.Count < 2 {
		t.Fatalf("unexpected HubClients summary: %+v", parsed)
	}
}

type rawJSONCatch struct{}

func TestHubClientTCPDialCallEventsAndCursorReconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	child := newLinePipe()
	s := NewServer(ctx, "tok-hub-tcp", "inst-hub", child, cancel)
	s.leaseTimeout = 400 * time.Millisecond

	if err := s.Publish(json.RawMessage(`{"event":"decision/required","params":{"decision_id":"d-snap"}}`)); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go s.Handle(conn)
		}
	}()

	hc, err := DialHub(ctx, ln.Addr().String(), "tok-hub-tcp", "", HubDialOptions{
		ClientID:          "hub-client-test01",
		ClientKind:        "tui",
		CLI:               true,
		Heartbeat:         true,
		HeartbeatInterval: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("DialHub: %v", err)
	}
	defer hc.Close()

	if !hc.Ready().Hub || !hc.Ready().Resynced || hc.Ready().Cursor != 1 {
		t.Fatalf("unexpected HubReady: %+v", hc.Ready())
	}

	// Verify initial pending decision snapshot delivered immediately on Cursor: 0.
	select {
	case ev := <-hc.Events():
		if !ev.Snapshot || ev.Event != "decision/required" {
			t.Fatalf("expected decision snapshot, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for initial snapshot")
	}

	// Keep heartbeat active past leaseTimeout before making a Call.
	time.Sleep(500 * time.Millisecond)

	// An already-canceled context fails before Write runs and must leave HubClient healthy.
	preCanceledCtx, preCancel := context.WithCancel(ctx)
	preCancel()
	if _, cerr := hc.Call(preCanceledCtx, "status", map[string]any{}); !errors.Is(cerr, context.Canceled) {
		t.Fatalf("expected context.Canceled for pre-canceled Call, got %v", cerr)
	}
	select {
	case <-hc.Done():
		t.Fatal("pre-canceled Call must not close healthy HubClient")
	default:
	}

	callDone := make(chan json.RawMessage, 1)
	callErr := make(chan error, 1)
	go func() {
		res, err := hc.Call(ctx, "status", map[string]any{})
		if err != nil {
			callErr <- err
			return
		}
		callDone <- res
	}()

	cmd := child.pop(t)
	muxID := int(cmd["id"].(float64))
	if !CLIRequest(muxID) || !HubRequest(muxID) {
		t.Fatalf("expected local Hub muxID in [hubLocalIDStart..hubLocalIDEnd], got %d", muxID)
	}
	rep, _ := json.Marshal(map[string]any{"id": muxID, "result": map[string]any{"ok": true}})
	if err := s.Publish(rep); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-callErr:
		t.Fatalf("Hub Call failed: %v", err)
	case res := <-callDone:
		if !bytes.Contains(res, []byte(`"ok":true`)) {
			t.Fatalf("unexpected Hub Call result: %s", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Hub Call timed out")
	}

	prevCursor := hc.LastCursor()
	_ = hc.Close()
	<-hc.Done()

	if err := s.Publish(json.RawMessage(`{"event":"turn/completed","params":{"turn_id":"t-offline"}}`)); err != nil {
		t.Fatal(err)
	}

	hc2, err := DialHub(ctx, ln.Addr().String(), "tok-hub-tcp", "inst-hub", HubDialOptions{
		Cursor:     prevCursor,
		ClientID:   "hub-client-test01",
		ClientKind: "tui",
	})
	if err != nil {
		t.Fatalf("reconnect DialHub failed: %v", err)
	}
	defer hc2.Close()

	if hc2.Ready().Resynced || hc2.Ready().Cursor != prevCursor {
		t.Fatalf("unexpected cursor reconnect ack: %+v", hc2.Ready())
	}
	select {
	case ev := <-hc2.Events():
		if ev.Event != "turn/completed" || ev.Seq <= prevCursor {
			t.Fatalf("expected offline turn/completed replay, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cursor replay event")
	}

	// Also ensure raw scanner helper compiles/validates no leftover junk lines.
	var _ = bufio.ErrTooLong
}

func TestHubConcurrentSameClientIDPreemptionSerializesCleanly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	child := newLinePipe()
	s := NewServer(ctx, "tok-race", "inst-race", child, cancel)
	s.leaseTimeout = 2 * time.Second

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go s.Handle(conn)
		}
	}()

	const clients = 6
	var wg sync.WaitGroup
	errs := make(chan error, clients)
	conns := make(chan *HubClient, clients)

	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hc, derr := DialHub(ctx, ln.Addr().String(), "tok-race", "", HubDialOptions{
				ClientID:   "deadbeef-0000-4000-8000-000000000001",
				ClientKind: "tui",
			})
			if derr != nil {
				errs <- derr
				return
			}
			conns <- hc
		}()
	}

	wg.Wait()
	close(errs)
	close(conns)

	errCount := 0
	for range errs {
		errCount++
	}

	var kept []*HubClient
	for hc := range conns {
		kept = append(kept, hc)
	}
	if len(kept)+errCount != clients || len(kept) == 0 {
		t.Fatalf("expected at least 1 surviving connect and %d total outcomes, got kept=%d errs=%d", clients, len(kept), errCount)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		sessions := len(s.hubSessions)
		mapped := s.hubByClientID["deadbeef-0000-4000-8000-000000000001"]
		s.mu.Unlock()
		liveClients := 0
		for _, hc := range kept {
			select {
			case <-hc.Done():
			default:
				liveClients++
			}
		}
		if sessions == 1 && mapped != nil && liveClients == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected exactly 1 surviving hub session and 1 live client, got sessions=%d mapped=%v live=%d", sessions, mapped != nil, liveClients)
		}
		time.Sleep(10 * time.Millisecond)
	}

	alive := 0
	for _, hc := range kept {
		select {
		case <-hc.Done():
		default:
			alive++
			_ = hc.Close()
		}
	}
	if alive != 1 {
		t.Fatalf("expected exactly 1 live client after concurrent preemption, got %d", alive)
	}
	for _, hc := range kept {
		select {
		case <-hc.Done():
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for hub client to close")
		}
	}
}

func TestHubClientCallWriteErrorClosesConnection(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer conn.Close()
		sc := bufio.NewScanner(conn)
		if !sc.Scan() {
			return
		}
		_, _ = io.WriteString(conn, `{"ready":true,"hub":true,"instance":"inst-err","cursor":1,"resynced":true,"client_count":1,"max_clients":8}`+"\n")
		// Read one byte of the upcoming large Call request, then reset the socket immediately
		// so the client's remaining Write fails synchronously while ctx is still active.
		var one [1]byte
		_, _ = conn.Read(one[:])
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetLinger(0)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	hc, err := DialHub(ctx, ln.Addr().String(), "tok-err", "", HubDialOptions{
		ClientID:   "write-err-01",
		ClientKind: "cli",
	})
	if err != nil {
		t.Fatalf("DialHub: %v", err)
	}
	defer hc.Close()

	// Large payload (< MaxFrame) forces multiple kernel writes after the fake server resets the socket.
	_, callErr := hc.Call(ctx, "status", map[string]any{"pad": strings.Repeat("x", 3<<20)})
	if callErr == nil {
		t.Fatal("expected HubClient.Call to fail after peer socket reset")
	}
	select {
	case <-hc.Done():
	case <-time.After(time.Second):
		t.Fatal("expected HubClient to close after write failure")
	}
	<-serverDone
}
