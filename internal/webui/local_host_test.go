package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal(msg)
}

func TestLocalHostNotStartedWhenAlreadyRunning(t *testing.T) {
	var starts atomic.Int32
	srv, err := NewServer(context.Background(), Config{
		ListenAddr:         "127.0.0.1:0",
		StateDir:           t.TempDir(),
		ConfigDir:          t.TempDir(),
		Workspace:          t.TempDir(),
		AutoStartLocalHost: true,
		LocalHostStarter: func(context.Context, string, string) error {
			starts.Add(1)
			return nil
		},
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return newFakeHubConn("inst-live"), supervisor.Endpoint{Instance: "inst-live"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	waitForCondition(t, 3*time.Second, func() bool {
		return srv.infoSnapshot()["hub_connected"] == true
	}, "expected hub to connect cleanly")
	time.Sleep(100 * time.Millisecond)
	if starts.Load() != 0 {
		t.Fatalf("expected LocalHostStarter not called when host is already live, got %d", starts.Load())
	}
}

func TestLocalHostAutoStartsOnceAndConnects(t *testing.T) {
	var (
		starts atomic.Int32
		up     atomic.Bool
	)
	startedCh := make(chan struct{}, 2)
	srv, err := NewServer(context.Background(), Config{
		ListenAddr:         "127.0.0.1:0",
		StateDir:           t.TempDir(),
		ConfigDir:          t.TempDir(),
		Workspace:          t.TempDir(),
		AutoStartLocalHost: true,
		LocalHostStarter: func(context.Context, string, string) error {
			starts.Add(1)
			time.Sleep(60 * time.Millisecond)
			up.Store(true)
			startedCh <- struct{}{}
			return nil
		},
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			if !up.Load() {
				return nil, supervisor.Endpoint{}, errors.New("host offline")
			}
			return newFakeHubConn("inst-booted"), supervisor.Endpoint{Instance: "inst-booted"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	info := srv.Startup()
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wsCancel()
	ws, _, err := websocket.Dial(wsCtx, info.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	if err := ws.Write(wsCtx, websocket.MessageText, mustMarshalJSON(map[string]any{"type": "auth", "token": info.Token})); err != nil {
		t.Fatal(err)
	}

	waitForCondition(t, 4*time.Second, func() bool {
		return srv.infoSnapshot()["hub_connected"] == true
	}, "expected hub to connect after auto-starting local host")

	if got := starts.Load(); got != 1 {
		t.Fatalf("expected exactly 1 auto-start call, got %d", got)
	}
	st := srv.localHostStatusSnapshot()
	if !st.Available || st.Starting || !st.AutoAttempted || st.LastError != "" {
		t.Fatalf("unexpected local host status after connect: %+v", st)
	}
}

func TestLocalHostFailureDoesNotLoopAndManualStartIsSingleFlight(t *testing.T) {
	var starts atomic.Int32
	blockCh := make(chan struct{})
	srv, err := NewServer(context.Background(), Config{
		ListenAddr:         "127.0.0.1:0",
		StateDir:           t.TempDir(),
		ConfigDir:          t.TempDir(),
		Workspace:          t.TempDir(),
		AutoStartLocalHost: true,
		LocalHostStarter: func(context.Context, string, string) error {
			n := starts.Add(1)
			if n == 1 {
				return errors.New("boom\x1b[31m\nsecret")
			}
			<-blockCh
			return nil
		},
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return nil, supervisor.Endpoint{}, errors.New("offline")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	defer func() {
		close(blockCh)
		srv.Close()
	}()

	waitForCondition(t, 3*time.Second, func() bool {
		st := srv.localHostStatusSnapshot()
		return st.AutoAttempted && !st.Starting && st.LastError != ""
	}, "expected auto-start failure to settle")
	time.Sleep(800 * time.Millisecond)
	if got := starts.Load(); got != 1 {
		t.Fatalf("expected failed auto-start not to retry in loop, got %d calls", got)
	}

	info := srv.Startup()
	// Unauthenticated requests are rejected.
	resp, err := http.Post(info.URL+"/api/local-host/start", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Concurrent authenticated manual starts deduplicate via single-flight.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodPost, info.URL+"/api/local-host/start", nil)
			req.Header.Set("Authorization", "Bearer "+info.Token)
			r, rerr := http.DefaultClient.Do(req)
			if rerr != nil {
				t.Errorf("manual start request failed: %v", rerr)
				return
			}
			defer r.Body.Close()
			if r.StatusCode != http.StatusOK {
				t.Errorf("expected 200 on manual start, got %d", r.StatusCode)
			}
		}()
	}
	wg.Wait()
	waitForCondition(t, 2*time.Second, func() bool {
		return starts.Load() >= 2
	}, "expected manual start to invoke starter")
	time.Sleep(80 * time.Millisecond)
	if got := starts.Load(); got != 2 {
		t.Fatalf("expected single-flight manual starts to invoke starter once (total 2), got %d", got)
	}

	// Status endpoint returns sanitized status JSON.
	req, _ := http.NewRequest(http.MethodGet, info.URL+"/api/local-host/status", nil)
	req.Header.Set("Authorization", "Bearer "+info.Token)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var st LocalHostStatus
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if !st.Available || !st.Starting {
		t.Fatalf("expected available & starting in status response, got %+v", st)
	}
}

func TestLocalHostSkipsWhenRemoteActiveAndSafeWorkspaceFallback(t *testing.T) {
	var starts atomic.Int32
	srv, err := NewServer(context.Background(), Config{
		ListenAddr:         "127.0.0.1:0",
		StateDir:           t.TempDir(),
		ConfigDir:          t.TempDir(),
		Workspace:          t.TempDir(),
		AutoStartLocalHost: true,
		LocalHostStarter: func(context.Context, string, string) error {
			starts.Add(1)
			return nil
		},
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return nil, supervisor.Endpoint{}, errors.New("offline")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Pre-set active host to a remote profile before starting Serve().
	srv.hubMu.Lock()
	srv.activeHostID = "remote-vps"
	srv.activeHostName = "VPS"
	srv.activeTransport = "relay"
	srv.hubMu.Unlock()
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	time.Sleep(150 * time.Millisecond)
	if starts.Load() != 0 {
		t.Fatalf("expected auto-start skipped on remote host, got %d", starts.Load())
	}

	info := srv.Startup()
	req, _ := http.NewRequest(http.MethodPost, info.URL+"/api/local-host/start", nil)
	req.Header.Set("Authorization", "Bearer "+info.Token)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	if r.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 when active host is remote, got %d", r.StatusCode)
	}

	// Ensure safe workspace rejects filesystem root.
	rootPath := string(os.PathSeparator)
	gotWS := resolveSafeLocalHostWorkspace(rootPath)
	if filepath.Dir(gotWS) == gotWS {
		t.Fatalf("expected safe workspace fallback away from root %q, got %q", rootPath, gotWS)
	}
	_ = remotehub.LocalProfileID
}
