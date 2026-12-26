package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

// Model implements the borderless Modex Bubble Tea cockpit.
type Model struct {
	ctx    context.Context
	cancel context.CancelFunc
	opts   Options

	clientID             string
	hub                  HubTransport
	instance             string
	connected              bool
	connErr                string
	localHostStarting      bool
	localHostAutoAttempted bool
	localHostErr           string
	localHostStarter       func(ctx context.Context, workspace, stateDir string) error
	backoff                time.Duration
	cursor               uint64
	openGen              uint64
	bootstrapGen         uint64
	modeReqGen           uint64
	optionReqGen         uint64
	pendingBootstrapOpen bool
	bootstrapLoaded      bool
	cfg                  TUIConfig
	settingsStatus       string
	sessionsRefreshSeq   uint64
	sessionsRefreshGen   uint64
	sessionsLoading      bool
	agentsLoading        bool
	modelsLoading        bool
	permissionsLoading   bool
	accountsLoading      bool
	orchOverviewLoading  bool
	stashesLoading       bool
	modelsCache          map[string][]ModelInfo
	slashCache           map[string][]SlashItem
	usageCache           map[string]*SessionUsage
	usage                *SessionUsage
	usageLoading         bool
	usageErr             string
	userSetModel         bool
	userSetMode          bool
	userSetEffort        bool
	orchChainStep        int

	loadingThread    string
	loadingAgent     string
	loadingTitle     string
	loadingStartedAt time.Time
	hasOpenedThread  bool

	txCache transcriptCache

	workspace          string
	repoWorkspace      string
	agentID            string
	threadID           string
	modelID            string
	mode               string
	effort             string
	availableModes     []string
	modeOptions        []ModeOption
	thoughtOptions     []EffortOption
	plannerOption      *SessionOption
	executorOption     *SessionOption
	permissionMode     string
	permissionProfile  string
	permissionSandbox  string
	approvalPolicy     string
	approvalsReviewer  string
	permissionProfiles []PermissionProfile
	planMode           bool
	detail             DetailLevel
	sidebarOpen        bool
	focus              FocusArea

	width         int
	height        int
	scrollOffset  int
	historyCursor string
	loadingOlder  bool

	agents    []AgentInfo
	sessions  []SessionItem
	models    []ModelInfo
	slashCmds []SlashItem
	workers   []worker.Record
	worktrees []worktree.WorktreeInfo

	messages            []ChatMessage
	subagents           []SubagentItem
	subagentFilter      SubagentFilter
	subagentShowAll     bool
	streamed            map[string]*strings.Builder
	historyUsers        map[string]bool
	historyAsst         map[string]string
	historyTools        map[string]bool
	overlap             map[string]int
	historySeq          uint64
	activeTurn          string
	pendingTurn         bool
	stoppingTurn        bool
	streamPendingItemID string
	streamPending       string
	streamPaceOn        bool
	streamPaceLast      time.Time
	streamPaceGen       uint64

	comp         composer
	attachments  []AttachmentItem
	atFiles      []FileEntry
	atQuery      string
	atSelected   int
	slashMatches []SlashItem
	slashSel     int

	overlay    OverlayMode
	ovFilter   string
	ovSelected int

	decisions    []DecisionItem
	allDecisions []DecisionItem
	knownDecs    map[string]bool
	qIdx         int
	qInput       string
	qAnswers     map[string]any

	spinnerIdx               int
	beamTick                 int
	spinnerOn                bool
	spinnerGen               uint64
	turnStartedAt            time.Time
	toast                    string
	toastSeq                 uint64
	toastDirty               bool
	hasToastTone             bool
	toastToneOverride        toastTone
	sendMsg                  func(tea.Msg)
	toastTimerMu             sync.Mutex
	toastTimer               *time.Timer
	toastTTL                 time.Duration
	agentsFromCache          bool
	homeAgentAutoPicked      bool
	noticeText               string
	noticeIsErr              bool
	noticeSeq                uint64
	prevTotalLines           int
	expandedSteps            map[string]bool
	stepHitRows              map[int]string
	lastSideW                int
	lastMainW                int
	lastBodyH                int
	quitting                 bool
	accounts                 []AccountSummary
	activeLogin              *AccountLoginInfo
	orchConfig               *OrchConfig
	orchRuns                 []OrchRunSummary
	activeOrchRunID          string
	orchOpenGen              uint64
	orchLoadingRunID         string
	orchReplanMode           bool
	orchExpandedSteps        map[string]bool
	stashes                  []GitStashItem
	checkpoints              []CheckpointItem
	currentCheckpointID      string
	checkpointsUnsupported   string
	checkpointsLoading       bool
	checkpointPreview        *CheckpointPreview
	checkpointPreviewTitle   string
	checkpointPreviewLoading bool
	checkpointRestoring      bool
	lastUndoCheckpointID     string
	checkpointGen            uint64
	checkpointRestoreGen     uint64
	searchActive             bool
	searchQuery              string
	searchMatches            []int
	searchMatchIdx           int
	promptAnchor             *PromptAnchor
	jumpingPrompt            bool
	jumpedActive             bool
	jumpedMessages           []ChatMessage
	jumpedAnchor             *PromptAnchor
	jumpedNextCursor         string
	renameTargetID           string
	renameTargetWS           string
	renameInput              string
	renameReturnToSessions   bool
	forking                  bool
	localDeletingThreads     map[string]bool
	hostUpdate               *HostUpdateInfo
	confirmAction            *PendingConfirmAction
	lastBlockedThreadID      string
	lastBlockedAgent         string
	lastBlockedWorkspace     string
	lastExitedSession        *tuiLastSessionEntry
	pendingResume            bool

	cfgStore         *clientconfig.Store
	sharedCfg        clientconfig.SharedConfig
	systemDark       bool
	pal              tuiPalette
	themeRev         uint64
	themePreviewPrev *clientconfig.SharedConfig
	keyCaptureAction string

	windowFocused      bool
	hasWindowSize      bool
	focusResyncPending bool
	attachSynced       bool
	notifDedup         *notify.Deduplicator
	notifDisp          *notify.Dispatcher
	knownDecThreads    map[string]string
	lastAlertThreadID  string
	lastAlertOrchRunID string
	lastAlertAgent     string
	lastAlertWorkspace string

	hostStore           *remotehub.Store
	cloudStore          *remotehub.CloudStore
	openBrowser         func(string) error
	cloudStatus         *remotehub.PublicCloudStatus
	cloudLoading        bool
	cloudPendingCode    string
	cloudPendingURL     string
	cloudPendingKind    string
	cloudCancel         context.CancelFunc
	cloudGen            uint64
	cloudPollInterval   time.Duration
	remoteDialer        RemoteHubDialer
	remoteTester        RemoteHubTester
	hostGen             uint64
	dialGen             uint64
	dialCancel          context.CancelFunc
	activeHostID        string
	activeHostName      string
	activeHostTransport string
	activeHostProfile   *remotehub.HostProfile
	localWorkspace      string
	remoteProjects      []RemoteProjectItem
	savedHosts          []remotehub.PublicProfile
	hostTestResults     map[string]remotehub.TestResult
	hostTestingID       string
	hostForm            *hostFormState
	lastExitedByHost    map[string]*tuiLastSessionEntry

	fileGen                uint64
	filesLoading           bool
	fileEntries            []FileEntry
	filesTruncated         bool
	filesErr               string
	fileViewerLoading      bool
	fileViewerPath         string
	fileViewerRelPath      string
	fileViewerWorkspace    string
	fileViewerLang         string
	fileViewerSize         int64
	fileViewerTruncated    bool
	fileViewerBinary       bool
	fileViewerMime         string
	fileViewerLines        []string
	fileViewerHighlighted  [][]syntaxSpan
	fileViewerScroll       int
	fileViewerLineStart    int
	fileViewerLineEnd      int
	fileViewerReturnPicker bool
	fileViewerErr          string
	linkHitRows            map[int][]transcriptLinkHit
	snippets            []clientconfig.Snippet
	snippetForm         *snippetFormState
	pinnedThreads       []string
}

