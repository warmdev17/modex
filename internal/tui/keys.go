package tui

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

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
	case tea.KeyCtrlK, tea.KeyCtrlP, tea.KeyF1:
		m.overlay = OverlayPalette
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	}

	if m.loadingThread != "" {
		if msg.Type == tea.KeyEsc {
			if !m.hasOpenedThread {
				cmd := m.resetToHome()
				m.toast = "Cancelled opening session"
				return m, cmd
			}
			m.openGen++
			m.clearThreadLoading()
			m.toast = "Cancelled opening session"
		}
		return m, nil
	}

	switch msg.Type {
	case tea.KeyCtrlD:
		if m.detail == DetailVibe {
			m.setDetailLevel(DetailTech)
		} else {
			m.setDetailLevel(DetailVibe)
		}
		return m, nil
	case tea.KeyCtrlB:
		m.sidebarOpen = !m.sidebarOpen
		return m, nil
	case tea.KeyCtrlY:
		m.copyLastAssistantReply()
		return m, nil
	case tea.KeyPgUp:
		m.scrollOffset += 8
		if cmd := m.maybeLoadOlderHistory(); cmd != nil {
			return m, cmd
		}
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
	case tea.KeyShiftTab:
		if m.threadID == "" {
			if m.turnBlocksOptionChange() {
				return m, m.showNotice("Starting session — wait a moment before switching agent", true)
			}
			ag, cmd := m.cycleHomeAgent()
			if ag.ID != "" {
				m.toast = "Agent: " + firstNonEmpty(ag.Label, ag.ID)
			}
			return m, cmd
		}
		ag := m.findAgent(m.agentID)
		if !ag.HasCapability("plan_mode") && !ag.HasCapability("session_options") && !ag.HasCapability("session_modes") {
			return m, m.showNotice("Mode switching is unavailable for this runtime", true)
		}
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change mode while a turn is running — press Esc to stop first", true)
		}
		modes := m.effectiveModeOptions()
		nextMode := "plan"
		if len(modes) > 0 {
			curIdx := -1
			for i, mo := range modes {
				if strings.EqualFold(mo.ID, m.mode) {
					curIdx = i
					break
				}
			}
			nextMode = modes[(curIdx+1)%len(modes)].ID
		} else if m.planMode {
			nextMode = m.defaultNonPlanMode()
		}
		m.userSetMode = true
		return m, m.setModeCmd(nextMode)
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
		if !m.isBusy() && m.noticeText != "" {
			m.clearNotice()
			return m, nil
		}
		return m, m.requestStopTurn()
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
		if len(m.comp.runes) == 0 && len(m.attachments) > 0 {
			label := attachmentDisplayLabel(m.attachments, len(m.attachments)-1)
			m.attachments = m.attachments[:len(m.attachments)-1]
			m.toast = "Removed " + label
			return m, nil
		}
		m.comp.Backspace()
	case tea.KeyCtrlV:
		return m, m.pasteClipboardCmd()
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
		if msg.Alt && len(msg.Runes) == 1 && (msg.Runes[0] == 'v' || msg.Runes[0] == 'V') {
			return m, m.pasteClipboardCmd()
		}
		if msg.Paste {
			if items, ok := parsePastedImagePaths(string(msg.Runes), m.workspace); ok {
				m.addAttachments(items)
				return m, nil
			}
		}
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
			m.qAnswers = nil
			m.qIdx = 0
			m.qInput = ""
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
			if m.qAnswers == nil {
				m.qAnswers = make(map[string]any, len(d.Questions))
			}
			delete(m.qAnswers, q.ID)
			if q.OtherID != "" {
				delete(m.qAnswers, q.OtherID)
			}
			key := q.ID
			val := ""
			if idx := parseChoiceNumber(ans, len(q.Options)); idx >= 0 {
				val = firstNonEmpty(q.Options[idx].Value, q.Options[idx].Label)
			} else if matched, ok := matchQuestionOption(ans, q.Options); ok {
				val = matched
			} else if len(q.Options) > 0 && q.AllowOther != nil && !*q.AllowOther {
				m.toast = fmt.Sprintf("Pick option 1..%d", len(q.Options))
				return m, nil
			} else {
				key = firstNonEmpty(q.OtherID, q.ID)
				val = ans
			}
			m.qAnswers[key] = map[string]any{"answers": []string{val}}
			m.qInput = ""
			m.qIdx++
			if m.qIdx < len(d.Questions) {
				return m, nil
			}
			answers := maps.Clone(m.qAnswers)
			m.qAnswers = nil
			m.qIdx = 0
			return m, m.respondDecisionCmd(d.ID, map[string]any{"answers": answers})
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
	if m.overlay == OverlayUsage {
		switch msg.Type {
		case tea.KeyEsc, tea.KeyEnter, tea.KeyCtrlK, tea.KeyCtrlP, tea.KeyF1:
			m.overlay = OverlayNone
		case tea.KeyRunes:
			if len(msg.Runes) == 1 {
				switch msg.Runes[0] {
				case 'q', 'Q':
					m.overlay = OverlayNone
				case 'r', 'R':
					m.usageLoading = true
					m.usageErr = ""
					return m, m.refreshUsageCmd(true)
				}
			}
		}
		return m, nil
	}
	items := m.activeOverlayOptions()
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlK, tea.KeyCtrlP, tea.KeyF1:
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
		now := time.Now()
		var opts []PickerOption
		for _, s := range m.sessions {
			badge := s.Agent
			if rel := formatRelativeTime(s.UpdatedAt, now); rel != "" {
				badge += " · " + rel
			}
			opts = append(opts, PickerOption{
				ID:          s.ID,
				Title:       s.Title,
				Subtitle:    "",
				Badge:       badge,
				PayloadText: s.Agent + "\x00" + s.Workspace,
			})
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
			opts = append(opts, PickerOption{ID: md.ID, Title: md.DisplayName, Subtitle: "", Badge: badge})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayModePicker:
		modes := m.effectiveModeOptions()
		opts := make([]PickerOption, 0, len(modes))
		for _, mo := range modes {
			badge := ""
			if strings.EqualFold(mo.ID, m.mode) {
				badge = "active"
			}
			opts = append(opts, PickerOption{
				ID:       mo.ID,
				Title:    firstNonEmpty(mo.Label, formatEffortLabel(mo.ID), mo.ID),
				Subtitle: mo.Description,
				Badge:    badge,
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayEffortPicker:
		effs := m.effectiveEffortOptions()
		opts := make([]PickerOption, 0, len(effs))
		for _, ef := range effs {
			badge := ""
			if strings.EqualFold(ef.Value, m.effort) {
				badge = "active"
			}
			opts = append(opts, PickerOption{
				ID:       ef.Value,
				Title:    firstNonEmpty(ef.Label, formatEffortLabel(ef.Value), ef.Value),
				Subtitle: ef.Description,
				Badge:    badge,
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayPlannerPicker, OverlayExecutorPicker:
		opt := m.plannerOption
		if m.overlay == OverlayExecutorPicker {
			opt = m.executorOption
		}
		if opt == nil {
			return nil
		}
		opts := make([]PickerOption, 0, len(opt.Options))
		for _, ch := range opt.Options {
			badge := ""
			if ch.Value == opt.CurrentValue {
				badge = "active"
			}
			sub := firstNonEmpty(ch.Group, formatEffortLabel(ch.Description))
			if ch.Group != "" && ch.Description != "" {
				sub = ch.Group + " · " + formatEffortLabel(ch.Description)
			}
			opts = append(opts, PickerOption{
				ID:       ch.Value,
				Title:    firstNonEmpty(ch.Label, ch.Value),
				Subtitle: sub,
				Badge:    badge,
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayPermissionsPicker:
		if m.threadID == "" {
			cur := firstNonEmpty(m.permissionMode, "host-default")
			presets := []struct{ id, title, desc string }{
				{"host-default", "Host default", "Use host configured sandbox and approvals"},
				{"read-only", "Read-only", "Inspect files and answer without edits or commands"},
				{"workspace-write", "Workspace write", "Edit files in workspace; ask on sensitive actions"},
				{"full-access", "Full access", "Unrestricted commands and workspace writes"},
			}
			var opts []PickerOption
			for _, pr := range presets {
				badge := ""
				if cur == pr.id {
					badge = "active"
				}
				opts = append(opts, PickerOption{ID: pr.id, Title: pr.title, Subtitle: pr.desc, Badge: badge})
			}
			return filterPickerOptions(opts, m.ovFilter)
		}
		var opts []PickerOption
		for _, pr := range m.permissionProfiles {
			badge := ""
			if pr.ID == m.permissionProfile {
				badge = "active"
			} else if !pr.Allowed {
				badge = "locked"
			}
			opts = append(opts, PickerOption{
				ID:       pr.ID,
				Title:    firstNonEmpty(pr.Label, permissionProfileLabel(pr.ID), pr.ID),
				Subtitle: pr.Description,
				Badge:    badge,
				Disabled: !pr.Allowed,
			})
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
		ag := m.findAgent(chosen.ID)
		m.beginThreadLoading(ag.ID, "__new__", "New "+firstNonEmpty(ag.Label, ag.ID)+" session")
		return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, "", m.workspace, true))
	case OverlaySessionPicker:
		agID := chosen.Badge
		ws := m.workspace
		if parts := strings.SplitN(chosen.PayloadText, "\x00", 2); len(parts) == 2 {
			agID = parts[0]
			ws = firstNonEmpty(parts[1], m.workspace)
		} else if chosen.PayloadText != "" {
			ws = chosen.PayloadText
		}
		ag := m.findAgent(agID)
		m.beginThreadLoading(ag.ID, chosen.ID, chosen.Title)
		return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, chosen.ID, ws, false))
	case OverlayModelPicker:
		if m.turnBlocksOptionChange() && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.showNotice("Cannot change model while a turn is running — press Esc to stop first", true)
		}
		prev := m.modelID
		m.modelID = chosen.ID
		m.userSetModel = true
		m.syncEffortForSelectedModel()
		m.toast = "Model selected: " + chosen.Title
		if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.setOptionCmd("model", prev, chosen.ID, chosen.Title)
		}
		return m, nil
	case OverlayEffortPicker:
		prev := m.effort
		m.effort = chosen.ID
		m.userSetEffort = true
		m.toast = "Effort set to " + chosen.Title
		if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.setOptionCmd("thought_level", prev, chosen.ID, chosen.Title)
		}
		return m, nil
	case OverlayPlannerPicker:
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change planner while a turn is running — press Esc to stop first", true)
		}
		prev := ""
		if m.plannerOption != nil {
			prev = m.plannerOption.CurrentValue
			m.plannerOption.CurrentValue = chosen.ID
		}
		return m, m.setOptionCmd("orchestrator_planner", prev, chosen.ID, chosen.Title)
	case OverlayExecutorPicker:
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change executor while a turn is running — press Esc to stop first", true)
		}
		prev := ""
		if m.executorOption != nil {
			prev = m.executorOption.CurrentValue
			m.executorOption.CurrentValue = chosen.ID
		}
		return m, m.setOptionCmd("orchestrator_executor", prev, chosen.ID, chosen.Title)
	case OverlayPermissionsPicker:
		if m.threadID == "" {
			m.permissionMode = chosen.ID
			m.toast = "Start permission: " + chosen.Title
			return m, nil
		}
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change permissions while a turn is running — press Esc to stop first", true)
		}
		return m, m.loadPermissionsCmd(chosen.ID)
	case OverlayModePicker:
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change mode while a turn is running — press Esc to stop first", true)
		}
		m.userSetMode = true
		if m.threadID == "" {
			m.mode = chosen.ID
			m.planMode = strings.EqualFold(chosen.ID, "plan")
			m.toast = "Mode set to " + chosen.ID
			return m, nil
		}
		return m, m.setModeCmd(chosen.ID)
	}
	return m, nil
}

