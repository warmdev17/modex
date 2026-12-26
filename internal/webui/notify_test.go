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
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestWebUINotifyEndpointAuthLimitSanitizationAndClickWS(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fakeHub := newFakeHubConn("inst-notify")
	defer fakeHub.Close()

	clickReady := make(chan notify.Request, 1)
	disp := notify.NewCustomDispatcher(
		func() notify.Capabilities { return notify.Capabilities{NativeOS: true, Backend: "fake"} },
		func(_ context.Context, req notify.Request) error {
			clickReady <- req
			if req.OnClick != nil {
				req.OnClick()
			}
			return nil
		},
	)

	cfgDir := t.TempDir()
	customWav := filepath.Join(t.TempDir(), "noti.wav")
	if err := os.WriteFile(customWav, []byte("RIFFwav"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(ctx, Config{
		ListenAddr:       "127.0.0.1:0",
		StateDir:         stateDir,
		ConfigDir:        cfgDir,
		AssetsDir:        t.TempDir(),
		Workspace:        t.TempDir(),
		NotifyDispatcher: disp,
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return fakeHub, supervisor.Endpoint{Instance: "inst-notify"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if _, err := srv.cfgStore.ApplyPatchJSON(mustMarshalJSON(map[string]any{
		"notifications": map[string]any{"custom_sound_path": customWav},
	}), nil); err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	st := srv.Startup()
	client := &http.Client{}

	// 1. Unauthorized POST rejected with 401.
	resp, err := client.Post(st.URL+"/api/notify", "application/json", strings.NewReader(`{"title":"Hi"}`))
	if err != nil {
		t.Fatalf("POST /api/notify unauthed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %d", resp.StatusCode)
	}

	authedPost := func(body []byte) *http.Response {
		t.Helper()
		req, rerr := http.NewRequest(http.MethodPost, st.URL+"/api/notify", bytes.NewReader(body))
		if rerr != nil {
			t.Fatalf("NewRequest: %v", rerr)
		}
		req.Header.Set("Authorization", "Bearer "+st.Token)
		req.Header.Set("Content-Type", "application/json")
		r, cerr := client.Do(req)
		if cerr != nil {
			t.Fatalf("POST /api/notify: %v", cerr)
		}
		return r
	}

	// 2. Oversized >16 KiB payload returns 413.
	oversized := `{"title":"` + strings.Repeat("a", 17*1024) + `"}`
	resp = authedPost([]byte(oversized))
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on >16 KiB payload, got %d", resp.StatusCode)
	}

	// 3. Connect authenticated WebSocket client to receive notification_click.
	wsConn, _, err := websocket.Dial(ctx, st.WSURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer wsConn.CloseNow()

	authPayload, _ := json.Marshal(map[string]any{"type": "auth", "token": st.Token})
	if err := wsConn.Write(ctx, websocket.MessageText, authPayload); err != nil {
		t.Fatalf("ws auth write: %v", err)
	}
	// Drain auth_ok frame.
	if _, _, err := wsConn.Read(ctx); err != nil {
		t.Fatalf("ws read auth_ok: %v", err)
	}

	// 4. Send valid notification with ANSI escape noise & navigation metadata.
	reqBody, _ := json.Marshal(map[string]any{
		"title":       "\x1b[31mCodex finished\x1b[0m",
		"body":        "Workspace\nBuild \u202Edone",
		"tag":         "modex:turn:cx-1",
		"urgency":     "critical",
		"sound":       true,
		"thread_id":   "cx-1",
		"orch_run_id": "",
		"host_id":     "local",
		"decision_id": "dec-9",
	})
	resp = authedPost(reqBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from POST /api/notify, got %d", resp.StatusCode)
	}
	var notifyResp struct {
		OK       bool   `json:"ok"`
		NativeOS bool   `json:"native_os"`
		Backend  string `json:"backend"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&notifyResp); err != nil {
		t.Fatalf("decode notify response: %v", err)
	}
	resp.Body.Close()
	if !notifyResp.OK || !notifyResp.NativeOS || notifyResp.Backend != "fake" {
		t.Fatalf("unexpected notify response: %+v", notifyResp)
	}

	select {
	case sentReq := <-clickReady:
		if sentReq.Title != "Codex finished" || strings.Contains(sentReq.Body, "\x1b") || strings.ContainsRune(sentReq.Body, '\u202E') || !sentReq.Sound || sentReq.SoundPath != customWav {
			t.Fatalf("expected sanitized notify request with custom sound path %q, got %+v", customWav, sentReq)
		}
		if sentReq.ActivationURI != "" {
			t.Fatalf("expected empty ActivationURI for non-desktop clientKind, got %q", sentReq.ActivationURI)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for notify dispatcher execution")
	}

	// Read notification_click broadcast off WS client.
	wsCtx, wsCancel := context.WithTimeout(ctx, 2*time.Second)
	defer wsCancel()
	for {
		_, data, err := wsConn.Read(wsCtx)
		if err != nil {
			t.Fatalf("ws read notification_click: %v", err)
		}
		var frame map[string]any
		if json.Unmarshal(data, &frame) == nil && frame["type"] == "notification_click" {
			if frame["thread_id"] != "cx-1" || frame["host_id"] != "local" || frame["decision_id"] != "dec-9" {
				t.Fatalf("unexpected notification_click payload: %+v", frame)
			}
			break
		}
	}
}

func TestWebUINotifyPopulatesActivationURIForDesktop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	gotReq := make(chan notify.Request, 1)
	disp := notify.NewCustomDispatcher(
		func() notify.Capabilities { return notify.Capabilities{NativeOS: true, Backend: "fake"} },
		func(_ context.Context, req notify.Request) error {
			gotReq <- req
			return nil
		},
	)
	srv, err := NewServer(ctx, Config{
		ListenAddr:       "127.0.0.1:0",
		StateDir:         t.TempDir(),
		ConfigDir:        t.TempDir(),
		AssetsDir:        t.TempDir(),
		Workspace:        t.TempDir(),
		ClientKind:       "desktop",
		NotifyDispatcher: disp,
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return nil, supervisor.Endpoint{}, errors.New("offline")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	st := srv.Startup()
	body, _ := json.Marshal(map[string]any{
		"title":       "Orchestrator",
		"body":        "Plan ready",
		"host_id":     "local",
		"orch_run_id": "run-42",
	})
	req, _ := http.NewRequest(http.MethodPost, st.URL+"/api/notify", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+st.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	select {
	case sent := <-gotReq:
		if sent.ActivationURI != "modex://open?host=local&orch_run=run-42" {
			t.Fatalf("unexpected desktop ActivationURI: %q", sent.ActivationURI)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for desktop notify request")
	}
}
