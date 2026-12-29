package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/goal"
)

func (r *Router) ensureWorker(ctx context.Context, c *chat, desiredModel, desiredEffort string) (*Client, error) {
	r.mu.Lock()
	if r.closing || c.Deleted || c.nativeTerminal {
		r.mu.Unlock()
		return nil, errors.New("Claude Code session is unavailable")
	}
	targetPerm := r.effectiveClaudePermissionModeLocked(c)
	wantBypass := targetPerm == "bypassPermissions"
	if desiredModel == "" {
		desiredModel = c.Model
	}
	if desiredEffort == "" {
		desiredEffort = c.Effort
	}
	var existing *workerState
	if c.worker != nil && c.worker.client != nil && c.worker.client.Alive() {
		existing = c.worker
	} else {
		c.worker = nil
	}
	var staleToClose *Client
	needSpawn := existing == nil
	if existing != nil {
		if (desiredEffort != "" && desiredEffort != existing.effort) || (wantBypass && !existing.allowBypass) {
			staleToClose = existing.client
			c.worker = nil
			needSpawn = true
		}
	}
	binary := r.binary
	ws := c.Workspace
	sid := c.Native
	resume := c.Persisted
	r.mu.Unlock()

	if staleToClose != nil {
		staleToClose.Close()
	}

	if !needSpawn {
		if desiredModel != "" && desiredModel != existing.model {
			if err := existing.client.SetModel(ctx, desiredModel); err != nil {
				return nil, err
			}
			r.mu.Lock()
			if c.worker == existing {
				existing.model = desiredModel
				existing.lastUsed = time.Now()
			}
			r.mu.Unlock()
		}
		if targetPerm != existing.permMode {
			if err := existing.client.SetPermissionMode(ctx, targetPerm); err != nil {
				return nil, err
			}
			r.mu.Lock()
			if c.worker == existing {
				existing.permMode = targetPerm
				existing.lastUsed = time.Now()
			}
			r.mu.Unlock()
		}
		r.mu.Lock()
		if r.closing || c.Deleted || c.nativeTerminal || c.worker != existing || !existing.client.Alive() {
			r.mu.Unlock()
			return nil, errors.New("Claude Code worker became unavailable")
		}
		existing.lastUsed = time.Now()
		r.mu.Unlock()
		return existing.client, nil
	}

	spawnCtx, cancelSpawn := context.WithCancel(ctx)
	stopRouterCancel := context.AfterFunc(r.ctx, cancelSpawn)
	defer func() {
		stopRouterCancel()
		cancelSpawn()
	}()

	client, err := StartClient(spawnCtx, ClientConfig{
		Binary:         binary,
		Workspace:      ws,
		Env:            r.childEnvironment(),
		SessionID:      sid,
		Resume:         resume,
		Model:          desiredModel,
		Effort:         desiredEffort,
		PermissionMode: targetPerm,
		AllowBypass:    wantBypass,
		OnStreamEvent: func(cl *Client, raw json.RawMessage) {
			r.onStreamEvent(c, cl, raw)
		},
		OnAssistant: func(cl *Client, raw json.RawMessage) {
			r.onAssistant(c, cl, raw)
		},
		OnUser: func(cl *Client, raw json.RawMessage) {
			r.onUser(c, cl, raw)
		},
		OnSystem: func(cl *Client, _ string, raw json.RawMessage) {
			r.handleSystemEvent(c, cl, raw)
		},
		OnResult: func(cl *Client, res resultEnvelope) {
			r.onResult(c, cl, res)
		},
		OnControlRequest: func(cl *Client, req CanUseToolRequest) {
			r.onControlRequest(c, cl, req)
		},
		OnExit: func(cl *Client, exitErr error) {
			r.onWorkerExit(c, cl, exitErr)
		},
	})
	if err != nil {
		return nil, err
	}
	info := client.Info()

	r.mu.Lock()
	if r.closing || c.Deleted || c.nativeTerminal || c.worker != nil {
		r.mu.Unlock()
		client.Close()
		return nil, errors.New("Claude Code session became unavailable while starting worker")
	}
	c.worker = &workerState{
		client:      client,
		lastUsed:    time.Now(),
		model:       desiredModel,
		effort:      desiredEffort,
		permMode:    targetPerm,
		allowBypass: wantBypass,
	}
	if len(info.Models) > 0 || len(info.Commands) > 0 {
		r.initCache[ws] = initCacheEntry{at: time.Now(), info: info}
	}
	r.mu.Unlock()
	r.evictIdleWorkers()
	return client, nil
}

