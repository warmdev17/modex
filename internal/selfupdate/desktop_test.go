package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func httpResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestDesktopFormatsAndAssetNames(t *testing.T) {
	if got := DesktopFormatsForPlatform("linux", "amd64"); len(got) != 3 || got[0] != "deb" || got[1] != "rpm" || got[2] != "tar.gz" {
		t.Fatalf("unexpected linux/amd64 formats: %v", got)
	}
	if got := DesktopFormatsForPlatform("darwin", "arm64"); len(got) != 1 || got[0] != "dmg" {
		t.Fatalf("unexpected darwin/arm64 formats: %v", got)
	}
	if got := DesktopFormatsForPlatform("windows", "amd64"); len(got) != 1 || got[0] != "exe" {
		t.Fatalf("unexpected windows/amd64 formats: %v", got)
	}
	if got := DesktopFormatsForPlatform("linux", "arm64"); len(got) != 0 {
		t.Fatalf("expected nil for linux/arm64, got %v", got)
	}

	cases := []struct {
		tag, goos, goarch, format, want string
	}{
		{"v0.1.0-dev.113", "linux", "amd64", "deb", "modex-desktop_0.1.0-dev.113_linux_amd64.deb"},
		{"v0.1.0-dev.113", "linux", "amd64", "rpm", "modex-desktop_0.1.0-dev.113_linux_amd64.rpm"},
		{"v0.1.0-dev.113", "linux", "amd64", "", "modex-desktop_0.1.0-dev.113_linux_amd64.tar.gz"},
		{"v0.1.0-dev.113", "darwin", "arm64", "", "modex-desktop_0.1.0-dev.113_darwin_arm64.dmg"},
		{"v0.1.0-dev.113", "windows", "amd64", "", "modex-desktop_0.1.0-dev.113_windows_amd64-setup.exe"},
	}
	for _, tc := range cases {
		got, err := DesktopAssetName(tc.tag, tc.goos, tc.goarch, tc.format)
		if err != nil || got != tc.want {
			t.Fatalf("DesktopAssetName(%q,%q,%q,%q) = (%q,%v), want %q", tc.tag, tc.goos, tc.goarch, tc.format, got, err, tc.want)
		}
	}
	if _, err := DesktopAssetName("bad-tag", "linux", "amd64", "deb"); err == nil {
		t.Fatal("expected error for invalid tag")
	}
}

func TestCheckDesktopModes(t *testing.T) {
	releases := []githubRelease{
		{
			TagName:     "v0.1.0-dev.114",
			Prerelease:  true,
			HTMLURL:     "https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.114",
			PublishedAt: "2026-12-23T14:00:00Z",
			Body:        "Desktop auto updater release",
			Assets: []githubReleaseAsset{
				{Name: "modex-desktop_0.1.0-dev.114_linux_amd64.deb", Size: 12345},
				{Name: "modex-desktop_0.1.0-dev.114_linux_amd64.tar.gz", Size: 22222},
				{Name: "checksums.txt", Size: 500},
			},
		},
		{
			TagName: "v0.1.0-dev.115",
			Draft:   true,
			Assets:  []githubReleaseAsset{{Name: "modex-desktop_0.1.0-dev.115_linux_amd64.deb", Size: 1}, {Name: "checksums.txt", Size: 1}},
		},
	}
	payload, _ := json.Marshal(releases)
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return httpResp(http.StatusOK, string(payload)), nil
	})}

	// Newer version available.
	res, err := CheckDesktop(context.Background(), DesktopCheckOptions{
		CurrentVersion: "0.1.0-dev.113 (eb836c1)",
		GOOS:           "linux",
		GOARCH:         "amd64",
		Format:         "deb",
		ReleasesAPI:    "https://api.example/releases",
		DownloadBase:   "https://dl.example/releases",
		HTTPClient:     client,
	})
	if err != nil {
		t.Fatalf("CheckDesktop error: %v", err)
	}
	if !res.UpdateAvailable || !res.Supported || res.LatestVersion != "v0.1.0-dev.114" || res.SelectedFormat != "deb" || res.AssetSize != 12345 {
		t.Fatalf("unexpected CheckDesktop result: %+v", res)
	}

	// Up-to-date.
	up, err := CheckDesktop(context.Background(), DesktopCheckOptions{
		CurrentVersion: "v0.1.0-dev.114",
		GOOS:           "linux",
		GOARCH:         "amd64",
		Format:         "tar.gz",
		ReleasesAPI:    "https://api.example/releases",
		DownloadBase:   "https://dl.example/releases",
		HTTPClient:     client,
	})
	if err != nil || up.UpdateAvailable || up.SelectedFormat != "tar.gz" {
		t.Fatalf("expected up-to-date tar.gz, got %+v err=%v", up, err)
	}

	// Dev build.
	dev, err := CheckDesktop(context.Background(), DesktopCheckOptions{
		CurrentVersion: "dev",
		GOOS:           "linux",
		GOARCH:         "amd64",
		Format:         "deb",
		ReleasesAPI:    "https://api.example/releases",
		DownloadBase:   "https://dl.example/releases",
		HTTPClient:     client,
	})
	if err != nil || !dev.IsDevBuild || !dev.UpdateAvailable {
		t.Fatalf("expected dev build update_available=true, got %+v err=%v", dev, err)
	}

	// Unsupported arch still returns latest version and release URL.
	unsup, err := CheckDesktop(context.Background(), DesktopCheckOptions{
		CurrentVersion: "v0.1.0-dev.113",
		GOOS:           "linux",
		GOARCH:         "arm64",
		ReleasesAPI:    "https://api.example/releases",
		DownloadBase:   "https://dl.example/releases",
		HTTPClient:     client,
	})
	if err != nil || unsup.Supported || !unsup.UpdateAvailable || unsup.LatestVersion != "v0.1.0-dev.114" {
		t.Fatalf("unexpected unsupported platform result: %+v err=%v", unsup, err)
	}
}

