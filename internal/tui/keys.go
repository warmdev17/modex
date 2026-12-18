package tui

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/theme"
)

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		m.quitting = true
		m.closeHub()
		return m, tea.Quit
	}

	if m.overlay != OverlayNone {
		return m.handleOverlayKey(msg)
	}

	if m.keyMatches(msg, "palette") || (msg.Type == tea.KeyCtrlK && !m.isKeyBoundElsewhere("ctrl+k", "palette")) || (msg.Type == tea.KeyF1 && !m.isKeyBoundElsewhere("f1", "palette")) {
		m.overlay = OverlayPalette
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	}

	if m.loadingThread != "" {
		if msg.Type == tea.KeyEsc {
			if !m.hasOpenedThread {
				cmd := m.resetToHome()
				m.setToast("Cancelled opening session")
				return m, cmd
			}
			m.openGen++
			m.clearThreadLoading()
			m.setToast("Cancelled opening session")
		}
		return m, nil
	}

	switch {
	case m.keyMatches(msg, "toggle_detail"):
		if m.detail == DetailVibe {
			m.setDetailLevel(DetailTech)
		} else {
			m.setDetailLevel(DetailVibe)
		}
		return m, nil
	case m.keyMatches(msg, "toggle_expand_step"):
		if m.activeOrchRunID != "" {
			m.toggleOrchLatestStepExpanded()
			return m, nil
		}
		if m.threadID == "" {
			return m, nil
		}
		if m.detail == DetailVibe {
			m.setDetailLevel(DetailTech)
			m.toggleLatestStepExpanded(true)
		} else {
			m.toggleLatestStepExpanded(false)
		}
		return m, nil
	case m.keyMatches(msg, "toggle_sidebar"):
		m.sidebarOpen = !m.sidebarOpen
		return m, nil
	case m.keyMatches(msg, "copy_last"):
		m.copyLastAssistantReply()
		return m, nil
	case msg.Type == tea.KeyPgUp:
		m.scrollOffset += 8
		if cmd := m.maybeLoadOlderHistory(); cmd != nil {
			return m, cmd
		}
		return m, nil
	case msg.Type == tea.KeyPgDown:
		m.scrollOffset -= 8
		if m.scrollOffset < 0 {
			m.scrollOffset = 0
		}
		return m, nil
	case msg.Type == tea.KeyEnd:
		m.scrollOffset = 0
		return m, nil
	case m.keyMatches(msg, "switch_mode"):
		if m.activeOrchRunID != "" {
			run := m.activeOrchRun()
			if run == nil || !orchRunIsTerminal(run.Status) {
				return m, m.showNotice("Follow-up mode switches once the pipeline finishes", true)
			}
			m.orchReplanMode = !m.orchReplanMode
			if m.orchReplanMode {
				m.setToast("Follow-up mode: Re-plan")
			} else {
				m.setToast("Follow-up mode: Direct")
			}
			return m, nil
		}
		if m.threadID == "" {
			if m.turnBlocksOptionChange() {
				return m, m.showNotice("Starting session — wait a moment before switching agent", true)
			}
			ag, cmd := m.cycleHomeAgent()
			if ag.ID != "" {
				m.setToast("Agent: " + firstNonEmpty(ag.Label, ag.ID))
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
		prevMode := m.mode
		m.mode = nextMode
		m.planMode = strings.EqualFold(nextMode, "plan")
		m.userSetMode = true
		return m, m.setModeCmd(prevMode, nextMode)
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

	if m.keyMatches(msg, "newline") {
		m.comp.Insert("\n")
		m.refreshSlashMatches()
		return m, nil
	}
	if m.keyMatches(msg, "paste_clipboard") {
		return m, m.pasteClipboardCmd()
	}

	switch msg.Type {
	case tea.KeyEsc:
		if !m.isBusy() && (m.noticeText != "" || m.toast != "") {
			m.clearNotice()
			m.clearToast()
			return m, nil
		}
		if m.activeOrchRunID != "" {
			return m, m.requestStopOrchRun()
		}
		return m, m.requestStopTurn()
	case tea.KeyEnter:
		if msg.Alt {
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
			m.setToast("Removed " + label)
			return m, nil
		}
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
				m.setToast(fmt.Sprintf("Pick option 1..%d", len(q.Options)))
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
	isPaletteToggle := m.keyMatches(msg, "palette") ||
		(msg.Type == tea.KeyCtrlK && !m.isKeyBoundElsewhere("ctrl+k", "palette")) ||
		(msg.Type == tea.KeyF1 && !m.isKeyBoundElsewhere("f1", "palette"))

	if m.overlay == OverlayUsage {
		if msg.Type == tea.KeyEsc || msg.Type == tea.KeyEnter || isPaletteToggle {
			m.overlay = OverlayNone
			return m, nil
		}
		if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
			switch msg.Runes[0] {
			case 'q', 'Q':
				m.overlay = OverlayNone
			case 'r', 'R':
				m.usageLoading = true
				m.usageErr = ""
				return m, m.refreshUsageCmd(true)
			}
		}
		return m, nil
	}
	if m.overlay == OverlayKeys && m.keyCaptureAction != "" {
		return m.handleKeyCaptureInput(msg)
	}
	if msg.Type == tea.KeyEsc || isPaletteToggle {
		wasSettings := m.overlay == OverlaySettings
		m.revertThemePreview()
		m.keyCaptureAction = ""
		m.overlay = OverlayNone
		m.confirmAction = nil
		m.orchChainStep = 0
		if wasSettings && m.settingsStatus != "" {
			if strings.Contains(strings.ToLower(m.settingsStatus), "failed") {
				m.setErrorToast(m.settingsStatus)
			} else {
				m.setToast(m.settingsStatus)
			}
			m.settingsStatus = ""
		}
		return m, nil
	}
	items := m.activeOverlayOptions()
	switch msg.Type {
	case tea.KeyUp:
		if m.ovSelected > 0 {
			m.ovSelected--
		}
		m.previewSelectedThemeOrAccent()
		return m, nil
	case tea.KeyDown:
		if m.ovSelected < len(items)-1 {
			m.ovSelected++
		}
		m.previewSelectedThemeOrAccent()
		return m, nil
	case tea.KeyBackspace:
		if m.overlay == OverlayKeys && m.ovFilter == "" && m.ovSelected >= 0 && m.ovSelected < len(items) {
			chosen := items[m.ovSelected]
			if strings.HasPrefix(chosen.ID, "keybind:") {
				actID := strings.TrimPrefix(chosen.ID, "keybind:")
				if a, ok := keyActionByID(actID); ok {
					kb := m.activeKeybinds()
					if conflict := findKeyConflict(kb, actID, a.Default); conflict != "" {
						return m, m.showNotice("Default key "+a.Default+" already assigned to "+conflict, true)
					}
					a.Set(&kb, a.Default)
					m.cfg.Keybindings = kb
					return m, m.saveTUIConfigAndToast(a.Title + " reset to " + a.Default)
				}
			}
		}
		if len(m.ovFilter) > 0 {
			r := []rune(m.ovFilter)
			m.ovFilter = string(r[:len(r)-1])
			m.ovSelected = 0
			m.previewSelectedThemeOrAccent()
		}
		return m, nil
	case tea.KeySpace:
		m.ovFilter += " "
		m.ovSelected = 0
		m.previewSelectedThemeOrAccent()
		return m, nil
	case tea.KeyRunes:
		m.ovFilter += string(msg.Runes)
		m.ovSelected = 0
		m.previewSelectedThemeOrAccent()
		return m, nil
	case tea.KeyEnter:
		if len(items) == 0 || m.ovSelected >= len(items) {
			return m, nil
		}
		chosen := items[m.ovSelected]
		if chosen.Disabled {
			m.setToast("Unavailable: " + chosen.Subtitle)
			return m, nil
		}
		return m.executeOverlayChoice(chosen)
	}
	return m, nil
}

func (m *Model) activeOverlayOptions() []PickerOption {
	switch m.overlay {
	case OverlayPalette:
		actions := filterPaletteActions(builtInPaletteActionsWithKeybinds(m.activeKeybinds()), m.ovFilter)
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
		if len(m.orchRuns) > 0 {
			for _, r := range m.orchRuns {
				badge := "orch · " + formatOrchStatusLabelTUI(r.Status)
				if rel := formatRelativeTime(r.UpdatedAt, now); rel != "" {
					badge += " · " + rel
				}
				opts = append(opts, PickerOption{
					ID:          "__orch__:" + r.ID,
					Title:       firstNonEmpty(r.Title, r.Goal, r.ID),
					Subtitle:    "",
					Badge:       badge,
					PayloadText: "orch\x00" + r.Workspace,
				})
			}
		}
		for _, s := range m.visibleSessions() {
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
			sub := ""
			if isOrchestratorModel(md.ID, md.DisplayName) && m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
				sub = "Configure Planner & Executor next"
			}
			opts = append(opts, PickerOption{ID: md.ID, Title: md.DisplayName, Subtitle: sub, Badge: badge})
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
	case OverlayAccountsPicker:
		var opts []PickerOption
		if m.activeLogin != nil && m.activeLogin.Mode == "device_code" && m.activeLogin.LoginID != "" {
			opts = append(opts, PickerOption{
				ID:       "login-cancel:" + m.activeLogin.LoginID,
				Title:    "Cancel active login · " + firstNonEmpty(m.activeLogin.UserCode, m.activeLogin.AccountID),
				Subtitle: m.activeLogin.VerificationURL,
				Badge:    "cancel",
			})
		}
		opts = append(opts, PickerOption{
			ID:       "accounts-refresh",
			Title:    "Refresh host accounts",
			Subtitle: "/accounts switch|create|delete|login <agent> <id>",
			Badge:    "refresh",
		})
		for _, sum := range m.accounts {
			if len(sum.Accounts) == 0 {
				badge := "unavailable"
				if sum.Ready {
					badge = "ready"
				}
				opts = append(opts, PickerOption{
					ID:       "info:" + sum.Agent,
					Title:    firstNonEmpty(sum.Label, sum.Agent),
					Subtitle: firstNonEmpty(sum.AuthSummary, sum.Reason, sum.Note),
					Badge:    badge,
					Disabled: true,
				})
				continue
			}
			for _, acc := range sum.Accounts {
				switchable := !acc.Active && !strings.HasPrefix(acc.ID, "env:") && sum.Agent != "antigravity"
				switch {
				case switchable:
					opts = append(opts, PickerOption{
						ID:       "switch:" + sum.Agent + "\x00" + acc.ID + "\x00" + acc.Integration,
						Title:    firstNonEmpty(sum.Label, sum.Agent) + " · " + acc.Label,
						Subtitle: firstNonEmpty(acc.AuthSummary, "Inactive profile — Enter to switch"),
						Badge:    "switch",
					})
					if sum.Agent == "codex" || sum.Agent == "claude" || sum.Agent == "opencode" {
						opts = append(opts, PickerOption{
							ID:       "login:" + sum.Agent + "\x00" + acc.ID,
							Title:    firstNonEmpty(sum.Label, sum.Agent) + " · " + acc.Label + " (Sign in)",
							Subtitle: firstNonEmpty(acc.AuthSummary, sum.Note, "Start host/device sign-in before switching"),
							Badge:    "sign-in",
						})
					}
				case sum.Agent != "antigravity":
					badge := "sign-in"
					if acc.Active {
						badge = "active · sign-in"
					}
					opts = append(opts, PickerOption{
						ID:       "login:" + sum.Agent + "\x00" + acc.ID,
						Title:    firstNonEmpty(sum.Label, sum.Agent) + " · " + acc.Label,
						Subtitle: firstNonEmpty(acc.AuthSummary, sum.Note, "Start host/device sign-in"),
						Badge:    badge,
					})
				default:
					opts = append(opts, PickerOption{
						ID:       "info:" + sum.Agent + ":" + acc.ID,
						Title:    firstNonEmpty(sum.Label, sum.Agent) + " · " + acc.Label,
						Subtitle: firstNonEmpty(acc.AuthSummary, sum.Note),
						Badge:    "host auth",
						Disabled: true,
					})
				}
			}
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayStashPicker:
		opts := []PickerOption{{
			ID:       "stash-save",
			Title:    "Save working changes (git stash -u)",
			Subtitle: shortenHome(m.workspace),
			Badge:    "save",
		}}
		for _, st := range m.stashes {
			opts = append(opts, PickerOption{
				ID:       "stash-pop:" + st.Ref,
				Title:    firstNonEmpty(st.Message, st.Ref),
				Subtitle: st.Ref + " · Enter to pop",
				Badge:    "pop",
			})
			opts = append(opts, PickerOption{
				ID:       "stash-apply:" + st.Ref,
				Title:    "Apply " + st.Ref + " (keep stash)",
				Subtitle: st.Message,
				Badge:    "apply",
			})
			opts = append(opts, PickerOption{
				ID:       "stash-drop:" + st.Ref,
				Title:    "Drop " + st.Ref,
				Subtitle: st.Message,
				Badge:    "drop",
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayOrchOverview:
		opts := []PickerOption{{
			ID:       "orch-refresh",
			Title:    "Refresh Orchestrator roles & runs",
			Subtitle: "/orch start <goal> · /orch role <role> <agent> [model]",
			Badge:    "refresh",
		}}
		for _, r := range m.orchRuns {
			title := firstNonEmpty(r.Title, r.Goal, r.ID)
			opts = append(opts, PickerOption{
				ID:       "orch-open:" + r.ID,
				Title:    "Open run: " + title,
				Subtitle: r.Goal,
				Badge:    formatOrchStatusLabelTUI(r.Status),
			})
			if strings.HasPrefix(r.Status, "awaiting_") {
				opts = append(opts, PickerOption{
					ID:       "orch-approve:" + r.ID,
					Title:    "Approve: " + title,
					Subtitle: r.Goal,
					Badge:    "approve",
				})
				opts = append(opts, PickerOption{
					ID:       "orch-reject:" + r.ID,
					Title:    "Reject: " + title,
					Subtitle: r.Goal,
					Badge:    "reject",
				})
			} else if r.Status == "failed" || r.Status == "cancelled" {
				opts = append(opts, PickerOption{
					ID:       "orch-retry:" + r.ID,
					Title:    "Retry: " + title,
					Subtitle: firstNonEmpty(r.Error, r.Goal),
					Badge:    "retry",
				})
			} else if r.Status == "pending" || r.Status == "running" || r.Status == "waiting_decision" {
				opts = append(opts, PickerOption{
					ID:       "orch-cancel:" + r.ID,
					Title:    "Cancel: " + title,
					Subtitle: r.Goal,
					Badge:    "stop",
				})
			}
			if (r.Status == "completed" || r.Status == "failed" || r.Status == "cancelled") && r.WorktreePath != "" {
				opts = append(opts, PickerOption{
					ID:       "orch-cleanup:" + r.ID,
					Title:    "Cleanup worktree: " + firstNonEmpty(r.WorktreeBranch, r.WorktreePath),
					Subtitle: title,
					Badge:    "cleanup",
				})
			}
		}
		if m.orchConfig != nil {
			for _, rr := range m.orchConfig.Roles {
				modeBadge := "pinned"
				if rr.IsDefault {
					modeBadge = "auto"
				}
				opts = append(opts, PickerOption{
					ID:       "orch-role-info:" + rr.Role,
					Title:    rr.Role + " -> " + firstNonEmpty(rr.AgentLabel, rr.Agent, "unassigned"),
					Subtitle: firstNonEmpty(rr.Model, rr.AccountLabel, rr.Reason, "Run /orch role "+rr.Role+" <agent>"),
					Badge:    modeBadge,
				})
			}
		}
		opts = append(opts, PickerOption{
			ID:       "orch-auto",
			Title:    "Reset all Orchestrator roles to Auto defaults",
			Subtitle: "Uses smart cross-provider routing",
			Badge:    "auto",
		})
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayConfirmAction:
		if m.confirmAction == nil {
			return nil
		}
		return []PickerOption{
			{
				ID:       "confirm-yes",
				Title:    "Confirm: " + firstNonEmpty(m.confirmAction.Title, "Proceed"),
				Subtitle: m.confirmAction.Subtitle,
				Badge:    "confirm",
			},
			{
				ID:       "confirm-no",
				Title:    "Cancel",
				Subtitle: "Leave current state unchanged",
				Badge:    "esc",
			},
		}
	case OverlayTheme:
		sysBadge := ""
		if m.sharedCfg.ThemeMode == "system" {
			sysBadge = "active"
		}
		opts := []PickerOption{
			{
				ID:       "mode:system",
				Title:    "Follow System Theme",
				Subtitle: "Auto-switch between Dark (" + m.sharedCfg.DarkTheme + ") and Light (" + m.sharedCfg.LightTheme + ")",
				Badge:    sysBadge,
			},
		}
		for _, spec := range theme.DarkThemes() {
			badge := "dark"
			if m.sharedCfg.DarkTheme == spec.ID {
				if m.sharedCfg.ThemeMode == "dark" {
					badge = "active · dark"
				} else if m.sharedCfg.ThemeMode == "system" {
					badge = "dark default"
				}
			}
			opts = append(opts, PickerOption{
				ID:           "theme:" + spec.ID,
				Title:        spec.NameEn,
				Subtitle:     spec.SubtitleEn,
				Badge:        badge,
				SwatchColors: []string{spec.Palette.Base, spec.Palette.Surface, spec.Palette.Accent, spec.Palette.PlanAccent, spec.Palette.Success},
			})
		}
		for _, spec := range theme.LightThemes() {
			badge := "light"
			if m.sharedCfg.LightTheme == spec.ID {
				if m.sharedCfg.ThemeMode == "light" {
					badge = "active · light"
				} else if m.sharedCfg.ThemeMode == "system" {
					badge = "light default"
				}
			}
			opts = append(opts, PickerOption{
				ID:           "theme:" + spec.ID,
				Title:        spec.NameEn,
				Subtitle:     spec.SubtitleEn,
				Badge:        badge,
				SwatchColors: []string{spec.Palette.Base, spec.Palette.Surface, spec.Palette.Accent, spec.Palette.PlanAccent, spec.Palette.Success},
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayAccent:
		var opts []PickerOption
		curAccent := firstNonEmpty(m.sharedCfg.Accent, "theme")
		for _, preset := range theme.Accents() {
			res := theme.Resolve(m.sharedCfg.ThemeMode, m.sharedCfg.DarkTheme, m.sharedCfg.LightTheme, preset.ID, m.systemDark)
			badge := ""
			if strings.EqualFold(curAccent, preset.ID) {
				badge = "active"
			}
			sub := "Accent " + res.Palette.Accent + " · Plan " + res.Palette.PlanAccent
			if preset.ID == "theme" {
				sub = "Use active theme default accent (" + res.Palette.Accent + ")"
			}
			opts = append(opts, PickerOption{
				ID:           "accent:" + preset.ID,
				Title:        preset.NameEn,
				Subtitle:     sub,
				Badge:        badge,
				SwatchColors: []string{res.Palette.Accent, res.Palette.PlanAccent},
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayKeys:
		kb := m.activeKeybinds()
		var opts []PickerOption
		for _, a := range tuiKeyActions {
			badge := keyDisplayLabel(a.Get(kb))
			if m.keyCaptureAction == a.ID {
				badge = "press key…"
			}
			opts = append(opts, PickerOption{
				ID:       "keybind:" + a.ID,
				Title:    a.Title,
				Subtitle: a.Description + " (default: " + a.Default + ")",
				Badge:    badge,
			})
		}
		opts = append(opts, PickerOption{
			ID:       "keys:reset",
			Title:    "Reset all keybindings to defaults",
			Subtitle: "Restore ctrl+p, ctrl+b, ctrl+d, ctrl+o, ctrl+y, ctrl+v, shift+tab, alt+enter",
			Badge:    "reset",
		})
		return filterPickerOptions(opts, m.ovFilter)
	case OverlaySettings:
		onOff := func(v bool) string {
			if v {
				return "ON"
			}
			return "OFF"
		}
		subRecent := "Display up to 3 recent workspace chats below the Home composer"
		if m.settingsStatus != "" {
			subRecent = m.settingsStatus
		}
		sidePos := "LEFT"
		if m.isSidebarRight() {
			sidePos = "RIGHT"
		}
		sideDef := strings.ToUpper(firstNonEmpty(m.cfg.SidebarDefault, "auto"))
		detailLbl := strings.ToUpper(string(m.detail))
		pal := m.p()
		opts := []PickerOption{
			{
				ID:       "toggle_home_recent",
				Title:    "Show recent sessions on Home",
				Subtitle: subRecent,
				Badge:    onOff(m.cfg.ShowHomeRecent),
			},
			{
				ID:           "open_theme",
				Title:        "UI Theme",
				Subtitle:     "Browse all 19 Dark & Light palettes with live preview (/theme)",
				Badge:        pal.ThemeName,
				SwatchColors: []string{string(pal.Base), string(pal.Accent), string(pal.PlanAccent)},
			},
			{
				ID:           "open_accent",
				Title:        "Global Accent Color",
				Subtitle:     "Choose accent preset with Plan collision safety (/accent)",
				Badge:        firstNonEmpty(m.sharedCfg.Accent, "theme"),
				SwatchColors: []string{string(pal.Accent), string(pal.PlanAccent)},
			},
			{
				ID:       "cycle_theme_mode",
				Title:    "Theme Mode",
				Subtitle: "Cycle Dark, Light, or Follow System",
				Badge:    strings.ToUpper(firstNonEmpty(m.sharedCfg.ThemeMode, "dark")),
			},
			{
				ID:       "cycle_detail_mode",
				Title:    "Default Detail Mode",
				Subtitle: "Synced Vibe (clean chat) vs Tech (tool traces) saved in config.json",
				Badge:    detailLbl,
			},
			{
				ID:       "toggle_transparent_prompt",
				Title:    "Transparent prompt & user bubbles",
				Subtitle: "Omit background fills on composer & user bubbles for terminal glass",
				Badge:    onOff(m.cfg.TransparentPrompt),
			},
			{
				ID:       "toggle_sidebar_position",
				Title:    "Sidebar position",
				Subtitle: "Dock sessions/quota sidebar on Left or Right side",
				Badge:    sidePos,
			},
			{
				ID:       "cycle_sidebar_default",
				Title:    "Sidebar startup visibility",
				Subtitle: "Choose AUTO (Tech=open), OPEN, or HIDDEN on TUI launch",
				Badge:    sideDef,
			},
			{
				ID:       "cycle_sidebar_width",
				Title:    "Sidebar width",
				Subtitle: "Cycle sidebar column width (26 / 28 / 32 / 36 / 40 cols)",
				Badge:    fmt.Sprintf("%d cols", firstNonZero(m.cfg.SidebarWidth, 32)),
			},
			{
				ID:       "toggle_header_meta",
				Title:    "Show header model & mode badges",
				Subtitle: "Display runtime/model/detail badges in chat top header",
				Badge:    onOff(m.cfg.ShowHeaderMeta),
			},
			{
				ID:       "toggle_footer_hints",
				Title:    "Show footer & prompt shortcut hints",
				Subtitle: "Display keyboard shortcut hints beneath composer and footer",
				Badge:    onOff(m.cfg.ShowFooterHints),
			},
			{
				ID:       "toggle_workspace_path",
				Title:    "Show workspace path in footer",
				Subtitle: "Display repo path & git branch in Home/Chat/Orch footer",
				Badge:    onOff(m.cfg.ShowWorkspacePath),
			},
			{
				ID:       "toggle_sidebar_quota",
				Title:    "Show quota meters in sidebar",
				Subtitle: "Include context & provider 5h/7d rate bars in cockpit sidebar",
				Badge:    onOff(m.cfg.ShowQuotaInSidebar),
			},
			{
				ID:       "toggle_compact_messages",
				Title:    "Compact chat message spacing",
				Subtitle: "Remove extra vertical padding inside user message bubbles",
				Badge:    onOff(m.cfg.CompactMessages),
			},
			{
				ID:       "toggle_notif_in_app",
				Title:    "Notifications: In-app banner",
				Subtitle: "Show top-right glass toast for background turns & gates (config.json)",
				Badge:    onOff(m.sharedCfg.Notifications.InApp),
			},
			{
				ID:       "toggle_notif_os",
				Title:    "Notifications: OS desktop alerts",
				Subtitle: "Send native desktop alerts when background turns or gates need attention",
				Badge:    onOff(m.sharedCfg.Notifications.OS),
			},
			{
				ID:       "toggle_notif_completed",
				Title:    "Notifications: Turn completed",
				Subtitle: "Alert when a background conversation finishes a turn",
				Badge:    onOff(m.sharedCfg.Notifications.OnTurnCompleted),
			},
			{
				ID:       "toggle_notif_failed",
				Title:    "Notifications: Turn failed / error",
				Subtitle: "Alert when a background turn or command fails with an error",
				Badge:    onOff(m.sharedCfg.Notifications.OnTurnFailed),
			},
			{
				ID:       "toggle_notif_decision",
				Title:    "Notifications: Approvals & questions",
				Subtitle: "Alert immediately when a permission gate or user question waits",
				Badge:    onOff(m.sharedCfg.Notifications.OnDecisionRequired),
			},
			{
				ID:       "toggle_notif_sound",
				Title:    "Notifications: Alert sound",
				Subtitle: "Request a system chime when OS notifications fire",
				Badge:    onOff(m.sharedCfg.Notifications.Sound),
			},
			{
				ID:       "toggle_notif_unfocused",
				Title:    "Notifications: OS only when unfocused",
				Subtitle: "Suppress native OS popups while this cockpit window is focused",
				Badge:    onOff(m.sharedCfg.Notifications.WhenUnfocusedOnly),
			},
			{
				ID:       "toggle_notif_osc",
				Title:    "Notifications: Terminal OSC alerts",
				Subtitle: "Send SSH-safe OSC 777 / OSC 9 escapes when native OS alerts are unavailable",
				Badge:    onOff(m.cfg.OSCNotifications),
			},
			{
				ID:       "send_test_notification",
				Title:    "Notifications: Send test alert",
				Subtitle: "Fire a sample in-app toast and OS/OSC notification now",
				Badge:    "test",
			},
			{
				ID:       "open_keybindings",
				Title:    "Customize keybindings",
				Subtitle: "Inspect or rebind keyboard shortcuts (/keys)",
				Badge:    "/keys",
			},
			{
				ID:       "reset_all_settings",
				Title:    "Reset TUI & shared defaults",
				Subtitle: "Restore default Catppuccin Mocha palette, layout & shortcuts",
				Badge:    "reset",
			},
		}
		return filterPickerOptions(opts, m.ovFilter)
	}
	return nil
}

func (m *Model) executeOverlayChoice(chosen PickerOption) (tea.Model, tea.Cmd) {
	mode := m.overlay
	prevFilter := m.ovFilter
	prevSelected := m.ovSelected
	m.overlay = OverlayNone
	m.ovFilter = ""
	m.ovSelected = 0

	switch mode {
	case OverlayPalette:
		return m.executePaletteAction(chosen.ID)
	case OverlayAgentPicker:
		ag := m.findAgent(chosen.ID)
		m.homeAgentAutoPicked = false
		m.beginThreadLoading(ag.ID, "__new__", "New "+firstNonEmpty(ag.Label, ag.ID)+" session")
		return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, "", m.orchWorkspace(), true))
	case OverlaySessionPicker:
		if strings.HasPrefix(chosen.ID, "__orch__:") {
			return m, m.openOrchRun(strings.TrimPrefix(chosen.ID, "__orch__:"))
		}
		agID := chosen.Badge
		ws := m.orchWorkspace()
		if parts := strings.SplitN(chosen.PayloadText, "\x00", 2); len(parts) == 2 {
			agID = parts[0]
			ws = firstNonEmpty(parts[1], ws)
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
		if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
			if isOrchestratorModel(chosen.ID, chosen.Title) {
				if chosen.ID == prev {
					if m.plannerOption != nil && len(m.plannerOption.Options) > 0 {
						m.overlay = OverlayPlannerPicker
						m.ovSelected = indexOfCurrentChoice(m.plannerOption)
						m.orchChainStep = 2
						return m, nil
					}
					if m.executorOption != nil && len(m.executorOption.Options) > 0 {
						m.overlay = OverlayExecutorPicker
						m.ovSelected = indexOfCurrentChoice(m.executorOption)
						m.orchChainStep = 0
						return m, nil
					}
				}
				m.orchChainStep = 1
				return m, m.setOptionCmd("model", prev, chosen.ID, chosen.Title)
			}
			m.orchChainStep = 0
			m.setToast("Model selected: " + chosen.Title)
			return m, m.setOptionCmd("model", prev, chosen.ID, chosen.Title)
		}
		m.orchChainStep = 0
		m.setToast("Model selected: " + chosen.Title)
		return m, nil
	case OverlayEffortPicker:
		prev := m.effort
		m.effort = chosen.ID
		m.userSetEffort = true
		m.setToast("Effort set to " + chosen.Title)
		if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.setOptionCmd("thought_level", prev, chosen.ID, chosen.Title)
		}
		return m, nil
	case OverlayPlannerPicker:
		wasChain := m.orchChainStep == 2
		m.orchChainStep = 0
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change planner while a turn is running — press Esc to stop first", true)
		}
		prev := ""
		if m.plannerOption != nil {
			prev = m.plannerOption.CurrentValue
		}
		changed := chosen.ID != prev || prev == ""
		if !changed {
			if wasChain && m.executorOption != nil && len(m.executorOption.Options) > 0 {
				m.overlay = OverlayExecutorPicker
				m.ovFilter = ""
				m.ovSelected = indexOfCurrentChoice(m.executorOption)
			}
			return m, nil
		}
		if m.plannerOption != nil {
			m.plannerOption.CurrentValue = chosen.ID
		}
		if wasChain && m.executorOption != nil && len(m.executorOption.Options) > 0 {
			m.orchChainStep = 3
			m.setToast("Updating planner…")
		}
		return m, m.setOptionCmd("orchestrator_planner", prev, chosen.ID, chosen.Title)
	case OverlayExecutorPicker:
		m.orchChainStep = 0
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change executor while a turn is running — press Esc to stop first", true)
		}
		prev := ""
		if m.executorOption != nil {
			prev = m.executorOption.CurrentValue
		}
		if chosen.ID == prev && prev != "" {
			return m, nil
		}
		if m.executorOption != nil {
			m.executorOption.CurrentValue = chosen.ID
		}
		return m, m.setOptionCmd("orchestrator_executor", prev, chosen.ID, chosen.Title)
	case OverlayPermissionsPicker:
		if m.threadID == "" {
			m.permissionMode = chosen.ID
			m.setToast("Start permission: " + chosen.Title)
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
		prevMode := m.mode
		m.mode = chosen.ID
		m.planMode = strings.EqualFold(chosen.ID, "plan")
		m.userSetMode = true
		if m.threadID == "" {
			return m, nil
		}
		return m, m.setModeCmd(prevMode, chosen.ID)
	case OverlayAccountsPicker:
		switch {
		case chosen.ID == "accounts-refresh":
			m.overlay = OverlayAccountsPicker
			return m, m.loadAccountsCmd(true)
		case strings.HasPrefix(chosen.ID, "login-cancel:"):
			loginID := strings.TrimPrefix(chosen.ID, "login-cancel:")
			return m, m.cancelAccountLoginCmd(loginID)
		case strings.HasPrefix(chosen.ID, "switch:"):
			parts := strings.SplitN(strings.TrimPrefix(chosen.ID, "switch:"), "\x00", 3)
			if len(parts) >= 2 {
				integ := ""
				if len(parts) == 3 {
					integ = parts[2]
				}
				return m, m.switchAccountCmd(parts[0], parts[1], integ)
			}
		case strings.HasPrefix(chosen.ID, "login:"):
			parts := strings.SplitN(strings.TrimPrefix(chosen.ID, "login:"), "\x00", 2)
			if len(parts) == 2 {
				return m, m.startAccountLoginCmd(parts[0], parts[1])
			}
		}
	case OverlayStashPicker:
		switch {
		case chosen.ID == "stash-save":
			return m, m.gitStashCmd("save", "", "", true, false)
		case strings.HasPrefix(chosen.ID, "stash-pop:"):
			ref := strings.TrimPrefix(chosen.ID, "stash-pop:")
			return m, m.gitStashCmd("pop", "", ref, false, false)
		case strings.HasPrefix(chosen.ID, "stash-apply:"):
			ref := strings.TrimPrefix(chosen.ID, "stash-apply:")
			return m, m.gitStashCmd("apply", "", ref, false, false)
		case strings.HasPrefix(chosen.ID, "stash-drop:"):
			ref := strings.TrimPrefix(chosen.ID, "stash-drop:")
			m.confirmAction = &PendingConfirmAction{
				Kind:     "stash_drop",
				Title:    "Drop " + ref + "?",
				Subtitle: "Permanently discard " + ref + " (" + chosen.Subtitle + ")",
				Target:   ref,
			}
			m.overlay = OverlayConfirmAction
			return m, nil
		}
	case OverlayOrchOverview:
		switch {
		case chosen.ID == "orch-refresh":
			m.overlay = OverlayOrchOverview
			return m, m.loadOrchOverviewCmd()
		case chosen.ID == "orch-auto":
			return m, m.setOrchAutoCmd()
		case strings.HasPrefix(chosen.ID, "orch-open:"):
			return m, m.openOrchRun(strings.TrimPrefix(chosen.ID, "orch-open:"))
		case strings.HasPrefix(chosen.ID, "orch-approve:"):
			return m, m.orchRunActionCmd("orchestrator/run/approve", strings.TrimPrefix(chosen.ID, "orch-approve:"), "approve")
		case strings.HasPrefix(chosen.ID, "orch-reject:"):
			return m, m.orchRunActionCmd("orchestrator/run/approve", strings.TrimPrefix(chosen.ID, "orch-reject:"), "reject")
		case strings.HasPrefix(chosen.ID, "orch-retry:"):
			return m, m.orchRunActionCmd("orchestrator/run/retry", strings.TrimPrefix(chosen.ID, "orch-retry:"), "")
		case strings.HasPrefix(chosen.ID, "orch-cancel:"):
			return m, m.orchRunActionCmd("orchestrator/run/cancel", strings.TrimPrefix(chosen.ID, "orch-cancel:"), "")
		case strings.HasPrefix(chosen.ID, "orch-cleanup:"):
			runID := strings.TrimPrefix(chosen.ID, "orch-cleanup:")
			m.confirmAction = &PendingConfirmAction{
				Kind:     "orch_cleanup",
				Title:    "Cleanup orchestrator worktree?",
				Subtitle: "Force-remove isolated worktree for " + runID + " (" + chosen.Subtitle + ")",
				Target:   runID,
			}
			m.overlay = OverlayConfirmAction
			return m, nil
		case strings.HasPrefix(chosen.ID, "orch-role-info:"):
			role := strings.TrimPrefix(chosen.ID, "orch-role-info:")
			return m, m.showNotice("Run /orch role "+role+" <codex|claude|opencode|antigravity|auto> [model]", false)
		}
	case OverlayConfirmAction:
		act := m.confirmAction
		m.confirmAction = nil
		if chosen.ID != "confirm-yes" || act == nil {
			m.setToast("Cancelled")
			return m, nil
		}
		switch act.Kind {
		case "takeover":
			m.lastBlockedThreadID = ""
			m.lastBlockedAgent = ""
			m.lastBlockedWorkspace = ""
			ag := m.findAgent(act.Agent)
			m.beginThreadLoading(ag.ID, act.ThreadID, "Taking over session")
			return m, tea.Batch(m.ensureSpinnerCmd(), m.takeoverThreadCmd(ag, act.ThreadID, act.Workspace))
		case "stash_drop":
			return m, m.gitStashCmd("drop", "", act.Target, false, true)
		case "host_update_apply":
			return m, m.applyHostUpdateCmd(act.Target)
		case "account_delete":
			return m, m.deleteAccountCmd(act.Agent, act.Target)
		case "orch_cleanup":
			return m, m.orchRunActionCmd("orchestrator/run/cleanup", act.Target, "")
		case "orch_cancel":
			return m, m.orchRunActionCmd("orchestrator/run/cancel", act.Target, "")
		}
	case OverlayTheme:
		m.themePreviewPrev = nil
		if chosen.ID == "mode:system" {
			m.sharedCfg.ThemeMode = "system"
			m.refreshPalette()
			return m, m.saveSharedAndToast("Theme mode: system (" + m.p().ThemeName + ")")
		}
		if id := strings.TrimPrefix(chosen.ID, "theme:"); id != chosen.ID {
			if spec, ok := theme.ByID(id); ok {
				if spec.Palette.IsDark {
					m.sharedCfg.DarkTheme = spec.ID
					m.sharedCfg.ThemeMode = "dark"
				} else {
					m.sharedCfg.LightTheme = spec.ID
					m.sharedCfg.ThemeMode = "light"
				}
				m.refreshPalette()
				return m, m.saveSharedAndToast("Theme: " + spec.NameEn)
			}
		}
	case OverlayAccent:
		m.themePreviewPrev = nil
		if id := strings.TrimPrefix(chosen.ID, "accent:"); id != chosen.ID {
			if preset, ok := theme.AccentByID(id); ok {
				m.sharedCfg.Accent = preset.ID
				m.refreshPalette()
				return m, m.saveSharedAndToast("Accent: " + preset.NameEn)
			}
		}
	case OverlayKeys:
		m.overlay = OverlayKeys
		m.ovFilter = prevFilter
		m.ovSelected = prevSelected
		if chosen.ID == "keys:reset" {
			m.keyCaptureAction = ""
			m.cfg.Keybindings = clientconfig.DefaultTUIKeybindings()
			return m, m.saveTUIConfigAndToast("All keybindings reset to defaults")
		}
		if actID := strings.TrimPrefix(chosen.ID, "keybind:"); actID != chosen.ID {
			m.keyCaptureAction = actID
			return m, nil
		}
	case OverlaySettings:
		var cmd tea.Cmd
		switch chosen.ID {
		case "toggle_home_recent":
			cmd = m.setHomeRecentConfig(!m.cfg.ShowHomeRecent)
		case "open_theme":
			return m.openThemePicker(), nil
		case "open_accent":
			return m.openAccentPicker(), nil
		case "cycle_theme_mode":
			switch m.sharedCfg.ThemeMode {
			case "dark":
				m.sharedCfg.ThemeMode = "light"
			case "light":
				m.sharedCfg.ThemeMode = "system"
			default:
				m.sharedCfg.ThemeMode = "dark"
			}
			m.refreshPalette()
			cmd = m.saveSharedAndToast("Theme mode: " + m.sharedCfg.ThemeMode + " (" + m.p().ThemeName + ")")
		case "cycle_detail_mode":
			if m.detail == DetailVibe {
				m.setDetailLevel(DetailTech)
				m.settingsStatus = "Default detail: TECH"
			} else {
				m.setDetailLevel(DetailVibe)
				m.settingsStatus = "Default detail: VIBE"
			}
		case "toggle_transparent_prompt":
			m.cfg.TransparentPrompt = !m.cfg.TransparentPrompt
			lbl := "OFF"
			if m.cfg.TransparentPrompt {
				lbl = "ON"
			}
			cmd = m.saveTUIConfigAndToast("Transparent prompt " + lbl)
		case "toggle_sidebar_position":
			if m.isSidebarRight() {
				m.cfg.SidebarPosition = "left"
			} else {
				m.cfg.SidebarPosition = "right"
			}
			cmd = m.saveTUIConfigAndToast("Sidebar position: " + strings.ToUpper(m.cfg.SidebarPosition))
		case "cycle_sidebar_default":
			switch strings.ToLower(strings.TrimSpace(m.cfg.SidebarDefault)) {
			case "auto":
				m.cfg.SidebarDefault = "open"
				m.sidebarOpen = true
			case "open":
				m.cfg.SidebarDefault = "hidden"
				m.sidebarOpen = false
			default:
				m.cfg.SidebarDefault = "auto"
				m.sidebarOpen = m.detail == DetailTech
			}
			cmd = m.saveTUIConfigAndToast("Sidebar default: " + strings.ToUpper(m.cfg.SidebarDefault))
		case "cycle_sidebar_width":
			widths := []int{26, 28, 32, 36, 40}
			cur := firstNonZero(m.cfg.SidebarWidth, 32)
			nextW := widths[0]
			for i, candidate := range widths {
				if cur == candidate {
					nextW = widths[(i+1)%len(widths)]
					break
				}
			}
			m.cfg.SidebarWidth = nextW
			cmd = m.saveTUIConfigAndToast(fmt.Sprintf("Sidebar width: %d cols", nextW))
		case "toggle_header_meta":
			m.cfg.ShowHeaderMeta = !m.cfg.ShowHeaderMeta
			cmd = m.saveTUIConfigAndToast("Header badges updated")
		case "toggle_footer_hints":
			m.cfg.ShowFooterHints = !m.cfg.ShowFooterHints
			cmd = m.saveTUIConfigAndToast("Footer hints updated")
		case "toggle_workspace_path":
			m.cfg.ShowWorkspacePath = !m.cfg.ShowWorkspacePath
			cmd = m.saveTUIConfigAndToast("Footer workspace path updated")
		case "toggle_sidebar_quota":
			m.cfg.ShowQuotaInSidebar = !m.cfg.ShowQuotaInSidebar
			cmd = m.saveTUIConfigAndToast("Sidebar quota updated")
		case "toggle_compact_messages":
			m.cfg.CompactMessages = !m.cfg.CompactMessages
			cmd = m.saveTUIConfigAndToast("Compact spacing updated")
		case "toggle_notif_in_app":
			m.sharedCfg.Notifications.InApp = !m.sharedCfg.Notifications.InApp
			cmd = m.saveSharedAndToast("In-app alerts " + onOffWord(m.sharedCfg.Notifications.InApp))
		case "toggle_notif_os":
			m.sharedCfg.Notifications.OS = !m.sharedCfg.Notifications.OS
			cmd = m.saveSharedAndToast("OS notifications " + onOffWord(m.sharedCfg.Notifications.OS))
		case "toggle_notif_completed":
			m.sharedCfg.Notifications.OnTurnCompleted = !m.sharedCfg.Notifications.OnTurnCompleted
			cmd = m.saveSharedAndToast("Turn-completed alerts " + onOffWord(m.sharedCfg.Notifications.OnTurnCompleted))
		case "toggle_notif_failed":
			m.sharedCfg.Notifications.OnTurnFailed = !m.sharedCfg.Notifications.OnTurnFailed
			cmd = m.saveSharedAndToast("Turn-failed alerts " + onOffWord(m.sharedCfg.Notifications.OnTurnFailed))
		case "toggle_notif_decision":
			m.sharedCfg.Notifications.OnDecisionRequired = !m.sharedCfg.Notifications.OnDecisionRequired
			cmd = m.saveSharedAndToast("Approval & question alerts " + onOffWord(m.sharedCfg.Notifications.OnDecisionRequired))
		case "toggle_notif_sound":
			m.sharedCfg.Notifications.Sound = !m.sharedCfg.Notifications.Sound
			cmd = m.saveSharedAndToast("Notification sound " + onOffWord(m.sharedCfg.Notifications.Sound))
		case "toggle_notif_unfocused":
			m.sharedCfg.Notifications.WhenUnfocusedOnly = !m.sharedCfg.Notifications.WhenUnfocusedOnly
			cmd = m.saveSharedAndToast("OS unfocused-only " + onOffWord(m.sharedCfg.Notifications.WhenUnfocusedOnly))
		case "toggle_notif_osc":
			m.cfg.OSCNotifications = !m.cfg.OSCNotifications
			cmd = m.saveTUIConfigAndToast("Terminal OSC alerts " + onOffWord(m.cfg.OSCNotifications))
		case "send_test_notification":
			m.sendTestNotification()
		case "open_keybindings":
			m.overlay = OverlayKeys
			m.ovFilter = ""
			m.ovSelected = 0
			m.keyCaptureAction = ""
			return m, nil
		case "reset_all_settings":
			cmd = m.resetAllSettingsCmd()
		}
		m.overlay = OverlaySettings
		m.ovFilter = prevFilter
		m.ovSelected = prevSelected
		return m, cmd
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
	case "accounts":
		m.overlay = OverlayAccountsPicker
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadAccountsCmd(false)
	case "orch":
		m.overlay = OverlayOrchOverview
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadOrchOverviewCmd()
	case "stash":
		if m.threadID == "" || m.workspace == "" {
			return m, m.showNotice("Open a workspace session first to view stashes", true)
		}
		m.overlay = OverlayStashPicker
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadStashesCmd()
	case "takeover":
		return m.triggerTakeoverCommand(false)
	case "update":
		return m, m.checkHostUpdateCmd()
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
	case "switch_theme":
		return m.openThemePicker(), nil
	case "switch_accent":
		return m.openAccentPicker(), nil
	case "show_keybindings":
		m.overlay = OverlayKeys
		m.ovFilter = ""
		m.ovSelected = 0
		m.keyCaptureAction = ""
		return m, nil
	case "tui_settings":
		m.overlay = OverlaySettings
		m.ovFilter = ""
		m.ovSelected = 0
		m.settingsStatus = ""
	case "jump_last_alert":
		return m, m.jumpToLastAlert()
	case "copy_last":
		m.copyLastAssistantReply()
	case "stop_turn":
		if m.activeOrchRunID != "" {
			return m, m.requestStopOrchRun()
		}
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
			m.setToast("Model set to " + modelDisplayName(arg, m.models))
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
			m.setToast("Effort set to " + formatEffortLabel(arg))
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
					m.setToast("Start permission: " + arg)
				default:
					return m, m.showNotice("Unknown start permission preset: "+arg, true)
				}
				return m, nil
			}
			return m.openPermissionsOverlay()
		case "accounts":
			return m.handleAccountsSlash(arg)
		case "orch":
			return m.handleOrchSlash(arg)
		case "stash":
			return m.handleStashSlash(arg)
		case "takeover":
			return m.triggerTakeoverCommand(strings.EqualFold(strings.TrimSpace(arg), "confirm"))
		case "update":
			return m.handleUpdateSlash(arg)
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
			prevMode := m.mode
			m.mode = arg
			m.planMode = strings.EqualFold(arg, "plan")
			m.userSetMode = true
			if m.threadID == "" {
				return m, nil
			}
			return m, m.setModeCmd(prevMode, arg)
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
			m.setToast("Cleared queued attachments")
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
		case "theme":
			return m.handleThemeSlash(arg)
		case "accent":
			return m.handleAccentSlash(arg)
		case "keys":
			return m.handleKeysSlash(arg)
		case "settings":
			return m.handleSettingsSlash(arg)
		case "jump":
			return m, m.jumpToLastAlert()
		case "stop":
			if m.activeOrchRunID != "" {
				return m, m.requestStopOrchRun()
			}
			if cmd := m.requestStopTurn(); cmd != nil {
				return m, cmd
			}
			if !m.stoppingTurn {
				m.appendSystemMsg("No active turn to interrupt.", false)
			}
			return m, nil
		case "approve", "revise", "reject", "retry", "cancel", "cleanup", "source", "step":
			return m.handleActiveOrchSlash(cmdName, arg)
		case "copy":
			m.copyLastAssistantReply()
			return m, nil
		case "help":
			kb := m.activeKeybinds()
			helpMsg := fmt.Sprintf(
				"Shortcuts: %s palette · %s agent/mode · %s paste · %s vibe/tech · %s sidebar · %s copy · Esc stop · /theme · /accent · /keys · /settings · /usage",
				keyDisplayLabel(kb.Palette), keyDisplayLabel(kb.SwitchMode), keyDisplayLabel(kb.PasteClipboard),
				keyDisplayLabel(kb.ToggleDetail), keyDisplayLabel(kb.ToggleSidebar), keyDisplayLabel(kb.CopyLast),
			)
			if m.activeOrchRunID != "" {
				helpMsg = fmt.Sprintf(
					"Orchestrator: %s/click step · %s Direct/Re-plan · Esc stop · /approve [note] · /revise <notes> · /reject [reason] · /retry · /cleanup · /source · /step <n>",
					keyDisplayLabel(kb.ToggleExpandStep), keyDisplayLabel(kb.SwitchMode),
				)
				return m, m.showNotice(helpMsg, false)
			}
			if m.threadID == "" {
				m.setToast(helpMsg)
			} else {
				m.appendSystemMsg(helpMsg, false)
			}
			return m, nil
		}
	}

	if m.activeOrchRunID != "" {
		run := m.activeOrchRun()
		if run == nil {
			m.setToast("Loading orchestrator run… wait a moment")
			return m, nil
		}
		if strings.HasPrefix(run.Status, "awaiting_") {
			return m, m.showNotice("Use /approve [note], /revise <notes>, or /reject [reason] for this pending gate", true)
		}
		if !orchRunIsTerminal(run.Status) {
			return m, m.showNotice("Pipeline is still running — press Esc to stop or use /orch", true)
		}
		if len(m.attachments) > 0 {
			return m, m.showNotice("Orchestrator follow-ups accept text messages", true)
		}
		m.comp.Clear()
		m.slashMatches = nil
		m.atFiles = nil
		m.scrollOffset = 0
		return m, tea.Batch(m.ensureSpinnerCmd(), m.orchRunFollowUpCmd(run.ID, text, m.orchReplanMode))
	}

	if m.threadID == "" {
		ag := m.homeLaunchAgent()
		if ag.ID == "" || !ag.Ready {
			m.setErrorToast("No ready agent runtime available on host.")
			return m, nil
		}
		if len(m.attachments) > 0 && !ag.HasCapability("attachments") {
			m.setErrorToast("Selected runtime does not advertise attachments capability.")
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
		m.setToast("Turn is stopping… wait a moment then press Enter")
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

func orchestratorSlashCommands() []SlashItem {
	return []SlashItem{
		{Name: "approve", Description: "Approve the pending Orchestrator gate (/approve [note])", Kind: "builtin", Builtin: true},
		{Name: "revise", Description: "Request plan/gate revision with notes (/revise <notes>)", Kind: "builtin", Builtin: true},
		{Name: "reject", Description: "Reject pending gate and stop run (/reject [reason])", Kind: "builtin", Builtin: true},
		{Name: "retry", Description: "Retry a failed or cancelled Orchestrator run", Kind: "builtin", Builtin: true},
		{Name: "cancel", Description: "Stop the running Orchestrator pipeline", Kind: "builtin", Builtin: true},
		{Name: "cleanup", Description: "Remove isolated Orchestrator worktree after finish", Kind: "builtin", Builtin: true},
		{Name: "source", Description: "Open the originating chat conversation for this run", Kind: "builtin", Builtin: true},
		{Name: "step", Description: "Inspect step N conversation (/step <n>)", Kind: "builtin", Builtin: true},
	}
}

func (m *Model) refreshSlashMatches() {
	q, _, _, ok := m.comp.activeSlashQuery()
	if !ok {
		m.slashMatches = nil
		return
	}
	all := builtinSlashCommands()
	if m.activeOrchRunID != "" {
		all = append(all, orchestratorSlashCommands()...)
	}
	all = append(all, m.slashCmds...)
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
	if m.activeOrchRunID != "" {
		run := m.activeOrchRun()
		if run != nil {
			txt := strings.TrimSpace(run.FinalSummary)
			if txt == "" {
				for i := len(run.Steps) - 1; i >= 0; i-- {
					if run.Steps[i].Role == "user" {
						continue
					}
					if cand := strings.TrimSpace(firstNonEmpty(run.Steps[i].Output, run.Steps[i].Summary)); cand != "" {
						txt = cand
						break
					}
				}
			}
			if txt != "" {
				seq := OSC52Sequence(txt, m.opts.InTmux)
				if seq != "" && m.opts.ClipboardOut != nil {
					_, _ = io.WriteString(m.opts.ClipboardOut, seq)
					m.setToast("Copied orchestrator output via OSC 52")
				}
				return
			}
		}
		m.setToast("No orchestrator output yet to copy")
		return
	}
	m.flushStreamPacer()
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].Role == "assistant" && strings.TrimSpace(m.messages[i].Text) != "" {
			seq := OSC52Sequence(m.messages[i].Text, m.opts.InTmux)
			if seq != "" && m.opts.ClipboardOut != nil {
				_, _ = io.WriteString(m.opts.ClipboardOut, seq)
				m.setToast("Copied last assistant reply via OSC 52")
			}
			return
		}
	}
	m.setToast("No assistant reply yet to copy")
}

func (m *Model) turnBlocksOptionChange() bool {
	return (m.threadID == "" && m.pendingTurn) || (m.threadID != "" && (m.activeTurn != "" || m.pendingTurn || m.loadingThread != ""))
}

func (m *Model) requestStopOrchRun() tea.Cmd {
	run := m.activeOrchRun()
	if run == nil || !orchRunIsActive(run.Status) {
		if m.noticeText != "" {
			m.clearNotice()
			return nil
		}
		return m.showNotice("No active pipeline run to stop", false)
	}
	m.confirmAction = &PendingConfirmAction{
		Kind:     "orch_cancel",
		Title:    "Stop Orchestrator Run",
		Subtitle: "Cancel active pipeline run: " + firstNonEmpty(run.Title, run.Goal, run.ID),
		Target:   run.ID,
	}
	m.overlay = OverlayConfirmAction
	m.ovFilter = ""
	m.ovSelected = 0
	return nil
}

func (m *Model) handleActiveOrchSlash(cmdName, arg string) (tea.Model, tea.Cmd) {
	if m.activeOrchRunID == "" {
		return m, m.showNotice("Open an Orchestrator run first (via /sessions or /orch)", true)
	}
	run := m.activeOrchRun()
	if run == nil {
		return m, m.showNotice("Orchestrator run is still loading…", true)
	}
	switch cmdName {
	case "approve":
		if !strings.HasPrefix(run.Status, "awaiting_") {
			return m, m.showNotice("This run does not have a pending approval gate", true)
		}
		return m, m.orchRunActionWithFeedbackCmd("orchestrator/run/approve", run.ID, "approve", arg)
	case "revise":
		if !strings.HasPrefix(run.Status, "awaiting_") {
			return m, m.showNotice("This run does not have a pending approval gate", true)
		}
		if run.PendingGate != nil && run.PendingGate.Gate == "budget_approval" {
			return m, m.showNotice("Budget approval gate only supports /approve or /reject", true)
		}
		if strings.TrimSpace(arg) == "" {
			return m, m.showNotice("Usage: /revise <notes>", true)
		}
		return m, m.orchRunActionWithFeedbackCmd("orchestrator/run/approve", run.ID, "revise", arg)
	case "reject":
		if !strings.HasPrefix(run.Status, "awaiting_") {
			return m, m.showNotice("This run does not have a pending approval gate", true)
		}
		return m, m.orchRunActionWithFeedbackCmd("orchestrator/run/approve", run.ID, "reject", arg)
	case "retry":
		if run.Status != "failed" && run.Status != "cancelled" {
			return m, m.showNotice("Retry is only available for failed or cancelled runs", true)
		}
		return m, m.orchRunActionCmd("orchestrator/run/retry", run.ID, "")
	case "cancel":
		return m, m.requestStopOrchRun()
	case "cleanup":
		if !orchRunIsTerminal(run.Status) {
			return m, m.showNotice("Stop or wait for the run to finish before removing its worktree", true)
		}
		if strings.TrimSpace(run.WorktreePath) == "" {
			return m, m.showNotice("This run does not have an isolated worktree to clean up", true)
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:     "orch_cleanup",
			Title:    "Cleanup orchestrator worktree?",
			Subtitle: "Force-remove isolated worktree " + firstNonEmpty(run.WorktreeBranch, run.WorktreePath),
			Target:   run.ID,
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	case "source":
		if strings.TrimSpace(run.SourceThreadID) == "" {
			return m, m.showNotice("No originating chat conversation linked to this run", true)
		}
		agID := run.SourceAgent
		ws := firstNonEmpty(run.Workspace, m.workspace)
		title := "Source chat"
		for _, s := range m.sessions {
			if s.ID == run.SourceThreadID {
				agID = firstNonEmpty(s.Agent, agID)
				ws = firstNonEmpty(s.Workspace, ws)
				title = firstNonEmpty(s.Title, title)
				break
			}
		}
		ag := m.findAgent(firstNonEmpty(agID, m.agentID))
		m.beginThreadLoading(ag.ID, run.SourceThreadID, title)
		return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, run.SourceThreadID, ws, false))
	case "step":
		n, err := strconv.Atoi(strings.TrimSpace(arg))
		if err != nil || n < 1 {
			return m, m.showNotice("Usage: /step <n> (1-based step index)", true)
		}
		idx := 0
		for _, s := range run.Steps {
			if s.Role == "user" {
				continue
			}
			idx++
			if idx == n {
				if strings.TrimSpace(s.ThreadID) == "" {
					return m, m.showNotice(fmt.Sprintf("Step %d (%s) has no backing conversation", n, s.Role), true)
				}
				ws := firstNonEmpty(run.WorktreePath, run.Workspace, m.workspace)
				ag := m.findAgent(s.Agent)
				m.beginThreadLoading(ag.ID, s.ThreadID, orchRoleTitle(s.Role))
				return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, s.ThreadID, ws, false))
			}
		}
		return m, m.showNotice(fmt.Sprintf("Step %d not found in timeline", n), true)
	}
	return m, nil
}

func (m *Model) requestStopTurn() tea.Cmd {
	if m.activeTurn == "" || m.hub == nil || m.threadID == "" {
		return nil
	}
	if m.stoppingTurn {
		m.setToast("Already stopping turn…")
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

func (m *Model) triggerTakeoverCommand(confirmed bool) (tea.Model, tea.Cmd) {
	targetID := m.threadID
	targetAgent := m.agentID
	targetWS := m.workspace
	if m.lastBlockedThreadID != "" {
		targetID = m.lastBlockedThreadID
		targetAgent = firstNonEmpty(m.lastBlockedAgent, m.agentID)
		targetWS = firstNonEmpty(m.lastBlockedWorkspace, m.workspace)
	}
	if targetID == "" {
		return m, m.showNotice("Open or select a session first before running /takeover", true)
	}
	if !m.agentSupportsTakeover(targetAgent) {
		ag := m.findAgent(targetAgent)
		return m, m.showNotice("Session takeover is unavailable for "+firstNonEmpty(ag.Label, ag.ID, "this runtime"), true)
	}
	ag := m.findAgent(targetAgent)
	if confirmed {
		m.lastBlockedThreadID = ""
		m.lastBlockedAgent = ""
		m.lastBlockedWorkspace = ""
		m.beginThreadLoading(ag.ID, targetID, "Taking over session")
		return m, tea.Batch(m.ensureSpinnerCmd(), m.takeoverThreadCmd(ag, targetID, targetWS))
	}
	m.confirmAction = &PendingConfirmAction{
		Kind:      "takeover",
		Title:     "Take over session ownership?",
		Subtitle:  "Transfer active writer lock for " + targetID + " to this TUI client",
		Agent:     ag.ID,
		ThreadID:  targetID,
		Workspace: targetWS,
	}
	m.overlay = OverlayConfirmAction
	m.ovFilter = ""
	m.ovSelected = 0
	return m, nil
}

func (m *Model) handleAccountsSlash(arg string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(arg)
	if len(fields) == 0 || fields[0] == "list" {
		m.overlay = OverlayAccountsPicker
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadAccountsCmd(len(fields) > 0)
	}
	switch strings.ToLower(fields[0]) {
	case "refresh":
		m.overlay = OverlayAccountsPicker
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadAccountsCmd(true)
	case "switch":
		if len(fields) < 3 {
			return m, m.showNotice("Usage: /accounts switch <agent> <account_id>", true)
		}
		return m, m.switchAccountCmd(fields[1], fields[2], "")
	case "create":
		if len(fields) < 3 {
			return m, m.showNotice("Usage: /accounts create <codex|claude> <label>", true)
		}
		label := strings.Join(fields[2:], " ")
		return m, m.createAccountCmd(fields[1], label)
	case "delete":
		if len(fields) < 3 {
			return m, m.showNotice("Usage: /accounts delete <agent> <account_id> [confirm]", true)
		}
		if len(fields) >= 4 && strings.EqualFold(fields[3], "confirm") {
			return m, m.deleteAccountCmd(fields[1], fields[2])
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:     "account_delete",
			Title:    "Delete host account profile?",
			Subtitle: fmt.Sprintf("Permanently remove %s profile %q", fields[1], fields[2]),
			Agent:    fields[1],
			Target:   fields[2],
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	case "login":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /accounts login <agent> [account_id]", true)
		}
		accID := "default"
		if len(fields) >= 3 {
			accID = fields[2]
		}
		return m, m.startAccountLoginCmd(fields[1], accID)
	case "cancel":
		loginID := ""
		if len(fields) >= 2 {
			loginID = fields[1]
		} else if m.activeLogin != nil {
			loginID = m.activeLogin.LoginID
		}
		if loginID == "" {
			return m, m.showNotice("No active login_id to cancel", true)
		}
		return m, m.cancelAccountLoginCmd(loginID)
	default:
		return m, m.showNotice("Usage: /accounts [refresh|switch|create|delete|login|cancel]", true)
	}
}

func (m *Model) handleOrchSlash(arg string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(arg)
	if len(fields) == 0 || fields[0] == "status" || fields[0] == "list" {
		m.overlay = OverlayOrchOverview
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadOrchOverviewCmd()
	}
	sub := strings.ToLower(fields[0])
	rest := strings.TrimSpace(strings.TrimPrefix(arg, fields[0]))
	switch sub {
	case "open":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /orch open <run_id>", true)
		}
		return m, m.openOrchRun(fields[1])
	case "auto":
		return m, m.setOrchAutoCmd()
	case "start":
		if rest == "" {
			return m, m.showNotice("Usage: /orch start <goal>", true)
		}
		return m, m.startOrchRunCmd(rest)
	case "role":
		if len(fields) < 3 {
			return m, m.showNotice("Usage: /orch role <planner|implementer|reviewer|deployer> <agent|auto> [model]", true)
		}
		model := ""
		if len(fields) >= 4 {
			model = fields[3]
		}
		return m, m.setOrchRoleCmd(fields[1], fields[2], model)
	case "approve":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /orch approve <run_id> [note]", true)
		}
		feedback := strings.TrimSpace(strings.TrimPrefix(rest, fields[1]))
		return m, m.orchRunActionWithFeedbackCmd("orchestrator/run/approve", fields[1], "approve", feedback)
	case "revise":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /orch revise <run_id> [notes]", true)
		}
		feedback := strings.TrimSpace(strings.TrimPrefix(rest, fields[1]))
		return m, m.orchRunActionWithFeedbackCmd("orchestrator/run/approve", fields[1], "revise", feedback)
	case "reject":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /orch reject <run_id> [reason]", true)
		}
		feedback := strings.TrimSpace(strings.TrimPrefix(rest, fields[1]))
		return m, m.orchRunActionWithFeedbackCmd("orchestrator/run/approve", fields[1], "reject", feedback)
	case "retry":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /orch retry <run_id>", true)
		}
		return m, m.orchRunActionCmd("orchestrator/run/retry", fields[1], "")
	case "cancel":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /orch cancel <run_id>", true)
		}
		return m, m.orchRunActionCmd("orchestrator/run/cancel", fields[1], "")
	case "followup", "replan":
		if len(fields) < 3 {
			return m, m.showNotice("Usage: /orch followup <run_id> [--replan] <message>", true)
		}
		runID := fields[1]
		replan := sub == "replan"
		msgIdx := 2
		if fields[2] == "--replan" {
			replan = true
			msgIdx = 3
		}
		if msgIdx >= len(fields) {
			return m, m.showNotice("Usage: /orch followup <run_id> [--replan] <message>", true)
		}
		return m, m.orchRunFollowUpCmd(runID, strings.Join(fields[msgIdx:], " "), replan)
	case "cleanup":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /orch cleanup <run_id> [confirm]", true)
		}
		if len(fields) >= 3 && strings.EqualFold(fields[2], "confirm") {
			return m, m.orchRunActionCmd("orchestrator/run/cleanup", fields[1], "")
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:     "orch_cleanup",
			Title:    "Cleanup orchestrator worktree?",
			Subtitle: "Force-remove isolated worktree for " + fields[1],
			Target:   fields[1],
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	default:
		return m, m.showNotice("Usage: /orch [open|start|role|approve|revise|reject|retry|followup|replan|cancel|cleanup|auto]", true)
	}
}

