package claude

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/historycompact"
)

const (
	subagentTurnID           = "subagent"
	maxCarriedAgentActivity  = 64
	maxSubagentsPerChat      = 128
	maxSubagentTranscriptMsg = 400
)

type subagentState struct {
	id                   string
	parentID             string
	toolUseID            string
	aliasToolUseIDs      map[string]bool
	taskID               string
	label                string
	status               string // "running", "completed", "errored", "interrupted"
	turnID               string
	startedAt            time.Time
	updatedAt            time.Time
	live                 bool
	background           bool
	seenInBgTasks        bool
	missingFallbackArmed bool
	stopRequested        bool
	messages             []message
	streamBlocks         map[int]*streamBlock
	toolMsgIdx           map[string]int
	streamedTools        map[string]bool
	streamedText         bool
	streamedThink        bool
}

const asyncAgentLaunchPrefix = "Async agent launched successfully"

func isAsyncLaunchText(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), asyncAgentLaunchPrefix)
}

type asyncResumeAck struct {
	Success            bool   `json:"success"`
	ResumedAgentID     string `json:"resumedAgentId"`
	ResumedAgentIDSnk  string `json:"resumed_agent_id"`
	RevivedAgentID     string `json:"revivedAgentId"`
	RevivedAgentIDSnk  string `json:"revived_agent_id"`
}

func parseAsyncResumeAck(raw []byte) (bool, string) {
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "{") {
		return false, ""
	}
	var ack asyncResumeAck
	if json.Unmarshal([]byte(trimmed), &ack) != nil || !ack.Success {
		return false, ""
	}
	for _, cand := range []string{ack.ResumedAgentID, ack.RevivedAgentID, ack.ResumedAgentIDSnk, ack.RevivedAgentIDSnk} {
		cand = strings.TrimSpace(cand)
		if validSubagentToolUseID(cand) {
			return true, cand
		}
	}
	return false, ""
}

func isAsyncAckText(s string) bool {
	if isAsyncLaunchText(s) {
		return true
	}
	ok, _ := parseAsyncResumeAck([]byte(s))
	return ok
}

func extractAgentIDFromLaunchText(s string) string {
	idx := strings.Index(s, "agentId:")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(s[idx+len("agentId:"):])
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	tok := strings.Trim(fields[0], ".,;:()[]{}\"'")
	if validSubagentToolUseID(tok) {
		return tok
	}
	return ""
}

// isAsyncLaunchToolResult detects Claude Code's immediate background-subagent
// acknowledgment tool_result (both initial Agent async_launched and SendMessage
// resumedAgentId/revivedAgentId) so Modex keeps the subagent running instead of
// marking it completed and leaking internal metadata into its transcript.
func isAsyncLaunchToolResult(rawTUR json.RawMessage, outText string, singleToolResult bool) (bool, string) {
	var tur struct {
		IsAsync      bool   `json:"isAsync"`
		IsAsyncSnake bool   `json:"is_async"`
		Status       string `json:"status"`
		AgentID      string `json:"agentId"`
		AgentIDSnake string `json:"agent_id"`
	}
	if len(rawTUR) > 0 {
		_ = json.Unmarshal(rawTUR, &tur)
	}
	agentID := strings.TrimSpace(tur.AgentID)
	if agentID == "" {
		agentID = strings.TrimSpace(tur.AgentIDSnake)
	}
	if !validSubagentToolUseID(agentID) {
		agentID = ""
	}
	if singleToolResult {
		if ok, resumedID := parseAsyncResumeAck(rawTUR); ok {
			return true, resumedID
		}
	}
	if ok, resumedID := parseAsyncResumeAck([]byte(outText)); ok {
		return true, resumedID
	}
	if singleToolResult && (tur.IsAsync || tur.IsAsyncSnake || strings.EqualFold(strings.TrimSpace(tur.Status), "async_launched")) {
		if agentID == "" {
			agentID = extractAgentIDFromLaunchText(outText)
		}
		return true, agentID
	}
	if isAsyncLaunchText(outText) {
		if !singleToolResult {
			agentID = ""
		}
		if agentID == "" {
			agentID = extractAgentIDFromLaunchText(outText)
		}
		return true, agentID
	}
	return false, ""
}

func mapTaskNotificationStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "failed", "error", "errored":
		return "errored"
	case "stopped", "killed", "cancelled", "canceled", "interrupted":
		return "interrupted"
	default:
		return "completed"
	}
}

func formatSubagentLabel(role, desc string) string {
	role = strings.TrimSpace(role)
	desc = strings.TrimSpace(desc)
	switch {
	case role != "" && desc != "":
		return cleanText(role+" · "+desc, 96)
	case desc != "":
		return cleanText(desc, 96)
	case role != "":
		return cleanText(role, 96)
	default:
		return "Claude subagent"
	}
}

func isSubagentTool(name string) bool {
	return name == "Agent" || name == "Task"
}

func validSubagentToolUseID(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return !strings.Contains(id, "..")
}

func makeSubagentID(parentNative, toolUseID string) string {
	if !validUUID(parentNative) || !validSubagentToolUseID(toolUseID) {
		return ""
	}
	id := subagentPrefix + parentNative + ":" + toolUseID
	if len(id) > 128 {
		return ""
	}
	return id
}

func parseSubagentID(id string) (parentNative, toolUseID string, ok bool) {
	if !strings.HasPrefix(id, subagentPrefix) || len(id) > 128 {
		return "", "", false
	}
	rest := strings.TrimPrefix(id, subagentPrefix)
	idx := strings.IndexByte(rest, ':')
	if idx <= 0 || idx >= len(rest)-1 {
		return "", "", false
	}
	parentNative = rest[:idx]
	toolUseID = rest[idx+1:]
	if !validUUID(parentNative) || !validSubagentToolUseID(toolUseID) {
		return "", "", false
	}
	return parentNative, toolUseID, true
}

func parseSubagentInvocation(rawInput json.RawMessage) (label string, prompt string) {
	var in struct {
		Description  string `json:"description"`
		SubagentType string `json:"subagent_type"`
		Name         string `json:"name"`
		Prompt       string `json:"prompt"`
	}
	_ = json.Unmarshal(rawInput, &in)
	role := strings.TrimSpace(in.SubagentType)
	if role == "" {
		role = strings.TrimSpace(in.Name)
	}
	label = formatSubagentLabel(role, in.Description)
	prompt = strings.TrimSpace(in.Prompt)
	return label, prompt
}

