package computeruse

import (
	"errors"
	"strings"
)

const (
	DefaultWidth             = 1280
	DefaultHeight            = 720
	DefaultIdleTimeoutSec    = 900
	DefaultMaxStepsPerTurn   = 60
	DefaultRateLimitPerSec   = 6
	DefaultStreamMaxFPS      = 10
	DefaultStreamIdleFPS     = 1
	DefaultStreamJPEGQuality = 68
	DefaultMaxFrameBytes     = 153600 // 150 KiB
	MaxClipboardBytes        = 64 * 1024
	MaxAccessibilityBytes    = 16 * 1024
	MaxActionLogEntries      = 100
	MaxTypeTextBytes         = 16 * 1024
	NormCoordMax             = 1000
	ThumbnailWidth            = 240
	ThumbnailHeight           = 160
	OverviewThumbnailWidth    = 360
	MaxOverviewThumbnailBytes = 16384
)

type SessionState string

const (
	StateIdle     SessionState = "idle"
	StateRunning  SessionState = "running"
	StateTakeover SessionState = "takeover"
	StateFrozen   SessionState = "frozen"
	StateStopped  SessionState = "stopped"
)

const (
	LeaseNone  = "none"
	LeaseAgent = "agent"
	LeaseUser  = "user"
)

const (
	ModeVirtualSandbox = "virtual_sandbox"
)

const (
	ExtensionTabCloseActionDetach = "detach"
	ExtensionTabCloseActionClose  = "close"
)

var (
	ErrDisabled       = errors.New("computer_use_disabled: computer use is disabled on this host; enable it in Host Settings")
	ErrNoSession      = errors.New("computer_use_no_session: no virtual sandbox session is active")
	ErrTakeoverActive = errors.New("takeover_active: user takeover is active; wait for user to hand back")
	ErrFrozen         = errors.New("panic_stop_active: sandbox input is frozen by panic stop")
	ErrRateLimited    = errors.New("rate_limited: computer use action rate limit exceeded")
	ErrStepBudget     = errors.New("step_budget_exceeded: maximum computer use steps per turn reached")
	ErrInvalidCoords  = errors.New("invalid_coordinates: normalized coordinates must be within 0..1000")
	ErrInvalidKey     = errors.New("invalid_key_combo: key combination is not allowed")
	ErrInvalidURL     = errors.New("invalid_url: only http and https URLs are allowed")
	ErrDomainBlocked  = errors.New("domain_blocked: domain is blocked by Zero-Trust browser policy")
	ErrTabNotShared   = errors.New("tab_not_shared: share this tab in Chrome Companion or click Share & View tab first")
	ErrUnsupportedOS  = errors.New("unsupported_os: Linux Xvfb virtual sandbox is not available on this OS")
)

// Config stores persistent host settings for Modex Computer Use.
// Enabled is intentionally false by default (Zero-Trust opt-in).
type Config struct {
	Enabled                  bool     `json:"enabled"`
	Width                    int      `json:"width"`
	Height                   int      `json:"height"`
	IdleTimeoutSec           int      `json:"idle_timeout_sec"`
	MaxStepsPerTurn          int      `json:"max_steps_per_turn"`
	RateLimitPerSec          int      `json:"rate_limit_per_sec"`
	UseWindowManager         bool     `json:"use_window_manager"`
	StreamMaxFPS             int      `json:"stream_max_fps"`
	StreamIdleFPS            int      `json:"stream_idle_fps"`
	StreamJPEGQuality        int      `json:"stream_jpeg_quality"`
	MaxFrameBytes            int      `json:"max_frame_bytes"`
	PersistentBrowserProfile bool     `json:"persistent_browser_profile"`
	BrowserExtensionEnabled  bool     `json:"browser_extension_enabled"`
	DomainDenylist           []string `json:"domain_denylist,omitempty"`
	DomainAllowlist          []string `json:"domain_allowlist,omitempty"`
	AutoTakeoverSensitive    bool     `json:"auto_takeover_sensitive"`
	ExtensionTabCloseAction  string   `json:"extension_tab_close_action,omitempty"`
}

