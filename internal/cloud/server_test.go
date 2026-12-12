package cloud

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/relayproto"
)

func setupTestCloud(t *testing.T) (*Store, *Server, *httptest.Server, string, string, string) {
	t.Helper()
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := store.EnsureOwner("bradar", relayproto.PlanPlus); err != nil {
		t.Fatalf("ensure owner: %v", err)
	}
	host, err := store.RegisterHost("bradar", "host-1", "Home PC", relayproto.HostKindRelay)
	if err != nil {
		t.Fatalf("register host: %v", err)
	}
	hostTok, _, err := store.CreateToken(relayproto.ScopeHost, "bradar", host.ID, "home")
	if err != nil {
		t.Fatalf("host token: %v", err)
	}
	clientTok, _, err := store.CreateToken(relayproto.ScopeClient, "bradar", "", "phone")
	if err != nil {
		t.Fatalf("client token: %v", err)
	}
	srv := NewServer(store, Config{
		Mode:          "all",
		POPID:         "pop-test",
		Region:        "vn-test",
		PublicWSURL:   "wss://test.local",
		PublicPingURL: "https://test.local/v1/ping",
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})
	return store, srv, ts, host.ID, hostTok, clientTok
}

func TestCloudAuthAndZeroTrustEndpoints(t *testing.T) {
	store, _, ts, hostID, hostTok, clientTok := setupTestCloud(t)
	if err := store.EnsureOwner("basic-user", relayproto.PlanBasic); err != nil {
		t.Fatal(err)
	}
	basicTok, _, err := store.CreateToken(relayproto.ScopeClient, "basic-user", "", "basic-phone")
	if err != nil {
		t.Fatal(err)
	}

	// Unauthenticated ping succeeds.
	resp, err := http.Get(ts.URL + "/v1/ping")
	if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("X-Modex-POP") != "pop-test" {
		t.Fatalf("ping failed: err=%v status=%v pop=%q", err, resp.StatusCode, resp.Header.Get("X-Modex-POP"))
	}
	resp.Body.Close()

	// Unauthenticated relays fails.
	resp, err = http.Get(ts.URL + "/v1/relays")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /v1/relays without auth, got %v %v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// Host token cannot access client /v1/hosts endpoint.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/hosts", nil)
	req.Header.Set("Authorization", "Bearer "+hostTok)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for host token on /v1/hosts, got %v %v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// Cross-owner client cannot connect to bradar's host.
	wsURL := strings.Replace(ts.URL, "http://", "ws://", 1) + "/v1/client/ws?host_id=" + hostID
	_, resp, err = websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + basicTok}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 cross-owner connect, got err=%v resp=%v", err, resp)
	}

	// Retired managed-cloud provisioning endpoint returns 404 for both Basic and Plus.
	for _, tok := range []string{basicTok, clientTok} {
		req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/cloud-hosts", strings.NewReader(`{"name":"cloud-1"}`))
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err = http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 on retired /v1/cloud-hosts, got err=%v status=%v", err, resp)
		}
		resp.Body.Close()
	}

	// Legacy persisted "pro" owners in state.json read back cleanly as Plus without managed cloud hosts.
	legacyDir := t.TempDir()
	legacyJSON := `{"owners":{"legacy-pro":{"id":"legacy-pro","email":"pro@example.com","plan":"pro","created_at":"2026-12-01T00:00:00Z"}},"tokens":[],"hosts":{},"ssh_keys":[],"web_sessions":[],"push_devices":[]}`
	if err := os.WriteFile(filepath.Join(legacyDir, "state.json"), []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyStore, err := OpenStore(legacyDir)
	if err != nil {
		t.Fatalf("open legacy store: %v", err)
	}
	prof, ok := legacyStore.AccountProfile("legacy-pro")
	if !ok || prof.Plan != relayproto.PlanPlus || prof.Subscription.Tier != relayproto.PlanPlus || prof.Subscription.MaxConcurrentAgents != 5 || !prof.Subscription.MultiAgentOrchestration || prof.Subscription.ManagedCloudHosts {
		t.Fatalf("expected legacy pro owner to normalize to Plus without managed cloud hosts, got ok=%v prof=%+v", ok, prof)
	}
}

