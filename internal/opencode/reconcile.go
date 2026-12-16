package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/execution"
)

func findLatestUserTurnID(ctx context.Context, client *Client, sessionID string, maxMessages int) (turnID string, msgs []message, err error) {
	if maxMessages <= 0 {
		maxMessages = 100
	}
	cursor := ""
	seen := map[string]bool{}
	for len(msgs) < maxMessages {
		limit := min(50, maxMessages-len(msgs))
		page, pErr := client.ListMessagesPage(ctx, sessionID, limit, "desc", cursor)
		if pErr != nil {
			return "", nil, pErr
		}
		msgs = append(msgs, page.Data...)
		if id := latestUserTurnIDDesc(page.Data); id != "" {
			return id, msgs, nil
		}
		if len(page.Data) == 0 || page.Cursor.Next == nil || *page.Cursor.Next == "" || seen[*page.Cursor.Next] {
			break
		}
		cursor = *page.Cursor.Next
		seen[cursor] = true
	}
	return "", msgs, nil
}

// InterruptTurn validates turn identity, forwards POST /api/session/{id}/interrupt
// to both the parent session and any active same-workspace subagent sessions,
// and reconciles tracked (including waiting_subagents) and post-restart turns.
func InterruptTurn(ctx context.Context, client *Client, synth *Synthesizer, sessionID, expected string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
	if expected == "" {
		return nil, errors.New("turn is no longer active")
	}
	opCtx, opCancel := context.WithTimeout(ctx, 10*time.Second)
	defer opCancel()

	untracked := false
	waitingSubagents := false
	var busyChildren []session
	childrenChecked := false
	loadBusyChildren := func() []session {
		if childrenChecked || client == nil {
			return busyChildren
		}
		childrenChecked = true
		children, err := client.ListChildSessions(opCtx, sessionID)
		if err == nil {
			busyChildren = busyChildSessions(children, client.cwd)
		}
		return busyChildren
	}

	active, ok := synth.ActiveTurn(sessionID)
	hasTrackedChildren := false
	if ok {
		if active != expected {
			return nil, errors.New("turn is no longer active")
		}
		_, waitingSubagents = synth.WaitingSubagents(sessionID)
		hasTrackedChildren = len(synth.waitingChildIDs(sessionID)) > 0
	} else if active != "" {
		// Allow cancelling a still-running background subagent turn (oc-subwait:*)
		// surfaced by threads/read after the previous parent turn completed cleanly.
		if !strings.HasPrefix(expected, "oc-subwait") || synth.TerminalStatus(sessionID) != "completed" {
			return nil, errors.New("turn is no longer active")
		}
		busy := loadBusyChildren()
		if len(busy) == 0 || expected != subagentWaitTurnID(busy) {
			return nil, errors.New("turn is no longer active")
		}
		untracked = true
	} else {
		if synth.IsStarting(sessionID) {
			return nil, errors.New("turn is no longer active")
		}
		latest, msgs, err := findLatestUserTurnID(opCtx, client, sessionID, 100)
		if err != nil {
			return nil, errors.New("cannot verify OpenCode session state")
		}
		matched := false
		if latest != "" && latest == expected {
			matched = true
		} else if strings.HasPrefix(expected, "oc-subwait") {
			if busy := loadBusyChildren(); len(busy) > 0 && expected == subagentWaitTurnID(busy) {
				matched = true
			}
		} else if len(msgs) == 0 {
			sess, readErr := client.ReadSession(opCtx, sessionID)
			if readErr == nil && sessionExternallyBusy(sess) {
				matched = true
			} else if busy := loadBusyChildren(); len(busy) > 0 {
				matched = true
			}
		}
		if !matched {
			return nil, errors.New("turn is no longer active")
		}
		if curID, curActive := synth.ActiveTurn(sessionID); curActive || curID != "" || synth.IsStarting(sessionID) {
			return nil, errors.New("turn is no longer active")
		}
		untracked = true
	}
	raw, err := client.Call(opCtx, "turn/interrupt", params, emit)
	if err != nil {
		return nil, err
	}
	var v struct {
		Interrupted bool `json:"interrupted"`
	}
	_ = json.Unmarshal(raw, &v)

	// Interrupt any active child subagent sessions under the shared 10s bound.
	anyChildInterrupted := false
	if waitingSubagents || hasTrackedChildren || strings.HasPrefix(expected, "oc-subwait") || (untracked && !v.Interrupted) {
		for _, child := range loadBusyChildren() {
			if opCtx.Err() != nil {
				break
			}
			childOK, childErr := client.Interrupt(opCtx, child.ID)
			if childErr == nil && childOK {
				anyChildInterrupted = true
			}
		}
	}
	interrupted := v.Interrupted || anyChildInterrupted
	outRaw := raw
	if anyChildInterrupted && !v.Interrupted {
		if merged, mErr := json.Marshal(map[string]any{"interrupted": true}); mErr == nil {
			outRaw = merged
		}
	}

	if untracked {
		status := "completed"
		if interrupted {
			status = "interrupted"
		}
		if !synth.CompleteUntrackedTurn(sessionID, expected, status) {
			return nil, errors.New("turn is no longer active")
		}
	} else if waitingSubagents || (anyChildInterrupted && !v.Interrupted) {
		synth.MarkInterrupted(sessionID, expected)
		synth.CompleteIdleTurn(sessionID, expected, 0)
	} else if interrupted {
		synth.MarkInterrupted(sessionID, expected)
	} else if sess, readErr := client.ReadSession(opCtx, sessionID); readErr == nil && !sessionExternallyBusy(sess) {
		synth.CompleteIdleTurn(sessionID, expected, 0)
	} else if !synth.CompleteIdleTurn(sessionID, expected, 3*time.Second) {
		// Return a transient error (not matching "no longer active") so
		// Android unlocks its Stop button and allows retrying.
		return nil, errors.New("turn is still starting; retry stop")
	}
	return outRaw, nil
}