func detectSystemDark() bool {
	val := strings.TrimSpace(os.Getenv("COLORFGBG"))
	if val == "" {
		return true
	}
	parts := strings.Split(val, ";")
	last := strings.TrimSpace(parts[len(parts)-1])
	var bg int
	if n, err := fmt.Sscanf(last, "%d", &bg); err == nil && n == 1 {
		if bg == 7 || bg == 15 || bg >= 246 {
			return false
		}
	}
	return true
}

func (m *Model) p() tuiPalette {
	if m == nil {
		return defaultTUIPalette()
	}
	pal := m.pal.resolved()
	pal.Transparent = m.cfg.TransparentPrompt
	return pal
}

func (m *Model) refreshPalette() {
	m.pal = paletteFromShared(m.sharedCfg, m.systemDark)
	m.themeRev++
}

func (m *Model) isSidebarRight() bool {
	return m != nil && strings.EqualFold(strings.TrimSpace(m.cfg.SidebarPosition), "right")
}

// NewModel builds a Bubble Tea cockpit model wired to opts.
func NewModel(ctx context.Context, opts Options) *Model {
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithCancel(ctx)
	ws := strings.TrimSpace(opts.Workspace)
	cwdWS := ""
	if wd, err := os.Getwd(); err == nil && strings.TrimSpace(wd) != "" {
		cwdWS = filepath.Clean(wd)
	}
	localWS := ws
	if localWS == "" {
		localWS = cwdWS
	} else {
		localWS = filepath.Clean(localWS)
	}
	cfgStore := clientconfig.NewStore(configDirFromPath(opts.ConfigPath))
	sharedCfg := cfgStore.LoadShared()
	var pinnedThreads []string
	if cfgStore.Dir() != "" {
		pinnedThreads = cfgStore.LoadDesktop().PinnedThreads
	}
	tuiCfg := loadTUIConfig(opts.ConfigPath)
	sysDark := detectSystemDark()
	pal := paletteFromShared(sharedCfg, sysDark)
	if opts.Detail == "" {
		opts.Detail = DetailVibe
	}
	if !opts.DetailExplicit && opts.Detail == DetailVibe && strings.EqualFold(sharedCfg.DetailMode, "tech") {
		opts.Detail = DetailTech
	}
	sidebarOpen := opts.Detail == DetailTech
	switch strings.ToLower(strings.TrimSpace(tuiCfg.SidebarDefault)) {
	case "open":
		sidebarOpen = true
	case "hidden":
		sidebarOpen = false
	}
	if opts.ClipboardOut == nil {
		opts.ClipboardOut = os.Stdout
	}
	notifDisp := opts.NotifyDispatcher
	if notifDisp == nil {
		notifDisp = notify.NewDispatcher()
	}
	clientID := hubclient.NewClientID()
	if opts.Dialer == nil {
		opts.Dialer = defaultDialer(clientID)
	}
	hostStore := opts.HostStore
	if hostStore == nil && strings.TrimSpace(opts.StateDir) != "" {
		hostStore = remotehub.NewStore(opts.StateDir)
	}
	cloudStore := opts.CloudStore
	if cloudStore == nil && strings.TrimSpace(opts.StateDir) != "" {
		cloudStore = remotehub.NewCloudStore(opts.StateDir)
	}
	openBrowser := opts.OpenBrowser
	if openBrowser == nil {
		openBrowser = relayclient.OpenBrowser
	}
	remoteDialer := opts.RemoteDialer
	if remoteDialer == nil {
		remoteDialer = func(ctx context.Context, prof remotehub.HostProfile, instance string, dOpts supervisor.HubDialOptions) (HubTransport, error) {
			if hostStore == nil {
				return nil, errors.New("host profile store unavailable")
			}
			keyBytes, err := hostStore.LoadKeyBytes(prof)
			if err != nil {
				return nil, err
			}
			return remotehub.DialProfile(ctx, prof, keyBytes, instance, dOpts)
		}
	}
	remoteTester := opts.RemoteTester
	if remoteTester == nil {
		remoteTester = func(ctx context.Context, prof remotehub.HostProfile) remotehub.TestResult {
			if hostStore == nil {
				return remotehub.TestResult{OK: false, Error: "host profile store unavailable"}
			}
			keyBytes, err := hostStore.LoadKeyBytes(prof)
			if err != nil {
				return remotehub.TestResult{OK: false, Error: err.Error()}
			}
			return remotehub.TestProfile(ctx, prof, keyBytes)
		}
	}
	m := &Model{
		ctx:                  cctx,
		cancel:               cancel,
		opts:                 opts,
		clientID:             clientID,
		backoff:              250 * time.Millisecond,
		hostGen:              1,
		openGen:              1,
		bootstrapGen:         1,
		modeReqGen:           1,
		optionReqGen:         1,
		sessionsRefreshGen:   1,
		spinnerGen:           1,
		hostStore:            hostStore,
		cloudStore:           cloudStore,
		openBrowser:          openBrowser,
		localHostStarter:     opts.LocalHostStarter,
		remoteDialer:         remoteDialer,
		remoteTester:         remoteTester,
		activeHostID:         remotehub.LocalProfileID,
		activeHostName:       "This computer",
		activeHostTransport:  "local",
		localWorkspace:       localWS,
		workspace:            localWS,
		repoWorkspace:        localWS,
		hostTestResults:      make(map[string]remotehub.TestResult),
		lastExitedByHost:     make(map[string]*tuiLastSessionEntry),
		agentID:              strings.TrimSpace(opts.AgentID),
		threadID:             strings.TrimSpace(opts.ThreadID),
		detail:               opts.Detail,
		cfg:                  tuiCfg,
		cfgStore:             cfgStore,
		sharedCfg:            sharedCfg,
		snippets:             cfgStore.LoadSnippets().Snippets,
		pinnedThreads:        pinnedThreads,
		systemDark:           sysDark,
		pal:                  pal,
		themeRev:             1,
		windowFocused:        true,
		notifDedup:           notify.NewDeduplicator(256),
		notifDisp:            notifDisp,
		knownDecThreads:      make(map[string]string),
		sidebarOpen:          sidebarOpen,
		width:                120,
		height:               36,
		streamed:             make(map[string]*strings.Builder),
		historyUsers:         make(map[string]bool),
		historyAsst:          make(map[string]string),
		historyTools:         make(map[string]bool),
		overlap:              make(map[string]int),
		knownDecs:            make(map[string]bool),
		modelsCache:          make(map[string][]ModelInfo),
		slashCache:           make(map[string][]SlashItem),
		usageCache:           make(map[string]*SessionUsage),
		expandedSteps:        make(map[string]bool),
		stepHitRows:          make(map[int]string),
		linkHitRows:          make(map[int][]transcriptLinkHit),
		orchExpandedSteps:    make(map[string]bool),
		localDeletingThreads: make(map[string]bool),
	}
	if reqHost := strings.TrimSpace(opts.HostID); reqHost != "" && !strings.EqualFold(reqHost, remotehub.LocalProfileID) {
		prof, isRemote, rerr := ResolveHostProfile(hostStore, reqHost)
		if rerr != nil {
			m.setErrorToast(rerr.Error())
		} else if isRemote {
			cp := prof
			m.activeHostID = prof.ID
			m.activeHostName = prof.Name
			m.activeHostTransport = prof.Mode
			m.activeHostProfile = &cp
			m.connErr = "Connecting to " + prof.Name + "…"
			// Keep localWorkspace anchored to local cwd so remote --workspace never pollutes local switches/attachments.
			m.localWorkspace = cwdWS
			if opts.WorkspaceExplicit {
				cleanWS := cleanHostPath(opts.Workspace, true)
				m.workspace = cleanWS
				m.repoWorkspace = cleanWS
			} else {
				m.workspace = ""
				m.repoWorkspace = ""
			}
		}
	}
	if !m.isRemoteHost() {
		m.lastExitedSession = loadLastSession(opts.StateDir, localWS)
		if cachedAgents, cachedLastAgent := loadAgentsCache(opts.StateDir); len(cachedAgents) > 0 {
			m.agents = cachedAgents
			m.agentsFromCache = true
			if m.threadID == "" && m.agentID == "" {
				if cachedLastAgent != "" {
					if ag := m.findAgent(cachedLastAgent); ag.Ready {
						m.agentID = ag.ID
					}
				}
				if m.agentID == "" {
					if ag := m.pickInitialHomeAgent(); ag.ID != "" {
						m.agentID = ag.ID
					}
				}
				if m.agentID != "" {
					m.homeAgentAutoPicked = true
				}
			}
		}
	}
	return m
}

