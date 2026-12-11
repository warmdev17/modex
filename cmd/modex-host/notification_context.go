package main

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
)

const (
	notifMaxThreads     = 256
	notifMaxSubagents   = 512
	notifMaxAssistant   = 512
	notifMaxPreviewRune = 140
	notifMaxQuestions   = 16
	notifMaxOptions     = 16
)

type notifPendingPlan struct {
	TurnID  string `json:"turn_id"`
	ItemID  string `json:"item_id"`
	Preview string `json:"-"`
}

type notifQueuedQuestion struct {
	Title   string   `json:"title"`
	Options []string `json:"options"`
}

type notifQueuedBundle struct {
	TurnID    string                `json:"-"`
	ItemID    string                `json:"item_id"`
	Questions []notifQueuedQuestion `json:"questions"`
}

type notifTurnState struct {
	TurnID       string
	AssistantBuf strings.Builder
	Plan         *notifPendingPlan
	Queued       *notifQueuedBundle
}

// notificationContextEnricher attaches additive notification_context metadata
// to completed turns emitted on local SSH/Relay event streams across runtimes.
// Cloud/FCM push relay (push.go) continues reading only metadata fields and
// excludes notification_context.
type notificationContextEnricher struct {
	convs *conversation.Store

	mu            sync.Mutex
	turns         map[string]*notifTurnState
	turnOrder     []string
	workspaces    map[string]string
	wsOrder       []string
	handledPlans  map[string]struct{}
	planOrder     []string
	subagents     map[string]struct{}
	subagentOrder []string
	orchThreads   map[string]struct{}
	orchOrder     []string
	decisions     map[string]string
	decisionOrder []string
}

func newNotificationContextEnricher(convs *conversation.Store) *notificationContextEnricher {
	return &notificationContextEnricher{
		convs:        convs,
		turns:        make(map[string]*notifTurnState),
		workspaces:   make(map[string]string),
		handledPlans: make(map[string]struct{}),
		subagents:    make(map[string]struct{}),
		orchThreads:  make(map[string]struct{}),
		decisions:    make(map[string]string),
	}
}

func (e *notificationContextEnricher) resolveThreadID(raw string) (string, string) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", ""
	}
	if e.convs != nil {
		if wire, rec, ok := e.convs.ResolveThreadID(id); ok {
			return wire, strings.TrimSpace(rec.Workspace)
		}
	}
	return id, ""
}

func (e *notificationContextEnricher) rememberWorkspaceLocked(threadID, ws string) {
	threadID = strings.TrimSpace(threadID)
	ws = strings.TrimSpace(ws)
	if threadID == "" || ws == "" {
		return
	}
	if _, exists := e.workspaces[threadID]; !exists {
		if len(e.wsOrder) >= notifMaxThreads {
			oldest := e.wsOrder[0]
			e.wsOrder = e.wsOrder[1:]
			delete(e.workspaces, oldest)
		}
		e.wsOrder = append(e.wsOrder, threadID)
	}
	e.workspaces[threadID] = ws
}

func rememberSubagentInCap(subagents map[string]struct{}, order *[]string, id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if _, exists := subagents[id]; exists {
		return
	}
	if len(*order) >= notifMaxSubagents {
		oldest := (*order)[0]
		*order = (*order)[1:]
		delete(subagents, oldest)
	}
	*order = append(*order, id)
	subagents[id] = struct{}{}
}

func (e *notificationContextEnricher) rememberSubagentLocked(id string) {
	rememberSubagentInCap(e.subagents, &e.subagentOrder, id)
}

func (e *notificationContextEnricher) rememberSubagentsLocked(rawIDs, wireIDs []string) {
	for i, id := range rawIDs {
		e.rememberSubagentLocked(id)
		if i < len(wireIDs) {
			e.rememberSubagentLocked(wireIDs[i])
		}
	}
}

func (e *notificationContextEnricher) resolveThreadIDs(rawIDs []string) []string {
	if len(rawIDs) == 0 {
		return nil
	}
	wires := make([]string, len(rawIDs))
	for i, id := range rawIDs {
		wires[i], _ = e.resolveThreadID(id)
	}
	return wires
}

