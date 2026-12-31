// Package tui implements Modex's borderless Bubble Tea cockpit
// over the multi-client modex-host supervisor Event Hub.
package tui

import (
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/remotehub"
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
	OverlayEffortPicker
	OverlayPlannerPicker
	OverlayExecutorPicker
	OverlayPermissionsPicker
	OverlayAccountsPicker
	OverlayStashPicker
	OverlayOrchOverview
	OverlayCheckpoints
	OverlayCheckpointPreview
	OverlayPromptJump
	OverlayRenameSession
	OverlayConfirmAction
	OverlaySettings
	OverlayTheme
	OverlayAccent
	OverlayKeys
	OverlayHostPicker
	OverlayHostForm
	OverlayCloud
	OverlayWorkspacePicker
	OverlaySnippetPicker
	OverlaySnippetForm
	OverlayFilePicker
	OverlayFileViewer
	OverlaySubagents
	OverlayGlobalSearch
	OverlayBookmarks
	OverlayInsights
)

// SubagentFilter filters the TUI subagent activity overlay.
type SubagentFilter int

const (
	SubagentFilterAll SubagentFilter = iota
	SubagentFilterRunning
	SubagentFilterDone
)

// SubagentItem tracks a deduplicated subagent execution inside the active conversation.
type SubagentItem struct {
	ID       string
	Label    string
	HasLabel bool
	Status   string
	Action   string
	Openable bool
	Live     bool
}

// HubTransport abstracts *supervisor.HubClient so unit tests can inject fake transports.
type HubTransport interface {
	Ready() supervisor.HubReady
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
	Events() <-chan supervisor.HubEvent
	Done() <-chan struct{}
	LastCursor() uint64
	Close() error
}

// RemoteHubTransport exposes optional SSH/Relay attachment upload, workspace reads, and transport metadata.
type RemoteHubTransport interface {
	Transport() string
	UploadAttachment(ctx context.Context, safeName string, head []byte, rest io.Reader, maxBytes int64) (string, int64, error)
	ReadWorkspaceFile(ctx context.Context, allowedRoot, workspaceRoot, reqPath string, maxBytes int64, allowTruncate bool) ([]byte, string, int64, bool, error)
}

// HubDialer dials or reconnects a Hub session for the TUI.
type HubDialer func(ctx context.Context, stateDir string, opts supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error)

// RemoteHubDialer dials a saved remote Modex host profile.
type RemoteHubDialer func(ctx context.Context, profile remotehub.HostProfile, instance string, opts supervisor.HubDialOptions) (HubTransport, error)

// RemoteHubTester probes SSH/Relay connectivity and remote modex-host readiness.
type RemoteHubTester func(ctx context.Context, profile remotehub.HostProfile) remotehub.TestResult

// Options configures a Bubble Tea Modex TUI run.
type Options struct {
	Workspace         string
	WorkspaceExplicit bool
	StateDir          string
	ConfigPath        string
	ThreadID          string
	AgentID           string
	HostID            string
	Detail            DetailLevel
	DetailExplicit    bool
	Dialer            HubDialer
	HostStore         *remotehub.Store
	CloudStore        *remotehub.CloudStore
	OpenBrowser       func(string) error
	ExecEditor        func(cmd *exec.Cmd, done func(error) tea.Msg) tea.Cmd
	OpenSystemFile    func(path string) (string, error)
	RemoteDialer      RemoteHubDialer
	RemoteTester      RemoteHubTester
	ClipboardOut      io.Writer
	ClipboardPaste    func(ctx context.Context, stateDir, workspace string) ([]AttachmentItem, string, error)
	NotifyDispatcher  *notify.Dispatcher
	AutoStartLocalHost bool
	LocalHostStarter   func(ctx context.Context, workspace, stateDir string) error
	InTmux             bool
}

// RemoteProjectItem describes a workspace project discovered on the active host.
type RemoteProjectItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Root string `json:"root"`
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
	Duration    time.Duration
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

