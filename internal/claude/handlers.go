package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/historycompact"
	"github.com/warmdev/modex/internal/hoststate"
)

func (r *Router) handleThreadStart(ctx context.Context, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	str := func(k string) string {
		var v string
		if raw, ok := p[k]; ok {
			_ = json.Unmarshal(raw, &v)
		}
		return v
	}
	standalone := false
	if raw, ok := p["standalone"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &standalone) != nil {
			return nil, true, errors.New("standalone must be boolean")
		}
	}
	ws := str("workspace")
	projectID := str("project_id")
	if standalone {
		if ws != "" || projectID != "" {
			return nil, true, errors.New("standalone cannot specify workspace or project_id")
		}
		dir, err := hoststate.StandaloneDir()
		if err != nil {
			return nil, true, err
		}
		ws = dir
	} else if ws == "" {
		ws = r.workspace
	}
	canonicalWS, err := canonicalPath(ws)
	if err != nil {
		return nil, true, errors.New("invalid workspace")
	}
	if st, err := os.Stat(canonicalWS); err != nil || !st.IsDir() {
		return nil, true, errors.New("workspace directory does not exist")
	}

	model := strings.TrimSpace(str("model"))
	if !validModelID(model) {
		return nil, true, errors.New("invalid model")
	}
	effort := strings.TrimSpace(str("effort"))
	if !validEffort(effort) {
		return nil, true, errors.New("invalid reasoning effort")
	}
	profile, ok := startPermissionModeToProfile(str("permission_mode"))
	if !ok {
		return nil, true, errors.New("invalid permission mode")
	}

	uuid, err := newUUIDv4()
	if err != nil {
		return nil, true, err
	}
	now := time.Now().Unix()
	c := &chat{
		chatRecord: chatRecord{
			ID:                prefix + uuid,
			Native:            uuid,
			Workspace:         canonicalWS,
			Project:           projectID,
			Projectless:       standalone,
			Model:             model,
			Effort:            effort,
			Mode:              "default",
			PermissionProfile: profile,
			CreatedAt:         now,
			UpdatedAt:         now,
		},
		emit: emit,
	}

	r.mu.Lock()
	r.chats[c.ID] = c
	if err := r.saveLocked(); err != nil {
		delete(r.chats, c.ID)
		r.mu.Unlock()
		return nil, true, err
	}
	res := r.sessionMapLocked(c)
	r.mu.Unlock()
	return res, true, nil
}