// Run launches the full-screen Bubble Tea TUI and blocks until quit or ctx cancellation.
func Run(ctx context.Context, opts Options) error {
	return runProgram(ctx, opts, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithReportFocus())
}

func runProgram(ctx context.Context, opts Options, programOpts ...tea.ProgramOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m := NewModel(ctx, opts)
	defer func() {
		m.flushLastSessionOnExit()
		m.closeHub()
	}()
	allOpts := append([]tea.ProgramOption{tea.WithContext(ctx)}, programOpts...)
	p := tea.NewProgram(m, allOpts...)
	m.sendMsg = p.Send
	_, err := p.Run()
	return err
}

func (m *Model) closeHub() {
	m.cancelToastTimer()
	if m.dialCancel != nil {
		m.dialCancel()
		m.dialCancel = nil
	}
	if m.cloudCancel != nil {
		m.cloudCancel()
		m.cloudCancel = nil
	}
	if m.notifDisp != nil {
		m.notifDisp.Close()
	}
	if m.hub != nil {
		_ = m.hub.Close()
		m.hub = nil
	}
	if m.cancel != nil {
		m.cancel()
	}
}

func (m *Model) effectiveToastTTL() time.Duration {
	if m.toastTTL > 0 {
		return m.toastTTL
	}
	return 3500 * time.Millisecond
}

func (m *Model) cancelToastTimer() {
	m.toastTimerMu.Lock()
	if m.toastTimer != nil {
		m.toastTimer.Stop()
		m.toastTimer = nil
	}
	m.toastTimerMu.Unlock()
}

func (m *Model) scheduleToastExpiry(seq uint64) {
	m.cancelToastTimer()
	send := m.sendMsg
	if send == nil {
		return
	}
	ctx := m.ctx
	dur := m.effectiveToastTTL()
	m.toastTimerMu.Lock()
	m.toastTimer = time.AfterFunc(dur, func() {
		if ctx == nil || ctx.Err() == nil {
			send(toastExpireMsg{seq: seq})
		}
	})
	m.toastTimerMu.Unlock()
}

func batchNonNil(cmds ...tea.Cmd) tea.Cmd {
	var nonNil []tea.Cmd
	for _, c := range cmds {
		if c != nil {
			nonNil = append(nonNil, c)
		}
	}
	switch len(nonNil) {
	case 0:
		return nil
	case 1:
		return nonNil[0]
	default:
		return tea.Batch(nonNil...)
	}
}

func (m *Model) Init() tea.Cmd {
	return m.dialHubCmd()
}

func (m *Model) dialHubCmd() tea.Cmd {
	if m.dialCancel != nil {
		m.dialCancel()
		m.dialCancel = nil
	}
	m.dialGen++
	hostGen := m.hostGen
	dialGen := m.dialGen
	hostID := firstNonEmpty(m.activeHostID, remotehub.LocalProfileID)
	var prof remotehub.HostProfile
	isRemote := false
	if hostID != remotehub.LocalProfileID && m.activeHostProfile != nil {
		prof = *m.activeHostProfile
		isRemote = true
	}
	timeout := 8 * time.Second
	if isRemote {
		timeout = 18 * time.Second
	}
	dialCtx, dialCancel := context.WithTimeout(m.ctx, timeout)
	m.dialCancel = dialCancel

	dial := m.opts.Dialer
	remoteDial := m.remoteDialer
	stateDir := m.opts.StateDir
	clientID := m.clientID
	cursor := m.cursor
	prevInst := m.instance
	ctx := m.ctx
	return func() tea.Msg {
		defer dialCancel()
		opts := supervisor.HubDialOptions{
			Cursor:     cursor,
			ClientID:   clientID,
			ClientKind: "tui",
			CLI:        true,
			Heartbeat:  true,
		}
		if isRemote {
			if remoteDial == nil {
				return hubConnectedMsg{hostGen: hostGen, dialGen: dialGen, hostID: hostID, transport: prof.Mode, err: errors.New("remote host dialer unavailable")}
			}
			hc, err := remoteDial(dialCtx, prof, prevInst, opts)
			if err != nil && cursor > 0 && isCursorOrInstanceError(err) && dialCtx.Err() == nil {
				opts.Cursor = 0
				hc, err = remoteDial(dialCtx, prof, "", opts)
			}
			if err == nil && hc != nil && (dialCtx.Err() != nil || ctx.Err() != nil) {
				_ = hc.Close()
				return hubConnectedMsg{hostGen: hostGen, dialGen: dialGen, hostID: hostID, transport: prof.Mode, err: context.Canceled}
			}
			tr := prof.Mode
			if err == nil && hc != nil {
				if rc, ok := hc.(RemoteHubTransport); ok && strings.TrimSpace(rc.Transport()) != "" {
					tr = rc.Transport()
				}
			}
			return hubConnectedMsg{hostGen: hostGen, dialGen: dialGen, hostID: hostID, transport: tr, client: hc, err: err}
		}

		hc, ep, err := dial(dialCtx, stateDir, opts)
		if err != nil && cursor > 0 && isCursorOrInstanceError(err) && dialCtx.Err() == nil {
			opts.Cursor = 0
			hc, ep, err = dial(dialCtx, stateDir, opts)
		}
		if err == nil && hc != nil && (dialCtx.Err() != nil || ctx.Err() != nil) {
			_ = hc.Close()
			return hubConnectedMsg{hostGen: hostGen, dialGen: dialGen, hostID: remotehub.LocalProfileID, transport: "local", err: context.Canceled}
		}
		return hubConnectedMsg{hostGen: hostGen, dialGen: dialGen, hostID: remotehub.LocalProfileID, transport: "local", client: hc, ep: ep, err: err}
	}
}

func listenHubCmd(hc HubTransport, hostGen uint64) tea.Cmd {
	if hc == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case ev, ok := <-hc.Events():
			if !ok {
				return hubDisconnectedMsg{hostGen: hostGen, err: errors.New("hub event channel closed")}
			}
			return hubEventMsg{hostGen: hostGen, ev: ev}
		case <-hc.Done():
			return hubDisconnectedMsg{hostGen: hostGen, err: errors.New("supervisor disconnected")}
		}
	}
}

func (m *Model) setToast(text string) {
	m.toast = text
	m.hasToastTone = false
	if text != "" {
		m.toastDirty = true
	}
}

func (m *Model) setErrorToast(text string) {
	m.toast = text
	if text != "" {
		m.toastToneOverride = toastToneError
		m.hasToastTone = true
		m.toastDirty = true
	} else {
		m.hasToastTone = false
	}
}

func (m *Model) setToastWithTone(text string, tone toastTone) {
	m.toast = text
	if text != "" {
		m.toastToneOverride = tone
		m.hasToastTone = true
		m.toastDirty = true
	} else {
		m.hasToastTone = false
	}
}

func (m *Model) clearToast() {
	m.toast = ""
	m.toastDirty = false
	m.hasToastTone = false
	m.toastSeq++
	m.cancelToastTimer()
}

