package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Synthesizer turns OpenCode SSE events and polling snapshots into the Codex
// event shapes Android already consumes. All methods are safe for concurrent
// use by the SSE reader and the command worker.
type Synthesizer struct {
	mu           sync.Mutex
	emit         func(method string, params json.RawMessage)
	defaultDir   string
	turns        map[string]*turnState
	starting     map[string]int
	lastUsage    map[string]tokenUsage
	lastTotal    map[string]tokenUsage
	inboxWaiters map[string][]chan string

	// OnTurnComplete drops pending decisions for a finished turn. It is set
	// before serving starts (single-threaded setup).
	OnTurnComplete func(sessionID, turnID string)
	// ContextWindow resolves the cached model context window for a session.
	ContextWindow func(sessionID string) int64
	// OnModelSelected records a session's updated provider/model pair.
	OnModelSelected func(sessionID, providerID, modelID string)
}

type turnState struct {
	sessionID      string
	userID         string
	dir            string
	startedAt      time.Time
	completedAt    time.Time
	interruptedAt  time.Time
	historyAnchor  string
	anchorBeforeID string

	assistantID        string
	assistantStarted   map[string]bool
	text               map[string]string
	finalText          map[string]string
	reasoning          map[string]map[int]string
	reasoningStarted   map[string]bool
	reasoningCompleted map[string]bool
	toolName           map[string]string
	toolsStarted       map[string]bool
	toolsCompleted     map[string]bool

	completed   bool
	failed      bool
	interrupted bool
}

func newTurnState(sessionID, userID, dir, anchorBeforeID string) *turnState {
	return &turnState{
		sessionID:          sessionID,
		userID:             userID,
		dir:                dir,
		startedAt:          time.Now(),
		historyAnchor:      userID,
		anchorBeforeID:     anchorBeforeID,
		assistantStarted:   map[string]bool{},
		text:               map[string]string{},
		finalText:          map[string]string{},
		reasoning:          map[string]map[int]string{},
		reasoningStarted:   map[string]bool{},
		reasoningCompleted: map[string]bool{},
		toolName:           map[string]string{},
		toolsStarted:       map[string]bool{},
		toolsCompleted:     map[string]bool{},
	}
}

func NewSynthesizer(defaultDir string, emit func(string, json.RawMessage)) *Synthesizer {
	if emit == nil {
		emit = func(string, json.RawMessage) {}
	}
	return &Synthesizer{
		emit:       emit,
		defaultDir: defaultDir,
		turns:      map[string]*turnState{},
		lastUsage:  map[string]tokenUsage{},
		lastTotal:  map[string]tokenUsage{},
	}
}

// StartTurn resets the session state and emits turn/started before any deltas.
func (s *Synthesizer) StartTurn(sessionID, userID, dir string) {
	s.StartTurnWithAnchor(sessionID, userID, dir, "")
}

