package opencode

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
)

type nativeProject struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Canonical string   `json:"canonical"`
	Sandboxes []string `json:"sandboxes"`
}

func (p nativeProject) roots() []map[string]string {
	if p.ID == "" || p.ID == "global" || len(p.ID) > 256 || strings.ContainsAny(p.ID, "\r\n\x00") {
		return nil
	}
	var roots []map[string]string
	seen := make(map[string]bool)
	for _, path := range append([]string{p.Canonical}, p.Sandboxes...) {
		if !seen[path] && filepath.IsAbs(path) && len(path) <= 32768 && !strings.ContainsAny(path, "\r\n\x00") {
			roots = append(roots, map[string]string{"path": path})
			seen[path] = true
		}
	}
	return roots
}

type tokenUsage struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	Reasoning float64 `json:"reasoning"`
	Cache     struct {
		Read  float64 `json:"read"`
		Write float64 `json:"write"`
	} `json:"cache"`
}

func (u tokenUsage) totalTokens() int64 {
	sum := u.Input + u.Output + u.Reasoning + u.Cache.Read + u.Cache.Write
	if math.IsNaN(sum) || math.IsInf(sum, 0) || sum <= 0 {
		return 0
	}
	return int64(math.Round(sum))
}

type nativeAgentModel struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerID"`
	Variant    string `json:"variant"`
}

type nativeAgent struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Mode        string            `json:"mode"`
	Hidden      bool              `json:"hidden"`
	Model       *nativeAgentModel `json:"model,omitempty"`
}

type primaryModeOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Model       string `json:"model,omitempty"`
}

type usageLimitsMeter struct {
	Percent  float64 `json:"percent"`
	Limited  bool    `json:"limited"`
	ResetsAt float64 `json:"resetsAt"`
}

type usageLimitsGo struct {
	Rolling *usageLimitsMeter `json:"rolling"`
	Weekly  *usageLimitsMeter `json:"weekly"`
	Monthly *usageLimitsMeter `json:"monthly"`
}

type usageLimits struct {
	Go *usageLimitsGo `json:"go"`
}

// Native OpenCode shapes (subset). OpenCode v2 carries user text directly on
// the message and assistant parts inside content; tool calls identify
// themselves with id/name and carry output in state.content.
type session struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectID"`
	ParentID  string `json:"parentID"`
	Agent     string `json:"agent"`
	Model     struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
		Variant    string `json:"variant"`
	} `json:"model"`
	Cost     float64     `json:"cost"`
	Tokens   *tokenUsage `json:"tokens,omitempty"`
	Outcome     string           `json:"outcome"`
	Title       string           `json:"title"`
	Permissions []permissionRule `json:"permissions,omitempty"`
	Location    struct {
		Directory string `json:"directory"`
	} `json:"location"`
	Time struct {
		Created int64  `json:"created"`
		Updated int64  `json:"updated"`
		Busy    *int64 `json:"busy"`
		Idle    *int64 `json:"idle"`
	} `json:"time"`
}

type message struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Status   string             `json:"status"`
	Outcome  string             `json:"outcome"`
	Agent    string             `json:"agent"`
	Text     string             `json:"text"`
	Content  []part             `json:"content"`
	Files    []nativeAttachment `json:"files,omitempty"`
	Error    json.RawMessage    `json:"error"`
	Finish   string             `json:"finish"`
	Cost     float64            `json:"cost,omitempty"`
	Tokens   *tokenUsage        `json:"tokens,omitempty"`
	Metadata struct {
		TurnID string `json:"modex_turn_id"`
	} `json:"metadata"`
	Time struct {
		Created   int64  `json:"created"`
		Completed *int64 `json:"completed"`
	} `json:"time"`
}

type part struct {
	Type  string     `json:"type"`
	Text  string     `json:"text"`
	ID    string     `json:"id,omitempty"`
	Name  string     `json:"name,omitempty"`
	State *toolState `json:"state,omitempty"`
	Tool  *toolPart  `json:"tool,omitempty"`
	File  struct {
		Mime     string `json:"mime"`
		Filename string `json:"filename"`
		URL      string `json:"url"`
	} `json:"file"`
}

func (p part) toolCall() toolPart {
	if p.Tool != nil {
		return *p.Tool
	}
	call := toolPart{ID: p.ID, Name: p.Name}
	if p.State != nil {
		call.State = *p.State
	}
	return call
}

type toolPart struct {
	CallID string    `json:"callID"`
	Tool   string    `json:"tool"`
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	State  toolState `json:"state"`
}

type toolState struct {
	Status  string          `json:"status"`
	Input   json.RawMessage `json:"input"`
	Output  string          `json:"output"`
	Title   string          `json:"title"`
	Error   json.RawMessage `json:"error"`
	Content []toolContent   `json:"content"`
}

