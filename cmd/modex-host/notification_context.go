package main

import (
	"encoding/json"
	"strings"
	"sync"
	"unicode"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
)

const (
	notifMaxThreads     = 256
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

	mu           sync.Mutex
	turns        map[string]*notifTurnState
	turnOrder    []string
	workspaces   map[string]string
	wsOrder      []string
	handledPlans map[string]struct{}
	planOrder    []string
}

func newNotificationContextEnricher(convs *conversation.Store) *notificationContextEnricher {
	return &notificationContextEnricher{
		convs:        convs,
		turns:        make(map[string]*notifTurnState),
		workspaces:   make(map[string]string),
		handledPlans: make(map[string]struct{}),
	}
}

func sanitizeNotifPreview(raw string, maxRunes int) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxRunes*4))
	for _, r := range raw {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.Join(strings.Fields(b.String()), " ")
	if maxRunes <= 0 || cleaned == "" {
		return cleaned
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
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
		var res struct {
			Thread struct {
				ID  string `json:"id"`
				Cwd string `json:"cwd"`
			} `json:"thread"`
			Session struct {
				Thread struct {
					ID  string `json:"id"`
					Cwd string `json:"cwd"`
				} `json:"thread"`
			} `json:"session"`
		}
		if json.Unmarshal(raw, &res) == nil {
			id := firstNonEmptyStr(res.Thread.ID, res.Session.Thread.ID)
			cwd := firstNonEmptyStr(res.Thread.Cwd, res.Session.Thread.Cwd)
			if id != "" && cwd != "" {
				wireID, _ := e.resolveThreadID(id)
				e.mu.Lock()
				e.rememberWorkspaceLocked(wireID, cwd)
				e.mu.Unlock()
			}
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
	case "turn/started":
		var p struct {
			ThreadID   string `json:"threadId"`
			ThreadIDSC string `json:"thread_id"`
			TurnID     string `json:"turnId"`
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
		turnID := firstNonEmptyStr(p.Turn.ID, p.TurnID)
		wireID, convWS := e.resolveThreadID(tid)
		e.mu.Lock()
		if convWS != "" {
			e.rememberWorkspaceLocked(wireID, convWS)
		}
		st := e.getOrCreateTurnLocked(wireID, turnID)
		st.TurnID = turnID
		st.AssistantBuf.Reset()
		st.Plan = nil
		st.Queued = nil
		e.mu.Unlock()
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
		e.mu.Lock()
		st := e.getOrCreateTurnLocked(wireID, p.TurnID)
		switch item.Type {
		case "plan":
			if strings.TrimSpace(item.Text) != "" && item.ID != "" {
				st.Plan = &notifPendingPlan{
					TurnID:  firstNonEmptyStr(p.TurnID, st.TurnID),
					ItemID:  item.ID,
					Preview: sanitizeNotifPreview(item.Text, notifMaxPreviewRune),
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
			var msgText string
			if item.Text != "" {
				msgText = item.Text
			} else if len(item.Content) > 0 {
				msgText = item.Content[0].Text
			}
			if !strings.Contains(msgText, "<send_user_message_question_reply>") {
				st.Queued = nil
			}
		}
		e.mu.Unlock()
		return params

	case "plan/resolved":
		var p struct {
			ThreadID string `json:"thread_id"`
			PlanKey  string `json:"plan_key"`
		}
		if json.Unmarshal(params, &p) != nil || strings.TrimSpace(p.ThreadID) == "" {
			return params
		}
		wireID, _ := e.resolveThreadID(p.ThreadID)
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
		st := e.removeTurnLocked(wireID)
		if convWS != "" {
			e.rememberWorkspaceLocked(wireID, convWS)
		}
		ws := e.workspaces[wireID]
		var planHandled bool
		if st != nil && st.Plan != nil {
			planHandled = e.isPlanHandledLocked(wireID, st.Plan.TurnID, st.Plan.ItemID)
		}
		e.mu.Unlock()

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
				preview = sanitizeNotifPreview(st.Queued.Questions[0].Title, notifMaxPreviewRune)
			}
			if st.Plan != nil && !planHandled && (p.Turn.ID == "" || st.Plan.TurnID == "" || st.Plan.TurnID == p.Turn.ID) {
				planTurnID := firstNonEmptyStr(st.Plan.TurnID, p.Turn.ID)
				if !e.isPlanHandledLocked(wireID, planTurnID, st.Plan.ItemID) {
					notifCtx["pending_plan"] = map[string]string{
						"turn_id": planTurnID,
						"item_id": st.Plan.ItemID,
					}
					if preview == "" {
						preview = st.Plan.Preview
					}
				}
			}
			if preview == "" && st.AssistantBuf.Len() > 0 {
				preview = sanitizeNotifPreview(st.AssistantBuf.String(), notifMaxPreviewRune)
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
