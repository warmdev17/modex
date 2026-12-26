package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestWebUIConfigEndpointsAuthMergeSizeLimitAndReset(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfgDir := t.TempDir()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fakeHub := newFakeHubConn("inst-cfg")
	defer fakeHub.Close()

	srv, err := NewServer(ctx, Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		ConfigDir:  cfgDir,
		AssetsDir:  t.TempDir(),
		Workspace:  t.TempDir(),
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return fakeHub, supervisor.Endpoint{Instance: "inst-cfg"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	st := srv.Startup()
	client := &http.Client{}

	// 1. Auth required.
	resp, err := client.Get(st.URL + "/api/config")
	if err != nil {
		t.Fatalf("unauthed GET /api/config: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %d", resp.StatusCode)
	}

	authedReq := func(method, path string, body []byte) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, st.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+st.Token)
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		r, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return r
	}

	// 2. Initial GET returns defaults with non-existent flags.
	rGet := authedReq(http.MethodGet, "/api/config", nil)
	defer rGet.Body.Close()
	if rGet.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/config status=%d", rGet.StatusCode)
	}
	var initial clientconfig.Bundle
	if err := json.NewDecoder(rGet.Body).Decode(&initial); err != nil {
		t.Fatalf("decode initial bundle: %v", err)
	}
	if initial.ConfigDir != cfgDir || initial.SharedExists || initial.DesktopExists || initial.TUIExists {
		t.Fatalf("unexpected initial bundle: %+v", initial)
	}

	// Seed tui.json separately and verify PUT /api/config preserves it untouched.
	seedTUI := clientconfig.DefaultTUIConfig()
	seedTUI.TransparentPrompt = true
	if _, err := clientconfig.NewStore(cfgDir).SaveTUI(seedTUI); err != nil {
		t.Fatalf("seed tui.json: %v", err)
	}

	// 3. Partial PUT merges shared + desktop without clobbering extra desktop fields or tui.json.
	patch1 := []byte(`{"shared":{"dark_theme":"dracula","accent":"cyan"},"desktop":{"zoom":115,"chat_width":"full"}}`)
	rPut1 := authedReq(http.MethodPut, "/api/config", patch1)
	defer rPut1.Body.Close()
	if rPut1.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/config status=%d", rPut1.StatusCode)
	}
	var after1 clientconfig.Bundle
	if err := json.NewDecoder(rPut1.Body).Decode(&after1); err != nil {
		t.Fatalf("decode after1: %v", err)
	}
	if !after1.SharedExists || !after1.DesktopExists || !after1.TUIExists {
		t.Fatalf("expected all 3 config exists flags true, got %+v", after1)
	}
	if after1.Shared.DarkTheme != "dracula" || after1.Shared.Accent != "cyan" || after1.Desktop.Zoom != 115 || after1.Desktop.ChatWidth != "full" {
		t.Fatalf("unexpected merged values: %+v", after1)
	}

	// Second partial desktop update leaves zoom & chat_width untouched.
	patch2 := []byte(`{"desktop":{"sidebar_open":false}}`)
	rPut2 := authedReq(http.MethodPut, "/api/config", patch2)
	defer rPut2.Body.Close()
	var after2 clientconfig.Bundle
	if err := json.NewDecoder(rPut2.Body).Decode(&after2); err != nil {
		t.Fatalf("decode after2: %v", err)
	}
	if after2.Desktop.Zoom != 115 || after2.Desktop.ChatWidth != "full" || after2.Desktop.SidebarOpen {
		t.Fatalf("partial desktop PUT clobbered existing fields: %+v", after2.Desktop)
	}
	if !after2.TUI.TransparentPrompt {
		t.Fatal("PUT /api/config modified tui.json unexpectedly")
	}

	// 4b. CORS preflight from Tauri origin allows PUT /api/config.
	preReq, err := http.NewRequest(http.MethodOptions, st.URL+"/api/config", nil)
	if err != nil {
		t.Fatalf("Options NewRequest: %v", err)
	}
	preReq.Header.Set("Origin", "tauri://localhost")
	preReq.Header.Set("Access-Control-Request-Method", http.MethodPut)
	preReq.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type")
	rOpt, err := client.Do(preReq)
	if err != nil {
		t.Fatalf("OPTIONS /api/config: %v", err)
	}
	rOpt.Body.Close()
	if rOpt.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 preflight, got %d", rOpt.StatusCode)
	}
	if allowMethods := rOpt.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(allowMethods, "PUT") {
		t.Fatalf("expected PUT in Access-Control-Allow-Methods, got %q", allowMethods)
	}

	// 4c. Atomic validation: non-object patch & mixed valid shared + invalid desktop leave config.json unchanged.
	rNonObj := authedReq(http.MethodPut, "/api/config", []byte(`{"shared":[]}`))
	rNonObj.Body.Close()
	if rNonObj.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-object shared patch, got %d", rNonObj.StatusCode)
	}
	rMixedBad := authedReq(http.MethodPut, "/api/config", []byte(`{"shared":{"accent":"red"},"desktop":"not-an-object"}`))
	rMixedBad.Body.Close()
	if rMixedBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed desktop patch, got %d", rMixedBad.StatusCode)
	}
	if b := clientconfig.NewStore(cfgDir).LoadBundle(); b.Shared.Accent != "cyan" {
		t.Fatalf("expected atomic rollback leaving accent cyan, got %q", b.Shared.Accent)
	}

	// 4. Size limit > 64 KiB rejected.
	tooBig := []byte(`{"shared":{"dark_theme":"` + strings.Repeat("a", maxConfigBodyBytes+100) + `"}}`)
	rBig := authedReq(http.MethodPut, "/api/config", tooBig)
	rBig.Body.Close()
	if rBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized config body, got %d", rBig.StatusCode)
	}

	// 5. Scoped reset works cleanly.
	rReset := authedReq(http.MethodPost, "/api/config/reset", []byte(`{"scope":"shared"}`))
	defer rReset.Body.Close()
	if rReset.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/config/reset status=%d", rReset.StatusCode)
	}
	var afterReset clientconfig.Bundle
	if err := json.NewDecoder(rReset.Body).Decode(&afterReset); err != nil {
		t.Fatalf("decode afterReset: %v", err)
	}
	if afterReset.Shared.DarkTheme != "catppuccin-mocha" || afterReset.Desktop.Zoom != 115 {
		t.Fatalf("shared reset failed or disturbed desktop: shared=%+v desktop=%+v", afterReset.Shared, afterReset.Desktop)
	}

	// 6. Invalid reset scope returns 400, desktop/all resets restore defaults.
	rBadReset := authedReq(http.MethodPost, "/api/config/reset", []byte(`{"scope":"bogus"}`))
	rBadReset.Body.Close()
	if rBadReset.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for bogus reset scope, got %d", rBadReset.StatusCode)
	}
	rDeskReset := authedReq(http.MethodPost, "/api/config/reset", []byte(`{"scope":"desktop"}`))
	defer rDeskReset.Body.Close()
	if rDeskReset.StatusCode != http.StatusOK {
		t.Fatalf("POST desktop reset status=%d", rDeskReset.StatusCode)
	}
	var afterDesk clientconfig.Bundle
	if err := json.NewDecoder(rDeskReset.Body).Decode(&afterDesk); err != nil {
		t.Fatalf("decode afterDesk: %v", err)
	}
	if afterDesk.Desktop.Zoom != 100 || !afterDesk.Desktop.SidebarOpen {
		t.Fatalf("desktop reset failed: %+v", afterDesk.Desktop)
	}
}