// StartTurnWithAnchor starts a turn with an optional pre-command anchor message id
// used to locate the first delivered message when OpenCode executes a 204 command.
func (s *Synthesizer) StartTurnWithAnchor(sessionID, userID, dir, anchorBeforeID string) {
	if sessionID == "" || userID == "" {
		return
	}
	if dir == "" {
		dir = s.defaultDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turns[sessionID] = newTurnState(sessionID, userID, dir, anchorBeforeID)
	s.emitEvent("turn/started", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": userID}})
}

// StartTurnWithAnchorIfIdle atomically starts a turn only when no turn is
// currently active or starting for sessionID, preventing TOCTOU races with
// concurrent turn/start calls.
func (s *Synthesizer) StartTurnWithAnchorIfIdle(sessionID, userID, dir, anchorBeforeID string) bool {
	if sessionID == "" || userID == "" {
		return false
	}
	if dir == "" {
		dir = s.defaultDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.starting[sessionID] > 0 {
		return false
	}
	if cur := s.turns[sessionID]; cur != nil && !cur.completed {
		return false
	}
	s.turns[sessionID] = newTurnState(sessionID, userID, dir, anchorBeforeID)
	s.emitEvent("turn/started", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": userID}})
	return true
}

// WaitInbox registers a one-shot channel that receives the next SSE inboxID
// enqueued for sessionID (used to correlate POST /api/session/{id}/command).
func (s *Synthesizer) WaitInbox(sessionID string) (<-chan string, func()) {
	ch := make(chan string, 1)
	if s == nil || sessionID == "" {
		return ch, func() {}
	}
	s.mu.Lock()
	if s.inboxWaiters == nil {
		s.inboxWaiters = map[string][]chan string{}
	}
	s.inboxWaiters[sessionID] = append(s.inboxWaiters[sessionID], ch)
	s.mu.Unlock()
	cancel := func() {
		s.mu.Lock()
		waiters := s.inboxWaiters[sessionID]
		for i, w := range waiters {
			if w == ch {
				waiters = append(waiters[:i], waiters[i+1:]...)
				break
			}
		}
		if len(waiters) == 0 {
			delete(s.inboxWaiters, sessionID)
		} else {
			s.inboxWaiters[sessionID] = waiters
		}
		s.mu.Unlock()
	}
	return ch, cancel
}

// BeginStart reserves an in-flight turn/start for sessionID so a concurrent
// untracked turn/interrupt cannot race ahead and abort the newly starting turn.
// The returned release function is idempotent and must be deferred by the caller
// after StartTurnWithAnchor completes.
func (s *Synthesizer) BeginStart(sessionID string) func() {
	if s == nil || sessionID == "" {
		return func() {}
	}
	s.mu.Lock()
	if s.starting == nil {
		s.starting = map[string]int{}
	}
	s.starting[sessionID]++
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			if s.starting[sessionID] <= 1 {
				delete(s.starting, sessionID)
			} else {
				s.starting[sessionID]--
			}
			s.mu.Unlock()
		})
	}
}

// IsStarting reports whether a turn/start call is currently in-flight for sessionID.
func (s *Synthesizer) IsStarting(sessionID string) bool {
	if s == nil || sessionID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starting[sessionID] > 0
}

// MarkInterrupted records an accepted user interrupt so a subsequent idle
// event finishes the turn as interrupted even if execution.interrupted was
// missed on the stream.
func (s *Synthesizer) MarkInterrupted(sessionID, turnID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state := s.turns[sessionID]; state != nil && !state.completed && state.userID == turnID {
		state.interrupted = true
		if state.interruptedAt.IsZero() {
			state.interruptedAt = time.Now()
		}
	}
}

// CompleteIdleTurn closes a tracked turn when OpenCode's /interrupt and session
// status confirm no execution is running (e.g. a crashed/failed tool left no
// idle marker in history). When minAge > 0, it only closes turns older than
// minAge (guarding stale DB timestamps without cutting off a brand-new turn).
// Returns false only when the target turn remains active because it is still
// inside the minAge startup grace window.
func (s *Synthesizer) CompleteIdleTurn(sessionID, turnID string, minAge time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil || state.completed || state.userID != turnID {
		return true
	}
	if minAge > 0 && time.Since(state.startedAt) < minAge {
		return false
	}
	status := "completed"
	if state.interrupted {
		status = "interrupted"
	} else if state.failed {
		status = "failed"
	}
	s.complete(state, status)
	return true
}

// CompleteUntrackedTurn records a terminal state for a session the current
// process did not start (e.g. a post-restart active/crashed turn recovered via
// turn/interrupt), emits turn/completed, and drops pending decisions. Returns
// false if a turn is already tracked or starting for sessionID.
func (s *Synthesizer) CompleteUntrackedTurn(sessionID, turnID, status string) bool {
	if sessionID == "" || turnID == "" {
		return false
	}
	if status == "" {
		status = "completed"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turns[sessionID] != nil || s.starting[sessionID] > 0 {
		return false
	}
	state := newTurnState(sessionID, turnID, s.defaultDir, "")
	state.completed = true
	state.completedAt = time.Now()
	state.interrupted = status == "interrupted"
	state.failed = status == "failed"
	s.turns[sessionID] = state
	s.emitEvent("turn/completed", map[string]any{
		"threadId": sessionID,
		"turn":     map[string]any{"id": turnID, "status": status},
	})
	if s.OnTurnComplete != nil {
		s.OnTurnComplete(sessionID, turnID)
	}
	return true
}

// InterruptTurn validates turn identity, forwards POST /api/session/{id}/interrupt,
// and reconciles both tracked and post-restart untracked turns cleanly.
func InterruptTurn(ctx context.Context, client *Client, synth *Synthesizer, sessionID, expected string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
	if expected == "" {
		return nil, errors.New("turn is no longer active")
	}
	untracked := false
	active, ok := synth.ActiveTurn(sessionID)
	if ok {
		if active != expected {
			return nil, errors.New("turn is no longer active")
		}
	} else if active != "" {
		return nil, errors.New("turn is no longer active")
	} else {
		if synth.IsStarting(sessionID) {
			return nil, errors.New("turn is no longer active")
		}
		page, err := client.ListMessagesPage(ctx, sessionID, 20, "desc", "")
		if err != nil {
			return nil, errors.New("cannot verify OpenCode session state")
		}
		if latest := latestUserTurnIDDesc(page.Data); latest != "" {
			if latest != expected {
				return nil, errors.New("turn is no longer active")
			}
		} else if len(page.Data) == 0 {
			sess, readErr := client.ReadSession(ctx, sessionID)
			if readErr != nil || !sessionExternallyBusy(sess) {
				return nil, errors.New("turn is no longer active")
			}
		}
		if curID, curActive := synth.ActiveTurn(sessionID); curActive || curID != "" || synth.IsStarting(sessionID) {
			return nil, errors.New("turn is no longer active")
		}
		untracked = true
	}
	raw, err := client.Call(ctx, "turn/interrupt", params, emit)
	if err != nil {
		return nil, err
	}
	var v struct {
		Interrupted bool `json:"interrupted"`
	}
	if json.Unmarshal(raw, &v) == nil {
		if untracked {
			status := "completed"
			if v.Interrupted {
				status = "interrupted"
			}
			if !synth.CompleteUntrackedTurn(sessionID, expected, status) {
				return nil, errors.New("turn is no longer active")
			}
		} else if v.Interrupted {
			synth.MarkInterrupted(sessionID, expected)
		} else if sess, readErr := client.ReadSession(ctx, sessionID); readErr == nil && !sessionExternallyBusy(sess) {
			synth.CompleteIdleTurn(sessionID, expected, 0)
		} else if !synth.CompleteIdleTurn(sessionID, expected, 3*time.Second) {
			// Return a transient error (not matching "no longer active") so
			// Android unlocks its Stop button and allows retrying.
			return nil, errors.New("turn is still starting; retry stop")
		}
	}
	return raw, nil
}

func latestUserTurnIDDesc(messages []message) string {
	for _, m := range messages {
		if m.Type == "user" || m.Type == "synthetic" {
			if m.Metadata.TurnID != "" {
				return m.Metadata.TurnID
			}
			if m.ID != "" {
				return m.ID
			}
		}
	}
	return ""
}

// UnsupportedInput fails a turn visibly when OpenCode asks for a UI this
// slice cannot render. The caller supplies fixed text; no form data is used.
func (s *Synthesizer) UnsupportedInput(sessionID, message string) {
	if message == "" {
		message = "OpenCode is waiting for an input form that this Modex build cannot display. Resolve it on the computer and retry."
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil {
		notice := map[string]any{"category": "unsupported_input", "message": message, "retrying": false}
		s.emitEvent("error", map[string]any{
			"threadId":  sessionID,
			"turnId":    "",
			"willRetry": false,
			"notice":    notice,
			"error":     map[string]string{"message": message},
		})
		return
	}
	if state.completed {
		return
	}
	s.completeWithNotice(state, "failed", "unsupported_input", message)
}

// TurnID returns the user message id of the session's current/last turn so
// permission decisions can carry the Codex turn id.
func (s *Synthesizer) TurnID(sessionID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state := s.turns[sessionID]; state != nil {
		return state.userID
	}
	return ""
}

// ActiveTurn returns the latest turn identity for a session and whether it is running.
func (s *Synthesizer) ActiveTurn(sessionID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil {
		return "", false
	}
	return state.userID, !state.completed
}

// CompletedAt returns when the session's latest tracked turn completed, or the zero time.
func (s *Synthesizer) CompletedAt(sessionID string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state := s.turns[sessionID]; state != nil && state.completed {
		return state.completedAt
	}
	return time.Time{}
}

// ActiveTurnElapsedMs returns elapsed milliseconds for a tracked running turn.
func (s *Synthesizer) ActiveTurnElapsedMs(sessionID string) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil || state.completed || state.startedAt.IsZero() {
		return 0, false
	}
	elapsed := time.Since(state.startedAt).Milliseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	return elapsed, true
}

// ActiveSessions reports the sessions that still need reconciliation.
func (s *Synthesizer) ActiveSessions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var active []string
	for id, state := range s.turns {
		if !state.completed {
			active = append(active, id)
		}
	}
	sort.Strings(active)
	return active
}

type eventData struct {
	SessionID          string          `json:"sessionID"`
	AssistantMessageID string          `json:"assistantMessageID"`
	MessageID          string          `json:"messageID"`
	Part               json.RawMessage `json:"part"`
	Ordinal            int             `json:"ordinal"`
	Delta              string          `json:"delta"`
	Text               string          `json:"text"`
	ID                 string          `json:"id"`
	InboxID            string          `json:"inboxID"`
	Name               string          `json:"name"`
	Agent              string          `json:"agent"`
	Tokens             *tokenUsage     `json:"tokens"`
	Model              *struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
		Variant    string `json:"variant"`
	} `json:"model"`
	Content []toolContent   `json:"content"`
	Error   json.RawMessage `json:"error"`
	Outcome string          `json:"outcome"`
}