// ConfigPatch represents a partial update applied via computer/config/set.
type ConfigPatch struct {
	Enabled                  *bool     `json:"enabled,omitempty"`
	Width                    *int      `json:"width,omitempty"`
	Height                   *int      `json:"height,omitempty"`
	IdleTimeoutSec           *int      `json:"idle_timeout_sec,omitempty"`
	MaxStepsPerTurn          *int      `json:"max_steps_per_turn,omitempty"`
	RateLimitPerSec          *int      `json:"rate_limit_per_sec,omitempty"`
	UseWindowManager         *bool     `json:"use_window_manager,omitempty"`
	StreamMaxFPS             *int      `json:"stream_max_fps,omitempty"`
	StreamIdleFPS            *int      `json:"stream_idle_fps,omitempty"`
	StreamJPEGQuality        *int      `json:"stream_jpeg_quality,omitempty"`
	MaxFrameBytes            *int      `json:"max_frame_bytes,omitempty"`
	PersistentBrowserProfile *bool     `json:"persistent_browser_profile,omitempty"`
	BrowserExtensionEnabled  *bool     `json:"browser_extension_enabled,omitempty"`
	DomainDenylist           *[]string `json:"domain_denylist,omitempty"`
	DomainAllowlist          *[]string `json:"domain_allowlist,omitempty"`
	AutoTakeoverSensitive    *bool     `json:"auto_takeover_sensitive,omitempty"`
	ExtensionTabCloseAction  *string   `json:"extension_tab_close_action,omitempty"`
}

// DefaultConfig returns safe fail-closed defaults.
func DefaultConfig() Config {
	return Config{
		Enabled:                  false,
		Width:                    DefaultWidth,
		Height:                   DefaultHeight,
		IdleTimeoutSec:           DefaultIdleTimeoutSec,
		MaxStepsPerTurn:          DefaultMaxStepsPerTurn,
		RateLimitPerSec:          DefaultRateLimitPerSec,
		UseWindowManager:         true,
		StreamMaxFPS:             DefaultStreamMaxFPS,
		StreamIdleFPS:            DefaultStreamIdleFPS,
		StreamJPEGQuality:        DefaultStreamJPEGQuality,
		MaxFrameBytes:            DefaultMaxFrameBytes,
		PersistentBrowserProfile: true,
		BrowserExtensionEnabled:  true,
		DomainDenylist:           DefaultDomainDenylist(),
		AutoTakeoverSensitive:    true,
		ExtensionTabCloseAction:  ExtensionTabCloseActionDetach,
	}
}

// Normalize clamps all numeric config fields into safe operating ranges.
func (c Config) Normalize() Config {
	c.Width = clampOrDefault(c.Width, DefaultWidth, 640, 1920)
	c.Height = clampOrDefault(c.Height, DefaultHeight, 480, 1080)
	c.IdleTimeoutSec = clampOrDefault(c.IdleTimeoutSec, DefaultIdleTimeoutSec, 60, 7200)
	c.MaxStepsPerTurn = clampOrDefault(c.MaxStepsPerTurn, DefaultMaxStepsPerTurn, 1, 500)
	c.RateLimitPerSec = clampOrDefault(c.RateLimitPerSec, DefaultRateLimitPerSec, 1, 30)
	c.StreamMaxFPS = clampOrDefault(c.StreamMaxFPS, DefaultStreamMaxFPS, 1, 15)
	c.StreamIdleFPS = clampOrDefault(c.StreamIdleFPS, DefaultStreamIdleFPS, 1, 5)
	if c.StreamIdleFPS > c.StreamMaxFPS {
		c.StreamIdleFPS = c.StreamMaxFPS
	}
	c.StreamJPEGQuality = clampOrDefault(c.StreamJPEGQuality, DefaultStreamJPEGQuality, 35, 85)
	c.MaxFrameBytes = clampOrDefault(c.MaxFrameBytes, DefaultMaxFrameBytes, 32768, 524288)
	c.DomainDenylist = NormalizeDomainPatterns(c.DomainDenylist)
	c.DomainAllowlist = NormalizeDomainPatterns(c.DomainAllowlist)
	if strings.ToLower(strings.TrimSpace(c.ExtensionTabCloseAction)) == ExtensionTabCloseActionClose {
		c.ExtensionTabCloseAction = ExtensionTabCloseActionClose
	} else {
		c.ExtensionTabCloseAction = ExtensionTabCloseActionDetach
	}
	return c
}

