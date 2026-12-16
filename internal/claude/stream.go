package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/execution"
)

func (r *Router) onStreamEvent(c *chat, client *Client, raw json.RawMessage) {
	var env struct {
		ParentToolUseID      string          `json:"parent_tool_use_id"`
		ParentToolUseIDCamel string          `json:"parentToolUseID"`
		Event                json.RawMessage `json:"event"`
	}
	if json.Unmarshal(raw, &env) != nil || len(env.Event) == 0 {
		return
	}
	parentTool := strings.TrimSpace(env.ParentToolUseID)
	if parentTool == "" {
		parentTool = strings.TrimSpace(env.ParentToolUseIDCamel)
	}
	if parentTool != "" {
		r.handleSubagentStreamEvent(c, client, parentTool, env.Event)
		return
	}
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
		Usage *usageStats `json:"usage"`
	}
	if json.Unmarshal(env.Event, &ev) != nil {
		return
	}

	var preEmits []pendingEmit
	r.mu.Lock()
	if c.active == "" {
		if ae := r.adoptQueuedSteerLocked(c, client); ae != nil {
			preEmits = append(preEmits, *ae)
		}
	}
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	c.worker.lastUsed = time.Now()
	if c.waitingSubagents {
		preEmits = append(preEmits, r.resumeParentFromWaitingSubagentsLocked(c)...)
	}
	turnID := c.active
	emit := c.emit
	ws := c.Workspace
	emitPre := func() {
		for _, pe := range preEmits {
			emitEvent(emit, pe.method, pe.payload)
		}
	}

	switch ev.Type {
	case "content_block_start":
		idx := ev.Index
		switch ev.ContentBlock.Type {
		case "thinking":
			itemID := fmt.Sprintf("%s:think:%d", turnID, len(c.activeMsgs))
			c.activeMsgs = append(c.activeMsgs, message{ID: itemID, Role: "reasoning", Turn: turnID})
			c.streamBlocks[idx] = &streamBlock{kind: "thinking", msgIdx: len(c.activeMsgs) - 1, itemID: itemID}
			c.streamedThink = true
			r.mu.Unlock()
			emitPre()
			emitEvent(emit, "item/reasoning/summaryPartAdded", map[string]any{
				"threadId": c.ID, "turnId": turnID, "itemId": itemID, "summaryIndex": 0,
			})
			return
		case "text":
			itemID := fmt.Sprintf("%s:msg:%d", turnID, len(c.activeMsgs))
			c.activeMsgs = append(c.activeMsgs, message{ID: itemID, Role: "assistant", Turn: turnID})
			c.streamBlocks[idx] = &streamBlock{kind: "text", msgIdx: len(c.activeMsgs) - 1, itemID: itemID}
			c.streamedText = true
			r.mu.Unlock()
			emitPre()
			return
		case "tool_use":
			tid := ev.ContentBlock.ID
			if tid == "" {
				tid = fmt.Sprintf("%s:tool:%d", turnID, len(c.activeMsgs))
			}
			c.streamBlocks[idx] = &streamBlock{kind: "tool_use", msgIdx: -1, itemID: tid, toolName: ev.ContentBlock.Name}
			r.mu.Unlock()
			emitPre()
			return
		}

	case "content_block_delta":
		blk := c.streamBlocks[ev.Index]
		if blk == nil {
			r.mu.Unlock()
			emitPre()
			return
		}
		switch ev.Delta.Type {
		case "thinking_delta":
			if ev.Delta.Thinking == "" {
				r.mu.Unlock()
				emitPre()
				return
			}
			if blk.msgIdx >= 0 && blk.msgIdx < len(c.activeMsgs) {
				c.activeMsgs[blk.msgIdx].Text += ev.Delta.Thinking
			}
			itemID := blk.itemID
			r.mu.Unlock()
			emitPre()
			emitEvent(emit, "item/reasoning/summaryTextDelta", map[string]any{
				"threadId": c.ID, "turnId": turnID, "itemId": itemID, "summaryIndex": 0, "delta": ev.Delta.Thinking,
			})
			return
		case "text_delta":
			if ev.Delta.Text == "" {
				r.mu.Unlock()
				emitPre()
				return
			}
			if blk.msgIdx >= 0 && blk.msgIdx < len(c.activeMsgs) {
				c.activeMsgs[blk.msgIdx].Text += ev.Delta.Text
			}
			itemID := blk.itemID
			r.mu.Unlock()
			emitPre()
			emitEvent(emit, "item/agentMessage/delta", map[string]any{
				"threadId": c.ID, "turnId": turnID, "itemId": itemID, "delta": ev.Delta.Text,
			})
			return
		case "input_json_delta":
			if blk.inputBuf.Len() < 256*1024 {
				blk.inputBuf.WriteString(ev.Delta.PartialJSON)
			}
		}

	case "content_block_stop":
		blk := c.streamBlocks[ev.Index]
		if blk != nil && blk.kind == "tool_use" && !blk.started {
			blk.started = true
			rawIn := json.RawMessage(blk.inputBuf.String())
			toolEmits := r.recordToolStartLocked(c, turnID, blk.itemID, blk.toolName, ws, rawIn)
			r.mu.Unlock()
			emitPre()
			for _, te := range toolEmits {
				emitEvent(emit, te.method, te.payload)
			}
			return
		}

	case "message_delta":
		if ev.Usage != nil && ev.Usage.contextTokens() > 0 {
			r.updateLiveUsageLocked(c, *ev.Usage, 0, false)
			tu := cloneTokenUsage(c.usage)
			r.mu.Unlock()
			emitPre()
			emitEvent(emit, "thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": tu})
			return
		}
	}
	r.mu.Unlock()
	emitPre()
}

