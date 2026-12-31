package tui

import (
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/hubclient"
)

type historyCommandAction struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Query string `json:"query"`
}

type historyActivityTarget struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Status   string `json:"status"`
	Openable *bool  `json:"openable"`
}

type historyWireMsg struct {
	ID          string  `json:"id"`
	Role        string  `json:"role"`
	Text        string  `json:"text"`
	DisplayText *string `json:"display_text"`
	Command     string  `json:"command"`
	Query       string  `json:"query"`
	Status      string  `json:"status"`
	TurnID      string   `json:"turn_id"`
	TurnStatus  string   `json:"turn_status"`
	DurationMs  *float64 `json:"duration_ms"`
	ElapsedMs   *int64   `json:"elapsed_ms"`
	StartedAtMs *int64   `json:"started_at_ms"`
	ExitCode    *int    `json:"exit_code"`
	Changes     []struct {
		Path string `json:"path"`
	} `json:"changes"`
	ActivityItem struct {
		Query          string                 `json:"query"`
		Action         json.RawMessage        `json:"action"`
		CommandActions []historyCommandAction `json:"commandActions"`
		Changes        []struct {
			Path string `json:"path"`
		} `json:"changes"`
		Targets []historyActivityTarget `json:"targets"`
		Live    bool                    `json:"live"`
	} `json:"activity_item"`
	Attachments []struct {
		Path string `json:"path"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"attachments"`
}

type historyWirePayload struct {
	Active              bool          `json:"active_turn"`
	ActiveID            string        `json:"active_turn_id"`
	ActiveTurnElapsedMs *int64        `json:"active_turn_elapsed_ms"`
	NextCursor          string            `json:"next_cursor"`
	PromptAnchor        *PromptAnchor     `json:"prompt_anchor,omitempty"`
	PromptIndex         []PromptIndexItem `json:"prompt_index,omitempty"`
	Mode                string            `json:"mode"`
	Model               string        `json:"model"`
	Thread              struct {
		Agent string `json:"agent"`
		Model string `json:"model"`
		Mode  string `json:"mode"`
	} `json:"thread"`
	Messages []historyWireMsg `json:"messages"`
}

func resolveActiveTurnStartedAt(hist historyWirePayload, now time.Time) time.Time {
	activeID := strings.TrimSpace(hist.ActiveID)
	if activeID == "" && !hist.Active {
		return time.Time{}
	}
	if hist.ActiveTurnElapsedMs != nil && *hist.ActiveTurnElapsedMs > 0 {
		started := now.Add(-time.Duration(*hist.ActiveTurnElapsedMs) * time.Millisecond)
		if !started.Before(time.UnixMilli(0)) {
			return started
		}
		return time.UnixMilli(0)
	}
	var fallback time.Time
	for _, m := range hist.Messages {
		matches := (activeID != "" && strings.TrimSpace(m.TurnID) == activeID) ||
			strings.TrimSpace(m.Status) == "inProgress" ||
			strings.TrimSpace(m.TurnStatus) == "inProgress"
		if !matches {
			continue
		}
		var candidate time.Time
		if m.ElapsedMs != nil && *m.ElapsedMs > 0 {
			candidate = now.Add(-time.Duration(*m.ElapsedMs) * time.Millisecond)
		} else if m.StartedAtMs != nil && *m.StartedAtMs > 0 {
			raw := *m.StartedAtMs
			if raw < 1_000_000_000_000 {
				candidate = time.Unix(raw, 0)
			} else {
				candidate = time.UnixMilli(raw)
			}
		}
		if candidate.IsZero() {
			continue
		}
		if strings.TrimSpace(m.Role) == "user" {
			return candidate
		}
		fallback = candidate
	}
	return fallback
}

const maxTurnDurationMs = 24 * 60 * 60 * 1000 // 24h cap matches internal/antigravity/subagents.go

func parseWireDurationMs(raw *float64) time.Duration {
	if raw == nil {
		return 0
	}
	ms := *raw
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms <= 0 || ms > maxTurnDurationMs {
		return 0
	}
	return time.Duration(math.Round(ms * float64(time.Millisecond)))
}

func decodeHistoryMessages(items []historyWireMsg) []ChatMessage {
	out := make([]ChatMessage, 0, len(items))
	now := time.Now()
	var lastUserDuration time.Duration
	var lastUserTurnID string
	assignedTurnDuration := make(map[string]bool)
	recordTurnDuration := func(turnID string) {
		if turnID != "" {
			assignedTurnDuration[turnID] = true
		}
	}
	consumeTurnDuration := func(turnID string, direct time.Duration) time.Duration {
		var dur time.Duration
		if turnID == "" || !assignedTurnDuration[turnID] {
			if direct > 0 {
				dur = direct
				recordTurnDuration(turnID)
			} else if lastUserDuration > 0 && (lastUserTurnID == "" || !assignedTurnDuration[lastUserTurnID]) {
				dur = lastUserDuration
				recordTurnDuration(lastUserTurnID)
			}
		}
		lastUserDuration = 0
		lastUserTurnID = ""
		return dur
	}
	appendTool := func(te ToolEvent) {
		if n := len(out); n > 0 && out[n-1].Role == "assistant" && strings.TrimSpace(out[n-1].Text) == "" && len(out[n-1].Attachments) == 0 {
			if te.ID != "" {
				for i := range out[n-1].Tools {
					if out[n-1].Tools[i].ID == te.ID {
						if te.Title != "" {
							out[n-1].Tools[i].Title = te.Title
						}
						if te.Detail != "" {
							out[n-1].Tools[i].Detail = te.Detail
						}
						if te.Status != "" {
							out[n-1].Tools[i].Status = te.Status
						}
						if te.ExitCode != nil {
							out[n-1].Tools[i].ExitCode = te.ExitCode
						}
						out[n-1].Rev++
						return
					}
				}
			}
			out[n-1].Tools = append(out[n-1].Tools, te)
			out[n-1].Rev++
			return
		}
		out = append(out, ChatMessage{
			Role:      "assistant",
			Tools:     []ToolEvent{te},
			Duration:  consumeTurnDuration("", 0),
			CreatedAt: now,
		})
	}

	for _, m := range items {
		role := strings.TrimSpace(m.Role)
		bodyText := m.Text
		if m.DisplayText != nil {
			bodyText = *m.DisplayText
		}
		switch role {
		case "command":
			kind, title := classifyCommandTool(m.Command, m.ActivityItem.CommandActions)
			appendTool(ToolEvent{
				ID:       m.ID,
				Kind:     kind,
				Title:    title,
				Status:   normalizeToolStatus(m.Status, m.ExitCode),
				ExitCode: m.ExitCode,
			})
		case "file_change", "fileChange":
			title := joinUniqueHistoryPaths(m.Changes, m.ActivityItem.Changes)
			title = firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "file change")
			appendTool(ToolEvent{
				ID:       m.ID,
				Kind:     "file",
				Title:    title,
				Status:   normalizeToolStatus(m.Status, m.ExitCode),
				ExitCode: m.ExitCode,
			})
		case "web", "web_search":
			fallback := firstNonEmpty(m.ActivityItem.Query, strings.TrimSpace(m.Query), strings.TrimSpace(m.Command))
			title := parseWebActivityTitle(m.ActivityItem.Action, fallback)
			appendTool(ToolEvent{
				ID:     m.ID,
				Kind:   "search",
				Title:  singleLineTruncate(hubclient.SanitizeTerminalText(title), 120),
				Status: normalizeToolStatus(m.Status, m.ExitCode),
			})
		case "agent_activity":
			if isSummaryAgentActivityID(m.ID) {
				continue
			}
			title := parseAgentActivityTitle(m.ActivityItem.Action, m.ActivityItem.Targets)
			appendTool(ToolEvent{
				ID:     normalizeAgentActivityID(m.ID, m.ActivityItem.Targets),
				Kind:   "agent",
				Title:  firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "agent activity"),
				Status: agentActivityStatus(m.Status, m.ActivityItem.Action, m.ActivityItem.Targets),
			})
		case "reasoning":
			clean := strings.TrimSpace(hubclient.SanitizeTerminalText(bodyText))
			if clean == "" {
				continue
			}
			status := "completed"
			if strings.TrimSpace(m.Status) != "" {
				status = normalizeToolStatus(m.Status, m.ExitCode)
			}
			appendTool(ToolEvent{
				ID:     m.ID,
				Kind:   "thought",
				Title:  singleLineTruncate(clean, 96),
				Detail: truncateUTF8(clean, 2048),
				Status: status,
			})
		case "assistant", "plan":
			if strings.TrimSpace(bodyText) == "" && len(m.Attachments) == 0 {
				continue
			}
			atts := parseHistoryAttachments(m.Attachments)
			cleanBody := hubclient.SanitizeTerminalText(bodyText)
			turnID := strings.TrimSpace(m.TurnID)
			dur := parseWireDurationMs(m.DurationMs)
			if n := len(out); n > 0 && out[n-1].Role == "assistant" && strings.TrimSpace(out[n-1].Text) == "" && len(out[n-1].Attachments) == 0 {
				out[n-1].ID = m.ID
				out[n-1].Text = cleanBody
				out[n-1].Attachments = atts
				if out[n-1].Duration == 0 {
					out[n-1].Duration = consumeTurnDuration(turnID, dur)
				} else {
					lastUserDuration = 0
					lastUserTurnID = ""
				}
				out[n-1].Rev++
				continue
			}
			out = append(out, ChatMessage{
				ID:          m.ID,
				Role:        "assistant",
				Text:        cleanBody,
				Attachments: atts,
				Duration:    consumeTurnDuration(turnID, dur),
				CreatedAt:   now,
			})
		case "user", "error", "system":
			if strings.TrimSpace(bodyText) == "" && len(m.Attachments) == 0 {
				continue
			}
			if role == "user" {
				lastUserDuration = parseWireDurationMs(m.DurationMs)
				lastUserTurnID = strings.TrimSpace(m.TurnID)
			}
			out = append(out, ChatMessage{
				ID:          m.ID,
				Role:        role,
				Text:        hubclient.SanitizeTerminalText(bodyText),
				Attachments: parseHistoryAttachments(m.Attachments),
				CreatedAt:   now,
			})
		default:
			clean := strings.TrimSpace(hubclient.SanitizeTerminalText(bodyText))
			if clean == "" {
				continue
			}
			appendTool(ToolEvent{
				ID:     m.ID,
				Kind:   "tool",
				Title:  singleLineTruncate(firstNonEmpty(role+": "+clean, clean), 100),
				Status: normalizeToolStatus(m.Status, m.ExitCode),
			})
		}
	}
	return out
}