func (m *Model) resetUnreadyHomeSelection() {
	m.models = nil
	m.modelsLoading = false
	m.modelID = ""
	m.effort = ""
	m.usage = nil
	m.userSetModel = false
	m.userSetEffort = false
	m.userSetMode = false
	m.mode = "default"
	m.planMode = false
	m.availableModes = nil
	m.modeOptions = nil
	m.thoughtOptions = nil
	m.plannerOption = nil
	m.executorOption = nil
	m.permissionProfiles = nil
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	prevToast := m.toast
	prevNoticeSeq := m.noticeSeq
	m.toastDirty = false
	nextModel, cmd := m.updateInner(msg)
	if m.toast != "" && (m.toast != prevToast || m.toastDirty) {
		if m.toast != prevToast && !m.toastDirty {
			m.hasToastTone = false
		}
		if m.noticeSeq == prevNoticeSeq && m.noticeText != "" {
			m.noticeText = ""
			m.noticeIsErr = false
			m.noticeSeq++
		}
		m.toastSeq++
		m.scheduleToastExpiry(m.toastSeq)
	} else if m.toast == "" && prevToast != "" {
		m.hasToastTone = false
		m.toastSeq++
		m.cancelToastTimer()
	}
	m.toastDirty = false
	return nextModel, cmd
}

func (m *Model) showNotice(text string, isErr bool) tea.Cmd {
	clean := strings.TrimSpace(hubclient.SanitizeTerminalText(text))
	if clean == "" {
		return nil
	}
	m.noticeText = clean
	m.noticeIsErr = isErr
	m.noticeSeq++
	m.clearToast()
	seq := m.noticeSeq
	return tea.Tick(3500*time.Millisecond, func(time.Time) tea.Msg {
		return noticeExpireMsg{seq: seq}
	})
}

func (m *Model) clearNotice() {
	m.noticeText = ""
	m.noticeIsErr = false
	m.noticeSeq++
	m.lastBlockedThreadID = ""
	m.lastBlockedAgent = ""
	m.lastBlockedWorkspace = ""
}

func (m *Model) setDetailLevel(next DetailLevel) {
	if m.detail == next {
		return
	}
	if m.prevTotalLines == 0 && m.scrollOffset > 0 && len(m.txCache.allLines) > 0 {
		m.prevTotalLines = len(m.txCache.allLines)
	}
	m.detail = next
	m.sharedCfg.DetailMode = string(next)
	if m.cfgStore != nil && m.cfgStore.Dir() != "" {
		if saved, err := m.cfgStore.SaveShared(m.sharedCfg); err == nil {
			m.sharedCfg = saved
		} else {
			m.setErrorToast("Detail mode changed in memory only (config write failed: " + err.Error() + ")")
			return
		}
	}
	if next == DetailTech {
		m.setToast("Detail mode: Tech (compact steps — click or " + keyDisplayLabel(m.activeKeybinds().ToggleExpandStep) + " to expand)")
	} else {
		m.setToast("Detail mode: Vibe (clean chat, tools hidden)")
	}
}

func (m *Model) isBusy() bool {
	return m.loadingThread != "" || m.orchLoadingRunID != "" || m.activeTurn != "" || m.pendingTurn || m.hasRunningTool() || m.activeOrchRunIsExecuting()
}

func (m *Model) needsSpinner() bool {
	return m.isBusy() || (m.overlay == OverlayUsage && m.usageLoading)
}

func (m *Model) isSessionsLoading() bool {
	if len(m.visibleSessions()) > 0 || len(m.orchRuns) > 0 {
		return false
	}
	if strings.TrimSpace(m.ovFilter) != "" {
		return false
	}
	return !m.bootstrapLoaded || m.sessionsLoading
}

func (m *Model) isActiveOverlayLoading() bool {
	filtering := strings.TrimSpace(m.ovFilter) != ""
	switch m.overlay {
	case OverlaySessionPicker:
		return m.isSessionsLoading()
	case OverlayCheckpoints:
		return m.checkpointsLoading && len(m.checkpoints) == 0 && m.checkpointsUnsupported == "" && !filtering
	case OverlayFilePicker:
		return m.filesLoading && len(m.fileEntries) == 0 && m.filesErr == "" && !filtering
	case OverlayCloud:
		return m.cloudLoading && m.cloudStatus == nil && m.cloudPendingCode == ""
	case OverlayAccountsPicker:
		return m.accountsLoading && len(m.accounts) == 0 && m.activeLogin == nil && !filtering
	case OverlayOrchOverview:
		return m.orchOverviewLoading && len(m.orchRuns) == 0 && m.orchConfig == nil && !filtering
	case OverlayStashPicker:
		return m.stashesLoading && len(m.stashes) == 0 && !filtering
	case OverlayPermissionsPicker:
		return m.threadID != "" && m.permissionsLoading && len(m.permissionProfiles) == 0 && !filtering
	case OverlayAgentPicker:
		return (m.agentsLoading || !m.bootstrapLoaded) && len(m.agents) == 0 && !filtering
	case OverlayModelPicker:
		return m.modelsLoading && len(m.models) == 0 && !filtering
	default:
		return false
	}
}

func (m *Model) beginThreadLoading(agentID, threadID, title string) {
	m.forking = false
	m.loadingAgent = agentID
	m.loadingThread = threadID
	m.loadingTitle = title
	m.loadingStartedAt = time.Now()
}

func (m *Model) clearThreadLoading() {
	m.loadingThread = ""
	m.loadingAgent = ""
	m.loadingTitle = ""
	m.loadingStartedAt = time.Time{}
}

func slashCacheKey(agentID, ws string) string {
	return agentID + "\x00" + normalizeWorkspaceCacheKey(ws)
}

func (m *Model) stopSpinner() {
	m.spinnerOn = false
	m.spinnerGen++
}

func (m *Model) scheduleSpinnerTickCmd() tea.Cmd {
	m.spinnerGen++
	gen := m.spinnerGen
	return tea.Tick(90*time.Millisecond, func(time.Time) tea.Msg {
		return spinnerTickMsg{gen: gen}
	})
}

func (m *Model) ensureSpinnerCmd() tea.Cmd {
	if !m.needsSpinner() || m.spinnerOn {
		return nil
	}
	m.spinnerOn = true
	return m.scheduleSpinnerTickCmd()
}

func (m *Model) userDefaultChoiceFor(agentID string) clientconfig.DefaultModelChoice {
	if m == nil || len(m.sharedCfg.DefaultModels) == 0 {
		return clientconfig.DefaultModelChoice{}
	}
	return m.sharedCfg.DefaultModels[strings.ToLower(strings.TrimSpace(agentID))]
}

func (m *Model) hasReadyDefaultAgent() bool {
	if m == nil {
		return false
	}
	defID := strings.ToLower(strings.TrimSpace(m.sharedCfg.DefaultAgent))
	if defID == "" {
		return false
	}
	return m.findAgent(defID).Ready
}

func (m *Model) preferredModelIDFor(agentID string, models []ModelInfo) string {
	def := m.userDefaultChoiceFor(agentID)
	if def.Model != "" {
		if len(models) == 0 {
			return def.Model
		}
		for _, md := range models {
			if md.ID == def.Model {
				return def.Model
			}
		}
	}
	return defaultModelID(models)
}

func (m *Model) preferredEffortFor(agentID, modelID string, models []ModelInfo, thoughtOptions []EffortOption) string {
	var effs []EffortOption
	if len(thoughtOptions) > 0 {
		effs = thoughtOptions
	} else {
		for _, md := range models {
			if md.ID == modelID {
				effs = md.SupportedEfforts
				break
			}
		}
	}
	if len(effs) == 0 {
		return ""
	}
	def := m.userDefaultChoiceFor(agentID)
	if def.Model == modelID && def.Effort != "" {
		for _, ef := range effs {
			if ef.Value == def.Effort {
				return ef.Value
			}
		}
	}
	for _, md := range models {
		if md.ID == modelID && md.DefaultEffort != "" {
			return md.DefaultEffort
		}
	}
	return effs[0].Value
}