func TestDownloadDesktopVerifyAndPrune(t *testing.T) {
	cacheDir := t.TempDir()
	staleFile := filepath.Join(cacheDir, "modex-desktop_0.1.0-dev.112_linux_amd64.deb")
	partFile := filepath.Join(cacheDir, "modex-desktop_0.1.0-dev.113_linux_amd64.rpm.part")
	if err := os.WriteFile(staleFile, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(partFile, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}

	body := "desktop-installer-bytes"
	sum := sha256.Sum256([]byte(body))
	wantHash := hex.EncodeToString(sum[:])
	asset := "modex-desktop_0.1.0-dev.114_linux_amd64.deb"

	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/checksums.txt"):
			return httpResp(http.StatusOK, wantHash+"  "+asset+"\n"), nil
		case strings.HasSuffix(r.URL.Path, "/"+asset):
			return httpResp(http.StatusOK, body), nil
		default:
			return httpResp(http.StatusNotFound, "missing"), nil
		}
	})}

	res, err := DownloadDesktop(context.Background(), DesktopDownloadOptions{
		Version:      "v0.1.0-dev.114",
		Format:       "deb",
		GOOS:         "linux",
		GOARCH:       "amd64",
		CacheDir:     cacheDir,
		DownloadBase: "https://dl.example/releases",
		HTTPClient:   client,
	})
	if err != nil {
		t.Fatalf("DownloadDesktop failed: %v", err)
	}
	if res.SHA256 != wantHash || res.AssetName != asset || res.Size != int64(len(body)) {
		t.Fatalf("unexpected DownloadDesktop result: %+v", res)
	}
	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Fatalf("expected stale installer pruned, err=%v", err)
	}
	if _, err := os.Stat(partFile); err != nil {
		t.Fatalf("expected active .part file preserved, err=%v", err)
	}

	// Checksum mismatch deletes .part and fails.
	badClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/checksums.txt") {
			return httpResp(http.StatusOK, strings.Repeat("0", 64)+"  "+asset+"\n"), nil
		}
		return httpResp(http.StatusOK, body), nil
	})}
	if _, err := DownloadDesktop(context.Background(), DesktopDownloadOptions{
		Version:      "v0.1.0-dev.114",
		Format:       "deb",
		GOOS:         "linux",
		GOARCH:       "amd64",
		CacheDir:     cacheDir,
		DownloadBase: "https://dl.example/releases",
		HTTPClient:   badClient,
	}); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, asset+".part")); !os.IsNotExist(err) {
		t.Fatalf("expected mismatched .part removed, err=%v", err)
	}

	// Non-HTTPS URL rejected.
	if _, err := DownloadDesktop(context.Background(), DesktopDownloadOptions{
		Version:      "v0.1.0-dev.114",
		Format:       "deb",
		GOOS:         "linux",
		GOARCH:       "amd64",
		CacheDir:     cacheDir,
		DownloadBase: "http://dl.example/releases",
		HTTPClient:   client,
	}); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Fatalf("expected https error, got %v", err)
	}

	// Symlinked cache dir rejected.
	linkRoot := filepath.Join(t.TempDir(), "link-cache")
	if err := os.Symlink(cacheDir, linkRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := DownloadDesktop(context.Background(), DesktopDownloadOptions{
		Version:      "v0.1.0-dev.114",
		Format:       "deb",
		GOOS:         "linux",
		GOARCH:       "amd64",
		CacheDir:     linkRoot,
		DownloadBase: "https://dl.example/releases",
		HTTPClient:   client,
	}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink error, got %v", err)
	}
}