func (m *Model) handleStashSlash(arg string) (tea.Model, tea.Cmd) {
	if m.threadID == "" || m.workspace == "" {
		return m, m.showNotice("Open a workspace session first to manage stashes", true)
	}
	fields := strings.Fields(arg)
	if len(fields) == 0 || fields[0] == "list" {
		m.overlay = OverlayStashPicker
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadStashesCmd()
	}
	sub := strings.ToLower(fields[0])
	rest := strings.TrimSpace(strings.TrimPrefix(arg, fields[0]))
	switch sub {
	case "save", "push":
		return m, m.gitStashCmd("save", rest, "", true, false)
	case "pop":
		ref := firstNonEmpty(rest, "stash@{0}")
		return m, m.gitStashCmd("pop", "", ref, false, false)
	case "apply":
		ref := firstNonEmpty(rest, "stash@{0}")
		return m, m.gitStashCmd("apply", "", ref, false, false)
	case "drop":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /stash drop <stash@{n}> [confirm]", true)
		}
		ref := fields[1]
		if len(fields) >= 3 && strings.EqualFold(fields[2], "confirm") {
			return m, m.gitStashCmd("drop", "", ref, false, true)
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:     "stash_drop",
			Title:    "Drop " + ref + "?",
			Subtitle: "Permanently discard saved stash " + ref,
			Target:   ref,
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	default:
		return m, m.showNotice("Usage: /stash [list|save [msg]|pop [ref]|apply [ref]|drop <ref>]", true)
	}
}