func (m *Model) setDefaultModelForAgent(agentID, modelID, effort string) tea.Cmd {
	agKey := strings.ToLower(strings.TrimSpace(agentID))
	cleanModel := strings.TrimSpace(modelID)
	if agKey == "" || cleanModel == "" {
		return m.showNotice("Choose a model first before setting a default", true)
	}
	if m.sharedCfg.DefaultModels == nil {
		m.sharedCfg.DefaultModels = make(map[string]clientconfig.DefaultModelChoice)
	}
	m.sharedCfg.DefaultModels[agKey] = clientconfig.DefaultModelChoice{
		Model:  cleanModel,
		Effort: strings.TrimSpace(effort),
	}
	label := modelDisplayName(cleanModel, m.models)
	if eff := strings.TrimSpace(effort); eff != "" {
		label += " · " + formatEffortLabel(eff)
	}
	agLabel := firstNonEmpty(m.findAgent(agKey).Label, agKey)
	return m.saveSharedAndToast(fmt.Sprintf("Default model for %s: %s", agLabel, label))
}

func (m *Model) clearDefaultModelForAgent(agentID string) tea.Cmd {
	agKey := strings.ToLower(strings.TrimSpace(agentID))
	if agKey == "" || len(m.sharedCfg.DefaultModels) == 0 {
		m.setToast("No saved default model for " + firstNonEmpty(m.findAgent(agKey).Label, agKey))
		return nil
	}
	if _, ok := m.sharedCfg.DefaultModels[agKey]; !ok {
		m.setToast("No saved default model for " + firstNonEmpty(m.findAgent(agKey).Label, agKey))
		return nil
	}
	delete(m.sharedCfg.DefaultModels, agKey)
	if len(m.sharedCfg.DefaultModels) == 0 {
		m.sharedCfg.DefaultModels = nil
	}
	agLabel := firstNonEmpty(m.findAgent(agKey).Label, agKey)
	return m.saveSharedAndToast("Cleared default model for " + agLabel)
}

func (m *Model) setDefaultAgent(agentID string) tea.Cmd {
	agKey := strings.ToLower(strings.TrimSpace(agentID))
	if agKey == "" {
		if m.sharedCfg.DefaultAgent == "" {
			m.setToast("No default agent saved")
			return nil
		}
		m.sharedCfg.DefaultAgent = ""
		return m.saveSharedAndToast("Cleared default agent")
	}
	m.sharedCfg.DefaultAgent = agKey
	agLabel := firstNonEmpty(m.findAgent(agKey).Label, agKey)
	return m.saveSharedAndToast("Default agent: " + agLabel)
}

func (m *Model) pickInitialHomeAgent() AgentInfo {
	if m.opts.AgentID != "" {
		if ag := m.findAgent(m.opts.AgentID); ag.Ready {
			return ag
		}
	}
	if m.agentID != "" && !m.homeAgentAutoPicked {
		if ag := m.findAgent(m.agentID); ag.Ready {
			return ag
		}
	}
	if m.sharedCfg.DefaultAgent != "" {
		if ag := m.findAgent(m.sharedCfg.DefaultAgent); ag.Ready {
			return ag
		}
	}
	if m.agentID != "" {
		if ag := m.findAgent(m.agentID); ag.Ready {
			return ag
		}
	}
	if len(m.sessions) > 0 {
		if ag := m.findAgent(m.sessions[0].Agent); ag.Ready {
			return ag
		}
	}
	if ready := m.readyAgents(); len(ready) > 0 {
		return ready[0]
	}
	return AgentInfo{}
}

func (m *Model) homeLaunchAgent() AgentInfo {
	if m.agentID != "" {
		if ag := m.findAgent(m.agentID); ag.Ready {
			return ag
		}
	}
	return m.pickInitialHomeAgent()
}

func (m *Model) preferredCacheAgentID() string {
	if m.agentID != "" && m.findAgent(m.agentID).Ready {
		return m.agentID
	}
	if len(m.sessions) > 0 && m.findAgent(m.sessions[0].Agent).Ready {
		return m.sessions[0].Agent
	}
	if ag := m.pickInitialHomeAgent(); ag.ID != "" {
		return ag.ID
	}
	return ""
}

func (m *Model) cycleHomeAgent() (AgentInfo, tea.Cmd) {
	ready := m.readyAgents()
	if len(ready) == 0 {
		return AgentInfo{}, nil
	}
	nextIdx := 0
	for i, ag := range ready {
		if ag.ID == m.agentID {
			nextIdx = (i + 1) % len(ready)
			break
		}
	}
	next := ready[nextIdx]
	m.agentID = next.ID
	m.homeAgentAutoPicked = false
	m.modelID = ""
	m.models = nil
	m.modelsLoading = false
	m.effort = ""
	m.userSetEffort = false
	m.mode = "default"
	m.planMode = false
	m.availableModes = nil
	m.modeOptions = nil
	m.thoughtOptions = nil
	m.plannerOption = nil
	m.executorOption = nil
	m.permissionProfiles = nil
	m.usageLoading = false
	m.usageErr = ""
	m.usage = quotaFromUsageWithoutContext(m.usageCache[next.ID])
	var cacheCmd tea.Cmd
	if !m.agentsFromCache && !m.isRemoteHost() {
		cacheCmd = saveAgentsCacheCmd(m.opts.StateDir, m.agents, next.ID)
	}
	if cached := m.modelsCache[next.ID]; len(cached) > 0 {
		m.models = slices.Clone(cached)
		m.modelID = m.preferredModelIDFor(next.ID, m.models)
		if !next.HasCapability("session_options") {
			m.syncEffortForSelectedModel()
		}
		return next, cacheCmd
	}
	return next, batchNonNil(m.loadModelsCmd(next.ID), cacheCmd)
}

func (m *Model) currentSessionEntry() *tuiLastSessionEntry {
	if m == nil {
		return nil
	}
	isRemote := m.isRemoteHost()
	ws := cleanHostPath(firstNonEmpty(m.repoWorkspace, m.workspace), isRemote)
	if strings.TrimSpace(m.activeOrchRunID) != "" {
		title := m.activeOrchRunID
		if r := m.activeOrchRun(); r != nil {
			title = firstNonEmpty(r.Title, r.Goal, r.ID)
			ws = firstNonEmpty(cleanHostPath(r.Workspace, isRemote), ws)
		}
		return &tuiLastSessionEntry{
			Kind:      "orch",
			OrchRunID: m.activeOrchRunID,
			Workspace: ws,
			Title:     title,
			UpdatedAt: time.Now().UTC(),
		}
	}
	if strings.TrimSpace(m.threadID) != "" {
		return &tuiLastSessionEntry{
			Kind:          "thread",
			ThreadID:      m.threadID,
			Agent:         firstNonEmpty(m.agentID, m.sessionAgentByID(m.threadID)),
			Workspace:     ws,
			ExecWorkspace: cleanHostPath(firstNonEmpty(m.workspace, ws), isRemote),
			Title:         firstNonEmpty(m.sessionTitleByID(m.threadID), m.threadID),
			UpdatedAt:     time.Now().UTC(),
		}
	}
	return nil
}

func (m *Model) rememberExitedSession(entry *tuiLastSessionEntry, syncDisk bool) tea.Cmd {
	if m == nil || entry == nil || !entry.valid() {
		return nil
	}
	cp := *entry
	m.lastExitedSession = &cp
	if m.lastExitedByHost == nil {
		m.lastExitedByHost = make(map[string]*tuiLastSessionEntry)
	}
	hostCopy := cp
	m.lastExitedByHost[firstNonEmpty(m.activeHostID, remotehub.LocalProfileID)] = &hostCopy
	if m.isRemoteHost() {
		return nil
	}
	if syncDisk {
		_ = saveLastSession(m.opts.StateDir, cp)
		return nil
	}
	return saveLastSessionCmd(m.opts.StateDir, cp)
}

func (m *Model) flushLastSessionOnExit() {
	if m == nil || m.isRemoteHost() {
		return
	}
	if entry := m.currentSessionEntry(); entry != nil {
		m.rememberExitedSession(entry, true)
		return
	}
	if m.lastExitedSession != nil && m.lastExitedSession.valid() {
		_ = saveLastSession(m.opts.StateDir, *m.lastExitedSession)
	}
}

