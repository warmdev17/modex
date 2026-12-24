package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/warmdev/modex/internal/hubclient"
)

const (
	defaultVisibleFinishedSubagents = 5
	maxSubagentTargetsPerEvent      = 64
	maxSubagentIDRunes              = 128
	maxSubagentLabelRunes           = 96
	maxSubagentsTracked             = 256
)

type subagentPartition struct {
	totalCount   int
	runningCount int
	doneCount    int
	visible      []SubagentItem
	hiddenCount  int
	canCollapse  bool
}

func isActiveSubagentStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "pendinginit", "inprogress", "in_progress", "started":
		return true
	default:
		return false
	}
}

func subagentStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "pendinginit":
		return "Starting"
	case "running", "inprogress", "in_progress", "started":
		return "Running"
	case "completed":
		return "Completed"
	case "invocationcompleted":
		return "Invocation completed"
	case "errored", "failed", "error":
		return "Error"
	case "interrupted":
		return "Interrupted"
	case "shutdown":
		return "Stopped"
	case "notfound":
		return "Unavailable"
	default:
		return "Unknown"
	}
}

func subagentStatusGlyph(status string) string {
	s := strings.ToLower(strings.TrimSpace(status))
	if isActiveSubagentStatus(s) {
		return "●"
	}
	switch s {
	case "errored", "failed", "error":
		return "✗"
	case "completed", "invocationcompleted":
		return "✓"
	default:
		return "·"
	}
}

func countRunningSubagents(items []SubagentItem) int {
	n := 0
	for _, it := range items {
		if isActiveSubagentStatus(it.Status) {
			n++
		}
	}
	return n
}

func clampRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen])
}

func capSubagentsList(items []SubagentItem, maxTotal int) []SubagentItem {
	if maxTotal <= 0 || len(items) <= maxTotal {
		return items
	}
	var activeCount int
	for _, it := range items {
		if isActiveSubagentStatus(it.Status) {
			activeCount++
		}
	}
	keepDone := max(0, maxTotal-activeCount)
	dropDone := (len(items) - activeCount) - keepDone
	out := make([]SubagentItem, 0, min(len(items), maxTotal))
	for _, it := range items {
		if !isActiveSubagentStatus(it.Status) && dropDone > 0 {
			dropDone--
			continue
		}
		out = append(out, it)
	}
	if len(out) > maxTotal && activeCount > maxTotal {
		out = out[len(out)-maxTotal:]
	}
	return out
}

func downgradeActiveSubagents(items []SubagentItem) []SubagentItem {
	if len(items) == 0 {
		return items
	}
	out := make([]SubagentItem, len(items))
	copy(out, items)
	for i := range out {
		if isActiveSubagentStatus(out[i].Status) {
			out[i].Status = "unknown"
			out[i].Live = false
		}
	}
	return out
}

func partitionSubagents(items []SubagentItem, filter SubagentFilter, showAll bool, limit int) subagentPartition {
	if limit < 1 {
		limit = 1
	}
	running := make([]SubagentItem, 0)
	done := make([]SubagentItem, 0)
	for i := len(items) - 1; i >= 0; i-- {
		if isActiveSubagentStatus(items[i].Status) {
			running = append(running, items[i])
		} else {
			done = append(done, items[i])
		}
	}
	p := subagentPartition{
		totalCount:   len(items),
		runningCount: len(running),
		doneCount:    len(done),
	}
	switch filter {
	case SubagentFilterRunning:
		p.visible = running
	case SubagentFilterDone:
		if showAll || len(done) <= limit {
			p.visible = done
			p.canCollapse = showAll && len(done) > limit
		} else {
			p.visible = done[:limit]
			p.hiddenCount = len(done) - limit
		}
	default:
		visibleDone := done
		if !showAll && len(done) > limit {
			visibleDone = done[:limit]
			p.hiddenCount = len(done) - limit
		} else if showAll && len(done) > limit {
			p.canCollapse = true
		}
		p.visible = make([]SubagentItem, 0, len(running)+len(visibleDone))
		p.visible = append(p.visible, running...)
		p.visible = append(p.visible, visibleDone...)
	}
	return p
}

func filterClearedSubagents(items []SubagentItem, cleared map[string]bool) []SubagentItem {
	if len(items) == 0 || len(cleared) == 0 {
		return items
	}
	out := make([]SubagentItem, 0, len(items))
	for _, it := range items {
		if cleared[it.ID] {
			continue
		}
		out = append(out, it)
	}
	return out
}

