package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	dialReady := make(chan struct{})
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
		Dialer: func(ctx context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			select {
			case <-dialReady:
			case <-ctx.Done():
				return nil, supervisor.Endpoint{}, ctx.Err()
			}
			return nil, supervisor.Endpoint{}, errors.New("offline")
		},
		RemoteDialer: func(context.Context, remotehub.HostProfile, string, supervisor.HubDialOptions) (HubConn, error) {
			return nil, errors.New("remote offline")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Pre-set active host to a remote profile and bump hostGen before releasing the initial dial
	// so runHubLoop treats any in-flight local dial attempt as stale and skips local auto-start.
	srv.hubMu.Lock()
	srv.activeHostID = "remote-vps"
	srv.activeHostName = "VPS"
	srv.activeTransport = "relay"
	srv.hostGen++
	srv.hubMu.Unlock()
	close(dialReady)
	srv.wakeHubLoop()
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

func TestLocalHostEnrichedStatusStopRestartAndLogs(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.Chmod(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Write a private endpoint.json with PID & secret token (token must never leak).
	epRaw := []byte(`{"address":"127.0.0.1:45555","token":"super-secret-ep-token","instance":"inst-xyz","workspace":"/tmp/ws","pid":4242}`)
	if err := os.WriteFile(filepath.Join(stateDir, "endpoint.json"), epRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	// Write local-host.log containing ANSI codes and secrets.
	logPath := filepath.Join(stateDir, "local-host.log")
	logData := "\x1b[32mboot ok\x1b[0m\nAuthorization: Bearer secret123.abc\ntoken=my-secret-value\nready\n"
	if err := os.WriteFile(logPath, []byte(logData), 0o600); err != nil {
		t.Fatal(err)
	}

	var starts, stops atomic.Int32
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		ConfigDir:  t.TempDir(),
		Workspace:  t.TempDir(),
		LocalHostStarter: func(context.Context, string, string) error {
			starts.Add(1)
			return nil
		},
		LocalHostStopper: func(_ context.Context, dir string) error {
			stops.Add(1)
			_ = os.Remove(filepath.Join(dir, "endpoint.json"))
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
	defer srv.Close()

	info := srv.Startup()
	authedReq := func(method, path string) *http.Response {
		t.Helper()
		req, rerr := http.NewRequest(method, info.URL+path, nil)
		if rerr != nil {
			t.Fatal(rerr)
		}
		req.Header.Set("Authorization", "Bearer "+info.Token)
		resp, cerr := http.DefaultClient.Do(req)
		if cerr != nil {
			t.Fatal(cerr)
		}
		return resp
	}

	// 1. Enriched status returns PID/instance/workspace and NEVER leaks token.
	resp := authedReq(http.MethodGet, "/api/local-host/status")
	var rawStatus bytes.Buffer
	_, _ = rawStatus.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on status, got %d", resp.StatusCode)
	}
	if strings.Contains(rawStatus.String(), "super-secret-ep-token") {
		t.Fatalf("status endpoint leaked supervisor token: %s", rawStatus.String())
	}
	var st LocalHostStatus
	if err := json.Unmarshal(rawStatus.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Running || st.PID != 4242 || st.Instance != "inst-xyz" || st.Workspace != "/tmp/ws" {
		t.Fatalf("unexpected enriched local host status: %+v", st)
	}

	// 2. Logs endpoint reads local-host.log, strips ANSI, and redacts secrets.
	resp = authedReq(http.MethodGet, "/api/local-host/logs?lines=20")
	var logsResp struct {
		Lines  []string `json:"lines"`
		Source string   `json:"source"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&logsResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || logsResp.Source != "local-host.log" {
		t.Fatalf("unexpected logs response: code=%d %+v", resp.StatusCode, logsResp)
	}
	joined := strings.Join(logsResp.Lines, "\n")
	if strings.Contains(joined, "secret123") || strings.Contains(joined, "my-secret-value") || strings.Contains(joined, "\x1b") {
		t.Fatalf("logs endpoint failed sanitization/redaction: %q", joined)
	}
	if !strings.Contains(joined, "boot ok") || !strings.Contains(joined, "[REDACTED]") {
		t.Fatalf("expected redacted lines in logs, got %q", joined)
	}

	// 3. Symlinked local-host.log is rejected safely.
	secretTarget := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(secretTarget, []byte("do not read"), 0o600)
	_ = os.Remove(logPath)
	if err := os.Symlink(secretTarget, logPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readTailLinesFromFileWithErr(logPath, 20); err == nil {
		t.Fatal("expected symlink log file rejection")
	}

	// 4. Restart stops running host then triggers starter.
	resp = authedReq(http.MethodPost, "/api/local-host/restart")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on restart, got %d", resp.StatusCode)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		return stops.Load() == 1 && starts.Load() == 1
	}, "expected restart to stop then start local host")

	// 5. Stop succeeds and rejects remote host with 409.
	if err := os.WriteFile(filepath.Join(stateDir, "endpoint.json"), epRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	resp = authedReq(http.MethodPost, "/api/local-host/stop")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || stops.Load() != 2 {
		t.Fatalf("expected stop to invoke stopper (code=%d stops=%d)", resp.StatusCode, stops.Load())
	}

	srv.hubMu.Lock()
	srv.activeHostID = "remote-vps"
	srv.hubMu.Unlock()
	for _, ep := range []string{"/api/local-host/stop", "/api/local-host/restart"} {
		resp = authedReq(http.MethodPost, ep)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 for %s when remote active, got %d", ep, resp.StatusCode)
		}
	}
}

func readTailLinesFromFileWithErr(path string, maxLines int) ([]string, string, error) {
	lines, err := readTailLinesFromFile(path, maxLines)
	return lines, "local-host.log", err
}

func TestLocalHostManualStopPreventsImmediateAutoRestart(t *testing.T) {
	var starts, stops atomic.Int32
	var live atomic.Bool
	live.Store(true)
	srv, err := NewServer(context.Background(), Config{
		ListenAddr:         "127.0.0.1:0",
		StateDir:           t.TempDir(),
		ConfigDir:          t.TempDir(),
		Workspace:          t.TempDir(),
		AutoStartLocalHost: true,
		LocalHostStarter: func(context.Context, string, string) error {
			starts.Add(1)
			live.Store(true)
			return nil
		},
		LocalHostStopper: func(context.Context, string) error {
			stops.Add(1)
			live.Store(false)
			return nil
		},
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			if !live.Load() {
				return nil, supervisor.Endpoint{}, errors.New("offline")
			}
			return newFakeHubConn("inst-running"), supervisor.Endpoint{Instance: "inst-running"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	waitForCondition(t, 3*time.Second, func() bool {
		return srv.infoSnapshot()["hub_connected"] == true
	}, "expected hub connected before manual stop")

	info := srv.Startup()
	req, _ := http.NewRequest(http.MethodPost, info.URL+"/api/local-host/stop", nil)
	req.Header.Set("Authorization", "Bearer "+info.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || stops.Load() != 1 {
		t.Fatalf("expected manual stop 200 and 1 stop call, got code=%d stops=%d", resp.StatusCode, stops.Load())
	}

	// Wake runHubLoop and verify manual stop suppressed automatic restart.
	srv.wakeHubLoop()
	time.Sleep(600 * time.Millisecond)
	if got := starts.Load(); got != 0 {
		t.Fatalf("expected manual stop to suppress auto-restart, got %d starter calls", got)
	}
}
