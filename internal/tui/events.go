package tui

import (
	"encoding/json"
	"errors"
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
				isLocalDelete := p.Action == "deleted" && m.localDeletingThreads[tid]
				if isLocalDelete {
					delete(m.localDeletingThreads, tid)
				}
				if m.overlay == OverlayRenameSession && m.renameTargetID == tid {
					m.overlay = OverlayNone
					m.ovFilter = ""
					m.ovSelected = 0
					m.renameReturnToSessions = false
				}
				if m.overlay == OverlayConfirmAction && m.confirmAction != nil && m.confirmAction.Kind == "session_delete" && m.confirmAction.ThreadID == tid {
					m.overlay = OverlayNone
					m.ovFilter = ""
					m.ovSelected = 0
					m.confirmAction = nil
				}
				if (m.threadID != "" && m.threadID == tid) || (m.loadingThread != "" && m.loadingThread == tid) {
					label := "deleted"
					if p.Action == "archived" {
						label = "archived"
					}
					if m.overlay == OverlayModelPicker || m.overlay == OverlayModePicker || m.overlay == OverlayUsage || m.overlay == OverlayInsights ||
						m.overlay == OverlayEffortPicker || m.overlay == OverlayPlannerPicker || m.overlay == OverlayExecutorPicker || m.overlay == OverlayPermissionsPicker ||
						m.overlay == OverlayStashPicker || m.overlay == OverlayCheckpoints || m.overlay == OverlayCheckpointPreview || m.overlay == OverlayPromptJump ||
						(m.overlay == OverlayConfirmAction && m.confirmAction != nil && (m.confirmAction.Kind == "stash_drop" || m.confirmAction.Kind == "takeover" || m.confirmAction.Kind == "checkpoint_restore")) {
						m.overlay = OverlayNone
						m.ovFilter = ""
						m.ovSelected = 0
						m.confirmAction = nil
					}
					resetCmd := m.resetToHomeDiscardSession()
					if isLocalDelete {
						m.setToast("Deleted conversation")
						return tea.Batch(resetCmd, m.scheduleSessionsRefreshCmd())
					}
					noticeCmd := m.showNotice("Active session was "+label+" from another client", true)
					return tea.Batch(resetCmd, noticeCmd, m.scheduleSessionsRefreshCmd())
				}
			}
			return m.scheduleSessionsRefreshCmd()
		case "project_deleted":
			if len(p.DeletedThreads) > 0 {
				m.pruneLocalSessions(p.DeletedThreads)
				if m.overlay == OverlayRenameSession && slices.Contains(p.DeletedThreads, m.renameTargetID) {
					m.overlay = OverlayNone
					m.ovFilter = ""
					m.ovSelected = 0
					m.renameReturnToSessions = false
				}
				if m.overlay == OverlayConfirmAction && m.confirmAction != nil && m.confirmAction.Kind == "session_delete" && slices.Contains(p.DeletedThreads, m.confirmAction.ThreadID) {
					m.overlay = OverlayNone
					m.ovFilter = ""
					m.ovSelected = 0
					m.confirmAction = nil
				}
				if (m.threadID != "" && slices.Contains(p.DeletedThreads, m.threadID)) ||
					(m.loadingThread != "" && slices.Contains(p.DeletedThreads, m.loadingThread)) {
					if m.overlay == OverlayModelPicker || m.overlay == OverlayModePicker || m.overlay == OverlayUsage || m.overlay == OverlayInsights ||
						m.overlay == OverlayEffortPicker || m.overlay == OverlayPlannerPicker || m.overlay == OverlayExecutorPicker || m.overlay == OverlayPermissionsPicker ||
						m.overlay == OverlayStashPicker || m.overlay == OverlayCheckpoints || m.overlay == OverlayCheckpointPreview || m.overlay == OverlayPromptJump ||
						(m.overlay == OverlayConfirmAction && m.confirmAction != nil && (m.confirmAction.Kind == "stash_drop" || m.confirmAction.Kind == "takeover" || m.confirmAction.Kind == "checkpoint_restore")) {
						m.overlay = OverlayNone
						m.ovFilter = ""
						m.ovSelected = 0
						m.confirmAction = nil
					}
					resetCmd := m.resetToHomeDiscardSession()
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
				m.pauseFollowUpQueue(d.ThreadID)
			} else if m.threadID != "" {
				m.pauseFollowUpQueue(m.threadID)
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
				m.notifDedup.MarkResolved(notify.CanonicalDedupKey(m.notifHostKey(), notify.KindDecisionRequired, tid, p.DecisionID, "", time.Now().UnixMilli()))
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
			if orchWS == "" || upd.Workspace == "" || sameHostWorkspace(upd.Workspace, orchWS, m.isRemoteHost()) {
				m.upsertOrchRun(*upd)
				if m.activeOrchRunID == upd.ID {
					m.syncVisibleDecisions()
					return m.ensureSpinnerCmd()
				}
			}
		}
		return nil

	case "orchestrator/run/deleted":
		var dp struct {
			RunID  string `json:"run_id"`
			RunID2 string `json:"runId"`
		}
		if json.Unmarshal(ev.Params, &dp) == nil {
			rid := strings.TrimSpace(firstNonEmpty(dp.RunID, dp.RunID2))
			if rid != "" {
				wasActive := m.activeOrchRunID == rid
				m.removeOrchRun(rid)
				if wasActive {
					m.setToast("Active orchestrator run was deleted")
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
		Delta       string   `json:"delta"`
		DurationMs  *float64 `json:"duration_ms"`
		ElapsedMs   *int64   `json:"elapsed_ms"`
		StartedAtMs *int64   `json:"started_at_ms"`
		StartedAt   *int64   `json:"started_at"`
		Turn        struct {
			ID         string   `json:"id"`
			Status     string   `json:"status"`
			StartedAt  *int64   `json:"startedAt"`
			DurationMs *float64 `json:"durationMs"`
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
			m.upsertSubagentActivity(p.Item.ID, p.Item.Action, p.Item.Targets, p.Item.Status, true, isReplay)
			if isSummaryAgentActivityID(p.Item.ID) {
				return m.ensureSpinnerCmd()
			}
			title := parseAgentActivityTitle(p.Item.Action, p.Item.Targets)
			m.appendToolEvent(ToolEvent{
				ID:        normID,
				Kind:      "agent",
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
			if p.Item.Type == "agentActivity" {
				m.upsertSubagentActivity(p.Item.ID, p.Item.Action, p.Item.Targets, p.Item.Status, false, isReplay)
				if isSummaryAgentActivityID(p.Item.ID) {
					return nil
				}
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
						m.appendToolEvent(ToolEvent{ID: normID, Kind: "agent", Title: newTitle, Status: status})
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
						if isHostAbsPath(c.Path) && !strings.ContainsAny(c.Path, "\r\n\x00") {
							inferredAtts = append(inferredAtts, AttachmentItem{
								Path: c.Path,
								Name: hubclient.SanitizeTerminalText(pathBaseNameAny(c.Path)),
								Kind: "image",
							})
						}
					case "image":
						parts = append(parts, "[Image]")
					}
				}
				var atts []AttachmentItem
				for _, a := range p.Item.Attachments {
					name := firstNonEmpty(a.Name, pathBaseNameAny(a.Path))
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
		turnStartedAt := m.turnStartedAt
		m.activeTurn = ""
		m.pendingTurn = false
		m.stoppingTurn = false
		m.turnStartedAt = time.Time{}
		clear(m.streamed)
		settleStatus := "completed"
		if p.Turn.Status == "failed" {
			settleStatus = "failed"
		}
		evDuration := parseWireDurationMs(p.Turn.DurationMs)
		if evDuration == 0 {
			evDuration = parseWireDurationMs(p.DurationMs)
		}
		appliedTurnDuration := false
		for i := len(m.messages) - 1; i >= 0; i-- {
			if m.messages[i].Role != "assistant" {
				continue
			}
			wasStreaming := m.messages[i].Streaming
			changed := wasStreaming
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
			if wasStreaming && !appliedTurnDuration {
				appliedTurnDuration = true
				if evDuration > 0 {
					m.messages[i].Duration = evDuration
					changed = true
				} else if m.messages[i].Duration == 0 && !turnStartedAt.IsZero() {
					if d := time.Since(turnStartedAt); d > 0 && d <= maxTurnDurationMs*time.Millisecond {
						m.messages[i].Duration = d
						changed = true
					}
				}
			}
			if changed {
				m.messages[i].Rev++
			}
		}
		if p.Turn.Status == "failed" {
			m.appendSystemMsg("Turn failed.", true)
			m.pauseFollowUpQueue(m.threadID)
		} else if p.Turn.Status == "interrupted" {
			m.appendSystemMsg("Turn interrupted.", false)
			m.pauseFollowUpQueue(m.threadID)
		}
		var autoCmd tea.Cmd
		if p.Turn.Status != "failed" && p.Turn.Status != "interrupted" && m.hasRunnableFollowUp(m.threadID) {
			autoCmd = m.dispatchQueuedFollowUp(m.threadID)
		}
		var usageCmd tea.Cmd
		if m.hub != nil && m.threadID != "" {
			usageCmd = m.refreshUsageCmd(false)
		}
		return batchNonNil(autoCmd, usageCmd)
	case "error":
		m.flushStreamPacer()
		m.pauseFollowUpQueue(m.threadID)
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
