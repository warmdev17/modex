package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/hubclient"
)

func (m *Model) bootstrapCmd() tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
	isRemote := m.isRemoteHost()
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	m.bootstrapGen++
	gen := m.bootstrapGen
	sessionsGen := m.sessionsRefreshGen
	return func() tea.Msg {
		bctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		msg := fetchBootstrapForHost(bctx, hub, ws, isRemote)
		msg.hostGen = hostGen
		msg.gen = gen
		msg.sessionsGen = sessionsGen
		return msg
	}
}

func (m *Model) loadAgentsFastCmd() tea.Cmd {
	hub := m.hub
	ws := m.orchWorkspace()
	isRemote := m.isRemoteHost()
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	m.agentsLoading = true
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		params := map[string]any{}
		if !isRemote || ws != "" {
			params["workspace"] = ws
		}
		raw, err := hub.Call(actx, "agents/list", params)
		if err != nil {
			return agentsLoadedMsg{hostGen: hostGen, err: err}
		}
		return agentsLoadedMsg{hostGen: hostGen, agents: parseAgentsList(raw)}
	}
}

func (m *Model) loadModelsCmd(agentID string) tea.Cmd {
	hub := m.hub
	ws := m.workspace
	isRemote := m.isRemoteHost()
	hostGen := m.hostGen
	ctx := m.ctx
	gen := m.openGen
	if hub == nil || strings.TrimSpace(agentID) == "" {
		return nil
	}
	m.modelsLoading = true
	return func() tea.Msg {
		mctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		params := map[string]any{"agent": agentID}
		if !isRemote || ws != "" {
			params["workspace"] = ws
		}
		raw, err := hub.Call(mctx, "models/list", params)
		if err != nil {
			return modelsLoadedMsg{hostGen: hostGen, gen: gen, agent: agentID, err: err}
		}
		return modelsLoadedMsg{hostGen: hostGen, gen: gen, agent: agentID, models: parseModelsList(raw)}
	}
}

func (m *Model) startThreadAndSendCmd(agent AgentInfo, workspace, reqModel, reqMode, text string, atts []AttachmentItem) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	m.openGen++
	m.forking = false
	gen := m.openGen
	m.pendingBootstrapOpen = false
	m.pendingResume = false
	if workspace == "" {
		workspace = m.workspace
	}
	cachedModels := slices.Clone(m.modelsCache[agent.ID])
	cachedSlash := slices.Clone(m.slashCache[slashCacheKey(agent.ID, workspace)])
	reqEffort := strings.TrimSpace(m.effort)
	userDef := m.userDefaultChoiceFor(agent.ID)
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
		if startModel == "" && userDef.Model != "" {
			if len(loadedModels) == 0 && agent.HasCapability("requires_start_model") {
				if rawModels, merr := hub.Call(sctx, "models/list", map[string]any{"agent": agent.ID, "workspace": workspace}); merr == nil {
					loadedModels = parseModelsList(rawModels)
				}
			}
			if len(loadedModels) == 0 {
				startModel = userDef.Model
			} else {
				for _, md := range loadedModels {
					if md.ID == userDef.Model {
						startModel = userDef.Model
						break
					}
				}
			}
		}
		if startModel == "" && agent.HasCapability("requires_start_model") {
			if len(loadedModels) == 0 {
				if rawModels, merr := hub.Call(sctx, "models/list", map[string]any{"agent": agent.ID, "workspace": workspace}); merr == nil {
					loadedModels = parseModelsList(rawModels)
				}
			}
			startModel = defaultModelID(loadedModels)
		}
		startEffort := reqEffort
		if startEffort == "" && userDef.Effort != "" && startModel == userDef.Model {
			startEffort = userDef.Effort
		}
		startParams := map[string]any{"agent": agent.ID, "workspace": workspace}
		if startModel != "" {
			startParams["model"] = startModel
		}
		supportsStartOpts := agent.HasCapability("start_options") && agent.HasCapability("session_options")
		if supportsStartOpts {
			if startEffort != "" {
				startParams["effort"] = startEffort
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
		effEffort := firstNonEmpty(started.Effort, startEffort)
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
	m.forking = false
	gen := m.openGen
	m.pendingBootstrapOpen = false
	m.pendingResume = false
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
	var reqModel, reqEffort string
	if startNew {
		userDef := m.userDefaultChoiceFor(agent.ID)
		reqModel = userDef.Model
		reqEffort = userDef.Effort
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		res := openThreadStage1WithEffort(octx, hub, agent, threadID, ws, startNew, reqModel, reqEffort, "", cachedModels, cachedSlash, nil)
		res.gen = gen
		return res
	}
}

func (m *Model) hydrateThreadMetaCmd(gen uint64, agent AgentInfo, threadID, ws string, needStatus, needModels, needCommands bool) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	needPerms := threadID != "" && agent.HasCapability("permission_profiles")
	if hub == nil || (!needStatus && !needModels && !needCommands && !needPerms) {
		return nil
	}
	if ws == "" {
		ws = m.workspace
	}
	return func() tea.Msg {
		hctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		res := hydrateThreadMeta(hctx, hub, agent, threadID, ws, needStatus, needModels, needCommands)
		res.hostGen = hostGen
		res.gen = gen
		return res
	}
}