// EffortOption describes one reasoning/thinking effort choice for a model or ACP option.
type EffortOption struct {
	Value       string
	Label       string
	Description string
}

// ModeOption describes a session mode with display metadata.
type ModeOption struct {
	ID          string
	Label       string
	Description string
}

// SessionOptionChoice describes one choice under a threads/options select entry.
type SessionOptionChoice struct {
	Value       string
	Label       string
	Description string
	Group       string
}

// SessionOption represents a structured threads/options entry (model, mode, thought_level, orchestrator_*).
type SessionOption struct {
	ID           string
	Name         string
	Category     string
	CurrentValue string
	Options      []SessionOptionChoice
}

// OrchestratorRoleGroup groups Antigravity planner/executor choices by model family.
type OrchestratorRoleGroup struct {
	Family  string
	Choices []SessionOptionChoice
}

// PermissionProfile represents an execution permission preset from threads/permissions.
type PermissionProfile struct {
	ID          string
	Label       string
	Description string
	Allowed     bool
}

// ModelInfo represents an available model for the active runtime.
type ModelInfo struct {
	ID               string
	DisplayName      string
	IsDefault        bool
	DefaultEffort    string
	SupportedEfforts []EffortOption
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
	Size         int64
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
	ID           string
	Title        string
	Subtitle     string
	Badge        string
	SwatchColors []string
	Disabled     bool
	PayloadText  string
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
	hostGen   uint64
	dialGen   uint64
	hostID    string
	transport string
	client    HubTransport
	ep        supervisor.Endpoint
	err       error
}

type hubEventMsg struct {
	hostGen uint64
	ev      supervisor.HubEvent
}

type hubDisconnectedMsg struct {
	hostGen uint64
	err     error
}

type reconnectTickMsg struct {
	hostGen uint64
	dialGen uint64
}

type localHostStartedMsg struct {
	hostGen uint64
	err     error
}

type webOpenDoneMsg struct {
	url string
	err error
}

type spinnerTickMsg struct {
	gen uint64
}

type noticeExpireMsg struct {
	seq uint64
}

type toastExpireMsg struct {
	seq uint64
}

type notifyOSFallbackMsg struct {
	title string
	body  string
}

type bootstrapDataMsg struct {
	hostGen     uint64
	gen         uint64
	sessionsGen uint64
	agents      []AgentInfo
	sessions    []SessionItem
	orchRuns    []OrchRunSummary
	workers     []worker.Record
	worktrees   []worktree.WorktreeInfo
	projects    []RemoteProjectItem
	err         error
}

type agentsLoadedMsg struct {
	hostGen uint64
	agents  []AgentInfo
	err     error
}

type threadOpenedMsg struct {
	gen                 uint64
	readOK              bool
	threadID            string
	agent               string
	workspace           string
	model               string
	mode                string
	effort              string
	availableModes      []string
	modeOptions         []ModeOption
	thoughtOptions      []EffortOption
	plannerOption       *SessionOption
	executorOption      *SessionOption
	permissionProfile   string
	permissionSandbox   string
	approvalPolicy      string
	approvalsReviewer   string
	messages            []ChatMessage
	subagents           []SubagentItem
	historyCursor       string
	promptAnchor        *PromptAnchor
	promptIndex         []PromptIndexItem
	activeTurn          string
	activeTurnStartedAt time.Time
	historySeq          uint64
	models              []ModelInfo
	slashCmds           []SlashItem
	decisions           []DecisionItem
	err                 error
}

type threadMetaHydratedMsg struct {
	hostGen           uint64
	gen               uint64
	threadID          string
	agent             string
	workspace         string
	model             string
	mode              string
	effort            string
	availableModes    []string
	modeOptions       []ModeOption
	models            []ModelInfo
	slashCmds         []SlashItem
	usage             *SessionUsage
	permissionProfile string
	permissionSandbox string
	approvalPolicy    string
	approvalsReviewer string
	permProfiles      []PermissionProfile
}