func (m *Model) resumeLastSession() tea.Cmd {
	m.overlay = OverlayNone
	m.ovFilter = ""
	m.ovSelected = 0
	curr := m.currentSessionEntry()

	var target *tuiLastSessionEntry
	if m.lastExitedSession != nil && m.lastExitedSession.valid() && (curr == nil || !m.lastExitedSession.sameTarget(*curr)) {
		cp := *m.lastExitedSession
		target = &cp
	} else {
		isRemote := m.isRemoteHost()
		bestUpdated := int64(-1)
		for _, s := range m.visibleSessions() {
			if strings.TrimSpace(s.ID) == "" {
				continue
			}
			cand := tuiLastSessionEntry{
				Kind:      "thread",
				ThreadID:  s.ID,
				Agent:     s.Agent,
				Workspace: cleanHostPath(firstNonEmpty(s.Workspace, m.orchWorkspace()), isRemote),
				Title:     firstNonEmpty(s.Title, s.ID),
			}
			if curr != nil && cand.sameTarget(*curr) {
				continue
			}
			if s.UpdatedAt > bestUpdated {
				bestUpdated = s.UpdatedAt
				cp := cand
				target = &cp
			}
		}
		for _, r := range m.orchRuns {
			if strings.TrimSpace(r.ID) == "" {
				continue
			}
			cand := tuiLastSessionEntry{
				Kind:      "orch",
				OrchRunID: r.ID,
				Workspace: cleanHostPath(firstNonEmpty(r.Workspace, m.orchWorkspace()), isRemote),
				Title:     firstNonEmpty(r.Title, r.Goal, r.ID),
			}
			if curr != nil && cand.sameTarget(*curr) {
				continue
			}
			if r.UpdatedAt > bestUpdated {
				bestUpdated = r.UpdatedAt
				cp := cand
				target = &cp
			}
		}
	}

	if target == nil {
		if !m.bootstrapLoaded && curr == nil {
			m.pendingResume = true
			m.setToast("Loading recent session to resume…")
			return nil
		}
		if curr != nil {
			m.setToast("Already in the most recent session")
			return nil
		}
		m.setToast("No recent session to resume in this workspace")
		return nil
	}

	if m.hub == nil || !m.connected {
		cp := *target
		m.lastExitedSession = &cp
		m.pendingResume = true
		m.setToast("Waiting for host connection to resume…")
		return nil
	}

	m.pendingResume = false
	if target.normalizedKind() == "orch" {
		return m.openOrchRun(target.OrchRunID)
	}
	agID := firstNonEmpty(target.Agent, m.sessionAgentByID(target.ThreadID))
	ws := firstNonEmpty(target.ExecWorkspace, target.Workspace, m.workspaceForThread(target.ThreadID), m.orchWorkspace())
	if m.isOrchChildThread(target.ThreadID) {
		ws = firstNonEmpty(target.ExecWorkspace, m.workspaceForThread(target.ThreadID), target.Workspace, m.orchWorkspace())
	}
	title := firstNonEmpty(m.sessionTitleByID(target.ThreadID), target.Title, target.ThreadID)
	ag := m.findAgent(agID)
	if ag.ID == "" {
		ag.ID = agID
	}
	m.beginThreadLoading(ag.ID, target.ThreadID, title)
	return tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, target.ThreadID, ws, false))
}

func (m *Model) resetToHome() tea.Cmd {
	return m.resetToHomeInternal(true)
}

func (m *Model) resetToHomeDiscardSession() tea.Cmd {
	return m.resetToHomeInternal(false)
}

func (m *Model) exitPromptJump() {
	if m == nil || !m.jumpedActive {
		return
	}
	m.jumpedActive = false
	m.jumpedMessages = nil
	m.jumpedAnchor = nil
	m.jumpedNextCursor = ""
	m.scrollOffset = 0
	m.txCache.reset()
	if m.searchActive {
		m.recomputeSearchMatches(false)
	}
}

func (m *Model) resetTransientChatState() {
	m.checkpointGen++
	m.checkpointRestoreGen++
	m.checkpoints = nil
	m.currentCheckpointID = ""
	m.checkpointsUnsupported = ""
	m.checkpointsLoading = false
	m.checkpointPreview = nil
	m.checkpointPreviewTitle = ""
	m.checkpointPreviewLoading = false
	m.checkpointRestoring = false
	m.lastUndoCheckpointID = ""
	m.searchActive = false
	m.searchQuery = ""
	m.searchMatches = nil
	m.searchMatchIdx = 0
	m.promptAnchor = nil
	m.jumpingPrompt = false
	m.jumpedActive = false
	m.jumpedMessages = nil
	m.jumpedAnchor = nil
	m.jumpedNextCursor = ""
	m.subagents = nil
	m.subagentFilter = SubagentFilterAll
	m.subagentShowAll = false
	m.stashesLoading = false
	m.permissionsLoading = false
	m.forking = false
}

func (m *Model) resetToHomeInternal(remember bool) tea.Cmd {
	m.pendingResume = false
	m.resetTransientChatState()
	var saveCmd tea.Cmd
	if remember {
		saveCmd = m.rememberExitedSession(m.currentSessionEntry(), false)
	} else if exited := m.currentSessionEntry(); exited != nil {
		if m.lastExitedSession != nil && m.lastExitedSession.sameTarget(*exited) {
			m.lastExitedSession = nil
		}
		if m.lastExitedByHost != nil {
			if prev, ok := m.lastExitedByHost[m.notifHostKey()]; ok && prev != nil && prev.sameTarget(*exited) {
				delete(m.lastExitedByHost, m.notifHostKey())
			}
		}
	}
	m.clearStreamPacer()
	m.openGen++
	m.forking = false
	m.modeReqGen++
	m.optionReqGen++
	m.clearThreadLoading()
	m.clearNotice()
	m.hasOpenedThread = false
	m.txCache.reset()
	m.prevTotalLines = 0
	m.historyCursor = ""
	m.loadingOlder = false
	m.userSetModel = false
	m.userSetMode = false
	m.userSetEffort = false
	m.orchChainStep = 0
	m.activeOrchRunID = ""
	m.orchLoadingRunID = ""
	m.orchReplanMode = false
	m.orchOpenGen++
	clear(m.orchExpandedSteps)
	if m.repoWorkspace != "" {
		m.workspace = m.repoWorkspace
	} else if !m.isRemoteHost() && m.localWorkspace != "" {
		m.workspace = m.localWorkspace
		m.repoWorkspace = m.localWorkspace
	}
	m.threadID = ""
	m.activeTurn = ""
	m.pendingTurn = false
	m.stoppingTurn = false
	m.turnStartedAt = time.Time{}
	m.stopSpinner()
	m.messages = nil
	m.attachments = nil
	m.decisions = nil
	m.allDecisions = nil
	clear(m.streamed)
	clear(m.overlap)
	clear(m.historyUsers)
	clear(m.historyAsst)
	clear(m.historyTools)
	clear(m.knownDecs)
	clear(m.expandedSteps)
	clear(m.stepHitRows)
	clear(m.linkHitRows)
	m.scrollOffset = 0
	ag := m.homeLaunchAgent()
	if ag.ID != "" {
		m.agentID = ag.ID
	}
	m.modelID = ""
	m.models = nil
	m.modelsLoading = false
	m.effort = ""
	m.mode = "default"
	m.availableModes = nil
	m.modeOptions = nil
	m.thoughtOptions = nil
	m.plannerOption = nil
	m.executorOption = nil
	m.permissionProfile = ""
	m.permissionSandbox = ""
	m.approvalPolicy = ""
	m.approvalsReviewer = ""
	m.stashes = nil
	m.confirmAction = nil
	m.lastBlockedThreadID = ""
	m.lastBlockedAgent = ""
	m.lastBlockedWorkspace = ""
	m.permissionProfiles = nil
	m.planMode = false
	m.usageLoading = false
	m.usageErr = ""
	m.usage = quotaFromUsageWithoutContext(m.usageCache[m.agentID])
	var loadCmd tea.Cmd
	if cached := m.modelsCache[m.agentID]; len(cached) > 0 {
		m.models = slices.Clone(cached)
		m.modelID = m.preferredModelIDFor(m.agentID, m.models)
		if !ag.HasCapability("session_options") {
			m.syncEffortForSelectedModel()
		}
	} else {
		loadCmd = m.loadModelsCmd(m.agentID)
	}
	return batchNonNil(saveCmd, loadCmd)
}

