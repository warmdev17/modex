package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/notify"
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
	connected            bool
	connErr              string
	backoff              time.Duration
	cursor               uint64
	openGen              uint64
	pendingBootstrapOpen bool
	bootstrapLoaded      bool
	cfg                  TUIConfig
	settingsStatus       string
	sessionsRefreshSeq   uint64
	sessionsRefreshGen   uint64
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

	messages     []ChatMessage
	streamed     map[string]*strings.Builder
	historyUsers map[string]bool
	historyAsst  map[string]string
	historyTools map[string]bool
	overlap      map[string]int
	historySeq   uint64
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

	spinnerIdx           int
	beamTick             int
	spinnerOn            bool
	turnStartedAt        time.Time
	toast                string
	toastSeq             uint64
	toastDirty           bool
	hasToastTone         bool
	toastToneOverride    toastTone
	sendMsg              func(tea.Msg)
	toastTimerMu         sync.Mutex
	toastTimer           *time.Timer
	toastTTL             time.Duration
	agentsFromCache      bool
	homeAgentAutoPicked  bool
	noticeText           string
	noticeIsErr          bool
	noticeSeq            uint64
	prevTotalLines       int
	expandedSteps        map[string]bool
	stepHitRows          map[int]string
	lastSideW            int
	lastMainW            int
	quitting             bool
	accounts             []AccountSummary
	activeLogin          *AccountLoginInfo
	orchConfig           *OrchConfig
	orchRuns             []OrchRunSummary
	activeOrchRunID      string
	orchOpenGen          uint64
	orchLoadingRunID     string
	orchReplanMode       bool
	orchExpandedSteps    map[string]bool
	stashes              []GitStashItem
	hostUpdate           *HostUpdateInfo
	confirmAction        *PendingConfirmAction
	lastBlockedThreadID  string
	lastBlockedAgent     string
	lastBlockedWorkspace string

	cfgStore         *clientconfig.Store
	sharedCfg        clientconfig.SharedConfig
	systemDark       bool
	pal              tuiPalette
	themeRev         uint64
	themePreviewPrev *clientconfig.SharedConfig
	keyCaptureAction string

	windowFocused      bool
	attachSynced       bool
	notifDedup         *notify.Deduplicator
	notifDisp          *notify.Dispatcher
	knownDecThreads    map[string]string
	lastAlertThreadID  string
	lastAlertOrchRunID string
	lastAlertAgent     string
	lastAlertWorkspace string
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
	return m.pal.resolved()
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
	if ws == "" {
		if wd, err := os.Getwd(); err == nil {
			ws = wd
		}
	}
	cfgStore := clientconfig.NewStore(configDirFromPath(opts.ConfigPath))
	sharedCfg := cfgStore.LoadShared()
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
	m := &Model{
		ctx:               cctx,
		cancel:            cancel,
		opts:              opts,
		clientID:          clientID,
		backoff:           250 * time.Millisecond,
		openGen:           1,
		workspace:         filepath.Clean(ws),
		repoWorkspace:     filepath.Clean(ws),
		agentID:           strings.TrimSpace(opts.AgentID),
		threadID:          strings.TrimSpace(opts.ThreadID),
		detail:            opts.Detail,
		cfg:               tuiCfg,
		cfgStore:          cfgStore,
		sharedCfg:         sharedCfg,
		systemDark:        sysDark,
		pal:               pal,
		themeRev:          1,
		windowFocused:     true,
		notifDedup:        notify.NewDeduplicator(256),
		notifDisp:         notifDisp,
		knownDecThreads:   make(map[string]string),
		sidebarOpen:       sidebarOpen,
		width:             120,
		height:            36,
		streamed:          make(map[string]*strings.Builder),
		historyUsers:      make(map[string]bool),
		historyAsst:       make(map[string]string),
		historyTools:      make(map[string]bool),
		overlap:           make(map[string]int),
		knownDecs:         make(map[string]bool),
		modelsCache:       make(map[string][]ModelInfo),
		slashCache:        make(map[string][]SlashItem),
		usageCache:        make(map[string]*SessionUsage),
		expandedSteps:     make(map[string]bool),
		stepHitRows:       make(map[int]string),
		orchExpandedSteps: make(map[string]bool),
	}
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
	return m
}

// Run launches the full-screen Bubble Tea TUI and blocks until quit or ctx cancellation.
func Run(ctx context.Context, opts Options) error {
	m := NewModel(ctx, opts)
	defer m.closeHub()
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithReportFocus(), tea.WithContext(m.ctx))
	m.sendMsg = p.Send
	_, err := p.Run()
	return err
}

func (m *Model) closeHub() {
	m.cancelToastTimer()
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
	dial := m.opts.Dialer
	stateDir := m.opts.StateDir
	clientID := m.clientID
	cursor := m.cursor
	ctx := m.ctx
	return func() tea.Msg {
		dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		hc, ep, err := dial(dctx, stateDir, supervisor.HubDialOptions{
			Cursor:     cursor,
			ClientID:   clientID,
			ClientKind: "tui",
			CLI:        true,
			Heartbeat:  true,
		})
		return hubConnectedMsg{client: hc, ep: ep, err: err}
	}
}