func (r *Router) syncTranscriptFromDisk(c *chat) {
	r.mu.Lock()
	if c.active != "" || c.starting {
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
		path = safeCandidateJSONL(r.resolveProjectsDir(), ws, sid)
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

	r.mu.Lock()
	defer r.mu.Unlock()
	if c.active != "" || c.starting {
		return
	}
	mergePreservedUserMetadata(c.messages, msgs)
	c.transcriptPath = path
	c.transcriptSize = info.Size()
	c.transcriptMod = info.ModTime()
	c.Persisted = true
	c.messages = msgs
	mergeHistoricalSubagentsLocked(c, subs)
	if usage != nil {
		setUsageFromHistoryLocked(c, usage)
	}
	if c.Model == "" && model != "" {
		c.Model = model
	}
	if c.Effort == "" && effort != "" {
		c.Effort = effort
	}
	if permMode != "" && c.Mode == "" {
		_, mode := claudePermissionModeToProfileAndMode(permMode)
		c.Mode = mode
	}
	if !c.CustomName && c.Name == "" {
		for _, m := range msgs {
			if m.Role == "user" {
				if title := titleFromPrompt(m.Text); title != "" {
					c.Name = title
					break
				}
			}
		}
	}
}

func mergePreservedUserMetadata(prev, next []message) {
	if len(prev) == 0 || len(next) == 0 {
		return
	}
	var prevUsers []message
	for _, m := range prev {
		if m.Role == "user" {
			prevUsers = append(prevUsers, m)
		}
	}
	if len(prevUsers) == 0 {
		return
	}
	pi := 0
	for i := range next {
		if next[i].Role != "user" {
			continue
		}
		targetText := strings.TrimSpace(next[i].Text)
		matchIdx := -1
		for j := pi; j < len(prevUsers); j++ {
			prevText := strings.TrimSpace(prevUsers[j].Text)
			hasAtt := len(prevUsers[j].Attachments) > 0
			filePrefixed := strings.HasPrefix(targetText, "Attached file ") || strings.HasPrefix(targetText, "Attached files on host ")
			if prevText == targetText ||
				(hasAtt && targetText == "") ||
				(hasAtt && filePrefixed && (prevText == "" || strings.HasSuffix(targetText, prevText))) {
				matchIdx = j
				break
			}
		}
		if matchIdx < 0 {
			continue
		}
		matched := prevUsers[matchIdx]
		pi = matchIdx + 1
		if len(next[i].Attachments) == 0 && len(matched.Attachments) > 0 {
			next[i].Attachments = append([]attachmentMeta(nil), matched.Attachments...)
		}
		if next[i].DurationMs == nil && matched.DurationMs != nil {
			d := *matched.DurationMs
			next[i].DurationMs = &d
		}
		if next[i].Notice == nil && matched.Notice != nil {
			n := *matched.Notice
			next[i].Notice = &n
		}
	}
}

func (r *Router) handleThreadRead(ctx context.Context, c *chat, p map[string]json.RawMessage) (any, bool, error) {
	include := false
	if raw, ok := p["include_turns"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &include) != nil {
			return nil, true, errors.New("include_turns must be boolean")
		}
	}
	if !include {
		r.mu.Lock()
		res := map[string]any{"thread": r.threadMapLocked(c)}
		r.mu.Unlock()
		return res, true, nil
	}

	limit := 0
	_, hasCursor := p["cursor"]
	if raw, ok := p["limit"]; ok {
		if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 50 {
			return nil, true, errors.New("history limit must be 1..50")
		}
	} else if hasCursor {
		return nil, true, errors.New("history cursor requires limit")
	}
	viewRaw, hasView := p["view"]
	idxRaw, hasIdx := p["include_prompt_index"]
	afterRaw, hasAfter := p["after_cursor"]
	view, includePromptIndex, afterCursor, err := historycompact.ParseReadOptions(viewRaw, idxRaw, afterRaw, hasView, hasIdx, hasAfter, hasCursor, limit > 0)
	if err != nil {
		return nil, true, err
	}
	var cursor string
	if raw, ok := p["cursor"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &cursor) != nil {
			return nil, true, errors.New("invalid history cursor")
		}
	}

	r.syncTranscriptFromDisk(c)

	r.mu.Lock()
	defer r.mu.Unlock()
	msgs := make([]message, 0, len(c.messages)+len(c.activeMsgs))
	msgs = append(msgs, c.messages...)
	if c.active != "" && len(c.activeMsgs) > 0 {
		msgs = append(msgs, c.activeMsgs...)
	}

	phase := execution.PhaseIdle
	if c.active != "" {
		phase = execution.PhaseWorking
		if r.hasPendingLocked(c.ID) {
			phase = execution.PhaseWaitingDecision
		} else {
			hasCoordPhase := false
			if r.coordinator != nil {
				if snap, ok := r.coordinator.Snapshot(c.ID); ok && snap.Phase != execution.PhaseIdle {
					phase = snap.Phase
					hasCoordPhase = true
				}
			}
			if !hasCoordPhase && c.waitingSubagents && r.hasRunningBackgroundSubagentLocked(c) {
				phase = execution.PhaseWaitingSubagents
			}
		}
	}

	compactItems := claudeMessagesToCompactItems(msgs)
	var revision string
	if limit > 0 {
		revision = historycompact.FastRevision("cc-history-v2", view, c.active != "", string(phase), compactItems, "")
	}

	var activeElapsedMs *int64
	if c.active != "" && !c.turnStartedAt.IsZero() {
		elapsed := time.Since(c.turnStartedAt).Milliseconds()
		if elapsed < 0 {
			elapsed = 0
		}
		activeElapsedMs = &elapsed
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Turn == c.active && msgs[i].Role == "user" {
				e := elapsed
				msgs[i].ElapsedMs = &e
				break
			}
		}
	}

	if view == "compact" {
		turns := historycompact.PartitionTurns(compactItems)
		startTurn, endTurn, nextCursor, nextAfterCursor, sliceErr := historycompact.SliceTurns(turns, len(msgs), limit, cursor, afterCursor)
		if sliceErr != nil {
			return nil, true, sliceErr
		}
		pageMsgs := compactClaudeTurns(msgs, compactItems, turns[startTurn:endTurn], c.active)
		if cursor == "" && afterCursor == "" && startTurn > 0 {
			if carried := carryOlderAgentActivities(msgs, turns[startTurn].Start); len(carried) > 0 {
				pageMsgs = append(carried, pageMsgs...)
			}
		}
		result := map[string]any{"thread": r.threadMapLocked(c), "messages": pageMsgs}
		execution.AnnotateReadResult(result, c.active != "", c.active, activeElapsedMs, phase)
		if limit > 0 {
			result["history_revision"] = revision
			result["next_cursor"] = nil
			result["after_cursor"] = nil
			if nextCursor != "" {
				result["next_cursor"] = nextCursor
				if anchor := historycompact.PromptAnchorBeforeTurn(turns, startTurn); anchor != nil {
					result["prompt_anchor"] = anchor
				}
			}
			if nextAfterCursor != "" {
				result["after_cursor"] = nextAfterCursor
			}
		}
		if includePromptIndex {
			result["prompt_index"] = historycompact.BuildPromptIndex(turns, historycompact.DefaultMaxPromptIndex)
		}
		return result, true, nil
	}

	end := len(msgs)
	if cursor != "" {
		n, e := strconv.Atoi(cursor)
		if e != nil || n < 0 || n > end {
			return nil, true, errors.New("invalid history cursor")
		}
		end = n
	}
	start := 0
	if limit > 0 && end > limit {
		start = end - limit
	}
	pageMsgs := cloneMessages(msgs[start:end])
	if cursor == "" && start > 0 {
		if carried := carryOlderAgentActivities(msgs, start); len(carried) > 0 {
			pageMsgs = append(carried, pageMsgs...)
		}
	}
	result := map[string]any{"thread": r.threadMapLocked(c), "messages": pageMsgs}
	execution.AnnotateReadResult(result, c.active != "", c.active, activeElapsedMs, phase)
	if limit > 0 {
		result["history_revision"] = revision
		result["next_cursor"] = nil
		if start > 0 {
			result["next_cursor"] = strconv.Itoa(start)
			if anchor := promptAnchorBefore(msgs, start, limit); anchor != nil {
				result["prompt_anchor"] = anchor
			}
		}
	}
	if includePromptIndex {
		turns := historycompact.PartitionTurns(compactItems)
		result["prompt_index"] = historycompact.BuildPromptIndex(turns, historycompact.DefaultMaxPromptIndex)
	}
	return result, true, nil
}