// Handle applies one SSE event. Both v2 (type/data) and v1 (message.part.*)
// names are accepted; v2 is what OpenCode 2.4.x emits.
func (s *Synthesizer) Handle(typ string, properties json.RawMessage) {
	var data eventData
	if len(properties) > 0 && string(properties) != "null" {
		_ = json.Unmarshal(properties, &data)
	}
	if s.handleSessionMetadataEvent(typ, data) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.stateFor(data)
	if state == nil || state.completed && !isLateToolEvent(typ) {
		return
	}
	switch typ {
	case "session.execution.started":
		// turn/started is emitted by StartTurn once the prompt is accepted.
	case "session.text.started":
		// Defer the agentMessage item until text actually arrives so an empty
		// or tool-only turn does not render an empty "Codex" bubble.
		s.noteAssistant(state, data.AssistantMessageID)
	case "session.text.delta":
		s.ensureAssistantItem(state, data.AssistantMessageID)
		s.appendText(state, data.AssistantMessageID, data.Delta)
	case "session.text.ended":
		s.ensureAssistantItem(state, data.AssistantMessageID)
		s.finishText(state, data.AssistantMessageID, data.Text)
	case "session.reasoning.started":
		s.noteAssistant(state, data.AssistantMessageID)
		if state.reasoning[data.AssistantMessageID] == nil {
			state.reasoning[data.AssistantMessageID] = map[int]string{}
		}
		// Track the started section even before its first delta so turn
		// completion can finalize it.
		if _, ok := state.reasoning[data.AssistantMessageID][data.Ordinal]; !ok {
			state.reasoning[data.AssistantMessageID][data.Ordinal] = ""
		}
	case "session.reasoning.delta":
		s.noteAssistant(state, data.AssistantMessageID)
		s.appendReasoning(state, data.AssistantMessageID, data.Ordinal, data.Delta)
	case "session.reasoning.ended":
		s.noteAssistant(state, data.AssistantMessageID)
		s.finishReasoning(state, data.AssistantMessageID, data.Ordinal, data.Text)
		s.completeReasoning(state, data.AssistantMessageID, data.Ordinal)
	case "session.tool.input.started":
		s.noteAssistant(state, data.AssistantMessageID)
		if data.ID != "" && data.Name != "" {
			state.toolName[data.ID] = data.Name
		}
		s.ensureToolStarted(state, data.ID, data.Name)
	case "session.tool.called":
		s.noteAssistant(state, data.AssistantMessageID)
		name := state.toolName[data.ID]
		if name == "" {
			name = "tool"
		}
		s.ensureToolStarted(state, data.ID, name)
	case "session.tool.success":
		s.noteAssistant(state, data.AssistantMessageID)
		s.completeTool(state, data.ID, joinToolContent(data.Content), "completed")
	case "session.tool.failed":
		s.noteAssistant(state, data.AssistantMessageID)
		s.completeTool(state, data.ID, joinToolContent(data.Content), "failed")
	case "session.execution.succeeded":
		s.complete(state, "completed")
	case "session.execution.interrupted":
		s.complete(state, "interrupted")
	case "session.execution.failed":
		state.failed = true
		s.complete(state, "failed")
	case "session.step.started":
		// A retry starts a fresh step; a prior step failure is no longer terminal.
		state.failed = false
	case "session.step.failed":
		// A step may retry; wait for execution.failed or idle to finish.
		state.failed = true
	case "session.idle":
		switch {
		case state.failed:
			s.complete(state, "failed")
		case state.interrupted:
			s.complete(state, "interrupted")
		default:
			s.complete(state, "completed")
		}
	case "session.error":
		state.failed = true
		s.complete(state, "failed")
	case "message.part.updated":
		s.handleLegacyPart(state, data)
	case "message.updated":
		s.handleLegacyMessage(state, properties)
	case "session.updated":
		s.handleLegacySession(state, properties)
	case "session.compaction.started", "session.compaction.failed",
		"session.compacted", "permission.asked", "permission.replied", "permission.updated",
		"file.edited", "session.status", "message.part.removed",
		"session.tool.input.delta", "session.tool.input.ended", "session.tool.progress":
		// Tool input deltas are not output; permissions land in M4.
	}
}