func parseHistoryAttachments(raw []struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}) []AttachmentItem {
	if len(raw) == 0 {
		return nil
	}
	atts := make([]AttachmentItem, 0, len(raw))
	for _, a := range raw {
		name := firstNonEmpty(a.Name, pathBaseNameAny(a.Path))
		atts = append(atts, AttachmentItem{Path: a.Path, Name: hubclient.SanitizeTerminalText(name), Kind: a.Kind})
	}
	return atts
}

func joinUniqueHistoryPaths(a, b []struct {
	Path string `json:"path"`
}) string {
	seen := make(map[string]bool)
	var paths []string
	for _, list := range [][]struct {
		Path string `json:"path"`
	}{a, b} {
		for _, item := range list {
			p := strings.TrimSpace(item.Path)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
	}
	return strings.Join(paths, ", ")
}

func parseWebActivityTitle(actionRaw json.RawMessage, fallbackQuery string) string {
	var act struct {
		Type    string   `json:"type"`
		Query   string   `json:"query"`
		Queries []string `json:"queries"`
		URL     string   `json:"url"`
		Pattern string   `json:"pattern"`
	}
	if len(actionRaw) > 0 && json.Unmarshal(actionRaw, &act) == nil {
		if q := firstNonEmpty(act.Query, strings.Join(act.Queries, ", "), act.URL, act.Pattern); q != "" {
			if act.Type != "" {
				return act.Type + ": " + q
			}
			return q
		}
		if act.Type != "" {
			return act.Type
		}
	}
	return firstNonEmpty(fallbackQuery, "web search")
}

func classifyCommandTool(command string, actions []historyCommandAction) (string, string) {
	cmd := strings.TrimSpace(command)
	if len(actions) > 0 {
		act := actions[0]
		switch act.Type {
		case "read":
			title := firstNonEmpty(act.Path, act.Name, cmd, "file")
			return "read", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "file")
		case "search":
			title := firstNonEmpty(act.Query, act.Path, act.Name, cmd, "search")
			return "search", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "search")
		case "listFiles":
			listTarget := strings.TrimSpace(act.Path)
			if listTarget != "" {
				listTarget = "list " + listTarget
			}
			title := firstNonEmpty(listTarget, cmd, "list files")
			return "search", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "list files")
		default:
			fallback := firstNonEmpty(cmd, act.Query, act.Path, act.Name, act.Type, "shell command")
			return "command", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(fallback), 120), "shell command")
		}
	}
	return "command", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(cmd), 120), "shell command")
}

