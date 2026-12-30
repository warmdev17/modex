package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/goal"
	"github.com/warmdev/modex/internal/historycompact"
	"github.com/warmdev/modex/internal/hoststate"
)

func (r *Router) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	p := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		if json.Unmarshal(cmd.Params, &p) != nil || p == nil {
			return nil, true, errors.New("params must be an object")
		}
	}
	str := func(key string) string { var s string; _ = json.Unmarshal(p[key], &s); return s }
	if cmd.Method == "agents/list" {
		return map[string]any{"data": []any{map[string]any{"id": "codex", "label": "Codex", "ready": true}, r.Readiness(ctx, r.workspace)}}, true, nil
	}
	if cmd.Method == "client/attached" {
		if string(p["attached"]) == "true" {
			r.mu.Lock()
			for id, v := range r.pending {
				if !r.decisionActiveLocked(v) {
					r.resolveDecisionLocked(id, v)
				} else if !v.staged {
					emitEvent(emit, "decision/required", v.event)
				}
			}
			r.mu.Unlock()
		}
		return nil, false, nil
	}
	if cmd.Method == "decision/respond" {
		id := str("decision_id")
		if !strings.HasPrefix(id, prefix) {
			return nil, false, nil
		}
		r.mu.Lock()
		v, ok := r.pending[id]
		if !ok {
			r.mu.Unlock()
			return nil, true, errors.New("decision is missing or already resolved")
		}
		if v.question != nil {
			return map[string]any{}, true, r.respondQuestionLocked(ctx, id, v, p["result"])
		}
		var answer struct {
			Decision string `json:"decision"`
		}
		decoder := json.NewDecoder(bytes.NewReader(p["result"]))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&answer) != nil || decoder.Decode(new(any)) != io.EOF {
			r.mu.Unlock()
			return nil, true, errors.New("invalid decision response")
		}
		option := ""
		switch answer.Decision {
		case "accept":
			option = v.request.AllowOption
		case "decline":
			option = v.request.DenyOption
		}
		if option == "" {
			r.mu.Unlock()
			return nil, true, errors.New("decision was not offered")
		}
		if !r.decisionActiveLocked(v) {
			r.resolveDecisionLocked(id, v)
			r.mu.Unlock()
			return nil, true, errors.New("decision is missing or already resolved")
		}
		if v.staged {
			r.mu.Unlock()
			return nil, true, errors.New("decision is unavailable")
		}
		r.resolveDecisionLocked(id, v)
		r.mu.Unlock()
		if v.client == nil {
			return nil, true, errors.New("decision delivery could not be confirmed")
		}
		if err := v.client.ReplyPermission(ctx, v.request.ID, option); err != nil {
			return nil, true, err
		}
		return map[string]any{}, true, nil
	}
	if cmd.Method == "threads/start" && str("agent") == "antigravity" {
		for key := range p {
			switch key {
			case "agent", "workspace", "project_id", "standalone", "model", "effort", "mode":
			default:
				return nil, true, errors.New("unsupported Antigravity session option")
			}
		}
		parseStartOpt := func(key string, maxLen int) (string, error) {
			raw, ok := p[key]
			if !ok {
				return "", nil
			}
			var val string
			if string(raw) == "null" || json.Unmarshal(raw, &val) != nil || strings.TrimSpace(val) == "" || len(val) > maxLen || !valid(val) {
				return "", errors.New("invalid Antigravity session option")
			}
			return strings.TrimSpace(val), nil
		}
		reqModel, err := parseStartOpt("model", 256)
		if err != nil {
			return nil, true, err
		}
		reqEffort, err := parseStartOpt("effort", 64)
		if err != nil {
			return nil, true, err
		}
		reqMode, err := parseStartOpt("mode", 64)
		if err != nil {
			return nil, true, err
		}
		workspace := r.workspace
		standalone := false
		if raw, ok := p["standalone"]; ok && (string(raw) == "null" || json.Unmarshal(raw, &standalone) != nil) {
			return nil, true, errors.New("standalone must be boolean")
		}
		if standalone {
			if _, ok := p["workspace"]; ok {
				return nil, true, errors.New("standalone cannot specify workspace")
			}
			if _, ok := p["project_id"]; ok {
				return nil, true, errors.New("standalone cannot specify project_id")
			}
			var err error
			workspace, err = hoststate.StandaloneDir()
			if err != nil {
				return nil, true, errors.New("home directory unavailable")
			}
			if err := os.MkdirAll(workspace, 0700); err != nil {
				return nil, true, errors.New("standalone workspace unavailable")
			}
		} else if _, ok := p["workspace"]; ok {
			workspace = str("workspace")
		}
		workspace, err = canonical(workspace)
		if err != nil {
			return nil, true, err
		}
		project := str("project_id")
		if _, ok := p["project_id"]; ok && !valid(project) {
			return nil, true, errors.New("invalid project_id")
		}
		r.mu.Lock()
		loadErr := r.loadErr
		r.mu.Unlock()
		if loadErr != nil {
			return nil, true, loadErr
		}
		client, err := r.client(workspace)
		if err != nil {
			return nil, true, err
		}
		var orchCfg agyOrchestratorConfig
		if isOrchestratorModel(reqModel) {
			orchCfg = r.refreshOrchestratorConfig()
		}
		if err := r.lockRegistration(ctx); err != nil {
			return nil, true, err
		}
		defer func() { <-r.registration }()
		native, err := client.NewSession(ctx)
		if err != nil {
			r.retire(workspace, client)
			return nil, true, err
		}
		applyStartOpt := func(optionID, desired string, skipIfMissing bool) error {
			if desired == "" {
				return nil
			}
			for _, opt := range client.Options(native) {
				if opt.ID != optionID {
					continue
				}
				target := ""
				if optionID == modelOption && isOrchestratorModel(desired) {
					target = resolveNativeOrchestratorID(opt.Values, orchCfg.Planner, opt.CurrentValue)
				} else {
					for _, v := range opt.Values {
						if v.Value == desired {
							target = desired
							break
						}
					}
				}
				if target == "" {
					return errors.New("unsupported Antigravity session option")
				}
				if opt.CurrentValue == target {
					return nil
				}
				if err := client.SetOption(ctx, native, optionID, target); err != nil {
					if !client.SessionLoaded(native) {
						r.retire(workspace, client)
					}
					return err
				}
				return nil
			}
			if skipIfMissing {
				return nil
			}
			return errors.New("unsupported Antigravity session option")
		}
		if err := applyStartOpt(modelOption, reqModel, false); err != nil {
			return nil, true, err
		}
		if err := applyStartOpt(thinkingOption, reqEffort, true); err != nil {
			return nil, true, err
		}
		if err := applyStartOpt(modeOption, reqMode, false); err != nil {
			return nil, true, err
		}
		rec := record{Native: native, Workspace: workspace, Project: project, Projectless: standalone, UpdatedAt: time.Now().UnixMilli()}
		var usageModel string
		for _, opt := range client.Options(native) {
			switch opt.ID {
			case modelOption:
				if reqModel != "" {
					rec.Model = opt.CurrentValue
				}
				usageModel = opt.CurrentValue
			case thinkingOption:
				if reqEffort != "" || reqModel != "" {
					rec.Thinking = opt.CurrentValue
				}
			case modeOption:
				if reqMode != "" {
					rec.Mode = opt.CurrentValue
				}
			}
		}
		id, err := uid()
		if err != nil {
			return nil, true, err
		}
		rec.ID = prefix + id
		c := &chat{record: rec, usageModel: usageModel, loaded: true, emit: emit}
		r.mu.Lock()
		r.setChatLocked(c)
		err = r.saveLocked()
		if err != nil {
			r.deleteChatLocked(c.ID)
		} else {
			r.recordTranscriptStatLocked(c, false)
		}
		result := session(c)
		r.mu.Unlock()
		if err != nil {
			return nil, true, err
		}
		return result, true, nil
	}
	id := str("thread_id")
	if strings.HasPrefix(id, subagentPrefix) {
		if cmd.Method == "threads/read" {
			return r.handleSubagentRead(id, p, emit)
		}
		if cmd.Method == "threads/turn_activity" {
			return r.handleSubagentTurnActivity(id, p)
		}
		return nil, true, errors.New("Antigravity subagent conversations are read-only")
	}
	if !strings.HasPrefix(id, prefix) {
		return nil, false, nil
	}
	r.mu.Lock()
	c := r.chats[id]
	deleted := c != nil && c.Deleted
	r.mu.Unlock()
	if c == nil || deleted {
		return nil, true, errors.New("Antigravity session not found")
	}
	workspace := r.workspace
	hasSuppliedWorkspace := false
	if _, ok := p["workspace"]; ok {
		workspace = str("workspace")
		hasSuppliedWorkspace = true
	}
	canonicalWS, err := canonical(workspace)
	if err != nil {
		cleanWS := canonicalAllowDeleted(workspace)
		if (cmd.Method == "threads/delete" || cmd.Method == "threads/read" || cmd.Method == "threads/turn_activity") &&
			(!hasSuppliedWorkspace || filepath.Clean(workspace) == filepath.Clean(c.Workspace) || (cleanWS != "" && cleanWS == filepath.Clean(c.Workspace))) {
			canonicalWS = c.Workspace
		} else {
			return nil, true, err
		}
	}
	if canonicalWS != c.Workspace {
		return nil, true, errors.New("thread outside workspace")
	}
	switch cmd.Method {
	case "threads/rename", "threads/archive", "threads/unarchive", "threads/delete", "threads/fork":
		return r.handleLifecycle(ctx, c, cmd.Method, p, emit)
	case "threads/goal/get", "threads/goal/set", "threads/goal/clear":
		return r.handleGoalCommand(ctx, c, cmd.Method, p, emit)
	case "plans/respond":
		return r.handlePlanRespond(ctx, c, p, emit)
	case "threads/commands":
		return r.handleCommands(ctx, c, p)
	case "threads/options", "threads/options/set":
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
		}
		r.mu.Unlock()
		return r.handleOptions(ctx, c, cmd.Method, p)
	case "threads/resume":
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
			r.quotaEmit = emit
		}
		r.mu.Unlock()
		_, err := r.loadWithOptions(ctx, c, false)
		if err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		ws := c.Workspace
		model := r.resolvedModelLocked(c)
		result := session(c)
		r.mu.Unlock()
		r.setActiveQuotaModel(model)
		r.triggerUsageRefreshIfStale(ws, model, emit)
		return result, true, nil
	case "threads/status":
		force := false
		if raw, ok := p["force_reload"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &force) != nil {
				return nil, true, errors.New("force_reload must be boolean")
			}
		}
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
			r.quotaEmit = emit
		}
		ws := c.Workspace
		model := r.resolvedModelLocked(c)
		mode := c.Mode
		tier := ""
		if client := r.clients[ws]; client != nil && c.loaded {
			tier = client.Tier(c.Native)
			for _, opt := range client.Options(c.Native) {
				if opt.ID == modeOption && opt.CurrentValue != "" {
					mode = opt.CurrentValue
				}
			}
		}
		r.mu.Unlock()
		limits := r.readUsageQuota(ctx, ws, model, force)
		if tier != "" {
			if limits == nil {
				limitID := "antigravity"
				limits = &rateLimits{ID: &limitID}
			}
			limits.PlanType = tier
		}
		r.mu.Lock()
		sess := session(c)
		statusModel := model
		if isOrchestratorModel(statusModel) {
			statusModel = canonicalOrchestratorModelID
		}
		if statusModel != "" {
			sess["model"] = statusModel
		}
		if mode != "" {
			sess["collaboration_mode"] = mode
		}
		result := map[string]any{"session": sess, "token_usage": c.usage, "rate_limits": limits}
		r.mu.Unlock()
		return result, true, nil
	case "threads/turn_activity":
		turnID := strings.TrimSpace(str("turn_id"))
		if turnID == "" {
			return nil, true, errors.New("turn_id is required")
		}
		if _, err := r.loadWithOptions(ctx, c, false); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		items := antigravityMessagesToCompactItems(c.messages)
		turns := historycompact.PartitionTurns(items)
		start, end, ok := historycompact.FindTurnActivityIndices(turns, items, turnID)
		work := []message{}
		if ok {
			for _, m := range c.messages[start:end] {
				if historycompact.IsCollapsibleWorkRole(m.Role) {
					work = append(work, cloneMessage(m))
				}
			}
		}
		return map[string]any{"thread_id": c.ID, "turn_id": turnID, "messages": work}, true, nil
	case "threads/read":
		include := false
		if raw, ok := p["include_turns"]; ok && (string(raw) == "null" || json.Unmarshal(raw, &include) != nil) {
			return nil, true, errors.New("include_turns must be boolean")
		}
		if !include {
			r.mu.Lock()
			result := map[string]any{"thread": thread(c)}
			r.mu.Unlock()
			return result, true, nil
		}
		if _, err := r.loadWithOptions(ctx, c, false); err != nil {
			return nil, true, err
		}
		r.reconcileParentSubagents(c)
		limit := 0
		_, hasCursor := p["cursor"]
		if raw, ok := p["limit"]; ok {
			if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 50 {
				return nil, true, errors.New("history limit must be 1..50")
			}
		} else if hasCursor {
			return nil, true, errors.New("history cursor requires limit")
		}
		viewRaw, hasView := p["view"]
		idxRaw, hasIdx := p["include_prompt_index"]
		afterRaw, hasAfter := p["after_cursor"]
		view, includePromptIndex, afterCursor, err := historycompact.ParseReadOptions(viewRaw, idxRaw, afterRaw, hasView, hasIdx, hasAfter, hasCursor, limit > 0)
		if err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		msgs := make([]message, len(c.messages))
		copy(msgs, c.messages)
		for i := range msgs {
			if msgs[i].PlanProposal && !msgs[i].PlanHandled && r.handledPlans != nil {
				if r.handledPlans[c.ID+"\x00"+msgs[i].Turn+"\x00"+msgs[i].ID] || r.handledPlans[c.ID+"\x00\x00"+msgs[i].ID] {
					msgs[i].PlanHandled = true
				}
			}
		}
		phase := execution.PhaseIdle
		if c.active != "" {
			phase = execution.PhaseWorking
			if snap, ok := r.coordinator.Snapshot(c.ID); ok && snap.Phase != execution.PhaseIdle {
				phase = snap.Phase
			}
		}
		compactItems := antigravityMessagesToCompactItems(msgs)
		var revision string
		if limit > 0 {
			// Compute history_revision before stamping volatile per-millisecond elapsed_ms
			// so active turns keep a stable revision across reconnect/observe polls.
			revision = historycompact.FastRevision("agy-history-v3", view, c.active != "", string(phase), compactItems, "")
		}
		var activeElapsedMs *int64
		if c.active != "" && !c.turnStartedAt.IsZero() {
			elapsed := time.Since(c.turnStartedAt).Milliseconds()
			if elapsed < 0 {
				elapsed = 0
			}
			activeElapsedMs = &elapsed
			for i := len(msgs) - 1; i >= 0; i-- {
				if msgs[i].Turn == c.active && msgs[i].Role == "user" {
					e := elapsed
					msgs[i].ElapsedMs = &e
				}
			}
		}
		cursor := str("cursor")
		if view == "compact" {
			turns := historycompact.PartitionTurns(compactItems)
			startTurn, endTurn, nextCursor, nextAfterCursor, sliceErr := historycompact.SliceTurns(turns, len(msgs), limit, cursor, afterCursor)
			if sliceErr != nil {
				return nil, true, sliceErr
			}
			pageMsgs := compactAntigravityTurns(msgs, compactItems, turns[startTurn:endTurn], c.active)
			if cursor == "" && afterCursor == "" && startTurn > 0 {
				pageMsgs = carryOlderAgentActivities(msgs[:turns[startTurn].Start], pageMsgs)
			}
			result := map[string]any{"thread": thread(c), "messages": pageMsgs}
			execution.AnnotateReadResult(result, c.active != "", c.active, activeElapsedMs, phase)
			if limit > 0 {
				result["history_revision"] = revision
				result["next_cursor"] = nil
				result["after_cursor"] = nil
				if nextCursor != "" {
					result["next_cursor"] = nextCursor
					if anchor := historycompact.PromptAnchorBeforeTurn(turns, startTurn); anchor != nil {
						result["prompt_anchor"] = anchor
					}
				}
				if nextAfterCursor != "" {
					result["after_cursor"] = nextAfterCursor
				}
			}
			if includePromptIndex {
				result["prompt_index"] = historycompact.BuildPromptIndex(turns, historycompact.DefaultMaxPromptIndex)
			}
			return result, true, nil
		}
		end := len(msgs)
		if cursor != "" {
			n, e := strconv.Atoi(cursor)
			if e != nil || n < 0 || n > end {
				return nil, true, errors.New("invalid history cursor")
			}
			end = n
		}
		start := 0
		if limit > 0 && end > limit {
			start = end - limit
		}
		pageMsgs := cloneMessages(msgs[start:end])
		if cursor == "" && start > 0 {
			pageMsgs = carryOlderAgentActivities(msgs[:start], pageMsgs)
		}
		result := map[string]any{"thread": thread(c), "messages": pageMsgs}
		execution.AnnotateReadResult(result, c.active != "", c.active, activeElapsedMs, phase)
		if limit > 0 {
			result["history_revision"] = revision
			result["next_cursor"] = nil
			if start > 0 {
				result["next_cursor"] = strconv.Itoa(start)
				if anchor := promptAnchorBefore(msgs, start, limit); anchor != nil {
					result["prompt_anchor"] = anchor
				}
			}
		}
		if includePromptIndex {
			turns := historycompact.PartitionTurns(compactItems)
			result["prompt_index"] = historycompact.BuildPromptIndex(turns, historycompact.DefaultMaxPromptIndex)
		}
		return result, true, nil
	case "turn/start":
		return r.startTurn(ctx, c, p, emit, false, 0)
	case "turn/steer":
		for _, key := range []string{"references", "model", "effort", "reasoning"} {
			if _, ok := p[key]; ok {
				return nil, true, errors.New("unsupported Antigravity steer option")
			}
		}
		text, turn := str("text"), str("turn_id")
		if len(text) > 1024*1024 || turn == "" {
			return nil, true, errors.New("invalid Antigravity steer")
		}
		r.mu.Lock()
		client := r.clients[c.Workspace]
		if client == nil || c.active != turn || c.admitting || c.setting || c.optionsDirty || c.ModeRestoreRequired {
			r.mu.Unlock()
			return nil, true, errors.New("Antigravity turn is unavailable for steering")
		}
		r.mu.Unlock()
		blocks, attachments, err := prepareAttachments(p["attachments"], client.Info())
		if err != nil {
			return nil, true, err
		}
		if strings.TrimSpace(text) != "" {
			blocks = append([]acp.PromptBlock{{Type: "text", Text: text}}, blocks...)
		}
		if len(blocks) == 0 {
			return nil, true, errors.New("invalid Antigravity steer")
		}
		r.mu.Lock()
		if r.clients[c.Workspace] != client || c.active != turn || c.admitting || c.setting || c.optionsDirty || c.ModeRestoreRequired || !r.startTurnWorkerLocked() {
			r.mu.Unlock()
			return nil, true, errors.New("Antigravity turn is unavailable for steering")
		}
		c.admitting = true
		r.mu.Unlock()
		sent := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			defer r.turnWG.Done()
			promptCtx, cancelPrompt := context.WithCancel(r.ctx)
			defer cancelPrompt()
			timer := time.AfterFunc(20*time.Second, cancelPrompt)
			defer timer.Stop()
			e := client.SteerBlocksWithSent(promptCtx, c.Native, turn, blocks, func() {
				timer.Stop()
				now := time.Now()
				startedMs := now.UnixMilli()
				r.mu.Lock()
				c.closeReasoningLocked(turn)
				c.segment++
				c.UpdatedAt = startedMs
				itemID := fmt.Sprintf("user-%s-%d", turn, c.segment)
				c.messages = append(c.messages, message{ID: itemID, Role: "user", Text: text, Turn: turn, Status: "inProgress", StartedAtMs: &startedMs, Attachments: attachments})
				item := map[string]any{"id": itemID, "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": text}}}
				if len(attachments) > 0 {
					item["attachments"] = attachments
				}
				emitEvent(c.emit, "item/completed", map[string]any{"threadId": id, "turnId": turn, "item": item})
				r.flushUpdates(c)
				r.publishDecisionsLocked(c)
				r.mu.Unlock()
				close(sent)
			})
			if e != nil {
				select {
				case <-sent:
				default:
					r.mu.Lock()
					if c.admitting {
						r.flushUpdates(c)
						r.publishDecisionsLocked(c)
					}
					r.mu.Unlock()
					done <- e
				}
			}
		}()
		select {
		case <-sent:
			return map[string]any{"turnId": turn, "turn": map[string]any{"id": turn, "status": "inProgress"}}, true, nil
		case e := <-done:
			return nil, true, e
		case <-ctx.Done():
			return nil, true, errors.New("Antigravity steer delivery is uncertain; refresh before retrying")
		}

	case "turn/interrupt":
		turn := str("turn_id")
		r.mu.Lock()
		active := c.active
		r.mu.Unlock()
		if turn == "" || turn != active {
			return nil, true, errors.New("Antigravity turn is no longer active")
		}
		client, err := r.client(c.Workspace)
		if err != nil {
			return nil, true, err
		}
		err = client.Cancel(ctx, c.Native, turn)
		r.mu.Lock()
		for decisionID, p := range r.pending {
			if p.thread == c.ID && !r.decisionActiveLocked(p) {
				r.resolveDecisionLocked(decisionID, p)
			}
		}
		r.mu.Unlock()
		if err != nil {
			return nil, true, err
		}
		return map[string]any{}, true, nil
	default:
		return nil, true, errors.New("operation is not supported for Antigravity sessions")
	}
}

