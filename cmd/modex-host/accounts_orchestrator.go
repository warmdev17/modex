package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/accounts"
	"github.com/warmdev/modex/internal/antigravity"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/claude"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/orchestrator"
	"github.com/warmdev/modex/internal/runtime"
)

type hostRuntimeOptions struct {
	CodexBinary         string
	DefaultCodexHome    string
	ProbeCodexReadiness bool
	SwitchCodexHome     func(context.Context, string) error
	CodexHasPendingAll   func() bool
	OnDrainGateReady     func(*drainController)
	DynamicExcludedPorts func() []int
	LookPath             accounts.LookPathFunc
	RunCommand          accounts.CommandRunner
	StartDeviceAuth     accounts.DeviceAuthStarter
}

type accountsOrchestratorHost struct {
	stateDir string
	cwd      string
	reg      *runtime.Registry
	accounts *accounts.Manager
	orch     *orchestrator.Store
	runStore *orchestrator.RunStore
	runner   *orchestrator.Runner
	tap      *orchEventTap
	exec     *hostStepExecutor
	agy      *antigravity.Router
	cc       *claude.Router
	oc       *opencode.Router
	emit     func(string, any)
	initErr  error

	srvMu      sync.RWMutex
	convs      *conversation.Store
	coord      *execution.Coordinator
	hasPending func(string) bool
	enricher   *notificationContextEnricher
	getRawEmit func() func(string, json.RawMessage)
}

func savedActiveProfileDir(stateDir, runtimeID string) (string, bool) {
	store, err := accounts.Open(stateDir)
	if err != nil {
		return "", false
	}
	dir, err := store.ActiveProfileDir(runtimeID)
	if err != nil || dir == "" {
		return "", false
	}
	return dir, true
}

func newAccountsOrchestratorHost(
	stateDir string,
	opts *hostRuntimeOptions,
	cwd string,
	claudeBin string,
	opencodeBin string,
	reg *runtime.Registry,
	agy *antigravity.Router,
	cc *claude.Router,
	oc *opencode.Router,
	emit func(string, any),
) *accountsOrchestratorHost {
	if stateDir == "" {
		return nil
	}
	accStore, err := accounts.Open(stateDir)
	if err != nil {
		return &accountsOrchestratorHost{initErr: errors.New("account store unavailable")}
	}
	orchStore, err := orchestrator.Open(stateDir)
	if err != nil {
		return &accountsOrchestratorHost{initErr: errors.New("orchestrator config store unavailable")}
	}
	runStore, err := orchestrator.OpenRunStore(stateDir)
	if err != nil {
		return &accountsOrchestratorHost{initErr: errors.New("orchestrator runs store unavailable")}
	}
	codexBin := "codex"
	defaultCodexHome := ""
	var lookPath accounts.LookPathFunc
	var runCmd accounts.CommandRunner
	var deviceStarter accounts.DeviceAuthStarter
	var switchCodex func(context.Context, string) error
	if opts != nil {
		if opts.CodexBinary != "" {
			codexBin = opts.CodexBinary
		}
		defaultCodexHome = opts.DefaultCodexHome
		lookPath = opts.LookPath
		runCmd = opts.RunCommand
		deviceStarter = opts.StartDeviceAuth
		switchCodex = opts.SwitchCodexHome
	}

	tap := newOrchEventTap()
	h := &accountsOrchestratorHost{
		stateDir: stateDir,
		cwd:      cwd,
		reg:      reg,
		orch:     orchStore,
		runStore: runStore,
		tap:      tap,
		agy:      agy,
		cc:       cc,
		oc:       oc,
		emit:     emit,
	}
	h.accounts = accounts.NewManager(accStore, accounts.RuntimeCallbacks{
		CodexBin:         codexBin,
		ClaudeBin:        claudeBin,
		OpenCodeBin:      opencodeBin,
		DefaultCodexHome: defaultCodexHome,
		ProbeOtherReadiness: func(pctx context.Context, agentID, workspace string) map[string]any {
			ws := workspace
			if ws == "" {
				ws = cwd
			}
			if adapter, ok := reg.ByID(agentID); ok {
				return adapter.Readiness(pctx, ws)
			}
			return nil
		},
		SwitchCodexHome: switchCodex,
		SwitchClaudeDir: func(dir string) error {
			if cc == nil {
				return errors.New("Claude Code router unavailable")
			}
			return cc.SetConfigDir(dir)
		},
		OpenCodeHasActive: func() bool {
			return oc != nil && oc.HasActiveTurn()
		},
		InvalidateRuntime: func(agentID string) {
			if agentID == "claude" && cc != nil {
				cc.InvalidateReadinessCache()
			}
			if agentID == "opencode" && oc != nil {
				oc.InvalidateReadinessCache()
			}
			if agentID == "antigravity" && agy != nil {
				agy.InvalidateReadinessCache()
			}
		},
		Emit:            emit,
		LookPath:        lookPath,
		RunCommand:      runCmd,
		StartDeviceAuth: deviceStarter,
	})
	h.exec = &hostStepExecutor{
		cwd:      cwd,
		reg:      reg,
		accounts: h.accounts,
		tap:      tap,
		getEmit: func() func(string, json.RawMessage) {
			h.srvMu.RLock()
			fn := h.getRawEmit
			h.srvMu.RUnlock()
			if fn != nil {
				return fn()
			}
			return nil
		},
	}
	runner, err := orchestrator.NewRunner(orchestrator.RunnerConfig{
		StateDir: stateDir,
		Store:    runStore,
		Executor: h.exec,
		Emit:     emit,
		BindExec: func(convID string, binding conversation.ExecutionBinding) {
			h.srvMu.RLock()
			convs := h.convs
			h.srvMu.RUnlock()
			if convs != nil {
				_ = convs.BindExecution(convID, binding)
			}
		},
	})
	if err == nil {
		h.runner = runner
	}
	return h
}

func (h *accountsOrchestratorHost) attachOrchestratorServices(
	convs *conversation.Store,
	coord *execution.Coordinator,
	hasPending func(string) bool,
	enricher *notificationContextEnricher,
	getEmit func() func(string, json.RawMessage),
) {
	if h == nil {
		return
	}
	h.srvMu.Lock()
	h.convs = convs
	h.coord = coord
	h.hasPending = hasPending
	h.enricher = enricher
	h.getRawEmit = getEmit
	h.srvMu.Unlock()
	if h.exec != nil {
		h.exec.enricher = enricher
	}
	if h.runner != nil {
		h.runner.SetWorkspaceGuard(func(run orchestrator.Run) error {
			return h.guardRunWorkspaceLocked(context.Background(), run)
		})
	}
}