// Apply merges non-nil patch fields and normalizes the result.
func (c Config) Apply(p ConfigPatch) Config {
	if p.Enabled != nil {
		c.Enabled = *p.Enabled
	}
	if p.Width != nil {
		c.Width = *p.Width
	}
	if p.Height != nil {
		c.Height = *p.Height
	}
	if p.IdleTimeoutSec != nil {
		c.IdleTimeoutSec = *p.IdleTimeoutSec
	}
	if p.MaxStepsPerTurn != nil {
		c.MaxStepsPerTurn = *p.MaxStepsPerTurn
	}
	if p.RateLimitPerSec != nil {
		c.RateLimitPerSec = *p.RateLimitPerSec
	}
	if p.UseWindowManager != nil {
		c.UseWindowManager = *p.UseWindowManager
	}
	if p.StreamMaxFPS != nil {
		c.StreamMaxFPS = *p.StreamMaxFPS
	}
	if p.StreamIdleFPS != nil {
		c.StreamIdleFPS = *p.StreamIdleFPS
	}
	if p.StreamJPEGQuality != nil {
		c.StreamJPEGQuality = *p.StreamJPEGQuality
	}
	if p.MaxFrameBytes != nil {
		c.MaxFrameBytes = *p.MaxFrameBytes
	}
	if p.PersistentBrowserProfile != nil {
		c.PersistentBrowserProfile = *p.PersistentBrowserProfile
	}
	if p.BrowserExtensionEnabled != nil {
		c.BrowserExtensionEnabled = *p.BrowserExtensionEnabled
	}
	if p.DomainDenylist != nil {
		c.DomainDenylist = append([]string(nil), (*p.DomainDenylist)...)
	}
	if p.DomainAllowlist != nil {
		c.DomainAllowlist = append([]string(nil), (*p.DomainAllowlist)...)
	}
	if p.AutoTakeoverSensitive != nil {
		c.AutoTakeoverSensitive = *p.AutoTakeoverSensitive
	}
	if p.ExtensionTabCloseAction != nil {
		c.ExtensionTabCloseAction = *p.ExtensionTabCloseAction
	}
	return c.Normalize()
}