func parseAgentActivityTitle(actionRaw json.RawMessage, targets []historyActivityTarget) string {
	var actionName string
	if len(actionRaw) > 0 {
		_ = json.Unmarshal(actionRaw, &actionName)
	}
	var labels []string
	for _, tg := range targets {
		if lbl := firstNonEmpty(tg.Label, tg.ID); lbl != "" {
			labels = append(labels, lbl)
		}
	}
	title := strings.TrimSpace(actionName)
	if len(labels) > 0 {
		if title != "" {
			title += ": " + strings.Join(labels, ", ")
		} else {
			title = strings.Join(labels, ", ")
		}
	}
	return title
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func normalizeToolStatus(raw string, exitCode *int) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if exitCode != nil && *exitCode != 0 {
		return "failed"
	}
	switch s {
	case "failed", "error", "errored":
		return "failed"
	case "running", "inprogress", "in_progress", "pending", "started":
		return "running"
	default:
		return "completed"
	}
}

func isSummaryAgentActivityID(rawID string) bool {
	return strings.Contains(rawID, ":summary:") || strings.HasSuffix(strings.TrimSpace(rawID), ":summary")
}

func normalizeAgentActivityID(rawID string, targets []historyActivityTarget) string {
	id := strings.TrimSpace(rawID)
	if idx := strings.Index(id, ":summary:"); idx >= 0 {
		id = id[:idx]
	} else if strings.HasSuffix(id, ":summary") {
		id = strings.TrimSuffix(id, ":summary")
	}
	for _, suf := range []string{":activity", ":running", ":pendingInit", ":completed", ":invocationCompleted", ":errored", ":interrupted", ":failed", ":cancelled"} {
		if strings.HasSuffix(id, suf) {
			id = strings.TrimSuffix(id, suf)
			break
		}
	}
	if id == "" && len(targets) == 1 {
		id = strings.TrimSpace(targets[0].ID)
	}
	return id
}

