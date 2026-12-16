package tui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	backoff   time.Duration
	cursor    uint64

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
	qIdx       int
	qInput     string

	term   TerminalState
	toast  string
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
		if m.width < 104 && !m.opts.InTmux && m.sidebarOpen && m.scrollOffset == 0 && len(m.messages) == 0 {
			m.sidebarOpen = false
		}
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
			if strings.Contains(m.connErr, "instance changed") {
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
			m.toast = "Reconnected to reloaded modex-host (" + m.instance + ")"
		}
		cmds := []tea.Cmd{listenHubCmd(m.hub), m.bootstrapCmd()}
		if m.threadID != "" {
			cmds = append(cmds, m.openThreadCmd(m.findAgent(m.agentID), m.threadID, m.workspace, false))
		}
		return m, tea.Batch(cmds...)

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
		if len(msg.terms) > 0 && m.term.ActiveID == "" {
			m.term.ActiveID = msg.terms[0].TermID
			m.term.Status = msg.terms[0].Status
		}
		if m.threadID == "" {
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
		if msg.err != nil {
			m.appendSystemMsg("Error opening session: "+msg.err.Error(), true)
			return m, nil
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
		if msg.text != "" {
			m.appendSystemMsg(msg.text, msg.isError)
		} else if msg.title != "" {
			m.toast = msg.title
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

func (m *Model) handleHubEvent(ev supervisor.HubEvent) tea.Cmd {
	switch ev.Event {
	case "worker/updated":
		var p struct {
			Worker worker.Record `json:"worker"`
		}
		if json.Unmarshal(ev.Params, &p) == nil && p.Worker.ID != "" {
			replaced := false
			for i := range m.workers {
				if m.workers[i].ID == p.Worker.ID {
					m.workers[i] = p.Worker
					replaced = true
					break
				}
			}
			if !replaced {
				m.workers = append([]worker.Record{p.Worker}, m.workers...)
			}
		}
		return nil

	case "worktrees/updated":
		return m.refreshWorktreesCmd()

	case "term/created":
		var p struct {
			Term ptybroker.SessionInfo `json:"term"`
		}
		if json.Unmarshal(ev.Params, &p) == nil && p.Term.TermID != "" {
			m.term.Terms = append([]ptybroker.SessionInfo{p.Term}, m.term.Terms...)
		}
		return nil

	case "term/output":
		var p struct {
			TermID     string `json:"term_id"`
			Offset     uint64 `json:"offset"`
			NextOffset uint64 `json:"next_offset"`
			DataB64    string `json:"data_b64"`
		}
		if json.Unmarshal(ev.Params, &p) != nil || p.TermID != m.term.ActiveID {
			return nil
		}
		if p.NextOffset <= m.term.Offset {
			return nil
		}
		if p.Offset > m.term.Offset {
			return m.catchUpTermCmd(p.TermID, m.term.Offset)
		}
		if b, err := base64.StdEncoding.DecodeString(p.DataB64); err == nil {
			skip := int(m.term.Offset - p.Offset)
			if skip < len(b) {
				m.term.Scrollback += string(b[skip:])
				if len(m.term.Scrollback) > ptybroker.RingBufferBytes {
					m.term.Scrollback = m.term.Scrollback[len(m.term.Scrollback)-ptybroker.RingBufferBytes:]
				}
			}
		}
		m.term.Offset = p.NextOffset
		return nil

	case "term/exited":
		var p struct {
			TermID string `json:"term_id"`
		}
		if json.Unmarshal(ev.Params, &p) == nil && p.TermID == m.term.ActiveID {
			m.term.Status = "exited"
			return m.catchUpTermCmd(p.TermID, m.term.Offset)
		}
		return nil

	case "term/closed":
		var p struct {
			TermID string `json:"term_id"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			filtered := m.term.Terms[:0]
			for _, t := range m.term.Terms {
				if t.TermID != p.TermID {
					filtered = append(filtered, t)
				}
			}
			m.term.Terms = filtered
			if p.TermID == m.term.ActiveID {
				m.term.ActiveID = ""
				m.term.Status = "closed"
			}
		}
		return nil

	case "decision/required":
		if d, ok := parseDecisionEvent(ev.Params); ok {
			if !m.knownDecs[d.ID] {
				m.knownDecs[d.ID] = true
				m.allDecisions = append(m.allDecisions, d)
				m.syncVisibleDecisions()
			}
		}
		return nil

	case "decision/resolved":
		var p struct {
			DecisionID string `json:"decision_id"`
		}
		if json.Unmarshal(ev.Params, &p) == nil && p.DecisionID != "" {
			m.removeDecision(p.DecisionID)
		}
		return nil

	case "decision/reset":
		m.decisions = nil
		m.allDecisions = nil
		clear(m.knownDecs)
		m.qIdx = 0
		m.qInput = ""
		return nil
	}

	var p struct {
		ThreadID string `json:"threadId"`
		Thread   string `json:"thread_id"`
		TurnID   string `json:"turnId"`
		ItemID   string `json:"itemId"`
		Delta    string `json:"delta"`
		Turn     struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
		Item struct {
			ID       string `json:"id"`
			Text     string `json:"text"`
			Type     string `json:"type"`
			Command  string `json:"command"`
			ExitCode *int   `json:"exitCode"`
			Changes  []struct {
				Path string `json:"path"`
			} `json:"changes"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"item"`
	}
	if json.Unmarshal(ev.Params, &p) != nil {
		return nil
	}
	tid := firstNonEmpty(p.ThreadID, p.Thread)
	if m.threadID != "" && tid != "" && tid != m.threadID {
		return nil
	}

	switch ev.Event {
	case "turn/started":
		m.pendingTurn = false
		m.activeTurn = firstNonEmpty(p.Turn.ID, p.TurnID)
	case "item/agentMessage/delta":
		delta := p.Delta
		if ev.Seq > 0 && ev.Seq <= m.historySeq && p.ItemID != "" {
			hist := m.historyAsst[p.ItemID]
			used := m.overlap[p.ItemID]
			if used < len(hist) && strings.HasPrefix(hist[used:], delta) {
				m.overlap[p.ItemID] += len(delta)
				delta = ""
			} else if used < len(hist) && strings.HasPrefix(delta, hist[used:]) {
				delta = delta[len(hist)-used:]
				m.overlap[p.ItemID] = len(hist)
			} else {
				m.overlap[p.ItemID] = len(hist)
			}
		}
		if delta != "" {
			if p.ItemID != "" {
				if m.streamed[p.ItemID] == nil {
					m.streamed[p.ItemID] = new(strings.Builder)
				}
				m.streamed[p.ItemID].WriteString(delta)
			}
			m.appendAssistantDelta(p.ItemID, delta)
		}
	case "item/started":
		switch p.Item.Type {
		case "commandExecution":
			m.appendToolEvent(ToolEvent{
				ID:     p.Item.ID,
				Kind:   "command",
				Title:  hubclient.SanitizeTerminalText(strings.TrimSpace(p.Item.Command)),
				Status: "running",
			})
		case "fileChange":
			var paths []string
			for _, ch := range p.Item.Changes {
				if ch.Path != "" {
					paths = append(paths, ch.Path)
				}
			}
			m.appendToolEvent(ToolEvent{
				ID:     p.Item.ID,
				Kind:   "file",
				Title:  hubclient.SanitizeTerminalText(strings.Join(paths, ", ")),
				Status: "running",
			})
		}
	case "item/completed":
		switch p.Item.Type {
		case "commandExecution", "fileChange":
			status := "completed"
			if p.Item.ExitCode != nil && *p.Item.ExitCode != 0 {
				status = "failed"
			}
			m.completeToolEvent(p.Item.ID, status, p.Item.ExitCode)
		case "agentMessage":
			if p.Item.Text != "" {
				prev := ""
				if b := m.streamed[p.Item.ID]; b != nil {
					prev = b.String()
				}
				if prev != "" && strings.HasPrefix(p.Item.Text, prev) {
					m.appendAssistantDelta(p.Item.ID, p.Item.Text[len(prev):])
				} else if prev == "" {
					m.appendAssistantDelta(p.Item.ID, p.Item.Text)
				}
			}
		case "userMessage":
			if !(ev.Seq > 0 && ev.Seq <= m.historySeq && p.Item.ID != "" && m.historyUsers[p.Item.ID]) {
				for _, c := range p.Item.Content {
					if c.Text != "" {
						m.messages = append(m.messages, ChatMessage{
							ID:        p.Item.ID,
							Role:      "user",
							Text:      hubclient.SanitizeTerminalText(c.Text),
							CreatedAt: time.Now(),
						})
					}
				}
			}
		}
	case "turn/completed":
		m.activeTurn = ""
		m.pendingTurn = false
		clear(m.streamed)
		for i := len(m.messages) - 1; i >= 0; i-- {
			if m.messages[i].Role == "assistant" && m.messages[i].Streaming {
				m.messages[i].Streaming = false
				break
			}
		}
		if p.Turn.Status == "failed" {
			m.appendSystemMsg("Turn failed.", true)
		} else if p.Turn.Status == "interrupted" {
			m.appendSystemMsg("Turn interrupted.", false)
		}
	case "error":
		m.appendSystemMsg("Runtime error; inspect thread history.", true)
	}
	return nil
}

func (m *Model) appendAssistantDelta(itemID, delta string) {
	if n := len(m.messages); n > 0 && m.messages[n-1].Role == "assistant" && m.messages[n-1].Streaming {
		m.messages[n-1].Text += delta
		return
	}
	m.messages = append(m.messages, ChatMessage{
		ID:        itemID,
		Role:      "assistant",
		Text:      delta,
		Streaming: true,
		CreatedAt: time.Now(),
	})
}

func (m *Model) appendToolEvent(te ToolEvent) {
	if n := len(m.messages); n > 0 && m.messages[n-1].Role == "assistant" && m.messages[n-1].Streaming {
		m.messages[n-1].Tools = append(m.messages[n-1].Tools, te)
		return
	}
	m.messages = append(m.messages, ChatMessage{
		Role:      "assistant",
		Streaming: true,
		Tools:     []ToolEvent{te},
		CreatedAt: time.Now(),
	})
}

func (m *Model) completeToolEvent(itemID, status string, exitCode *int) {
	for i := len(m.messages) - 1; i >= 0; i-- {
		for j := range m.messages[i].Tools {
			if m.messages[i].Tools[j].ID == itemID || (itemID == "" && m.messages[i].Tools[j].Status == "running") {
				m.messages[i].Tools[j].Status = status
				m.messages[i].Tools[j].ExitCode = exitCode
				return
			}
		}
	}
}

func (m *Model) appendSystemMsg(text string, isErr bool) {
	role := "system"
	if isErr {
		role = "error"
	}
	m.messages = append(m.messages, ChatMessage{
		Role:      role,
		Text:      hubclient.SanitizeTerminalText(text),
		CreatedAt: time.Now(),
	})
}

func (m *Model) syncVisibleDecisions() {
	var vis []DecisionItem
	for _, d := range m.allDecisions {
		if d.ThreadID == "" || m.threadID == "" || d.ThreadID == m.threadID {
			vis = append(vis, d)
		}
	}
	m.decisions = vis
}

func (m *Model) removeDecision(id string) {
	delete(m.knownDecs, id)
	out := m.allDecisions[:0]
	for _, d := range m.allDecisions {
		if d.ID != id {
			out = append(out, d)
		}
	}
	m.allDecisions = out
	m.syncVisibleDecisions()
	m.qIdx = 0
	m.qInput = ""
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.toast = ""

	if msg.Type == tea.KeyCtrlC {
		m.quitting = true
		m.closeHub()
		return m, tea.Quit
	}

	if m.overlay != OverlayNone {
		return m.handleOverlayKey(msg)
	}

	switch msg.Type {
	case tea.KeyCtrlK:
		m.overlay = OverlayPalette
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	case tea.KeyCtrlD:
		if m.detail == DetailVibe {
			m.detail = DetailTech
			m.toast = "Detail mode: Tech (full tools & paths)"
		} else {
			m.detail = DetailVibe
			m.toast = "Detail mode: Vibe (clean summary)"
		}
		return m, nil
	case tea.KeyCtrlB:
		m.sidebarOpen = !m.sidebarOpen
		return m, nil
	case tea.KeyCtrlT:
		if m.term.Open {
			m.term.Open = false
			m.focus = FocusComposer
			return m, nil
		}
		m.term.Open = true
		m.focus = FocusTerminal
		if m.term.ActiveID == "" {
			cols, rows := m.ptySize()
			m.term.LastCols, m.term.LastRows = cols, rows
			return m, m.openOrCreateTermCmd(cols, rows)
		}
		return m, m.catchUpTermCmd(m.term.ActiveID, m.term.Offset)
	case tea.KeyCtrlY:
		m.copyLastAssistantReply()
		return m, nil
	case tea.KeyPgUp:
		m.scrollOffset += 8
		return m, nil
	case tea.KeyPgDown:
		m.scrollOffset -= 8
		if m.scrollOffset < 0 {
			m.scrollOffset = 0
		}
		return m, nil
	case tea.KeyEnd:
		m.scrollOffset = 0
		return m, nil
	case tea.KeyTab:
		if m.term.Open {
			if m.focus == FocusTerminal {
				m.focus = FocusComposer
			} else {
				m.focus = FocusTerminal
			}
			return m, nil
		}
	}

	if m.focus == FocusTerminal && m.term.Open {
		if msg.Type == tea.KeyEsc {
			m.focus = FocusComposer
			return m, nil
		}
		if seq := encodeKeyForPTY(msg); len(seq) > 0 && m.term.ActiveID != "" && m.hub != nil {
			return m, m.writeTermCmd(m.term.ActiveID, seq)
		}
		return m, nil
	}

	if len(m.decisions) > 0 {
		return m.handleDecisionKey(msg)
	}

	// Autocomplete navigation for @file and /slash popups.
	if q, start, end, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
		switch msg.Type {
		case tea.KeyUp:
			if m.atSelected > 0 {
				m.atSelected--
			}
			return m, nil
		case tea.KeyDown:
			if m.atSelected < len(m.atFiles)-1 {
				m.atSelected++
			}
			return m, nil
		case tea.KeyTab, tea.KeyEnter:
			chosen := m.atFiles[m.atSelected]
			m.comp.ReplaceRange(start, end, "@"+chosen.RelativePath+" ")
			m.atFiles = nil
			return m, nil
		case tea.KeyEsc:
			m.atFiles = nil
			return m, nil
		}
	}
	if q, start, end, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
		switch msg.Type {
		case tea.KeyUp:
			if m.slashSel > 0 {
				m.slashSel--
			}
			return m, nil
		case tea.KeyDown:
			if m.slashSel < len(m.slashMatches)-1 {
				m.slashSel++
			}
			return m, nil
		case tea.KeyTab:
			chosen := m.slashMatches[m.slashSel]
			m.comp.ReplaceRange(start, end, "/"+chosen.Name+" ")
			m.refreshSlashMatches()
			return m, nil
		case tea.KeyEnter:
			if q == "" || m.slashMatches[m.slashSel].Name != q {
				chosen := m.slashMatches[m.slashSel]
				m.comp.SetText("/" + chosen.Name)
			}
			m.slashMatches = nil
			return m.submitComposer()
		case tea.KeyEsc:
			m.slashMatches = nil
			return m, nil
		}
	}

	switch msg.Type {
	case tea.KeyEsc:
		if m.activeTurn != "" && m.hub != nil && m.threadID != "" {
			return m, m.interruptCmd()
		}
		return m, nil
	case tea.KeyEnter:
		if msg.Alt {
			m.comp.Insert("\n")
			return m, nil
		}
		return m.submitComposer()
	case tea.KeyCtrlJ:
		m.comp.Insert("\n")
		return m, nil
	case tea.KeyBackspace:
		m.comp.Backspace()
	case tea.KeyDelete:
		m.comp.DeleteForward()
	case tea.KeyLeft:
		m.comp.MoveLeft()
	case tea.KeyRight:
		m.comp.MoveRight()
	case tea.KeyHome, tea.KeyCtrlA:
		m.comp.Home()
	case tea.KeyEnd, tea.KeyCtrlE:
		m.comp.End()
	case tea.KeyCtrlU:
		m.comp.Clear()
	case tea.KeyCtrlW:
		m.comp.DeleteWordBack()
	case tea.KeySpace:
		m.comp.Insert(" ")
	case tea.KeyRunes:
		m.comp.Insert(string(msg.Runes))
	default:
		return m, nil
	}

	m.refreshSlashMatches()
	if q, _, _, ok := m.comp.activeAtQuery(); ok {
		m.atQuery = q
		return m, m.searchFilesCmd(q)
	}
	m.atFiles = nil
	return m, nil
}

func (m *Model) handleDecisionKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := m.decisions[0]
	if len(d.Questions) > 0 && m.qIdx < len(d.Questions) {
		switch msg.Type {
		case tea.KeyEsc:
			return m, m.respondDecisionCmd(d.ID, map[string]any{"decision": "cancel"})
		case tea.KeyBackspace:
			if len(m.qInput) > 0 {
				r := []rune(m.qInput)
				m.qInput = string(r[:len(r)-1])
			}
			return m, nil
		case tea.KeyEnter:
			ans := strings.TrimSpace(m.qInput)
			if ans == "" {
				return m, nil
			}
			q := d.Questions[m.qIdx]
			if idx := parseChoiceNumber(ans, len(q.Options)); idx >= 0 {
				ans = firstNonEmpty(q.Options[idx].Value, q.Options[idx].Label)
			}
			m.qInput = ""
			return m, m.respondDecisionCmd(d.ID, map[string]any{"answers": map[string]any{q.ID: map[string]any{"answers": []string{ans}}}})
		case tea.KeyRunes:
			m.qInput += string(msg.Runes)
			return m, nil
		case tea.KeySpace:
			m.qInput += " "
			return m, nil
		}
		return m, nil
	}

	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		switch strings.ToLower(string(msg.Runes)) {
		case "a":
			return m, m.respondDecisionCmd(d.ID, map[string]any{"decision": "accept"})
		case "d":
			return m, m.respondDecisionCmd(d.ID, map[string]any{"decision": "decline"})
		case "c":
			return m, m.respondDecisionCmd(d.ID, map[string]any{"decision": "cancel"})
		}
	}
	if msg.Type == tea.KeyEsc {
		return m, m.respondDecisionCmd(d.ID, map[string]any{"decision": "cancel"})
	}
	return m, nil
}

func parseChoiceNumber(raw string, max int) int {
	n := 0
	for _, r := range raw {
		if r < '0' || r > '9' {
			return -1
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 || n > max {
		return -1
	}
	return n - 1
}

func (m *Model) handleOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	items := m.activeOverlayOptions()
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlK:
		m.overlay = OverlayNone
		return m, nil
	case tea.KeyUp:
		if m.ovSelected > 0 {
			m.ovSelected--
		}
		return m, nil
	case tea.KeyDown:
		if m.ovSelected < len(items)-1 {
			m.ovSelected++
		}
		return m, nil
	case tea.KeyBackspace:
		if len(m.ovFilter) > 0 {
			r := []rune(m.ovFilter)
			m.ovFilter = string(r[:len(r)-1])
			m.ovSelected = 0
		}
		return m, nil
	case tea.KeySpace:
		m.ovFilter += " "
		m.ovSelected = 0
		return m, nil
	case tea.KeyRunes:
		m.ovFilter += string(msg.Runes)
		m.ovSelected = 0
		return m, nil
	case tea.KeyEnter:
		if len(items) == 0 || m.ovSelected >= len(items) {
			return m, nil
		}
		chosen := items[m.ovSelected]
		if chosen.Disabled {
			m.toast = "Unavailable: " + chosen.Subtitle
			return m, nil
		}
		return m.executeOverlayChoice(chosen)
	}
	return m, nil
}

func (m *Model) activeOverlayOptions() []PickerOption {
	switch m.overlay {
	case OverlayPalette:
		actions := filterPaletteActions(builtInPaletteActions(), m.ovFilter)
		opts := make([]PickerOption, 0, len(actions))
		for _, a := range actions {
			opts = append(opts, PickerOption{ID: a.ID, Title: a.Title, Subtitle: a.Description, Badge: a.Shortcut})
		}
		return opts
	case OverlayAgentPicker:
		var opts []PickerOption
		for _, ag := range m.agents {
			badge := "ready"
			sub := ag.AuthSummary
			if !ag.Ready {
				badge = "unavailable"
				sub = ag.Reason
			}
			opts = append(opts, PickerOption{ID: ag.ID, Title: ag.Label, Subtitle: sub, Badge: badge, Disabled: !ag.Ready})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlaySessionPicker:
		var opts []PickerOption
		for _, s := range m.sessions {
			opts = append(opts, PickerOption{ID: s.ID, Title: s.Title, Subtitle: s.Workspace, Badge: s.Agent, PayloadText: s.Workspace})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayModelPicker:
		var opts []PickerOption
		for _, md := range m.models {
			badge := ""
			if md.ID == m.modelID {
				badge = "active"
			} else if md.IsDefault {
				badge = "default"
			}
			opts = append(opts, PickerOption{ID: md.ID, Title: md.DisplayName, Subtitle: md.ID, Badge: badge})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayModePicker:
		opts := []PickerOption{
			{ID: "default", Title: "Default", Subtitle: "Standard coding execution"},
			{ID: "plan", Title: "Plan", Subtitle: "Read-only planning & architecture mode"},
		}
		return filterPickerOptions(opts, m.ovFilter)
	}
	return nil
}

func (m *Model) executeOverlayChoice(chosen PickerOption) (tea.Model, tea.Cmd) {
	mode := m.overlay
	m.overlay = OverlayNone
	m.ovFilter = ""
	m.ovSelected = 0

	switch mode {
	case OverlayPalette:
		return m.executePaletteAction(chosen.ID)
	case OverlayAgentPicker:
		return m, m.openThreadCmd(m.findAgent(chosen.ID), "", m.workspace, true)
	case OverlaySessionPicker:
		ws := firstNonEmpty(chosen.PayloadText, m.workspace)
		return m, m.openThreadCmd(m.findAgent(chosen.Badge), chosen.ID, ws, false)
	case OverlayModelPicker:
		m.modelID = chosen.ID
		m.toast = "Model selected: " + chosen.Title
		if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.setOptionCmd("model", chosen.ID, chosen.Title)
		}
		return m, nil
	case OverlayModePicker:
		return m, m.setModeCmd(chosen.ID)
	}
	return m, nil
}

func (m *Model) executePaletteAction(actionID string) (tea.Model, tea.Cmd) {
	switch actionID {
	case "new_chat":
		m.overlay = OverlayAgentPicker
	case "switch_session":
		m.overlay = OverlaySessionPicker
	case "switch_model":
		m.overlay = OverlayModelPicker
	case "switch_mode":
		m.overlay = OverlayModePicker
	case "toggle_detail":
		if m.detail == DetailVibe {
			m.detail = DetailTech
		} else {
			m.detail = DetailVibe
		}
	case "toggle_sidebar":
		m.sidebarOpen = !m.sidebarOpen
	case "toggle_terminal":
		return m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlT})
	case "copy_last":
		m.copyLastAssistantReply()
	case "stop_turn":
		if m.activeTurn != "" && m.threadID != "" {
			return m, m.interruptCmd()
		}
	case "quit":
		m.quitting = true
		m.closeHub()
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) submitComposer() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.comp.Text())
	if text == "" {
		return m, nil
	}
	m.comp.Clear()
	m.slashMatches = nil
	m.atFiles = nil

	if strings.HasPrefix(text, "/") {
		fields := strings.Fields(text)
		cmdName := strings.TrimPrefix(fields[0], "/")
		arg := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
		switch cmdName {
		case "new":
			m.overlay = OverlayAgentPicker
			return m, nil
		case "sessions":
			m.overlay = OverlaySessionPicker
			return m, nil
		case "model":
			if arg == "" {
				m.overlay = OverlayModelPicker
				return m, nil
			}
			m.modelID = arg
			m.toast = "Model set to " + arg
			return m, nil
		case "mode":
			if arg == "" {
				m.overlay = OverlayModePicker
				return m, nil
			}
			return m, m.setModeCmd(arg)
		case "detail":
			if arg == "tech" {
				m.detail = DetailTech
			} else if arg == "vibe" {
				m.detail = DetailVibe
			} else if m.detail == DetailVibe {
				m.detail = DetailTech
			} else {
				m.detail = DetailVibe
			}
			return m, nil
		case "sidebar":
			m.sidebarOpen = !m.sidebarOpen
			return m, nil
		case "term":
			return m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlT})
		case "stop":
			if m.activeTurn != "" && m.threadID != "" {
				return m, m.interruptCmd()
			}
			m.appendSystemMsg("No active turn to interrupt.", false)
			return m, nil
		case "copy":
			m.copyLastAssistantReply()
			return m, nil
		case "help":
			m.appendSystemMsg("Shortcuts: Ctrl+K palette · Ctrl+D Vibe/Tech · Ctrl+B sidebar · Ctrl+T PTY · Ctrl+Y OSC52 copy · Esc stop · @ file · / command", false)
			return m, nil
		}
	}

	if m.threadID == "" {
		m.appendSystemMsg("Select or start a session first (/new or /sessions).", true)
		return m, nil
	}
	if m.activeTurn != "" && !m.findAgent(m.agentID).HasCapability("steer") {
		m.appendSystemMsg("Wait for the active turn to finish or press Esc to stop.", false)
		return m, nil
	}
	m.scrollOffset = 0
	return m, m.sendPromptCmd(text)
}

func (m *Model) refreshSlashMatches() {
	q, _, _, ok := m.comp.activeSlashQuery()
	if !ok {
		m.slashMatches = nil
		return
	}
	all := append(builtinSlashCommands(), m.slashCmds...)
	var matched []SlashItem
	for _, item := range all {
		if okScore, _ := fuzzyMatchScore(q, item.Name); okScore {
			matched = append(matched, item)
		}
	}
	m.slashMatches = matched
	if m.slashSel >= len(matched) {
		m.slashSel = 0
	}
}

func (m *Model) copyLastAssistantReply() {
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].Role == "assistant" && strings.TrimSpace(m.messages[i].Text) != "" {
			seq := OSC52Sequence(m.messages[i].Text, m.opts.InTmux)
			if seq != "" && m.opts.ClipboardOut != nil {
				_, _ = io.WriteString(m.opts.ClipboardOut, seq)
				m.toast = "Copied last assistant reply via OSC 52"
			}
			return
		}
	}
	m.toast = "No assistant reply yet to copy"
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

func (m *Model) bootstrapCmd() tea.Cmd {
	hub := m.hub
	ws := m.workspace
	ctx := m.ctx
	return func() tea.Msg {
		bctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return fetchBootstrap(bctx, hub, ws)
	}
}

func (m *Model) openThreadCmd(agent AgentInfo, threadID, ws string, startNew bool) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if ws == "" {
		ws = m.workspace
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		return openThreadSnapshot(octx, hub, agent, threadID, ws, startNew, nil)
	}
}

func (m *Model) sendPromptCmd(text string) tea.Cmd {
	hub := m.hub
	tid := m.threadID
	ws := m.workspace
	agentID := m.agentID
	activeTurn := m.activeTurn
	ag := m.findAgent(agentID)
	modelID := m.modelID
	ctx := m.ctx
	return func() tea.Msg {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		method := "turn/start"
		params := map[string]any{"thread_id": tid, "workspace": ws, "text": text}
		if activeTurn != "" && ag.HasCapability("steer") {
			method = "turn/steer"
			params["turn_id"] = activeTurn
		} else if modelID != "" && agentID != "antigravity" {
			params["model"] = modelID
		}
		if _, err := hub.Call(sctx, method, params); err != nil {
			return rpcNoticeMsg{text: err.Error(), isError: true}
		}
		return rpcNoticeMsg{}
	}
}

func (m *Model) interruptCmd() tea.Cmd {
	hub := m.hub
	tid := m.threadID
	turnID := m.activeTurn
	ws := m.workspace
	ctx := m.ctx
	return func() tea.Msg {
		ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := hub.Call(ictx, "turn/interrupt", map[string]any{"thread_id": tid, "turn_id": turnID, "workspace": ws}); err != nil {
			return rpcNoticeMsg{text: err.Error(), isError: true}
		}
		return rpcNoticeMsg{}
	}
}

func (m *Model) setModeCmd(targetMode string) tea.Cmd {
	hub := m.hub
	tid := m.threadID
	ws := m.workspace
	ag := m.findAgent(m.agentID)
	ctx := m.ctx
	return func() tea.Msg {
		mctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if ag.HasCapability("session_options") {
			_, err := hub.Call(mctx, "threads/options/set", map[string]any{"thread_id": tid, "workspace": ws, "option_id": "mode", "value": targetMode})
			return modeUpdatedMsg{mode: targetMode, err: err}
		}
		_, err := hub.Call(mctx, "threads/mode", map[string]any{"thread_id": tid, "workspace": ws, "mode": targetMode})
		return modeUpdatedMsg{mode: targetMode, err: err}
	}
}

func (m *Model) setOptionCmd(optionID, value, label string) tea.Cmd {
	hub := m.hub
	tid := m.threadID
	ws := m.workspace
	ctx := m.ctx
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if _, err := hub.Call(octx, "threads/options/set", map[string]any{"thread_id": tid, "workspace": ws, "option_id": optionID, "value": value}); err != nil {
			return rpcNoticeMsg{text: fmt.Sprintf("Failed setting %s: %v", optionID, err), isError: true}
		}
		return rpcNoticeMsg{title: fmt.Sprintf("%s set to %s", optionID, label)}
	}
}

func (m *Model) searchFilesCmd(query string) tea.Cmd {
	hub := m.hub
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	return func() tea.Msg {
		fctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		raw, err := hub.Call(fctx, "workspace/files", map[string]any{"workspace": ws, "query": query, "limit": 8})
		if err != nil {
			return workspaceFilesMsg{query: query, err: err}
		}
		return workspaceFilesMsg{query: query, files: parseWorkspaceFiles(raw)}
	}
}

func (m *Model) refreshWorktreesCmd() tea.Cmd {
	hub := m.hub
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	return func() tea.Msg {
		bctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		return fetchBootstrap(bctx, hub, ws)
	}
}

func (m *Model) openOrCreateTermCmd(cols, rows int) tea.Cmd {
	hub := m.hub
	ws := m.workspace
	existing := m.term.Terms
	ctx := m.ctx
	return func() tea.Msg {
		tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var info ptybroker.SessionInfo
		for _, t := range existing {
			if t.Status == "running" {
				info = t
				break
			}
		}
		if info.TermID == "" {
			res, err := hubclient.CallJSON[struct {
				Term ptybroker.SessionInfo `json:"term"`
			}](tctx, hub, "term/create", map[string]any{"cwd": ws, "title": "Host Shell", "cols": cols, "rows": rows})
			if err != nil {
				return termOpenedMsg{err: err}
			}
			info = res.Term
		} else {
			_, _ = hub.Call(tctx, "term/resize", map[string]any{"term_id": info.TermID, "cols": cols, "rows": rows})
		}
		rr, err := hubclient.CallJSON[ptybroker.ReadResult](tctx, hub, "term/read", map[string]any{"term_id": info.TermID, "offset": uint64(0)})
		return termOpenedMsg{info: info, read: rr, err: err}
	}
}

func (m *Model) catchUpTermCmd(termID string, from uint64) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil || termID == "" {
		return nil
	}
	return func() tea.Msg {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		rr, err := hubclient.CallJSON[ptybroker.ReadResult](rctx, hub, "term/read", map[string]any{"term_id": termID, "offset": from})
		return termCatchUpMsg{read: rr, err: err}
	}
}

func (m *Model) writeTermCmd(termID string, data []byte) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	b64 := base64.StdEncoding.EncodeToString(data)
	return func() tea.Msg {
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := hub.Call(wctx, "term/write", map[string]any{"term_id": termID, "data_b64": b64}); err != nil {
			return rpcNoticeMsg{text: err.Error(), isError: true}
		}
		return nil
	}
}

func (m *Model) resizeTermCmd(termID string, cols, rows int) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	return func() tea.Msg {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, _ = hub.Call(rctx, "term/resize", map[string]any{"term_id": termID, "cols": cols, "rows": rows})
		return nil
	}
}

func (m *Model) respondDecisionCmd(decisionID string, result map[string]any) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	return func() tea.Msg {
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err := hub.Call(dctx, "decision/respond", map[string]any{"decision_id": decisionID, "result": result})
		return decisionAckMsg{decisionID: decisionID, err: err}
	}
}

func encodeKeyForPTY(msg tea.KeyMsg) []byte {
	switch msg.Type {
	case tea.KeyEnter:
		return []byte{'\r'}
	case tea.KeyBackspace:
		return []byte{0x7f}
	case tea.KeyTab:
		return []byte{'\t'}
	case tea.KeySpace:
		return []byte{' '}
	case tea.KeyUp:
		return []byte("\x1b[A")
	case tea.KeyDown:
		return []byte("\x1b[B")
	case tea.KeyRight:
		return []byte("\x1b[C")
	case tea.KeyLeft:
		return []byte("\x1b[D")
	case tea.KeyRunes:
		return []byte(string(msg.Runes))
	default:
		return nil
	}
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
	wsLabel := filepath.Base(m.workspace)
	agentBadge := firstNonEmpty(m.agentID, "no agent")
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
	leftHead := badgePill("modex", colorCrust, accent) + " " +
		lipgloss.NewStyle().Foreground(colorText).Bold(true).Render(wsLabel) + "  " +
		lipgloss.NewStyle().Foreground(colorSubtext).Render(agentBadge) + "  " +
		lipgloss.NewStyle().Foreground(colorOverlay0).Render(m.modelID)
	rightHead := lipgloss.NewStyle().Foreground(colorMauve).Render(detailLabel) + "  " +
		lipgloss.NewStyle().Foreground(connFg).Render(connLabel)
	spacerW := w - lipgloss.Width(leftHead) - lipgloss.Width(rightHead) - 2
	if spacerW < 1 {
		spacerW = 1
	}
	header := lipgloss.NewStyle().Background(colorMantle).Width(w).Padding(0, 1).Render(
		ansi.Truncate(leftHead+strings.Repeat(" ", spacerW)+rightHead, w-2, "…"),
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

	placeholder := "Ask anything · @ file · / command · Ctrl+K palette"
	if m.activeTurn != "" {
		placeholder = "Turn running · type to steer or Esc to stop"
	}
	bottomParts = append(bottomParts, m.comp.View(w, m.focus == FocusComposer, m.planMode, placeholder))

	if m.term.Open {
		drawerH := h / 3
		if drawerH < 6 {
			drawerH = 6
		}
		bottomParts = append(bottomParts, renderPTYDrawer(m.term, w, drawerH, m.focus == FocusTerminal, accent))
	}

	hintText := "Ctrl+K palette · Ctrl+D vibe/tech · Ctrl+B sidebar · Ctrl+T terminal · Ctrl+Y copy"
	if m.toast != "" {
		hintText = m.toast
	} else if m.connErr != "" && !m.connected {
		hintText = m.connErr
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
			wrapped := ansi.Wordwrap(hubclient.SanitizeTerminalText(cm.Text), width-3, "")
			for _, part := range strings.Split(wrapped, "\n") {
				allLines = append(allLines, bar+lipgloss.NewStyle().Foreground(colorText).Background(colorSurface0).Width(width-2).Render(part))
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

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
