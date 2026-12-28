// Package goal provides shared state transitions, validation, and wire
// projections for host-managed Modex Goals across agent runtimes.
package goal

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	MaxObjectiveBytes = 32768
	MaxAutoTurns      = 20
	CompleteMarker    = "[GOAL_COMPLETE]"
	ContinueDelay     = 300 * time.Millisecond
)

// ErrSuperseded indicates a scheduled goal continuation was invalidated by a
// newer user action, goal mutation, or session state change before starting.
var ErrSuperseded = errors.New("goal continuation superseded")

// Record stores the persisted and runtime state of a Modex Goal.
type Record struct {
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

// SetParams captures validated fields from a threads/goal/set command.
type SetParams struct {
	HasObjective bool
	Objective    string
	HasStatus    bool
	Status       string
	HasBudget    bool
	TokenBudget  *int64
}

// Clone returns a deep copy of g (or nil when g is nil).
func Clone(g *Record) *Record {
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

// NormalizeOnLoad ensures a persisted goal has a valid non-zero generation and
// pauses any goal left "active" across a host crash or restart so UI never
// reports a phantom running loop. Returns true if g was mutated.
func NormalizeOnLoad(g *Record) bool {
	if g == nil {
		return false
	}
	changed := false
	if g.Gen == 0 {
		g.Gen = 1
		changed = true
	}
	if g.Status == "active" {
		g.Status = "paused"
		g.AutoTurns = 0
		g.Gen++
		g.UpdatedAt = time.Now().UnixMilli()
		changed = true
	}
	return changed
}

// ValidateReadOnlyParams verifies that threads/goal/get and threads/goal/clear
// only carry thread_id and optional workspace parameters.
func ValidateReadOnlyParams(p map[string]json.RawMessage) error {
	for k := range p {
		if k != "thread_id" && k != "workspace" {
			return errors.New("unknown parameter")
		}
	}
	return nil
}

// ParseSetParams validates a threads/goal/set parameter map.
func ParseSetParams(p map[string]json.RawMessage) (SetParams, error) {
	for k := range p {
		switch k {
		case "thread_id", "workspace", "objective", "status", "token_budget":
		default:
			return SetParams{}, errors.New("unknown parameter")
		}
	}
	var req SetParams
	_, req.HasObjective = p["objective"]
	_, req.HasStatus = p["status"]
	_, req.HasBudget = p["token_budget"]
	if !req.HasObjective && !req.HasStatus && !req.HasBudget {
		return SetParams{}, errors.New("goal update is empty")
	}
	if req.HasObjective {
		var obj string
		if string(p["objective"]) == "null" || json.Unmarshal(p["objective"], &obj) != nil ||
			strings.TrimSpace(obj) == "" || len(obj) > MaxObjectiveBytes || strings.ContainsRune(obj, '\x00') {
			return SetParams{}, errors.New("invalid goal objective")
		}
		req.Objective = strings.TrimSpace(obj)
	}
	if req.HasStatus {
		var status string
		if string(p["status"]) == "null" || json.Unmarshal(p["status"], &status) != nil ||
			(status != "active" && status != "paused") {
			return SetParams{}, errors.New("invalid goal status")
		}
		req.Status = status
	}
	if req.HasBudget {
		var b int64
		if string(p["token_budget"]) == "null" || json.Unmarshal(p["token_budget"], &b) != nil || b <= 0 {
			return SetParams{}, errors.New("invalid token budget")
		}
		req.TokenBudget = &b
	}
	return req, nil
}

// ApplySet computes the next goal Record without mutating prev.
func ApplySet(prev *Record, req SetParams, now int64) (*Record, error) {
	if prev == nil {
		if !req.HasObjective {
			return nil, errors.New("goal objective is required")
		}
		initStatus := "active"
		if req.HasStatus {
			initStatus = req.Status
		}
		return &Record{
			Objective:   req.Objective,
			Status:      initStatus,
			TokenBudget: cloneInt64Ptr(req.TokenBudget),
			CreatedAt:   now,
			UpdatedAt:   now,
			Gen:         1,
		}, nil
	}
	next := Clone(prev)
	if req.HasObjective {
		next.Objective = req.Objective
	}
	if req.HasBudget {
		next.TokenBudget = cloneInt64Ptr(req.TokenBudget)
	}
	if req.HasStatus {
		if req.Status == "active" && next.TokenBudget != nil && next.TokensUsed >= *next.TokenBudget {
			return nil, errors.New("token budget must exceed recorded usage before resuming goal")
		}
		next.Status = req.Status
		if req.Status == "active" {
			next.AutoTurns = 0
		}
	} else if req.HasBudget && next.Status == "active" && next.TokenBudget != nil && next.TokensUsed >= *next.TokenBudget {
		return nil, errors.New("token budget must exceed recorded usage before resuming goal")
	}
	if next.Gen == 0 {
		next.Gen = 1
	}
	next.Gen++
	next.UpdatedAt = now
	return next, nil
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// WireMap projects g into the snake_case JSON object returned by threads/goal/{get,set}.
func WireMap(threadID string, g *Record) map[string]any {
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

// EventPayload projects g into the camelCase payload accepted by bridge.EncodeEvent
// for thread/goal/updated notifications.
func EventPayload(threadID, turnID string, g *Record) map[string]any {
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

// AdvanceAfterTurn updates usage and status on g after a turn finishes, returning
// whether an autonomous continuation turn should be scheduled for goalGen.
func AdvanceAfterTurn(g *Record, turnStatus string, deltaTokens, durMs int64, lastAssistantText string, canContinue bool, now int64) (shouldContinue bool, goalGen uint64) {
	if g == nil {
		return false, 0
	}
	if deltaTokens > 0 {
		g.TokensUsed += deltaTokens
	}
	secs := durMs / 1000
	if durMs > 0 && secs == 0 {
		secs = 1
	}
	if secs > 0 {
		g.TimeUsedSeconds += secs
	}
	g.UpdatedAt = now
	if g.Gen == 0 {
		g.Gen = 1
	}

	if g.Status != "active" {
		return false, 0
	}

	switch {
	case turnStatus == "interrupted":
		g.Status = "paused"
		g.Gen++
	case turnStatus == "failed":
		g.Status = "blocked"
		g.Gen++
	case strings.Contains(lastAssistantText, CompleteMarker):
		g.Status = "complete"
		g.Gen++
	case g.TokenBudget != nil && g.TokensUsed >= *g.TokenBudget:
		g.Status = "budgetLimited"
		g.Gen++
	case g.AutoTurns >= MaxAutoTurns:
		g.Status = "paused"
		g.Gen++
	default:
		shouldContinue = canContinue
		goalGen = g.Gen
	}
	return shouldContinue, goalGen
}

// FormatPrompt builds the autonomous user turn text for a goal kickoff or continuation.
func FormatPrompt(g *Record, first bool) string {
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
	b.WriteString(CompleteMarker)
	b.WriteString(" in your final response.")
	return b.String()
}