func (r *Router) handleTurnStart(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	return r.startTurn(ctx, c, p, emit, false, 0)
}

func (r *Router) startTurn(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage), isGoalAuto bool, expectedGoalGen uint64) (any, bool, error) {
	str := func(k string) string {
		var v string
		if raw, ok := p[k]; ok {
			_ = json.Unmarshal(raw, &v)
		}
		return v
	}
	text := str("text")
	if len(text) > 1024*1024 {
		return nil, true, errors.New("invalid text prompt")
	}
	model := strings.TrimSpace(str("model"))
	if !validModelID(model) {
		return nil, true, errors.New("invalid model")
	}
	effort := strings.TrimSpace(str("effort"))
	if !validEffort(effort) {
		return nil, true, errors.New("invalid reasoning effort")
	}

	blocks, attachments, err := prepareUserContent(text, p["attachments"])
	if err != nil {
		return nil, true, err
	}

	r.syncTranscriptFromDisk(c)

	turnTok, err := newToken()
	if err != nil {
		return nil, true, err
	}
	turnID := "cc-turn-" + turnTok

	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("Claude Code router is shutting down")
	}
	if c.Deleted {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("Claude Code session not found")
	}
	if isGoalAuto && (c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGoalGen) {
		r.mu.Unlock()
		return nil, true, goal.ErrSuperseded
	}
	if c.active != "" || c.starting {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("a Claude Code turn is already running")
	}
	if c.nativeTerminal {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("Claude Code native terminal is attached; close it to send messages here")
	}
	if r.hasPendingLocked(c.ID) {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("resolve pending approvals before sending a new prompt")
	}
	c.starting = true
	coord := r.coordinator
	ws := c.Workspace
	r.mu.Unlock()

	committed := false
	beforeStarted := false
	var beforeEv execution.TurnEvent
	defer func() {
		if !committed {
			r.mu.Lock()
			c.starting = false
			r.mu.Unlock()
			if beforeStarted && coord != nil {
				coord.CancelBeforeStart(beforeEv)
			}
		}
	}()

	if coord != nil {
		beforeEv = execution.TurnEvent{
			ThreadID:  c.ID,
			Runtime:   "claude",
			TurnID:    turnID,
			Workspace: ws,
			Summary:   titleFromPrompt(text),
		}
		if err := coord.CheckAndBeforeStart(ctx, beforeEv); err != nil {
			return nil, true, err
		}
		beforeStarted = true
	}

	client, err := r.ensureWorker(ctx, c, model, effort)
	if err != nil {
		return nil, true, err
	}

	now := time.Now()
	nowMs := now.UnixMilli()
	userItemID := turnID + ":user"
	userMsg := message{
		ID:          userItemID,
		Role:        "user",
		Text:        text,
		Turn:        turnID,
		Status:      "inProgress",
		StartedAtMs: &nowMs,
		Attachments: attachments,
	}

	r.mu.Lock()
	if r.closing || c.Deleted || c.nativeTerminal || c.active != "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("Claude Code session became unavailable before turn start")
	}
	if isGoalAuto && (c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGoalGen) {
		r.mu.Unlock()
		return nil, true, goal.ErrSuperseded
	}
	if emit != nil {
		c.emit = emit
	}
	if model != "" {
		c.Model = model
	}
	if effort != "" {
		c.Effort = effort
	}
	if !c.CustomName && c.Name == "" {
		if title := titleFromPrompt(text); title != "" {
			c.Name = title
		}
	}
	c.starting = false
	committed = true
	r.cancelWakeupGraceLocked(c)
	c.active = turnID
	c.interruptedTurn = ""
	c.waitingSubagents = false
	c.pendingBgWakeup = false
	c.liveBgTasks = nil
	c.turnStartedAt = now
	c.recentSteerAt = time.Time{}
	c.recentTaskNotifAt = time.Time{}
	if isGoalAuto {
		c.Goal.AutoTurns++
	} else if c.Goal != nil && c.Goal.Status == "active" {
		c.Goal.AutoTurns = 0
		c.Goal.Gen++
	}
	c.activeMsgs = []message{userMsg}
	c.streamBlocks = make(map[int]*streamBlock)
	c.toolMsgIdx = make(map[string]int)
	c.streamedTools = make(map[string]bool)
	c.streamedText = false
	c.streamedThink = false
	c.UpdatedAt = now.Unix()
	if strings.Contains(text, "[Modex Browser Target]") && c.PermissionProfile != ":read-only" {
		if c.sessionAllowedMCPServers == nil {
			c.sessionAllowedMCPServers = make(map[string]bool)
		}
		c.sessionAllowedMCPServers["modex-computer"] = true
	}
	activeEmit := c.emit
	if coord != nil {
		coord.StartInWorkspace(c.ID, "claude", turnID, ws, now)
	}
	r.mu.Unlock()

	emitEvent(activeEmit, "turn/started", map[string]any{
		"threadId": c.ID,
		"turn":     map[string]any{"id": turnID, "status": "inProgress", "startedAtMs": nowMs},
	})
	emitEvent(activeEmit, "item/completed", map[string]any{
		"threadId": c.ID,
		"turnId":   turnID,
		"item": map[string]any{
			"id":          userItemID,
			"type":        "userMessage",
			"content":     []map[string]any{{"type": "text", "text": text}},
			"attachments": attachments,
		},
	})

	if err := client.SendUserMessage(blocks); err != nil {
		var notifyHook func()
		cleared := false
		r.mu.Lock()
		if c.active == turnID {
			c.active = ""
			c.activeMsgs = nil
			c.streamBlocks = nil
			c.toolMsgIdx = nil
			c.streamedTools = nil
			cleared = true
			if coord != nil {
				_, _, notifyHook = coord.CompleteDetached(c.ID, turnID, "failed")
			}
		}
		r.mu.Unlock()
		if cleared {
			emitEvent(activeEmit, "turn/completed", map[string]any{
				"threadId": c.ID,
				"turn":     map[string]any{"id": turnID, "status": "failed"},
			})
			if notifyHook != nil {
				notifyHook()
			}
		}
		return nil, true, err
	}

	r.mu.Lock()
	c.Persisted = true
	_ = r.saveLocked()
	r.mu.Unlock()
	return map[string]any{"turn": map[string]any{"id": turnID, "status": "inProgress"}}, true, nil
}

