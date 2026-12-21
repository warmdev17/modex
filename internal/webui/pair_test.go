package webui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/pair"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestWebUIPairStartExchangeCancelAndAuth(t *testing.T) {
	testPin := "SHA256:" + base64.RawStdEncoding.EncodeToString(sha256.New().Sum(nil))
	var installedKey, installedDevice string

	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   t.TempDir(),
		ConfigDir:  t.TempDir(),
		Workspace:  t.TempDir(),
		PairDeps: &PairDeps{
			GOOS:           "linux",
			Hostname:       func() (string, error) { return "devbox", nil },
			UserHomeDir:    func() (string, error) { return t.TempDir(), nil },
			CurrentSSHUser: func() string { return "warmdev" },
			DetectHostIPs: func(override string) (string, []string, error) {
				if override != "" {
					return override, nil, nil
				}
				return "127.0.0.1", nil, nil
			},
			DetectSSHHostPin: func(string) string { return testPin },
			InstallKey: func(rawPublicKey, deviceName string) (pair.KeyInstallResult, error) {
				installedKey = rawPublicKey
				installedDevice = deviceName
				return pair.KeyInstallResult{
					AuthorizedKeysPath: "/tmp/authorized_keys",
					KeyFingerprint:     "SHA256:testfp",
				}, nil
			},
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
	doJSON := func(method, path string, body any, auth bool) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req, err := http.NewRequest(method, info.URL+path, &buf)
		if err != nil {
			t.Fatal(err)
		}
		if auth {
			req.Header.Set("Authorization", "Bearer "+info.Token)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Unauthenticated requests rejected with 401.
	resp := doJSON(http.MethodPost, "/api/pair/start", map[string]any{}, false)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// 2. Start pairing session and verify SVG QR + URI returned.
	resp = doJSON(http.MethodPost, "/api/pair/start", map[string]any{"host": "127.0.0.1", "ttl_seconds": 60}, true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on pair start, got %d", resp.StatusCode)
	}
	var started PairStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&started); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if started.Status != "waiting" || started.Mode != "key_exchange" {
		t.Fatalf("unexpected started status: %+v", started)
	}
	if !strings.HasPrefix(started.URI, "modex://pair/v1?") || !strings.HasPrefix(started.QRSVG, "<svg ") {
		t.Fatalf("expected modex://pair URI and SVG QR, got uri=%q svgLen=%d", started.URI, len(started.QRSVG))
	}
	if started.Payload == nil || started.Payload.PairPort <= 0 || started.Payload.Token == "" {
		t.Fatalf("expected exchange port and token in payload: %+v", started.Payload)
	}

	// 3. Simulate phone POST /v1/pair over TLS directly against the ephemeral server.
	phoneClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		Timeout: 5 * time.Second,
	}
	pairBody, _ := json.Marshal(map[string]any{
		"token":       started.Payload.Token,
		"public_key":  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGpiPYCSQsbPZciLKUUXIv/ZJ8oiFeJm5RhRcZ6NjAqM phone",
		"device_name": "Pixel 9",
	})
	phoneURL := fmt.Sprintf("https://127.0.0.1:%d/v1/pair", started.Payload.PairPort)
	phoneResp, err := phoneClient.Post(phoneURL, "application/json", bytes.NewReader(pairBody))
	if err != nil {
		t.Fatalf("phone POST /v1/pair failed: %v", err)
	}
	_ = phoneResp.Body.Close()
	if phoneResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from ephemeral pair server, got %d", phoneResp.StatusCode)
	}

	// 4. Status transitions to paired and clears URI/QR SVG.
	var paired PairStatusResponse
	waitForCondition(t, 3*time.Second, func() bool {
		r := doJSON(http.MethodGet, "/api/pair/status", nil, true)
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&paired)
		return paired.Status == "paired"
	}, "expected pair status to transition to paired")
	if paired.URI != "" || paired.QRSVG != "" {
		t.Fatalf("expected URI and QRSVG cleared after pairing, got uri=%q svgLen=%d", paired.URI, len(paired.QRSVG))
	}
	if paired.Result == nil || paired.Result.DeviceName != "Pixel 9" || paired.Result.KeyFingerprint != "SHA256:testfp" {
		t.Fatalf("unexpected pair result: %+v", paired.Result)
	}
	if installedDevice != "Pixel 9" || !strings.HasPrefix(installedKey, "ssh-ed25519 ") {
		t.Fatalf("unexpected installed key/device: %q %q", installedDevice, installedKey)
	}

	// 5. Cancel flow works cleanly.
	resp = doJSON(http.MethodPost, "/api/pair/start", map[string]any{"host": "127.0.0.1", "ttl_seconds": 60}, true)
	_ = resp.Body.Close()
	resp = doJSON(http.MethodPost, "/api/pair/cancel", nil, true)
	var cancelled PairStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&cancelled); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if cancelled.Status != "cancelled" || cancelled.URI != "" || cancelled.QRSVG != "" {
		t.Fatalf("unexpected cancelled status: %+v", cancelled)
	}

	// 6. Remote active host returns 409 Conflict.
	srv.hubMu.Lock()
	srv.activeHostID = "remote-vps"
	srv.hubMu.Unlock()
	resp = doJSON(http.MethodPost, "/api/pair/start", map[string]any{}, true)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on remote host, got %d", resp.StatusCode)
	}
}
