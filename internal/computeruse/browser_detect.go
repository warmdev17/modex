package computeruse

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const NativeMessagingHostName = "dev.modex.browser"

type browserSpec struct {
	id         string
	name       string
	extURL     string
	linuxBins  []string
	darwinBins []string
	winBins    []string
}

var chromiumBrowserCatalog = []browserSpec{
	{
		id:         "chrome",
		name:       "Google Chrome",
		extURL:     "chrome://extensions",
		linuxBins:  []string{"google-chrome-stable", "google-chrome", "/opt/google/chrome/google-chrome", "/opt/google/chrome/chrome"},
		darwinBins: []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"},
		winBins:    []string{"chrome.exe", `Google\Chrome\Application\chrome.exe`},
	},
	{
		id:         "brave",
		name:       "Brave",
		extURL:     "brave://extensions",
		linuxBins:  []string{"brave", "brave-browser", "/opt/brave.com/brave/brave-browser", "/opt/brave-bin/brave"},
		darwinBins: []string{"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"},
		winBins:    []string{"brave.exe", `BraveSoftware\Brave-Browser\Application\brave.exe`},
	},
	{
		id:         "chromium",
		name:       "Chromium",
		extURL:     "chrome://extensions",
		linuxBins:  []string{"chromium", "chromium-browser"},
		darwinBins: []string{"/Applications/Chromium.app/Contents/MacOS/Chromium"},
		winBins:    []string{"chromium.exe", `Chromium\Application\chrome.exe`},
	},
	{
		id:         "edge",
		name:       "Microsoft Edge",
		extURL:     "edge://extensions",
		linuxBins:  []string{"microsoft-edge-stable", "microsoft-edge"},
		darwinBins: []string{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"},
		winBins:    []string{"msedge.exe", `Microsoft\Edge\Application\msedge.exe`},
	},
	{
		id:         "vivaldi",
		name:       "Vivaldi",
		extURL:     "vivaldi://extensions",
		linuxBins:  []string{"vivaldi-stable", "vivaldi"},
		darwinBins: []string{"/Applications/Vivaldi.app/Contents/MacOS/Vivaldi"},
		winBins:    []string{"vivaldi.exe", `Vivaldi\Application\vivaldi.exe`},
	},
	{
		id:         "opera",
		name:       "Opera",
		extURL:     "opera://extensions",
		linuxBins:  []string{"opera"},
		darwinBins: []string{"/Applications/Opera.app/Contents/MacOS/Opera"},
		winBins:    []string{"opera.exe", `Programs\Opera\opera.exe`},
	},
}

func browserSpecByID(id string) (browserSpec, bool) {
	norm := NormalizeBrowserBrand(id)
	for _, spec := range chromiumBrowserCatalog {
		if spec.id == norm {
			return spec, true
		}
	}
	return browserSpec{}, false
}

// ChromeWebStoreURL returns a validated Chrome Web Store URL from MODEX_CHROME_WEB_STORE_URL, or "".
func ChromeWebStoreURL() string {
	raw := strings.TrimSpace(os.Getenv("MODEX_CHROME_WEB_STORE_URL"))
	if raw == "" {
		return ""
	}
	low := strings.ToLower(raw)
	if !strings.HasPrefix(low, "https://chromewebstore.google.com/") &&
		!strings.HasPrefix(low, "https://chrome.google.com/webstore/") {
		return ""
	}
	if strings.ContainsAny(raw, "\r\n\x00 ") || len(raw) > 2048 {
		return ""
	}
	return raw
}

func resolveSpecBinary(spec browserSpec) string {
	switch runtime.GOOS {
	case "darwin":
		for _, c := range spec.darwinBins {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c
			}
		}
	case "windows":
		roots := []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")}
		for _, c := range spec.winBins {
			if !strings.ContainsAny(c, `\/`) {
				if p, err := exec.LookPath(c); err == nil && p != "" {
					return p
				}
				continue
			}
			for _, r := range roots {
				if strings.TrimSpace(r) == "" {
					continue
				}
				full := filepath.Join(r, c)
				if st, err := os.Stat(full); err == nil && !st.IsDir() {
					return full
				}
			}
		}
	default:
		for _, c := range spec.linuxBins {
			if filepath.IsAbs(c) {
				if st, err := os.Stat(c); err == nil && !st.IsDir() {
					return c
				}
				continue
			}
			if p, err := exec.LookPath(c); err == nil && p != "" {
				return p
			}
		}
	}
	return ""
}

