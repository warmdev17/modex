package antigravity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
)

func (r *Router) update(workspace string, source **acp.Client, u acp.Update) {
	var client *acp.Client
	if source != nil {
		client = *source
		if client == nil {
			return
		}
	}
	r.updateResolved(workspace, client, u)
}

func (r *Router) updateResolved(workspace string, client *acp.Client, u acp.Update) {
	r.mu.Lock()
	if r.clients[workspace] != client {
		r.mu.Unlock()
		return
	}
	r.touchClientLocked(workspace)
	c := r.chatByNativeLocked(workspace, u.SessionID)
	if c == nil {
		r.mu.Unlock()
		return
	}
	if c.admitting {
		for _, d := range u.Diffs {
			c.queuedBytes += len(d.Path) + len(d.OldText) + len(d.NewText)
		}
		c.queuedBytes += len(u.Text) + len(u.URI) + len(u.ToolCallID) + len(u.Command) + len(u.Output) + 256
		if c.queuedBytes > 4<<20 || len(c.queued) >= 1024 {
			if !c.queueOverflow {
				c.queueOverflow = true
				if client := r.clients[workspace]; client != nil {
					go client.Close()
				}
			}
			r.mu.Unlock()
			return
		}
		c.queued = append(c.queued, u)
		r.mu.Unlock()
		return
	}
	prevDefer := r.deferTitleSave
	r.deferTitleSave = true
	r.updateLocked(c, u)
	r.deferTitleSave = prevDefer
	var (
		saveSeq    uint64
		saveData   []byte
		dirtyNames map[string]string
		needSave   bool
	)
	if !prevDefer && r.titleSavePending {
		r.titleSavePending = false
		if seq, data, err := r.snapshotStateLocked(); err == nil {
			saveSeq = seq
			saveData = data
			needSave = true
			dirtyNames = make(map[string]string)
			for id, ch := range r.chats {
				if ch.titleDirty {
					dirtyNames[id] = ch.Name
				}
			}
		}
	}
	r.mu.Unlock()
	if needSave {
		if err := r.writeStateSnapshot(saveSeq, saveData); err == nil {
			r.mu.Lock()
			for id, name := range dirtyNames {
				if ch := r.chats[id]; ch != nil && ch.Name == name {
					ch.titleDirty = false
				}
			}
			r.mu.Unlock()
		}
	}
}

func (r *Router) setTitleLocked(c *chat, value string) {
	if c.CustomName {
		return
	}
	name := title(value)
	if name == "" {
		return
	}
	if name == c.Name {
		if c.titleDirty {
			if r.deferTitleSave {
				r.titleSavePending = true
			} else {
				_ = r.saveLocked()
			}
		}
		return
	}
	c.Name = name
	c.titleDirty = true
	if r.deferTitleSave {
		r.titleSavePending = true
	} else {
		_ = r.saveLocked()
	}
	emitEvent(c.emit, "thread/name/updated", map[string]any{"threadId": c.ID, "threadName": name})
}

const maxReasoningSummaryBytes = 65536

const reasoningTruncatedMarker = "\n[Summary truncated]"

func boundedReasoningAppend(current, delta string) string {
	if strings.HasSuffix(current, reasoningTruncatedMarker) {
		return current
	}
	combined := current + delta
	if len(combined) <= maxReasoningSummaryBytes && utf8.ValidString(combined) {
		return combined
	}
	if !utf8.ValidString(combined) {
		combined = strings.ToValidUTF8(combined, "")
	}
	if len(combined) <= maxReasoningSummaryBytes {
		return combined
	}
	limit := maxReasoningSummaryBytes
	for limit > 0 && !utf8.RuneStart(combined[limit]) {
		limit--
	}
	return combined[:limit] + reasoningTruncatedMarker
}

