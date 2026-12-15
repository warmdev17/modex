package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func buildTestTarGz(t *testing.T, entries []struct {
	name string
	body string
	typ  byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0755,
			Size:     int64(len(e.body)),
			Typeflag: e.typ,
		}
		if e.typ == 0 {
			hdr.Typeflag = tar.TypeReg
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildTestZip(t *testing.T, entries []struct {
	name string
	body string
	mode os.FileMode
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		mode := e.mode
		if mode == 0 {
			mode = 0755
		}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestVersionComparisonAndAssetNames(t *testing.T) {
	if got := ExtractVersion("modex-host 0.1.0-dev.94 (abc123)"); got != "v0.1.0-dev.94" {
		t.Fatalf("ExtractVersion=%q", got)
	}
	if got := ExtractVersion("modex dev (unknown)"); got != "dev" {
		t.Fatalf("ExtractVersion dev=%q", got)
	}
	if CompareVersions("v0.1.0-dev.100", "v0.1.0-dev.99") <= 0 {
		t.Fatal("expected numeric prerelease dev.100 > dev.99")
	}
	if CompareVersions("v0.1.0", "v0.1.0-dev.99") <= 0 {
		t.Fatal("expected stable v0.1.0 > v0.1.0-dev.99")
	}
	if CompareVersions("v0.1.0-dev.1", "dev") <= 0 {
		t.Fatal("expected release > dev")
	}
	name, err := AssetName("v0.1.0-dev.95", "windows", "arm64")
	if err != nil || name != "modex_0.1.0-dev.95_windows_arm64.zip" {
		t.Fatalf("AssetName=%q err=%v", name, err)
	}
	if _, err := AssetName("bad tag", "linux", "amd64"); err == nil {
		t.Fatal("expected invalid tag rejection")
	}
}

func TestCheckAndApplyOverVerifiedTLSAndRollbackOnBadBinary(t *testing.T) {
	archiveBytes := buildTestTarGz(t, []struct {
		name string
		body string
		typ  byte
	}{
		{name: "README.md", body: "readme"},
		{name: "modex", body: "#!/bin/sh\necho modex 0.1.0-dev.95\n"},
		{name: "modex-host", body: "#!/bin/sh\necho modex-host 0.1.0-dev.95\n"},
	})
	sumBytes := sha256.Sum256(archiveBytes)
	sumHex := hex.EncodeToString(sumBytes[:])
	asset := "modex_0.1.0-dev.95_linux_amd64.tar.gz"
	badArchive := false

	mux := http.NewServeMux()
	mux.HandleFunc("/releases", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]githubRelease{
			{TagName: "v0.1.0-dev.99", Draft: true, Assets: []githubReleaseAsset{{Name: "modex_0.1.0-dev.99_linux_amd64.tar.gz"}, {Name: "checksums.txt"}}},
			{
				TagName:     "v0.1.0-dev.95",
				Prerelease:  true,
				HTMLURL:     "https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.95",
				PublishedAt: "2026-12-15T14:00:00Z",
				Body:        "Self-update support",
				Assets: []githubReleaseAsset{
					{Name: asset, Size: int64(len(archiveBytes))},
					{Name: "SHA256SUMS.txt", Size: 128},
				},
			},
		})
	})
	mux.HandleFunc("/dl/v0.1.0-dev.95/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/dl/v0.1.0-dev.95/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sumHex + "  " + asset + "\n"))
	})
	mux.HandleFunc("/dl/v0.1.0-dev.95/"+asset, func(w http.ResponseWriter, r *http.Request) {
		if badArchive {
			_, _ = w.Write([]byte("tampered"))
			return
		}
		_, _ = w.Write(archiveBytes)
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	// Check skips draft v0.1.0-dev.99 and finds v0.1.0-dev.95.
	chk, err := Check(context.Background(), CheckOptions{
		CurrentVersion: "0.1.0-dev.94",
		GOOS:           "linux",
		GOARCH:         "amd64",
		ReleasesAPI:    srv.URL + "/releases",
		DownloadBase:   srv.URL + "/dl",
		HTTPClient:     srv.Client(),
	})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !chk.UpdateAvailable || chk.LatestVersion != "v0.1.0-dev.95" || !chk.ReloadSupported {
		t.Fatalf("unexpected CheckResult: %+v", chk)
	}

	installDir := t.TempDir()
	oldClient := filepath.Join(installDir, "modex")
	oldHost := filepath.Join(installDir, "modex-host")
	_ = os.WriteFile(oldClient, []byte("old-client"), 0755)
	_ = os.WriteFile(oldHost, []byte("old-host"), 0755)

	// 1. Tampered archive checksum mismatch leaves old binaries untouched.
	badArchive = true
	if _, err := Apply(context.Background(), ApplyOptions{
		CurrentVersion: "0.1.0-dev.94",
		InstallDir:     installDir,
		GOOS:           "linux",
		GOARCH:         "amd64",
		ReleasesAPI:    srv.URL + "/releases",
		DownloadBase:   srv.URL + "/dl",
		HTTPClient:     srv.Client(),
		VerifyBinary:   func(context.Context, string) error { return nil },
	}); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}
	badArchive = false

	// 2. Failing pre-swap binary verification preserves old binaries.
	if _, err := Apply(context.Background(), ApplyOptions{
		CurrentVersion: "0.1.0-dev.94",
		InstallDir:     installDir,
		GOOS:           "linux",
		GOARCH:         "amd64",
		ReleasesAPI:    srv.URL + "/releases",
		DownloadBase:   srv.URL + "/dl",
		HTTPClient:     srv.Client(),
		VerifyBinary:   func(context.Context, string) error { return errors.New("bad exec") },
	}); err == nil {
		t.Fatal("expected VerifyBinary error")
	}
	if raw, _ := os.ReadFile(oldHost); string(raw) != "old-host" {
		t.Fatalf("old-host was overwritten on failed verify: %q", raw)
	}

	// 3. Valid update replaces both binaries atomically and leaves no leftover stage/bak files.
	res, err := Apply(context.Background(), ApplyOptions{
		CurrentVersion: "0.1.0-dev.94",
		InstallDir:     installDir,
		GOOS:           "linux",
		GOARCH:         "amd64",
		ReleasesAPI:    srv.URL + "/releases",
		DownloadBase:   srv.URL + "/dl",
		HTTPClient:     srv.Client(),
		VerifyBinary:   func(context.Context, string) error { return nil },
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !res.Updated || res.SHA256 != sumHex || res.TargetVersion != "v0.1.0-dev.95" {
		t.Fatalf("unexpected ApplyResult: %+v", res)
	}
	entries, _ := os.ReadDir(installDir)
	if len(entries) != 2 {
		t.Fatalf("expected only 2 binaries in installDir, got %d", len(entries))
	}
}

func TestArchiveSecurityAndHTTPSRedirectGuard(t *testing.T) {
	// Reject symlinks and traversal entries in tar.gz and zip.
	dir := t.TempDir()
	badTar := filepath.Join(dir, "bad.tar.gz")
	_ = os.WriteFile(badTar, buildTestTarGz(t, []struct {
		name string
		body string
		typ  byte
	}{
		{name: "../modex", body: "x", typ: tar.TypeReg},
		{name: "modex-host", body: "x", typ: tar.TypeSymlink},
	}), 0600)
	if err := extractTarGzBinaries(badTar, dir, "modex", "modex-host"); err == nil {
		t.Fatal("expected tar symlink/traversal error")
	}

	badZip := filepath.Join(dir, "bad.zip")
	_ = os.WriteFile(badZip, buildTestZip(t, []struct {
		name string
		body string
		mode os.FileMode
	}{
		{name: "../modex.exe", body: "x", mode: 0755},
		{name: "modex-host.exe", body: "/etc/passwd", mode: os.ModeSymlink | 0777},
	}), 0600)
	if err := extractZipBinaries(badZip, dir, "modex.exe", "modex-host.exe"); err == nil {
		t.Fatal("expected zip symlink/traversal error")
	}

	// Redirect from HTTPS -> HTTP must be rejected cleanly.
	httpPlain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("insecure"))
	}))
	defer httpPlain.Close()
	httpsRedir := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpPlain.URL+"/asset", http.StatusFound)
	}))
	defer httpsRedir.Close()

	client := newSecureHTTPClient(httpsRedir.Client())
	if _, err := httpsFetchBytes(context.Background(), client, httpsRedir.URL, 1024, ""); err == nil || !strings.Contains(err.Error(), "non-HTTPS redirect") {
		t.Fatalf("expected non-HTTPS redirect rejection, got %v", err)
	}

	if _, err := ParseChecksumForAsset([]byte("deadbeef modex.tar.gz\n"), "modex.tar.gz"); err == nil {
		t.Fatal("expected invalid checksum length error")
	}
}

