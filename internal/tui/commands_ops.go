package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) loadAccountsCmd(refresh bool) tea.Cmd {
	m.accountsLoading = true
	hub := m.hub
	hostGen := m.hostGen
	ws := m.workspace
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountsLoadedMsg{hostGen: hostGen, err: errHubReconnecting} }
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
			return accountsLoadedMsg{hostGen: hostGen, err: err}
		}
		return accountsLoadedMsg{hostGen: hostGen, summaries: parseAccountSummaries(raw)}
	}
}

func (m *Model) switchAccountCmd(agentID, accountID, integration string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{hostGen: hostGen, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		params := map[string]any{"agent": agentID, "account_id": accountID}
		if integration != "" {
			params["integration"] = integration
		}
		if _, err := hub.Call(actx, "accounts/switch", params); err != nil {
			return accountActionMsg{hostGen: hostGen, err: err}
		}
		return accountActionMsg{
			hostGen:       hostGen,
			toast:         fmt.Sprintf("Switched %s account to %s", agentID, accountID),
			refreshAgents: true,
		}
	}
}

func (m *Model) createAccountCmd(agentID, label string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{hostGen: hostGen, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, err := hub.Call(actx, "accounts/create", map[string]any{"agent": agentID, "label": label}); err != nil {
			return accountActionMsg{hostGen: hostGen, err: err}
		}
		return accountActionMsg{
			hostGen:       hostGen,
			toast:         fmt.Sprintf("Created %s profile %q", agentID, label),
			refreshAgents: true,
		}
	}
}

func (m *Model) deleteAccountCmd(agentID, accountID string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{hostGen: hostGen, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		actx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if _, err := hub.Call(actx, "accounts/delete", map[string]any{"agent": agentID, "account_id": accountID}); err != nil {
			return accountActionMsg{hostGen: hostGen, err: err}
		}
		return accountActionMsg{
			hostGen:       hostGen,
			toast:         fmt.Sprintf("Deleted %s account %s", agentID, accountID),
			refreshAgents: true,
		}
	}
}

func (m *Model) startAccountLoginCmd(agentID, accountID string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{hostGen: hostGen, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		raw, err := hub.Call(lctx, "accounts/login/start", map[string]any{"agent": agentID, "account_id": accountID})
		if err != nil {
			return accountActionMsg{hostGen: hostGen, err: err}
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
		return accountActionMsg{hostGen: hostGen, toast: toast, refreshAgents: refresh, login: info, clearLogin: clearLogin}
	}
}

func (m *Model) cancelAccountLoginCmd(loginID string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return accountActionMsg{hostGen: hostGen, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := hub.Call(lctx, "accounts/login/cancel", map[string]any{"login_id": loginID}); err != nil {
			return accountActionMsg{hostGen: hostGen, err: err}
		}
		return accountActionMsg{hostGen: hostGen, toast: "Cancelled account sign-in", clearLogin: true}
	}
}

func (m *Model) loadOrchOverviewCmd() tea.Cmd {
	m.orchOverviewLoading = true
	hub := m.hub
	hostGen := m.hostGen
	ws := m.orchWorkspace()
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return orchLoadedMsg{hostGen: hostGen, err: errHubReconnecting} }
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
			return orchLoadedMsg{hostGen: hostGen, err: cfgErr}
		}
		runsRaw, runsErr := hub.Call(octx, "orchestrator/run/list", params)
		if runsErr != nil {
			return orchLoadedMsg{hostGen: hostGen, cfg: parseOrchConfig(cfgRaw), err: runsErr}
		}
		return orchLoadedMsg{
			hostGen: hostGen,
			cfg:     parseOrchConfig(cfgRaw),
			runs:    parseOrchRuns(runsRaw),
		}
	}
}

func (m *Model) setOrchAutoCmd() tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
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
		return func() tea.Msg { return orchActionMsg{hostGen: hostGen, err: errHubReconnecting} }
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
			return orchActionMsg{hostGen: hostGen, err: err}
		}
		return orchActionMsg{hostGen: hostGen, toast: "Orchestrator roles reset to Auto defaults", reload: true}
	}
}