func TestWebUINotificationSoundEndpointsUploadStreamValidationAndCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfgDir := t.TempDir()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fakeHub := newFakeHubConn("inst-sound")
	defer fakeHub.Close()

	srv, err := NewServer(ctx, Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		ConfigDir:  cfgDir,
		AssetsDir:  t.TempDir(),
		Workspace:  t.TempDir(),
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return fakeHub, supervisor.Endpoint{Instance: "inst-sound"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	st := srv.Startup()
	client := &http.Client{}

	// 1. Auth required for GET and POST.
	if r, err := client.Get(st.URL + "/api/config/notification-sound"); err != nil {
		t.Fatal(err)
	} else {
		_ = r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on unauthed GET, got %d", r.StatusCode)
		}
	}
	if r, err := client.Post(st.URL+"/api/config/notification-sound", "audio/wav", bytes.NewReader([]byte("RIFF"))); err != nil {
		t.Fatal(err)
	} else {
		_ = r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on unauthed POST, got %d", r.StatusCode)
		}
	}

	doReq := func(method, path string, body []byte, headers map[string]string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, st.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+st.Token)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 2. GET with no custom sound returns 404.
	rNone := doReq(http.MethodGet, "/api/config/notification-sound", nil, nil)
	_ = rNone.Body.Close()
	if rNone.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when unconfigured, got %d", rNone.StatusCode)
	}

	// 3. Reject unsupported extension and >10 MiB payload.
	rBadExt := doReq(http.MethodPost, "/api/config/notification-sound", []byte("hi"), map[string]string{
		"X-Modex-Filename": "script.sh",
		"Content-Type":     "text/plain",
	})
	_ = rBadExt.Body.Close()
	if rBadExt.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported extension, got %d", rBadExt.StatusCode)
	}
	oversized := make([]byte, 10*1024*1024+1)
	rBig := doReq(http.MethodPost, "/api/config/notification-sound", oversized, map[string]string{
		"X-Modex-Filename": "huge.wav",
		"Content-Type":     "audio/wav",
	})
	_ = rBig.Body.Close()
	if rBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >10 MiB upload, got %d", rBig.StatusCode)
	}

	// 4. Upload valid .wav and stream it back with nosniff + audio/wav.
	wavBytes := []byte("RIFFfakewavpayload")
	rUp := doReq(http.MethodPost, "/api/config/notification-sound", wavBytes, map[string]string{
		"X-Modex-Filename": "noti.wav",
		"Content-Type":     "audio/wav",
	})
	if rUp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 uploading wav, got %d", rUp.StatusCode)
	}
	var uploadedBundle clientconfig.Bundle
	if err := json.NewDecoder(rUp.Body).Decode(&uploadedBundle); err != nil {
		t.Fatal(err)
	}
	_ = rUp.Body.Close()
	managedPath := uploadedBundle.Shared.Notifications.CustomSoundPath
	if !strings.HasSuffix(managedPath, filepath.Join("sounds", "custom.wav")) {
		t.Fatalf("expected managed path under sounds/custom.wav, got %q", managedPath)
	}

	rGet := doReq(http.MethodGet, "/api/config/notification-sound?path=/etc/passwd", nil, nil)
	if rGet.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 streaming custom sound, got %d", rGet.StatusCode)
	}
	if ct := rGet.Header.Get("Content-Type"); ct != "audio/wav" {
		t.Fatalf("expected Content-Type audio/wav, got %q", ct)
	}
	if nosniff := rGet.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options nosniff, got %q", nosniff)
	}
	var streamed bytes.Buffer
	_, _ = streamed.ReadFrom(rGet.Body)
	_ = rGet.Body.Close()
	if !bytes.Equal(streamed.Bytes(), wavBytes) {
		t.Fatalf("streamed bytes mismatch: got %q want %q", streamed.Bytes(), wavBytes)
	}

	// 5. Clearing custom_sound_path removes managed file.
	rClear := doReq(http.MethodPut, "/api/config", []byte(`{"shared":{"notifications":{"custom_sound_path":""}}}`), map[string]string{
		"Content-Type": "application/json",
	})
	_ = rClear.Body.Close()
	if rClear.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 clearing custom sound, got %d", rClear.StatusCode)
	}
	if _, err := os.Stat(managedPath); !os.IsNotExist(err) {
		t.Fatalf("expected managed sound removed on clear, stat err=%v", err)
	}

	// 6. Clearing an external path must NEVER delete the external file.
	extFile := filepath.Join(t.TempDir(), "user-noti.wav")
	if err := os.WriteFile(extFile, wavBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	setExt, _ := json.Marshal(map[string]any{"shared": map[string]any{"notifications": map[string]any{"custom_sound_path": extFile}}})
	rSetExt := doReq(http.MethodPut, "/api/config", setExt, map[string]string{"Content-Type": "application/json"})
	_ = rSetExt.Body.Close()
	rClearExt := doReq(http.MethodPut, "/api/config", []byte(`{"shared":{"notifications":{"custom_sound_path":""}}}`), map[string]string{"Content-Type": "application/json"})
	_ = rClearExt.Body.Close()
	if _, err := os.Stat(extFile); err != nil {
		t.Fatalf("external custom sound file must not be deleted on clear, err=%v", err)
	}
}