func (c *chat) closeReasoningLocked(turn string) {
	id := c.reasoningOpen
	if id == "" {
		return
	}
	c.reasoningOpen = ""
	c.segment++
	var summary []string
	for i := len(c.messages) - 1; i >= 0; i-- {
		if c.messages[i].ID == id && c.messages[i].Role == "reasoning" {
			c.messages[i].Status = "completed"
			if c.messages[i].Text != "" {
				summary = []string{c.messages[i].Text}
			}
			break
		}
	}
	if summary == nil {
		summary = []string{}
	}
	emitEvent(c.emit, "item/completed", map[string]any{
		"threadId": c.ID,
		"turnId":   turn,
		"item":     map[string]any{"id": id, "type": "reasoning", "summary": summary},
	})
}

func (r *Router) updateLocked(c *chat, u acp.Update) {
	if u.Kind == "options_update" {
		if !c.loading {
			emitEvent(c.emit, "thread/options/updated", r.sessionOptionSnapshotLocked(c, u.Options))
		}
		return
	}
	if u.Kind == "model_update" {
		if c.usageModel != "" && c.usageModel != u.Model {
			r.clearUsageLocked(c)
		}
		c.usageModel = u.Model
		return
	}
	if u.Kind == "usage_update" {
		if u.Model != "" {
			if c.usageModel != "" && c.usageModel != u.Model {
				r.clearUsageLocked(c)
			}
			c.usageModel = u.Model
		}
		if u.Used < 0 || u.Size <= 0 {
			return
		}
		if c.usage != nil && c.usage.Last.TotalTokens == u.Used && c.usage.ModelContextWindow == u.Size {
			return
		}
		usage := &contextUsage{ModelContextWindow: u.Size}
		usage.Last.TotalTokens = u.Used
		c.usage = usage
		params := map[string]any{"threadId": c.ID, "tokenUsage": usage}
		if u.TurnID != "" {
			params["turnId"] = u.TurnID
		}
		emitEvent(c.emit, "thread/tokenUsage/updated", params)
		return
	}
	if u.Kind == "session_info_update" {
		r.setTitleLocked(c, u.Text)
		return
	}
	if u.ToolCallID != "" {
		if !c.loading && c.active != "" && c.active == u.TurnID && u.Kind == "tool_call" {
			c.closeReasoningLocked(u.TurnID)
		}
		c.updateDiff(u)
		c.updateCommand(u)
		c.updateWeb(u)
		c.updateExplore(u)
		r.updateInvocationLocked(c, u)
		return
	}
	if c.loading {
		role := ""
		switch u.Kind {
		case "user_message_chunk":
			role = "user"
		case "agent_thought_chunk":
			role = "reasoning"
		case "agent_message_chunk":
			role = "assistant"
		}
		if role == "user" && u.URI != "" {
			a := replayAttachment(u.URI, u.MIME)
			if a != nil {
				if len(c.messages) == 0 || c.messages[len(c.messages)-1].Role != "user" {
					clear(c.replayCalls)
					clear(c.commandCalls)
					clear(c.webCalls)
					clear(c.exploreCalls)
					clear(c.diffCalls)
					c.messages = append(c.messages, message{ID: fmt.Sprintf("history-%d", len(c.messages)), Role: "user"})
				}
				c.messages[len(c.messages)-1].Attachments = append(c.messages[len(c.messages)-1].Attachments, *a)
			}
			return
		}
		if role != "" {
			splitForNativeID := false
			if role == "assistant" && len(c.messages) > 0 && c.messages[len(c.messages)-1].Role == "assistant" &&
				u.MessageID != "" && c.messages[len(c.messages)-1].NativeMessageID != "" &&
				c.messages[len(c.messages)-1].NativeMessageID != u.MessageID {
				splitForNativeID = true
			}
			if !splitForNativeID && len(c.messages) > 0 && c.messages[len(c.messages)-1].Role == role {
				last := &c.messages[len(c.messages)-1]
				if role == "reasoning" {
					last.Text = boundedReasoningAppend(last.Text, u.Text)
				} else {
					if role == "assistant" && u.MessageID != "" && last.NativeMessageID == "" {
						last.NativeMessageID = u.MessageID
					}
					last.Text += u.Text
				}
			} else {
				if role == "user" {
					clear(c.replayCalls)
					clear(c.diffCalls)
					clear(c.commandCalls)
					clear(c.webCalls)
					clear(c.exploreCalls)
				}
				text := u.Text
				status := ""
				if role == "reasoning" {
					if strings.TrimSpace(text) == "" {
						return
					}
					text = boundedReasoningAppend("", text)
					status = "completed"
				}
				m := message{ID: fmt.Sprintf("history-%d", len(c.messages)), Role: role, Text: text, Status: status}
				if role == "assistant" && u.MessageID != "" {
					m.NativeMessageID = u.MessageID
				}
				c.messages = append(c.messages, m)
			}
		}
		return
	}
	if c.active == "" || c.active != u.TurnID {
		return
	}
	if u.Kind == "agent_thought_chunk" {
		if u.Text == "" {
			return
		}
		item := fmt.Sprintf("reasoning-%s-%d", u.TurnID, c.segment)
		if c.reasoningOpen != item {
			if c.reasoningOpen != "" {
				c.closeReasoningLocked(u.TurnID)
				item = fmt.Sprintf("reasoning-%s-%d", u.TurnID, c.segment)
			}
			text := boundedReasoningAppend("", u.Text)
			c.messages = append(c.messages, message{ID: item, Role: "reasoning", Turn: u.TurnID, Status: "inProgress", Text: text})
			c.reasoningOpen = item
			emitEvent(c.emit, "item/started", map[string]any{
				"threadId": c.ID,
				"turnId":   u.TurnID,
				"item":     map[string]any{"id": item, "type": "reasoning", "summary": []string{}},
			})
			emitEvent(c.emit, "item/reasoning/summaryPartAdded", map[string]any{
				"threadId":     c.ID,
				"turnId":       u.TurnID,
				"itemId":       item,
				"summaryIndex": 0,
			})
			emitEvent(c.emit, "item/reasoning/summaryTextDelta", map[string]any{
				"threadId":     c.ID,
				"turnId":       u.TurnID,
				"itemId":       item,
				"summaryIndex": 0,
				"delta":        u.Text,
			})
			return
		}
		for i := len(c.messages) - 1; i >= 0; i-- {
			if c.messages[i].ID == item {
				c.messages[i].Text = boundedReasoningAppend(c.messages[i].Text, u.Text)
				break
			}
		}
		emitEvent(c.emit, "item/reasoning/summaryTextDelta", map[string]any{
			"threadId":     c.ID,
			"turnId":       u.TurnID,
			"itemId":       item,
			"summaryIndex": 0,
			"delta":        u.Text,
		})
		return
	}
	if u.Kind != "agent_message_chunk" {
		return
	}
	c.closeReasoningLocked(u.TurnID)
	item := fmt.Sprintf("assistant-%s-%d", u.TurnID, c.segment)
	index := len(c.messages) - 1
	for index >= 0 && c.messages[index].Role == "agent_activity" && c.messages[index].Turn == u.TurnID {
		index--
	}
	if index >= 0 && c.messages[index].ID == item {
		if u.MessageID != "" && c.messages[index].NativeMessageID != "" && c.messages[index].NativeMessageID != u.MessageID {
			c.segment++
			item = fmt.Sprintf("assistant-%s-%d", u.TurnID, c.segment)
			c.messages = append(c.messages, message{ID: item, Role: "assistant", Turn: u.TurnID, Text: u.Text, NativeMessageID: u.MessageID})
		} else {
			if u.MessageID != "" && c.messages[index].NativeMessageID == "" {
				c.messages[index].NativeMessageID = u.MessageID
			}
			c.messages[index].Text += u.Text
		}
	} else {
		c.messages = append(c.messages, message{ID: item, Role: "assistant", Turn: u.TurnID, Text: u.Text, NativeMessageID: u.MessageID})
	}
	deltaParams := map[string]any{"threadId": c.ID, "turnId": u.TurnID, "itemId": item, "delta": u.Text}
	if u.MessageID != "" {
		deltaParams["nativeMessageId"] = u.MessageID
	}
	emitEvent(c.emit, "item/agentMessage/delta", deltaParams)
}