func TestCloudBidirectionalRelayStream(t *testing.T) {
	_, _, ts, hostID, hostTok, clientTok := setupTestCloud(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	wsBase := strings.Replace(ts.URL, "http://", "ws://", 1)
	hostConn, _, err := websocket.Dial(ctx, wsBase+"/v1/host/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + hostTok}},
	})
	if err != nil {
		t.Fatalf("host ws dial: %v", err)
	}
	defer hostConn.Close(websocket.StatusNormalClosure, "test done")

	// Host publishes its POP RTTs.
	updRaw, _ := json.Marshal(relayproto.HostUpdate{
		POPRTTs:      map[string]int{"pop-test": 12},
		Capabilities: []string{"ssh_tcp", "sftp"},
	})
	encUpd, _ := relayproto.Encode(relayproto.Frame{Type: relayproto.FrameHostUpdate, Payload: updRaw})
	if err := hostConn.Write(ctx, websocket.MessageBinary, encUpd); err != nil {
		t.Fatalf("host update write: %v", err)
	}

	// Host echoes any opened stream payload with "ECHO:" prefix.
	hostDone := make(chan struct{})
	go func() {
		defer close(hostDone)
		for {
			_, raw, err := hostConn.Read(ctx)
			if err != nil {
				return
			}
			f, err := relayproto.Decode(raw)
			if err != nil {
				return
			}
			switch f.Type {
			case relayproto.FrameOpen:
				okBytes, _ := relayproto.Encode(relayproto.Frame{Type: relayproto.FrameOpenOK, StreamID: f.StreamID})
				_ = hostConn.Write(ctx, websocket.MessageBinary, okBytes)
			case relayproto.FrameData:
				reply, _ := relayproto.Encode(relayproto.Frame{
					Type:     relayproto.FrameData,
					StreamID: f.StreamID,
					Payload:  append([]byte("ECHO:"), f.Payload...),
				})
				_ = hostConn.Write(ctx, websocket.MessageBinary, reply)
			case relayproto.FrameClose:
				return
			}
		}
	}()

	// Wait briefly until host shows online in /v1/hosts.
	deadline := time.Now().Add(2 * time.Second)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/hosts", nil)
		req.Header.Set("Authorization", "Bearer "+clientTok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("hosts request: %v", err)
		}
		var list relayproto.HostsResponse
		_ = json.NewDecoder(resp.Body).Decode(&list)
		resp.Body.Close()
		if len(list.Hosts) == 1 && list.Hosts[0].Online && list.Hosts[0].POPRTTs["pop-test"] == 12 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host never became online with RTTs: %+v", list)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Client opens relayed stream and exchanges encrypted-like bytes.
	clientConn, _, err := websocket.Dial(ctx, wsBase+"/v1/client/ws?host_id="+hostID, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + clientTok}},
	})
	if err != nil {
		t.Fatalf("client ws dial: %v", err)
	}
	payload := []byte("SSH-2.0-ModexTest\r\n")
	if err := clientConn.Write(ctx, websocket.MessageBinary, payload); err != nil {
		t.Fatalf("client write: %v", err)
	}
	msgType, got, err := clientConn.Read(ctx)
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if msgType != websocket.MessageBinary || !bytes.Equal(got, append([]byte("ECHO:"), payload...)) {
		t.Fatalf("unexpected relay echo: type=%v got=%q", msgType, string(got))
	}
	_ = clientConn.Close(websocket.StatusNormalClosure, "done")
	<-hostDone
}