func listenHubCmd(hc HubTransport) tea.Cmd {
	if hc == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case ev, ok := <-hc.Events():
			if !ok {
				return hubDisconnectedMsg{err: errors.New("hub event channel closed")}
			}
			return hubEventMsg{ev: ev}
		case <-hc.Done():
			return hubDisconnectedMsg{err: errors.New("supervisor disconnected")}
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

func (m *Model) updateInner(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.FocusMsg:
		m.windowFocused = true
		return m, nil

	case tea.BlurMsg:
		m.windowFocused = false
		return m, nil

	case notifyOSFallbackMsg:
		if m.cfg.OSCNotifications {
			m.emitNotificationOSC(msg.title, msg.body)
		}
		return m, nil

	case spinnerTickMsg:
		if !m.isBusy() || m.quitting {
			m.spinnerOn = false
			return m, nil
		}
		m.spinnerIdx = (m.spinnerIdx + 1) % len(spinnerFrames)
		m.beamTick++
		return m, m.scheduleSpinnerTickCmd()

	case streamPaceTickMsg:
		if msg.gen != m.streamPaceGen {
			return m, nil
		}
		if !m.streamPaceOn || m.quitting || m.streamPending == "" {
			m.clearStreamPacer()
			return m, nil
		}
		now := msg.at
		if now.IsZero() {
			now = time.Now()
		}
		elapsed := streamPaceInterval
		if !m.streamPaceLast.IsZero() {
			elapsed = now.Sub(m.streamPaceLast)
		}
		m.streamPaceLast = now
		chunk, rest := nextStreamSlice(m.streamPending, elapsed)
		if chunk != "" {
			m.appendAssistantDelta(m.streamPendingItemID, chunk)
		}
		m.streamPending = rest
		if m.streamPending == "" {
			m.clearStreamPacer()
			return m, nil
		}
		return m, m.scheduleStreamPaceTickCmd()

	case noticeExpireMsg:
		if msg.seq == m.noticeSeq {
			m.noticeText = ""
			m.noticeIsErr = false
		}
		return m, nil

	case toastExpireMsg:
		if msg.seq == m.toastSeq {
			m.toast = ""
			m.hasToastTone = false
		}
		return m, nil

	case hubConnectedMsg:
		if msg.err != nil {
			m.connected = false
			m.connErr = msg.err.Error()
			// Retry automatically after service reload swap without crashing the TUI.
			wait := m.backoff
			if m.backoff < 2*time.Second {
				m.backoff *= 2
			}
			if strings.Contains(m.connErr, "instance changed") ||
				strings.Contains(m.connErr, "replay gap") ||
				strings.Contains(m.connErr, "cursor ahead") {
				m.cursor = 0
			}
			return m, tea.Tick(wait, func(time.Time) tea.Msg { return reconnectTickMsg{} })
		}
		if m.hub != nil {
			_ = m.hub.Close()
		}
		m.hub = msg.client
		m.connected = true
		m.connErr = ""
		m.backoff = 250 * time.Millisecond
		ready := msg.client.Ready()
		instanceChanged := m.instance != "" && ready.Instance != "" && m.instance != ready.Instance
		m.instance = ready.Instance
		if ready.Cursor > 0 {
			m.cursor = ready.Cursor
		}
		if instanceChanged {
			m.flushStreamPacer()
			m.cursor = ready.Cursor
			m.historySeq = 0
			m.sessionsRefreshGen++
			m.sessionsRefreshSeq++
			m.activeTurn = ""
			m.pendingTurn = false
			m.stoppingTurn = false
			m.turnStartedAt = time.Time{}
			m.spinnerOn = false
			m.clearThreadLoading()
			clear(m.modelsCache)
			clear(m.slashCache)
			clear(m.usageCache)
			m.usage = nil
			m.usageErr = ""
			m.usageLoading = false
			m.decisions = nil
			m.allDecisions = nil
			clear(m.knownDecs)
			clear(m.knownDecThreads)
			m.attachSynced = false
			m.qIdx = 0
			m.qInput = ""
			m.qAnswers = nil
			m.setToast("Reconnected to reloaded modex-host (" + m.instance + ")")
		}
		if m.threadID != "" || m.activeOrchRunID != "" || len(m.agents) == 0 || m.agentsFromCache || instanceChanged {
			m.pendingBootstrapOpen = true
		}
		return m, tea.Batch(listenHubCmd(m.hub), m.loadAgentsFastCmd(), m.bootstrapCmd())

	case reconnectTickMsg:
		if m.connected || m.quitting {
			return m, nil
		}
		return m, m.dialHubCmd()

	case hubDisconnectedMsg:
		if m.quitting {
			return m, nil
		}
		m.flushStreamPacer()
		m.connected = false
		m.sessionsRefreshGen++
		m.sessionsRefreshSeq++
		m.activeTurn = ""
		m.pendingTurn = false
		m.stoppingTurn = false
		m.turnStartedAt = time.Time{}
		m.spinnerOn = false
		m.usageLoading = false
		m.clearThreadLoading()
		m.orchLoadingRunID = ""
		m.connErr = "Reconnecting to modex-host…"
		if m.hub != nil {
			_ = m.hub.Close()
			m.hub = nil
		}
		wait := m.backoff
		if m.backoff < 2*time.Second {
			m.backoff *= 2
		}
		return m, tea.Tick(wait, func(time.Time) tea.Msg { return reconnectTickMsg{} })

	case agentsLoadedMsg:
		if msg.err == nil && len(msg.agents) > 0 {
			m.agents = msg.agents
			m.agentsFromCache = false
			var cmds []tea.Cmd
			if m.threadID == "" && m.activeOrchRunID == "" && m.loadingThread == "" {
				if m.agentID == "" || !m.findAgent(m.agentID).Ready {
					if m.agentID != "" {
						m.resetUnreadyHomeSelection()
						m.agentID = ""
					}
					if ag := m.pickInitialHomeAgent(); ag.ID != "" {
						m.agentID = ag.ID
						m.homeAgentAutoPicked = m.opts.AgentID == ""
					}
				}
				if ag := m.findAgent(m.agentID); ag.Ready && len(m.models) == 0 {
					if cached := m.modelsCache[ag.ID]; len(cached) > 0 {
						m.models = slices.Clone(cached)
						if m.modelID == "" {
							m.modelID = defaultModelID(m.models)
						}
						if m.usage == nil {
							m.usage = quotaFromUsageWithoutContext(m.usageCache[ag.ID])
						}
					} else {
						if m.usage == nil {
							m.usage = quotaFromUsageWithoutContext(m.usageCache[ag.ID])
						}
						cmds = append(cmds, m.loadModelsCmd(ag.ID))
					}
				}
			}
			cmds = append(cmds, saveAgentsCacheCmd(m.opts.StateDir, msg.agents, m.preferredCacheAgentID()))
			return m, batchNonNil(cmds...)
		}
		return m, nil

	case bootstrapDataMsg:
		m.bootstrapLoaded = true
		if msg.err != nil {
			m.setErrorToast("Host load warning: " + msg.err.Error())
			return m, nil
		}
		m.attachSynced = true
		m.agents = msg.agents
		m.agentsFromCache = false
		m.sessions = msg.sessions
		if len(msg.orchRuns) > 0 || m.orchRuns == nil {
			m.orchRuns = msg.orchRuns
		}
		m.clampSessionOverlaySelection()
		m.workers = msg.workers
		m.worktrees = msg.worktrees
		if m.pendingBootstrapOpen {
			m.pendingBootstrapOpen = false
			if m.activeOrchRunID != "" {
				m.orchOpenGen++
				m.orchLoadingRunID = m.activeOrchRunID
				return m, tea.Batch(m.ensureSpinnerCmd(), m.loadOrchRunCmd(m.activeOrchRunID, m.orchOpenGen))
			}
			if m.threadID != "" {
				agID := m.agentID
				title := ""
				for _, s := range msg.sessions {
					if s.ID == m.threadID {
						if agID == "" {
							agID = s.Agent
						}
						title = s.Title
						break
					}
				}
				m.beginThreadLoading(agID, m.threadID, title)
				return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(m.findAgent(agID), m.threadID, m.workspace, false))
			}
			// Bare launch stays on Modex Home Screen rather than auto-opening an old session.
			prevAgent := m.agentID
			prevAutoPicked := m.homeAgentAutoPicked
			if m.homeAgentAutoPicked && m.opts.AgentID == "" && len(msg.sessions) > 0 {
				if recentAg := m.findAgent(msg.sessions[0].Agent); recentAg.Ready && recentAg.ID != m.agentID {
					m.agentID = recentAg.ID
					m.resetUnreadyHomeSelection()
				}
			}
			if m.agentID != "" && !m.findAgent(m.agentID).Ready {
				m.resetUnreadyHomeSelection()
				m.agentID = ""
			}
			if ag := m.pickInitialHomeAgent(); ag.ID != "" {
				if ag.ID != prevAgent && m.agentID != ag.ID {
					m.resetUnreadyHomeSelection()
				}
				m.agentID = ag.ID
				if prevAgent == "" {
					m.homeAgentAutoPicked = m.opts.AgentID == ""
				} else if !prevAutoPicked {
					m.homeAgentAutoPicked = false
				}
				var modelCmd tea.Cmd
				if len(m.models) == 0 {
					if cached := m.modelsCache[ag.ID]; len(cached) > 0 {
						m.models = slices.Clone(cached)
						if m.modelID == "" {
							m.modelID = defaultModelID(m.models)
						}
						if m.usage == nil {
							m.usage = quotaFromUsageWithoutContext(m.usageCache[ag.ID])
						}
					} else {
						if m.usage == nil {
							m.usage = quotaFromUsageWithoutContext(m.usageCache[ag.ID])
						}
						modelCmd = m.loadModelsCmd(ag.ID)
					}
				}
				return m, batchNonNil(modelCmd, saveAgentsCacheCmd(m.opts.StateDir, msg.agents, m.preferredCacheAgentID()))
			}
		}
		return m, saveAgentsCacheCmd(m.opts.StateDir, msg.agents, m.preferredCacheAgentID())

	case homePromptStartedMsg:
		if msg.opened.gen != 0 && msg.opened.gen != m.openGen {
			return m, nil
		}
		m.clearThreadLoading()
		if msg.opened.err != nil {
			m.pendingTurn = false
			m.turnStartedAt = time.Time{}
			m.spinnerOn = false
			m.comp.SetText(msg.restoreText)
			m.attachments = msg.restoreAttachments
			m.setErrorToast(msg.opened.err.Error())
			return m, nil
		}
		spinCmd := m.applyOpenedThread(msg.opened)
		if msg.turnErr != nil {
			m.pendingTurn = false
			m.turnStartedAt = time.Time{}
			m.spinnerOn = false
			m.comp.SetText(msg.restoreText)
			m.attachments = msg.restoreAttachments
			m.appendSystemMsg(msg.turnErr.Error(), true)
			return m, tea.Batch(m.bootstrapCmd(), spinCmd)
		}
		if m.activeTurn == "" {
			if !msg.opened.readOK && msg.turnID != "" {
				m.activeTurn = msg.turnID
				m.pendingTurn = false
			} else {
				m.pendingTurn = false
				m.turnStartedAt = time.Time{}
			}
		}
		return m, tea.Batch(m.bootstrapCmd(), m.ensureSpinnerCmd(), spinCmd)

	case threadOpenedMsg:
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		m.clearThreadLoading()
		if msg.err != nil {
			errText := "Error opening session: " + msg.err.Error()
			m.appendSystemMsg(errText, true)
			m.toast = errText
			if isTakeoverErrorText(msg.err.Error()) && msg.threadID != "" && m.agentSupportsTakeover(msg.agent) {
				m.lastBlockedThreadID = msg.threadID
				m.lastBlockedAgent = msg.agent
				m.lastBlockedWorkspace = msg.workspace
				return m, m.showNotice("Session owned by another client — run /takeover to claim ownership", true)
			}
			return m, m.showNotice(errText, true)
		}
		return m, m.applyOpenedThread(msg)

	case threadMetaHydratedMsg:
		if len(msg.models) > 0 && msg.agent != "" {
			m.modelsCache[msg.agent] = slices.Clone(msg.models)
		}
		if len(msg.slashCmds) > 0 && msg.agent != "" {
			m.slashCache[slashCacheKey(msg.agent, msg.workspace)] = slices.Clone(msg.slashCmds)
		}
		if msg.usage != nil && msg.agent != "" {
			m.usageCache[msg.agent] = mergeSessionUsage(m.usageCache[msg.agent], quotaFromUsageWithoutContext(msg.usage))
		}
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.threadID != "" && msg.threadID != m.threadID {
			return m, nil
		}
		if len(msg.models) > 0 && len(m.models) == 0 {
			m.models = slices.Clone(msg.models)
		}
		if !m.userSetModel {
			if msg.model != "" {
				m.modelID = msg.model
			} else if m.modelID == "" {
				m.modelID = defaultModelID(m.models)
			}
		}
		if !m.userSetEffort {
			if msg.effort != "" {
				m.effort = msg.effort
			} else if m.effort == "" && !m.findAgent(m.agentID).HasCapability("session_options") {
				m.syncEffortForSelectedModel()
			}
		}
		if len(msg.availableModes) > 0 {
			m.availableModes = slices.Clone(msg.availableModes)
		}
		if len(msg.modeOptions) > 0 {
			m.modeOptions = slices.Clone(msg.modeOptions)
		}
		if msg.permissionProfile != "" {
			m.permissionProfile = msg.permissionProfile
		}
		if msg.permissionSandbox != "" {
			m.permissionSandbox = msg.permissionSandbox
		}
		if msg.approvalPolicy != "" {
			m.approvalPolicy = msg.approvalPolicy
		}
		if msg.approvalsReviewer != "" {
			m.approvalsReviewer = msg.approvalsReviewer
		}
		if len(msg.permProfiles) > 0 {
			m.permissionProfiles = slices.Clone(msg.permProfiles)
		}
		if !m.userSetMode && msg.mode != "" {
			m.mode = msg.mode
			m.planMode = strings.EqualFold(msg.mode, "plan")
		}
		if len(msg.slashCmds) > 0 {
			m.slashCmds = slices.Clone(msg.slashCmds)
			m.refreshSlashMatches()
		}
		if msg.usage != nil {
			m.usage = mergeSessionUsage(m.usage, msg.usage)
			m.usageErr = ""
		}
		return m, nil

	case usageLoadedMsg:
		if msg.usage != nil && msg.agent != "" {
			m.usageCache[msg.agent] = mergeSessionUsage(m.usageCache[msg.agent], quotaFromUsageWithoutContext(msg.usage))
		}
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.agent != "" && m.agentID != "" && msg.agent != m.agentID {
			return m, nil
		}
		m.usageLoading = false
		if msg.err != nil {
			m.usageErr = msg.err.Error()
			return m, nil
		}
		m.usageErr = ""
		if m.threadID == "" {
			if msg.usage != nil {
				m.usage = mergeSessionUsage(quotaFromUsageWithoutContext(m.usageCache[m.agentID]), quotaFromUsageWithoutContext(msg.usage))
			}
			return m, nil
		}
		if msg.threadID != m.threadID {
			return m, nil
		}
		if msg.usage != nil {
			m.usage = mergeSessionUsage(m.usage, msg.usage)
		}
		return m, nil

	case sessionsRefreshTickMsg:
		if msg.seq != m.sessionsRefreshSeq || m.hub == nil || !m.connected {
			return m, nil
		}
		return m, m.refreshSessionsCmd()

	case sessionsRefreshedMsg:
		if msg.gen != m.sessionsRefreshGen || msg.err != nil {
			return m, nil
		}
		m.sessions = msg.sessions
		m.clampSessionOverlaySelection()
		return m, nil

	case modelsLoadedMsg:
		if msg.err == nil && msg.agent != "" {
			m.modelsCache[msg.agent] = slices.Clone(msg.models)
		}
		if msg.err == nil && msg.agent == m.agentID {
			m.models = msg.models
			if m.modelID == "" {
				m.modelID = defaultModelID(msg.models)
			}
			if !m.userSetEffort && m.effort == "" && !m.findAgent(m.agentID).HasCapability("session_options") {
				m.syncEffortForSelectedModel()
			}
		}
		return m, nil

	case optionUpdatedMsg:
		if msg.err != nil {
			m.orchChainStep = 0
			if msg.threadID == m.threadID && msg.optionID == "model" && m.modelID == msg.value {
				m.modelID = msg.prevValue
			}
			if msg.threadID == m.threadID && msg.optionID == "thought_level" && m.effort == msg.value {
				m.effort = msg.prevValue
			}
			if msg.threadID == m.threadID && msg.optionID == "orchestrator_planner" && m.plannerOption != nil {
				m.plannerOption.CurrentValue = msg.prevValue
			}
			if msg.threadID == m.threadID && msg.optionID == "orchestrator_executor" && m.executorOption != nil {
				m.executorOption.CurrentValue = msg.prevValue
			}
			return m, m.showNotice(fmt.Sprintf("Failed setting %s: %v", msg.optionID, msg.err), true)
		}
		if msg.threadID == m.threadID && len(msg.rawOptions) > 0 {
			parsed := parseSessionOptionsFull(msg.rawOptions)
			if parsed.HasOptions {
				if parsed.Model != "" {
					m.modelID = parsed.Model
				}
				if parsed.Mode != "" {
					m.mode = parsed.Mode
					m.planMode = strings.EqualFold(parsed.Mode, "plan")
				}
				m.effort = parsed.ThoughtLevel
				if len(parsed.Models) > 0 {
					m.models = parsed.Models
				}
				if len(parsed.Modes) > 0 {
					m.availableModes = parsed.Modes
				}
				if len(parsed.ModeOptions) > 0 {
					m.modeOptions = parsed.ModeOptions
				}
				m.thoughtOptions = parsed.ThoughtOpts
				m.plannerOption = parsed.Planner
				m.executorOption = parsed.Executor
			}
		}
		if msg.threadID == m.threadID && msg.optionID == "model" && msg.value != "" {
			m.modelID = msg.value
		}
		if msg.threadID == m.threadID && msg.optionID == "thought_level" {
			m.effort = msg.value
		}
		if msg.threadID == m.threadID && msg.optionID == "model" && m.orchChainStep == 1 {
			m.toast = ""
			if m.plannerOption != nil && len(m.plannerOption.Options) > 0 {
				m.overlay = OverlayPlannerPicker
				m.ovFilter = ""
				m.ovSelected = indexOfCurrentChoice(m.plannerOption)
				m.orchChainStep = 2
				return m, nil
			}
			if m.executorOption != nil && len(m.executorOption.Options) > 0 {
				m.overlay = OverlayExecutorPicker
				m.ovFilter = ""
				m.ovSelected = indexOfCurrentChoice(m.executorOption)
				m.orchChainStep = 0
				return m, nil
			}
			m.orchChainStep = 0
		}
		if msg.threadID == m.threadID && msg.optionID == "orchestrator_planner" && m.orchChainStep == 3 {
			m.orchChainStep = 0
			m.toast = ""
			if m.overlay == OverlayNone && m.executorOption != nil && len(m.executorOption.Options) > 0 {
				m.overlay = OverlayExecutorPicker
				m.ovFilter = ""
				m.ovSelected = indexOfCurrentChoice(m.executorOption)
				return m, nil
			}
		}
		if msg.optionID != "mode" {
			shown := firstNonEmpty(modelDisplayName(msg.value, m.models), msg.label, msg.value)
			m.setToast(fmt.Sprintf("%s set to %s", msg.optionID, shown))
		}
		return m, nil

	case olderHistoryLoadedMsg:
		if msg.gen != m.openGen || msg.threadID != m.threadID {
			return m, nil
		}
		m.loadingOlder = false
		if msg.err != nil {
			return m, m.showNotice("Older history failed: "+msg.err.Error(), true)
		}
		m.historyCursor = msg.nextCursor
		added := m.prependOlderMessages(msg.messages)
		if added == 0 && m.historyCursor == "" {
			m.setToast("Reached start of conversation")
		}
		return m, nil

	case permissionsLoadedMsg:
		if msg.gen != m.openGen || (msg.threadID != "" && msg.threadID != m.threadID) {
			return m, nil
		}
		if msg.err != nil {
			return m, m.showNotice("Permissions failed: "+msg.err.Error(), true)
		}
		if msg.profile != "" {
			m.permissionProfile = msg.profile
		}
		if msg.sandbox != "" {
			m.permissionSandbox = msg.sandbox
		}
		if msg.approvalPolicy != "" {
			m.approvalPolicy = msg.approvalPolicy
		}
		if msg.approvalsReviewer != "" {
			m.approvalsReviewer = msg.approvalsReviewer
		}
		if len(msg.profiles) > 0 {
			m.permissionProfiles = slices.Clone(msg.profiles)
		}
		if msg.profile != "" {
			m.setToast("Permissions: " + firstNonEmpty(permissionProfileLabel(msg.profile), msg.profile))
		}
		return m, nil

	case workspaceFilesMsg:
		if msg.err == nil && msg.query == m.atQuery {
			m.atFiles = msg.files
			m.atSelected = 0
		}
		return m, nil

	case modeUpdatedMsg:
		if msg.threadID != "" && msg.threadID != m.threadID {
			return m, nil
		}
		if msg.err != nil {
			if msg.hasPrevMode || msg.prevMode != "" {
				m.mode = msg.prevMode
				m.planMode = strings.EqualFold(msg.prevMode, "plan")
			}
			return m, m.showNotice("Mode update failed: "+msg.err.Error(), true)
		}
		m.mode = msg.mode
		m.planMode = strings.EqualFold(msg.mode, "plan")
		return m, nil

	case rpcNoticeMsg:
		if msg.restoreGen != 0 && msg.restoreGen != m.openGen {
			return m, nil
		}
		if msg.restoreThreadID != "" && msg.restoreThreadID != m.threadID {
			return m, nil
		}
		if msg.clearStopping {
			m.stoppingTurn = false
		}
		if msg.clearActiveTurn {
			m.flushStreamPacer()
			m.activeTurn = ""
			m.pendingTurn = false
			m.stoppingTurn = false
			m.turnStartedAt = time.Time{}
		}
		if msg.restoreText != "" && strings.TrimSpace(m.comp.Text()) == "" && (msg.restoreThreadID == "" || msg.restoreThreadID == m.threadID) {
			m.comp.SetText(msg.restoreText)
			m.refreshSlashMatches()
		}
		if len(msg.restoreAttachments) > 0 && (msg.restoreThreadID == "" || msg.restoreThreadID == m.threadID) {
			seen := make(map[string]bool, len(msg.restoreAttachments)+len(m.attachments))
			var merged []AttachmentItem
			for _, a := range append(slices.Clone(msg.restoreAttachments), m.attachments...) {
				if seen[a.Path] {
					continue
				}
				seen[a.Path] = true
				merged = append(merged, a)
				if len(merged) >= maxAttachments {
					break
				}
			}
			m.attachments = merged
		}
		if msg.isError {
			m.pendingTurn = false
			if !m.isBusy() {
				m.turnStartedAt = time.Time{}
			}
		}
		if msg.text != "" {
			m.appendSystemMsg(msg.text, msg.isError)
			if msg.isError && isTakeoverErrorText(msg.text) && m.threadID != "" && m.agentSupportsTakeover(m.agentID) {
				m.lastBlockedThreadID = m.threadID
				m.lastBlockedAgent = m.agentID
				m.lastBlockedWorkspace = m.workspace
				return m, m.showNotice("Active writer detected — run /takeover to claim ownership", true)
			}
		} else if msg.title != "" {
			m.setToast(msg.title)
		}
		return m, nil

	case accountsLoadedMsg:
		if msg.err != nil {
			return m, m.showNotice("Accounts failed: "+msg.err.Error(), true)
		}
		m.accounts = msg.summaries
		return m, nil

	case accountActionMsg:
		if msg.err != nil {
			return m, m.showNotice("Account action failed: "+msg.err.Error(), true)
		}
		if msg.clearLogin {
			m.activeLogin = nil
		} else if msg.login != nil {
			m.activeLogin = msg.login
		}
		if msg.login != nil && (msg.login.Mode == "device_code" || msg.login.Mode == "host_cli") {
			var detail string
			if msg.login.Mode == "device_code" {
				detail = fmt.Sprintf("Device login (%s/%s): code %s · open %s", msg.login.Agent, msg.login.AccountID, msg.login.UserCode, msg.login.VerificationURL)
			} else {
				detail = fmt.Sprintf("Host login (%s/%s): run %s", msg.login.Agent, msg.login.AccountID, msg.login.Command)
			}
			if m.threadID != "" {
				m.appendSystemMsg(detail, false)
			}
			m.toast = detail
			return m, m.showNotice(detail, false)
		}
		if msg.toast != "" {
			m.setToast(msg.toast)
		}
		if msg.refreshAgents {
			return m, tea.Batch(m.loadAccountsCmd(true), m.refreshWorktreesCmd())
		}
		return m, nil

	case orchLoadedMsg:
		if msg.cfg != nil {
			m.orchConfig = msg.cfg
		}
		if msg.err != nil {
			return m, m.showNotice("Orchestrator load failed: "+msg.err.Error(), true)
		}
		m.orchRuns = msg.runs
		m.syncVisibleDecisions()
		m.clampSessionOverlaySelection()
		return m, m.ensureSpinnerCmd()

	case orchRunLoadedMsg:
		if msg.gen != 0 && msg.gen != m.orchOpenGen {
			return m, nil
		}
		m.orchLoadingRunID = ""
		if msg.err != nil {
			return m, m.showNotice("Orchestrator run load failed: "+msg.err.Error(), true)
		}
		if msg.run != nil {
			if strings.TrimSpace(msg.run.Workspace) != "" && m.activeOrchRunID == msg.run.ID {
				m.repoWorkspace = msg.run.Workspace
				m.workspace = msg.run.Workspace
			}
			m.upsertOrchRun(*msg.run)
		}
		m.syncVisibleDecisions()
		return m, m.ensureSpinnerCmd()

	case orchActionMsg:
		if msg.err != nil {
			if msg.restoreDraft != "" && strings.TrimSpace(m.comp.Text()) == "" {
				m.comp.SetText(msg.restoreDraft)
			}
			return m, m.showNotice("Orchestrator action failed: "+msg.err.Error(), true)
		}
		if msg.run != nil {
			if strings.TrimSpace(msg.run.Workspace) != "" && m.activeOrchRunID == msg.run.ID {
				m.repoWorkspace = msg.run.Workspace
				m.workspace = msg.run.Workspace
			}
			m.upsertOrchRun(*msg.run)
		}
		if msg.toast != "" {
			m.setToast(msg.toast)
		}
		var cmds []tea.Cmd
		if msg.openRunID != "" {
			cmds = append(cmds, m.openOrchRun(msg.openRunID))
		} else if msg.reload {
			cmds = append(cmds, m.loadOrchOverviewCmd())
		}
		if c := m.ensureSpinnerCmd(); c != nil {
			cmds = append(cmds, c)
		}
		return m, tea.Batch(cmds...)

	case stashesLoadedMsg:
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.threadID != "" && msg.threadID != m.threadID {
			return m, nil
		}
		if msg.err != nil {
			if m.overlay == OverlayStashPicker {
				m.overlay = OverlayNone
			}
			return m, m.showNotice("Git stashes failed: "+msg.err.Error(), true)
		}
		m.stashes = msg.stashes
		return m, nil

	case stashActionMsg:
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.threadID != "" && msg.threadID != m.threadID {
			return m, nil
		}
		if msg.err != nil {
			return m, m.showNotice("Git stash failed: "+msg.err.Error(), true)
		}
		if msg.toast != "" {
			m.setToast(msg.toast)
		}
		if m.overlay == OverlayStashPicker {
			return m, m.loadStashesCmd()
		}
		return m, nil

	case hostUpdateCheckMsg:
		if msg.err != nil {
			return m, m.showNotice("Update check failed: "+msg.err.Error(), true)
		}
		info := msg.info
		m.hostUpdate = &info
		if info.UpdateAvailable {
			msgText := fmt.Sprintf("Host update available: %s -> %s (run /update apply)", info.CurrentVersion, info.LatestVersion)
			if m.threadID != "" {
				m.appendSystemMsg(msgText, false)
			}
			return m, m.showNotice(msgText, false)
		}
		m.setToast(fmt.Sprintf("Host %s is up to date (latest %s)", info.CurrentVersion, info.LatestVersion))
		return m, nil

	case hostUpdateApplyMsg:
		if msg.err != nil {
			return m, m.showNotice("Host update failed: "+msg.err.Error(), true)
		}
		noteText := firstNonEmpty(msg.res.ReloadNote, fmt.Sprintf("Host updated %s -> %s", msg.res.CurrentVersion, msg.res.TargetVersion))
		if m.threadID != "" {
			m.appendSystemMsg(noteText, false)
		}
		m.toast = noteText
		return m, m.showNotice(noteText, false)

	case clipboardPasteMsg:
		if msg.err != nil {
			m.setErrorToast(msg.err.Error())
			return m, nil
		}
		if len(msg.attachments) > 0 {
			m.addAttachments(msg.attachments)
			return m, nil
		}
		if msg.text != "" {
			m.comp.Insert(msg.text)
			m.refreshSlashMatches()
		} else {
			m.setToast("Clipboard is empty")
		}
		return m, nil

	case decisionAckMsg:
		if msg.err != nil {
			errMsg := "Decision response failed: " + msg.err.Error()
			if m.activeOrchRunID != "" {
				return m, m.showNotice(errMsg, true)
			}
			m.appendSystemMsg(errMsg, true)
			return m, nil
		}
		m.removeDecision(msg.decisionID)
		return m, nil

	case hubEventMsg:
		if msg.ev.Seq > m.cursor {
			m.cursor = msg.ev.Seq
		}
		cmd := m.handleHubEvent(msg.ev)
		return m, tea.Batch(listenHubCmd(m.hub), cmd)

	case tea.MouseMsg:
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonWheelUp {
			m.scrollOffset += 3
			if cmd := m.maybeLoadOlderHistory(); cmd != nil {
				return m, cmd
			}
		} else if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonWheelDown {
			m.scrollOffset -= 3
			if m.scrollOffset < 0 {
				m.scrollOffset = 0
			}
		} else if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.overlay == OverlayNone && ((m.threadID != "" && m.detail == DetailTech) || m.activeOrchRunID != "") {
			mainStart := m.lastSideW
			if m.isSidebarRight() {
				mainStart = 0
			}
			if msg.X >= mainStart && msg.X < mainStart+m.lastMainW {
				if key, ok := m.stepHitRows[msg.Y]; ok && key != "" {
					if m.activeOrchRunID != "" {
						m.orchExpandedSteps[key] = !m.orchStepExpanded(key)
					} else {
						m.expandedSteps[key] = !m.expandedSteps[key]
					}
				}
			}
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) applyOpenedThread(msg threadOpenedMsg) tea.Cmd {
	m.clearStreamPacer()
	m.clearThreadLoading()
	m.clearNotice()
	isChild := m.isOrchChildThread(msg.threadID)
	m.activeOrchRunID = ""
	m.orchLoadingRunID = ""
	m.orchReplanMode = false
	m.orchOpenGen++
	clear(m.orchExpandedSteps)
	m.hasOpenedThread = true
	m.orchChainStep = 0
	m.txCache.reset()
	clear(m.expandedSteps)
	clear(m.stepHitRows)
	m.prevTotalLines = 0
	m.userSetModel = false
	m.userSetMode = false
	m.userSetEffort = false
	m.orchChainStep = 0
	m.qIdx = 0
	m.qInput = ""
	m.qAnswers = nil
	if msg.threadID != m.threadID {
		m.attachments = nil
	}
	m.threadID = msg.threadID
	m.agentID = msg.agent
	m.workspace = msg.workspace
	if msg.workspace != "" && (!isChild || m.repoWorkspace == "") {
		m.repoWorkspace = msg.workspace
	}
	m.modelID = msg.model
	m.mode = msg.mode
	m.effort = msg.effort
	m.availableModes = slices.Clone(msg.availableModes)
	m.modeOptions = slices.Clone(msg.modeOptions)
	m.thoughtOptions = slices.Clone(msg.thoughtOptions)
	m.plannerOption = msg.plannerOption
	m.executorOption = msg.executorOption
	m.permissionProfile = msg.permissionProfile
	m.permissionSandbox = msg.permissionSandbox
	m.approvalPolicy = msg.approvalPolicy
	m.approvalsReviewer = msg.approvalsReviewer
	m.permissionProfiles = nil
	m.historyCursor = msg.historyCursor
	m.loadingOlder = false
	m.planMode = strings.EqualFold(msg.mode, "plan")
	settleHistoricalRunningTools(msg.messages, msg.activeTurn != "")
	m.messages = msg.messages
	m.activeTurn = msg.activeTurn
	m.pendingTurn = false
	m.stoppingTurn = false
	m.historySeq = msg.historySeq
	m.models = msg.models
	m.slashCmds = msg.slashCmds
	m.scrollOffset = 0
	m.usage = quotaFromUsageWithoutContext(m.usageCache[msg.agent])
	m.usageLoading = false
	m.usageErr = ""
	m.stashes = nil
	m.confirmAction = nil
	m.lastBlockedThreadID = ""
	m.lastBlockedAgent = ""
	m.lastBlockedWorkspace = ""
	if len(msg.models) > 0 && msg.agent != "" {
		m.modelsCache[msg.agent] = slices.Clone(msg.models)
	}
	if len(msg.slashCmds) > 0 && msg.agent != "" {
		m.slashCache[slashCacheKey(msg.agent, msg.workspace)] = slices.Clone(msg.slashCmds)
	}
	clear(m.streamed)
	clear(m.overlap)
	clear(m.historyUsers)
	clear(m.historyAsst)
	clear(m.historyTools)
	for _, cm := range msg.messages {
		if cm.ID != "" && cm.Role == "user" {
			m.historyUsers[cm.ID] = true
		}
		if cm.ID != "" && cm.Role == "assistant" {
			m.historyAsst[cm.ID] = cm.Text
		}
		for _, tl := range cm.Tools {
			if tl.ID != "" {
				m.historyTools[tl.ID] = true
			}
		}
	}
	if m.activeTurn != "" && len(m.messages) > 0 && m.messages[len(m.messages)-1].Role == "assistant" {
		m.messages[len(m.messages)-1].Streaming = true
		m.messages[len(m.messages)-1].Rev++
	}
	for _, d := range msg.decisions {
		if !m.knownDecs[d.ID] {
			m.knownDecs[d.ID] = true
			m.allDecisions = append(m.allDecisions, d)
		}
	}
	m.syncVisibleDecisions()

	var cmds []tea.Cmd
	if m.activeTurn != "" {
		if !msg.activeTurnStartedAt.IsZero() {
			m.turnStartedAt = msg.activeTurnStartedAt
		} else if m.turnStartedAt.IsZero() {
			m.turnStartedAt = time.Now()
		}
		if c := m.ensureSpinnerCmd(); c != nil {
			cmds = append(cmds, c)
		}
	} else if !m.isBusy() {
		m.turnStartedAt = time.Time{}
		m.spinnerOn = false
	}

	ag := m.findAgent(msg.agent)
	needStatus := m.threadID != "" && (ag.HasCapability("session_status") || ag.HasCapability("context_usage") || m.modelID == "" || m.mode == "")
	needModels := len(m.models) == 0 && msg.agent != ""
	needCommands := m.threadID != "" && ag.HasCapability("slash_commands") && len(m.slashCmds) == 0
	needPerms := m.threadID != "" && ag.HasCapability("permission_profiles")
	if needStatus || needModels || needCommands || needPerms {
		if hcmd := m.hydrateThreadMetaCmd(m.openGen, ag, m.threadID, m.workspace, needStatus, needModels, needCommands); hcmd != nil {
			cmds = append(cmds, hcmd)
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) activeFloatingToast() (string, toastTone) {
	if m.noticeText != "" {
		if m.noticeIsErr {
			return m.noticeText, toastToneError
		}
		return m.noticeText, toastToneSuccess
	}
	if m.toast != "" {
		if m.hasToastTone {
			return m.toast, m.toastToneOverride
		}
		return m.toast, inferToastTone(m.toast)
	}
	if !m.connected && m.connErr != "" {
		return m.connErr, toastToneWarn
	}
	return "", toastToneSuccess
}

func (m *Model) View() string {
	w := m.width
	if w < 40 {
		w = 40
	}
	h := m.height
	if h < 12 {
		h = 12
	}
	pal := m.p()
	accent := pal.activeAccent(m.planMode)
	base := m.renderBaseView(w, h, accent)
	if toastText, tone := m.activeFloatingToast(); toastText != "" {
		minX, maxX := 0, w
		if m.overlay == OverlayNone && m.loadingThread == "" && (m.threadID != "" || m.activeOrchRunID != "") {
			if sideW := m.sidebarWidth(); sideW > 0 && w-sideW >= 24 {
				if m.isSidebarRight() {
					maxX = w - sideW
				} else {
					minX = sideW
				}
			}
		}
		toastBox := renderFloatingToastWithPalette(toastText, tone, max(16, maxX-minX), pal)
		base = overlayTopRightToastBounds(base, toastBox, w, h, minX, maxX)
	}
	return base
}

func (m *Model) renderBaseView(w, h int, accent lipgloss.Color) string {
	pal := m.p()

	if m.overlay != OverlayNone {
		if m.overlay == OverlayUsage {
			return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, renderUsageModalWithPalette(m, w, h, accent, pal))
		}
		modal := renderModalOverlayWithPalette(m.overlayTitle(), m.ovFilter, m.activeOverlayOptions(), m.ovSelected, w, h, accent, pal)
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)
	}

	if m.loadingThread != "" {
		return m.renderLoadingView(w, h, accent)
	}

	if m.activeOrchRunID != "" {
		return m.renderOrchRunView(w, h, accent)
	}

	if m.threadID == "" {
		return m.renderHomeView(w, h, accent)
	}

	// Strict 2-column layout when sidebar is open so prompt slab never overlaps sidebar.
	sideW := m.sidebarWidth()
	mainW := w - sideW
	if mainW < 24 {
		sideW = 0
		mainW = w
	}

	// 1. Borderless compact top HUD + subtle horizon separator (mainW wide).
	titleText := hubclient.SanitizeTerminalText(m.activeSessionTitle())
	agentInfo := m.findAgent(m.agentID)
	agentBadge := hubclient.SanitizeTerminalText(firstNonEmpty(agentInfo.Label, m.agentID, "agent"))
	modelName := modelDisplayName(m.modelID, m.models)
	if modelName != "" {
		agentBadge += " · " + modelName
	}
	connLabel := "◉"
	connFg := pal.Green
	if !m.connected {
		connLabel = "◉ reconnecting"
		connFg = pal.Yellow
	}
	rightHead := ""
	if m.cfg.ShowHeaderMeta {
		detailLabel := strings.ToUpper(string(m.detail))
		planTag := ""
		if m.planMode {
			planTag = lipgloss.NewStyle().Foreground(pal.PlanAccent).Bold(true).Render("PLAN  ")
		}
		rightHead = lipgloss.NewStyle().Foreground(pal.Overlay0).Render(agentBadge+"  ") +
			planTag +
			lipgloss.NewStyle().Foreground(pal.Mauve).Render(detailLabel+"  ")
	}
	rightHead += lipgloss.NewStyle().Foreground(connFg).Render(connLabel)
	availTitle := mainW - lipgloss.Width(rightHead) - 9
	if availTitle < 8 {
		availTitle = 8
	}
	leftHead := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("▲") + " " +
		lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render(ansi.Truncate(titleText, availTitle, "…"))
	spacerW := mainW - lipgloss.Width(leftHead) - lipgloss.Width(rightHead) - 4
	if spacerW < 1 {
		spacerW = 1
	}
	headTop := lipgloss.NewStyle().Width(mainW).Padding(0, 2).MaxHeight(1).Render(
		ansi.Truncate(leftHead+strings.Repeat(" ", spacerW)+rightHead, mainW-4, "…"),
	)
	headRule := lipgloss.NewStyle().Foreground(pal.Surface0).Width(mainW).Padding(0, 2).MaxHeight(1).Render(
		strings.Repeat("─", max(8, mainW-4)),
	)
	header := headTop + "\n" + headRule

	// 2. Bottom block inside mainW: optional popups, Horizon composer slab, calm telemetry footer.
	cardW := mainW - 4
	if cardW < 20 {
		cardW = mainW - 2
	}
	if cardW < 16 {
		cardW = 16
	}
	leftMargin := ""
	if mainW-cardW >= 4 {
		leftMargin = "  "
	} else if mainW-cardW >= 2 {
		leftMargin = " "
	}
	indentBlock := func(block string) string {
		if leftMargin == "" || block == "" {
			return block
		}
		lines := strings.Split(block, "\n")
		for i := range lines {
			lines[i] = leftMargin + lines[i]
		}
		return strings.Join(lines, "\n")
	}

	var bottomParts []string
	if len(m.decisions) > 0 {
		bottomParts = append(bottomParts, indentBlock(renderDecisionBannerWithPalette(&m.decisions[0], m.qIdx, m.qInput, cardW, accent, pal)))
	} else if q, _, _, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
		var opts []PickerOption
		for _, f := range m.atFiles {
			opts = append(opts, PickerOption{Title: "@" + f.RelativePath})
		}
		bottomParts = append(bottomParts, indentBlock(renderInlinePopupWithPalette("Files", opts, m.atSelected, cardW, accent, pal)))
	} else if _, _, _, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
		var opts []PickerOption
		for _, s := range m.slashMatches {
			opts = append(opts, PickerOption{Title: "/" + s.Name, Subtitle: s.Description})
		}
		bottomParts = append(bottomParts, indentBlock(renderInlinePopupWithPalette("Commands", opts, m.slashSel, cardW, accent, pal)))
	}

	placeholder := "Ask anything · @ file · / command"
	if m.stoppingTurn {
		placeholder = "Stopping turn… wait a moment to send next prompt"
	} else if m.activeTurn != "" {
		placeholder = "Turn running · type to steer or Esc to stop"
	}
	compView := m.comp.View(cardW, m.focus == FocusComposer, m.planMode, placeholder, m.attachments, m.buildComposerMeta(false))
	bottomParts = append(bottomParts, indentBlock(compView))

	wsFooter := ""
	if m.cfg.ShowWorkspacePath {
		wsFooter = shortenHome(m.workspace)
		if br := m.activeBranch(); br != "" {
			wsFooter += ":" + br
		}
	}
	modeTag := m.renderQuietModeTag()
	footInnerW := max(12, mainW-4)
	kb := m.activeKeybinds()
	var footerText string
	if m.isBusy() {
		var statusParts []string
		if modeTag != "" {
			statusParts = append(statusParts, modeTag)
		}
		switch {
		case m.stoppingTurn:
			statusParts = append(statusParts, lipgloss.NewStyle().Foreground(pal.Yellow).Bold(true).Render("Stopping turn…"))
		case m.pendingTurn && m.activeTurn == "":
			statusParts = append(statusParts,
				lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("Sending prompt…"),
				lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("esc")+
					lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" interrupt"),
			)
		default:
			working := lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("Working")
			if !m.turnStartedAt.IsZero() {
				working += lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · " + formatElapsedShort(time.Since(m.turnStartedAt)))
			}
			statusParts = append(statusParts,
				working,
				lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("esc")+
					lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" interrupt"),
			)
		}
		pulseLeft := strings.Join(statusParts, "  ")
		availRight := footInnerW - lipgloss.Width(pulseLeft) - 2
		if wsFooter != "" && availRight >= 12 {
			hintRight := wsFooter
			footRightSpan := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(hintRight, availRight, "…"))
			gap := max(1, footInnerW-lipgloss.Width(pulseLeft)-lipgloss.Width(footRightSpan))
			footerText = pulseLeft + strings.Repeat(" ", gap) + footRightSpan
		} else {
			footerText = ansi.Truncate(pulseLeft, footInnerW, "…")
		}
	} else {
		hintRight := ""
		if m.cfg.ShowFooterHints {
			hintRight = keyDisplayLabel(kb.Palette) + " palette · " + keyDisplayLabel(kb.ToggleSidebar) + " sidebar · " + keyDisplayLabel(kb.ToggleDetail) + " vibe/tech"
		}
		footLeftSpan := modeTag
		if wsFooter != "" {
			footLeftText := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(wsFooter, max(8, footInnerW/2-lipgloss.Width(modeTag)-3), "…"))
			if modeTag != "" {
				footLeftSpan = modeTag + lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · ") + footLeftText
			} else {
				footLeftSpan = footLeftText
			}
		}
		availRight := footInnerW - lipgloss.Width(footLeftSpan) - 2
		if hintRight != "" && availRight >= 12 {
			footRightSpan := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(hintRight, availRight, "…"))
			gap := footInnerW - lipgloss.Width(footLeftSpan) - lipgloss.Width(footRightSpan)
			if gap < 1 {
				gap = 1
			}
			footerText = footLeftSpan + strings.Repeat(" ", gap) + footRightSpan
		} else {
			footerText = ansi.Truncate(footLeftSpan, footInnerW, "…")
		}
	}
	footer := lipgloss.NewStyle().Width(mainW).Padding(0, 2).Render(footerText)

	bottomBlock := strings.Join(append(bottomParts, footer, ""), "\n")
	bottomH := lipgloss.Height(bottomBlock)

	bodyH := h - lipgloss.Height(header) - bottomH
	if bodyH < 3 {
		bodyH = 3
	}

	innerTranscriptW := mainW - 4
	if innerTranscriptW < 12 {
		innerTranscriptW = 12
	}
	transcript := m.renderTranscript(innerTranscriptW, bodyH, accent)
	clear(m.stepHitRows)
	m.lastSideW = sideW
	m.lastMainW = mainW
	headerH := lipgloss.Height(header)
	for visIdx, k := range m.txCache.visStepKeys {
		if k != "" {
			m.stepHitRows[headerH+visIdx] = k
		}
	}
	mainPane := lipgloss.NewStyle().Width(mainW).Height(bodyH).MaxHeight(bodyH).Padding(0, 2).Render(transcript)
	mainCol := lipgloss.JoinVertical(lipgloss.Left, header, mainPane, bottomBlock)

	if sideW > 0 {
		sideH := lipgloss.Height(mainCol)
		if sideH < h {
			sideH = h
		}
		sidebar := renderSidebar(m, sideW, sideH)
		if m.isSidebarRight() {
			return lipgloss.JoinHorizontal(lipgloss.Top, mainCol, sidebar)
		}
		return lipgloss.JoinHorizontal(lipgloss.Top, sidebar, mainCol)
	}
	return mainCol
}