// SteerTurn delivers a follow-up prompt to an active OpenCode turn. When the
// parent session is idle waiting on running subagents (tracked or post-restart),
// it omits delivery="steer" so OpenCode accepts the prompt on the idle parent
// and transitions the unified execution back to working under the same turn ID.
func SteerTurn(ctx context.Context, client *Client, synth *Synthesizer, sessionID, expected, dir string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
	if expected == "" {
		return nil, errors.New("turn is no longer active")
	}
	values, _ := params.(map[string]any)
	releaseSteer, waiting, trackedOK := synth.BeginSteer(sessionID, expected)
	defer releaseSteer()

	untracked := false
	var hydratedStart time.Time
	var anchorBeforeID string

	if !trackedOK {
		active, ok := synth.ActiveTurn(sessionID)
		if ok {
			return nil, errors.New("turn is no longer active")
		}
		if active != "" && (!strings.HasPrefix(expected, "oc-subwait") || synth.TerminalStatus(sessionID) != "completed") {
			return nil, errors.New("turn is no longer active")
		}
		if synth.IsStarting(sessionID) {
			return nil, errors.New("turn is no longer active")
		}
		// Guard against concurrent SSE maybeQueueWakeup while steer RPC is in flight.
		doneStart := synth.BeginStart(sessionID)
		defer doneStart()

		cCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		children, err := client.ListChildSessions(cCtx, sessionID)
		cancel()
		if err != nil {
			return nil, errors.New("turn is no longer active")
		}
		busy := busyChildSessions(children, client.cwd)
		if len(busy) == 0 {
			return nil, errors.New("turn is no longer active")
		}
		latest, msgs, err := findLatestUserTurnID(ctx, client, sessionID, 100)
		if err != nil {
			return nil, errors.New("cannot verify OpenCode session state")
		}
		if (latest == "" || latest != expected) && expected != subagentWaitTurnID(busy) {
			return nil, errors.New("turn is no longer active")
		}
		if len(msgs) > 0 {
			anchorBeforeID = msgs[0].ID
		}
		hydratedStart = earliestWaitingStartTime(msgs, busy)
		waiting = true
		untracked = true
	}

	callParams := params
	if waiting && values != nil {
		copied := make(map[string]any, len(values)+1)
		for k, v := range values {
			copied[k] = v
		}
		copied["omitDelivery"] = true
		callParams = copied
	}
	raw, err := client.Call(ctx, "turn/steer", callParams, emit)
	if err != nil {
		return nil, err
	}
	var resp struct {
		UserMessageID string `json:"userMessageId"`
	}
	_ = json.Unmarshal(raw, &resp)
	if untracked {
		synth.HydrateWaitingTurn(sessionID, expected, dir, resp.UserMessageID, anchorBeforeID, hydratedStart)
	} else if waiting {
		synth.ResumeFromSubagentWait(sessionID, resp.UserMessageID)
	}
	return raw, nil
}

