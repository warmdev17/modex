package computeruse

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	BrowserSourceInternal    = "internal"
	BrowserSourceExtension   = "extension"
	ViewSourceSandbox        = "sandbox"
	ViewSourceBrowser        = "browser"
	DefaultExtensionID       = "hcigamnkpkhfdhjkeneogiapeobdceip"
	BrowserBridgeSocketName  = "browser-bridge.sock"
	MaxBrowserConsoleEntries = 100
	MaxTabSlugLen            = 48
)

var slugNonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)

// BrowserTab represents a controllable tab from either the internal persistent CDP browser
// or the user's real Chrome via the Modex Companion extension.
type BrowserTab struct {
	ID       string `json:"id"`              // "ext:<tabId>" or "int:<targetId>"
	Source   string `json:"source"`          // "extension" | "internal"
	Brand    string `json:"brand,omitempty"` // "chrome" | "brave" | "chromium" | "edge" | "vivaldi" | "opera" | "internal"
	Slug     string `json:"slug"`            // unique lowercase [a-z0-9-], <=48 chars
	Marker   string `json:"marker"`          // "@tab:<slug>"
	Title    string `json:"title"`
	URL      string `json:"url"`
	Shared   bool   `json:"shared"`
	Attached bool   `json:"attached"`
	Active   bool   `json:"active"`
}

// InstalledBrowser describes a Chromium-based browser detected on the host machine.
type InstalledBrowser struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Binary            string `json:"binary"`
	ManifestInstalled bool   `json:"manifest_installed"`
	Connected         bool   `json:"connected"`
	TabCount          int    `json:"tab_count"`
}

// BrowserConnectResult is returned by computer/browser/connect after registering Native Messaging
// and launching the selected browser to install/load the Modex Companion extension.
type BrowserConnectResult struct {
	OK                bool          `json:"ok"`
	BrowserID         string        `json:"browser_id"`
	BrowserName       string        `json:"browser_name"`
	ManifestInstalled bool          `json:"manifest_installed"`
	Launched          bool          `json:"launched"`
	OpenedURL         string        `json:"opened_url,omitempty"`
	ExtensionPath     string        `json:"extension_path,omitempty"`
	StoreURL          string        `json:"store_url,omitempty"`
	Browser           BrowserStatus `json:"browser"`
}

// BrowserElementRef maps a compact @eN snapshot handle to normalized (0..1000) and pixel coordinates.
type BrowserElementRef struct {
	Ref     string `json:"ref"`
	Role    string `json:"role"`
	Name    string `json:"name"`
	Value   string `json:"value,omitempty"`
	NewTab  bool   `json:"new_tab,omitempty"`
	X       int    `json:"x"`        // pixel left
	Y       int    `json:"y"`        // pixel top
	Width   int    `json:"width"`    // pixel width
	Height  int    `json:"height"`   // pixel height
	CenterX int    `json:"center_x"` // normalized 0..1000
	CenterY int    `json:"center_y"` // normalized 0..1000
}

// BrowserConsoleEntry stores a bounded console/runtime error captured from a tab.
type BrowserConsoleEntry struct {
	TabID       string `json:"tab_id"`
	Level       string `json:"level"`
	Text        string `json:"text"`
	URL         string `json:"url,omitempty"`
	TimestampMs int64  `json:"timestamp_ms"`
}

// BrowserObservation combines tab metadata, compact @eN interactive snapshot, page text excerpt,
// and an optional JPEG screenshot.
type BrowserObservation struct {
	TabID     string              `json:"tab_id"`
	Source    string              `json:"source"`
	Title     string              `json:"title"`
	URL       string              `json:"url"`
	Width     int                 `json:"width"`
	Height    int                 `json:"height"`
	Snapshot  string              `json:"snapshot"`
	Elements  []BrowserElementRef `json:"elements"`
	Frame     *Frame              `json:"frame,omitempty"`
}