type olderHistoryLoadedMsg struct {
	gen          uint64
	threadID     string
	messages     []ChatMessage
	subagents    []SubagentItem
	nextCursor   string
	promptAnchor *PromptAnchor
	promptIndex  []PromptIndexItem
	err          error
}

type permissionsLoadedMsg struct {
	gen               uint64
	threadID          string
	profile           string
	sandbox           string
	approvalPolicy    string
	approvalsReviewer string
	profiles          []PermissionProfile
	err               error
}

type usageLoadedMsg struct {
	hostGen  uint64
	gen      uint64
	threadID string
	agent    string
	usage    *SessionUsage
	err      error
}

type modelsLoadedMsg struct {
	hostGen uint64
	gen     uint64
	agent   string
	models  []ModelInfo
	err     error
}

type homePromptStartedMsg struct {
	opened             threadOpenedMsg
	restoreText        string
	restoreAttachments []AttachmentItem
	turnID             string
	turnErr            error
}

type optionUpdatedMsg struct {
	gen        uint64
	threadID   string
	optionID   string
	prevValue  string
	value      string
	label      string
	rawOptions json.RawMessage
	err        error
}

type workspaceFilesMsg struct {
	hostGen uint64
	query   string
	files   []FileEntry
	err     error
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
	hostGen     uint64
	attachments []AttachmentItem
	text        string
	err         error
}

type modeUpdatedMsg struct {
	gen         uint64
	threadID    string
	prevMode    string
	hasPrevMode bool
	mode        string
	err         error
}

type decisionAckMsg struct {
	hostGen    uint64
	decisionID string
	err        error
}

type sessionsRefreshTickMsg struct {
	seq uint64
}

type sessionsRefreshedMsg struct {
	hostGen  uint64
	gen      uint64
	sessions []SessionItem
	err      error
}

type hostTestedMsg struct {
	hostGen uint64
	hostID  string
	res     remotehub.TestResult
}

type remoteAttachmentsUploadedMsg struct {
	hostGen uint64
	items   []AttachmentItem
	err     error
}

// AccountEntry represents one host-side runtime account/profile option.
type AccountEntry struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Active      bool   `json:"active"`
	Ready       bool   `json:"ready"`
	AuthSummary string `json:"auth_summary,omitempty"`
	Integration string `json:"integration,omitempty"`
	Removable   bool   `json:"removable"`
}

// AccountSummary represents aggregated auth and profile state for one runtime.
type AccountSummary struct {
	Agent              string         `json:"agent"`
	Label              string         `json:"label"`
	MultiAccount       bool           `json:"multi_account"`
	Installed          bool           `json:"installed"`
	Ready              bool           `json:"ready"`
	AuthSummary        string         `json:"auth_summary,omitempty"`
	Reason             string         `json:"reason,omitempty"`
	ActiveAccountID    string         `json:"active_account_id,omitempty"`
	ActiveAccountLabel string         `json:"active_account_label,omitempty"`
	Note               string         `json:"note,omitempty"`
	Accounts           []AccountEntry `json:"accounts"`
}

// AccountLoginInfo describes an active device-code or host-CLI login flow.
type AccountLoginInfo struct {
	LoginID         string `json:"login_id,omitempty"`
	Mode            string `json:"mode"`
	Agent           string `json:"agent"`
	AccountID       string `json:"account_id"`
	VerificationURL string `json:"verification_url,omitempty"`
	UserCode        string `json:"user_code,omitempty"`
	Command         string `json:"command,omitempty"`
	Note            string `json:"note,omitempty"`
}

// GitStashItem represents a saved git stash returned by git/stashes.
type GitStashItem struct {
	Ref       string `json:"ref"`
	Message   string `json:"message"`
	CreatedAt string `json:"created_at,omitempty"`
}