func (m *Model) defaultNonPlanMode() string {
	for _, pref := range []string{"default", "build"} {
		for _, mode := range m.availableModes {
			if strings.EqualFold(strings.TrimSpace(mode), pref) {
				return strings.TrimSpace(mode)
			}
		}
	}
	for _, mode := range m.availableModes {
		clean := strings.TrimSpace(mode)
		if clean != "" && !strings.EqualFold(clean, "plan") {
			return clean
		}
	}
	if m.agentID == "opencode" {
		return "build"
	}
	return "default"
}

func (m *Model) activeBranch() string {
	isRemote := m.isRemoteHost()
	if strings.TrimSpace(m.workspace) != "" {
		for _, wt := range m.worktrees {
			if sameHostWorkspace(wt.Path, m.workspace, isRemote) && strings.TrimSpace(wt.Branch) != "" {
				return wt.Branch
			}
		}
	}
	for _, wt := range m.worktrees {
		if (wt.WorktreeID == "main" || len(m.worktrees) == 1) && strings.TrimSpace(wt.Branch) != "" {
			return wt.Branch
		}
	}
	return ""
}

func (m *Model) activeSessionTitle() string {
	for _, s := range m.sessions {
		if s.ID == m.threadID && strings.TrimSpace(s.Title) != "" {
			return s.Title
		}
	}
	return hostBaseName(m.workspace, m.isRemoteHost())
}

func isOrchestratorModel(modelID, displayName string) bool {
	return strings.Contains(strings.ToLower(modelID), "orchestrator") ||
		strings.Contains(strings.ToLower(displayName), "orchestrator")
}

func indexOfCurrentChoice(opt *SessionOption) int {
	if opt == nil || len(opt.Options) == 0 {
		return 0
	}
	for i, ch := range opt.Options {
		if ch.Value == opt.CurrentValue {
			return i
		}
	}
	return 0
}

func (m *Model) buildComposerMeta(isHome bool) composerMeta {
	pal := m.p()
	kb := m.activeKeybinds()
	switchKey := keyDisplayLabel(kb.SwitchMode)
	agID := m.agentID
	if !isHome && m.loadingThread != "" && m.loadingAgent != "" {
		agID = m.loadingAgent
	}
	ag := m.findAgent(agID)
	agentLabel := firstNonEmpty(ag.Label, agID, "Select agent")
	if isHome && len(m.agents) == 0 && !m.bootstrapLoaded {
		agentLabel = "Loading…"
	}
	activeModelID := firstNonEmpty(m.modelID, defaultModelID(m.models))
	modelLabel := modelDisplayName(activeModelID, m.models)
	effortLabel := ""
	if strings.TrimSpace(m.effort) != "" && !isOrchestratorModel(activeModelID, modelLabel) {
		effortLabel = formatEffortLabel(m.effort)
	}
	rightHint := ""
	if m.cfg.ShowFooterHints {
		rightHint = switchKey + " mode · /model"
		if isHome {
			rightHint = switchKey + " agent · /model"
		}
	}
	minLines, maxLines := 1, 8
	if m.height > 0 && m.height <= 24 {
		minLines, maxLines = 1, 4
	}
	busy := m.pendingTurn
	if !isHome {
		busy = m.isBusy()
	}
	spinnerFrame := ""
	if busy {
		spinnerFrame = spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	}
	return composerMeta{
		AgentLabel:    agentLabel,
		ModelLabel:    modelLabel,
		EffortLabel:   effortLabel,
		PlanMode:      m.planMode,
		Busy:          busy,
		SpinnerFrame:  spinnerFrame,
		BeamTick:      m.beamTick,
		RightHint:     rightHint,
		MinInputLines: minLines,
		MaxInputLines: maxLines,
		Palette:       pal,
		Transparent:   m.cfg.TransparentPrompt,
	}
}

func (m *Model) effectiveModeOptions() []ModeOption {
	ag := m.findAgent(m.agentID)
	if m.threadID != "" && len(m.modeOptions) > 0 {
		return m.modeOptions
	}
	if m.threadID == "" && ag.HasCapability("start_options") && ag.HasCapability("session_options") {
		return antigravityStartModes()
	}
	if len(m.availableModes) > 0 {
		out := make([]ModeOption, 0, len(m.availableModes))
		for _, id := range m.availableModes {
			clean := strings.TrimSpace(id)
			if clean == "" {
				continue
			}
			out = append(out, ModeOption{ID: clean, Label: firstNonEmpty(formatEffortLabel(clean), clean)})
		}
		if len(out) > 0 {
			return out
		}
	}
	return []ModeOption{
		{ID: "default", Label: "Default", Description: "Standard coding execution"},
		{ID: "plan", Label: "Plan", Description: "Read-only planning & architecture mode"},
	}
}

func (m *Model) effectiveEffortOptions() []EffortOption {
	if len(m.thoughtOptions) > 0 {
		return m.thoughtOptions
	}
	targetID := firstNonEmpty(m.modelID, defaultModelID(m.models))
	for _, md := range m.models {
		if md.ID == targetID {
			return md.SupportedEfforts
		}
	}
	return nil
}

func (m *Model) syncEffortForSelectedModel() {
	effs := m.effectiveEffortOptions()
	if len(effs) == 0 {
		m.effort = ""
		return
	}
	for _, ef := range effs {
		if ef.Value == m.effort {
			return
		}
	}
	targetID := firstNonEmpty(m.modelID, m.preferredModelIDFor(m.agentID, m.models))
	m.effort = m.preferredEffortFor(m.agentID, targetID, m.models, m.thoughtOptions)
}

func (m *Model) openPermissionsOverlay() (tea.Model, tea.Cmd) {
	ag := m.findAgent(m.agentID)
	if !ag.HasCapability("permission_profiles") {
		return m, m.showNotice("Permissions control is unavailable for "+firstNonEmpty(ag.Label, ag.ID, "this runtime"), true)
	}
	m.overlay = OverlayPermissionsPicker
	m.ovFilter = ""
	m.ovSelected = 0
	if m.threadID != "" {
		return m, m.loadPermissionsCmd("")
	}
	return m, nil
}

func (m *Model) findAgent(id string) AgentInfo {
	for _, a := range m.agents {
		if a.ID == id {
			return a
		}
	}
	return AgentInfo{ID: id, Label: id}
}

func (m *Model) agentSupportsTakeover(agentID string) bool {
	if len(m.agents) == 0 {
		return agentID == "codex"
	}
	return m.findAgent(agentID).HasCapability("takeover")
}

func (m *Model) readyAgents() []AgentInfo {
	var out []AgentInfo
	for _, a := range m.agents {
		if a.Ready {
			out = append(out, a)
		}
	}
	return out
}

