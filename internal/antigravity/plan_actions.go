package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/execution"
)

func (r *Router) handlePlanRespond(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	str := func(key string) string { var s string; _ = json.Unmarshal(p[key], &s); return s }
	turnID := str("turn_id")
	itemID := str("item_id")
	action := str("action")
	if itemID == "" || (action != "implement" && action != "fresh" && action != "stay") {
		return nil, true, errors.New("invalid plan action")
	}
	client, err := r.load(ctx, c)
	if err != nil {
		return nil, true, err
	}
	receiptKey := c.ID + "\x00" + turnID + "\x00" + itemID
	eventPlanKey := turnID + ":" + itemID

	r.mu.Lock()
	if emit != nil {
		c.emit = emit
	}
	if r.handledPlans != nil && r.handledPlans[receiptKey] {
		r.mu.Unlock()
		return nil, true, errors.New("plan already handled; refresh before continuing")
	}
	if c.active != "" || c.setting || c.nativeTerminal || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) {
		r.mu.Unlock()
		return nil, true, errors.New("session busy")
	}
	planText := ""
	matchedIdx := -1
	for i := len(c.messages) - 1; i >= 0; i-- {
		m := c.messages[i]
		if m.ID == itemID && m.Role == "assistant" && (turnID == "" || m.Turn == turnID) {
			planText = strings.TrimSpace(m.Text)
			matchedIdx = i
			break
		}
	}
	if planText == "" {
		r.mu.Unlock()
		return nil, true, errors.New("completed plan is unavailable; refresh")
	}
	if r.handledPlans == nil {
		r.handledPlans = map[string]bool{}
	}
	r.handledPlans[receiptKey] = true
	if matchedIdx >= 0 {
		c.messages[matchedIdx].PlanProposal = true
		c.messages[matchedIdx].PlanHandled = true
	}
	workspace := c.Workspace
	project := c.Project
	projectless := c.Projectless
	sess := session(c)
	r.mu.Unlock()

	emitEvent(emit, "plan/resolved", map[string]any{"plan_key": eventPlanKey, "thread_id": c.ID, "action": action})

	if action == "stay" {
		return map[string]any{
			"action":           "stay",
			"source_thread_id": c.ID,
			"thread_id":        c.ID,
			"session":          sess,
		}, true, nil
	}

	if action == "implement" {
		targetMode := ""
		for _, opt := range client.Options(c.Native) {
			if opt.ID != modeOption {
				continue
			}
			for _, v := range opt.Values {
				if v.Value == "default" {
					targetMode = "default"
					break
				}
				if targetMode == "" && v.Value != "plan" {
					targetMode = v.Value
				}
			}
		}
		if targetMode != "" {
			if err := client.SetOption(ctx, c.Native, modeOption, targetMode); err != nil {
				return nil, true, errors.New("Antigravity could not leave Plan mode; refresh before continuing")
			}
			r.mu.Lock()
			c.Mode = targetMode
			c.ModeRestoreRequired = false
			c.optionsDirty = true
			_ = r.saveLocked()
			emitEvent(c.emit, "thread/options/updated", r.sessionOptionSnapshotLocked(c, client.Options(c.Native)))
			r.mu.Unlock()
		}
		if err := r.dispatchPlanTurn(ctx, client, c, "Implement the plan.", emit); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		updatedSession := session(c)
		r.mu.Unlock()
		return map[string]any{
			"action":           "implement",
			"source_thread_id": c.ID,
			"thread_id":        c.ID,
			"session":          updatedSession,
		}, true, nil
	}

	// action == "fresh": create a new Antigravity session in the same workspace and send the plan.
	if err := r.lockRegistration(ctx); err != nil {
		return nil, true, err
	}
	native, err := client.NewSession(ctx)
	<-r.registration
	if err != nil {
		r.retire(workspace, client)
		return nil, true, err
	}
	r.mu.Lock()
	model, thinking := c.Model, c.Thinking
	r.mu.Unlock()
	freshRec := record{
		Native:      native,
		Workspace:   workspace,
		Project:     project,
		Projectless: projectless,
		Model:       model,
		Thinking:    thinking,
	}
	if restoreOptions(ctx, client, freshRec) != nil {
		freshRec.Model = ""
		freshRec.Thinking = ""
	} else {
		for _, opt := range client.Options(native) {
			switch opt.ID {
			case modelOption:
				freshRec.Model = opt.CurrentValue
			case thinkingOption:
				freshRec.Thinking = opt.CurrentValue
			}
		}
	}
	newID, err := uid()
	if err != nil {
		return nil, true, err
	}
	freshRec.ID = prefix + newID
	freshChat := &chat{
		record:     freshRec,
		usageModel: freshRec.Model,
		loaded:     true,
		emit:       emit,
	}
	r.mu.Lock()
	r.chats[freshChat.ID] = freshChat
	saveErr := r.saveLocked()
	if saveErr != nil {
		delete(r.chats, freshChat.ID)
	} else {
		r.recordTranscriptStatLocked(freshChat, false)
	}
	freshSession := session(freshChat)
	r.mu.Unlock()
	if saveErr != nil {
		return nil, true, saveErr
	}
	promptText := "Implement the following plan:\n\n" + planText
	if err := r.dispatchPlanTurn(ctx, client, freshChat, promptText, emit); err != nil {
		return nil, true, err
	}
	return map[string]any{
		"action":           "fresh",
		"source_thread_id": c.ID,
		"thread_id":        freshChat.ID,
		"session":          freshSession,
	}, true, nil
}

