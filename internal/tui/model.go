package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

// Model implements the borderless Modex Bubble Tea cockpit.
type Model struct {
	ctx    context.Context
	cancel context.CancelFunc
	opts   Options

	clientID  string
	hub       HubTransport
	instance  string
	connected bool
	connErr   string
	backoff              time.Duration
	cursor               uint64
	openGen              uint64
	pendingBootstrapOpen bool

	workspace   string
	agentID        string
	threadID       string
	modelID        string
	mode           string
	availableModes []string
	planMode       bool
	detail      DetailLevel
	sidebarOpen bool
	focus       FocusArea

	width        int
	height       int
	scrollOffset int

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
	overlap      map[string]int
	historySeq   uint64
	activeTurn   string
	pendingTurn  bool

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

	spinnerIdx    int
	spinnerOn     bool
	turnStartedAt time.Time
	toast         string
	quitting      bool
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
	if opts.Detail == "" {
		opts.Detail = DetailVibe
	}
	if opts.ClipboardOut == nil {
		opts.ClipboardOut = os.Stdout
	}
	clientID := hubclient.NewClientID()
	if opts.Dialer == nil {
		opts.Dialer = defaultDialer(clientID)
	}
	return &Model{
		ctx:          cctx,
		cancel:       cancel,
		opts:         opts,
		clientID:     clientID,
		backoff:      250 * time.Millisecond,
		workspace:    filepath.Clean(ws),
		agentID:      strings.TrimSpace(opts.AgentID),
		threadID:     strings.TrimSpace(opts.ThreadID),
		detail:       opts.Detail,
		sidebarOpen:  opts.Detail == DetailTech,
		width:        120,
		height:       36,
		streamed:     make(map[string]*strings.Builder),
		historyUsers: make(map[string]bool),
		historyAsst:  make(map[string]string),
		overlap:      make(map[string]int),
		knownDecs:    make(map[string]bool),
	}
}

// Run launches the full-screen Bubble Tea TUI and blocks until quit or ctx cancellation.
func Run(ctx context.Context, opts Options) error {
	m := NewModel(ctx, opts)
	defer m.closeHub()
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithContext(m.ctx))
	_, err := p.Run()
	return err
}

