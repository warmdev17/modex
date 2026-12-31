package computeruse

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"
)

const (
	actionBurstDuration = 2 * time.Second
	launchBurstDuration = 5 * time.Second
	reaperCheckInterval = 15 * time.Second
	toolActionTimeout   = 5 * time.Second
)

type spawnedChildTab struct {
	TabID     string
	ParentID  string
	Title     string
	URL       string
	CreatedAt time.Time
}

type cachedBrowserSnapshot struct {
	URL      string
	Snapshot string
	At       time.Time
}

// Manager owns the Computer Use config, single virtual sandbox session,
// Zero-Trust lease/panic-stop state machine, frame broadcaster, and action log.
type Manager struct {
	stateDir      string
	workspace     string
	backend       Backend
	emitFn        func(method string, payload any)
	mcpCmdFn      func(stateDir string) *MCPCommandInfo
	mcpStatusFn   func(cmd *MCPCommandInfo) []MCPAgentStatus
	mcpRegisterFn func(agent string, enabled bool, cmd *MCPCommandInfo) (MCPRegisterResult, error)
	onChange      func()

	mu              sync.Mutex
	cfg             Config
	cfgWarning      string
	handle          VirtualHandle
	session         *SessionInfo
	browser         *internalBrowser
	bridge          *browserBridge
	viewSource      string
	activeTabID     string
	browserLease        string
	browserFrozen       bool
	agentControlledTabs map[string]bool
	browserRefs         map[string]map[string]BrowserElementRef
	recentChildTabs map[string]spawnedChildTab
	tabWaiters      map[string][]chan spawnedChildTab
	closedTabs      map[string]time.Time
	lastFrame         *Frame
	lastFrameHash     [32]byte
	hasLastHash       bool
	lastOverviewThumb string
	lastOverviewSeq   uint64
	screencastTabID   string
	lastScreencastAt  time.Time
	loadChans         map[string]chan struct{}
	lastSnapshot      map[string]cachedBrowserSnapshot
	frameSeq          uint64
	actionSeq     uint64
	pickSeq       uint64
	actionLog     []ActionEvent
	viewerCount   int
	streamPaused  bool
	burstUntil    time.Time
	limiter       *RateLimiter
	budget        *StepBudget
	ipcCloseFn    func() error
	closed        bool

	frameCh  chan Frame
	wakeCh   chan struct{}
	stopCh   chan struct{}
	wg       sync.WaitGroup
	nowFn    func() time.Time
	closeOne sync.Once
}

// ManagerOptions configures Manager dependencies.
type ManagerOptions struct {
	StateDir      string
	Workspace     string
	Backend       Backend
	Emit          func(method string, payload any)
	MCPCmd        func(stateDir string) *MCPCommandInfo
	MCPStatusFn   func(cmd *MCPCommandInfo) []MCPAgentStatus
	MCPRegisterFn func(agent string, enabled bool, cmd *MCPCommandInfo) (MCPRegisterResult, error)
	OnChange      func()
}

// NewManager creates a Manager, loads persisted config (defaulting to disabled on missing/corrupt),
// and starts background frame-broadcast and idle-reap goroutines.
func NewManager(opts ManagerOptions) *Manager {
	backend := opts.Backend
	if backend == nil {
		backend = NewDefaultBackend()
	}
	cfg, warn := LoadConfig(opts.StateDir)
	m := &Manager{
		stateDir:      opts.StateDir,
		workspace:     opts.Workspace,
		backend:       backend,
		emitFn:        opts.Emit,
		mcpCmdFn:      opts.MCPCmd,
		mcpStatusFn:   opts.MCPStatusFn,
		mcpRegisterFn: opts.MCPRegisterFn,
		onChange:      opts.OnChange,
		cfg:        cfg,
		cfgWarning: warn,
		limiter:    NewRateLimiter(cfg.RateLimitPerSec),
		budget:     NewStepBudget(cfg.MaxStepsPerTurn),
		frameCh:      make(chan Frame, 1),
		wakeCh:       make(chan struct{}, 1),
		stopCh:       make(chan struct{}),
		nowFn:        time.Now,
		viewSource:          ViewSourceSandbox,
		browserLease:        LeaseAgent,
		agentControlledTabs: make(map[string]bool),
		browserRefs:         make(map[string]map[string]BrowserElementRef),
		recentChildTabs: make(map[string]spawnedChildTab),
		tabWaiters:      make(map[string][]chan spawnedChildTab),
		closedTabs:      make(map[string]time.Time),
		loadChans:       make(map[string]chan struct{}),
		lastSnapshot:    make(map[string]cachedBrowserSnapshot),
	}
	m.bridge = newBrowserBridge(func() {
		m.reconcileBrowserTabs()
		m.emitTabsUpdated()
		m.signalWake()
	})
	m.bridge.onTabOpened = m.handleBrowserTabOpened
	m.bridge.onTabClosed = m.handleBrowserTabClosed
	m.bridge.onTabDetached = m.handleBrowserTabDetached
	m.bridge.onElementPicked = m.handleExtensionElementPicked
	m.bridge.onScreencastFrame = m.handleScreencastFrame
	m.bridge.onLoadEvent = m.notifyTabLoaded
	m.bridge.policyFn = func() ([]string, []string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return append([]string(nil), m.cfg.DomainDenylist...), append([]string(nil), m.cfg.DomainAllowlist...)
	}
	m.wg.Add(3)
	go m.frameLoop()
	go m.frameEmitLoop()
	go m.reaperLoop()
	return m
}

