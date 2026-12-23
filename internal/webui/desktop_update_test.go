package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/selfupdate"
)

func TestDesktopUpdateEndpointsAuthCacheAndSingleFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := NewServer(ctx, Config{
		Workspace:  t.TempDir(),
		StateDir:   t.TempDir(),
		ConfigDir:  t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	srv.versionStr = "0.1.0-dev.113 (eb836c1)"
	var checks atomic.Int32
	srv.desktopCheckFn = func(_ context.Context, opts selfupdate.DesktopCheckOptions) (selfupdate.DesktopCheckResult, error) {
		checks.Add(1)
		return selfupdate.DesktopCheckResult{
			CurrentVersion:   "v0.1.0-dev.113",
			LatestVersion:    "v0.1.0-dev.114",
			UpdateAvailable:  true,
			Supported:        true,
			Platform:         "linux/amd64",
			AvailableFormats: []string{"deb", "rpm", "tar.gz"},
			SelectedFormat:   opts.Format,
			AssetName:        "modex-desktop_0.1.0-dev.114_linux_amd64.deb",
			ReleaseURL:       "https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.114",
		}, nil
	}

	started := make(chan struct{})
	release := make(chan struct{})
	srv.desktopDownloadFn = func(_ context.Context, opts selfupdate.DesktopDownloadOptions) (selfupdate.DesktopDownloadResult, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-release
		return selfupdate.DesktopDownloadResult{
			Version:     opts.Version,
			Format:      opts.Format,
			AssetName:   "modex-desktop_0.1.0-dev.114_linux_amd64.deb",
			FilePath:    "/tmp/modex-desktop_0.1.0-dev.114_linux_amd64.deb",
			SHA256:      "abc123",
			Size:        42,
			InstallHint: "Install with dpkg",
		}, nil
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	authHeader := "Bearer " + srv.token
	baseURL := srv.Startup().URL

	// Unauthenticated check rejected.
	resp, err := http.Get(baseURL + "/api/desktop/update/check")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", resp.StatusCode)
	}

	// Authenticated check caches per format; force=1 refreshes.
	doCheck := func(q string) selfupdate.DesktopCheckResult {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/desktop/update/check"+q, nil)
		req.Header.Set("Authorization", authHeader)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("check %s status=%d", q, r.StatusCode)
		}
		var out selfupdate.DesktopCheckResult
		if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	c1 := doCheck("?format=deb")
	c2 := doCheck("?format=deb")
	if checks.Load() != 1 || c1.LatestVersion != "v0.1.0-dev.114" || c2.SelectedFormat != "deb" {
		t.Fatalf("expected cached check=1, got %d", checks.Load())
	}
	_ = doCheck("?format=deb&force=1")
	if checks.Load() != 2 {
		t.Fatalf("expected force=1 check=2, got %d", checks.Load())
	}

	// Unknown format is rejected with 400 instead of bloating the cache map.
	invalidFmtReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/desktop/update/check?format=exe_evil", nil)
	invalidFmtReq.Header.Set("Authorization", authHeader)
	invalidFmtResp, err := http.DefaultClient.Do(invalidFmtReq)
	if err != nil {
		t.Fatal(err)
	}
	invalidFmtResp.Body.Close()
	if invalidFmtResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid format, got %d", invalidFmtResp.StatusCode)
	}

	// Unauthenticated download rejected.
	unauthDlReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/desktop/update/download", bytes.NewBufferString(`{"version":"v0.1.0-dev.114","format":"deb"}`))
	unauthDlResp, err := http.DefaultClient.Do(unauthDlReq)
	if err != nil {
		t.Fatal(err)
	}
	unauthDlResp.Body.Close()
	if unauthDlResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauth download, got %d", unauthDlResp.StatusCode)
	}

	// Invalid tag returns 400.
	badReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/desktop/update/download", bytes.NewBufferString(`{"version":"../bad"}`))
	badReq.Header.Set("Authorization", authHeader)
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid tag, got %d", badResp.StatusCode)
	}

	// Single-flight guard returns 409 for concurrent download.
	done := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/desktop/update/download", bytes.NewBufferString(`{"version":"v0.1.0-dev.114","format":"deb"}`))
		req.Header.Set("Authorization", authHeader)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- 0
			return
		}
		defer r.Body.Close()
		done <- r.StatusCode
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first download did not start")
	}

	conflictReq := httptest.NewRequest(http.MethodPost, "/api/desktop/update/download", bytes.NewBufferString(`{"version":"v0.1.0-dev.114","format":"deb"}`))
	conflictRec := httptest.NewRecorder()
	srv.handleDesktopUpdateDownload(conflictRec, conflictReq)
	if conflictRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on concurrent download, got %d", conflictRec.Code)
	}

	close(release)
	if code := <-done; code != http.StatusOK {
		t.Fatalf("expected first download 200, got %d", code)
	}
}
