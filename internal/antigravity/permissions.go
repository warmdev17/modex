package antigravity

import (
	"github.com/warmdev/modex/internal/acp"
)

func (r *Router) permission(workspace string, source **acp.Client, p acp.PermissionRequest) bool {
	if source == nil {
		return false
	}
	return r.permissionResolved(workspace, *source, p)
}

func (r *Router) permissionResolved(workspace string, client *acp.Client, p acp.PermissionRequest) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if client == nil || r.clients[workspace] != client || len(r.pending) >= 128 || !client.PermissionPending(p.ID) {
		return false
	}
	for _, c := range r.chats {
		if c.Workspace != workspace || c.Native != p.SessionID || c.active == "" || c.active != p.TurnID {
			continue
		}
		token, err := uid()
		if err != nil {
			return false
		}
		id := prefix + "decision:" + token
		choices := []string{}
		if p.AllowOption != "" {
			choices = append(choices, "accept")
		}
		if p.DenyOption != "" {
			choices = append(choices, "decline")
		}
		if len(choices) == 0 {
			return false
		}
		method := "item/commandExecution/requestApproval"
		context := map[string]any{"reason": p.Title, "availableDecisions": choices}
		if p.Command != "" {
			context["command"] = p.Command
			context["cwd"] = p.CWD
		}
		if p.Kind != "" {
			context["kind"] = p.Kind
		}
		if changes := buildFileChanges(p.Diffs, p.DiffsTruncated, 48<<10); len(changes) > 0 {
			method = "item/fileChange/requestApproval"
			context["changes"] = changes
		}
		if summary := formatAutoReviewSummary(p.AutoReviewTrigger, p.AutoReviewDetails); summary != "" {
			context["autoReview"] = summary
		}
		event := map[string]any{"decision_id": id, "method": method, "thread_id": c.ID, "turn_id": c.active, "item_id": id, "context": context}
		r.pending[id] = pending{request: p, thread: c.ID, client: client, event: event, staged: c.admitting}
		if c.admitting {
			c.stagedDecisions = append(c.stagedDecisions, id)
		} else {
			emitEvent(c.emit, "decision/required", event)
		}
		return true
	}
	return false
}

func formatAutoReviewSummary(trigger, details string) string {
	switch {
	case trigger != "" && details != "":
		return trigger + " — " + details
	case details != "":
		return details
	default:
		return trigger
	}
}

func (r *Router) decisionActiveLocked(p pending) bool {
	if p.question != nil {
		return r.questionActiveLocked(p)
	}
	c := r.chats[p.thread]
	return c != nil && c.active != "" && c.active == p.request.TurnID && c.Native == p.request.SessionID && p.client != nil && r.clients[c.Workspace] == p.client && p.client.PermissionPending(p.request.ID)
}
