package opencode

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/execution"
)

type eventData struct {
	SessionID          string          `json:"sessionID"`
	AssistantMessageID string          `json:"assistantMessageID"`
	MessageID          string          `json:"messageID"`
	Part               json.RawMessage `json:"part"`
	Ordinal            int             `json:"ordinal"`
	Delta              string          `json:"delta"`
	Text               string          `json:"text"`
	ID                 string          `json:"id"`
	InboxID            string          `json:"inboxID"`
	Name               string          `json:"name"`
	Agent              string          `json:"agent"`
	Tokens             *tokenUsage     `json:"tokens"`
	Model              *struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
		Variant    string `json:"variant"`
	} `json:"model"`
	Content []toolContent   `json:"content"`
	Error   json.RawMessage `json:"error"`
	Outcome string          `json:"outcome"`
}

// Handle applies one SSE event. Both v2 (type/data) and v1 (message.part.*)
// names are accepted; v2 is what OpenCode 2.4.x emits.
func (s *Synthesizer) Handle(typ string, properties json.RawMessage) {
	var data eventData
	if len(properties) > 0 && string(properties) != "null" {
		_ = json.Unmarshal(properties, &data)
	}
	if s.handleSessionMetadataEvent(typ, data) {
		return
	}
	s.mu.Lock()
	defer s.drainHooks()
	defer s.mu.Unlock()
	state := s.stateFor(data)
	if state == nil || state.completed && !isLateToolEvent(typ) {
		return
	}
	switch typ {
	case "session.execution.started":
		// turn/started is emitted by StartTurn once the prompt is accepted.
		// If the parent was held open in waiting_subagents and just woke up,
		// resume working immediately under the same turn and timer.
		if state.waitingSubagents {
			if state.waitingIdleAnchorID != "" {
				state.anchorBeforeID = state.waitingIdleAnchorID
				state.historyAnchor = "oc-wake:" + state.userID
			}
			state.waitingSubagents = false
			state.waitingIdleAnchorID = ""
			state.subagentsClearedAt = time.Time{}
			state.pendingIdleOutcome = ""
			state.wokeAt = time.Now()
			state.wakeEpoch++
			if s.coordinator != nil {
				s.coordinator.SetParentBusy(s.coordinatorIDLocked(state.sessionID), true)
			}
			s.emitExecutionUpdatedLocked(state, execution.PhaseWorking, len(state.activeChildIDs))
		}
	case "session.text.started":
		// Defer the agentMessage item until text actually arrives so an empty
		// or tool-only turn does not render an empty "Codex" bubble.
		s.noteAssistant(state, data.AssistantMessageID)
	case "session.text.delta":
		s.ensureAssistantItem(state, data.AssistantMessageID)
		s.appendText(state, data.AssistantMessageID, data.Delta)
	case "session.text.ended":
		s.ensureAssistantItem(state, data.AssistantMessageID)
		s.finishText(state, data.AssistantMessageID, data.Text)
	case "session.reasoning.started":
		s.noteAssistant(state, data.AssistantMessageID)
		if state.reasoning[data.AssistantMessageID] == nil {
			state.reasoning[data.AssistantMessageID] = map[int]*strings.Builder{}
		}
		// Track the started section even before its first delta so turn
		// completion can finalize it.
		if _, ok := state.reasoning[data.AssistantMessageID][data.Ordinal]; !ok {
			state.reasoning[data.AssistantMessageID][data.Ordinal] = &strings.Builder{}
		}
	case "session.reasoning.delta":
		s.noteAssistant(state, data.AssistantMessageID)
		s.appendReasoning(state, data.AssistantMessageID, data.Ordinal, data.Delta)
	case "session.reasoning.ended":
		s.noteAssistant(state, data.AssistantMessageID)
		s.finishReasoning(state, data.AssistantMessageID, data.Ordinal, data.Text)
		s.completeReasoning(state, data.AssistantMessageID, data.Ordinal)
	case "session.tool.input.started":
		s.noteAssistant(state, data.AssistantMessageID)
		if data.ID != "" && data.Name != "" {
			state.toolName[data.ID] = data.Name
		}
		s.ensureToolStarted(state, data.ID, data.Name)
	case "session.tool.called":
		s.noteAssistant(state, data.AssistantMessageID)
		name := state.toolName[data.ID]
		if name == "" {
			name = "tool"
		}
		s.ensureToolStarted(state, data.ID, name)
	case "session.tool.success":
		s.noteAssistant(state, data.AssistantMessageID)
		s.completeTool(state, data.ID, joinToolContent(data.Content), "completed")
	case "session.tool.failed":
		s.noteAssistant(state, data.AssistantMessageID)
		s.completeTool(state, data.ID, joinToolContent(data.Content), "failed")
	case "session.execution.succeeded":
		s.complete(state, "completed")
	case "session.execution.interrupted":
		s.complete(state, "interrupted")
	case "session.execution.failed":
		state.failed = true
		s.complete(state, "failed")
	case "session.step.started":
		// A retry starts a fresh step; a prior step failure is no longer terminal.
		state.failed = false
	case "session.step.failed":
		// A step may retry; wait for execution.failed or idle to finish.
		state.failed = true
	case "session.idle":
		switch {
		case state.failed:
			s.complete(state, "failed")
		case state.interrupted:
			s.complete(state, "interrupted")
		default:
			s.complete(state, "completed")
		}
	case "session.error":
		state.failed = true
		s.complete(state, "failed")
	case "message.part.updated":
		s.handleLegacyPart(state, data)
	case "message.updated":
		s.handleLegacyMessage(state, properties)
	case "session.updated":
		s.handleLegacySession(state, properties)
	case "session.compaction.started", "session.compaction.failed",
		"session.compacted", "permission.asked", "permission.replied", "permission.updated",
		"file.edited", "session.status", "message.part.removed",
		"session.tool.input.delta", "session.tool.input.ended", "session.tool.progress":
		// Tool input deltas are not output; permissions land in M4.
	}
}

