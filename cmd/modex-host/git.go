package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/gitpanel"
	"github.com/warmdev/modex/internal/hoststate"
)

type gitHandlerDeps struct {
	gitSvc       *gitpanel.Service
	convs        *conversation.Store
	coord        *execution.Coordinator
	hasPending   func(string) bool
	opencodeBusy func(string) bool
	ao           *accountsOrchestratorHost
}

func parseNonNegativeIntParam(p map[string]json.RawMessage, key string) (int, error) {
	raw, ok := p[key]
	if !ok {
		return 0, errors.New(key + " is required")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, errors.New(key + " must be a non-negative integer")
	}
	var val int
	if err := json.Unmarshal(trimmed, &val); err != nil || val < 0 {
		return 0, errors.New(key + " must be a non-negative integer")
	}
	return val, nil
}

func resolveGitBusyReason(deps gitHandlerDeps, threadID, orchRunID, workspace, repoRoot string, checkCoord bool) string {
	if (orchRunID != "" && deps.ao != nil && deps.ao.IsRunActive(orchRunID)) ||
		(deps.ao != nil && (deps.ao.HasActiveRunInWorkspace(workspace) || (repoRoot != "" && !sameCanonicalWorkspace(repoRoot, workspace) && deps.ao.HasActiveRunInWorkspace(repoRoot)))) {
		return "Wait for the active Orchestrator run to finish or pause before changing Git state."
	}
	if checkCoord && deps.coord != nil {
		if _, active := deps.coord.ActiveInWorkspace(workspace); active {
			return "Wait for the active turn in this workspace to finish before changing Git state."
		}
		if repoRoot != "" && !sameCanonicalWorkspace(repoRoot, workspace) {
			if _, active := deps.coord.ActiveInWorkspace(repoRoot); active {
				return "Wait for the active turn in this repository to finish before changing Git state."
			}
		}
	}
	if deps.hasPending != nil && deps.hasPending(threadID) {
		return "Resolve the pending request in this session before changing Git state."
	}
	if deps.opencodeBusy != nil && deps.opencodeBusy(threadID) {
		return "Wait for the active turn or decision in this session to finish before changing Git state."
	}
	return ""
}

