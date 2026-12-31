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
	ExpectedExtensionVersion = "0.3.0"
	BrowserBridgeSocketName  = "browser-bridge.sock"
	MaxBrowserConsoleEntries = 100
	MaxBrowserNetworkEntries = 50
	MaxTotalNetworkEntries   = 200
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

// BrowserObserveOptions configures DOM snapshot and screenshot capture behavior.
type BrowserObserveOptions struct {
	IncludeScreenshot bool   `json:"include_screenshot,omitempty"`
	FullText          bool   `json:"full_text,omitempty"`
	Selector          string `json:"selector,omitempty"`
	Diff              bool   `json:"diff,omitempty"`
}

// BrowserBatchStep describes one action executed sequentially inside browser_batch.
type BrowserBatchStep struct {
	Action      string   `json:"action"` // click | type | key | scroll | navigate | select | wait
	Ref         string   `json:"ref,omitempty"`
	X           int      `json:"x,omitempty"`
	Y           int      `json:"y,omitempty"`
	Button      string   `json:"button,omitempty"`
	Count       int      `json:"count,omitempty"`
	Text        string   `json:"text,omitempty"`
	Clear       bool     `json:"clear,omitempty"`
	Submit      bool     `json:"submit,omitempty"`
	Keys        string   `json:"keys,omitempty"`
	DeltaX      int      `json:"delta_x,omitempty"`
	DeltaY      int      `json:"delta_y,omitempty"`
	URL         string   `json:"url,omitempty"`
	Values      []string `json:"values,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	Selector    string   `json:"selector,omitempty"`
	URLContains string   `json:"url_contains,omitempty"`
	ReadyState  string   `json:"ready_state,omitempty"`
	TimeoutMs   int      `json:"timeout_ms,omitempty"`
}

// BrowserBatchStepResult records the outcome of one step in browser_batch.
type BrowserBatchStepResult struct {
	Index       int    `json:"index"`
	Action      string `json:"action"`
	OK          bool   `json:"ok"`
	Summary     string `json:"summary,omitempty"`
	OpenedTabID string `json:"opened_tab_id,omitempty"`
	Error       string `json:"error,omitempty"`
}

// BrowserBatchResult summarizes a browser_batch execution and final page snapshot.
type BrowserBatchResult struct {
	TabID          string                   `json:"tab_id"`
	CompletedSteps int                      `json:"completed_steps"`
	TotalSteps     int                      `json:"total_steps"`
	FailedStep     int                      `json:"failed_step,omitempty"` // 1-based when > 0
	Error          string                   `json:"error,omitempty"`
	OpenedTabID    string                   `json:"opened_tab_id,omitempty"`
	Steps          []BrowserBatchStepResult `json:"steps"`
	FinalURL       string                   `json:"final_url,omitempty"`
	Title          string                   `json:"title,omitempty"`
	Snapshot       string                   `json:"snapshot,omitempty"`
}

// BrowserElementRef maps a compact @eN snapshot handle to normalized (0..1000) and pixel coordinates.
type BrowserElementRef struct {
	Ref     string `json:"ref"`
	Role    string `json:"role"`
	Name    string `json:"name"`
	Value   string `json:"value,omitempty"`
	Href    string `json:"href,omitempty"`
	NewTab  bool   `json:"new_tab,omitempty"`
	Context string `json:"context,omitempty"`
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

// BrowserNetworkEntry stores sanitized request/response metadata for a tab.
// Headers and bodies are intentionally never captured (Zero-Trust).
type BrowserNetworkEntry struct {
	TabID        string `json:"tab_id"`
	RequestID    string `json:"request_id"`
	Method       string `json:"method"`
	URL          string `json:"url"`
	ResourceType string `json:"resource_type,omitempty"`
	Status       int    `json:"status,omitempty"`
	StatusText   string `json:"status_text,omitempty"`
	MimeType     string `json:"mime_type,omitempty"`
	DurationMs   int64  `json:"duration_ms,omitempty"`
	Failed       bool   `json:"failed,omitempty"`
	ErrorText    string `json:"error_text,omitempty"`
	TimestampMs  int64  `json:"timestamp_ms"`
}

var sensitiveQueryKeys = map[string]bool{
	"token": true, "access_token": true, "id_token": true, "refresh_token": true,
	"api_key": true, "apikey": true, "key": true, "secret": true,
	"password": true, "passwd": true, "code": true, "auth": true,
	"sig": true, "signature": true, "session": true, "jwt": true,
}

func isSensitiveQueryKey(k string) bool {
	low := strings.ToLower(strings.TrimSpace(k))
	if sensitiveQueryKeys[low] {
		return true
	}
	for _, sub := range []string{"token", "secret", "password", "apikey", "api_key"} {
		if strings.Contains(low, sub) {
			return true
		}
	}
	return false
}

// SanitizeNetworkURL strips userinfo credentials, redacts sensitive query param values,
// and bounds URL length for Zero-Trust telemetry storage.
func SanitizeNetworkURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return truncateUTF8(trimmed, 512)
	}
	u.User = nil
	if u.RawQuery != "" {
		q := u.Query()
		changed := false
		for k, vals := range q {
			if isSensitiveQueryKey(k) {
				redacted := make([]string, len(vals))
				for i := range redacted {
					redacted[i] = "[REDACTED]"
				}
				q[k] = redacted
				changed = true
			}
		}
		if changed {
			u.RawQuery = q.Encode()
		}
	}
	// Restore unescaped brackets only for readability of [REDACTED] if encoded.
	out := strings.ReplaceAll(u.String(), "%5BREDACTED%5D", "[REDACTED]")
	return truncateUTF8(out, 512)
}

func upsertBrowserNetworkEntry(buf []BrowserNetworkEntry, entry BrowserNetworkEntry) []BrowserNetworkEntry {
	for i := len(buf) - 1; i >= 0; i-- {
		if buf[i].TabID == entry.TabID && buf[i].RequestID == entry.RequestID && entry.RequestID != "" {
			if entry.Method == "" {
				entry.Method = buf[i].Method
			}
			if entry.URL == "" {
				entry.URL = buf[i].URL
			}
			if entry.ResourceType == "" {
				entry.ResourceType = buf[i].ResourceType
			}
			if entry.Status == 0 {
				entry.Status = buf[i].Status
			}
			if entry.StatusText == "" {
				entry.StatusText = buf[i].StatusText
			}
			if entry.MimeType == "" {
				entry.MimeType = buf[i].MimeType
			}
			if entry.DurationMs == 0 {
				entry.DurationMs = buf[i].DurationMs
			}
			if !entry.Failed && buf[i].Failed {
				entry.Failed = true
			}
			if entry.ErrorText == "" {
				entry.ErrorText = buf[i].ErrorText
			}
			buf[i] = entry
			return buf
		}
	}
	buf = append(buf, entry)
	// Enforce MaxBrowserNetworkEntries per tab.
	if entry.TabID != "" {
		tabCount := 0
		oldestIdx := -1
		for i := range buf {
			if buf[i].TabID == entry.TabID {
				if oldestIdx < 0 {
					oldestIdx = i
				}
				tabCount++
			}
		}
		if tabCount > MaxBrowserNetworkEntries && oldestIdx >= 0 {
			buf = append(buf[:oldestIdx], buf[oldestIdx+1:]...)
		}
	}
	if len(buf) > MaxTotalNetworkEntries {
		buf = append([]BrowserNetworkEntry(nil), buf[len(buf)-MaxTotalNetworkEntries:]...)
	}
	return buf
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

// PickedElement represents a DOM element selected from a live browser tab via
// Point-to-Prompt (Computer View tap/click or Chrome Companion popup picker).
type PickedElement struct {
	ID              string `json:"id"`
	TabID           string `json:"tab_id"`
	TabTitle        string `json:"tab_title,omitempty"`
	TabURL          string `json:"tab_url,omitempty"`
	Brand           string `json:"brand,omitempty"`
	Tag             string `json:"tag"`
	Role            string `json:"role,omitempty"`
	Name            string `json:"name,omitempty"`
	Selector        string `json:"selector"`
	TextExcerpt     string `json:"text_excerpt,omitempty"`
	X               int    `json:"x"`      // normalized 0..1000
	Y               int    `json:"y"`      // normalized 0..1000
	Width           int    `json:"width"`  // element pixel width
	Height          int    `json:"height"` // element pixel height
	ThumbnailBase64 string `json:"thumbnail_base64,omitempty"`
	TimestampMs     int64  `json:"timestamp_ms"`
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
	Frozen              bool               `json:"frozen,omitempty"`
	Tabs                []BrowserTab       `json:"tabs"`
	PersistentProfile   bool               `json:"persistent_profile"`
	ProfileExists       bool               `json:"profile_exists"`
	ExtensionPath       string             `json:"extension_path,omitempty"`
	ExtensionInstallCmd string             `json:"extension_install_cmd,omitempty"`
	InstalledBrowsers        []InstalledBrowser `json:"installed_browsers,omitempty"`
	ChromeWebStoreURL        string             `json:"chrome_web_store_url,omitempty"`
	ExtensionVersion         string             `json:"extension_version,omitempty"`
	ExpectedExtensionVersion string             `json:"expected_extension_version,omitempty"`
	ExtensionVersionMismatch bool               `json:"extension_version_mismatch,omitempty"`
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

// BrowserBridgeSocketPath returns the local socket path for Native Messaging extension bridges,
// falling back to a short deterministic temp dir if candidate exceeds sun_path limits.
func BrowserBridgeSocketPath(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return shortUnixSocketPath(stateDir, BrowserBridgeSocketName)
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
