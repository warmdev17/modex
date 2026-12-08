package claude

import (
	"context"
	"os"
	"time"
)

const defaultNativeTailInterval = 750 * time.Millisecond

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

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	r.mu.Lock()
	lastCount := len(c.messages)
	var lastUsageTokens int64
	if c.usage != nil {
		lastUsageTokens = c.usage.Last.TotalTokens
	}
	r.mu.Unlock()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			lastCount, lastUsageTokens = r.pollNativeTailOnce(c, lastCount, lastUsageTokens)
		}
	}
}

func (r *Router) pollNativeTailOnce(c *chat, lastCount int, lastUsageTokens int64) (int, int64) {
	pdir := r.resolveProjectsDir()
	r.mu.Lock()
	if r.closing || c.Deleted || !c.nativeTerminal || c.active != "" {
		r.mu.Unlock()
		return lastCount, lastUsageTokens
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
		return lastCount, lastUsageTokens
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return lastCount, lastUsageTokens
	}
	if info.Size() == prevSize && info.ModTime().Equal(prevMod) {
		return lastCount, lastUsageTokens
	}

	msgs, subs, usage, model, effort, permMode, err := projectSessionWithSubagents(path, ws, sid)
	if err != nil {
		return lastCount, lastUsageTokens
	}

	var emits []pendingEmit
	r.mu.Lock()
	if r.closing || c.Deleted || !c.nativeTerminal || c.active != "" {
		r.mu.Unlock()
		return lastCount, lastUsageTokens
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
		c.usage = usage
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
	if len(msgs) < lastCount {
		lastCount = len(msgs)
	}
	if len(msgs) > lastCount {
		for _, m := range msgs[lastCount:] {
			turnID := m.Turn
			if turnID == "" {
				turnID = "native-tail"
			}
			switch m.Role {
			case "user":
				emits = append(emits, pendingEmit{
					"item/completed",
					map[string]any{
						"threadId": c.ID,
						"turnId":   turnID,
						"item":     map[string]any{"id": m.ID, "type": "userMessage", "content": []map[string]any{{"type": "text", "text": m.Text}}},
					},
				})
			case "reasoning":
				emits = append(emits,
					pendingEmit{"item/reasoning/summaryPartAdded", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": m.ID, "summaryIndex": 0}},
					pendingEmit{"item/reasoning/summaryTextDelta", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": m.ID, "summaryIndex": 0, "delta": m.Text}},
				)
			case "assistant":
				emits = append(emits, pendingEmit{
					"item/agentMessage/delta",
					map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": m.ID, "delta": m.Text},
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
		lastCount = len(msgs)
	}
	if usage != nil && usage.Last.TotalTokens > 0 && usage.Last.TotalTokens != lastUsageTokens {
		emits = append(emits, pendingEmit{
			"thread/tokenUsage/updated",
			map[string]any{"threadId": c.ID, "tokenUsage": usage},
		})
		lastUsageTokens = usage.Last.TotalTokens
	}
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
	return lastCount, lastUsageTokens
}
