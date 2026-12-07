package opencode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

const (
	subagentPrefix       = "oc-sub:"
	subagentTurnID       = "subagent"
	subagentWatchTTL     = 5 * time.Minute
	subagentActiveMaxTTL = 60 * time.Minute
	subagentMaxChildren  = 64
	subagentMaxSettled   = 512
)

type subagentRef struct {
	ID           string
	Native       string
	ParentID     string
	ParentNative string
	Workspace    string
	Source       string
}

type parentSubagentWatch struct {
	dir       string
	turnID    string
	createdAt time.Time
	updatedAt time.Time
}

type subagentStreamState struct {
	parentID         string
	dir              string
	label            string
	status           string
	updatedAt        time.Time
	turnStarted      bool
	completedEmitted bool
	emittedItems     map[string]string
}

func validSubagentNativeID(native string) bool {
	if native == "" || len(native) > 128 || native == "." || native == ".." || strings.Contains(native, "..") {
		return false
	}
	for i := 0; i < len(native); i++ {
		c := native[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return strings.TrimSpace(string(runes[:max-1])) + "…"
}

func subagentLabel(child session) string {
	title := strings.TrimSpace(child.Title)
	agent := strings.TrimSpace(child.Agent)
	switch {
	case title != "" && agent != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(agent)):
		return truncateRunes(agent+" · "+title, 96)
	case title != "":
		return truncateRunes(title, 96)
	case agent != "":
		return truncateRunes(agent, 96)
	default:
		return "OpenCode subagent"
	}
}

func subagentStatusAndAction(child session, parentActive bool) (status, action string) {
	if sessionExternallyBusy(child) {
		return "running", "started"
	}
	switch strings.ToLower(strings.TrimSpace(child.Outcome)) {
	case "succeeded", "completed":
		return "completed", "completed"
	case "failed", "error":
		return "errored", "completed"
	case "interrupted", "aborted", "canceled", "cancelled":
		return "interrupted", "interrupted"
	}
	if child.Time.Idle != nil && *child.Time.Idle > 0 {
		return "completed", "completed"
	}
	if parentActive {
		return "running", "started"
	}
	return "unknown", "completed"
}

func subagentActive(status string) bool {
	return status == "running" || status == "pendingInit"
}

func subagentTerminal(status string) bool {
	return status == "completed" || status == "errored" || status == "interrupted"
}

func subagentTurnStatus(status string) string {
	switch status {
	case "errored":
		return "failed"
	case "interrupted":
		return "interrupted"
	default:
		return "completed"
	}
}

func busyChildSessions(children []session, parentDir string) []session {
	if len(children) == 0 {
		return nil
	}
	var busy []session
	seen := make(map[string]bool, len(children))
	for _, child := range children {
		if len(busy) >= subagentMaxChildren {
			break
		}
		if !validSubagentNativeID(child.ID) || seen[child.ID] || (parentDir != "" && !sameWorkspaceDir(child.Location.Directory, parentDir)) {
			continue
		}
		seen[child.ID] = true
		if sessionExternallyBusy(child) {
			busy = append(busy, child)
		}
	}
	return busy
}

func busyChildIDs(children []session, parentDir string) []string {
	busy := busyChildSessions(children, parentDir)
	if len(busy) == 0 {
		return nil
	}
	ids := make([]string, 0, len(busy))
	for _, c := range busy {
		ids = append(ids, c.ID)
	}
	return ids
}

func subagentWaitTurnID(busyChildren []session) string {
	var earliest int64
	for _, child := range busyChildren {
		ts := child.Time.Created
		if child.Time.Busy != nil && *child.Time.Busy > 0 && (ts == 0 || *child.Time.Busy < ts) {
			ts = *child.Time.Busy
		}
		if ts > 0 && (earliest == 0 || ts < earliest) {
			earliest = ts
		}
	}
	if earliest > 0 {
		return fmt.Sprintf("oc-subwait:%d", earliest)
	}
	return "oc-subwait"
}

func projectSubagentHistoryEntries(children []session, parentDir string, parentActive bool, parentTurnID string) []map[string]any {
	if len(children) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, min(len(children), subagentMaxChildren))
	seen := make(map[string]bool, len(children))
	for _, child := range children {
		if len(out) >= subagentMaxChildren {
			break
		}
		if !validSubagentNativeID(child.ID) || seen[child.ID] || (parentDir != "" && !sameWorkspaceDir(child.Location.Directory, parentDir)) {
			continue
		}
		seen[child.ID] = true
		status, action := subagentStatusAndAction(child, parentActive)
		activityItem := map[string]any{
			"action": action,
			"targets": []map[string]any{{
				"id":       child.ID,
				"label":    subagentLabel(child),
				"status":   status,
				"openable": true,
			}},
		}
		if subagentActive(status) {
			activityItem["live"] = true
		}
		entry := map[string]any{
			"id":            subagentPrefix + child.ID + ":activity",
			"role":          "agent_activity",
			"activity_item": activityItem,
		}
		if parentTurnID != "" && subagentActive(status) {
			entry["turn_id"] = parentTurnID
		}
		out = append(out, entry)
	}
	return out
}