type toolContent struct {
	Type string  `json:"type"`
	Text string  `json:"text"`
	URI  string  `json:"uri"`
	Mime string  `json:"mime"`
	Name *string `json:"name"`
}

// modelRef is the flat provider/model pair Modex exposes in models/list.
type modelRef struct {
	ProviderID    string   `json:"providerID"`
	ModelID       string   `json:"modelID"`
	Variant       string   `json:"variant,omitempty"`
	Variants      []string `json:"variants,omitempty"`
	ContextWindow int64    `json:"contextWindow,omitempty"`
}

func projectThread(s session) map[string]any {
	thread := map[string]any{
		"id":            s.ID,
		"cwd":           s.Location.Directory,
		"modelProvider": s.Model.ProviderID,
	}
	if s.Model.ID != "" {
		thread["model"] = modelChoiceID(s.Model.ProviderID, s.Model.ID)
	}
	if s.ProjectID != "" && s.ProjectID != "global" {
		thread["projectId"] = s.ProjectID
	}
	// An empty model/provider is valid until OpenCode attaches one. Android
	// always sends a model for threads/start and renders an empty provider as
	// "Unknown" via sessionSettingsLabel, so this is not a crash path.
	return thread
}

func projectSessionList(sessions []session) map[string]any {
	data := make([]map[string]any, 0, len(sessions))
	for _, s := range sessions {
		title := safePreview(s.Title)
		entry := projectThread(s)
		entry["preview"] = title
		entry["name"] = title
		if s.Time.Updated > 0 {
			entry["updated_at"] = s.Time.Updated
		}
		data = append(data, entry)
	}
	return map[string]any{"data": data, "next_cursor": nil}
}

// projectMessages mirrors the bridge history entry shape. Text parts of one
// message collapse into a single assistant entry at the first text position;
// reasoning and tool parts stay in content order.
func projectMessages(id, dir string, messages []message) ([]map[string]any, bool, string) {
	entries := make([]map[string]any, 0, len(messages))
	active := false
	activeID := ""
	userID := ""
	lastUserIdx := -1
	lastUserCreated := int64(0)
	for _, m := range messages {
		if m.Type == "idle" {
			// An idle marker closes any in-progress assistant response.
			active, activeID = false, ""
			continue
		}
		first := len(entries)
		switch m.Type {
		case "user":
			userID = m.ID
			if m.Metadata.TurnID != "" {
				userID = m.Metadata.TurnID
			}
			text := messageText(m)
			attachments := projectAttachments(m.Files)
			if text != "" || len(attachments) != 0 {
				entry := map[string]any{"id": m.ID, "role": "user", "text": text, "display_text": text}
				if len(attachments) != 0 {
					entry["attachments"] = attachments
				}
				if m.Time.Created > 1_000_000_000_000 {
					entry["started_at_ms"] = m.Time.Created
					lastUserCreated = m.Time.Created
				} else {
					lastUserCreated = 0
				}
				lastUserIdx = len(entries)
				entries = append(entries, entry)
			} else {
				lastUserIdx = -1
				lastUserCreated = 0
			}
		case "synthetic":
			if m.Metadata.TurnID != "" {
				userID = m.Metadata.TurnID
			} else if m.ID != "" {
				userID = m.ID
			}
		case "assistant":
			entries = append(entries, projectAssistant(m, dir, userID)...)
			if messageFailed(m) || terminalOutcome(m.Outcome) || m.Time.Completed != nil {
				if lastUserIdx >= 0 && lastUserCreated > 1_000_000_000_000 && m.Time.Completed != nil && *m.Time.Completed >= lastUserCreated {
					entries[lastUserIdx]["duration_ms"] = *m.Time.Completed - lastUserCreated
				}
				active, activeID = false, ""
			} else {
				if lastUserIdx >= 0 {
					delete(entries[lastUserIdx], "duration_ms")
				}
				active, activeID = true, userID
			}
		}
		if messageFailed(m) && len(entries) > first {
			last := entries[len(entries)-1]
			notice := map[string]any{
				"category": "turn_failed",
				"message":  "OpenCode could not complete this turn. Review the conversation before trying again.",
				"retrying": false,
			}
			last["status"] = "failed"
			last["turn_notice"] = notice
			// Android reads turn_notice; notice is kept for the documented
			// projection contract as well.
			last["notice"] = notice
		}
	}
	return entries, active, activeID
}