func (r *Router) handleThreadStatus(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	force := false
	if raw, ok := p["force_reload"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &force) != nil {
			return nil, true, errors.New("force_reload must be boolean")
		}
	}
	r.syncTranscriptFromDisk(c)

	r.mu.Lock()
	if emit != nil {
		c.emit = emit
	}
	var worker *Client
	if c.worker != nil && c.worker.client != nil && c.worker.client.Alive() && c.active == "" && !c.starting {
		worker = c.worker.client
	}
	staleProbe := force || c.usageProbeAt.IsZero() || time.Since(c.usageProbeAt) >= 30*time.Second
	model := c.Model
	needCtx := c.usage == nil || c.usage.Last.TotalTokens == 0 || force
	r.mu.Unlock()

	var (
		probedRL  *rateLimitsPayload
		probedTU  *tokenUsagePayload
		probedCtx *tokenUsagePayload
		didProbe  bool
	)
	if worker != nil && staleProbe {
		pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if rawUsage, err := worker.GetUsage(pctx); err == nil {
			probedRL, probedTU = parseUsageControlResponse(rawUsage, model)
			didProbe = true
		}
		if needCtx {
			if rawCtx, err := worker.GetContextUsage(pctx); err == nil {
				probedCtx = parseContextUsageControlResponse(rawCtx, model)
				didProbe = true
			}
		}
	}

	var (
		emitRL    *rateLimitsPayload
		emitUsage *tokenUsagePayload
		activeEm  func(string, json.RawMessage)
	)
	r.mu.Lock()
	if didProbe {
		c.usageProbeAt = time.Now()
		if probedRL != nil {
			c.rateLimits = probedRL
			emitRL = cloneRateLimits(c.rateLimits)
		}
		if probedTU != nil || probedCtx != nil {
			emitUsage = applyThreadStatusProbesLocked(c, probedTU, probedCtx)
		}
	}
	activeEm = c.emit
	res := map[string]any{
		"session":     r.sessionMapLocked(c),
		"token_usage": cloneTokenUsage(c.usage),
		"rate_limits": cloneRateLimits(c.rateLimits),
	}
	r.mu.Unlock()

	if emitUsage != nil {
		emitEvent(activeEm, "thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": emitUsage})
	}
	if emitRL != nil {
		emitEvent(activeEm, "account/rateLimits/updated", map[string]any{"rateLimits": emitRL})
	}
	return res, true, nil
}