func (r *Router) handleTurnInterrupt(ctx context.Context, c *chat) (any, bool, error) {
	r.mu.Lock()
	if c.active == "" {
		r.mu.Unlock()
		return nil, true, errors.New("turn is no longer active")
	}
	turnID := c.active
	wasWaiting := c.waitingSubagents
	c.interruptedTurn = turnID
	c.recentSteerAt = time.Time{}
	c.recentTaskNotifAt = time.Time{}
	c.pendingBgWakeup = false
	r.cancelWakeupGraceLocked(c)
	var worker *Client
	if c.worker != nil {
		worker = c.worker.client
	}
	var bgStopIDs []string
	for _, sub := range c.subagents {
		if sub.background && sub.status == "running" {
			stopID := sub.taskID
			if stopID == "" {
				stopID = sub.toolUseID
			}
			if stopID != "" {
				bgStopIDs = append(bgStopIDs, stopID)
			}
		}
	}
	sort.Strings(bgStopIDs)
	// Deny any pending decisions for this chat so Claude unblocks immediately on interrupt.
	var pendingToDeny []pendingDecision
	for id, p := range r.pending {
		if p.threadID == c.ID {
			pendingToDeny = append(pendingToDeny, p)
			delete(r.pending, id)
		}
	}
	if len(pendingToDeny) > 0 {
		r.syncPendingCountLocked(c.ID)
	}
	emit := c.emit
	r.mu.Unlock()

	for _, p := range pendingToDeny {
		emitEvent(emit, "decision/resolved", map[string]any{"decision_id": p.id})
		if p.client != nil {
			_ = p.client.ReplyControlDeny(p.requestID, "Turn interrupted by user")
		}
	}
	if worker == nil {
		return nil, true, errors.New("Claude Code worker unavailable")
	}
	stoppedAny := false
	for _, stopID := range bgStopIDs {
		if worker.StopTask(ctx, stopID) == nil {
			stoppedAny = true
		}
	}
	interruptErr := worker.Interrupt(ctx)
	if wasWaiting {
		// When the parent is idle in waiting_subagents, Claude CLI's interrupt RPC
		// may not emit a new result frame; settle the held turn deterministically.
		var (
			settled    bool
			settlement turnSettlement
		)
		r.mu.Lock()
		if c.active == turnID && c.waitingSubagents {
			settlement = r.settleTurnLocked(c, "interrupted", 0, 0, "", nil, nil)
			settled = true
		}
		r.mu.Unlock()
		if settled {
			r.emitTurnSettlement(c, settlement)
			return map[string]any{"interrupted": true}, true, nil
		}
		if interruptErr != nil && !stoppedAny {
			return nil, true, interruptErr
		}
		return map[string]any{"interrupted": true}, true, nil
	}
	if interruptErr != nil {
		return nil, true, interruptErr
	}
	return map[string]any{"interrupted": true}, true, nil
}

