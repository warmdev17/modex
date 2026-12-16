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
	"path/filepath"
	"strings"
	"sync"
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