func stampSubagentTurnID(entries []map[string]any) {
	for _, entry := range entries {
		entry["turn_id"] = subagentTurnID
	}
}

func subagentEntrySignature(entry map[string]any) string {
	raw, _ := json.Marshal(entry)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func subagentLiveItem(entry map[string]any) (method string, item map[string]any) {
	id, _ := entry["id"].(string)
	role, _ := entry["role"].(string)
	text, _ := entry["text"].(string)
	if id == "" {
		return "", nil
	}
	switch role {
	case "user":
		return "item/completed", map[string]any{
			"id":      id,
			"type":    "userMessage",
			"content": []map[string]any{{"type": "text", "text": text}},
		}
	case "reasoning":
		return "item/completed", map[string]any{
			"id":      id,
			"type":    "reasoning",
			"summary": []string{text},
		}
	case "assistant":
		return "item/completed", map[string]any{
			"id":   id,
			"type": "agentMessage",
			"text": text,
		}
	case "command":
		cmd, _ := entry["command"].(string)
		cwd, _ := entry["cwd"].(string)
		status, _ := entry["status"].(string)
		if status == "" {
			status = "completed"
		}
		evMethod := "item/completed"
		if status == "inProgress" {
			evMethod = "item/started"
		}
		return evMethod, map[string]any{
			"id":               id,
			"type":             "commandExecution",
			"command":          cmd,
			"cwd":              cwd,
			"status":           status,
			"aggregatedOutput": text,
		}
	default:
		return "", nil
	}
}

// WatchParentSubagents registers a parent session for background child-session
// polling even after the parent turn completes or when reopening an in-flight chat.
func (s *Stream) WatchParentSubagents(parentID, dir, turnID string) {
	if s == nil || parentID == "" || dir == "" {
		return
	}
	s.subMu.Lock()
	if s.watchParents == nil {
		s.watchParents = map[string]parentSubagentWatch{}
	}
	prev, hadPrev := s.watchParents[parentID]
	if turnID == "" {
		turnID = prev.turnID
	}
	now := time.Now()
	createdAt := now
	if hadPrev && !prev.createdAt.IsZero() {
		createdAt = prev.createdAt
	}
	s.watchParents[parentID] = parentSubagentWatch{dir: dir, turnID: turnID, createdAt: createdAt, updatedAt: now}
	s.subMu.Unlock()
}

func (s *Stream) isWatchedParent(parentID string) bool {
	if s == nil || parentID == "" {
		return false
	}
	s.subMu.Lock()
	_, ok := s.watchParents[parentID]
	s.subMu.Unlock()
	return ok
}

// UnwatchParentSubagents removes any background subagent watch and active state
// for a deleted parent session.
func (s *Stream) UnwatchParentSubagents(parentID string) {
	if s == nil || parentID == "" {
		return
	}
	s.subMu.Lock()
	delete(s.watchParents, parentID)
	for cid, st := range s.subagents {
		if st.parentID == parentID {
			delete(s.subagents, cid)
		}
	}
	s.subMu.Unlock()
}

// UnwatchNative removes any native CLI watch for a deleted/dismissed session.
func (s *Stream) UnwatchNative(sessionID string) {
	if s == nil || sessionID == "" {
		return
	}
	s.nativeMu.Lock()
	delete(s.native, sessionID)
	s.nativeMu.Unlock()
}

func (s *Stream) reconcileActiveParentSubagents(ctx context.Context, sessionID string) {
	if s == nil || s.synth == nil || sessionID == "" {
		return
	}
	s.synth.mu.Lock()
	turn := s.synth.turns[sessionID]
	stillActive := turn != nil && !turn.completed
	turnID := ""
	turnDir := ""
	if turn != nil {
		turnID = turn.userID
		turnDir = turn.dir
	}
	s.synth.mu.Unlock()
	if turnDir == "" && s.client != nil {
		turnDir = s.client.cwd
	}
	s.reconcileSubagents(ctx, sessionID, turnDir, turnID, stillActive)
}

func (s *Stream) markSettledChildLocked(childID string) {
	if childID == "" {
		return
	}
	if s.settledChildren == nil {
		s.settledChildren = map[string]struct{}{}
	}
	if _, exists := s.settledChildren[childID]; exists {
		return
	}
	s.settledChildren[childID] = struct{}{}
	s.settledOrder = append(s.settledOrder, childID)
	for len(s.settledOrder) > subagentMaxSettled {
		evict := s.settledOrder[0]
		s.settledOrder = s.settledOrder[1:]
		delete(s.settledChildren, evict)
	}
}

func (s *Stream) clearSettledChildLocked(childID string) {
	if s.settledChildren == nil {
		return
	}
	delete(s.settledChildren, childID)
}

func (s *Stream) watchedParentsSnapshot() map[string]parentSubagentWatch {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if len(s.watchParents) == 0 {
		return nil
	}
	out := make(map[string]parentSubagentWatch, len(s.watchParents))
	for id, w := range s.watchParents {
		out[id] = w
	}
	return out
}

type pendingSubagentEvent struct {
	method string
	params map[string]any
}

func (s *Stream) reconcileSubagents(ctx context.Context, parentID, dir, parentTurnID string, parentActive bool) {
	if s == nil || s.client == nil || s.synth == nil || parentID == "" || dir == "" {
		return
	}
	now := time.Now()
	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	children, err := s.client.ListChildSessions(reqCtx, parentID)
	cancel()
	if err != nil {
		if !parentActive {
			s.pruneExpiredParentWatch(parentID, now)
		}
		return
	}

	activityTurnID := parentTurnID
	if activityTurnID == "" {
		activityTurnID = subagentTurnID
	}
	var events []pendingSubagentEvent
	type childToFetch struct {
		id     string
		status string
	}
	var toFetch []childToFetch

	s.subMu.Lock()
	if s.subagents == nil {
		s.subagents = map[string]*subagentStreamState{}
	}
	if s.watchParents == nil {
		s.watchParents = map[string]parentSubagentWatch{}
	}
	if parentActive {
		prev, hadPrev := s.watchParents[parentID]
		createdAt := now
		if hadPrev && !prev.createdAt.IsZero() && (prev.turnID == "" || parentTurnID == "" || prev.turnID == parentTurnID) {
			createdAt = prev.createdAt
		}
		s.watchParents[parentID] = parentSubagentWatch{dir: dir, turnID: parentTurnID, createdAt: createdAt, updatedAt: now}
	}

	count := 0
	for _, child := range children {
		if count >= subagentMaxChildren {
			break
		}
		if !validSubagentNativeID(child.ID) || !sameWorkspaceDir(child.Location.Directory, dir) {
			continue
		}
		count++
		label := subagentLabel(child)
		status, action := subagentStatusAndAction(child, parentActive)
		active := subagentActive(status)

		if !active {
			if _, settled := s.settledChildren[child.ID]; settled {
				continue
			}
		} else {
			s.clearSettledChildLocked(child.ID)
		}

		st := s.subagents[child.ID]
		isNew := st == nil
		if isNew && !active {
			// Child is already settled (e.g. completed <1s or abandoned unknown):
			// surface its status once on the parent and remember it as settled so
			// future turns never re-emit or replay historical children.
			s.markSettledChildLocked(child.ID)
			events = append(events, pendingSubagentEvent{
				method: "item/completed",
				params: map[string]any{
					"threadId": parentID,
					"turnId":   activityTurnID,
					"item": map[string]any{
						"id":     fmt.Sprintf("%s%s:%s", subagentPrefix, child.ID, status),
						"type":   "agentActivity",
						"action": action,
						"targets": []map[string]any{{
							"id":       child.ID,
							"label":    label,
							"status":   status,
							"openable": true,
						}},
					},
				},
			})
			continue
		}
		if isNew {
			st = &subagentStreamState{
				parentID:     parentID,
				dir:          dir,
				emittedItems: map[string]string{},
			}
			s.subagents[child.ID] = st
		}
		st.updatedAt = now
		if isNew || st.status != status || st.label != label {
			st.status = status
			st.label = label
			evMethod := "item/completed"
			if isNew && active {
				evMethod = "item/started"
			}
			events = append(events, pendingSubagentEvent{
				method: evMethod,
				params: map[string]any{
					"threadId": parentID,
					"turnId":   activityTurnID,
					"item": map[string]any{
						"id":     fmt.Sprintf("%s%s:%s", subagentPrefix, child.ID, status),
						"type":   "agentActivity",
						"action": action,
						"targets": []map[string]any{{
							"id":       child.ID,
							"label":    label,
							"status":   status,
							"openable": true,
						}},
					},
				},
			})
		}

		if active || (subagentTerminal(status) && !st.completedEmitted) {
			toFetch = append(toFetch, childToFetch{id: child.ID, status: status})
		} else if !active && !subagentTerminal(status) {
			// Transitioned from active to unknown without terminal outcome: stop polling.
			st.completedEmitted = true
			s.markSettledChildLocked(child.ID)
		}
	}
	s.subMu.Unlock()
	if parentActive && s.synth != nil {
		s.synth.NoteActiveChildren(parentID, busyChildIDs(children, dir))
	}

	for _, ev := range events {
		s.synth.emitEvent(ev.method, ev.params)
	}

	// Stream child transcript updates outside s.subMu.
	for _, target := range toFetch {
		if ctx.Err() != nil {
			return
		}
		mCtx, mCancel := context.WithTimeout(ctx, requestTimeout)
		page, err := s.client.ListMessagesPage(mCtx, target.id, 50, "desc", "")
		mCancel()
		if err != nil {
			continue
		}
		reverseMessages(page.Data)
		entries, _, _ := projectMessages(target.id, dir, page.Data)
		stampSubagentTurnID(entries)

		var childEvents []pendingSubagentEvent
		s.subMu.Lock()
		st := s.subagents[target.id]
		if st == nil {
			s.subMu.Unlock()
			continue
		}
		terminal := subagentTerminal(target.status)
		if !st.turnStarted && (subagentActive(target.status) || len(entries) > 0) {
			st.turnStarted = true
			childEvents = append(childEvents, pendingSubagentEvent{
				method: "turn/started",
				params: map[string]any{
					"threadId": target.id,
					"turn":     map[string]any{"id": subagentTurnID},
				},
			})
		}
		for _, entry := range entries {
			itemID, _ := entry["id"].(string)
			if itemID == "" {
				continue
			}
			sig := subagentEntrySignature(entry)
			if st.emittedItems[itemID] == sig {
				continue
			}
			evMethod, item := subagentLiveItem(entry)
			if evMethod == "" || item == nil {
				continue
			}
			st.emittedItems[itemID] = sig
			childEvents = append(childEvents, pendingSubagentEvent{
				method: evMethod,
				params: map[string]any{
					"threadId": target.id,
					"turnId":   subagentTurnID,
					"item":     item,
				},
			})
		}
		if terminal && !st.completedEmitted {
			st.completedEmitted = true
			s.markSettledChildLocked(target.id)
			if st.turnStarted {
				childEvents = append(childEvents, pendingSubagentEvent{
					method: "turn/completed",
					params: map[string]any{
						"threadId": target.id,
						"turn":     map[string]any{"id": subagentTurnID, "status": subagentTurnStatus(target.status)},
					},
				})
			}
		}
		s.subMu.Unlock()

		for _, ev := range childEvents {
			s.synth.emitEvent(ev.method, ev.params)
		}
	}

	// Prune finished parent watches only after child transcript streaming completes,
	// or once the background watch TTL expires.
	if !parentActive {
		s.pruneFinishedParentWatch(parentID, time.Now())
	}
}

func (s *Stream) pruneExpiredParentWatch(parentID string, now time.Time) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	pw, ok := s.watchParents[parentID]
	if !ok || now.Sub(pw.updatedAt) < subagentWatchTTL {
		return
	}
	delete(s.watchParents, parentID)
	for cid, st := range s.subagents {
		if st.parentID == parentID {
			delete(s.subagents, cid)
		}
	}
}