func makeActivityItem(action, subID, label, status string, live bool) map[string]any {
	target := map[string]any{
		"id":       subID,
		"label":    cleanText(label, 96),
		"status":   status,
		"openable": true,
	}
	item := map[string]any{
		"action":  action,
		"targets": []map[string]any{target},
	}
	if live {
		item["live"] = true
	}
	return item
}

func cloneActivityItem(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func (r *Router) syncActiveSubagentsLocked(c *chat) {
	if r.coordinator == nil {
		return
	}
	var active []string
	for _, sub := range c.subagents {
		if sub.status == "running" {
			active = append(active, sub.id)
		}
	}
	sort.Strings(active)
	r.coordinator.SetActiveSubagents(c.ID, active)
}

func (r *Router) registerSubagentStartLocked(c *chat, turnID, toolUseID, toolName string, rawInput json.RawMessage) []pendingEmit {
	if !isSubagentTool(toolName) {
		return nil
	}
	subID := makeSubagentID(c.Native, toolUseID)
	if subID == "" {
		return nil
	}
	if c.subagents == nil {
		c.subagents = make(map[string]*subagentState)
	}
	if existing, ok := c.subagents[toolUseID]; ok {
		existing.live = true
		existing.status = "running"
		if len(rawInput) == 0 {
			return nil
		}
		var emits []pendingEmit
		label, prompt := parseSubagentInvocation(rawInput)
		if label != "" && label != "Claude subagent" && (existing.label == "" || existing.label == "Claude subagent") {
			existing.label = label
			actItem := makeActivityItem("started", existing.id, existing.label, "running", true)
			if idx, ok := c.toolMsgIdx[toolUseID]; ok && idx >= 0 && idx < len(c.activeMsgs) && c.activeMsgs[idx].Role == "agent_activity" {
				c.activeMsgs[idx].ActivityItem = actItem
			}
			emits = append(emits, pendingEmit{
				method: "item/started",
				payload: map[string]any{
					"threadId": c.ID,
					"turnId":   turnID,
					"item": map[string]any{
						"id":      existing.id + ":activity",
						"type":    "agentActivity",
						"action":  "started",
						"targets": actItem["targets"],
					},
				},
			})
		}
		emits = append(emits, prependSubagentPromptLocked(existing, prompt)...)
		return emits
	}
	if len(c.subagents) >= maxSubagentsPerChat {
		return nil
	}
	label, prompt := parseSubagentInvocation(rawInput)
	now := time.Now()
	nowMs := now.UnixMilli()
	sub := &subagentState{
		id:            subID,
		parentID:      c.ID,
		toolUseID:     toolUseID,
		label:         label,
		status:        "running",
		turnID:        turnID,
		startedAt:     now,
		updatedAt:     now,
		live:          true,
		streamBlocks:  make(map[int]*streamBlock),
		toolMsgIdx:    make(map[string]int),
		streamedTools: make(map[string]bool),
	}
	var emits []pendingEmit
	if prompt != "" {
		uID := subID + ":prompt"
		sub.messages = append(sub.messages, message{
			ID:          uID,
			Role:        "user",
			Text:        prompt,
			Turn:        subagentTurnID,
			Status:      "completed",
			StartedAtMs: &nowMs,
		})
	}
	c.subagents[toolUseID] = sub

	actID := subID + ":activity"
	actItem := makeActivityItem("started", subID, label, "running", true)
	c.activeMsgs = append(c.activeMsgs, message{
		ID:           actID,
		Role:         "agent_activity",
		Turn:         turnID,
		ActivityItem: actItem,
	})
	c.toolMsgIdx[toolUseID] = len(c.activeMsgs) - 1
	r.syncActiveSubagentsLocked(c)

	emits = append(emits, pendingEmit{
		method: "item/started",
		payload: map[string]any{
			"threadId": c.ID,
			"turnId":   turnID,
			"item": map[string]any{
				"id":      actID,
				"type":    "agentActivity",
				"action":  "started",
				"targets": actItem["targets"],
			},
		},
	})
	emits = append(emits, pendingEmit{
		method: "turn/started",
		payload: map[string]any{
			"threadId": subID,
			"turn":     map[string]any{"id": subagentTurnID, "status": "inProgress", "startedAtMs": nowMs},
		},
	})
	if prompt != "" {
		emits = append(emits, pendingEmit{
			method: "item/completed",
			payload: map[string]any{
				"threadId": subID,
				"turnId":   subagentTurnID,
				"item": map[string]any{
					"id":      subID + ":prompt",
					"type":    "userMessage",
					"content": []map[string]any{{"type": "text", "text": prompt}},
				},
			},
		})
	}
	return emits
}

func (r *Router) ensureSubagentLocked(c *chat, turnID, parentToolUseID string) (*subagentState, []pendingEmit) {
	if c.subagents == nil {
		c.subagents = make(map[string]*subagentState)
	}
	if sub := r.findSubagentByToolOrTaskLocked(c, parentToolUseID, ""); sub != nil {
		return sub, nil
	}
	emits := r.registerSubagentStartLocked(c, turnID, parentToolUseID, "Agent", nil)
	return c.subagents[parentToolUseID], emits
}

func (r *Router) completeSubagentLocked(c *chat, turnID, toolUseID, status, resultText string) []pendingEmit {
	sub, ok := c.subagents[toolUseID]
	if !ok {
		return nil
	}
	if sub.status != "running" {
		return nil
	}
	sub.status = status
	sub.live = false
	sub.updatedAt = time.Now()
	sub.streamBlocks = nil

	var emits []pendingEmit
	// Settle any inProgress tool inside subagent transcript.
	for i := range sub.messages {
		if sub.messages[i].Status == "inProgress" {
			sub.messages[i].Status = status
			if status != "completed" {
				ec := 1
				sub.messages[i].ExitCode = &ec
			}
		}
	}
	// If the subagent didn't forward assistant text chunks (e.g., short tool return),
	// preserve the parent tool_result summary as the subagent's concluding reply.
	hasAssistantText := false
	for _, m := range sub.messages {
		if m.Role == "assistant" && strings.TrimSpace(m.Text) != "" {
			hasAssistantText = true
			break
		}
	}
	if !hasAssistantText && strings.TrimSpace(resultText) != "" && !isAsyncAckText(resultText) && len(sub.messages) < maxSubagentTranscriptMsg {
		msgID := fmt.Sprintf("%s:result:%d", sub.id, len(sub.messages))
		sub.messages = append(sub.messages, message{
			ID:   msgID,
			Role: "assistant",
			Text: resultText,
			Turn: subagentTurnID,
		})
		emits = append(emits, pendingEmit{
			method: "item/agentMessage/delta",
			payload: map[string]any{
				"threadId": sub.id,
				"turnId":   subagentTurnID,
				"itemId":   msgID,
				"delta":    resultText,
			},
		})
	}

	action := "completed"
	turnStatus := "completed"
	if status == "interrupted" {
		action = "interrupted"
		turnStatus = "interrupted"
	} else if status == "errored" {
		turnStatus = "failed"
	}
	actItem := makeActivityItem(action, sub.id, sub.label, status, false)
	updateSubagentActivityCardLocked(c, sub, actItem)
	r.syncActiveSubagentsLocked(c)

	emits = append(emits,
		pendingEmit{
			method: "item/completed",
			payload: map[string]any{
				"threadId": c.ID,
				"turnId":   turnID,
				"item": map[string]any{
					"id":      sub.id + ":" + status,
					"type":    "agentActivity",
					"action":  action,
					"targets": actItem["targets"],
				},
			},
		},
		pendingEmit{
			method: "turn/completed",
			payload: map[string]any{
				"threadId": sub.id,
				"turn":     map[string]any{"id": subagentTurnID, "status": turnStatus},
			},
		},
	)
	return emits
}

func (r *Router) hasRunningBackgroundSubagentLocked(c *chat) bool {
	for _, sub := range c.subagents {
		if sub.background && sub.status == "running" {
			return true
		}
	}
	return false
}

func (r *Router) runningSubagentCountLocked(c *chat) int {
	n := 0
	for _, sub := range c.subagents {
		if sub.status == "running" {
			n++
		}
	}
	return n
}

func updateSubagentActivityCardLocked(c *chat, sub *subagentState, actItem map[string]any) {
	if idx, ok := c.toolMsgIdx[sub.toolUseID]; ok && idx >= 0 && idx < len(c.activeMsgs) && c.activeMsgs[idx].Role == "agent_activity" {
		c.activeMsgs[idx].ActivityItem = actItem
	}
	actID := sub.id + ":activity"
	for i := len(c.messages) - 1; i >= 0; i-- {
		if c.messages[i].Role == "agent_activity" && c.messages[i].ID == actID {
			c.messages[i].ActivityItem = cloneActivityItem(actItem)
			break
		}
	}
}

func (r *Router) findSubagentByToolOrTaskLocked(c *chat, toolUseID, taskID string) *subagentState {
	if toolUseID != "" {
		if sub := c.subagents[toolUseID]; sub != nil {
			return sub
		}
		for _, sub := range c.subagents {
			if sub.aliasToolUseIDs[toolUseID] {
				return sub
			}
		}
	}
	if taskID != "" {
		for _, sub := range c.subagents {
			if sub.taskID == taskID {
				return sub
			}
		}
		if sub := c.subagents[taskID]; sub != nil {
			return sub
		}
	}
	return nil
}

// reactivateBackgroundSubagentLocked revives an existing subagent (matching by
// toolUseID, alias, or taskID) back into running background state without creating
// a duplicate cc-sub: card, or creates a tracked background subagent if the original
// launch predated this router process.
func (r *Router) reactivateBackgroundSubagentLocked(c *chat, turnID, newToolUseID, taskID, label, prompt string) (*subagentState, []pendingEmit) {
	if c.subagents == nil {
		c.subagents = make(map[string]*subagentState)
	}
	sub := r.findSubagentByToolOrTaskLocked(c, newToolUseID, taskID)
	if sub == nil {
		if newToolUseID == "" {
			return nil, nil
		}
		emits := r.registerSubagentStartLocked(c, turnID, newToolUseID, "Agent", nil)
		sub = c.subagents[newToolUseID]
		if sub == nil {
			return nil, emits
		}
		sub.background = true
		if taskID != "" {
			sub.taskID = taskID
			if c.liveBgTasks[taskID] {
				sub.seenInBgTasks = true
			}
		}
		if label != "" && label != "Claude subagent" && (sub.label == "" || sub.label == "Claude subagent") {
			sub.label = label
			actItem := makeActivityItem("started", sub.id, sub.label, "running", true)
			updateSubagentActivityCardLocked(c, sub, actItem)
			emits = append(emits, pendingEmit{
				method: "item/started",
				payload: map[string]any{
					"threadId": c.ID,
					"turnId":   turnID,
					"item": map[string]any{
						"id":      sub.id + ":activity",
						"type":    "agentActivity",
						"action":  "started",
						"targets": actItem["targets"],
					},
				},
			})
		}
		emits = append(emits, prependSubagentPromptLocked(sub, prompt)...)
		return sub, emits
	}

	var emits []pendingEmit
	if newToolUseID != "" && newToolUseID != sub.toolUseID {
		if sub.aliasToolUseIDs == nil {
			sub.aliasToolUseIDs = make(map[string]bool)
		}
		sub.aliasToolUseIDs[newToolUseID] = true
	}
	if taskID != "" && sub.taskID == "" {
		sub.taskID = taskID
	}
	sub.background = true
	sub.stopRequested = false
	sub.missingFallbackArmed = false
	sub.turnID = turnID
	now := time.Now()
	sub.updatedAt = now
	if sub.taskID != "" && c.liveBgTasks[sub.taskID] {
		sub.seenInBgTasks = true
	}
	labelChanged := false
	if label != "" && label != "Claude subagent" && (sub.label == "" || sub.label == "Claude subagent") {
		sub.label = label
		labelChanged = true
	}
	wasRunning := sub.status == "running"
	if !wasRunning {
		sub.status = "running"
		sub.live = true
		sub.streamBlocks = make(map[int]*streamBlock)
		r.syncActiveSubagentsLocked(c)
	}
	if !wasRunning || labelChanged {
		actItem := makeActivityItem("started", sub.id, sub.label, "running", true)
		updateSubagentActivityCardLocked(c, sub, actItem)
		emits = append(emits, pendingEmit{
			method: "item/started",
			payload: map[string]any{
				"threadId": c.ID,
				"turnId":   turnID,
				"item": map[string]any{
					"id":      sub.id + ":activity",
					"type":    "agentActivity",
					"action":  "started",
					"targets": actItem["targets"],
				},
			},
		})
	}
	if !wasRunning {
		emits = append(emits, pendingEmit{
			method: "turn/started",
			payload: map[string]any{
				"threadId": sub.id,
				"turn":     map[string]any{"id": subagentTurnID, "status": "inProgress", "startedAtMs": now.UnixMilli()},
			},
		})
	}
	emits = append(emits, prependSubagentPromptLocked(sub, prompt)...)
	return sub, emits
}

func (r *Router) finalizeActiveSubagentsLocked(c *chat, turnID, parentStatus string) []pendingEmit {
	return r.finalizeSubagentsLocked(c, turnID, parentStatus, false)
}

func (r *Router) finalizeForegroundSubagentsLocked(c *chat, turnID, parentStatus string) []pendingEmit {
	return r.finalizeSubagentsLocked(c, turnID, parentStatus, true)
}

func (r *Router) finalizeSubagentsLocked(c *chat, turnID, parentStatus string, foregroundOnly bool) []pendingEmit {
	if len(c.subagents) == 0 {
		return nil
	}
	targetStatus := "completed"
	switch parentStatus {
	case "interrupted":
		targetStatus = "interrupted"
	case "failed":
		targetStatus = "errored"
	}
	ids := make([]string, 0, len(c.subagents))
	for id, sub := range c.subagents {
		if sub.status != "running" {
			continue
		}
		if foregroundOnly && sub.background {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var emits []pendingEmit
	for _, id := range ids {
		emits = append(emits, r.completeSubagentLocked(c, turnID, id, targetStatus, "")...)
	}
	return emits
}

func (r *Router) executionSnapshotLocked(c *chat, fallbackPhase execution.Phase) execution.Snapshot {
	if r.coordinator != nil {
		if snap, ok := r.coordinator.Snapshot(c.ID); ok {
			return snap
		}
	}
	return execution.Snapshot{
		ThreadID:        c.ID,
		Runtime:         "claude",
		TurnID:          c.active,
		Phase:           fallbackPhase,
		StartedAt:       c.turnStartedAt,
		ActiveSubagents: r.runningSubagentCountLocked(c),
	}
}

func (r *Router) afterBackgroundSubagentUpdateLocked(c *chat) []pendingEmit {
	if !c.waitingSubagents || c.active == "" {
		return nil
	}
	r.syncActiveSubagentsLocked(c)
	if r.hasRunningBackgroundSubagentLocked(c) {
		snap := r.executionSnapshotLocked(c, execution.PhaseWaitingSubagents)
		return []pendingEmit{{
			method:  "thread/execution/updated",
			payload: execution.ExecutionUpdatedParams(c.ID, snap, time.Now()),
		}}
	}
	if r.coordinator != nil {
		r.coordinator.SetParentBusy(c.ID, true)
	}
	r.startWakeupGraceLocked(c, c.active)
	snap := r.executionSnapshotLocked(c, execution.PhaseWorking)
	return []pendingEmit{{
		method:  "thread/execution/updated",
		payload: execution.ExecutionUpdatedParams(c.ID, snap, time.Now()),
	}}
}

func prependSubagentPromptLocked(sub *subagentState, prompt string) []pendingEmit {
	prompt = strings.TrimSpace(prompt)
	if sub == nil || prompt == "" || len(sub.messages) >= maxSubagentTranscriptMsg {
		return nil
	}
	if len(sub.messages) > 0 && sub.messages[0].Role == "user" {
		return nil
	}
	nowMs := time.Now().UnixMilli()
	uMsg := message{
		ID:          sub.id + ":prompt",
		Role:        "user",
		Text:        prompt,
		Turn:        subagentTurnID,
		Status:      "completed",
		StartedAtMs: &nowMs,
	}
	sub.messages = append([]message{uMsg}, sub.messages...)
	for _, blk := range sub.streamBlocks {
		if blk != nil && blk.msgIdx >= 0 {
			blk.msgIdx++
		}
	}
	for k, idx := range sub.toolMsgIdx {
		sub.toolMsgIdx[k] = idx + 1
	}
	return []pendingEmit{{
		method: "item/completed",
		payload: map[string]any{
			"threadId": sub.id,
			"turnId":   subagentTurnID,
			"item": map[string]any{
				"id":      uMsg.ID,
				"type":    "userMessage",
				"content": []map[string]any{{"type": "text", "text": prompt}},
			},
		},
	}}
}

func (r *Router) resumeParentFromWaitingSubagentsLocked(c *chat) []pendingEmit {
	if !c.waitingSubagents || c.active == "" {
		return nil
	}
	r.cancelWakeupGraceLocked(c)
	c.waitingSubagents = false
	c.pendingBgWakeup = false
	c.recentTaskNotifAt = time.Time{}
	if r.coordinator != nil {
		r.coordinator.SetParentBusy(c.ID, true)
	}
	snap := r.executionSnapshotLocked(c, execution.PhaseWorking)
	return []pendingEmit{{
		method:  "thread/execution/updated",
		payload: execution.ExecutionUpdatedParams(c.ID, snap, time.Now()),
	}}
}

func (r *Router) scheduleMissingTaskFallbackLocked(c *chat, turnID, toolUseID string) {
	sub := c.subagents[toolUseID]
	if sub == nil || sub.missingFallbackArmed || r.closing || c.Deleted || turnID == "" {
		return
	}
	sub.missingFallbackArmed = true
	delay := 200 * time.Millisecond
	if r.subagentWakeupGrace > 0 && r.subagentWakeupGrace < delay {
		delay = r.subagentWakeupGrace / 2
		if delay < 20*time.Millisecond {
			delay = 20 * time.Millisecond
		}
	}
	r.bgWG.Add(1)
	go func() {
		defer r.bgWG.Done()
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-r.ctx.Done():
			return
		case <-timer.C:
		}
		var (
			emits []pendingEmit
			emit  func(string, json.RawMessage)
		)
		r.mu.Lock()
		if !r.closing && !c.Deleted && c.active == turnID {
			if cur := c.subagents[toolUseID]; cur != nil && cur.background && cur.status == "running" && cur.taskID != "" && !c.liveBgTasks[cur.taskID] {
				emit = c.emit
				status := "completed"
				if cur.stopRequested {
					status = "interrupted"
				}
				if !c.waitingSubagents {
					c.pendingBgWakeup = true
				}
				emits = append(emits, r.completeSubagentLocked(c, turnID, toolUseID, status, "")...)
				emits = append(emits, r.afterBackgroundSubagentUpdateLocked(c)...)
			}
		}
		r.mu.Unlock()
		for _, e := range emits {
			emitEvent(emit, e.method, e.payload)
		}
	}()
}

func (r *Router) handleSubagentStreamEvent(c *chat, client *Client, parentToolUseID string, evRaw json.RawMessage) {
	var ev struct {
		Type         string `json:"type"`
		Index        int    `json:"index"`
		ContentBlock struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
	}
	if json.Unmarshal(evRaw, &ev) != nil {
		return
	}

	var emits []pendingEmit
	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	emit := c.emit
	ws := c.Workspace
	sub, regEmits := r.ensureSubagentLocked(c, c.active, parentToolUseID)
	emits = append(emits, regEmits...)
	if sub == nil || len(sub.messages) >= maxSubagentTranscriptMsg {
		r.mu.Unlock()
		for _, e := range emits {
			emitEvent(emit, e.method, e.payload)
		}
		return
	}
	if sub.streamBlocks == nil {
		sub.streamBlocks = make(map[int]*streamBlock)
	}
	now := time.Now()
	sub.updatedAt = now
	c.worker.lastUsed = now

	switch ev.Type {
	case "content_block_start":
		switch ev.ContentBlock.Type {
		case "thinking":
			itemID := fmt.Sprintf("%s:think:%d", sub.id, len(sub.messages))
			sub.messages = append(sub.messages, message{ID: itemID, Role: "reasoning", Turn: subagentTurnID})
			sub.streamBlocks[ev.Index] = &streamBlock{kind: "thinking", msgIdx: len(sub.messages) - 1, itemID: itemID}
			sub.streamedThink = true
			emits = append(emits, pendingEmit{
				"item/reasoning/summaryPartAdded",
				map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "itemId": itemID, "summaryIndex": 0},
			})
		case "text":
			itemID := fmt.Sprintf("%s:msg:%d", sub.id, len(sub.messages))
			sub.messages = append(sub.messages, message{ID: itemID, Role: "assistant", Turn: subagentTurnID})
			sub.streamBlocks[ev.Index] = &streamBlock{kind: "text", msgIdx: len(sub.messages) - 1, itemID: itemID}
			sub.streamedText = true
		case "tool_use":
			tid := ev.ContentBlock.ID
			if tid == "" {
				tid = fmt.Sprintf("%s:tool:%d", sub.id, len(sub.messages))
			}
			sub.streamBlocks[ev.Index] = &streamBlock{kind: "tool_use", msgIdx: -1, itemID: tid, toolName: ev.ContentBlock.Name}
		}
	case "content_block_delta":
		if blk := sub.streamBlocks[ev.Index]; blk != nil {
			switch ev.Delta.Type {
			case "thinking_delta":
				if ev.Delta.Thinking != "" {
					if blk.msgIdx >= 0 && blk.msgIdx < len(sub.messages) {
						sub.messages[blk.msgIdx].Text += ev.Delta.Thinking
					}
					emits = append(emits, pendingEmit{
						"item/reasoning/summaryTextDelta",
						map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "itemId": blk.itemID, "summaryIndex": 0, "delta": ev.Delta.Thinking},
					})
				}
			case "text_delta":
				if ev.Delta.Text != "" {
					if blk.msgIdx >= 0 && blk.msgIdx < len(sub.messages) {
						sub.messages[blk.msgIdx].Text += ev.Delta.Text
					}
					emits = append(emits, pendingEmit{
						"item/agentMessage/delta",
						map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "itemId": blk.itemID, "delta": ev.Delta.Text},
					})
				}
			case "input_json_delta":
				if blk.inputBuf.Len() < 128*1024 {
					blk.inputBuf.WriteString(ev.Delta.PartialJSON)
				}
			}
		}
	case "content_block_stop":
		if blk := sub.streamBlocks[ev.Index]; blk != nil && blk.kind == "tool_use" && !blk.started {
			blk.started = true
			emits = append(emits, recordSubagentToolStartLocked(sub, blk.itemID, blk.toolName, ws, json.RawMessage(blk.inputBuf.String()))...)
		}
	}
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}