// CheckpointItem represents a safety snapshot returned by checkpoints/list.
type CheckpointItem struct {
	ID                string    `json:"id"`
	ConversationID    string    `json:"conversation_id,omitempty"`
	ThreadID          string    `json:"thread_id,omitempty"`
	TurnID            string    `json:"turn_id,omitempty"`
	Runtime           string    `json:"runtime,omitempty"`
	Workspace         string    `json:"workspace,omitempty"`
	Kind              string    `json:"kind,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	Summary           string    `json:"summary,omitempty"`
	SkippedLargeFiles int       `json:"skipped_large_files,omitempty"`
}

// CheckpointDiffEntry describes one file diff in checkpoints/preview.
type CheckpointDiffEntry struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// CheckpointPreview mirrors checkpoints/preview.
type CheckpointPreview struct {
	CheckpointID  string                `json:"checkpoint_id"`
	FilesAdded    int                   `json:"files_added"`
	FilesModified int                   `json:"files_modified"`
	FilesDeleted  int                   `json:"files_deleted"`
	Paths         []CheckpointDiffEntry `json:"paths"`
	Truncated     bool                  `json:"truncated,omitempty"`
	ConflictPath  string                `json:"conflict_path,omitempty"`
	Busy          bool                  `json:"busy,omitempty"`
	BusyReason    string                `json:"busy_reason,omitempty"`
}

// PromptAnchor points directly to an earlier user prompt cursor on the host.
type PromptAnchor struct {
	ID      string `json:"id"`
	Preview string `json:"preview"`
	Cursor  string `json:"cursor"`
}

// PromptIndexItem points to a user prompt anywhere in a session returned by include_prompt_index.
type PromptIndexItem struct {
	ID      string `json:"id"`
	TurnID  string `json:"turn_id"`
	Preview string `json:"preview"`
	Cursor  string `json:"cursor"`
}

type checkpointsLoadedMsg struct {
	gen         uint64
	cpGen       uint64
	threadID    string
	items       []CheckpointItem
	currentID   string
	unsupported string
	err         error
}

type checkpointPreviewLoadedMsg struct {
	gen         uint64
	cpGen       uint64
	threadID    string
	preview     *CheckpointPreview
	targetTitle string
	err         error
}

type checkpointRestoredMsg struct {
	gen        uint64
	cpGen      uint64
	threadID   string
	restoredID string
	undoID     string
	added      int
	modified   int
	deleted    int
	err        error
}

type promptAnchorJumpedMsg struct {
	gen            uint64
	threadID       string
	targetAnchorID string
	messages       []ChatMessage
	nextCursor     string
	promptAnchor   *PromptAnchor
	promptIndex    []PromptIndexItem
	err            error
}

type sessionActionMsg struct {
	hostGen   uint64
	openGen   uint64
	action    string
	threadID  string
	workspace string
	newTitle  string
	err       error
}

// OrchResolvedRole describes one resolved role assignment in orchestrator/config/get.
type OrchResolvedRole struct {
	Role         string `json:"role"`
	Agent        string `json:"agent"`
	AgentLabel   string `json:"agent_label,omitempty"`
	AccountID    string `json:"account_id"`
	AccountLabel string `json:"account_label,omitempty"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	Ready        bool   `json:"ready"`
	Reason       string `json:"reason,omitempty"`
	IsDefault    bool   `json:"is_default"`
}

// OrchConfig mirrors ResolvedConfig from orchestrator/config/get.
type OrchConfig struct {
	Roles                 []OrchResolvedRole `json:"roles"`
	WorktreeIsolation     bool               `json:"worktree_isolation"`
	RequirePlanApproval   bool               `json:"require_plan_approval"`
	RequireDeployApproval bool               `json:"require_deploy_approval"`
	ReuseRoleThreads      bool               `json:"reuse_role_threads"`
	SoftTokenBudget       int64              `json:"soft_token_budget,omitempty"`
}