func (m *Model) sidebarWidth() int {
	if !m.sidebarOpen || m.width < 104 {
		return 0
	}
	w := m.cfg.SidebarWidth
	if w <= 0 {
		w = m.width / 4
		if w < 28 {
			w = 28
		}
		if w > 38 {
			w = 38
		}
	} else {
		if w < 26 {
			w = 26
		}
		if w > 44 {
			w = 44
		}
	}
	if m.width-w < 24 {
		w = m.width - 24
		if w < 22 {
			return 0
		}
	}
	return w
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (m *Model) orchWorkspace() string {
	return firstNonEmpty(m.repoWorkspace, m.workspace)
}

func (m *Model) isOrchChildThread(tid string) bool {
	if tid == "" || len(m.orchRuns) == 0 {
		return false
	}
	return allOrchChildThreadIDs(m.orchRuns)[tid]
}

func (m *Model) orchRunForStepThread(tid string) (string, string, string, bool) {
	if tid == "" || len(m.orchRuns) == 0 {
		return "", "", "", false
	}
	if !allOrchChildThreadIDs(m.orchRuns)[tid] {
		return "", "", "", false
	}
	for i := range m.orchRuns {
		r := &m.orchRuns[i]
		title := firstNonEmpty(r.Title, r.Goal)
		for _, s := range r.Steps {
			if strings.TrimSpace(s.ThreadID) == tid {
				return r.ID, title, s.Agent, true
			}
		}
		for _, rt := range r.RoleThreads {
			if strings.TrimSpace(rt.ThreadID) == tid {
				return r.ID, title, rt.Agent, true
			}
		}
	}
	return "", "", "", false
}

func (m *Model) isPinnedThread(id string) bool {
	tid := strings.TrimSpace(id)
	if tid == "" {
		return false
	}
	return slices.Contains(m.pinnedThreads, tid)
}

func (m *Model) togglePinThread(id string) (bool, error) {
	tid := strings.TrimSpace(id)
	if tid == "" {
		return false, nil
	}
	const maxPinnedThreads = 50
	alreadyPinned := slices.Contains(m.pinnedThreads, tid)
	var next []string
	if alreadyPinned {
		for _, existing := range m.pinnedThreads {
			if existing != tid {
				next = append(next, existing)
			}
		}
	} else {
		next = make([]string, 0, min(len(m.pinnedThreads)+1, maxPinnedThreads))
		next = append(next, tid)
		for _, existing := range m.pinnedThreads {
			if existing != tid && len(next) < maxPinnedThreads {
				next = append(next, existing)
			}
		}
	}
	if m.cfgStore != nil && m.cfgStore.Dir() != "" {
		payload := next
		if payload == nil {
			payload = []string{}
		}
		raw, err := json.Marshal(struct {
			PinnedThreads []string `json:"pinned_threads"`
		}{PinnedThreads: payload})
		if err != nil {
			return false, err
		}
		saved, err := m.cfgStore.MergeDesktopJSON(raw)
		if err != nil {
			return false, err
		}
		next = saved.PinnedThreads
	}
	m.pinnedThreads = next
	return !alreadyPinned, nil
}

func (m *Model) visibleSessions() []SessionItem {
	vis := filterVisibleSessions(m.sessions, m.orchRuns)
	if len(m.pinnedThreads) == 0 || len(vis) <= 1 {
		return vis
	}
	order := make(map[string]int, len(m.pinnedThreads))
	for i, id := range m.pinnedThreads {
		if _, exists := order[id]; !exists {
			order[id] = i
		}
	}
	pinned := make([]SessionItem, 0, len(order))
	rest := make([]SessionItem, 0, len(vis))
	for _, s := range vis {
		if _, ok := order[s.ID]; ok {
			pinned = append(pinned, s)
		} else {
			rest = append(rest, s)
		}
	}
	if len(pinned) == 0 {
		return vis
	}
	slices.SortStableFunc(pinned, func(a, b SessionItem) int {
		return order[a.ID] - order[b.ID]
	})
	return append(pinned, rest...)
}

func (m *Model) activeOrchRun() *OrchRunSummary {
	if m.activeOrchRunID == "" {
		return nil
	}
	for i := range m.orchRuns {
		if m.orchRuns[i].ID == m.activeOrchRunID {
			return &m.orchRuns[i]
		}
	}
	return nil
}

func (m *Model) activeOrchRunIsActive() bool {
	run := m.activeOrchRun()
	return run != nil && orchRunIsActive(run.Status)
}

func (m *Model) activeOrchRunIsExecuting() bool {
	run := m.activeOrchRun()
	return run != nil && orchRunIsExecuting(run.Status)
}

func (m *Model) orchStepExpanded(stepID string) bool {
	if val, ok := m.orchExpandedSteps[stepID]; ok {
		return val
	}
	run := m.activeOrchRun()
	if run == nil {
		return false
	}
	for _, s := range run.Steps {
		if s.ID == stepID {
			return s.ID == run.CurrentStepID || s.Status == "running" || s.Status == "waiting_decision" || s.Status == "failed"
		}
	}
	return false
}

func (m *Model) toggleOrchLatestStepExpanded() {
	run := m.activeOrchRun()
	if run == nil || len(run.Steps) == 0 {
		return
	}
	for i := len(run.Steps) - 1; i >= 0; i-- {
		s := run.Steps[i]
		if s.Role == "user" || s.ID == "" {
			continue
		}
		m.orchExpandedSteps[s.ID] = !m.orchStepExpanded(s.ID)
		return
	}
}

func (m *Model) openOrchRun(runID string) tea.Cmd {
	cleanID := strings.TrimSpace(runID)
	if cleanID == "" {
		return nil
	}
	prevEntry := m.currentSessionEntry()
	m.pendingResume = false
	m.clearStreamPacer()
	m.clearThreadLoading()
	m.clearNotice()
	m.openGen++
	m.orchOpenGen++
	m.resetTransientChatState()
	m.threadID = ""
	m.activeTurn = ""
	m.pendingTurn = false
	m.stoppingTurn = false
	m.turnStartedAt = time.Time{}
	m.messages = nil
	m.scrollOffset = 0
	m.prevTotalLines = 0
	m.planMode = false
	m.activeOrchRunID = cleanID
	m.orchLoadingRunID = cleanID
	m.orchReplanMode = false
	if run := m.activeOrchRun(); run != nil && strings.TrimSpace(run.Workspace) != "" {
		m.repoWorkspace = run.Workspace
		m.workspace = run.Workspace
	} else if m.repoWorkspace != "" {
		m.workspace = m.repoWorkspace
	}
	clear(m.orchExpandedSteps)
	clear(m.stepHitRows)
	clear(m.linkHitRows)
	m.syncVisibleDecisions()
	cmds := []tea.Cmd{m.loadOrchRunCmd(cleanID, m.orchOpenGen)}
	if c := m.ensureSpinnerCmd(); c != nil {
		cmds = append(cmds, c)
	}
	if curr := m.currentSessionEntry(); curr != nil {
		if prevEntry != nil && !prevEntry.sameTarget(*curr) {
			cp := *prevEntry
			m.lastExitedSession = &cp
			if m.lastExitedByHost != nil {
				m.lastExitedByHost[m.notifHostKey()] = &cp
			}
		}
		if scmd := m.persistLastSessionCmd(curr); scmd != nil {
			cmds = append(cmds, scmd)
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) upsertOrchRun(run OrchRunSummary) {
	replaced := false
	for i := range m.orchRuns {
		if m.orchRuns[i].ID == run.ID {
			m.orchRuns[i] = run
			replaced = true
			break
		}
	}
	if !replaced {
		m.orchRuns = append([]OrchRunSummary{run}, m.orchRuns...)
	}
	sortOrchRunsDesc(m.orchRuns)
}

func (m *Model) removeOrchRun(runID string) {
	cleanID := strings.TrimSpace(runID)
	if cleanID == "" {
		return
	}
	kept := m.orchRuns[:0:0]
	for _, r := range m.orchRuns {
		if r.ID != cleanID {
			kept = append(kept, r)
		}
	}
	m.orchRuns = kept
	if m.lastExitedSession != nil && m.lastExitedSession.OrchRunID == cleanID {
		m.lastExitedSession = nil
	}
	for k, entry := range m.lastExitedByHost {
		if entry != nil && entry.OrchRunID == cleanID {
			delete(m.lastExitedByHost, k)
		}
	}
	if m.activeOrchRunID == cleanID {
		m.activeOrchRunID = ""
		m.orchLoadingRunID = ""
		m.orchReplanMode = false
		m.orchOpenGen++
		clear(m.orchExpandedSteps)
		clear(m.stepHitRows)
		clear(m.linkHitRows)
		m.syncVisibleDecisions()
	}
}
