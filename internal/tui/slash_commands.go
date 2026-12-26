package tui

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/theme"
)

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
			m.pendingResume = false
			m.overlay = OverlayAgentPicker
			if len(m.agents) == 0 && !m.agentsLoading && m.hub != nil && m.connected {
				return m, m.loadAgentsFastCmd()
			}
			return m, nil
		case "home":
			return m, m.resetToHome()
		case "sessions":
			return m, m.openSessionPicker()
		case "hosts", "host":
			return m.handleHostsSlash(arg)
		case "start-host":
			return m, m.startLocalHostManual()
		case "cloud":
			return m.handleCloudSlash(arg)
		case "snip", "snippets", "snippet":
			return m.handleSnipSlash(arg)
		case "workspace", "ws":
			return m.handleWorkspaceSlash(arg)
		case "files", "file", "f":
			return m.handleFilesSlash(arg)
		case "agents", "subagents":
			m.openSubagentsOverlay(arg)
			return m, nil
		case "view", "open":
			return m.handleViewSlash(arg)
		case "edit":
			return m.handleEditSlash(arg)
		case "resume":
			return m, m.resumeLastSession()
		case "rename":
			if strings.TrimSpace(m.threadID) == "" {
				m.setToast("Open a conversation first or press Ctrl+R inside /sessions")
				return m, nil
			}
			clean := strings.Join(strings.Fields(hubclient.SanitizeTerminalText(arg)), " ")
			if clean == "" {
				m.renameTargetID = m.threadID
				m.renameTargetWS = m.workspace
				m.renameInput = m.sessionTitleByID(m.threadID)
				m.renameReturnToSessions = false
				m.overlay = OverlayRenameSession
				m.ovFilter = ""
				m.ovSelected = 0
				return m, nil
			}
			clean = truncateUTF8Bytes(clean, 200)
			return m, m.renameSessionCmd(m.threadID, m.workspace, clean)
		case "export":
			return m.handleExportSlash(arg)
		case "fork":
			return m.handleForkSlash()
		case "pin":
			return m.handlePinSlash()
		case "delete":
			if m.activeOrchRunID != "" {
				return m.handleActiveOrchSlash(cmdName, arg)
			}
			if strings.TrimSpace(m.threadID) == "" {
				m.setToast("Open a conversation first or press Ctrl+X inside /sessions")
				return m, nil
			}
			m.confirmAction = &PendingConfirmAction{
				Kind:      "session_delete",
				Title:     "Delete conversation?",
				Subtitle:  firstNonEmpty(m.sessionTitleByID(m.threadID), m.threadID) + " · Workspace files stay untouched",
				ThreadID:  m.threadID,
				Workspace: m.workspace,
			}
			m.overlay = OverlayConfirmAction
			m.ovFilter = ""
			m.ovSelected = 0
			return m, nil
		case "checkpoints", "cp":
			if strings.EqualFold(strings.TrimSpace(arg), "undo") {
				tid, ws := m.checkpointTarget()
				if tid == "" {
					m.setToast("Open a conversation or Orchestrator run first to inspect checkpoints")
					return m, nil
				}
				if m.checkpointRestoring {
					m.setToast("Checkpoint restore already in progress…")
					return m, nil
				}
				if strings.TrimSpace(m.lastUndoCheckpointID) == "" {
					m.setToast("No recent restore backup to undo")
					return m, m.openCheckpointsOverlay()
				}
				m.overlay = OverlayCheckpointPreview
				m.ovFilter = ""
				m.ovSelected = 0
				m.checkpointsLoading = false
				m.checkpointPreview = nil
				m.checkpointPreviewLoading = true
				m.checkpointPreviewTitle = "Undo last restore (pre_restore safety backup)"
				m.checkpointGen++
				return m, m.previewCheckpointCmd(m.openGen, m.checkpointGen, tid, ws, m.lastUndoCheckpointID, m.checkpointPreviewTitle)
			}
			return m, m.openCheckpointsOverlay()
		case "find", "search":
			m.openSearch(arg)
			return m, nil
		case "prompts":
			return m, m.openPromptJumpOverlay()
		case "agent":
			parts := strings.Fields(arg)
			if len(parts) == 0 {
				m.pendingResume = false
				m.overlay = OverlayAgentPicker
				if len(m.agents) == 0 && !m.agentsLoading && m.hub != nil && m.connected {
					return m, m.loadAgentsFastCmd()
				}
				return m, nil
			}
			if !strings.EqualFold(parts[0], "default") {
				return m, m.showNotice("Usage: /agent [default [<id>|clear]]", true)
			}
			if len(parts) == 1 {
				if strings.TrimSpace(m.agentID) == "" {
					return m, m.showNotice("No active agent selected", true)
				}
				return m, m.setDefaultAgent(m.agentID)
			}
			target := strings.ToLower(strings.TrimSpace(parts[1]))
			if target == "clear" || target == "reset" {
				return m, m.setDefaultAgent("")
			}
			ag := m.findAgent(target)
			if ag.ID == "" {
				return m, m.showNotice("Unknown agent: "+target, true)
			}
			if !ag.Ready {
				return m, m.showNotice(firstNonEmpty(ag.Reason, ag.Label+" is not ready on this host"), true)
			}
			cmd := m.setDefaultAgent(ag.ID)
			if m.threadID == "" && m.agentID != ag.ID {
				m.agentID = ag.ID
				m.homeAgentAutoPicked = false
				m.resetUnreadyHomeSelection()
				if cached := m.modelsCache[ag.ID]; len(cached) > 0 {
					m.models = slices.Clone(cached)
					m.modelID = m.preferredModelIDFor(ag.ID, m.models)
					if !ag.HasCapability("session_options") {
						m.syncEffortForSelectedModel()
					}
					return m, cmd
				}
				return m, batchNonNil(cmd, m.loadModelsCmd(ag.ID))
			}
			return m, cmd
		case "model":
			parts := strings.Fields(arg)
			if len(parts) > 0 && strings.EqualFold(parts[0], "default") {
				if len(parts) == 1 {
					if strings.TrimSpace(m.modelID) == "" {
						return m, m.showNotice("No model selected yet for "+firstNonEmpty(m.findAgent(m.agentID).Label, m.agentID), true)
					}
					return m, m.setDefaultModelForAgent(m.agentID, m.modelID, m.effort)
				}
				sub := strings.ToLower(strings.TrimSpace(parts[1]))
				if sub == "clear" || sub == "reset" {
					return m, m.clearDefaultModelForAgent(m.agentID)
				}
				if m.turnBlocksOptionChange() && m.findAgent(m.agentID).HasCapability("session_options") {
					return m, m.showNotice("Cannot change model while a turn is running — press Esc to stop first", true)
				}
				nextModel := parts[1]
				prev := m.modelID
				m.modelID = nextModel
				m.userSetModel = true
				if len(parts) >= 3 {
					m.effort = parts[2]
					m.userSetEffort = true
				} else {
					m.syncEffortForSelectedModel()
				}
				saveCmd := m.setDefaultModelForAgent(m.agentID, m.modelID, m.effort)
				if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
					return m, batchNonNil(saveCmd, m.setOptionCmd("model", prev, nextModel, nextModel))
				}
				return m, saveCmd
			}
			if m.turnBlocksOptionChange() && m.findAgent(m.agentID).HasCapability("session_options") {
				return m, m.showNotice("Cannot change model while a turn is running — press Esc to stop first", true)
			}
			if arg == "" {
				m.overlay = OverlayModelPicker
				if len(m.models) == 0 && !m.modelsLoading && m.hub != nil && m.connected && m.agentID != "" {
					return m, m.loadModelsCmd(m.agentID)
				}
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
			m.pendingResume = false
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
			return m, batchNonNil(m.ensureSpinnerCmd(), m.refreshUsageCmd(true))
		case "paste":
			return m, m.pasteClipboardCmd()
		case "attach":
			if arg == "" {
				m.appendSystemMsg("Usage: /attach <path-to-image-or-file>", true)
				return m, nil
			}
			localWS := m.workspace
			if m.isRemoteHost() {
				localWS = m.localWorkspace
			}
			att, err := inspectAttachmentPath(arg, localWS, false)
			if err != nil {
				m.appendSystemMsg("Attach failed: "+err.Error(), true)
				return m, nil
			}
			if m.isRemoteHost() {
				m.setToast("Uploading attachment to " + m.activeHostName + "…")
				return m, m.uploadRemoteAttachmentsCmd(m.hostGen, []AttachmentItem{att})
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
		case "sound":
			trimmed := strings.TrimSpace(arg)
			if trimmed == "" {
				cur := strings.TrimSpace(m.sharedCfg.Notifications.CustomSoundPath)
				if cur == "" {
					m.setToast("Alert sound: default (use /sound <path> to set)")
				} else {
					m.setToast("Custom alert sound: " + filepath.Base(cur))
				}
				return m, nil
			}
			switch strings.ToLower(trimmed) {
			case "default", "reset", "clear":
				m.sharedCfg.Notifications.CustomSoundPath = ""
				return m, m.saveSharedAndToast("Notification sound reset to default")
			}
			norm := clientconfig.NormalizeCustomSoundPath(trimmed)
			clean, ok := notify.ValidateCustomSoundFile(norm)
			if !ok {
				m.setErrorToast("Invalid or unreadable audio file (supported: wav, mp3, ogg, m4a, flac, opus, aac, webm <= 10 MiB)")
				return m, nil
			}
			m.sharedCfg.Notifications.CustomSoundPath = clean
			m.sharedCfg.Notifications.Sound = true
			return m, m.saveSharedAndToast("Alert sound set: " + filepath.Base(clean))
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
				"Shortcuts: %s palette · %s agent/mode · %s paste · %s vibe/tech · %s sidebar · %s copy · Esc stop · /export · /fork · /snip · /sound · /theme · /accent · /keys · /settings · /usage",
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
		m.pendingResume = false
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
	if m.jumpedActive {
		m.exitPromptJump()
	}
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
		{Name: "delete", Description: "Permanently delete a finished Orchestrator run", Kind: "builtin", Builtin: true},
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
	case "delete":
		if !orchRunIsTerminal(run.Status) {
			return m, m.showNotice("Stop or wait for the run to finish before deleting it", true)
		}
		if strings.EqualFold(strings.TrimSpace(arg), "confirm") {
			return m, m.orchRunDeleteCmd(run.ID)
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:     "orch_delete",
			Title:    "Delete orchestrator run?",
			Subtitle: "Permanently remove " + run.ID + " (and its isolated worktree if any); workspace files and source chat stay intact.",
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
	case "delete":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /orch delete <run_id> [confirm]", true)
		}
		if len(fields) >= 3 && strings.EqualFold(fields[2], "confirm") {
			return m, m.orchRunDeleteCmd(fields[1])
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:     "orch_delete",
			Title:    "Delete orchestrator run?",
			Subtitle: "Permanently remove " + fields[1] + " (and its isolated worktree if any); workspace files and source chat stay intact.",
			Target:   fields[1],
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	default:
		return m, m.showNotice("Usage: /orch [open|start|role|approve|revise|reject|retry|followup|replan|cancel|cleanup|delete|auto]", true)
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
			return m, m.saveTUIConfigAndToast("Transparent UI " + label)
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

func (m *Model) handlePinSlash() (tea.Model, tea.Cmd) {
	if m.activeOrchRunID != "" {
		m.setErrorToast("Cannot pin an orchestrator run")
		return m, nil
	}
	tid := strings.TrimSpace(m.threadID)
	if tid == "" {
		m.setErrorToast("Open a conversation first to pin or unpin it")
		return m, nil
	}
	pinned, err := m.togglePinThread(tid)
	if err != nil {
		m.setErrorToast("Could not save pinned state: " + err.Error())
		return m, nil
	}
	if pinned {
		m.setToast("Pinned conversation (synced with Desktop)")
	} else {
		m.setToast("Unpinned conversation")
	}
	return m, nil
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