func (r *Router) clearUsageLocked(c *chat) {
	if c.usage == nil {
		return
	}
	c.usage = nil
	emitEvent(c.emit, "thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": nil})
}

func (r *Router) flushUpdates(c *chat) {
	c.admitting = false
	queued := c.queued
	c.queued = nil
	c.queuedBytes = 0
	c.queueOverflow = false
	for _, u := range queued {
		r.updateLocked(c, u)
	}
	if c.finishPending != nil {
		outcome := *c.finishPending
		c.finishPending = nil
		if notify := r.finishLocked(c, c.active, outcome); notify != nil && !r.closing {
			r.quotaWG.Add(1)
			go func() {
				defer r.quotaWG.Done()
				notify()
			}()
		}
	}
}

func (c *chat) resetReplayLocked() {
	c.messages = nil
	c.calls = nil
	c.replayCalls = nil
	c.commandCalls = nil
	c.webCalls = nil
	c.exploreCalls = nil
	c.diffCalls = nil
	c.reasoningOpen = ""
}

func (r *Router) recordTranscriptStatLocked(c *chat, markTurnEnd bool) {
	if _, p := findTranscript(r.effectiveBrainDirsLocked(), c.Native); p != "" {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			c.transcriptSize = info.Size()
			c.transcriptModTime = info.ModTime()
		}
	}
	if markTurnEnd {
		c.lastModexTurnEnd = time.Now()
	}
}