func (s *Synthesizer) handleSessionMetadataEvent(typ string, data eventData) bool {
	sid := data.SessionID
	switch typ {
	case "session.agent.selected":
		if sid != "" && validPrimaryAgentID(data.Agent) {
			s.emitEvent("thread/settings/updated", map[string]any{
				"threadId": sid,
				"threadSettings": map[string]any{
					"collaborationMode": map[string]string{"mode": strings.TrimSpace(data.Agent)},
				},
			})
		}
		return true
	case "session.model.selected":
		if sid != "" && data.Model != nil && data.Model.ID != "" {
			if s.OnModelSelected != nil {
				s.OnModelSelected(sid, data.Model.ProviderID, data.Model.ID)
			}
			settings := map[string]any{
				"model": modelChoiceID(data.Model.ProviderID, data.Model.ID),
			}
			if variant := reportedEffort(data.Model.Variant); variant != "" {
				settings["effort"] = variant
			} else {
				settings["effort"] = nil
			}
			s.emitEvent("thread/settings/updated", map[string]any{
				"threadId":       sid,
				"threadSettings": settings,
			})
		}
		return true
	case "session.step.ended":
		if sid != "" && data.Tokens != nil && data.Tokens.totalTokens() > 0 {
			var totalCopy *tokenUsage
			s.mu.Lock()
			if s.lastUsage == nil {
				s.lastUsage = map[string]tokenUsage{}
			}
			s.lastUsage[sid] = *data.Tokens
			if prevTotal, ok := s.lastTotal[sid]; ok && prevTotal.totalTokens() > 0 {
				v := prevTotal
				totalCopy = &v
			}
			s.mu.Unlock()
			var ctxWindow int64
			if s.ContextWindow != nil {
				ctxWindow = s.ContextWindow(sid)
			}
			if usage := projectTokenUsage(data.Tokens, totalCopy, ctxWindow); usage != nil {
				s.emitEvent("thread/tokenUsage/updated", map[string]any{
					"threadId":   sid,
					"tokenUsage": usage,
				})
			}
		}
		return true
	case "session.usage.updated":
		if sid != "" && data.Tokens != nil && data.Tokens.totalTokens() > 0 {
			var lastCopy *tokenUsage
			s.mu.Lock()
			if s.lastTotal == nil {
				s.lastTotal = map[string]tokenUsage{}
			}
			s.lastTotal[sid] = *data.Tokens
			if prevLast, ok := s.lastUsage[sid]; ok && prevLast.totalTokens() > 0 {
				v := prevLast
				lastCopy = &v
			}
			s.mu.Unlock()
			var ctxWindow int64
			if s.ContextWindow != nil {
				ctxWindow = s.ContextWindow(sid)
			}
			if usage := projectTokenUsage(lastCopy, data.Tokens, ctxWindow); usage != nil {
				s.emitEvent("thread/tokenUsage/updated", map[string]any{
					"threadId":   sid,
					"tokenUsage": usage,
				})
			}
		}
		return true
	case "session.inbox.enqueued", "session.inbox.delivered":
		if sid != "" && data.InboxID != "" {
			s.mu.Lock()
			if typ == "session.inbox.enqueued" {
				if waiters := s.inboxWaiters[sid]; len(waiters) > 0 {
					for _, ch := range waiters {
						select {
						case ch <- data.InboxID:
						default:
						}
					}
					delete(s.inboxWaiters, sid)
				}
			}
			if st := s.turns[sid]; st != nil && !st.completed && strings.HasPrefix(st.historyAnchor, "oc-cmd:") {
				st.historyAnchor = data.InboxID
			}
			s.mu.Unlock()
		}
		return true
	case "session.compaction.ended":
		if sid != "" {
			s.mu.Lock()
			delete(s.lastUsage, sid)
			s.mu.Unlock()
			s.emitEvent("thread/tokenUsage/updated", map[string]any{
				"threadId":   sid,
				"tokenUsage": nil,
			})
		}
		return true
	default:
		return false
	}
}