func (r *Router) handleDecisionRespond(id string, rawResp json.RawMessage) (any, bool, error) {
	r.mu.Lock()
	p, ok := r.pending[id]
	if !ok {
		r.mu.Unlock()
		return nil, true, errors.New("decision is missing or already resolved")
	}
	c := r.chats[p.threadID]
	if c == nil || c.active != p.turnID || p.client == nil || !p.client.Alive() {
		delete(r.pending, id)
		r.syncPendingCountLocked(p.threadID)
		var emit func(string, json.RawMessage)
		if c != nil {
			emit = c.emit
		}
		r.mu.Unlock()
		emitEvent(emit, "decision/resolved", map[string]any{"decision_id": id})
		return nil, true, errors.New("decision is missing or already resolved")
	}
	allow, updatedInput, updatedPerms, denyMsg, err := parseDecisionResponse(p, rawResp)
	if err != nil {
		r.mu.Unlock()
		return nil, true, err
	}
	delete(r.pending, id)
	var autoApproved []pendingDecision
	if allow && isSessionAllowDecision(rawResp) {
		if srv, _, ok := mcpServerFromTool(p.toolName); ok {
			if srv == "modex-computer" {
				if c.sessionAllowedMCPServers == nil {
					c.sessionAllowedMCPServers = make(map[string]bool)
				}
				c.sessionAllowedMCPServers[srv] = true
			} else {
				if c.sessionAllowedTools == nil {
					c.sessionAllowedTools = make(map[string]bool)
				}
				c.sessionAllowedTools[p.toolName] = true
			}
		} else if p.toolName != "" {
			if c.sessionAllowedTools == nil {
				c.sessionAllowedTools = make(map[string]bool)
			}
			c.sessionAllowedTools[p.toolName] = true
		}
		for oid, other := range r.pending {
			if other.threadID == c.ID && c.isToolSessionAllowedLocked(other.toolName) {
				autoApproved = append(autoApproved, other)
				delete(r.pending, oid)
			}
		}
	}
	r.syncPendingCountLocked(c.ID)
	if c.waitingSubagents && !r.hasRunningBackgroundSubagentLocked(c) && !r.hasPendingLocked(c.ID) {
		r.startWakeupGraceLocked(c, c.active)
	}
	emit := c.emit
	r.mu.Unlock()

	emitEvent(emit, "decision/resolved", map[string]any{"decision_id": id})
	var sendErr error
	if allow {
		sendErr = p.client.ReplyControlAllow(p.requestID, updatedInput, updatedPerms)
	} else {
		sendErr = p.client.ReplyControlDeny(p.requestID, denyMsg)
	}
	for _, other := range autoApproved {
		emitEvent(emit, "decision/resolved", map[string]any{"decision_id": other.id})
		if other.client != nil && other.client.Alive() {
			_ = other.client.ReplyControlAllow(other.requestID, other.origInput, nil)
		}
	}
	if sendErr != nil {
		return nil, true, sendErr
	}
	return map[string]any{"resolved": true, "decision_id": id}, true, nil
}

