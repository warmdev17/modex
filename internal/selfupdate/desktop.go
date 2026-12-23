package selfupdate

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxDesktopAssetBytes = 128 * 1024 * 1024
)

// DesktopFormatsForPlatform lists official desktop installer formats built in CI for goos/goarch.
func DesktopFormatsForPlatform(goos, goarch string) []string {
	switch goos {
	case "linux":
		if goarch == "amd64" {
			return []string{"deb", "rpm", "tar.gz"}
		}
	case "darwin":
		if goarch == "arm64" {
			return []string{"dmg"}
		}
	case "windows":
		if goarch == "amd64" {
			return []string{"exe"}
		}
	}
	return nil
}

// DesktopAssetName returns the official release asset filename for modex-desktop.
func DesktopAssetName(tag, goos, goarch, format string) (string, error) {
	tag = strings.TrimSpace(tag)
	if !IsValidTag(tag) {
		return "", fmt.Errorf("invalid release version %q", tag)
	}
	ver := strings.TrimPrefix(tag, "v")
	f := strings.ToLower(strings.TrimSpace(format))
	switch goos {
	case "darwin":
		if goarch != "arm64" {
			return "", fmt.Errorf("unsupported desktop architecture %s/%s", goos, goarch)
		}
		if f == "" || f == "dmg" {
			return fmt.Sprintf("modex-desktop_%s_darwin_arm64.dmg", ver), nil
		}
		return "", fmt.Errorf("unsupported macOS installer format %q", format)
	case "windows":
		if goarch != "amd64" {
			return "", fmt.Errorf("unsupported desktop architecture %s/%s", goos, goarch)
		}
		if f == "" || f == "exe" {
			return fmt.Sprintf("modex-desktop_%s_windows_amd64-setup.exe", ver), nil
		}
		return "", fmt.Errorf("unsupported Windows installer format %q", format)
	case "linux":
		if goarch != "amd64" {
			return "", fmt.Errorf("unsupported desktop architecture %s/%s", goos, goarch)
		}
		switch f {
		case "", "tar.gz":
			return fmt.Sprintf("modex-desktop_%s_linux_amd64.tar.gz", ver), nil
		case "deb":
			return fmt.Sprintf("modex-desktop_%s_linux_amd64.deb", ver), nil
		case "rpm":
			return fmt.Sprintf("modex-desktop_%s_linux_amd64.rpm", ver), nil
		default:
			return "", fmt.Errorf("unsupported Linux desktop format %q", format)
		}
	default:
		return "", fmt.Errorf("unsupported desktop operating system %q", goos)
	}
}

// DetectRecommendedDesktopFormat selects the most appropriate installer format for the current machine.
func DetectRecommendedDesktopFormat(goos, goarch string) string {
	switch goos {
	case "darwin":
		if goarch == "arm64" {
			return "dmg"
		}
	case "windows":
		if goarch == "amd64" {
			return "exe"
		}
	case "linux":
		if goarch != "amd64" {
			return ""
		}
		if _, err := os.Stat("/usr/bin/modex-desktop"); err == nil {
			if raw, rerr := os.ReadFile("/etc/os-release"); rerr == nil {
				content := strings.ToLower(string(raw))
				if strings.Contains(content, "debian") || strings.Contains(content, "ubuntu") {
					return "deb"
				}
				if strings.Contains(content, "fedora") || strings.Contains(content, "rhel") ||
					strings.Contains(content, "centos") || strings.Contains(content, "suse") ||
					strings.Contains(content, "rocky") || strings.Contains(content, "alma") {
					return "rpm"
				}
			}
		}
		return "tar.gz"
	}
	return ""
}

// DesktopUpdateCacheDir returns the user-scoped private download directory for desktop installers.
func DesktopUpdateCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "modex", "desktop-updates"), nil
}

// DesktopCheckOptions configures update discovery for modex-desktop.
type DesktopCheckOptions struct {
	CurrentVersion string
	GOOS           string
	GOARCH         string
	Format         string
	ReleasesAPI    string
	DownloadBase   string
	HTTPClient     *http.Client
}