// Reconcile fills in terminal state and parts missed by a dropped SSE stream.
// It is idempotent: existing items/outputs are never emitted twice.
func (s *Synthesizer) Reconcile(session session, messages []message) {
	_ = s.reconcile(session, messages, nil)
}

func (s *Synthesizer) reconcile(session session, messages []message, expected *turnState) bool {
	var emitUsage bool
	var needsWakeCheck bool
	var lastSnap, totalSnap *tokenUsage
	s.mu.Lock()
	state := s.turns[session.ID]
	if state == nil || state.completed || state.userID == "" || expected != nil && state != expected {
		s.mu.Unlock()
		return false
	}
	start := -1
	if strings.HasPrefix(state.historyAnchor, "oc-cmd:") || strings.HasPrefix(state.historyAnchor, "oc-wake:") {
		if state.anchorBeforeID == "" {
			if len(messages) > 0 {
				start = 0
			}
		} else {
			for i, item := range messages {
				if item.ID == state.anchorBeforeID {
					if i+1 < len(messages) {
						start = i + 1
					}
					break
				}
			}
		}
		if start >= 0 && messages[start].ID != "" {
			state.historyAnchor = messages[start].ID
		}
	} else {
		for i, item := range messages {
			if item.ID == state.historyAnchor {
				start = i
				break
			}
		}
	}
	if start < 0 {
		// If a slow 204 command or autonomous wake-up was transiently busy without ever creating a message,
		// complete it once OpenCode reports idle past a short grace window so Android never spins forever.
		if (strings.HasPrefix(state.historyAnchor, "oc-cmd:") || strings.HasPrefix(state.historyAnchor, "oc-wake:")) && !sessionExternallyBusy(session) && time.Since(state.startedAt) > 3*time.Second {
			s.complete(state, "completed")
		}
		s.mu.Unlock()
		return false
	}
	anchorCreated := messages[start].Time.Created
	sawIdle := false
	idleIdx := -1
	idleOutcome := ""
	for i, item := range messages[start:] {
		if item.Type == "idle" {
			sawIdle = true
			idleIdx = start + i
			idleOutcome = item.Outcome
			break
		}
		if item.ID != "" {
			state.historyAnchor = item.ID
		}
		if item.Type != "assistant" {
			continue
		}
		s.noteAssistant(state, item.ID)
		if text := assistantText(item); text != "" {
			s.finishText(state, item.ID, text)
		}
		ordinal := 0
		for _, part := range item.Content {
			switch part.Type {
			case "reasoning":
				s.finishReasoning(state, item.ID, ordinal, part.Text)
				ordinal++
			case "tool":
				call := part.toolCall()
				id := call.CallID
				if id == "" {
					id = call.ID
				}
				name := call.Tool
				if name == "" {
					name = call.Name
				}
				s.ensureToolStarted(state, id, name)
				status := toolStatus(call.State.Status)
				if status == "completed" || status == "failed" {
					s.completeTool(state, id, toolOutput(call), status)
				}
			}
		}
		if messageFailed(item) {
			state.failed = true
		}
	}
	if latest := latestContextTokens(messages[start:]); latest != nil {
		if s.lastUsage == nil {
			s.lastUsage = map[string]tokenUsage{}
		}
		if prev, ok := s.lastUsage[session.ID]; !ok || prev != *latest {
			s.lastUsage[session.ID] = *latest
			emitUsage = true
		}
		v := *latest
		lastSnap = &v
	} else if prev, ok := s.lastUsage[session.ID]; ok && prev.totalTokens() > 0 {
		v := prev
		lastSnap = &v
	}
	if session.Tokens != nil && session.Tokens.totalTokens() > 0 {
		if s.lastTotal == nil {
			s.lastTotal = map[string]tokenUsage{}
		}
		if prev, ok := s.lastTotal[session.ID]; !ok || prev != *session.Tokens {
			s.lastTotal[session.ID] = *session.Tokens
			emitUsage = true
		}
		v := *session.Tokens
		totalSnap = &v
	} else if prev, ok := s.lastTotal[session.ID]; ok && prev.totalTokens() > 0 {
		v := prev
		totalSnap = &v
	}
	if sawIdle {
		s.complete(state, reconcileTerminalStatus(state, idleOutcome))
		if sessionExternallyBusy(session) || (idleIdx >= 0 && idleIdx+1 < len(messages)) {
			// A fast autonomous wake-up (e.g. subagent callback) already started
			// before our 1s poll tick observed idle_1; record the idle timestamp
			// (when available) as completedAt so the wake check recognizes the new
			// busy cycle instead of comparing against the delayed poll clock.
			if session.Time.Idle != nil && *session.Time.Idle > 0 {
				state.completedAt = time.UnixMilli(*session.Time.Idle)
			} else {
				state.completedAt = time.Time{}
			}
			needsWakeCheck = true
		}
	} else if !sessionExternallyBusy(session) {
		if session.Time.Idle != nil && *session.Time.Idle > 0 && anchorCreated > 0 && *session.Time.Idle >= anchorCreated {
			s.complete(state, reconcileTerminalStatus(state, session.Outcome))
		} else if state.interrupted && !state.interruptedAt.IsZero() && time.Since(state.interruptedAt) >= 2*time.Second {
			s.complete(state, "interrupted")
		}
	}
	s.mu.Unlock()
	if emitUsage {
		var ctxWindow int64
		if s.ContextWindow != nil {
			ctxWindow = s.ContextWindow(session.ID)
		}
		if usage := projectTokenUsage(lastSnap, totalSnap, ctxWindow); usage != nil {
			s.emitEvent("thread/tokenUsage/updated", map[string]any{
				"threadId":   session.ID,
				"tokenUsage": usage,
			})
		}
	}
	return needsWakeCheck
}

