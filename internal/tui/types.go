// Package tui implements Modex's borderless Bubble Tea cockpit
// over the multi-client modex-host supervisor Event Hub.
package tui

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

// DetailLevel toggles transcript verbosity between summary ("vibe") and full ("tech").
type DetailLevel string

const (
	DetailVibe DetailLevel = "vibe"
	DetailTech DetailLevel = "tech"
)

// FocusArea identifies where keyboard input is routed when no modal is open.
type FocusArea int

const (
	FocusComposer FocusArea = iota
	FocusSidebar
)

// OverlayMode identifies active modal/popup state.
type OverlayMode int

const (
	OverlayNone OverlayMode = iota
	OverlayPalette
	OverlayAgentPicker
	OverlaySessionPicker
	OverlayModelPicker
	OverlayModePicker
	OverlayUsage
)

// HubTransport abstracts *supervisor.HubClient so unit tests can inject fake transports.
type HubTransport interface {
	Ready() supervisor.HubReady
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
	Events() <-chan supervisor.HubEvent
	Done() <-chan struct{}
	LastCursor() uint64
	Close() error
}

// HubDialer dials or reconnects a Hub session for the TUI.
type HubDialer func(ctx context.Context, stateDir string, opts supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error)

// Options configures a Bubble Tea Modex TUI run.
type Options struct {
	Workspace      string
	StateDir       string
	ThreadID       string
	AgentID        string
	Detail         DetailLevel
	Dialer         HubDialer
	ClipboardOut   io.Writer
	ClipboardPaste func(ctx context.Context, stateDir, workspace string) ([]AttachmentItem, string, error)
	InTmux         bool
}

// AttachmentItem describes an image or file attachment queued or sent in a turn.
type AttachmentItem struct {
	Path string
	Kind string // "image" or "file"
	Name string
	Size int64
}

// ChatMessage renders a single user, assistant, or system message in the transcript.
type ChatMessage struct {
	ID          string
	Role        string // "user", "assistant", "system", "error"
	Text        string
	Attachments []AttachmentItem
	Tools       []ToolEvent
	Streaming   bool
	CreatedAt   time.Time
	Rev         uint64
}

// ToolEvent tracks tool/command/file/reasoning progress attached to an assistant turn.
type ToolEvent struct {
	ID        string
	Kind      string // "thought", "read", "search", "command", "file", "tool"
	Title     string
	Detail    string
	Status    string // "running", "completed", "failed"
	ExitCode  *int
	StartedAt time.Time
	Duration  time.Duration
}

// AgentInfo represents a host runtime discovered via agents/list.
type AgentInfo struct {
	ID           string
	Label        string
	Ready        bool
	Reason       string
	AuthSummary  string
	Capabilities []string
}

// HasCapability checks whether the runtime advertises cap.
func (a AgentInfo) HasCapability(cap string) bool {
	for _, c := range a.Capabilities {
		if c == cap {
			return true
		}
	}
	return false
}

// SessionItem describes a conversation session listed from the host.
type SessionItem struct {
	ID        string
	Agent     string
	Title     string
	Workspace string
	UpdatedAt int64
}

// ModelInfo represents an available model for the active runtime.
type ModelInfo struct {
	ID          string
	DisplayName string
	IsDefault   bool
}

// SlashItem represents a built-in or runtime-provided slash command.
type SlashItem struct {
	Name        string
	Description string
	Kind        string // "builtin", "command", "skill"
	Builtin     bool
}

// FileEntry represents an indexed workspace file returned by workspace/files.
type FileEntry struct {
	Name         string
	RelativePath string
}

// RateLimitWindow describes a sliding quota window (e.g. 5h or 7d).
type RateLimitWindow struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins *int64   `json:"windowDurationMins"`
	ResetsAt           *int64   `json:"resetsAt"`
}

// QuotaGroup describes a named quota bucket (e.g. Antigravity model families).
type QuotaGroup struct {
	Name      string           `json:"name"`
	Primary   *RateLimitWindow `json:"primary"`
	Secondary *RateLimitWindow `json:"secondary"`
}