func TestApplyLockContentionStaleRecoveryAndNonWritableDir(t *testing.T) {
	installDir := t.TempDir()
	lockPath := filepath.Join(installDir, ".modex-upgrade.lock")
	if err := os.WriteFile(lockPath, []byte("pid=999999\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// Fresh lock held by another process (CLI modex upgrade or concurrent host/update/apply) blocks Apply cleanly.
	_, err := Apply(context.Background(), ApplyOptions{
		CurrentVersion: "v0.1.0-dev.94",
		Version:        "v0.1.0-dev.94",
		InstallDir:     installDir,
	})
	if err == nil || !strings.Contains(err.Error(), "already in progress") {
		t.Fatalf("expected active lock error, got %v", err)
	}

	// Stale non-symlink lock (> 10m old) is recovered cleanly before version short-circuit.
	res, err := Apply(context.Background(), ApplyOptions{
		CurrentVersion: "v0.1.0-dev.94",
		Version:        "v0.1.0-dev.94",
		InstallDir:     installDir,
		Now:            func() time.Time { return time.Now().Add(staleUpgradeLockAge + time.Minute) },
	})
	if err != nil {
		t.Fatalf("expected stale lock recovery, got %v", err)
	}
	if res.Updated || res.TargetVersion != "v0.1.0-dev.94" {
		t.Fatalf("unexpected result after stale lock recovery: %+v", res)
	}
	if _, statErr := os.Stat(lockPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected upgrade lock removed on return, got err=%v", statErr)
	}

	// Invalid/file installDir fails in prepareWritableInstallDir before lock or network calls on every OS.
	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, fileErr := Apply(context.Background(), ApplyOptions{
		CurrentVersion: "v0.1.0-dev.94",
		Version:        "v0.1.0-dev.95",
		InstallDir:     notADir,
		DownloadBase:   "https://127.0.0.1.invalid",
	}); fileErr == nil || !strings.Contains(fileErr.Error(), "not a directory") {
		t.Fatalf("expected not-a-directory error, got %v", fileErr)
	}

	// Non-writable installDir fails in prepareWritableInstallDir with --prefix guidance before creating lock (Unix POSIX mode bits).
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		roDir := filepath.Join(t.TempDir(), "ro-bin")
		if err := os.MkdirAll(roDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(roDir, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0755) })
		_, roErr := Apply(context.Background(), ApplyOptions{
			CurrentVersion: "v0.1.0-dev.94",
			Version:        "v0.1.0-dev.95",
			InstallDir:     roDir,
			DownloadBase:   "https://127.0.0.1.invalid",
		})
		if roErr == nil || !strings.Contains(roErr.Error(), "not writable") || !strings.Contains(roErr.Error(), "--prefix") {
			t.Fatalf("expected actionable non-writable error, got %v", roErr)
		}
	}
}