func (r *Router) recordToolStartLocked(c *chat, turnID, tid, toolName, ws string, rawInput json.RawMessage) []pendingEmit {
	if c.streamedTools[tid] {
		return nil
	}
	c.streamedTools[tid] = true
	if isSubagentTool(toolName) {
		return r.registerSubagentStartLocked(c, turnID, tid, toolName, rawInput)
	}
	if isFileChangeTool(toolName) {
		changes := projectToolFileChanges(toolName, ws, rawInput)
		c.activeMsgs = append(c.activeMsgs, message{
			ID: tid, Role: "file_change", Turn: turnID, Status: "inProgress", Changes: changes,
		})
		c.toolMsgIdx[tid] = len(c.activeMsgs) - 1
		out := []pendingEmit{{
			"item/started",
			map[string]any{
				"threadId": c.ID, "turnId": turnID,
				"item": map[string]any{"id": tid, "type": "fileChange", "status": "inProgress", "changes": changes},
			},
		}}
		if len(changes) > 0 {
			out = append(out, pendingEmit{
				"item/fileChange/patchUpdated",
				map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": tid, "changes": changes},
			})
		}
		return out
	}
	if isWebSearchTool(toolName) {
		cmd, q := summarizeToolInvocation(toolName, ws, rawInput)
		c.activeMsgs = append(c.activeMsgs, message{
			ID: tid, Role: "web_search", Command: cmd, Query: q, Turn: turnID, Status: "inProgress",
		})
		c.toolMsgIdx[tid] = len(c.activeMsgs) - 1
		return []pendingEmit{{
			"item/started",
			map[string]any{
				"threadId": c.ID, "turnId": turnID,
				"item": map[string]any{"id": tid, "type": "webSearch", "query": q, "status": "inProgress"},
			},
		}}
	}
	cmd, _ := summarizeToolInvocation(toolName, ws, rawInput)
	c.activeMsgs = append(c.activeMsgs, message{
		ID: tid, Role: "command", Command: cmd, Turn: turnID, Status: "inProgress",
	})
	c.toolMsgIdx[tid] = len(c.activeMsgs) - 1
	return []pendingEmit{{
		"item/started",
		map[string]any{
			"threadId": c.ID, "turnId": turnID,
			"item": map[string]any{"id": tid, "type": "commandExecution", "command": cmd, "status": "inProgress"},
		},
	}}
}