func (r *Router) startTurn(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage), autoGoal bool, expectedGoalGen uint64) (any, bool, error) {
	str := func(key string) string { var s string; _ = json.Unmarshal(p[key], &s); return s }
	id := c.ID
	for _, key := range []string{"references", "model", "effort"} {
		if _, ok := p[key]; ok {
			return nil, true, errors.New("unsupported Antigravity turn option")
		}
	}
	text := str("text")
	if len(text) > 1024*1024 {
		return nil, true, errors.New("invalid text prompt")
	}
	client, err := r.load(ctx, c)
	if err != nil {
		return nil, true, err
	}
	blocks, attachments, err := prepareAttachments(p["attachments"], client.Info())
	if err != nil {
		return nil, true, err
	}
	if strings.TrimSpace(text) != "" {
		blocks = append([]acp.PromptBlock{{Type: "text", Text: text}}, blocks...)
	}
	if len(blocks) == 0 {
		return nil, true, errors.New("text or attachments are required")
	}
	r.mu.Lock()
	coord := r.coordinator
	if autoGoal {
		if r.closing || c.Deleted || c.Archived || c.active != "" || c.setting || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) ||
			r.hasPendingDecisionsLocked(c.ID) || c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGoalGen {
			r.mu.Unlock()
			return nil, true, goal.ErrSuperseded
		}
	} else if c.active != "" || c.setting || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) {
		r.mu.Unlock()
		return nil, true, errors.New("session busy")
	}
	r.mu.Unlock()
	var beforeEv execution.TurnEvent
	beforeStarted := false
	if coord != nil {
		beforeEv = execution.TurnEvent{
			ThreadID:  id,
			Runtime:   "antigravity",
			Workspace: c.Workspace,
			Summary:   text,
		}
		if err := coord.CheckAndBeforeStart(ctx, beforeEv); err != nil {
			return nil, true, err
		}
		beforeStarted = true
	}
	turn, err := uid()
	if err != nil {
		if beforeStarted && coord != nil {
			coord.CancelBeforeStart(beforeEv)
		}
		return nil, true, err
	}
	r.mu.Lock()
	if autoGoal {
		if r.closing || c.Deleted || c.Archived || c.active != "" || c.setting || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) ||
			r.hasPendingDecisionsLocked(c.ID) || c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGoalGen {
			r.mu.Unlock()
			if beforeStarted && coord != nil {
				coord.CancelBeforeStart(beforeEv)
			}
			return nil, true, goal.ErrSuperseded
		}
		c.Goal.AutoTurns++
	} else {
		if c.active != "" || c.setting || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) {
			r.mu.Unlock()
			if beforeStarted && coord != nil {
				coord.CancelBeforeStart(beforeEv)
			}
			return nil, true, errors.New("session busy")
		}
		if c.Goal != nil && c.Goal.Status == "active" {
			c.Goal.AutoTurns = 0
			c.Goal.Gen++
		}
	}
	if !r.startTurnWorkerLocked() {
		r.mu.Unlock()
		if beforeStarted && coord != nil {
			coord.CancelBeforeStart(beforeEv)
		}
		return nil, true, errors.New("Antigravity runtime is closed")
	}
	forkContext := c.ForkContext
	c.active = turn
	c.turnMode = effectiveChatModeLocked(c, client)
	c.turnStartedAt = time.Time{}
	c.turnStartTokens = 0
	if c.usage != nil {
		c.turnStartTokens = c.usage.Last.TotalTokens
	}
	c.emit = emit
	c.calls = nil
	c.commandCalls = nil
	c.webCalls = nil
	c.exploreCalls = nil
	c.diffCalls = nil
	c.reasoningOpen = ""
	c.admitting = true
	c.segment = 0
	r.mu.Unlock()
	if forkContext != "" {
		blocks = append([]acp.PromptBlock{{Type: "text", Text: forkContext}}, blocks...)
	}
	sent := make(chan struct{})
	done := make(chan error, 1)
	var startedInCoord atomic.Bool
	go func() {
		defer r.turnWG.Done()
		promptCtx, cancelPrompt := context.WithCancel(r.ctx)
		defer cancelPrompt()
		timer := time.AfterFunc(20*time.Second, cancelPrompt)
		defer timer.Stop()
		stop, usage, e := client.PromptBlocksWithSentUsage(promptCtx, c.Native, turn, blocks, func() {
			timer.Stop()
			now := time.Now()
			startedMs := now.UnixMilli()
			r.mu.Lock()
			if c.ForkContext != "" {
				c.ForkContext = ""
				_ = r.saveLocked()
			}
			c.turnStartedAt = now
			c.UpdatedAt = startedMs
			if r.coordinator != nil {
				startedInCoord.Store(true)
				r.coordinator.StartInWorkspace(id, "antigravity", turn, c.Workspace, now)
			}
			c.messages = append(c.messages, message{ID: "user-" + turn, Role: "user", Text: text, Turn: turn, Status: "inProgress", StartedAtMs: &startedMs, Attachments: attachments})
			emitEvent(emit, "turn/started", map[string]any{"threadId": id, "turn": map[string]any{"id": turn, "status": "inProgress"}})
			item := map[string]any{"id": "user-" + turn, "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": text}}}
			if len(attachments) > 0 {
				item["attachments"] = attachments
			}
			emitEvent(emit, "item/completed", map[string]any{"threadId": id, "turnId": turn, "item": item})
			r.flushUpdates(c)
			r.publishDecisionsLocked(c)
			r.mu.Unlock()
			close(sent)
		})
		if e != nil {
			r.mu.Lock()
			if c.admitting {
				r.flushUpdates(c)
			}
			r.mu.Unlock()
			if !errors.Is(e, acp.ErrRequestRejected) && !errors.Is(e, acp.ErrAuthenticationRequired) {
				r.retire(c.Workspace, client)
			}
			r.finish(c, turn, antigravityOutcome("", nil, e))
			if beforeStarted && !startedInCoord.Load() && coord != nil {
				coord.CancelBeforeStart(beforeEv)
			}
			select {
			case <-sent:
			default:
				done <- e
			}
			return
		}
		r.finish(c, turn, antigravityOutcome(stop, usage, nil))
	}()
	select {
	case <-sent:
		return map[string]any{"turn": map[string]any{"id": turn, "status": "inProgress"}}, true, nil
	case e := <-done:
		return nil, true, e
	case <-ctx.Done():
		return nil, true, errors.New("Antigravity turn delivery is uncertain; refresh before retrying")
	}
}