func (s *Stream) pruneFinishedParentWatch(parentID string, now time.Time) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	pw, ok := s.watchParents[parentID]
	anyPending := false
	for _, st := range s.subagents {
		if st.parentID != parentID {
			continue
		}
		if subagentActive(st.status) || (subagentTerminal(st.status) && !st.completedEmitted) {
			anyPending = true
			break
		}
	}
	if anyPending {
		if ok {
			createdAt := pw.createdAt
			if createdAt.IsZero() {
				createdAt = pw.updatedAt
			}
			if !createdAt.IsZero() && now.Sub(createdAt) >= subagentActiveMaxTTL {
				delete(s.watchParents, parentID)
				for cid, st := range s.subagents {
					if st.parentID == parentID {
						delete(s.subagents, cid)
					}
				}
				return
			}
			// Keep long-running subagent watches alive past the 5m idle TTL while active.
			pw.updatedAt = now
			if pw.createdAt.IsZero() {
				pw.createdAt = createdAt
			}
			s.watchParents[parentID] = pw
		}
		return
	}
	delete(s.watchParents, parentID)
	for cid, st := range s.subagents {
		if st.parentID == parentID {
			delete(s.subagents, cid)
		}
	}
}

func (r *Router) registerSubagent(chat registeredChat, childNative string) (subagentRef, bool) {
	if r.registry != nil {
		if _, exists := r.registry.get(chat.ID); !exists {
			return subagentRef{}, false
		}
	}
	ref := subagentRef{
		ID:           subagentPrefix + childNative,
		Native:       childNative,
		ParentID:     chat.ID,
		ParentNative: chat.Native,
		Workspace:    chat.Workspace,
		Source:       chat.Source,
	}
	r.mu.Lock()
	if r.subagents == nil {
		r.subagents = map[string]subagentRef{}
	}
	r.subagents[ref.ID] = ref
	r.mu.Unlock()
	return ref, true
}

