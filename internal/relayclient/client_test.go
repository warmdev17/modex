package relayclient

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/cloud"
	"github.com/warmdev/modex/internal/relayproto"
)

func TestConfigValidationAndPermissions(t *testing.T) {
	if err := ValidateLoopbackTarget("192.168.1.10:22"); err == nil {
		t.Fatal("expected non-loopback target to be rejected")
	}
	if err := ValidateLoopbackTarget("127.0.0.1:22"); err != nil {
		t.Fatalf("expected 127.0.0.1:22 to be accepted: %v", err)
	}
	if err := ValidateLoopbackTarget("[::1]:22"); err != nil {
		t.Fatalf("expected [::1]:22 to be accepted: %v", err)
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "relay.json")
	content := []byte(`{"control_url":"https://modex.example","host_id":"h1","host_token":"tok"}`)
	if err := os.WriteFile(cfgPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(cfgPath, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(cfgPath); err == nil {
			t.Fatal("expected 0644 relay config to be rejected")
		}
		if err := os.Chmod(cfgPath, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("expected 0600 relay config to load: %v", err)
	}
	if cfg.TargetAddr != "127.0.0.1:22" {
		t.Fatalf("expected default target 127.0.0.1:22, got %q", cfg.TargetAddr)
	}
}

func TestProbePOPsSelectsFastest(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(60 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slow.Close()
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer fast.Close()

	client, err := New(Config{
		ControlURL: fast.URL,
		HostID:     "h1",
		HostToken:  "tok",
	})
	if err != nil {
		t.Fatal(err)
	}
	pops := []relayproto.RelayPOP{
		{ID: "slow-pop", WSURL: strings.Replace(slow.URL, "http://", "ws://", 1), PingURL: slow.URL, Healthy: true},
		{ID: "fast-pop", WSURL: strings.Replace(fast.URL, "http://", "ws://", 1), PingURL: fast.URL, Healthy: true},
	}
	rtts := client.ProbePOPs(context.Background(), pops)
	best, ok := relayproto.SelectBestPOP(rtts, nil, "", pops)
	if !ok || best.ID != "fast-pop" {
		t.Fatalf("expected fast-pop, got %+v rtts=%v", best, rtts)
	}
}

func TestEndToEndRelayToLocalTCPTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	// Simulated local sshd echo listener on 127.0.0.1:0.
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer targetLn.Close()
	go func() {
		for {
			c, err := targetLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Cloud server with self-signed TLS + pinned cert.
	stateDir := t.TempDir()
	store, err := cloud.OpenStore(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureOwner("bradar"); err != nil {
		t.Fatal(err)
	}
	host, err := store.RegisterHost("bradar", "home-1", "Home", relayproto.HostKindRelay)
	if err != nil {
		t.Fatal(err)
	}
	hostTok, _, err := store.CreateToken(relayproto.ScopeHost, "bradar", host.ID, "home")
	if err != nil {
		t.Fatal(err)
	}
	clientTok, _, err := store.CreateToken(relayproto.ScopeClient, "bradar", "", "phone")
	if err != nil {
		t.Fatal(err)
	}

	srv := cloud.NewServer(store, cloud.Config{
		Mode:   "all",
		POPID:  "pop-1",
		Region: "vn",
	})
	ts := httptest.NewServer(srv.Handler())
	defer func() {
		srv.Close()
		ts.CloseClientConnections()
		ts.Close()
	}()

	client, err := New(Config{
		ControlURL:    ts.URL,
		HostID:        host.ID,
		HostToken:     hostTok,
		HostName:      "Home",
		TargetAddr:    targetLn.Addr().String(),
		NoSyncSSHKeys: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	// Wait until host comes online, then connect as Android WSS client.
	wsURL := strings.Replace(ts.URL, "http://", "ws://", 1) + "/v1/client/ws?host_id=" + host.ID
	var phoneConn *websocket.Conn
	deadline := time.Now().Add(8 * time.Second)
	for {
		c, _, dialErr := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + clientTok}},
		})
		if dialErr == nil {
			phoneConn = c
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("client could not connect through relay: %v", dialErr)
		}
		time.Sleep(25 * time.Millisecond)
	}
	defer phoneConn.CloseNow()

	msg := []byte("SSH-2.0-JSch-Modex-Relay-Test\r\n")
	if err := phoneConn.Write(ctx, websocket.MessageBinary, msg); err != nil {
		t.Fatalf("write: %v", err)
	}
	mt, got, err := phoneConn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if mt != websocket.MessageBinary || !bytes.Equal(got, msg) {
		t.Fatalf("echo mismatch: type=%v got=%q want=%q", mt, string(got), string(msg))
	}
}

func TestRelayReconnectsOnPingTimeout(t *testing.T) {
	var connections atomic.Int32
	secondConnected := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	serverCtx, cancelServer := context.WithCancel(context.Background())

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/relays", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/v1/host/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		n := connections.Add(1)
		// Consume initial HostUpdate so handshake completes cleanly.
		if _, _, err := conn.Read(serverCtx); err != nil {
			return
		}
		if n == 1 {
			// Freeze without reading: coder/websocket stops processing control Pings.
			select {
			case <-serverCtx.Done():
			case <-r.Context().Done():
			case <-releaseFirst:
			}
			return
		}
		select {
		case secondConnected <- struct{}{}:
		default:
		}
		for {
			if _, _, err := conn.Read(serverCtx); err != nil {
				return
			}
		}
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	defer ts.CloseClientConnections()
	defer cancelServer()
	defer close(releaseFirst)

	client, err := New(Config{
		ControlURL:    ts.URL,
		HostID:        "h-ping",
		HostToken:     "tok",
		HostName:      "Home",
		NoSyncSSHKeys: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	client.pingInterval = 35 * time.Millisecond
	client.pingTimeout = 60 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	select {
	case <-secondConnected:
	case <-time.After(8 * time.Second):
		t.Fatalf("expected reconnect after ping timeout, connections=%d", connections.Load())
	}
}

func TestRelayReconnectsOnLocalIPDisappeared(t *testing.T) {
	var connections atomic.Int32
	firstReady := make(chan struct{}, 1)
	secondConnected := make(chan struct{}, 1)
	serverCtx, cancelServer := context.WithCancel(context.Background())

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/relays", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/v1/host/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		n := connections.Add(1)
		if _, _, err := conn.Read(serverCtx); err != nil {
			return
		}
		if n == 1 {
			select {
			case firstReady <- struct{}{}:
			default:
			}
		} else {
			select {
			case secondConnected <- struct{}{}:
			default:
			}
		}
		for {
			if _, _, err := conn.Read(serverCtx); err != nil {
				return
			}
		}
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	defer ts.CloseClientConnections()
	defer cancelServer()

	client, err := New(Config{
		ControlURL:    ts.URL,
		HostID:        "h-ip",
		HostToken:     "tok",
		HostName:      "Home",
		NoSyncSSHKeys: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var ipAlive atomic.Bool
	ipAlive.Store(true)
	client.ipCheckInterval = 25 * time.Millisecond
	client.pingInterval = 10 * time.Second
	client.hasLocalIP = func(addr netip.Addr) bool {
		if !ipAlive.Load() && connections.Load() == 1 {
			ipAlive.Store(true) // new Wi-Fi interface comes up immediately for dial #2
			return false
		}
		return true
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	select {
	case <-firstReady:
	case <-time.After(8 * time.Second):
		t.Fatal("first connection did not establish")
	}
	ipAlive.Store(false)

	select {
	case <-secondConnected:
	case <-time.After(8 * time.Second):
		t.Fatalf("expected fast reconnect when local IP vanished, connections=%d", connections.Load())
	}
}

func TestRelayPingLoopToleratesTransientMissBeforeAborting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var attempts atomic.Int32
	aborted := make(chan struct{}, 1)
	go runHostPingLoop(ctx, func() {
		select {
		case aborted <- struct{}{}:
		default:
		}
		cancel()
	}, func(context.Context) error {
		n := attempts.Add(1)
		switch n {
		case 1:
			return context.DeadlineExceeded // single transient miss must NOT abort
		case 2:
			return nil // recovery resets consecutive miss counter
		case 3:
			return context.DeadlineExceeded // 1st miss after recovery
		default:
			return context.DeadlineExceeded // 2nd consecutive miss -> abort
		}
	}, 10*time.Millisecond, 50*time.Millisecond, 2)

	select {
	case <-aborted:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected abort after 2 consecutive misses, attempts=%d", attempts.Load())
	}
	if got := attempts.Load(); got < 4 {
		t.Fatalf("expected at least 4 ping attempts (miss, ok, miss, miss), got %d", got)
	}
}

func TestRelayEndpointValidationAndAuthKeySequence(t *testing.T) {
	if _, err := validateRelayEndpointURL("ws://evil.example/v1/host/ws", true); err == nil {
		t.Fatal("expected non-TLS ws:// non-loopback URL to be rejected")
	}
	if _, err := validateRelayEndpointURL("ws://127.0.0.1:24700/v1/host/ws", true); err != nil {
		t.Fatalf("expected loopback ws:// URL to be allowed: %v", err)
	}
	if _, err := validateRelayEndpointURL("wss://user:pass@relay.example/v1/host/ws", true); err == nil {
		t.Fatal("expected URL with userinfo to be rejected")
	}
	if _, err := validateRelayEndpointURL("http://relay.example/v1/ping", false); err == nil {
		t.Fatal("expected non-TLS http:// non-loopback ping URL to be rejected")
	}
	if err := validateOptionalTLSPin("deadbeef"); err == nil {
		t.Fatal("expected malformed TLS pin to be rejected")
	}
	if err := validateOptionalTLSPin("SHA256:" + strings.Repeat("A", 43)); err != nil {
		t.Fatalf("expected valid TLS pin format to pass: %v", err)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	c, err := New(Config{ControlURL: "https://relay.example", HostID: "h1", HostToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate initial fetch capturing seq=0, then a newer FrameAuthorizedKeys push arriving (seq=1).
	seqBeforeFetch := c.authKeysSeq.Load()
	c.syncAuthorizedKeysPush(nil)
	if applied := c.syncAuthorizedKeysIfSeq(seqBeforeFetch, []relayproto.SSHKeySummary{{ID: "k1"}}); applied {
		t.Fatal("expected stale authorized-keys fetch result to be skipped after newer push")
	}
}
