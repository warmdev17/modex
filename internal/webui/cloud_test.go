package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/cloud"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

func apiReq(t *testing.T, srv *Server, method, path string, body any, authed bool) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	info := srv.Startup()
	req, err := http.NewRequest(method, info.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authed {
		req.Header.Set("Authorization", "Bearer "+info.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func TestWebUICloudEndpointsEndToEnd(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	if err := os.MkdirAll(filepath.Join(fakeHome, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}

	cStore, err := cloud.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := cStore.RegisterAccount("webui@example.com", "password1234", "WebUI User")
	if err != nil {
		t.Fatal(err)
	}
	approverTok, _, err := cStore.CreateToken(relayproto.ScopeClient, owner.ID, "", "approver")
	if err != nil {
		t.Fatal(err)
	}
	hostPin := relayproto.CertFingerprint([]byte("webui-cloud-host"))
	registeredHost, err := cStore.RegisterHostWithSSH(owner.ID, "", "Studio PC", relayproto.HostKindRelay, "warmdev", hostPin, "/home/warmdev/.local/state/modex-phone")
	if err != nil {
		t.Fatal(err)
	}

	cSrv := cloud.NewServer(cStore, cloud.Config{
		Mode: "all",
		Auth: cloud.AuthConfig{AllowRegistration: true},
	})
	defer cSrv.Close()
	ts := httptest.NewServer(cSrv.Handler())
	defer ts.Close()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	var (
		mu         sync.Mutex
		openedURLs []string
	)
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		ConfigDir:  t.TempDir(),
		ClientKind: "desktop",
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return nil, supervisor.Endpoint{}, context.Canceled
		},
		RemoteDialer: func(context.Context, remotehub.HostProfile, string, supervisor.HubDialOptions) (HubConn, error) {
			return nil, context.Canceled
		},
		RemoteTester: func(_ context.Context, p remotehub.HostProfile) remotehub.TestResult {
			return remotehub.TestResult{OK: true, Transport: p.Mode, LatencyMS: 12, RemoteVersion: "test-ver"}
		},
		OpenBrowser: func(u string) error {
			mu.Lock()
			openedURLs = append(openedURLs, u)
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	srv.cloudPollInterval = 40 * time.Millisecond
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	// Unauthenticated request rejected.
	if code, _ := apiReq(t, srv, http.MethodGet, "/api/cloud/status", nil, false); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", code)
	}

	// Start browser device login.
	code, data := apiReq(t, srv, http.MethodPost, "/api/cloud/login/start", map[string]any{
		"server_url": ts.URL,
	}, true)
	if code != http.StatusOK {
		t.Fatalf("login start failed (%d): %s", code, string(data))
	}
	var startOut struct {
		Status          string `json:"status"`
		UserCode        string `json:"user_code"`
		VerificationURL string `json:"verification_url"`
		BrowserOpened   bool   `json:"browser_opened"`
	}
	if err := json.Unmarshal(data, &startOut); err != nil {
		t.Fatal(err)
	}
	if startOut.Status != "pending" || startOut.UserCode == "" || !startOut.BrowserOpened {
		t.Fatalf("unexpected startOut: %+v", startOut)
	}
	mu.Lock()
	gotOpened := append([]string(nil), openedURLs...)
	mu.Unlock()
	if len(gotOpened) != 1 || gotOpened[0] != startOut.VerificationURL {
		t.Fatalf("expected OpenBrowser(%q), got %v", startOut.VerificationURL, gotOpened)
	}

	// Approve the code externally using approver token.
	areq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/auth/device/approve", strings.NewReader(`{"user_code":"`+startOut.UserCode+`"}`))
	areq.Header.Set("Authorization", "Bearer "+approverTok)
	areq.Header.Set("Content-Type", "application/json")
	aresp, err := http.DefaultClient.Do(areq)
	if err != nil || aresp.StatusCode != http.StatusOK {
		t.Fatalf("approve failed: err=%v resp=%v", err, aresp)
	}
	aresp.Body.Close()

	// Poll /api/cloud/login/status until approved.
	deadline := time.Now().Add(5 * time.Second)
	var approved bool
	for time.Now().Before(deadline) {
		c, b := apiReq(t, srv, http.MethodGet, "/api/cloud/login/status", nil, true)
		if c != http.StatusOK {
			t.Fatalf("login status failed (%d): %s", c, string(b))
		}
		if strings.Contains(string(b), "client_token") {
			t.Fatalf("secret client_token leaked in login status: %s", string(b))
		}
		var out struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		_ = json.Unmarshal(b, &out)
		if out.Status == "approved" {
			approved = true
			break
		}
		if out.Status == "error" || out.Status == "failed" || out.Status == "expired" {
			t.Fatalf("device login entered terminal state %q: %s", out.Status, out.Error)
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !approved {
		t.Fatal("device login did not transition to approved")
	}

	// Status exposes signed-in account and key fingerprint without any client_token.
	code, data = apiReq(t, srv, http.MethodGet, "/api/cloud/status", nil, true)
	if code != http.StatusOK {
		t.Fatalf("cloud status failed (%d): %s", code, string(data))
	}
	rawStatus := string(data)
	if strings.Contains(rawStatus, "client_token") || strings.Contains(rawStatus, "host_token") {
		t.Fatalf("secret token leaked in /api/cloud/status: %s", rawStatus)
	}
	sess, err := srv.cloudStore.Load()
	if err != nil || sess == nil {
		t.Fatalf("expected persisted cloud session, got %+v err=%v", sess, err)
	}
	if strings.Contains(rawStatus, sess.ClientToken) {
		t.Fatalf("raw client token value leaked in /api/cloud/status")
	}

	// 1-click host link auto-approves while signed in and writes relay.json without leaking host_token.
	code, data = apiReq(t, srv, http.MethodPost, "/api/cloud/host-link/start", map[string]any{
		"server_url": ts.URL,
		"host_name":  "My AutoHost",
	}, true)
	if code != http.StatusOK {
		t.Fatalf("host-link start failed (%d): %s", code, string(data))
	}
	rawLink := string(data)
	if strings.Contains(rawLink, "host_token") {
		t.Fatalf("host_token leaked in host-link response: %s", rawLink)
	}
	relayCfg, err := relayclient.LoadConfig(filepath.Join(stateDir, "relay.json"))
	if err != nil {
		t.Fatalf("expected relay.json created: %v", err)
	}
	if strings.Contains(rawLink, relayCfg.HostToken) {
		t.Fatalf("raw host token value leaked in host-link response")
	}
	var linkOut struct {
		Status       string                      `json:"status"`
		AutoApproved bool                        `json:"auto_approved"`
		LocalRelay   remotehub.LocalRelayLinkInfo `json:"local_relay"`
	}
	_ = json.Unmarshal(data, &linkOut)
	if linkOut.Status != "approved" || !linkOut.AutoApproved || !linkOut.LocalRelay.Linked || linkOut.LocalRelay.HostID != relayCfg.HostID {
		t.Fatalf("unexpected host-link response: %+v", linkOut)
	}

	// Connect to Cloud host creates CloudManaged profile and switches active host.
	code, data = apiReq(t, srv, http.MethodPost, "/api/cloud/hosts/"+registeredHost.ID+"/connect", nil, true)
	if code != http.StatusOK {
		t.Fatalf("cloud connect failed (%d): %s", code, string(data))
	}
	expectedProfID := remotehub.CloudProfileID(registeredHost.ID)
	if activeID, _, _ := srv.activeHostSnapshot(); activeID != expectedProfID {
		t.Fatalf("expected active host %q, got %q", expectedProfID, activeID)
	}

	// Logout revokes remote token, deletes CloudManaged profile, and falls back to local.
	code, data = apiReq(t, srv, http.MethodPost, "/api/cloud/logout", nil, true)
	if code != http.StatusOK {
		t.Fatalf("cloud logout failed (%d): %s", code, string(data))
	}
	if activeID, _, _ := srv.activeHostSnapshot(); activeID != remotehub.LocalProfileID {
		t.Fatalf("expected active host reset to local after logout, got %q", activeID)
	}
	if _, ok := cStore.Authenticate(sess.ClientToken); ok {
		t.Fatal("expected remote client token revoked on logout")
	}

	// Password login endpoint works cleanly when enabled.
	code, data = apiReq(t, srv, http.MethodPost, "/api/cloud/login/password", map[string]any{
		"server_url": ts.URL,
		"email":      "webui@example.com",
		"password":   "password1234",
	}, true)
	if code != http.StatusOK {
		t.Fatalf("password login failed (%d): %s", code, string(data))
	}
	if strings.Contains(string(data), "client_token") {
		t.Fatalf("client_token leaked in password login response: %s", string(data))
	}
}
