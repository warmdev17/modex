package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/warmdev/modex/internal/goal"
)

func (r *Router) handleGoalCommand(ctx context.Context, c *chat, method string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	switch method {
	case "threads/goal/get":
		if err := goal.ValidateReadOnlyParams(p); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
		}
		var g any
		if c.Goal != nil {
			g = goal.WireMap(c.ID, c.Goal)
		}
		r.mu.Unlock()
		return map[string]any{"goal": g}, true, nil

	case "threads/goal/clear":
		if err := goal.ValidateReadOnlyParams(p); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
		}
		prev := goal.Clone(c.Goal)
		if c.Goal != nil {
			c.Goal.Gen++
		}
		c.Goal = nil
		if err := r.saveLocked(); err != nil {
			c.Goal = prev
			r.mu.Unlock()
			return nil, true, err
		}
		activeEmit := c.emit
		r.mu.Unlock()
		emitEvent(activeEmit, "thread/goal/cleared", map[string]any{"threadId": c.ID})
		return map[string]any{"cleared": true}, true, nil

	case "threads/goal/set":
		req, err := goal.ParseSetParams(p)
		if err != nil {
			return nil, true, err
		}
		now := time.Now().Unix()
		r.mu.Lock()
		if c.Deleted {
			r.mu.Unlock()
			return nil, true, errors.New("Antigravity session not found")
		}
		if c.Archived {
			r.mu.Unlock()
			return nil, true, errors.New("archived conversation cannot run a goal")
		}
		if emit != nil {
			c.emit = emit
		}
		prev := goal.Clone(c.Goal)
		next, err := goal.ApplySet(c.Goal, req, now)
		if err != nil {
			r.mu.Unlock()
			return nil, true, err
		}
		c.Goal = next
		if err := r.saveLocked(); err != nil {
			c.Goal = prev
			r.mu.Unlock()
			return nil, true, err
		}
		wire := goal.WireMap(c.ID, c.Goal)
		evPayload := goal.EventPayload(c.ID, "", c.Goal)
		activeEmit := c.emit
		shouldKickoff := c.Goal.Status == "active" && c.active == "" && !c.setting &&
			!c.optionsDirty && !c.ModeRestoreRequired && !r.hasPendingDecisionsLocked(c.ID) && !r.closing
		goalGen := c.Goal.Gen
		r.mu.Unlock()

		emitEvent(activeEmit, "thread/goal/updated", evPayload)
		if shouldKickoff {
			r.scheduleGoalContinuation(c, goalGen, true)
		}
		return map[string]any{"goal": wire}, true, nil
	}
	return nil, true, errors.New("unsupported goal method")
}

func (r *Router) scheduleGoalContinuation(c *chat, expectedGen uint64, immediate bool) {
	r.mu.Lock()
	r.scheduleGoalContinuationLocked(c, expectedGen, immediate)
	r.mu.Unlock()
}

func (r *Router) advanceGoalAfterTurnLocked(c *chat, turnID, turnStatus string, deltaTokens, durMs int64, lastAssistantText string) (ev map[string]any, shouldContinue bool, goalGen uint64) {
	if c.Goal == nil {
		return nil, false, 0
	}
	now := time.Now().Unix()
	draining := r.coordinator != nil && r.coordinator.IsDraining()
	canContinue := !r.closing && !c.Deleted && !c.Archived && !draining
	shouldContinue, goalGen = goal.AdvanceAfterTurn(c.Goal, turnStatus, deltaTokens, durMs, lastAssistantText, canContinue, now)
	if draining && c.Goal.Status == "active" {
		c.Goal.Status = "paused"
		c.Goal.Gen++
		c.Goal.UpdatedAt = now
		shouldContinue = false
	}
	_ = r.saveLocked()
	return goal.EventPayload(c.ID, turnID, c.Goal), shouldContinue, goalGen
}

func (r *Router) scheduleGoalContinuationLocked(c *chat, expectedGen uint64, immediate bool) {
	if r.closing || c.Deleted || c.Archived || c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGen {
		return
	}
	r.goalWG.Add(1)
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
		r.mu.Lock()
		coord := r.coordinator
		r.mu.Unlock()
		if coord != nil {
			releaseDrain, admitErr := coord.AdmitAutoTurn()
			if admitErr != nil {
				r.mu.Lock()
				if c.Goal != nil && c.Goal.Status == "active" && c.Goal.Gen == expectedGen {
					c.Goal.Status = "paused"
					c.Goal.Gen++
					c.Goal.UpdatedAt = time.Now().Unix()
					_ = r.saveLocked()
					ev := goal.EventPayload(c.ID, "", c.Goal)
					activeEmit := c.emit
					r.mu.Unlock()
					emitEvent(activeEmit, "thread/goal/updated", ev)
					return
				}
				r.mu.Unlock()
				return
			}
			defer releaseDrain()
		}
		r.mu.Lock()
		if r.closing || c.Deleted || c.Archived || c.active != "" || c.setting ||
			c.optionsDirty || c.ModeRestoreRequired || r.hasPendingDecisionsLocked(c.ID) ||
			c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGen {
			r.mu.Unlock()
			return
		}
		nextAutoTurn := c.Goal.AutoTurns + 1
		prompt := goal.FormatPrompt(c.Goal, nextAutoTurn == 1)
		emit := c.emit
		r.mu.Unlock()

		rawText, _ := json.Marshal(prompt)
		turnCtx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
		_, _, err := r.startTurn(turnCtx, c, map[string]json.RawMessage{"text": rawText}, emit, true, expectedGen)
		cancel()
		if err != nil {
			if errors.Is(err, goal.ErrSuperseded) {
				return
			}
			r.mu.Lock()
			if c.Goal != nil && c.Goal.Status == "active" && c.Goal.Gen == expectedGen {
				c.Goal.Status = "blocked"
				c.Goal.Gen++
				c.Goal.UpdatedAt = time.Now().Unix()
				_ = r.saveLocked()
				ev := goal.EventPayload(c.ID, "", c.Goal)
				activeEmit := c.emit
				r.mu.Unlock()
				emitEvent(activeEmit, "thread/goal/updated", ev)
				return
			}
			r.mu.Unlock()
		}
	}()
}