func reconcileTerminalStatus(state *turnState, outcome string) string {
	switch outcome {
	case "failed", "error":
		return "failed"
	case "interrupted", "aborted", "canceled":
		return "interrupted"
	case "":
		if state.interrupted {
			return "interrupted"
		}
		if state.failed {
			return "failed"
		}
		return "completed"
	default:
		if state.interrupted {
			return "interrupted"
		}
		return "completed"
	}
}

func (s *Synthesizer) stateFor(data eventData) *turnState {
	sessionID := data.SessionID
	if sessionID == "" && len(data.Part) > 0 {
		var part struct {
			SessionID string `json:"sessionID"`
		}
		_ = json.Unmarshal(data.Part, &part)
		sessionID = part.SessionID
	}
	return s.turns[sessionID]
}

func (s *Synthesizer) emitEvent(method string, params any) {
	raw, err := json.Marshal(params)
	if err != nil {
		return
	}
	s.emit(method, raw)
}

// noteAssistant records the assistant message without creating a visible
// agentMessage item. Tool-only and reasoning-only turns must not emit an empty
// "Codex" bubble.
func (s *Synthesizer) noteAssistant(state *turnState, messageID string) {
	if messageID != "" {
		state.assistantID = messageID
	}
}

func (s *Synthesizer) ensureAssistantItem(state *turnState, messageID string) {
	if messageID == "" {
		return
	}
	s.noteAssistant(state, messageID)
	if state.assistantStarted[messageID] {
		return
	}
	state.assistantStarted[messageID] = true
	s.emitEvent("item/started", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item":     map[string]any{"id": messageID, "type": "agentMessage"},
	})
}

func (s *Synthesizer) appendText(state *turnState, messageID, delta string) {
	if messageID == "" || delta == "" {
		return
	}
	s.ensureAssistantItem(state, messageID)
	state.text[messageID] += delta
	s.emitEvent("item/agentMessage/delta", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"itemId":   messageID,
		"delta":    delta,
	})
}

func (s *Synthesizer) finishText(state *turnState, messageID, full string) {
	if messageID == "" || full == "" {
		return
	}
	s.ensureAssistantItem(state, messageID)
	state.finalText[messageID] = full
	emitted := state.text[messageID]
	switch {
	case full == emitted:
		return
	case strings.HasPrefix(full, emitted):
		delta := full[len(emitted):]
		state.text[messageID] = full
		if delta != "" {
			s.emitEvent("item/agentMessage/delta", map[string]any{
				"threadId": state.sessionID,
				"turnId":   state.userID,
				"itemId":   messageID,
				"delta":    delta,
			})
		}
	case emitted == "":
		state.text[messageID] = full
		s.emitEvent("item/agentMessage/delta", map[string]any{
			"threadId": state.sessionID,
			"turnId":   state.userID,
			"itemId":   messageID,
			"delta":    full,
		})
	}
	// A non-prefix replacement is delivered by the final item/completed.
}

func (s *Synthesizer) appendReasoning(state *turnState, messageID string, ordinal int, delta string) {
	if messageID == "" || delta == "" {
		return
	}
	parts := state.reasoning[messageID]
	if parts == nil {
		parts = map[int]string{}
		state.reasoning[messageID] = parts
	}
	parts[ordinal] += delta
	s.emitReasoningDelta(state, messageID, ordinal, delta)
}

