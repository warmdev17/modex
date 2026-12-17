package webui

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/pair"
	"github.com/warmdev/modex/internal/relayproto"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

func genKeyAndFP(t *testing.T) (string, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "test")
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(block)
	signer, err := ssh.ParsePrivateKey(pemBytes)
	if err != nil {
		t.Fatal(err)
	}
	return string(pemBytes), ssh.FingerprintSHA256(signer.PublicKey())
}

type fakeRemoteHubConn struct {
	*fakeHubConn
	transport string
	mu        sync.Mutex
	files     map[string][]byte
}

func newFakeRemoteHubConn(inst, tr string) *fakeRemoteHubConn {
	return &fakeRemoteHubConn{
		fakeHubConn: newFakeHubConn(inst),
		transport:   tr,
		files:       map[string][]byte{},
	}
}

func (f *fakeRemoteHubConn) Transport() string { return f.transport }

func (f *fakeRemoteHubConn) UploadAttachment(_ context.Context, safeName string, head []byte, rest io.Reader, _ int64) (string, int64, error) {
	tail, err := io.ReadAll(rest)
	if err != nil {
		return "", 0, err
	}
	all := append(append([]byte(nil), head...), tail...)
	remotePath := `C:\Users\warmdev\.local\state\modex-phone\attachments\` + safeName
	f.mu.Lock()
	f.files[remotePath] = all
	f.mu.Unlock()
	return remotePath, int64(len(all)), nil
}

func (f *fakeRemoteHubConn) ReadAttachment(_ context.Context, reqPath string, _ int64) ([]byte, error) {
	if strings.Contains(reqPath, "..") {
		return nil, remotehub.ErrForbiddenPath
	}
	f.mu.Lock()
	b, ok := f.files[reqPath]
	f.mu.Unlock()
	if !ok {
		return nil, errors.New("not found")
	}
	return b, nil
}

func (f *fakeRemoteHubConn) DialLoopback(_ context.Context, _ string, _ int) (net.Conn, error) {
	return nil, errors.New("unused")
}

func authedReq(t *testing.T, method, target, token string, body any) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, target, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestMultiHostAPIsSwitchRemoteSFTPAndWSBroadcast(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	distDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(distDir, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<html></html>"), 0644)

	keyPEM, fp := genKeyAndFP(t)

	localHub := newFakeHubConn("inst-local")
	remoteHub := newFakeRemoteHubConn("inst-remote", "direct")

	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   dir,
		AssetsDir:  distDir,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return localHub, supervisor.Endpoint{Instance: "inst-local"}, nil
		},
		RemoteDialer: func(_ context.Context, _ remotehub.HostProfile, _ string, _ supervisor.HubDialOptions) (HubConn, error) {
			return remoteHub, nil
		},
		RemoteTester: func(_ context.Context, p remotehub.HostProfile) remotehub.TestResult {
			return remotehub.TestResult{OK: true, Transport: p.Mode, LatencyMS: 7, RemoteVersion: "modex-host 0.1.0-remote"}
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()
	go func() { _ = srv.Serve() }()

	st := srv.Startup()

	// Unauthenticated request to /api/hosts must fail 401.
	resp, err := http.Get(st.URL + "/api/hosts")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauth /api/hosts, got %v %v", resp, err)
	}
	_ = resp.Body.Close()

	// Parse modex://pair URI.
	uri, err := pair.Payload{
		Host:        "100.90.0.5",
		SSHPort:     2222,
		SSHUser:     "dev",
		SSHPin:      fp,
		Platform:    "posix",
		DisplayName: "DevRig",
	}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	pResp := authedReq(t, http.MethodPost, st.URL+"/api/hosts/parse-pair", st.Token, map[string]string{"uri": uri})
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("parse-pair HTTP %d", pResp.StatusCode)
	}
	_ = pResp.Body.Close()

	// Discover hosts from a fake relay.
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/hosts" && r.Header.Get("Authorization") == "Bearer rt-1" {
			_ = json.NewEncoder(w).Encode(relayproto.HostsResponse{
				Hosts: []relayproto.HostSummary{{HostID: "h1", Name: "WinDesktop", Kind: "windows", Online: true, SSHUser: "hi", SSHHostPin: fp}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer relaySrv.Close()
	dResp := authedReq(t, http.MethodPost, st.URL+"/api/hosts/discover-relay", st.Token, map[string]string{
		"relay_url":   relaySrv.URL,
		"relay_token": "rt-1",
	})
	if dResp.StatusCode != http.StatusOK {
		t.Fatalf("discover-relay HTTP %d", dResp.StatusCode)
	}
	_ = dResp.Body.Close()

	// Save a remote host.
	saveResp := authedReq(t, http.MethodPost, st.URL+"/api/hosts", st.Token, map[string]any{
		"name":             "DevRig",
		"mode":             "direct",
		"platform":         "windows",
		"host":             "100.90.0.5",
		"port":             2222,
		"user":             "dev",
		"host_fingerprint": fp,
		"private_key_pem":  keyPEM,
	})
	if saveResp.StatusCode != http.StatusOK {
		t.Fatalf("save host HTTP %d", saveResp.StatusCode)
	}
	var saveOut struct {
		Host struct {
			ID     string `json:"id"`
			HasKey bool   `json:"has_key"`
		} `json:"host"`
	}
	_ = json.NewDecoder(saveResp.Body).Decode(&saveOut)
	_ = saveResp.Body.Close()
	if saveOut.Host.ID == "" || !saveOut.Host.HasKey {
		t.Fatalf("unexpected saved host: %+v", saveOut)
	}

	// Test remote host profile.
	tResp := authedReq(t, http.MethodPost, st.URL+"/api/hosts/"+saveOut.Host.ID+"/test", st.Token, nil)
	if tResp.StatusCode != http.StatusOK {
		t.Fatalf("test host HTTP %d", tResp.StatusCode)
	}
	var tr remotehub.TestResult
	_ = json.NewDecoder(tResp.Body).Decode(&tr)
	_ = tResp.Body.Close()
	if !tr.OK || tr.RemoteVersion != "modex-host 0.1.0-remote" {
		t.Fatalf("unexpected test result: %+v", tr)
	}

	// Attach WS client so we observe host_switched and connected remote hub_status.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsConn, _, err := websocket.Dial(ctx, st.WSURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer wsConn.CloseNow()
	if err := wsConn.Write(ctx, websocket.MessageText, []byte(`{"type":"auth","token":"`+st.Token+`"}`)); err != nil {
		t.Fatal(err)
	}
	// Read auth_ok.
	if _, _, err := wsConn.Read(ctx); err != nil {
		t.Fatal(err)
	}

	// Connect to remote host.
	cResp := authedReq(t, http.MethodPost, st.URL+"/api/hosts/"+saveOut.Host.ID+"/connect", st.Token, nil)
	if cResp.StatusCode != http.StatusOK {
		t.Fatalf("connect host HTTP %d", cResp.StatusCode)
	}
	_ = cResp.Body.Close()

	seenSwitched := false
	seenRemoteReady := false
	for i := 0; i < 8 && (!seenSwitched || !seenRemoteReady); i++ {
		_, msgBytes, rErr := wsConn.Read(ctx)
		if rErr != nil {
			t.Fatalf("ws read: %v", rErr)
		}
		var m map[string]any
		_ = json.Unmarshal(msgBytes, &m)
		if m["type"] == "host_switched" && m["host_id"] == saveOut.Host.ID {
			seenSwitched = true
		}
		if m["type"] == "hub_status" && m["connected"] == true && m["host_id"] == saveOut.Host.ID {
			seenRemoteReady = true
		}
	}
	if !seenSwitched || !seenRemoteReady {
		t.Fatalf("missing remote switch frames: switched=%v ready=%v", seenSwitched, seenRemoteReady)
	}

	// Upload & preview PNG attachment while attached to remote host (uses RemoteConn SFTP hooks + Windows path).
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	fw, _ := mw.CreateFormFile("file", "remote.png")
	_, _ = fw.Write(tinyPNGBytes(t))
	_ = mw.Close()
	upReq, _ := http.NewRequest(http.MethodPost, st.URL+"/api/attachments", &mbuf)
	upReq.Header.Set("Authorization", "Bearer "+st.Token)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil || upResp.StatusCode != http.StatusOK {
		t.Fatalf("remote upload HTTP %v err=%v", upResp, err)
	}
	var upOut struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(upResp.Body).Decode(&upOut)
	_ = upResp.Body.Close()
	if !strings.HasPrefix(upOut.Path, `C:\Users\warmdev\`) {
		t.Fatalf("expected remote Windows attachment path, got %q", upOut.Path)
	}

	prevReq, _ := http.NewRequest(http.MethodGet, st.URL+"/api/attachment-preview?path="+upOut.Path, nil)
	prevReq.Header.Set("Authorization", "Bearer "+st.Token)
	prevResp, err := http.DefaultClient.Do(prevReq)
	if err != nil || prevResp.StatusCode != http.StatusOK {
		t.Fatalf("remote preview HTTP %v err=%v", prevResp, err)
	}
	_ = prevResp.Body.Close()

	// Deleting active remote host automatically switches back to local.
	delResp := authedReq(t, http.MethodDelete, st.URL+"/api/hosts/"+saveOut.Host.ID, st.Token, nil)
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete host HTTP %d", delResp.StatusCode)
	}
	var delOut struct {
		ActiveHostID string `json:"active_host_id"`
	}
	_ = json.NewDecoder(delResp.Body).Decode(&delOut)
	_ = delResp.Body.Close()
	if delOut.ActiveHostID != remotehub.LocalProfileID {
		t.Fatalf("expected switch back to local after active delete, got %q", delOut.ActiveHostID)
	}
}