// CleanupStale terminates orphaned virtual displays recorded in stateDir from prior crashes.
func (m *Manager) CleanupStale() {
	m.backend.CleanupStale(m.stateDir)
}

// Close tears down IPC, background loops, and any live sandbox session cleanly.
func (m *Manager) Close() error {
	var err error
	m.closeOne.Do(func() {
		m.mu.Lock()
		m.closed = true
		ipcClose := m.ipcCloseFn
		m.ipcCloseFn = nil
		h := m.handle
		m.handle = nil
		m.session = nil
		br := m.browser
		m.browser = nil
		bb := m.bridge
		m.mu.Unlock()

		close(m.stopCh)
		if ipcClose != nil {
			_ = ipcClose()
		}
		if bb != nil {
			_ = bb.Close()
		}
		if br != nil {
			_ = br.Close()
		}
		if h != nil {
			err = h.Close()
		}
		m.wg.Wait()
	})
	return err
}

// ActiveCount reports live virtual sandbox and/or internal CDP browser instances.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	if m.handle != nil && m.session != nil && (m.session.State == StateRunning || m.session.State == StateTakeover) {
		n++
	}
	if m.browser != nil && m.browser.Alive() {
		n++
	}
	return n
}

// Status returns config, platform diagnostics, active session snapshot, MCP command, and recent actions.
func (m *Manager) Status(ctx context.Context) Status {
	diag := m.backend.Diagnose(ctx)
	m.mu.Lock()
	cfg := m.cfg
	warn := m.cfgWarning
	var sessCopy *SessionInfo
	if m.session != nil {
		cp := *m.session
		cp.Apps = append([]AppInfo(nil), m.session.Apps...)
		sessCopy = &cp
	}
	actions := append([]ActionEvent(nil), m.actionLog...)
	m.mu.Unlock()

	var mcpCmd *MCPCommandInfo
	if m.mcpCmdFn != nil {
		mcpCmd = m.mcpCmdFn(m.stateDir)
	}
	var mcpAgents []MCPAgentStatus
	if m.mcpStatusFn != nil {
		mcpAgents = m.mcpStatusFn(mcpCmd)
	}
	return Status{
		Config:        cfg,
		ConfigWarning: warn,
		Diagnostics:   diag,
		Session:       sessCopy,
		Browser:       m.BrowserStatus(ctx),
		MCPCommand:    mcpCmd,
		MCPAgents:     mcpAgents,
		RecentActions: actions,
	}
}

// RegisterMCP registers or removes the modex-computer stdio MCP server for the requested agent(s).
func (m *Manager) RegisterMCP(_ context.Context, agent string, enabled bool) (MCPRegisterResult, error) {
	if m.mcpRegisterFn == nil {
		return MCPRegisterResult{}, errors.New("MCP registration is unavailable on this host")
	}
	var mcpCmd *MCPCommandInfo
	if m.mcpCmdFn != nil {
		mcpCmd = m.mcpCmdFn(m.stateDir)
	}
	if enabled && (mcpCmd == nil || strings.TrimSpace(mcpCmd.Command) == "") {
		return MCPRegisterResult{}, errors.New("computer use MCP command is unavailable")
	}
	return m.mcpRegisterFn(agent, enabled, mcpCmd)
}

// UpdateConfig merges patch, persists config atomically, and stops any live sandbox if disabled.
func (m *Manager) UpdateConfig(ctx context.Context, patch ConfigPatch) (Config, error) {
	m.mu.Lock()
	next := m.cfg.Apply(patch)
	if err := SaveConfig(m.stateDir, next); err != nil {
		m.mu.Unlock()
		return m.cfg, err
	}
	m.cfg = next
	m.cfgWarning = ""
	m.limiter.SetLimit(next.RateLimitPerSec)
	m.budget.SetLimit(next.MaxStepsPerTurn)
	shouldStop := !next.Enabled && m.handle != nil
	shouldStopBrowser := !next.Enabled && m.browser != nil
	m.mu.Unlock()

	if shouldStop {
		_ = m.StopSession(ctx, "disabled")
	}
	if shouldStopBrowser {
		_ = m.StopInternalBrowser(ctx, "disabled")
	}
	if m.bridge != nil {
		m.bridge.PushPolicy(next.DomainDenylist, next.DomainAllowlist)
	}
	m.emitTabsUpdated()
	m.signalWake()
	return next, nil
}

