package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

const defaultNativeTailInterval = 750 * time.Millisecond

type nativeTailState struct {
	seenDigest      map[string]string
	emittedTextLen  map[string]int
	emittedCmdLen   map[string]int
	openTurn        string
	turnCompleted   map[string]bool
	lastUsageTokens int64
}

func newNativeTailState() *nativeTailState {
	return &nativeTailState{
		seenDigest:     make(map[string]string),
		emittedTextLen: make(map[string]int),
		emittedCmdLen:  make(map[string]int),
		turnCompleted:  make(map[string]bool),
	}
}

func messageTailDigest(m message) string {
	ec := -1
	if m.ExitCode != nil {
		ec = *m.ExitCode
	}
	dur := int64(-1)
	if m.DurationMs != nil {
		dur = *m.DurationMs
	}
	act := ""
	if m.ActivityItem != nil {
		if b, err := json.Marshal(m.ActivityItem); err == nil {
			act = string(b)
		}
	}
	return fmt.Sprintf("%s|%s|%d|%d|%d|%s", m.Role, m.Status, len(m.Text), ec, dur, act)
}

func (s *nativeTailState) seed(msgs []message, usage *tokenUsagePayload) {
	for _, m := range msgs {
		s.seenDigest[m.ID] = messageTailDigest(m)
		if m.Role == "assistant" {
			s.emittedTextLen[m.ID] = len(m.Text)
		}
		if m.Role == "command" {
			s.emittedCmdLen[m.ID] = len(m.Text)
		}
		if m.Turn != "" {
			s.turnCompleted[m.Turn] = true
		}
	}
	if usage != nil {
		s.lastUsageTokens = usage.Last.TotalTokens
	}
}

// SetNativeTailInterval overrides the JSONL polling cadence while a native
// Claude TUI (`modex cli --native`) is attached (used by tests).
func (r *Router) SetNativeTailInterval(d time.Duration) {
	r.mu.Lock()
	if d > 0 {
		r.tailInterval = d
	}
	r.mu.Unlock()
}

func (r *Router) startNativeTailLocked(c *chat) {
	if r.closing || c.Deleted {
		return
	}
	if c.tailCancel != nil {
		c.tailCancel()
		c.tailCancel = nil
	}
	tctx, cancel := context.WithCancel(r.ctx)
	c.tailCancel = cancel
	interval := r.tailInterval
	if interval <= 0 {
		interval = defaultNativeTailInterval
	}
	r.bgWG.Add(1)
	go r.nativeTailLoop(tctx, c, interval)
}

func (r *Router) stopNativeTailLocked(c *chat) {
	if c.tailCancel != nil {
		c.tailCancel()
		c.tailCancel = nil
	}
}

func (r *Router) nativeTailLoop(ctx context.Context, c *chat, interval time.Duration) {
	defer r.bgWG.Done()
	// Sync existing disk transcript first so already-persisted messages are not
	// re-emitted as live deltas when attaching to a cold chat.
	r.syncTranscriptFromDisk(c)

	state := newNativeTailState()
	r.mu.Lock()
	state.seed(c.messages, c.usage)
	r.mu.Unlock()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.pollNativeTailOnce(c, state)
		}
	}
}

