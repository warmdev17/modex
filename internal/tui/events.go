package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/notify"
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

	case "threads/updated":
		var p struct {
			Action         string   `json:"action"`
			Agent          string   `json:"agent"`
			ThreadID       string   `json:"thread_id"`
			Title          string   `json:"title"`
			DeletedThreads []string `json:"deleted_threads"`
		}
		if json.Unmarshal(ev.Params, &p) != nil || strings.TrimSpace(p.Action) == "" {
			return nil
		}
		tid := strings.TrimSpace(p.ThreadID)
		switch p.Action {
		case "renamed":
			cleanTitle := strings.Join(strings.Fields(hubclient.SanitizeTerminalText(p.Title)), " ")
			if tid != "" && cleanTitle != "" && m.updateSessionTitle(tid, cleanTitle) {
				return nil
			}
			return m.scheduleSessionsRefreshCmd()
		case "deleted", "archived":
			if tid != "" {
				m.pruneLocalSessions([]string{tid})
				if (m.threadID != "" && m.threadID == tid) || (m.loadingThread != "" && m.loadingThread == tid) {
					label := "deleted"
					if p.Action == "archived" {
						label = "archived"
					}
					if m.overlay == OverlayModelPicker || m.overlay == OverlayModePicker || m.overlay == OverlayUsage ||
						m.overlay == OverlayEffortPicker || m.overlay == OverlayPlannerPicker || m.overlay == OverlayExecutorPicker || m.overlay == OverlayPermissionsPicker ||
						m.overlay == OverlayStashPicker || (m.overlay == OverlayConfirmAction && m.confirmAction != nil && (m.confirmAction.Kind == "stash_drop" || m.confirmAction.Kind == "takeover")) {
						m.overlay = OverlayNone
						m.ovFilter = ""
						m.ovSelected = 0
						m.confirmAction = nil
					}
					resetCmd := m.resetToHome()
					noticeCmd := m.showNotice("Active session was "+label+" from another client", true)
					return tea.Batch(resetCmd, noticeCmd, m.scheduleSessionsRefreshCmd())
				}
			}
			return m.scheduleSessionsRefreshCmd()
		case "project_deleted":
			if len(p.DeletedThreads) > 0 {
				m.pruneLocalSessions(p.DeletedThreads)
				if (m.threadID != "" && slices.Contains(p.DeletedThreads, m.threadID)) ||
					(m.loadingThread != "" && slices.Contains(p.DeletedThreads, m.loadingThread)) {
					if m.overlay == OverlayModelPicker || m.overlay == OverlayModePicker || m.overlay == OverlayUsage ||
						m.overlay == OverlayEffortPicker || m.overlay == OverlayPlannerPicker || m.overlay == OverlayExecutorPicker || m.overlay == OverlayPermissionsPicker ||
						m.overlay == OverlayStashPicker || (m.overlay == OverlayConfirmAction && m.confirmAction != nil && (m.confirmAction.Kind == "stash_drop" || m.confirmAction.Kind == "takeover")) {
						m.overlay = OverlayNone
						m.ovFilter = ""
						m.ovSelected = 0
						m.confirmAction = nil
					}
					resetCmd := m.resetToHome()
					noticeCmd := m.showNotice("Active session's project was deleted from another client", true)
					return tea.Batch(resetCmd, noticeCmd, m.scheduleSessionsRefreshCmd())
				}
			}
			return m.scheduleSessionsRefreshCmd()
		default:
			return m.scheduleSessionsRefreshCmd()
		}

	case "thread/name/updated":
		var p struct {
			ThreadID   string `json:"threadId"`
			Thread     string `json:"thread_id"`
			ThreadName string `json:"threadName"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			tid := firstNonEmpty(p.ThreadID, p.Thread)
			cleanTitle := strings.Join(strings.Fields(hubclient.SanitizeTerminalText(p.ThreadName)), " ")
			if tid != "" && cleanTitle != "" {
				m.updateSessionTitle(tid, cleanTitle)
			}
		}
		return nil

	case "decision/required":
		if d, ok := parseDecisionEvent(ev.Params); ok {
			if d.ThreadID != "" {
				m.knownDecThreads[d.ID] = d.ThreadID
			}
			if !m.knownDecs[d.ID] {
				m.knownDecs[d.ID] = true
				m.allDecisions = append(m.allDecisions, d)
				m.syncVisibleDecisions()
			}
		}
		return m.maybeNotifyHubEvent(ev)

	case "decision/resolved":
		var p struct {
			DecisionID string `json:"decision_id"`
			ThreadID   string `json:"thread_id"`
			Thread     string `json:"threadId"`
		}
		if json.Unmarshal(ev.Params, &p) == nil && p.DecisionID != "" {
			tid := firstNonEmpty(p.ThreadID, p.Thread, m.knownDecThreads[p.DecisionID])
			delete(m.knownDecThreads, p.DecisionID)
			if m.notifDedup != nil {
				m.notifDedup.MarkResolved(notify.CanonicalDedupKey("local", notify.KindDecisionRequired, tid, p.DecisionID, "", time.Now().UnixMilli()))
			}
			m.removeDecision(p.DecisionID)
		}
		return nil

	case "plan/resolved":
		return nil

	case "decision/reset":
		m.decisions = nil
		m.allDecisions = nil
		clear(m.knownDecs)
		m.qIdx = 0
		m.qInput = ""
		m.qAnswers = nil
		return nil

	case "account/rateLimits/updated":
		var rlWrap struct {
			RateLimits json.RawMessage `json:"rateLimits"`
			RateSnake  json.RawMessage `json:"rate_limits"`
		}
		if json.Unmarshal(ev.Params, &rlWrap) == nil {
			rawRL := rlWrap.RateLimits
			if len(rawRL) == 0 || string(rawRL) == "null" {
				rawRL = rlWrap.RateSnake
			}
			if u := parseRateLimitsObject(rawRL); u != nil {
				if m.usageCache == nil {
					m.usageCache = make(map[string]*SessionUsage)
				}
				key := strings.TrimSpace(u.LimitID)
				if key == "" {
					key = "codex"
				}
				m.usageCache[key] = mergeSessionUsage(m.usageCache[key], u)
				if m.agentID == key || (key == "codex" && m.agentID == "") {
					m.usage = mergeSessionUsage(m.usage, u)
				}
			}
		}
		return nil

	case "accounts/updated":
		if list := parseAccountSummaries(ev.Params); list != nil {
			m.accounts = list
		}
		return m.refreshWorktreesCmd()

	case "accounts/login/updated":
		var p struct {
			LoginID   string `json:"login_id"`
			Agent     string `json:"agent"`
			AccountID string `json:"account_id"`
			Status    string `json:"status"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			if m.activeLogin != nil && (m.activeLogin.LoginID == "" || m.activeLogin.LoginID == p.LoginID) {
				m.activeLogin = nil
			}
			switch strings.TrimSpace(p.Status) {
			case "completed":
				m.setToast("Account sign-in completed")
				return m.loadAccountsCmd(true)
			case "cancelled":
				m.setToast("Account sign-in cancelled")
			case "failed":
				msg := firstNonEmpty(hubclient.SanitizeTerminalText(p.Error), "Account sign-in failed")
				return m.showNotice(msg, true)
			}
		}
		return nil

	case "orchestrator/config/updated":
		if cfg := parseOrchConfig(ev.Params); cfg != nil {
			m.orchConfig = cfg
		}
		return nil

	case "orchestrator/run/updated":
		if upd := parseOrchRunSingle(ev.Params); upd != nil {
			orchWS := m.orchWorkspace()
			if orchWS == "" || upd.Workspace == "" || filepath.Clean(upd.Workspace) == filepath.Clean(orchWS) {
				m.upsertOrchRun(*upd)
				if m.activeOrchRunID == upd.ID {
					m.syncVisibleDecisions()
					return m.ensureSpinnerCmd()
				}
			}
		}
		return nil
	}

	var p struct {
		ThreadID    string `json:"threadId"`
		Thread      string `json:"thread_id"`
		TurnID      string `json:"turnId"`
		ItemID      string `json:"itemId"`
		Delta       string `json:"delta"`
		ElapsedMs   *int64 `json:"elapsed_ms"`
		StartedAtMs *int64 `json:"started_at_ms"`
		StartedAt   *int64 `json:"started_at"`
		Turn        struct {
			ID        string `json:"id"`
			Status    string `json:"status"`
			StartedAt *int64 `json:"startedAt"`
		} `json:"turn"`
		Item struct {
			ID             string                  `json:"id"`
			Text           string                  `json:"text"`
			Type           string                  `json:"type"`
			Status         string                  `json:"status"`
			Command        string                  `json:"command"`
			Query          string                  `json:"query"`
			Action         json.RawMessage         `json:"action"`
			Summary        []string                `json:"summary"`
			ExitCode       *int                    `json:"exitCode"`
			CommandActions []historyCommandAction  `json:"commandActions"`
			Targets        []historyActivityTarget `json:"targets"`
			Changes        []struct {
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
		ThreadSettings struct {
			Model             string `json:"model"`
			Effort            string `json:"effort"`
			PermissionProfile string `json:"permission_profile"`
			Sandbox           string `json:"sandbox"`
			ApprovalPolicy    string `json:"approval_policy"`
			ApprovalsReviewer string `json:"approvals_reviewer"`
			CollaborationMode struct {
				Mode string `json:"mode"`
			} `json:"collaborationMode"`
		} `json:"threadSettings"`
	}
	if json.Unmarshal(ev.Params, &p) != nil {
		return nil
	}
	tid := firstNonEmpty(p.ThreadID, p.Thread)
	if (ev.Event == "turn/started" || ev.Event == "turn/completed") && tid != "" && !isSubagentOrInternalThread(tid, ev.Params) {
		m.bumpSessionIfPresent(tid)
	}
	var bgNotifyCmd tea.Cmd
	if ev.Event == "turn/completed" || ev.Event == "error" {
		if ev.Event == "turn/completed" && tid != "" {
			m.cancelNotifDecisionsForThread(tid)
		}
		bgNotifyCmd = m.maybeNotifyHubEvent(ev)
	}
	if m.threadID == "" || (tid != "" && tid != m.threadID) {
		return bgNotifyCmd
	}

	switch ev.Event {
	case "thread/options/updated":
		parsed := parseSessionOptionsFull(ev.Params)
		if parsed.Model != "" {
			m.modelID = parsed.Model
		}
		if parsed.Mode != "" {
			m.mode = parsed.Mode
			m.planMode = strings.EqualFold(parsed.Mode, "plan")
		}
		if parsed.HasOptions {
			m.effort = parsed.ThoughtLevel
		} else if parsed.ThoughtLevel != "" {
			m.effort = parsed.ThoughtLevel
		}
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
	case "thread/tokenUsage/updated":
		if m.agentID != "" || m.usage != nil {
			updated := applyTokenUsageParams(m.usage, ev.Params)
			if updated != nil {
				m.usage = updated
			}
		}
	case "thread/settings/updated":
		if sm := strings.TrimSpace(p.ThreadSettings.Model); sm != "" {
			m.modelID = sm
		}
		if se := strings.TrimSpace(p.ThreadSettings.Effort); se != "" {
			m.effort = se
		}
		if smode := strings.TrimSpace(p.ThreadSettings.CollaborationMode.Mode); smode != "" {
			m.mode = smode
			m.planMode = strings.EqualFold(smode, "plan")
		}
		if sp := strings.TrimSpace(p.ThreadSettings.PermissionProfile); sp != "" {
			m.permissionProfile = sp
		}
		if sb := strings.TrimSpace(p.ThreadSettings.Sandbox); sb != "" {
			m.permissionSandbox = sb
		}
		if ap := strings.TrimSpace(p.ThreadSettings.ApprovalPolicy); ap != "" {
			m.approvalPolicy = ap
		}
		if ar := strings.TrimSpace(p.ThreadSettings.ApprovalsReviewer); ar != "" {
			m.approvalsReviewer = ar
		}
	case "turn/started":
		m.pendingTurn = false
		m.stoppingTurn = false
		m.activeTurn = firstNonEmpty(p.Turn.ID, p.TurnID)
		if p.ElapsedMs != nil && *p.ElapsedMs > 0 {
			m.turnStartedAt = time.Now().Add(-time.Duration(*p.ElapsedMs) * time.Millisecond)
		} else {
			for _, candidate := range []*int64{p.StartedAtMs, p.StartedAt, p.Turn.StartedAt} {
				if candidate != nil && *candidate > 0 {
					if *candidate < 1_000_000_000_000 {
						m.turnStartedAt = time.Unix(*candidate, 0)
					} else {
						m.turnStartedAt = time.UnixMilli(*candidate)
					}
					break
				}
			}
			if m.turnStartedAt.IsZero() {
				m.turnStartedAt = time.Now()
			}
		}
		return m.ensureSpinnerCmd()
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
			return m.enqueueAssistantDelta(p.ItemID, delta)
		}
	case "item/reasoning/summaryTextDelta":
		isReplay := ev.Seq > 0 && ev.Seq <= m.historySeq
		if isReplay && p.ItemID != "" && m.historyTools[p.ItemID] {
			return nil
		}
		if p.Delta != "" {
			m.appendReasoningDelta(p.ItemID, p.Delta)
			return m.ensureSpinnerCmd()
		}
	case "item/started":
		now := time.Now()
		isReplay := ev.Seq > 0 && ev.Seq <= m.historySeq
		normID := p.Item.ID
		if p.Item.Type == "agentActivity" {
			normID = normalizeAgentActivityID(p.Item.ID, p.Item.Targets)
		}
		if isReplay && normID != "" && m.historyTools[normID] {
			return nil
		}
		m.flushStreamPacer()
		switch p.Item.Type {
		case "reasoning":
			m.appendToolEvent(ToolEvent{
				ID:        normID,
				Kind:      "thought",
				Status:    "running",
				StartedAt: now,
			})
			return m.ensureSpinnerCmd()
		case "commandExecution":
			kind, title := classifyCommandTool(p.Item.Command, p.Item.CommandActions)
			m.appendToolEvent(ToolEvent{
				ID:        normID,
				Kind:      kind,
				Title:     title,
				Status:    "running",
				StartedAt: now,
			})
			return m.ensureSpinnerCmd()
		case "fileChange":
			title := firstNonEmpty(joinUniqueHistoryPaths(p.Item.Changes, nil), "file change")
			m.appendToolEvent(ToolEvent{
				ID:        normID,
				Kind:      "file",
				Title:     singleLineTruncate(hubclient.SanitizeTerminalText(title), 120),
				Status:    "running",
				StartedAt: now,
			})
			return m.ensureSpinnerCmd()
		case "webSearch":
			title := parseWebActivityTitle(p.Item.Action, p.Item.Query)
			m.appendToolEvent(ToolEvent{
				ID:        normID,
				Kind:      "search",
				Title:     singleLineTruncate(hubclient.SanitizeTerminalText(title), 120),
				Status:    "running",
				StartedAt: now,
			})
			return m.ensureSpinnerCmd()
		case "agentActivity":
			title := parseAgentActivityTitle(p.Item.Action, p.Item.Targets)
			m.appendToolEvent(ToolEvent{
				ID:        normID,
				Kind:      "tool",
				Title:     firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "agent activity"),
				Status:    "running",
				StartedAt: now,
			})
			return m.ensureSpinnerCmd()
		}
	case "item/completed":
		isReplay := ev.Seq > 0 && ev.Seq <= m.historySeq
		switch p.Item.Type {
		case "reasoning":
			fallback := strings.TrimSpace(hubclient.SanitizeTerminalText(firstNonEmpty(strings.Join(p.Item.Summary, "\n"), p.Item.Text)))
			if isReplay && p.Item.ID != "" && m.historyTools[p.Item.ID] {
				fallback = ""
			}
			m.completeReasoningEvent(p.Item.ID, fallback)
		case "commandExecution", "fileChange", "webSearch", "agentActivity":
			normID := p.Item.ID
			status := normalizeToolStatus(p.Item.Status, p.Item.ExitCode)
			newTitle := ""
			if p.Item.Type == "agentActivity" {
				normID = normalizeAgentActivityID(p.Item.ID, p.Item.Targets)
				status = agentActivityStatus(p.Item.Status, p.Item.Action, p.Item.Targets)
				newTitle = firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(parseAgentActivityTitle(p.Item.Action, p.Item.Targets)), 120), "agent activity")
			}
			if status == "running" {
				status = "completed"
			}
			if !m.completeToolEvent(normID, status, newTitle, p.Item.ExitCode) {
				if isReplay && normID != "" && m.historyTools[normID] {
					return nil
				}
				switch p.Item.Type {
				case "commandExecution":
					kind, title := classifyCommandTool(p.Item.Command, p.Item.CommandActions)
					m.appendToolEvent(ToolEvent{ID: normID, Kind: kind, Title: title, Status: status, ExitCode: p.Item.ExitCode})
				case "fileChange":
					title := firstNonEmpty(joinUniqueHistoryPaths(p.Item.Changes, nil), "file change")
					m.appendToolEvent(ToolEvent{ID: normID, Kind: "file", Title: singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), Status: status, ExitCode: p.Item.ExitCode})
				case "webSearch":
					title := parseWebActivityTitle(p.Item.Action, p.Item.Query)
					m.appendToolEvent(ToolEvent{ID: normID, Kind: "search", Title: singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), Status: status})
				case "agentActivity":
					if newTitle != "" {
						m.appendToolEvent(ToolEvent{ID: normID, Kind: "tool", Title: newTitle, Status: status})
					}
				}
			}
		case "agentMessage":
			m.flushStreamPacer()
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
				m.flushStreamPacer()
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
		m.flushStreamPacer()
		m.activeTurn = ""
		m.pendingTurn = false
		m.stoppingTurn = false
		m.turnStartedAt = time.Time{}
		clear(m.streamed)
		settleStatus := "completed"
		if p.Turn.Status == "failed" {
			settleStatus = "failed"
		}
		for i := len(m.messages) - 1; i >= 0; i-- {
			if m.messages[i].Role != "assistant" {
				continue
			}
			changed := m.messages[i].Streaming
			m.messages[i].Streaming = false
			for j := range m.messages[i].Tools {
				if m.messages[i].Tools[j].Status == "running" {
					m.messages[i].Tools[j].Status = settleStatus
					if !m.messages[i].Tools[j].StartedAt.IsZero() && m.messages[i].Tools[j].Duration == 0 {
						m.messages[i].Tools[j].Duration = time.Since(m.messages[i].Tools[j].StartedAt)
					}
					changed = true
				}
			}
			if changed {
				m.messages[i].Rev++
			}
		}
		if p.Turn.Status == "failed" {
			m.appendSystemMsg("Turn failed.", true)
		} else if p.Turn.Status == "interrupted" {
			m.appendSystemMsg("Turn interrupted.", false)
		}
		if m.hub != nil && m.threadID != "" {
			return m.refreshUsageCmd(false)
		}
		return nil
	case "error":
		m.flushStreamPacer()
		m.appendSystemMsg("Runtime error; inspect thread history.", true)
	}
	return nil
}