// StartSession launches the virtual sandbox if Computer Use is enabled and ready.
func (m *Manager) StartSession(ctx context.Context, actor string) (SessionInfo, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return SessionInfo{}, errors.New("computer use manager is closed")
	}
	if !m.cfg.Enabled {
		m.mu.Unlock()
		return SessionInfo{}, ErrDisabled
	}
	if m.handle != nil && m.session != nil && m.handle.Alive() {
		cp := *m.session
		cp.Apps = append([]AppInfo(nil), m.session.Apps...)
		m.mu.Unlock()
		return cp, nil
	}
	cfg := m.cfg
	stateDir := m.stateDir
	ws := m.workspace
	m.mu.Unlock()

	diag := m.backend.Diagnose(ctx)
	if !diag.Ready {
		if diag.Reason != "" {
			return SessionInfo{}, errors.New(diag.Reason)
		}
		return SessionInfo{}, ErrUnsupportedOS
	}

	sid := newSessionID()
	h, err := m.backend.StartVirtual(ctx, VirtualStartOptions{
		SessionID:        sid,
		StateDir:         stateDir,
		Workspace:        ws,
		Width:            cfg.Width,
		Height:           cfg.Height,
		UseWindowManager: cfg.UseWindowManager,
	})
	if err != nil {
		return SessionInfo{}, err
	}

	now := m.nowFn()
	sess := &SessionInfo{
		ID:             sid,
		Mode:           ModeVirtualSandbox,
		State:          StateRunning,
		Display:        h.Display(),
		Width:          h.Width(),
		Height:         h.Height(),
		LeaseOwner:     LeaseAgent,
		WindowManager:  h.WindowManager(),
		StartedAt:      now.Unix(),
		LastActivityAt: now.Unix(),
	}

	m.mu.Lock()
	if m.closed || !m.cfg.Enabled || m.handle != nil {
		// Lost race with Close/Disable/another StartSession.
		existing := m.session
		m.mu.Unlock()
		_ = h.Close()
		if existing != nil {
			cp := *existing
			cp.Apps = append([]AppInfo(nil), existing.Apps...)
			return cp, nil
		}
		return SessionInfo{}, ErrDisabled
	}
	m.handle = h
	m.session = sess
	m.lastFrame = nil
	m.hasLastHash = false
	m.budget.Reset()
	sess.ViewerCount = m.viewerCount
	sess.StreamPaused = m.streamPaused
	cp := *sess
	m.mu.Unlock()

	m.emitSessionUpdated(cp)
	m.bumpBurst()
	m.notifyChange()
	return cp, nil
}

// StopSession terminates any live sandbox cleanly.
func (m *Manager) StopSession(_ context.Context, reason string) error {
	m.mu.Lock()
	h := m.handle
	sess := m.session
	m.handle = nil
	m.session = nil
	m.lastFrame = nil
	m.hasLastHash = false
	var stopped *SessionInfo
	if sess != nil {
		cp := *sess
		cp.State = StateStopped
		cp.LeaseOwner = LeaseNone
		stopped = &cp
	}
	m.mu.Unlock()

	var closeErr error
	if h != nil {
		closeErr = h.Close()
	}
	if stopped != nil {
		m.recordAction(stopped.ID, "user", "stop", -1, -1, defaultStr(reason, "sandbox stopped"), "")
		m.emitSessionUpdated(*stopped)
		m.notifyChange()
	}
	return closeErr
}

// LaunchApp launches a sandboxed browser, terminal, or custom executable.
func (m *Manager) LaunchApp(ctx context.Context, actor string, req LaunchAppRequest) (AppInfo, error) {
	h, sid, err := m.requireActionHandle(actor, actor == "agent")
	if err != nil {
		return AppInfo{}, err
	}
	if req.Workspace == "" {
		req.Workspace = m.workspace
	}
	app, err := h.LaunchApp(ctx, req)
	if err != nil {
		return AppInfo{}, err
	}
	m.mu.Lock()
	if m.session != nil && m.session.ID == sid {
		m.session.Apps = append(m.session.Apps, app)
		m.session.LastActivityAt = m.nowFn().Unix()
		cp := *m.session
		cp.Apps = append([]AppInfo(nil), m.session.Apps...)
		m.mu.Unlock()
		m.emitSessionUpdated(cp)
	} else {
		m.mu.Unlock()
	}
	summary := fmt.Sprintf("launched %s", app.Label)
	if app.URL != "" {
		summary += " (" + sanitizeActionText(app.URL, 64) + ")"
	}
	m.recordAction(sid, actor, "launch", -1, -1, summary, "")
	m.bumpBurstFor(launchBurstDuration)
	return app, nil
}