func (r *Router) onControlRequest(c *chat, client *Client, req CanUseToolRequest) {
	tok, err := newToken()
	if err != nil {
		client.queueControlDeny(req.RequestID, "internal decision token error")
		return
	}
	decID := decisionPrefix + tok

	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client || len(r.pending) >= 128 {
		r.mu.Unlock()
		client.queueControlDeny(req.RequestID, "session is not accepting approvals")
		return
	}
	if c.isToolSessionAllowedLocked(req.ToolName) || isReadOnlyModexComputerTool(req.ToolName) {
		r.mu.Unlock()
		client.queueControlAllow(req.RequestID, req.Input, nil)
		return
	}
	ev, qs := buildDecisionEvent(decID, c.ID, c.active, req, c.Workspace)
	r.pending[decID] = pendingDecision{
		id:          decID,
		threadID:    c.ID,
		turnID:      c.active,
		requestID:   req.RequestID,
		toolName:    req.ToolName,
		client:      client,
		origInput:   req.Input,
		suggestions: req.PermissionSuggestions,
		questions:   qs,
		event:       ev,
	}
	r.syncPendingCountLocked(c.ID)
	emit := c.emit
	r.mu.Unlock()

	emitEvent(emit, "decision/required", ev)
}

func (r *Router) handleTurnSteer(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	str := func(k string) string {
		var v string
		if raw, ok := p[k]; ok {
			_ = json.Unmarshal(raw, &v)
		}
		return v
	}
	text := str("text")
	if len(text) > 1024*1024 {
		return nil, true, errors.New("invalid text prompt")
	}
	model := strings.TrimSpace(str("model"))
	if !validModelID(model) {
		return nil, true, errors.New("invalid model")
	}
	effort := strings.TrimSpace(str("effort"))
	if !validEffort(effort) {
		return nil, true, errors.New("invalid reasoning effort")
	}

	blocks, attachments, err := prepareUserContent(text, p["attachments"])
	if err != nil {
		return nil, true, err
	}

	r.mu.Lock()
	if r.closing || c.Deleted {
		r.mu.Unlock()
		return nil, true, errors.New("Claude Code session is unavailable")
	}
	if c.nativeTerminal {
		r.mu.Unlock()
		return nil, true, errors.New("Claude Code native terminal is attached; close it to send messages here")
	}
	if c.active == "" {
		r.mu.Unlock()
		return nil, true, errors.New("turn is no longer active")
	}
	if c.worker == nil || c.worker.client == nil || !c.worker.client.Alive() {
		r.mu.Unlock()
		return nil, true, errors.New("Claude Code worker unavailable")
	}
	worker := c.worker.client
	curModel := c.worker.model
	turnID := c.active
	r.mu.Unlock()

	if model != "" && model != curModel {
		if err := worker.SetModel(ctx, model); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker.model = model
			c.Model = model
		}
		r.mu.Unlock()
	}

	now := time.Now()
	nowMs := now.UnixMilli()

	r.mu.Lock()
	if r.closing || c.Deleted || c.active == "" || c.worker == nil || c.worker.client != worker {
		r.mu.Unlock()
		return nil, true, errors.New("turn is no longer active")
	}
	if emit != nil {
		c.emit = emit
	}
	// Claude CLI applies --effort at process spawn (no live set_effort RPC),
	// so record any explicit effort override for the next worker spawn without
	// rejecting mid-turn steers that echo the current effort.
	if effort != "" && effort != c.Effort {
		c.Effort = effort
	}
	turnID = c.active
	c.steerSeq++
	itemID := fmt.Sprintf("%s:steer:%d", turnID, c.steerSeq)
	steerMsg := message{
		ID:          itemID,
		Role:        "user",
		Text:        text,
		Turn:        turnID,
		Status:      "completed",
		StartedAtMs: &nowMs,
		Attachments: attachments,
	}
	c.activeMsgs = append(c.activeMsgs, steerMsg)
	prevRecentSteerAt := c.recentSteerAt
	c.recentSteerAt = now
	wasWaiting := c.waitingSubagents
	if wasWaiting {
		r.cancelWakeupGraceLocked(c)
	}
	if c.Goal != nil && c.Goal.Status == "active" {
		c.Goal.AutoTurns = 0
	}
	if strings.Contains(text, "[Modex Browser Target]") && c.PermissionProfile != ":read-only" {
		if c.sessionAllowedMCPServers == nil {
			c.sessionAllowedMCPServers = make(map[string]bool)
		}
		c.sessionAllowedMCPServers["modex-computer"] = true
	}
	c.UpdatedAt = now.Unix()
	activeEmit := c.emit
	r.mu.Unlock()

	if err := worker.SendUserMessage(blocks); err != nil {
		r.mu.Lock()
		if len(c.activeMsgs) > 0 && c.activeMsgs[len(c.activeMsgs)-1].ID == itemID {
			c.activeMsgs = c.activeMsgs[:len(c.activeMsgs)-1]
		}
		if c.recentSteerAt.Equal(now) {
			c.recentSteerAt = prevRecentSteerAt
		}
		if wasWaiting && c.active == turnID && c.waitingSubagents && !r.hasRunningBackgroundSubagentLocked(c) && !r.hasPendingLocked(c.ID) {
			r.startWakeupGraceLocked(c, turnID)
		}
		r.mu.Unlock()
		return nil, true, err
	}

	var wakeEmits []pendingEmit
	r.mu.Lock()
	if c.active == turnID && c.waitingSubagents {
		wakeEmits = r.resumeParentFromWaitingSubagentsLocked(c)
	}
	if c.worker != nil && c.worker.client == worker {
		c.worker.lastUsed = time.Now()
	}
	r.mu.Unlock()
	for _, we := range wakeEmits {
		emitEvent(activeEmit, we.method, we.payload)
	}

	emitEvent(activeEmit, "item/completed", map[string]any{
		"threadId": c.ID,
		"turnId":   turnID,
		"item": map[string]any{
			"id":          itemID,
			"type":        "userMessage",
			"content":     []map[string]any{{"type": "text", "text": text}},
			"attachments": attachments,
		},
	})
	return map[string]any{
		"turnId": turnID,
		"turn":   map[string]any{"id": turnID, "status": "inProgress"},
	}, true, nil
}