type turnOutcome struct {
	status string
	notice *diagnostic.TurnNotice
	usage  *acp.PromptUsage
}

func antigravityOutcome(stop string, usage *acp.PromptUsage, err error) turnOutcome {
	notice := diagnostic.TurnNotice{
		Category: "turn_failed",
		Message:  "Antigravity could not complete this turn. Review the conversation before trying again.",
	}
	if errors.Is(err, acp.ErrAuthenticationRequired) {
		notice.Category = "unauthorized"
		notice.Message = "Antigravity requires sign-in on the host. Sign in there and try again."
	}
	if err == nil {
		switch stop {
		case "end_turn":
			return turnOutcome{status: "completed", usage: usage}
		case "cancelled":
			return turnOutcome{status: "interrupted", usage: usage}
		case "max_tokens":
			notice.Category = "response_token_limit"
			notice.Message = "Antigravity reached the token limit before finishing. You can ask it to continue."
		case "max_turn_requests":
			notice.Category = "turn_request_limit"
			notice.Message = "Antigravity reached the request limit for this turn. You can continue in a new message."
		case "refusal":
			notice.Category = "agent_refusal"
			notice.Message = "Antigravity declined to continue this turn."
		}
	}
	return turnOutcome{status: "failed", notice: &notice, usage: usage}
}