func (e *notificationContextEnricher) rememberSubagents(rawIDs []string) {
	if len(rawIDs) == 0 {
		return
	}
	wires := e.resolveThreadIDs(rawIDs)
	e.mu.Lock()
	e.rememberSubagentsLocked(rawIDs, wires)
	e.mu.Unlock()
}

func (e *notificationContextEnricher) RememberOrchestratorThread(id string) {
	if e == nil {
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	wireID, _ := e.resolveThreadID(id)
	e.mu.Lock()
	rememberSubagentInCap(e.orchThreads, &e.orchOrder, id)
	rememberSubagentInCap(e.orchThreads, &e.orchOrder, wireID)
	e.mu.Unlock()
}

// OrchThreadIDs returns a snapshot of known in-flight orchestrator step thread IDs.
func (e *notificationContextEnricher) OrchThreadIDs() map[string]struct{} {
	out := make(map[string]struct{})
	if e == nil {
		return out
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for id := range e.orchThreads {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			out[trimmed] = struct{}{}
		}
	}
	return out
}

func (e *notificationContextEnricher) isOrchLocked(rawID, wireID string) bool {
	if rawID != "" {
		if _, ok := e.orchThreads[rawID]; ok {
			return true
		}
	}
	if wireID != "" {
		if _, ok := e.orchThreads[wireID]; ok {
			return true
		}
	}
	return false
}

func (e *notificationContextEnricher) isSubagentLocked(rawID, wireID string) bool {
	if rawID != "" {
		if _, ok := e.subagents[rawID]; ok || isSubagentThreadID(rawID) {
			return true
		}
	}
	if wireID != "" {
		if _, ok := e.subagents[wireID]; ok || isSubagentThreadID(wireID) {
			return true
		}
	}
	return false
}

func isSubagentSourceValue(v any) bool {
	switch val := v.(type) {
	case string:
		return strings.EqualFold(strings.TrimSpace(val), "subagent")
	case map[string]any:
		sub, has := val["subagent"]
		return has && sub != nil
	default:
		return false
	}
}

func parseThreadMetaForSubagent(paramsRaw json.RawMessage) (threadID, cwd string, isSubagent bool) {
	var p struct {
		ThreadID       string `json:"threadId"`
		ThreadIDSC     string `json:"thread_id"`
		Cwd            string `json:"cwd"`
		ThreadSource   string `json:"thread_source"`
		ParentThreadID string `json:"parent_thread_id"`
		ParentThreadCC string `json:"parentThreadId"`
		Source         any    `json:"source"`
		Thread         *struct {
			ID             string `json:"id"`
			Cwd            string `json:"cwd"`
			ThreadSource   string `json:"thread_source"`
			ParentThreadID string `json:"parent_thread_id"`
			ParentThreadCC string `json:"parentThreadId"`
			Source         any    `json:"source"`
		} `json:"thread"`
	}
	if json.Unmarshal(paramsRaw, &p) != nil {
		return "", "", false
	}
	threadID = firstNonEmptyStr(p.ThreadID, p.ThreadIDSC)
	cwd = strings.TrimSpace(p.Cwd)
	isSubagent = strings.EqualFold(strings.TrimSpace(p.ThreadSource), "subagent") ||
		strings.TrimSpace(p.ParentThreadID) != "" ||
		strings.TrimSpace(p.ParentThreadCC) != "" ||
		isSubagentSourceValue(p.Source)
	if p.Thread != nil {
		if tid := strings.TrimSpace(p.Thread.ID); tid != "" {
			threadID = tid
		}
		if tws := strings.TrimSpace(p.Thread.Cwd); tws != "" {
			cwd = tws
		}
		if strings.EqualFold(strings.TrimSpace(p.Thread.ThreadSource), "subagent") ||
			strings.TrimSpace(p.Thread.ParentThreadID) != "" ||
			strings.TrimSpace(p.Thread.ParentThreadCC) != "" ||
			isSubagentSourceValue(p.Thread.Source) {
			isSubagent = true
		}
	}
	return threadID, cwd, isSubagent
}

func extractSubagentIDsFromItem(itemRaw json.RawMessage) []string {
	if len(itemRaw) == 0 {
		return nil
	}
	var item struct {
		Type              string   `json:"type"`
		AgentThreadID     string   `json:"agentThreadId"`
		ReceiverThreadIDs []string `json:"receiverThreadIds"`
		Targets           []struct {
			ID string `json:"id"`
		} `json:"targets"`
		ActivityItem *struct {
			Targets []struct {
				ID string `json:"id"`
			} `json:"targets"`
		} `json:"activity_item"`
	}
	if json.Unmarshal(itemRaw, &item) != nil {
		return nil
	}
	if item.Type != "" && item.Type != "agentActivity" && item.Type != "subAgentActivity" && item.Type != "collabAgentToolCall" {
		return nil
	}
	var out []string
	add := func(id string) {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	for _, tgt := range item.Targets {
		add(tgt.ID)
	}
	if item.ActivityItem != nil {
		for _, tgt := range item.ActivityItem.Targets {
			add(tgt.ID)
		}
	}
	add(item.AgentThreadID)
	for _, rid := range item.ReceiverThreadIDs {
		add(rid)
	}
	return out
}

func (e *notificationContextEnricher) rememberDecisionLocked(decisionID, threadID string) {
	if decisionID == "" || threadID == "" {
		return
	}
	if _, exists := e.decisions[decisionID]; !exists {
		if len(e.decisionOrder) >= notifMaxSubagents {
			oldest := e.decisionOrder[0]
			e.decisionOrder = e.decisionOrder[1:]
			delete(e.decisions, oldest)
		}
		e.decisionOrder = append(e.decisionOrder, decisionID)
	}
	e.decisions[decisionID] = threadID
}

func stampBoolFlag(params json.RawMessage, key string) json.RawMessage {
	var top map[string]json.RawMessage
	if json.Unmarshal(params, &top) != nil || top == nil {
		return params
	}
	top[key] = json.RawMessage("true")
	out, err := json.Marshal(top)
	if err != nil {
		return params
	}
	return out
}

func stampIsSubagentFlag(params json.RawMessage) json.RawMessage {
	return stampBoolFlag(params, "is_subagent")
}

func stampOrchStepFlag(params json.RawMessage) json.RawMessage {
	return stampBoolFlag(params, "is_orch_step")
}

func (e *notificationContextEnricher) markPlanHandledLocked(threadID, turnID, itemID string) {
	key := strings.TrimSpace(threadID) + "\x00" + strings.TrimSpace(turnID) + "\x00" + strings.TrimSpace(itemID)
	if key == "\x00\x00" {
		return
	}
	if _, exists := e.handledPlans[key]; !exists {
		if len(e.planOrder) >= notifMaxThreads {
			oldest := e.planOrder[0]
			e.planOrder = e.planOrder[1:]
			delete(e.handledPlans, oldest)
		}
		e.planOrder = append(e.planOrder, key)
	}
	e.handledPlans[key] = struct{}{}
}

func (e *notificationContextEnricher) isPlanHandledLocked(threadID, turnID, itemID string) bool {
	if _, ok := e.handledPlans[threadID+"\x00"+turnID+"\x00"+itemID]; ok {
		return true
	}
	if turnID != "" {
		if _, ok := e.handledPlans[threadID+"\x00\x00"+itemID]; ok {
			return true
		}
	}
	return false
}

func (e *notificationContextEnricher) removeTurnLocked(threadID string) *notifTurnState {
	st := e.turns[threadID]
	delete(e.turns, threadID)
	for i, id := range e.turnOrder {
		if id == threadID {
			e.turnOrder = append(e.turnOrder[:i], e.turnOrder[i+1:]...)
			break
		}
	}
	return st
}

func (e *notificationContextEnricher) getOrCreateTurnLocked(threadID, turnID string) *notifTurnState {
	st, ok := e.turns[threadID]
	if !ok {
		if len(e.turnOrder) >= notifMaxThreads {
			oldest := e.turnOrder[0]
			e.turnOrder = e.turnOrder[1:]
			delete(e.turns, oldest)
		}
		st = &notifTurnState{TurnID: turnID}
		e.turns[threadID] = st
		e.turnOrder = append(e.turnOrder, threadID)
		return st
	}
	if turnID != "" && st.TurnID != "" && st.TurnID != turnID {
		st.TurnID = turnID
		st.AssistantBuf.Reset()
		st.Plan = nil
		st.Queued = nil
	} else if st.TurnID == "" && turnID != "" {
		st.TurnID = turnID
	}
	return st
}

func (e *notificationContextEnricher) ObserveCommand(cmd bridge.Command) {
	if len(cmd.Params) == 0 {
		return
	}
	var p struct {
		ThreadID  string `json:"thread_id"`
		Workspace string `json:"workspace"`
	}
	if json.Unmarshal(cmd.Params, &p) != nil || strings.TrimSpace(p.ThreadID) == "" {
		return
	}
	wireID, convWS := e.resolveThreadID(p.ThreadID)
	ws := strings.TrimSpace(p.Workspace)
	if ws == "" {
		ws = convWS
	}
	if ws == "" {
		return
	}
	e.mu.Lock()
	e.rememberWorkspaceLocked(wireID, ws)
	e.mu.Unlock()
}

func (e *notificationContextEnricher) ObserveResult(cmd bridge.Command, result any, err error) {
	if err != nil || result == nil {
		return
	}
	raw, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		return
	}
	switch cmd.Method {
	case "threads/start", "threads/resume", "threads/fork", "threads/read":
		tid, cwd, isSub := parseThreadMetaForSubagent(raw)
		var wrap struct {
			Session struct {
				Raw json.RawMessage `json:"thread"`
			} `json:"session"`
			Messages []struct {
				ActivityItem json.RawMessage `json:"activity_item"`
			} `json:"messages"`
		}
		var msgSubIDs []string
		if json.Unmarshal(raw, &wrap) == nil {
			if tid == "" && len(wrap.Session.Raw) > 0 {
				var st struct {
					Thread json.RawMessage `json:"thread"`
				}
				st.Thread = wrap.Session.Raw
				b, _ := json.Marshal(st)
				tid, cwd, isSub = parseThreadMetaForSubagent(b)
			}
			for _, m := range wrap.Messages {
				msgSubIDs = append(msgSubIDs, extractSubagentIDsFromItem(m.ActivityItem)...)
			}
		}
		if tid != "" || len(msgSubIDs) > 0 {
			wireID, _ := e.resolveThreadID(tid)
			subWires := e.resolveThreadIDs(msgSubIDs)
			e.mu.Lock()
			e.rememberSubagentsLocked(msgSubIDs, subWires)
			if tid != "" {
				if isSub || e.isSubagentLocked(tid, wireID) {
					e.rememberSubagentLocked(tid)
					e.rememberSubagentLocked(wireID)
				} else if cwd != "" {
					e.rememberWorkspaceLocked(wireID, cwd)
				}
			}
			e.mu.Unlock()
		}
	case "plans/respond":
		var p struct {
			ThreadID string `json:"thread_id"`
			TurnID   string `json:"turn_id"`
			ItemID   string `json:"item_id"`
		}
		if json.Unmarshal(cmd.Params, &p) == nil && strings.TrimSpace(p.ThreadID) != "" && strings.TrimSpace(p.ItemID) != "" {
			wireID, _ := e.resolveThreadID(p.ThreadID)
			e.mu.Lock()
			e.markPlanHandledLocked(wireID, p.TurnID, p.ItemID)
			if st := e.turns[wireID]; st != nil && st.Plan != nil && st.Plan.ItemID == p.ItemID {
				st.Plan = nil
			}
			e.mu.Unlock()
		}
	}
}

func (e *notificationContextEnricher) WrapEmit(emit func(string, json.RawMessage)) func(string, json.RawMessage) {
	if emit == nil {
		return nil
	}
	return func(method string, params json.RawMessage) {
		enriched := e.EnrichEvent(method, params)
		emit(method, enriched)
	}
}

func (e *notificationContextEnricher) EnrichEvent(method string, params json.RawMessage) json.RawMessage {
	if len(params) == 0 {
		return params
	}
	switch method {
	case "thread/started", "thread/updated":
		tid, cwd, isSub := parseThreadMetaForSubagent(params)
		if tid == "" {
			return params
		}
		wireID, convWS := e.resolveThreadID(tid)
		e.mu.Lock()
		orch := e.isOrchLocked(tid, wireID)
		if isSub || e.isSubagentLocked(tid, wireID) {
			e.rememberSubagentLocked(tid)
			e.rememberSubagentLocked(wireID)
		} else if !orch {
			if ws := firstNonEmptyStr(cwd, convWS); ws != "" {
				e.rememberWorkspaceLocked(wireID, ws)
			}
		}
		e.mu.Unlock()
		if method == "thread/started" && orch {
			return stampOrchStepFlag(params)
		}
		return params

	case "decision/required", "decision/resolved", "error":
		var p struct {
			ThreadID     string `json:"threadId"`
			ThreadIDSC   string `json:"thread_id"`
			DecisionID   string `json:"decision_id"`
			DecisionIDSC string `json:"decisionId"`
		}
		if json.Unmarshal(params, &p) != nil {
			return params
		}
		tid := firstNonEmptyStr(p.ThreadID, p.ThreadIDSC)
		decID := firstNonEmptyStr(p.DecisionID, p.DecisionIDSC)
		var wireID string
		if tid != "" {
			wireID, _ = e.resolveThreadID(tid)
		}
		e.mu.Lock()
		if method == "decision/resolved" {
			if tid == "" && decID != "" {
				if mapped, ok := e.decisions[decID]; ok {
					tid = mapped
					wireID = mapped
				}
			}
			if decID != "" {
				delete(e.decisions, decID)
			}
		} else if method == "decision/required" && decID != "" && tid != "" {
			e.rememberDecisionLocked(decID, firstNonEmptyStr(wireID, tid))
		}
		var sub, orch bool
		if tid != "" {
			sub = e.isSubagentLocked(tid, wireID)
			orch = e.isOrchLocked(tid, wireID)
		}
		e.mu.Unlock()
		out := params
		if sub {
			out = stampIsSubagentFlag(out)
		}
		if orch {
			out = stampOrchStepFlag(out)
		}
		return out

	case "item/started":
		var p struct {
			Item json.RawMessage `json:"item"`
		}
		if json.Unmarshal(params, &p) == nil {
			e.rememberSubagents(extractSubagentIDsFromItem(p.Item))
		}
		return params

	case "turn/started":
		var p struct {
			ThreadID   string `json:"threadId"`
			ThreadIDSC string `json:"thread_id"`
			TurnID     string `json:"turnId"`
			TurnIDSC   string `json:"turn_id"`
			Turn       struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &p) != nil {
			return params
		}
		tid := firstNonEmptyStr(p.ThreadID, p.ThreadIDSC)
		if tid == "" {
			return params
		}
		turnID := firstNonEmptyStr(p.Turn.ID, p.TurnID, p.TurnIDSC)
		wireID, convWS := e.resolveThreadID(tid)
		e.mu.Lock()
		orch := e.isOrchLocked(tid, wireID)
		if !orch && !e.isSubagentLocked(tid, wireID) && convWS != "" {
			e.rememberWorkspaceLocked(wireID, convWS)
		}
		st := e.getOrCreateTurnLocked(wireID, turnID)
		st.TurnID = turnID
		st.AssistantBuf.Reset()
		st.Plan = nil
		st.Queued = nil
		e.mu.Unlock()
		if orch {
			return stampOrchStepFlag(params)
		}
		return params

	case "item/agentMessage/delta":
		var p struct {
			ThreadID   string `json:"threadId"`
			ThreadIDSC string `json:"thread_id"`
			TurnID     string `json:"turnId"`
			Delta      string `json:"delta"`
		}
		if json.Unmarshal(params, &p) != nil || p.Delta == "" {
			return params
		}
		tid := firstNonEmptyStr(p.ThreadID, p.ThreadIDSC)
		if tid == "" {
			return params
		}
		wireID, _ := e.resolveThreadID(tid)
		e.mu.Lock()
		st := e.getOrCreateTurnLocked(wireID, p.TurnID)
		if st.AssistantBuf.Len() < notifMaxAssistant {
			rem := notifMaxAssistant - st.AssistantBuf.Len()
			chunk := p.Delta
			if len(chunk) > rem {
				chunk = strings.ToValidUTF8(chunk[:rem], "")
			}
			st.AssistantBuf.WriteString(chunk)
		}
		e.mu.Unlock()
		return params

	case "item/completed":
		var p struct {
			ThreadID   string          `json:"threadId"`
			ThreadIDSC string          `json:"thread_id"`
			TurnID     string          `json:"turnId"`
			Item       json.RawMessage `json:"item"`
		}
		if json.Unmarshal(params, &p) != nil || len(p.Item) == 0 {
			return params
		}
		tid := firstNonEmptyStr(p.ThreadID, p.ThreadIDSC)
		if tid == "" {
			return params
		}
		var item struct {
			ID        string `json:"id"`
			Type      string `json:"type"`
			Text      string `json:"text"`
			Questions []struct {
				Title   string   `json:"title"`
				Options []string `json:"options"`
			} `json:"questions"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(p.Item, &item) != nil {
			return params
		}
		wireID, _ := e.resolveThreadID(tid)
		subIDs := extractSubagentIDsFromItem(p.Item)
		subWires := e.resolveThreadIDs(subIDs)
		e.mu.Lock()
		e.rememberSubagentsLocked(subIDs, subWires)
		st := e.getOrCreateTurnLocked(wireID, p.TurnID)
		switch item.Type {
		case "plan":
			if strings.TrimSpace(item.Text) != "" && item.ID != "" {
				st.Plan = &notifPendingPlan{
					TurnID:  firstNonEmptyStr(p.TurnID, st.TurnID),
					ItemID:  item.ID,
					Preview: bridge.SanitizeNotificationPreview(item.Text, notifMaxPreviewRune),
				}
			}
		case "agentMessage":
			if strings.TrimSpace(item.Text) != "" {
				bounded := item.Text
				if len(bounded) > notifMaxAssistant {
					bounded = strings.ToValidUTF8(bounded[:notifMaxAssistant], "")
				}
				st.AssistantBuf.Reset()
				st.AssistantBuf.WriteString(bounded)
			}
			if len(item.Questions) > 0 && item.ID != "" {
				qs := make([]notifQueuedQuestion, 0, min(len(item.Questions), notifMaxQuestions))
				for i, q := range item.Questions {
					if i >= notifMaxQuestions {
						break
					}
					title := strings.TrimSpace(q.Title)
					if title == "" || len(q.Title) > 4096 {
						continue
					}
					opts := make([]string, 0, min(len(q.Options), notifMaxOptions))
					seen := make(map[string]struct{}, len(q.Options))
					for _, opt := range q.Options {
						if len(opts) >= notifMaxOptions {
							break
						}
						if strings.TrimSpace(opt) == "" || len(opt) > 1024 {
							continue
						}
						if _, dup := seen[opt]; dup {
							continue
						}
						seen[opt] = struct{}{}
						opts = append(opts, opt)
					}
					qs = append(qs, notifQueuedQuestion{Title: q.Title, Options: opts})
				}
				if len(qs) > 0 {
					st.Queued = &notifQueuedBundle{
						TurnID:    firstNonEmptyStr(p.TurnID, st.TurnID),
						ItemID:    item.ID,
						Questions: qs,
					}
				}
			}
		case "userMessage":
			hasQueuedReply := strings.Contains(item.Text, "<send_user_message_question_reply>")
			if !hasQueuedReply {
				for _, part := range item.Content {
					if strings.Contains(part.Text, "<send_user_message_question_reply>") {
						hasQueuedReply = true
						break
					}
				}
			}
			if !hasQueuedReply {
				st.Queued = nil
			}
		}
		e.mu.Unlock()
		return params

	case "plan/resolved":
		var p struct {
			SourceThreadID string `json:"source_thread_id"`
			ThreadID       string `json:"thread_id"`
			PlanKey        string `json:"plan_key"`
		}
		if json.Unmarshal(params, &p) != nil {
			return params
		}
		targetThread := firstNonEmptyStr(p.SourceThreadID, p.ThreadID)
		if targetThread == "" {
			return params
		}
		wireID, _ := e.resolveThreadID(targetThread)
		turnID, itemID, _ := strings.Cut(p.PlanKey, ":")
		e.mu.Lock()
		if itemID != "" {
			e.markPlanHandledLocked(wireID, turnID, itemID)
		}
		if st := e.turns[wireID]; st != nil && st.Plan != nil && (itemID == "" || st.Plan.ItemID == itemID) {
			st.Plan = nil
		}
		e.mu.Unlock()
		return params

	case "turn/completed":
		var p struct {
			ThreadID   string          `json:"threadId"`
			ThreadIDSC string          `json:"thread_id"`
			Turn       struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"turn"`
			NotificationContext json.RawMessage `json:"notification_context"`
		}
		if json.Unmarshal(params, &p) != nil {
			return params
		}
		tid := firstNonEmptyStr(p.ThreadID, p.ThreadIDSC)
		if tid == "" {
			return params
		}
		wireID, convWS := e.resolveThreadID(tid)

		e.mu.Lock()
		orch := e.isOrchLocked(tid, wireID)
		isSub := e.isSubagentLocked(tid, wireID) || orch
		st := e.removeTurnLocked(wireID)
		if convWS != "" && !isSub {
			e.rememberWorkspaceLocked(wireID, convWS)
		}
		ws := e.workspaces[wireID]
		var planTurnID string
		var planHandled bool
		if st != nil && st.Plan != nil {
			planTurnID = firstNonEmptyStr(st.Plan.TurnID, p.Turn.ID)
			planHandled = e.isPlanHandledLocked(wireID, st.Plan.TurnID, st.Plan.ItemID) ||
				e.isPlanHandledLocked(wireID, planTurnID, st.Plan.ItemID)
		}
		e.mu.Unlock()

		if isSub {
			out := stampIsSubagentFlag(params)
			if orch {
				out = stampOrchStepFlag(out)
			}
			return out
		}

		if p.Turn.Status != "" && p.Turn.Status != "completed" {
			return params
		}
		var top map[string]json.RawMessage
		if json.Unmarshal(params, &top) != nil || top == nil {
			return params
		}
		if len(p.NotificationContext) > 0 && string(p.NotificationContext) != "null" {
			var existing map[string]any
			if json.Unmarshal(p.NotificationContext, &existing) != nil || existing == nil {
				return params
			}
			if curWS, _ := existing["workspace"].(string); strings.TrimSpace(curWS) == "" && ws != "" {
				existing["workspace"] = ws
			}
			if _, ok := existing["reply_supported"]; !ok {
				existing["reply_supported"] = true
			}
			encodedCtx, err := json.Marshal(existing)
			if err != nil {
				return params
			}
			top["notification_context"] = encodedCtx
			out, err := json.Marshal(top)
			if err != nil {
				return params
			}
			return out
		}

		notifCtx := map[string]any{"reply_supported": true}
		if ws != "" {
			notifCtx["workspace"] = ws
		}
		var preview string
		if st != nil {
			if st.Queued != nil && (p.Turn.ID == "" || st.Queued.TurnID == "" || st.Queued.TurnID == p.Turn.ID) && len(st.Queued.Questions) > 0 {
				notifCtx["queued_questions"] = st.Queued
				preview = bridge.SanitizeNotificationPreview(st.Queued.Questions[0].Title, notifMaxPreviewRune)
			}
			if st.Plan != nil && !planHandled && (p.Turn.ID == "" || st.Plan.TurnID == "" || st.Plan.TurnID == p.Turn.ID) {
				notifCtx["pending_plan"] = map[string]string{
					"turn_id": planTurnID,
					"item_id": st.Plan.ItemID,
				}
				if preview == "" {
					preview = st.Plan.Preview
				}
			}
			if preview == "" && st.AssistantBuf.Len() > 0 {
				preview = bridge.SanitizeNotificationPreview(st.AssistantBuf.String(), notifMaxPreviewRune)
			}
		}
		if preview != "" {
			notifCtx["preview"] = preview
		}
		encodedCtx, err := json.Marshal(notifCtx)
		if err != nil {
			return params
		}
		top["notification_context"] = encodedCtx
		out, err := json.Marshal(top)
		if err != nil {
			return params
		}
		return out
	}
	return params
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