// DesktopCheckResult describes the latest official desktop installer release.
type DesktopCheckResult struct {
	CurrentVersion   string   `json:"current_version"`
	LatestVersion    string   `json:"latest_version"`
	UpdateAvailable  bool     `json:"update_available"`
	IsDevBuild       bool     `json:"is_dev_build"`
	Prerelease       bool     `json:"prerelease"`
	ReleaseURL       string   `json:"release_url"`
	PublishedAt      string   `json:"published_at,omitempty"`
	ReleaseNotes     string   `json:"release_notes,omitempty"`
	AssetName        string   `json:"asset_name,omitempty"`
	AssetSize        int64    `json:"asset_size,omitempty"`
	Platform         string   `json:"platform"`
	Supported        bool     `json:"supported"`
	AvailableFormats []string `json:"available_formats,omitempty"`
	SelectedFormat   string   `json:"selected_format,omitempty"`
}

// ValidateDesktopFormat validates an optional requested format for goos/goarch.
// An empty request selects the recommended default; unknown non-empty formats return an error.
func ValidateDesktopFormat(goos, goarch, requested string) ([]string, string, error) {
	formats := DesktopFormatsForPlatform(goos, goarch)
	req := strings.ToLower(strings.TrimSpace(requested))
	if len(formats) == 0 {
		if req != "" {
			return nil, "", fmt.Errorf("no prebuilt desktop installer formats for %s/%s", goos, goarch)
		}
		return nil, "", nil
	}
	if req != "" {
		for _, candidate := range formats {
			if candidate == req {
				return formats, candidate, nil
			}
		}
		return formats, "", fmt.Errorf("unsupported desktop installer format %q for %s/%s", requested, goos, goarch)
	}
	rec := DetectRecommendedDesktopFormat(goos, goarch)
	for _, candidate := range formats {
		if candidate == rec {
			return formats, candidate, nil
		}
	}
	return formats, formats[0], nil
}

func preparePrivateCacheDir(cacheDir string) error {
	info, err := os.Lstat(cacheDir)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if mkErr := os.MkdirAll(cacheDir, 0o700); mkErr != nil {
			return mkErr
		}
		info, err = os.Lstat(cacheDir)
		if err != nil {
			return err
		}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("desktop update cache directory must not be a symlink")
	}
	if !info.IsDir() {
		return errors.New("desktop update cache path is not a directory")
	}
	_ = os.Chmod(cacheDir, 0o700)
	return nil
}

// CheckDesktop queries GitHub Releases for the newest non-draft modex-desktop release.
func CheckDesktop(ctx context.Context, opts DesktopCheckOptions) (DesktopCheckResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	goos, goarch := resolveOSArch(opts.GOOS, opts.GOARCH)
	cur := ExtractVersion(opts.CurrentVersion)
	isDev := cur == "dev"
	apiURL := strings.TrimSpace(opts.ReleasesAPI)
	if apiURL == "" {
		apiURL = DefaultReleasesAPI
	}
	dlBase := strings.TrimSpace(opts.DownloadBase)
	if dlBase == "" {
		dlBase = DefaultDownloadBase
	}
	dlBase = strings.TrimRight(dlBase, "/")
	if !strings.HasPrefix(strings.ToLower(apiURL), "https://") {
		return DesktopCheckResult{}, errors.New("releases API URL must use https://")
	}
	if !strings.HasPrefix(strings.ToLower(dlBase), "https://") {
		return DesktopCheckResult{}, errors.New("download base URL must use https://")
	}

	formats, selected, ferr := ValidateDesktopFormat(goos, goarch, opts.Format)
	if ferr != nil {
		return DesktopCheckResult{}, ferr
	}
	supported := len(formats) > 0
	platform := goos + "/" + goarch

	client := newSecureHTTPClient(opts.HTTPClient)
	rawJSON, err := httpsFetchBytes(ctx, client, apiURL, maxReleasesJSONBytes, "application/vnd.github+json")
	if err != nil {
		return DesktopCheckResult{}, err
	}
	var releases []githubRelease
	if err := json.Unmarshal(rawJSON, &releases); err != nil {
		return DesktopCheckResult{}, fmt.Errorf("invalid GitHub releases payload: %w", err)
	}

	var bestRel *githubRelease
	var bestAsset githubReleaseAsset
	for i := range releases {
		rel := &releases[i]
		if rel.Draft {
			continue
		}
		tag := strings.TrimSpace(rel.TagName)
		if !IsValidTag(tag) {
			continue
		}
		if supported {
			wantAsset, aerr := DesktopAssetName(tag, goos, goarch, selected)
			if aerr != nil {
				return DesktopCheckResult{}, aerr
			}
			var foundArchive *githubReleaseAsset
			hasChecksums := false
			for j := range rel.Assets {
				name := strings.TrimSpace(rel.Assets[j].Name)
				if name == wantAsset {
					foundArchive = &rel.Assets[j]
				}
				if name == "checksums.txt" || name == "SHA256SUMS.txt" {
					hasChecksums = true
				}
			}
			if foundArchive == nil || !hasChecksums {
				continue
			}
			if bestRel == nil || CompareVersions(tag, bestRel.TagName) > 0 {
				bestRel = rel
				bestAsset = *foundArchive
			}
		} else {
			if bestRel == nil || CompareVersions(tag, bestRel.TagName) > 0 {
				bestRel = rel
			}
		}
	}

	if bestRel == nil {
		return DesktopCheckResult{
			CurrentVersion:   cur,
			Platform:         platform,
			Supported:        supported,
			AvailableFormats: formats,
			SelectedFormat:   selected,
			IsDevBuild:       isDev,
		}, nil
	}

	latest := strings.TrimSpace(bestRel.TagName)
	releaseURL := strings.TrimSpace(bestRel.HTMLURL)
	if !strings.HasPrefix(strings.ToLower(releaseURL), "https://") {
		releaseURL = fmt.Sprintf("https://github.com/warmdev17/modex/releases/tag/%s", latest)
	}
	return DesktopCheckResult{
		CurrentVersion:   cur,
		LatestVersion:    latest,
		UpdateAvailable:  isDev || CompareVersions(latest, cur) > 0,
		IsDevBuild:       isDev,
		Prerelease:       bestRel.Prerelease,
		ReleaseURL:       releaseURL,
		PublishedAt:      strings.TrimSpace(bestRel.PublishedAt),
		ReleaseNotes:     normalizeReleaseNotes(bestRel.Body),
		AssetName:        bestAsset.Name,
		AssetSize:        bestAsset.Size,
		Platform:         platform,
		Supported:        supported,
		AvailableFormats: formats,
		SelectedFormat:   selected,
	}, nil
}