func (r *Router) onAssistant(c *chat, client *Client, raw json.RawMessage) {
	var env struct {
		ParentToolUseID      string           `json:"parent_tool_use_id"`
		ParentToolUseIDCamel string           `json:"parentToolUseID"`
		Message              jsonlMessageBody `json:"message"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	parentTool := strings.TrimSpace(env.ParentToolUseID)
	if parentTool == "" {
		parentTool = strings.TrimSpace(env.ParentToolUseIDCamel)
	}
	if parentTool != "" {
		r.handleSubagentAssistant(c, client, parentTool, env.Message)
		return
	}
	var blocks []jsonlContentBlock
	_ = json.Unmarshal(env.Message.Content, &blocks)

	var emits []pendingEmit

	r.mu.Lock()
	if c.active == "" {
		if ae := r.adoptQueuedSteerLocked(c, client); ae != nil {
			emits = append(emits, *ae)
		}
	}
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	c.worker.lastUsed = time.Now()
	if c.waitingSubagents {
		emits = append(emits, r.resumeParentFromWaitingSubagentsLocked(c)...)
	}
	turnID := c.active
	emit := c.emit
	ws := c.Workspace

	if env.Message.Usage != nil && env.Message.Usage.contextTokens() > 0 {
		r.updateLiveUsageLocked(c, *env.Message.Usage, 0, false)
		emits = append(emits, pendingEmit{"thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": cloneTokenUsage(c.usage)}})
	}
	for i, b := range blocks {
		switch b.Type {
		case "thinking":
			if !c.streamedThink && strings.TrimSpace(b.Thinking) != "" {
				itemID := fmt.Sprintf("%s:think-a:%d", turnID, len(c.activeMsgs))
				c.activeMsgs = append(c.activeMsgs, message{ID: itemID, Role: "reasoning", Text: b.Thinking, Turn: turnID})
				emits = append(emits,
					pendingEmit{"item/reasoning/summaryPartAdded", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": itemID, "summaryIndex": 0}},
					pendingEmit{"item/reasoning/summaryTextDelta", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": itemID, "summaryIndex": 0, "delta": b.Thinking}},
				)
			}
		case "text":
			if !c.streamedText && strings.TrimSpace(b.Text) != "" {
				itemID := fmt.Sprintf("%s:msg-a:%d", turnID, len(c.activeMsgs))
				c.activeMsgs = append(c.activeMsgs, message{ID: itemID, Role: "assistant", Text: b.Text, Turn: turnID})
				emits = append(emits, pendingEmit{"item/agentMessage/delta", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": itemID, "delta": b.Text}})
			}
		case "tool_use":
			tid := b.ID
			if tid == "" {
				tid = fmt.Sprintf("%s:tool-a:%d", turnID, i)
			}
			emits = append(emits, r.recordToolStartLocked(c, turnID, tid, b.Name, ws, b.Input)...)
		}
	}
	// Reset per-message streaming flags so the next assistant message in a multi-step
	// tool loop captures fallback blocks cleanly if partial deltas are omitted.
	c.streamBlocks = make(map[int]*streamBlock)
	c.streamedText = false
	c.streamedThink = false
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}

func (r *Router) onUser(c *chat, client *Client, raw json.RawMessage) {
	var env struct {
		ParentToolUseID      string           `json:"parent_tool_use_id"`
		ParentToolUseIDCamel string           `json:"parentToolUseID"`
		ToolUseResult        json.RawMessage  `json:"tool_use_result"`
		ToolUseResultCamel   json.RawMessage  `json:"toolUseResult"`
		Message              jsonlMessageBody `json:"message"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	parentTool := strings.TrimSpace(env.ParentToolUseID)
	if parentTool == "" {
		parentTool = strings.TrimSpace(env.ParentToolUseIDCamel)
	}
	if parentTool != "" {
		r.handleSubagentUser(c, client, parentTool, env.Message)
		return
	}
	_, _, toolResults := extractUserMessageText(env.Message.Content)
	if len(toolResults) == 0 {
		return
	}
	rawTUR := env.ToolUseResult
	if len(rawTUR) == 0 {
		rawTUR = env.ToolUseResultCamel
	}

	var emits []pendingEmit

	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	c.worker.lastUsed = time.Now()
	turnID := c.active
	emit := c.emit
	singleToolResult := len(toolResults) == 1
	for _, tr := range toolResults {
		outText := extractToolResultText(tr.Content)
		isAsync, agentID := false, ""
		if !tr.IsError {
			isAsync, agentID = isAsyncLaunchToolResult(rawTUR, outText, singleToolResult)
		}
		if sub := r.findSubagentByToolOrTaskLocked(c, tr.ToolUseID, ""); sub != nil {
			if isAsync {
				_, reactEmits := r.reactivateBackgroundSubagentLocked(c, turnID, tr.ToolUseID, agentID, "", "")
				emits = append(emits, reactEmits...)
				// If the launching tool (e.g., SendMessage) was also recorded as a regular
				// command item before task_started aliased it, settle that command item cleanly.
				if idx, ok := c.toolMsgIdx[tr.ToolUseID]; ok && idx >= 0 && idx < len(c.activeMsgs) && c.activeMsgs[idx].Role != "agent_activity" && c.activeMsgs[idx].Status == "inProgress" {
					ec := 0
					c.activeMsgs[idx].Status = "completed"
					c.activeMsgs[idx].ExitCode = &ec
					emits = append(emits, pendingEmit{
						"item/completed",
						map[string]any{"threadId": c.ID, "turnId": turnID, "item": map[string]any{
							"id": tr.ToolUseID, "type": "commandExecution", "command": c.activeMsgs[idx].Command, "status": "completed", "exitCode": ec,
						}},
					})
				}
				continue
			}
			st := "completed"
			if tr.IsError {
				st = "errored"
			}
			emits = append(emits, r.completeSubagentLocked(c, turnID, sub.toolUseID, st, outText)...)
			continue
		}
		if idx, ok := c.toolMsgIdx[tr.ToolUseID]; ok && idx >= 0 && idx < len(c.activeMsgs) {
			status := "completed"
			ec := 0
			if tr.IsError {
				status = "failed"
				ec = 1
			}
			c.activeMsgs[idx].Status = status
			c.activeMsgs[idx].ExitCode = &ec
			role := c.activeMsgs[idx].Role
			if role == "command" && outText != "" && !isAsync {
				if c.activeMsgs[idx].Text != "" {
					c.activeMsgs[idx].Text += "\n" + outText
				} else {
					c.activeMsgs[idx].Text = outText
				}
				emits = append(emits, pendingEmit{
					"item/commandExecution/outputDelta",
					map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": tr.ToolUseID, "delta": outText},
				})
			}
			item := map[string]any{"id": tr.ToolUseID, "status": status}
			switch role {
			case "file_change":
				item["type"] = "fileChange"
				item["changes"] = c.activeMsgs[idx].Changes
			case "web_search":
				item["type"] = "webSearch"
				item["query"] = c.activeMsgs[idx].Query
			default:
				item["type"] = "commandExecution"
				item["command"] = c.activeMsgs[idx].Command
				item["exitCode"] = ec
			}
			emits = append(emits, pendingEmit{
				"item/completed",
				map[string]any{"threadId": c.ID, "turnId": turnID, "item": item},
			})
		}
		if isAsync {
			_, reactEmits := r.reactivateBackgroundSubagentLocked(c, turnID, tr.ToolUseID, agentID, "", "")
			emits = append(emits, reactEmits...)
		}
	}
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}

func (r *Router) finalizeActiveToolsLocked(c *chat, turnID, status string) []pendingEmit {
	if len(c.activeMsgs) <= 1 {
		return nil
	}
	toolStatus := status
	if toolStatus == "" || toolStatus == "inProgress" {
		toolStatus = "failed"
	}
	ec := 0
	if toolStatus != "completed" {
		ec = 1
	}
	var emits []pendingEmit
	for i := 1; i < len(c.activeMsgs); i++ {
		m := &c.activeMsgs[i]
		if m.Status != "inProgress" {
			continue
		}
		m.Status = toolStatus
		item := map[string]any{"id": m.ID, "status": toolStatus}
		switch m.Role {
		case "file_change":
			item["type"] = "fileChange"
			item["changes"] = m.Changes
		case "web_search":
			item["type"] = "webSearch"
			item["query"] = m.Query
		default:
			v := ec
			m.ExitCode = &v
			item["type"] = "commandExecution"
			item["command"] = m.Command
			item["exitCode"] = v
		}
		emits = append(emits, pendingEmit{
			method:  "item/completed",
			payload: map[string]any{"threadId": c.ID, "turnId": turnID, "item": item},
		})
	}
	return emits
}

type turnSettlement struct {
	threadID       string
	turnID         string
	status         string
	durMs          int64
	notice         *diagnostic.TurnNotice
	emit           func(string, json.RawMessage)
	resolvedIDs    []string
	subEmits       []pendingEmit
	toolEmits      []pendingEmit
	tokenEmit      *tokenUsagePayload
	goalEv         map[string]any
	shouldContinue bool
	goalGen        uint64
	notifyHook     func()
}

func (r *Router) wakeupGraceLocked() time.Duration {
	if r.subagentWakeupGrace > 0 {
		return r.subagentWakeupGrace
	}
	return defaultSubagentWakeupGrace
}

func (r *Router) cancelWakeupGraceLocked(c *chat) {
	c.wakeupGraceGen++
	if c.wakeupGraceCancel != nil {
		c.wakeupGraceCancel()
		c.wakeupGraceCancel = nil
	}
}

func (r *Router) startWakeupGraceLocked(c *chat, turnID string) {
	r.cancelWakeupGraceLocked(c)
	if r.closing || c.Deleted || turnID == "" {
		return
	}
	grace := r.wakeupGraceLocked()
	gen := c.wakeupGraceGen
	gctx, gcancel := context.WithCancel(r.ctx)
	c.wakeupGraceCancel = gcancel
	r.bgWG.Add(1)
	go func() {
		defer r.bgWG.Done()
		defer gcancel()
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-gctx.Done():
			return
		case <-timer.C:
		}
		r.finishWaitingTurn(c, turnID, gen, "completed")
	}()
}