func recordSubagentToolStartLocked(sub *subagentState, tid, toolName, ws string, rawInput json.RawMessage) []pendingEmit {
	if sub.streamedTools == nil {
		sub.streamedTools = make(map[string]bool)
	}
	if sub.toolMsgIdx == nil {
		sub.toolMsgIdx = make(map[string]int)
	}
	if sub.streamedTools[tid] || len(sub.messages) >= maxSubagentTranscriptMsg {
		return nil
	}
	sub.streamedTools[tid] = true
	if isFileChangeTool(toolName) {
		changes := projectToolFileChanges(toolName, ws, rawInput)
		sub.messages = append(sub.messages, message{
			ID: tid, Role: "file_change", Turn: subagentTurnID, Status: "inProgress", Changes: changes,
		})
		sub.toolMsgIdx[tid] = len(sub.messages) - 1
		out := []pendingEmit{{
			"item/started",
			map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "item": map[string]any{"id": tid, "type": "fileChange", "status": "inProgress", "changes": changes}},
		}}
		if len(changes) > 0 {
			out = append(out, pendingEmit{
				"item/fileChange/patchUpdated",
				map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "itemId": tid, "changes": changes},
			})
		}
		return out
	}
	if isWebSearchTool(toolName) {
		cmd, q := summarizeToolInvocation(toolName, ws, rawInput)
		sub.messages = append(sub.messages, message{
			ID: tid, Role: "web_search", Command: cmd, Query: q, Turn: subagentTurnID, Status: "inProgress",
		})
		sub.toolMsgIdx[tid] = len(sub.messages) - 1
		return []pendingEmit{{
			"item/started",
			map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "item": map[string]any{"id": tid, "type": "webSearch", "query": q, "status": "inProgress"}},
		}}
	}
	cmd, _ := summarizeToolInvocation(toolName, ws, rawInput)
	sub.messages = append(sub.messages, message{
		ID: tid, Role: "command", Command: cmd, Turn: subagentTurnID, Status: "inProgress",
	})
	sub.toolMsgIdx[tid] = len(sub.messages) - 1
	return []pendingEmit{{
		"item/started",
		map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "item": map[string]any{"id": tid, "type": "commandExecution", "command": cmd, "status": "inProgress"}},
	}}
}

