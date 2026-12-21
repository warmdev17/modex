package antigravity

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/acp"
)

type invocationTarget struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Status   string `json:"status"`
	Openable bool   `json:"openable,omitempty"`
}

type webAction struct {
	Type  string `json:"type"`
	Query string `json:"query,omitempty"`
	URL   string `json:"url,omitempty"`
}

type commandAction struct {
	Type  string `json:"type"`
	Name  string `json:"name,omitempty"`
	Path  string `json:"path,omitempty"`
	Query string `json:"query,omitempty"`
}

type invocationItem struct {
	ID             string             `json:"id"`
	Type           string             `json:"type"`
	Action         any                `json:"action,omitempty"`
	Targets        []invocationTarget `json:"targets,omitempty"`
	Live           bool               `json:"live,omitempty"`
	Status         string             `json:"status,omitempty"`
	Changes        []fileChange       `json:"changes,omitempty"`
	Query          string             `json:"query,omitempty"`
	CommandActions []commandAction    `json:"commandActions,omitempty"`
}

// ACP reports the invocation tool's outcome, which may precede the child's outcome.
func (c *chat) updateInvocation(update acp.Update) {
	if !c.loading && (c.active == "" || c.active != update.TurnID) {
		return
	}
	if c.loading {
		if index, found := c.replayCalls[update.ToolCallID]; found {
			if status := invocationStatus(update.Status); invocationEnded(status) {
				item := c.messages[index].Activity
				if !invocationEnded(item.Targets[0].Status) {
					item.Targets[0].Status = status
					item.ID = item.Targets[0].ID + ":" + status
					c.messages[index].ID = item.ID
				}
			}
			return
		}
		if update.Kind != "tool_call" || !update.Subagent {
			return
		}
		if c.replayCalls == nil {
			c.replayCalls = make(map[string]int)
		}
		c.replayCalls[update.ToolCallID] = len(c.messages)
		target := newInvocationTarget(update.Role, "", update.ToolCallID, len(c.messages))
		target.Status = invocationStatus(update.Status)
		if target.Status == "pendingInit" || target.Status == "running" {
			target.Status = "unknown"
		}
		c.emitInvocation("", "completed", target)
		return
	}
	target, found := c.calls[update.ToolCallID]
	if !found {
		if update.Kind != "tool_call" || !update.Subagent || len(c.calls) >= 128 {
			return
		}
		if c.calls == nil {
			c.calls = make(map[string]invocationTarget)
		}
		target = newInvocationTarget(update.Role, update.TurnID, update.ToolCallID, len(c.messages))
	}
	status := invocationStatus(update.Status)
	if status == target.Status || (found && invocationEnded(target.Status)) || (found && status == "unknown") {
		return
	}
	target.Status = status
	c.calls[update.ToolCallID] = target
	action := "started"
	if invocationEnded(status) {
		action = "completed"
	}
	c.emitInvocation(update.TurnID, action, target)
}

