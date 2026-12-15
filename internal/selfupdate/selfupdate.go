package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultReleasesAPI is the official Modex GitHub Releases endpoint.
	DefaultReleasesAPI = "https://api.github.com/repos/warmdev17/modex/releases?per_page=20"
	// DefaultDownloadBase is the official Modex GitHub Release assets prefix.
	DefaultDownloadBase = "https://github.com/warmdev17/modex/releases/download"

	maxReleasesJSONBytes = 2 * 1024 * 1024
	maxChecksumBytes     = 1 * 1024 * 1024
	maxArchiveBytes      = 64 * 1024 * 1024
	maxBinaryBytes       = 64 * 1024 * 1024
	maxReleaseNotesRunes = 1024
	maxRedirects         = 10
	binaryVerifyTimeout  = 5 * time.Second
	staleUpgradeLockAge  = 10 * time.Minute
)

var validTagRe = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.+-]+)?$`)

// CheckOptions configures release update discovery against GitHub Releases.
type CheckOptions struct {
	CurrentVersion string
	GOOS           string
	GOARCH         string
	ReleasesAPI    string
	DownloadBase   string
	HTTPClient     *http.Client
}

// CheckResult describes whether a newer verified Modex release exists.
type CheckResult struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	IsDevBuild      bool   `json:"is_dev_build"`
	Prerelease      bool   `json:"prerelease"`
	ReleaseURL      string `json:"release_url"`
	PublishedAt     string `json:"published_at,omitempty"`
	ReleaseNotes    string `json:"release_notes,omitempty"`
	AssetName       string `json:"asset_name,omitempty"`
	AssetSize       int64  `json:"asset_size,omitempty"`
	ReloadSupported bool   `json:"reload_supported"`
}

// ApplyOptions configures downloading, verifying, and swapping Modex binaries.
type ApplyOptions struct {
	CurrentVersion string
	Version        string // Optional target tag (e.g. "v0.1.0-dev.94"); empty resolves latest.
	InstallDir     string
	Force          bool
	GOOS           string
	GOARCH         string
	ReleasesAPI    string
	DownloadBase   string
	HTTPClient     *http.Client
	VerifyBinary   func(ctx context.Context, stagedHostPath string) error
	Now            func() time.Time
}

// ApplyResult summarizes an executed self-update on disk.
type ApplyResult struct {
	Updated         bool   `json:"updated"`
	CurrentVersion  string `json:"current_version"`
	TargetVersion   string `json:"target_version"`
	InstallDir      string `json:"install_dir"`
	AssetName       string `json:"asset_name"`
	SHA256          string `json:"sha256"`
	Prerelease      bool   `json:"prerelease"`
	ReleaseURL      string `json:"release_url,omitempty"`
	ReloadSupported bool   `json:"reload_supported"`
}

// ExtractVersion parses raw version strings such as "modex-host 0.1.0-dev.94 (abc)"
// into "v0.1.0-dev.94" or "dev" for source/unknown builds.
func ExtractVersion(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "dev"
	}
	for _, prefix := range []string{"modex-host ", "modex "} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
			break
		}
	}
	if idx := strings.IndexByte(s, ' '); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if s == "" || s == "dev" || s == "unknown" {
		return "dev"
	}
	if !strings.HasPrefix(s, "v") {
		s = "v" + s
	}
	if !IsValidTag(s) {
		return "dev"
	}
	return s
}

// IsValidTag reports whether tag matches Modex's strict semver release tag format.
func IsValidTag(tag string) bool {
	return validTagRe.MatchString(strings.TrimSpace(tag))
}

type parsedSemver struct {
	major, minor, patch int
	pre                 []string
}

func parseSemver(raw string) (parsedSemver, bool) {
	v := ExtractVersion(raw)
	if v == "dev" {
		return parsedSemver{}, false
	}
	v = strings.TrimPrefix(v, "v")
	if plus := strings.IndexByte(v, '+'); plus >= 0 {
		v = v[:plus]
	}
	var prePart string
	if dash := strings.IndexByte(v, '-'); dash >= 0 {
		prePart = v[dash+1:]
		v = v[:dash]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return parsedSemver{}, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return parsedSemver{}, false
	}
	var pre []string
	if prePart != "" {
		pre = strings.Split(prePart, ".")
	}
	return parsedSemver{major: maj, minor: min, patch: pat, pre: pre}, true
}

func comparePrereleaseID(a, b string) int {
	aNum, aErr := strconv.Atoi(a)
	bNum, bErr := strconv.Atoi(b)
	aDigits := aErr == nil && isASCIIAllDigits(a)
	bDigits := bErr == nil && isASCIIAllDigits(b)
	switch {
	case aDigits && bDigits:
		if aNum < bNum {
			return -1
		}
		if aNum > bNum {
			return 1
		}
		return 0
	case aDigits:
		return -1
	case bDigits:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func isASCIIAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// CompareVersions compares two versions using semver rules with numeric prerelease ordering.
// Returns 1 if a > b, -1 if a < b, 0 if equal (treating valid release > "dev").
func CompareVersions(a, b string) int {
	pa, okA := parseSemver(a)
	pb, okB := parseSemver(b)
	switch {
	case !okA && !okB:
		return 0
	case !okA:
		return -1
	case !okB:
		return 1
	}
	if pa.major != pb.major {
		if pa.major > pb.major {
			return 1
		}
		return -1
	}
	if pa.minor != pb.minor {
		if pa.minor > pb.minor {
			return 1
		}
		return -1
	}
	if pa.patch != pb.patch {
		if pa.patch > pb.patch {
			return 1
		}
		return -1
	}
	if len(pa.pre) == 0 && len(pb.pre) == 0 {
		return 0
	}
	if len(pa.pre) == 0 {
		return 1
	}
	if len(pb.pre) == 0 {
		return -1
	}
	limit := len(pa.pre)
	if len(pb.pre) < limit {
		limit = len(pb.pre)
	}
	for i := 0; i < limit; i++ {
		if c := comparePrereleaseID(pa.pre[i], pb.pre[i]); c != 0 {
			return c
		}
	}
	if len(pa.pre) > len(pb.pre) {
		return 1
	}
	if len(pa.pre) < len(pb.pre) {
		return -1
	}
	return 0
}

// AssetName returns the official GoReleaser archive filename for tag/goos/goarch.
func AssetName(tag, goos, goarch string) (string, error) {
	tag = strings.TrimSpace(tag)
	if !IsValidTag(tag) {
		return "", fmt.Errorf("invalid release version %q", tag)
	}
	ver := strings.TrimPrefix(tag, "v")
	switch goarch {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("unsupported CPU architecture %q", goarch)
	}
	switch goos {
	case "linux", "darwin":
		return fmt.Sprintf("modex_%s_%s_%s.tar.gz", ver, goos, goarch), nil
	case "windows":
		return fmt.Sprintf("modex_%s_windows_%s.zip", ver, goarch), nil
	default:
		return "", fmt.Errorf("unsupported operating system %q", goos)
	}
}

// ParseChecksumForAsset parses checksums.txt / SHA256SUMS.txt requiring a single
// unique 64-hex SHA-256 entry matching assetName.
func ParseChecksumForAsset(raw []byte, assetName string) (string, error) {
	assetName = strings.TrimSpace(assetName)
	if assetName == "" {
		return "", errors.New("asset name is required")
	}
	lines := strings.Split(string(raw), "\n")
	var matches []string
	for _, line := range lines {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(strings.TrimSpace(fields[0]))
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		if name != assetName {
			continue
		}
		if len(sum) != 64 || !isLowerHex(sum) {
			return "", fmt.Errorf("invalid SHA-256 checksum entry for %s", assetName)
		}
		matches = append(matches, sum)
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("expected 1 checksum entry for %s, found %d", assetName, len(matches))
	}
	return matches[0], nil
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func newSecureHTTPClient(base *http.Client) *http.Client {
	var transport http.RoundTripper
	if base != nil && base.Transport != nil {
		transport = base.Transport
	} else {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		tr.ResponseHeaderTimeout = 20 * time.Second
		transport = tr
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many HTTP redirects")
			}
			if !strings.EqualFold(req.URL.Scheme, "https") {
				return errors.New("refusing non-HTTPS redirect during update")
			}
			return nil
		},
	}
}

func httpsFetchBytes(ctx context.Context, client *http.Client, rawURL string, maxBytes int64, accept string) ([]byte, error) {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawURL)), "https://") {
		return nil, fmt.Errorf("update URL must use https:// (%q)", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "modex-selfupdate")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("unexpected HTTP status %d fetching %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response from %s exceeds size limit (%d bytes)", rawURL, maxBytes)
	}
	return data, nil
}

func httpsDownloadFile(ctx context.Context, client *http.Client, rawURL, dstPath string, maxBytes int64) (string, error) {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawURL)), "https://") {
		return "", fmt.Errorf("download URL must use https:// (%q)", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "modex-selfupdate")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("unexpected HTTP status %d downloading %s", resp.StatusCode, rawURL)
	}
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return "", closeErr
	}
	if n > maxBytes {
		_ = os.Remove(dstPath)
		return "", fmt.Errorf("downloaded archive exceeds limit (%d bytes)", maxBytes)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type githubReleaseAsset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type githubRelease struct {
	TagName     string               `json:"tag_name"`
	Draft       bool                 `json:"draft"`
	Prerelease  bool                 `json:"prerelease"`
	HTMLURL     string               `json:"html_url"`
	PublishedAt string               `json:"published_at"`
	Body        string               `json:"body"`
	Assets      []githubReleaseAsset `json:"assets"`
}

func normalizeReleaseNotes(raw string) string {
	clean := strings.Map(func(r rune) rune {
		if r == '\n' {
			return '\n'
		}
		if r == '\r' || r == '\t' {
			return ' '
		}
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, raw)
	clean = strings.TrimSpace(clean)
	runes := []rune(clean)
	if len(runes) > maxReleaseNotesRunes {
		return strings.TrimSpace(string(runes[:maxReleaseNotesRunes-1])) + "…"
	}
	return clean
}

func resolveOSArch(goos, goarch string) (string, string) {
	if strings.TrimSpace(goos) == "" {
		goos = runtime.GOOS
	}
	if strings.TrimSpace(goarch) == "" {
		goarch = runtime.GOARCH
	}
	return strings.TrimSpace(goos), strings.TrimSpace(goarch)
}

func supportsPlatformReload(goos string) bool {
	switch goos {
	case "linux", "darwin", "windows":
		return true
	default:
		return false
	}
}

// Check queries GitHub Releases for the newest non-draft release containing a verified archive for goos/goarch.
func Check(ctx context.Context, opts CheckOptions) (CheckResult, error) {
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
		return CheckResult{}, errors.New("releases API URL must use https://")
	}
	if !strings.HasPrefix(strings.ToLower(dlBase), "https://") {
		return CheckResult{}, errors.New("download base URL must use https://")
	}

	client := newSecureHTTPClient(opts.HTTPClient)
	rawJSON, err := httpsFetchBytes(ctx, client, apiURL, maxReleasesJSONBytes, "application/vnd.github+json")
	if err != nil {
		return CheckResult{}, err
	}
	var releases []githubRelease
	if err := json.Unmarshal(rawJSON, &releases); err != nil {
		return CheckResult{}, fmt.Errorf("invalid GitHub releases payload: %w", err)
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
		wantAsset, aerr := AssetName(tag, goos, goarch)
		if aerr != nil {
			return CheckResult{}, aerr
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
	}

	if bestRel == nil {
		return CheckResult{
			CurrentVersion:  cur,
			LatestVersion:   "",
			UpdateAvailable: false,
			IsDevBuild:      isDev,
			ReloadSupported: supportsPlatformReload(goos),
		}, nil
	}

	latest := strings.TrimSpace(bestRel.TagName)
	releaseURL := strings.TrimSpace(bestRel.HTMLURL)
	if !strings.HasPrefix(strings.ToLower(releaseURL), "https://") {
		releaseURL = fmt.Sprintf("https://github.com/warmdev17/modex/releases/tag/%s", latest)
	}
	updateAvail := isDev || CompareVersions(latest, cur) > 0
	return CheckResult{
		CurrentVersion:  cur,
		LatestVersion:   latest,
		UpdateAvailable: updateAvail,
		IsDevBuild:      isDev,
		Prerelease:      bestRel.Prerelease,
		ReleaseURL:      releaseURL,
		PublishedAt:     strings.TrimSpace(bestRel.PublishedAt),
		ReleaseNotes:    normalizeReleaseNotes(bestRel.Body),
		AssetName:       bestAsset.Name,
		AssetSize:       bestAsset.Size,
		ReloadSupported: supportsPlatformReload(goos),
	}, nil
}

// Apply downloads, SHA-256 verifies, safely extracts, smoke-verifies, and atomically
// installs both modex and modex-host into opts.InstallDir.
func Apply(ctx context.Context, opts ApplyOptions) (ApplyResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	goos, goarch := resolveOSArch(opts.GOOS, opts.GOARCH)
	cur := ExtractVersion(opts.CurrentVersion)
	installDir := strings.TrimSpace(opts.InstallDir)
	if installDir == "" {
		return ApplyResult{}, errors.New("install directory is required")
	}
	if !filepath.IsAbs(installDir) {
		return ApplyResult{}, errors.New("install directory must be an absolute path")
	}
	installDir = filepath.Clean(installDir)
	if err := prepareWritableInstallDir(installDir); err != nil {
		return ApplyResult{}, err
	}
	releaseLock, err := acquireUpgradeLock(installDir, opts.Now)
	if err != nil {
		return ApplyResult{}, err
	}
	defer releaseLock()

	dlBase := strings.TrimSpace(opts.DownloadBase)
	if dlBase == "" {
		dlBase = DefaultDownloadBase
	}
	dlBase = strings.TrimRight(dlBase, "/")
	if !strings.HasPrefix(strings.ToLower(dlBase), "https://") {
		return ApplyResult{}, errors.New("download base URL must use https://")
	}

	targetTag := strings.TrimSpace(opts.Version)
	var preCheck *CheckResult
	if targetTag == "" {
		chk, err := Check(ctx, CheckOptions{
			CurrentVersion: opts.CurrentVersion,
			GOOS:           goos,
			GOARCH:         goarch,
			ReleasesAPI:    opts.ReleasesAPI,
			DownloadBase:   dlBase,
			HTTPClient:     opts.HTTPClient,
		})
		if err != nil {
			return ApplyResult{}, err
		}
		if chk.LatestVersion == "" {
			return ApplyResult{}, fmt.Errorf("no published release contains binaries for %s/%s", goos, goarch)
		}
		preCheck = &chk
		targetTag = chk.LatestVersion
		if !opts.Force && !chk.UpdateAvailable {
			return ApplyResult{
				Updated:         false,
				CurrentVersion:  cur,
				TargetVersion:   targetTag,
				InstallDir:      installDir,
				AssetName:       chk.AssetName,
				Prerelease:      chk.Prerelease,
				ReleaseURL:      chk.ReleaseURL,
				ReloadSupported: supportsPlatformReload(goos),
			}, nil
		}
	} else {
		if !strings.HasPrefix(targetTag, "v") {
			targetTag = "v" + targetTag
		}
		if !IsValidTag(targetTag) {
			return ApplyResult{}, fmt.Errorf("invalid target release tag %q", targetTag)
		}
		if !opts.Force && cur != "dev" && CompareVersions(targetTag, cur) == 0 {
			return ApplyResult{
				Updated:         false,
				CurrentVersion:  cur,
				TargetVersion:   targetTag,
				InstallDir:      installDir,
				Prerelease:      strings.Contains(targetTag, "-"),
				ReleaseURL:      fmt.Sprintf("https://github.com/warmdev17/modex/releases/tag/%s", targetTag),
				ReloadSupported: supportsPlatformReload(goos),
			}, nil
		}
	}

	assetName, err := AssetName(targetTag, goos, goarch)
	if err != nil {
		return ApplyResult{}, err
	}
	client := newSecureHTTPClient(opts.HTTPClient)

	workDir, err := os.MkdirTemp("", "modex-selfupdate-*")
	if err != nil {
		return ApplyResult{}, err
	}
	defer os.RemoveAll(workDir)
	_ = os.Chmod(workDir, 0700)

	base := dlBase + "/" + targetTag
	checksumBytes, cerr := httpsFetchBytes(ctx, client, base+"/checksums.txt", maxChecksumBytes, "")
	if cerr != nil {
		var fbErr error
		checksumBytes, fbErr = httpsFetchBytes(ctx, client, base+"/SHA256SUMS.txt", maxChecksumBytes, "")
		if fbErr != nil {
			return ApplyResult{}, fmt.Errorf("fetch release checksums: %w", cerr)
		}
	}
	expectedHash, err := ParseChecksumForAsset(checksumBytes, assetName)
	if err != nil {
		return ApplyResult{}, err
	}

	archivePath := filepath.Join(workDir, assetName)
	actualHash, err := httpsDownloadFile(ctx, client, base+"/"+assetName, archivePath, maxArchiveBytes)
	if err != nil {
		return ApplyResult{}, err
	}
	if subtle.ConstantTimeCompare([]byte(actualHash), []byte(expectedHash)) != 1 {
		return ApplyResult{}, fmt.Errorf("SHA-256 mismatch for %s: expected %s got %s", assetName, expectedHash, actualHash)
	}

	extractDir := filepath.Join(workDir, "extracted")
	if err := os.MkdirAll(extractDir, 0700); err != nil {
		return ApplyResult{}, err
	}
	clientName, hostName := expectedBinaryNames(goos)
	if err := extractBinaries(archivePath, extractDir, goos == "windows", clientName, hostName); err != nil {
		return ApplyResult{}, err
	}

	stagedClient := filepath.Join(extractDir, clientName)
	stagedHost := filepath.Join(extractDir, hostName)
	verifyFn := opts.VerifyBinary
	if verifyFn == nil {
		verifyFn = defaultVerifyStagedHostBinary
	}
	vctx, vcancel := context.WithTimeout(ctx, binaryVerifyTimeout)
	err = verifyFn(vctx, stagedHost)
	vcancel()
	if err != nil {
		return ApplyResult{}, fmt.Errorf("staged modex-host verification failed: %w", err)
	}

	if err := swapBinaries(installDir, clientName, stagedClient, hostName, stagedHost); err != nil {
		return ApplyResult{}, err
	}

	relURL := fmt.Sprintf("https://github.com/warmdev17/modex/releases/tag/%s", targetTag)
	isPre := strings.Contains(targetTag, "-")
	if preCheck != nil {
		if preCheck.ReleaseURL != "" {
			relURL = preCheck.ReleaseURL
		}
		isPre = preCheck.Prerelease
	}
	return ApplyResult{
		Updated:         true,
		CurrentVersion:  cur,
		TargetVersion:   targetTag,
		InstallDir:      installDir,
		AssetName:       assetName,
		SHA256:          expectedHash,
		Prerelease:      isPre,
		ReleaseURL:      relURL,
		ReloadSupported: supportsPlatformReload(goos),
	}, nil
}

func expectedBinaryNames(goos string) (string, string) {
	if goos == "windows" {
		return "modex.exe", "modex-host.exe"
	}
	return "modex", "modex-host"
}

func defaultVerifyStagedHostBinary(ctx context.Context, stagedHostPath string) error {
	if info, err := os.Lstat(stagedHostPath); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("staged modex-host binary is missing or not a regular file")
	}
	cmd := exec.CommandContext(ctx, stagedHostPath, "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("exec --version: %w", err)
	}
	ver := strings.TrimSpace(string(out))
	if !strings.HasPrefix(ver, "modex-host ") {
		return fmt.Errorf("unexpected --version output %q", ver)
	}
	return nil
}

func prepareWritableInstallDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if mkErr := os.MkdirAll(dir, 0755); mkErr != nil {
			return fmt.Errorf("create install directory: %w", mkErr)
		}
		info, err = os.Lstat(dir)
		if err != nil {
			return err
		}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("install directory must not be a symlink")
	}
	if !info.IsDir() {
		return errors.New("install path is not a directory")
	}
	probe, err := os.CreateTemp(dir, ".modex-upgrade-probe-*")
	if err != nil {
		return fmt.Errorf("install directory %s is not writable (if installed system-wide, use --prefix or native package manager): %w", dir, err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

func acquireUpgradeLock(installDir string, nowFn func() time.Time) (func(), error) {
	if nowFn == nil {
		nowFn = time.Now
	}
	lockPath := filepath.Join(installDir, ".modex-upgrade.lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "pid=%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		info, lerr := os.Lstat(lockPath)
		if lerr == nil && info.Mode()&os.ModeSymlink == 0 && nowFn().Sub(info.ModTime()) > staleUpgradeLockAge {
			_ = os.Remove(lockPath)
			continue
		}
		return nil, errors.New("another modex upgrade is already in progress")
	}
	return nil, errors.New("another modex upgrade is already in progress")
}

func validateArchiveBinaryEntry(rawName string, wantClient, wantHost string) (string, bool) {
	if strings.ContainsRune(rawName, '\\') || strings.HasPrefix(rawName, "/") {
		return "", false
	}
	cleaned := path.Clean(strings.TrimPrefix(rawName, "./"))
	if cleaned == "." || cleaned == ".." || strings.Contains(cleaned, "/") {
		return "", false
	}
	if cleaned != wantClient && cleaned != wantHost {
		return "", false
	}
	return cleaned, true
}

func extractBinaries(archivePath, dstDir string, isZip bool, wantClient, wantHost string) error {
	if isZip {
		return extractZipBinaries(archivePath, dstDir, wantClient, wantHost)
	}
	return extractTarGzBinaries(archivePath, dstDir, wantClient, wantHost)
}

func extractTarGzBinaries(archivePath, dstDir, wantClient, wantHost string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("invalid tar.gz archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	found := make(map[string]bool, 2)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		name, ok := validateArchiveBinaryEntry(hdr.Name, wantClient, wantHost)
		if !ok {
			// Reject symlink/path-traversal lookalikes targeting our binaries too.
			base := path.Base(strings.ReplaceAll(hdr.Name, `\`, "/"))
			if base == wantClient || base == wantHost {
				if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink || strings.Contains(hdr.Name, "..") {
					return fmt.Errorf("unsafe archive entry %q", hdr.Name)
				}
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return fmt.Errorf("archive entry %q must be a regular file", hdr.Name)
		}
		if hdr.Size <= 0 || hdr.Size > maxBinaryBytes {
			return fmt.Errorf("archive binary %q has invalid size %d", hdr.Name, hdr.Size)
		}
		if found[name] {
			return fmt.Errorf("duplicate archive binary %q", name)
		}
		if err := writeExtractedBinary(filepath.Join(dstDir, name), tr); err != nil {
			return err
		}
		found[name] = true
	}
	if !found[wantClient] || !found[wantHost] {
		return fmt.Errorf("archive missing expected binaries (%s, %s)", wantClient, wantHost)
	}
	return nil
}

func extractZipBinaries(archivePath, dstDir, wantClient, wantHost string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("invalid zip archive: %w", err)
	}
	defer zr.Close()
	found := make(map[string]bool, 2)
	for _, zf := range zr.File {
		name, ok := validateArchiveBinaryEntry(zf.Name, wantClient, wantHost)
		if !ok {
			base := path.Base(strings.ReplaceAll(zf.Name, `\`, "/"))
			if base == wantClient || base == wantHost {
				if zf.Mode()&os.ModeSymlink != 0 || strings.Contains(zf.Name, "..") {
					return fmt.Errorf("unsafe zip entry %q", zf.Name)
				}
			}
			continue
		}
		mode := zf.Mode()
		if mode&os.ModeSymlink != 0 || !mode.IsRegular() {
			return fmt.Errorf("zip entry %q must be a regular file", zf.Name)
		}
		if zf.UncompressedSize64 == 0 || zf.UncompressedSize64 > maxBinaryBytes {
			return fmt.Errorf("zip binary %q has invalid size %d", zf.Name, zf.UncompressedSize64)
		}
		if found[name] {
			return fmt.Errorf("duplicate zip binary %q", name)
		}
		rc, oerr := zf.Open()
		if oerr != nil {
			return oerr
		}
		werr := writeExtractedBinary(filepath.Join(dstDir, name), rc)
		_ = rc.Close()
		if werr != nil {
			return werr
		}
		found[name] = true
	}
	if !found[wantClient] || !found[wantHost] {
		return fmt.Errorf("zip archive missing expected binaries (%s, %s)", wantClient, wantHost)
	}
	return nil
}

func writeExtractedBinary(dstPath string, src io.Reader) error {
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(src, maxBinaryBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return closeErr
	}
	if n <= 0 || n > maxBinaryBytes {
		_ = os.Remove(dstPath)
		return fmt.Errorf("extracted binary %s size out of bounds", filepath.Base(dstPath))
	}
	return nil
}

func copyFileWithMode(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	if copyErr != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return copyErr
	}
	if err := out.Chmod(perm); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}