func renderBoneBar(width int, boneBg lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	return lipgloss.NewStyle().Background(boneBg).Render(strings.Repeat(" ", width))
}

func renderBoneLine(width int, bg lipgloss.Color) string {
	return renderBoneLineWithPalette(width, bg, defaultTUIPalette())
}

func renderBoneLineWithPalette(width int, bg lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	if width <= 0 {
		return ""
	}
	st := lipgloss.NewStyle().Foreground(pal.Surface1)
	if bg != "" {
		st = st.Background(bg)
	}
	return st.Render(strings.Repeat("━", width))
}

func (m *Model) isHomeBootstrapping() bool {
	return !m.bootstrapLoaded && len(m.sessions) == 0 && len(m.agents) == 0
}

func (m *Model) renderHomeAgentDock(cardW int, accent lipgloss.Color) string {
	pal := m.p()
	if len(m.agents) == 0 && !m.bootstrapLoaded {
		widths := []int{10, 12, 11}
		pills := make([]string, 0, len(widths))
		for _, pw := range widths {
			pills = append(pills, renderBoneBar(pw, pal.Surface0))
		}
		row := ansi.Truncate(strings.Join(pills, "  "), cardW, "…")
		return lipgloss.NewStyle().Width(cardW).Align(lipgloss.Center).Render(row)
	}
	pillInk := pal.contrastInk(accent, m.planMode)
	var pills []string
	if len(m.agents) == 0 {
		lbl := hubclient.SanitizeTerminalText(firstNonEmpty(m.agentID, "Select agent"))
		pills = append(pills, lipgloss.NewStyle().Foreground(pillInk).Background(accent).Bold(true).Render(" ● "+lbl+" "))
	} else {
		for _, ag := range m.agents {
			lbl := hubclient.SanitizeTerminalText(firstNonEmpty(ag.Label, ag.ID))
			switch {
			case ag.ID == m.agentID:
				pills = append(pills, lipgloss.NewStyle().Foreground(pillInk).Background(accent).Bold(true).Render(" ● "+lbl+" "))
			case ag.Ready:
				pills = append(pills, lipgloss.NewStyle().Foreground(pal.Subtext).Render(" ○ "+lbl+" "))
			default:
				pills = append(pills, lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · "+lbl+" "))
			}
		}
	}
	row := strings.Join(pills, " ")
	row = ansi.Truncate(row, cardW, "…")
	return lipgloss.NewStyle().Width(cardW).Align(lipgloss.Center).Render(row)
}

func (m *Model) renderHomeView(w, h int, accent lipgloss.Color) string {
	pal := m.p()
	cardW := w - 8
	if cardW > 100 {
		cardW = 100
	}
	if cardW < 36 {
		cardW = w - 2
	}
	if cardW < 24 {
		cardW = 24
	}

	headerParts := []string{
		lipgloss.NewStyle().Width(cardW).Align(lipgloss.Center).Render(modexWordmarkWithPalette(accent, pal)),
		"",
		m.renderHomeAgentDock(cardW, accent),
		"",
	}
	headerLines := strings.Split(strings.Join(headerParts, "\n"), "\n")

	placeholder := "Ask anything · @ file · / command"
	if m.pendingTurn {
		placeholder = "Starting session…"
	}
	compCard := m.comp.View(cardW, m.focus == FocusComposer, m.planMode, placeholder, m.attachments, m.buildComposerMeta(true))

	kb := m.activeKeybinds()
	paletteKey := keyDisplayLabel(kb.Palette)
	wsShort := ""
	if m.cfg.ShowWorkspacePath {
		wsShort = shortenHome(m.workspace)
		if br := m.activeBranch(); br != "" {
			wsShort += ":" + br
		}
	}
	homeModeTag := m.renderQuietModeTag()
	visSessions := m.visibleSessions()
	rightInfo := ""
	if m.cfg.ShowFooterHints {
		rightInfo = paletteKey + " commands"
		if len(visSessions) > 0 {
			rightInfo = fmt.Sprintf("%s commands · /sessions (%d)", paletteKey, len(visSessions))
		}
	} else if len(visSessions) > 0 {
		rightInfo = fmt.Sprintf("/sessions (%d)", len(visSessions))
	}
	leftInfoSpan := homeModeTag
	if wsShort != "" {
		wsSpan := lipgloss.NewStyle().Foreground(pal.Subtext).Render(ansi.Truncate(wsShort, max(8, cardW/2-lipgloss.Width(homeModeTag)-3), "…"))
		if homeModeTag != "" {
			leftInfoSpan = homeModeTag + lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · ") + wsSpan
		} else {
			leftInfoSpan = wsSpan
		}
	}
	rightInfoSpan := ""
	if rightInfo != "" {
		rightInfoSpan = lipgloss.NewStyle().Foreground(pal.Overlay0).Render(rightInfo)
	}
	var infoRow string
	if rightInfoSpan == "" {
		infoRow = ansi.Truncate(leftInfoSpan, cardW, "…")
	} else if leftInfoSpan == "" {
		infoRow = rightInfoSpan
	} else if infoGap := cardW - lipgloss.Width(leftInfoSpan) - lipgloss.Width(rightInfoSpan); infoGap >= 2 {
		infoRow = leftInfoSpan + strings.Repeat(" ", infoGap) + rightInfoSpan
	} else if wsShort != "" {
		infoRow = ansi.Truncate(wsShort+" · "+rightInfo, cardW, "…")
	} else {
		infoRow = ansi.Truncate(rightInfo, cardW, "…")
	}

	restParts := []string{compCard, "", lipgloss.NewStyle().Width(cardW).Render(infoRow)}
	if m.cfg.ShowHomeRecent && h >= 22 {
		restParts = append(restParts, "", lipgloss.NewStyle().Foreground(pal.Overlay0).Bold(true).Width(cardW).Render("RECENT"))
		const recentRows = 3
		switch {
		case m.isHomeBootstrapping():
			titlePcts := []int{42, 32, 36}
			metaPcts := []int{16, 14, 18}
			bullet := lipgloss.NewStyle().Foreground(pal.Surface1).Render("  · ")
			for i := 0; i < recentRows; i++ {
				metaW := min(16, max(5, cardW*metaPcts[i]/100))
				titleW := min(40, max(8, cardW*titlePcts[i]/100))
				if 4+titleW+metaW+2 > cardW {
					titleW = max(4, cardW-metaW-6)
				}
				left := bullet + renderBoneLineWithPalette(titleW, "", pal)
				right := renderBoneLineWithPalette(metaW, "", pal)
				gap := max(1, cardW-lipgloss.Width(left)-lipgloss.Width(right))
				restParts = append(restParts, lipgloss.NewStyle().Width(cardW).Render(left+strings.Repeat(" ", gap)+right))
			}
		case len(visSessions) == 0:
			restParts = append(restParts,
				lipgloss.NewStyle().Foreground(pal.Overlay0).Width(cardW).Render(ansi.Truncate("  · No conversations in this workspace yet", cardW, "…")),
				"",
				"",
			)
		default:
			now := time.Now()
			limit := min(recentRows, len(visSessions))
			for i := 0; i < limit; i++ {
				s := visSessions[i]
				rel := formatRelativeTime(s.UpdatedAt, now)
				rightMeta := firstNonEmpty(ansi.Truncate(strings.TrimSpace(strings.ReplaceAll(hubclient.SanitizeTerminalText(s.Agent), "\n", " ")), max(4, cardW/3), "…"), "agent")
				if rel != "" {
					rightMeta = ansi.Truncate(rightMeta+" · "+rel, max(6, cardW/3+4), "…")
				}
				rightStyled := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(rightMeta)
				cleanTitle := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(hubclient.SanitizeTerminalText(s.Title), "\n", " "), "\t", " "))
				availTitle := cardW - lipgloss.Width(rightStyled) - 5
				if availTitle < 4 {
					rightStyled = ""
					availTitle = max(4, cardW-4)
				}
				titleLeft := lipgloss.NewStyle().Foreground(pal.Subtext).Render("  · " + ansi.Truncate(cleanTitle, availTitle, "…"))
				gap := max(1, cardW-lipgloss.Width(titleLeft)-lipgloss.Width(rightStyled))
				restParts = append(restParts, lipgloss.NewStyle().Width(cardW).Render(titleLeft+strings.Repeat(" ", gap)+rightStyled))
			}
			for i := limit; i < recentRows; i++ {
				restParts = append(restParts, "")
			}
		}
	}
	restLines := strings.Split(strings.Join(restParts, "\n"), "\n")

	bodyH := h - 2
	if bodyH < 8 {
		bodyH = 8
	}
	baseLines := make([]string, 0, len(headerLines)+len(restLines))
	baseLines = append(baseLines, headerLines...)
	baseLines = append(baseLines, restLines...)

	leftPad := max(0, (w-cardW)/2)
	topPad := max(0, (bodyH-len(baseLines))/2)
	canvas := make([]string, bodyH)
	blankFull := strings.Repeat(" ", w)
	for i := range canvas {
		canvas[i] = blankFull
	}
	placeLine := func(y int, s string) {
		if y < 0 || y >= bodyH || s == "" {
			return
		}
		lw := lipgloss.Width(s)
		rightPad := max(0, w-leftPad-lw)
		canvas[y] = strings.Repeat(" ", leftPad) + s + strings.Repeat(" ", rightPad)
	}
	for i, bl := range baseLines {
		placeLine(topPad+i, bl)
	}

	// Inline popups (@Files, /Commands) overlay the Logo/Dock right above the composer
	// so the composer and RECENT stay pinned at fixed rows without shifting the layout.
	// Budget popup rows strictly inside compY so selected items never clip.
	compY := topPad + len(headerLines)
	availForPopup := compY
	var popupLines []string
	if availForPopup >= 2 {
		withRule := availForPopup >= 3
		overhead := 1
		if withRule {
			overhead = 2
		}
		maxPopupItems := min(6, max(1, availForPopup-overhead))
		if q, _, _, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
			var opts []PickerOption
			for _, f := range m.atFiles {
				opts = append(opts, PickerOption{Title: "@" + f.RelativePath})
			}
			if p := renderInlinePopupSizedWithPalette("Files", opts, m.atSelected, cardW, maxPopupItems, withRule, accent, pal); p != "" {
				popupLines = strings.Split(p, "\n")
			}
		} else if _, _, _, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
			var opts []PickerOption
			for _, s := range m.slashMatches {
				opts = append(opts, PickerOption{Title: "/" + s.Name, Subtitle: s.Description})
			}
			if p := renderInlinePopupSizedWithPalette("Commands", opts, m.slashSel, cardW, maxPopupItems, withRule, accent, pal); p != "" {
				popupLines = strings.Split(p, "\n")
			}
		}
	}
	if len(popupLines) > 0 && compY > 0 {
		ovLines := popupLines
		if len(ovLines) > compY {
			ovLines = ovLines[len(ovLines)-compY:]
		}
		startY := compY - len(ovLines)
		for i, ol := range ovLines {
			placeLine(startY+i, ol)
		}
	}
	centerBody := strings.Join(canvas, "\n")

	connDot := lipgloss.NewStyle().Foreground(pal.Green).Render("◉ synced")
	if !m.connected {
		connDot = lipgloss.NewStyle().Foreground(pal.Yellow).Render("◉ reconnecting")
	} else if m.pendingTurn {
		connDot = lipgloss.NewStyle().Foreground(accent).Render("● starting session…")
	}
	footRight := ""
	if m.cfg.ShowFooterHints {
		footRight = keyDisplayLabel(kb.PasteClipboard) + " paste img · " + keyDisplayLabel(kb.ToggleDetail) + " vibe/tech · " + keyDisplayLabel(kb.ToggleSidebar) + " sidebar"
	}
	footInner := w - 4
	if footInner < 12 {
		footInner = 12
	}
	footerContent := connDot
	if footRight != "" {
		footRightStyled := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(footRight, footInner-lipgloss.Width(connDot)-2, "…"))
		fGap := footInner - lipgloss.Width(connDot) - lipgloss.Width(footRightStyled)
		if fGap < 1 {
			fGap = 1
		}
		footerContent = connDot + strings.Repeat(" ", fGap) + footRightStyled
	}
	footer := lipgloss.NewStyle().Width(w).Padding(0, 2).Render(footerContent)

	return lipgloss.JoinVertical(lipgloss.Left, centerBody, footer, "")
}