func (m *Model) closeHub() {
	if m.hub != nil {
		_ = m.hub.Close()
		m.hub = nil
	}
	if m.cancel != nil {
		m.cancel()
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

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case spinnerTickMsg:
		if !m.isBusy() || m.quitting {
			m.spinnerOn = false
			return m, nil
		}
		m.spinnerIdx = (m.spinnerIdx + 1) % len(spinnerFrames)
		return m, m.scheduleSpinnerTickCmd()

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
			m.cursor = ready.Cursor
			m.activeTurn = ""
			m.pendingTurn = false
			m.turnStartedAt = time.Time{}
			m.spinnerOn = false
			m.decisions = nil
			m.allDecisions = nil
			clear(m.knownDecs)
			m.qIdx = 0
			m.qInput = ""
			m.qAnswers = nil
			m.toast = "Reconnected to reloaded modex-host (" + m.instance + ")"
		}
		if m.threadID != "" || len(m.agents) == 0 || instanceChanged {
			m.pendingBootstrapOpen = true
		}
		return m, tea.Batch(listenHubCmd(m.hub), m.bootstrapCmd())

	case reconnectTickMsg:
		if m.connected || m.quitting {
			return m, nil
		}
		return m, m.dialHubCmd()

	case hubDisconnectedMsg:
		if m.quitting {
			return m, nil
		}
		m.connected = false
		m.activeTurn = ""
		m.pendingTurn = false
		m.turnStartedAt = time.Time{}
		m.spinnerOn = false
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

	case bootstrapDataMsg:
		if msg.err != nil {
			m.toast = "Host load warning: " + msg.err.Error()
			return m, nil
		}
		m.agents = msg.agents
		m.sessions = msg.sessions
		m.workers = msg.workers
		m.worktrees = msg.worktrees
		if m.pendingBootstrapOpen {
			m.pendingBootstrapOpen = false
			if m.threadID != "" {
				agID := m.agentID
				if agID == "" {
					for _, s := range msg.sessions {
						if s.ID == m.threadID {
							agID = s.Agent
							break
						}
					}
				}
				return m, m.openThreadCmd(m.findAgent(agID), m.threadID, m.workspace, false)
			}
			// Bare launch stays on Modex Home Screen rather than auto-opening an old session.
			if ag := m.pickInitialHomeAgent(); ag.ID != "" {
				m.agentID = ag.ID
				return m, m.loadModelsCmd(ag.ID)
			}
		}
		return m, nil

	case homePromptStartedMsg:
		if msg.opened.gen != 0 && msg.opened.gen != m.openGen {
			return m, nil
		}
		if msg.opened.err != nil {
			m.pendingTurn = false
			m.turnStartedAt = time.Time{}
			m.spinnerOn = false
			m.comp.SetText(msg.restoreText)
			m.attachments = msg.restoreAttachments
			m.toast = msg.opened.err.Error()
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
		if msg.err != nil {
			m.appendSystemMsg("Error opening session: "+msg.err.Error(), true)
			return m, nil
		}
		return m, m.applyOpenedThread(msg)

	case modelsLoadedMsg:
		if msg.err == nil && msg.agent == m.agentID {
			m.models = msg.models
			if m.modelID == "" {
				m.modelID = defaultModelID(msg.models)
			}
		}
		return m, nil

	case optionUpdatedMsg:
		if msg.err != nil {
			if msg.threadID == m.threadID && msg.optionID == "model" && m.modelID == msg.value {
				m.modelID = msg.prevValue
			}
			m.appendSystemMsg(fmt.Sprintf("Failed setting %s: %v", msg.optionID, msg.err), true)
			return m, nil
		}
		if msg.threadID == m.threadID && msg.optionID == "model" && msg.value != "" {
			m.modelID = msg.value
		}
		shown := firstNonEmpty(modelDisplayName(msg.value, m.models), msg.label, msg.value)
		m.toast = fmt.Sprintf("%s set to %s", msg.optionID, shown)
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
			m.appendSystemMsg("Mode update failed: "+msg.err.Error(), true)
			return m, nil
		}
		m.mode = msg.mode
		m.planMode = strings.EqualFold(msg.mode, "plan")
		m.toast = "Mode set to " + msg.mode
		return m, nil

	case rpcNoticeMsg:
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
		} else if msg.title != "" {
			m.toast = msg.title
		}
		return m, nil

	case clipboardPasteMsg:
		if msg.err != nil {
			m.toast = msg.err.Error()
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
			m.toast = "Clipboard is empty"
		}
		return m, nil

	case decisionAckMsg:
		if msg.err != nil {
			m.appendSystemMsg("Decision response failed: "+msg.err.Error(), true)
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
		} else if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonWheelDown {
			m.scrollOffset -= 3
			if m.scrollOffset < 0 {
				m.scrollOffset = 0
			}
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) applyOpenedThread(msg threadOpenedMsg) tea.Cmd {
	m.qIdx = 0
	m.qInput = ""
	m.qAnswers = nil
	if msg.threadID != m.threadID {
		m.attachments = nil
	}
	m.threadID = msg.threadID
	m.agentID = msg.agent
	m.workspace = msg.workspace
	m.modelID = msg.model
	m.mode = msg.mode
	m.availableModes = slices.Clone(msg.availableModes)
	m.planMode = strings.EqualFold(msg.mode, "plan")
	m.messages = msg.messages
	m.activeTurn = msg.activeTurn
	m.pendingTurn = false
	m.historySeq = msg.historySeq
	m.models = msg.models
	m.slashCmds = msg.slashCmds
	m.scrollOffset = 0
	clear(m.streamed)
	clear(m.overlap)
	clear(m.historyUsers)
	clear(m.historyAsst)
	for _, cm := range msg.messages {
		if cm.ID != "" && cm.Role == "user" {
			m.historyUsers[cm.ID] = true
		}
		if cm.ID != "" && cm.Role == "assistant" {
			m.historyAsst[cm.ID] = cm.Text
		}
	}
	for _, d := range msg.decisions {
		if !m.knownDecs[d.ID] {
			m.knownDecs[d.ID] = true
			m.allDecisions = append(m.allDecisions, d)
		}
	}
	m.syncVisibleDecisions()
	if m.activeTurn != "" {
		if m.turnStartedAt.IsZero() {
			m.turnStartedAt = time.Now()
		}
		return m.ensureSpinnerCmd()
	}
	if !m.isBusy() {
		m.turnStartedAt = time.Time{}
		m.spinnerOn = false
	}
	return nil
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
	accent := activeAccent(m.planMode)

	if m.overlay != OverlayNone {
		modal := renderModalOverlay(m.overlayTitle(), m.ovFilter, m.activeOverlayOptions(), m.ovSelected, w, h, accent)
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)
	}

	if m.threadID == "" {
		return m.renderHomeView(w, h, accent)
	}

	// Strict 2-column layout when sidebar is open so prompt card never crosses under sidebar divider.
	sideW := m.sidebarWidth()
	mainW := w - sideW
	if mainW < 24 {
		sideW = 0
		mainW = w
	}

	// 1. Borderless compact top bar (mainW wide).
	titleText := hubclient.SanitizeTerminalText(m.activeSessionTitle())
	agentInfo := m.findAgent(m.agentID)
	agentBadge := hubclient.SanitizeTerminalText(firstNonEmpty(agentInfo.Label, m.agentID, "agent"))
	modelName := modelDisplayName(m.modelID, m.models)
	if modelName != "" {
		agentBadge += " · " + modelName
	}
	if m.planMode {
		agentBadge += " · PLAN"
	}
	connLabel := "●"
	connFg := colorGreen
	if !m.connected {
		connLabel = "● reconnecting"
		connFg = colorYellow
	}
	detailLabel := strings.ToUpper(string(m.detail))
	rightHead := lipgloss.NewStyle().Foreground(colorOverlay0).Render(agentBadge+"  ") +
		lipgloss.NewStyle().Foreground(colorMauve).Render(detailLabel+"  ") +
		lipgloss.NewStyle().Foreground(connFg).Render(connLabel)
	availTitle := mainW - lipgloss.Width(rightHead) - 12
	if availTitle < 8 {
		availTitle = 8
	}
	leftHead := badgePill("modex", colorCrust, accent) + " " +
		lipgloss.NewStyle().Foreground(colorText).Bold(true).Render(ansi.Truncate(titleText, availTitle, "…"))
	spacerW := mainW - lipgloss.Width(leftHead) - lipgloss.Width(rightHead) - 4
	if spacerW < 1 {
		spacerW = 1
	}
	header := lipgloss.NewStyle().Width(mainW).Padding(0, 2).Render(
		ansi.Truncate(leftHead+strings.Repeat(" ", spacerW)+rightHead, mainW-4, "…"),
	)

	// 2. Bottom block inside mainW: optional spinner/activity bar, popups, roomy composer, footer.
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
	if activity := m.renderActivityLine(cardW, accent); activity != "" {
		bottomParts = append(bottomParts, leftMargin+activity)
	}
	if len(m.decisions) > 0 {
		bottomParts = append(bottomParts, indentBlock(renderDecisionBanner(&m.decisions[0], m.qIdx, m.qInput, cardW, accent)))
	} else if q, _, _, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
		var opts []PickerOption
		for _, f := range m.atFiles {
			opts = append(opts, PickerOption{Title: "@" + f.RelativePath})
		}
		bottomParts = append(bottomParts, indentBlock(renderInlinePopup("Files", opts, m.atSelected, cardW, accent)))
	} else if _, _, _, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
		var opts []PickerOption
		for _, s := range m.slashMatches {
			opts = append(opts, PickerOption{Title: "/" + s.Name, Subtitle: s.Description})
		}
		bottomParts = append(bottomParts, indentBlock(renderInlinePopup("Commands", opts, m.slashSel, cardW, accent)))
	}

	placeholder := "Ask anything · Ctrl+V paste img · @ file · / command · Ctrl+P palette"
	if m.activeTurn != "" {
		placeholder = "Turn running · type to steer or Esc to stop"
	}
	compView := m.comp.View(cardW, m.focus == FocusComposer, m.planMode, placeholder, m.attachments, m.buildComposerMeta(false))
	bottomParts = append(bottomParts, indentBlock(compView))

	wsFooter := shortenHome(m.workspace)
	if br := m.activeBranch(); br != "" {
		wsFooter += ":" + br
	}
	hintRight := "ctrl+p palette · ctrl+b sidebar · ctrl+d vibe/tech · ctrl+v paste"
	if m.toast != "" {
		hintRight = hubclient.SanitizeTerminalText(m.toast)
	} else if m.connErr != "" && !m.connected {
		hintRight = hubclient.SanitizeTerminalText(m.connErr)
	}
	footInnerW := mainW - 4
	if footInnerW < 12 {
		footInnerW = 12
	}
	footLeftSpan := lipgloss.NewStyle().Foreground(colorOverlay0).Render(ansi.Truncate(wsFooter, footInnerW/2, "…"))
	availRight := footInnerW - lipgloss.Width(footLeftSpan) - 2
	var footerText string
	if availRight >= 12 {
		footRightSpan := lipgloss.NewStyle().Foreground(colorOverlay0).Render(ansi.Truncate(hintRight, availRight, "…"))
		gap := footInnerW - lipgloss.Width(footLeftSpan) - lipgloss.Width(footRightSpan)
		if gap < 1 {
			gap = 1
		}
		footerText = footLeftSpan + strings.Repeat(" ", gap) + footRightSpan
	} else {
		footerText = lipgloss.NewStyle().Foreground(colorOverlay0).Render(ansi.Truncate(hintRight, footInnerW, "…"))
	}
	footer := lipgloss.NewStyle().Width(mainW).Padding(0, 2).Render(footerText)

	bottomBlock := strings.Join(append(bottomParts, footer), "\n")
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
	mainPane := lipgloss.NewStyle().Width(mainW).Height(bodyH).Padding(0, 2).Render(transcript)
	leftCol := lipgloss.JoinVertical(lipgloss.Left, header, mainPane, bottomBlock)

	if sideW > 0 {
		sideH := lipgloss.Height(leftCol)
		if sideH < h {
			sideH = h
		}
		sidebar := renderSidebar(m, sideW, sideH)
		return lipgloss.JoinHorizontal(lipgloss.Top, leftCol, sidebar)
	}
	return leftCol
}