// Observe captures window metadata, optional AT-SPI summary, and optional JPEG frame.
func (m *Manager) Observe(ctx context.Context, includeScreenshot, includeAccessibility bool) (Observation, error) {
	m.mu.Lock()
	if !m.cfg.Enabled {
		m.mu.Unlock()
		return Observation{}, ErrDisabled
	}
	h := m.handle
	sess := m.session
	if h == nil || sess == nil || !h.Alive() {
		m.mu.Unlock()
		return Observation{}, ErrNoSession
	}
	sid := sess.ID
	w, ht := h.Width(), h.Height()
	sess.LastActivityAt = m.nowFn().Unix()
	m.mu.Unlock()

	windows, _ := h.ListWindows(ctx)
	obs := Observation{
		SessionID: sid,
		Width:     w,
		Height:    ht,
		Windows:   windows,
	}
	if includeAccessibility {
		if tree, err := h.AccessibilitySummary(ctx); err == nil {
			obs.AccessibilityTree = tree
		}
	}
	if includeScreenshot {
		frame, _, err := m.captureAndEncode(ctx, h, sid, false)
		if err != nil {
			return Observation{}, err
		}
		obs.Frame = &frame
	}
	return obs, nil
}

// LatestFrame captures a fresh frame or returns the cached frame when available.
func (m *Manager) LatestFrame(ctx context.Context, forceCapture bool) (Frame, error) {
	m.mu.Lock()
	if !m.cfg.Enabled {
		m.mu.Unlock()
		return Frame{}, ErrDisabled
	}
	viewSrc := m.viewSource
	h := m.handle
	sess := m.session
	cached := m.lastFrame
	m.mu.Unlock()

	if viewSrc == ViewSourceBrowser {
		if !forceCapture && cached != nil && (strings.HasPrefix(cached.SessionID, "ext:") || strings.HasPrefix(cached.SessionID, "int:")) {
			return *cached, nil
		}
		f, _, err := m.captureActiveBrowserFrame(ctx, false)
		return f, err
	}
	m.mu.Lock()
	if h == nil || sess == nil || !h.Alive() {
		m.mu.Unlock()
		return Frame{}, ErrNoSession
	}
	sid := sess.ID
	m.mu.Unlock()

	if !forceCapture && cached != nil && cached.SessionID == sid {
		return *cached, nil
	}
	f, _, err := m.captureAndEncode(ctx, h, sid, false)
	return f, err
}

// SetStream adjusts active viewer state. Frame capture stops immediately when watching is false.
func (m *Manager) SetStream(watching bool, paused bool) SessionInfo {
	m.mu.Lock()
	if watching {
		m.viewerCount = 1
		m.streamPaused = paused
	} else {
		m.viewerCount = 0
		m.streamPaused = true
	}
	var cp SessionInfo
	if m.session != nil {
		m.session.ViewerCount = m.viewerCount
		m.session.StreamPaused = m.streamPaused
		cp = *m.session
		cp.Apps = append([]AppInfo(nil), m.session.Apps...)
	}
	m.mu.Unlock()
	m.signalWake()
	return cp
}

// SetTakeover switches the lease between user Take Over and agent control.
func (m *Manager) SetTakeover(active bool, reason string) (SessionInfo, error) {
	m.mu.Lock()
	viewSrc := m.viewSource
	hasSandbox := m.handle != nil && m.session != nil && m.handle.Alive()
	hasBrowser := viewSrc == ViewSourceBrowser || (m.browser != nil && m.browser.Alive()) || (m.cfg.BrowserExtensionEnabled && m.bridge != nil && m.bridge.ClientCount() > 0)
	if !hasSandbox && !hasBrowser {
		m.mu.Unlock()
		return SessionInfo{}, ErrNoSession
	}
	if active {
		m.browserLease = LeaseUser
	} else {
		if m.browserFrozen && !hasSandbox {
			m.browserFrozen = false
		}
		m.browserLease = LeaseAgent
	}
	if !hasSandbox {
		state := StateRunning
		owner := LeaseAgent
		if active {
			state = StateTakeover
			owner = LeaseUser
		}
		cp := SessionInfo{
			ID:             m.activeTabID,
			Mode:           ViewSourceBrowser,
			State:          state,
			LeaseOwner:     owner,
			TakeoverReason: sanitizeActionText(reason, 200),
			LastActivityAt: m.nowFn().Unix(),
		}
		activeTab := m.activeTabID
		m.mu.Unlock()
		if m.bridge != nil {
			if src, rawID, ok := ParseBrowserTabID(activeTab); ok && src == BrowserSourceExtension {
				tctx, tcancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
				_ = m.bridge.SetTabTakeover(tctx, rawID, active, cp.TakeoverReason)
				tcancel()
			}
		}
		m.emitTabsUpdated()
		m.bumpBurst()
		return cp, nil
	}
	if active {
		m.session.State = StateTakeover
		m.session.LeaseOwner = LeaseUser
		m.session.TakeoverReason = sanitizeActionText(reason, 200)
	} else {
		if m.session.State == StateFrozen {
			m.mu.Unlock()
			return SessionInfo{}, ErrFrozen
		}
		m.browserFrozen = false
		m.session.State = StateRunning
		m.session.LeaseOwner = LeaseAgent
		m.session.TakeoverReason = ""
		m.budget.Reset()
	}
	m.session.LastActivityAt = m.nowFn().Unix()
	cp := *m.session
	cp.Apps = append([]AppInfo(nil), m.session.Apps...)
	m.mu.Unlock()

	label := "user took over sandbox"
	if !active {
		label = "user handed sandbox back to agent"
	}
	m.recordAction(cp.ID, "user", "takeover", -1, -1, label, "")
	m.emitSessionUpdated(cp)
	m.bumpBurst()
	m.notifyChange()
	return cp, nil
}