func extractSubagentsFromHistory(items []historyWireMsg, activeTurn string, connected bool) []SubagentItem {
	type progress struct {
		id           string
		label        string
		hasLabel     bool
		status       string
		action       string
		openable     bool
		hasOpenable  bool
		observedTurn string
		observedLive bool
	}
	var order []string
	byID := make(map[string]*progress)
	for _, m := range items {
		if strings.TrimSpace(m.Role) != "agent_activity" {
			continue
		}
		var actionName string
		if len(m.ActivityItem.Action) > 0 {
			_ = json.Unmarshal(m.ActivityItem.Action, &actionName)
		}
		actionName = strings.TrimSpace(actionName)
		targets := m.ActivityItem.Targets
		if len(targets) == 0 {
			id := clampRunes(normalizeAgentActivityID(m.ID, nil), maxSubagentIDRunes)
			if id == "" {
				continue
			}
			targets = []historyActivityTarget{{ID: id, Status: m.Status}}
		}
		if len(targets) > maxSubagentTargetsPerEvent {
			targets = targets[:maxSubagentTargetsPerEvent]
		}
		for _, tg := range targets {
			id := clampRunes(tg.ID, maxSubagentIDRunes)
			if id == "" {
				id = clampRunes(normalizeAgentActivityID(m.ID, targets), maxSubagentIDRunes)
			}
			if id == "" {
				continue
			}
			p, exists := byID[id]
			if !exists {
				p = &progress{id: id, status: "unknown"}
				byID[id] = p
				order = append(order, id)
			}
			if lbl := clampRunes(hubclient.SanitizeTerminalText(tg.Label), maxSubagentLabelRunes); lbl != "" {
				p.label = lbl
				p.hasLabel = true
			}
			if tg.Openable != nil {
				p.openable = *tg.Openable
				p.hasOpenable = true
			}
			if actionName != "" {
				p.action = actionName
			}
			st := strings.TrimSpace(tg.Status)
			if st == "" {
				st = strings.TrimSpace(m.Status)
			}
			if st != "" {
				p.status = st
				p.observedTurn = strings.TrimSpace(m.TurnID)
				p.observedLive = m.ActivityItem.Live
			}
		}
	}
	out := make([]SubagentItem, 0, len(order))
	for _, id := range order {
		p := byID[id]
		fresh := connected && (p.observedLive || (activeTurn != "" && p.observedTurn == activeTurn))
		st := p.status
		if !fresh && isActiveSubagentStatus(st) {
			st = "unknown"
		}
		label := p.label
		if !p.hasLabel {
			label = fallbackSubagentLabel(id)
		}
		out = append(out, SubagentItem{
			ID:       id,
			Label:    label,
			HasLabel: p.hasLabel,
			Status:   st,
			Action:   p.action,
			Openable: p.openable && p.hasOpenable,
			Live:     p.observedLive && fresh,
		})
	}
	return capSubagentsList(out, maxSubagentsTracked)
}