func (r *Router) handleSubagentAssistant(c *chat, client *Client, parentToolUseID string, body jsonlMessageBody) {
	var blocks []jsonlContentBlock
	if json.Unmarshal(body.Content, &blocks) != nil {
		return
	}
	var emits []pendingEmit
	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	emit := c.emit
	ws := c.Workspace
	sub, regEmits := r.ensureSubagentLocked(c, c.active, parentToolUseID)
	emits = append(emits, regEmits...)
	if sub == nil {
		r.mu.Unlock()
		for _, e := range emits {
			emitEvent(emit, e.method, e.payload)
		}
		return
	}
	now := time.Now()
	sub.updatedAt = now
	c.worker.lastUsed = now
	for i, b := range blocks {
		if len(sub.messages) >= maxSubagentTranscriptMsg {
			break
		}
		switch b.Type {
		case "thinking":
			if !sub.streamedThink && strings.TrimSpace(b.Thinking) != "" {
				itemID := fmt.Sprintf("%s:think-a:%d", sub.id, len(sub.messages))
				sub.messages = append(sub.messages, message{ID: itemID, Role: "reasoning", Text: b.Thinking, Turn: subagentTurnID})
				emits = append(emits,
					pendingEmit{"item/reasoning/summaryPartAdded", map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "itemId": itemID, "summaryIndex": 0}},
					pendingEmit{"item/reasoning/summaryTextDelta", map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "itemId": itemID, "summaryIndex": 0, "delta": b.Thinking}},
				)
			}
		case "text":
			if !sub.streamedText && strings.TrimSpace(b.Text) != "" {
				itemID := fmt.Sprintf("%s:msg-a:%d", sub.id, len(sub.messages))
				sub.messages = append(sub.messages, message{ID: itemID, Role: "assistant", Text: b.Text, Turn: subagentTurnID})
				emits = append(emits, pendingEmit{"item/agentMessage/delta", map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "itemId": itemID, "delta": b.Text}})
			}
		case "tool_use":
			tid := b.ID
			if tid == "" {
				tid = fmt.Sprintf("%s:tool-a:%d", sub.id, i)
			}
			emits = append(emits, recordSubagentToolStartLocked(sub, tid, b.Name, ws, b.Input)...)
		}
	}
	sub.streamBlocks = make(map[int]*streamBlock)
	sub.streamedText = false
	sub.streamedThink = false
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}