func (m *Model) clearCompletedSubagents() int {
	kept := make([]SubagentItem, 0, len(m.subagents))
	removed := 0
	for _, it := range m.subagents {
		if isActiveSubagentStatus(it.Status) {
			kept = append(kept, it)
			continue
		}
		if m.clearedSubagentIDs == nil {
			m.clearedSubagentIDs = make(map[string]bool)
		}
		m.clearedSubagentIDs[it.ID] = true
		removed++
	}
	if removed == 0 {
		m.setToast("No completed agents to clear")
		return 0
	}
	m.subagents = kept
	m.subagentShowAll = false
	nextItems := m.subagentOverlayOptions()
	if m.ovSelected >= len(nextItems) {
		m.ovSelected = max(0, len(nextItems)-1)
	}
	if removed == 1 {
		m.setToast("Cleared 1 completed agent")
	} else {
		m.setToast(fmt.Sprintf("Cleared %d completed agents", removed))
	}
	return removed
}

func (m *Model) upsertSubagentActivity(itemID string, actionRaw json.RawMessage, targets []historyActivityTarget, itemStatus string, liveEvent bool, replay bool) {
	var actionName string
	if len(actionRaw) > 0 {
		_ = json.Unmarshal(actionRaw, &actionName)
	}
	actionName = strings.TrimSpace(actionName)
	itemStatusClean := strings.TrimSpace(itemStatus)
	if len(targets) == 0 {
		normID := clampRunes(normalizeAgentActivityID(itemID, nil), maxSubagentIDRunes)
		if normID == "" {
			return
		}
		targets = []historyActivityTarget{{ID: normID, Status: itemStatusClean}}
	}
	if len(targets) > maxSubagentTargetsPerEvent {
		targets = targets[:maxSubagentTargetsPerEvent]
	}

	idxByID := make(map[string]int, len(m.subagents))
	for i, it := range m.subagents {
		idxByID[it.ID] = i
	}
	for _, tg := range targets {
		id := clampRunes(tg.ID, maxSubagentIDRunes)
		if id == "" {
			continue
		}
		label := clampRunes(hubclient.SanitizeTerminalText(tg.Label), maxSubagentLabelRunes)
		tgStatus := strings.TrimSpace(tg.Status)
		resolvedStatus := tgStatus
		if resolvedStatus == "" && itemStatusClean != "" {
			resolvedStatus = itemStatusClean
			if !liveEvent && isActiveSubagentStatus(resolvedStatus) {
				resolvedStatus = "completed"
			}
		}
		incomingActive := isActiveSubagentStatus(resolvedStatus) ||
			(resolvedStatus == "" && (actionName == "started" || (liveEvent && actionName != "completed")))
		if m.clearedSubagentIDs[id] {
			if replay || !incomingActive {
				continue
			}
			delete(m.clearedSubagentIDs, id)
		}

		if idx, exists := idxByID[id]; exists {
			cur := m.subagents[idx]
			if label != "" {
				cur.Label = label
				cur.HasLabel = true
			}
			if actionName != "" {
				cur.Action = actionName
			}
			if tg.Openable != nil {
				cur.Openable = *tg.Openable
			}
			if resolvedStatus != "" {
				// On replay, only advance toward terminal status so stale started events never clobber settled entries.
				if !replay || !isActiveSubagentStatus(resolvedStatus) || isActiveSubagentStatus(cur.Status) {
					cur.Status = resolvedStatus
				}
			} else if !liveEvent && (actionName == "completed" || actionName == "failed" || actionName == "errored") && isActiveSubagentStatus(cur.Status) {
				if actionName == "failed" || actionName == "errored" {
					cur.Status = "errored"
				} else {
					cur.Status = "completed"
				}
			}
			cur.Live = isActiveSubagentStatus(cur.Status)
			m.subagents[idx] = cur
		} else {
			if resolvedStatus == "" {
				switch {
				case actionName == "failed" || actionName == "errored":
					resolvedStatus = "errored"
				case actionName == "started" || (liveEvent && actionName != "completed"):
					resolvedStatus = "running"
				case actionName == "completed":
					resolvedStatus = "completed"
				default:
					resolvedStatus = "unknown"
				}
			}
			hasLabel := label != ""
			if !hasLabel {
				label = fallbackSubagentLabel(id)
			}
			openable := false
			if tg.Openable != nil {
				openable = *tg.Openable
			}
			idxByID[id] = len(m.subagents)
			m.subagents = append(m.subagents, SubagentItem{
				ID:       id,
				Label:    label,
				HasLabel: hasLabel,
				Status:   resolvedStatus,
				Action:   actionName,
				Openable: openable,
				Live:     isActiveSubagentStatus(resolvedStatus),
			})
		}
	}
	m.subagents = capSubagentsList(m.subagents, maxSubagentsTracked)
}

