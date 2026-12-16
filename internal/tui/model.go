package tui

import (
	"context"
	"encoding/base64"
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
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

// Model implements the OpenCode-inspired borderless Modex TUI cockpit.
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
	agentID     string
	threadID    string
	modelID     string
	mode        string
	planMode    bool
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

	term     TerminalState
	toast    string
	quitting bool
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
		sidebarOpen:  true,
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
		if m.term.Open && m.hub != nil && m.term.ActiveID != "" {
			cols, rows := m.ptySize()
			if cols != m.term.LastCols || rows != m.term.LastRows {
				m.term.LastCols, m.term.LastRows = cols, rows
				return m, m.resizeTermCmd(m.term.ActiveID, cols, rows)
			}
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
			m.cursor = ready.Cursor
			m.activeTurn = ""
			m.pendingTurn = false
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
		m.term.Terms = msg.terms
		if m.term.ActiveID == "" {
			for _, t := range msg.terms {
				if t.Status == "running" {
					m.term.ActiveID = t.TermID
					m.term.Status = t.Status
					break
				}
			}
		}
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
			if m.agentID != "" {
				return m, m.openThreadCmd(m.findAgent(m.agentID), "", m.workspace, true)
			}
			if len(m.sessions) > 0 {
				first := m.sessions[0]
				return m, m.openThreadCmd(m.findAgent(first.Agent), first.ID, first.Workspace, false)
			}
			if len(m.readyAgents()) > 0 {
				m.overlay = OverlayAgentPicker
				m.ovSelected = 0
				m.ovFilter = ""
			}
		}
		return m, nil

	case threadOpenedMsg:
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.err != nil {
			m.appendSystemMsg("Error opening session: "+msg.err.Error(), true)
			return m, nil
		}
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
		return m, nil

	case modelsLoadedMsg:
		if msg.err == nil && msg.agent == m.agentID {
			m.models = msg.models
		}
		return m, nil

	case workspaceFilesMsg:
		if msg.err == nil && msg.query == m.atQuery {
			m.atFiles = msg.files
			m.atSelected = 0
		}
		return m, nil

	case termOpenedMsg:
		if msg.err != nil {
			m.term.Open = false
			m.focus = FocusComposer
			m.appendSystemMsg("PTY error: "+msg.err.Error(), true)
			return m, nil
		}
		m.term.Open = true
		m.term.ActiveID = msg.info.TermID
		m.term.Status = msg.read.Status
		if m.term.Status == "" {
			m.term.Status = msg.info.Status
		}
		if msg.read.DataB64 != "" {
			if b, err := base64.StdEncoding.DecodeString(msg.read.DataB64); err == nil {
				m.term.Scrollback = string(b)
			}
		}
		m.term.Offset = msg.read.NextOffset
		m.focus = FocusTerminal
		return m, m.bootstrapCmd()

	case termCatchUpMsg:
		if msg.err == nil && msg.read.TermID == m.term.ActiveID {
			if msg.read.DataB64 != "" {
				if b, err := base64.StdEncoding.DecodeString(msg.read.DataB64); err == nil {
					m.term.Scrollback += string(b)
					if len(m.term.Scrollback) > ptybroker.RingBufferBytes {
						m.term.Scrollback = m.term.Scrollback[len(m.term.Scrollback)-ptybroker.RingBufferBytes:]
					}
				}
			}
			if msg.read.NextOffset > m.term.Offset {
				m.term.Offset = msg.read.NextOffset
			}
			if msg.read.Status != "" {
				m.term.Status = msg.read.Status
			}
		}
		return m, nil

	case modeUpdatedMsg:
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
			if m.focus == FocusTerminal && m.term.Open && m.term.ActiveID != "" && m.hub != nil {
				return m, m.writeTermCmd(m.term.ActiveID, []byte(msg.text))
			}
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

	// 1. Borderless top status strip.
	wsLabel := hubclient.SanitizeTerminalText(filepath.Base(m.workspace))
	agentBadge := hubclient.SanitizeTerminalText(firstNonEmpty(m.agentID, "no agent"))
	if m.planMode {
		agentBadge += " · PLAN"
	}
	connLabel := "● synced"
	connFg := colorGreen
	if !m.connected {
		connLabel = "● reconnecting"
		connFg = colorYellow
	}
	detailLabel := strings.ToUpper(string(m.detail))
	leftHead := badgePill("modex", colorCrust, accent) +
		lipgloss.NewStyle().Background(colorMantle).Foreground(colorText).Render(" ") +
		lipgloss.NewStyle().Background(colorMantle).Foreground(colorText).Bold(true).Render(wsLabel) +
		lipgloss.NewStyle().Background(colorMantle).Foreground(colorSubtext).Render("  "+agentBadge) +
		lipgloss.NewStyle().Background(colorMantle).Foreground(colorOverlay0).Render("  "+hubclient.SanitizeTerminalText(m.modelID))
	rightHead := lipgloss.NewStyle().Background(colorMantle).Foreground(colorMauve).Render(detailLabel) +
		lipgloss.NewStyle().Background(colorMantle).Foreground(connFg).Render("  "+connLabel)
	spacerW := w - lipgloss.Width(leftHead) - lipgloss.Width(rightHead) - 2
	if spacerW < 1 {
		spacerW = 1
	}
	spacer := lipgloss.NewStyle().Background(colorMantle).Render(strings.Repeat(" ", spacerW))
	header := lipgloss.NewStyle().Background(colorMantle).Width(w).Padding(0, 1).Render(
		ansi.Truncate(leftHead+spacer+rightHead, w-2, "…"),
	)

	if m.overlay != OverlayNone {
		modal := renderModalOverlay(m.overlayTitle(), m.ovFilter, m.activeOverlayOptions(), m.ovSelected, w, h, accent)
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal, lipgloss.WithWhitespaceBackground(colorBase))
	}

	// 2. Compute bottom sections (decision banner / autocomplete popup / composer / PTY drawer / footer).
	var bottomParts []string
	if len(m.decisions) > 0 {
		bottomParts = append(bottomParts, renderDecisionBanner(&m.decisions[0], m.qIdx, m.qInput, w, accent))
	} else if q, _, _, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
		var opts []PickerOption
		for _, f := range m.atFiles {
			opts = append(opts, PickerOption{Title: "@" + f.RelativePath})
		}
		bottomParts = append(bottomParts, renderInlinePopup("Files", opts, m.atSelected, w, accent))
	} else if _, _, _, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
		var opts []PickerOption
		for _, s := range m.slashMatches {
			opts = append(opts, PickerOption{Title: "/" + s.Name, Subtitle: s.Description})
		}
		bottomParts = append(bottomParts, renderInlinePopup("Commands", opts, m.slashSel, w, accent))
	}

	placeholder := "Ask anything · Ctrl+V paste img · @ file · / command · Ctrl+P palette"
	if m.activeTurn != "" {
		placeholder = "Turn running · type to steer or Esc to stop"
	}
	bottomParts = append(bottomParts, m.comp.View(w, m.focus == FocusComposer, m.planMode, placeholder, m.attachments))

	if m.term.Open {
		drawerH := h / 3
		if drawerH < 6 {
			drawerH = 6
		}
		bottomParts = append(bottomParts, renderPTYDrawer(m.term, w, drawerH, m.focus == FocusTerminal, accent))
	}

	hintText := "Ctrl+P/K palette · Ctrl+V paste img · Ctrl+D vibe/tech · Ctrl+B sidebar · Ctrl+T terminal · Ctrl+Y copy"
	if m.toast != "" {
		hintText = hubclient.SanitizeTerminalText(m.toast)
	} else if m.connErr != "" && !m.connected {
		hintText = hubclient.SanitizeTerminalText(m.connErr)
	}
	footer := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorBase).Width(w).Padding(0, 1).Render(ansi.Truncate(hintText, w-2, "…"))
	bottomBlock := strings.Join(append(bottomParts, footer), "\n")
	bottomH := lipgloss.Height(bottomBlock)

	bodyH := h - lipgloss.Height(header) - bottomH
	if bodyH < 3 {
		bodyH = 3
	}

	sideW := m.sidebarWidth()
	mainW := w - sideW
	if mainW < 24 {
		sideW = 0
		mainW = w
	}

	transcript := m.renderTranscript(mainW-2, bodyH, accent)
	mainPane := lipgloss.NewStyle().Background(colorBase).Width(mainW).Height(bodyH).Padding(0, 1).Render(transcript)
	middle := mainPane
	if sideW > 0 {
		sidebar := renderSidebar(m, sideW, bodyH)
		middle = lipgloss.JoinHorizontal(lipgloss.Top, mainPane, sidebar)
	}

	return lipgloss.JoinVertical(lipgloss.Left, header, middle, bottomBlock)
}