func (r *Router) finishWaitingTurn(c *chat, turnID string, gen uint64, status string) {
	var (
		settled    bool
		settlement turnSettlement
	)
	r.mu.Lock()
	if !r.closing && !c.Deleted && c.active == turnID && c.waitingSubagents && c.wakeupGraceGen == gen &&
		!r.hasRunningBackgroundSubagentLocked(c) && !r.hasPendingLocked(c.ID) {
		if status == "completed" {
			c.pendingBgWakeup = true
		}
		settlement = r.settleTurnLocked(c, status, 0, 0, "", nil, nil)
		settled = true
	}
	r.mu.Unlock()
	if settled {
		r.emitTurnSettlement(c, settlement)
	}
}

func (r *Router) settleTurnLocked(c *chat, status string, durMs, deltaTokens int64, fallbackAssistantText string, notice *diagnostic.TurnNotice, tokenEmit *tokenUsagePayload) turnSettlement {
	r.cancelWakeupGraceLocked(c)
	c.waitingSubagents = false
	turnID := c.active
	emit := c.emit

	if !c.turnStartedAt.IsZero() {
		wall := time.Since(c.turnStartedAt).Milliseconds()
		if wall < 0 {
			wall = 0
		}
		if durMs <= 0 || wall > durMs {
			durMs = wall
		}
	}

	lastAssistantText := fallbackAssistantText
	for i := len(c.activeMsgs) - 1; i >= 0; i-- {
		if c.activeMsgs[i].Role == "assistant" && strings.TrimSpace(c.activeMsgs[i].Text) != "" {
			lastAssistantText = c.activeMsgs[i].Text
			break
		}
	}

	if len(c.activeMsgs) > 0 && c.activeMsgs[0].Role == "user" {
		d := durMs
		c.activeMsgs[0].DurationMs = &d
		c.activeMsgs[0].Status = status
		c.activeMsgs[0].Notice = notice
	}
	subEmits := r.finalizeActiveSubagentsLocked(c, turnID, status)
	toolEmits := r.finalizeActiveToolsLocked(c, turnID, status)
	c.messages = append(c.messages, c.activeMsgs...)
	c.activeMsgs = nil
	c.streamBlocks = nil
	c.toolMsgIdx = nil
	c.streamedTools = nil
	c.streamedText = false
	c.streamedThink = false
	c.active = ""
	c.interruptedTurn = ""
	c.liveBgTasks = nil
	if status != "completed" {
		c.recentSteerAt = time.Time{}
		c.recentTaskNotifAt = time.Time{}
		c.pendingBgWakeup = false
	} else if c.pendingBgWakeup {
		c.recentTaskNotifAt = time.Now()
		c.pendingBgWakeup = false
	}
	c.UpdatedAt = time.Now().Unix()
	// Invalidate transcript mtime and usage probe caches so subsequent reads/status
	// pick up the authoritative JSONL and refreshed subscription quota.
	c.transcriptSize = 0
	c.transcriptMod = time.Time{}
	c.usageProbeAt = time.Time{}
	if c.curTurnUsage.totalTokens() > 0 {
		c.completedUsage = addUsageStats(c.completedUsage, c.curTurnUsage)
		if c.usage == nil {
			c.usage = &tokenUsagePayload{}
		}
		if tot := c.completedUsage.totalTokens(); tot > c.usage.Total.TotalTokens || (tot > 0 && !c.usage.Total.hasBreakdown()) {
			c.usage.Total = breakdownTotalFromUsageStats(c.completedUsage)
		}
		if tokenEmit == nil {
			tokenEmit = cloneTokenUsage(c.usage)
		}
	}
	c.curTurnUsage = usageStats{}
	if c.worker != nil {
		c.worker.lastUsed = time.Now()
	}

	var resolvedIDs []string
	for id, p := range r.pending {
		if p.threadID == c.ID {
			resolvedIDs = append(resolvedIDs, id)
			delete(r.pending, id)
		}
	}
	if len(resolvedIDs) > 0 {
		r.syncPendingCountLocked(c.ID)
	}
	goalEv, shouldContinue, goalGen := r.advanceGoalAfterTurnLocked(c, turnID, status, deltaTokens, durMs, lastAssistantText)
	var notifyHook func()
	if r.coordinator != nil {
		_, _, notifyHook = r.coordinator.CompleteDetached(c.ID, turnID, status)
	}
	return turnSettlement{
		threadID:       c.ID,
		turnID:         turnID,
		status:         status,
		durMs:          durMs,
		notice:         notice,
		emit:           emit,
		resolvedIDs:    resolvedIDs,
		subEmits:       subEmits,
		toolEmits:      toolEmits,
		tokenEmit:      tokenEmit,
		goalEv:         goalEv,
		shouldContinue: shouldContinue,
		goalGen:        goalGen,
		notifyHook:     notifyHook,
	}
}