func (m *Model) handleUpdateSlash(arg string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(arg)
	if len(fields) == 0 || strings.EqualFold(fields[0], "check") {
		return m, m.checkHostUpdateCmd()
	}
	if strings.EqualFold(fields[0], "apply") {
		ver := ""
		if m.hostUpdate != nil {
			ver = m.hostUpdate.LatestVersion
		}
		if len(fields) >= 2 && strings.EqualFold(fields[1], "confirm") {
			return m, m.applyHostUpdateCmd(ver)
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:     "host_update_apply",
			Title:    "Apply host update?",
			Subtitle: "Download signed release binary and queue graceful supervisor reload",
			Target:   ver,
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	}
	return m, m.showNotice("Usage: /update [check|apply]", true)
}

func (m *Model) setHomeRecentConfig(enabled bool) tea.Cmd {
	m.cfg.ShowHomeRecent = enabled
	stateLabel := "OFF"
	if enabled {
		stateLabel = "ON"
	}
	if err := saveTUIConfig(m.opts.ConfigPath, m.cfg); err != nil {
		msg := "Saved in memory only (config write failed: " + err.Error() + ")"
		m.settingsStatus = msg
		m.setToast(msg)
		return m.showNotice(msg, true)
	}
	if strings.TrimSpace(m.opts.ConfigPath) != "" {
		msg := "Home Recent " + stateLabel + " · saved to " + shortenHome(m.opts.ConfigPath)
		m.settingsStatus = msg
		m.setToast(msg)
	} else {
		msg := "Home Recent " + stateLabel
		m.settingsStatus = msg
		m.setToast(msg)
	}
	return nil
}

func (m *Model) handleSettingsSlash(arg string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(strings.TrimSpace(arg))
	if len(fields) == 0 {
		m.overlay = OverlaySettings
		m.ovFilter = ""
		m.ovSelected = 0
		m.settingsStatus = ""
		return m, nil
	}
	parseBoolArg := func(raw string, cur bool) (bool, bool) {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "", "toggle":
			return !cur, true
		case "on", "true", "1", "yes":
			return true, true
		case "off", "false", "0", "no":
			return false, true
		default:
			return cur, false
		}
	}
	subCmd := strings.ToLower(fields[0])
	valArg := ""
	if len(fields) > 1 {
		valArg = fields[1]
	}
	switch subCmd {
	case "recent":
		if next, ok := parseBoolArg(valArg, m.cfg.ShowHomeRecent); ok {
			return m, m.setHomeRecentConfig(next)
		}
		return m, m.showNotice("Usage: /settings [recent on|off|toggle]", true)
	case "transparent":
		if next, ok := parseBoolArg(valArg, m.cfg.TransparentPrompt); ok {
			m.cfg.TransparentPrompt = next
			label := "OFF"
			if next {
				label = "ON"
			}
			return m, m.saveTUIConfigAndToast("Transparent prompt " + label)
		}
		return m, m.showNotice("Usage: /settings transparent [on|off|toggle]", true)
	case "compact":
		if next, ok := parseBoolArg(valArg, m.cfg.CompactMessages); ok {
			m.cfg.CompactMessages = next
			label := "OFF"
			if next {
				label = "ON"
			}
			return m, m.saveTUIConfigAndToast("Compact messages " + label)
		}
		return m, m.showNotice("Usage: /settings compact [on|off|toggle]", true)
	case "header":
		if next, ok := parseBoolArg(valArg, m.cfg.ShowHeaderMeta); ok {
			m.cfg.ShowHeaderMeta = next
			return m, m.saveTUIConfigAndToast("Header badges updated")
		}
	case "footer":
		if next, ok := parseBoolArg(valArg, m.cfg.ShowFooterHints); ok {
			m.cfg.ShowFooterHints = next
			return m, m.saveTUIConfigAndToast("Footer hints updated")
		}
	case "path":
		if next, ok := parseBoolArg(valArg, m.cfg.ShowWorkspacePath); ok {
			m.cfg.ShowWorkspacePath = next
			return m, m.saveTUIConfigAndToast("Footer workspace path updated")
		}
	case "quota":
		if next, ok := parseBoolArg(valArg, m.cfg.ShowQuotaInSidebar); ok {
			m.cfg.ShowQuotaInSidebar = next
			return m, m.saveTUIConfigAndToast("Sidebar quota updated")
		}
	case "sidebar":
		low := strings.ToLower(strings.TrimSpace(valArg))
		switch low {
		case "left", "right":
			m.cfg.SidebarPosition = low
			return m, m.saveTUIConfigAndToast("Sidebar position: " + strings.ToUpper(low))
		case "auto", "open", "hidden":
			m.cfg.SidebarDefault = low
			if low == "open" {
				m.sidebarOpen = true
			} else if low == "hidden" {
				m.sidebarOpen = false
			}
			return m, m.saveTUIConfigAndToast("Sidebar default: " + strings.ToUpper(low))
		default:
			if wVal, err := strconv.Atoi(low); err == nil && wVal >= 26 && wVal <= 44 {
				m.cfg.SidebarWidth = wVal
				return m, m.saveTUIConfigAndToast(fmt.Sprintf("Sidebar width: %d cols", wVal))
			}
			return m, m.showNotice("Usage: /settings sidebar left|right|auto|open|hidden|<26-44>", true)
		}
	case "reset":
		return m, m.resetAllSettingsCmd()
	}
	return m, m.showNotice("Usage: /settings [recent|transparent|compact|sidebar|header|footer|path|quota|reset]", true)
}