func (r *Router) handleSubagentUser(c *chat, client *Client, parentToolUseID string, body jsonlMessageBody) {
	_, _, toolResults := extractUserMessageText(body.Content)
	if len(toolResults) == 0 {
		return
	}
	var emits []pendingEmit
	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	emit := c.emit
	sub := r.findSubagentByToolOrTaskLocked(c, parentToolUseID, "")
	if sub == nil {
		r.mu.Unlock()
		return
	}
	now := time.Now()
	sub.updatedAt = now
	c.worker.lastUsed = now
	for _, tr := range toolResults {
		idx, ok := sub.toolMsgIdx[tr.ToolUseID]
		if !ok || idx < 0 || idx >= len(sub.messages) {
			continue
		}
		outText := extractToolResultText(tr.Content)
		status := "completed"
		ec := 0
		if tr.IsError {
			status = "failed"
			ec = 1
		}
		sub.messages[idx].Status = status
		sub.messages[idx].ExitCode = &ec
		role := sub.messages[idx].Role
		if role == "command" && outText != "" {
			if sub.messages[idx].Text != "" {
				sub.messages[idx].Text += "\n" + outText
			} else {
				sub.messages[idx].Text = outText
			}
			emits = append(emits, pendingEmit{
				"item/commandExecution/outputDelta",
				map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "itemId": tr.ToolUseID, "delta": outText},
			})
		}
		item := map[string]any{"id": tr.ToolUseID, "status": status}
		switch role {
		case "file_change":
			item["type"] = "fileChange"
			item["changes"] = sub.messages[idx].Changes
		case "web_search":
			item["type"] = "webSearch"
			item["query"] = sub.messages[idx].Query
		default:
			item["type"] = "commandExecution"
			item["command"] = sub.messages[idx].Command
			item["exitCode"] = ec
		}
		emits = append(emits, pendingEmit{
			"item/completed",
			map[string]any{"threadId": sub.id, "turnId": subagentTurnID, "item": item},
		})
	}
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}