func (m *Model) renderHomeView(w, h int, accent lipgloss.Color) string {
	cardW := w - 6
	if cardW > 82 {
		cardW = 82
	}
	if cardW < 36 {
		cardW = w - 2
	}
	if cardW < 24 {
		cardW = 24
	}

	var stack []string
	wordmark := lipgloss.NewStyle().Width(cardW).Align(lipgloss.Center).Render(modexWordmark(accent))
	stack = append(stack, wordmark, "")

	if q, _, _, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
		var opts []PickerOption
		for _, f := range m.atFiles {
			opts = append(opts, PickerOption{Title: "@" + f.RelativePath})
		}
		stack = append(stack, renderInlinePopup("Files", opts, m.atSelected, cardW, accent))
	} else if _, _, _, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
		var opts []PickerOption
		for _, s := range m.slashMatches {
			opts = append(opts, PickerOption{Title: "/" + s.Name, Subtitle: s.Description})
		}
		stack = append(stack, renderInlinePopup("Commands", opts, m.slashSel, cardW, accent))
	}

	placeholder := "Ask anything · Ctrl+V paste img · @ file · / command"
	if m.pendingTurn {
		placeholder = "Starting session…"
	}
	compCard := m.comp.View(cardW, m.focus == FocusComposer, m.planMode, placeholder, m.attachments, m.buildComposerMeta(true))
	stack = append(stack, compCard)

	wsShort := shortenHome(m.workspace)
	if br := m.activeBranch(); br != "" {
		wsShort += ":" + br
	}
	rightInfo := "ctrl+p commands · /model"
	if len(m.sessions) > 0 {
		rightInfo = fmt.Sprintf("ctrl+p commands · /sessions (%d)", len(m.sessions))
	}
	leftInfoSpan := lipgloss.NewStyle().Foreground(colorSubtext).Render(ansi.Truncate(wsShort, cardW/2, "…"))
	rightInfoSpan := lipgloss.NewStyle().Foreground(colorOverlay0).Render(rightInfo)
	infoGap := cardW - lipgloss.Width(leftInfoSpan) - lipgloss.Width(rightInfoSpan)
	var infoRow string
	if infoGap >= 2 {
		infoRow = leftInfoSpan + strings.Repeat(" ", infoGap) + rightInfoSpan
	} else {
		infoRow = ansi.Truncate(wsShort+" · "+rightInfo, cardW, "…")
	}
	stack = append(stack, "", lipgloss.NewStyle().Width(cardW).Render(infoRow))

	bodyH := h - 1
	if bodyH < 8 {
		bodyH = 8
	}
	centerBody := lipgloss.Place(w, bodyH, lipgloss.Center, lipgloss.Center, strings.Join(stack, "\n"))

	connDot := lipgloss.NewStyle().Foreground(colorGreen).Render("● synced")
	if !m.connected {
		connDot = lipgloss.NewStyle().Foreground(colorYellow).Render("● reconnecting")
	} else if m.pendingTurn {
		frame := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
		connDot = lipgloss.NewStyle().Foreground(accent).Render(frame + " starting session…")
	}
	footRight := "ctrl+v paste img · shift+tab agent · ctrl+d vibe/tech · ctrl+b sidebar"
	if m.toast != "" {
		footRight = hubclient.SanitizeTerminalText(m.toast)
	} else if m.connErr != "" && !m.connected {
		footRight = hubclient.SanitizeTerminalText(m.connErr)
	}
	footInner := w - 4
	if footInner < 12 {
		footInner = 12
	}
	footRightStyled := lipgloss.NewStyle().Foreground(colorOverlay0).Render(ansi.Truncate(footRight, footInner-lipgloss.Width(connDot)-2, "…"))
	fGap := footInner - lipgloss.Width(connDot) - lipgloss.Width(footRightStyled)
	if fGap < 1 {
		fGap = 1
	}
	footer := lipgloss.NewStyle().Width(w).Padding(0, 2).Render(connDot + strings.Repeat(" ", fGap) + footRightStyled)

	return lipgloss.JoinVertical(lipgloss.Left, centerBody, footer)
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
	default:
		return ""
	}
}