func (s *Synthesizer) handleSessionMetadataEvent(typ string, data eventData) bool {
	sid := data.SessionID
	switch typ {
	case "session.agent.selected":
		if sid != "" && validPrimaryAgentID(data.Agent) {
			s.emitEvent("thread/settings/updated", map[string]any{
				"threadId": sid,
				"threadSettings": map[string]any{
					"collaborationMode": map[string]string{"mode": strings.TrimSpace(data.Agent)},
				},
			})
		}
		return true
	case "session.model.selected":
		if sid != "" && data.Model != nil && data.Model.ID != "" {
			if s.OnModelSelected != nil {
				s.OnModelSelected(sid, data.Model.ProviderID, data.Model.ID)
			}
			settings := map[string]any{
				"model": modelChoiceID(data.Model.ProviderID, data.Model.ID),
			}
			if variant := reportedEffort(data.Model.Variant); variant != "" {
				settings["effort"] = variant
			} else {
				settings["effort"] = nil
			}
			s.emitEvent("thread/settings/updated", map[string]any{
				"threadId":       sid,
				"threadSettings": settings,
			})
		}
		return true
	case "session.step.ended":
		if sid != "" && data.Tokens != nil && data.Tokens.totalTokens() > 0 {
			var totalCopy *tokenUsage
			s.mu.Lock()
			if s.lastUsage == nil {
				s.lastUsage = map[string]tokenUsage{}
			}
			s.lastUsage[sid] = *data.Tokens
			if prevTotal, ok := s.lastTotal[sid]; ok && prevTotal.totalTokens() > 0 {
				v := prevTotal
				totalCopy = &v
			}
			s.mu.Unlock()
			var ctxWindow int64
			if s.ContextWindow != nil {
				ctxWindow = s.ContextWindow(sid)
			}
			if usage := projectTokenUsage(data.Tokens, totalCopy, ctxWindow); usage != nil {
				s.emitEvent("thread/tokenUsage/updated", map[string]any{
					"threadId":   sid,
					"tokenUsage": usage,
				})
			}
		}
		return true
	case "session.usage.updated":
		if sid != "" && data.Tokens != nil && data.Tokens.totalTokens() > 0 {
			var lastCopy *tokenUsage
			s.mu.Lock()
			if s.lastTotal == nil {
				s.lastTotal = map[string]tokenUsage{}
			}
			s.lastTotal[sid] = *data.Tokens
			if prevLast, ok := s.lastUsage[sid]; ok && prevLast.totalTokens() > 0 {
				v := prevLast
				lastCopy = &v
			}
			s.mu.Unlock()
			var ctxWindow int64
			if s.ContextWindow != nil {
				ctxWindow = s.ContextWindow(sid)
			}
			if usage := projectTokenUsage(lastCopy, data.Tokens, ctxWindow); usage != nil {
				s.emitEvent("thread/tokenUsage/updated", map[string]any{
					"threadId":   sid,
					"tokenUsage": usage,
				})
			}
		}
		return true
	case "session.inbox.enqueued", "session.inbox.delivered":
		if sid != "" && data.InboxID != "" {
			s.mu.Lock()
			if typ == "session.inbox.enqueued" {
				if waiters := s.inboxWaiters[sid]; len(waiters) > 0 {
					for _, ch := range waiters {
						select {
						case ch <- data.InboxID:
						default:
						}
					}
					delete(s.inboxWaiters, sid)
				}
			}
			if st := s.turns[sid]; st != nil && !st.completed && strings.HasPrefix(st.historyAnchor, "oc-cmd:") {
				st.historyAnchor = data.InboxID
			}
			s.mu.Unlock()
		}
		return true
	case "session.compaction.ended":
		if sid != "" {
			s.mu.Lock()
			delete(s.lastUsage, sid)
			s.mu.Unlock()
			s.emitEvent("thread/tokenUsage/updated", map[string]any{
				"threadId":   sid,
				"tokenUsage": nil,
			})
		}
		return true
	default:
		return false
	}
}