// carryOlderAgentActivities prepends up to 64 active/recent older agent_activity
// entries onto the latest paginated slice via :summary: IDs so the Android Agents
// chip remains visible even in long sessions.
func carryOlderAgentActivities(all []message, start int) []message {
	if start <= 0 || start > len(all) {
		return nil
	}
	seenInPage := make(map[string]bool)
	for _, m := range all[start:] {
		if m.Role == "agent_activity" {
			for _, id := range activityTargetIDs(m.ActivityItem) {
				seenInPage[id] = true
			}
		}
	}
	latestOlder := make(map[string]message)
	var order []string
	for _, m := range all[:start] {
		if m.Role != "agent_activity" || m.ActivityItem == nil {
			continue
		}
		for _, id := range activityTargetIDs(m.ActivityItem) {
			if seenInPage[id] {
				continue
			}
			if _, exists := latestOlder[id]; !exists {
				order = append(order, id)
			}
			copyMsg := m
			copyMsg.ID = id + ":summary:activity"
			copyMsg.ActivityItem = cloneActivityItem(m.ActivityItem)
			latestOlder[id] = copyMsg
		}
	}
	if len(order) > maxCarriedAgentActivity {
		order = order[len(order)-maxCarriedAgentActivity:]
	}
	out := make([]message, 0, len(order))
	for _, id := range order {
		out = append(out, latestOlder[id])
	}
	return out
}

func activityTargetIDs(item map[string]any) []string {
	if item == nil {
		return nil
	}
	var ids []string
	switch targets := item["targets"].(type) {
	case []map[string]any:
		for _, t := range targets {
			if id, _ := t["id"].(string); id != "" {
				ids = append(ids, id)
			}
		}
	case []any:
		for _, raw := range targets {
			if t, ok := raw.(map[string]any); ok {
				if id, _ := t["id"].(string); id != "" {
					ids = append(ids, id)
				}
			}
		}
	}
	return ids
}