func (h *accountsOrchestratorHost) guardRunWorkspaceLocked(ctx context.Context, run orchestrator.Run) error {
	h.srvMu.RLock()
	coord := h.coord
	h.srvMu.RUnlock()
	if coord == nil {
		return nil
	}
	effectiveWS := orchestrator.ResolveStepWorkspace(ctx, run.WorktreePath, run.Workspace)
	if snap, active := coord.ActiveInWorkspace(effectiveWS); active {
		if snap.ThreadID == "" {
			return errors.New("Wait for checkpoint restore in this workspace to finish before starting Orchestrator.")
		}
		sharedFallback := run.WorktreePath == "" && strings.Contains(run.WorktreeFallbackNote, "running directly in workspace")
		if (!run.WorktreeIsolation || sharedFallback) && snap.Phase != execution.PhaseIdle {
			return errors.New("Wait for the active turn in this workspace to finish (or enable git worktree isolation) before continuing Orchestrator.")
		}
	}
	if effectiveWS != run.Workspace {
		if snap, active := coord.ActiveInWorkspace(run.Workspace); active && snap.ThreadID == "" {
			return errors.New("Wait for checkpoint restore in this workspace to finish before starting Orchestrator.")
		}
	}
	return nil
}

func (h *accountsOrchestratorHost) attachCheckpointStore(cpStore *checkpoint.GitStore) {
	if h == nil || h.runner == nil {
		return
	}
	if cpStore == nil {
		h.runner.SetCheckpointHooks(nil)
		return
	}
	h.runner.SetCheckpointHooks(orchCheckpointAdapter{
		store: cpStore,
		emit:  h.emit,
	})
}

const orchestratorThreadPrefix = "orch:"

const maxOrchCheckpointGoalRunes = 84

type orchCheckpointAdapter struct {
	store checkpoint.Store
	emit  func(string, any)
}

// extractOrchCheckpointGoal returns a concise single-line goal label suitable for pairing
// with a short role suffix inside checkpoint.PromptSnippet's 120-rune budget.
func extractOrchCheckpointGoal(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	sawAnnotationOnly := false
	selected := ""
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "[visual annotation") {
			sawAnnotationOnly = true
			continue
		}
		selected = strings.Join(strings.Fields(trimmed), " ")
		break
	}
	if selected == "" {
		if sawAnnotationOnly {
			return "Preview feedback"
		}
		return ""
	}
	if utf8.RuneCountInString(selected) <= maxOrchCheckpointGoalRunes {
		return selected
	}
	runes := []rune(selected)
	return strings.TrimSpace(string(runes[:maxOrchCheckpointGoalRunes-1])) + "…"
}

func formatOrchCheckpointLabel(run orchestrator.Run, step orchestrator.RunStep) string {
	var roleTag string
	switch step.Role {
	case orchestrator.RoleImplementer:
		r := step.Round
		if r < 1 {
			r = 1
		}
		roleTag = fmt.Sprintf("Implementer R%d", r)
	case orchestrator.RoleDeployer:
		roleTag = "Deployer"
	default:
		roleTag = strings.TrimSpace(step.Role)
	}
	goal := extractOrchCheckpointGoal(run.Goal)
	if goal == "" {
		goal = extractOrchCheckpointGoal(run.Title)
	}
	switch {
	case goal != "" && roleTag != "":
		return goal + " · " + roleTag
	case goal != "":
		return goal
	default:
		return roleTag
	}
}

func orchStepTurnEvent(run orchestrator.Run, step orchestrator.RunStep, workspace string) execution.TurnEvent {
	return execution.TurnEvent{
		Runtime:   step.Agent,
		ThreadID:  orchestratorThreadPrefix + run.ID,
		TurnID:    step.ID,
		Workspace: workspace,
		Summary:   formatOrchCheckpointLabel(run, step),
	}
}

func (a orchCheckpointAdapter) emitCreated(cp checkpoint.Checkpoint) {
	if cp.ID == "" || a.emit == nil {
		return
	}
	a.emit("thread/checkpoint/created", map[string]any{
		"threadId":   cp.ThreadID,
		"checkpoint": cp,
	})
}

func (a orchCheckpointAdapter) CaptureBeforeStep(ctx context.Context, run orchestrator.Run, step orchestrator.RunStep, workspace string) error {
	if a.store == nil {
		return nil
	}
	captureCtx, cancel := context.WithTimeout(ctx, checkpoint.CaptureTimeout)
	defer cancel()
	cp, err := a.store.CaptureBefore(captureCtx, orchStepTurnEvent(run, step, workspace))
	if err == nil {
		a.emitCreated(cp)
	}
	return nil
}

func (a orchCheckpointAdapter) CaptureAfterStep(ctx context.Context, run orchestrator.Run, step orchestrator.RunStep, workspace string) {
	if a.store == nil {
		return
	}
	captureCtx, cancel := context.WithTimeout(ctx, checkpoint.CaptureTimeout)
	defer cancel()
	cp, err := a.store.CaptureAfter(captureCtx, orchStepTurnEvent(run, step, workspace))
	if err == nil {
		a.emitCreated(cp)
	}
}

func (a orchCheckpointAdapter) DiscardPendingStep(run orchestrator.Run, step orchestrator.RunStep, workspace string) {
	if canceller, ok := a.store.(interface{ DiscardPending(execution.TurnEvent) }); ok && canceller != nil {
		canceller.DiscardPending(orchStepTurnEvent(run, step, workspace))
	}
}

func (h *accountsOrchestratorHost) WrapEmit(next func(string, json.RawMessage)) func(string, json.RawMessage) {
	if h == nil || h.tap == nil {
		return next
	}
	return h.tap.WrapEmit(next)
}

func (h *accountsOrchestratorHost) Close() {
	if h == nil {
		return
	}
	if h.runner != nil {
		h.runner.Close()
	}
	if h.accounts != nil {
		h.accounts.Close()
	}
}

