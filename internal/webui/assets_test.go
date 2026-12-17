package webui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestResolveAssetsFSAndEmbeddedFallback(t *testing.T) {
	origEmbed := embeddedWebUIAssets
	t.Cleanup(func() { embeddedWebUIAssets = origEmbed })

	embeddedWebUIAssets = fstest.MapFS{
		"index.html":        {Data: []byte(`<!doctype html><html><body><div id="root">embedded</div></body></html>`)},
		"assets/app.js":     {Data: []byte(`console.log("embedded");`)},
		"assets/app.css":    {Data: []byte(`body{color:#fff}`)},
	}

	// Ensure no accidental local dist/ dir exists under temp cwd/HOME/workspace.
	isolated := t.TempDir()
	t.Setenv("HOME", isolated)
	t.Setenv("USERPROFILE", isolated)
	t.Setenv("MODEX_UI_ASSETS_DIR", "")
	origWD, err := os.Getwd()
	if err == nil {
		_ = os.Chdir(isolated)
		t.Cleanup(func() { _ = os.Chdir(origWD) })
	}

	fsys, desc := resolveAssetsFS("", isolated)
	if fsys == nil || desc != "<embedded>" {
		t.Fatalf("expected embedded assets fallback, got fsys=%v desc=%q", fsys, desc)
	}

	srv := &Server{assetsDir: desc, assetsFS: fsys}

	// Root returns embedded index.html with no-store.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.handleAssets(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), `<div id="root">embedded</div>`) {
		t.Fatalf("root mismatch: code=%d cc=%q body=%q", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}

	// Existing asset serves cleanly.
	recJS := httptest.NewRecorder()
	srv.handleAssets(recJS, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if recJS.Code != http.StatusOK || !strings.Contains(recJS.Body.String(), "embedded") {
		t.Fatalf("asset mismatch: code=%d body=%q", recJS.Code, recJS.Body.String())
	}

	// Extensionless SPA route falls back to index.html; traversal path cannot leak or bypass 404 on missing .js.
	recSPA := httptest.NewRecorder()
	srv.handleAssets(recSPA, httptest.NewRequest(http.MethodGet, "/sessions/abc123", nil))
	if recSPA.Code != http.StatusOK || !strings.Contains(recSPA.Body.String(), `<div id="root">embedded</div>`) {
		t.Fatalf("SPA fallback mismatch: code=%d body=%q", recSPA.Code, recSPA.Body.String())
	}

	recMissing := httptest.NewRecorder()
	srv.handleAssets(recMissing, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing asset, got %d", recMissing.Code)
	}

	recTrav := httptest.NewRecorder()
	srv.handleAssets(recTrav, httptest.NewRequest(http.MethodGet, "/../../etc/passwd.txt", nil))
	if recTrav.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on traversal file extension path, got %d", recTrav.Code)
	}

	// External --assets-dir overrides embedded assets when present on disk.
	diskDir := filepath.Join(isolated, "disk-ui")
	if err := os.MkdirAll(diskDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(diskDir, "index.html"), []byte(`<div id="root">disk-override</div>`), 0644); err != nil {
		t.Fatal(err)
	}
	diskFS, diskDesc := resolveAssetsFS(diskDir, isolated)
	if diskFS == nil || diskDesc != diskDir {
		t.Fatalf("expected disk dir %q to override embedded, got %q", diskDir, diskDesc)
	}
	diskSrv := &Server{assetsDir: diskDesc, assetsFS: diskFS}
	recDisk := httptest.NewRecorder()
	diskSrv.handleAssets(recDisk, httptest.NewRequest(http.MethodGet, "/", nil))
	if recDisk.Code != http.StatusOK || !strings.Contains(recDisk.Body.String(), "disk-override") {
		t.Fatalf("expected disk override body, got code=%d body=%q", recDisk.Code, recDisk.Body.String())
	}

	// Verify Server with no assets anywhere renders friendly fallback page cleanly.
	embeddedWebUIAssets = nil
	nilFS, nilDesc := resolveAssetsFS("", isolated)
	if nilFS != nil || nilDesc != "" {
		t.Fatalf("expected empty assets when neither disk nor embed exists, got %v %q", nilFS, nilDesc)
	}
	emptySrv := &Server{}
	recEmpty := httptest.NewRecorder()
	emptySrv.handleAssets(recEmpty, httptest.NewRequest(http.MethodGet, "/", nil))
	rawEmpty, _ := io.ReadAll(recEmpty.Result().Body)
	if recEmpty.Code != http.StatusOK || !strings.Contains(string(rawEmpty), "Modex UI assets not built yet") {
		t.Fatalf("expected fallback HTML when no assets exist, got code=%d body=%q", recEmpty.Code, string(rawEmpty))
	}
	_ = context.Background()
}