func (m *Model) overlayTitle() string {
	switch m.overlay {
	case OverlayPalette:
		return "Command Palette"
	case OverlayAgentPicker:
		return "New Chat — Choose Agent Runtime"
	case OverlaySessionPicker:
		return "Switch Conversation · " + shortenHome(m.workspace)
	case OverlayModelPicker:
		return "Select Model"
	case OverlayModePicker:
		return "Select Mode"
	case OverlayEffortPicker:
		if len(m.thoughtOptions) > 0 {
			return "Select Thinking Level"
		}
		return "Select Reasoning Effort"
	case OverlayPlannerPicker:
		if m.orchChainStep == 2 {
			return "Orchestrator Planner (1/2 · Esc keep)"
		}
		return "Orchestrator Planner"
	case OverlayExecutorPicker:
		return "Orchestrator Executor (Esc keep)"
	case OverlayPermissionsPicker:
		if m.threadID == "" {
			return "Start Permissions"
		}
		return "Session Permissions"
	case OverlayAccountsPicker:
		return "Host Accounts & Sign-in"
	case OverlayStashPicker:
		return "Git Stashes"
	case OverlayOrchOverview:
		return "Orchestrator Roles & Runs"
	case OverlayConfirmAction:
		if m.confirmAction != nil {
			return firstNonEmpty(m.confirmAction.Title, "Confirm Action")
		}
		return "Confirm Action"
	case OverlayUsage:
		return "Usage & Quota Limits"
	case OverlayTheme:
		pal := m.p()
		return "UI Theme · " + pal.ThemeName + " (" + m.sharedCfg.ThemeMode + ")"
	case OverlayAccent:
		return "Global Accent · " + firstNonEmpty(m.sharedCfg.Accent, "theme")
	case OverlayKeys:
		if m.keyCaptureAction != "" {
			if a, ok := keyActionByID(m.keyCaptureAction); ok {
				return "Press new key for " + a.Title + " · Esc cancel · Backspace reset"
			}
		}
		return "TUI Keybindings · Enter rebind · Backspace reset"
	case OverlaySettings:
		if strings.TrimSpace(m.opts.ConfigPath) != "" {
			return "TUI Settings · " + shortenHome(m.opts.ConfigPath)
		}
		return "TUI Settings"
	default:
		return ""
	}
}