func (r *Router) handleThreadMode(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	var mode, model, effort string
	if raw, ok := p["mode"]; !ok || json.Unmarshal(raw, &mode) != nil || (mode != "plan" && mode != "default") {
		return nil, true, errors.New("invalid mode")
	}
	if raw, ok := p["model"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &model) != nil || !validModelID(model) {
			return nil, true, errors.New("invalid model")
		}
	}
	if raw, ok := p["effort"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &effort) != nil || !validEffort(effort) {
			return nil, true, errors.New("invalid reasoning effort")
		}
	}

	r.mu.Lock()
	if c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID) {
		r.mu.Unlock()
		return nil, true, errors.New("cannot change mode while a turn or decision is active")
	}
	var worker *Client
	var targetPermMode string
	var needRespawn bool
	if c.worker != nil && c.worker.client.Alive() {
		worker = c.worker.client
		if effort != "" && effort != c.worker.effort {
			needRespawn = true
		}
	}
	if mode == "plan" {
		targetPermMode = "plan"
	} else if m, ok := profileToClaudePermissionMode(c.PermissionProfile); ok {
		targetPermMode = m
	} else {
		targetPermMode = "default"
	}
	r.mu.Unlock()

	if worker != nil && !needRespawn {
		if err := worker.SetPermissionMode(ctx, targetPermMode); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker.permMode = targetPermMode
			c.worker.lastUsed = time.Now()
		}
		r.mu.Unlock()
		if model != "" {
			if err := worker.SetModel(ctx, model); err != nil {
				return nil, true, err
			}
			r.mu.Lock()
			if c.worker != nil && c.worker.client == worker {
				c.worker.model = model
				c.worker.lastUsed = time.Now()
			}
			r.mu.Unlock()
		}
	} else if worker != nil && needRespawn {
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker = nil
		}
		r.mu.Unlock()
		worker.Close()
	}

	r.mu.Lock()
	if c.Deleted || c.active != "" || c.starting || c.nativeTerminal {
		r.mu.Unlock()
		return nil, true, errors.New("cannot change mode while a turn or decision is active")
	}
	c.Mode = mode
	if model != "" {
		c.Model = model
	}
	if effort != "" {
		c.Effort = effort
	}
	if err := r.saveLocked(); err != nil {
		r.mu.Unlock()
		return nil, true, err
	}
	sess := r.sessionMapLocked(c)
	settingsEvent := r.threadSettingsEventLocked(c)
	r.mu.Unlock()
	if emit != nil {
		emitEvent(emit, "thread/settings/updated", settingsEvent)
	}
	return sess, true, nil
}