func (r *Router) handleSubagentCommand(ctx context.Context, cmd bridge.Command, subID, canonicalWS string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	parentNative, toolUseID, ok := parseSubagentID(subID)
	if !ok {
		return nil, true, errors.New("invalid Claude Code subagent ID")
	}
	parentID := prefix + parentNative

	r.mu.Lock()
	c := r.chats[parentID]
	deleted := c != nil && c.Deleted
	r.mu.Unlock()
	if c == nil {
		_ = r.DiscoverThreads(ctx, canonicalWS, true)
		r.mu.Lock()
		c = r.chats[parentID]
		deleted = c != nil && c.Deleted
		r.mu.Unlock()
	}
	if c == nil || deleted {
		return nil, true, errors.New("Claude Code subagent parent session not found")
	}
	if c.Workspace != canonicalWS {
		return nil, true, errors.New("subagent outside workspace")
	}

	switch cmd.Method {
	case "threads/resume":
		r.syncTranscriptFromDisk(c)
		r.mu.Lock()
		sub := r.findSubagentByToolOrTaskLocked(c, toolUseID, "")
		if sub == nil {
			r.mu.Unlock()
			return nil, true, errors.New("Claude Code subagent not found")
		}
		if emit != nil {
			c.emit = emit
		}
		threadMap := r.subagentThreadMapLocked(c, sub)
		r.mu.Unlock()
		return map[string]any{"thread": threadMap}, true, nil

	case "threads/turn_activity":
		var turnID string
		if raw, ok := p["turn_id"]; ok {
			_ = json.Unmarshal(raw, &turnID)
		}
		turnID = strings.TrimSpace(turnID)
		if turnID == "" {
			return nil, true, errors.New("turn_id is required")
		}
		r.syncTranscriptFromDisk(c)
		r.mu.Lock()
		defer r.mu.Unlock()
		sub := r.findSubagentByToolOrTaskLocked(c, toolUseID, "")
		if sub == nil {
			return nil, true, errors.New("Claude Code subagent not found")
		}
		items := claudeMessagesToCompactItems(sub.messages)
		turns := historycompact.PartitionTurns(items)
		start, end, ok := historycompact.FindTurnActivityIndices(turns, items, turnID)
		work := []message{}
		if ok {
			for _, m := range sub.messages[start:end] {
				if historycompact.IsCollapsibleWorkRole(m.Role) {
					work = append(work, cloneSingleMessage(m))
				}
			}
		}
		return map[string]any{"thread_id": subID, "turn_id": turnID, "messages": work}, true, nil

	case "threads/read":
		include := false
		if raw, ok := p["include_turns"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &include) != nil {
				return nil, true, errors.New("include_turns must be boolean")
			}
		}
		limit := 0
		if raw, ok := p["limit"]; ok {
			if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 50 {
				return nil, true, errors.New("history limit must be 1..50")
			}
		} else if _, ok := p["cursor"]; ok {
			return nil, true, errors.New("history cursor requires limit")
		}
		var cursor string
		if raw, ok := p["cursor"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &cursor) != nil {
				return nil, true, errors.New("invalid history cursor")
			}
		}
		r.syncTranscriptFromDisk(c)
		r.mu.Lock()
		defer r.mu.Unlock()
		sub := r.findSubagentByToolOrTaskLocked(c, toolUseID, "")
		if sub == nil {
			return nil, true, errors.New("Claude Code subagent not found")
		}
		threadMap := r.subagentThreadMapLocked(c, sub)
		if !include {
			return map[string]any{"thread": threadMap}, true, nil
		}
		msgs := cloneMessages(sub.messages)
		active := sub.status == "running" && c.active != ""
		phase := execution.PhaseIdle
		var activeElapsedMs *int64
		if active {
			phase = execution.PhaseWorking
			if !sub.startedAt.IsZero() {
				e := time.Since(sub.startedAt).Milliseconds()
				if e < 0 {
					e = 0
				}
				activeElapsedMs = &e
			}
		}
		end := len(msgs)
		if cursor != "" {
			n, err := strconv.Atoi(cursor)
			if err != nil || n < 0 || n > end {
				return nil, true, errors.New("invalid history cursor")
			}
			end = n
		}
		start := 0
		if limit > 0 && end > limit {
			start = end - limit
		}
		pageMsgs := msgs[start:end]
		res := map[string]any{
			"thread":   threadMap,
			"messages": pageMsgs,
		}
		activeTurn := ""
		if active {
			activeTurn = subagentTurnID
		}
		execution.AnnotateReadResult(res, active, activeTurn, activeElapsedMs, phase)
		if limit > 0 {
			h := sha256.New()
			h.Write([]byte("cc-sub-history-v1\x00"))
			h.Write([]byte(sub.status + "\x00"))
			b, _ := json.Marshal(msgs)
			h.Write(b)
			res["history_revision"] = fmt.Sprintf("%x", h.Sum(nil))
			res["next_cursor"] = nil
			if start > 0 {
				res["next_cursor"] = strconv.Itoa(start)
			}
		}
		return res, true, nil

	case "turn/interrupt":
		r.mu.Lock()
		sub := r.findSubagentByToolOrTaskLocked(c, toolUseID, "")
		var worker *Client
		if c.worker != nil && c.worker.client.Alive() {
			worker = c.worker.client
		}
		active := sub != nil && sub.status == "running" && c.active != ""
		parentTurn := c.active
		activeEmit := c.emit
		label := ""
		canonSubID := subID
		stopID := toolUseID
		if sub != nil {
			label = sub.label
			canonSubID = sub.id
			if sub.taskID != "" {
				stopID = sub.taskID
			}
		}
		r.mu.Unlock()
		if !active || worker == nil {
			return nil, true, errors.New("subagent is no longer running")
		}
		if err := worker.StopTask(ctx, stopID); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if cur := r.findSubagentByToolOrTaskLocked(c, toolUseID, ""); cur != nil {
			cur.stopRequested = true
		}
		r.mu.Unlock()
		emitEvent(activeEmit, "item/completed", map[string]any{
			"threadId": c.ID,
			"turnId":   parentTurn,
			"item": map[string]any{
				"id":      canonSubID + ":stopRequested",
				"type":    "agentActivity",
				"action":  "stopRequested",
				"targets": []map[string]any{{"id": canonSubID, "label": label, "status": "running", "openable": true}},
			},
		})
		return map[string]any{"interrupted": true}, true, nil

	default:
		return nil, true, errors.New("subagent conversations are read-only")
	}
}

func (r *Router) subagentThreadMapLocked(c *chat, sub *subagentState) map[string]any {
	statusType := "idle"
	if sub.status == "running" && c.active != "" {
		statusType = "active"
	}
	return map[string]any{
		"id":         sub.id,
		"agent":      "claude",
		"cwd":        c.Workspace,
		"name":       sub.label,
		"preview":    sub.label,
		"is_subagent": true,
		"parent_id":  c.ID,
		"status":     map[string]any{"type": statusType},
	}
}