// DesktopDownloadOptions configures downloading and verifying a desktop installer package.
type DesktopDownloadOptions struct {
	CurrentVersion string
	Version        string
	Format         string
	GOOS           string
	GOARCH         string
	CacheDir       string
	ReleasesAPI    string
	DownloadBase   string
	HTTPClient     *http.Client
}

// DesktopDownloadResult describes a SHA-256 verified desktop installer stored locally.
type DesktopDownloadResult struct {
	Version     string `json:"version"`
	AssetName   string `json:"asset_name"`
	Format      string `json:"format"`
	FilePath    string `json:"file_path"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	ReleaseURL  string `json:"release_url,omitempty"`
	InstallHint string `json:"install_hint"`
}

func desktopInstallHint(goos, format, filePath string) string {
	switch goos {
	case "darwin":
		return fmt.Sprintf("Open %s and drag Modex Desktop into Applications.", filepath.Base(filePath))
	case "windows":
		return fmt.Sprintf("Run %s to upgrade Modex Desktop in place.", filepath.Base(filePath))
	case "linux":
		switch format {
		case "deb":
			return fmt.Sprintf("Install with: sudo dpkg -i %q (or open with your package manager).", filePath)
		case "rpm":
			return fmt.Sprintf("Install with: sudo rpm -Uvh %q (or open with your package manager).", filePath)
		default:
			return fmt.Sprintf("Extract %s and replace your modex-desktop binary, then relaunch.", filepath.Base(filePath))
		}
	default:
		return fmt.Sprintf("Downloaded to %s.", filePath)
	}
}

func pruneOldDesktopInstallers(cacheDir, keepName string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "modex-desktop_") {
			continue
		}
		if name == keepName || strings.HasSuffix(name, ".part") {
			continue
		}
		_ = os.Remove(filepath.Join(cacheDir, name))
	}
}

// DownloadDesktop fetches, SHA-256 verifies, and caches a modex-desktop installer package.
func DownloadDesktop(ctx context.Context, opts DesktopDownloadOptions) (DesktopDownloadResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	goos, goarch := resolveOSArch(opts.GOOS, opts.GOARCH)
	formats, selected, ferr := ValidateDesktopFormat(goos, goarch, opts.Format)
	if ferr != nil {
		return DesktopDownloadResult{}, ferr
	}
	if len(formats) == 0 {
		return DesktopDownloadResult{}, fmt.Errorf("no prebuilt desktop installer for %s/%s", goos, goarch)
	}

	dlBase := strings.TrimSpace(opts.DownloadBase)
	if dlBase == "" {
		dlBase = DefaultDownloadBase
	}
	dlBase = strings.TrimRight(dlBase, "/")
	if !strings.HasPrefix(strings.ToLower(dlBase), "https://") {
		return DesktopDownloadResult{}, errors.New("download base URL must use https://")
	}

	targetTag := strings.TrimSpace(opts.Version)
	releaseURL := ""
	if targetTag == "" {
		chk, err := CheckDesktop(ctx, DesktopCheckOptions{
			CurrentVersion: opts.CurrentVersion,
			GOOS:           goos,
			GOARCH:         goarch,
			Format:         selected,
			ReleasesAPI:    opts.ReleasesAPI,
			DownloadBase:   dlBase,
			HTTPClient:     opts.HTTPClient,
		})
		if err != nil {
			return DesktopDownloadResult{}, err
		}
		if chk.LatestVersion == "" {
			return DesktopDownloadResult{}, errors.New("no compatible desktop release found")
		}
		targetTag = chk.LatestVersion
		releaseURL = chk.ReleaseURL
	}
	if !IsValidTag(targetTag) {
		return DesktopDownloadResult{}, fmt.Errorf("invalid release version %q", targetTag)
	}
	if releaseURL == "" {
		releaseURL = fmt.Sprintf("https://github.com/warmdev17/modex/releases/tag/%s", targetTag)
	}

	assetName, err := DesktopAssetName(targetTag, goos, goarch, selected)
	if err != nil {
		return DesktopDownloadResult{}, err
	}

	cacheDir := strings.TrimSpace(opts.CacheDir)
	if cacheDir == "" {
		cacheDir, err = DesktopUpdateCacheDir()
		if err != nil {
			return DesktopDownloadResult{}, err
		}
	}
	if !filepath.IsAbs(cacheDir) {
		return DesktopDownloadResult{}, errors.New("desktop update cache directory must be absolute")
	}
	cacheDir = filepath.Clean(cacheDir)
	if err := preparePrivateCacheDir(cacheDir); err != nil {
		return DesktopDownloadResult{}, err
	}

	client := newSecureHTTPClient(opts.HTTPClient)
	var checksumsRaw []byte
	var checksumErr error
	for _, cname := range []string{"checksums.txt", "SHA256SUMS.txt"} {
		if ctx.Err() != nil {
			checksumErr = ctx.Err()
			break
		}
		checksumsRaw, checksumErr = httpsFetchBytes(ctx, client, dlBase+"/"+targetTag+"/"+cname, maxChecksumBytes, "text/plain")
		if checksumErr == nil {
			break
		}
	}
	if checksumErr != nil {
		return DesktopDownloadResult{}, fmt.Errorf("failed fetching checksums for %s: %w", targetTag, checksumErr)
	}
	expectedHash, err := ParseChecksumForAsset(checksumsRaw, assetName)
	if err != nil {
		return DesktopDownloadResult{}, err
	}

	partPath := filepath.Join(cacheDir, assetName+".part")
	finalPath := filepath.Join(cacheDir, assetName)
	_ = os.Remove(partPath)
	actualHash, err := httpsDownloadFile(ctx, client, dlBase+"/"+targetTag+"/"+assetName, partPath, maxDesktopAssetBytes)
	if err != nil {
		_ = os.Remove(partPath)
		return DesktopDownloadResult{}, err
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(actualHash)), []byte(strings.ToLower(expectedHash))) != 1 {
		_ = os.Remove(partPath)
		return DesktopDownloadResult{}, fmt.Errorf("SHA-256 checksum mismatch for %s", assetName)
	}
	info, err := os.Stat(partPath)
	if err != nil {
		_ = os.Remove(partPath)
		return DesktopDownloadResult{}, err
	}
	if info.Size() == 0 {
		_ = os.Remove(partPath)
		return DesktopDownloadResult{}, fmt.Errorf("downloaded installer %s is empty", assetName)
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return DesktopDownloadResult{}, err
	}
	pruneOldDesktopInstallers(cacheDir, assetName)

	return DesktopDownloadResult{
		Version:     targetTag,
		AssetName:   assetName,
		Format:      selected,
		FilePath:    finalPath,
		SHA256:      strings.ToLower(actualHash),
		Size:        info.Size(),
		ReleaseURL:  releaseURL,
		InstallHint: desktopInstallHint(goos, selected, finalPath),
	}, nil
}