func (r *Router) handleThreadPermissions(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	var selected string
	if raw, ok := p["profile"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &selected) != nil {
			return nil, true, errors.New("invalid permission profile")
		}
	}
	if selected == "" {
		return map[string]any{"profiles": builtinPermissionProfiles()}, true, nil
	}
	targetMode, ok := profileToClaudePermissionMode(selected)
	if !ok {
		return nil, true, errors.New("permission profile unavailable")
	}

	r.mu.Lock()
	if c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID) {
		r.mu.Unlock()
		return nil, true, errors.New("cannot change permissions while a turn or decision is active")
	}
	var worker *Client
	var needRespawn bool
	if c.worker != nil && c.worker.client.Alive() {
		worker = c.worker.client
		// Switching into bypassPermissions requires --allow-dangerously-skip-permissions at spawn.
		if targetMode == "bypassPermissions" && !c.worker.allowBypass {
			needRespawn = true
		}
	}
	applyLiveMode := c.Mode != "plan"
	r.mu.Unlock()

	if worker != nil && needRespawn {
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker = nil
		}
		r.mu.Unlock()
		worker.Close()
	} else if worker != nil && applyLiveMode {
		if err := worker.SetPermissionMode(ctx, targetMode); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker.permMode = targetMode
			c.worker.lastUsed = time.Now()
		}
		r.mu.Unlock()
	}

	r.mu.Lock()
	if c.Deleted || c.active != "" || c.starting || c.nativeTerminal {
		r.mu.Unlock()
		return nil, true, errors.New("cannot change permissions while a turn or decision is active")
	}
	c.PermissionProfile = selected
	if selected == ":read-only" {
		c.sessionAllowedMCPServers = nil
		c.sessionAllowedTools = nil
	}
	if err := r.saveLocked(); err != nil {
		r.mu.Unlock()
		return nil, true, err
	}
	sess := r.sessionMapLocked(c)
	settingsEvent := r.threadSettingsEventLocked(c)
	r.mu.Unlock()
	if emit != nil {
		emitEvent(emit, "thread/settings/updated", settingsEvent)
	}
	return sess, true, nil
}

func (r *Router) handleThreadCommands(ctx context.Context, c *chat, p map[string]json.RawMessage) (any, bool, error) {
	for k := range p {
		if k != "thread_id" && k != "workspace" {
			return nil, true, errors.New("unknown Claude Code command catalog parameter")
		}
	}
	info, err := r.getInitInfo(ctx, c.Workspace, false)
	if err != nil {
		return map[string]any{"thread_id": c.ID, "available": false, "commands": []commandCatalogEntry{}}, true, nil
	}
	entries := projectInitCommands(info.Commands)
	return map[string]any{"thread_id": c.ID, "available": true, "commands": entries}, true, nil
}