func (r *Router) finish(c *chat, turn string, outcome turnOutcome) {
	r.mu.Lock()
	if c.active != turn {
		r.mu.Unlock()
		return
	}
	if c.admitting {
		c.finishPending = &outcome
		r.mu.Unlock()
		return
	}
	notify := r.finishLocked(c, turn, outcome)
	r.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (r *Router) finishLocked(c *chat, turn string, outcome turnOutcome) func() {
	c.closeReasoningLocked(turn)
	for _, state := range c.commandCalls {
		if !state.terminal {
			m := &c.messages[state.index]
			m.Status = "unknown"
			if outcome.status == "interrupted" {
				m.Status = "interrupted"
			}
			c.emitCommand(*m, "item/completed")
		}
	}
	c.commandCalls = nil
	for _, state := range c.exploreCalls {
		if !state.terminal {
			m := &c.messages[state.index]
			m.Status = "unknown"
			if outcome.status == "interrupted" {
				m.Status = "interrupted"
			}
			c.emitCommand(*m, "item/completed")
		}
	}
	c.exploreCalls = nil
	for _, state := range c.webCalls {
		if !state.terminal {
			m := &c.messages[state.index]
			m.Status = "unknown"
			if outcome.status == "interrupted" {
				m.Status = "interrupted"
			}
			c.emitWeb(*m, "item/completed")
		}
	}
	c.webCalls = nil
	for _, target := range c.calls {
		if target.Status == "running" || target.Status == "pendingInit" {
			target.Status = "unknown"
			if outcome.status == "interrupted" {
				target.Status = "interrupted"
			}
			c.emitInvocation(turn, "completed", target)
		}
	}
	c.calls = nil
	r.finishDeferredSubagentsLocked(c, turn, outcome.status)
	for id, p := range r.pending {
		if p.thread != c.ID {
			continue
		}
		if p.question != nil {
			if p.question.TurnID == turn {
				r.resolveDecisionLocked(id, p)
			}
		} else if p.request.TurnID == turn {
			r.resolveDecisionLocked(id, p)
		}
	}
	c.stagedDecisions = nil
	var durationMs *int64
	if !c.turnStartedAt.IsZero() {
		d := time.Since(c.turnStartedAt).Milliseconds()
		if d < 0 {
			d = 0
		}
		durationMs = &d
		c.turnStartedAt = time.Time{}
	}
	for i := len(c.messages) - 1; i >= 0; i-- {
		if c.messages[i].Turn == turn && c.messages[i].Role == "user" {
			c.messages[i].Status = outcome.status
			c.messages[i].Notice = outcome.notice
			if durationMs != nil {
				d := *durationMs
				c.messages[i].DurationMs = &d
			}
		}
	}
	var assistantParts []string
	lastAssistantID := ""
	lastAssistantIdx := -1
	for i, m := range c.messages {
		if m.Turn == turn && m.Role == "assistant" && strings.TrimSpace(m.Text) != "" {
			assistantParts = append(assistantParts, m.Text)
			lastAssistantID = m.ID
			lastAssistantIdx = i
		}
	}
	wasPlanTurn := c.turnMode == "plan" || (c.turnMode == "" && c.Mode == "plan")
	c.turnMode = ""
	lastAssistantText := strings.Join(assistantParts, "\n")
	var deltaTokens int64
	if outcome.usage != nil && outcome.usage.TotalTokens > 0 {
		deltaTokens = outcome.usage.TotalTokens
	} else if c.usage != nil && c.usage.Last.TotalTokens > c.turnStartTokens {
		deltaTokens = c.usage.Last.TotalTokens - c.turnStartTokens
	}
	c.turnStartTokens = 0
	var durVal int64
	if durationMs != nil {
		durVal = *durationMs
	}
	turnPayload := map[string]any{"id": turn, "status": outcome.status}
	if durationMs != nil {
		turnPayload["durationMs"] = *durationMs
	}
	params := map[string]any{"threadId": c.ID, "turn": turnPayload}
	if outcome.notice != nil {
		params["notice"] = outcome.notice
	}
	if outcome.status == "completed" {
		notifCtx := map[string]any{
			"workspace":       c.Workspace,
			"reply_supported": true,
		}
		if preview := bridge.SanitizeNotificationPreview(lastAssistantText, 140); preview != "" {
			notifCtx["preview"] = preview
		}
		if wasPlanTurn && lastAssistantIdx >= 0 && lastAssistantID != "" {
			c.messages[lastAssistantIdx].PlanProposal = true
			receiptKey := c.ID + "\x00" + turn + "\x00" + lastAssistantID
			legacyKey := c.ID + "\x00\x00" + lastAssistantID
			if r.handledPlans != nil && (r.handledPlans[receiptKey] || r.handledPlans[legacyKey]) {
				c.messages[lastAssistantIdx].PlanHandled = true
			} else {
				notifCtx["pending_plan"] = map[string]string{
					"turn_id": turn,
					"item_id": lastAssistantID,
				}
			}
		}
		params["notification_context"] = notifCtx
	}
	c.active = ""
	c.UpdatedAt = time.Now().UnixMilli()
	if !r.closing && r.state != "" {
		_ = r.saveLocked()
	}
	goalEv, shouldContinue, goalGen := r.advanceGoalAfterTurnLocked(c, turn, outcome.status, deltaTokens, durVal, lastAssistantText)
	var notifyHook func()
	if r.coordinator != nil {
		_, _, notifyHook = r.coordinator.CompleteDetached(c.ID, turn, outcome.status)
	}
	r.recordTranscriptStatLocked(c, true)
	if goalEv != nil {
		emitEvent(c.emit, "thread/goal/updated", goalEv)
	}
	emitEvent(c.emit, "turn/completed", params)
	if shouldContinue {
		r.scheduleGoalContinuationLocked(c, goalGen, false)
	}
	if !r.closing && r.quotaTTL > 0 && c.emit != nil {
		ws := c.Workspace
		model := r.resolvedModelLocked(c)
		emit := c.emit
		r.quotaWG.Add(1)
		go func() {
			defer r.quotaWG.Done()
			r.emitQuotaUpdate(ws, model, emit)
		}()
	}
	return notifyHook
}