func (s *Synthesizer) finishReasoning(state *turnState, messageID string, ordinal int, full string) {
	if messageID == "" || full == "" {
		return
	}
	parts := state.reasoning[messageID]
	if parts == nil {
		parts = map[int]string{}
		state.reasoning[messageID] = parts
	}
	emitted := parts[ordinal]
	switch {
	case full == emitted:
		return
	case strings.HasPrefix(full, emitted):
		delta := full[len(emitted):]
		parts[ordinal] = full
		if delta != "" {
			s.emitReasoningDelta(state, messageID, ordinal, delta)
		}
	case emitted == "":
		parts[ordinal] = full
		s.emitReasoningDelta(state, messageID, ordinal, full)
	}
}

// reasoningItemID matches project.go's 1-based reasoning part id. OpenCode's
// event ordinal is 0-based, so live and reloaded timelines share the same id.
func reasoningItemID(messageID string, ordinal int) string {
	return fmt.Sprintf("%s/r%d", messageID, ordinal+1)
}

func (s *Synthesizer) ensureReasoningItem(state *turnState, messageID string, ordinal int) {
	if messageID == "" {
		return
	}
	id := reasoningItemID(messageID, ordinal)
	if state.reasoningStarted[id] {
		return
	}
	state.reasoningStarted[id] = true
	s.emitEvent("item/started", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item":     map[string]any{"id": id, "type": "reasoning", "summary": []string{}},
	})
}

// completeReasoning finalizes one summary section with the Codex-shaped
// summary array Android uses to replace in-progress deltas.
func (s *Synthesizer) completeReasoning(state *turnState, messageID string, ordinal int) {
	if messageID == "" {
		return
	}
	id := reasoningItemID(messageID, ordinal)
	if state.reasoningCompleted[id] {
		return
	}
	text := ""
	if parts := state.reasoning[messageID]; parts != nil {
		text = parts[ordinal]
	}
	if text == "" && !state.reasoningStarted[id] {
		// Suppress empty reasoning sections, matching the empty agentMessage
		// behavior: an item with no visible text should not create a bubble.
		state.reasoningCompleted[id] = true
		return
	}
	s.ensureReasoningItem(state, messageID, ordinal)
	state.reasoningCompleted[id] = true
	s.emitEvent("item/completed", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item":     map[string]any{"id": id, "type": "reasoning", "summary": []string{text}},
	})
}

// flushReasoning finalizes any summary sections left open when the turn ends
// without an explicit reasoning.ended event.
func (s *Synthesizer) flushReasoning(state *turnState) {
	messageIDs := make([]string, 0, len(state.reasoning))
	for messageID := range state.reasoning {
		messageIDs = append(messageIDs, messageID)
	}
	sort.Strings(messageIDs)
	for _, messageID := range messageIDs {
		ordinals := make([]int, 0, len(state.reasoning[messageID]))
		for ordinal := range state.reasoning[messageID] {
			ordinals = append(ordinals, ordinal)
		}
		sort.Ints(ordinals)
		for _, ordinal := range ordinals {
			s.completeReasoning(state, messageID, ordinal)
		}
	}
}

func (s *Synthesizer) emitReasoningDelta(state *turnState, messageID string, ordinal int, delta string) {
	s.ensureReasoningItem(state, messageID, ordinal)
	// Each reasoning part is its own item aligned with project.go; therefore
	// this item carries exactly one summary section at index 0.
	s.emitEvent("item/reasoning/summaryTextDelta", map[string]any{
		"threadId":     state.sessionID,
		"turnId":       state.userID,
		"itemId":       reasoningItemID(messageID, ordinal),
		"summaryIndex": 0,
		"delta":        delta,
	})
}

func (s *Synthesizer) ensureToolStarted(state *turnState, toolID, name string) {
	if toolID == "" {
		return
	}
	if state.toolName == nil {
		state.toolName = map[string]string{}
	}
	if state.toolsStarted == nil {
		state.toolsStarted = map[string]bool{}
	}
	if name == "" {
		name = "tool"
	}
	state.toolName[toolID] = name
	if state.toolsStarted[toolID] {
		return
	}
	state.toolsStarted[toolID] = true
	s.emitEvent("item/started", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item": map[string]any{
			"id":      toolID,
			"type":    "commandExecution",
			"command": name,
			"cwd":     state.dir,
			"status":  "inProgress",
		},
	})
}

func (s *Synthesizer) completeTool(state *turnState, toolID, output, status string) {
	if toolID == "" || state.toolsCompleted[toolID] {
		return
	}
	if state.toolsCompleted == nil {
		state.toolsCompleted = map[string]bool{}
	}
	s.ensureToolStarted(state, toolID, state.toolName[toolID])
	state.toolsCompleted[toolID] = true
	command := state.toolName[toolID]
	if command == "" {
		command = "tool"
	}
	s.emitEvent("item/completed", map[string]any{
		"threadId": state.sessionID,
		"turnId":   state.userID,
		"item": map[string]any{
			"id":               toolID,
			"type":             "commandExecution",
			"command":          command,
			"cwd":              state.dir,
			"status":           status,
			"aggregatedOutput": boundedToolOutput(output),
			"exitCode":         nil,
		},
	})
}