func (r *Router) emitTurnSettlement(c *chat, s turnSettlement) {
	for _, id := range s.resolvedIDs {
		emitEvent(s.emit, "decision/resolved", map[string]any{"decision_id": id})
	}
	for _, se := range s.subEmits {
		emitEvent(s.emit, se.method, se.payload)
	}
	for _, te := range s.toolEmits {
		emitEvent(s.emit, te.method, te.payload)
	}
	if s.tokenEmit != nil {
		emitEvent(s.emit, "thread/tokenUsage/updated", map[string]any{"threadId": s.threadID, "tokenUsage": s.tokenEmit})
	}
	if s.goalEv != nil {
		emitEvent(s.emit, "thread/goal/updated", s.goalEv)
	}
	turnPayload := map[string]any{"id": s.turnID, "status": s.status, "durationMs": s.durMs}
	params := map[string]any{"threadId": s.threadID, "turn": turnPayload}
	if s.notice != nil {
		params["notice"] = s.notice
	}
	emitEvent(s.emit, "turn/completed", params)
	if s.notifyHook != nil {
		s.notifyHook()
	}
	if s.shouldContinue {
		r.scheduleGoalContinuation(c, s.goalGen, false)
	}
}

// isZeroTurnTaskNotificationDrainLocked identifies Claude Code's synthetic
// zero-turn result (`origin.kind == "task-notification"`, `num_turns == 0`,
// empty result, zero API usage) emitted when resuming a session that had an
// unfinished background task right before executing the newly sent user turn.
func isZeroTurnTaskNotificationDrainLocked(c *chat, res resultEnvelope) bool {
	if res.IsError || len(res.Errors) > 0 || c.waitingSubagents || c.interruptedTurn == c.active || len(c.activeMsgs) == 0 {
		return false
	}
	if res.Subtype != "" && res.Subtype != "success" {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(res.OriginKind), "task-notification") {
		return false
	}
	if res.NumTurns != 0 || res.DurationAPIMs != 0 || strings.TrimSpace(res.StopReason) != "" ||
		strings.TrimSpace(res.Result) != "" || res.Usage.totalTokens() != 0 {
		return false
	}
	for _, m := range c.activeMsgs {
		if m.Role != "user" {
			return false
		}
	}
	return true
}