func (r *Router) pollNativeTailOnce(c *chat, state *nativeTailState) {
	pdir := r.resolveProjectsDir()
	r.mu.Lock()
	if r.closing || c.Deleted || !c.nativeTerminal || c.active != "" {
		r.mu.Unlock()
		return
	}
	path := c.transcriptPath
	ws := c.Workspace
	sid := c.Native
	prevSize := c.transcriptSize
	prevMod := c.transcriptMod
	r.mu.Unlock()

	if path == "" {
		path = safeCandidateJSONL(pdir, ws, sid)
	}
	if path == "" {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	if info.Size() == prevSize && info.ModTime().Equal(prevMod) {
		return
	}

	msgs, subs, usage, model, effort, permMode, err := projectSessionWithSubagents(path, ws, sid)
	if err != nil {
		return
	}

	var emits []pendingEmit
	r.mu.Lock()
	if r.closing || c.Deleted || !c.nativeTerminal || c.active != "" {
		r.mu.Unlock()
		return
	}
	mergePreservedUserMetadata(c.messages, msgs)
	c.transcriptPath = path
	c.transcriptSize = info.Size()
	c.transcriptMod = info.ModTime()
	if !c.Persisted {
		c.Persisted = true
		_ = r.saveLocked()
	}
	c.messages = msgs
	mergeHistoricalSubagentsLocked(c, subs)
	if usage != nil {
		setUsageFromHistoryLocked(c, usage)
	}
	if model != "" {
		c.Model = model
	}
	if effort != "" {
		c.Effort = effort
	}
	if permMode != "" && c.Mode == "" {
		_, mode := claudePermissionModeToProfileAndMode(permMode)
		c.Mode = mode
	}
	emit := c.emit

	// Track per-turn completion signals from authoritative JSONL entries.
	turnDuration := make(map[string]int64)
	turnLastRole := make(map[string]string)
	turnPendingTool := make(map[string]bool)
	for _, m := range msgs {
		turnID := m.Turn
		if turnID == "" {
			turnID = "native-tail"
		}
		turnLastRole[turnID] = m.Role
		if m.Role == "user" && m.DurationMs != nil && *m.DurationMs > 0 {
			turnDuration[turnID] = *m.DurationMs
		}
		if m.Role == "command" && m.ExitCode == nil {
			turnPendingTool[turnID] = true
		}
		if m.Role == "agent_activity" && m.ActivityItem != nil {
			if action, _ := m.ActivityItem["action"].(string); action == "started" {
				turnPendingTool[turnID] = true
			}
		}
	}

	for _, m := range msgs {
		digest := messageTailDigest(m)
		prevDigest, seen := state.seenDigest[m.ID]
		if seen && prevDigest == digest {
			continue
		}
		state.seenDigest[m.ID] = digest
		turnID := m.Turn
		if turnID == "" {
			turnID = "native-tail"
		}

		switch m.Role {
		case "user":
			if !seen {
				if state.openTurn != "" && state.openTurn != turnID && !state.turnCompleted[state.openTurn] {
					state.turnCompleted[state.openTurn] = true
					emits = append(emits, pendingEmit{
						"turn/completed",
						map[string]any{"threadId": c.ID, "turn": map[string]any{"id": state.openTurn, "status": "completed"}},
					})
				}
				state.openTurn = turnID
				startMs := time.Now().UnixMilli()
				if m.StartedAtMs != nil && *m.StartedAtMs > 0 {
					startMs = *m.StartedAtMs
				}
				emits = append(emits,
					pendingEmit{
						"turn/started",
						map[string]any{"threadId": c.ID, "turn": map[string]any{"id": turnID, "status": "inProgress", "startedAtMs": startMs}},
					},
					pendingEmit{
						"item/completed",
						map[string]any{
							"threadId": c.ID,
							"turnId":   turnID,
							"item":     map[string]any{"id": m.ID, "type": "userMessage", "content": []map[string]any{{"type": "text", "text": m.Text}}},
						},
					},
				)
			}
		case "reasoning":
			if !seen {
				emits = append(emits,
					pendingEmit{"item/reasoning/summaryPartAdded", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": m.ID, "summaryIndex": 0}},
					pendingEmit{"item/reasoning/summaryTextDelta", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": m.ID, "summaryIndex": 0, "delta": m.Text}},
				)
			}
		case "assistant":
			prevLen := state.emittedTextLen[m.ID]
			delta := m.Text
			if prevLen > 0 && prevLen < len(m.Text) {
				delta = m.Text[prevLen:]
			} else if prevLen >= len(m.Text) {
				delta = ""
			}
			state.emittedTextLen[m.ID] = len(m.Text)
			if delta != "" {
				emits = append(emits, pendingEmit{
					"item/agentMessage/delta",
					map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": m.ID, "delta": delta},
				})
			}
			emits = append(emits, pendingEmit{
				"item/completed",
				map[string]any{"threadId": c.ID, "turnId": turnID, "item": map[string]any{"id": m.ID, "type": "agentMessage", "text": m.Text}},
			})
		case "file_change":
			emits = append(emits, pendingEmit{
				"item/completed",
				map[string]any{"threadId": c.ID, "turnId": turnID, "item": map[string]any{"id": m.ID, "type": "fileChange", "status": m.Status, "changes": m.Changes}},
			})
		case "web_search":
			emits = append(emits, pendingEmit{
				"item/completed",
				map[string]any{"threadId": c.ID, "turnId": turnID, "item": map[string]any{"id": m.ID, "type": "webSearch", "query": m.Query, "status": m.Status}},
			})
		case "command":
			prevLen := state.emittedCmdLen[m.ID]
			if len(m.Text) > prevLen {
				delta := m.Text[prevLen:]
				state.emittedCmdLen[m.ID] = len(m.Text)
				emits = append(emits, pendingEmit{
					"item/commandExecution/outputDelta",
					map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": m.ID, "delta": delta},
				})
			}
			ec := 0
			if m.ExitCode != nil {
				ec = *m.ExitCode
			}
			emits = append(emits, pendingEmit{
				"item/completed",
				map[string]any{"threadId": c.ID, "turnId": turnID, "item": map[string]any{"id": m.ID, "type": "commandExecution", "command": m.Command, "status": m.Status, "exitCode": ec}},
			})
		case "agent_activity":
			if m.ActivityItem != nil {
				emits = append(emits, pendingEmit{
					"item/completed",
					map[string]any{"threadId": c.ID, "turnId": turnID, "item": map[string]any{"id": m.ID, "type": "agentActivity", "action": m.ActivityItem["action"], "targets": m.ActivityItem["targets"]}},
				})
			}
		}
	}

	if state.openTurn != "" && !state.turnCompleted[state.openTurn] {
		dur, hasDur := turnDuration[state.openTurn]
		if hasDur || (turnLastRole[state.openTurn] == "assistant" && !turnPendingTool[state.openTurn]) {
			state.turnCompleted[state.openTurn] = true
			turnObj := map[string]any{"id": state.openTurn, "status": "completed"}
			if hasDur {
				turnObj["durationMs"] = dur
			}
			emits = append(emits, pendingEmit{
				"turn/completed",
				map[string]any{"threadId": c.ID, "turn": turnObj},
			})
			state.openTurn = ""
		}
	}

	if usage != nil && usage.Last.TotalTokens > 0 && usage.Last.TotalTokens != state.lastUsageTokens {
		emits = append(emits, pendingEmit{
			"thread/tokenUsage/updated",
			map[string]any{"threadId": c.ID, "tokenUsage": cloneTokenUsage(c.usage)},
		})
		state.lastUsageTokens = usage.Last.TotalTokens
	}
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}