func (m *Model) renderLoadingView(w, h int, accent lipgloss.Color) string {
	pal := m.p()
	cardW := min(64, max(28, w-8))
	frame := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	title := hubclient.SanitizeTerminalText(strings.TrimSpace(m.loadingTitle))
	if title == "" {
		title = "conversation"
	}
	headline := lipgloss.NewStyle().Foreground(accent).Bold(true).Render(frame+" ") +
		lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render(ansi.Truncate("Opening "+title+"…", cardW-4, "…"))

	ag := m.findAgent(m.loadingAgent)
	subParts := []string{}
	if lbl := hubclient.SanitizeTerminalText(firstNonEmpty(ag.Label, m.loadingAgent)); lbl != "" {
		subParts = append(subParts, lbl)
	}
	if !m.loadingStartedAt.IsZero() {
		subParts = append(subParts, formatElapsedShort(time.Since(m.loadingStartedAt)))
	}
	subParts = append(subParts, "loading conversation history")
	subline := lipgloss.NewStyle().Foreground(pal.Subtext).Render(ansi.Truncate(strings.Join(subParts, " · "), cardW, "…"))
	paletteKey := keyDisplayLabel(m.activeKeybinds().Palette)
	hintLine := lipgloss.NewStyle().Foreground(pal.Overlay0).Render("esc cancel · " + paletteKey + " palette")

	stack := strings.Join([]string{headline, "", subline, hintLine}, "\n")
	bodyH := max(8, h-1)
	centerBody := lipgloss.Place(w, bodyH, lipgloss.Center, lipgloss.Center, stack)

	connDot := lipgloss.NewStyle().Foreground(pal.Green).Render("● synced")
	if !m.connected {
		connDot = lipgloss.NewStyle().Foreground(pal.Yellow).Render("● reconnecting")
	}
	footInner := max(12, w-4)
	wsRight := ""
	if m.cfg.ShowWorkspacePath {
		wsRight = ansi.Truncate(shortenHome(m.workspace), max(8, footInner-lipgloss.Width(connDot)-2), "…")
	}
	footerLine := connDot
	if wsRight != "" {
		wsStyled := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(wsRight)
		fGap := max(1, footInner-lipgloss.Width(connDot)-lipgloss.Width(wsStyled))
		footerLine = connDot + strings.Repeat(" ", fGap) + wsStyled
	}
	footer := lipgloss.NewStyle().Width(w).Padding(0, 2).Render(footerLine)
	return lipgloss.JoinVertical(lipgloss.Left, centerBody, footer)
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

func stepToggleKey(cm ChatMessage, msgIdx int) string {
	if len(cm.Tools) > 0 && cm.Tools[0].ID != "" {
		return cm.Tools[0].ID
	}
	if cm.ID != "" {
		return cm.ID
	}
	return fmt.Sprintf("msg-%d", msgIdx)
}

func (m *Model) toggleLatestStepExpanded(forceExpand bool) {
	if !forceExpand {
		hasExpanded := false
		for i, cm := range m.messages {
			if len(cm.Tools) > 0 && m.expandedSteps[stepToggleKey(cm, i)] {
				hasExpanded = true
				break
			}
		}
		if hasExpanded {
			clear(m.expandedSteps)
			return
		}
	}
	for i := len(m.messages) - 1; i >= 0; i-- {
		if len(m.messages[i].Tools) > 0 {
			m.expandedSteps[stepToggleKey(m.messages[i], i)] = true
			return
		}
	}
}

func settleHistoricalRunningTools(msgs []ChatMessage, hasActiveTurn bool) {
	lastIdx := len(msgs) - 1
	for i := range msgs {
		if hasActiveTurn && i == lastIdx && msgs[i].Role == "assistant" {
			continue
		}
		changed := false
		for j := range msgs[i].Tools {
			if msgs[i].Tools[j].Status == "running" {
				msgs[i].Tools[j].Status = "completed"
				changed = true
			}
		}
		if changed {
			msgs[i].Rev++
		}
	}
}

type toolRenderKey struct {
	kind      string
	title     string
	status    string
	hasExit   bool
	exitCode  int
	detailLen int
	duration  time.Duration
}

type cachedMsgRender struct {
	role          string
	text          string
	rev           uint64
	attCount      int
	streaming     bool
	streamLive    bool
	detail        DetailLevel
	stepsExpanded bool
	hasStepHeader bool
	stepHeaderIdx int
	tools         []toolRenderKey
	mdText         string
	mdLines        []string
	mdStablePrefix string
	mdStableLines  []string
	lines          []string
	rendered       bool
}

type transcriptCache struct {
	width           int
	planMode        bool
	themeRev        uint64
	compact         bool
	transparent     bool
	entries         []cachedMsgRender
	allLines        []string
	allLineStepKeys []string
	visStepKeys     []string
	renderCount     int
	mdRenderCount   int
}

func (c *transcriptCache) reset() {
	clear(c.entries)
	c.entries = c.entries[:0]
	c.allLines = c.allLines[:0]
	c.allLineStepKeys = c.allLineStepKeys[:0]
	c.visStepKeys = nil
}

func buildToolKeys(tools []ToolEvent) []toolRenderKey {
	if len(tools) == 0 {
		return nil
	}
	keys := make([]toolRenderKey, len(tools))
	for i, tl := range tools {
		k := toolRenderKey{
			kind:      tl.Kind,
			title:     tl.Title,
			status:    tl.Status,
			detailLen: len(tl.Detail),
			duration:  tl.Duration,
		}
		if tl.ExitCode != nil {
			k.hasExit = true
			k.exitCode = *tl.ExitCode
		}
		keys[i] = k
	}
	return keys
}

func (e *cachedMsgRender) matches(cm ChatMessage, detail DetailLevel, stepsExpanded, streamLive bool) bool {
	if e.role != cm.Role || e.text != cm.Text || e.rev != cm.Rev || e.attCount != len(cm.Attachments) || e.streaming != cm.Streaming || e.streamLive != streamLive {
		return false
	}
	if len(e.tools) != len(cm.Tools) {
		return false
	}
	if len(cm.Tools) > 0 && (e.detail != detail || (detail == DetailTech && e.stepsExpanded != stepsExpanded)) {
		return false
	}
	for i, tl := range cm.Tools {
		k := e.tools[i]
		if k.kind != tl.Kind || k.title != tl.Title || k.status != tl.Status || k.detailLen != len(tl.Detail) || k.duration != tl.Duration {
			return false
		}
		if (tl.ExitCode != nil) != k.hasExit || (tl.ExitCode != nil && *tl.ExitCode != k.exitCode) {
			return false
		}
	}
	return true
}

func (m *Model) renderTranscript(width, height int, accent lipgloss.Color) string {
	pal := m.p()
	if width < 12 {
		width = 12
	}
	if len(m.messages) == 0 && !m.isBusy() {
		m.txCache.visStepKeys = nil
		kb := m.activeKeybinds()
		welcome := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Ready to collaborate") + "\n\n" +
			lipgloss.NewStyle().Foreground(pal.Subtext).Render(fmt.Sprintf(
				"Type a prompt below to start this thread.\nUse %s for commands, %s for Plan mode, %s to paste images.",
				keyDisplayLabel(kb.Palette), keyDisplayLabel(kb.SwitchMode), keyDisplayLabel(kb.PasteClipboard),
			))
		return lipgloss.Place(width, height, lipgloss.Left, lipgloss.Center, ansi.Wordwrap(welcome, width, ""))
	}

	c := &m.txCache
	widthChanged := c.width != width
	planChanged := c.planMode != m.planMode
	styleChanged := c.themeRev != m.themeRev || c.compact != m.cfg.CompactMessages || c.transparent != m.cfg.TransparentPrompt
	if widthChanged || styleChanged {
		c.width = width
		c.planMode = m.planMode
		c.themeRev = m.themeRev
		c.compact = m.cfg.CompactMessages
		c.transparent = m.cfg.TransparentPrompt
		clear(c.entries)
		c.entries = c.entries[:0]
	} else if planChanged {
		c.planMode = m.planMode
		for i := range c.entries {
			c.entries[i].rendered = false
			c.entries[i].lines = nil
		}
	}

	dirty := widthChanged || planChanged || styleChanged || len(c.entries) != len(m.messages)
	if len(c.entries) < len(m.messages) {
		c.entries = slices.Grow(c.entries, len(m.messages)-len(c.entries))[:len(m.messages)]
	} else if len(c.entries) > len(m.messages) {
		clear(c.entries[len(m.messages):])
		c.entries = c.entries[:len(m.messages)]
	}

	activeTurnOn := m.activeTurn != ""
	for i, cm := range m.messages {
		streamLive := cm.Streaming && activeTurnOn
		stepsExpanded := len(cm.Tools) > 0 && m.detail == DetailTech && m.expandedSteps[stepToggleKey(cm, i)]
		if c.entries[i].rendered && c.entries[i].matches(cm, m.detail, stepsExpanded, streamLive) {
			continue
		}
		var reuseMD []string
		var reuseMDRendered bool
		var nextStablePrefix string
		var nextStableLines []string
		if cm.Role == "assistant" && strings.TrimSpace(cm.Text) != "" {
			reuseMD, reuseMDRendered, nextStablePrefix, nextStableLines = renderAssistantMarkdownCachedWithPalette(cm, &c.entries[i], widthChanged, width, accent, pal)
		}
		lines, mdLines, mdRendered, hasStepHeader, stepHeaderIdx := renderMessageLinesWithPalette(cm, width, accent, m.detail, stepsExpanded, streamLive, reuseMD, pal, m.cfg.CompactMessages, m.cfg.TransparentPrompt)
		if mdRendered || reuseMDRendered {
			c.mdRenderCount++
		}
		c.entries[i] = cachedMsgRender{
			role:           cm.Role,
			text:           cm.Text,
			rev:            cm.Rev,
			attCount:       len(cm.Attachments),
			streaming:      cm.Streaming,
			streamLive:     streamLive,
			detail:         m.detail,
			stepsExpanded:  stepsExpanded,
			hasStepHeader:  hasStepHeader,
			stepHeaderIdx:  stepHeaderIdx,
			tools:          buildToolKeys(cm.Tools),
			mdText:         cm.Text,
			mdLines:        mdLines,
			mdStablePrefix: nextStablePrefix,
			mdStableLines:  nextStableLines,
			lines:          lines,
			rendered:       true,
		}
		c.renderCount++
		dirty = true
	}

	if dirty {
		c.allLines = c.allLines[:0]
		c.allLineStepKeys = c.allLineStepKeys[:0]
		for i, entry := range c.entries {
			if len(entry.lines) == 0 {
				continue
			}
			if len(c.allLines) > 0 && c.allLines[len(c.allLines)-1] != "" {
				c.allLines = append(c.allLines, "")
				c.allLineStepKeys = append(c.allLineStepKeys, "")
			}
			stepKey := ""
			if entry.hasStepHeader && i < len(m.messages) {
				stepKey = stepToggleKey(m.messages[i], i)
			}
			for lineIdx, ln := range entry.lines {
				c.allLines = append(c.allLines, ln)
				if stepKey != "" && lineIdx == entry.stepHeaderIdx {
					c.allLineStepKeys = append(c.allLineStepKeys, stepKey)
				} else {
					c.allLineStepKeys = append(c.allLineStepKeys, "")
				}
			}
		}
		if len(c.allLines) > 0 {
			c.allLines = append(c.allLines, "")
			c.allLineStepKeys = append(c.allLineStepKeys, "")
		}
	}

	if m.prevTotalLines > 0 && len(c.allLines) > 0 {
		m.scrollOffset = int(math.Round(float64(m.scrollOffset) * float64(len(c.allLines)) / float64(m.prevTotalLines)))
		m.prevTotalLines = 0
	} else {
		m.prevTotalLines = 0
	}

	displayLines := c.allLines
	displayStepKeys := c.allLineStepKeys
	if m.loadingOlder || m.historyCursor != "" {
		bannerText := "↑ Scroll up or /older to load earlier messages"
		if m.loadingOlder {
			bannerText = spinnerFrames[m.spinnerIdx%len(spinnerFrames)] + " Loading earlier messages…"
		}
		bannerRow := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(bannerText, width, "…"))
		withBanner := make([]string, 0, len(displayLines)+2)
		withBanner = append(withBanner, bannerRow, "")
		withBanner = append(withBanner, displayLines...)
		displayLines = withBanner
		withBannerKeys := make([]string, 0, len(displayStepKeys)+2)
		withBannerKeys = append(withBannerKeys, "", "")
		withBannerKeys = append(withBannerKeys, displayStepKeys...)
		displayStepKeys = withBannerKeys
	}
	hasStreamingAsst := len(m.messages) > 0 && m.messages[len(m.messages)-1].Role == "assistant" && m.messages[len(m.messages)-1].Streaming
	if (m.activeTurn != "" || m.pendingTurn) && !hasStreamingAsst {
		label := "Thinking…"
		if m.pendingTurn && m.activeTurn == "" {
			label = "Sending prompt…"
		}
		liveRow := lipgloss.NewStyle().Foreground(accent).Render("●") + " " +
			lipgloss.NewStyle().Foreground(pal.Subtext).Render(label)
		withLive := make([]string, 0, len(displayLines)+3)
		withLive = append(withLive, displayLines...)
		if len(withLive) > 0 && withLive[len(withLive)-1] != "" {
			withLive = append(withLive, "")
		}
		withLive = append(withLive, liveRow, "")
		displayLines = withLive
	}

	visible, clamped := clampLines(displayLines, m.scrollOffset, height)
	m.scrollOffset = clamped
	if len(displayStepKeys) < len(displayLines) {
		paddedKeys := make([]string, len(displayLines))
		copy(paddedKeys, displayStepKeys)
		displayStepKeys = paddedKeys
	}
	c.visStepKeys, _ = clampLines(displayStepKeys, clamped, height)
	padded := make([]string, 0, height)
	for _, l := range visible {
		padded = append(padded, ansi.Truncate(l, width, ""))
	}
	for len(padded) < height {
		padded = append(padded, "")
	}
	return strings.Join(padded[:height], "\n")
}