func (m *Model) openSubagentsOverlay(arg string) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "running", "active", "run":
		m.subagentFilter = SubagentFilterRunning
	case "done", "completed", "finished":
		m.subagentFilter = SubagentFilterDone
	case "all", "":
		m.subagentFilter = SubagentFilterAll
	}
	m.subagentShowAll = false
	m.overlay = OverlaySubagents
	m.ovFilter = ""
	m.ovSelected = 0
}

func (m *Model) cycleSubagentFilter(delta int) {
	next := (int(m.subagentFilter) + delta) % 3
	if next < 0 {
		next += 3
	}
	m.subagentFilter = SubagentFilter(next)
	m.subagentShowAll = false
	m.ovFilter = ""
	m.ovSelected = 0
}

func (m *Model) subagentOverlayTitle() string {
	p := partitionSubagents(m.subagents, m.subagentFilter, m.subagentShowAll, defaultVisibleFinishedSubagents)
	tab := func(active bool, label string) string {
		if active {
			return "[" + label + "]"
		}
		return label
	}
	return fmt.Sprintf(
		"Agents · %s %s %s · Tab · ^A · ^X",
		tab(m.subagentFilter == SubagentFilterAll, fmt.Sprintf("All %d", p.totalCount)),
		tab(m.subagentFilter == SubagentFilterRunning, fmt.Sprintf("Run %d", p.runningCount)),
		tab(m.subagentFilter == SubagentFilterDone, fmt.Sprintf("Done %d", p.doneCount)),
	)
}

func (m *Model) subagentOverlayOptions() []PickerOption {
	if len(m.subagents) == 0 {
		return []PickerOption{{
			ID:       "__subagent_empty__",
			Title:    "No subagent activity in this conversation",
			Subtitle: "Spawned subagents appear here as they run",
			Badge:    "empty",
			Disabled: true,
		}}
	}
	filtering := strings.TrimSpace(m.ovFilter) != ""
	p := partitionSubagents(m.subagents, m.subagentFilter, filtering || m.subagentShowAll, defaultVisibleFinishedSubagents)
	opts := make([]PickerOption, 0, len(p.visible)+1)
	for _, it := range p.visible {
		sub := subagentStatusLabel(it.Status)
		if it.Action != "" {
			sub = it.Action + " · " + sub
		}
		if idTail := tailRunes(it.ID, 10); idTail != "" {
			sub += " · " + idTail
		}
		opts = append(opts, PickerOption{
			ID:       "sub:" + it.ID,
			Title:    hubclient.SanitizeTerminalText(it.Label),
			Subtitle: hubclient.SanitizeTerminalText(sub),
			Badge:    subagentStatusGlyph(it.Status) + " " + subagentStatusLabel(it.Status),
		})
	}
	if filtering {
		return filterPickerOptions(opts, m.ovFilter)
	}
	if len(opts) == 0 {
		if m.subagentFilter == SubagentFilterRunning && p.doneCount > 0 {
			return []PickerOption{{
				ID:       "__subagent_show_done__",
				Title:    "No subagents running right now",
				Subtitle: fmt.Sprintf("Press Enter or Tab to view %d completed agents", p.doneCount),
				Badge:    "done",
			}}
		}
		return []PickerOption{{
			ID:       "__subagent_empty__",
			Title:    "No finished subagents yet",
			Subtitle: "Press Tab to switch filter",
			Badge:    "empty",
			Disabled: true,
		}}
	}
	if p.hiddenCount > 0 {
		opts = append(opts, PickerOption{
			ID:       "__subagent_toggle_all__",
			Title:    fmt.Sprintf("Show %d more completed agents", p.hiddenCount),
			Subtitle: "Press Enter or Ctrl+A to expand all · Tab to filter",
			Badge:    "expand",
		})
	} else if p.canCollapse {
		opts = append(opts, PickerOption{
			ID:       "__subagent_toggle_all__",
			Title:    "Hide older completed agents",
			Subtitle: fmt.Sprintf("Keep running + latest %d completed visible (Ctrl+A)", defaultVisibleFinishedSubagents),
			Badge:    "collapse",
		})
	}
	if m.subagentFilter != SubagentFilterRunning && p.doneCount > 0 {
		title := fmt.Sprintf("Clear %d completed agents", p.doneCount)
		if p.doneCount == 1 {
			title = "Clear 1 completed agent"
		}
		opts = append(opts, PickerOption{
			ID:       "__subagent_clear_done__",
			Title:    title,
			Subtitle: "Hide finished agents for this session (Ctrl+X) · re-runs reappear",
			Badge:    "clear",
		})
	}
	return opts
}

func fallbackSubagentLabel(id string) string {
	tail := tailRunes(id, 8)
	if tail == "" {
		return "Agent"
	}
	return "Agent " + tail
}

func tailRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[len(r)-n:])
}