func earliestWaitingStartTime(messagesDesc []message, busyChildren []session) time.Time {
	for _, m := range messagesDesc {
		if (m.Type == "user" || m.Type == "synthetic") && m.Time.Created > 1_000_000_000_000 {
			return time.UnixMilli(m.Time.Created)
		}
	}
	var earliest int64
	for _, c := range busyChildren {
		ts := c.Time.Created
		if c.Time.Busy != nil && *c.Time.Busy > 1_000_000_000_000 && (ts == 0 || *c.Time.Busy < ts) {
			ts = *c.Time.Busy
		}
		if ts > 1_000_000_000_000 && (earliest == 0 || ts < earliest) {
			earliest = ts
		}
	}
	if earliest > 0 {
		return time.UnixMilli(earliest)
	}
	return time.Now()
}

func latestUserTurnIDDesc(messages []message) string {
	for _, m := range messages {
		if m.Type == "user" || m.Type == "synthetic" {
			if m.Metadata.TurnID != "" {
				return m.Metadata.TurnID
			}
			if m.ID != "" {
				return m.ID
			}
		}
	}
	return ""
}

// Reconcile fills in terminal state and parts missed by a dropped SSE stream.
// It is idempotent: existing items/outputs are never emitted twice.
func (s *Synthesizer) Reconcile(session session, messages []message) {
	_ = s.reconcileWithChildren(session, messages, nil, nil)
}

func (s *Synthesizer) reconcile(session session, messages []message, expected *turnState) bool {
	return s.reconcileWithChildren(session, messages, expected, nil)
}

func (s *Synthesizer) reconcileWithChildren(session session, messages []message, expected *turnState, busyChildren []string) bool {
	return s.reconcileWithChildrenEpoch(session, messages, expected, busyChildren, 0)
}