func (s *Synthesizer) stateFor(data eventData) *turnState {
	sessionID := data.SessionID
	if sessionID == "" && len(data.Part) > 0 {
		var part struct {
			SessionID string `json:"sessionID"`
		}
		_ = json.Unmarshal(data.Part, &part)
		sessionID = part.SessionID
	}
	return s.turns[sessionID]
}

func (s *Synthesizer) emitEvent(method string, params any) {
	raw, err := json.Marshal(params)
	if err != nil {
		return
	}
	s.emit(method, raw)
}

// noteAssistant records the assistant message without creating a visible
// agentMessage item. Tool-only and reasoning-only turns must not emit an empty
// "Codex" bubble.
func (s *Synthesizer) noteAssistant(state *turnState, messageID string) {
	if messageID != "" {
		state.assistantID = messageID
	}
}

func (s *Synthesizer) ensureAssistantItem(state *turnState, messageID string) {
	if messageID == "" {
		return
	}
	s.noteAssistant(state, messageID)
	if state.assistantStarted[messageID] {
		return
	}
	state.assistantStarted[messageID] = true
	s.emitEvent("item/started", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item":     map[string]any{"id": messageID, "type": "agentMessage"},
	})
}

func builderText(b *strings.Builder) string {
	if b == nil {
		return ""
	}
	return b.String()
}

func appendTextBuilder(m map[string]*strings.Builder, key, delta string) {
	b := m[key]
	if b == nil {
		b = &strings.Builder{}
		m[key] = b
	}
	b.WriteString(delta)
}

func setTextBuilder(m map[string]*strings.Builder, key, full string) {
	b := m[key]
	if b == nil {
		b = &strings.Builder{}
		m[key] = b
	}
	b.Reset()
	b.WriteString(full)
}

func appendReasoningBuilder(m map[int]*strings.Builder, ordinal int, delta string) {
	b := m[ordinal]
	if b == nil {
		b = &strings.Builder{}
		m[ordinal] = b
	}
	b.WriteString(delta)
}

func setReasoningBuilder(m map[int]*strings.Builder, ordinal int, full string) {
	b := m[ordinal]
	if b == nil {
		b = &strings.Builder{}
		m[ordinal] = b
	}
	b.Reset()
	b.WriteString(full)
}

func (s *Synthesizer) appendText(state *turnState, messageID, delta string) {
	if messageID == "" || delta == "" {
		return
	}
	s.ensureAssistantItem(state, messageID)
	appendTextBuilder(state.text, messageID, delta)
	s.emitEvent("item/agentMessage/delta", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"itemId":   messageID,
		"delta":    delta,
	})
}