func formatToolBreakdown(tools []ToolEvent) string {
	var thoughts, reads, searches, cmds, edits, other int
	for _, tl := range tools {
		switch tl.Kind {
		case "thought":
			thoughts++
		case "read":
			reads++
		case "search":
			searches++
		case "command":
			cmds++
		case "file":
			edits++
		default:
			other++
		}
	}
	var parts []string
	addPart := func(n int, singular, plural string) {
		if n == 0 {
			return
		}
		if n == 1 {
			parts = append(parts, "1 "+singular)
		} else {
			parts = append(parts, fmt.Sprintf("%d %s", n, plural))
		}
	}
	addPart(thoughts, "thought", "thoughts")
	addPart(reads, "read", "reads")
	addPart(searches, "search", "searches")
	addPart(cmds, "command", "commands")
	addPart(edits, "edit", "edits")
	addPart(other, "tool", "tools")
	return strings.Join(parts, ", ")
}

func formatToolDuration(d time.Duration) string {
	if d < 100*time.Millisecond {
		return ""
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return formatElapsedShort(d)
}

func renderAssistantMarkdownCached(cm ChatMessage, prev *cachedMsgRender, widthChanged bool, width int, accent lipgloss.Color) (mdLines []string, mdRendered bool, stablePrefix string, stableLines []string) {
	return renderAssistantMarkdownCachedWithPalette(cm, prev, widthChanged, width, accent, defaultTUIPalette())
}

func renderAssistantMarkdownCachedWithPalette(cm ChatMessage, prev *cachedMsgRender, widthChanged bool, width int, accent lipgloss.Color, pal tuiPalette) (mdLines []string, mdRendered bool, stablePrefix string, stableLines []string) {
	pal = pal.resolved()
	if !widthChanged && prev != nil && prev.mdLines != nil && prev.mdText == cm.Text {
		if cm.Streaming {
			return prev.mdLines, false, prev.mdStablePrefix, prev.mdStableLines
		}
		return prev.mdLines, false, "", nil
	}
	if cm.Streaming {
		sp, tail := splitTerminalMarkdown(cm.Text)
		if sp != "" && tail != "" {
			var baseLines []string
			if !widthChanged && prev != nil && prev.mdStableLines != nil && prev.mdStablePrefix == sp {
				baseLines = prev.mdStableLines
			} else {
				baseStr := renderMarkdownWithPalette(sp, width, accent, pal)
				if baseStr != "" {
					baseLines = strings.Split(baseStr, "\n")
				}
			}
			tailStr := renderMarkdownWithPalette(tail, width, accent, pal)
			combined := make([]string, 0, len(baseLines)+16)
			combined = append(combined, baseLines...)
			if tailStr != "" {
				gap := cm.Text[len(sp) : len(cm.Text)-len(tail)]
				if strings.Count(gap, "\n") >= 2 && len(combined) > 0 && combined[len(combined)-1] != "" {
					combined = append(combined, "")
				}
				combined = append(combined, strings.Split(tailStr, "\n")...)
			}
			return combined, true, sp, baseLines
		}
	}
	rendered := renderMarkdownWithPalette(cm.Text, width, accent, pal)
	return strings.Split(rendered, "\n"), true, "", nil
}

func renderMessageLines(cm ChatMessage, width int, accent lipgloss.Color, detail DetailLevel, stepsExpanded, streamLive bool, reuseMD []string) ([]string, []string, bool, bool, int) {
	return renderMessageLinesWithPalette(cm, width, accent, detail, stepsExpanded, streamLive, reuseMD, defaultTUIPalette(), false, false)
}

func renderMessageLinesWithPalette(cm ChatMessage, width int, accent lipgloss.Color, detail DetailLevel, stepsExpanded, streamLive bool, reuseMD []string, pal tuiPalette, compact, transparent bool) ([]string, []string, bool, bool, int) {
	pal = pal.resolved()
	var allLines []string
	var mdLines []string
	mdRendered := false
	hasStepHeader := false
	stepHeaderIdx := -1

	switch cm.Role {
	case "user":
		bodyW := width
		if bodyW < 14 {
			bodyW = 14
		}
		innerW := bodyW - 4
		if innerW < 8 {
			innerW = 8
		}
		contentW := max(6, innerW-2)
		optRowBg := func(st lipgloss.Style) lipgloss.Style {
			if transparent {
				return st
			}
			return st.Background(pal.Surface0)
		}
		rowStyle := optRowBg(lipgloss.NewStyle()).Width(bodyW).Padding(0, 2)
		blankRow := rowStyle.Render("")
		lead := optRowBg(lipgloss.NewStyle().Foreground(accent).Bold(true)).Render("❯ ")
		cont := optRowBg(lipgloss.NewStyle()).Render("  ")
		if !compact {
			allLines = append(allLines, blankRow)
		}
		rowIdx := 0
		appendSlabRow := func(renderedContent string) {
			prefix := cont
			if rowIdx == 0 {
				prefix = lead
			}
			allLines = append(allLines, rowStyle.Render(prefix+renderedContent))
			rowIdx++
		}
		if len(cm.Attachments) > 0 {
			chipStyle := lipgloss.NewStyle().Foreground(accent).Bold(true)
			if !transparent {
				chipStyle = chipStyle.Background(pal.Mantle)
			}
			space := optRowBg(lipgloss.NewStyle()).Render(" ")
			var chips []string
			for idx := range cm.Attachments {
				chips = append(chips, chipStyle.Render("["+attachmentDisplayLabel(cm.Attachments, idx)+"]"))
			}
			attLine := strings.Join(chips, space)
			for _, part := range wrapLinesStrict(attLine, contentW) {
				appendSlabRow(part)
			}
		}
		if strings.TrimSpace(cm.Text) != "" {
			textSpan := optRowBg(lipgloss.NewStyle().Foreground(pal.Text))
			for _, part := range wrapLinesStrict(hubclient.SanitizeTerminalText(cm.Text), contentW) {
				appendSlabRow(textSpan.Render(part))
			}
		}
		if !compact {
			allLines = append(allLines, blankRow)
		}

	case "assistant":
		var bodyLines []string
		if len(cm.Tools) > 0 {
			breakdown := formatToolBreakdown(cm.Tools)
			breakdownSuffix := ""
			if breakdown != "" {
				breakdownSuffix = " (" + breakdown + ")"
			}
			noun := pluralStep(len(cm.Tools))
			if detail == DetailVibe {
				hasAnyRunning := false
				latestIdx := len(cm.Tools) - 1
				runningIdx := -1
				for i, tl := range cm.Tools {
					if tl.Status == "running" {
						hasAnyRunning = true
						runningIdx = i
					}
				}
				if streamLive || hasAnyRunning {
					focusIdx := latestIdx
					if runningIdx >= 0 {
						focusIdx = runningIdx
					}
					focusTool := cm.Tools[focusIdx]
					headText := fmt.Sprintf("Working · %d %s%s", len(cm.Tools), noun, breakdownSuffix)
					if focusTool.Kind == "thought" && focusTool.Status == "running" && len(cm.Tools) == 1 {
						headText = "Thinking…"
					}
					head := lipgloss.NewStyle().Foreground(accent).Render("●") + " " +
						lipgloss.NewStyle().Foreground(pal.Subtext).Render(ansi.Truncate(headText, max(12, width-4), "…"))
					bodyLines = append(bodyLines, ansi.Truncate(head, width, "…"))
				} else {
					// Vibe hides completed tool/command summaries for clean reading.
				}
			} else {
				hasStepHeader = true
				stepHeaderIdx = len(bodyLines)
				anyRunning := false
				failedCount := 0
				for _, tl := range cm.Tools {
					if tl.Status == "running" {
						anyRunning = true
					} else if tl.Status == "failed" {
						failedCount++
					}
				}
				if anyRunning || streamLive {
					actionHint := "click or ctrl+o expand"
					if stepsExpanded {
						actionHint = "click or ctrl+o collapse"
					}
					head := lipgloss.NewStyle().Foreground(accent).Render("●") + " " +
						lipgloss.NewStyle().Foreground(pal.Subtext).Render(fmt.Sprintf("Working · %d %s%s · %s", len(cm.Tools), noun, breakdownSuffix, actionHint))
					bodyLines = append(bodyLines, ansi.Truncate(head, width, "…"))
				} else if !stepsExpanded {
					var head string
					if failedCount > 0 {
						head = lipgloss.NewStyle().Foreground(pal.Red).Render("✗") + " " +
							lipgloss.NewStyle().Foreground(pal.Red).Render(fmt.Sprintf("%d %s · %d failed%s", len(cm.Tools), noun, failedCount, breakdownSuffix)) +
							lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · click or ctrl+o expand")
					} else {
						head = lipgloss.NewStyle().Foreground(pal.Green).Render("▸") + " " +
							lipgloss.NewStyle().Foreground(pal.Overlay0).Render(fmt.Sprintf("%d %s completed%s · click or ctrl+o expand", len(cm.Tools), noun, breakdownSuffix))
					}
					bodyLines = append(bodyLines, ansi.Truncate(head, width, "…"))
				} else {
					head := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(fmt.Sprintf("▾ %d %s%s · click or ctrl+o collapse", len(cm.Tools), noun, breakdownSuffix))
					bodyLines = append(bodyLines, ansi.Truncate(head, width, "…"))
				}

				if stepsExpanded {
					for _, tl := range cm.Tools {
						if tl.Kind == "thought" {
							rail := lipgloss.NewStyle().Foreground(pal.Surface1).Render("  · ")
							var tHead string
							if tl.Status == "running" {
								tHead = lipgloss.NewStyle().Foreground(accent).Render("●") + " " +
									lipgloss.NewStyle().Foreground(pal.Yellow).Render("Thinking…")
							} else {
								dur := formatToolDuration(tl.Duration)
								if dur != "" {
									tHead = lipgloss.NewStyle().Foreground(pal.Yellow).Render("Thought") +
										lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · "+dur)
								} else {
									tHead = lipgloss.NewStyle().Foreground(pal.Yellow).Render("Thought")
								}
							}
							bodyLines = append(bodyLines, ansi.Truncate(rail+tHead, width, "…"))
							body := strings.TrimSpace(hubclient.SanitizeTerminalText(firstNonEmpty(tl.Detail, tl.Title)))
							if body != "" {
								bodyW := max(12, width-6)
								wrapped := wrapLinesStrict(body, bodyW)
								if len(wrapped) > 6 {
									wrapped = append(wrapped[:5], ansi.Truncate(strings.Join(wrapped[5:], " "), bodyW, "…"))
								}
								for _, bl := range wrapped {
									bodyLines = append(bodyLines, rail+lipgloss.NewStyle().Foreground(pal.Overlay0).Render(bl))
								}
							}
							continue
						}

						var glyph string
						titleFg := pal.Subtext
						switch tl.Status {
						case "running":
							glyph = lipgloss.NewStyle().Foreground(accent).Render("●")
							titleFg = pal.Text
						case "failed":
							glyph = lipgloss.NewStyle().Foreground(pal.Red).Render("✗")
							titleFg = pal.Red
						default:
							glyph = lipgloss.NewStyle().Foreground(pal.Green).Render("✓")
						}
						prefix := "* "
						switch tl.Kind {
						case "command":
							prefix = "$ "
						case "read":
							prefix = "→ Read "
						case "file":
							prefix = "edit "
						case "search":
							prefix = "* "
						}
						exitSuffix := ""
						if tl.ExitCode != nil && *tl.ExitCode != 0 {
							exitSuffix = lipgloss.NewStyle().Foreground(pal.Red).Render(fmt.Sprintf(" (exit %d)", *tl.ExitCode))
						}
						titleMax := width - 6 - ansi.StringWidth(prefix)
						if exitSuffix != "" {
							titleMax -= 10
						}
						if titleMax < 8 {
							titleMax = 8
						}
						line := "  · " + glyph + " " + lipgloss.NewStyle().Foreground(titleFg).Render(prefix+ansi.Truncate(tl.Title, titleMax, "…")) + exitSuffix
						bodyLines = append(bodyLines, ansi.Truncate(line, width, "…"))
					}
				}
			}
			if strings.TrimSpace(cm.Text) != "" && len(bodyLines) > 0 && stepsExpanded {
				bodyLines = append(bodyLines, "")
			}
		}
		if strings.TrimSpace(cm.Text) != "" {
			if reuseMD != nil {
				mdLines = reuseMD
			} else {
				rendered := renderMarkdownWithPalette(cm.Text, width, accent, pal)
				mdLines = strings.Split(rendered, "\n")
				mdRendered = true
			}
			bodyLines = append(bodyLines, mdLines...)
		} else if streamLive && len(cm.Tools) == 0 {
			bodyLines = append(bodyLines, lipgloss.NewStyle().Foreground(accent).Render("●")+" "+
				lipgloss.NewStyle().Foreground(pal.Subtext).Render("Thinking…"))
		}

		allLines = append(allLines, bodyLines...)

	case "error":
		for _, part := range wrapLinesStrict("! "+hubclient.SanitizeTerminalText(cm.Text), width) {
			allLines = append(allLines, lipgloss.NewStyle().Foreground(pal.Red).Render(part))
		}

	default:
		for _, part := range wrapLinesStrict("· "+hubclient.SanitizeTerminalText(cm.Text), width) {
			allLines = append(allLines, lipgloss.NewStyle().Foreground(pal.Subtext).Render(part))
		}
	}

	return allLines, mdLines, mdRendered, hasStepHeader, stepHeaderIdx
}

func (m *Model) isBusy() bool {
	return m.loadingThread != "" || m.orchLoadingRunID != "" || m.activeTurn != "" || m.pendingTurn || m.hasRunningTool() || m.activeOrchRunIsExecuting()
}

func (m *Model) beginThreadLoading(agentID, threadID, title string) {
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

func (m *Model) streamingToolCount() int {
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].Role == "assistant" {
			if m.messages[i].Streaming {
				return len(m.messages[i].Tools)
			}
			break
		}
	}
	return 0
}