func mergeOlderSubagents(older, current []SubagentItem) []SubagentItem {
	if len(older) == 0 {
		return current
	}
	curIdx := make(map[string]int, len(current))
	for i, it := range current {
		curIdx[it.ID] = i
	}
	mergedCur := make([]SubagentItem, len(current))
	copy(mergedCur, current)
	var prepend []SubagentItem
	for _, it := range older {
		if idx, exists := curIdx[it.ID]; exists {
			cur := mergedCur[idx]
			if !cur.HasLabel && it.HasLabel {
				cur.Label = it.Label
				cur.HasLabel = true
			}
			if cur.Action == "" && it.Action != "" {
				cur.Action = it.Action
			}
			if !cur.Openable && it.Openable {
				cur.Openable = true
			}
			if (cur.Status == "" || cur.Status == "unknown") && it.Status != "" && it.Status != "unknown" {
				cur.Status = it.Status
				cur.Live = isActiveSubagentStatus(it.Status) && it.Live
			}
			mergedCur[idx] = cur
			continue
		}
		prepend = append(prepend, it)
	}
	if len(prepend) == 0 {
		return capSubagentsList(mergedCur, maxSubagentsTracked)
	}
	out := make([]SubagentItem, 0, len(prepend)+len(mergedCur))
	out = append(out, prepend...)
	out = append(out, mergedCur...)
	return capSubagentsList(out, maxSubagentsTracked)
}

func agentActivityStatus(itemStatus string, actionRaw json.RawMessage, targets []historyActivityTarget) string {
	for _, tg := range targets {
		st := strings.ToLower(strings.TrimSpace(tg.Status))
		if st == "failed" || st == "error" || st == "errored" {
			return "failed"
		}
	}
	if strings.TrimSpace(itemStatus) != "" {
		return normalizeToolStatus(itemStatus, nil)
	}
	var action string
	if len(actionRaw) > 0 {
		_ = json.Unmarshal(actionRaw, &action)
	}
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "failed" || action == "errored" {
		return "failed"
	}
	hasRunning := false
	hasTerminal := false
	for _, tg := range targets {
		st := strings.ToLower(strings.TrimSpace(tg.Status))
		switch st {
		case "failed", "error", "errored":
			return "failed"
		case "running", "pendinginit", "inprogress", "in_progress", "started":
			hasRunning = true
		case "completed", "invocationcompleted", "interrupted", "cancelled":
			hasTerminal = true
		}
	}
	if hasTerminal && !hasRunning {
		return "completed"
	}
	if action == "started" || hasRunning {
		return "running"
	}
	return "completed"
}

func singleLineTruncate(s string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 || collapsed == "" {
		return collapsed
	}
	if utf8.RuneCountInString(collapsed) <= maxRunes {
		return collapsed
	}
	runes := []rune(collapsed)
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-1]) + "…"
}

func hasConversationText(msgs []ChatMessage) bool {
	for _, cm := range msgs {
		if strings.TrimSpace(cm.Text) != "" || len(cm.Attachments) > 0 {
			return true
		}
	}
	return false
}