func (m *Model) refreshUsageCmd(forceReload bool) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	gen := m.openGen
	tid := m.threadID
	agentID := m.agentID
	ws := m.workspace
	targetWS := ws
	ctx := m.ctx
	if hub == nil {
		if forceReload {
			return func() tea.Msg {
				return usageLoadedMsg{hostGen: hostGen, gen: gen, threadID: tid, agent: agentID, err: errHubReconnecting}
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
				return usageLoadedMsg{hostGen: hostGen, gen: gen, threadID: tid, agent: agentID, err: errors.New("open or start a chat first to inspect live usage limits")}
			}
		}
		return nil
	}
	return func() tea.Msg {
		uctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		raw, err := fetchThreadStatus(uctx, hub, targetID, targetWS, forceReload, ownedOpenThread)
		if err != nil {
			return usageLoadedMsg{hostGen: hostGen, gen: gen, threadID: tid, agent: agentID, err: err}
		}
		_, _, _, usage := parseThreadStatus(raw)
		return usageLoadedMsg{hostGen: hostGen, gen: gen, threadID: tid, agent: agentID, usage: usage}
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
		if strings.TrimSpace(f.Name) == "" || !isHostAbsPath(f.Path) || len(f.Path) > 32768 || strings.ContainsAny(f.Path, "\r\n\x00") {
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
	hostGen := m.hostGen
	stateDir := m.opts.StateDir
	ws := m.workspace
	if m.isRemoteHost() {
		ws = m.localWorkspace
	}
	ctx := m.ctx
	return func() tea.Msg {
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		atts, text, err := fn(pctx, stateDir, ws)
		return clipboardPasteMsg{hostGen: hostGen, attachments: atts, text: text, err: err}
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
	m.modeReqGen++
	gen := m.modeReqGen
	if hub == nil {
		return func() tea.Msg {
			return modeUpdatedMsg{gen: gen, threadID: tid, prevMode: prevMode, hasPrevMode: true, mode: targetMode, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		mctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if ag.HasCapability("session_options") {
			_, err := hub.Call(mctx, "threads/options/set", map[string]any{"thread_id": tid, "workspace": ws, "id": "mode", "value": targetMode})
			return modeUpdatedMsg{gen: gen, threadID: tid, prevMode: prevMode, hasPrevMode: true, mode: targetMode, err: err}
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
		return modeUpdatedMsg{gen: gen, threadID: tid, prevMode: prevMode, hasPrevMode: true, mode: targetMode, err: err}
	}
}

func (m *Model) setOptionCmd(optionID, prevValue, value, label string) tea.Cmd {
	hub := m.hub
	tid := m.threadID
	ws := m.workspace
	ctx := m.ctx
	m.optionReqGen++
	gen := m.optionReqGen
	if hub == nil {
		return func() tea.Msg {
			return optionUpdatedMsg{
				gen:       gen,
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
				gen:       gen,
				threadID:  tid,
				optionID:  optionID,
				prevValue: prevValue,
				value:     value,
				label:     label,
				err:       err,
			}
		}
		return optionUpdatedMsg{
			gen:        gen,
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
			"thread_id":            tid,
			"workspace":            ws,
			"include_turns":        true,
			"include_prompt_index": true,
			"cursor":               cursor,
			"limit":                defaultHistoryReadLimit,
		})
		if err != nil {
			return olderHistoryLoadedMsg{gen: gen, threadID: tid, err: err}
		}
		var hist historyWirePayload
		if json.Unmarshal(raw, &hist) != nil {
			return olderHistoryLoadedMsg{gen: gen, threadID: tid, err: errors.New("invalid threads/read response")}
		}
		msgs, rawMsgs, finalCursor, anchor := backfillHistoryPagesWithRaw(rctx, hub, tid, ws, hist.Messages, hist.NextCursor, hist.PromptAnchor, cursor)
		return olderHistoryLoadedMsg{
			gen:          gen,
			threadID:     tid,
			messages:     msgs,
			subagents:    extractSubagentsFromHistory(rawMsgs, "", true),
			nextCursor:   finalCursor,
			promptAnchor: anchor,
			promptIndex:  hist.PromptIndex,
		}
	}
}

func (m *Model) loadPermissionsCmd(applyProfile string) tea.Cmd {
	m.permissionsLoading = true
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
	hostGen := m.hostGen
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
			return workspaceFilesMsg{hostGen: hostGen, query: query, err: err}
		}
		return workspaceFilesMsg{hostGen: hostGen, query: query, files: parseWorkspaceFiles(raw)}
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
	hostGen := m.hostGen
	ws := m.orchWorkspace()
	isRemote := m.isRemoteHost()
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
		return sessionsRefreshedMsg{hostGen: hostGen, gen: gen, sessions: fetchSessionsForHost(sctx, hub, agents, ws, isRemote)}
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
	if m.lastExitedSession != nil && strings.TrimSpace(m.lastExitedSession.ThreadID) == tid {
		m.lastExitedSession.Title = title
	}
	if m.lastExitedByHost != nil {
		if prev := m.lastExitedByHost[m.notifHostKey()]; prev != nil && strings.TrimSpace(prev.ThreadID) == tid {
			prev.Title = title
		}
	}
	for i := range m.sessions {
		if m.sessions[i].ID == tid {
			m.sessions[i].Title = title
			m.sessionsRefreshGen++
			return true
		}
	}
	return false
}

func (m *Model) renameSessionCmd(threadID, ws, newName string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	tid := strings.TrimSpace(threadID)
	cleanName := strings.TrimSpace(newName)
	if tid == "" || cleanName == "" {
		return nil
	}
	if strings.TrimSpace(ws) == "" {
		ws = firstNonEmpty(m.workspaceForThread(tid), m.workspace)
	}
	if hub == nil {
		return func() tea.Msg {
			return sessionActionMsg{hostGen: hostGen, action: "rename", threadID: tid, newTitle: cleanName, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		params := map[string]any{"thread_id": tid, "name": cleanName}
		if ws != "" {
			params["workspace"] = ws
		}
		if _, err := hub.Call(rctx, "threads/rename", params); err != nil {
			return sessionActionMsg{hostGen: hostGen, action: "rename", threadID: tid, newTitle: cleanName, err: err}
		}
		return sessionActionMsg{hostGen: hostGen, action: "rename", threadID: tid, newTitle: cleanName}
	}
}

func (m *Model) deleteSessionCmd(threadID, ws string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	tid := strings.TrimSpace(threadID)
	if tid == "" {
		return nil
	}
	if strings.TrimSpace(ws) == "" {
		ws = firstNonEmpty(m.workspaceForThread(tid), m.workspace)
	}
	if hub == nil {
		return func() tea.Msg {
			return sessionActionMsg{hostGen: hostGen, action: "delete", threadID: tid, err: errHubReconnecting}
		}
	}
	if m.localDeletingThreads == nil {
		m.localDeletingThreads = make(map[string]bool)
	}
	m.localDeletingThreads[tid] = true
	return func() tea.Msg {
		dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		params := map[string]any{"thread_id": tid, "confirm": true}
		if ws != "" {
			params["workspace"] = ws
		}
		if _, err := hub.Call(dctx, "threads/delete", params); err != nil {
			return sessionActionMsg{hostGen: hostGen, action: "delete", threadID: tid, err: err}
		}
		return sessionActionMsg{hostGen: hostGen, action: "delete", threadID: tid}
	}
}

func (m *Model) pruneLocalSessions(ids []string) {
	if len(ids) == 0 {
		return
	}
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		if clean := strings.TrimSpace(id); clean != "" {
			drop[clean] = true
		}
	}
	if len(drop) == 0 {
		return
	}
	m.sessionsRefreshGen++
	if len(m.sessions) > 0 {
		kept := make([]SessionItem, 0, len(m.sessions))
		for _, s := range m.sessions {
			if !drop[s.ID] {
				kept = append(kept, s)
			}
		}
		m.sessions = kept
		m.clampSessionOverlaySelection()
	}
	for id := range drop {
		delete(m.threadMessagesCache, id)
	}
	_ = m.pruneBookmarksForThreads(ids)
	if m.lastExitedSession != nil && drop[strings.TrimSpace(m.lastExitedSession.ThreadID)] {
		m.lastExitedSession = nil
	}
	if m.lastExitedByHost != nil {
		hostKey := m.notifHostKey()
		if prev := m.lastExitedByHost[hostKey]; prev != nil && drop[strings.TrimSpace(prev.ThreadID)] {
			delete(m.lastExitedByHost, hostKey)
		}
	}
	if !m.isRemoteHost() && m.opts.StateDir != "" {
		_ = clearLastSessionForIDs(m.opts.StateDir, ids)
	}
}

func (m *Model) bumpSessionIfPresent(tid string) {
	now := time.Now().UnixMilli()
	for i := range m.sessions {
		if m.sessions[i].ID == tid {
			item := m.sessions[i]
			item.UpdatedAt = now
			copy(m.sessions[1:i+1], m.sessions[0:i])
			m.sessions[0] = item
			m.sessionsRefreshGen++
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
	hostGen := m.hostGen
	ws := m.orchWorkspace()
	isRemote := m.isRemoteHost()
	ctx := m.ctx
	if hub == nil {
		return nil
	}
	m.bootstrapGen++
	gen := m.bootstrapGen
	sessionsGen := m.sessionsRefreshGen
	return func() tea.Msg {
		bctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		msg := fetchBootstrapForHost(bctx, hub, ws, isRemote)
		msg.hostGen = hostGen
		msg.gen = gen
		msg.sessionsGen = sessionsGen
		return msg
	}
}

func (m *Model) respondDecisionCmd(decisionID string, result map[string]any) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return decisionAckMsg{hostGen: hostGen, decisionID: decisionID, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err := hub.Call(dctx, "decision/respond", map[string]any{"decision_id": decisionID, "result": result})
		return decisionAckMsg{hostGen: hostGen, decisionID: decisionID, err: err}
	}
}