func (m *Model) renderActivityLine(width int, accent lipgloss.Color) string {
	if !m.isBusy() {
		return ""
	}
	frame := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	status := "Thinking…"
	if tl := m.runningToolTitle(); tl != "" {
		status = "Running: " + tl
	} else if m.pendingTurn && m.activeTurn == "" {
		status = "Sending prompt…"
	}
	elapsed := ""
	if !m.turnStartedAt.IsZero() {
		secs := time.Since(m.turnStartedAt).Seconds()
		if secs < 0 {
			secs = 0
		}
		elapsed = fmt.Sprintf("  %.1fs", secs)
	}
	stopHint := "  ·  esc stop"
	left := lipgloss.NewStyle().Foreground(accent).Bold(true).Render(frame) + " " +
		lipgloss.NewStyle().Foreground(colorText).Render(ansi.Truncate(status, width-len(elapsed)-len(stopHint)-4, "…")) +
		lipgloss.NewStyle().Foreground(colorOverlay0).Render(elapsed+stopHint)
	return ansi.Truncate(left, width, "…")
}

func (m *Model) renderTranscript(width, height int, accent lipgloss.Color) string {
	if width < 12 {
		width = 12
	}
	if len(m.messages) == 0 {
		welcome := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Ready to collaborate") + "\n\n" +
			lipgloss.NewStyle().Foreground(colorSubtext).Render("Type a prompt below to start this thread.\nUse Ctrl+P for commands, Shift+Tab for Plan mode, Ctrl+V to paste images.")
		return lipgloss.Place(width, height, lipgloss.Left, lipgloss.Center, ansi.Wordwrap(welcome, width, ""))
	}

	var allLines []string
	for _, cm := range m.messages {
		switch cm.Role {
		case "user":
			cardW := width - 2
			if cardW < 14 {
				cardW = width
			}
			bodyW := cardW - 2
			innerW := bodyW - 2
			if innerW < 8 {
				innerW = 8
			}
			bar := lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Render("┃ ")
			rowStyle := lipgloss.NewStyle().Foreground(colorText).Background(colorSurface0).Width(bodyW).Padding(0, 1)
			blankRow := bar + rowStyle.Render("")
			allLines = append(allLines, blankRow)
			if len(cm.Attachments) > 0 {
				chipStyle := lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Bold(true)
				space := lipgloss.NewStyle().Background(colorSurface0).Render(" ")
				var chips []string
				for idx := range cm.Attachments {
					chips = append(chips, chipStyle.Render("["+attachmentDisplayLabel(cm.Attachments, idx)+"]"))
				}
				attLine := strings.Join(chips, space)
				for _, part := range wrapLinesStrict(attLine, innerW) {
					allLines = append(allLines, bar+rowStyle.Render(part))
				}
			}
			if strings.TrimSpace(cm.Text) != "" {
				safe := lipgloss.NewStyle().Foreground(colorText).Background(colorSurface0).Render(hubclient.SanitizeTerminalText(cm.Text))
				for _, part := range wrapLinesStrict(safe, innerW) {
					allLines = append(allLines, bar+rowStyle.Render(part))
				}
			}
			allLines = append(allLines, blankRow)
		case "assistant":
			if len(cm.Tools) > 0 {
				if m.detail == DetailVibe {
					runningTitle := ""
					failedCount := 0
					for _, tl := range cm.Tools {
						if tl.Status == "running" {
							runningTitle = tl.Title
						} else if tl.Status == "failed" {
							failedCount++
						}
					}
					noun := "steps"
					if len(cm.Tools) == 1 {
						noun = "step"
					}
					var summary string
					if runningTitle != "" {
						frame := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
						summary = lipgloss.NewStyle().Foreground(accent).Render(frame) + " " +
							lipgloss.NewStyle().Foreground(colorSubtext).Render(ansi.Truncate(runningTitle, width-16, "…")) +
							lipgloss.NewStyle().Foreground(colorOverlay0).Render(fmt.Sprintf(" · %d %s", len(cm.Tools), noun))
					} else if failedCount > 0 {
						summary = lipgloss.NewStyle().Foreground(colorRed).Render("✗") + " " +
							lipgloss.NewStyle().Foreground(colorRed).Render(fmt.Sprintf("%d %s · %d failed", len(cm.Tools), noun, failedCount))
					} else {
						summary = lipgloss.NewStyle().Foreground(colorGreen).Render("✓") + " " +
							lipgloss.NewStyle().Foreground(colorOverlay0).Render(fmt.Sprintf("%d %s completed", len(cm.Tools), noun))
					}
					allLines = append(allLines, ansi.Truncate(summary, width, "…"))
				} else {
					for _, tl := range cm.Tools {
						var glyph string
						titleFg := colorSubtext
						switch tl.Status {
						case "running":
							glyph = lipgloss.NewStyle().Foreground(accent).Render(spinnerFrames[m.spinnerIdx%len(spinnerFrames)])
							titleFg = colorText
						case "failed":
							glyph = lipgloss.NewStyle().Foreground(colorRed).Render("✗")
							titleFg = colorRed
						default:
							glyph = lipgloss.NewStyle().Foreground(colorGreen).Render("✓")
						}
						prefix := ""
						switch tl.Kind {
						case "command":
							prefix = "$ "
						case "file":
							prefix = "edit "
						}
						exitSuffix := ""
						if tl.ExitCode != nil && *tl.ExitCode != 0 {
							exitSuffix = lipgloss.NewStyle().Foreground(colorRed).Render(fmt.Sprintf(" (exit %d)", *tl.ExitCode))
						}
						titleMax := width - 6 - len(prefix)
						if exitSuffix != "" {
							titleMax -= 10
						}
						if titleMax < 8 {
							titleMax = 8
						}
						line := "  " + glyph + " " + lipgloss.NewStyle().Foreground(titleFg).Render(prefix+ansi.Truncate(tl.Title, titleMax, "…")) + exitSuffix
						allLines = append(allLines, ansi.Truncate(line, width, "…"))
					}
				}
				if strings.TrimSpace(cm.Text) != "" {
					allLines = append(allLines, "")
				}
			}
			if strings.TrimSpace(cm.Text) != "" {
				rendered := renderMarkdown(cm.Text, width, accent)
				allLines = append(allLines, strings.Split(rendered, "\n")...)
			}
		case "error":
			for _, part := range wrapLinesStrict("! "+hubclient.SanitizeTerminalText(cm.Text), width) {
				allLines = append(allLines, lipgloss.NewStyle().Foreground(colorRed).Render(part))
			}
		default:
			for _, part := range wrapLinesStrict("· "+hubclient.SanitizeTerminalText(cm.Text), width) {
				allLines = append(allLines, lipgloss.NewStyle().Foreground(colorSubtext).Render(part))
			}
		}
		allLines = append(allLines, "")
	}

	visible, clamped := clampLines(allLines, m.scrollOffset, height)
	m.scrollOffset = clamped
	return strings.Join(visible, "\n")
}

