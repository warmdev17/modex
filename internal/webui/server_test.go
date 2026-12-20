package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/warmdev/modex/internal/supervisor"
)

type fakeHubConn struct {
	ready      supervisor.HubReady
	events     chan supervisor.HubEvent
	done       chan struct{}
	closeOnce  sync.Once
	lastCursor uint64
	mu         sync.Mutex
	calls      []string
	handler    func(ctx context.Context, method string, params any) (json.RawMessage, error)
}

func newFakeHubConn(inst string) *fakeHubConn {
	return &fakeHubConn{
		ready: supervisor.HubReady{
			Ready:        true,
			Hub:          true,
			Instance:     inst,
			Backend:      "codex",
			Capabilities: []string{"multi_client", "pty", "worktrees", "workers", "workspace_git"},
			Runtimes:     []string{"codex", "claude"},
		},
		events: make(chan supervisor.HubEvent, 64),
		done:   make(chan struct{}),
	}
}

func (f *fakeHubConn) Ready() supervisor.HubReady { return f.ready }
func (f *fakeHubConn) Events() <-chan supervisor.HubEvent {
	return f.events
}
func (f *fakeHubConn) Done() <-chan struct{} { return f.done }
func (f *fakeHubConn) LastCursor() uint64    { return f.lastCursor }
func (f *fakeHubConn) Close() error {
	f.closeOnce.Do(func() {
		close(f.done)
		close(f.events)
	})
	return nil
}

func (f *fakeHubConn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, method)
	h := f.handler
	f.mu.Unlock()
	if h != nil {
		return h(ctx, method, params)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func tinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 137, G: 180, B: 250, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNewServerRejectsNonLoopbackAndBadOrigins(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewServer(context.Background(), Config{
		ListenAddr: "0.0.0.0:0",
		StateDir:   stateDir,
	}); err == nil {
		t.Fatal("expected non-loopback 0.0.0.0 listen addr rejected")
	}
	if _, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		DevOrigin:  "https://evil.example",
	}); err == nil {
		t.Fatal("expected non-loopback dev-origin rejected")
	}
}

