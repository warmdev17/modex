package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/accounts"
	"github.com/warmdev/modex/internal/antigravity"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/claude"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/orchestrator"
	"github.com/warmdev/modex/internal/runtime"
)

type hostRuntimeOptions struct {
	CodexBinary         string
	DefaultCodexHome    string
	ProbeCodexReadiness bool
	SwitchCodexHome     func(context.Context, string) error
	LookPath            accounts.LookPathFunc
	RunCommand          accounts.CommandRunner
	StartDeviceAuth     accounts.DeviceAuthStarter
}

type accountsOrchestratorHost struct {
	cwd      string
	reg      *runtime.Registry
	accounts *accounts.Manager
	orch     *orchestrator.Store
	agy      *antigravity.Router
	cc       *claude.Router
	oc       *opencode.Router
	emit     func(string, any)
	initErr  error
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

	h := &accountsOrchestratorHost{
		cwd:  cwd,
		reg:  reg,
		orch: orchStore,
		agy:  agy,
		cc:   cc,
		oc:   oc,
		emit: emit,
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
	return h
}

func (h *accountsOrchestratorHost) Close() {
	if h != nil && h.accounts != nil {
		h.accounts.Close()
	}
}

func (h *accountsOrchestratorHost) Handles(method string) bool {
	switch method {
	case "accounts/list", "accounts/create", "accounts/switch", "accounts/delete",
		"accounts/login/start", "accounts/login/cancel",
		"orchestrator/config/get", "orchestrator/config/set":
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
		summaries := h.summariesWithReadiness(ctx, ws)
		resolved, err := h.orch.ValidateAndSave(next, summaries)
		if err != nil {
			return nil, err
		}
		if h.emit != nil {
			h.emit("orchestrator/config/updated", resolved)
		}
		return resolved, nil
	}
	return nil, errors.New("unsupported method")
}