func (s *Synthesizer) finishText(state *turnState, messageID, full string) {
	if messageID == "" || full == "" {
		return
	}
	s.ensureAssistantItem(state, messageID)
	state.finalText[messageID] = full
	emitted := builderText(state.text[messageID])
	switch {
	case full == emitted:
		return
	case strings.HasPrefix(full, emitted):
		delta := full[len(emitted):]
		setTextBuilder(state.text, messageID, full)
		if delta != "" {
			s.emitEvent("item/agentMessage/delta", map[string]any{
				"threadId": state.sessionID,
				"turnId":   state.userID,
				"itemId":   messageID,
				"delta":    delta,
			})
		}
	case emitted == "":
		setTextBuilder(state.text, messageID, full)
		s.emitEvent("item/agentMessage/delta", map[string]any{
			"threadId": state.sessionID,
			"turnId":   state.userID,
			"itemId":   messageID,
			"delta":    full,
		})
	}
	// A non-prefix replacement is delivered by the final item/completed.
}

func (s *Synthesizer) appendReasoning(state *turnState, messageID string, ordinal int, delta string) {
	if messageID == "" || delta == "" {
		return
	}
	parts := state.reasoning[messageID]
	if parts == nil {
		parts = map[int]*strings.Builder{}
		state.reasoning[messageID] = parts
	}
	appendReasoningBuilder(parts, ordinal, delta)
	s.emitReasoningDelta(state, messageID, ordinal, delta)
}

func (s *Synthesizer) finishReasoning(state *turnState, messageID string, ordinal int, full string) {
	if messageID == "" || full == "" {
		return
	}
	parts := state.reasoning[messageID]
	if parts == nil {
		parts = map[int]*strings.Builder{}
		state.reasoning[messageID] = parts
	}
	emitted := builderText(parts[ordinal])
	switch {
	case full == emitted:
		return
	case strings.HasPrefix(full, emitted):
		delta := full[len(emitted):]
		setReasoningBuilder(parts, ordinal, full)
		if delta != "" {
			s.emitReasoningDelta(state, messageID, ordinal, delta)
		}
	case emitted == "":
		setReasoningBuilder(parts, ordinal, full)
		s.emitReasoningDelta(state, messageID, ordinal, full)
	}
}

// reasoningItemID matches project.go's 1-based reasoning part id. OpenCode's
// event ordinal is 0-based, so live and reloaded timelines share the same id.
func reasoningItemID(messageID string, ordinal int) string {
	return fmt.Sprintf("%s/r%d", messageID, ordinal+1)
}

func (s *Synthesizer) ensureReasoningItem(state *turnState, messageID string, ordinal int) {
	if messageID == "" {
		return
	}
	id := reasoningItemID(messageID, ordinal)
	if state.reasoningStarted[id] {
		return
	}
	state.reasoningStarted[id] = true
	s.emitEvent("item/started", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item":     map[string]any{"id": id, "type": "reasoning", "summary": []string{}},
	})
}

// completeReasoning finalizes one summary section with the Codex-shaped
// summary array Android uses to replace in-progress deltas.
func (s *Synthesizer) completeReasoning(state *turnState, messageID string, ordinal int) {
	if messageID == "" {
		return
	}
	id := reasoningItemID(messageID, ordinal)
	if state.reasoningCompleted[id] {
		return
	}
	text := ""
	if parts := state.reasoning[messageID]; parts != nil {
		text = builderText(parts[ordinal])
	}
	if text == "" && !state.reasoningStarted[id] {
		// Suppress empty reasoning sections, matching the empty agentMessage
		// behavior: an item with no visible text should not create a bubble.
		state.reasoningCompleted[id] = true
		return
	}
	s.ensureReasoningItem(state, messageID, ordinal)
	state.reasoningCompleted[id] = true
	s.emitEvent("item/completed", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item":     map[string]any{"id": id, "type": "reasoning", "summary": []string{text}},
	})
}

// flushReasoning finalizes any summary sections left open when the turn ends
// without an explicit reasoning.ended event.
func (s *Synthesizer) flushReasoning(state *turnState) {
	messageIDs := make([]string, 0, len(state.reasoning))
	for messageID := range state.reasoning {
		messageIDs = append(messageIDs, messageID)
	}
	sort.Strings(messageIDs)
	for _, messageID := range messageIDs {
		ordinals := make([]int, 0, len(state.reasoning[messageID]))
		for ordinal := range state.reasoning[messageID] {
			ordinals = append(ordinals, ordinal)
		}
		sort.Ints(ordinals)
		for _, ordinal := range ordinals {
			s.completeReasoning(state, messageID, ordinal)
		}
	}
}