func nativeMessagingHostDirForBrowser(browserID string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("cannot resolve user home directory")
	}
	norm := NormalizeBrowserBrand(browserID)
	switch runtime.GOOS {
	case "darwin":
		base := filepath.Join(home, "Library", "Application Support")
		switch norm {
		case "chrome":
			return filepath.Join(base, "Google", "Chrome", "NativeMessagingHosts"), nil
		case "brave":
			return filepath.Join(base, "BraveSoftware", "Brave-Browser", "NativeMessagingHosts"), nil
		case "chromium":
			return filepath.Join(base, "Chromium", "NativeMessagingHosts"), nil
		case "edge":
			return filepath.Join(base, "Microsoft Edge", "NativeMessagingHosts"), nil
		case "vivaldi":
			return filepath.Join(base, "Vivaldi", "NativeMessagingHosts"), nil
		case "opera":
			return filepath.Join(base, "com.operasoftware.Opera", "NativeMessagingHosts"), nil
		default:
			return filepath.Join(base, "Google", "Chrome", "NativeMessagingHosts"), nil
		}
	case "windows":
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			base = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(base, "Modex", "NativeMessagingHosts"), nil
	default:
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(home, ".config")
		}
		switch norm {
		case "chrome":
			return filepath.Join(cfg, "google-chrome", "NativeMessagingHosts"), nil
		case "brave":
			return filepath.Join(cfg, "BraveSoftware", "Brave-Browser", "NativeMessagingHosts"), nil
		case "chromium":
			return filepath.Join(cfg, "chromium", "NativeMessagingHosts"), nil
		case "edge":
			return filepath.Join(cfg, "microsoft-edge", "NativeMessagingHosts"), nil
		case "vivaldi":
			return filepath.Join(cfg, "vivaldi", "NativeMessagingHosts"), nil
		case "opera":
			return filepath.Join(cfg, "opera", "NativeMessagingHosts"), nil
		default:
			return filepath.Join(cfg, "google-chrome", "NativeMessagingHosts"), nil
		}
	}
}

