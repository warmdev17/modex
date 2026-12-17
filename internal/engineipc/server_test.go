package engineipc

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func startTestServer(t *testing.T, ctx context.Context, stop context.CancelFunc, token string, ringEntries, ringBytes int) (*Server, Endpoint) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ep := Endpoint{
		Address:      ln.Addr().String(),
		Token:        token,
		EngineID:     "eng-test-1",
		PID:          4242,
		Version:      "modex-host test",
		Workspace:    "/work",
		Backend:      "codex",
		SpecHash:     "spec-hash",
		NativeSocket: "/tmp/native.sock",
		StartedAt:    1700000000,
	}
	srv := NewServer(ctx, token, ep, stop)
	if ringEntries > 0 && ringBytes > 0 {
		srv.output = newRingWriter(ringEntries, ringBytes)
	}
	go srv.Serve(ln)
	t.Cleanup(func() {
		_ = ln.Close()
		stop()
		srv.Wait()
	})
	return srv, ep
}

func TestServerAuthStatusPreemptionAndReplayAcrossGatewaySwap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv, ep := startTestServer(t, ctx, cancel, "secret-token", 0, 0)

	// 1. Bad token is rejected cleanly.
	bad := ep
	bad.Token = "wrong-token"
	if _, _, err := Dial(ctx, bad, Hello{Token: bad.Token, GatewayID: "gw-bad"}); err == nil {
		t.Fatal("expected bad token rejection")
	}

	// Start reading srv.Input() across Gateway disconnects.
	inLines := make(chan string, 16)
	inEOF := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(srv.Input())
		for sc.Scan() {
			inLines <- sc.Text()
		}
		inEOF <- sc.Err()
	}()

	// 2. Gateway #1 connects and exchanges frames.
	gw1, r1, err := Dial(ctx, ep, Hello{Token: ep.Token, GatewayID: "gw-1", GatewayPort: 51111})
	if err != nil {
		t.Fatalf("gw1 dial: %v", err)
	}
	if !r1.Ready || r1.EngineID != "eng-test-1" || r1.NativeSocket != "/tmp/native.sock" || r1.CurrentSeq != 0 {
		t.Fatalf("unexpected gw1 ready: %+v", r1)
	}
	if srv.GatewayPort() != 51111 {
		t.Fatalf("GatewayPort=%d want 51111", srv.GatewayPort())
	}

	// ProbeStatus must not disturb active gw1.
	st, err := ProbeStatus(ctx, ep)
	if err != nil || !st.Ready || !st.GatewayAttached || st.PID != 4242 {
		t.Fatalf("unexpected ProbeStatus while attached: %+v err=%v", st, err)
	}

	if err := gw1.WriteLine([]byte(`{"id":1,"method":"turn/start"}`)); err != nil {
		t.Fatalf("gw1 write: %v", err)
	}
	select {
	case got := <-inLines:
		if got != `{"id":1,"method":"turn/start"}` {
			t.Fatalf("input=%q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for engine input line 1")
	}

	// Write partial chunk followed by remainder + \n to verify line accumulation.
	if _, err := srv.Output().Write([]byte(`{"event":"delta",`)); err != nil {
		t.Fatalf("partial output write: %v", err)
	}
	if _, err := srv.Output().Write([]byte("\"text\":\"one\"}\n")); err != nil {
		t.Fatalf("final chunk write: %v", err)
	}
	env1, err := gw1.NextEnvelope()
	if err != nil {
		t.Fatalf("gw1 NextEnvelope: %v", err)
	}
	if env1.Seq != 1 || string(env1.Frame) != `{"event":"delta","text":"one"}` || gw1.LastSeq() != 1 {
		t.Fatalf("unexpected env1=%+v lastSeq=%d", env1, gw1.LastSeq())
	}

	// 3. Simulate Gateway #1 vanishing while active turn continues emitting!
	_ = gw1.Close()
	deadline := time.Now().Add(2 * time.Second)
	for srv.GatewayPort() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.GatewayPort() != 0 {
		t.Fatalf("expected GatewayPort cleared after gw1 close, got %d", srv.GatewayPort())
	}

	// Input() must still NOT have returned EOF.
	select {
	case err := <-inEOF:
		t.Fatalf("Engine Input() unexpectedly saw EOF on gateway disconnect (err=%v)", err)
	default:
	}

	// Engine emits two events while NO Gateway is attached; Output() must never block.
	if _, err := srv.Output().Write([]byte("{\"event\":\"delta\",\"text\":\"two\"}\n{\"event\":\"completed\"}\n")); err != nil {
		t.Fatalf("output write while detached: %v", err)
	}

	// 4. Gateway #2 connects with AfterSeq=1 and receives missed frames 2 and 3 in order.
	gw2, r2, err := Dial(ctx, ep, Hello{Token: ep.Token, GatewayID: "gw-2", GatewayPort: 52222, AfterSeq: 1})
	if err != nil {
		t.Fatalf("gw2 dial: %v", err)
	}
	defer gw2.Close()
	if r2.ReplayTruncated || r2.CurrentSeq != 3 || gw2.LastSeq() != 1 {
		t.Fatalf("unexpected gw2 ready=%+v lastSeq=%d", r2, gw2.LastSeq())
	}
	env2, err := gw2.NextEnvelope()
	if err != nil || env2.Seq != 2 || !strings.Contains(string(env2.Frame), `"two"`) {
		t.Fatalf("expected seq 2 replay, got %+v err=%v", env2, err)
	}
	env3, err := gw2.NextEnvelope()
	if err != nil || env3.Seq != 3 || !strings.Contains(string(env3.Frame), `"completed"`) || gw2.LastSeq() != 3 {
		t.Fatalf("expected seq 3 replay, got %+v err=%v lastSeq=%d", env3, err, gw2.LastSeq())
	}

	// 5. Gateway #3 preempts Gateway #2 cleanly without resetting Engine Input().
	gw3, r3, err := Dial(ctx, ep, Hello{Token: ep.Token, GatewayID: "gw-3", GatewayPort: 53333, AfterSeq: gw2.LastSeq()})
	if err != nil {
		t.Fatalf("gw3 dial: %v", err)
	}
	defer gw3.Close()
	if r3.ReplayTruncated || !r3.GatewayAttached || srv.GatewayPort() != 53333 {
		t.Fatalf("unexpected gw3 preemption state ready=%+v port=%d", r3, srv.GatewayPort())
	}
	if _, err := gw2.NextEnvelope(); err == nil {
		t.Fatal("expected preempted gw2 NextEnvelope to terminate")
	}

	if err := gw3.WriteLine([]byte(`{"id":2,"method":"decision/respond"}`)); err != nil {
		t.Fatalf("gw3 write: %v", err)
	}
	select {
	case got := <-inLines:
		if got != `{"id":2,"method":"decision/respond"}` {
			t.Fatalf("input2=%q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for gw3 input line 2")
	}

	// 6. RequestShutdown terminates Engine ctx and finally closes Input() cleanly (EOF).
	if err := RequestShutdown(context.Background(), ep); err != nil {
		t.Fatalf("RequestShutdown: %v", err)
	}
	select {
	case err := <-inEOF:
		if err != nil {
			t.Fatalf("expected clean nil scanner error at EOF, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Engine Input() EOF after RequestShutdown")
	}
}

func TestServerRingTruncationSignalsReplayTruncated(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv, ep := startTestServer(t, ctx, cancel, "tok", 3, 1024)

	for i := 1; i <= 5; i++ {
		line := fmt.Sprintf(`{"n":%d}`+"\n", i)
		if _, err := srv.Output().Write([]byte(line)); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}

	// Ring kept seq 3, 4, 5; requesting AfterSeq=1 missed seq 2.
	gw, ready, err := Dial(ctx, ep, Hello{Token: ep.Token, GatewayID: "gw-late", AfterSeq: 1})
	if err != nil {
		t.Fatalf("dial late: %v", err)
	}
	defer gw.Close()
	if !ready.ReplayTruncated || ready.CurrentSeq != 5 || ready.ReplayCursor != 2 || gw.LastSeq() != 2 {
		t.Fatalf("expected ReplayTruncated=true, CurrentSeq=5, ReplayCursor=2, LastSeq=2; got ready=%+v lastSeq=%d", ready, gw.LastSeq())
	}
	env, err := gw.NextEnvelope()
	if err != nil || env.Seq != 3 || string(env.Frame) != `{"n":3}` || gw.LastSeq() != 3 {
		t.Fatalf("expected oldest retained seq 3, got %+v lastSeq=%d err=%v", env, gw.LastSeq(), err)
	}
}

func TestServerStoppingReportsStoppingStatusAndRejectsAttach(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv, ep := startTestServer(t, ctx, cancel, "tok", 16, 4096)

	srv.MarkStopping()
	st, err := ProbeStatus(context.Background(), ep)
	if err != nil {
		t.Fatalf("ProbeStatus during stopping: %v", err)
	}
	if st.Ready || !st.Stopping || st.EngineID != ep.EngineID {
		t.Fatalf("expected Ready=false Stopping=true EngineID=%s, got %+v", ep.EngineID, st)
	}
	if _, _, dialErr := Dial(context.Background(), ep, Hello{Token: ep.Token, GatewayID: "gw-late"}); dialErr == nil || !strings.Contains(dialErr.Error(), "stopping") {
		t.Fatalf("expected stopping rejection on attach, got %v", dialErr)
	}
}

func TestServerAttachFreshAfterSeqZeroStartsAtCurrentSeq(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv, ep := startTestServer(t, ctx, cancel, "tok", 16, 4096)

	_, _ = srv.Output().Write([]byte("{\"n\":1}\n{\"n\":2}\n"))
	gw, ready, err := Dial(ctx, ep, Hello{Token: ep.Token, GatewayID: "gw-fresh", AfterSeq: 0})
	if err != nil {
		t.Fatalf("dial fresh: %v", err)
	}
	defer gw.Close()
	if ready.ReplayTruncated || ready.CurrentSeq != 2 || gw.LastSeq() != 2 {
		t.Fatalf("unexpected fresh attach ready=%+v lastSeq=%d", ready, gw.LastSeq())
	}
	_, _ = srv.Output().Write([]byte("{\"n\":3}\n"))
	env, err := gw.NextEnvelope()
	if err != nil || env.Seq != 3 {
		t.Fatalf("expected live seq 3 only, got %+v err=%v", env, err)
	}
}

func TestServerForwardsLargeResponseFramesAbove4MiB(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv, ep := startTestServer(t, ctx, cancel, "tok", defaultRingEntries, defaultRingBytes)

	gw, ready, err := Dial(ctx, ep, Hello{Token: ep.Token, GatewayID: "gw-large"})
	if err != nil || !ready.Ready {
		t.Fatalf("dial large: ready=%+v err=%v", ready, err)
	}
	defer gw.Close()

	largeText := strings.Repeat("x", 6*1024*1024)
	payload := `{"id":90,"result":{"text":"` + largeText + `"}}` + "\n"
	if _, err := srv.Output().Write([]byte(payload)); err != nil {
		t.Fatalf("write large payload: %v", err)
	}
	env, err := gw.NextEnvelope()
	if err != nil || env.Seq != 1 || len(env.Frame) < 6*1024*1024 {
		t.Fatalf("expected >6MiB frame preserved, got len=%d seq=%d err=%v", len(env.Frame), env.Seq, err)
	}
}