func handleGitCommandWithDeps(ctx context.Context, deps gitHandlerDeps, cmd bridge.Command) (any, error) {
	if !bridge.IsGitMethod(cmd.Method) {
		return nil, errors.New("unsupported git command")
	}
	_, updatedParams, convErr := resolveInboundConversationParam(deps.convs, cmd.Params)
	if convErr != nil {
		return nil, convErr
	}
	if updatedParams != nil {
		cmd.Params = updatedParams
	}

	p := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		if json.Unmarshal(cmd.Params, &p) != nil || p == nil {
			return nil, errors.New("params must be an object")
		}
	}

	allowed := map[string]bool{"thread_id": true, "workspace": true}
	switch cmd.Method {
	case "git/status", "git/branches", "git/stashes":
	case "git/diff":
		allowed["path"] = true
		allowed["staged"] = true
	case "git/stage":
		allowed["paths"] = true
		allowed["all"] = true
		allowed["unstage"] = true
	case "git/stage_hunk":
		allowed["path"] = true
		allowed["hunk_index"] = true
		allowed["unstage"] = true
	case "git/discard":
		allowed["path"] = true
		allowed["untracked"] = true
		allowed["confirm"] = true
	case "git/discard_hunk":
		allowed["path"] = true
		allowed["hunk_index"] = true
		allowed["confirm"] = true
	case "git/checkout":
		allowed["branch"] = true
		allowed["create"] = true
	case "git/stash":
		allowed["action"] = true
		allowed["message"] = true
		allowed["ref"] = true
		allowed["include_untracked"] = true
		allowed["confirm"] = true
	case "git/commit":
		allowed["message"] = true
		allowed["signoff"] = true
	case "git/push":
		allowed["set_upstream"] = true
	}
	for k := range p {
		if !allowed[k] {
			return nil, errors.New("unknown parameter")
		}
	}

	var threadID string
	if json.Unmarshal(p["thread_id"], &threadID) != nil || strings.TrimSpace(threadID) == "" || len(threadID) > 256 || strings.ContainsAny(threadID, "\r\n\x00") {
		return nil, errors.New("thread_id is required")
	}
	threadID = strings.TrimSpace(threadID)
	if catalogIsSubagent(threadID) {
		return nil, errors.New("workspace git operations are not supported for read-only subagent sessions")
	}

	reqWorkspace := ""
	if raw, ok := p["workspace"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &reqWorkspace) != nil || strings.ContainsAny(reqWorkspace, "\r\n\x00") || len(reqWorkspace) > 32768 {
			return nil, errors.New("invalid workspace")
		}
		reqWorkspace = strings.TrimSpace(reqWorkspace)
		if reqWorkspace != "" && !filepath.IsAbs(reqWorkspace) {
			return nil, errors.New("workspace must be an absolute path")
		}
	}

	convWorkspace := ""
	orchRunID := ""
	orchRunWS := ""
	orchUnsupported := ""
	if strings.HasPrefix(threadID, orchestratorThreadPrefix) {
		if deps.ao == nil {
			return nil, errors.New("orchestrator git workspace unavailable")
		}
		var isOrch bool
		var resolveErr error
		orchRunID, convWorkspace, orchRunWS, orchUnsupported, isOrch, resolveErr = deps.ao.ResolveOrchestratorTarget(threadID, reqWorkspace, true)
		if resolveErr != nil {
			return nil, resolveErr
		}
		if !isOrch {
			return nil, errors.New("orchestrator run not found")
		}
	} else if deps.convs != nil {
		if _, conv, ok := deps.convs.ResolveThreadID(threadID); ok {
			convWorkspace = strings.TrimSpace(conv.Workspace)
		}
	}
	if orchRunID == "" && convWorkspace != "" && reqWorkspace != "" && !sameCanonicalWorkspace(convWorkspace, reqWorkspace) {
		return nil, errors.New("thread outside workspace")
	}
	effectiveWorkspace := convWorkspace
	if effectiveWorkspace == "" && orchRunID == "" {
		effectiveWorkspace = reqWorkspace
	}

	if cmd.Method == "git/status" {
		if deps.gitSvc == nil {
			return gitpanel.StatusResult{
				IsRepo:            false,
				UnsupportedReason: "git_unavailable",
				StagedFiles:       []gitpanel.FileEntry{},
				UnstagedFiles:     []gitpanel.FileEntry{},
			}, nil
		}
		if orchUnsupported != "" {
			return gitpanel.StatusResult{
				IsRepo:            false,
				UnsupportedReason: orchUnsupported,
				StagedFiles:       []gitpanel.FileEntry{},
				UnstagedFiles:     []gitpanel.FileEntry{},
			}, nil
		}
		if (convWorkspace != "" && hoststate.IsStandaloneWorkspace(convWorkspace)) ||
			(orchRunWS != "" && hoststate.IsStandaloneWorkspace(orchRunWS)) ||
			(effectiveWorkspace != "" && hoststate.IsStandaloneWorkspace(effectiveWorkspace)) ||
			effectiveWorkspace == "" {
			return gitpanel.StatusResult{
				IsRepo:            false,
				UnsupportedReason: "standalone_workspace",
				StagedFiles:       []gitpanel.FileEntry{},
				UnstagedFiles:     []gitpanel.FileEntry{},
			}, nil
		}
		st, err := deps.gitSvc.Status(ctx, effectiveWorkspace)
		if err != nil {
			return nil, err
		}
		st.BusyReason = resolveGitBusyReason(deps, threadID, orchRunID, effectiveWorkspace, st.RepoRoot, true)
		return st, nil
	}

	if deps.gitSvc == nil {
		return nil, errors.New("git is unavailable on this host")
	}
	if orchUnsupported != "" {
		return nil, errors.New(orchUnsupported + ": isolated worktree has been cleaned up")
	}
	if (convWorkspace != "" && hoststate.IsStandaloneWorkspace(convWorkspace)) ||
		(orchRunWS != "" && hoststate.IsStandaloneWorkspace(orchRunWS)) ||
		(effectiveWorkspace != "" && hoststate.IsStandaloneWorkspace(effectiveWorkspace)) ||
		effectiveWorkspace == "" {
		return nil, checkpoint.ErrStandaloneWorkspace
	}

	switch cmd.Method {
	case "git/diff":
		var path string
		if json.Unmarshal(p["path"], &path) != nil || strings.TrimSpace(path) == "" {
			return nil, errors.New("path is required")
		}
		var staged bool
		if raw, ok := p["staged"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &staged) != nil {
				return nil, errors.New("staged must be a boolean")
			}
		}
		return deps.gitSvc.Diff(ctx, effectiveWorkspace, path, staged)

	case "git/branches":
		return deps.gitSvc.Branches(ctx, effectiveWorkspace)

	case "git/stashes":
		return deps.gitSvc.Stashes(ctx, effectiveWorkspace)
	}

	// Mutating Git RPCs: resolve canonical repo root, enforce turn/decision/orchestrator fencing + workspace/repo restore locks.
	repoRoot, _, _ := deps.gitSvc.RepoRoot(ctx, effectiveWorkspace)
	if reason := resolveGitBusyReason(deps, threadID, orchRunID, effectiveWorkspace, repoRoot, true); reason != "" {
		return nil, errors.New("workspace_busy: " + reason)
	}
	releaseLocks := make([]func(), 0, 2)
	defer func() {
		for i := len(releaseLocks) - 1; i >= 0; i-- {
			releaseLocks[i]()
		}
	}()
	if deps.coord != nil {
		targets := []string{effectiveWorkspace}
		if repoRoot != "" && !sameCanonicalWorkspace(repoRoot, effectiveWorkspace) {
			canonWS, errWS := hoststate.CanonicalPath(effectiveWorkspace)
			if errWS != nil {
				canonWS = effectiveWorkspace
			}
			canonRoot, errRoot := hoststate.CanonicalPath(repoRoot)
			if errRoot != nil {
				canonRoot = repoRoot
			}
			if canonRoot < canonWS {
				targets = []string{repoRoot, effectiveWorkspace}
			} else {
				targets = []string{effectiveWorkspace, repoRoot}
			}
		}
		for _, target := range targets {
			rel, ok := deps.coord.AcquireRestore(target)
			if !ok {
				return nil, errors.New("workspace_busy: Wait for the active turn in this workspace to finish before changing Git state.")
			}
			releaseLocks = append(releaseLocks, rel)
		}
	}
	if reason := resolveGitBusyReason(deps, threadID, orchRunID, effectiveWorkspace, repoRoot, false); reason != "" {
		return nil, errors.New("workspace_busy: " + reason)
	}

	switch cmd.Method {
	case "git/stage":
		var paths []string
		if raw, ok := p["paths"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &paths) != nil {
				return nil, errors.New("paths must be an array of strings")
			}
		}
		var all, unstage bool
		if raw, ok := p["all"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &all) != nil {
				return nil, errors.New("all must be a boolean")
			}
		}
		if raw, ok := p["unstage"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &unstage) != nil {
				return nil, errors.New("unstage must be a boolean")
			}
		}
		return deps.gitSvc.Stage(ctx, effectiveWorkspace, paths, all, unstage)

	case "git/stage_hunk":
		var path string
		if json.Unmarshal(p["path"], &path) != nil || strings.TrimSpace(path) == "" {
			return nil, errors.New("path is required")
		}
		hunkIndex, idxErr := parseNonNegativeIntParam(p, "hunk_index")
		if idxErr != nil {
			return nil, idxErr
		}
		var unstage bool
		if raw, ok := p["unstage"]; ok && string(bytes.TrimSpace(raw)) != "null" {
			if json.Unmarshal(raw, &unstage) != nil {
				return nil, errors.New("unstage must be a boolean")
			}
		}
		return deps.gitSvc.StageHunk(ctx, effectiveWorkspace, path, hunkIndex, unstage)

	case "git/discard":
		var path string
		if json.Unmarshal(p["path"], &path) != nil || strings.TrimSpace(path) == "" {
			return nil, errors.New("path is required")
		}
		var untracked, confirm bool
		if raw, ok := p["untracked"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &untracked) != nil {
				return nil, errors.New("untracked must be a boolean")
			}
		}
		if raw, ok := p["confirm"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &confirm) != nil {
				return nil, errors.New("confirm must be a boolean")
			}
		}
		return deps.gitSvc.Discard(ctx, effectiveWorkspace, path, untracked, confirm)

	case "git/discard_hunk":
		var path string
		if json.Unmarshal(p["path"], &path) != nil || strings.TrimSpace(path) == "" {
			return nil, errors.New("path is required")
		}
		hunkIndex, idxErr := parseNonNegativeIntParam(p, "hunk_index")
		if idxErr != nil {
			return nil, idxErr
		}
		rawConfirm, hasConfirm := p["confirm"]
		if !hasConfirm || string(bytes.TrimSpace(rawConfirm)) == "null" {
			return nil, errors.New("confirm=true is required to discard hunk changes")
		}
		var confirm bool
		if json.Unmarshal(rawConfirm, &confirm) != nil {
			return nil, errors.New("confirm must be a boolean")
		}
		if !confirm {
			return nil, errors.New("confirm=true is required to discard hunk changes")
		}
		return deps.gitSvc.DiscardHunk(ctx, effectiveWorkspace, path, hunkIndex, confirm)

	case "git/checkout":
		var branch string
		if json.Unmarshal(p["branch"], &branch) != nil || strings.TrimSpace(branch) == "" {
			return nil, errors.New("branch is required")
		}
		var create bool
		if raw, ok := p["create"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &create) != nil {
				return nil, errors.New("create must be a boolean")
			}
		}
		return deps.gitSvc.Checkout(ctx, effectiveWorkspace, branch, create)

	case "git/stash":
		var action, message, ref string
		if json.Unmarshal(p["action"], &action) != nil || strings.TrimSpace(action) == "" {
			return nil, errors.New("action is required")
		}
		if raw, ok := p["message"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &message) != nil {
				return nil, errors.New("message must be a string")
			}
		}
		if raw, ok := p["ref"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &ref) != nil {
				return nil, errors.New("ref must be a string")
			}
		}
		var includeUntracked, confirm bool
		if raw, ok := p["include_untracked"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &includeUntracked) != nil {
				return nil, errors.New("include_untracked must be a boolean")
			}
		}
		if raw, ok := p["confirm"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &confirm) != nil {
				return nil, errors.New("confirm must be a boolean")
			}
		}
		return deps.gitSvc.Stash(ctx, effectiveWorkspace, action, message, ref, includeUntracked, confirm)

	case "git/commit":
		var message string
		if json.Unmarshal(p["message"], &message) != nil || strings.TrimSpace(message) == "" {
			return nil, errors.New("message is required")
		}
		var signoff bool
		if raw, ok := p["signoff"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &signoff) != nil {
				return nil, errors.New("signoff must be a boolean")
			}
		}
		return deps.gitSvc.Commit(ctx, effectiveWorkspace, message, signoff)

	case "git/push":
		var setUpstream bool
		if raw, ok := p["set_upstream"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &setUpstream) != nil {
				return nil, errors.New("set_upstream must be a boolean")
			}
		}
		return deps.gitSvc.Push(ctx, effectiveWorkspace, setUpstream)
	}
	return nil, errors.New("unsupported git command")
}