// OrchTokenUsage mirrors internal/orchestrator.StepTokenUsage.
type OrchTokenUsage struct {
	InputTokens       int64 `json:"input_tokens,omitempty"`
	CachedInputTokens int64 `json:"cached_input_tokens,omitempty"`
	OutputTokens      int64 `json:"output_tokens,omitempty"`
	TotalTokens       int64 `json:"total_tokens,omitempty"`
	Estimated         bool  `json:"estimated,omitempty"`
}

// OrchHandoffBrief mirrors internal/orchestrator.HandoffBrief.
type OrchHandoffBrief struct {
	SourceThreadID string `json:"source_thread_id,omitempty"`
	SourceAgent    string `json:"source_agent,omitempty"`
	SourceTitle    string `json:"source_title,omitempty"`
	Goal           string `json:"goal,omitempty"`
	PlanSummary    string `json:"plan_summary,omitempty"`
	SkipPlanner    bool   `json:"skip_planner,omitempty"`
}

// OrchPendingGate mirrors internal/orchestrator.PendingGate.
type OrchPendingGate struct {
	Gate           string `json:"gate"`
	StepID         string `json:"step_id,omitempty"`
	Title          string `json:"title"`
	Summary        string `json:"summary,omitempty"`
	ResumeStage    string `json:"resume_stage,omitempty"`
	ResumeRound    int    `json:"resume_round,omitempty"`
	ResumeFeedback string `json:"resume_feedback,omitempty"`
	PromptedAt     int64  `json:"prompted_at,omitempty"`
}

// OrchRoleThread mirrors a role-bound thread entry on a Run.
type OrchRoleThread struct {
	ThreadID string `json:"thread_id"`
	Agent    string `json:"agent"`
}

// OrchStepAttachment mirrors internal/orchestrator.StepAttachment.
type OrchStepAttachment struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// OrchRunStep mirrors internal/orchestrator.RunStep.
type OrchRunStep struct {
	ID           string               `json:"id"`
	Role         string               `json:"role"`
	Round        int                  `json:"round"`
	Agent        string               `json:"agent"`
	AgentLabel   string               `json:"agent_label,omitempty"`
	AccountID    string               `json:"account_id,omitempty"`
	AccountLabel string               `json:"account_label,omitempty"`
	Model        string               `json:"model,omitempty"`
	Effort       string               `json:"effort,omitempty"`
	ThreadID     string               `json:"thread_id,omitempty"`
	TurnID       string               `json:"turn_id,omitempty"`
	WorktreePath string               `json:"worktree_path,omitempty"`
	ReusedThread bool                 `json:"reused_thread,omitempty"`
	Status       string               `json:"status"`
	Verdict      string               `json:"verdict,omitempty"`
	Summary      string               `json:"summary,omitempty"`
	Output       string               `json:"output,omitempty"`
	Error        string               `json:"error,omitempty"`
	Attachments  []OrchStepAttachment `json:"attachments,omitempty"`
	Usage        *OrchTokenUsage      `json:"usage,omitempty"`
	StartedAt    int64                `json:"started_at,omitempty"`
	FinishedAt   int64                `json:"finished_at,omitempty"`
}