func (r *Router) onResult(c *chat, client *Client, res resultEnvelope) {
	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	if isZeroTurnTaskNotificationDrainLocked(c, res) {
		c.worker.lastUsed = time.Now()
		r.mu.Unlock()
		return
	}
	turnID := c.active
	emit := c.emit

	var ctxWin int64
	for _, mu := range res.ModelUsage {
		if mu.ContextWindow > ctxWin {
			ctxWin = mu.ContextWindow
		}
	}
	var tokenEmit *tokenUsagePayload
	if res.Usage.totalTokens() > 0 || ctxWin > 0 {
		r.updateLiveUsageLocked(c, res.Usage, ctxWin, true)
		tokenEmit = cloneTokenUsage(c.usage)
	}

	status := "completed"
	var notice *diagnostic.TurnNotice
	if c.interruptedTurn == turnID {
		status = "interrupted"
	} else if res.IsError || (res.Subtype != "" && res.Subtype != "success") {
		status = "failed"
		if strings.Contains(strings.ToLower(res.Subtype), "interrupt") {
			status = "interrupted"
		}
		msg := strings.TrimSpace(res.Result)
		if msg == "" && len(res.Errors) > 0 {
			msg = strings.Join(res.Errors, "; ")
		}
		if msg != "" {
			notice = &diagnostic.TurnNotice{
				Category: "turn_failed",
				Message:  cleanText(msg, 400),
			}
		}
	}

	// Background subagents outlive the parent's initial launch result: keep the
	// worker and turn alive in waiting_subagents until task_notification completes
	// them and Claude's autonomous parent wake-up finishes (or wake-up grace expires).
	if status == "completed" && r.hasRunningBackgroundSubagentLocked(c) && !r.closing && !c.Deleted {
		r.cancelWakeupGraceLocked(c)
		c.interruptedTurn = ""
		c.waitingSubagents = true
		c.streamBlocks = make(map[int]*streamBlock)
		c.streamedText = false
		c.streamedThink = false
		now := time.Now()
		c.UpdatedAt = now.Unix()
		c.worker.lastUsed = now
		subEmits := r.finalizeForegroundSubagentsLocked(c, turnID, status)
		toolEmits := r.finalizeActiveToolsLocked(c, turnID, status)
		r.syncActiveSubagentsLocked(c)
		if r.coordinator != nil {
			r.coordinator.SetParentBusy(c.ID, false)
		}
		snap := r.executionSnapshotLocked(c, execution.PhaseWaitingSubagents)
		execParams := execution.ExecutionUpdatedParams(c.ID, snap, now)
		r.mu.Unlock()

		for _, se := range subEmits {
			emitEvent(emit, se.method, se.payload)
		}
		for _, te := range toolEmits {
			emitEvent(emit, te.method, te.payload)
		}
		if tokenEmit != nil {
			emitEvent(emit, "thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": tokenEmit})
		}
		emitEvent(emit, "thread/execution/updated", execParams)
		return
	}

	settlement := r.settleTurnLocked(c, status, res.DurationMs, res.Usage.totalTokens(), res.Result, notice, tokenEmit)
	r.mu.Unlock()
	r.emitTurnSettlement(c, settlement)
}