func firstNonZero(v, fallback int) int {
	if v == 0 {
		return fallback
	}
	return v
}

func onOffWord(v bool) string {
	if v {
		return "ON"
	}
	return "OFF"
}

func (m *Model) openThemePicker() tea.Model {
	snap := m.sharedCfg
	m.themePreviewPrev = &snap
	m.overlay = OverlayTheme
	m.ovFilter = ""
	m.ovSelected = 0
	opts := m.activeOverlayOptions()
	curID := m.sharedCfg.DarkTheme
	if m.sharedCfg.ThemeMode == "light" {
		curID = m.sharedCfg.LightTheme
	}
	if m.sharedCfg.ThemeMode == "system" {
		m.ovSelected = 0
		return m
	}
	for i, o := range opts {
		if o.ID == "theme:"+curID {
			m.ovSelected = i
			break
		}
	}
	return m
}

func (m *Model) openAccentPicker() tea.Model {
	snap := m.sharedCfg
	m.themePreviewPrev = &snap
	m.overlay = OverlayAccent
	m.ovFilter = ""
	m.ovSelected = 0
	opts := m.activeOverlayOptions()
	for i, o := range opts {
		if o.ID == "accent:"+firstNonEmpty(m.sharedCfg.Accent, "theme") {
			m.ovSelected = i
			break
		}
	}
	return m
}