func (r *Router) getSubagent(id string) (subagentRef, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ref, ok := r.subagents[id]
	return ref, ok
}

func (r *Router) findSubagentNative(workspace, native string) (subagentRef, bool) {
	return r.findSubagentNativeForSource(sourceManaged, workspace, native)
}

func (r *Router) findSubagentNativeForSource(source, workspace, native string) (subagentRef, bool) {
	if native == "" {
		return subagentRef{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ref, ok := r.subagents[subagentPrefix+native]; ok && ref.Workspace == workspace && ref.Source == source {
		return ref, true
	}
	return subagentRef{}, false
}

func (r *Router) pruneSubagentsForParent(parentID string) {
	r.mu.Lock()
	for id, ref := range r.subagents {
		if ref.ParentID == parentID {
			delete(r.subagents, id)
		}
	}
	r.mu.Unlock()
}

// rewriteSubagentTargets rewrites raw native child IDs inside agentActivity
// targets to workspace-scoped oc-sub:<native> IDs and registers them on Router.
// Returns true if any target is currently active (running / pendingInit).
func (r *Router) rewriteSubagentTargets(chat registeredChat, rawTargets any) bool {
	anyActive := false
	rewriteOne := func(target map[string]any) {
		native, _ := target["id"].(string)
		native = strings.TrimPrefix(native, subagentPrefix)
		if !validSubagentNativeID(native) {
			return
		}
		ref, ok := r.registerSubagent(chat, native)
		if !ok {
			return
		}
		target["id"] = ref.ID
		status, _ := target["status"].(string)
		if subagentActive(status) {
			anyActive = true
		}
	}
	switch targets := rawTargets.(type) {
	case []map[string]any:
		for _, t := range targets {
			rewriteOne(t)
		}
	case []any:
		for _, item := range targets {
			if t, ok := item.(map[string]any); ok {
				rewriteOne(t)
			}
		}
	}
	return anyActive
}

func (r *Router) subagentCandidateWorkspaces(suppliedWS string) []string {
	if suppliedWS != "" {
		return []string{suppliedWS}
	}
	seen := map[string]bool{}
	var out []string
	add := func(ws string) {
		if ws == "" {
			return
		}
		canonical, err := canonicalWorkspace(ws)
		if err != nil || seen[canonical] {
			return
		}
		seen[canonical] = true
		out = append(out, canonical)
	}
	if r.registry != nil {
		r.registry.mu.Lock()
		for _, chat := range r.registry.chats {
			if chat.Dismissed {
				continue
			}
			add(chat.Workspace)
		}
		r.registry.mu.Unlock()
	}
	add(r.cwd)
	return out
}

func (r *Router) handleSubagentRead(ctx context.Context, cmd bridge.Command, p map[string]json.RawMessage, id string, emit func(string, json.RawMessage)) (any, bool, error) {
	if cmd.Method != "threads/read" {
		return nil, true, errors.New("OpenCode subagent sessions are read-only")
	}
	native := strings.TrimPrefix(id, subagentPrefix)
	if !validSubagentNativeID(native) {
		return nil, true, errors.New("invalid OpenCode subagent id")
	}
	ref, ok := r.getSubagent(id)
	if ok && r.registry != nil {
		if _, exists := r.registry.get(ref.ParentID); !exists {
			r.mu.Lock()
			delete(r.subagents, id)
			r.mu.Unlock()
			ok = false
		}
	}
	var suppliedWS string
	if raw, has := p["workspace"]; has {
		if json.Unmarshal(raw, &suppliedWS) != nil {
			return nil, true, errors.New("invalid workspace")
		}
		canonical, err := canonicalWorkspace(suppliedWS)
		if err != nil {
			return nil, true, err
		}
		suppliedWS = canonical
	}
	if ok {
		if suppliedWS != "" && suppliedWS != ref.Workspace {
			return nil, true, errors.New("thread outside workspace")
		}
	} else {
		// Allow reopening cached oc-sub:<native> after host restart by verifying
		// the child session belongs to a registered Modex parent in an eligible workspace.
		candidates := r.subagentCandidateWorkspaces(suppliedWS)
		sources := []string{sourceManaged, sourceExternal}
		found := false
		for _, source := range sources {
			for _, workspace := range candidates {
				if r.registry == nil || !r.registry.hasSourceInWorkspace(source, workspace) {
					continue
				}
				w, err := r.workspaceFor(source, workspace)
				if err != nil {
					continue
				}
				child, err := w.client.ReadSession(ctx, native)
				if err != nil || child.ID != native || !sameWorkspaceDir(child.Location.Directory, workspace) || child.ParentID == "" {
					continue
				}
				parentChat, exists := r.findNativeForSource(source, workspace, child.ParentID)
				if !exists {
					continue
				}
				registered, okReg := r.registerSubagent(parentChat, native)
				if !okReg {
					continue
				}
				ref = registered
				found = true
				break
			}
			if found {
				break
			}
		}
		if !found {
			return nil, true, errors.New("OpenCode subagent session not found")
		}
	}

	w, err := r.workspaceFor(ref.Source, ref.Workspace)
	if err != nil {
		return nil, true, err
	}
	p["thread_id"], _ = json.Marshal(ref.Native)
	p["workspace"], _ = json.Marshal(ref.Workspace)
	delete(p, "agent")
	delete(p, "project_id")
	encoded, _ := json.Marshal(p)
	cmd.Params = encoded

	call := func(callCtx context.Context, method string, params any, callEmit func(string, json.RawMessage)) (json.RawMessage, error) {
		return w.client.Call(callCtx, method, params, callEmit)
	}
	value, err := handleEvents(ctx, ref.Workspace, cmd, call, nil, nil)
	if err != nil {
		return nil, true, err
	}
	result, ok := value.(map[string]any)
	if !ok {
		return nil, true, errors.New("invalid thread response")
	}
	thread, ok := result["thread"].(map[string]any)
	if !ok {
		return nil, true, errors.New("invalid thread response")
	}
	thread["id"] = ref.ID
	thread["agent"] = "opencode"
	delete(thread, "projectId")
	if active, _ := result["active_turn"].(bool); active && w.stream != nil {
		w.stream.WatchParentSubagents(ref.ParentNative, ref.Workspace, "")
	}
	return result, true, nil
}