func (r *Router) workspaceIdleLocked(ws string) bool {
	for _, ch := range r.chats {
		if ch.Workspace == ws && (ch.active != "" || ch.loading || ch.setting) {
			return false
		}
	}
	for _, p := range r.pending {
		if ch := r.chats[p.thread]; ch != nil && ch.Workspace == ws {
			return false
		}
		if p.client != nil && r.clients[ws] == p.client {
			return false
		}
	}
	return true
}

func (r *Router) transcriptChangedExternallyLocked(c *chat) bool {
	_, p := findTranscript(r.effectiveBrainDirsLocked(), c.Native)
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	changed := ((c.transcriptSize > 0 || !c.transcriptModTime.IsZero()) &&
		(info.Size() != c.transcriptSize || !info.ModTime().Equal(c.transcriptModTime))) ||
		(c.transcriptSize == 0 && c.transcriptModTime.IsZero() && info.Size() > 0)
	if !changed {
		return false
	}
	// Ignore Modex's own delayed post-turn disk flush.
	if !c.lastModexTurnEnd.IsZero() && !info.ModTime().After(c.lastModexTurnEnd.Add(2*time.Second)) {
		c.transcriptSize = info.Size()
		c.transcriptModTime = info.ModTime()
		return false
	}
	return true
}

func (r *Router) load(ctx context.Context, c *chat) (retClient *acp.Client, retErr error) {
	return r.loadWithOptions(ctx, c, true)
}