func newInvocationTarget(role, turn, tool string, position int) invocationTarget {
	if role == "" {
		role = "Antigravity subagent"
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", turn, tool, position)))
	return invocationTarget{ID: fmt.Sprintf("agy-call:%x", sum[:12]), Label: role}
}

func invocationStatus(status string) string {
	switch status {
	case "pending":
		return "pendingInit"
	case "in_progress":
		return "running"
	case "completed":
		return "invocationCompleted"
	case "failed":
		return "errored"
	case "cancelled":
		return "interrupted"
	default:
		return "unknown"
	}
}

func invocationEnded(status string) bool {
	return status == "invocationCompleted" || status == "errored" || status == "interrupted"
}

func (c *chat) emitInvocation(turn, action string, target invocationTarget) {
	if strings.HasPrefix(target.ID, subagentPrefix) {
		target.Openable = true
	}
	baseID := target.ID + ":" + target.Status
	id := baseID
	for _, existing := range c.messages {
		if existing.ID == id {
			id = fmt.Sprintf("%s:%d", baseID, len(c.messages))
			break
		}
	}
	live := target.Status == "running" || target.Status == "pendingInit"
	item := invocationItem{ID: id, Type: "agentActivity", Action: action, Targets: []invocationTarget{target}, Live: live}
	c.messages = append(c.messages, message{ID: id, Role: "agent_activity", Turn: turn, Activity: &item})
	if !c.loading {
		event := "item/started"
		if action == "completed" {
			event = "item/completed"
		}
		emitEvent(c.emit, event, map[string]any{"threadId": c.ID, "turnId": turn, "item": item})
	}
}

type commandState struct {
	index    int
	terminal bool
}

func applyToolStatus(m *message, status string) bool {
	switch status {
	case "completed":
		m.Status = "completed"
		return true
	case "failed":
		m.Status = "failed"
		return true
	case "cancelled":
		m.Status = "interrupted"
		return true
	default:
		return false
	}
}

func (c *chat) updateCommand(u acp.Update) {
	if !c.loading && (c.active == "" || c.active != u.TurnID) {
		return
	}
	if u.ForeignTool {
		return
	}
	state, found := c.commandCalls[u.ToolCallID]
	if !found {
		if u.Kind != "tool_call" || !u.CommandTool || u.Command == "" || len(c.commandCalls) >= 128 {
			return
		}
		if c.commandCalls == nil {
			c.commandCalls = make(map[string]commandState)
		}
		id := newInvocationTarget("", u.TurnID, u.ToolCallID, len(c.messages)).ID
		if !c.loading {
			c.segment++
		}
		state.index = len(c.messages)
		c.messages = append(c.messages, message{ID: id, Role: "command", Turn: u.TurnID, Command: u.Command, Status: "inProgress"})
	}
	if state.terminal {
		return
	}
	m := &c.messages[state.index]
	if u.Output != "" {
		m.Text = u.Output
	}
	if u.ExitCode != nil {
		m.ExitCode = u.ExitCode
	}
	state.terminal = applyToolStatus(m, u.Status)
	c.commandCalls[u.ToolCallID] = state
	if c.loading {
		if !state.terminal {
			m.Status = "unknown"
		}
		return
	}
	if !found && !state.terminal {
		c.emitCommand(*m, "item/started")
	}
	if state.terminal {
		c.emitCommand(*m, "item/completed")
	}
}

func (c *chat) updateWeb(u acp.Update) {
	if !c.loading && (c.active == "" || c.active != u.TurnID) {
		return
	}
	state, found := c.webCalls[u.ToolCallID]
	if !found {
		if u.Kind != "tool_call" || (u.ToolName != "search_web" && u.ToolKind != "fetch") || len(c.webCalls) >= 128 {
			return
		}
		query := strings.TrimSpace(u.ToolQuery)
		if query == "" {
			query = strings.TrimSpace(u.ToolTitle)
		}
		var wa *webAction
		if u.ToolKind == "fetch" || u.ToolURL != "" {
			wa = &webAction{Type: "openPage", URL: u.ToolURL}
		} else {
			wa = &webAction{Type: "search", Query: query}
		}
		if c.webCalls == nil {
			c.webCalls = make(map[string]commandState)
		}
		id := newInvocationTarget("", u.TurnID, u.ToolCallID, len(c.messages)).ID
		if !c.loading {
			c.segment++
		}
		item := invocationItem{ID: id, Type: "webSearch", Query: query, Action: wa}
		state.index = len(c.messages)
		c.messages = append(c.messages, message{ID: id, Role: "web", Turn: u.TurnID, Status: "inProgress", Activity: &item})
	}
	if state.terminal {
		return
	}
	m := &c.messages[state.index]
	state.terminal = applyToolStatus(m, u.Status)
	c.webCalls[u.ToolCallID] = state
	if c.loading {
		if !state.terminal {
			m.Status = "unknown"
		}
		return
	}
	if !found && !state.terminal {
		c.emitWeb(*m, "item/started")
	}
	if state.terminal {
		c.emitWeb(*m, "item/completed")
	}
}

func (c *chat) emitWeb(m message, event string) {
	item := map[string]any{"id": m.ID, "type": "webSearch"}
	if m.Activity != nil {
		if m.Activity.Query != "" {
			item["query"] = m.Activity.Query
		}
		if m.Activity.Action != nil {
			item["action"] = m.Activity.Action
		}
	}
	emitEvent(c.emit, event, map[string]any{"threadId": c.ID, "turnId": m.Turn, "item": item})
}

func exploreCommandAction(u acp.Update) (commandAction, string, bool) {
	if u.CommandTool || u.Subagent || u.ToolName == "search_web" || u.ToolKind == "fetch" {
		return commandAction{}, "", false
	}
	switch u.ToolKind {
	case "read":
		name := filepath.Base(u.ToolPath)
		if u.ToolPath == "" {
			name = u.ToolTitle
		}
		if strings.TrimSpace(name) == "" || name == "." || name == "/" {
			return commandAction{}, "", false
		}
		label := u.ToolPath
		if label == "" {
			label = name
		}
		return commandAction{Type: "read", Name: name, Path: u.ToolPath}, label, true
	case "search":
		if u.ToolName == "list_dir" || u.ToolName == "list_files" || (u.ToolQuery == "" && u.ToolPath != "") {
			if u.ToolPath == "" {
				return commandAction{}, "", false
			}
			return commandAction{Type: "listFiles", Path: u.ToolPath}, u.ToolPath, true
		}
		if u.ToolQuery == "" && u.ToolPath == "" {
			return commandAction{}, "", false
		}
		label := u.ToolQuery
		if u.ToolPath != "" {
			if label != "" {
				label += " in " + u.ToolPath
			} else {
				label = u.ToolPath
			}
		}
		return commandAction{Type: "search", Query: u.ToolQuery, Path: u.ToolPath}, label, true
	default:
		return commandAction{}, "", false
	}
}

func (c *chat) updateExplore(u acp.Update) {
	if !c.loading && (c.active == "" || c.active != u.TurnID) {
		return
	}
	state, found := c.exploreCalls[u.ToolCallID]
	if !found {
		if u.Kind != "tool_call" || len(c.exploreCalls) >= 128 {
			return
		}
		action, display, ok := exploreCommandAction(u)
		if !ok {
			return
		}
		if c.exploreCalls == nil {
			c.exploreCalls = make(map[string]commandState)
		}
		id := newInvocationTarget("", u.TurnID, u.ToolCallID, len(c.messages)).ID
		if !c.loading {
			c.segment++
		}
		item := invocationItem{ID: id, Type: "commandExecution", CommandActions: []commandAction{action}}
		state.index = len(c.messages)
		c.messages = append(c.messages, message{ID: id, Role: "command", Turn: u.TurnID, Command: display, Status: "inProgress", Activity: &item})
	}
	if state.terminal {
		return
	}
	m := &c.messages[state.index]
	state.terminal = applyToolStatus(m, u.Status)
	c.exploreCalls[u.ToolCallID] = state
	if c.loading {
		if !state.terminal {
			m.Status = "unknown"
		}
		return
	}
	if !found && !state.terminal {
		c.emitCommand(*m, "item/started")
	}
	if state.terminal {
		c.emitCommand(*m, "item/completed")
	}
}

func (c *chat) emitCommand(m message, event string) {
	item := map[string]any{"id": m.ID, "type": "commandExecution", "command": m.Command, "aggregatedOutput": m.Text, "status": m.Status, "exitCode": m.ExitCode}
	if m.Activity != nil && len(m.Activity.CommandActions) > 0 {
		item["commandActions"] = m.Activity.CommandActions
	}
	emitEvent(c.emit, event, map[string]any{"threadId": c.ID, "turnId": m.Turn, "item": item})
}

type fileChange struct {
	Path string `json:"path"`
	Diff string `json:"diff"`
}

func buildFileChanges(diffs []acp.Diff, truncated bool, budget int) []fileChange {
	if len(diffs) == 0 || budget <= 0 {
		return nil
	}
	changes := make([]fileChange, 0, len(diffs))
	remaining := budget
	omitted := truncated
	for _, d := range diffs {
		if remaining <= len(d.Path)+32 {
			omitted = true
			break
		}
		patch := displayDiffLimit(d.OldText, d.NewText, remaining-len(d.Path)-32)
		changes = append(changes, fileChange{Path: d.Path, Diff: patch})
		remaining -= len(d.Path) + len(patch)
	}
	if omitted && len(changes) > 0 {
		changes[len(changes)-1].Diff += "[Additional diffs truncated]\n"
	}
	return changes
}

func (c *chat) updateDiff(u acp.Update) {
	if (!c.loading && (c.active == "" || c.active != u.TurnID)) || u.Status != "completed" || len(u.Diffs) == 0 || c.diffCalls[u.ToolCallID] || len(c.diffCalls) >= 128 {
		return
	}
	if c.diffCalls == nil {
		c.diffCalls = make(map[string]bool)
	}
	c.diffCalls[u.ToolCallID] = true
	id := newInvocationTarget("", u.TurnID, u.ToolCallID, len(c.messages)).ID
	item := invocationItem{
		ID:      id,
		Type:    "fileChange",
		Status:  "completed",
		Changes: buildFileChanges(u.Diffs, u.DiffsTruncated, 60<<10),
	}
	if !c.loading {
		c.segment++
	}
	c.messages = append(c.messages, message{ID: id, Role: "file_change", Turn: u.TurnID, Status: "completed", Activity: &item})
	if !c.loading {
		emitEvent(c.emit, "item/completed", map[string]any{"threadId": c.ID, "turnId": u.TurnID, "item": item})
	}
}

func displayDiffLimit(old, newText string, limit int) string {
	// Trim common whole lines without allocating a slice for every line.
	for old != "" && newText != "" {
		a, b := strings.IndexByte(old, '\n'), strings.IndexByte(newText, '\n')
		if a < 0 || b < 0 || old[:a+1] != newText[:b+1] {
			break
		}
		old = old[a+1:]
		newText = newText[b+1:]
	}
	for old != "" && newText != "" {
		a, b := lastLineStart(old), lastLineStart(newText)
		if old[a:] != newText[b:] {
			break
		}
		old = old[:a]
		newText = newText[:b]
	}
	var out strings.Builder
	appendLines := func(s, prefix string) bool {
		for s != "" {
			i := strings.IndexByte(s, '\n')
			var line string
			if i < 0 {
				line = s
				s = ""
			} else {
				line = s[:i]
				s = s[i+1:]
			}
			if out.Len()+len(line)+2+len("[Diff truncated]\n") > limit {
				out.WriteString("[Diff truncated]\n")
				return true
			}
			out.WriteString(prefix)
			out.WriteString(line)
			out.WriteByte('\n')
		}
		return false
	}
	if !appendLines(old, "-") {
		appendLines(newText, "+")
	}
	return out.String()
}
func lastLineStart(s string) int {
	end := len(s)
	if end > 0 && s[end-1] == '\n' {
		end--
	}
	return strings.LastIndexByte(s[:end], '\n') + 1
}
