package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/worktree"
)

type worktreeHandlerDeps struct {
	mgr              *worktree.Manager
	defaultWorkspace string
	coord            *execution.Coordinator
	ao               *accountsOrchestratorHost
	ptyBroker        *ptybroker.Broker
	workersBusy      func(wtID, wtPath string) bool
	opencodeBusy     func() bool
}

func emitWorktreeEvent(emit func(string, json.RawMessage), method string, payload any) {
	if emit != nil {
		emit(method, mustJSON(payload))
	}
}

func handleWorktreeCommand(ctx context.Context, deps worktreeHandlerDeps, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
	if !bridge.IsWorktreeMethod(cmd.Method) {
		return nil, errors.New("unsupported worktree command")
	}
	if deps.mgr == nil {
		return nil, errors.New("worktree manager unavailable")
	}

	switch cmd.Method {
	case "worktrees/list":
		var p struct {
			Workspace string `json:"workspace"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid worktrees/list params")
		}
		ws := strings.TrimSpace(p.Workspace)
		if ws == "" {
			ws = deps.defaultWorkspace
		}
		if hoststate.IsStandaloneWorkspace(ws) {
			return worktree.ListResult{
				IsRepo:            false,
				UnsupportedReason: "standalone_workspace",
				Worktrees:         []worktree.WorktreeInfo{},
			}, nil
		}
		return deps.mgr.List(ctx, ws)

	case "worktrees/status":
		var p struct {
			WorktreeID string `json:"worktree_id"`
			Path       string `json:"path"`
			Workspace  string `json:"workspace"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid worktrees/status params")
		}
		targetPath := strings.TrimSpace(p.Path)
		if targetPath == "" {
			targetPath = strings.TrimSpace(p.Workspace)
		}
		if p.WorktreeID == "" && targetPath == "" {
			targetPath = deps.defaultWorkspace
		}
		return deps.mgr.Status(ctx, p.WorktreeID, targetPath)

	case "worktrees/create":
		var p struct {
			Workspace      string `json:"workspace"`
			Branch         string `json:"branch"`
			BaseRef        string `json:"base_ref"`
			Label          string `json:"label"`
			IdempotencyKey string `json:"idempotency_key"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid worktrees/create params")
		}
		ws := strings.TrimSpace(p.Workspace)
		if ws == "" {
			ws = deps.defaultWorkspace
		}
		if hoststate.IsStandaloneWorkspace(ws) {
			return nil, errors.New("standalone workspace cannot create Git worktrees")
		}
		info, err := deps.mgr.Create(ctx, worktree.CreateRequest{
			Workspace:      ws,
			Branch:         p.Branch,
			BaseRef:        p.BaseRef,
			Label:          p.Label,
			IdempotencyKey: p.IdempotencyKey,
		})
		if err != nil {
			return nil, err
		}
		emitWorktreeEvent(emit, "worktrees/updated", map[string]any{
			"action":    "created",
			"worktree":  info,
			"repo_root": info.RepoRoot,
		})
		return map[string]any{"worktree": info}, nil

	case "worktrees/remove":
		var p struct {
			WorktreeID   string `json:"worktree_id"`
			Force        bool   `json:"force"`
			DeleteBranch bool   `json:"delete_branch"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid worktrees/remove params")
		}
		info, ok := deps.mgr.Get(p.WorktreeID)
		if !ok {
			return nil, worktree.ErrWorktreeNotFound
		}
		if deps.coord != nil {
			if _, active := deps.coord.ActiveInWorkspace(info.Path); active {
				return nil, errors.New("worktree_busy: wait for the active turn in this worktree to finish before removing it")
			}
		}
		if deps.ao != nil && deps.ao.HasActiveRunInWorkspace(info.Path) {
			return nil, errors.New("worktree_busy: wait for the active orchestrator run in this worktree to finish before removing it")
		}
		if deps.workersBusy != nil && deps.workersBusy(info.WorktreeID, info.Path) {
			return nil, errors.New("worktree_busy: stop or clean up active workers in this worktree before removing it")
		}
		if deps.opencodeBusy != nil && deps.opencodeBusy() {
			return nil, errors.New("worktree_busy: wait for active OpenCode work to finish before removing it")
		}
		if deps.ptyBroker != nil && deps.ptyBroker.ActiveInWorkspace(info.Path) {
			if !p.Force {
				return nil, errors.New("worktree_has_terminal: close open terminal sessions in this worktree or pass force=true")
			}
			for _, term := range deps.ptyBroker.List(info.Path) {
				_ = deps.ptyBroker.Close(term.TermID)
			}
		}

		res, err := deps.mgr.Remove(ctx, p.WorktreeID, p.Force, p.DeleteBranch)
		if res.Removed {
			emitWorktreeEvent(emit, "worktrees/updated", map[string]any{
				"action":         "removed",
				"worktree_id":    p.WorktreeID,
				"repo_root":      info.RepoRoot,
				"branch_deleted": res.BranchDeleted,
			})
		}
		if err != nil {
			return nil, err
		}
		return res, nil

	default:
		return nil, errors.New("unsupported worktree command")
	}
}
