package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/goal"
)

var errNoGoal = errors.New("no goal configured")

func (r *Router) isClosing() bool {
	r.mu.Lock()
	closing := r.closing || (r.ctx != nil && r.ctx.Err() != nil)
	r.mu.Unlock()
	return closing
}

func (r *Router) emitGoalEvent(emit func(string, json.RawMessage), method string, payload map[string]any) {
	if emit == nil {
		r.mu.Lock()
		emit = r.emit
		r.mu.Unlock()
	}
	if emit == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	emit(method, raw)
}

func (r *Router) handleGoalCommand(ctx context.Context, chat registeredChat, method string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	switch method {
	case "threads/goal/get":
		if err := goal.ValidateReadOnlyParams(p); err != nil {
			return nil, true, err
		}
		cur, ok := r.registry.get(chat.ID)
		if !ok {
			return nil, true, errors.New("OpenCode session not found")
		}
		var g any
		if cur.Goal != nil {
			g = goal.WireMap(cur.ID, cur.Goal)
		}
		return map[string]any{"goal": g}, true, nil

	case "threads/goal/clear":
		if err := goal.ValidateReadOnlyParams(p); err != nil {
			return nil, true, err
		}
		if _, err := r.registry.updateGoal(chat.ID, func(cur registeredChat) (*goal.Record, error) {
			if cur.Goal != nil {
				cur.Goal.Gen++
			}
			return nil, nil
		}); err != nil {
			return nil, true, err
		}
		r.emitGoalEvent(emit, "thread/goal/cleared", map[string]any{"threadId": chat.ID})
		return map[string]any{"cleared": true}, true, nil

	case "threads/goal/set":
		req, err := goal.ParseSetParams(p)
		if err != nil {
			return nil, true, err
		}
		now := time.Now().Unix()
		updated, err := r.registry.updateGoal(chat.ID, func(cur registeredChat) (*goal.Record, error) {
			if cur.Archived {
				return nil, errors.New("archived conversation cannot run a goal")
			}
			return goal.ApplySet(cur.Goal, req, now)
		})
		if err != nil {
			return nil, true, err
		}
		wire := goal.WireMap(updated.ID, updated.Goal)
		evPayload := goal.EventPayload(updated.ID, "", updated.Goal)
		r.emitGoalEvent(emit, "thread/goal/updated", evPayload)

		if updated.Goal != nil && updated.Goal.Status == "active" && !r.IsThreadBusy(updated.ID) && !r.isClosing() {
			r.scheduleGoalContinuation(updated.ID, updated.Goal.Gen, true)
		}
		return map[string]any{"goal": wire}, true, nil
	}
	return nil, true, errors.New("unsupported goal method")
}

func (r *Router) onTurnSettled(source, workspace string, st TurnSettlement) {
	chat, ok := r.findNativeForSource(source, workspace, st.SessionID)
	if !ok {
		return
	}
	var (
		shouldContinue bool
		goalGen        uint64
	)
	updated, err := r.registry.updateGoal(chat.ID, func(cur registeredChat) (*goal.Record, error) {
		if cur.Goal == nil {
			return nil, errNoGoal
		}
		now := time.Now().Unix()
		coord := r.executionCoordinator()
		draining := coord != nil && coord.IsDraining()
		canContinue := !r.isClosing() && !cur.Archived && !cur.Dismissed && !draining
		shouldContinue, goalGen = goal.AdvanceAfterTurn(
			cur.Goal, st.Status, st.DeltaTokens, st.DurationMs, st.LastAssistantText, canContinue, now,
		)
		if draining && cur.Goal.Status == "active" {
			cur.Goal.Status = "paused"
			cur.Goal.Gen++
			cur.Goal.UpdatedAt = now
			shouldContinue = false
		}
		return cur.Goal, nil
	})
	if err != nil {
		return
	}
	r.emitGoalEvent(nil, "thread/goal/updated", goal.EventPayload(updated.ID, st.TurnID, updated.Goal))
	if shouldContinue {
		r.scheduleGoalContinuation(updated.ID, goalGen, false)
	}
}

func (r *Router) markGoalBlocked(threadID string, expectedGen uint64) {
	updated, err := r.registry.updateGoal(threadID, func(cur registeredChat) (*goal.Record, error) {
		if cur.Goal == nil || cur.Goal.Status != "active" || cur.Goal.Gen != expectedGen {
			return nil, goal.ErrSuperseded
		}
		cur.Goal.Status = "blocked"
		cur.Goal.Gen++
		cur.Goal.UpdatedAt = time.Now().Unix()
		return cur.Goal, nil
	})
	if err != nil {
		return
	}
	r.emitGoalEvent(nil, "thread/goal/updated", goal.EventPayload(updated.ID, "", updated.Goal))
}

func (r *Router) pauseGoalOnDrain(threadID string, expectedGen uint64) {
	updated, err := r.registry.updateGoal(threadID, func(cur registeredChat) (*goal.Record, error) {
		if cur.Goal == nil || cur.Goal.Status != "active" || cur.Goal.Gen != expectedGen {
			return nil, goal.ErrSuperseded
		}
		cur.Goal.Status = "paused"
		cur.Goal.Gen++
		cur.Goal.UpdatedAt = time.Now().Unix()
		return cur.Goal, nil
	})
	if err != nil {
		return
	}
	r.emitGoalEvent(nil, "thread/goal/updated", goal.EventPayload(updated.ID, "", updated.Goal))
}

func (r *Router) scheduleGoalContinuation(threadID string, expectedGen uint64, immediate bool) {
	r.mu.Lock()
	if r.closing || (r.ctx != nil && r.ctx.Err() != nil) {
		r.mu.Unlock()
		return
	}
	r.goalWG.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.goalWG.Done()
		if !immediate {
			timer := time.NewTimer(goal.ContinueDelay)
			select {
			case <-r.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		if r.isClosing() {
			return
		}
		if coord := r.executionCoordinator(); coord != nil {
			releaseDrain, admitErr := coord.AdmitAutoTurn()
			if admitErr != nil {
				r.pauseGoalOnDrain(threadID, expectedGen)
				return
			}
			defer releaseDrain()
		}
		chat, ok := r.registry.get(threadID)
		if !ok || chat.Archived || chat.Goal == nil || chat.Goal.Status != "active" || chat.Goal.Gen != expectedGen {
			return
		}
		if r.IsThreadBusy(threadID) {
			return
		}
		turnCtx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
		defer cancel()

		w, err := r.workspaceFor(chat.Source, chat.Workspace)
		if err != nil {
			r.markGoalBlocked(threadID, expectedGen)
			return
		}
		sess, err := w.client.ReadSession(turnCtx, chat.Native)
		if err != nil {
			r.markGoalBlocked(threadID, expectedGen)
			return
		}
		if sessionExternallyBusy(sess) {
			r.markGoalBlocked(threadID, expectedGen)
			return
		}

		prompt := goal.FormatPrompt(chat.Goal, chat.Goal.AutoTurns == 0)

		r.mu.Lock()
		emit := r.emit
		r.mu.Unlock()
		params, _ := json.Marshal(map[string]any{
			"thread_id": chat.ID,
			"workspace": chat.Workspace,
			"text":      prompt,
		})
		if _, _, err := r.handleInternal(turnCtx, bridge.Command{Method: "turn/start", Params: params}, emit, true, expectedGen); err != nil {
			if errors.Is(err, goal.ErrSuperseded) {
				return
			}
			r.markGoalBlocked(threadID, expectedGen)
		}
	}()
}