func (r *Router) handleLifecycle(ctx context.Context, c *chat, method string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	switch method {
	case "threads/rename":
		var name string
		if raw, ok := p["name"]; !ok || json.Unmarshal(raw, &name) != nil {
			return nil, true, errors.New("invalid thread name")
		}
		name = strings.TrimSpace(name)
		if name == "" || len(name) > 200 || strings.ContainsAny(name, "\r\n\x00") {
			return nil, true, errors.New("invalid thread name")
		}
		r.mu.Lock()
		c.Name = name
		c.CustomName = true
		c.UpdatedAt = time.Now().Unix()
		if err := r.saveLocked(); err != nil {
			r.mu.Unlock()
			return nil, true, err
		}
		res := map[string]any{"thread": r.threadMapLocked(c)}
		r.mu.Unlock()
		if emit != nil {
			emitEvent(emit, "thread/name/updated", map[string]any{"threadId": c.ID, "threadName": name})
		}
		return res, true, nil

	case "threads/archive", "threads/unarchive":
		archived := method == "threads/archive"
		r.mu.Lock()
		if archived && (c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID)) {
			r.mu.Unlock()
			return nil, true, errors.New("cannot archive an active Claude Code session")
		}
		c.Archived = archived
		c.UpdatedAt = time.Now().Unix()
		if err := r.saveLocked(); err != nil {
			r.mu.Unlock()
			return nil, true, err
		}
		res := map[string]any{"thread": r.threadMapLocked(c)}
		r.mu.Unlock()
		return res, true, nil

	case "threads/fork":
		r.mu.Lock()
		if c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID) {
			r.mu.Unlock()
			return nil, true, errors.New("cannot fork an active Claude Code session")
		}
		srcPath := c.transcriptPath
		srcNative := c.Native
		ws := c.Workspace
		orig := c.chatRecord
		r.mu.Unlock()

		if srcPath == "" {
			srcPath = safeCandidateJSONL(r.resolveProjectsDir(), ws, srcNative)
		}
		newID, err := newUUIDv4()
		if err != nil {
			return nil, true, err
		}
		dstPath := ""
		persisted := false
		if srcPath != "" {
			dstPath = filepath.Join(filepath.Dir(srcPath), newID+".jsonl")
			if err := copySessionJSONL(srcPath, dstPath, srcNative, newID); err != nil {
				return nil, true, err
			}
			persisted = true
		}
		now := time.Now().Unix()
		forkName := strings.TrimSpace(orig.Name)
		if forkName != "" {
			forkName = forkName + " (fork)"
		}
		forked := &chat{
			chatRecord: chatRecord{
				ID:                prefix + newID,
				Native:            newID,
				Workspace:         ws,
				Project:           orig.Project,
				Projectless:       orig.Projectless,
				Model:             orig.Model,
				Effort:            orig.Effort,
				Mode:              orig.Mode,
				PermissionProfile: orig.PermissionProfile,
				Name:              forkName,
				CustomName:        forkName != "",
				Persisted:         persisted,
				CreatedAt:         now,
				UpdatedAt:         now,
			},
			transcriptPath: dstPath,
			emit:           emit,
		}
		r.mu.Lock()
		r.chats[forked.ID] = forked
		if err := r.saveLocked(); err != nil {
			delete(r.chats, forked.ID)
			r.mu.Unlock()
			if dstPath != "" {
				_ = os.Remove(dstPath)
			}
			return nil, true, err
		}
		res := r.sessionMapLocked(forked)
		r.mu.Unlock()
		return res, true, nil

	case "threads/delete":
		var confirm bool
		if raw, ok := p["confirm"]; !ok || json.Unmarshal(raw, &confirm) != nil || !confirm {
			return nil, true, errors.New("delete requires explicit confirmation")
		}
		var toClose *Client
		r.mu.Lock()
		if c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID) {
			r.mu.Unlock()
			return nil, true, errors.New("cannot delete an active Claude Code session")
		}
		if c.worker != nil {
			toClose = c.worker.client
			c.worker = nil
		}
		path := c.transcriptPath
		ws := c.Workspace
		native := c.Native
		c.Deleted = true
		r.stopNativeTailLocked(c)
		if c.Goal != nil {
			c.Goal.Gen++
			c.Goal = nil
		}
		c.messages = nil
		delete(r.metas, native)
		if err := r.saveLocked(); err != nil {
			c.Deleted = false
			r.mu.Unlock()
			return nil, true, err
		}
		r.mu.Unlock()

		if toClose != nil {
			toClose.Close()
		}
		if path == "" {
			path = safeCandidateJSONL(r.resolveProjectsDir(), ws, native)
		}
		if path != "" {
			if dirInfo, derr := os.Lstat(filepath.Dir(path)); derr == nil && dirInfo.IsDir() && dirInfo.Mode()&os.ModeSymlink == 0 {
				if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
					_ = os.Remove(path)
				}
			}
		}
		return map[string]any{"deleted": true, "thread_id": c.ID}, true, nil
	}
	return nil, true, errors.New("unsupported lifecycle method")
}