func projectAssistant(m message, dir, turnID string) []map[string]any {
	text := assistantText(m)
	entries := make([]map[string]any, 0, len(m.Content)+1)
	emittedText := false
	reasoning := 0
	tools := 0
	for _, p := range m.Content {
		switch p.Type {
		case "text":
			if !emittedText && text != "" {
				entries = append(entries, map[string]any{"id": m.ID, "role": "assistant", "text": text, "display_text": text})
				emittedText = true
			}
		case "reasoning":
			reasoning++
			// The live synthesizer emits one reasoning item per part with the
			// same <msgID>/r<N> id. summary_parts keeps a later live delta
			// appending to this section instead of replacing it after reload.
			entries = append(entries, map[string]any{
				"id":            fmt.Sprintf("%s/r%d", m.ID, reasoning),
				"role":          "reasoning",
				"text":          p.Text,
				"display_text":  p.Text,
				"summary_parts": []string{p.Text},
			})
		case "tool":
			tools++
			call := p.toolCall()
			toolID := call.CallID
			if toolID == "" {
				toolID = call.ID
			}
			if toolID == "" {
				toolID = fmt.Sprintf("%s/t%d", m.ID, tools)
			}
			command := call.Tool
			if command == "" {
				command = call.Name
			}
			status := toolStatus(call.State.Status)
			entry := map[string]any{
				"id":        toolID,
				"role":      "command",
				"text":      boundedToolOutput(toolOutput(call)),
				"command":   command,
				"cwd":       dir,
				"status":    status,
				"exit_code": nil,
			}
			if status == "inProgress" && turnID != "" {
				entry["turn_id"] = turnID
			}
			entries = append(entries, entry)
		}
	}
	if !emittedText && text != "" {
		entries = append(entries, map[string]any{"id": m.ID, "role": "assistant", "text": text, "display_text": text})
	}
	return entries
}

func messageText(m message) string {
	if m.Text != "" {
		return m.Text
	}
	var text strings.Builder
	for _, p := range m.Content {
		if p.Type == "text" {
			text.WriteString(p.Text)
		}
	}
	return text.String()
}

func assistantText(m message) string {
	var text strings.Builder
	for _, p := range m.Content {
		if p.Type == "text" {
			text.WriteString(p.Text)
		}
	}
	if text.Len() == 0 {
		return m.Text
	}
	return text.String()
}

const (
	maxToolOutput = 65536
	truncatedTool = "\n[Output truncated; view full log on host]"
)

func toolOutput(tool toolPart) string {
	if tool.State.Output != "" {
		return tool.State.Output
	}
	var text strings.Builder
	for _, content := range tool.State.Content {
		switch content.Type {
		case "text":
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString(content.Text)
		case "file":
			name := content.URI
			if content.Name != nil && *content.Name != "" {
				name = *content.Name
			}
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString("[file: " + name + "]")
		}
	}
	return text.String()
}

func boundedToolOutput(output string) string {
	if len(output) <= maxToolOutput {
		return output
	}
	return strings.ToValidUTF8(output[:maxToolOutput], "") + truncatedTool
}

func toolStatus(status string) string {
	switch status {
	case "completed":
		return "completed"
	case "error", "failed":
		return "failed"
	case "running", "streaming":
		return "inProgress"
	default:
		return "inProgress"
	}
}

func messageFailed(m message) bool {
	if m.Outcome == "error" || m.Outcome == "failed" {
		return true
	}
	if len(m.Error) > 0 && string(m.Error) != "null" {
		return true
	}
	return m.Finish == "error"
}

func terminalOutcome(outcome string) bool {
	switch outcome {
	case "succeeded", "aborted", "error", "failed", "interrupted", "canceled":
		return true
	default:
		return false
	}
}

func safePreview(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	return value
}

func validPrimaryAgentID(id string) bool {
	id = strings.TrimSpace(id)
	return id != "" && len(id) <= 128 && !strings.ContainsAny(id, "\r\n\x00")
}

func projectPrimaryModes(agents []nativeAgent) []primaryModeOption {
	if len(agents) == 0 {
		return nil
	}
	out := make([]primaryModeOption, 0, len(agents))
	seen := make(map[string]bool, len(agents))
	for _, a := range agents {
		if a.Hidden || (a.Mode != "primary" && a.Mode != "all") {
			continue
		}
		id := strings.TrimSpace(a.ID)
		if !validPrimaryAgentID(id) || seen[id] {
			continue
		}
		seen[id] = true
		label := safePreview(a.Name)
		if label == "" {
			label = id
		}
		boundModel := ""
		if a.Model != nil && a.Model.ProviderID != "" && a.Model.ID != "" {
			boundModel = modelChoiceID(a.Model.ProviderID, a.Model.ID)
		}
		out = append(out, primaryModeOption{
			ID:          id,
			Label:       label,
			Description: safePreview(a.Description),
			Model:       boundModel,
		})
	}
	return out
}