func nativeMessagingHostDirs(browserID string) ([]string, error) {
	seen := make(map[string]struct{})
	var out []string
	add := func(id string) error {
		d, err := nativeMessagingHostDirForBrowser(id)
		if err != nil {
			return err
		}
		if _, ok := seen[d]; ok {
			return nil
		}
		seen[d] = struct{}{}
		out = append(out, d)
		return nil
	}
	for _, id := range []string{"chrome", "chromium", "brave"} {
		if err := add(id); err != nil {
			return nil, err
		}
	}
	if browserID != "" {
		if err := add(browserID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DetectInstalledBrowsers scans the host for supported Chromium browsers and merges manifest and live connection state.
func DetectInstalledBrowsers(connectedBrands map[string]int, tabsByBrand map[string]int) []InstalledBrowser {
	var out []InstalledBrowser
	for _, spec := range chromiumBrowserCatalog {
		bin := resolveSpecBinary(spec)
		if bin == "" {
			continue
		}
		manifestInstalled := false
		if dir, err := nativeMessagingHostDirForBrowser(spec.id); err == nil {
			manifestPath := filepath.Join(dir, NativeMessagingHostName+".json")
			if st, statErr := os.Stat(manifestPath); statErr == nil && !st.IsDir() {
				manifestInstalled = runtime.GOOS != "windows" || hasWindowsNativeMessagingManifest(spec.id, manifestPath)
			}
		}
		out = append(out, InstalledBrowser{
			ID:                spec.id,
			Name:              spec.name,
			Binary:            bin,
			ManifestInstalled: manifestInstalled,
			Connected:         connectedBrands[spec.id] > 0,
			TabCount:          tabsByBrand[spec.id],
		})
	}
	return out
}

// InstallExtensionNativeHost writes the mode-0700 Native Messaging bridge wrapper pointing to
// <agent-chats>/browser-bridge.sock and registers dev.modex.browser.json for Chromium browsers.
func InstallExtensionNativeHost(stateDir, modexExe, extID, browserID string) (wrapperPath string, sockPath string, written []string, err error) {
	cleanState := filepath.Clean(strings.TrimSpace(stateDir))
	if cleanState == "" || cleanState == "." {
		return "", "", nil, errors.New("state directory is required")
	}
	extID = strings.TrimSpace(extID)
	if extID == "" {
		extID = DefaultExtensionID
	}
	modexExe = strings.TrimSpace(modexExe)
	if modexExe == "" {
		modexExe = "modex"
	}

	var agentDir, wrapperDir string
	if filepath.Base(cleanState) == "agent-chats" {
		agentDir = cleanState
		wrapperDir = filepath.Dir(cleanState)
	} else {
		wrapperDir = cleanState
		agentDir = filepath.Join(cleanState, "agent-chats")
	}
	if err := os.MkdirAll(wrapperDir, 0o700); err != nil {
		return "", "", nil, err
	}
	sockPath = BrowserBridgeSocketPath(agentDir)
	wrapperPath, err = writeBrowserBridgeWrapperFile(wrapperDir, modexExe, sockPath)
	if err != nil {
		return "", "", nil, err
	}

	manifest := map[string]any{
		"name":            NativeMessagingHostName,
		"description":     "Modex Browser Companion Native Messaging host",
		"path":            wrapperPath,
		"type":            "stdio",
		"allowed_origins": []string{"chrome-extension://" + extID + "/"},
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", "", nil, err
	}
	raw = append(raw, '\n')

	dirs, err := nativeMessagingHostDirs(browserID)
	if err != nil {
		return "", "", nil, err
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		target := filepath.Join(dir, NativeMessagingHostName+".json")
		if err := os.WriteFile(target, raw, 0o644); err != nil {
			continue
		}
		written = append(written, target)
	}
	if len(written) == 0 {
		return wrapperPath, sockPath, nil, errors.New("failed to write any NativeMessagingHosts manifest")
	}
	if err := registerWindowsNativeMessagingManifest(browserID, written[0]); err != nil {
		return wrapperPath, sockPath, written, err
	}
	return wrapperPath, sockPath, written, nil
}

func writeBrowserBridgeWrapperFile(wrapperDir, modexExe, sockPath string) (string, error) {
	if runtime.GOOS == "windows" {
		p := filepath.Join(wrapperDir, "modex-browser-bridge.cmd")
		content := fmt.Sprintf("@echo off\r\n\"%s\" __browser-bridge --socket \"%s\" %%*\r\n", modexExe, sockPath)
		return p, os.WriteFile(p, []byte(content), 0o700)
	}
	p := filepath.Join(wrapperDir, "modex-browser-bridge.sh")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	content := "#!/bin/sh\nexec " + quote(modexExe) + " __browser-bridge --socket " + quote(sockPath) + "\n"
	return p, os.WriteFile(p, []byte(content), 0o700)
}

// LaunchBrowserForExtension opens either the validated Chrome Web Store URL or the browser's
// extensions management page in a detached browser process.
func LaunchBrowserForExtension(browserID, storeURL string) (openedURL string, launched bool, err error) {
	spec, ok := browserSpecByID(browserID)
	if !ok {
		return "", false, fmt.Errorf("unsupported browser: %s", browserID)
	}
	bin := resolveSpecBinary(spec)
	if bin == "" {
		return "", false, fmt.Errorf("%s is not installed on this host", spec.name)
	}
	targetURL := spec.extURL
	if s := strings.TrimSpace(storeURL); s != "" {
		targetURL = s
	}
	if runtime.GOOS == "linux" && strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		return targetURL, false, nil
	}
	cmd := exec.Command(bin, targetURL)
	if err := cmd.Start(); err != nil {
		return targetURL, false, fmt.Errorf("launch %s: %w", spec.name, err)
	}
	go func() { _ = cmd.Wait() }()
	return targetURL, true, nil
}