func (s *Synthesizer) emitReasoningDelta(state *turnState, messageID string, ordinal int, delta string) {
	s.ensureReasoningItem(state, messageID, ordinal)
	// Each reasoning part is its own item aligned with project.go; therefore
	// this item carries exactly one summary section at index 0.
	s.emitEvent("item/reasoning/summaryTextDelta", map[string]any{
		"threadId":     state.sessionID,
		"turnId":       state.userID,
		"itemId":       reasoningItemID(messageID, ordinal),
		"summaryIndex": 0,
		"delta":        delta,
	})
}

func (s *Synthesizer) ensureToolStarted(state *turnState, toolID, name string) {
	if toolID == "" {
		return
	}
	if state.toolName == nil {
		state.toolName = map[string]string{}
	}
	if state.toolsStarted == nil {
		state.toolsStarted = map[string]bool{}
	}
	if name == "" {
		name = "tool"
	}
	state.toolName[toolID] = name
	if state.toolsStarted[toolID] {
		return
	}
	state.toolsStarted[toolID] = true
	s.emitEvent("item/started", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item": map[string]any{
			"id":      toolID,
			"type":    "commandExecution",
			"command": name,
			"cwd":     state.dir,
			"status":  "inProgress",
		},
	})
}

func (s *Synthesizer) completeTool(state *turnState, toolID, output, status string) {
	if toolID == "" || state.toolsCompleted[toolID] {
		return
	}
	if state.toolsCompleted == nil {
		state.toolsCompleted = map[string]bool{}
	}
	s.ensureToolStarted(state, toolID, state.toolName[toolID])
	state.toolsCompleted[toolID] = true
	command := state.toolName[toolID]
	if command == "" {
		command = "tool"
	}
	s.emitEvent("item/completed", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item": map[string]any{
			"id":               toolID,
			"type":             "commandExecution",
			"command":          command,
			"cwd":              state.dir,
			"status":           status,
			"aggregatedOutput": boundedToolOutput(output),
			"exitCode":         nil,
		},
	})
}

func (s *Synthesizer) complete(state *turnState, status string) {
	s.completeWithNotice(state, status, "", "")
}

func (s *Synthesizer) completeWithNotice(state *turnState, status, category, message string) {
	if state.completed {
		return
	}
	state.completed = true
	state.completedAt = time.Now()
	state.waitingSubagents = false
	state.waitingIdleAnchorID = ""
	state.subagentsClearedAt = time.Time{}
	state.activeChildIDs = nil
	state.pendingIdleOutcome = ""
	switch status {
	case "failed":
		state.failed = true
	case "interrupted":
		state.interrupted = true
	}
	if s.coordinator != nil {
		if _, _, notify := s.coordinator.CompleteDetached(s.coordinatorIDLocked(state.sessionID), state.userID, status); notify != nil {
			s.pendingHooks = append(s.pendingHooks, notify)
		}
	}
	s.flushReasoning(state)
	var lastAssistantText string
	if state.assistantID != "" {
		text := state.finalText[state.assistantID]
		if text == "" {
			text = builderText(state.text[state.assistantID])
		}
		lastAssistantText = text
		if text != "" {
			s.ensureAssistantItem(state, state.assistantID)
			s.emitEvent("item/completed", map[string]any{
				"threadId": state.sessionID,
				"turnId":   state.userID,
				"item":     map[string]any{"id": state.assistantID, "type": "agentMessage", "text": text},
			})
		}
	}
	if status == "failed" {
		if category == "" {
			category = "turn_failed"
		}
		if message == "" {
			message = "OpenCode could not complete this turn. Review the conversation before trying again."
		}
		notice := map[string]any{"category": category, "message": message, "retrying": false}
		s.emitEvent("error", map[string]any{
			"threadId":  state.sessionID,
			"turnId":    state.userID,
			"willRetry": false,
			"notice":    notice,
			"error":     map[string]string{"message": message},
		})
	}
	duration := time.Since(state.startedAt).Milliseconds()
	if duration < 0 {
		duration = 0
	}
	var deltaTokens int64
	if cur, ok := s.lastTotal[state.sessionID]; ok && cur.totalTokens() > state.startTotalTokens {
		deltaTokens = cur.totalTokens() - state.startTotalTokens
	} else if last, ok := s.lastUsage[state.sessionID]; ok && last.totalTokens() > 0 && state.startTotalTokens == 0 {
		deltaTokens = last.totalTokens()
	}
	s.emitEvent("turn/completed", map[string]any{
		"threadId": state.sessionID,
		"turn":     map[string]any{"id": state.userID, "status": status, "durationMs": duration},
	})
	if s.OnTurnComplete != nil {
		s.OnTurnComplete(state.sessionID, state.userID)
	}
	if s.OnTurnSettled != nil {
		cb := s.OnTurnSettled
		settlement := TurnSettlement{
			SessionID:         state.sessionID,
			TurnID:            state.userID,
			Status:            status,
			DurationMs:        duration,
			DeltaTokens:       deltaTokens,
			LastAssistantText: lastAssistantText,
		}
		s.pendingHooks = append(s.pendingHooks, func() { cb(settlement) })
	}
}

