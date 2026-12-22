package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *lockedBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func connect(t *testing.T, s *Server, h Hello) (net.Conn, *json.Decoder) {
	t.Helper()
	a, b := net.Pipe()
	go s.Handle(b)
	_ = a.SetDeadline(time.Now().Add(2 * time.Second))
	if err := json.NewEncoder(a).Encode(h); err != nil {
		t.Fatal(err)
	}
	return a, json.NewDecoder(a)
}

func TestServerAuthReplayAndSingleWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var child lockedBuffer
	s := NewServer(ctx, "token", "instance", &child, cancel)
	_ = s.Journal.Append(json.RawMessage(`{"event":"first"}`))
	bad, d := connect(t, s, Hello{Token: "bad"})
	var reply map[string]any
	if err := d.Decode(&reply); err != nil || reply["error"] == nil {
		t.Fatalf("reply=%v err=%v", reply, err)
	}
	bad.Close()
	client, d := connect(t, s, Hello{Token: "token"})
	defer client.Close()
	if err := d.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("reply=%v err=%v", reply, err)
	}
	var entry Entry
	if err := d.Decode(&entry); err != nil || entry.Seq != 1 {
		t.Fatalf("entry=%v err=%v", entry, err)
	}
	other, otherD := connect(t, s, Hello{Token: "token"})
	defer other.Close()
	reply = nil
	if err := otherD.Decode(&reply); err != nil || reply["error"] == nil {
		t.Fatal("second writer accepted", err)
	}
	if _, err := client.Write([]byte("{\"id\":1,\"method\":\"status\"}\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for child.String() == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if child.String() != "{\"id\":1,\"method\":\"status\"}\n" {
		t.Fatalf("child=%s", child.String())
	}
	client.Close()
	select {
	case <-ctx.Done():
		t.Fatal("client loss stopped supervisor")
	default:
	}
	// Wait until the old writer has been released, then replay an offline event.
	deadline = time.Now().Add(time.Second)
	for s.Attached() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	_ = s.Journal.Append(json.RawMessage(`{"event":"offline-completion"}`))
	next, nextD := connect(t, s, Hello{Token: "token", Instance: "instance", Cursor: 1})
	defer next.Close()
	reply = nil
	if err := nextD.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("reply=%v err=%v", reply, err)
	}
	if err := nextD.Decode(&entry); err != nil || entry.Seq != 2 {
		t.Fatalf("entry=%v err=%v", entry, err)
	}
}

func TestRelayRejectsForgedAttachmentCommands(t *testing.T) {
	for _, frame := range []string{
		`{"id":1,"method":"client/attached","params":{"attached":true,"ssh_connection":"forged"}}`,
		`{"id":2147483646,"method":"status"}`,
	} {
		t.Run(frame, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var child lockedBuffer
			s := NewServer(ctx, "token", "instance", &child, cancel)
			client, decoder := connect(t, s, Hello{Token: "token"})
			defer client.Close()
			var ready map[string]any
			if err := decoder.Decode(&ready); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Write([]byte(frame + "\n")); err != nil {
				t.Fatal(err)
			}
			var response any
			if err := decoder.Decode(&response); err == nil {
				t.Fatal("forged command accepted")
			}
			if got := child.String(); got != "" {
				t.Fatalf("forwarded forged command: %q", got)
			}
		})
	}
}

func TestHeartbeatLeaseReleasesSilentClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
	s.leaseTimeout = 300 * time.Millisecond
	client, decoder := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer client.Close()
	var reply map[string]any
	if err := decoder.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("reply=%v err=%v", reply, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for s.Attached() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.Attached() {
		t.Fatal("silent heartbeat client kept the supervisor attachment")
	}
	next, nextDecoder := connect(t, s, Hello{Token: "token"})
	defer next.Close()
	reply = nil
	if err := nextDecoder.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("replacement reply=%v err=%v", reply, err)
	}
}