// RequestTakeover lets an agent pause and ask the human user to handle 2FA/CAPTCHA/login.
func (m *Manager) RequestTakeover(reason string) (SessionInfo, error) {
	m.mu.Lock()
	if !m.cfg.Enabled {
		m.mu.Unlock()
		return SessionInfo{}, ErrDisabled
	}
	cleanReason := sanitizeActionText(reason, 240)
	if cleanReason == "" {
		cleanReason = "Human assistance requested"
	}
	if m.handle == nil || m.session == nil || !m.handle.Alive() {
		if m.viewSource == ViewSourceBrowser || (m.browser != nil && m.browser.Alive()) || (m.cfg.BrowserExtensionEnabled && m.bridge != nil && m.bridge.ClientCount() > 0) {
			tabID := m.activeTabID
			m.browserLease = LeaseUser
			cp := SessionInfo{
				ID:             defaultStr(tabID, "browser"),
				Mode:           ViewSourceBrowser,
				State:          StateTakeover,
				LeaseOwner:     LeaseUser,
				TakeoverReason: cleanReason,
				LastActivityAt: m.nowFn().Unix(),
			}
			m.mu.Unlock()
			if m.bridge != nil {
				if src, rawID, ok := ParseBrowserTabID(tabID); ok && src == BrowserSourceExtension {
					tctx, tcancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
					_ = m.bridge.SetTabTakeover(tctx, rawID, true, cleanReason)
					tcancel()
				}
			}
			m.recordBrowserAction(cp.ID, "agent", "takeover", -1, -1, "takeover requested: "+cleanReason, "")
			m.emit("computer/takeover_required", map[string]any{
				"session_id":   cp.ID,
				"reason":       cleanReason,
				"timestamp_ms": m.nowFn().UnixMilli(),
			})
			m.emitTabsUpdated()
			m.bumpBurst()
			m.notifyChange()
			return cp, nil
		}
		m.mu.Unlock()
		return SessionInfo{}, ErrNoSession
	}
	m.session.State = StateTakeover
	m.session.LeaseOwner = LeaseUser
	m.session.TakeoverReason = cleanReason
	m.session.LastActivityAt = m.nowFn().Unix()
	cp := *m.session
	cp.Apps = append([]AppInfo(nil), m.session.Apps...)
	m.mu.Unlock()

	m.recordAction(cp.ID, "agent", "takeover", -1, -1, "takeover requested: "+cleanReason, "")
	m.emitSessionUpdated(cp)
	m.emit("computer/takeover_required", map[string]any{
		"session_id":   cp.ID,
		"reason":       cleanReason,
		"timestamp_ms": m.nowFn().UnixMilli(),
	})
	m.bumpBurst()
	m.notifyChange()
	return cp, nil
}