func (r *Router) dispatchPlanTurn(ctx context.Context, client *acp.Client, c *chat, text string, emit func(string, json.RawMessage)) error {
	r.mu.Lock()
	if c.active != "" || c.setting || c.nativeTerminal || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) {
		r.mu.Unlock()
		return errors.New("session busy")
	}
	coord := r.coordinator
	ws := c.Workspace
	chatID := c.ID
	r.mu.Unlock()
	var beforeEv execution.TurnEvent
	beforeStarted := false
	if coord != nil {
		beforeEv = execution.TurnEvent{
			ThreadID:  chatID,
			Runtime:   "antigravity",
			Workspace: ws,
			Summary:   text,
		}
		if err := coord.CheckAndBeforeStart(ctx, beforeEv); err != nil {
			return err
		}
		beforeStarted = true
	}
	turn, err := uid()
	if err != nil {
		if beforeStarted && coord != nil {
			coord.CancelBeforeStart(beforeEv)
		}
		return err
	}
	r.mu.Lock()
	if c.active != "" || c.setting || c.nativeTerminal || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) {
		r.mu.Unlock()
		if beforeStarted && coord != nil {
			coord.CancelBeforeStart(beforeEv)
		}
		return errors.New("session busy")
	}
	c.active = turn
	c.turnMode = effectiveChatModeLocked(c, client)
	c.turnStartedAt = time.Time{}
	c.turnStartTokens = 0
	if c.usage != nil {
		c.turnStartTokens = c.usage.Last.TotalTokens
	}
	if c.Goal != nil && c.Goal.Status == "active" {
		c.Goal.AutoTurns = 0
		c.Goal.Gen++
	}
	if emit != nil {
		c.emit = emit
	}
	c.calls = nil
	c.commandCalls = nil
	c.webCalls = nil
	c.exploreCalls = nil
	c.diffCalls = nil
	c.reasoningOpen = ""
	c.admitting = true
	c.segment = 0
	r.mu.Unlock()

	blocks := []acp.PromptBlock{{Type: "text", Text: text}}
	sent := make(chan struct{})
	done := make(chan error, 1)
	var startedInCoord atomic.Bool
	go func() {
		promptCtx, cancelPrompt := context.WithCancel(r.ctx)
		defer cancelPrompt()
		timer := time.AfterFunc(20*time.Second, cancelPrompt)
		defer timer.Stop()
		stop, usage, e := client.PromptBlocksWithSentUsage(promptCtx, c.Native, turn, blocks, func() {
			timer.Stop()
			now := time.Now()
			startedMs := now.UnixMilli()
			r.mu.Lock()
			c.turnStartedAt = now
			if r.coordinator != nil {
				startedInCoord.Store(true)
				r.coordinator.StartInWorkspace(c.ID, "antigravity", turn, c.Workspace, now)
			}
			c.messages = append(c.messages, message{ID: "user-" + turn, Role: "user", Text: text, Turn: turn, Status: "inProgress", StartedAtMs: &startedMs})
			emitEvent(c.emit, "turn/started", map[string]any{"threadId": c.ID, "turn": map[string]any{"id": turn, "status": "inProgress"}})
			item := map[string]any{"id": "user-" + turn, "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": text}}}
			emitEvent(c.emit, "item/completed", map[string]any{"threadId": c.ID, "turnId": turn, "item": item})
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
		return nil
	case e := <-done:
		return e
	case <-ctx.Done():
		return errors.New("Antigravity turn delivery is uncertain; refresh before retrying")
	}
}
