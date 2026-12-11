package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
)

type checkpointRuntimeHooks struct {
	inner      execution.TurnHooks
	convs      *conversation.Store
	skipThread func(string) bool
}

func newCheckpointRuntimeHooks(store checkpoint.Store, convs *conversation.Store, getEmit func() func(string, json.RawMessage)) execution.TurnHooks {
	return newCheckpointRuntimeHooksWithFilter(store, convs, getEmit, nil)
}

func newCheckpointRuntimeHooksWithFilter(
	store checkpoint.Store,
	convs *conversation.Store,
	getEmit func() func(string, json.RawMessage),
	skipThread func(string) bool,
) execution.TurnHooks {
	if store == nil {
		return execution.NoopHooks{}
	}
	inner := checkpoint.ExecutionHooksWithCallback(store, func(cp checkpoint.Checkpoint) {
		if getEmit == nil {
			return
		}
		emit := getEmit()
		if emit == nil {
			return
		}
		payload, err := json.Marshal(map[string]any{
			"threadId":   cp.ThreadID,
			"checkpoint": cp,
		})
		if err == nil {
			emit("thread/checkpoint/created", payload)
		}
	})
	return checkpointRuntimeHooks{inner: inner, convs: convs, skipThread: skipThread}
}

func resolveTurnEventConversation(convs *conversation.Store, ev execution.TurnEvent) execution.TurnEvent {
	if convs != nil && ev.ThreadID != "" {
		if _, conv, ok := convs.ResolveThreadID(ev.ThreadID); ok {
			if ev.ConversationID == "" {
				ev.ConversationID = conv.ID
			}
			if strings.TrimSpace(ev.Workspace) == "" && strings.TrimSpace(conv.Workspace) != "" {
				ev.Workspace = conv.Workspace
			}
		}
	}
	return ev
}

func (h checkpointRuntimeHooks) BeforeTurnStart(ctx context.Context, ev execution.TurnEvent) error {
	if h.skipThread != nil && h.skipThread(ev.ThreadID) {
		return nil
	}
	return h.inner.BeforeTurnStart(ctx, resolveTurnEventConversation(h.convs, ev))
}

func (h checkpointRuntimeHooks) AfterTurnComplete(ctx context.Context, ev execution.TurnEvent) {
	if h.skipThread != nil && h.skipThread(ev.ThreadID) {
		return
	}
	h.inner.AfterTurnComplete(ctx, resolveTurnEventConversation(h.convs, ev))
}

func (h checkpointRuntimeHooks) CancelBeforeStart(ev execution.TurnEvent) {
	if h.skipThread != nil && h.skipThread(ev.ThreadID) {
		return
	}
	if canceller, ok := h.inner.(execution.PendingTurnCanceller); ok && canceller != nil {
		canceller.CancelBeforeStart(resolveTurnEventConversation(h.convs, ev))
	}
}

type coordinatorTurnHooks struct {
	coord *execution.Coordinator
	convs *conversation.Store
	inner execution.TurnHooks
}

func newCoordinatorTurnHooks(coord *execution.Coordinator, convs *conversation.Store, inner execution.TurnHooks) execution.TurnHooks {
	if coord == nil {
		return inner
	}
	return coordinatorTurnHooks{coord: coord, convs: convs, inner: inner}
}

func (h coordinatorTurnHooks) BeforeTurnStart(ctx context.Context, ev execution.TurnEvent) error {
	resolved := resolveTurnEventConversation(h.convs, ev)
	if h.coord != nil {
		return h.coord.CheckAndBeforeStart(ctx, resolved)
	}
	if h.inner != nil {
		return h.inner.BeforeTurnStart(ctx, resolved)
	}
	return nil
}

func (h coordinatorTurnHooks) AfterTurnComplete(ctx context.Context, ev execution.TurnEvent) {
	if h.inner != nil {
		h.inner.AfterTurnComplete(ctx, resolveTurnEventConversation(h.convs, ev))
	}
}

func (h coordinatorTurnHooks) CancelBeforeStart(ev execution.TurnEvent) {
	resolved := resolveTurnEventConversation(h.convs, ev)
	if h.coord != nil {
		h.coord.CancelBeforeStart(resolved)
		return
	}
	if canceller, ok := h.inner.(execution.PendingTurnCanceller); ok && canceller != nil {
		canceller.CancelBeforeStart(resolved)
	}
}

func handleCheckpointCommand(
	ctx context.Context,
	cwd string,
	convs *conversation.Store,
	coord *execution.Coordinator,
	cpStore *checkpoint.GitStore,
	hasPending func(string) bool,
	cmd bridge.Command,
	emit func(string, json.RawMessage),
) (any, error) {
	return handleCheckpointCommandWithOrchestrator(ctx, cwd, convs, coord, cpStore, hasPending, nil, cmd, emit)
}