func (s *Synthesizer) reconcileWithChildrenEpoch(session session, messages []message, expected *turnState, busyChildren []string, expectedEpoch uint64) bool {
	var emitUsage bool
	var needsWakeCheck bool
	var lastSnap, totalSnap *tokenUsage
	var preCtxWindow int64
	if s.ContextWindow != nil {
		preCtxWindow = s.ContextWindow(session.ID)
	}
	s.mu.Lock()
	state := s.turns[session.ID]
	if state == nil || state.completed || state.userID == "" || expected != nil && state != expected {
		s.mu.Unlock()
		return false
	}
	// Discard stale pre-wake poll snapshots when SSE or steer bumped wakeEpoch concurrently.
	if expected != nil && state.wakeEpoch != expectedEpoch {
		s.mu.Unlock()
		return false
	}

	// If held open in waiting_subagents, check whether the parent woke up
	// (new messages past the recorded idle marker, or sessionExternallyBusy).
	if state.waitingSubagents {
		postIdleIdx := -1
		if state.waitingIdleAnchorID != "" {
			for i, item := range messages {
				if item.ID == state.waitingIdleAnchorID {
					if i+1 < len(messages) {
						postIdleIdx = i + 1
					}
					break
				}
			}
		}
		if sessionExternallyBusy(session) || postIdleIdx >= 0 {
			state.waitingSubagents = false
			state.subagentsClearedAt = time.Time{}
			state.pendingIdleOutcome = ""
			state.wokeAt = time.Now()
			state.wakeEpoch++
			state.activeChildIDs = append([]string(nil), busyChildren...)
			if postIdleIdx >= 0 && messages[postIdleIdx].ID != "" {
				state.historyAnchor = messages[postIdleIdx].ID
				state.anchorBeforeID = ""
			} else if state.waitingIdleAnchorID != "" {
				state.anchorBeforeID = state.waitingIdleAnchorID
				state.historyAnchor = "oc-wake:" + state.userID
			}
			state.waitingIdleAnchorID = ""
			if s.coordinator != nil {
				key := s.coordinatorIDLocked(session.ID)
				s.coordinator.SetActiveSubagents(key, busyChildren)
				s.coordinator.SetParentBusy(key, true)
			}
			s.emitExecutionUpdatedLocked(state, execution.PhaseWorking, len(busyChildren))
		} else {
			if state.steeringInFlight > 0 {
				state.subagentsClearedAt = time.Time{}
				s.mu.Unlock()
				return false
			}
			if len(busyChildren) > 0 {
				changed := !sameStringSlice(state.activeChildIDs, busyChildren)
				state.activeChildIDs = append([]string(nil), busyChildren...)
				state.subagentsClearedAt = time.Time{}
				if s.coordinator != nil {
					key := s.coordinatorIDLocked(session.ID)
					s.coordinator.SetActiveSubagents(key, busyChildren)
					s.coordinator.SetParentBusy(key, false)
				}
				if changed {
					s.emitExecutionUpdatedLocked(state, execution.PhaseWaitingSubagents, len(busyChildren))
				}
				s.mu.Unlock()
				return false
			}
			// All subagents just settled while parent is still idle: wait one brief
			// grace window in case OpenCode's child-to-parent callback wakes the parent.
			now := time.Now()
			if state.subagentsClearedAt.IsZero() {
				state.subagentsClearedAt = now
				state.activeChildIDs = nil
				if s.coordinator != nil {
					s.coordinator.SetActiveSubagents(s.coordinatorIDLocked(session.ID), nil)
				}
				s.mu.Unlock()
				return false
			}
			if now.Sub(state.subagentsClearedAt) < s.effectiveSubagentSettleGraceLocked() {
				s.mu.Unlock()
				return false
			}
			s.complete(state, reconcileTerminalStatus(state, state.pendingIdleOutcome))
			s.mu.Unlock()
			s.drainHooks()
			return false
		}
	}

	start := -1
	if strings.HasPrefix(state.historyAnchor, "oc-cmd:") || strings.HasPrefix(state.historyAnchor, "oc-wake:") {
		if state.anchorBeforeID == "" {
			if len(messages) > 0 {
				start = 0
			}
		} else {
			for i, item := range messages {
				if item.ID == state.anchorBeforeID {
					if i+1 < len(messages) {
						start = i + 1
					}
					break
				}
			}
		}
		if start >= 0 && messages[start].ID != "" {
			state.historyAnchor = messages[start].ID
		}
	} else {
		for i, item := range messages {
			if item.ID == state.historyAnchor {
				start = i
				break
			}
		}
	}
	if start < 0 {
		// If a slow 204 command or autonomous wake-up was transiently busy without ever creating a message,
		// complete it once OpenCode reports idle past a short grace window (anchored at wokeAt when woken
		// from waiting_subagents, never the stale original startedAt).
		graceAnchor := state.startedAt
		if !state.wokeAt.IsZero() {
			graceAnchor = state.wokeAt
		}
		if (strings.HasPrefix(state.historyAnchor, "oc-cmd:") || strings.HasPrefix(state.historyAnchor, "oc-wake:")) &&
			state.steeringInFlight == 0 && !sessionExternallyBusy(session) && len(busyChildren) == 0 && time.Since(graceAnchor) > 3*time.Second {
			s.complete(state, "completed")
		}
		s.mu.Unlock()
		s.drainHooks()
		return false
	}
	anchorCreated := messages[start].Time.Created
	sawIdle := false
	idleIdx := -1
	idleOutcome := ""
	for i, item := range messages[start:] {
		if item.Type == "idle" {
			sawIdle = true
			idleIdx = start + i
			idleOutcome = item.Outcome
			break
		}
		if item.ID != "" {
			state.historyAnchor = item.ID
		}
		if item.Type != "assistant" {
			continue
		}
		s.noteAssistant(state, item.ID)
		if text := assistantText(item); text != "" {
			s.finishText(state, item.ID, text)
		}
		ordinal := 0
		for _, part := range item.Content {
			switch part.Type {
			case "reasoning":
				s.finishReasoning(state, item.ID, ordinal, part.Text)
				ordinal++
			case "tool":
				call := part.toolCall()
				id := call.CallID
				if id == "" {
					id = call.ID
				}
				name := call.Tool
				if name == "" {
					name = call.Name
				}
				s.ensureToolStarted(state, id, name)
				status := toolStatus(call.State.Status)
				if status == "completed" || status == "failed" {
					s.completeTool(state, id, toolOutput(call), status)
				}
			}
		}
		if messageFailed(item) {
			state.failed = true
		}
	}
	if latest := latestContextTokens(messages[start:]); latest != nil {
		if s.lastUsage == nil {
			s.lastUsage = map[string]tokenUsage{}
		}
		if prev, ok := s.lastUsage[session.ID]; !ok || prev != *latest {
			s.lastUsage[session.ID] = *latest
			emitUsage = true
		}
		v := *latest
		lastSnap = &v
	} else if prev, ok := s.lastUsage[session.ID]; ok && prev.totalTokens() > 0 {
		v := prev
		lastSnap = &v
	}
	if session.Tokens != nil && session.Tokens.totalTokens() > 0 {
		if s.lastTotal == nil {
			s.lastTotal = map[string]tokenUsage{}
		}
		if prev, ok := s.lastTotal[session.ID]; !ok || prev != *session.Tokens {
			s.lastTotal[session.ID] = *session.Tokens
			emitUsage = true
		}
		v := *session.Tokens
		totalSnap = &v
	} else if prev, ok := s.lastTotal[session.ID]; ok && prev.totalTokens() > 0 {
		v := prev
		totalSnap = &v
	}
	if emitUsage {
		if usage := projectTokenUsage(lastSnap, totalSnap, preCtxWindow); usage != nil {
			s.emitEvent("thread/tokenUsage/updated", map[string]any{
				"threadId":   session.ID,
				"tokenUsage": usage,
			})
		}
		emitUsage = false
	}
	holdWaitingSubagents := func(outcome string) bool {
		if len(busyChildren) == 0 || state.interrupted || state.failed || reconcileTerminalStatus(state, outcome) != "completed" {
			return false
		}
		state.waitingSubagents = true
		state.waitingSince = time.Now()
		state.subagentsClearedAt = time.Time{}
		state.pendingIdleOutcome = outcome
		state.activeChildIDs = append([]string(nil), busyChildren...)
		if sawIdle && idleIdx >= 0 && messages[idleIdx].ID != "" {
			state.waitingIdleAnchorID = messages[idleIdx].ID
			state.historyAnchor = messages[idleIdx].ID
			state.anchorBeforeID = ""
		} else if len(messages) > 0 && messages[len(messages)-1].ID != "" {
			// When idle came from session.Time.Idle without an idle message item,
			// anchor on the last seen message so post-wake output is detected.
			state.waitingIdleAnchorID = messages[len(messages)-1].ID
			state.historyAnchor = messages[len(messages)-1].ID
			state.anchorBeforeID = ""
		}
		if s.coordinator != nil {
			key := s.coordinatorIDLocked(session.ID)
			s.coordinator.SetActiveSubagents(key, busyChildren)
			s.coordinator.SetParentBusy(key, false)
		}
		s.emitExecutionUpdatedLocked(state, execution.PhaseWaitingSubagents, len(busyChildren))
		return true
	}
	if sawIdle {
		hasPostIdleWork := sessionExternallyBusy(session) || (idleIdx >= 0 && idleIdx+1 < len(messages))
		if hasPostIdleWork && len(busyChildren) > 0 && !state.interrupted && !state.failed && reconcileTerminalStatus(state, idleOutcome) == "completed" {
			// Parent already resumed past idle_1 in the same poll window while children run:
			// advance anchor past idle_1 and stay working under the same active turn.
			if idleIdx >= 0 && idleIdx+1 < len(messages) && messages[idleIdx+1].ID != "" {
				state.historyAnchor = messages[idleIdx+1].ID
				state.anchorBeforeID = ""
			} else if idleIdx >= 0 && messages[idleIdx].ID != "" {
				state.anchorBeforeID = messages[idleIdx].ID
				state.historyAnchor = "oc-wake:" + state.userID
			}
			state.wokeAt = time.Now()
			state.wakeEpoch++
			if s.coordinator != nil {
				key := s.coordinatorIDLocked(session.ID)
				s.coordinator.SetActiveSubagents(key, busyChildren)
				s.coordinator.SetParentBusy(key, true)
			}
		} else if !holdWaitingSubagents(idleOutcome) {
			s.complete(state, reconcileTerminalStatus(state, idleOutcome))
			if hasPostIdleWork {
				// A fast autonomous wake-up (e.g. subagent callback) already started
				// before our 1s poll tick observed idle_1; record the idle timestamp
				// (when available) as completedAt so the wake check recognizes the new
				// busy cycle instead of comparing against the delayed poll clock.
				if session.Time.Idle != nil && *session.Time.Idle > 0 {
					state.completedAt = time.UnixMilli(*session.Time.Idle)
				} else {
					state.completedAt = time.Time{}
				}
				needsWakeCheck = true
			}
		}
	} else if !sessionExternallyBusy(session) {
		if session.Time.Idle != nil && *session.Time.Idle > 0 && anchorCreated > 0 && *session.Time.Idle >= anchorCreated {
			if !holdWaitingSubagents(session.Outcome) {
				s.complete(state, reconcileTerminalStatus(state, session.Outcome))
			}
		} else if state.interrupted && !state.interruptedAt.IsZero() && time.Since(state.interruptedAt) >= 2*time.Second {
			s.complete(state, "interrupted")
		}
	} else if s.coordinator != nil {
		s.coordinator.SetActiveSubagents(s.coordinatorIDLocked(session.ID), busyChildren)
	}
	s.mu.Unlock()
	s.drainHooks()
	return needsWakeCheck
}

func reconcileTerminalStatus(state *turnState, outcome string) string {
	switch outcome {
	case "failed", "error":
		return "failed"
	case "interrupted", "aborted", "canceled":
		return "interrupted"
	case "":
		if state.interrupted {
			return "interrupted"
		}
		if state.failed {
			return "failed"
		}
		return "completed"
	default:
		if state.interrupted {
			return "interrupted"
		}
		return "completed"
	}
}