func TestCloudClientPingClosesDeadSocket(t *testing.T) {
	_, srv, ts, hostID, hostTok, clientTok := setupTestCloud(t)
	srv.clientPingInterval = 40 * time.Millisecond
	srv.clientPingTimeout = 80 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wsBase := strings.Replace(ts.URL, "http://", "ws://", 1)
	hostConn, _, err := websocket.Dial(ctx, wsBase+"/v1/host/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + hostTok}},
	})
	if err != nil {
		t.Fatalf("host ws dial: %v", err)
	}
	defer hostConn.Close(websocket.StatusNormalClosure, "test done")

	closedStream := make(chan uint32, 1)
	go func() {
		for {
			_, raw, err := hostConn.Read(ctx)
			if err != nil {
				return
			}
			f, err := relayproto.Decode(raw)
			if err != nil {
				return
			}
			switch f.Type {
			case relayproto.FrameOpen:
				okBytes, _ := relayproto.Encode(relayproto.Frame{Type: relayproto.FrameOpenOK, StreamID: f.StreamID})
				_ = hostConn.Write(ctx, websocket.MessageBinary, okBytes)
			case relayproto.FrameClose:
				closedStream <- f.StreamID
				return
			}
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/hosts", nil)
		req.Header.Set("Authorization", "Bearer "+clientTok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("hosts request: %v", err)
		}
		var list relayproto.HostsResponse
		_ = json.NewDecoder(resp.Body).Decode(&list)
		resp.Body.Close()
		if len(list.Hosts) == 1 && list.Hosts[0].Online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host never became online: %+v", list)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Dial client and intentionally never call clientConn.Read so WebSocket Pings go unanswered.
	clientConn, _, err := websocket.Dial(ctx, wsBase+"/v1/client/ws?host_id="+hostID, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + clientTok}},
	})
	if err != nil {
		t.Fatalf("client ws dial: %v", err)
	}
	defer clientConn.CloseNow()

	select {
	case streamID := <-closedStream:
		if streamID == 0 {
			t.Fatal("expected nonzero stream ID in FrameClose")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("host never received FrameClose after client stopped answering WebSocket pings")
	}
}

func TestRunClientPingLoop(t *testing.T) {
	t.Run("tolerates transient miss and resets consecutive counter on success", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		// Pattern: fail, succeed, fail, succeed, fail, fail -> should cancel only on attempt #6.
		outcomes := []error{
			errors.New("timeout 1"),
			nil,
			errors.New("timeout 2"),
			nil,
			errors.New("timeout 3"),
			errors.New("timeout 4"),
		}
		var calls atomic.Int32
		done := make(chan struct{})
		go func() {
			defer close(done)
			runClientPingLoop(ctx, cancel, func(pctx context.Context) error {
				if _, ok := pctx.Deadline(); !ok {
					t.Error("expected per-ping deadline on child context")
				}
				idx := int(calls.Add(1)) - 1
				if idx < len(outcomes) {
					return outcomes[idx]
				}
				return errors.New("dead")
			}, 15*time.Millisecond, 50*time.Millisecond, 2)
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatal("runClientPingLoop did not exit after reaching maxMisses")
		}
		if ctx.Err() == nil {
			t.Fatal("expected ctx to be canceled after consecutive misses")
		}
		if got := calls.Load(); got != 6 {
			t.Fatalf("ping calls = %d, want 6 (transient single misses must reset counter)", got)
		}
	})

	t.Run("exits cleanly on parent cancellation and invalid intervals", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		// Invalid interval/timeout must return immediately without panicking.
		runClientPingLoop(ctx, cancel, func(context.Context) error { return nil }, 0, 10*time.Millisecond, 2)
		runClientPingLoop(ctx, cancel, func(context.Context) error { return nil }, 10*time.Millisecond, 0, 2)

		done := make(chan struct{})
		go func() {
			defer close(done)
			runClientPingLoop(ctx, cancel, func(pctx context.Context) error {
				<-pctx.Done()
				return pctx.Err()
			}, 20*time.Millisecond, time.Second, 2)
		}()
		time.Sleep(35 * time.Millisecond)
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("runClientPingLoop leaked goroutine after parent ctx cancel")
		}
	})
}

func TestLoadOrCreateSelfSignedCert(t *testing.T) {
	dir := t.TempDir()
	cert1, pin1, err := LoadOrCreateSelfSignedCert(dir, "127.0.0.1")
	if err != nil {
		t.Fatalf("create self-signed: %v", err)
	}
	if !relayproto.ValidTLSPin(pin1) || len(cert1.Certificate) == 0 {
		t.Fatalf("invalid pin %q", pin1)
	}
	// Second call reuses the exact same cert and pin.
	_, pin2, err := LoadOrCreateSelfSignedCert(dir, "127.0.0.1")
	if err != nil || pin2 != pin1 {
		t.Fatalf("expected stable pin %q, got %q err=%v", pin1, pin2, err)
	}

	// Pin verifies over a real TLS handshake.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert1}}
	srv.StartTLS()
	defer srv.Close()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify:    true,
				VerifyPeerCertificate: relayproto.VerifyPinnedCert(pin1),
			},
		},
	}
	resp, err := client.Get(srv.URL)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("pinned TLS request failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()
}