func (m *Model) previewSelectedThemeOrAccent() {
	if m.overlay != OverlayTheme && m.overlay != OverlayAccent {
		return
	}
	opts := m.activeOverlayOptions()
	if len(opts) == 0 || m.ovSelected < 0 || m.ovSelected >= len(opts) {
		return
	}
	chosen := opts[m.ovSelected]
	switch m.overlay {
	case OverlayTheme:
		if chosen.ID == "mode:system" {
			m.sharedCfg.ThemeMode = "system"
			m.refreshPalette()
			return
		}
		if id := strings.TrimPrefix(chosen.ID, "theme:"); id != chosen.ID {
			if spec, ok := theme.ByID(id); ok {
				if spec.Palette.IsDark {
					m.sharedCfg.DarkTheme = spec.ID
					m.sharedCfg.ThemeMode = "dark"
				} else {
					m.sharedCfg.LightTheme = spec.ID
					m.sharedCfg.ThemeMode = "light"
				}
				m.refreshPalette()
			}
		}
	case OverlayAccent:
		if id := strings.TrimPrefix(chosen.ID, "accent:"); id != chosen.ID {
			if _, ok := theme.AccentByID(id); ok {
				m.sharedCfg.Accent = id
				m.refreshPalette()
			}
		}
	}
}