func (r *Router) onWorkerExit(c *chat, client *Client, exitErr error) {
	r.mu.Lock()
	if c.worker != nil && c.worker.client == client {
		c.worker = nil
	}
	if c.active == "" {
		r.cancelWakeupGraceLocked(c)
		c.waitingSubagents = false
		r.mu.Unlock()
		return
	}
	c.recentSteerAt = time.Time{}
	c.recentTaskNotifAt = time.Time{}
	notice := &diagnostic.TurnNotice{
		Category: "turn_failed",
		Message:  "Claude Code process stopped: " + cleanText(exitErr.Error(), 320),
	}
	settlement := r.settleTurnLocked(c, "failed", 0, 0, "", notice, nil)
	r.mu.Unlock()
	r.emitTurnSettlement(c, settlement)
}

func applyThreadStatusProbesLocked(c *chat, probedTU, probedCtx *tokenUsagePayload) *tokenUsagePayload {
	var emitUsage *tokenUsagePayload
	if probedTU != nil {
		if c.usage == nil {
			setUsageFromHistoryLocked(c, probedTU)
		} else {
			if probedTU.Total.TotalTokens > c.usage.Total.TotalTokens ||
				(probedTU.Total.TotalTokens > 0 && probedTU.Total.TotalTokens == c.usage.Total.TotalTokens && probedTU.Total.hasBreakdown() && !c.usage.Total.hasBreakdown()) {
				c.usage.Total = probedTU.Total
				if c.active == "" && c.usage.Total.hasBreakdown() {
					c.completedUsage = c.usage.Total.toUsageStats()
				}
			}
			if probedTU.ModelContextWindow > 0 && c.usage.ModelContextWindow == 0 {
				c.usage.ModelContextWindow = probedTU.ModelContextWindow
			}
		}
		emitUsage = cloneTokenUsage(c.usage)
	}
	if probedCtx != nil {
		if c.usage == nil {
			c.usage = cloneTokenUsage(probedCtx)
		} else {
			if probedCtx.Last.TotalTokens > 0 {
				c.usage.Last.TotalTokens = probedCtx.Last.TotalTokens
			}
			if probedCtx.ModelContextWindow > 0 && c.usage.ModelContextWindow == 0 {
				c.usage.ModelContextWindow = probedCtx.ModelContextWindow
			}
			if probedCtx.Total.TotalTokens > c.usage.Total.TotalTokens {
				c.usage.Total = tokenUsageBreakdown{TotalTokens: probedCtx.Total.TotalTokens}
			}
		}
		emitUsage = cloneTokenUsage(c.usage)
	}
	return emitUsage
}