func (h *accountsOrchestratorHost) Handles(method string) bool {
	switch method {
	case "accounts/list", "accounts/create", "accounts/switch", "accounts/delete",
		"accounts/login/start", "accounts/login/cancel",
		"orchestrator/config/get", "orchestrator/config/set",
		"orchestrator/run/start", "orchestrator/run/list", "orchestrator/run/get",
		"orchestrator/run/approve", "orchestrator/run/cancel", "orchestrator/run/retry",
		"orchestrator/run/followup", "orchestrator/run/cleanup", "orchestrator/run/delete":
		return true
	default:
		return false
	}
}

func (h *accountsOrchestratorHost) enrichAgentsList(ctx context.Context, value any) any {
	if h == nil || h.accounts == nil {
		return value
	}
	resp, ok := value.(map[string]any)
	if !ok {
		return value
	}
	rawList, ok := resp["data"].([]any)
	if !ok {
		return value
	}
	enriched := make([]any, 0, len(rawList))
	for _, item := range rawList {
		m, ok := item.(map[string]any)
		if !ok {
			enriched = append(enriched, item)
			continue
		}
		id, _ := m["id"].(string)
		// Copy into fresh map preserving adapter's own ready/reason/capabilities fields.
		cp := make(map[string]any, len(m)+6)
		for k, v := range m {
			cp[k] = v
		}
		if id == "codex" || id == "claude" {
			sum := h.accounts.SummarizeAgent(ctx, id, "")
			cp["auth_status"] = sum.AuthStatus
			cp["auth_summary"] = sum.AuthSummary
			cp["active_account_id"] = sum.ActiveAccountID
			cp["active_account_label"] = sum.ActiveAccountLabel
			cp["multi_account"] = sum.MultiAccount
		} else if id == "opencode" {
			sum := h.accounts.SummarizeAgent(ctx, id, "")
			ready, _ := cp["ready"].(bool)
			cp["active_account_id"] = sum.ActiveAccountID
			cp["active_account_label"] = sum.ActiveAccountLabel
			cp["multi_account"] = sum.MultiAccount
			if ready || sum.AuthStatus == "authenticated" {
				cp["auth_status"] = "authenticated"
				cp["auth_summary"] = sum.AuthSummary
			} else {
				cp["auth_status"] = sum.AuthStatus
			}
		} else {
			ready, _ := cp["ready"].(bool)
			cp["active_account_id"] = accounts.DefaultAccountID
			cp["active_account_label"] = "Host Google login"
			cp["multi_account"] = false
			if ready {
				cp["auth_status"] = "authenticated"
				cp["auth_summary"] = "Host Google login"
			} else {
				reason, _ := cp["reason"].(string)
				if strings.Contains(strings.ToLower(reason), "install") {
					cp["auth_status"] = "unavailable"
				} else {
					cp["auth_status"] = "signed_out"
				}
			}
		}
		enriched = append(enriched, cp)
	}
	return map[string]any{"data": enriched}
}

func (h *accountsOrchestratorHost) summariesWithReadiness(ctx context.Context, workspace string) []accounts.AgentAccountSummary {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		ws = h.cwd
	}
	list, err := h.accounts.ListAccounts(ctx, "", ws)
	if err != nil {
		return nil
	}
	// Reconcile Claude/OpenCode runtime & workspace readiness (Codex/Antigravity are already probed above).
	for i := range list {
		if list[i].Agent != "claude" && list[i].Agent != "opencode" {
			continue
		}
		if adapter, ok := h.reg.ByID(list[i].Agent); ok {
			entry := adapter.Readiness(ctx, ws)
			if ready, hasReady := entry["ready"].(bool); hasReady {
				list[i].Ready = ready
				if r, ok := entry["reason"].(string); ok && r != "" {
					list[i].Reason = r
				}
				if ready && list[i].AuthStatus == "" {
					list[i].AuthStatus = "authenticated"
				}
				if !ready {
					for j := range list[i].Accounts {
						if list[i].Accounts[j].Active {
							list[i].Accounts[j].Ready = false
						}
					}
				}
			}
		}
	}
	return list
}

func (h *accountsOrchestratorHost) resolveWorkspaceParam(raw string) (string, error) {
	if raw == "" {
		return h.cwd, nil
	}
	if !filepath.IsAbs(raw) || strings.ContainsAny(raw, "\r\n\x00") {
		return "", errors.New("invalid workspace")
	}
	return raw, nil
}