// PanicStop immediately freezes sandbox/browser input, detaches all Chrome extension debuggers,
// and optionally terminates Xvfb and the internal browser.
func (m *Manager) PanicStop(ctx context.Context, terminate bool) (SessionInfo, error) {
	m.stopActiveScreencast(ctx)
	if m.bridge != nil {
		dctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		m.bridge.DetachAll(dctx)
		cancel()
	}
	if terminate {
		m.mu.Lock()
		m.browserFrozen = false
		m.browserLease = LeaseNone
		m.lastFrame = nil
		m.hasLastHash = false
		m.agentControlledTabs = make(map[string]bool)
		var cp SessionInfo
		if m.session != nil {
			cp = *m.session
			cp.State = StateStopped
			cp.LeaseOwner = LeaseNone
		} else {
			cp = SessionInfo{ID: "browser", Mode: ViewSourceBrowser, State: StateStopped, LeaseOwner: LeaseNone}
		}
		m.mu.Unlock()
		_ = m.StopInternalBrowser(ctx, "panic stop terminated browser")
		err := m.StopSession(ctx, "panic stop terminated sandbox")
		m.emitSessionUpdated(cp)
		m.emitTabsUpdated()
		return cp, err
	}
	m.mu.Lock()
	m.browserFrozen = true
	m.browserLease = LeaseNone
	m.lastFrame = nil
	m.hasLastHash = false
	m.agentControlledTabs = make(map[string]bool)
	if m.handle == nil || m.session == nil {
		cp := SessionInfo{
			ID:             "browser",
			Mode:           ViewSourceBrowser,
			State:          StateFrozen,
			LeaseOwner:     LeaseNone,
			TakeoverReason: "frozen by panic stop",
			LastActivityAt: m.nowFn().Unix(),
		}
		m.mu.Unlock()
		m.recordAction(cp.ID, "user", "panic_stop", -1, -1, "panic stop froze browser and detached tabs", "")
		m.emitSessionUpdated(cp)
		m.emitTabsUpdated()
		m.notifyChange()
		return cp, nil
	}
	m.session.State = StateFrozen
	m.session.LeaseOwner = LeaseNone
	m.session.TakeoverReason = "frozen by panic stop"
	m.session.LastActivityAt = m.nowFn().Unix()
	cp := *m.session
	cp.Apps = append([]AppInfo(nil), m.session.Apps...)
	m.mu.Unlock()

	m.recordAction(cp.ID, "user", "panic_stop", -1, -1, "panic stop froze sandbox input", "")
	m.emitSessionUpdated(cp)
	m.emitTabsUpdated()
	m.notifyChange()
	return cp, nil
}

// ExecuteInput validates and executes a normalized input event for either "agent" or "user".
func (m *Manager) ExecuteInput(ctx context.Context, actor string, req InputRequest) (ActionEvent, error) {
	m.mu.Lock()
	viewSrc := m.viewSource
	m.mu.Unlock()
	if viewSrc == ViewSourceBrowser {
		return m.executeBrowserInput(ctx, actor, req)
	}
	h, sid, err := m.requireActionHandle(actor, true)
	if err != nil {
		return ActionEvent{}, err
	}
	w, ht := h.Width(), h.Height()
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	nx, ny := -1, -1
	px, py := 0, 0
	var summary string
	needsThumb := false

	// Capture pre-action image for red-dot thumbnail on pointer clicks/drags.
	var preImg image.Image
	if kind == "click" || kind == "double_click" || kind == "right_click" || kind == "drag" {
		preImg, _ = h.CaptureImage(ctx)
	}

	switch kind {
	case "click", "double_click", "right_click":
		px, py, err = NormToPixel(req.X, req.Y, w, ht)
		if err != nil {
			return ActionEvent{}, err
		}
		nx, ny = req.X, req.Y
		btn := req.Button
		count := req.Count
		if kind == "double_click" {
			count = 2
		}
		if kind == "right_click" {
			btn = "right"
		}
		if count <= 0 {
			count = 1
		}
		btn, _, err = ValidateButton(btn)
		if err != nil {
			return ActionEvent{}, err
		}
		if err = h.Click(ctx, px, py, btn, count); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("%s (%d, %d)", kind, nx, ny)
		needsThumb = true

	case "move":
		px, py, err = NormToPixel(req.X, req.Y, w, ht)
		if err != nil {
			return ActionEvent{}, err
		}
		nx, ny = req.X, req.Y
		if err = h.Move(ctx, px, py); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("move (%d, %d)", nx, ny)

	case "drag":
		px, py, err = NormToPixel(req.X, req.Y, w, ht)
		if err != nil {
			return ActionEvent{}, err
		}
		x2, y2, err2 := NormToPixel(req.X2, req.Y2, w, ht)
		if err2 != nil {
			return ActionEvent{}, err2
		}
		nx, ny = req.X, req.Y
		if err = h.Drag(ctx, px, py, x2, y2); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("drag (%d,%d)->(%d,%d)", req.X, req.Y, req.X2, req.Y2)
		needsThumb = true

	case "type":
		if err = h.Type(ctx, req.Text); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("type %d chars", len([]rune(req.Text)))

	case "key":
		canon, verr := ValidateKeyCombo(req.Keys)
		if verr != nil {
			return ActionEvent{}, verr
		}
		if err = h.Key(ctx, canon); err != nil {
			return ActionEvent{}, err
		}
		summary = "key " + canon

	case "scroll":
		px, py, err = NormToPixel(req.X, req.Y, w, ht)
		if err != nil {
			return ActionEvent{}, err
		}
		nx, ny = req.X, req.Y
		if err = h.Scroll(ctx, px, py, req.DeltaX, req.DeltaY); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("scroll (%d,%d) dx=%d dy=%d", nx, ny, req.DeltaX, req.DeltaY)

	default:
		return ActionEvent{}, fmt.Errorf("unsupported input kind: %s", kind)
	}

	thumb := ""
	if needsThumb && preImg != nil {
		thumb, _ = RenderThumbnailWithDot(preImg, px, py)
	}
	evt := m.recordAction(sid, actor, kind, nx, ny, summary, thumb)
	m.bumpBurst()
	return evt, nil
}