func handleCheckpointCommandWithOrchestrator(
	ctx context.Context,
	_ string,
	convs *conversation.Store,
	coord *execution.Coordinator,
	cpStore *checkpoint.GitStore,
	hasPending func(string) bool,
	ao *accountsOrchestratorHost,
	cmd bridge.Command,
	emit func(string, json.RawMessage),
) (any, error) {
	if cpStore == nil {
		return nil, errors.New("checkpoints are unavailable on this host")
	}
	p := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		if json.Unmarshal(cmd.Params, &p) != nil || p == nil {
			return nil, errors.New("params must be an object")
		}
	}
	allowed := map[string]bool{"thread_id": true, "workspace": true}
	switch cmd.Method {
	case "checkpoints/list":
		allowed["limit"] = true
	case "checkpoints/preview", "checkpoints/restore":
		allowed["checkpoint_id"] = true
	default:
		return nil, errors.New("unsupported checkpoint command")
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
		return nil, errors.New("checkpoints are not supported for read-only subagent sessions")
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

	convID := ""
	convWorkspace := ""
	orchRunID := ""
	orchRunWS := ""
	orchUnsupported := ""
	if strings.HasPrefix(threadID, orchestratorThreadPrefix) {
		if ao == nil {
			return nil, errors.New("orchestrator checkpoints unavailable")
		}
		var isOrch bool
		var resolveErr error
		orchRunID, convWorkspace, orchRunWS, orchUnsupported, isOrch, resolveErr = ao.ResolveOrchestratorTarget(threadID, reqWorkspace, true)
		if resolveErr != nil {
			return nil, resolveErr
		}
		if !isOrch {
			return nil, errors.New("orchestrator run not found")
		}
	} else if convs != nil {
		if _, conv, ok := convs.ResolveThreadID(threadID); ok {
			convID = conv.ID
			convWorkspace = strings.TrimSpace(conv.Workspace)
		}
	}
	sameWorkspace := sameCanonicalWorkspace
	// Never let a client-supplied workspace override or mask a thread's authoritative workspace.
	if orchRunID == "" && convWorkspace != "" && reqWorkspace != "" && !sameWorkspace(convWorkspace, reqWorkspace) {
		return nil, errors.New("thread outside workspace")
	}
	effectiveWorkspace := convWorkspace
	if effectiveWorkspace == "" && orchRunID == "" {
		effectiveWorkspace = reqWorkspace
	}

	switch cmd.Method {
	case "checkpoints/list":
		limit := 30
		if raw, ok := p["limit"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > checkpoint.MaxCheckpointsPerWorkspace {
				return nil, errors.New("limit must be 1..50")
			}
		}
		if orchUnsupported != "" {
			return map[string]any{
				"data":               []checkpoint.Checkpoint{},
				"unsupported_reason": orchUnsupported,
			}, nil
		}
		if (convWorkspace != "" && hoststate.IsStandaloneWorkspace(convWorkspace)) ||
			(orchRunWS != "" && hoststate.IsStandaloneWorkspace(orchRunWS)) ||
			(effectiveWorkspace != "" && hoststate.IsStandaloneWorkspace(effectiveWorkspace)) {
			return map[string]any{
				"data":               []checkpoint.Checkpoint{},
				"unsupported_reason": "standalone_workspace",
			}, nil
		}
		items, currentID, err := cpStore.ListWithCurrent(ctx, threadID, convID, effectiveWorkspace, limit)
		if errors.Is(err, checkpoint.ErrStandaloneWorkspace) {
			return map[string]any{
				"data":               []checkpoint.Checkpoint{},
				"unsupported_reason": "standalone_workspace",
			}, nil
		}
		if err != nil {
			return nil, err
		}
		if items == nil {
			items = []checkpoint.Checkpoint{}
		}
		return map[string]any{
			"data":                  items,
			"current_checkpoint_id": currentID,
		}, nil

	case "checkpoints/preview":
		var cpID string
		if json.Unmarshal(p["checkpoint_id"], &cpID) != nil || strings.TrimSpace(cpID) == "" {
			return nil, errors.New("checkpoint_id is required")
		}
		if orchUnsupported != "" {
			return nil, errors.New(orchUnsupported + ": isolated worktree has been cleaned up")
		}
		if (convWorkspace != "" && hoststate.IsStandaloneWorkspace(convWorkspace)) ||
			(orchRunWS != "" && hoststate.IsStandaloneWorkspace(orchRunWS)) ||
			(reqWorkspace != "" && hoststate.IsStandaloneWorkspace(reqWorkspace)) {
			return nil, checkpoint.ErrStandaloneWorkspace
		}
		cpWS, err := cpStore.WorkspaceForCheckpoint(threadID, convID, cpID)
		if err != nil {
			return nil, err
		}
		if reqWorkspace != "" && !sameWorkspace(cpWS, reqWorkspace) &&
			(orchRunWS == "" || !sameWorkspace(orchRunWS, reqWorkspace)) {
			return nil, errors.New("thread outside workspace")
		}
		if hoststate.IsStandaloneWorkspace(cpWS) {
			return nil, checkpoint.ErrStandaloneWorkspace
		}
		preview, err := cpStore.PreviewRestore(ctx, threadID, convID, cpID)
		if err != nil {
			return nil, err
		}
		if (orchRunID != "" && ao != nil && ao.IsRunActive(orchRunID)) ||
			(ao != nil && ao.HasActiveRunInWorkspace(cpWS)) {
			preview.Busy = true
			preview.BusyReason = "Wait for the active Orchestrator run to finish or pause before restoring."
		}
		if !preview.Busy && coord != nil {
			if _, active := coord.ActiveInWorkspace(cpWS); active {
				preview.Busy = true
				preview.BusyReason = "Wait for the active turn in this workspace to finish before restoring."
			}
		}
		if !preview.Busy && hasPending != nil && hasPending(threadID) {
			preview.Busy = true
			preview.BusyReason = "Resolve the pending request in this session before restoring."
		}
		return preview, nil

	case "checkpoints/restore":
		var cpID string
		if json.Unmarshal(p["checkpoint_id"], &cpID) != nil || strings.TrimSpace(cpID) == "" {
			return nil, errors.New("checkpoint_id is required")
		}
		if orchUnsupported != "" {
			return nil, errors.New(orchUnsupported + ": isolated worktree has been cleaned up")
		}
		if (convWorkspace != "" && hoststate.IsStandaloneWorkspace(convWorkspace)) ||
			(orchRunWS != "" && hoststate.IsStandaloneWorkspace(orchRunWS)) ||
			(reqWorkspace != "" && hoststate.IsStandaloneWorkspace(reqWorkspace)) {
			return nil, checkpoint.ErrStandaloneWorkspace
		}
		cpWS, err := cpStore.WorkspaceForCheckpoint(threadID, convID, cpID)
		if err != nil {
			return nil, err
		}
		if reqWorkspace != "" && !sameWorkspace(cpWS, reqWorkspace) &&
			(orchRunWS == "" || !sameWorkspace(orchRunWS, reqWorkspace)) {
			return nil, errors.New("thread outside workspace")
		}
		if hoststate.IsStandaloneWorkspace(cpWS) {
			return nil, checkpoint.ErrStandaloneWorkspace
		}
		if (orchRunID != "" && ao != nil && ao.IsRunActive(orchRunID)) ||
			(ao != nil && ao.HasActiveRunInWorkspace(cpWS)) {
			return nil, checkpoint.ErrWorkspaceBusy
		}
		if hasPending != nil && hasPending(threadID) {
			return nil, errors.New("workspace_busy: resolve the pending request before restoring")
		}
		// Atomically acquire the cross-runtime workspace restore lock so no Codex (including
		// nativeClient), Antigravity, or OpenCode turn can start while Restore mutates disk.
		releaseRestore := func() {}
		if coord != nil {
			rel, ok := coord.AcquireRestore(cpWS)
			if !ok {
				return nil, checkpoint.ErrWorkspaceBusy
			}
			releaseRestore = rel
		}
		defer releaseRestore()
		if (orchRunID != "" && ao != nil && ao.IsRunActive(orchRunID)) ||
			(ao != nil && ao.HasActiveRunInWorkspace(cpWS)) {
			return nil, checkpoint.ErrWorkspaceBusy
		}
		if hasPending != nil && hasPending(threadID) {
			return nil, errors.New("workspace_busy: resolve the pending request before restoring")
		}
		res, err := cpStore.Restore(ctx, threadID, convID, cpID)
		if err != nil {
			return nil, err
		}
		if orchRunID != "" && ao != nil {
			ao.OnWorkspaceRestored(orchRunID)
		}
		if emit != nil {
			if payload, encErr := json.Marshal(map[string]any{
				"threadId":           threadID,
				"restored_id":        res.RestoredID,
				"safety_checkpoint":  res.SafetyCheckpoint,
				"undo_checkpoint_id": res.UndoCheckpointID,
			}); encErr == nil {
				emit("thread/checkpoint/restored", payload)
			}
		}
		return res, nil
	}
	return nil, errors.New("unsupported checkpoint command")
}