func (h *accountsOrchestratorHost) Handle(ctx context.Context, cmd bridge.Command) (any, error) {
	if h.initErr != nil {
		return nil, h.initErr
	}
	switch cmd.Method {
	case "accounts/list":
		var p struct {
			Agent     string `json:"agent"`
			Workspace string `json:"workspace"`
			Refresh   bool   `json:"refresh"`
		}
		if len(cmd.Params) > 0 && string(cmd.Params) != "null" && json.Unmarshal(cmd.Params, &p) != nil {
			return nil, errors.New("invalid params")
		}
		ws, err := h.resolveWorkspaceParam(p.Workspace)
		if err != nil {
			return nil, err
		}
		if p.Refresh {
			h.accounts.InvalidateCache(p.Agent)
		}
		if p.Agent != "" {
			list, err := h.accounts.ListAccounts(ctx, p.Agent, ws)
			if err != nil {
				return nil, err
			}
			return map[string]any{"data": list}, nil
		}
		return map[string]any{"data": h.summariesWithReadiness(ctx, ws)}, nil

	case "accounts/create":
		var p struct {
			Agent string `json:"agent"`
			Label string `json:"label"`
		}
		if json.Unmarshal(cmd.Params, &p) != nil {
			return nil, errors.New("invalid params")
		}
		rec, sum, err := h.accounts.CreateAccount(ctx, p.Agent, p.Label)
		if err != nil {
			return nil, err
		}
		return map[string]any{"agent": p.Agent, "account": rec, "summary": sum}, nil

	case "accounts/switch":
		var p struct {
			Agent       string `json:"agent"`
			AccountID   string `json:"account_id"`
			Integration string `json:"integration"`
		}
		if json.Unmarshal(cmd.Params, &p) != nil || p.Agent == "" {
			return nil, errors.New("invalid params")
		}
		sum, err := h.accounts.SwitchAccount(ctx, p.Agent, p.AccountID, p.Integration)
		if err != nil {
			return nil, err
		}
		return map[string]any{"agent": p.Agent, "summary": sum}, nil

	case "accounts/delete":
		var p struct {
			Agent     string `json:"agent"`
			AccountID string `json:"account_id"`
		}
		if json.Unmarshal(cmd.Params, &p) != nil || p.Agent == "" || p.AccountID == "" {
			return nil, errors.New("invalid params")
		}
		sum, err := h.accounts.DeleteAccount(ctx, p.Agent, p.AccountID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"agent": p.Agent, "summary": sum}, nil

	case "accounts/login/start":
		var p struct {
			Agent     string `json:"agent"`
			AccountID string `json:"account_id"`
		}
		if json.Unmarshal(cmd.Params, &p) != nil || p.Agent == "" {
			return nil, errors.New("invalid params")
		}
		return h.accounts.StartLogin(ctx, p.Agent, p.AccountID)

	case "accounts/login/cancel":
		var p struct {
			LoginID string `json:"login_id"`
		}
		if json.Unmarshal(cmd.Params, &p) != nil || p.LoginID == "" {
			return nil, errors.New("invalid params")
		}
		return map[string]bool{"cancelled": h.accounts.CancelLogin(p.LoginID)}, nil

	case "orchestrator/config/get":
		var p struct {
			Workspace string `json:"workspace"`
		}
		if len(cmd.Params) > 0 && string(cmd.Params) != "null" && json.Unmarshal(cmd.Params, &p) != nil {
			return nil, errors.New("invalid params")
		}
		ws, err := h.resolveWorkspaceParam(p.Workspace)
		if err != nil {
			return nil, err
		}
		summaries := h.summariesWithReadiness(ctx, ws)
		return h.orch.Resolve(summaries), nil

	case "orchestrator/config/set":
		var p struct {
			Roles                 map[string]orchestrator.RoleAssignment `json:"roles"`
			WorktreeIsolation     *bool                                  `json:"worktree_isolation"`
			RequirePlanApproval   *bool                                  `json:"require_plan_approval"`
			RequireDeployApproval *bool                                  `json:"require_deploy_approval"`
			ReuseRoleThreads      *bool                                  `json:"reuse_role_threads"`
			SoftTokenBudget       *int64                                 `json:"soft_token_budget"`
			Workspace             string                                 `json:"workspace"`
		}
		if json.Unmarshal(cmd.Params, &p) != nil {
			return nil, errors.New("invalid orchestrator config")
		}
		ws, err := h.resolveWorkspaceParam(p.Workspace)
		if err != nil {
			return nil, err
		}
		cur := h.orch.Config()
		next := orchestrator.Config{
			Version:               1,
			Roles:                 p.Roles,
			WorktreeIsolation:     cur.WorktreeIsolation,
			RequirePlanApproval:   cur.RequirePlanApproval,
			RequireDeployApproval: cur.RequireDeployApproval,
			ReuseRoleThreads:      cur.ReuseRoleThreads,
			SoftTokenBudget:       cur.SoftTokenBudget,
		}
		if next.Roles == nil {
			next.Roles = map[string]orchestrator.RoleAssignment{}
		}
		if p.WorktreeIsolation != nil {
			next.WorktreeIsolation = *p.WorktreeIsolation
		}
		if p.RequirePlanApproval != nil {
			next.RequirePlanApproval = *p.RequirePlanApproval
		}
		if p.RequireDeployApproval != nil {
			next.RequireDeployApproval = *p.RequireDeployApproval
		}
		if p.ReuseRoleThreads != nil {
			next.ReuseRoleThreads = *p.ReuseRoleThreads
		}
		if p.SoftTokenBudget != nil {
			next.SoftTokenBudget = *p.SoftTokenBudget
		}
		summaries := h.summariesWithReadiness(ctx, ws)
		resolved, err := h.orch.ValidateAndSave(next, summaries)
		if err != nil {
			return nil, err
		}
		if h.emit != nil {
			h.emit("orchestrator/config/updated", resolved)
		}
		return resolved, nil

	case "orchestrator/run/start":
		return h.handleOrchestratorRunStart(ctx, cmd.Params)

	case "orchestrator/run/list":
		return h.handleOrchestratorRunList(cmd.Params)

	case "orchestrator/run/get":
		return h.handleOrchestratorRunGet(cmd.Params)

	case "orchestrator/run/approve":
		return h.handleOrchestratorRunApprove(ctx, cmd.Params)

	case "orchestrator/run/cancel":
		return h.handleOrchestratorRunCancel(cmd.Params)

	case "orchestrator/run/retry":
		return h.handleOrchestratorRunRetry(ctx, cmd.Params)

	case "orchestrator/run/followup":
		return h.handleOrchestratorRunFollowUp(ctx, cmd.Params)

	case "orchestrator/run/cleanup":
		return h.handleOrchestratorRunCleanup(ctx, cmd.Params)
	case "orchestrator/run/delete":
		return h.handleOrchestratorRunDelete(ctx, cmd.Params)
	}
	return nil, errors.New("unsupported method")
}

func (h *accountsOrchestratorHost) StepThreadIDs() map[string]struct{} {
	out := make(map[string]struct{})
	if h == nil {
		return out
	}
	if h.runStore != nil {
		for id := range h.runStore.StepThreadIDs() {
			out[id] = struct{}{}
		}
	}
	h.srvMu.RLock()
	convs := h.convs
	enricher := h.enricher
	h.srvMu.RUnlock()
	if convs != nil {
		for id := range convs.StepNativeIDs() {
			out[id] = struct{}{}
		}
	}
	if enricher != nil {
		for id := range enricher.OrchThreadIDs() {
			out[id] = struct{}{}
		}
	}
	if h.runStore != nil {
		for src := range h.runStore.SourceThreadIDs() {
			delete(out, src)
		}
	}
	return out
}