func (s *Synthesizer) complete(state *turnState, status string) {
	s.completeWithNotice(state, status, "", "")
}

func (s *Synthesizer) completeWithNotice(state *turnState, status, category, message string) {
	if state.completed {
		return
	}
	state.completed = true
	state.completedAt = time.Now()
	switch status {
	case "failed":
		state.failed = true
	case "interrupted":
		state.interrupted = true
	}
	s.flushReasoning(state)
	if state.assistantID != "" {
		text := state.finalText[state.assistantID]
		if text == "" {
			text = state.text[state.assistantID]
		}
		if text != "" {
			s.ensureAssistantItem(state, state.assistantID)
			s.emitEvent("item/completed", map[string]any{
				"threadId": state.sessionID,
				"turnId":   state.userID,
				"item":     map[string]any{"id": state.assistantID, "type": "agentMessage", "text": text},
			})
		}
	}
	if status == "failed" {
		if category == "" {
			category = "turn_failed"
		}
		if message == "" {
			message = "OpenCode could not complete this turn. Review the conversation before trying again."
		}
		notice := map[string]any{"category": category, "message": message, "retrying": false}
		s.emitEvent("error", map[string]any{
			"threadId":  state.sessionID,
			"turnId":    state.userID,
			"willRetry": false,
			"notice":    notice,
			"error":     map[string]string{"message": message},
		})
	}
	duration := time.Since(state.startedAt).Milliseconds()
	if duration < 0 {
		duration = 0
	}
	s.emitEvent("turn/completed", map[string]any{
		"threadId": state.sessionID,
		"turn":     map[string]any{"id": state.userID, "status": status, "durationMs": duration},
	})
	if s.OnTurnComplete != nil {
		s.OnTurnComplete(state.sessionID, state.userID)
	}
}

func (s *Synthesizer) handleLegacyPart(state *turnState, data eventData) {
	var part struct {
		ID        string   `json:"id"`
		SessionID string   `json:"sessionID"`
		MessageID string   `json:"messageID"`
		Type      string   `json:"type"`
		Text      string   `json:"text"`
		Tool      toolPart `json:"tool"`
	}
	if len(data.Part) == 0 || json.Unmarshal(data.Part, &part) != nil {
		return
	}
	messageID := part.MessageID
	if messageID == "" {
		messageID = data.AssistantMessageID
	}
	switch part.Type {
	case "text":
		if data.Delta != "" {
			s.appendText(state, messageID, data.Delta)
		} else {
			s.finishText(state, messageID, part.Text)
		}
	case "reasoning":
		s.noteAssistant(state, messageID)
		s.finishReasoning(state, messageID, data.Ordinal, part.Text)
	case "tool":
		s.noteAssistant(state, messageID)
		id := part.Tool.CallID
		if id == "" {
			id = part.Tool.ID
		}
		name := part.Tool.Tool
		if name == "" {
			name = part.Tool.Name
		}
		s.ensureToolStarted(state, id, name)
		status := toolStatus(part.Tool.State.Status)
		if status == "completed" || status == "failed" {
			s.completeTool(state, id, toolOutput(part.Tool), status)
		}
	}
}

func (s *Synthesizer) handleLegacyMessage(state *turnState, properties json.RawMessage) {
	var wrapper struct {
		Info message `json:"info"`
	}
	var item message
	if json.Unmarshal(properties, &item) != nil || item.ID == "" {
		if json.Unmarshal(properties, &wrapper) != nil || wrapper.Info.ID == "" {
			return
		}
		item = wrapper.Info
	}
	if item.ID == "" || item.Type != "assistant" {
		return
	}
	s.noteAssistant(state, item.ID)
	if text := assistantText(item); text != "" {
		s.finishText(state, item.ID, text)
	}
	if item.Time.Completed != nil || terminalOutcome(item.Outcome) || messageFailed(item) {
		if messageFailed(item) || item.Outcome == "failed" || item.Outcome == "error" {
			state.failed = true
		}
		status := "completed"
		if state.failed {
			status = "failed"
		} else if item.Outcome == "aborted" || item.Outcome == "interrupted" {
			status = "interrupted"
		}
		s.complete(state, status)
	}
}

func (s *Synthesizer) handleLegacySession(state *turnState, properties json.RawMessage) {
	var item session
	if json.Unmarshal(properties, &item) != nil || item.ID != state.sessionID {
		return
	}
	switch item.Outcome {
	case "failed":
		s.complete(state, "failed")
	case "interrupted":
		s.complete(state, "interrupted")
	case "succeeded":
		s.complete(state, "completed")
	}
}

func joinToolContent(content []toolContent) string {
	var text strings.Builder
	for _, part := range content {
		switch part.Type {
		case "text":
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString(part.Text)
		case "file":
			name := part.URI
			if part.Name != nil && *part.Name != "" {
				name = *part.Name
			}
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString("[file: " + name + "]")
		}
	}
	return text.String()
}

func isLateToolEvent(typ string) bool {
	switch typ {
	case "session.tool.success", "session.tool.failed", "session.execution.succeeded",
		"session.execution.interrupted", "session.execution.failed", "session.idle":
		return true
	default:
		return false
	}
}