// OrchRunSummary mirrors a host orchestrator run with full timeline details.
type OrchRunSummary struct {
	ID                   string                    `json:"id"`
	ConversationID       string                    `json:"conversation_id,omitempty"`
	SourceThreadID       string                    `json:"source_thread_id,omitempty"`
	SourceAgent          string                    `json:"source_agent,omitempty"`
	EntryMode            string                    `json:"entry_mode,omitempty"`
	Workspace            string                    `json:"workspace"`
	Title                string                    `json:"title"`
	Goal                 string                    `json:"goal"`
	Status               string                    `json:"status"`
	CurrentStepID        string                    `json:"current_step_id,omitempty"`
	MaxReviewRounds      int                       `json:"max_review_rounds,omitempty"`
	ReviewRound          int                       `json:"review_round,omitempty"`
	WorktreeIsolation    bool                      `json:"worktree_isolation,omitempty"`
	WorktreeBranch       string                    `json:"worktree_branch,omitempty"`
	WorktreePath         string                    `json:"worktree_path,omitempty"`
	WorktreeFallbackNote string                    `json:"worktree_fallback_note,omitempty"`
	SkipDeployer         bool                      `json:"skip_deployer,omitempty"`
	SoftTokenBudget      int64                     `json:"soft_token_budget,omitempty"`
	BudgetAlertCount     int                       `json:"budget_alert_count,omitempty"`
	TokenUsage           OrchTokenUsage            `json:"token_usage,omitempty"`
	RoleThreads          map[string]OrchRoleThread `json:"role_threads,omitempty"`
	Brief                OrchHandoffBrief          `json:"brief,omitempty"`
	PendingGate          *OrchPendingGate          `json:"pending_gate,omitempty"`
	Steps                []OrchRunStep             `json:"steps,omitempty"`
	PlanText             string                    `json:"plan_text,omitempty"`
	FinalSummary         string                    `json:"final_summary,omitempty"`
	Error                string                    `json:"error,omitempty"`
	CreatedAt            int64                     `json:"created_at,omitempty"`
	UpdatedAt            int64                     `json:"updated_at,omitempty"`
	FinishedAt           int64                     `json:"finished_at,omitempty"`
}

// HostUpdateInfo mirrors host/update/check.
type HostUpdateInfo struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	IsDevBuild      bool   `json:"is_dev_build"`
	Prerelease      bool   `json:"prerelease"`
	ReleaseURL      string `json:"release_url"`
	AssetName       string `json:"asset_name,omitempty"`
	ReloadSupported bool   `json:"reload_supported"`
}

// HostUpdateApplyInfo mirrors host/update/apply.
type HostUpdateApplyInfo struct {
	Updated        bool   `json:"updated"`
	CurrentVersion string `json:"current_version"`
	TargetVersion  string `json:"target_version"`
	ReloadArmed    bool   `json:"reload_armed"`
	ReloadNote     string `json:"reload_note,omitempty"`
}

// PendingConfirmAction holds an explicit user confirmation request for OverlayConfirmAction.
type PendingConfirmAction struct {
	Kind      string // "takeover" | "stash_drop" | "host_update_apply" | "account_delete" | "orch_cleanup" | "orch_delete" | "orch_cancel" | "snippet_delete"
	Title     string
	Subtitle  string
	Agent     string
	ThreadID  string
	Workspace string
	Target    string
}

type accountsLoadedMsg struct {
	hostGen   uint64
	summaries []AccountSummary
	err       error
}

type accountActionMsg struct {
	hostGen       uint64
	toast         string
	refreshAgents bool
	login         *AccountLoginInfo
	clearLogin    bool
	err           error
}

type orchLoadedMsg struct {
	hostGen uint64
	cfg     *OrchConfig
	runs    []OrchRunSummary
	err     error
}

type orchActionMsg struct {
	hostGen      uint64
	toast        string
	reload       bool
	openRunID    string
	deletedRunID string
	restoreDraft string
	run          *OrchRunSummary
	err          error
}

type orchRunLoadedMsg struct {
	gen   uint64
	runID string
	run   *OrchRunSummary
	err   error
}

type stashesLoadedMsg struct {
	gen      uint64
	threadID string
	stashes  []GitStashItem
	err      error
}

type stashActionMsg struct {
	gen      uint64
	threadID string
	toast    string
	err      error
}

type hostUpdateCheckMsg struct {
	hostGen uint64
	info    HostUpdateInfo
	err     error
}

type hostUpdateApplyMsg struct {
	hostGen uint64
	res     HostUpdateApplyInfo
	err     error
}