func (m *Model) isBusy() bool {
	return m.activeTurn != "" || m.pendingTurn || m.hasRunningTool()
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
	m.modelID = ""
	m.models = nil
	return next, m.loadModelsCmd(next.ID)
}

func (m *Model) resetToHome() tea.Cmd {
	m.openGen++
	m.threadID = ""
	m.activeTurn = ""
	m.pendingTurn = false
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
	clear(m.knownDecs)
	m.scrollOffset = 0
	ag := m.homeLaunchAgent()
	if ag.ID != "" {
		m.agentID = ag.ID
	}
	m.modelID = ""
	m.models = nil
	m.mode = "default"
	m.availableModes = nil
	m.planMode = false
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

func (m *Model) buildComposerMeta(isHome bool) composerMeta {
	ag := m.findAgent(m.agentID)
	agentLabel := firstNonEmpty(ag.Label, m.agentID, "Select agent")
	modelLabel := modelDisplayName(m.modelID, m.models)
	if modelLabel == "" {
		if def := defaultModelID(m.models); def != "" {
			modelLabel = modelDisplayName(def, m.models)
		}
	}
	modeLabel := "Default"
	if m.planMode {
		modeLabel = "Plan"
	} else if strings.TrimSpace(m.mode) != "" && !strings.EqualFold(m.mode, "default") {
		modeLabel = m.mode
	}
	rightHint := "shift+tab mode · ctrl+p palette"
	if isHome {
		rightHint = "shift+tab agent · /model"
	}
	return composerMeta{
		AgentLabel: agentLabel,
		ModelLabel: modelLabel,
		ModeLabel:  modeLabel,
		PlanMode:   m.planMode,
		RightHint:  rightHint,
	}
}

func (m *Model) findAgent(id string) AgentInfo {
	for _, a := range m.agents {
		if a.ID == id {
			return a
		}
	}
	return AgentInfo{ID: id, Label: id}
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
	w := m.width / 4
	if w < 28 {
		w = 28
	}
	if w > 38 {
		w = 38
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