func (s *Synthesizer) handleLegacyPart(state *turnState, data eventData) {
	var part struct {
		ID        string   `json:"id"`
		SessionID string   `json:"sessionID"`
		MessageID string   `json:"messageID"`
		Type      string   `json:"type"`
		Text      string   `json:"text"`
		Tool      toolPart `json:"tool"`
	}
	if len(data.Part) == 0 || json.Unmarshal(data.Part, &part) != nil {
		return
	}
	messageID := part.MessageID
	if messageID == "" {
		messageID = data.AssistantMessageID
	}
	switch part.Type {
	case "text":
		if data.Delta != "" {
			s.appendText(state, messageID, data.Delta)
		} else {
			s.finishText(state, messageID, part.Text)
		}
	case "reasoning":
		s.noteAssistant(state, messageID)
		s.finishReasoning(state, messageID, data.Ordinal, part.Text)
	case "tool":
		s.noteAssistant(state, messageID)
		id := part.Tool.CallID
		if id == "" {
			id = part.Tool.ID
		}
		name := part.Tool.Tool
		if name == "" {
			name = part.Tool.Name
		}
		s.ensureToolStarted(state, id, name)
		status := toolStatus(part.Tool.State.Status)
		if status == "completed" || status == "failed" {
			s.completeTool(state, id, toolOutput(part.Tool), status)
		}
	}
}

func (s *Synthesizer) handleLegacyMessage(state *turnState, properties json.RawMessage) {
	var wrapper struct {
		Info message `json:"info"`
	}
	var item message
	if json.Unmarshal(properties, &item) != nil || item.ID == "" {
		if json.Unmarshal(properties, &wrapper) != nil || wrapper.Info.ID == "" {
			return
		}
		item = wrapper.Info
	}
	if item.ID == "" || item.Type != "assistant" {
		return
	}
	s.noteAssistant(state, item.ID)
	if text := assistantText(item); text != "" {
		s.finishText(state, item.ID, text)
	}
	if item.Time.Completed != nil || terminalOutcome(item.Outcome) || messageFailed(item) {
		if messageFailed(item) || item.Outcome == "failed" || item.Outcome == "error" {
			state.failed = true
		}
		status := "completed"
		if state.failed {
			status = "failed"
		} else if item.Outcome == "aborted" || item.Outcome == "interrupted" {
			status = "interrupted"
		}
		s.complete(state, status)
	}
}

func (s *Synthesizer) handleLegacySession(state *turnState, properties json.RawMessage) {
	var item session
	if json.Unmarshal(properties, &item) != nil || item.ID != state.sessionID {
		return
	}
	switch item.Outcome {
	case "failed":
		s.complete(state, "failed")
	case "interrupted":
		s.complete(state, "interrupted")
	case "succeeded":
		s.complete(state, "completed")
	}
}

func joinToolContent(content []toolContent) string {
	var text strings.Builder
	for _, part := range content {
		switch part.Type {
		case "text":
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString(part.Text)
		case "file":
			name := part.URI
			if part.Name != nil && *part.Name != "" {
				name = *part.Name
			}
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString("[file: " + name + "]")
		}
	}
	return text.String()
}

func isLateToolEvent(typ string) bool {
	switch typ {
	case "session.tool.success", "session.tool.failed", "session.execution.succeeded",
		"session.execution.interrupted", "session.execution.failed", "session.idle":
		return true
	default:
		return false
	}
}