func (m *Model) setOrchRoleCmd(role, agent, model string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ws := m.orchWorkspace()
	ctx := m.ctx
	curCfg := m.orchConfig
	roleKey := strings.ToLower(strings.TrimSpace(role))
	switch roleKey {
	case "planner", "implementer", "reviewer", "deployer":
	default:
		return func() tea.Msg {
			return orchActionMsg{hostGen: hostGen, err: errors.New("role must be planner, implementer, reviewer, or deployer")}
		}
	}
	if hub == nil {
		return func() tea.Msg { return orchActionMsg{hostGen: hostGen, err: errHubReconnecting} }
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
				return orchActionMsg{hostGen: hostGen, err: fmt.Errorf("failed reading current orchestrator config: %w", gerr)}
			}
			parsed := parseOrchConfig(raw)
			if parsed == nil {
				return orchActionMsg{hostGen: hostGen, err: errors.New("invalid current orchestrator config response")}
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
			return orchActionMsg{hostGen: hostGen, err: err}
		}
		label := cleanAgent
		if label == "" {
			label = "auto"
		}
		return orchActionMsg{hostGen: hostGen, toast: fmt.Sprintf("Set %s role to %s", roleKey, label), reload: true}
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
		return func() tea.Msg {
			return orchRunLoadedMsg{gen: gen, runID: cleanID, err: errors.New("run_id is required")}
		}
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
	hostGen := m.hostGen
	ws := m.orchWorkspace()
	tid := m.threadID
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return orchActionMsg{hostGen: hostGen, err: errHubReconnecting} }
	}
	if ws == "" {
		return func() tea.Msg { return orchActionMsg{hostGen: hostGen, err: errors.New("workspace required to launch orchestrator")} }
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
			return orchActionMsg{hostGen: hostGen, err: err}
		}
		run := parseOrchRunSingle(raw)
		openID := ""
		if run != nil {
			openID = run.ID
		}
		return orchActionMsg{hostGen: hostGen, toast: "Orchestrator run started", reload: true, openRunID: openID, run: run}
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
	hostGen := m.hostGen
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
		res := callOrchRunMutation(ctx, hub, method, params, "Orchestrator updated: "+method)
		res.hostGen = hostGen
		return res
	}
}

func (m *Model) orchRunDeleteCmd(runID string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	cleanRunID := strings.TrimSpace(runID)
	if hub == nil {
		return func() tea.Msg { return orchActionMsg{hostGen: hostGen, err: errHubReconnecting} }
	}
	if cleanRunID == "" {
		return func() tea.Msg { return orchActionMsg{hostGen: hostGen, err: errors.New("run_id is required")} }
	}
	return func() tea.Msg {
		octx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, err := hub.Call(octx, "orchestrator/run/delete", map[string]any{"run_id": cleanRunID}); err != nil {
			return orchActionMsg{hostGen: hostGen, err: err}
		}
		return orchActionMsg{
			hostGen:      hostGen,
			toast:        "Deleted orchestrator run " + cleanRunID,
			deletedRunID: cleanRunID,
			reload:       true,
		}
	}
}

func (m *Model) orchRunFollowUpCmd(runID, message string, replan bool) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	cleanRunID := strings.TrimSpace(runID)
	cleanMsg := strings.TrimSpace(message)
	if hub == nil {
		return func() tea.Msg { return orchActionMsg{hostGen: hostGen, restoreDraft: cleanMsg, err: errHubReconnecting} }
	}
	if cleanRunID == "" || cleanMsg == "" {
		return func() tea.Msg { return orchActionMsg{hostGen: hostGen, err: errors.New("run_id and follow-up message are required")} }
	}
	return func() tea.Msg {
		res := callOrchRunMutation(ctx, hub, "orchestrator/run/followup", map[string]any{
			"run_id":  cleanRunID,
			"message": cleanMsg,
			"replan":  replan,
		}, "Follow-up sent to "+cleanRunID)
		res.hostGen = hostGen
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
	m.stashesLoading = true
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
	m.forking = false
	gen := m.openGen
	m.pendingBootstrapOpen = false
	m.pendingResume = false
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
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return hostUpdateCheckMsg{hostGen: hostGen, err: errHubReconnecting} }
	}
	return func() tea.Msg {
		uctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		raw, err := hub.Call(uctx, "host/update/check", map[string]any{})
		if err != nil {
			return hostUpdateCheckMsg{hostGen: hostGen, err: err}
		}
		info, perr := parseHostUpdateInfo(raw)
		return hostUpdateCheckMsg{hostGen: hostGen, info: info, err: perr}
	}
}

func (m *Model) applyHostUpdateCmd(targetVersion string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg { return hostUpdateApplyMsg{hostGen: hostGen, err: errHubReconnecting} }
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
			return hostUpdateApplyMsg{hostGen: hostGen, err: err}
		}
		res, perr := parseHostUpdateApplyInfo(raw)
		return hostUpdateApplyMsg{hostGen: hostGen, res: res, err: perr}
	}
}