func sameCanonicalWorkspace(a, b string) bool {
	ca, errA := hoststate.CanonicalPath(a)
	cb, errB := hoststate.CanonicalPath(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ca == cb
}

func (h *accountsOrchestratorHost) IsStepThread(threadID string) bool {
	if h == nil || threadID == "" || strings.HasPrefix(threadID, orchestratorThreadPrefix) {
		return false
	}
	_, ok := h.StepThreadIDs()[threadID]
	return ok
}

func (h *accountsOrchestratorHost) IsRunActive(runID string) bool {
	if h == nil || h.runner == nil {
		return false
	}
	return h.runner.IsActive(runID)
}

// ActiveExecutions returns the number of actively executing orchestration workflows.
func (h *accountsOrchestratorHost) ActiveExecutions() int {
	if h == nil || h.runner == nil {
		return 0
	}
	return h.runner.ActiveCount()
}

func (h *accountsOrchestratorHost) OnWorkspaceRestored(runID string) {
	if h == nil || h.runner == nil {
		return
	}
	h.runner.OnWorkspaceRestored(runID)
}

func (h *accountsOrchestratorHost) HasActiveRunInWorkspace(ws string) bool {
	if h == nil || h.runStore == nil || strings.TrimSpace(ws) == "" {
		return false
	}
	for _, run := range h.runStore.List("", "") {
		if !run.Status.IsActive() && !h.IsRunActive(run.ID) {
			continue
		}
		effectiveWS := orchestrator.ResolveStepWorkspace(context.Background(), run.WorktreePath, run.Workspace)
		if sameCanonicalWorkspace(effectiveWS, ws) ||
			(strings.TrimSpace(run.WorktreePath) != "" && sameCanonicalWorkspace(run.WorktreePath, ws)) {
			return true
		}
	}
	return false
}

func (h *accountsOrchestratorHost) ResolveOrchestratorTarget(
	threadID, reqWorkspace string,
	forCheckpoint bool,
) (runID, effectiveWS, runWorkspace, unsupportedReason string, isOrch bool, err error) {
	if !strings.HasPrefix(threadID, orchestratorThreadPrefix) {
		return "", "", "", "", false, nil
	}
	if h == nil || h.runStore == nil {
		return "", "", "", "", true, errors.New("orchestrator runs store unavailable")
	}
	runID = strings.TrimPrefix(threadID, orchestratorThreadPrefix)
	if !orchestrator.ValidRunID(runID) {
		return "", "", "", "", true, errors.New("invalid orchestrator run_id")
	}
	run, ok := h.runStore.Get(runID)
	if !ok {
		return "", "", "", "", true, errors.New("orchestrator run not found")
	}
	runWorkspace = strings.TrimSpace(run.Workspace)
	wtPath := strings.TrimSpace(run.WorktreePath)
	resolvedStepWS := ""
	if wtPath != "" {
		resolvedStepWS = orchestrator.ResolveStepWorkspace(context.Background(), wtPath, runWorkspace)
	}
	if reqWorkspace != "" &&
		!sameCanonicalWorkspace(runWorkspace, reqWorkspace) &&
		(wtPath == "" || !sameCanonicalWorkspace(wtPath, reqWorkspace)) &&
		(resolvedStepWS == "" || !sameCanonicalWorkspace(resolvedStepWS, reqWorkspace)) {
		return "", "", "", "", true, errors.New("thread outside workspace")
	}

	if wtPath != "" {
		if info, statErr := os.Stat(wtPath); statErr == nil && info.IsDir() {
			effectiveWS = resolvedStepWS
		} else if forCheckpoint {
			unsupportedReason = "worktree_cleaned"
		} else {
			effectiveWS = runWorkspace
		}
	} else if forCheckpoint && run.WorktreeIsolation && orchestrator.HasWorktreeStepHistory(run) {
		unsupportedReason = "worktree_cleaned"
	} else {
		effectiveWS = runWorkspace
	}
	return runID, effectiveWS, runWorkspace, unsupportedReason, true, nil
}

func (h *accountsOrchestratorHost) StepWorkspaceLookup(threadID string) (stepWS, runWS string, ok bool) {
	if h == nil || h.runStore == nil {
		return "", "", false
	}
	return h.runStore.StepWorkspaceLookup(threadID)
}

func (h *accountsOrchestratorHost) resolvedRoleMap(ctx context.Context, workspace string) map[string]orchestrator.ResolvedRole {
	summaries := h.summariesWithReadiness(ctx, workspace)
	resolved := h.orch.Resolve(summaries)
	roleMap := make(map[string]orchestrator.ResolvedRole, len(resolved.Roles))
	for _, r := range resolved.Roles {
		roleMap[r.Role] = r
	}
	return roleMap
}

func (h *accountsOrchestratorHost) handleOrchestratorRunStart(ctx context.Context, raw json.RawMessage) (any, error) {
	if h.runner == nil || h.runStore == nil {
		return nil, errors.New("orchestrator runner unavailable")
	}
	var p struct {
		Goal            string `json:"goal"`
		Title           string `json:"title"`
		Workspace       string `json:"workspace"`
		ProjectID       string `json:"project_id"`
		SourceThreadID  string `json:"source_thread_id"`
		ConversationID  string `json:"conversation_id"`
		PlanSummary     string `json:"plan_summary"`
		SkipPlanner     bool   `json:"skip_planner"`
		SkipDeployer    bool   `json:"skip_deployer"`
		MaxReviewRounds int    `json:"max_review_rounds"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil, errors.New("invalid orchestrator run start params")
	}

	sourceThread := strings.TrimSpace(p.SourceThreadID)
	convParam := strings.TrimSpace(p.ConversationID)
	entryMode := "new"
	if sourceThread != "" || convParam != "" {
		entryMode = "handoff"
	}

	h.srvMu.RLock()
	convs := h.convs
	coord := h.coord
	hasPending := h.hasPending
	h.srvMu.RUnlock()
	if convs == nil {
		return nil, errors.New("conversation store unavailable")
	}

	cfg := h.orch.Config()
	planSummary := truncateUTF8String(strings.TrimSpace(p.PlanSummary), 16*1024)

	var ws string
	var conv conversation.Conversation
	var wireThreadID string
	var pendingEnsureAgent string
	if entryMode == "handoff" {
		lookupID := firstNonEmptyStr(convParam, sourceThread)
		var found bool
		wireThreadID, conv, found = convs.ResolveThreadID(lookupID)
		if !found && convParam != "" && sourceThread != "" {
			wireThreadID, conv, found = convs.ResolveThreadID(sourceThread)
		}
		if !found && sourceThread != "" && !strings.HasPrefix(sourceThread, "conv_") {
			if h.reg != nil && !h.reg.IsSubagent(sourceThread) {
				if adapter, ok := h.reg.ForThread(sourceThread); ok {
					probeWS := strings.TrimSpace(p.Workspace)
					if probeWS == "" {
						probeWS = h.cwd
					}
					probeParams := map[string]any{
						"thread_id":     sourceThread,
						"include_turns": true,
						"limit":         4,
					}
					if probeWS != "" {
						probeParams["workspace"] = probeWS
					}
					if val, handled, err := adapter.Handle(ctx, bridge.Command{
						ID:     1,
						Method: "threads/read",
						Params: mustJSON(probeParams),
					}, h.exec.hostEmit()); err == nil && handled && val != nil {
						wireThreadID = sourceThread
						pendingEnsureAgent = adapter.Descriptor().ID
						found = true
						if planSummary == "" {
							planSummary = truncateUTF8String(extractLatestAssistantFromThreadRead(val), 16*1024)
						}
					}
				}
			}
		}
		if !found {
			return nil, errors.New("source conversation or thread not found")
		}
		if wireThreadID != "" && !strings.HasPrefix(wireThreadID, "conv_") {
			if coord != nil {
				if snap, ok := coord.Snapshot(wireThreadID); ok && snap.Phase != execution.PhaseIdle {
					return nil, errors.New("Wait for the current turn to finish before handing off to Orchestrator.")
				}
			}
			if hasPending != nil && hasPending(wireThreadID) {
				return nil, errors.New("Resolve pending approvals in the current chat before handing off to Orchestrator.")
			}
			if h.reg != nil {
				if adp, ok := h.reg.ForThread(wireThreadID); ok {
					if checker, has := adp.(threadBusyChecker); has && checker.IsThreadBusy(wireThreadID) {
						return nil, errors.New("Wait for the current turn to finish before handing off to Orchestrator.")
					}
				}
			}
		}
		if conv.ID != "" {
			if existing, active := h.runStore.ActiveForConversation(conv.ID); active {
				return nil, fmt.Errorf("Conversation already has an active orchestrator run (%s).", existing.ID)
			}
		}
		rawWS := firstNonEmptyStr(strings.TrimSpace(p.Workspace), conv.Workspace, h.cwd)
		resolvedWS, err := h.resolveWorkspaceParam(rawWS)
		if err != nil {
			return nil, err
		}
		ws = resolvedWS
	} else {
		resolvedWS, err := h.resolveWorkspaceParam(p.Workspace)
		if err != nil {
			return nil, err
		}
		ws = resolvedWS
	}

	info, statErr := os.Stat(ws)
	if statErr != nil || !info.IsDir() {
		return nil, errors.New("workspace directory does not exist")
	}
	if coord != nil {
		if snap, active := coord.ActiveInWorkspace(ws); active {
			if snap.ThreadID == "" {
				return nil, errors.New("Wait for checkpoint restore in this workspace to finish before starting Orchestrator.")
			}
			if !cfg.WorktreeIsolation && snap.Phase != execution.PhaseIdle {
				return nil, errors.New("Wait for the active turn in this workspace to finish (or enable git worktree isolation) before starting Orchestrator.")
			}
		}
	}

	if entryMode == "handoff" && planSummary == "" && wireThreadID != "" && !strings.HasPrefix(wireThreadID, "conv_") && h.reg != nil {
		if adapter, ok := h.reg.ForThread(wireThreadID); ok {
			planSummary = truncateUTF8String(readLatestAssistantText(ctx, adapter, wireThreadID, ws, h.exec.hostEmit()), 16*1024)
		}
	}

	goal := strings.TrimSpace(p.Goal)
	if goal == "" && planSummary != "" {
		goal = planSummary
	}
	if goal == "" {
		return nil, errors.New("task goal is required")
	}
	goal = truncateUTF8String(goal, 24*1024)

	title := strings.TrimSpace(p.Title)
	if title == "" {
		firstLine := strings.SplitN(goal, "\n", 2)[0]
		title = truncateRunesForRun(firstLine, 72)
	}
	if title == "" && conv.Title != "" {
		title = truncateRunesForRun(conv.Title, 72)
	}

	roles := h.resolvedRoleMap(ctx, ws)
	required := []string{}
	if !p.SkipPlanner {
		required = append(required, orchestrator.RolePlanner)
	}
	required = append(required, orchestrator.RoleImplementer, orchestrator.RoleReviewer)
	if !p.SkipDeployer {
		required = append(required, orchestrator.RoleDeployer)
	}
	for _, r := range required {
		rr, ok := roles[r]
		if !ok || strings.TrimSpace(rr.Agent) == "" {
			return nil, fmt.Errorf("%s role is not assigned", r)
		}
		if !rr.Ready {
			msg := strings.TrimSpace(rr.Reason)
			if msg == "" {
				msg = fmt.Sprintf("%s (%s) is not ready on this host.", r, rr.AgentLabel)
			}
			return nil, fmt.Errorf("%s role unavailable: %s", r, msg)
		}
	}

	maxRounds := p.MaxReviewRounds
	if maxRounds <= 0 {
		maxRounds = 3
	} else if maxRounds > 6 {
		maxRounds = 6
	}

	runID, err := orchestrator.NewRunID()
	if err != nil {
		return nil, err
	}
	_, gitBranch, gitStatus, _ := orchestrator.InspectGitWorkspace(ctx, ws)

	createdConvID := ""
	if entryMode == "new" {
		conv, err = convs.CreateNeutral(ws, strings.TrimSpace(p.ProjectID), title, "orchestrator")
		if err != nil {
			return nil, err
		}
		createdConvID = conv.ID
	} else if pendingEnsureAgent != "" {
		conv, err = convs.EnsureForThread(wireThreadID, pendingEnsureAgent, ws, title)
		if err != nil {
			return nil, err
		}
		createdConvID = conv.ID
	}

	brief := orchestrator.HandoffBrief{
		SourceThreadID:       wireThreadID,
		SourceConversationID: conv.ID,
		SourceAgent:          conv.PrimaryRuntime,
		SourceTitle:          conv.Title,
		Goal:                 goal,
		PlanSummary:          planSummary,
		GitBranch:            gitBranch,
		GitStatusSummary:     gitStatus,
		SkipPlanner:          p.SkipPlanner,
	}

	run := orchestrator.Run{
		ID:                    runID,
		ConversationID:        conv.ID,
		SourceThreadID:        wireThreadID,
		SourceAgent:           conv.PrimaryRuntime,
		EntryMode:             entryMode,
		Workspace:             ws,
		ProjectID:             firstNonEmptyStr(strings.TrimSpace(p.ProjectID), conv.ProjectID),
		Title:                 title,
		Goal:                  goal,
		Status:                orchestrator.RunRunning,
		MaxReviewRounds:       maxRounds,
		WorktreeIsolation:     cfg.WorktreeIsolation,
		RequirePlanApproval:   cfg.RequirePlanApproval,
		RequireDeployApproval: cfg.RequireDeployApproval,
		SkipDeployer:          p.SkipDeployer,
		ReuseRoleThreads:      cfg.ReuseRoleThreads,
		SoftTokenBudget:       cfg.SoftTokenBudget,
		Brief:                 brief,
	}
	if p.SkipPlanner && planSummary != "" {
		run.PlanText = planSummary
	}

	started, err := h.runner.Start(ctx, run, roles)
	if err != nil {
		if createdConvID != "" {
			_ = convs.Delete(createdConvID)
		}
		return nil, err
	}
	return map[string]any{"run": started}, nil
}

func (h *accountsOrchestratorHost) handleOrchestratorRunList(raw json.RawMessage) (any, error) {
	if h.runStore == nil {
		return nil, errors.New("orchestrator runs store unavailable")
	}
	var p struct {
		Workspace      string `json:"workspace"`
		ConversationID string `json:"conversation_id"`
	}
	if len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &p) != nil {
		return nil, errors.New("invalid params")
	}
	runs := h.runStore.List(strings.TrimSpace(p.Workspace), strings.TrimSpace(p.ConversationID))
	return map[string]any{"data": runs}, nil
}

func (h *accountsOrchestratorHost) handleOrchestratorRunGet(raw json.RawMessage) (any, error) {
	if h.runStore == nil {
		return nil, errors.New("orchestrator runs store unavailable")
	}
	var p struct {
		RunID string `json:"run_id"`
	}
	if json.Unmarshal(raw, &p) != nil || !orchestrator.ValidRunID(p.RunID) {
		return nil, errors.New("invalid run_id")
	}
	run, ok := h.runStore.Get(p.RunID)
	if !ok {
		return nil, errors.New("orchestrator run not found")
	}
	return map[string]any{"run": run}, nil
}

func (h *accountsOrchestratorHost) handleOrchestratorRunApprove(ctx context.Context, raw json.RawMessage) (any, error) {
	if h.runner == nil || h.runStore == nil {
		return nil, errors.New("orchestrator runner unavailable")
	}
	var p struct {
		RunID    string `json:"run_id"`
		Action   string `json:"action"`
		Feedback string `json:"feedback"`
	}
	if json.Unmarshal(raw, &p) != nil || !orchestrator.ValidRunID(p.RunID) {
		return nil, errors.New("invalid orchestrator approve params")
	}
	cur, ok := h.runStore.Get(p.RunID)
	if !ok {
		return nil, errors.New("orchestrator run not found")
	}
	h.srvMu.RLock()
	coord := h.coord
	h.srvMu.RUnlock()
	if coord != nil {
		effectiveWS := orchestrator.ResolveStepWorkspace(ctx, cur.WorktreePath, cur.Workspace)
		if snap, active := coord.ActiveInWorkspace(effectiveWS); active && snap.ThreadID == "" {
			return nil, errors.New("Wait for checkpoint restore in this workspace to finish before starting Orchestrator.")
		}
	}
	roles := h.resolvedRoleMap(ctx, cur.Workspace)
	updated, err := h.runner.Approve(ctx, p.RunID, p.Action, p.Feedback, roles)
	if err != nil {
		return nil, err
	}
	return map[string]any{"run": updated}, nil
}

func (h *accountsOrchestratorHost) handleOrchestratorRunCancel(raw json.RawMessage) (any, error) {
	if h.runner == nil {
		return nil, errors.New("orchestrator runner unavailable")
	}
	var p struct {
		RunID string `json:"run_id"`
	}
	if json.Unmarshal(raw, &p) != nil || !orchestrator.ValidRunID(p.RunID) {
		return nil, errors.New("invalid run_id")
	}
	updated, err := h.runner.Cancel(p.RunID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"run": updated}, nil
}

func (h *accountsOrchestratorHost) handleOrchestratorRunRetry(ctx context.Context, raw json.RawMessage) (any, error) {
	if h.runner == nil || h.runStore == nil {
		return nil, errors.New("orchestrator runner unavailable")
	}
	var p struct {
		RunID string `json:"run_id"`
	}
	if json.Unmarshal(raw, &p) != nil || !orchestrator.ValidRunID(p.RunID) {
		return nil, errors.New("invalid run_id")
	}
	cur, ok := h.runStore.Get(p.RunID)
	if !ok {
		return nil, errors.New("orchestrator run not found")
	}
	h.srvMu.RLock()
	coord := h.coord
	h.srvMu.RUnlock()
	if coord != nil {
		effectiveWS := orchestrator.ResolveStepWorkspace(ctx, cur.WorktreePath, cur.Workspace)
		if snap, active := coord.ActiveInWorkspace(effectiveWS); active && snap.ThreadID == "" {
			return nil, errors.New("Wait for checkpoint restore in this workspace to finish before starting Orchestrator.")
		}
	}
	roles := h.resolvedRoleMap(ctx, cur.Workspace)
	updated, err := h.runner.Retry(ctx, p.RunID, roles)
	if err != nil {
		return nil, err
	}
	return map[string]any{"run": updated}, nil
}

func (h *accountsOrchestratorHost) handleOrchestratorRunFollowUp(ctx context.Context, raw json.RawMessage) (any, error) {
	if h.runner == nil || h.runStore == nil {
		return nil, errors.New("orchestrator runner unavailable")
	}
	var p struct {
		RunID   string          `json:"run_id"`
		Message string          `json:"message"`
		Replan  bool            `json:"replan"`
		Parts   json.RawMessage `json:"parts"`
	}
	if json.Unmarshal(raw, &p) != nil || !orchestrator.ValidRunID(p.RunID) {
		return nil, errors.New("invalid orchestrator followup params")
	}
	var attachments []orchestrator.StepAttachment
	if len(p.Parts) > 0 && string(p.Parts) != "null" {
		parts, hasParts, err := runtime.ParsePromptInput(map[string]json.RawMessage{"parts": p.Parts})
		if err != nil {
			return nil, err
		}
		if hasParts {
			loweredText, loweredAtts, _ := runtime.LowerPartsToLegacy(parts)
			if strings.TrimSpace(p.Message) == "" {
				p.Message = loweredText
			} else if strings.TrimSpace(loweredText) != "" && strings.TrimSpace(loweredText) != strings.TrimSpace(p.Message) {
				p.Message = strings.TrimSpace(p.Message) + "\n\n" + loweredText
			}
			for _, rawAtt := range loweredAtts {
				attPath, _ := rawAtt["path"].(string)
				attKind, _ := rawAtt["kind"].(string)
				if strings.TrimSpace(attPath) != "" {
					attachments = append(attachments, orchestrator.StepAttachment{
						Path: attPath,
						Kind: attKind,
					})
				}
			}
		}
	}
	if strings.TrimSpace(p.Message) == "" {
		if len(attachments) == 0 {
			return nil, errors.New("follow-up message is required")
		}
		p.Message = "Review the attached visual context and apply the requested changes."
	}
	cur, ok := h.runStore.Get(p.RunID)
	if !ok {
		return nil, errors.New("orchestrator run not found")
	}
	h.srvMu.RLock()
	coord := h.coord
	h.srvMu.RUnlock()
	if coord != nil {
		effectiveWS := orchestrator.ResolveStepWorkspace(ctx, cur.WorktreePath, cur.Workspace)
		if snap, active := coord.ActiveInWorkspace(effectiveWS); active && snap.ThreadID == "" {
			return nil, errors.New("Wait for checkpoint restore in this workspace to finish before starting Orchestrator.")
		}
		if snap, active := coord.ActiveInWorkspace(cur.Workspace); active {
			if snap.ThreadID == "" {
				return nil, errors.New("Wait for checkpoint restore in this workspace to finish before starting Orchestrator.")
			}
			sharedFallback := cur.WorktreePath == "" && strings.Contains(cur.WorktreeFallbackNote, "running directly in workspace")
			if (!cur.WorktreeIsolation || sharedFallback) && snap.Phase != execution.PhaseIdle {
				return nil, errors.New("Wait for the active turn in this workspace to finish (or enable git worktree isolation) before continuing Orchestrator.")
			}
		}
	}
	roles := h.resolvedRoleMap(ctx, cur.Workspace)
	cfg := h.orch.Config()
	updated, err := h.runner.FollowUp(
		ctx,
		p.RunID,
		p.Message,
		p.Replan,
		roles,
		orchestrator.WithFollowUpPolicy(cfg.ReuseRoleThreads, cfg.SoftTokenBudget),
		orchestrator.WithFollowUpAttachments(attachments),
	)
	if err != nil {
		return nil, err
	}
	return map[string]any{"run": updated}, nil
}

func (h *accountsOrchestratorHost) handleOrchestratorRunCleanup(ctx context.Context, raw json.RawMessage) (any, error) {
	if h.runner == nil {
		return nil, errors.New("orchestrator runner unavailable")
	}
	var p struct {
		RunID string `json:"run_id"`
	}
	if json.Unmarshal(raw, &p) != nil || !orchestrator.ValidRunID(p.RunID) {
		return nil, errors.New("invalid run_id")
	}
	updated, err := h.runner.Cleanup(ctx, p.RunID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"run": updated}, nil
}

func (h *accountsOrchestratorHost) handleOrchestratorRunDelete(ctx context.Context, raw json.RawMessage) (any, error) {
	if h.runner == nil {
		return nil, errors.New("orchestrator runner unavailable")
	}
	var p struct {
		RunID string `json:"run_id"`
	}
	if json.Unmarshal(raw, &p) != nil || !orchestrator.ValidRunID(p.RunID) {
		return nil, errors.New("invalid run_id")
	}
	deleted, err := h.runner.Delete(ctx, p.RunID)
	if err != nil {
		return nil, err
	}
	h.preserveDeletedRunStepBindings(deleted)
	return map[string]any{"deleted": true, "run_id": deleted.ID}, nil
}

func (h *accountsOrchestratorHost) preserveDeletedRunStepBindings(deleted orchestrator.Run) {
	convID := strings.TrimSpace(deleted.ConversationID)
	if convID == "" {
		return
	}
	h.srvMu.RLock()
	convs := h.convs
	h.srvMu.RUnlock()
	if convs == nil {
		return
	}
	sourceID := strings.TrimSpace(deleted.SourceThreadID)
	knownHidden := convs.StepNativeIDs()
	for _, step := range deleted.Steps {
		tid := strings.TrimSpace(step.ThreadID)
		if tid == "" || tid == sourceID {
			continue
		}
		if _, already := knownHidden[tid]; already {
			continue
		}
		role := strings.TrimSpace(step.Role)
		if role == "" || role == orchestrator.RoleUser || role == "primary" {
			role = "step"
		}
		status := string(step.Status)
		if status == "" {
			status = "completed"
		}
		if err := convs.BindExecution(convID, conversation.ExecutionBinding{
			ExecID:   deleted.ID + ":" + step.ID,
			Runtime:  step.Agent,
			NativeID: tid,
			Role:     role,
			Worktree: step.WorktreePath,
			Status:   status,
		}); err == nil {
			knownHidden[tid] = struct{}{}
		}
	}
	for role, lease := range deleted.RoleThreads {
		tid := strings.TrimSpace(lease.ThreadID)
		if tid == "" || tid == sourceID {
			continue
		}
		if _, already := knownHidden[tid]; already {
			continue
		}
		r := strings.TrimSpace(role)
		if r == "" || r == orchestrator.RoleUser || r == "primary" {
			r = "step"
		}
		if err := convs.BindExecution(convID, conversation.ExecutionBinding{
			ExecID:   deleted.ID + ":lease:" + r,
			Runtime:  lease.Agent,
			NativeID: tid,
			Role:     r,
			Worktree: lease.Workspace,
			Status:   "completed",
		}); err == nil {
			knownHidden[tid] = struct{}{}
		}
	}
}

func truncateRunesForRun(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	if maxRunes <= 0 || trimmed == "" {
		return trimmed
	}
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}