// handleSystemEvent wires Claude Code `type:"system"` frames (`task_started`,
// `task_updated`, `task_notification`, `background_tasks_changed`, and `status`)
// so background subagents track task IDs, remain alive across parent idle waits,
// complete cleanly, and resume parent turns when Claude autonomously wakes up.
func (r *Router) handleSystemEvent(c *chat, client *Client, raw json.RawMessage) {
	var sys struct {
		Subtype             string `json:"subtype"`
		Status              string `json:"status"`
		TaskID              string `json:"task_id"`
		TaskIDCamel         string `json:"taskId"`
		ToolUseID           string `json:"tool_use_id"`
		ToolUseIDCamel      string `json:"toolUseId"`
		ToolUseIDUpper      string `json:"toolUseID"`
		Description         string `json:"description"`
		SubagentType        string `json:"subagent_type"`
		SubagentTypeCamel   string `json:"subagentType"`
		Prompt              string `json:"prompt"`
		IsBackgrounded      bool   `json:"is_backgrounded"`
		IsBackgroundedCamel bool   `json:"isBackgrounded"`
		Summary             string `json:"summary"`
		Tasks               *[]struct {
			TaskID      string `json:"task_id"`
			TaskIDCamel string `json:"taskId"`
		} `json:"tasks"`
	}
	if json.Unmarshal(raw, &sys) != nil {
		return
	}
	switch sys.Subtype {
	case "task_started", "task_updated", "task_notification", "background_tasks_changed", "status":
	default:
		return
	}

	taskID := strings.TrimSpace(sys.TaskID)
	if taskID == "" {
		taskID = strings.TrimSpace(sys.TaskIDCamel)
	}
	toolUseID := strings.TrimSpace(sys.ToolUseID)
	if toolUseID == "" {
		toolUseID = strings.TrimSpace(sys.ToolUseIDCamel)
	}
	if toolUseID == "" {
		toolUseID = strings.TrimSpace(sys.ToolUseIDUpper)
	}

	var emits []pendingEmit
	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	emit := c.emit
	c.worker.lastUsed = time.Now()

	switch sys.Subtype {
	case "task_started":
		if toolUseID == "" && taskID == "" {
			r.mu.Unlock()
			return
		}
		role := strings.TrimSpace(sys.SubagentType)
		if role == "" {
			role = strings.TrimSpace(sys.SubagentTypeCamel)
		}
		label := formatSubagentLabel(role, sys.Description)
		isBg := sys.IsBackgrounded || sys.IsBackgroundedCamel
		if existing := r.findSubagentByToolOrTaskLocked(c, toolUseID, taskID); existing != nil {
			if isBg {
				_, regEmits := r.reactivateBackgroundSubagentLocked(c, c.active, toolUseID, taskID, label, sys.Prompt)
				emits = append(emits, regEmits...)
			} else {
				if toolUseID != "" && toolUseID != existing.toolUseID {
					if existing.aliasToolUseIDs == nil {
						existing.aliasToolUseIDs = make(map[string]bool)
					}
					existing.aliasToolUseIDs[toolUseID] = true
				}
				if taskID != "" && existing.taskID == "" {
					existing.taskID = taskID
				}
				if label != "" && label != "Claude subagent" && (existing.label == "" || existing.label == "Claude subagent") {
					existing.label = label
					actItem := makeActivityItem("started", existing.id, existing.label, "running", true)
					updateSubagentActivityCardLocked(c, existing, actItem)
					emits = append(emits, pendingEmit{
						method: "item/started",
						payload: map[string]any{
							"threadId": c.ID,
							"turnId":   c.active,
							"item": map[string]any{
								"id":      existing.id + ":activity",
								"type":    "agentActivity",
								"action":  "started",
								"targets": actItem["targets"],
							},
						},
					})
				}
				emits = append(emits, prependSubagentPromptLocked(existing, sys.Prompt)...)
			}
			break
		}
		if toolUseID == "" {
			r.mu.Unlock()
			return
		}
		sub, regEmits := r.ensureSubagentLocked(c, c.active, toolUseID)
		emits = append(emits, regEmits...)
		if sub != nil {
			if taskID != "" {
				sub.taskID = taskID
				if c.liveBgTasks[taskID] {
					sub.seenInBgTasks = true
				}
			}
			if isBg {
				sub.background = true
			}
			if label != "" && label != "Claude subagent" && (sub.label == "" || sub.label == "Claude subagent") {
				sub.label = label
				actItem := makeActivityItem("started", sub.id, sub.label, "running", true)
				updateSubagentActivityCardLocked(c, sub, actItem)
				emits = append(emits, pendingEmit{
					method: "item/started",
					payload: map[string]any{
						"threadId": c.ID,
						"turnId":   c.active,
						"item": map[string]any{
							"id":      sub.id + ":activity",
							"type":    "agentActivity",
							"action":  "started",
							"targets": actItem["targets"],
						},
					},
				})
			}
			emits = append(emits, prependSubagentPromptLocked(sub, sys.Prompt)...)
		}

	case "task_updated":
		// Refreshing c.worker.lastUsed above keeps long-running background workers alive.

	case "task_notification":
		sub := r.findSubagentByToolOrTaskLocked(c, toolUseID, taskID)
		if sub != nil && sub.status == "running" {
			mapped := mapTaskNotificationStatus(sys.Status)
			if sub.background && !c.waitingSubagents {
				c.pendingBgWakeup = true
			}
			emits = append(emits, r.completeSubagentLocked(c, c.active, sub.toolUseID, mapped, strings.TrimSpace(sys.Summary))...)
			emits = append(emits, r.afterBackgroundSubagentUpdateLocked(c)...)
		}

	case "background_tasks_changed":
		if sys.Tasks != nil {
			liveTasks := make(map[string]bool, len(*sys.Tasks))
			for _, t := range *sys.Tasks {
				tid := strings.TrimSpace(t.TaskID)
				if tid == "" {
					tid = strings.TrimSpace(t.TaskIDCamel)
				}
				if tid != "" {
					liveTasks[tid] = true
				}
			}
			c.liveBgTasks = liveTasks
			var missingIDs []string
			for id, sub := range c.subagents {
				if sub.taskID != "" && liveTasks[sub.taskID] {
					sub.seenInBgTasks = true
					sub.missingFallbackArmed = false
					continue
				}
				if sub.background && sub.status == "running" && sub.seenInBgTasks && sub.taskID != "" && !liveTasks[sub.taskID] {
					missingIDs = append(missingIDs, id)
				}
			}
			sort.Strings(missingIDs)
			for _, id := range missingIDs {
				r.scheduleMissingTaskFallbackLocked(c, c.active, id)
			}
		}

	case "status":
		if c.waitingSubagents && strings.EqualFold(strings.TrimSpace(sys.Status), "requesting") {
			emits = append(emits, r.resumeParentFromWaitingSubagentsLocked(c)...)
		}
	}
	r.mu.Unlock()
	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}