// ClipboardGet reads sandbox-only clipboard contents.
func (m *Manager) ClipboardGet(ctx context.Context, actor string) (string, error) {
	h, _, err := m.requireActionHandle(actor, false)
	if err != nil {
		return "", err
	}
	return h.ClipboardGet(ctx)
}

// ClipboardSet writes sandbox-only clipboard contents.
func (m *Manager) ClipboardSet(ctx context.Context, actor string, text string) error {
	h, sid, err := m.requireActionHandle(actor, actor == "agent")
	if err != nil {
		return err
	}
	if err := h.ClipboardSet(ctx, text); err != nil {
		return err
	}
	m.recordAction(sid, actor, "clipboard", -1, -1, fmt.Sprintf("clipboard set (%d bytes)", len(text)), "")
	return nil
}

func (m *Manager) requireActionHandle(actor string, mutating bool) (VirtualHandle, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cfg.Enabled {
		return nil, "", ErrDisabled
	}
	if m.handle == nil || m.session == nil || !m.handle.Alive() {
		return nil, "", ErrNoSession
	}
	if m.session.State == StateFrozen {
		return nil, "", ErrFrozen
	}
	if actor == "agent" {
		if m.session.State == StateTakeover || m.session.LeaseOwner != LeaseAgent {
			return nil, "", ErrTakeoverActive
		}
		if mutating {
			if !m.limiter.Allow() {
				return nil, "", ErrRateLimited
			}
			used, ok := m.budget.Take()
			if !ok {
				return nil, "", ErrStepBudget
			}
			m.session.StepCount = used
		}
	} else if actor == "user" && mutating {
		if m.session.State != StateTakeover {
			return nil, "", errors.New("takeover_required: enable Take Over before sending manual input")
		}
	}
	m.session.LastActivityAt = m.nowFn().Unix()
	return m.handle, m.session.ID, nil
}

func (m *Manager) recordAction(sessionID, actor, kind string, x, y int, summary, thumb string) ActionEvent {
	m.mu.Lock()
	m.actionSeq++
	evt := ActionEvent{
		Seq:             m.actionSeq,
		SessionID:       sessionID,
		Actor:           actor,
		Kind:            kind,
		X:               x,
		Y:               y,
		Summary:         summary,
		ThumbnailBase64: thumb,
		TimestampMs:     m.nowFn().UnixMilli(),
	}
	if m.session != nil && m.session.ID == sessionID {
		m.session.ActionCount++
		m.session.LastActivityAt = m.nowFn().Unix()
	}
	m.actionLog = append(m.actionLog, evt)
	if len(m.actionLog) > MaxActionLogEntries {
		m.actionLog = append([]ActionEvent(nil), m.actionLog[len(m.actionLog)-MaxActionLogEntries:]...)
	}
	m.mu.Unlock()
	m.emit("computer/action", evt)
	return evt
}

func (m *Manager) captureAndEncode(ctx context.Context, h VirtualHandle, sid string, skipUnchanged bool) (Frame, bool, error) {
	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()
	var (
		data []byte
		w    int
		ht   int
		err  error
	)
	if fc, ok := h.(fastJPEGCapturer); ok {
		data, w, ht, err = fc.CaptureFastJPEG(ctx, cfg.StreamJPEGQuality, cfg.MaxFrameBytes)
	} else {
		err = errors.New("no fast capturer")
	}
	if err != nil {
		var img image.Image
		img, err = h.CaptureImage(ctx)
		if err != nil {
			return Frame{}, false, err
		}
		data, w, ht, err = EncodeBoundedJPEG(img, 1280, cfg.StreamJPEGQuality, cfg.MaxFrameBytes)
		if err != nil {
			return Frame{}, false, err
		}
	}
	sum := sha256.Sum256(data)

	m.mu.Lock()
	if skipUnchanged && m.hasLastHash && m.lastFrameHash == sum && m.lastFrame != nil && m.lastFrame.SessionID == sid {
		f := *m.lastFrame
		m.mu.Unlock()
		return f, false, nil
	}
	m.frameSeq++
	f := Frame{
		Seq:         m.frameSeq,
		SessionID:   sid,
		MimeType:    "image/jpeg",
		Width:       w,
		Height:      ht,
		DataBase64:  base64.StdEncoding.EncodeToString(data),
		ByteSize:    len(data),
		TimestampMs: m.nowFn().UnixMilli(),
	}
	m.lastFrameHash = sum
	m.hasLastHash = true
	m.lastFrame = &f
	m.mu.Unlock()
	return f, true, nil
}