func (m *Model) revertThemePreview() {
	if m.themePreviewPrev == nil {
		return
	}
	m.sharedCfg = *m.themePreviewPrev
	m.themePreviewPrev = nil
	m.refreshPalette()
}

func (m *Model) saveSharedAndToast(summary string) tea.Cmd {
	if m.cfgStore != nil && m.cfgStore.Dir() != "" {
		saved, err := m.cfgStore.SaveShared(m.sharedCfg)
		m.sharedCfg = saved
		if err != nil {
			msg := "Saved in memory only (config write failed: " + err.Error() + ")"
			m.settingsStatus = msg
			m.setToast(msg)
			return m.showNotice(msg, true)
		}
		m.settingsStatus = summary + " · saved"
		m.setToast(summary)
		return nil
	}
	m.settingsStatus = summary
	m.setToast(summary)
	return nil
}

func (m *Model) saveTUIConfigAndToast(summary string) tea.Cmd {
	m.cfg = m.cfg.Normalize()
	if err := saveTUIConfig(m.opts.ConfigPath, m.cfg); err != nil {
		msg := "Saved in memory only (config write failed: " + err.Error() + ")"
		m.settingsStatus = msg
		m.setToast(msg)
		return m.showNotice(msg, true)
	}
	if strings.TrimSpace(m.opts.ConfigPath) != "" {
		m.settingsStatus = summary + " · saved to " + shortenHome(m.opts.ConfigPath)
	} else {
		m.settingsStatus = summary
	}
	m.setToast(summary)
	return nil
}

