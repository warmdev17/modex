package antigravity

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/warmdev/modex/internal/acp"
)

func (r *Router) question(workspace string, source **acp.Client, q acp.QuestionRequest) bool {
	if source == nil {
		return false
	}
	return r.questionResolved(workspace, *source, q)
}

func (r *Router) questionResolved(workspace string, client *acp.Client, q acp.QuestionRequest) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if client == nil || r.clients[workspace] != client || len(r.pending) >= 128 || !client.QuestionPending(q.ID) {
		return false
	}
	for _, c := range r.chats {
		if c.Workspace != workspace || c.Native != q.SessionID || c.active == "" || c.active != q.TurnID {
			continue
		}
		token, err := uid()
		if err != nil {
			return false
		}
		id := prefix + "decision:" + token
		event := map[string]any{
			"decision_id": id, "method": "item/tool/requestUserInput",
			"thread_id": c.ID, "turn_id": c.active, "item_id": id,
			"context": map[string]any{
				"reason": q.Message, "questions": q.Questions, "availableDecisions": []string{"cancel"},
			},
		}
		r.pending[id] = pending{question: &q, thread: c.ID, client: client, event: event, staged: c.admitting}
		if c.admitting {
			c.stagedDecisions = append(c.stagedDecisions, id)
		} else {
			emitEvent(c.emit, "decision/required", event)
		}
		return true
	}
	return false
}

func (r *Router) questionActiveLocked(p pending) bool {
	c := r.chats[p.thread]
	return c != nil && c.active == p.question.TurnID && c.Native == p.question.SessionID &&
		p.client != nil && p.client == r.clients[c.Workspace] && p.client.QuestionPending(p.question.ID)
}

func (r *Router) publishDecisionsLocked(c *chat) {
	for _, id := range c.stagedDecisions {
		p, ok := r.pending[id]
		if !ok {
			continue
		}
		if !r.decisionActiveLocked(p) {
			delete(r.pending, id)
			continue
		}
		p.staged = false
		r.pending[id] = p
		emitEvent(c.emit, "decision/required", p.event)
	}
	c.stagedDecisions = nil
}

func (r *Router) resolveDecisionLocked(id string, p pending) {
	delete(r.pending, id)
	if c := r.chats[p.thread]; c != nil && !p.staged {
		emitEvent(c.emit, "decision/resolved", map[string]any{"decision_id": id})
	}
}

// respondQuestionLocked releases r.mu on every path before any native write.
func (r *Router) respondQuestionLocked(ctx context.Context, id string, p pending, raw json.RawMessage) error {
	if !r.questionActiveLocked(p) {
		r.resolveDecisionLocked(id, p)
		r.mu.Unlock()
		return errors.New("decision is missing or already resolved")
	}
	if p.staged {
		r.mu.Unlock()
		return errors.New("decision is unavailable")
	}
	answer, err := p.question.ParseAnswer(raw)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	r.resolveDecisionLocked(id, p)
	r.mu.Unlock()
	return p.client.ReplyQuestion(ctx, p.question.ID, answer)
}