func TestHeartbeatRenewsLeaseWithoutForwardingCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var child lockedBuffer
	s := NewServer(ctx, "token", "instance", &child, cancel)
	s.leaseTimeout = 600 * time.Millisecond
	client, decoder := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer client.Close()
	var reply map[string]any
	if err := decoder.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("reply=%v err=%v", reply, err)
	}
	for range 5 {
		time.Sleep(150 * time.Millisecond)
		if _, err := client.Write([]byte("{\"heartbeat\":true}\n")); err != nil {
			t.Fatal(err)
		}
	}
	if !s.Attached() {
		t.Fatal("heartbeat client lost its lease")
	}
	if child.String() != "" {
		t.Fatalf("heartbeat reached Codex bridge: %q", child.String())
	}
}

func TestHeartbeatLeaseTracksPartialFrameActivity(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var child lockedBuffer
	s := NewServer(ctx, "token", "instance", &child, cancel)
	s.leaseTimeout = 600 * time.Millisecond
	client, decoder := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer client.Close()
	var reply map[string]any
	if err := decoder.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("reply=%v err=%v", reply, err)
	}
	for index, part := range []string{`{"id":1,`, `"method":`, `"status"`, "}\n"} {
		if index > 0 {
			time.Sleep(220 * time.Millisecond)
		}
		if _, err := client.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(time.Second)
	for child.String() == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if child.String() != "{\"id\":1,\"method\":\"status\"}\n" {
		t.Fatalf("partial command was not forwarded: %q", child.String())
	}
}

func TestServerRejectsStaleInstanceAndAuthenticatedStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
	client, d := connect(t, s, Hello{Token: "token", Cursor: 1, Instance: "old"})
	defer client.Close()
	var reply map[string]any
	if err := d.Decode(&reply); err != nil || reply["error"] == nil {
		t.Fatal("stale instance accepted", err)
	}
	stop, decoder := connect(t, s, Hello{Token: "token", Stop: true})
	defer stop.Close()
	if err := decoder.Decode(&reply); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("stop did not cancel")
	}
}

func TestFreshAttachRecoversExpiredJournalWithoutRestartOrCommandReplay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var child lockedBuffer
	s := NewServer(ctx, "token", "same-instance", &child, cancel)
	s.Journal = NewJournal(2, 1024)
	for i := 0; i < 4; i++ {
		if err := s.Journal.Append(json.RawMessage(`{"event":"old-delta"}`)); err != nil {
			t.Fatal(err)
		}
	}
	stale, decoder := connect(t, s, Hello{Token: "token", Instance: "same-instance", Cursor: 1})
	var reply map[string]any
	if err := decoder.Decode(&reply); err != nil || reply["error"] == nil {
		t.Fatalf("expired resume must remain explicit: reply=%v err=%v", reply, err)
	}
	stale.Close()
	s.OnAttachment = func(attached bool, _ string) error {
		if attached {
			return s.Journal.Append(json.RawMessage(`{"event":"decision/reset","params":{}}`))
		}
		return nil
	}
	client, decoder := connect(t, s, Hello{Token: "token"})
	defer client.Close()
	reply = nil
	if err := decoder.Decode(&reply); err != nil || reply["ready"] != true || reply["instance"] != "same-instance" || reply["resynced"] != true || reply["cursor"] != float64(4) {
		t.Fatalf("fresh attach must acknowledge a new checkpoint: reply=%v err=%v", reply, err)
	}
	var entry Entry
	if err := decoder.Decode(&entry); err != nil || entry.Seq != 5 || !bytes.Contains(entry.Message, []byte("decision/reset")) {
		t.Fatalf("must deliver events after the checkpoint: entry=%v err=%v", entry, err)
	}
	if ctx.Err() != nil || child.String() != "" {
		t.Fatal("recovery restarted the backend or replayed a command")
	}
}