func (m *Model) executePaletteAction(actionID string) (tea.Model, tea.Cmd) {
	switch actionID {
	case "new_chat":
		m.overlay = OverlayAgentPicker
	case "go_home":
		return m, m.resetToHome()
	case "switch_session":
		m.overlay = OverlaySessionPicker
	case "switch_model":
		if m.turnBlocksOptionChange() && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.showNotice("Cannot change model while a turn is running — press Esc to stop first", true)
		}
		m.overlay = OverlayModelPicker
	case "switch_effort":
		if len(m.effectiveEffortOptions()) == 0 {
			return m, m.showNotice("No reasoning/thinking effort choices for this model", true)
		}
		m.overlay = OverlayEffortPicker
	case "switch_planner":
		if m.plannerOption == nil || len(m.plannerOption.Options) == 0 {
			return m, m.showNotice("Orchestrator Planner option is only available when Orchestrator is active", true)
		}
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change planner while a turn is running — press Esc to stop first", true)
		}
		m.overlay = OverlayPlannerPicker
	case "switch_executor":
		if m.executorOption == nil || len(m.executorOption.Options) == 0 {
			return m, m.showNotice("Orchestrator Executor option is only available when Orchestrator is active", true)
		}
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change executor while a turn is running — press Esc to stop first", true)
		}
		m.overlay = OverlayExecutorPicker
	case "switch_permissions":
		return m.openPermissionsOverlay()
	case "load_older":
		if cmd := m.triggerLoadOlderCommand(); cmd != nil {
			return m, cmd
		}
	case "switch_mode":
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change mode while a turn is running — press Esc to stop first", true)
		}
		m.overlay = OverlayModePicker
	case "show_usage":
		m.overlay = OverlayUsage
		m.usageLoading = true
		m.usageErr = ""
		return m, m.refreshUsageCmd(true)
	case "paste_clipboard":
		return m, m.pasteClipboardCmd()
	case "toggle_detail":
		if m.detail == DetailVibe {
			m.setDetailLevel(DetailTech)
		} else {
			m.setDetailLevel(DetailVibe)
		}
	case "toggle_sidebar":
		m.sidebarOpen = !m.sidebarOpen
	case "copy_last":
		m.copyLastAssistantReply()
	case "stop_turn":
		return m, m.requestStopTurn()
	case "quit":
		m.quitting = true
		m.closeHub()
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) submitComposer() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.comp.Text())
	if text == "" && len(m.attachments) == 0 {
		return m, nil
	}

	if strings.HasPrefix(text, "/") {
		m.comp.Clear()
		m.slashMatches = nil
		m.atFiles = nil
		fields := strings.Fields(text)
		cmdName := strings.TrimPrefix(fields[0], "/")
		arg := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
		switch cmdName {
		case "new":
			m.overlay = OverlayAgentPicker
			return m, nil
		case "home":
			return m, m.resetToHome()
		case "sessions":
			m.overlay = OverlaySessionPicker
			return m, nil
		case "model":
			if m.turnBlocksOptionChange() && m.findAgent(m.agentID).HasCapability("session_options") {
				return m, m.showNotice("Cannot change model while a turn is running — press Esc to stop first", true)
			}
			if arg == "" {
				m.overlay = OverlayModelPicker
				return m, nil
			}
			prev := m.modelID
			m.modelID = arg
			m.userSetModel = true
			m.syncEffortForSelectedModel()
			if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
				return m, m.setOptionCmd("model", prev, arg, arg)
			}
			m.toast = "Model set to " + modelDisplayName(arg, m.models)
			return m, nil
		case "effort":
			effs := m.effectiveEffortOptions()
			if arg == "" {
				if len(effs) == 0 {
					return m, m.showNotice("No reasoning/thinking effort choices for this model", true)
				}
				m.overlay = OverlayEffortPicker
				return m, nil
			}
			prev := m.effort
			m.effort = arg
			m.userSetEffort = true
			if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
				return m, m.setOptionCmd("thought_level", prev, arg, formatEffortLabel(arg))
			}
			m.toast = "Effort set to " + formatEffortLabel(arg)
			return m, nil
		case "planner":
			if m.plannerOption == nil || len(m.plannerOption.Options) == 0 {
				return m, m.showNotice("Orchestrator Planner option is only available when Orchestrator is active", true)
			}
			if m.turnBlocksOptionChange() {
				return m, m.showNotice("Cannot change planner while a turn is running — press Esc to stop first", true)
			}
			if arg == "" {
				m.overlay = OverlayPlannerPicker
				return m, nil
			}
			prev := m.plannerOption.CurrentValue
			m.plannerOption.CurrentValue = arg
			return m, m.setOptionCmd("orchestrator_planner", prev, arg, arg)
		case "executor":
			if m.executorOption == nil || len(m.executorOption.Options) == 0 {
				return m, m.showNotice("Orchestrator Executor option is only available when Orchestrator is active", true)
			}
			if m.turnBlocksOptionChange() {
				return m, m.showNotice("Cannot change executor while a turn is running — press Esc to stop first", true)
			}
			if arg == "" {
				m.overlay = OverlayExecutorPicker
				return m, nil
			}
			prev := m.executorOption.CurrentValue
			m.executorOption.CurrentValue = arg
			return m, m.setOptionCmd("orchestrator_executor", prev, arg, arg)
		case "permissions":
			ag := m.findAgent(m.agentID)
			if !ag.HasCapability("permission_profiles") {
				return m, m.showNotice("Permissions control is unavailable for "+firstNonEmpty(ag.Label, ag.ID, "this runtime"), true)
			}
			if arg != "" && m.threadID != "" {
				if m.turnBlocksOptionChange() {
					return m, m.showNotice("Cannot change permissions while a turn is running — press Esc to stop first", true)
				}
				return m, m.loadPermissionsCmd(arg)
			}
			if arg != "" && m.threadID == "" {
				switch arg {
				case "host-default", "read-only", "workspace-write", "full-access":
					m.permissionMode = arg
					m.toast = "Start permission: " + arg
				default:
					return m, m.showNotice("Unknown start permission preset: "+arg, true)
				}
				return m, nil
			}
			return m.openPermissionsOverlay()
		case "older":
			if cmd := m.triggerLoadOlderCommand(); cmd != nil {
				return m, cmd
			}
			return m, nil
		case "mode":
			if m.turnBlocksOptionChange() {
				return m, m.showNotice("Cannot change mode while a turn is running — press Esc to stop first", true)
			}
			if arg == "" {
				m.overlay = OverlayModePicker
				return m, nil
			}
			m.userSetMode = true
			if m.threadID == "" {
				m.mode = arg
				m.planMode = strings.EqualFold(arg, "plan")
				m.toast = "Mode set to " + arg
				return m, nil
			}
			return m, m.setModeCmd(arg)
		case "usage":
			m.overlay = OverlayUsage
			m.usageLoading = true
			m.usageErr = ""
			return m, m.refreshUsageCmd(true)
		case "paste":
			return m, m.pasteClipboardCmd()
		case "attach":
			if arg == "" {
				m.appendSystemMsg("Usage: /attach <path-to-image-or-file>", true)
				return m, nil
			}
			att, err := inspectAttachmentPath(arg, m.workspace, false)
			if err != nil {
				m.appendSystemMsg("Attach failed: "+err.Error(), true)
				return m, nil
			}
			m.addAttachments([]AttachmentItem{att})
			return m, nil
		case "clear-attachments":
			m.attachments = nil
			m.toast = "Cleared queued attachments"
			return m, nil
		case "detail":
			if arg == "tech" {
				m.setDetailLevel(DetailTech)
			} else if arg == "vibe" {
				m.setDetailLevel(DetailVibe)
			} else if m.detail == DetailVibe {
				m.setDetailLevel(DetailTech)
			} else {
				m.setDetailLevel(DetailVibe)
			}
			return m, nil
		case "sidebar":
			m.sidebarOpen = !m.sidebarOpen
			return m, nil
		case "stop":
			if cmd := m.requestStopTurn(); cmd != nil {
				return m, cmd
			}
			if !m.stoppingTurn {
				m.appendSystemMsg("No active turn to interrupt.", false)
			}
			return m, nil
		case "copy":
			m.copyLastAssistantReply()
			return m, nil
		case "help":
			helpMsg := "Shortcuts: Ctrl+P/K palette · Shift+Tab agent/mode · Ctrl+V paste · Ctrl+D vibe/tech · Ctrl+B sidebar · Ctrl+Y copy · Esc stop · @ file · /usage · /home · /sessions"
			if m.threadID == "" {
				m.toast = helpMsg
			} else {
				m.appendSystemMsg(helpMsg, false)
			}
			return m, nil
		}
	}

	if m.threadID == "" {
		ag := m.homeLaunchAgent()
		if ag.ID == "" || !ag.Ready {
			m.toast = "No ready agent runtime available on host."
			return m, nil
		}
		if len(m.attachments) > 0 && !ag.HasCapability("attachments") {
			m.toast = "Selected runtime does not advertise attachments capability."
			return m, nil
		}
		m.comp.Clear()
		m.slashMatches = nil
		m.atFiles = nil
		atts := slices.Clone(m.attachments)
		m.attachments = nil
		m.scrollOffset = 0
		m.pendingTurn = true
		m.turnStartedAt = time.Now()
		return m, tea.Batch(m.ensureSpinnerCmd(), m.startThreadAndSendCmd(ag, m.workspace, m.modelID, m.mode, text, atts))
	}
	ag := m.findAgent(m.agentID)
	if m.stoppingTurn {
		m.toast = "Turn is stopping… wait a moment then press Enter"
		return m, nil
	}
	if len(m.attachments) > 0 && !ag.HasCapability("attachments") {
		m.appendSystemMsg("Active runtime does not advertise attachments capability.", true)
		return m, nil
	}
	if m.activeTurn != "" && !ag.HasCapability("steer") {
		m.appendSystemMsg("Wait for the active turn to finish or press Esc to stop.", false)
		return m, nil
	}
	if m.activeTurn != "" && len(m.attachments) > 0 && !ag.HasCapability("steer_attachments") {
		m.appendSystemMsg("Active runtime does not support attachments while steering; wait for turn to finish.", true)
		return m, nil
	}
	m.comp.Clear()
	m.slashMatches = nil
	m.atFiles = nil
	atts := slices.Clone(m.attachments)
	m.attachments = nil
	m.scrollOffset = 0
	m.pendingTurn = true
	if m.turnStartedAt.IsZero() {
		m.turnStartedAt = time.Now()
	}
	return m, tea.Batch(m.ensureSpinnerCmd(), m.sendPromptCmd(text, atts))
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

func (m *Model) turnBlocksOptionChange() bool {
	return (m.threadID == "" && m.pendingTurn) || (m.threadID != "" && (m.activeTurn != "" || m.pendingTurn || m.loadingThread != ""))
}

func (m *Model) requestStopTurn() tea.Cmd {
	if m.activeTurn == "" || m.hub == nil || m.threadID == "" {
		return nil
	}
	if m.stoppingTurn {
		m.toast = "Already stopping turn…"
		return nil
	}
	m.stoppingTurn = true
	return m.interruptCmd()
}

func matchQuestionOption(raw string, opts []QuestionOption) (string, bool) {
	for _, o := range opts {
		v := firstNonEmpty(o.Value, o.Label)
		if strings.EqualFold(raw, o.Value) || strings.EqualFold(raw, o.Label) {
			return v, true
		}
	}
	return "", false
}