// adoptQueuedSteerLocked adopts unsolicited streaming output arriving shortly
// after a turn/steer or fast background-subagent notification completed its
// prior segment inside the same persistent worker.
func (r *Router) adoptQueuedSteerLocked(c *chat, client *Client) *pendingEmit {
	if c.active != "" || r.closing || c.Deleted || c.worker == nil || c.worker.client != client {
		return nil
	}
	recentSteer := !c.recentSteerAt.IsZero() && time.Since(c.recentSteerAt) <= 15*time.Second
	recentNotif := !c.recentTaskNotifAt.IsZero() && time.Since(c.recentTaskNotifAt) <= 15*time.Second
	if !recentSteer && !recentNotif {
		return nil
	}
	tok, err := newToken()
	if err != nil {
		return nil
	}
	now := time.Now()
	nowMs := now.UnixMilli()
	turnID := "cc-steer-" + tok
	c.active = turnID
	c.waitingSubagents = false
	c.turnStartedAt = now
	c.recentSteerAt = time.Time{}
	c.recentTaskNotifAt = time.Time{}
	if c.Goal != nil {
		c.Goal.Gen++
	}
	c.activeMsgs = nil
	c.streamBlocks = make(map[int]*streamBlock)
	c.toolMsgIdx = make(map[string]int)
	c.streamedTools = make(map[string]bool)
	c.streamedText = false
	c.streamedThink = false
	c.UpdatedAt = now.Unix()
	if r.coordinator != nil {
		r.coordinator.StartInWorkspace(c.ID, "claude", turnID, c.Workspace, now)
	}
	return &pendingEmit{
		method: "turn/started",
		payload: map[string]any{
			"threadId": c.ID,
			"turn":     map[string]any{"id": turnID, "status": "inProgress", "startedAtMs": nowMs},
		},
	}
}
