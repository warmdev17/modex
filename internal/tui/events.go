package tui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worker"
)

var errHubReconnecting = errors.New("disconnected from modex-host; reconnecting")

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
		if json.Unmarshal(ev.Params, &p) == nil {
			updated := slices.Clone(m.term.Terms)
			for i := range updated {
				if updated[i].TermID == p.TermID {
					updated[i].Status = "exited"
				}
			}
			m.term.Terms = updated
			if p.TermID == m.term.ActiveID {
				m.term.Status = "exited"
				return m.catchUpTermCmd(p.TermID, m.term.Offset)
			}
		}
		return nil

	case "term/closed":
		var p struct {
			TermID string `json:"term_id"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			filtered := make([]ptybroker.SessionInfo, 0, len(m.term.Terms))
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
		m.qAnswers = nil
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
				Type string `json:"type"`
				Text string `json:"text"`
				Path string `json:"path"`
			} `json:"content"`
			Attachments []struct {
				Path string `json:"path"`
				Name string `json:"name"`
				Kind string `json:"kind"`
			} `json:"attachments"`
		} `json:"item"`
	}
	if json.Unmarshal(ev.Params, &p) != nil {
		return nil
	}
	tid := firstNonEmpty(p.ThreadID, p.Thread)
	if m.threadID == "" || (tid != "" && tid != m.threadID) {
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
					histText := ""
					if ev.Seq > 0 && ev.Seq <= m.historySeq && p.Item.ID != "" {
						histText = m.historyAsst[p.Item.ID]
					}
					if histText != "" {
						if strings.HasPrefix(p.Item.Text, histText) {
							if delta := p.Item.Text[len(histText):]; delta != "" {
								m.appendAssistantDelta(p.Item.ID, delta)
							}
						}
					} else {
						m.appendAssistantDelta(p.Item.ID, p.Item.Text)
					}
				}
			}
		case "userMessage":
			if !(ev.Seq > 0 && ev.Seq <= m.historySeq && p.Item.ID != "" && m.historyUsers[p.Item.ID]) {
				var parts []string
				var inferredAtts []AttachmentItem
				for _, c := range p.Item.Content {
					switch c.Type {
					case "", "text":
						if idx := strings.LastIndex(c.Text, codexFileRefsPrefix); idx >= 0 {
							if files := parseCodexFileReferences(c.Text[idx:]); len(files) > 0 {
								prefix := strings.TrimRight(c.Text[:idx], "\r\n")
								if strings.TrimSpace(prefix) != "" {
									parts = append(parts, hubclient.SanitizeTerminalText(prefix))
								}
								inferredAtts = append(inferredAtts, files...)
								continue
							}
						}
						if c.Text != "" {
							parts = append(parts, hubclient.SanitizeTerminalText(c.Text))
						}
					case "localImage":
						if filepath.IsAbs(c.Path) && !strings.ContainsAny(c.Path, "\r\n\x00") {
							inferredAtts = append(inferredAtts, AttachmentItem{
								Path: c.Path,
								Name: hubclient.SanitizeTerminalText(filepath.Base(c.Path)),
								Kind: "image",
							})
						}
					case "image":
						parts = append(parts, "[Image]")
					}
				}
				var atts []AttachmentItem
				for _, a := range p.Item.Attachments {
					name := firstNonEmpty(a.Name, filepath.Base(a.Path))
					atts = append(atts, AttachmentItem{Path: a.Path, Name: hubclient.SanitizeTerminalText(name), Kind: a.Kind})
				}
				if len(atts) == 0 {
					atts = inferredAtts
				}
				if len(parts) > 0 || len(atts) > 0 {
					m.messages = append(m.messages, ChatMessage{
						ID:          p.Item.ID,
						Role:        "user",
						Text:        strings.Join(parts, "\n"),
						Attachments: atts,
						CreatedAt:   time.Now(),
					})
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
	out := make([]DecisionItem, 0, len(m.allDecisions))
	for _, d := range m.allDecisions {
		if d.ID != id {
			out = append(out, d)
		}
	}
	m.allDecisions = out
	m.syncVisibleDecisions()
	m.qIdx = 0
	m.qInput = ""
	m.qAnswers = nil
}

func (m *Model) bootstrapCmd() tea.Cmd {
	hub := m.hub
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	return func() tea.Msg {
		bctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return fetchBootstrap(bctx, hub, ws)
	}
}

func (m *Model) openThreadCmd(agent AgentInfo, threadID, ws string, startNew bool) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	m.openGen++
	gen := m.openGen
	m.pendingBootstrapOpen = false
	if ws == "" {
		ws = m.workspace
	}
	if hub == nil {
		return func() tea.Msg { return threadOpenedMsg{gen: gen, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		res := openThreadSnapshot(octx, hub, agent, threadID, ws, startNew, nil)
		res.gen = gen
		return res
	}
}

const codexFileRefsPrefix = "Attached files selected by the user (JSON paths):\n"

func parseCodexFileReferences(text string) []AttachmentItem {
	if !strings.HasPrefix(text, codexFileRefsPrefix) {
		return nil
	}
	var files []struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	dec := json.NewDecoder(strings.NewReader(strings.TrimPrefix(text, codexFileRefsPrefix)))
	dec.DisallowUnknownFields()
	if dec.Decode(&files) != nil || len(files) < 1 || len(files) > maxAttachments {
		return nil
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return nil
	}
	out := make([]AttachmentItem, 0, len(files))
	for _, f := range files {
		if strings.TrimSpace(f.Name) == "" || !filepath.IsAbs(f.Path) || len(f.Path) > 32768 || strings.ContainsAny(f.Path, "\r\n\x00") {
			return nil
		}
		out = append(out, AttachmentItem{
			Path: f.Path,
			Name: hubclient.SanitizeTerminalText(f.Name),
			Kind: "file",
		})
	}
	return out
}

func (m *Model) sendPromptCmd(text string, atts []AttachmentItem) tea.Cmd {
	hub := m.hub
	tid := m.threadID
	ws := m.workspace
	agentID := m.agentID
	activeTurn := m.activeTurn
	ag := m.findAgent(agentID)
	modelID := m.modelID
	ctx := m.ctx
	clonedAtts := slices.Clone(atts)
	if hub == nil {
		return func() tea.Msg {
			return rpcNoticeMsg{text: errHubReconnecting.Error(), isError: true, restoreThreadID: tid, restoreAttachments: clonedAtts}
		}
	}
	return func() tea.Msg {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		method := "turn/start"
		params := map[string]any{"thread_id": tid, "workspace": ws, "text": text}
		if len(clonedAtts) > 0 {
			wireAtts := make([]map[string]string, 0, len(clonedAtts))
			for _, a := range clonedAtts {
				wireAtts = append(wireAtts, map[string]string{"path": a.Path, "kind": a.Kind})
			}
			params["attachments"] = wireAtts
		}
		if activeTurn != "" && ag.HasCapability("steer") {
			method = "turn/steer"
			params["turn_id"] = activeTurn
		} else if modelID != "" && agentID != "antigravity" {
			params["model"] = modelID
		}
		if _, err := hub.Call(sctx, method, params); err != nil {
			return rpcNoticeMsg{text: err.Error(), isError: true, restoreThreadID: tid, restoreAttachments: clonedAtts}
		}
		return rpcNoticeMsg{}
	}
}

func (m *Model) pasteClipboardCmd() tea.Cmd {
	fn := m.opts.ClipboardPaste
	if fn == nil {
		fn = readSystemClipboard
	}
	stateDir := m.opts.StateDir
	ws := m.workspace
	ctx := m.ctx
	return func() tea.Msg {
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		atts, text, err := fn(pctx, stateDir, ws)
		return clipboardPasteMsg{attachments: atts, text: text, err: err}
	}
}

func (m *Model) addAttachments(items []AttachmentItem) int {
	if len(items) == 0 {
		return 0
	}
	existing := make(map[string]bool, len(m.attachments))
	for _, a := range m.attachments {
		existing[a.Path] = true
	}
	added := 0
	truncated := false
	for _, item := range items {
		if existing[item.Path] {
			continue
		}
		if len(m.attachments) >= maxAttachments {
			truncated = true
			break
		}
		existing[item.Path] = true
		m.attachments = append(m.attachments, item)
		added++
	}
	if added > 0 {
		if truncated {
			m.toast = fmt.Sprintf("Attached %d item(s); max %d reached", added, maxAttachments)
		} else {
			m.toast = fmt.Sprintf("Attached %s (%d/%d queued)", items[len(items)-1].Name, len(m.attachments), maxAttachments)
		}
	} else if truncated {
		m.toast = fmt.Sprintf("Maximum %d attachments reached", maxAttachments)
	}
	return added
}

func (m *Model) interruptCmd() tea.Cmd {
	hub := m.hub
	tid := m.threadID
	turnID := m.activeTurn
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return rpcNoticeMsg{text: errHubReconnecting.Error(), isError: true} }
	}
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
	modelID := strings.TrimSpace(firstNonEmpty(m.modelID, defaultModelID(m.models)))
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return modeUpdatedMsg{mode: targetMode, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		mctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if ag.HasCapability("session_options") {
			_, err := hub.Call(mctx, "threads/options/set", map[string]any{"thread_id": tid, "workspace": ws, "id": "mode", "value": targetMode})
			return modeUpdatedMsg{mode: targetMode, err: err}
		}
		if modelID == "" {
			if rawModels, merr := hub.Call(mctx, "models/list", map[string]any{"agent": ag.ID, "workspace": ws}); merr == nil {
				modelID = defaultModelID(parseModelsList(rawModels))
			}
		}
		params := map[string]any{"thread_id": tid, "workspace": ws, "mode": targetMode}
		if modelID != "" {
			params["model"] = modelID
		}
		_, err := hub.Call(mctx, "threads/mode", params)
		return modeUpdatedMsg{mode: targetMode, err: err}
	}
}

func (m *Model) setOptionCmd(optionID, value, label string) tea.Cmd {
	hub := m.hub
	tid := m.threadID
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return rpcNoticeMsg{text: errHubReconnecting.Error(), isError: true} }
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if _, err := hub.Call(octx, "threads/options/set", map[string]any{"thread_id": tid, "workspace": ws, "id": optionID, "value": value}); err != nil {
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
	existing := slices.Clone(m.term.Terms)
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return termOpenedMsg{err: errHubReconnecting} }
	}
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
	if hub == nil {
		return nil
	}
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
	if hub == nil {
		return func() tea.Msg { return decisionAckMsg{decisionID: decisionID, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err := hub.Call(dctx, "decision/respond", map[string]any{"decision_id": decisionID, "result": result})
		return decisionAckMsg{decisionID: decisionID, err: err}
	}
}
