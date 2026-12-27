package tui

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		m.flushLastSessionOnExit()
		m.quitting = true
		m.closeHub()
		return m, tea.Quit
	}
	if msg.Type == tea.KeyCtrlL && !(m.overlay == OverlayKeys && m.keyCaptureAction != "") && !m.isKeyBoundElsewhere("ctrl+l", "") {
		m.focusResyncPending = true
		return m, tea.Batch(tea.ClearScreen, tea.WindowSize())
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
				cmd := m.resetToHomeDiscardSession()
				m.setToast("Cancelled opening session")
				return m, cmd
			}
			m.openGen++
			m.forking = false
			m.pendingJumpThreadID = ""
			m.pendingJumpMsgID = ""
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
		if m.jumpedActive {
			m.exitPromptJump()
			m.setToast("Returned to live transcript")
			return m, nil
		}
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
	if m.searchActive {
		return m.handleSearchKey(msg)
	}
	if isCtrlShiftF(msg) {
		m.openGlobalSearch("")
		return m, nil
	}
	if msg.Type == tea.KeyCtrlF && !m.isKeyBoundElsewhere("ctrl+f", "") {
		m.openSearch("")
		return m, nil
	}
	if msg.Type == tea.KeyCtrlG && !m.isKeyBoundElsewhere("ctrl+g", "") {
		return m, m.openPromptJumpOverlay()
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
		if m.pendingResume && m.threadID == "" && m.activeOrchRunID == "" {
			m.pendingResume = false
		}
		if !m.isBusy() && m.jumpedActive {
			m.clearNotice()
			m.exitPromptJump()
			m.setToast("Returned to live transcript")
			return m, nil
		}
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
	case tea.KeyUp, tea.KeyShiftUp:
		if m.threadID != "" || m.activeOrchRunID != "" {
			m.scrollOffset += 3
			if cmd := m.maybeLoadOlderHistory(); cmd != nil {
				return m, cmd
			}
		}
		return m, nil
	case tea.KeyDown, tea.KeyShiftDown:
		if m.threadID != "" || m.activeOrchRunID != "" {
			m.scrollOffset = max(0, m.scrollOffset-3)
		}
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
			localWS := m.workspace
			if m.isRemoteHost() {
				localWS = m.localWorkspace
			}
			if items, ok := parsePastedImagePaths(string(msg.Runes), localWS); ok {
				if m.isRemoteHost() {
					m.setToast("Uploading attachment to " + m.activeHostName + "…")
					return m, m.uploadRemoteAttachmentsCmd(m.hostGen, items)
				}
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

	if m.overlay == OverlayGlobalSearch {
		return m.handleGlobalSearchKey(msg)
	}
	if m.overlay == OverlayInsights {
		return m.handleInsightsKey(msg)
	}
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
				return m, batchNonNil(m.ensureSpinnerCmd(), m.refreshUsageCmd(true))
			}
		}
		return m, nil
	}
	if m.overlay == OverlayKeys && m.keyCaptureAction != "" {
		return m.handleKeyCaptureInput(msg)
	}
	if m.overlay == OverlayCheckpointPreview {
		return m.handleCheckpointPreviewKey(msg)
	}
	if m.overlay == OverlayFileViewer {
		return m.handleFileViewerKey(msg)
	}
	if m.overlay == OverlayRenameSession {
		return m.handleRenameSessionKey(msg)
	}
	if m.overlay == OverlayHostForm {
		return m.handleHostFormKey(msg)
	}
	if m.overlay == OverlaySnippetForm {
		return m.handleSnippetFormKey(msg)
	}
	if msg.Type == tea.KeyEsc || isPaletteToggle {
		wasSettings := m.overlay == OverlaySettings
		if m.overlay == OverlayCloud && (m.cloudPendingCode != "" || m.cloudPendingKind != "") {
			m.cancelPendingCloud()
			m.setToast("Cancelled Modex Cloud authorization")
		}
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
	if m.overlay == OverlayBookmarks {
		if msg.Type == tea.KeyCtrlX || msg.Type == tea.KeyDelete ||
			(m.ovFilter == "" && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 &&
				(msg.Runes[0] == 'd' || msg.Runes[0] == 'D' || msg.Runes[0] == 'x' || msg.Runes[0] == 'X')) {
			if len(items) > 0 && m.ovSelected >= 0 && m.ovSelected < len(items) {
				m.deleteSelectedBookmark(items[m.ovSelected])
			}
			return m, nil
		}
	}
	if m.overlay == OverlaySubagents {
		switch msg.Type {
		case tea.KeyTab:
			m.cycleSubagentFilter(1)
			return m, nil
		case tea.KeyShiftTab:
			m.cycleSubagentFilter(-1)
			return m, nil
		case tea.KeyRight:
			if m.ovFilter == "" {
				m.cycleSubagentFilter(1)
				return m, nil
			}
		case tea.KeyLeft:
			if m.ovFilter == "" {
				m.cycleSubagentFilter(-1)
				return m, nil
			}
		case tea.KeyCtrlA:
			m.ovFilter = ""
			m.subagentShowAll = !m.subagentShowAll
			nextItems := m.activeOverlayOptions()
			if m.ovSelected >= len(nextItems) {
				m.ovSelected = max(0, len(nextItems)-1)
			}
			return m, nil
		}
	}
	if m.overlay == OverlayFilePicker && (msg.Type == tea.KeyCtrlE || msg.Type == tea.KeyTab || msg.Type == tea.KeyCtrlA) {
		if len(items) == 0 || m.ovSelected < 0 || m.ovSelected >= len(items) {
			return m, nil
		}
		chosen := items[m.ovSelected]
		var rel, ws string
		switch {
		case strings.HasPrefix(chosen.ID, "filelink:"):
			idx, err := strconv.Atoi(strings.TrimPrefix(chosen.ID, "filelink:"))
			links := m.recentReplyFileLinks()
			if err != nil || idx < 0 || idx >= len(links) {
				return m, nil
			}
			rel = links[idx].Path
			ws = m.resolveFileLinkWorkspace(links[idx])
		case strings.HasPrefix(chosen.ID, "file:"):
			rel = strings.TrimPrefix(chosen.ID, "file:")
			ws = m.activeFileWorkspace()
		default:
			return m, nil
		}
		if msg.Type == tea.KeyCtrlE {
			return m, m.openFileInEditorCmd(ws, rel, false)
		}
		m.insertComposerMention(rel)
		m.overlay = OverlayNone
		m.setToast("Inserted @" + rel)
		return m, nil
	}
	if (m.overlay == OverlayModelPicker || m.overlay == OverlayEffortPicker || m.overlay == OverlayAgentPicker) &&
		(msg.Type == tea.KeyCtrlS || msg.Type == tea.KeyCtrlX) {
		switch m.overlay {
		case OverlayModelPicker:
			if msg.Type == tea.KeyCtrlX {
				return m, m.clearDefaultModelForAgent(m.agentID)
			}
			if len(items) == 0 || m.ovSelected < 0 || m.ovSelected >= len(items) {
				return m, nil
			}
			chosen := items[m.ovSelected]
			eff := ""
			if chosen.ID == m.modelID {
				eff = m.effort
			} else {
				eff = m.preferredEffortFor(m.agentID, chosen.ID, m.models, m.thoughtOptions)
			}
			return m, m.setDefaultModelForAgent(m.agentID, chosen.ID, eff)
		case OverlayEffortPicker:
			if msg.Type == tea.KeyCtrlX {
				return m, m.clearDefaultModelForAgent(m.agentID)
			}
			if len(items) == 0 || m.ovSelected < 0 || m.ovSelected >= len(items) {
				return m, nil
			}
			chosen := items[m.ovSelected]
			return m, m.setDefaultModelForAgent(m.agentID, m.modelID, chosen.ID)
		case OverlayAgentPicker:
			if msg.Type == tea.KeyCtrlX {
				return m, m.setDefaultAgent("")
			}
			if len(items) == 0 || m.ovSelected < 0 || m.ovSelected >= len(items) {
				return m, nil
			}
			chosen := items[m.ovSelected]
			if chosen.Disabled {
				m.setToast(firstNonEmpty(chosen.Subtitle, chosen.Title+" is unavailable"))
				return m, nil
			}
			return m, m.setDefaultAgent(chosen.ID)
		}
	}
	if m.overlay == OverlaySessionPicker && (msg.Type == tea.KeyCtrlR || msg.Type == tea.KeyCtrlX || msg.Type == tea.KeyDelete) {
		if len(items) == 0 || m.ovSelected < 0 || m.ovSelected >= len(items) {
			return m, nil
		}
		chosen := items[m.ovSelected]
		if chosen.Disabled || strings.HasPrefix(chosen.ID, "__orch__:") {
			m.setToast("Only chat conversations support rename or delete")
			return m, nil
		}
		ws := m.orchWorkspace()
		if parts := strings.SplitN(chosen.PayloadText, "\x00", 2); len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			ws = parts[1]
		}
		if msg.Type == tea.KeyCtrlR {
			m.renameTargetID = chosen.ID
			m.renameTargetWS = ws
			m.renameInput = chosen.Title
			m.renameReturnToSessions = true
			m.overlay = OverlayRenameSession
			return m, nil
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:      "session_delete",
			Title:     "Delete conversation?",
			Subtitle:  chosen.Title + " · Workspace files stay untouched",
			ThreadID:  chosen.ID,
			Workspace: ws,
			Target:    chosen.Title,
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	}
	if m.overlay == OverlayHostPicker && (msg.Type == tea.KeyCtrlT || msg.Type == tea.KeyCtrlA || msg.Type == tea.KeyCtrlE || msg.Type == tea.KeyCtrlX || msg.Type == tea.KeyDelete) {
		if msg.Type == tea.KeyCtrlA {
			m.openHostFormNew()
			return m, nil
		}
		if len(items) == 0 || m.ovSelected < 0 || m.ovSelected >= len(items) {
			return m, nil
		}
		chosen := items[m.ovSelected]
		if chosen.ID == "__host_add__" || chosen.ID == "__host_cloud__" {
			return m, nil
		}
		switch msg.Type {
		case tea.KeyCtrlT:
			m.setToast("Testing " + chosen.Title + "…")
			return m, m.testHostCmd(m.hostGen, chosen.ID)
		case tea.KeyCtrlE:
			if chosen.ID == "local" {
				m.setToast("Local host cannot be edited")
				return m, nil
			}
			for _, sh := range m.savedHosts {
				if sh.ID == chosen.ID && sh.CloudManaged {
					m.setToast("Cloud-synced hosts are managed in /cloud")
					return m, nil
				}
			}
			m.openHostFormEdit(chosen.ID)
			return m, nil
		case tea.KeyCtrlX, tea.KeyDelete:
			return m, m.confirmDeleteHost(chosen.ID, chosen.Title)
		}
	}
	if m.overlay == OverlaySnippetPicker && (msg.Type == tea.KeyCtrlA || msg.Type == tea.KeyCtrlE || msg.Type == tea.KeyCtrlX || msg.Type == tea.KeyDelete) {
		if msg.Type == tea.KeyCtrlA {
			m.openSnippetFormNew("")
			return m, nil
		}
		if len(items) == 0 || m.ovSelected < 0 || m.ovSelected >= len(items) {
			return m, nil
		}
		chosen := items[m.ovSelected]
		if chosen.ID == snippetAddChoiceID {
			return m, nil
		}
		slug := strings.TrimPrefix(chosen.ID, "snip:")
		switch msg.Type {
		case tea.KeyCtrlE:
			m.openSnippetFormEdit(slug)
			return m, nil
		case tea.KeyCtrlX, tea.KeyDelete:
			return m.confirmDeleteSnippet(slug)
		}
	}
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