func (m *Model) overlayTitle() string {
	switch m.overlay {
	case OverlayPalette:
		return "Command Palette"
	case OverlayAgentPicker:
		return "New Chat — Choose Agent Runtime"
	case OverlaySessionPicker:
		return "Switch Conversation"
	case OverlayModelPicker:
		return "Select Model"
	case OverlayModePicker:
		return "Select Mode"
	default:
		return ""
	}
}

func (m *Model) renderTranscript(width, height int, accent lipgloss.Color) string {
	if width < 12 {
		width = 12
	}
	if len(m.messages) == 0 {
		welcome := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Modex TUI Cockpit") + "\n\n" +
			lipgloss.NewStyle().Foreground(colorSubtext).Render("Borderless Catppuccin Mocha workspace synced live with modex-host & Android.\nType a prompt below, press Ctrl+K for commands, or Ctrl+T for a persistent host shell.")
		return lipgloss.Place(width, height, lipgloss.Left, lipgloss.Center, ansi.Wordwrap(welcome, width, ""))
	}

	var allLines []string
	for _, cm := range m.messages {
		switch cm.Role {
		case "user":
			bar := lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Render("┃ ")
			rowStyle := lipgloss.NewStyle().Foreground(colorText).Background(colorSurface0).Width(width - 2)
			if len(cm.Attachments) > 0 {
				var chips []string
				for _, a := range cm.Attachments {
					tag := "file"
					if a.Kind == "image" {
						tag = "img"
					}
					chips = append(chips, fmt.Sprintf("[%s: %s]", tag, hubclient.SanitizeTerminalText(a.Name)))
				}
				attLine := ansi.Wordwrap(strings.Join(chips, " "), width-3, "")
				for _, part := range strings.Split(attLine, "\n") {
					allLines = append(allLines, bar+lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Width(width-2).Render(part))
				}
			}
			if strings.TrimSpace(cm.Text) != "" {
				wrapped := ansi.Wordwrap(hubclient.SanitizeTerminalText(cm.Text), width-3, "")
				for _, part := range strings.Split(wrapped, "\n") {
					allLines = append(allLines, bar+rowStyle.Render(part))
				}
			}
		case "assistant":
			if len(cm.Tools) > 0 {
				if m.detail == DetailVibe {
					running := ""
					for _, tl := range cm.Tools {
						if tl.Status == "running" {
							running = tl.Title
						}
					}
					summary := fmt.Sprintf("• %d tool call(s)", len(cm.Tools))
					if running != "" {
						summary += " · running: " + running
					}
					allLines = append(allLines, lipgloss.NewStyle().Foreground(colorOverlay0).Render(ansi.Truncate(summary, width, "…")))
				} else {
					for _, tl := range cm.Tools {
						col := statusColor(tl.Status)
						line := fmt.Sprintf("  [%s] %s (%s)", tl.Kind, tl.Title, tl.Status)
						if tl.ExitCode != nil && *tl.ExitCode != 0 {
							line += fmt.Sprintf(" exit=%d", *tl.ExitCode)
						}
						allLines = append(allLines, lipgloss.NewStyle().Foreground(col).Render(ansi.Truncate(line, width, "…")))
					}
				}
			}
			if strings.TrimSpace(cm.Text) != "" {
				rendered := renderMarkdown(cm.Text, width, accent)
				allLines = append(allLines, strings.Split(rendered, "\n")...)
			}
		case "error":
			allLines = append(allLines, lipgloss.NewStyle().Foreground(colorRed).Render(ansi.Wordwrap("! "+cm.Text, width, "")))
		default:
			allLines = append(allLines, lipgloss.NewStyle().Foreground(colorSubtext).Render(ansi.Wordwrap("· "+cm.Text, width, "")))
		}
		allLines = append(allLines, "")
	}

	visible, clamped := clampLines(allLines, m.scrollOffset, height)
	m.scrollOffset = clamped
	return strings.Join(visible, "\n")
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

func (m *Model) ptySize() (int, int) {
	cols := m.width - 4
	if m.sidebarOpen && m.width >= 104 {
		cols = (m.width - m.sidebarWidth()) - 4
	}
	if cols < 40 {
		cols = 40
	}
	rows := m.height/3 - 2
	if rows < 6 {
		rows = 6
	}
	return cols, rows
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