// BrowserWaitResult reports the outcome of waiting for a DOM/URL/load condition on a tab.
type BrowserWaitResult struct {
	Matched   bool   `json:"matched"`
	Condition string `json:"condition"`
	ElapsedMs int64  `json:"elapsed_ms"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	TimedOut  bool   `json:"timed_out,omitempty"`
}

// BrowserSelectResult reports the selected <option> values after browser_select.
type BrowserSelectResult struct {
	TabID    string      `json:"tab_id"`
	Ref      string      `json:"ref"`
	Selected []string    `json:"selected"`
	Event    ActionEvent `json:"event"`
}

// BrowserFormField describes one field update in a batched browser_fill_form call.
type BrowserFormField struct {
	Ref   string `json:"ref"`
	Text  string `json:"text,omitempty"`
	Value string `json:"value,omitempty"`
	Clear bool   `json:"clear,omitempty"`
	Check *bool  `json:"check,omitempty"`
}

// BrowserFillFormResult summarizes a batched browser_fill_form execution.
type BrowserFillFormResult struct {
	TabID          string      `json:"tab_id"`
	FilledCount    int         `json:"filled_count"`
	Submitted      bool        `json:"submitted,omitempty"`
	OpenedTabID    string      `json:"opened_tab_id,omitempty"`
	OpenedTabURL   string      `json:"opened_tab_url,omitempty"`
	OpenedTabTitle string      `json:"opened_tab_title,omitempty"`
	Event          ActionEvent `json:"event"`
}

// BrowserUploadResult summarizes a workspace-confined browser_upload execution.
type BrowserUploadResult struct {
	TabID     string      `json:"tab_id"`
	Ref       string      `json:"ref"`
	FileCount int         `json:"file_count"`
	Files     []string    `json:"files"`
	Event     ActionEvent `json:"event"`
}

// BrowserStatus summarizes both unified browser sources for clients and MCP tools.
type BrowserStatus struct {
	InternalRunning     bool               `json:"internal_running"`
	ExtensionConnected  bool               `json:"extension_connected"`
	ExtensionClients    int                `json:"extension_clients"`
	ActiveTabID         string             `json:"active_tab_id,omitempty"`
	ViewSource          string             `json:"view_source"`
	Tabs                []BrowserTab       `json:"tabs"`
	PersistentProfile   bool               `json:"persistent_profile"`
	ProfileExists       bool               `json:"profile_exists"`
	ExtensionPath       string             `json:"extension_path,omitempty"`
	ExtensionInstallCmd string             `json:"extension_install_cmd,omitempty"`
	InstalledBrowsers   []InstalledBrowser `json:"installed_browsers,omitempty"`
	ChromeWebStoreURL   string             `json:"chrome_web_store_url,omitempty"`
}

// NormalizeBrowserBrand maps browser identifiers/brands to canonical lowercase keys.
func NormalizeBrowserBrand(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "chrome", "google-chrome", "google chrome", "google-chrome-stable":
		return "chrome"
	case "brave", "brave-browser", "brave browser":
		return "brave"
	case "chromium", "chromium-browser":
		return "chromium"
	case "edge", "microsoft-edge", "microsoft edge", "microsoft-edge-stable", "msedge":
		return "edge"
	case "vivaldi", "vivaldi-stable":
		return "vivaldi"
	case "opera":
		return "opera"
	case "internal":
		return BrowserSourceInternal
	default:
		return ""
	}
}

// BrowserDisplayName returns a human-friendly name for a canonical browser brand key.
func BrowserDisplayName(brand string) string {
	switch NormalizeBrowserBrand(brand) {
	case "chrome":
		return "Google Chrome"
	case "brave":
		return "Brave"
	case "chromium":
		return "Chromium"
	case "edge":
		return "Microsoft Edge"
	case "vivaldi":
		return "Vivaldi"
	case "opera":
		return "Opera"
	case "internal":
		return "Internal Browser"
	default:
		return "Browser"
	}
}

// BrowserBridgeSocketPath returns the local socket path for Native Messaging extension bridges.
func BrowserBridgeSocketPath(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return filepath.Join(stateDir, BrowserBridgeSocketName)
}

// ParseBrowserTabID splits a unified tab ID ("ext:42" or "int:ABC") into source and raw ID.
func ParseBrowserTabID(id string) (source string, rawID string, ok bool) {
	id = strings.TrimSpace(id)
	switch {
	case strings.HasPrefix(id, "ext:"):
		rest := strings.TrimSpace(strings.TrimPrefix(id, "ext:"))
		return BrowserSourceExtension, rest, rest != ""
	case strings.HasPrefix(id, "int:"):
		rest := strings.TrimSpace(strings.TrimPrefix(id, "int:"))
		return BrowserSourceInternal, rest, rest != ""
	default:
		return "", "", false
	}
}

// BuildTabSlug produces a deterministic URL/title-derived lowercase [a-z0-9-] slug <= 48 chars.
func BuildTabSlug(source, rawID, rawURL, title string) string {
	prefix := "int"
	if source == BrowserSourceExtension {
		prefix = "ext"
	}
	idPart := sanitizeSlugPart(rawID)
	if len(idPart) > 6 {
		idPart = idPart[:6]
	}
	if idPart == "" {
		idPart = "tab"
	}
	label := ""
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Host != "" {
		host := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
		label = sanitizeSlugPart(host)
	}
	if label == "" {
		label = sanitizeSlugPart(title)
	}
	if label == "" {
		label = "tab"
	}
	slug := fmt.Sprintf("%s-%s-%s", prefix, idPart, label)
	if len(slug) > MaxTabSlugLen {
		slug = strings.Trim(slug[:MaxTabSlugLen], "-")
	}
	return slug
}

func sanitizeSlugPart(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugNonAlnumRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// PersistentProfileDir returns the dedicated internal browser profile directory under stateDir.
func PersistentProfileDir(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return filepath.Join(stateDir, "computeruse", "browser-profile")
}

// ExtensionDirHint returns the unpacked Chrome Companion extension path when locatable.
func ExtensionDirHint(workspace string) string {
	candidates := []string{}
	if strings.TrimSpace(workspace) != "" {
		candidates = append(candidates, filepath.Join(workspace, "extensions", "chrome-companion"))
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		candidates = append(candidates, filepath.Join(wd, "extensions", "chrome-companion"))
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, "extensions", "chrome-companion"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(filepath.Join(c, "manifest.json")); err == nil && !st.IsDir() {
			return c
		}
	}
	return "extensions/chrome-companion"
}