func TestAttachmentSSHContextIsValidatedAndPrivate(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"192.0.2.1 1234 2001:db8::1 22", "192.0.2.1 1234 2001:db8::1 22"},
		{"", ""}, {"bad 1234 192.0.2.2 22", ""}, {"192.0.2.1 0 192.0.2.2 22", ""},
		{"192.0.2.1 65536 192.0.2.2 22", ""}, {"192.0.2.1 12 192.0.2.2 -1", ""},
		{"192.0.2.1 12 192.0.2.2 22 extra", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := NewServer(ctx, "token", "instance", &lockedBuffer{}, cancel)
			type event struct {
				attached bool
				context  string
			}
			events := make(chan event, 2)
			s.OnAttachment = func(attached bool, ssh string) error { events <- event{attached, ssh}; return nil }
			client, decoder := connect(t, s, Hello{Token: "token", SSHConnection: tc.input})
			var ready json.RawMessage
			if err := decoder.Decode(&ready); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(ready, []byte("ssh_connection")) || (tc.input != "" && bytes.Contains(ready, []byte(tc.input))) {
				t.Fatalf("context leaked in ready: %s", ready)
			}
			if got := <-events; !got.attached || got.context != tc.want {
				t.Fatalf("attach = %+v, want %q", got, tc.want)
			}
			client.Close()
			select {
			case got := <-events:
				if got.attached || got.context != "" {
					t.Fatalf("detach = %+v", got)
				}
			case <-time.After(time.Second):
				t.Fatal("missing detach")
			}
			entries, _, err := s.Journal.After(0)
			if err != nil || len(entries) != 0 {
				t.Fatalf("context entered journal: %v %v", entries, err)
			}
		})
	}
}

