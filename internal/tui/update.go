package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/remotehub"
)

func (m *Model) updateInner(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		changed := m.hasWindowSize && (msg.Width != m.width || msg.Height != m.height)
		m.hasWindowSize = true
		m.focusResyncPending = false
		m.width = msg.Width
		m.height = msg.Height
		if changed {
			return m, tea.ClearScreen
		}
		return m, nil

	case tea.FocusMsg:
		m.windowFocused = true
		m.focusResyncPending = true
		return m, tea.WindowSize()

	case tea.BlurMsg:
		m.windowFocused = false
		return m, nil

	case notifyOSFallbackMsg:
		if m.cfg.OSCNotifications {
			m.emitNotificationOSC(msg.title, msg.body)
		}
		return m, nil

	case spinnerTickMsg:
		if msg.gen != 0 && (!m.spinnerOn || msg.gen != m.spinnerGen) {
			return m, nil
		}
		if !m.needsSpinner() || m.quitting {
			m.stopSpinner()
			return m, nil
		}
		m.spinnerIdx = (m.spinnerIdx + 1) % len(spinnerFrames)
		if m.isBusy() {
			m.beamTick++
		}
		return m, m.scheduleSpinnerTickCmd()

	case streamPaceTickMsg:
		if msg.gen != m.streamPaceGen {
			return m, nil
		}
		if !m.streamPaceOn || m.quitting || m.streamPending == "" {
			m.clearStreamPacer()
			return m, nil
		}
		now := msg.at
		if now.IsZero() {
			now = time.Now()
		}
		elapsed := streamPaceInterval
		if !m.streamPaceLast.IsZero() {
			elapsed = now.Sub(m.streamPaceLast)
		}
		m.streamPaceLast = now
		chunk, rest := nextStreamSlice(m.streamPending, elapsed)
		if chunk != "" {
			m.appendAssistantDelta(m.streamPendingItemID, chunk)
		}
		m.streamPending = rest
		if m.streamPending == "" {
			m.clearStreamPacer()
			return m, nil
		}
		return m, m.scheduleStreamPaceTickCmd()

	case noticeExpireMsg:
		if msg.seq == m.noticeSeq {
			m.noticeText = ""
			m.noticeIsErr = false
		}
		return m, nil

	case toastExpireMsg:
		if msg.seq == m.toastSeq {
			m.toast = ""
			m.hasToastTone = false
		}
		return m, nil

	case hubConnectedMsg:
		if (msg.hostGen != 0 && msg.hostGen != m.hostGen) || (msg.dialGen != 0 && msg.dialGen != m.dialGen) {
			if msg.client != nil {
				_ = msg.client.Close()
			}
			return m, nil
		}
		if m.quitting {
			if msg.client != nil {
				_ = msg.client.Close()
			}
			return m, nil
		}
		m.dialCancel = nil
		if msg.err != nil {
			m.connected = false
			if m.isRemoteHost() {
				m.connErr = m.activeHostName + ": " + msg.err.Error()
			} else if m.localHostStarting {
				m.connErr = "Starting local modex-host…"
			} else {
				m.connErr = msg.err.Error()
			}
			// Retry automatically after service reload swap without crashing the TUI.
			wait := m.backoff
			maxWait := 2 * time.Second
			if m.isRemoteHost() {
				maxWait = 3 * time.Second
			}
			if m.backoff < maxWait {
				m.backoff *= 2
				if m.backoff > maxWait {
					m.backoff = maxWait
				}
			}
			if isCursorOrInstanceError(msg.err) {
				m.cursor = 0
			}
			hostGen := m.hostGen
			dialGen := m.dialGen
			cmds := []tea.Cmd{tea.Tick(wait, func(time.Time) tea.Msg { return reconnectTickMsg{hostGen: hostGen, dialGen: dialGen} })}
			if !m.isRemoteHost() && m.opts.AutoStartLocalHost && !m.localHostAutoAttempted && !m.localHostStarting {
				m.localHostAutoAttempted = true
				m.localHostStarting = true
				m.localHostErr = ""
				m.connErr = "Starting local modex-host…"
				cmds = append(cmds, m.startLocalHostCmd())
			}
			return m, tea.Batch(cmds...)
		}
		wasConnected := m.connected
		if m.hub != nil {
			_ = m.hub.Close()
		}
		m.hub = msg.client
		m.connected = true
		m.connErr = ""
		m.backoff = 250 * time.Millisecond
		if strings.TrimSpace(msg.transport) != "" {
			m.activeHostTransport = strings.TrimSpace(msg.transport)
		}
		ready := msg.client.Ready()
		instanceChanged := m.instance != "" && ready.Instance != "" && m.instance != ready.Instance
		m.instance = ready.Instance
		if ready.Cursor > 0 {
			m.cursor = ready.Cursor
		}
		if instanceChanged {
			m.flushStreamPacer()
			m.cursor = ready.Cursor
			m.historySeq = 0
			m.bootstrapGen++
			m.modeReqGen++
			m.optionReqGen++
			m.sessionsRefreshGen++
			m.sessionsRefreshSeq++
			m.activeTurn = ""
			m.pendingTurn = false
			m.stoppingTurn = false
			m.turnStartedAt = time.Time{}
			m.stopSpinner()
			m.clearThreadLoading()
			clear(m.modelsCache)
			clear(m.slashCache)
			clear(m.usageCache)
			m.usage = nil
			m.usageErr = ""
			m.usageLoading = false
			m.decisions = nil
			m.allDecisions = nil
			clear(m.knownDecs)
			clear(m.knownDecThreads)
			m.attachSynced = false
			m.qIdx = 0
			m.qInput = ""
			m.qAnswers = nil
			m.setToast("Reconnected to reloaded modex-host (" + m.instance + ")")
		} else if m.isRemoteHost() && !wasConnected && m.activeHostName != "" {
			m.setToast("Connected to " + m.activeHostName + " (" + firstNonEmpty(m.activeHostTransport, "ssh") + ")")
		}
		if m.threadID != "" || m.activeOrchRunID != "" || len(m.agents) == 0 || m.agentsFromCache || instanceChanged {
			m.pendingBootstrapOpen = true
		}
		return m, tea.Batch(listenHubCmd(m.hub, m.hostGen), m.loadAgentsFastCmd(), m.bootstrapCmd())

	case localHostStartedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		m.localHostStarting = false
		if msg.err != nil {
			m.localHostErr = msg.err.Error()
			m.connErr = "Local modex-host offline (/host start): " + msg.err.Error()
			return m, m.showNotice("Failed to start local modex-host: "+msg.err.Error(), true)
		}
		m.localHostErr = ""
		m.backoff = 250 * time.Millisecond
		m.connErr = "Connecting to local modex-host…"
		m.setToast("Local modex-host started")
		if m.connected || m.quitting {
			return m, nil
		}
		return m, m.dialHubCmd()

	case webOpenDoneMsg:
		if msg.err != nil {
			return m, m.showNotice("Failed to open link: "+msg.err.Error(), true)
		}
		m.setToast("Opened " + msg.url)
		return m, nil

	case reconnectTickMsg:
		if (msg.hostGen != 0 && msg.hostGen != m.hostGen) || (msg.dialGen != 0 && msg.dialGen != m.dialGen) {
			return m, nil
		}
		if m.connected || m.quitting {
			return m, nil
		}
		return m, m.dialHubCmd()

	case hubDisconnectedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if m.quitting {
			return m, nil
		}
		m.flushStreamPacer()
		m.connected = false
		m.bootstrapGen++
		m.modeReqGen++
		m.optionReqGen++
		m.sessionsRefreshGen++
		m.sessionsRefreshSeq++
		m.activeTurn = ""
		m.pendingTurn = false
		m.stoppingTurn = false
		m.turnStartedAt = time.Time{}
		m.stopSpinner()
		m.subagents = downgradeActiveSubagents(m.subagents)
		m.usageLoading = false
		m.sessionsLoading = false
		m.agentsLoading = false
		m.modelsLoading = false
		m.permissionsLoading = false
		m.accountsLoading = false
		m.orchOverviewLoading = false
		m.stashesLoading = false
		m.filesLoading = false
		m.checkpointsLoading = false
		m.forking = false
		m.checkpointPreviewLoading = false
		m.checkpointRestoring = false
		m.jumpingPrompt = false
		m.checkpointGen++
		m.checkpointRestoreGen++
		clear(m.localDeletingThreads)
		m.pendingJumpThreadID = ""
		m.pendingJumpMsgID = ""
		m.clearThreadLoading()
		m.orchLoadingRunID = ""
		if m.isRemoteHost() {
			m.connErr = "Reconnecting to " + m.activeHostName + "…"
		} else {
			m.connErr = "Reconnecting to modex-host…"
		}
		if m.hub != nil {
			_ = m.hub.Close()
			m.hub = nil
		}
		wait := m.backoff
		maxWait := 2 * time.Second
		if m.isRemoteHost() {
			maxWait = 3 * time.Second
		}
		if m.backoff < maxWait {
			m.backoff *= 2
			if m.backoff > maxWait {
				m.backoff = maxWait
			}
		}
		hostGen := m.hostGen
		m.dialGen++
		dialGen := m.dialGen
		return m, tea.Tick(wait, func(time.Time) tea.Msg { return reconnectTickMsg{hostGen: hostGen, dialGen: dialGen} })

	case agentsLoadedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		m.agentsLoading = false
		if msg.err == nil && len(msg.agents) > 0 {
			m.agents = msg.agents
			m.agentsFromCache = false
			var cmds []tea.Cmd
			if m.threadID == "" && m.activeOrchRunID == "" && m.loadingThread == "" {
				if m.agentID == "" || !m.findAgent(m.agentID).Ready {
					if m.agentID != "" {
						m.resetUnreadyHomeSelection()
						m.agentID = ""
					}
					if ag := m.pickInitialHomeAgent(); ag.ID != "" {
						m.agentID = ag.ID
						m.homeAgentAutoPicked = m.opts.AgentID == ""
					}
				}
				if ag := m.findAgent(m.agentID); ag.Ready && len(m.models) == 0 {
					if cached := m.modelsCache[ag.ID]; len(cached) > 0 {
						m.models = slices.Clone(cached)
						if m.modelID == "" {
							m.modelID = m.preferredModelIDFor(ag.ID, m.models)
						}
						if !m.userSetEffort && m.effort == "" && !ag.HasCapability("session_options") {
							m.syncEffortForSelectedModel()
						}
						if m.usage == nil {
							m.usage = quotaFromUsageWithoutContext(m.usageCache[ag.ID])
						}
					} else {
						if m.usage == nil {
							m.usage = quotaFromUsageWithoutContext(m.usageCache[ag.ID])
						}
						cmds = append(cmds, m.loadModelsCmd(ag.ID))
					}
				}
			}
			if !m.isRemoteHost() {
				cmds = append(cmds, saveAgentsCacheCmd(m.opts.StateDir, msg.agents, m.preferredCacheAgentID()))
			}
			return m, batchNonNil(cmds...)
		}
		return m, nil

	case bootstrapDataMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.gen != 0 && msg.gen != m.bootstrapGen {
			return m, nil
		}
		m.bootstrapLoaded = true
		m.sessionsLoading = false
		m.agentsLoading = false
		if msg.err != nil {
			m.pendingResume = false
			m.setErrorToast("Host load warning: " + msg.err.Error())
			return m, nil
		}
		m.attachSynced = true
		m.agents = msg.agents
		m.agentsFromCache = false
		if len(msg.projects) > 0 || m.remoteProjects != nil {
			m.remoteProjects = msg.projects
		}
		if m.isRemoteHost() && strings.TrimSpace(m.workspace) == "" {
			picked := ""
			for _, pr := range msg.projects {
				if strings.TrimSpace(pr.Root) != "" {
					picked = cleanHostPath(pr.Root, true)
					break
				}
			}
			if picked == "" {
				for _, s := range msg.sessions {
					if strings.TrimSpace(s.Workspace) != "" {
						picked = cleanHostPath(s.Workspace, true)
						break
					}
				}
			}
			if picked != "" {
				m.workspace = picked
				m.repoWorkspace = picked
			}
		}
		if msg.sessionsGen == 0 || msg.sessionsGen == m.sessionsRefreshGen {
			m.sessions = msg.sessions
			m.clampSessionOverlaySelection()
		}
		if len(msg.orchRuns) > 0 || m.orchRuns == nil {
			m.orchRuns = msg.orchRuns
		}
		m.workers = msg.workers
		m.worktrees = msg.worktrees
		cacheAgents := func() tea.Cmd {
			if m.isRemoteHost() {
				return nil
			}
			return saveAgentsCacheCmd(m.opts.StateDir, msg.agents, m.preferredCacheAgentID())
		}
		if m.pendingResume {
			m.pendingResume = false
			if m.overlay == OverlayNone && m.threadID == "" && m.activeOrchRunID == "" && m.loadingThread == "" {
				m.pendingBootstrapOpen = false
				return m, batchNonNil(cacheAgents(), m.resumeLastSession())
			}
		}
		if m.pendingBootstrapOpen {
			m.pendingBootstrapOpen = false
			if m.activeOrchRunID != "" {
				m.orchOpenGen++
				m.orchLoadingRunID = m.activeOrchRunID
				return m, tea.Batch(m.ensureSpinnerCmd(), m.loadOrchRunCmd(m.activeOrchRunID, m.orchOpenGen))
			}
			if m.threadID != "" {
				agID := m.agentID
				title := ""
				for _, s := range msg.sessions {
					if s.ID == m.threadID {
						if agID == "" {
							agID = s.Agent
						}
						title = s.Title
						break
					}
				}
				m.beginThreadLoading(agID, m.threadID, firstNonEmpty(title, m.activeSessionTitle()))
				return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(m.findAgent(agID), m.threadID, m.workspace, false))
			}
			// Bare launch stays on Modex Home Screen rather than auto-opening an old session.
			prevAgent := m.agentID
			prevAutoPicked := m.homeAgentAutoPicked
			if m.homeAgentAutoPicked && m.opts.AgentID == "" && !m.hasReadyDefaultAgent() && len(msg.sessions) > 0 {
				if recentAg := m.findAgent(msg.sessions[0].Agent); recentAg.Ready && recentAg.ID != m.agentID {
					m.agentID = recentAg.ID
					m.resetUnreadyHomeSelection()
				}
			}
			if m.agentID != "" && !m.findAgent(m.agentID).Ready {
				m.resetUnreadyHomeSelection()
				m.agentID = ""
			}
			if ag := m.pickInitialHomeAgent(); ag.ID != "" {
				if ag.ID != prevAgent && m.agentID != ag.ID {
					m.resetUnreadyHomeSelection()
				}
				m.agentID = ag.ID
				if prevAgent == "" {
					m.homeAgentAutoPicked = m.opts.AgentID == ""
				} else if !prevAutoPicked {
					m.homeAgentAutoPicked = false
				}
				var modelCmd tea.Cmd
				if len(m.models) == 0 {
					if cached := m.modelsCache[ag.ID]; len(cached) > 0 {
						m.models = slices.Clone(cached)
						if m.modelID == "" {
							m.modelID = m.preferredModelIDFor(ag.ID, m.models)
						}
						if !m.userSetEffort && m.effort == "" && !ag.HasCapability("session_options") {
							m.syncEffortForSelectedModel()
						}
						if m.usage == nil {
							m.usage = quotaFromUsageWithoutContext(m.usageCache[ag.ID])
						}
					} else {
						if m.usage == nil {
							m.usage = quotaFromUsageWithoutContext(m.usageCache[ag.ID])
						}
						modelCmd = m.loadModelsCmd(ag.ID)
					}
				}
				return m, batchNonNil(modelCmd, cacheAgents())
			}
		}
		return m, cacheAgents()

	case homePromptStartedMsg:
		if msg.opened.gen != 0 && msg.opened.gen != m.openGen {
			return m, nil
		}
		m.clearThreadLoading()
		if msg.opened.err != nil {
			m.pendingTurn = false
			m.turnStartedAt = time.Time{}
			m.stopSpinner()
			m.comp.SetText(msg.restoreText)
			m.attachments = msg.restoreAttachments
			m.setErrorToast(msg.opened.err.Error())
			return m, nil
		}
		spinCmd := m.applyOpenedThread(msg.opened)
		if msg.turnErr != nil {
			m.pendingTurn = false
			m.turnStartedAt = time.Time{}
			m.stopSpinner()
			m.comp.SetText(msg.restoreText)
			m.attachments = msg.restoreAttachments
			m.appendSystemMsg(msg.turnErr.Error(), true)
			return m, tea.Batch(m.bootstrapCmd(), spinCmd)
		}
		if m.activeTurn == "" {
			if !msg.opened.readOK && msg.turnID != "" {
				m.activeTurn = msg.turnID
				m.pendingTurn = false
			} else {
				m.pendingTurn = false
				m.turnStartedAt = time.Time{}
			}
		}
		return m, tea.Batch(m.bootstrapCmd(), m.ensureSpinnerCmd(), spinCmd)

	case threadOpenedMsg:
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		m.clearThreadLoading()
		if msg.err != nil {
			m.pendingJumpThreadID = ""
			m.pendingJumpMsgID = ""
			errText := "Error opening session: " + msg.err.Error()
			m.appendSystemMsg(errText, true)
			m.toast = errText
			if isTakeoverErrorText(msg.err.Error()) && msg.threadID != "" && m.agentSupportsTakeover(msg.agent) {
				m.lastBlockedThreadID = msg.threadID
				m.lastBlockedAgent = msg.agent
				m.lastBlockedWorkspace = msg.workspace
				return m, m.showNotice("Session owned by another client — run /takeover to claim ownership", true)
			}
			return m, m.showNotice(errText, true)
		}
		return m, m.applyOpenedThread(msg)

	case threadMetaHydratedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.threadID != "" && msg.threadID != m.threadID {
			return m, nil
		}
		if len(msg.models) > 0 && msg.agent != "" {
			m.modelsCache[msg.agent] = slices.Clone(msg.models)
		}
		if len(msg.slashCmds) > 0 && msg.agent != "" {
			m.slashCache[slashCacheKey(msg.agent, msg.workspace)] = slices.Clone(msg.slashCmds)
		}
		if msg.usage != nil && msg.agent != "" {
			m.usageCache[msg.agent] = mergeSessionUsage(m.usageCache[msg.agent], quotaFromUsageWithoutContext(msg.usage))
		}
		if len(msg.models) > 0 && len(m.models) == 0 {
			m.models = slices.Clone(msg.models)
		}
		if !m.userSetModel {
			if msg.model != "" {
				m.modelID = msg.model
			} else if m.modelID == "" {
				m.modelID = defaultModelID(m.models)
			}
		}
		if !m.userSetEffort {
			if msg.effort != "" {
				m.effort = msg.effort
			} else if m.effort == "" && !m.findAgent(m.agentID).HasCapability("session_options") {
				m.syncEffortForSelectedModel()
			}
		}
		if len(msg.availableModes) > 0 {
			m.availableModes = slices.Clone(msg.availableModes)
		}
		if len(msg.modeOptions) > 0 {
			m.modeOptions = slices.Clone(msg.modeOptions)
		}
		if msg.permissionProfile != "" {
			m.permissionProfile = msg.permissionProfile
		}
		if msg.permissionSandbox != "" {
			m.permissionSandbox = msg.permissionSandbox
		}
		if msg.approvalPolicy != "" {
			m.approvalPolicy = msg.approvalPolicy
		}
		if msg.approvalsReviewer != "" {
			m.approvalsReviewer = msg.approvalsReviewer
		}
		if len(msg.permProfiles) > 0 {
			m.permissionProfiles = slices.Clone(msg.permProfiles)
		}
		if !m.userSetMode && msg.mode != "" {
			m.mode = msg.mode
			m.planMode = strings.EqualFold(msg.mode, "plan")
		}
		if len(msg.slashCmds) > 0 {
			m.slashCmds = slices.Clone(msg.slashCmds)
			m.refreshSlashMatches()
		}
		if msg.usage != nil {
			m.usage = mergeSessionUsage(m.usage, msg.usage)
			m.usageErr = ""
		}
		return m, nil

	case usageLoadedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.usage != nil && msg.agent != "" {
			m.usageCache[msg.agent] = mergeSessionUsage(m.usageCache[msg.agent], quotaFromUsageWithoutContext(msg.usage))
		}
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.agent != "" && m.agentID != "" && msg.agent != m.agentID {
			return m, nil
		}
		m.usageLoading = false
		if msg.err != nil {
			m.usageErr = msg.err.Error()
			return m, nil
		}
		m.usageErr = ""
		if m.threadID == "" {
			if msg.usage != nil {
				m.usage = mergeSessionUsage(quotaFromUsageWithoutContext(m.usageCache[m.agentID]), quotaFromUsageWithoutContext(msg.usage))
			}
			return m, nil
		}
		if msg.threadID != m.threadID {
			return m, nil
		}
		if msg.usage != nil {
			m.usage = mergeSessionUsage(m.usage, msg.usage)
		}
		return m, nil

	case sessionsRefreshTickMsg:
		if msg.seq != m.sessionsRefreshSeq || m.hub == nil || !m.connected {
			return m, nil
		}
		return m, m.refreshSessionsCmd()

	case sessionsRefreshedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.gen != m.sessionsRefreshGen {
			return m, nil
		}
		m.sessionsLoading = false
		if msg.err != nil {
			return m, nil
		}
		m.sessions = msg.sessions
		m.clampSessionOverlaySelection()
		return m, nil

	case modelsLoadedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if (msg.agent == "" || msg.agent == m.agentID) && (msg.gen == 0 || msg.gen == m.openGen) {
			m.modelsLoading = false
		}
		if msg.err == nil && msg.agent != "" {
			m.modelsCache[msg.agent] = slices.Clone(msg.models)
		}
		if msg.err == nil && msg.agent == m.agentID && (msg.gen == 0 || msg.gen == m.openGen) && (m.threadID == "" || len(m.models) == 0) {
			m.models = msg.models
			if m.modelID == "" {
				m.modelID = m.preferredModelIDFor(msg.agent, msg.models)
			}
			if !m.userSetEffort && m.effort == "" && !m.findAgent(m.agentID).HasCapability("session_options") {
				m.syncEffortForSelectedModel()
			}
		}
		return m, nil

	case optionUpdatedMsg:
		if (msg.gen != 0 && msg.gen != m.optionReqGen) || (msg.threadID != "" && msg.threadID != m.threadID) {
			return m, nil
		}
		if msg.err != nil {
			m.orchChainStep = 0
			if msg.threadID == m.threadID && msg.optionID == "model" && m.modelID == msg.value {
				m.modelID = msg.prevValue
			}
			if msg.threadID == m.threadID && msg.optionID == "thought_level" && m.effort == msg.value {
				m.effort = msg.prevValue
			}
			if msg.threadID == m.threadID && msg.optionID == "orchestrator_planner" && m.plannerOption != nil {
				m.plannerOption.CurrentValue = msg.prevValue
			}
			if msg.threadID == m.threadID && msg.optionID == "orchestrator_executor" && m.executorOption != nil {
				m.executorOption.CurrentValue = msg.prevValue
			}
			return m, m.showNotice(fmt.Sprintf("Failed setting %s: %v", msg.optionID, msg.err), true)
		}
		if msg.threadID == m.threadID && len(msg.rawOptions) > 0 {
			parsed := parseSessionOptionsFull(msg.rawOptions)
			if parsed.HasOptions {
				if parsed.Model != "" {
					m.modelID = parsed.Model
				}
				if parsed.Mode != "" {
					m.mode = parsed.Mode
					m.planMode = strings.EqualFold(parsed.Mode, "plan")
				}
				m.effort = parsed.ThoughtLevel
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
			}
		}
		if msg.threadID == m.threadID && msg.optionID == "model" && msg.value != "" {
			m.modelID = msg.value
		}
		if msg.threadID == m.threadID && msg.optionID == "thought_level" {
			m.effort = msg.value
		}
		if msg.threadID == m.threadID && msg.optionID == "model" && m.orchChainStep == 1 {
			m.toast = ""
			if m.plannerOption != nil && len(m.plannerOption.Options) > 0 {
				m.overlay = OverlayPlannerPicker
				m.ovFilter = ""
				m.ovSelected = indexOfCurrentChoice(m.plannerOption)
				m.orchChainStep = 2
				return m, nil
			}
			if m.executorOption != nil && len(m.executorOption.Options) > 0 {
				m.overlay = OverlayExecutorPicker
				m.ovFilter = ""
				m.ovSelected = indexOfCurrentChoice(m.executorOption)
				m.orchChainStep = 0
				return m, nil
			}
			m.orchChainStep = 0
		}
		if msg.threadID == m.threadID && msg.optionID == "orchestrator_planner" && m.orchChainStep == 3 {
			m.orchChainStep = 0
			m.toast = ""
			if m.overlay == OverlayNone && m.executorOption != nil && len(m.executorOption.Options) > 0 {
				m.overlay = OverlayExecutorPicker
				m.ovFilter = ""
				m.ovSelected = indexOfCurrentChoice(m.executorOption)
				return m, nil
			}
		}
		if msg.optionID != "mode" {
			shown := firstNonEmpty(modelDisplayName(msg.value, m.models), msg.label, msg.value)
			m.setToast(fmt.Sprintf("%s set to %s", msg.optionID, shown))
		}
		return m, nil

	case olderHistoryLoadedMsg:
		if msg.gen != m.openGen || msg.threadID != m.threadID {
			return m, nil
		}
		m.loadingOlder = false
		if msg.err != nil {
			return m, m.showNotice("Older history failed: "+msg.err.Error(), true)
		}
		m.historyCursor = msg.nextCursor
		added := m.prependOlderMessages(msg.messages)
		m.subagents = mergeOlderSubagents(msg.subagents, m.subagents)
		if len(msg.promptIndex) > 0 {
			m.promptIndex = slices.Clone(msg.promptIndex)
		}
		if msg.promptAnchor != nil && strings.TrimSpace(msg.promptAnchor.Cursor) != "" && !containsMessageID(m.messages, msg.promptAnchor.ID) {
			m.promptAnchor = msg.promptAnchor
		} else if m.historyCursor == "" || (m.promptAnchor != nil && containsMessageID(m.messages, m.promptAnchor.ID)) {
			m.promptAnchor = nil
		}
		if m.searchActive {
			m.recomputeSearchMatches(false)
		}
		if added == 0 && m.historyCursor == "" {
			m.setToast("Reached start of conversation")
		}
		return m, nil

	case promptAnchorJumpedMsg:
		if msg.gen != m.openGen || msg.threadID != m.threadID {
			return m, nil
		}
		m.jumpingPrompt = false
		if msg.err != nil {
			return m, m.showNotice("Prompt jump failed: "+msg.err.Error(), true)
		}
		settleHistoricalRunningTools(msg.messages, false)
		m.jumpedActive = true
		m.jumpedMessages = msg.messages
		m.jumpedNextCursor = msg.nextCursor
		m.jumpedAnchor = msg.promptAnchor
		if len(msg.promptIndex) > 0 {
			m.promptIndex = slices.Clone(msg.promptIndex)
		}
		m.txCache.reset()
		if m.searchActive {
			m.recomputeSearchMatches(false)
		}
		jumped := false
		if msg.targetAnchorID != "" {
			for i := range m.jumpedMessages {
				if m.jumpedMessages[i].ID == msg.targetAnchorID {
					jumped = m.jumpToPromptMessage(i)
					break
				}
			}
		}
		if !jumped {
			for i := range m.jumpedMessages {
				if m.jumpedMessages[i].Role == "user" {
					jumped = m.jumpToPromptMessage(i)
					break
				}
			}
		}
		if !jumped {
			m.scrollOffset = 0
		}
		m.setToast("Jumped to earlier prompt · End returns to live")
		return m, nil

	case computerSlashResultMsg:
		if msg.err != nil {
			return m, m.showNotice(msg.summary, true)
		}
		if m.threadID != "" {
			m.appendSystemMsg(msg.summary, false)
		} else {
			m.setToast(msg.summary)
		}
		return m, nil

	case checkpointsLoadedMsg:
		curTID, _ := m.checkpointTarget()
		if msg.gen != m.openGen || msg.cpGen != m.checkpointGen || msg.threadID != curTID {
			return m, nil
		}
		m.checkpointsLoading = false
		if msg.err != nil {
			if m.overlay == OverlayCheckpoints {
				m.overlay = OverlayNone
			}
			return m, m.showNotice("Checkpoints failed: "+msg.err.Error(), true)
		}
		m.checkpoints = msg.items
		m.currentCheckpointID = msg.currentID
		m.checkpointsUnsupported = msg.unsupported
		if m.overlay == OverlayCheckpoints {
			opts := m.checkpointPickerOptions()
			if len(opts) == 0 {
				m.ovSelected = 0
			} else if m.ovSelected >= len(opts) {
				m.ovSelected = len(opts) - 1
			}
		}
		return m, nil

	case checkpointPreviewLoadedMsg:
		curTID, _ := m.checkpointTarget()
		if msg.gen != m.openGen || msg.cpGen != m.checkpointGen || msg.threadID != curTID {
			return m, nil
		}
		m.checkpointPreviewLoading = false
		if msg.err != nil {
			if m.overlay == OverlayCheckpointPreview {
				m.overlay = OverlayCheckpoints
			}
			return m, m.showNotice("Checkpoint preview failed: "+msg.err.Error(), true)
		}
		m.checkpointPreview = msg.preview
		if strings.TrimSpace(msg.targetTitle) != "" {
			m.checkpointPreviewTitle = msg.targetTitle
		}
		return m, nil

	case checkpointRestoredMsg:
		curTID, curWS := m.checkpointTarget()
		if msg.gen != m.openGen || msg.cpGen != m.checkpointRestoreGen || msg.threadID != curTID {
			return m, nil
		}
		m.checkpointRestoring = false
		if msg.err != nil {
			return m, m.showNotice("Checkpoint restore failed: "+msg.err.Error(), true)
		}
		m.checkpointPreview = nil
		if msg.undoID != "" {
			m.lastUndoCheckpointID = msg.undoID
			m.setToast(fmt.Sprintf("Restored checkpoint (+%d ~%d -%d) · /checkpoints undo to revert", msg.added, msg.modified, msg.deleted))
		} else {
			m.setToast(fmt.Sprintf("Restored checkpoint (+%d ~%d -%d)", msg.added, msg.modified, msg.deleted))
		}
		m.checkpointGen++
		m.checkpointsLoading = true
		return m, m.loadCheckpointsCmd(m.openGen, m.checkpointGen, curTID, curWS)

	case fileListLoadedMsg:
		if msg.gen != m.fileGen {
			return m, nil
		}
		m.filesLoading = false
		if msg.err != nil {
			m.filesErr = msg.err.Error()
			return m, nil
		}
		m.filesErr = ""
		m.fileEntries = msg.entries
		m.filesTruncated = msg.truncated
		if m.overlay == OverlayFilePicker {
			opts := m.filePickerOptions()
			if len(opts) == 0 {
				m.ovSelected = 0
			} else if m.ovSelected >= len(opts) {
				m.ovSelected = len(opts) - 1
			}
		}
		return m, nil

	case fileViewerLoadedMsg:
		if msg.gen != m.fileGen {
			return m, nil
		}
		m.fileViewerLoading = false
		if msg.err != nil {
			m.fileViewerPath = ""
			m.fileViewerErr = msg.err.Error()
			return m, nil
		}
		m.fileViewerErr = ""
		m.fileViewerPath = msg.cleanPath
		m.fileViewerRelPath = msg.relPath
		m.fileViewerLang = msg.lang
		m.fileViewerMime = msg.mime
		m.fileViewerSize = msg.size
		m.fileViewerTruncated = msg.truncated
		m.fileViewerBinary = msg.binary
		m.fileViewerLines = msg.lines
		if !msg.binary && len(msg.lines) > 0 && len(msg.lines) <= 2500 {
			m.fileViewerHighlighted = highlightCodeLines(msg.lines, msg.lang)
		} else {
			m.fileViewerHighlighted = nil
		}
		if m.fileViewerLineStart > 0 && len(msg.lines) > 0 {
			viewH := fileViewerVisibleCodeRows(m.height, msg.truncated)
			maxScroll := max(0, len(msg.lines)-viewH)
			m.fileViewerScroll = max(0, min(m.fileViewerLineStart-3, maxScroll))
		} else if m.fileViewerScroll > max(0, len(msg.lines)-1) {
			m.fileViewerScroll = 0
		}
		return m, nil

	case fileEditorDoneMsg:
		if msg.gen != m.fileGen {
			return m, nil
		}
		if msg.err != nil {
			name := hubclient.SanitizeTerminalText(firstNonEmpty(msg.editorName, "editor"))
			errText := hubclient.SanitizeTerminalText(msg.err.Error())
			return m, m.showNotice(name+" exited with error: "+errText, true)
		}
		name := hubclient.SanitizeTerminalText(firstNonEmpty(msg.editorName, "editor"))
		rel := hubclient.SanitizeTerminalText(msg.relPath)
		m.setToast("Closed " + name + " · " + rel)
		if msg.reloadViewer && m.overlay == OverlayFileViewer && msg.workspace != "" && msg.relPath != "" {
			return m, m.startFileViewer(msg.workspace, msg.relPath, m.fileViewerReturnPicker)
		}
		return m, nil

	case sessionActionMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.action == "fork" {
			if msg.openGen != 0 && msg.openGen != m.openGen {
				return m, nil
			}
			m.forking = false
		}
		if msg.action == "delete" && msg.threadID != "" {
			delete(m.localDeletingThreads, msg.threadID)
		}
		if msg.err != nil {
			if msg.action == "fork" {
				m.setErrorToast("Fork failed: " + hubclient.SanitizeTerminalText(msg.err.Error()))
				return m, nil
			}
			return m, m.showNotice("Session "+msg.action+" failed: "+msg.err.Error(), true)
		}
		switch msg.action {
		case "fork":
			forkedID := strings.TrimSpace(msg.threadID)
			if forkedID == "" {
				m.setErrorToast("Fork failed: runtime returned empty forked thread ID")
				return m, nil
			}
			ws := firstNonEmpty(msg.workspace, m.workspace)
			ag := m.findAgent(m.agentID)
			m.beginThreadLoading(ag.ID, forkedID, forkedID)
			m.setToast("Forked conversation")
			return m, batchNonNil(m.ensureSpinnerCmd(), m.refreshSessionsCmd(), m.openThreadCmd(ag, forkedID, ws, false))
		case "rename":
			m.updateSessionTitle(msg.threadID, msg.newTitle)
			if m.lastExitedSession != nil && strings.TrimSpace(m.lastExitedSession.ThreadID) == msg.threadID {
				m.lastExitedSession.Title = msg.newTitle
			}
			m.setToast("Renamed conversation")
			return m, m.scheduleSessionsRefreshCmd()
		case "delete":
			wasActive := (m.threadID != "" && m.threadID == msg.threadID) || (m.loadingThread != "" && m.loadingThread == msg.threadID)
			m.pruneLocalSessions([]string{msg.threadID})
			if wasActive {
				m.overlay = OverlayNone
				m.ovFilter = ""
				m.ovSelected = 0
				m.confirmAction = nil
				resetCmd := m.resetToHomeDiscardSession()
				m.setToast("Deleted conversation")
				return m, tea.Batch(resetCmd, m.scheduleSessionsRefreshCmd())
			}
			m.setToast("Deleted conversation")
			return m, m.scheduleSessionsRefreshCmd()
		}
		return m, nil

	case permissionsLoadedMsg:
		if msg.gen != m.openGen || (msg.threadID != "" && msg.threadID != m.threadID) {
			return m, nil
		}
		m.permissionsLoading = false
		if msg.err != nil {
			return m, m.showNotice("Permissions failed: "+msg.err.Error(), true)
		}
		if msg.profile != "" {
			m.permissionProfile = msg.profile
		}
		if msg.sandbox != "" {
			m.permissionSandbox = msg.sandbox
		}
		if msg.approvalPolicy != "" {
			m.approvalPolicy = msg.approvalPolicy
		}
		if msg.approvalsReviewer != "" {
			m.approvalsReviewer = msg.approvalsReviewer
		}
		if len(msg.profiles) > 0 {
			m.permissionProfiles = slices.Clone(msg.profiles)
		}
		if msg.profile != "" {
			m.setToast("Permissions: " + firstNonEmpty(permissionProfileLabel(msg.profile), msg.profile))
		}
		return m, nil

	case workspaceFilesMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.err == nil && msg.query == m.atQuery {
			m.atFiles = msg.files
			m.atSelected = 0
		}
		return m, nil

	case modeUpdatedMsg:
		if (msg.gen != 0 && msg.gen != m.modeReqGen) || (msg.threadID != "" && msg.threadID != m.threadID) {
			return m, nil
		}
		if msg.err != nil {
			if msg.hasPrevMode || msg.prevMode != "" {
				m.mode = msg.prevMode
				m.planMode = strings.EqualFold(msg.prevMode, "plan")
			}
			return m, m.showNotice("Mode update failed: "+msg.err.Error(), true)
		}
		m.mode = msg.mode
		m.planMode = strings.EqualFold(msg.mode, "plan")
		return m, nil

	case rpcNoticeMsg:
		if msg.restoreGen != 0 && msg.restoreGen != m.openGen {
			return m, nil
		}
		if msg.restoreThreadID != "" && msg.restoreThreadID != m.threadID {
			return m, nil
		}
		if msg.clearStopping {
			m.stoppingTurn = false
		}
		if msg.clearActiveTurn {
			m.flushStreamPacer()
			m.activeTurn = ""
			m.pendingTurn = false
			m.stoppingTurn = false
			m.turnStartedAt = time.Time{}
		}
		if msg.restoreText != "" && strings.TrimSpace(m.comp.Text()) == "" && (msg.restoreThreadID == "" || msg.restoreThreadID == m.threadID) {
			m.comp.SetText(msg.restoreText)
			m.refreshSlashMatches()
		}
		if len(msg.restoreAttachments) > 0 && (msg.restoreThreadID == "" || msg.restoreThreadID == m.threadID) {
			seen := make(map[string]bool, len(msg.restoreAttachments)+len(m.attachments))
			var merged []AttachmentItem
			for _, a := range append(slices.Clone(msg.restoreAttachments), m.attachments...) {
				if seen[a.Path] {
					continue
				}
				seen[a.Path] = true
				merged = append(merged, a)
				if len(merged) >= maxAttachments {
					break
				}
			}
			m.attachments = merged
		}
		if msg.isError {
			m.pendingTurn = false
			if !m.isBusy() {
				m.turnStartedAt = time.Time{}
			}
		}
		if msg.text != "" {
			m.appendSystemMsg(msg.text, msg.isError)
			if msg.isError && isTakeoverErrorText(msg.text) && m.threadID != "" && m.agentSupportsTakeover(m.agentID) {
				m.lastBlockedThreadID = m.threadID
				m.lastBlockedAgent = m.agentID
				m.lastBlockedWorkspace = m.workspace
				return m, m.showNotice("Active writer detected — run /takeover to claim ownership", true)
			}
		} else if msg.title != "" {
			m.setToast(msg.title)
		}
		return m, nil

	case accountsLoadedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		m.accountsLoading = false
		if msg.err != nil {
			return m, m.showNotice("Accounts failed: "+msg.err.Error(), true)
		}
		m.accounts = msg.summaries
		return m, nil

	case accountActionMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.err != nil {
			return m, m.showNotice("Account action failed: "+msg.err.Error(), true)
		}
		if msg.clearLogin {
			m.activeLogin = nil
		} else if msg.login != nil {
			m.activeLogin = msg.login
		}
		if msg.login != nil && (msg.login.Mode == "device_code" || msg.login.Mode == "host_cli") {
			var detail string
			if msg.login.Mode == "device_code" {
				detail = fmt.Sprintf("Device login (%s/%s): code %s · open %s", msg.login.Agent, msg.login.AccountID, msg.login.UserCode, msg.login.VerificationURL)
			} else {
				detail = fmt.Sprintf("Host login (%s/%s): run %s", msg.login.Agent, msg.login.AccountID, msg.login.Command)
			}
			if m.threadID != "" {
				m.appendSystemMsg(detail, false)
			}
			m.toast = detail
			return m, m.showNotice(detail, false)
		}
		if msg.toast != "" {
			m.setToast(msg.toast)
		}
		if msg.refreshAgents {
			return m, tea.Batch(m.loadAccountsCmd(true), m.refreshWorktreesCmd())
		}
		return m, nil

	case orchLoadedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		m.orchOverviewLoading = false
		if msg.cfg != nil {
			m.orchConfig = msg.cfg
		}
		if msg.err != nil {
			return m, m.showNotice("Orchestrator load failed: "+msg.err.Error(), true)
		}
		m.orchRuns = msg.runs
		m.syncVisibleDecisions()
		m.clampSessionOverlaySelection()
		return m, m.ensureSpinnerCmd()

	case orchRunLoadedMsg:
		if msg.gen != 0 && msg.gen != m.orchOpenGen {
			return m, nil
		}
		m.orchLoadingRunID = ""
		if msg.err != nil {
			return m, m.showNotice("Orchestrator run load failed: "+msg.err.Error(), true)
		}
		if msg.run != nil {
			if strings.TrimSpace(msg.run.Workspace) != "" && m.activeOrchRunID == msg.run.ID {
				m.repoWorkspace = msg.run.Workspace
				m.workspace = msg.run.Workspace
			}
			m.upsertOrchRun(*msg.run)
		}
		m.syncVisibleDecisions()
		return m, m.ensureSpinnerCmd()

	case orchActionMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.err != nil {
			if msg.restoreDraft != "" && strings.TrimSpace(m.comp.Text()) == "" {
				m.comp.SetText(msg.restoreDraft)
			}
			return m, m.showNotice("Orchestrator action failed: "+msg.err.Error(), true)
		}
		if msg.deletedRunID != "" {
			m.removeOrchRun(msg.deletedRunID)
		}
		if msg.run != nil {
			if strings.TrimSpace(msg.run.Workspace) != "" && m.activeOrchRunID == msg.run.ID {
				m.repoWorkspace = msg.run.Workspace
				m.workspace = msg.run.Workspace
			}
			m.upsertOrchRun(*msg.run)
		}
		if msg.toast != "" {
			m.setToast(msg.toast)
		}
		var cmds []tea.Cmd
		if msg.openRunID != "" {
			cmds = append(cmds, m.openOrchRun(msg.openRunID))
		} else if msg.reload {
			cmds = append(cmds, m.loadOrchOverviewCmd())
		}
		if c := m.ensureSpinnerCmd(); c != nil {
			cmds = append(cmds, c)
		}
		return m, tea.Batch(cmds...)

	case stashesLoadedMsg:
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.threadID != "" && msg.threadID != m.threadID {
			return m, nil
		}
		m.stashesLoading = false
		if msg.err != nil {
			if m.overlay == OverlayStashPicker {
				m.overlay = OverlayNone
			}
			return m, m.showNotice("Git stashes failed: "+msg.err.Error(), true)
		}
		m.stashes = msg.stashes
		return m, nil

	case stashActionMsg:
		if msg.gen != 0 && msg.gen != m.openGen {
			return m, nil
		}
		if msg.threadID != "" && msg.threadID != m.threadID {
			return m, nil
		}
		if msg.err != nil {
			return m, m.showNotice("Git stash failed: "+msg.err.Error(), true)
		}
		if msg.toast != "" {
			m.setToast(msg.toast)
		}
		if m.overlay == OverlayStashPicker {
			return m, m.loadStashesCmd()
		}
		return m, nil

	case hostUpdateCheckMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.err != nil {
			return m, m.showNotice("Update check failed: "+msg.err.Error(), true)
		}
		info := msg.info
		m.hostUpdate = &info
		if info.UpdateAvailable {
			msgText := fmt.Sprintf("Host update available: %s -> %s (run /update apply)", info.CurrentVersion, info.LatestVersion)
			if m.threadID != "" {
				m.appendSystemMsg(msgText, false)
			}
			return m, m.showNotice(msgText, false)
		}
		m.setToast(fmt.Sprintf("Host %s is up to date (latest %s)", info.CurrentVersion, info.LatestVersion))
		return m, nil

	case hostUpdateApplyMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.err != nil {
			return m, m.showNotice("Host update failed: "+msg.err.Error(), true)
		}
		noteText := firstNonEmpty(msg.res.ReloadNote, fmt.Sprintf("Host updated %s -> %s", msg.res.CurrentVersion, msg.res.TargetVersion))
		if m.threadID != "" {
			m.appendSystemMsg(noteText, false)
		}
		m.toast = noteText
		return m, m.showNotice(noteText, false)

	case hostTestedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if m.hostTestingID == msg.hostID {
			m.hostTestingID = ""
		}
		if m.hostTestResults == nil {
			m.hostTestResults = make(map[string]remotehub.TestResult)
		}
		m.hostTestResults[msg.hostID] = msg.res
		if msg.res.OK {
			label := msg.hostID
			for _, h := range m.savedHosts {
				if h.ID == msg.hostID && strings.TrimSpace(h.Name) != "" {
					label = h.Name
					break
				}
			}
			ver := strings.TrimSpace(msg.res.RemoteVersion)
			if ver != "" {
				m.setToast(fmt.Sprintf("%s reachable (%dms · %s)", label, msg.res.LatencyMS, ver))
			} else {
				m.setToast(fmt.Sprintf("%s reachable (%dms)", label, msg.res.LatencyMS))
			}
		} else {
			m.setErrorToast(firstNonEmpty(msg.res.Error, "Host test failed"))
		}
		return m, nil

	case cloudStatusMsg:
		if msg.gen != 0 && msg.gen != m.cloudGen {
			return m, nil
		}
		m.cloudLoading = false
		st := msg.status
		m.cloudStatus = &st
		if st.SessionExpired {
			_ = m.reloadSavedHosts()
			m.setErrorToast(firstNonEmpty(st.HostsError, remotehub.ErrCloudUnauthorized.Error()))
			if m.activeHostID != "" && m.activeHostID != remotehub.LocalProfileID && m.hostStore != nil {
				if _, err := m.hostStore.Get(m.activeHostID); errors.Is(err, remotehub.ErrHostNotFound) {
					return m, m.switchHost(remotehub.LocalProfileID)
				}
			}
		} else if st.HostsError != "" {
			m.setErrorToast(st.HostsError)
		}
		return m, nil

	case cloudLoginPromptMsg:
		if msg.gen != 0 && msg.gen != m.cloudGen {
			return m, nil
		}
		if msg.err != nil {
			m.cancelPendingCloud()
			m.setErrorToast(msg.err.Error())
			return m, nil
		}
		m.cloudLoading = true
		m.cloudPendingKind = "login"
		m.cloudPendingCode = msg.started.UserCode
		m.cloudPendingURL = msg.started.VerificationURL
		m.ovSelected = 0
		if msg.browserOpened {
			m.setToast("Opened browser · confirm code " + msg.started.UserCode)
		} else {
			m.setToast("Open URL in browser · code " + msg.started.UserCode)
		}
		return m, m.pollCloudClientLoginCmd(msg.gen, msg.serverURL, msg.deviceLabel, msg.started)

	case cloudLoginDoneMsg:
		if msg.gen != 0 && msg.gen != m.cloudGen {
			return m, nil
		}
		m.cloudPendingCode = ""
		m.cloudPendingURL = ""
		m.cloudPendingKind = ""
		m.cloudLoading = false
		if m.cloudCancel != nil {
			m.cloudCancel()
			m.cloudCancel = nil
		}
		if msg.err != nil {
			if !errors.Is(msg.err, context.Canceled) {
				m.setErrorToast(msg.err.Error())
			}
			return m, nil
		}
		st := msg.status
		m.cloudStatus = &st
		_ = m.reloadSavedHosts()
		m.ovSelected = 0
		m.setToast("Signed in to Modex Cloud")
		if m.activeHostID != "" && m.activeHostID != remotehub.LocalProfileID && m.hostStore != nil {
			if _, err := m.hostStore.Get(m.activeHostID); errors.Is(err, remotehub.ErrHostNotFound) {
				return m, m.switchHost(remotehub.LocalProfileID)
			}
		}
		return m, nil

	case cloudHostLinkPromptMsg:
		if msg.gen != 0 && msg.gen != m.cloudGen {
			return m, nil
		}
		if msg.err != nil {
			m.cancelPendingCloud()
			m.setErrorToast(msg.err.Error())
			return m, nil
		}
		m.cloudLoading = true
		m.cloudPendingKind = "link"
		m.cloudPendingCode = msg.started.UserCode
		m.cloudPendingURL = msg.started.VerificationURL
		m.ovSelected = 0
		if msg.browserOpened {
			m.setToast("Opened browser · approve host code " + msg.started.UserCode)
		} else {
			m.setToast("Open URL in browser · host code " + msg.started.UserCode)
		}
		return m, m.pollCloudHostLinkCmd(msg)

	case cloudHostLinkDoneMsg:
		if msg.gen != 0 && msg.gen != m.cloudGen {
			return m, nil
		}
		m.cloudPendingCode = ""
		m.cloudPendingURL = ""
		m.cloudPendingKind = ""
		m.cloudLoading = false
		if m.cloudCancel != nil {
			m.cloudCancel()
			m.cloudCancel = nil
		}
		if msg.err != nil {
			if errors.Is(msg.err, relayclient.ErrAutoApproveUnauthorized) && msg.expectedToken != "" {
				if cs := m.ensureCloudStore(); cs != nil {
					cs.HandleExpiredIfTokenMatches(msg.expectedToken, m.hostStore)
				}
				_ = m.reloadSavedHosts()
				m.cloudStatus = &remotehub.PublicCloudStatus{
					DefaultServerURL: remotehub.DefaultCloudURL,
					Hosts:            []remotehub.RelayHostInfo{},
					SessionExpired:   true,
				}
				m.setErrorToast(remotehub.ErrCloudUnauthorized.Error())
				if m.activeHostID != "" && m.activeHostID != remotehub.LocalProfileID && m.hostStore != nil {
					if _, err := m.hostStore.Get(m.activeHostID); errors.Is(err, remotehub.ErrHostNotFound) {
						return m, m.switchHost(remotehub.LocalProfileID)
					}
				}
				return m, nil
			}
			if !errors.Is(msg.err, context.Canceled) {
				m.setErrorToast(msg.err.Error())
			}
			return m, nil
		}
		prefix := "Linked this computer"
		if msg.autoApproved {
			prefix = "Linked this computer (auto-approved)"
		}
		if len(msg.warnings) > 0 {
			m.setToast(prefix + ": " + firstNonEmpty(msg.hostName, msg.hostID) + " · " + msg.warnings[0])
		} else {
			m.setToast(prefix + ": " + firstNonEmpty(msg.hostName, msg.hostID))
		}
		return m, m.refreshCloudStatusCmd()

	case cloudLogoutDoneMsg:
		if msg.gen != 0 && msg.gen != m.cloudGen {
			return m, nil
		}
		m.cloudLoading = false
		if msg.err != nil {
			m.setErrorToast(msg.err.Error())
			return m, nil
		}
		var localRelay remotehub.LocalRelayLinkInfo
		if cs := m.ensureCloudStore(); cs != nil {
			localRelay = cs.InspectLocalRelay()
		}
		m.cloudStatus = &remotehub.PublicCloudStatus{
			DefaultServerURL: remotehub.DefaultCloudURL,
			Hosts:            []remotehub.RelayHostInfo{},
			LocalRelay:       localRelay,
		}
		_ = m.reloadSavedHosts()
		m.ovSelected = 0
		m.setToast("Signed out of Modex Cloud")
		for _, id := range msg.removed {
			if id == m.activeHostID {
				return m, m.switchHost(remotehub.LocalProfileID)
			}
		}
		return m, nil

	case remoteAttachmentsUploadedMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.err != nil {
			m.setErrorToast(msg.err.Error())
			return m, nil
		}
		m.addAttachments(msg.items)
		return m, nil

	case clipboardPasteMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.err != nil {
			m.setErrorToast(msg.err.Error())
			return m, nil
		}
		if len(msg.attachments) > 0 {
			if m.isRemoteHost() {
				m.setToast("Uploading attachment to " + m.activeHostName + "…")
				return m, m.uploadRemoteAttachmentsCmd(m.hostGen, msg.attachments)
			}
			m.addAttachments(msg.attachments)
			return m, nil
		}
		if msg.text != "" {
			m.comp.Insert(msg.text)
			m.refreshSlashMatches()
		} else {
			m.setToast("Clipboard is empty")
		}
		return m, nil

	case decisionAckMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.err != nil {
			errMsg := "Decision response failed: " + msg.err.Error()
			if m.activeOrchRunID != "" {
				return m, m.showNotice(errMsg, true)
			}
			m.appendSystemMsg(errMsg, true)
			return m, nil
		}
		m.removeDecision(msg.decisionID)
		return m, nil

	case hubEventMsg:
		if msg.hostGen != 0 && msg.hostGen != m.hostGen {
			return m, nil
		}
		if msg.ev.Seq > m.cursor {
			m.cursor = msg.ev.Seq
		}
		cmd := m.handleHubEvent(msg.ev)
		return m, tea.Batch(listenHubCmd(m.hub, m.hostGen), cmd)

	case tea.MouseMsg:
		if (msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown) && msg.Action != tea.MouseActionRelease {
			up := msg.Button == tea.MouseButtonWheelUp
			if m.overlay == OverlayFileViewer {
				viewH := fileViewerVisibleCodeRows(m.height, m.fileViewerTruncated)
				maxScroll := max(0, len(m.fileViewerLines)-viewH)
				if up {
					m.fileViewerScroll = max(0, m.fileViewerScroll-3)
				} else {
					m.fileViewerScroll = min(maxScroll, m.fileViewerScroll+3)
				}
				return m, nil
			}
			if m.overlay != OverlayNone {
				if items := m.activeOverlayOptions(); len(items) > 0 {
					if up && m.ovSelected > 0 {
						m.ovSelected--
					} else if !up && m.ovSelected < len(items)-1 {
						m.ovSelected++
					}
					if m.overlay == OverlayTheme || m.overlay == OverlayAccent {
						m.previewSelectedThemeOrAccent()
					}
				}
				return m, nil
			}
			if up {
				m.scrollOffset += 3
				if cmd := m.maybeLoadOlderHistory(); cmd != nil {
					return m, cmd
				}
			} else {
				m.scrollOffset = max(0, m.scrollOffset-3)
			}
			return m, nil
		}
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.overlay == OverlayNone && (m.threadID != "" || m.activeOrchRunID != "") {
			mainStart := m.lastSideW
			if m.isSidebarRight() {
				mainStart = 0
			}
			if msg.X >= mainStart && msg.X < mainStart+m.lastMainW {
				if m.threadID != "" {
					relX := msg.X - mainStart - 2
					if hits := m.linkHitRows[msg.Y]; len(hits) > 0 {
						for _, h := range hits {
							if relX >= h.colStart && relX < h.colEnd {
								if h.link.WebURL != "" {
									return m, m.openWebURLCmd(h.link.WebURL)
								}
								ws := m.resolveFileLinkWorkspace(h.link)
								if ws == "" {
									return m, m.showNotice("Open a workspace first to view files", true)
								}
								return m, m.startFileViewerAtLine(ws, h.link.Path, h.link.LineStart, h.link.LineEnd, false)
							}
						}
					}
				}
				if (m.threadID != "" && m.detail == DetailTech) || m.activeOrchRunID != "" {
					if key, ok := m.stepHitRows[msg.Y]; ok && key != "" {
						if m.activeOrchRunID != "" {
							m.orchExpandedSteps[key] = !m.orchStepExpanded(key)
						} else {
							m.expandedSteps[key] = !m.expandedSteps[key]
						}
					}
				}
			}
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) applyOpenedThread(msg threadOpenedMsg) tea.Cmd {
	if m.threadID != "" && len(m.messages) > 0 {
		m.cacheThreadMessages(m.threadID, m.messages)
	}
	prevEntry := m.currentSessionEntry()
	m.pendingResume = false
	m.resetTransientChatState()
	m.clearStreamPacer()
	m.clearThreadLoading()
	m.clearNotice()
	isChild := m.isOrchChildThread(msg.threadID)
	m.activeOrchRunID = ""
	m.orchLoadingRunID = ""
	m.orchReplanMode = false
	m.orchOpenGen++
	m.modeReqGen++
	m.optionReqGen++
	clear(m.orchExpandedSteps)
	m.hasOpenedThread = true
	m.orchChainStep = 0
	m.txCache.reset()
	clear(m.expandedSteps)
	clear(m.stepHitRows)
	clear(m.linkHitRows)
	m.prevTotalLines = 0
	m.userSetModel = false
	m.userSetMode = false
	m.userSetEffort = false
	m.orchChainStep = 0
	m.qIdx = 0
	m.qInput = ""
	m.qAnswers = nil
	if msg.threadID != m.threadID {
		m.attachments = nil
	}
	m.threadID = msg.threadID
	m.agentID = msg.agent
	m.workspace = msg.workspace
	if msg.workspace != "" && (!isChild || m.repoWorkspace == "") {
		m.repoWorkspace = msg.workspace
	}
	m.modelID = msg.model
	m.mode = msg.mode
	m.effort = msg.effort
	m.availableModes = slices.Clone(msg.availableModes)
	m.modeOptions = slices.Clone(msg.modeOptions)
	m.thoughtOptions = slices.Clone(msg.thoughtOptions)
	m.plannerOption = msg.plannerOption
	m.executorOption = msg.executorOption
	m.permissionProfile = msg.permissionProfile
	m.permissionSandbox = msg.permissionSandbox
	m.approvalPolicy = msg.approvalPolicy
	m.approvalsReviewer = msg.approvalsReviewer
	m.permissionProfiles = nil
	m.historyCursor = msg.historyCursor
	m.promptAnchor = msg.promptAnchor
	m.promptIndex = slices.Clone(msg.promptIndex)
	m.loadingOlder = false
	m.planMode = strings.EqualFold(msg.mode, "plan")
	settleHistoricalRunningTools(msg.messages, msg.activeTurn != "")
	m.messages = msg.messages
	m.cacheThreadMessages(msg.threadID, msg.messages)
	m.subagents = slices.Clone(msg.subagents)
	m.activeTurn = msg.activeTurn
	m.pendingTurn = false
	m.stoppingTurn = false
	m.historySeq = msg.historySeq
	m.models = msg.models
	m.modelsLoading = false
	m.slashCmds = msg.slashCmds
	m.scrollOffset = 0
	if wantJump := strings.TrimSpace(m.pendingJumpMsgID); wantJump != "" {
		jumpThread := strings.TrimSpace(m.pendingJumpThreadID)
		m.pendingJumpMsgID = ""
		m.pendingJumpThreadID = ""
		if jumpThread == "" || jumpThread == msg.threadID {
			for i := range m.messages {
				if m.messages[i].ID == wantJump || fmt.Sprintf("msg-%d", i) == wantJump {
					m.jumpToPromptMessage(i)
					break
				}
			}
		}
	}
	m.usage = quotaFromUsageWithoutContext(m.usageCache[msg.agent])
	m.usageLoading = false
	m.usageErr = ""
	m.stashes = nil
	m.confirmAction = nil
	m.lastBlockedThreadID = ""
	m.lastBlockedAgent = ""
	m.lastBlockedWorkspace = ""
	if len(msg.models) > 0 && msg.agent != "" {
		m.modelsCache[msg.agent] = slices.Clone(msg.models)
	}
	if len(msg.slashCmds) > 0 && msg.agent != "" {
		m.slashCache[slashCacheKey(msg.agent, msg.workspace)] = slices.Clone(msg.slashCmds)
	}
	clear(m.streamed)
	clear(m.overlap)
	clear(m.historyUsers)
	clear(m.historyAsst)
	clear(m.historyTools)
	for _, cm := range msg.messages {
		if cm.ID != "" && cm.Role == "user" {
			m.historyUsers[cm.ID] = true
		}
		if cm.ID != "" && cm.Role == "assistant" {
			m.historyAsst[cm.ID] = cm.Text
		}
		for _, tl := range cm.Tools {
			if tl.ID != "" {
				m.historyTools[tl.ID] = true
			}
		}
	}
	if m.activeTurn != "" && len(m.messages) > 0 && m.messages[len(m.messages)-1].Role == "assistant" {
		m.messages[len(m.messages)-1].Streaming = true
		m.messages[len(m.messages)-1].Rev++
	}
	for _, d := range msg.decisions {
		if !m.knownDecs[d.ID] {
			m.knownDecs[d.ID] = true
			m.allDecisions = append(m.allDecisions, d)
		}
	}
	m.syncVisibleDecisions()

	var cmds []tea.Cmd
	if m.activeTurn != "" {
		if !msg.activeTurnStartedAt.IsZero() {
			m.turnStartedAt = msg.activeTurnStartedAt
		} else if m.turnStartedAt.IsZero() {
			m.turnStartedAt = time.Now()
		}
		if c := m.ensureSpinnerCmd(); c != nil {
			cmds = append(cmds, c)
		}
	} else if !m.isBusy() {
		m.turnStartedAt = time.Time{}
		m.stopSpinner()
	}

	ag := m.findAgent(msg.agent)
	needStatus := m.threadID != "" && (ag.HasCapability("session_status") || ag.HasCapability("context_usage") || m.modelID == "" || m.mode == "")
	needModels := len(m.models) == 0 && msg.agent != ""
	needCommands := m.threadID != "" && ag.HasCapability("slash_commands") && len(m.slashCmds) == 0
	needPerms := m.threadID != "" && ag.HasCapability("permission_profiles")
	if needStatus || needModels || needCommands || needPerms {
		if hcmd := m.hydrateThreadMetaCmd(m.openGen, ag, m.threadID, m.workspace, needStatus, needModels, needCommands); hcmd != nil {
			cmds = append(cmds, hcmd)
		}
	}
	if curr := m.currentSessionEntry(); curr != nil {
		if prevEntry != nil && !prevEntry.sameTarget(*curr) {
			cp := *prevEntry
			m.lastExitedSession = &cp
			if m.lastExitedByHost != nil {
				m.lastExitedByHost[m.notifHostKey()] = &cp
			}
		}
		if scmd := m.persistLastSessionCmd(curr); scmd != nil {
			cmds = append(cmds, scmd)
		}
	}
	return tea.Batch(cmds...)
}