func (m *Manager) enqueueFrame(f Frame) {
	// Drop-oldest backpressure: keep only the freshest frame so slow relays never stall chat traffic.
	select {
	case m.frameCh <- f:
	default:
		select {
		case <-m.frameCh:
		default:
		}
		select {
		case m.frameCh <- f:
		default:
		}
	}
}

func (m *Manager) frameEmitLoop() {
	defer m.wg.Done()
	for {
		select {
		case <-m.stopCh:
			return
		case f := <-m.frameCh:
			m.emit("computer/frame", f)
		}
	}
}

func (m *Manager) frameLoop() {
	defer m.wg.Done()
	for {
		select {
		case <-m.stopCh:
			return
		default:
		}
		m.mu.Lock()
		viewSrc := m.viewSource
		enabled := m.cfg.Enabled
		watching := m.viewerCount > 0 && !m.streamPaused
		hasSandbox := m.handle != nil && m.session != nil && m.session.State != StateFrozen
		browserFrozen := m.browserFrozen
		h := m.handle
		var sid string
		if m.session != nil {
			sid = m.session.ID
		}
		idleFPS := m.cfg.StreamIdleFPS
		maxFPS := m.cfg.StreamMaxFPS
		burst := m.nowFn().Before(m.burstUntil)
		m.mu.Unlock()

		var active bool
		if enabled && watching {
			if viewSrc == ViewSourceBrowser {
				active = !browserFrozen && m.hasStreamableBrowserTab()
			} else {
				active = hasSandbox
			}
		}

		if !active {
			sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
			m.stopActiveScreencast(sctx)
			scancel()
			select {
			case <-m.stopCh:
				return
			case <-m.wakeCh:
			}
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), toolActionTimeout)
		var (
			f       Frame
			changed bool
			err     error
		)
		if viewSrc == ViewSourceBrowser {
			m.mu.Lock()
			activeTab := m.activeTabID
			m.mu.Unlock()
			if m.syncBrowserScreencast(ctx, activeTab) {
				cancel()
				timer := time.NewTimer(500 * time.Millisecond)
				select {
				case <-m.stopCh:
					timer.Stop()
					return
				case <-m.wakeCh:
					timer.Stop()
				case <-timer.C:
				}
				continue
			}
			f, changed, err = m.captureActiveBrowserFrame(ctx, true)
		} else if h != nil {
			m.stopActiveScreencast(ctx)
			f, changed, err = m.captureAndEncode(ctx, h, sid, true)
		}
		cancel()
		if err == nil && changed {
			m.enqueueFrame(f)
		}

		fps := idleFPS
		if burst {
			fps = maxFPS
		}
		if fps < 1 {
			fps = 1
		}
		interval := time.Second / time.Duration(fps)
		timer := time.NewTimer(interval)
		select {
		case <-m.stopCh:
			timer.Stop()
			return
		case <-m.wakeCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (m *Manager) reaperLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(reaperCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.mu.Lock()
			if m.handle == nil || m.session == nil {
				m.mu.Unlock()
				continue
			}
			idleLimit := time.Duration(m.cfg.IdleTimeoutSec) * time.Second
			last := time.Unix(m.session.LastActivityAt, 0)
			viewerActive := m.viewerCount > 0 && !m.streamPaused
			alive := m.handle.Alive()
			expired := !viewerActive && m.nowFn().Sub(last) >= idleLimit
			m.mu.Unlock()

			if !alive {
				_ = m.StopSession(context.Background(), "sandbox exited")
			} else if expired {
				_ = m.StopSession(context.Background(), "idle timeout")
			}
		}
	}
}

func (m *Manager) bumpBurst() {
	m.bumpBurstFor(actionBurstDuration)
}

func (m *Manager) bumpBurstFor(d time.Duration) {
	m.mu.Lock()
	until := m.nowFn().Add(d)
	if until.After(m.burstUntil) {
		m.burstUntil = until
	}
	m.mu.Unlock()
	m.signalWake()
}

func (m *Manager) signalWake() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func (m *Manager) emit(method string, payload any) {
	if m.emitFn != nil {
		m.emitFn(method, payload)
	}
}

func (m *Manager) emitSessionUpdated(sess SessionInfo) {
	m.emit("computer/session/updated", sess)
}

func (m *Manager) notifyChange() {
	if m.onChange != nil {
		m.onChange()
	}
}

func newSessionID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "cu-" + hex.EncodeToString(b)
}

func defaultStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