func resolveActivePrimaryAgent(sessionAgent, defaultAgent string, modes []primaryModeOption) string {
	hasMode := func(id string) bool {
		for _, m := range modes {
			if m.ID == id {
				return true
			}
		}
		return false
	}
	if validPrimaryAgentID(sessionAgent) {
		return strings.TrimSpace(sessionAgent)
	}
	if validPrimaryAgentID(defaultAgent) && (len(modes) == 0 || hasMode(strings.TrimSpace(defaultAgent))) {
		return strings.TrimSpace(defaultAgent)
	}
	if hasMode("build") {
		return "build"
	}
	if len(modes) > 0 {
		return modes[0].ID
	}
	return ""
}

func sessionExternallyBusy(s session) bool {
	return s.Time.Busy != nil && *s.Time.Busy > 0 && (s.Time.Idle == nil || *s.Time.Busy > *s.Time.Idle)
}

func latestContextTokens(messages []message) *tokenUsage {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		// Stop at a completed compaction boundary so pre-compaction context tokens
		// are never resurrected before the first post-compaction assistant step.
		if m.Type == "compaction" && (m.Status == "" || m.Status == "completed") {
			return nil
		}
		if m.Type == "assistant" && m.Tokens != nil && m.Tokens.totalTokens() > 0 {
			copyVal := *m.Tokens
			return &copyVal
		}
	}
	return nil
}

func tokenBreakdown(u *tokenUsage) map[string]any {
	if u == nil {
		return nil
	}
	total := u.totalTokens()
	if total <= 0 {
		return nil
	}
	nonNeg := func(v float64) int64 {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return 0
		}
		return int64(math.Round(v))
	}
	m := map[string]any{
		"totalTokens":           total,
		"inputTokens":           nonNeg(u.Input),
		"cachedInputTokens":     nonNeg(u.Cache.Read),
		"outputTokens":          nonNeg(u.Output),
		"reasoningOutputTokens": nonNeg(u.Reasoning),
	}
	if cw := nonNeg(u.Cache.Write); cw > 0 {
		m["cacheWriteInputTokens"] = cw
	}
	return m
}

func projectTokenUsage(last, total *tokenUsage, contextWindow int64) map[string]any {
	lastMap := tokenBreakdown(last)
	totalMap := tokenBreakdown(total)
	if lastMap == nil && totalMap == nil {
		return nil
	}
	out := map[string]any{}
	if lastMap != nil {
		out["last"] = lastMap
	}
	if totalMap != nil {
		out["total"] = totalMap
	}
	if contextWindow > 0 {
		out["modelContextWindow"] = contextWindow
	}
	return out
}

func projectRateLimitMeter(m *usageLimitsMeter, durationMins int64) map[string]any {
	if m == nil || math.IsNaN(m.Percent) || math.IsInf(m.Percent, 0) {
		return nil
	}
	pct := m.Percent
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	win := map[string]any{
		"usedPercent":        pct,
		"windowDurationMins": durationMins,
	}
	if !math.IsNaN(m.ResetsAt) && !math.IsInf(m.ResetsAt, 0) && m.ResetsAt > 0 {
		resets := int64(math.Round(m.ResetsAt))
		// OpenCode reports resetsAt in milliseconds since epoch; Modex expects seconds.
		if resets > 1e11 {
			resets /= 1000
		}
		if resets > 0 {
			win["resetsAt"] = resets
		}
	}
	return win
}

func projectRateLimits(limits *usageLimits) map[string]any {
	if limits == nil || limits.Go == nil {
		return nil
	}
	primary := projectRateLimitMeter(limits.Go.Rolling, 5*60)
	secondary := projectRateLimitMeter(limits.Go.Weekly, 7*24*60)
	if primary == nil && secondary == nil {
		return nil
	}
	out := map[string]any{
		"limitId":   "opencode",
		"limitName": "OpenCode Go",
		"planType":  "OpenCode Go",
	}
	if primary != nil {
		out["primary"] = primary
	}
	if secondary != nil {
		out["secondary"] = secondary
	}
	return out
}

func projectSessionObject(s session, activeMode string, modes []primaryModeOption) map[string]any {
	out := map[string]any{
		"thread": projectThread(s),
		"model":  modelChoiceID(s.Model.ProviderID, s.Model.ID),
	}
	if variant := reportedEffort(s.Model.Variant); variant != "" {
		out["effort"] = variant
	}
	if activeMode != "" {
		out["collaboration_mode"] = activeMode
	}
	if len(modes) > 0 {
		out["available_modes"] = modes
	}
	annotateSessionPermissions(out, s.Permissions, true)
	return out
}