// SessionUsage holds active thread context usage and provider quota limits.
type SessionUsage struct {
	LimitID          string
	LimitName        string
	PlanType         string
	ContextTokens    *int64
	TotalTokens      *int64
	ContextWindow    *int64
	Primary          *RateLimitWindow
	Secondary        *RateLimitWindow
	Groups           []QuotaGroup
	CreditsRemaining *float64
	UpdatedAt        time.Time
}

// QuestionOption represents one choice inside an interactive decision question.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Value       string `json:"value"`
}

// QuestionItem represents a prompt inside an item/tool/requestUserInput decision.
type QuestionItem struct {
	ID         string           `json:"id"`
	Question   string           `json:"question"`
	OtherID    string           `json:"otherId"`
	AllowOther *bool            `json:"allowOther"`
	Options    []QuestionOption `json:"options"`
}

// DecisionItem represents a pending approval or user input gate.
type DecisionItem struct {
	ID        string
	Method    string
	ThreadID  string
	Reason    string
	Command   string
	Choices   []string
	Questions []QuestionItem
	Extra     []string
}

// PickerOption is a generic selectable row inside modal pickers.
type PickerOption struct {
	ID          string
	Title       string
	Subtitle    string
	Badge       string
	Disabled    bool
	PayloadText string
}

// PaletteAction defines a Ctrl+K command palette entry.
type PaletteAction struct {
	ID          string
	Title       string
	Description string
	Shortcut    string
}

// Internal Bubble Tea messages.
type hubConnectedMsg struct {
	client HubTransport
	ep     supervisor.Endpoint
	err    error
}

type hubEventMsg struct {
	ev supervisor.HubEvent
}

type hubDisconnectedMsg struct {
	err error
}

type reconnectTickMsg struct{}

type spinnerTickMsg struct{}

type noticeExpireMsg struct {
	seq uint64
}

type bootstrapDataMsg struct {
	agents    []AgentInfo
	sessions  []SessionItem
	workers   []worker.Record
	worktrees []worktree.WorktreeInfo
	err       error
}

type threadOpenedMsg struct {
	gen            uint64
	readOK         bool
	threadID       string
	agent          string
	workspace      string
	model          string
	mode           string
	availableModes []string
	messages       []ChatMessage
	activeTurn     string
	historySeq     uint64
	models         []ModelInfo
	slashCmds      []SlashItem
	decisions      []DecisionItem
	err            error
}

type threadMetaHydratedMsg struct {
	gen            uint64
	threadID       string
	agent          string
	workspace      string
	model          string
	mode           string
	availableModes []string
	models         []ModelInfo
	slashCmds      []SlashItem
	usage          *SessionUsage
}

type usageLoadedMsg struct {
	gen      uint64
	threadID string
	agent    string
	usage    *SessionUsage
	err      error
}

type modelsLoadedMsg struct {
	agent  string
	models []ModelInfo
	err    error
}

type homePromptStartedMsg struct {
	opened             threadOpenedMsg
	restoreText        string
	restoreAttachments []AttachmentItem
	turnID             string
	turnErr            error
}

type optionUpdatedMsg struct {
	threadID  string
	optionID  string
	prevValue string
	value     string
	label     string
	err       error
}

type workspaceFilesMsg struct {
	query string
	files []FileEntry
	err   error
}

type rpcNoticeMsg struct {
	title              string
	text               string
	isError            bool
	restoreGen         uint64
	restoreThreadID    string
	restoreText        string
	restoreAttachments []AttachmentItem
	clearStopping      bool
	clearActiveTurn    bool
}

type clipboardPasteMsg struct {
	attachments []AttachmentItem
	text        string
	err         error
}

type modeUpdatedMsg struct {
	threadID string
	mode     string
	err      error
}

type decisionAckMsg struct {
	decisionID string
	err        error
}

type sessionsRefreshTickMsg struct {
	seq uint64
}

type sessionsRefreshedMsg struct {
	gen      uint64
	sessions []SessionItem
	err      error
}