func clampOrDefault(v, def, minV, maxV int) int {
	if v == 0 {
		return def
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// ToolCheck describes one external dependency probed for Computer Use.
type ToolCheck struct {
	Name        string `json:"name"`
	Available   bool   `json:"available"`
	Path        string `json:"path,omitempty"`
	Required    bool   `json:"required"`
	InstallHint string `json:"install_hint,omitempty"`
}

// Diagnostics summarizes platform readiness for Computer Use.
type Diagnostics struct {
	OS     string      `json:"os"`
	Ready  bool        `json:"ready"`
	Reason string      `json:"reason,omitempty"`
	Tools  []ToolCheck `json:"tools"`
}

// AppInfo records a process launched inside the virtual sandbox.
type AppInfo struct {
	ID         string `json:"id"`
	Preset     string `json:"preset"`
	Executable string `json:"executable"`
	Label      string `json:"label"`
	PID        int    `json:"pid"`
	URL        string `json:"url,omitempty"`
	StartedAt  int64  `json:"started_at"`
}

// WindowInfo describes a visible window inside a display.
type WindowInfo struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// SessionInfo is the client-facing snapshot of the virtual sandbox session.
type SessionInfo struct {
	ID             string       `json:"id"`
	Mode           string       `json:"mode"`
	State          SessionState `json:"state"`
	Display        string       `json:"display,omitempty"`
	Width          int          `json:"width"`
	Height         int          `json:"height"`
	LeaseOwner     string       `json:"lease_owner"`
	WindowManager  string       `json:"window_manager,omitempty"`
	StartedAt      int64        `json:"started_at"`
	LastActivityAt int64        `json:"last_activity_at"`
	ActionCount    int          `json:"action_count"`
	StepCount      int          `json:"step_count"`
	ViewerCount    int          `json:"viewer_count"`
	StreamPaused   bool         `json:"stream_paused"`
	TakeoverReason string       `json:"takeover_reason,omitempty"`
	Apps           []AppInfo    `json:"apps,omitempty"`
}

// Frame holds a single compressed JPEG frame suitable for relay transport.
type Frame struct {
	Seq         uint64 `json:"seq"`
	SessionID   string `json:"session_id"`
	MimeType    string `json:"mime_type"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	DataBase64  string `json:"data_base64"`
	ByteSize    int    `json:"byte_size"`
	TimestampMs int64  `json:"timestamp_ms"`
}

// ActionEvent records a single agent or user interaction with the sandbox.
type ActionEvent struct {
	Seq             uint64 `json:"seq"`
	SessionID       string `json:"session_id"`
	Actor           string `json:"actor"` // "agent" | "user"
	Kind            string `json:"kind"`  // click | double_click | right_click | move | drag | type | key | scroll | launch | clipboard | takeover | panic_stop
	X               int    `json:"x"`     // normalized 0..1000, -1 if N/A
	Y               int    `json:"y"`     // normalized 0..1000, -1 if N/A
	Summary         string `json:"summary"`
	ThumbnailBase64 string `json:"thumbnail_base64,omitempty"`
	TimestampMs     int64  `json:"timestamp_ms"`
	OpenedTabID     string `json:"opened_tab_id,omitempty"`
	OpenedTabURL    string `json:"opened_tab_url,omitempty"`
	OpenedTabTitle  string `json:"opened_tab_title,omitempty"`
	TabURL          string `json:"tab_url,omitempty"`
	TabTitle        string `json:"tab_title,omitempty"`
	Brand           string `json:"brand,omitempty"`
}

// Observation combines window metadata, optional AT-SPI summary, and optional JPEG frame.
type Observation struct {
	SessionID         string       `json:"session_id"`
	Width             int          `json:"width"`
	Height            int          `json:"height"`
	Windows           []WindowInfo `json:"windows"`
	AccessibilityTree string       `json:"accessibility_tree,omitempty"`
	Frame             *Frame       `json:"frame,omitempty"`
}

// MCPCommandInfo advertises how runtimes attach to the built-in stdio MCP bridge.
type MCPCommandInfo struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

const ComputerMCPServerName = "modex-computer"

// MCPAgentStatus reports whether modex-computer is registered for a given agent runtime.
type MCPAgentStatus struct {
	Agent       string `json:"agent"`
	Label       string `json:"label"`
	Installed   bool   `json:"installed"`
	Registered  bool   `json:"registered"`
	Disabled    bool   `json:"disabled,omitempty"`
	NeedsUpdate bool   `json:"needs_update,omitempty"`
	ConfigPath  string `json:"config_path,omitempty"`
	Error       string `json:"error,omitempty"`
}

// MCPRegisterResult is returned by computer/mcp/register.
type MCPRegisterResult struct {
	OK      bool             `json:"ok"`
	Agent   string           `json:"agent"`
	Enabled bool             `json:"enabled"`
	Changed []string         `json:"changed"`
	Note    string           `json:"note"`
	Agents  []MCPAgentStatus `json:"agents"`
}

// Status is returned by computer/status.
type Status struct {
	Config        Config           `json:"config"`
	ConfigWarning string           `json:"config_warning,omitempty"`
	Diagnostics   Diagnostics      `json:"diagnostics"`
	Session       *SessionInfo     `json:"session"`
	Browser       BrowserStatus    `json:"browser"`
	MCPCommand    *MCPCommandInfo  `json:"mcp_command,omitempty"`
	MCPAgents     []MCPAgentStatus `json:"mcp_agents,omitempty"`
	RecentActions []ActionEvent    `json:"recent_actions"`
}

// VirtualStartOptions configures a new virtual display backend instance.
type VirtualStartOptions struct {
	SessionID        string
	StateDir         string
	Workspace        string
	Width            int
	Height           int
	UseWindowManager bool
}

// LaunchAppRequest describes an app to launch inside the virtual sandbox.
type LaunchAppRequest struct {
	Preset     string `json:"preset"`
	URL        string `json:"url,omitempty"`
	Executable string `json:"executable,omitempty"`
	Args       []string `json:"args,omitempty"`
	Workspace  string `json:"workspace,omitempty"`
}

// InputRequest represents a normalized action from user Take Over or MCP.
type InputRequest struct {
	Kind   string `json:"kind"` // click | double_click | right_click | move | drag | type | key | scroll
	X      int    `json:"x"`
	Y      int    `json:"y"`
	X2     int    `json:"x2,omitempty"`
	Y2     int    `json:"y2,omitempty"`
	Button string `json:"button,omitempty"` // left | middle | right
	Count  int    `json:"count,omitempty"`  // 1 | 2
	Text   string `json:"text,omitempty"`
	Keys   string `json:"keys,omitempty"`
	DeltaX int    `json:"delta_x,omitempty"`
	DeltaY int    `json:"delta_y,omitempty"`
}
