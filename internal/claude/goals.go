package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxGoalObjectiveBytes = 32768
	maxGoalAutoTurns      = 20
	goalCompleteMarker    = "[GOAL_COMPLETE]"
	goalContinueDelay     = 300 * time.Millisecond
)

var errGoalSuperseded = errors.New("goal continuation superseded")

type goalRecord struct {
	Objective       string `json:"objective"`
	Status          string `json:"status"` // "active", "paused", "blocked", "usageLimited", "budgetLimited", "complete"
	TokenBudget     *int64 `json:"token_budget,omitempty"`
	TokensUsed      int64  `json:"tokens_used"`
	TimeUsedSeconds int64  `json:"time_used_seconds"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
	AutoTurns       int    `json:"-"`
	Gen             uint64 `json:"-"`
}

func cloneGoal(g *goalRecord) *goalRecord {
	if g == nil {
		return nil
	}
	cp := *g
	if g.TokenBudget != nil {
		v := *g.TokenBudget
		cp.TokenBudget = &v
	}
	return &cp
}

func goalWireMap(threadID string, g *goalRecord) map[string]any {
	if g == nil {
		return nil
	}
	m := map[string]any{
		"thread_id":         threadID,
		"objective":         g.Objective,
		"status":            g.Status,
		"token_budget":      nil,
		"tokens_used":       g.TokensUsed,
		"time_used_seconds": g.TimeUsedSeconds,
		"created_at":        g.CreatedAt,
		"updated_at":        g.UpdatedAt,
	}
	if g.TokenBudget != nil {
		m["token_budget"] = *g.TokenBudget
	}
	return m
}

func goalEventPayload(threadID, turnID string, g *goalRecord) map[string]any {
	if g == nil {
		return nil
	}
	native := map[string]any{
		"threadId":        threadID,
		"objective":       g.Objective,
		"status":          g.Status,
		"tokenBudget":     nil,
		"tokensUsed":      g.TokensUsed,
		"timeUsedSeconds": g.TimeUsedSeconds,
		"createdAt":       g.CreatedAt,
		"updatedAt":       g.UpdatedAt,
	}
	if g.TokenBudget != nil {
		native["tokenBudget"] = *g.TokenBudget
	}
	out := map[string]any{
		"threadId": threadID,
		"goal":     native,
	}
	if turnID != "" {
		out["turnId"] = turnID
	}
	return out
}

func (r *Router) handleGoalCommand(ctx context.Context, c *chat, method string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	switch method {
	case "threads/goal/get":
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
		}
		var g any
		if c.Goal != nil {
			g = goalWireMap(c.ID, c.Goal)
		}
		r.mu.Unlock()
		return map[string]any{"goal": g}, true, nil

	case "threads/goal/clear":
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
		}
		if c.Goal != nil {
			c.Goal.Gen++
		}
		c.Goal = nil
		if err := r.saveLocked(); err != nil {
			r.mu.Unlock()
			return nil, true, err
		}
		activeEmit := c.emit
		r.mu.Unlock()
		emitEvent(activeEmit, "thread/goal/cleared", map[string]any{"threadId": c.ID})
		return map[string]any{"cleared": true}, true, nil

	case "threads/goal/set":
		_, hasObj := p["objective"]
		_, hasStatus := p["status"]
		_, hasBudget := p["token_budget"]
		if !hasObj && !hasStatus && !hasBudget {
			return nil, true, errors.New("goal update is empty")
		}
		var obj string
		if hasObj {
			if string(p["objective"]) == "null" || json.Unmarshal(p["objective"], &obj) != nil || strings.TrimSpace(obj) == "" || len(obj) > maxGoalObjectiveBytes || strings.ContainsRune(obj, '\x00') {
				return nil, true, errors.New("invalid goal objective")
			}
			obj = strings.TrimSpace(obj)
		}
		var status string
		if hasStatus {
			if string(p["status"]) == "null" || json.Unmarshal(p["status"], &status) != nil || (status != "active" && status != "paused") {
				return nil, true, errors.New("invalid goal status")
			}
		}
		var budget *int64
		if hasBudget {
			var b int64
			if string(p["token_budget"]) == "null" || json.Unmarshal(p["token_budget"], &b) != nil || b <= 0 {
				return nil, true, errors.New("invalid token budget")
			}
			budget = &b
		}

		now := time.Now().Unix()
		r.mu.Lock()
		if c.Deleted {
			r.mu.Unlock()
			return nil, true, errors.New("Claude Code session not found")
		}
		if emit != nil {
			c.emit = emit
		}
		prev := cloneGoal(c.Goal)
		if c.Goal == nil {
			if !hasObj {
				r.mu.Unlock()
				return nil, true, errors.New("goal objective is required")
			}
			initStatus := "active"
			if hasStatus {
				initStatus = status
			}
			c.Goal = &goalRecord{
				Objective:   obj,
				Status:      initStatus,
				TokenBudget: budget,
				CreatedAt:   now,
				UpdatedAt:   now,
				Gen:         1,
			}
		} else {
			if hasObj {
				c.Goal.Objective = obj
			}
			if hasBudget {
				c.Goal.TokenBudget = budget
			}
			if hasStatus {
				if status == "active" && c.Goal.TokenBudget != nil && c.Goal.TokensUsed >= *c.Goal.TokenBudget {
					c.Goal = prev
					r.mu.Unlock()
					return nil, true, errors.New("token budget must exceed recorded usage before resuming goal")
				}
				c.Goal.Status = status
				if status == "active" {
					c.Goal.AutoTurns = 0
				}
			}
			c.Goal.Gen++
			c.Goal.UpdatedAt = now
		}
		if err := r.saveLocked(); err != nil {
			c.Goal = prev
			r.mu.Unlock()
			return nil, true, err
		}
		wire := goalWireMap(c.ID, c.Goal)
		evPayload := goalEventPayload(c.ID, "", c.Goal)
		activeEmit := c.emit
		shouldKickoff := c.Goal.Status == "active" && c.active == "" && !c.starting && !c.nativeTerminal && !r.hasPendingLocked(c.ID) && !r.closing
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

// advanceGoalAfterTurnLocked updates token/time accounting on a completed Claude turn
// and returns an updated goal event payload plus whether an automatic continuation turn
// should be scheduled.
func (r *Router) advanceGoalAfterTurnLocked(c *chat, turnID, turnStatus string, deltaTokens, durMs int64, lastAssistantText string) (ev map[string]any, shouldContinue bool, goalGen uint64) {
	if c.Goal == nil {
		return nil, false, 0
	}
	if deltaTokens > 0 {
		c.Goal.TokensUsed += deltaTokens
	}
	secs := durMs / 1000
	if durMs > 0 && secs == 0 {
		secs = 1
	}
	if secs > 0 {
		c.Goal.TimeUsedSeconds += secs
	}
	c.Goal.UpdatedAt = time.Now().Unix()

	if c.Goal.Status != "active" {
		_ = r.saveLocked()
		return goalEventPayload(c.ID, turnID, c.Goal), false, 0
	}

	switch {
	case turnStatus == "interrupted":
		c.Goal.Status = "paused"
		c.Goal.Gen++
	case turnStatus == "failed":
		c.Goal.Status = "blocked"
		c.Goal.Gen++
	case strings.Contains(lastAssistantText, goalCompleteMarker):
		c.Goal.Status = "complete"
		c.Goal.Gen++
	case c.Goal.TokenBudget != nil && c.Goal.TokensUsed >= *c.Goal.TokenBudget:
		c.Goal.Status = "budgetLimited"
		c.Goal.Gen++
	case c.Goal.AutoTurns >= maxGoalAutoTurns:
		c.Goal.Status = "paused"
		c.Goal.Gen++
	default:
		shouldContinue = !r.closing && !c.Deleted && !c.nativeTerminal
		goalGen = c.Goal.Gen
	}
	_ = r.saveLocked()
	return goalEventPayload(c.ID, turnID, c.Goal), shouldContinue, goalGen
}

func (r *Router) scheduleGoalContinuation(c *chat, expectedGen uint64, immediate bool) {
	r.mu.Lock()
	if r.closing || c.Deleted || c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGen {
		r.mu.Unlock()
		return
	}
	r.bgWG.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.bgWG.Done()
		if !immediate {
			timer := time.NewTimer(goalContinueDelay)
			select {
			case <-r.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		r.mu.Lock()
		if r.closing || c.Deleted || c.nativeTerminal || c.active != "" || c.starting || r.hasPendingLocked(c.ID) ||
			c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGen {
			r.mu.Unlock()
			return
		}
		nextAutoTurn := c.Goal.AutoTurns + 1
		prompt := formatGoalPrompt(c.Goal, nextAutoTurn == 1)
		emit := c.emit
		r.mu.Unlock()

		rawText, _ := json.Marshal(prompt)
		_, _, err := r.startTurn(r.ctx, c, map[string]json.RawMessage{"text": rawText}, emit, true, expectedGen)
		if err != nil {
			if errors.Is(err, errGoalSuperseded) {
				return
			}
			r.mu.Lock()
			if c.Goal != nil && c.Goal.Status == "active" && c.Goal.Gen == expectedGen {
				c.Goal.Status = "blocked"
				c.Goal.Gen++
				c.Goal.UpdatedAt = time.Now().Unix()
				_ = r.saveLocked()
				ev := goalEventPayload(c.ID, "", c.Goal)
				activeEmit := c.emit
				r.mu.Unlock()
				emitEvent(activeEmit, "thread/goal/updated", ev)
				return
			}
			r.mu.Unlock()
		}
	}()
}

func formatGoalPrompt(g *goalRecord, first bool) string {
	var b strings.Builder
	if first {
		b.WriteString("Work toward the following Modex Goal autonomously:\n")
	} else {
		b.WriteString("Continue working toward the active Modex Goal:\n")
	}
	b.WriteString("Objective: ")
	b.WriteString(g.Objective)
	b.WriteString("\n")
	if g.TokenBudget != nil {
		rem := *g.TokenBudget - g.TokensUsed
		if rem < 0 {
			rem = 0
		}
		b.WriteString(fmt.Sprintf("Token budget: %d used / %d total (%d remaining).\n", g.TokensUsed, *g.TokenBudget, rem))
	}
	b.WriteString("When the objective is completely finished and verified, include the exact marker ")
	b.WriteString(goalCompleteMarker)
	b.WriteString(" in your final response.")
	return b.String()
}