func (m *Model) appendAssistantDelta(itemID, delta string) {
	if n := len(m.messages); n > 0 && m.messages[n-1].Role == "assistant" && m.messages[n-1].Streaming {
		m.messages[n-1].Text += delta
		m.messages[n-1].Rev++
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
	if te.ID != "" {
		for i := len(m.messages) - 1; i >= 0; i-- {
			for j := range m.messages[i].Tools {
				if m.messages[i].Tools[j].ID == te.ID {
					tl := &m.messages[i].Tools[j]
					if tl.Status == "running" && te.Status != "" && te.Status != "running" {
						tl.Status = te.Status
						if te.Title != "" {
							tl.Title = te.Title
						}
						if te.ExitCode != nil {
							tl.ExitCode = te.ExitCode
						}
						if !tl.StartedAt.IsZero() && tl.Duration == 0 {
							tl.Duration = time.Since(tl.StartedAt)
						}
						m.messages[i].Rev++
					}
					return
				}
			}
		}
	}
	if n := len(m.messages); n > 0 && m.messages[n-1].Role == "assistant" && m.messages[n-1].Streaming {
		m.messages[n-1].Tools = append(m.messages[n-1].Tools, te)
		m.messages[n-1].Rev++
		return
	}
	m.messages = append(m.messages, ChatMessage{
		Role:      "assistant",
		Streaming: true,
		Tools:     []ToolEvent{te},
		CreatedAt: time.Now(),
	})
}

func (m *Model) appendReasoningDelta(itemID, delta string) {
	clean := hubclient.SanitizeTerminalText(delta)
	if clean == "" {
		return
	}
	if itemID != "" {
		for i := len(m.messages) - 1; i >= 0; i-- {
			for j := len(m.messages[i].Tools) - 1; j >= 0; j-- {
				tl := &m.messages[i].Tools[j]
				if tl.Kind == "thought" && tl.ID == itemID {
					if len(tl.Detail) < 2048 {
						tl.Detail = truncateUTF8(tl.Detail+clean, 2048)
						tl.Title = singleLineTruncate(tl.Detail, 96)
					}
					m.messages[i].Rev++
					return
				}
			}
		}
	}
	if n := len(m.messages); n == 0 || m.messages[n-1].Role != "assistant" || !m.messages[n-1].Streaming {
		m.messages = append(m.messages, ChatMessage{
			Role:      "assistant",
			Streaming: true,
			CreatedAt: time.Now(),
		})
	}
	msg := &m.messages[len(m.messages)-1]
	idx := -1
	for i := len(msg.Tools) - 1; i >= 0; i-- {
		if msg.Tools[i].Kind == "thought" && msg.Tools[i].Status == "running" && (itemID == "" || msg.Tools[i].ID == "" || msg.Tools[i].ID == itemID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		msg.Tools = append(msg.Tools, ToolEvent{
			ID:        itemID,
			Kind:      "thought",
			Status:    "running",
			StartedAt: time.Now(),
		})
		idx = len(msg.Tools) - 1
	}
	tl := &msg.Tools[idx]
	if len(tl.Detail) < 2048 {
		tl.Detail = truncateUTF8(tl.Detail+clean, 2048)
		tl.Title = singleLineTruncate(tl.Detail, 96)
	}
	msg.Rev++
}

func (m *Model) completeReasoningEvent(itemID, fallbackText string) {
	for i := len(m.messages) - 1; i >= 0; i-- {
		for j := len(m.messages[i].Tools) - 1; j >= 0; j-- {
			tl := &m.messages[i].Tools[j]
			if tl.Kind != "thought" {
				continue
			}
			if (itemID != "" && tl.ID == itemID) || (itemID == "" && tl.Status == "running") {
				tl.Status = "completed"
				if !tl.StartedAt.IsZero() && tl.Duration == 0 {
					tl.Duration = time.Since(tl.StartedAt)
				}
				if strings.TrimSpace(tl.Detail) == "" && fallbackText != "" {
					tl.Detail = truncateUTF8(fallbackText, 2048)
					tl.Title = singleLineTruncate(fallbackText, 96)
				}
				m.messages[i].Rev++
				return
			}
		}
	}
	if fallbackText != "" {
		m.appendToolEvent(ToolEvent{
			ID:     itemID,
			Kind:   "thought",
			Title:  singleLineTruncate(fallbackText, 96),
			Detail: truncateUTF8(fallbackText, 2048),
			Status: "completed",
		})
	}
}

func (m *Model) completeToolEvent(itemID, status, newTitle string, exitCode *int) bool {
	for i := len(m.messages) - 1; i >= 0; i-- {
		for j := len(m.messages[i].Tools) - 1; j >= 0; j-- {
			tl := &m.messages[i].Tools[j]
			if (itemID != "" && tl.ID == itemID) || (itemID == "" && tl.Status == "running") {
				tl.Status = status
				tl.ExitCode = exitCode
				if newTitle != "" {
					tl.Title = newTitle
				}
				if !tl.StartedAt.IsZero() && tl.Duration == 0 {
					tl.Duration = time.Since(tl.StartedAt)
				}
				m.messages[i].Rev++
				return true
			}
		}
	}
	return false
}

func (m *Model) appendSystemMsg(text string, isErr bool) {
	m.flushStreamPacer()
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
	if m.activeOrchRunID != "" {
		allowed := orchRunStepThreadIDs(m.activeOrchRun())
		for _, d := range m.allDecisions {
			if d.ThreadID == "" || allowed[d.ThreadID] {
				vis = append(vis, d)
			}
		}
		m.decisions = vis
		return
	}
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
	ws := m.orchWorkspace()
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

func (m *Model) loadAgentsFastCmd() tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		raw, err := hub.Call(actx, "agents/list", map[string]any{"workspace": ws})
		if err != nil {
			return agentsLoadedMsg{err: err}
		}
		return agentsLoadedMsg{agents: parseAgentsList(raw)}
	}
}

func (m *Model) loadModelsCmd(agentID string) tea.Cmd {
	hub := m.hub
	ws := m.workspace
	ctx := m.ctx
	if hub == nil || strings.TrimSpace(agentID) == "" {
		return nil
	}
	return func() tea.Msg {
		mctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		raw, err := hub.Call(mctx, "models/list", map[string]any{"agent": agentID, "workspace": ws})
		if err != nil {
			return modelsLoadedMsg{agent: agentID, err: err}
		}
		return modelsLoadedMsg{agent: agentID, models: parseModelsList(raw)}
	}
}

func (m *Model) startThreadAndSendCmd(agent AgentInfo, workspace, reqModel, reqMode, text string, atts []AttachmentItem) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	m.openGen++
	gen := m.openGen
	m.pendingBootstrapOpen = false
	if workspace == "" {
		workspace = m.workspace
	}
	cachedModels := slices.Clone(m.modelsCache[agent.ID])
	cachedSlash := slices.Clone(m.slashCache[slashCacheKey(agent.ID, workspace)])
	reqEffort := strings.TrimSpace(m.effort)
	reqPermMode := strings.TrimSpace(m.permissionMode)
	clonedAtts := slices.Clone(atts)
	if hub == nil {
		return func() tea.Msg {
			return homePromptStartedMsg{
				opened:             threadOpenedMsg{gen: gen, err: errHubReconnecting},
				restoreText:        text,
				restoreAttachments: clonedAtts,
			}
		}
	}
	return func() tea.Msg {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		loadedModels := cachedModels
		startModel := strings.TrimSpace(reqModel)
		if startModel == "" && agent.HasCapability("requires_start_model") {
			if len(loadedModels) == 0 {
				if rawModels, merr := hub.Call(sctx, "models/list", map[string]any{"agent": agent.ID, "workspace": workspace}); merr == nil {
					loadedModels = parseModelsList(rawModels)
				}
			}
			startModel = defaultModelID(loadedModels)
		}
		startParams := map[string]any{"agent": agent.ID, "workspace": workspace}
		if startModel != "" {
			startParams["model"] = startModel
		}
		supportsStartOpts := agent.HasCapability("start_options") && agent.HasCapability("session_options")
		if supportsStartOpts {
			if reqEffort != "" {
				startParams["effort"] = reqEffort
			}
			if mMode := strings.TrimSpace(reqMode); mMode != "" && mMode != "default" {
				startParams["mode"] = mMode
			}
		} else {
			if mMode := strings.TrimSpace(reqMode); mMode != "" && mMode != "default" && agent.HasCapability("session_options") {
				startParams["mode"] = mMode
			}
			if reqPermMode != "" && reqPermMode != "host-default" && agent.HasCapability("permission_profiles") {
				startParams["permission_mode"] = reqPermMode
			}
		}
		startRes, startErr := hub.Call(sctx, "threads/start", startParams)
		if startErr != nil {
			return homePromptStartedMsg{
				opened:             threadOpenedMsg{gen: gen, err: startErr},
				restoreText:        text,
				restoreAttachments: clonedAtts,
			}
		}
		var started struct {
			Model  string `json:"model"`
			Effort string `json:"effort"`
			Thread struct {
				ID    string `json:"id"`
				Model string `json:"model"`
				Mode  string `json:"mode"`
			} `json:"thread"`
		}
		if json.Unmarshal(startRes, &started) != nil || started.Thread.ID == "" {
			return homePromptStartedMsg{
				opened:             threadOpenedMsg{gen: gen, err: errors.New("runtime returned empty thread ID")},
				restoreText:        text,
				restoreAttachments: clonedAtts,
			}
		}
		threadID := started.Thread.ID
		effModel := firstNonEmpty(started.Model, started.Thread.Model, startModel)
		effEffort := firstNonEmpty(started.Effort, reqEffort)
		effMode := firstNonEmpty(started.Thread.Mode, reqMode)
		if strings.TrimSpace(reqMode) == "plan" && !agent.HasCapability("session_options") {
			modeParams := map[string]any{"thread_id": threadID, "workspace": workspace, "mode": "plan"}
			if modeModel := firstNonEmpty(effModel, defaultModelID(loadedModels)); modeModel != "" {
				modeParams["model"] = modeModel
			}
			if effEffort != "" {
				modeParams["effort"] = effEffort
			}
			_, _ = hub.Call(sctx, "threads/mode", modeParams)
			effMode = "plan"
		}

		params := map[string]any{"thread_id": threadID, "workspace": workspace, "text": text}
		if len(clonedAtts) > 0 {
			wireAtts := make([]map[string]string, 0, len(clonedAtts))
			for _, a := range clonedAtts {
				wireAtts = append(wireAtts, map[string]string{"path": a.Path, "kind": a.Kind})
			}
			params["attachments"] = wireAtts
		}
		if effModel != "" && agent.ID != "antigravity" {
			params["model"] = effModel
		}
		if effEffort != "" && agent.ID != "antigravity" {
			params["effort"] = effEffort
		}
		rawTurn, turnErr := hub.Call(sctx, "turn/start", params)
		var turnID string
		if turnErr == nil {
			var res struct {
				Turn struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"turn"`
			}
			if json.Unmarshal(rawTurn, &res) == nil && res.Turn.Status != "completed" && res.Turn.Status != "failed" && res.Turn.Status != "interrupted" {
				turnID = res.Turn.ID
			}
		}
		opened := openThreadStage1(sctx, hub, agent, threadID, workspace, false, effModel, effMode, loadedModels, cachedSlash, nil)
		opened.gen = gen
		if opened.effort == "" && effEffort != "" {
			opened.effort = effEffort
		}
		if opened.err != nil {
			// If turn/start failed on a brand-new thread whose threads/read isn't populated yet, open the empty session cleanly.
			opened = threadOpenedMsg{
				gen:        gen,
				threadID:   threadID,
				agent:      agent.ID,
				workspace:  workspace,
				model:      effModel,
				mode:       effMode,
				effort:     effEffort,
				models:     loadedModels,
				slashCmds:  cachedSlash,
				historySeq: hub.LastCursor(),
			}
		}
		if turnErr != nil {
			return homePromptStartedMsg{
				opened:             opened,
				restoreText:        text,
				restoreAttachments: clonedAtts,
				turnErr:            turnErr,
			}
		}
		return homePromptStartedMsg{opened: opened, turnID: turnID}
	}
}

func (m *Model) openThreadCmd(agent AgentInfo, threadID, ws string, startNew bool) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	m.openGen++
	gen := m.openGen
	m.pendingBootstrapOpen = false
	m.lastBlockedThreadID = ""
	m.lastBlockedAgent = ""
	m.lastBlockedWorkspace = ""
	if ws == "" {
		ws = m.workspace
	}
	if hub == nil {
		return func() tea.Msg { return threadOpenedMsg{gen: gen, err: errHubReconnecting} }
	}
	cachedModels := slices.Clone(m.modelsCache[agent.ID])
	cachedSlash := slices.Clone(m.slashCache[slashCacheKey(agent.ID, ws)])
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		res := openThreadStage1(octx, hub, agent, threadID, ws, startNew, "", "", cachedModels, cachedSlash, nil)
		res.gen = gen
		return res
	}
}

func (m *Model) hydrateThreadMetaCmd(gen uint64, agent AgentInfo, threadID, ws string, needStatus, needModels, needCommands bool) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil || (!needStatus && !needModels && !needCommands) {
		return nil
	}
	if ws == "" {
		ws = m.workspace
	}
	return func() tea.Msg {
		hctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		res := hydrateThreadMeta(hctx, hub, agent, threadID, ws, needStatus, needModels, needCommands)
		res.gen = gen
		return res
	}
}

func (m *Model) refreshUsageCmd(forceReload bool) tea.Cmd {
	hub := m.hub
	gen := m.openGen
	tid := m.threadID
	agentID := m.agentID
	ws := m.workspace
	targetWS := ws
	ctx := m.ctx
	if hub == nil {
		if forceReload {
			return func() tea.Msg {
				return usageLoadedMsg{gen: gen, threadID: tid, agent: agentID, err: errHubReconnecting}
			}
		}
		return nil
	}
	targetID := tid
	ownedOpenThread := tid != ""
	if targetID == "" {
		for _, s := range m.sessions {
			if agentID == "" || s.Agent == agentID {
				targetID = s.ID
				targetWS = firstNonEmpty(s.Workspace, ws)
				if agentID == "" {
					agentID = s.Agent
				}
				break
			}
		}
	}
	if targetID == "" {
		if forceReload {
			return func() tea.Msg {
				return usageLoadedMsg{gen: gen, threadID: tid, agent: agentID, err: errors.New("open or start a chat first to inspect live usage limits")}
			}
		}
		return nil
	}
	return func() tea.Msg {
		uctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		raw, err := fetchThreadStatus(uctx, hub, targetID, targetWS, forceReload, ownedOpenThread)
		if err != nil {
			return usageLoadedMsg{gen: gen, threadID: tid, agent: agentID, err: err}
		}
		_, _, _, usage := parseThreadStatus(raw)
		return usageLoadedMsg{gen: gen, threadID: tid, agent: agentID, usage: usage}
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
	gen := m.openGen
	tid := m.threadID
	ws := m.workspace
	agentID := m.agentID
	activeTurn := m.activeTurn
	ag := m.findAgent(agentID)
	modelID := m.modelID
	effort := strings.TrimSpace(m.effort)
	ctx := m.ctx
	clonedAtts := slices.Clone(atts)
	if hub == nil {
		return func() tea.Msg {
			return rpcNoticeMsg{text: errHubReconnecting.Error(), isError: true, restoreGen: gen, restoreThreadID: tid, restoreText: text, restoreAttachments: clonedAtts}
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
		} else {
			if modelID != "" && agentID != "antigravity" {
				params["model"] = modelID
			}
			if effort != "" && agentID != "antigravity" {
				params["effort"] = effort
			}
		}
		if _, err := hub.Call(sctx, method, params); err != nil {
			return rpcNoticeMsg{text: err.Error(), isError: true, restoreGen: gen, restoreThreadID: tid, restoreText: text, restoreAttachments: clonedAtts}
		}
		return rpcNoticeMsg{restoreGen: gen, restoreThreadID: tid}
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
		lastIdx := len(m.attachments) - 1
		label := attachmentDisplayLabel(m.attachments, lastIdx)
		if truncated {
			m.setToast(fmt.Sprintf("Attached %d item(s); max %d reached", added, maxAttachments))
		} else {
			m.setToast(fmt.Sprintf("Attached %s (%d/%d queued)", label, len(m.attachments), maxAttachments))
		}
	} else if truncated {
		m.setToast(fmt.Sprintf("Maximum %d attachments reached", maxAttachments))
	}
	return added
}

func (m *Model) interruptCmd() tea.Cmd {
	hub := m.hub
	gen := m.openGen
	tid := m.threadID
	turnID := m.activeTurn
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg {
			return rpcNoticeMsg{text: errHubReconnecting.Error(), isError: true, restoreGen: gen, restoreThreadID: tid, clearStopping: true}
		}
	}
	return func() tea.Msg {
		ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := hub.Call(ictx, "turn/interrupt", map[string]any{"thread_id": tid, "turn_id": turnID, "workspace": ws}); err != nil {
			lower := strings.ToLower(err.Error())
			inactive := strings.Contains(lower, "no active turn") ||
				strings.Contains(lower, "not running") ||
				strings.Contains(lower, "no longer active") ||
				strings.Contains(lower, "not owned by this supervisor")
			return rpcNoticeMsg{text: err.Error(), isError: true, restoreGen: gen, restoreThreadID: tid, clearStopping: true, clearActiveTurn: inactive}
		}
		return rpcNoticeMsg{restoreGen: gen, restoreThreadID: tid}
	}
}

func (m *Model) setModeCmd(prevMode, targetMode string) tea.Cmd {
	hub := m.hub
	tid := m.threadID
	ws := m.workspace
	ag := m.findAgent(m.agentID)
	modelID := strings.TrimSpace(firstNonEmpty(m.modelID, defaultModelID(m.models)))
	effort := strings.TrimSpace(m.effort)
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg {
			return modeUpdatedMsg{threadID: tid, prevMode: prevMode, hasPrevMode: true, mode: targetMode, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		mctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if ag.HasCapability("session_options") {
			_, err := hub.Call(mctx, "threads/options/set", map[string]any{"thread_id": tid, "workspace": ws, "id": "mode", "value": targetMode})
			return modeUpdatedMsg{threadID: tid, prevMode: prevMode, hasPrevMode: true, mode: targetMode, err: err}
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
		if effort != "" {
			params["effort"] = effort
		}
		_, err := hub.Call(mctx, "threads/mode", params)
		return modeUpdatedMsg{threadID: tid, prevMode: prevMode, hasPrevMode: true, mode: targetMode, err: err}
	}
}

func (m *Model) setOptionCmd(optionID, prevValue, value, label string) tea.Cmd {
	hub := m.hub
	tid := m.threadID
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg {
			return optionUpdatedMsg{
				threadID:  tid,
				optionID:  optionID,
				prevValue: prevValue,
				value:     value,
				label:     label,
				err:       errHubReconnecting,
			}
		}
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		raw, err := hub.Call(octx, "threads/options/set", map[string]any{"thread_id": tid, "workspace": ws, "id": optionID, "value": value})
		if err != nil {
			return optionUpdatedMsg{
				threadID:  tid,
				optionID:  optionID,
				prevValue: prevValue,
				value:     value,
				label:     label,
				err:       err,
			}
		}
		return optionUpdatedMsg{
			threadID:   tid,
			optionID:   optionID,
			prevValue:  prevValue,
			value:      value,
			label:      label,
			rawOptions: raw,
		}
	}
}

func (m *Model) loadOlderHistoryCmd() tea.Cmd {
	hub := m.hub
	gen := m.openGen
	tid := m.threadID
	ws := m.workspace
	cursor := m.historyCursor
	ctx := m.ctx
	if hub == nil || tid == "" || cursor == "" {
		return nil
	}
	return func() tea.Msg {
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		raw, err := hub.Call(rctx, "threads/read", map[string]any{
			"thread_id":     tid,
			"workspace":     ws,
			"include_turns": true,
			"cursor":        cursor,
			"limit":         defaultHistoryReadLimit,
		})
		if err != nil {
			return olderHistoryLoadedMsg{gen: gen, threadID: tid, err: err}
		}
		var hist historyWirePayload
		if json.Unmarshal(raw, &hist) != nil {
			return olderHistoryLoadedMsg{gen: gen, threadID: tid, err: errors.New("invalid threads/read response")}
		}
		return olderHistoryLoadedMsg{
			gen:        gen,
			threadID:   tid,
			messages:   decodeHistoryMessages(hist.Messages),
			nextCursor: strings.TrimSpace(hist.NextCursor),
		}
	}
}

func (m *Model) loadPermissionsCmd(applyProfile string) tea.Cmd {
	hub := m.hub
	gen := m.openGen
	tid := m.threadID
	ws := m.workspace
	ctx := m.ctx
	if hub == nil || tid == "" {
		return func() tea.Msg {
			return permissionsLoadedMsg{gen: gen, threadID: tid, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		params := map[string]any{"thread_id": tid, "workspace": ws}
		if strings.TrimSpace(applyProfile) != "" {
			params["profile"] = strings.TrimSpace(applyProfile)
		}
		raw, err := hub.Call(pctx, "threads/permissions", params)
		if err != nil {
			return permissionsLoadedMsg{gen: gen, threadID: tid, err: err}
		}
		prof, sb, ap, rev, list := parseSessionPermissions(raw)
		if prof == "" && applyProfile != "" {
			prof = applyProfile
		}
		return permissionsLoadedMsg{
			gen:               gen,
			threadID:          tid,
			profile:           prof,
			sandbox:           sb,
			approvalPolicy:    ap,
			approvalsReviewer: rev,
			profiles:          list,
		}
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

func (m *Model) scheduleSessionsRefreshCmd() tea.Cmd {
	if m.hub == nil || !m.connected {
		return nil
	}
	m.sessionsRefreshSeq++
	seq := m.sessionsRefreshSeq
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg {
		return sessionsRefreshTickMsg{seq: seq}
	})
}

func (m *Model) refreshSessionsCmd() tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	if len(m.agents) == 0 {
		return m.bootstrapCmd()
	}
	agents := slices.Clone(m.agents)
	m.sessionsRefreshGen++
	gen := m.sessionsRefreshGen
	return func() tea.Msg {
		sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		return sessionsRefreshedMsg{gen: gen, sessions: fetchSessions(sctx, hub, agents, ws)}
	}
}

func (m *Model) clampSessionOverlaySelection() {
	if m.overlay != OverlaySessionPicker {
		return
	}
	opts := m.activeOverlayOptions()
	if len(opts) == 0 {
		m.ovSelected = 0
	} else if m.ovSelected >= len(opts) {
		m.ovSelected = len(opts) - 1
	}
}

func (m *Model) updateSessionTitle(tid, title string) bool {
	for i := range m.sessions {
		if m.sessions[i].ID == tid {
			m.sessions[i].Title = title
			return true
		}
	}
	return false
}

func (m *Model) pruneLocalSessions(ids []string) {
	if len(ids) == 0 || len(m.sessions) == 0 {
		return
	}
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		if clean := strings.TrimSpace(id); clean != "" {
			drop[clean] = true
		}
	}
	kept := make([]SessionItem, 0, len(m.sessions))
	for _, s := range m.sessions {
		if !drop[s.ID] {
			kept = append(kept, s)
		}
	}
	m.sessions = kept
	m.clampSessionOverlaySelection()
}

func (m *Model) bumpSessionIfPresent(tid string) {
	now := time.Now().UnixMilli()
	for i := range m.sessions {
		if m.sessions[i].ID == tid {
			item := m.sessions[i]
			item.UpdatedAt = now
			copy(m.sessions[1:i+1], m.sessions[0:i])
			m.sessions[0] = item
			m.clampSessionOverlaySelection()
			return
		}
	}
}

func isSubagentOrInternalThread(tid string, raw json.RawMessage) bool {
	for _, prefix := range []string{"cc-sub:", "oc-sub:", "agy-sub:"} {
		if strings.HasPrefix(tid, prefix) {
			return true
		}
	}
	if len(raw) == 0 {
		return false
	}
	var meta struct {
		IsSubagent bool `json:"is_subagent"`
		Subagent   bool `json:"subagent"`
		IsOrchStep bool `json:"is_orch_step"`
	}
	if json.Unmarshal(raw, &meta) == nil {
		return meta.IsSubagent || meta.Subagent || meta.IsOrchStep
	}
	return false
}

func (m *Model) refreshWorktreesCmd() tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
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

func (m *Model) loadAccountsCmd(refresh bool) tea.Cmd {
	hub := m.hub
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountsLoadedMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		params := map[string]any{}
		if ws != "" {
			params["workspace"] = ws
		}
		if refresh {
			params["refresh"] = true
		}
		raw, err := hub.Call(actx, "accounts/list", params)
		if err != nil {
			return accountsLoadedMsg{err: err}
		}
		return accountsLoadedMsg{summaries: parseAccountSummaries(raw)}
	}
}

func (m *Model) switchAccountCmd(agentID, accountID, integration string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		params := map[string]any{"agent": agentID, "account_id": accountID}
		if integration != "" {
			params["integration"] = integration
		}
		if _, err := hub.Call(actx, "accounts/switch", params); err != nil {
			return accountActionMsg{err: err}
		}
		return accountActionMsg{
			toast:         fmt.Sprintf("Switched %s account to %s", agentID, accountID),
			refreshAgents: true,
		}
	}
}

func (m *Model) createAccountCmd(agentID, label string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, err := hub.Call(actx, "accounts/create", map[string]any{"agent": agentID, "label": label}); err != nil {
			return accountActionMsg{err: err}
		}
		return accountActionMsg{
			toast:         fmt.Sprintf("Created %s profile %q", agentID, label),
			refreshAgents: true,
		}
	}
}

func (m *Model) deleteAccountCmd(agentID, accountID string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if _, err := hub.Call(actx, "accounts/delete", map[string]any{"agent": agentID, "account_id": accountID}); err != nil {
			return accountActionMsg{err: err}
		}
		return accountActionMsg{
			toast:         fmt.Sprintf("Deleted %s account %s", agentID, accountID),
			refreshAgents: true,
		}
	}
}

func (m *Model) startAccountLoginCmd(agentID, accountID string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		raw, err := hub.Call(lctx, "accounts/login/start", map[string]any{"agent": agentID, "account_id": accountID})
		if err != nil {
			return accountActionMsg{err: err}
		}
		info := parseAccountLoginInfo(raw)
		toast := "Login initiated"
		clearLogin := false
		refresh := false
		if info != nil {
			switch info.Mode {
			case "completed":
				toast = firstNonEmpty(info.Note, "Account is already signed in")
				clearLogin = true
				refresh = true
			case "unsupported":
				toast = firstNonEmpty(info.Note, "Host manages authentication externally")
				clearLogin = true
			case "device_code":
				toast = fmt.Sprintf("Device code %s · open %s", info.UserCode, info.VerificationURL)
			case "host_cli":
				toast = fmt.Sprintf("Run on host: %s", info.Command)
			}
		}
		return accountActionMsg{toast: toast, refreshAgents: refresh, login: info, clearLogin: clearLogin}
	}
}

func (m *Model) cancelAccountLoginCmd(loginID string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := hub.Call(lctx, "accounts/login/cancel", map[string]any{"login_id": loginID}); err != nil {
			return accountActionMsg{err: err}
		}
		return accountActionMsg{toast: "Cancelled account sign-in", clearLogin: true}
	}
}

func (m *Model) loadOrchOverviewCmd() tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return orchLoadedMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		params := map[string]any{}
		if ws != "" {
			params["workspace"] = ws
		}
		cfgRaw, cfgErr := hub.Call(octx, "orchestrator/config/get", params)
		if cfgErr != nil {
			return orchLoadedMsg{err: cfgErr}
		}
		runsRaw, runsErr := hub.Call(octx, "orchestrator/run/list", params)
		if runsErr != nil {
			return orchLoadedMsg{cfg: parseOrchConfig(cfgRaw), err: runsErr}
		}
		return orchLoadedMsg{
			cfg:  parseOrchConfig(cfgRaw),
			runs: parseOrchRuns(runsRaw),
		}
	}
}

func (m *Model) setOrchAutoCmd() tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
	ctx := m.ctx
	curCfg := m.orchConfig
	hasCur := curCfg != nil
	worktreeIso := true
	planApp := true
	deployApp := true
	reuseThreads := true
	var budget int64
	if curCfg != nil {
		worktreeIso = curCfg.WorktreeIsolation
		planApp = curCfg.RequirePlanApproval
		deployApp = curCfg.RequireDeployApproval
		reuseThreads = curCfg.ReuseRoleThreads
		budget = curCfg.SoftTokenBudget
	}
	if hub == nil {
		return func() tea.Msg { return orchActionMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		params := map[string]any{
			"roles": map[string]any{},
		}
		if hasCur {
			params["worktree_isolation"] = worktreeIso
			params["require_plan_approval"] = planApp
			params["require_deploy_approval"] = deployApp
			params["reuse_role_threads"] = reuseThreads
			params["soft_token_budget"] = budget
		}
		if ws != "" {
			params["workspace"] = ws
		}
		if _, err := hub.Call(octx, "orchestrator/config/set", params); err != nil {
			return orchActionMsg{err: err}
		}
		return orchActionMsg{toast: "Orchestrator roles reset to Auto defaults", reload: true}
	}
}

func (m *Model) setOrchRoleCmd(role, agent, model string) tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
	ctx := m.ctx
	curCfg := m.orchConfig
	roleKey := strings.ToLower(strings.TrimSpace(role))
	switch roleKey {
	case "planner", "implementer", "reviewer", "deployer":
	default:
		return func() tea.Msg {
			return orchActionMsg{err: errors.New("role must be planner, implementer, reviewer, or deployer")}
		}
	}
	if hub == nil {
		return func() tea.Msg { return orchActionMsg{err: errHubReconnecting} }
	}
	hasCur := curCfg != nil
	worktreeIso := true
	planApp := true
	deployApp := true
	reuseThreads := true
	var budget int64
	rolesSnapshot := make(map[string]map[string]any)
	if curCfg != nil {
		worktreeIso = curCfg.WorktreeIsolation
		planApp = curCfg.RequirePlanApproval
		deployApp = curCfg.RequireDeployApproval
		reuseThreads = curCfg.ReuseRoleThreads
		budget = curCfg.SoftTokenBudget
		for _, rr := range curCfg.Roles {
			if !rr.IsDefault && rr.Agent != "" {
				entry := map[string]any{"agent": rr.Agent}
				if rr.AccountID != "" {
					entry["account_id"] = rr.AccountID
				}
				if rr.Model != "" {
					entry["model"] = rr.Model
				}
				if rr.Effort != "" {
					entry["effort"] = rr.Effort
				}
				rolesSnapshot[rr.Role] = entry
			}
		}
	}
	cleanAgent := strings.ToLower(strings.TrimSpace(agent))
	cleanModel := strings.TrimSpace(model)
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if !hasCur {
			getParams := map[string]any{}
			if ws != "" {
				getParams["workspace"] = ws
			}
			raw, gerr := hub.Call(octx, "orchestrator/config/get", getParams)
			if gerr != nil {
				return orchActionMsg{err: fmt.Errorf("failed reading current orchestrator config: %w", gerr)}
			}
			parsed := parseOrchConfig(raw)
			if parsed == nil {
				return orchActionMsg{err: errors.New("invalid current orchestrator config response")}
			}
			worktreeIso = parsed.WorktreeIsolation
			planApp = parsed.RequirePlanApproval
			deployApp = parsed.RequireDeployApproval
			reuseThreads = parsed.ReuseRoleThreads
			budget = parsed.SoftTokenBudget
			for _, rr := range parsed.Roles {
				if !rr.IsDefault && rr.Agent != "" {
					entry := map[string]any{"agent": rr.Agent}
					if rr.AccountID != "" {
						entry["account_id"] = rr.AccountID
					}
					if rr.Model != "" {
						entry["model"] = rr.Model
					}
					if rr.Effort != "" {
						entry["effort"] = rr.Effort
					}
					rolesSnapshot[rr.Role] = entry
				}
			}
		}
		if cleanAgent == "" || cleanAgent == "auto" {
			delete(rolesSnapshot, roleKey)
		} else {
			entry := map[string]any{"agent": cleanAgent}
			if cleanModel != "" {
				entry["model"] = cleanModel
			}
			rolesSnapshot[roleKey] = entry
		}
		params := map[string]any{
			"roles":                   rolesSnapshot,
			"worktree_isolation":      worktreeIso,
			"require_plan_approval":   planApp,
			"require_deploy_approval": deployApp,
			"reuse_role_threads":      reuseThreads,
			"soft_token_budget":       budget,
		}
		if ws != "" {
			params["workspace"] = ws
		}
		if _, err := hub.Call(octx, "orchestrator/config/set", params); err != nil {
			return orchActionMsg{err: err}
		}
		label := cleanAgent
		if label == "" {
			label = "auto"
		}
		return orchActionMsg{toast: fmt.Sprintf("Set %s role to %s", roleKey, label), reload: true}
	}
}

func (m *Model) loadOrchRunCmd(runID string, gen uint64) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	cleanID := strings.TrimSpace(runID)
	if hub == nil {
		return func() tea.Msg { return orchRunLoadedMsg{gen: gen, runID: cleanID, err: errHubReconnecting} }
	}
	if cleanID == "" {
		return func() tea.Msg { return orchRunLoadedMsg{gen: gen, runID: cleanID, err: errors.New("run_id is required")} }
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		raw, err := hub.Call(octx, "orchestrator/run/get", map[string]any{"run_id": cleanID})
		if err != nil {
			return orchRunLoadedMsg{gen: gen, runID: cleanID, err: err}
		}
		run := parseOrchRunSingle(raw)
		if run == nil {
			return orchRunLoadedMsg{gen: gen, runID: cleanID, err: errors.New("orchestrator run not found")}
		}
		return orchRunLoadedMsg{gen: gen, runID: cleanID, run: run}
	}
}

func (m *Model) startOrchRunCmd(goal string) tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
	tid := m.threadID
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return orchActionMsg{err: errHubReconnecting} }
	}
	if ws == "" {
		return func() tea.Msg { return orchActionMsg{err: errors.New("workspace required to launch orchestrator")} }
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		params := map[string]any{"goal": goal, "workspace": ws}
		if tid != "" {
			params["source_thread_id"] = tid
		}
		raw, err := hub.Call(octx, "orchestrator/run/start", params)
		if err != nil {
			return orchActionMsg{err: err}
		}
		run := parseOrchRunSingle(raw)
		openID := ""
		if run != nil {
			openID = run.ID
		}
		return orchActionMsg{toast: "Orchestrator run started", reload: true, openRunID: openID, run: run}
	}
}

func callOrchRunMutation(ctx context.Context, hub HubTransport, method string, params map[string]any, toast string) orchActionMsg {
	if hub == nil {
		return orchActionMsg{err: errHubReconnecting}
	}
	octx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := hub.Call(octx, method, params)
	if err != nil {
		return orchActionMsg{err: err}
	}
	return orchActionMsg{toast: toast, reload: true, run: parseOrchRunSingle(raw)}
}

func (m *Model) orchRunActionCmd(method, runID, approveAction string) tea.Cmd {
	return m.orchRunActionWithFeedbackCmd(method, runID, approveAction, "")
}

func (m *Model) orchRunActionWithFeedbackCmd(method, runID, approveAction, feedback string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	cleanRunID := strings.TrimSpace(runID)
	cleanAction := strings.TrimSpace(approveAction)
	cleanFeedback := strings.TrimSpace(feedback)
	return func() tea.Msg {
		params := map[string]any{"run_id": cleanRunID}
		if method == "orchestrator/run/approve" {
			params["action"] = cleanAction
			if cleanFeedback != "" {
				params["feedback"] = cleanFeedback
			}
		}
		return callOrchRunMutation(ctx, hub, method, params, "Orchestrator updated: "+method)
	}
}

func (m *Model) orchRunFollowUpCmd(runID, message string, replan bool) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	cleanRunID := strings.TrimSpace(runID)
	cleanMsg := strings.TrimSpace(message)
	if hub == nil {
		return func() tea.Msg { return orchActionMsg{restoreDraft: cleanMsg, err: errHubReconnecting} }
	}
	if cleanRunID == "" || cleanMsg == "" {
		return func() tea.Msg { return orchActionMsg{err: errors.New("run_id and follow-up message are required")} }
	}
	return func() tea.Msg {
		res := callOrchRunMutation(ctx, hub, "orchestrator/run/followup", map[string]any{
			"run_id":  cleanRunID,
			"message": cleanMsg,
			"replan":  replan,
		}, "Follow-up sent to "+cleanRunID)
		if res.err != nil {
			res.restoreDraft = cleanMsg
			return res
		}
		if replan {
			res.toast = "Replan follow-up sent to " + cleanRunID
		}
		return res
	}
}

func (m *Model) loadStashesCmd() tea.Cmd {
	hub := m.hub
	gen := m.openGen
	tid := m.threadID
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return stashesLoadedMsg{gen: gen, threadID: tid, err: errHubReconnecting} }
	}
	if tid == "" || ws == "" {
		return func() tea.Msg {
			return stashesLoadedMsg{gen: gen, threadID: tid, err: errors.New("open a workspace session first to view stashes")}
		}
	}
	return func() tea.Msg {
		gctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		raw, err := hub.Call(gctx, "git/stashes", map[string]any{"thread_id": tid, "workspace": ws})
		if err != nil {
			return stashesLoadedMsg{gen: gen, threadID: tid, err: err}
		}
		return stashesLoadedMsg{gen: gen, threadID: tid, stashes: parseGitStashes(raw)}
	}
}

func (m *Model) gitStashCmd(action, message, ref string, includeUntracked, confirm bool) tea.Cmd {
	hub := m.hub
	gen := m.openGen
	tid := m.threadID
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return stashActionMsg{gen: gen, threadID: tid, err: errHubReconnecting} }
	}
	if tid == "" || ws == "" {
		return func() tea.Msg {
			return stashActionMsg{gen: gen, threadID: tid, err: errors.New("open a workspace session first to manage stashes")}
		}
	}
	return func() tea.Msg {
		gctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		params := map[string]any{
			"thread_id": tid,
			"workspace": ws,
			"action":    action,
		}
		if message != "" {
			params["message"] = message
		}
		if ref != "" {
			params["ref"] = ref
		}
		if includeUntracked {
			params["include_untracked"] = true
		}
		if confirm {
			params["confirm"] = true
		}
		if _, err := hub.Call(gctx, "git/stash", params); err != nil {
			return stashActionMsg{gen: gen, threadID: tid, err: err}
		}
		label := "Stash " + action + " completed"
		if ref != "" {
			label = fmt.Sprintf("Stash %s %s completed", action, ref)
		}
		return stashActionMsg{gen: gen, threadID: tid, toast: label}
	}
}

func (m *Model) takeoverThreadCmd(agent AgentInfo, threadID, ws string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	m.openGen++
	gen := m.openGen
	m.pendingBootstrapOpen = false
	if ws == "" {
		ws = m.workspace
	}
	if hub == nil {
		return func() tea.Msg { return threadOpenedMsg{gen: gen, threadID: threadID, err: errHubReconnecting} }
	}
	cachedModels := slices.Clone(m.modelsCache[agent.ID])
	cachedSlash := slices.Clone(m.slashCache[slashCacheKey(agent.ID, ws)])
	return func() tea.Msg {
		tctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		params := map[string]any{"thread_id": threadID, "confirm": true}
		if ws != "" {
			params["workspace"] = ws
		}
		if _, err := hub.Call(tctx, "threads/takeover", params); err != nil {
			return threadOpenedMsg{gen: gen, threadID: threadID, agent: agent.ID, workspace: ws, err: err}
		}
		res := openThreadStage1(tctx, hub, agent, threadID, ws, false, "", "", cachedModels, cachedSlash, nil)
		res.gen = gen
		return res
	}
}

func (m *Model) checkHostUpdateCmd() tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return hostUpdateCheckMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		uctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		raw, err := hub.Call(uctx, "host/update/check", map[string]any{})
		if err != nil {
			return hostUpdateCheckMsg{err: err}
		}
		info, perr := parseHostUpdateInfo(raw)
		return hostUpdateCheckMsg{info: info, err: perr}
	}
}

func (m *Model) applyHostUpdateCmd(targetVersion string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return hostUpdateApplyMsg{err: errHubReconnecting} }
	}
	return func() tea.Msg {
		uctx, cancel := context.WithTimeout(ctx, 130*time.Second)
		defer cancel()
		params := map[string]any{"reload": true}
		if strings.TrimSpace(targetVersion) != "" {
			params["version"] = strings.TrimSpace(targetVersion)
		}
		raw, err := hub.Call(uctx, "host/update/apply", params)
		if err != nil {
			return hostUpdateApplyMsg{err: err}
		}
		res, perr := parseHostUpdateApplyInfo(raw)
		return hostUpdateApplyMsg{res: res, err: perr}
	}
}

func (m *Model) sessionTitleByID(tid string) string {
	for i := range m.sessions {
		if m.sessions[i].ID == tid {
			return m.sessions[i].Title
		}
	}
	return ""
}

func (m *Model) sessionAgentByID(tid string) string {
	for i := range m.sessions {
		if m.sessions[i].ID == tid {
			return m.sessions[i].Agent
		}
	}
	return ""
}

func (m *Model) workspaceForThread(tid string) string {
	for i := range m.sessions {
		if m.sessions[i].ID == tid && strings.TrimSpace(m.sessions[i].Workspace) != "" {
			return m.sessions[i].Workspace
		}
	}
	for i := range m.orchRuns {
		r := &m.orchRuns[i]
		if r.SourceThreadID == tid || r.Brief.SourceThreadID == tid {
			return firstNonEmpty(r.Workspace, m.orchWorkspace())
		}
		for _, s := range r.Steps {
			if strings.TrimSpace(s.ThreadID) == tid {
				return firstNonEmpty(r.WorktreePath, r.Workspace, m.orchWorkspace())
			}
		}
	}
	return m.orchWorkspace()
}

func (m *Model) cancelNotifDecisionsForThread(tid string) {
	if tid == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	for decID, mappedTID := range m.knownDecThreads {
		if mappedTID == tid {
			delete(m.knownDecThreads, decID)
			if m.notifDedup != nil {
				m.notifDedup.MarkResolved(notify.CanonicalDedupKey("local", notify.KindDecisionRequired, tid, decID, "", nowMs))
			}
		}
	}
}

func (m *Model) maybeNotifyHubEvent(ev supervisor.HubEvent) tea.Cmd {
	if !m.attachSynced || ev.Snapshot {
		return nil
	}
	hostName, _ := os.Hostname()
	lookup := notify.LookupContext{
		HostKey:         "local",
		HostName:        hostName,
		ActiveThreadID:  m.threadID,
		ActiveOrchRunID: m.activeOrchRunID,
		Focused:         m.windowFocused,
		Lang:            m.sharedCfg.Lang,
		ThreadTitle:     m.sessionTitleByID,
		ThreadAgent:     m.sessionAgentByID,
		OrchRunForStep:  m.orchRunForStepThread,
		IsOrchStep:      m.isOrchChildThread,
	}
	dec, ok := notify.EvaluateEvent(ev.Event, ev.Params, lookup, m.sharedCfg.Notifications, m.notifDedup, time.Now().UnixMilli())
	if !ok || dec == nil {
		return nil
	}
	m.lastAlertThreadID = dec.NavThreadID
	m.lastAlertOrchRunID = dec.NavOrchRunID
	m.lastAlertAgent = dec.Agent
	m.lastAlertWorkspace = m.workspaceForThread(dec.ThreadID)

	if dec.ShowInApp {
		tone := toastToneSuccess
		switch {
		case dec.Kind == notify.KindDecisionRequired || dec.ActionRequired:
			tone = toastToneWarn
		case dec.Kind == notify.KindTurnFailed:
			tone = toastToneError
		}
		m.setToastWithTone(dec.ToastLine, tone)
	}
	if dec.SendOS {
		m.dispatchOSOrOSCNotification(dec.Heading, dec.Body, dec.Tag, dec.Urgency)
	}
	return nil
}

func (m *Model) dispatchOSOrOSCNotification(title, body, tag, urgency string) {
	caps := notify.Capabilities{}
	if m.notifDisp != nil {
		caps = m.notifDisp.Capabilities()
	}
	if !caps.InSSH && caps.NativeOS && m.notifDisp != nil {
		send := m.sendMsg
		ctx := m.ctx
		req := notify.Request{
			Title:   title,
			Body:    body,
			Tag:     tag,
			Urgency: urgency,
			Sound:   m.sharedCfg.Notifications.Sound,
		}
		accepted := m.notifDisp.SendAsync(ctx, req, func(err error) {
			if err != nil && send != nil && (ctx == nil || ctx.Err() == nil) {
				send(notifyOSFallbackMsg{title: title, body: body})
			}
		})
		if !accepted && m.cfg.OSCNotifications {
			m.emitNotificationOSC(title, body)
		}
		return
	}
	if m.cfg.OSCNotifications {
		m.emitNotificationOSC(title, body)
	}
}

func (m *Model) emitNotificationOSC(title, body string) {
	seq := notify.FormatOSC(os.Getenv("TERM"), os.Getenv("TERM_PROGRAM"), os.Getenv("WT_SESSION"), m.opts.InTmux, title, body)
	if seq != "" && m.opts.ClipboardOut != nil {
		_, _ = io.WriteString(m.opts.ClipboardOut, seq)
	}
}

func (m *Model) sendTestNotification() {
	title := "Modex notification test"
	body := "Notifications active on this cockpit"
	m.setToastWithTone(title+" · Desktop & terminal alerts active", toastToneSuccess)
	m.dispatchOSOrOSCNotification(title, body, "modex:test", notify.UrgencyNormal)
}

func (m *Model) jumpToLastAlert() tea.Cmd {
	if m.lastAlertOrchRunID != "" {
		return m.openOrchRun(m.lastAlertOrchRunID)
	}
	if m.lastAlertThreadID != "" {
		tid := m.lastAlertThreadID
		agID := firstNonEmpty(m.lastAlertAgent, m.sessionAgentByID(tid))
		ws := firstNonEmpty(m.lastAlertWorkspace, m.workspaceForThread(tid), m.workspace)
		ag := m.findAgent(agID)
		title := firstNonEmpty(m.sessionTitleByID(tid), tid)
		m.activeOrchRunID = ""
		m.beginThreadLoading(ag.ID, tid, title)
		return tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, tid, ws, false))
	}
	m.setToast("No recent alert to jump to")
	return nil
}