func TestWebUIBridgeAuthRPCBroadcastAttachmentsAndReconnect(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	assetsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(assetsDir, "index.html"), []byte("<!doctype html><html><body>ModexTest</body></html>"), 0644); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		dials    int
		cursors  []uint64
		reconnCh = make(chan *fakeHubConn, 4)
	)
	hub1 := newFakeHubConn("inst-1")
	hub1.handler = func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"data":[{"id":"claude","label":"Claude Code","ready":true}]}`), nil
		case "projects/list":
			return json.RawMessage(`{"data":[]}`), nil
		default:
			return json.Marshal(map[string]any{"echo": method, "params": params})
		}
	}

	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		Workspace:  t.TempDir(),
		AssetsDir:  assetsDir,
		DevOrigin:  "http://localhost:5173",
		ClientKind: "desktop",
		Dialer: func(_ context.Context, _ string, opts supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			mu.Lock()
			defer mu.Unlock()
			dials++
			cursors = append(cursors, opts.Cursor)
			if dials == 1 {
				return hub1, supervisor.Endpoint{Instance: "inst-1"}, nil
			}
			hub2 := newFakeHubConn("inst-2")
			select {
			case reconnCh <- hub2:
			default:
			}
			return hub2, supervisor.Endpoint{Instance: "inst-2"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()
	go func() { _ = srv.Serve() }()

	st := srv.Startup()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Host header & Origin guards.
	reqBadHost, _ := http.NewRequest("GET", st.URL+"/api/health", nil)
	reqBadHost.Host = "evil.example:8080"
	resp, err := client.Do(reqBadHost)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host header, got %d", resp.StatusCode)
	}

	reqBadOrigin, _ := http.NewRequest("GET", st.URL+"/api/info", nil)
	reqBadOrigin.Header.Set("Origin", "https://evil.example")
	reqBadOrigin.Header.Set("Authorization", "Bearer "+st.Token)
	resp, err = client.Do(reqBadOrigin)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for evil Origin, got %d", resp.StatusCode)
	}

	// 2. Bearer auth required on /api/info, public on /api/health and /
	reqUnauth, _ := http.NewRequest("GET", st.URL+"/api/info", nil)
	resp, _ = client.Do(reqUnauth)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer token, got %d", resp.StatusCode)
	}

	reqAuth, _ := http.NewRequest("GET", st.URL+"/api/info", nil)
	reqAuth.Header.Set("Authorization", "Bearer "+st.Token)
	reqAuth.Header.Set("Origin", "tauri://localhost")
	resp, err = client.Do(reqAuth)
	if err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || info["hub_connected"] != true {
		t.Fatalf("unexpected /api/info response status=%d body=%+v", resp.StatusCode, info)
	}

	// 3. Static asset + SPA fallback.
	resp, err = client.Get(st.URL + "/chat/some-route")
	if err != nil {
		t.Fatal(err)
	}
	htmlBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBody), "ModexTest") {
		t.Fatalf("expected SPA index fallback, got status=%d body=%q", resp.StatusCode, string(htmlBody))
	}

	// 4. WebSocket bad auth is rejected.
	wsBad, _, err := websocket.Dial(context.Background(), st.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = wsBad.Write(context.Background(), websocket.MessageText, []byte(`{"type":"auth","token":"wrong"}`))
	if _, _, readErr := wsBad.Read(context.Background()); readErr == nil {
		t.Fatal("expected WS close after bad token")
	}
	_ = wsBad.CloseNow()

	// 5. Authenticated WebSocket: auth_ok, ping/pong, allowed RPC, forbidden drain RPC, Hub event & reconnect.
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wsCancel()
	ws, _, err := websocket.Dial(wsCtx, st.WSURL, nil)
	if err != nil {
		t.Fatalf("WS dial: %v", err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(wsReadLimit)

	if err := ws.Write(wsCtx, websocket.MessageText, mustMarshalJSON(map[string]string{
		"type":  "auth",
		"token": st.Token,
	})); err != nil {
		t.Fatal(err)
	}

	readWS := func() map[string]any {
		t.Helper()
		_, raw, rerr := ws.Read(wsCtx)
		if rerr != nil {
			t.Fatalf("ws Read: %v", rerr)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("ws json: %v (%s)", err, string(raw))
		}
		return m
	}

	ack := readWS()
	if ack["type"] != "auth_ok" || ack["connected"] != true {
		t.Fatalf("unexpected auth_ok: %+v", ack)
	}

	// Concurrent allowed RPC & forbidden supervisor/drain RPC.
	_ = ws.Write(wsCtx, websocket.MessageText, []byte(`{"type":"rpc","id":1,"method":"supervisor/drain","params":{}}`))
	errMsg := readWS()
	if errMsg["type"] != "rpc_err" || errMsg["id"] != float64(1) {
		t.Fatalf("expected rpc_err for supervisor/drain, got %+v", errMsg)
	}

	_ = ws.Write(wsCtx, websocket.MessageText, []byte(`{"type":"rpc","id":2,"method":"agents/list","params":{}}`))
	resMsg := readWS()
	if resMsg["type"] != "rpc_res" || resMsg["id"] != float64(2) {
		t.Fatalf("expected rpc_res for agents/list, got %+v", resMsg)
	}

	// Hub event fan-out (both journaled threads/updated & ephemeral term/output).
	hub1.events <- supervisor.HubEvent{
		Seq:    7,
		Event:  "threads/updated",
		Params: json.RawMessage(`{"action":"started","agent":"claude","thread_id":"cc:1"}`),
	}
	evMsg := readWS()
	if evMsg["type"] != "event" || evMsg["event"] != "threads/updated" || evMsg["seq"] != float64(7) {
		t.Fatalf("expected threads/updated WS event, got %+v", evMsg)
	}

	hub1.events <- supervisor.HubEvent{
		Ephemeral: true,
		Event:     "term/output",
		Params:    json.RawMessage(`{"term_id":"t1","data_b64":"aGk="}`),
	}
	ephMsg := readWS()
	if ephMsg["type"] != "event" || ephMsg["ephemeral"] != true || ephMsg["event"] != "term/output" {
		t.Fatalf("expected ephemeral term/output WS event, got %+v", ephMsg)
	}

	// Hub disconnect triggers reconnect and broadcasts instance_changed.
	_ = hub1.Close()
	var sawDisconnect, sawReconnect bool
	for !(sawDisconnect && sawReconnect) {
		m := readWS()
		if m["type"] == "hub_status" {
			if m["connected"] == false {
				sawDisconnect = true
			}
			if m["connected"] == true && m["instance"] == "inst-2" && m["instance_changed"] == true {
				sawReconnect = true
			}
		}
	}
	<-reconnCh

	// 6. Attachment upload + preview + traversal/SVG guards.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "../../shot.png")
	_, _ = fw.Write(tinyPNGBytes(t))
	_ = mw.Close()

	upReq, _ := http.NewRequest("POST", st.URL+"/api/attachments", &body)
	upReq.Header.Set("Authorization", "Bearer "+st.Token)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upResp, err := client.Do(upReq)
	if err != nil {
		t.Fatal(err)
	}
	var upOut map[string]any
	_ = json.NewDecoder(upResp.Body).Decode(&upOut)
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK || upOut["kind"] != "image" || upOut["name"] != "shot.png" {
		t.Fatalf("unexpected upload response status=%d body=%+v", upResp.StatusCode, upOut)
	}
	savedPath, _ := upOut["path"].(string)

	prevReq, _ := http.NewRequest("GET", st.URL+"/api/attachment-preview?path="+url.QueryEscape(savedPath), nil)
	prevReq.Header.Set("Authorization", "Bearer "+st.Token)
	prevResp, err := client.Do(prevReq)
	if err != nil {
		t.Fatal(err)
	}
	prevBytes, _ := io.ReadAll(prevResp.Body)
	prevResp.Body.Close()
	if prevResp.StatusCode != http.StatusOK || prevResp.Header.Get("Content-Type") != "image/png" || len(prevBytes) == 0 {
		t.Fatalf("unexpected preview response status=%d ct=%q len=%d", prevResp.StatusCode, prevResp.Header.Get("Content-Type"), len(prevBytes))
	}

	// Non-image / SVG inside ui-attachments must NOT preview, and outside files must return 403/404.
	svgPath := filepath.Join(stateDir, "ui-attachments", "evil.svg")
	if err := os.WriteFile(svgPath, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 0600); err != nil {
		t.Fatal(err)
	}
	svgReq, _ := http.NewRequest("GET", st.URL+"/api/attachment-preview?path="+url.QueryEscape(svgPath), nil)
	svgReq.Header.Set("Authorization", "Bearer "+st.Token)
	svgResp, _ := client.Do(svgReq)
	svgResp.Body.Close()
	if svgResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for SVG preview, got %d", svgResp.StatusCode)
	}

	outsideFile := filepath.Join(t.TempDir(), "secret.png")
	_ = os.WriteFile(outsideFile, tinyPNGBytes(t), 0600)
	outReq, _ := http.NewRequest("GET", st.URL+"/api/attachment-preview?path="+url.QueryEscape(outsideFile), nil)
	outReq.Header.Set("Authorization", "Bearer "+st.Token)
	outResp, _ := client.Do(outReq)
	outResp.Body.Close()
	if outResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for outside attachment path, got %d", outResp.StatusCode)
	}
}

func TestWebUIExitOnStdinEOF(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe()
	srv, err := NewServer(context.Background(), Config{
		ListenAddr:     "127.0.0.1:0",
		StateDir:       stateDir,
		ExitOnStdinEOF: true,
		Stdin:          pr,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return nil, supervisor.Endpoint{}, errors.New("offline")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()
	_ = pw.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected clean exit on stdin EOF, got %v", err)
		}
	case <-time.After(3 * time.Second):
		srv.Close()
		t.Fatal("server did not shut down on stdin EOF")
	}
}

func TestWebUISecurityBlocksClientAttachedEvilOriginEmptyUploadAndSymlink(t *testing.T) {
	if err := validateWebUIRPCMethod("client/attached", 1); err == nil {
		t.Fatal("expected client/attached to be blocked in webui RPC allowlist")
	}

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return newFakeHubConn("inst-sec"), supervisor.Endpoint{Instance: "inst-sec"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() { _ = srv.Serve() }()

	st := srv.Startup()
	wsURL := strings.Replace(st.WSURL, "ws://", "http://", 1)

	// Cross-origin WebSocket upgrade must be rejected with 403.
	reqBadOrigin, _ := http.NewRequest("GET", wsURL, nil)
	reqBadOrigin.Header.Set("Origin", "https://evil.example")
	badOrigResp, err := http.DefaultClient.Do(reqBadOrigin)
	if err != nil {
		t.Fatal(err)
	}
	badOrigResp.Body.Close()
	if badOrigResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Origin on /api/ws, got %d", badOrigResp.StatusCode)
	}

	// Empty upload returns 400.
	var emptyBody bytes.Buffer
	mw := multipart.NewWriter(&emptyBody)
	fw, _ := mw.CreateFormFile("file", "empty.txt")
	_ = fw
	_ = mw.Close()
	emptyReq, _ := http.NewRequest("POST", st.URL+"/api/attachments", &emptyBody)
	emptyReq.Header.Set("Authorization", "Bearer "+st.Token)
	emptyReq.Header.Set("Content-Type", mw.FormDataContentType())
	emptyResp, err := http.DefaultClient.Do(emptyReq)
	if err != nil {
		t.Fatal(err)
	}
	emptyResp.Body.Close()
	if emptyResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty upload, got %d", emptyResp.StatusCode)
	}

	// UTF-8 filename truncation > 80 bytes preserves valid UTF-8 and 0600 perms.
	longUTF8Name := strings.Repeat("ệ", 35) + ".png"
	if got := sanitizeAttachmentName(longUTF8Name); !strings.HasSuffix(got, ".png") || len(got) > 80 || !utf8Valid(got) {
		t.Fatalf("unexpected truncated UTF-8 filename: %q (len=%d)", got, len(got))
	}

	var imgBody bytes.Buffer
	mw2 := multipart.NewWriter(&imgBody)
	fw2, _ := mw2.CreateFormFile("file", longUTF8Name)
	_, _ = fw2.Write(tinyPNGBytes(t))
	_ = mw2.Close()
	imgReq, _ := http.NewRequest("POST", st.URL+"/api/attachments", &imgBody)
	imgReq.Header.Set("Authorization", "Bearer "+st.Token)
	imgReq.Header.Set("Content-Type", mw2.FormDataContentType())
	imgResp, err := http.DefaultClient.Do(imgReq)
	if err != nil {
		t.Fatal(err)
	}
	var up map[string]any
	_ = json.NewDecoder(imgResp.Body).Decode(&up)
	imgResp.Body.Close()
	savedPath, _ := up["path"].(string)
	info, serr := os.Stat(savedPath)
	if serr != nil {
		t.Fatalf("stat uploaded attachment failed: %v", serr)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 uploaded attachment perms, mode=%v", info.Mode().Perm())
	}

	// Symlink file inside ui-attachments must be rejected by OpenRegularNoFollow (404).
	outsideDir := t.TempDir()
	outsideTarget := filepath.Join(outsideDir, "escape.png")
	_ = os.WriteFile(outsideTarget, tinyPNGBytes(t), 0600)
	symPath := filepath.Join(stateDir, "ui-attachments", "link.png")
	if serr := os.Symlink(outsideTarget, symPath); serr == nil {
		symReq, _ := http.NewRequest("GET", st.URL+"/api/attachment-preview?path="+url.QueryEscape(symPath), nil)
		symReq.Header.Set("Authorization", "Bearer "+st.Token)
		symResp, _ := http.DefaultClient.Do(symReq)
		symResp.Body.Close()
		if symResp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for symlink file preview via O_NOFOLLOW, got %d", symResp.StatusCode)
		}
	}

	// Regular file reached through a symlinked directory inside ui-attachments must return 403 via EvalSymlinks containment.
	symDir := filepath.Join(stateDir, "ui-attachments", "subdir")
	if serr := os.Symlink(outsideDir, symDir); serr == nil {
		dirEscReq, _ := http.NewRequest("GET", st.URL+"/api/attachment-preview?path="+url.QueryEscape(filepath.Join(symDir, "escape.png")), nil)
		dirEscReq.Header.Set("Authorization", "Bearer "+st.Token)
		dirEscResp, _ := http.DefaultClient.Do(dirEscReq)
		dirEscResp.Body.Close()
		if dirEscResp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for symlinked-dir escape preview, got %d", dirEscResp.StatusCode)
		}
	}
}

func utf8Valid(s string) bool {
	for _, r := range s {
		if r == '\uFFFD' {
			return false
		}
	}
	return len(s) > 0
}

func TestWebUIPreviewAllowsTUIAndAndroidAttachmentDirs(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return newFakeHubConn("inst-prev"), supervisor.Endpoint{Instance: "inst-prev"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() { _ = srv.Serve() }()

	st := srv.Startup()
	client := &http.Client{Timeout: 5 * time.Second}

	// Verify clipboard-attachments works even when ui-attachments does not exist yet.
	clipDir := filepath.Join(stateDir, "clipboard-attachments")
	if err := os.MkdirAll(clipDir, 0700); err != nil {
		t.Fatal(err)
	}
	clipImg := filepath.Join(clipDir, "clip-1.png")
	if err := os.WriteFile(clipImg, tinyPNGBytes(t), 0600); err != nil {
		t.Fatal(err)
	}

	androidDir := filepath.Join(stateDir, "attachments")
	if err := os.MkdirAll(androidDir, 0700); err != nil {
		t.Fatal(err)
	}
	androidImg := filepath.Join(androidDir, "att-1.png")
	if err := os.WriteFile(androidImg, tinyPNGBytes(t), 0600); err != nil {
		t.Fatal(err)
	}

	for _, imgPath := range []string{clipImg, androidImg} {
		req, _ := http.NewRequest("GET", st.URL+"/api/attachment-preview?path="+url.QueryEscape(imgPath), nil)
		req.Header.Set("Authorization", "Bearer "+st.Token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || len(body) == 0 {
			t.Fatalf("expected 200 image/png for %s, got %d ct=%q", imgPath, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}

	// SVG in clipboard-attachments must still be rejected with 415.
	svgClip := filepath.Join(clipDir, "evil.svg")
	if err := os.WriteFile(svgClip, []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0600); err != nil {
		t.Fatal(err)
	}
	svgReq, _ := http.NewRequest("GET", st.URL+"/api/attachment-preview?path="+url.QueryEscape(svgClip), nil)
	svgReq.Header.Set("Authorization", "Bearer "+st.Token)
	svgResp, err := client.Do(svgReq)
	if err != nil {
		t.Fatal(err)
	}
	svgResp.Body.Close()
	if svgResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for SVG in clipboard-attachments, got %d", svgResp.StatusCode)
	}

	// Unlisted subdirectory inside stateDir must still be rejected with 403.
	otherDir := filepath.Join(stateDir, "secrets")
	if err := os.MkdirAll(otherDir, 0700); err != nil {
		t.Fatal(err)
	}
	otherImg := filepath.Join(otherDir, "secret.png")
	if err := os.WriteFile(otherImg, tinyPNGBytes(t), 0600); err != nil {
		t.Fatal(err)
	}
	outReq, _ := http.NewRequest("GET", st.URL+"/api/attachment-preview?path="+url.QueryEscape(otherImg), nil)
	outReq.Header.Set("Authorization", "Bearer "+st.Token)
	outResp, err := client.Do(outReq)
	if err != nil {
		t.Fatal(err)
	}
	outResp.Body.Close()
	if outResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unlisted state subdir, got %d", outResp.StatusCode)
	}
}

type blockingCloseHub struct {
	*fakeHubConn
	closingStarted chan struct{}
	releaseClose   chan struct{}
}

func (b *blockingCloseHub) Close() error {
	b.closeOnce.Do(func() {
		close(b.closingStarted)
		<-b.releaseClose
		close(b.done)
		close(b.events)
	})
	return nil
}

func TestWebUIServerCloseLockFreeRunHubLoopBackoffAndOpenBrowserReap(t *testing.T) {
	// 1. Server.Close() must not hold s.hubMu across hub.Close(), and rapid immediate-EOF closes must back off.
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	var dials atomic.Int32
	blockHub := &blockingCloseHub{
		fakeHubConn:    newFakeHubConn("inst-blk"),
		closingStarted: make(chan struct{}),
		releaseClose:   make(chan struct{}),
	}
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		Workspace:  t.TempDir(),
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			if dials.Add(1) == 1 {
				return blockHub, supervisor.Endpoint{Instance: "inst-blk"}, nil
			}
			// Subsequent hubs close events immediately to test runHubLoop backoff.
			immediate := newFakeHubConn("inst-eof")
			_ = immediate.Close()
			return immediate, supervisor.Endpoint{Instance: "inst-eof"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if connected, _ := srv.infoSnapshot()["hub_connected"].(bool); connected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for initial hub connection")
		}
		time.Sleep(5 * time.Millisecond)
	}

	closeDone := make(chan struct{})
	go func() {
		srv.Close()
		close(closeDone)
	}()
	select {
	case <-blockHub.closingStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Server.Close() to enter blockHub.Close()")
	}

	infoDone := make(chan struct{})
	go func() {
		_ = srv.infoSnapshot()
		close(infoDone)
	}()
	select {
	case <-infoDone:
	case <-time.After(300 * time.Millisecond):
		close(blockHub.releaseClose)
		t.Fatal("infoSnapshot deadlocked on s.hubMu while Server.Close() waited for hub.Close()")
	}
	close(blockHub.releaseClose)
	<-closeDone

	// 2. runHubLoop immediate-EOF backoff test.
	var spinDials atomic.Int32
	srvSpin, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		Workspace:  t.TempDir(),
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			spinDials.Add(1)
			c := newFakeHubConn("inst-spin")
			_ = c.Close()
			return c, supervisor.Endpoint{Instance: "inst-spin"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer spin: %v", err)
	}
	time.Sleep(220 * time.Millisecond)
	srvSpin.Close()
	if got := spinDials.Load(); got > 2 {
		t.Fatalf("expected runHubLoop backoff to limit immediate-EOF dials <= 2 in 220ms, got %d", got)
	}

	// 3. OpenBrowser must reap exited child processes on Unix (no defunct zombie).
	if runtime.GOOS != "windows" {
		binDir := t.TempDir()
		toolName := "xdg-open"
		if runtime.GOOS == "darwin" {
			toolName = "open"
		}
		pidFile := filepath.Join(binDir, "pid.txt")
		script := filepath.Join(binDir, toolName)
		if err := os.WriteFile(script, []byte("#!/bin/sh\necho $$ > '"+pidFile+"'\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("DISPLAY", ":99")
		if err := OpenBrowser("http://127.0.0.1:12345"); err != nil {
			t.Fatalf("OpenBrowser: %v", err)
		}
		var childPID int
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if raw, rerr := os.ReadFile(pidFile); rerr == nil {
				if p, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && p > 0 {
					childPID = p
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		if childPID <= 0 {
			t.Fatal("dummy browser launcher did not record child PID")
		}
		reaped := false
		reapDeadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(reapDeadline) {
			if _, statErr := os.Stat("/proc"); statErr == nil {
				statData, perr := os.ReadFile(filepath.Join("/proc", strconv.Itoa(childPID), "stat"))
				if perr != nil {
					reaped = true
					break
				}
				if strings.Contains(string(statData), ") Z ") {
					time.Sleep(15 * time.Millisecond)
					continue
				}
			} else if proc, ferr := os.FindProcess(childPID); ferr == nil {
				kerr := proc.Signal(syscall.Signal(0))
				if errors.Is(kerr, os.ErrProcessDone) || errors.Is(kerr, syscall.ESRCH) {
					reaped = true
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		if !reaped {
			t.Fatalf("expected OpenBrowser child pid %d to be reaped (remained zombie/live)", childPID)
		}
	}
	_ = exec.Command // keep import checked
}