func (r *Router) loadWithOptions(ctx context.Context, c *chat, recycleStale bool) (retClient *acp.Client, retErr error) {
	var client *acp.Client
	var saved record
	var lw *loadWait
	for {
		var e error
		client, e = r.client(c.Workspace)
		if e != nil {
			return nil, e
		}
		r.mu.Lock()
		if c.Deleted {
			r.mu.Unlock()
			return nil, errors.New("Antigravity session not found")
		}
		if c.titleDirty {
			_ = r.saveLocked()
		}
		if c.setting {
			r.mu.Unlock()
			return nil, errors.New("session options are being updated")
		}
		isStale := r.staleClients[client] || r.binaryStaleClients[client]
		if !c.loading && isStale && r.workspaceIdleLocked(c.Workspace) && (recycleStale || r.binaryStaleClients[client] || !c.loaded || !client.SessionLoaded(c.Native)) {
			retired := r.retireLocked(c.Workspace, client)
			nativeID := c.Native
			r.mu.Unlock()
			if retired {
				if nativeID != "" {
					closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
					_ = client.CloseSession(closeCtx, nativeID)
					cancel()
				}
				client.Close()
			}
			continue
		}
		if c.loading {
			wait := c.loadWait
			r.mu.Unlock()
			if wait == nil {
				return nil, errors.New("session is loading")
			}
			select {
			case <-wait.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if wait.err != nil {
				return nil, wait.err
			}
			continue
		}
		if c.optionsDirty {
			if err := r.saveLocked(); err != nil {
				r.mu.Unlock()
				return nil, err
			}
		}
		if c.loaded && client.SessionLoaded(c.Native) {
			staleNeedsRecycle := (recycleStale && r.staleClients[client]) || r.binaryStaleClients[client]
			if !r.workspaceIdleLocked(c.Workspace) || (!r.transcriptChangedExternallyLocked(c) && !staleNeedsRecycle) {
				r.mu.Unlock()
				return client, nil
			}
			// Retire under lock so no sibling turn can attach to the retiring process.
			retired := r.retireLocked(c.Workspace, client)
			nativeID := c.Native
			r.mu.Unlock()
			if retired {
				if nativeID != "" {
					closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
					_ = client.CloseSession(closeCtx, nativeID)
					cancel()
				}
				client.Close()
			}
			continue
		}
		r.clearUsageLocked(c)
		c.usageModel = ""
		c.loaded = false
		c.loading = true
		lw = &loadWait{done: make(chan struct{})}
		c.loadWait = lw
		c.resetReplayLocked()
		saved = c.record
		r.mu.Unlock()
		break
	}
	ready := false
	defer func() {
		r.mu.Lock()
		lw.err = retErr
		c.loading = false
		if c.loadWait == lw {
			c.loadWait = nil
		}
		c.replayCalls = nil
		if ready {
			c.loaded = true
			r.recordTranscriptStatLocked(c, false)
			emitEvent(c.emit, "thread/options/updated", r.sessionOptionSnapshotLocked(c, client.Options(c.Native)))
		}
		close(lw.done)
		r.mu.Unlock()
	}()
	cursor := ""
	found := false
	for i := 0; i < 100; i++ {
		page, err := client.List(ctx, cursor)
		if err != nil {
			r.retire(c.Workspace, client)
			return nil, err
		}
		for _, s := range page.Sessions {
			if s.ID == c.Native {
				r.mu.Lock()
				if c.Name == saved.Name {
					r.setTitleLocked(c, s.Title)
				}
				r.mu.Unlock()
				found = true
				break
			}
		}
		if found || page.NextCursor == "" {
			break
		}
		if page.NextCursor == cursor {
			return nil, errors.New("invalid Antigravity session cursor")
		}
		cursor = page.NextCursor
	}
	if !found {
		return nil, errors.New("Antigravity session was not found in workspace")
	}
	if err := client.Load(ctx, c.Native); err != nil {
		r.retire(c.Workspace, client)
		return nil, err
	}
	if err := restoreOptions(ctx, client, saved); err != nil {
		r.retire(c.Workspace, client)
		return nil, errors.New("Antigravity could not restore chat options; refresh before sending")
	}
	if !saved.ModeRestoreRequired && saved.Mode != "" {
		if err := r.restoreMode(ctx, c, client, saved.Mode); err != nil {
			return nil, err
		}
	}
	activeModel := saved.Model
	for _, opt := range client.Options(saved.Native) {
		if opt.ID == modelOption && opt.CurrentValue != "" {
			activeModel = opt.CurrentValue
		}
	}
	if isOrchestratorModel(activeModel) {
		r.ensureOrchestratorCatalog(ctx, saved.Workspace, activeModel)
	}
	ready = true
	return client, nil
}