func (m *Model) resetAllSettingsCmd() tea.Cmd {
	defShared := clientconfig.DefaultSharedConfig()
	defTUI := clientconfig.DefaultTUIConfig()
	m.sharedCfg = defShared
	m.cfg = defTUI
	m.detail = DetailVibe
	m.sidebarOpen = false
	m.refreshPalette()
	if m.cfgStore != nil && m.cfgStore.Dir() != "" {
		if saved, err := m.cfgStore.SaveShared(defShared); err == nil {
			m.sharedCfg = saved
		} else {
			return m.showNotice("Shared config reset failed: "+err.Error(), true)
		}
	}
	if err := saveTUIConfig(m.opts.ConfigPath, m.cfg); err != nil {
		return m.showNotice("TUI config reset failed: "+err.Error(), true)
	}
	m.settingsStatus = "Defaults restored"
	m.setToast("Restored default TUI & shared preferences")
	return nil
}

func (m *Model) handleKeyCaptureInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	actID := m.keyCaptureAction
	action, okAct := keyActionByID(actID)
	if !okAct {
		m.keyCaptureAction = ""
		return m, nil
	}
	if msg.Type == tea.KeyEsc {
		m.keyCaptureAction = ""
		m.setToast("Keybind edit cancelled")
		return m, nil
	}
	if msg.Type == tea.KeyBackspace {
		kb := m.activeKeybinds()
		m.keyCaptureAction = ""
		if conflict := findKeyConflict(kb, actID, action.Default); conflict != "" {
			return m, m.showNotice("Default key "+action.Default+" already assigned to "+conflict, true)
		}
		action.Set(&kb, action.Default)
		m.cfg.Keybindings = kb
		return m, m.saveTUIConfigAndToast(action.Title + " reset to " + action.Default)
	}
	spec, ok := keyMsgToBindSpec(msg)
	if !ok {
		m.keyCaptureAction = ""
		return m, m.showNotice("Invalid key combo — use ctrl+<key>, alt+<letter>, shift+tab, or f1..f12", true)
	}
	kb := m.activeKeybinds()
	if conflict := findKeyConflict(kb, actID, spec); conflict != "" {
		m.keyCaptureAction = ""
		return m, m.showNotice("Key "+spec+" already assigned to "+conflict, true)
	}
	action.Set(&kb, spec)
	m.cfg.Keybindings = kb
	m.keyCaptureAction = ""
	return m, m.saveTUIConfigAndToast(formatBindingUpdate(action, spec))
}