func setUsageFromHistoryLocked(c *chat, u *tokenUsagePayload) {
	if c == nil || u == nil {
		return
	}
	if c.usage == nil {
		c.usage = cloneTokenUsage(u)
	} else {
		advancedTotal := u.Total.TotalTokens > c.usage.Total.TotalTokens
		sameTotalWithBreakdown := u.Total.TotalTokens > 0 &&
			u.Total.TotalTokens == c.usage.Total.TotalTokens &&
			u.Total.hasBreakdown() && !c.usage.Total.hasBreakdown()
		if advancedTotal || sameTotalWithBreakdown {
			c.usage.Total = u.Total
		}
		if u.Last.TotalTokens > 0 && (c.usage.Last.TotalTokens == 0 || advancedTotal ||
			(u.Last.TotalTokens == c.usage.Last.TotalTokens && u.Last.hasBreakdown() && !c.usage.Last.hasBreakdown())) {
			c.usage.Last = u.Last
		}
		if u.ModelContextWindow > 0 && c.usage.ModelContextWindow == 0 {
			c.usage.ModelContextWindow = u.ModelContextWindow
		}
	}
	if c.active == "" && c.usage.Total.hasBreakdown() && c.usage.Total.TotalTokens >= c.completedUsage.totalTokens() {
		c.completedUsage = c.usage.Total.toUsageStats()
		c.curTurnUsage = usageStats{}
	}
}

func (r *Router) updateLiveUsageLocked(c *chat, u usageStats, ctxWin int64, isTurnResult bool) {
	if c.usage == nil {
		c.usage = &tokenUsagePayload{}
	}
	if ctxTok := u.contextTokens(); ctxTok > 0 {
		c.usage.Last = breakdownLastFromUsageStats(u)
	}
	if isTurnResult {
		if u.totalTokens() > 0 {
			c.completedUsage = addUsageStats(c.completedUsage, u)
		}
		c.curTurnUsage = usageStats{}
	} else if u.totalTokens() > 0 {
		c.curTurnUsage = maxUsageStats(c.curTurnUsage, u)
	}
	combined := addUsageStats(c.completedUsage, c.curTurnUsage)
	if combined.totalTokens() > c.usage.Total.TotalTokens || (combined.totalTokens() > 0 && !c.usage.Total.hasBreakdown()) {
		c.usage.Total = breakdownTotalFromUsageStats(combined)
	}
	if ctxWin > 0 {
		c.usage.ModelContextWindow = ctxWin
	} else if c.usage.ModelContextWindow == 0 && c.Model != "" {
		c.usage.ModelContextWindow = defaultContextWindow(c.Model)
	}
}