func TestReadyMetadataAndAuthentication(t *testing.T) {
	for _, tc := range []struct {
		name, backend string
		capabilities  []string
		want          string
	}{
		{"legacy", "", nil, `{"instance":"instance","ready":true}`},
		{"opencode", "opencode", []string{}, `{"backend":"opencode","capabilities":[],"instance":"instance","ready":true}`},
		{"codex", "codex", []string{"session_status", "plan_mode"}, `{"backend":"codex","capabilities":["session_status","plan_mode"],"instance":"instance","ready":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
			s.Backend, s.Capabilities = tc.backend, tc.capabilities
			bad, decoder := connect(t, s, Hello{Token: "bad"})
			var rejected map[string]any
			if err := decoder.Decode(&rejected); err != nil || rejected["error"] == nil || rejected["backend"] != nil || rejected["capabilities"] != nil {
				t.Fatalf("rejected=%v err=%v", rejected, err)
			}
			bad.Close()
			client, decoder := connect(t, s, Hello{Token: "token"})
			defer client.Close()
			var reply json.RawMessage
			if err := decoder.Decode(&reply); err != nil || string(reply) != tc.want {
				t.Fatalf("ready=%s err=%v, want %s", reply, err, tc.want)
			}
		})
	}
	// Runtimes field is emitted additively when populated.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
	s.Backend = "codex"
	s.Capabilities = []string{"runtime_routing"}
	s.Runtimes = []string{"codex", "antigravity", "opencode"}
	client, decoder := connect(t, s, Hello{Token: "token"})
	defer client.Close()
	var reply map[string]json.RawMessage
	if err := decoder.Decode(&reply); err != nil || string(reply["runtimes"]) != `["codex","antigravity","opencode"]` {
		t.Fatalf("expected runtimes in ready frame, got %v err=%v", reply, err)
	}
}

func TestStaleHeartbeatClientPreemptedOnReconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
	s.leaseTimeout = 300 * time.Millisecond
	events := make(chan bool, 4)
	s.OnAttachment = func(attached bool, _ string) error {
		events <- attached
		return nil
	}

	first, firstDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer first.Close()
	var reply map[string]any
	if err := firstDec.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("first ready=%v err=%v", reply, err)
	}
	if !<-events {
		t.Fatal("expected initial attach event")
	}

	// While first client is fresh (< 3/5 of leaseTimeout), a second client must still be rejected.
	activeSecond, activeDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
	reply = nil
	if err := activeDec.Decode(&reply); err != nil || reply["error"] != "another client is attached" {
		t.Fatalf("active second reply=%v err=%v, want another client is attached", reply, err)
	}
	activeSecond.Close()

	// Wait past stale threshold (200ms for 300ms lease) but before full lease expiry (300ms).
	time.Sleep(220 * time.Millisecond)
	reconnected, reconnDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer reconnected.Close()
	reply = nil
	if err := reconnDec.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("stale preempt reply=%v err=%v", reply, err)
	}
	// Detach of stale client must complete strictly before attach of replacement.
	if attached := <-events; attached {
		t.Fatal("expected stale client detach event before replacement attach")
	}
	if attached := <-events; !attached {
		t.Fatal("expected replacement attach event")
	}
}

func TestActiveHeartbeatClientCannotBePreempted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
	s.leaseTimeout = 250 * time.Millisecond

	first, firstDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer first.Close()
	var reply map[string]any
	if err := firstDec.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("first ready=%v err=%v", reply, err)
	}

	// Keep sending heartbeats past the original stale window so lastSeen stays fresh.
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(60 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; i < 4; i++ {
			<-ticker.C
			if _, err := first.Write([]byte("{\"heartbeat\":true}\n")); err != nil {
				return
			}
		}
	}()
	time.Sleep(180 * time.Millisecond)

	second, secondDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer second.Close()
	reply = nil
	if err := secondDec.Decode(&reply); err != nil || reply["error"] != "another client is attached" {
		t.Fatalf("second reply=%v err=%v, want another client is attached", reply, err)
	}
	<-done
}

func TestStalePreemptionEdgeCases(t *testing.T) {
	t.Run("non-heartbeat client is never preempted", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
		s.leaseTimeout = 120 * time.Millisecond

		first, firstDec := connect(t, s, Hello{Token: "token", Heartbeat: false})
		defer first.Close()
		var reply map[string]any
		if err := firstDec.Decode(&reply); err != nil || reply["ready"] != true {
			t.Fatalf("first ready=%v err=%v", reply, err)
		}

		time.Sleep(150 * time.Millisecond)
		second, secondDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
		defer second.Close()
		reply = nil
		if err := secondDec.Decode(&reply); err != nil || reply["error"] != "another client is attached" {
			t.Fatalf("second reply=%v err=%v, want another client is attached", reply, err)
		}
	})

	t.Run("concurrent preemptors allow exactly one winner", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
		s.leaseTimeout = 240 * time.Millisecond

		first, firstDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
		defer first.Close()
		var reply map[string]any
		if err := firstDec.Decode(&reply); err != nil || reply["ready"] != true {
			t.Fatalf("first ready=%v err=%v", reply, err)
		}
		time.Sleep(180 * time.Millisecond)

		type outcome struct {
			ready bool
			err   string
			conn  net.Conn
		}
		results := make(chan outcome, 2)
		start := make(chan struct{})
		for i := 0; i < 2; i++ {
			go func() {
				<-start
				c, d := connect(t, s, Hello{Token: "token", Heartbeat: true})
				var r map[string]any
				_ = d.Decode(&r)
				errMsg, _ := r["error"].(string)
				results <- outcome{ready: r["ready"] == true, err: errMsg, conn: c}
			}()
		}
		close(start)

		wins, rejects := 0, 0
		for i := 0; i < 2; i++ {
			res := <-results
			defer res.conn.Close()
			if res.ready {
				wins++
			} else if res.err == "another client is attached" {
				rejects++
			} else {
				t.Fatalf("unexpected outcome: %+v", res)
			}
		}
		if wins != 1 || rejects != 1 {
			t.Fatalf("wins=%d rejects=%d, want 1 and 1", wins, rejects)
		}
	})
}

func TestDecoupledLeaseAndStalePreemption(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
	// Long lease survives short background sleep, while short stalePreemptAfter avoids lockout on reconnect.
	s.leaseTimeout = 1200 * time.Millisecond
	s.stalePreemptAfter = 120 * time.Millisecond

	first, firstDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer first.Close()
	var reply map[string]any
	if err := firstDec.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("first ready=%v err=%v", reply, err)
	}

	// Still fresh (< 120ms): second client must be rejected.
	early, earlyDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
	reply = nil
	if err := earlyDec.Decode(&reply); err != nil || reply["error"] != "another client is attached" {
		t.Fatalf("early second reply=%v err=%v, want another client is attached", reply, err)
	}
	early.Close()

	// Past stalePreemptAfter (120ms) but WAY before leaseTimeout*2/3 (800ms):
	// first connection is still attached (not expired), yet replacement preempts it immediately.
	time.Sleep(160 * time.Millisecond)
	if !s.Attached() {
		t.Fatal("first client lease expired prematurely before leaseTimeout")
	}
	replacement, replDec := connect(t, s, Hello{Token: "token", Heartbeat: true})
	defer replacement.Close()
	reply = nil
	if err := replDec.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("decoupled stale preempt reply=%v err=%v", reply, err)
	}
}

func TestSameClientIDPreemptsImmediatelyWhileOtherClientBlocked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "instance", &bytes.Buffer{}, cancel)
	s.leaseTimeout = 10 * time.Second
	s.stalePreemptAfter = 5 * time.Second

	phoneA := "0123456789abcdef0123456789abcdef"
	phoneB := "fedcba9876543210fedcba9876543210"

	first, firstDec := connect(t, s, Hello{Token: "token", Heartbeat: true, ClientID: phoneA})
	defer first.Close()
	var reply map[string]any
	if err := firstDec.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("first ready=%v err=%v", reply, err)
	}

	// Different phone and invalid/empty client IDs must still be rejected before stalePreemptAfter.
	for _, cid := range []string{phoneB, "", "short", "bad$id;rm -rf /000000"} {
		other, otherDec := connect(t, s, Hello{Token: "token", Heartbeat: true, ClientID: cid})
		reply = nil
		if err := otherDec.Decode(&reply); err != nil || reply["error"] != "another client is attached" {
			other.Close()
			t.Fatalf("client %q reply=%v err=%v, want another client is attached", cid, reply, err)
		}
		other.Close()
	}

	// Same phone reconnecting across a 5G <-> Wi-Fi handoff must preempt its own zombie immediately (< 5s).
	start := time.Now()
	reconnected, reconDec := connect(t, s, Hello{Token: "token", Heartbeat: true, ClientID: phoneA})
	defer reconnected.Close()
	reply = nil
	if err := reconDec.Decode(&reply); err != nil || reply["ready"] != true {
		t.Fatalf("same-client reconnect reply=%v err=%v", reply, err)
	}
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("same-client handover took %v, expected immediate preemption", elapsed)
	}
}

func TestSupervisorReloadControlCallbacksAndCommittingGuard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "inst-1", &lockedBuffer{}, cancel)
	s.OnReload = func() (map[string]any, error) {
		return map[string]any{"draining": true, "active": 2, "instance": "inst-1"}, nil
	}
	s.OnCancelReload = func() (map[string]any, error) {
		return map[string]any{"cancelled": true, "draining": false}, nil
	}
	s.OnReloadStatus = func() (map[string]any, error) {
		return map[string]any{"draining": true, "committing": false, "active": 1}, nil
	}

	c1, dec1 := connect(t, s, Hello{Token: "token", Reload: true})
	var r1 map[string]any
	if err := dec1.Decode(&r1); err != nil || r1["draining"] != true || r1["active"] != float64(2) {
		t.Fatalf("reload reply=%v err=%v", r1, err)
	}
	c1.Close()

	c2, dec2 := connect(t, s, Hello{Token: "token", ReloadStatus: true})
	var r2 map[string]any
	if err := dec2.Decode(&r2); err != nil || r2["draining"] != true || r2["active"] != float64(1) {
		t.Fatalf("status reply=%v err=%v", r2, err)
	}
	c2.Close()

	c3, dec3 := connect(t, s, Hello{Token: "token", CancelReload: true})
	var r3 map[string]any
	if err := dec3.Decode(&r3); err != nil || r3["cancelled"] != true {
		t.Fatalf("cancel reply=%v err=%v", r3, err)
	}
	c3.Close()

	// Once committing, normal attaches must be rejected with a reload-in-progress hint.
	s.SetCommittingReload(true)
	c4, dec4 := connect(t, s, Hello{Token: "token"})
	var r4 map[string]any
	if err := dec4.Decode(&r4); err != nil || r4["error"] != "supervisor is unavailable; reload in progress" {
		t.Fatalf("committing attach reply=%v err=%v", r4, err)
	}
	c4.Close()
}

func TestExternalClientCannotInjectSupervisorDrain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	buf := &lockedBuffer{}
	s := NewServer(ctx, "token", "inst-1", buf, cancel)
	conn, dec := connect(t, s, Hello{Token: "token"})
	defer conn.Close()
	var ready map[string]any
	if err := dec.Decode(&ready); err != nil || ready["ready"] != true {
		t.Fatalf("ready=%v err=%v", ready, err)
	}
	// Shipped Android v0.1.0-dev.90 sends DIRECT_PROBE_COMMAND_ID = 2147483645 ("status"); it must pass through.
	if _, err := conn.Write([]byte(`{"id":2147483645,"method":"status","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), `"id":2147483645`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), `"id":2147483645`) {
		t.Fatalf("expected Android Direct SSH probe id 2147483645 to be forwarded, got buf=%q", buf.String())
	}

	// DrainCommandID (2147483644) must still be rejected from external clients without reaching child stdin.
	if _, err := conn.Write([]byte(`{"id":2147483644,"method":"status"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	var eof map[string]any
	_ = dec.Decode(&eof)

	conn2, dec2 := connect(t, s, Hello{Token: "token"})
	defer conn2.Close()
	ready = nil
	if err := dec2.Decode(&ready); err != nil || ready["ready"] != true {
		t.Fatalf("ready2=%v err=%v", ready, err)
	}
	if _, err := conn2.Write([]byte(`{"id":7,"method":"supervisor/drain","params":{"draining":true}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	eof = nil
	_ = dec2.Decode(&eof)
	if strings.Contains(buf.String(), `2147483644`) || strings.Contains(buf.String(), `supervisor/drain`) {
		t.Fatalf("external client injected reserved frame into child stdin: %s", buf.String())
	}
}

func TestSupervisorStorageControlCallbacksAndSpoofGuard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	buf := &lockedBuffer{}
	s := NewServer(ctx, "token", "inst-store", buf, cancel)
	s.OnStorageStatus = func() (map[string]any, error) {
		return map[string]any{"total_bytes": 4096, "attachments": map[string]any{"count": 1}}, nil
	}
	s.OnStorageCleanup = func(raw json.RawMessage) (map[string]any, error) {
		return map[string]any{"dry_run": true, "attachments_removed": 1, "raw": string(raw)}, nil
	}

	// 1. StorageStatus & StorageCleanup control callbacks succeed.
	c1, dec1 := connect(t, s, Hello{Token: "token", StorageStatus: true})
	var r1 map[string]any
	if err := dec1.Decode(&r1); err != nil || r1["total_bytes"] != float64(4096) {
		t.Fatalf("storage status reply=%v err=%v", r1, err)
	}
	c1.Close()

	c2, dec2 := connect(t, s, Hello{Token: "token", StorageCleanup: json.RawMessage(`{"dry_run":true}`)})
	var r2 map[string]any
	if err := dec2.Decode(&r2); err != nil || r2["dry_run"] != true || r2["attachments_removed"] != float64(1) {
		t.Fatalf("storage cleanup reply=%v err=%v", r2, err)
	}
	c2.Close()

	// 2. Combining reload and storage flags in one Hello is rejected.
	cMix, decMix := connect(t, s, Hello{Token: "token", Reload: true, StorageStatus: true})
	var rMix map[string]any
	if err := decMix.Decode(&rMix); err != nil || !strings.Contains(rMix["error"].(string), "choose only one") {
		t.Fatalf("mixed control reply=%v err=%v", rMix, err)
	}
	cMix.Close()

	// 3. External attached client spoofing StorageCommandID window (StorageCommandIDStart..End) is dropped without reaching child stdin.
	for _, spoofID := range []int{StorageCommandIDStart, StorageCommandIDEnd} {
		buf.mu.Lock()
		buf.b.Reset()
		buf.mu.Unlock()
		cAtt, decAtt := connect(t, s, Hello{Token: "token"})
		var ready map[string]any
		if err := decAtt.Decode(&ready); err != nil || ready["ready"] != true {
			t.Fatalf("id=%d ready=%v err=%v", spoofID, ready, err)
		}
		if _, err := cAtt.Write([]byte(`{"id":` + strconv.Itoa(spoofID) + `,"method":"storage/status","params":{}}` + "\n")); err != nil {
			t.Fatal(err)
		}
		var eof map[string]any
		_ = decAtt.Decode(&eof)
		cAtt.Close()
		if strings.Contains(buf.String(), strconv.Itoa(spoofID)) {
			t.Fatalf("external client injected spoofed storage ID %d into child stdin: %s", spoofID, buf.String())
		}
	}

	// 4. Once committing reload, storage control commands fail fast instead of hanging.
	s.SetCommittingReload(true)
	cCommit, decCommit := connect(t, s, Hello{Token: "token", StorageStatus: true})
	var rCommit map[string]any
	if err := decCommit.Decode(&rCommit); err != nil || rCommit["error"] != "supervisor is unavailable; reload in progress" {
		t.Fatalf("committing storage reply=%v err=%v", rCommit, err)
	}
	cCommit.Close()
}

func TestReadEndpointAndControlHelloRoundTrip(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "tok-tcp", "inst-tcp", &lockedBuffer{}, cancel)
	s.OnStorageStatus = func() (map[string]any, error) {
		return map[string]any{"total_bytes": 1234}, nil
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

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	epRaw, _ := json.Marshal(Endpoint{
		Address:   ln.Addr().String(),
		Token:     "tok-tcp",
		Instance:  "inst-tcp",
		Workspace: "/tmp",
	})
	if err := hoststate.WritePrivateFileAtomic(filepath.Join(stateDir, "endpoint.json"), epRaw); err != nil {
		t.Fatal(err)
	}
	ep, err := ReadEndpoint(stateDir)
	if err != nil {
		t.Fatalf("ReadEndpoint: %v", err)
	}
	rep, err := ControlHello(ep, Hello{StorageStatus: true}, 2*time.Second)
	if err != nil || rep["total_bytes"] != float64(1234) {
		t.Fatalf("ControlHello=%v err=%v", rep, err)
	}
}

func TestGatewayOnlyReloadControlAndPostReplyCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewServer(ctx, "token", "inst-gw", &lockedBuffer{}, cancel)

	c1, dec1 := connect(t, s, Hello{Token: "token", GatewayOnly: true})
	var r1 map[string]any
	if err := dec1.Decode(&r1); err != nil || r1["error"] != "gateway_only requires reload" {
		t.Fatalf("gateway_only without reload reply=%v err=%v", r1, err)
	}
	c1.Close()

	c2, dec2 := connect(t, s, Hello{Token: "token", Reload: true, GatewayOnly: true})
	var r2 map[string]any
	if err := dec2.Decode(&r2); err != nil || r2["error"] != "gateway-only reload is unsupported" {
		t.Fatalf("unsupported gateway-only reload reply=%v err=%v", r2, err)
	}
	c2.Close()

	committed := make(chan struct{}, 1)
	s.OnReloadGateway = func() (map[string]any, error) {
		select {
		case <-committed:
			t.Fatal("OnReloadGatewayCommit ran before OnReloadGateway")
		default:
		}
		return map[string]any{"ok": true, "committing": true, "gateway_only": true, "instance": "inst-gw"}, nil
	}
	s.OnReloadGatewayCommit = func() {
		select {
		case committed <- struct{}{}:
		default:
		}
	}

	c3, dec3 := connect(t, s, Hello{Token: "token", Reload: true, GatewayOnly: true})
	defer c3.Close()
	var r3 map[string]any
	if err := dec3.Decode(&r3); err != nil || r3["ok"] != true || r3["gateway_only"] != true || r3["committing"] != true {
		t.Fatalf("gateway-only reload reply=%v err=%v", r3, err)
	}
	select {
	case <-committed:
	case <-time.After(time.Second):
		t.Fatal("OnReloadGatewayCommit was not called after reply")
	}
}