func (m *Model) handleThemeSlash(arg string) (tea.Model, tea.Cmd) {
	clean := strings.ToLower(strings.TrimSpace(arg))
	if clean == "" {
		return m.openThemePicker(), nil
	}
	switch clean {
	case "system", "dark", "light":
		m.sharedCfg.ThemeMode = clean
		m.refreshPalette()
		return m, m.saveSharedAndToast("Theme mode: " + clean + " (" + m.p().ThemeName + ")")
	}
	spec, ok := theme.ByID(clean)
	if !ok {
		return m, m.showNotice("Unknown theme "+arg+" — run /theme to browse all 19", true)
	}
	if spec.Palette.IsDark {
		m.sharedCfg.DarkTheme = spec.ID
		m.sharedCfg.ThemeMode = "dark"
	} else {
		m.sharedCfg.LightTheme = spec.ID
		m.sharedCfg.ThemeMode = "light"
	}
	m.refreshPalette()
	return m, m.saveSharedAndToast("Theme: " + spec.NameEn)
}

func (m *Model) handleAccentSlash(arg string) (tea.Model, tea.Cmd) {
	clean := strings.ToLower(strings.TrimSpace(arg))
	if clean == "" {
		return m.openAccentPicker(), nil
	}
	preset, ok := theme.AccentByID(clean)
	if !ok {
		return m, m.showNotice("Unknown accent "+arg+" — run /accent to choose", true)
	}
	m.sharedCfg.Accent = preset.ID
	m.refreshPalette()
	return m, m.saveSharedAndToast("Accent: " + preset.NameEn)
}

func (m *Model) handleKeysSlash(arg string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(strings.TrimSpace(arg))
	if len(fields) == 0 {
		m.overlay = OverlayKeys
		m.ovFilter = ""
		m.ovSelected = 0
		m.keyCaptureAction = ""
		return m, nil
	}
	if strings.EqualFold(fields[0], "reset") {
		m.cfg.Keybindings = clientconfig.DefaultTUIKeybindings()
		return m, m.saveTUIConfigAndToast("All keybindings reset to defaults")
	}
	if len(fields) != 2 {
		return m, m.showNotice("Usage: /keys [reset | <action> <combo>]", true)
	}
	action, okAct := keyActionByID(fields[0])
	if !okAct {
		return m, m.showNotice("Unknown action "+fields[0]+" — open /keys to list actions", true)
	}
	spec, okSpec := clientconfig.NormalizeTUIKeySpec(fields[1])
	if !okSpec {
		return m, m.showNotice("Invalid TUI key combo "+fields[1]+" — use ctrl+<key> (not c/i/m), alt+<letter>, shift+tab, or f1..f12", true)
	}
	kb := m.activeKeybinds()
	if conflict := findKeyConflict(kb, action.ID, spec); conflict != "" {
		return m, m.showNotice("Key "+spec+" already assigned to "+conflict, true)
	}
	action.Set(&kb, spec)
	m.cfg.Keybindings = kb
	return m, m.saveTUIConfigAndToast(formatBindingUpdate(action, spec))
}