func pluralStep(n int) string {
	if n == 1 {
		return "step"
	}
	return "steps"
}

func formatElapsedShort(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	mins := int(d.Minutes())
	rem := int(d.Seconds()) % 60
	return fmt.Sprintf("%dm %ds", mins, rem)
}

func slashCacheKey(agentID, ws string) string {
	return agentID + "\x00" + filepath.Clean(ws)
}

func (m *Model) hasRunningTool() bool {
	return m.runningToolTitle() != ""
}

func (m *Model) runningToolTitle() string {
	for i := len(m.messages) - 1; i >= 0; i-- {
		for j := len(m.messages[i].Tools) - 1; j >= 0; j-- {
			if m.messages[i].Tools[j].Status == "running" {
				return firstNonEmpty(m.messages[i].Tools[j].Title, m.messages[i].Tools[j].Kind)
			}
		}
	}
	return ""
}

func (m *Model) scheduleSpinnerTickCmd() tea.Cmd {
	return tea.Tick(90*time.Millisecond, func(time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

func (m *Model) ensureSpinnerCmd() tea.Cmd {
	if !m.isBusy() || m.spinnerOn {
		return nil
	}
	m.spinnerOn = true
	return m.scheduleSpinnerTickCmd()
}

func (m *Model) pickInitialHomeAgent() AgentInfo {
	if m.opts.AgentID != "" {
		if ag := m.findAgent(m.opts.AgentID); ag.Ready {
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
	if !m.agentsFromCache {
		cacheCmd = saveAgentsCacheCmd(m.opts.StateDir, m.agents, next.ID)
	}
	if cached := m.modelsCache[next.ID]; len(cached) > 0 {
		m.models = slices.Clone(cached)
		m.modelID = defaultModelID(m.models)
		if !next.HasCapability("session_options") {
			m.syncEffortForSelectedModel()
		}
		return next, cacheCmd
	}
	return next, batchNonNil(m.loadModelsCmd(next.ID), cacheCmd)
}

func (m *Model) resetToHome() tea.Cmd {
	m.clearStreamPacer()
	m.openGen++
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
	}
	m.threadID = ""
	m.activeTurn = ""
	m.pendingTurn = false
	m.stoppingTurn = false
	m.turnStartedAt = time.Time{}
	m.spinnerOn = false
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
	m.scrollOffset = 0
	ag := m.homeLaunchAgent()
	if ag.ID != "" {
		m.agentID = ag.ID
	}
	m.modelID = ""
	m.models = nil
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
	if cached := m.modelsCache[m.agentID]; len(cached) > 0 {
		m.models = slices.Clone(cached)
		m.modelID = defaultModelID(m.models)
		if !ag.HasCapability("session_options") {
			m.syncEffortForSelectedModel()
		}
		return nil
	}
	return m.loadModelsCmd(m.agentID)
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
	cleanWS := filepath.Clean(m.workspace)
	for _, wt := range m.worktrees {
		if filepath.Clean(wt.Path) == cleanWS && strings.TrimSpace(wt.Branch) != "" {
			return wt.Branch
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
	return filepath.Base(m.workspace)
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

func (m *Model) currentModeDisplayLabel() string {
	if m.planMode {
		return "Plan"
	}
	for _, mo := range m.effectiveModeOptions() {
		if strings.EqualFold(mo.ID, m.mode) && strings.TrimSpace(mo.Label) != "" {
			return mo.Label
		}
	}
	if strings.TrimSpace(m.mode) != "" && !strings.EqualFold(m.mode, "default") {
		return firstNonEmpty(formatEffortLabel(m.mode), m.mode)
	}
	return "Default"
}

func (m *Model) renderQuietModeTag() string {
	pal := m.p()
	label := strings.TrimSpace(hubclient.SanitizeTerminalText(m.currentModeDisplayLabel()))
	if label == "" {
		return ""
	}
	if m.planMode {
		return lipgloss.NewStyle().Foreground(pal.PlanAccent).Bold(true).Render("● " + strings.ToLower(label))
	}
	return lipgloss.NewStyle().Foreground(pal.Overlay0).Render(strings.ToLower(label))
}

func (m *Model) buildComposerMeta(isHome bool) composerMeta {
	pal := m.p()
	kb := m.activeKeybinds()
	switchKey := keyDisplayLabel(kb.SwitchMode)
	ag := m.findAgent(m.agentID)
	agentLabel := firstNonEmpty(ag.Label, m.agentID, "Select agent")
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
	targetID := firstNonEmpty(m.modelID, defaultModelID(m.models))
	for _, md := range m.models {
		if md.ID == targetID && md.DefaultEffort != "" {
			m.effort = md.DefaultEffort
			return
		}
	}
	m.effort = effs[0].Value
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

func (m *Model) triggerLoadOlderCommand() tea.Cmd {
	if m.threadID == "" {
		m.setToast("Open a conversation first")
		return nil
	}
	if m.loadingOlder {
		m.setToast("Already loading earlier messages…")
		return nil
	}
	if m.historyCursor == "" {
		m.setToast("No earlier messages remaining")
		return nil
	}
	m.loadingOlder = true
	return m.loadOlderHistoryCmd()
}

func (m *Model) maybeLoadOlderHistory() tea.Cmd {
	if m.threadID == "" || m.historyCursor == "" || m.loadingOlder {
		return nil
	}
	bodyH := max(6, m.height-9)
	maxOff := max(0, len(m.txCache.allLines)-bodyH)
	if m.scrollOffset >= maxOff {
		m.loadingOlder = true
		return m.loadOlderHistoryCmd()
	}
	return nil
}

func (m *Model) prependOlderMessages(older []ChatMessage) int {
	if len(older) == 0 {
		return 0
	}
	settleHistoricalRunningTools(older, false)
	var add []ChatMessage
	for _, cm := range older {
		if cm.ID != "" {
			if _, seenAsst := m.historyAsst[cm.ID]; (cm.Role == "user" && m.historyUsers[cm.ID]) ||
				(cm.Role == "assistant" && seenAsst) ||
				slices.ContainsFunc(m.messages, func(e ChatMessage) bool { return e.ID == cm.ID }) {
				continue
			}
		}
		if cm.ID != "" && cm.Role == "user" {
			m.historyUsers[cm.ID] = true
		}
		if cm.ID != "" && cm.Role == "assistant" {
			m.historyAsst[cm.ID] = cm.Text
		}
		for _, tl := range cm.Tools {
			if tl.ID != "" {
				m.historyTools[tl.ID] = true
			}
		}
		add = append(add, cm)
	}
	if len(add) == 0 {
		return 0
	}
	m.messages = append(add, m.messages...)
	m.txCache.entries = nil
	return len(add)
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

func (m *Model) visibleSessions() []SessionItem {
	return filterVisibleSessions(m.sessions, m.orchRuns)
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
	m.clearStreamPacer()
	m.clearThreadLoading()
	m.clearNotice()
	m.openGen++
	m.orchOpenGen++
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
	m.syncVisibleDecisions()
	cmds := []tea.Cmd{m.loadOrchRunCmd(cleanID, m.orchOpenGen)}
	if c := m.ensureSpinnerCmd(); c != nil {
		cmds = append(cmds, c)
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
