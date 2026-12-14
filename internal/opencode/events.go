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

	"github.com/warmdev/modex/internal/execution"
)

const defaultSubagentSettleGrace = 2 * time.Second

// Synthesizer turns OpenCode SSE events and polling snapshots into the Codex
// event shapes Android already consumes. All methods are safe for concurrent
// use by the SSE reader and the command worker.
type Synthesizer struct {
	mu                  sync.Mutex
	emit                func(method string, params json.RawMessage)
	defaultDir          string
	turns               map[string]*turnState
	starting            map[string]int
	lastUsage           map[string]tokenUsage
	lastTotal           map[string]tokenUsage
	inboxWaiters        map[string][]chan string
	coordinator         *execution.Coordinator
	coordKey            func(sessionID string) string
	subagentSettleGrace time.Duration
	pendingHooks        []func()
	promptAnchors       map[string]cachedPromptAnchor
	anchorScanSlots     chan struct{}

	// OnTurnComplete drops pending decisions for a finished turn. It is set
	// before serving starts (single-threaded setup).
	OnTurnComplete func(sessionID, turnID string)
	// OnTurnSettled runs outside s.mu after a turn finishes, carrying outcome,
	// duration, token delta, and concluding assistant text (e.g. for Goals).
	OnTurnSettled func(TurnSettlement)
	// ContextWindow resolves the cached model context window for a session.
	ContextWindow func(sessionID string) int64
	// OnModelSelected records a session's updated provider/model pair.
	OnModelSelected func(sessionID, providerID, modelID string)
}

// TurnSettlement summarizes a settled OpenCode turn for post-lock hooks.
type TurnSettlement struct {
	SessionID         string
	TurnID            string
	Status            string
	DurationMs        int64
	DeltaTokens       int64
	LastAssistantText string
}

type turnState struct {
	sessionID      string
	userID         string
	dir            string
	startedAt        time.Time
	startTotalTokens int64
	completedAt      time.Time
	interruptedAt  time.Time
	historyAnchor  string
	anchorBeforeID string

	waitingSubagents    bool
	waitingIdleAnchorID string
	waitingSince        time.Time
	wokeAt              time.Time
	wakeEpoch           uint64
	steeringInFlight    int
	subagentsClearedAt  time.Time
	activeChildIDs      []string
	pendingIdleOutcome  string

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
		emit:            emit,
		defaultDir:      defaultDir,
		turns:           map[string]*turnState{},
		lastUsage:       map[string]tokenUsage{},
		lastTotal:       map[string]tokenUsage{},
		promptAnchors:   map[string]cachedPromptAnchor{},
		anchorScanSlots: make(chan struct{}, 2),
	}
}

type cachedPromptAnchor struct {
	id        string
	preview   string
	cursor    string
	found     bool
	expiresAt time.Time
}

func (s *Synthesizer) lookupPromptAnchor(key string) (map[string]any, bool) {
	if s == nil || key == "" {
		return nil, false
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.promptAnchors[key]
	if !ok {
		return nil, false
	}
	if now.After(entry.expiresAt) {
		delete(s.promptAnchors, key)
		return nil, false
	}
	if !entry.found {
		return nil, true
	}
	return map[string]any{
		"id":      entry.id,
		"preview": entry.preview,
		"cursor":  entry.cursor,
	}, true
}

func (s *Synthesizer) storePromptAnchor(key string, anchor map[string]any) {
	if s == nil || key == "" {
		return
	}
	const maxCachedAnchors = 64
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.promptAnchors == nil {
		s.promptAnchors = map[string]cachedPromptAnchor{}
	}
	if len(s.promptAnchors) >= maxCachedAnchors {
		for k, v := range s.promptAnchors {
			if now.After(v.expiresAt) {
				delete(s.promptAnchors, k)
			}
		}
		if len(s.promptAnchors) >= maxCachedAnchors {
			clear(s.promptAnchors)
		}
	}
	entry := cachedPromptAnchor{expiresAt: now.Add(60 * time.Second)}
	if anchor != nil {
		entry.id, _ = anchor["id"].(string)
		entry.preview, _ = anchor["preview"].(string)
		entry.cursor, _ = anchor["cursor"].(string)
		entry.found = entry.cursor != ""
	}
	s.promptAnchors[key] = entry
}

func (s *Synthesizer) tryAcquireAnchorScan() bool {
	if s == nil || s.anchorScanSlots == nil {
		return true
	}
	select {
	case s.anchorScanSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Synthesizer) releaseAnchorScan() {
	if s == nil || s.anchorScanSlots == nil {
		return
	}
	select {
	case <-s.anchorScanSlots:
	default:
	}
}

// StartTurn resets the session state and emits turn/started before any deltas.
func (s *Synthesizer) StartTurn(sessionID, userID, dir string) {
	s.StartTurnWithAnchor(sessionID, userID, dir, "")
}

// SetExecutionCoordinator attaches a shared cross-runtime execution coordinator.
func (s *Synthesizer) SetExecutionCoordinator(c *execution.Coordinator) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.coordinator = c
	s.mu.Unlock()
}

// SetCoordinatorKey maps native OpenCode session IDs to external Modex thread IDs
// when reporting into a shared cross-runtime execution.Coordinator.
func (s *Synthesizer) SetCoordinatorKey(fn func(sessionID string) string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.coordKey = fn
	s.mu.Unlock()
}

// SetSubagentSettleGrace overrides the grace window after all subagents finish
// before emitting parent turn/completed if the parent stays idle.
func (s *Synthesizer) SetSubagentSettleGrace(d time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.subagentSettleGrace = d
	s.mu.Unlock()
}

func (s *Synthesizer) effectiveSubagentSettleGraceLocked() time.Duration {
	if s.subagentSettleGrace > 0 {
		return s.subagentSettleGrace
	}
	return defaultSubagentSettleGrace
}

func (s *Synthesizer) coordinatorIDLocked(sessionID string) string {
	if s.coordKey != nil {
		if mapped := s.coordKey(sessionID); mapped != "" {
			return mapped
		}
	}
	return sessionID
}

func (s *Synthesizer) emitExecutionUpdatedLocked(state *turnState, phase execution.Phase, activeSubagents int) {
	snap := execution.Snapshot{
		ThreadID:        state.sessionID,
		TurnID:          state.userID,
		Phase:           phase,
		StartedAt:       state.startedAt,
		ActiveSubagents: activeSubagents,
	}
	s.emitEvent("thread/execution/updated", execution.ExecutionUpdatedParams(state.sessionID, snap, time.Now()))
}

// WaitingSubagents reports whether sessionID has a tracked active turn currently
// held open in waiting_subagents phase.
func (s *Synthesizer) WaitingSubagents(sessionID string) (string, bool) {
	if s == nil || sessionID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil || state.completed || !state.waitingSubagents {
		return "", false
	}
	return state.userID, true
}

func (s *Synthesizer) waitingChildIDs(sessionID string) []string {
	if s == nil || sessionID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil || state.completed {
		return nil
	}
	return append([]string(nil), state.activeChildIDs...)
}

// NoteActiveChildren records currently busy child session IDs for an active
// parent turn without forcing it into waiting_subagents phase.
func (s *Synthesizer) NoteActiveChildren(sessionID string, childIDs []string) {
	if s == nil || sessionID == "" {
		return
	}
	s.mu.Lock()
	state := s.turns[sessionID]
	if state != nil && !state.completed {
		state.activeChildIDs = append([]string(nil), childIDs...)
		if s.coordinator != nil {
			s.coordinator.SetActiveSubagents(s.coordinatorIDLocked(sessionID), childIDs)
		}
	}
	s.mu.Unlock()
}

// SetWaitingSubagents holds a tracked active turn open in waiting_subagents phase.
func (s *Synthesizer) SetWaitingSubagents(sessionID string, childIDs []string) (string, bool) {
	if s == nil || sessionID == "" || len(childIDs) == 0 {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil || state.completed {
		return "", false
	}
	changed := !state.waitingSubagents || !sameStringSlice(state.activeChildIDs, childIDs)
	state.waitingSubagents = true
	if state.waitingSince.IsZero() {
		state.waitingSince = time.Now()
	}
	state.subagentsClearedAt = time.Time{}
	state.activeChildIDs = append([]string(nil), childIDs...)
	if s.coordinator != nil {
		key := s.coordinatorIDLocked(sessionID)
		s.coordinator.SetActiveSubagents(key, childIDs)
		s.coordinator.SetParentBusy(key, false)
	}
	if changed {
		s.emitExecutionUpdatedLocked(state, execution.PhaseWaitingSubagents, len(childIDs))
	}
	return state.userID, changed
}

// drainHooks runs any deferred Coordinator.AfterTurnComplete hooks strictly
// after s.mu has been released, avoiding lock-order inversions.
func (s *Synthesizer) drainHooks() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if len(s.pendingHooks) == 0 {
		s.mu.Unlock()
		return
	}
	hooks := s.pendingHooks
	s.pendingHooks = nil
	s.mu.Unlock()
	for _, fn := range hooks {
		if fn != nil {
			fn()
		}
	}
}

// ClearCoordinatorEntries releases any coordinator state owned by this
// Synthesizer (e.g. when an external OpenCode service workspace rotates).
func (s *Synthesizer) ClearCoordinatorEntries() {
	if s == nil {
		return
	}
	s.mu.Lock()
	coord := s.coordinator
	var notifies []func()
	if coord != nil {
		for sid, state := range s.turns {
			if state != nil && !state.completed {
				if _, _, notify := coord.CompleteDetached(s.coordinatorIDLocked(sid), state.userID, "interrupted"); notify != nil {
					notifies = append(notifies, notify)
				}
			}
		}
	}
	s.mu.Unlock()
	for _, fn := range notifies {
		fn()
	}
}

// TerminalStatus returns the terminal status ("completed", "failed", "interrupted")
// for a completed tracked turn, or "" if the session is untracked or still active.
func (s *Synthesizer) TerminalStatus(sessionID string) string {
	if s == nil || sessionID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil || !state.completed {
		return ""
	}
	if state.interrupted {
		return "interrupted"
	}
	if state.failed {
		return "failed"
	}
	return "completed"
}

// BeginSteer pins an active tracked turn so Stream.poll cannot settle-complete it
// while turn/steer is in flight.
func (s *Synthesizer) BeginSteer(sessionID, expectedTurnID string) (release func(), waiting bool, ok bool) {
	if s == nil || sessionID == "" || expectedTurnID == "" {
		return func() {}, false, false
	}
	s.mu.Lock()
	state := s.turns[sessionID]
	if state == nil || state.completed || state.userID != expectedTurnID {
		s.mu.Unlock()
		return func() {}, false, false
	}
	state.steeringInFlight++
	state.subagentsClearedAt = time.Time{}
	waiting = state.waitingSubagents
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			if state.steeringInFlight > 0 {
				state.steeringInFlight--
			}
			s.mu.Unlock()
		})
	}, waiting, true
}

// ResumeFromSubagentWait transitions a waiting_subagents turn back to working
// under the same turn ID and StartedAt (e.g. after parent wake-up or user steer).
func (s *Synthesizer) ResumeFromSubagentWait(sessionID, newAnchorID string) (string, bool) {
	if s == nil || sessionID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.turns[sessionID]
	if state == nil || state.completed {
		return "", false
	}
	wasWaiting := state.waitingSubagents
	prevAnchor := state.waitingIdleAnchorID
	if prevAnchor == "" {
		prevAnchor = state.historyAnchor
	}
	state.waitingSubagents = false
	state.waitingIdleAnchorID = ""
	state.subagentsClearedAt = time.Time{}
	state.pendingIdleOutcome = ""
	state.wokeAt = time.Now()
	state.wakeEpoch++
	if newAnchorID != "" {
		state.historyAnchor = newAnchorID
		state.anchorBeforeID = ""
	} else {
		// Slash-command steers may omit userMessageId; anchor strictly past the pre-steer idle marker.
		state.historyAnchor = "oc-cmd:" + state.userID
		state.anchorBeforeID = prevAnchor
	}
	if s.coordinator != nil {
		s.coordinator.SetParentBusy(s.coordinatorIDLocked(sessionID), true)
	}
	if wasWaiting {
		s.emitExecutionUpdatedLocked(state, execution.PhaseWorking, len(state.activeChildIDs))
	}
	return state.userID, wasWaiting
}

// HydrateWaitingTurn begins tracking an already-active post-restart turn under
// its existing turnID and startedAt without resetting the user's timer.
func (s *Synthesizer) HydrateWaitingTurn(sessionID, turnID, dir, anchorID, anchorBeforeID string, startedAt time.Time) {
	if s == nil || sessionID == "" || turnID == "" {
		return
	}
	if dir == "" {
		dir = s.defaultDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.turns[sessionID]; cur != nil && !cur.completed {
		return
	}
	state := newTurnState(sessionID, turnID, dir, anchorBeforeID)
	if prev, ok := s.lastTotal[sessionID]; ok {
		state.startTotalTokens = prev.totalTokens()
	}
	if !startedAt.IsZero() {
		state.startedAt = startedAt
	}
	state.wokeAt = time.Now()
	if anchorID != "" {
		state.historyAnchor = anchorID
		state.anchorBeforeID = ""
	} else {
		state.historyAnchor = "oc-cmd:" + turnID
	}
	s.turns[sessionID] = state
	if s.coordinator != nil {
		s.coordinator.StartInWorkspace(s.coordinatorIDLocked(sessionID), "opencode", turnID, dir, state.startedAt)
	}
	s.emitExecutionUpdatedLocked(state, execution.PhaseWorking, 0)
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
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
	state := newTurnState(sessionID, userID, dir, anchorBeforeID)
	if prev, ok := s.lastTotal[sessionID]; ok {
		state.startTotalTokens = prev.totalTokens()
	}
	s.turns[sessionID] = state
	if s.coordinator != nil {
		s.coordinator.StartInWorkspace(s.coordinatorIDLocked(sessionID), "opencode", userID, dir, state.startedAt)
	}
	s.emitEvent("turn/started", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": userID}})
}

// StartTurnWithAnchorAndStartIfIdle atomically starts a turn only when no turn is
// currently active or starting for sessionID, preventing TOCTOU races with
// concurrent turn/start calls, and seeds startedAt from an upstream timestamp when
// available so post-restart wake-ups preserve elapsed working time instead of resetting to 0s.
func (s *Synthesizer) StartTurnWithAnchorAndStartIfIdle(sessionID, userID, dir, anchorBeforeID string, startedAt time.Time) bool {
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
	state := newTurnState(sessionID, userID, dir, anchorBeforeID)
	if prev, ok := s.lastTotal[sessionID]; ok {
		state.startTotalTokens = prev.totalTokens()
	}
	if !startedAt.IsZero() && !startedAt.After(time.Now()) {
		state.startedAt = startedAt
	}
	s.turns[sessionID] = state
	if s.coordinator != nil {
		s.coordinator.StartInWorkspace(s.coordinatorIDLocked(sessionID), "opencode", userID, dir, state.startedAt)
	}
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
	state := s.turns[sessionID]
	if state == nil || state.completed || state.userID != turnID {
		s.mu.Unlock()
		return true
	}
	if minAge > 0 && time.Since(state.startedAt) < minAge {
		s.mu.Unlock()
		return false
	}
	status := "completed"
	if state.interrupted {
		status = "interrupted"
	} else if state.failed {
		status = "failed"
	}
	s.complete(state, status)
	s.mu.Unlock()
	s.drainHooks()
	return true
}

// CompleteUntrackedTurn records a terminal state for a session the current
// process did not start (e.g. a post-restart active/crashed turn recovered via
// turn/interrupt), emits turn/completed, and drops pending decisions. Returns
// false if an active turn is already tracked or starting for sessionID (unless
// replacing a previously completed turn with an explicit oc-subwait:* completion).
func (s *Synthesizer) CompleteUntrackedTurn(sessionID, turnID, status string) bool {
	if sessionID == "" || turnID == "" {
		return false
	}
	if status == "" {
		status = "completed"
	}
	s.mu.Lock()
	if s.starting[sessionID] > 0 {
		s.mu.Unlock()
		return false
	}
	if cur := s.turns[sessionID]; cur != nil {
		if !cur.completed || !strings.HasPrefix(turnID, "oc-subwait") {
			s.mu.Unlock()
			return false
		}
	}
	state := newTurnState(sessionID, turnID, s.defaultDir, "")
	state.completed = true
	state.completedAt = time.Now()
	state.interrupted = status == "interrupted"
	state.failed = status == "failed"
	s.turns[sessionID] = state
	var notifyHook func()
	if s.coordinator != nil {
		_, _, notifyHook = s.coordinator.CompleteDetached(s.coordinatorIDLocked(sessionID), turnID, status)
	}
	s.emitEvent("turn/completed", map[string]any{
		"threadId": sessionID,
		"turn":     map[string]any{"id": turnID, "status": status},
	})
	if s.OnTurnComplete != nil {
		s.OnTurnComplete(sessionID, turnID)
	}
	settled := s.OnTurnSettled
	s.mu.Unlock()
	if notifyHook != nil {
		notifyHook()
	}
	if settled != nil {
		settled(TurnSettlement{
			SessionID: sessionID,
			TurnID:    turnID,
			Status:    status,
		})
	}
	return true
}

func findLatestUserTurnID(ctx context.Context, client *Client, sessionID string, maxMessages int) (turnID string, msgs []message, err error) {
	if maxMessages <= 0 {
		maxMessages = 100
	}
	cursor := ""
	seen := map[string]bool{}
	for len(msgs) < maxMessages {
		limit := min(50, maxMessages-len(msgs))
		page, pErr := client.ListMessagesPage(ctx, sessionID, limit, "desc", cursor)
		if pErr != nil {
			return "", nil, pErr
		}
		msgs = append(msgs, page.Data...)
		if id := latestUserTurnIDDesc(page.Data); id != "" {
			return id, msgs, nil
		}
		if len(page.Data) == 0 || page.Cursor.Next == nil || *page.Cursor.Next == "" || seen[*page.Cursor.Next] {
			break
		}
		cursor = *page.Cursor.Next
		seen[cursor] = true
	}
	return "", msgs, nil
}

// InterruptTurn validates turn identity, forwards POST /api/session/{id}/interrupt
// to both the parent session and any active same-workspace subagent sessions,
// and reconciles tracked (including waiting_subagents) and post-restart turns.
func InterruptTurn(ctx context.Context, client *Client, synth *Synthesizer, sessionID, expected string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
	if expected == "" {
		return nil, errors.New("turn is no longer active")
	}
	opCtx, opCancel := context.WithTimeout(ctx, 10*time.Second)
	defer opCancel()

	untracked := false
	waitingSubagents := false
	var busyChildren []session
	childrenChecked := false
	loadBusyChildren := func() []session {
		if childrenChecked || client == nil {
			return busyChildren
		}
		childrenChecked = true
		children, err := client.ListChildSessions(opCtx, sessionID)
		if err == nil {
			busyChildren = busyChildSessions(children, client.cwd)
		}
		return busyChildren
	}

	active, ok := synth.ActiveTurn(sessionID)
	hasTrackedChildren := false
	if ok {
		if active != expected {
			return nil, errors.New("turn is no longer active")
		}
		_, waitingSubagents = synth.WaitingSubagents(sessionID)
		hasTrackedChildren = len(synth.waitingChildIDs(sessionID)) > 0
	} else if active != "" {
		// Allow cancelling a still-running background subagent turn (oc-subwait:*)
		// surfaced by threads/read after the previous parent turn completed cleanly.
		if !strings.HasPrefix(expected, "oc-subwait") || synth.TerminalStatus(sessionID) != "completed" {
			return nil, errors.New("turn is no longer active")
		}
		busy := loadBusyChildren()
		if len(busy) == 0 || expected != subagentWaitTurnID(busy) {
			return nil, errors.New("turn is no longer active")
		}
		untracked = true
	} else {
		if synth.IsStarting(sessionID) {
			return nil, errors.New("turn is no longer active")
		}
		latest, msgs, err := findLatestUserTurnID(opCtx, client, sessionID, 100)
		if err != nil {
			return nil, errors.New("cannot verify OpenCode session state")
		}
		matched := false
		if latest != "" && latest == expected {
			matched = true
		} else if strings.HasPrefix(expected, "oc-subwait") {
			if busy := loadBusyChildren(); len(busy) > 0 && expected == subagentWaitTurnID(busy) {
				matched = true
			}
		} else if len(msgs) == 0 {
			sess, readErr := client.ReadSession(opCtx, sessionID)
			if readErr == nil && sessionExternallyBusy(sess) {
				matched = true
			} else if busy := loadBusyChildren(); len(busy) > 0 {
				matched = true
			}
		}
		if !matched {
			return nil, errors.New("turn is no longer active")
		}
		if curID, curActive := synth.ActiveTurn(sessionID); curActive || curID != "" || synth.IsStarting(sessionID) {
			return nil, errors.New("turn is no longer active")
		}
		untracked = true
	}
	raw, err := client.Call(opCtx, "turn/interrupt", params, emit)
	if err != nil {
		return nil, err
	}
	var v struct {
		Interrupted bool `json:"interrupted"`
	}
	_ = json.Unmarshal(raw, &v)

	// Interrupt any active child subagent sessions under the shared 10s bound.
	anyChildInterrupted := false
	if waitingSubagents || hasTrackedChildren || strings.HasPrefix(expected, "oc-subwait") || (untracked && !v.Interrupted) {
		for _, child := range loadBusyChildren() {
			if opCtx.Err() != nil {
				break
			}
			childOK, childErr := client.Interrupt(opCtx, child.ID)
			if childErr == nil && childOK {
				anyChildInterrupted = true
			}
		}
	}
	interrupted := v.Interrupted || anyChildInterrupted
	outRaw := raw
	if anyChildInterrupted && !v.Interrupted {
		if merged, mErr := json.Marshal(map[string]any{"interrupted": true}); mErr == nil {
			outRaw = merged
		}
	}

	if untracked {
		status := "completed"
		if interrupted {
			status = "interrupted"
		}
		if !synth.CompleteUntrackedTurn(sessionID, expected, status) {
			return nil, errors.New("turn is no longer active")
		}
	} else if waitingSubagents || (anyChildInterrupted && !v.Interrupted) {
		synth.MarkInterrupted(sessionID, expected)
		synth.CompleteIdleTurn(sessionID, expected, 0)
	} else if interrupted {
		synth.MarkInterrupted(sessionID, expected)
	} else if sess, readErr := client.ReadSession(opCtx, sessionID); readErr == nil && !sessionExternallyBusy(sess) {
		synth.CompleteIdleTurn(sessionID, expected, 0)
	} else if !synth.CompleteIdleTurn(sessionID, expected, 3*time.Second) {
		// Return a transient error (not matching "no longer active") so
		// Android unlocks its Stop button and allows retrying.
		return nil, errors.New("turn is still starting; retry stop")
	}
	return outRaw, nil
}

// SteerTurn delivers a follow-up prompt to an active OpenCode turn. When the
// parent session is idle waiting on running subagents (tracked or post-restart),
// it omits delivery="steer" so OpenCode accepts the prompt on the idle parent
// and transitions the unified execution back to working under the same turn ID.
func SteerTurn(ctx context.Context, client *Client, synth *Synthesizer, sessionID, expected, dir string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
	if expected == "" {
		return nil, errors.New("turn is no longer active")
	}
	values, _ := params.(map[string]any)
	releaseSteer, waiting, trackedOK := synth.BeginSteer(sessionID, expected)
	defer releaseSteer()

	untracked := false
	var hydratedStart time.Time
	var anchorBeforeID string

	if !trackedOK {
		active, ok := synth.ActiveTurn(sessionID)
		if ok {
			return nil, errors.New("turn is no longer active")
		}
		if active != "" && (!strings.HasPrefix(expected, "oc-subwait") || synth.TerminalStatus(sessionID) != "completed") {
			return nil, errors.New("turn is no longer active")
		}
		if synth.IsStarting(sessionID) {
			return nil, errors.New("turn is no longer active")
		}
		// Guard against concurrent SSE maybeQueueWakeup while steer RPC is in flight.
		doneStart := synth.BeginStart(sessionID)
		defer doneStart()

		cCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		children, err := client.ListChildSessions(cCtx, sessionID)
		cancel()
		if err != nil {
			return nil, errors.New("turn is no longer active")
		}
		busy := busyChildSessions(children, client.cwd)
		if len(busy) == 0 {
			return nil, errors.New("turn is no longer active")
		}
		latest, msgs, err := findLatestUserTurnID(ctx, client, sessionID, 100)
		if err != nil {
			return nil, errors.New("cannot verify OpenCode session state")
		}
		if (latest == "" || latest != expected) && expected != subagentWaitTurnID(busy) {
			return nil, errors.New("turn is no longer active")
		}
		if len(msgs) > 0 {
			anchorBeforeID = msgs[0].ID
		}
		hydratedStart = earliestWaitingStartTime(msgs, busy)
		waiting = true
		untracked = true
	}

	callParams := params
	if waiting && values != nil {
		copied := make(map[string]any, len(values)+1)
		for k, v := range values {
			copied[k] = v
		}
		copied["omitDelivery"] = true
		callParams = copied
	}
	raw, err := client.Call(ctx, "turn/steer", callParams, emit)
	if err != nil {
		return nil, err
	}
	var resp struct {
		UserMessageID string `json:"userMessageId"`
	}
	_ = json.Unmarshal(raw, &resp)
	if untracked {
		synth.HydrateWaitingTurn(sessionID, expected, dir, resp.UserMessageID, anchorBeforeID, hydratedStart)
	} else if waiting {
		synth.ResumeFromSubagentWait(sessionID, resp.UserMessageID)
	}
	return raw, nil
}

func earliestWaitingStartTime(messagesDesc []message, busyChildren []session) time.Time {
	for _, m := range messagesDesc {
		if (m.Type == "user" || m.Type == "synthetic") && m.Time.Created > 1_000_000_000_000 {
			return time.UnixMilli(m.Time.Created)
		}
	}
	var earliest int64
	for _, c := range busyChildren {
		ts := c.Time.Created
		if c.Time.Busy != nil && *c.Time.Busy > 1_000_000_000_000 && (ts == 0 || *c.Time.Busy < ts) {
			ts = *c.Time.Busy
		}
		if ts > 1_000_000_000_000 && (earliest == 0 || ts < earliest) {
			earliest = ts
		}
	}
	if earliest > 0 {
		return time.UnixMilli(earliest)
	}
	return time.Now()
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
		s.mu.Unlock()
		return
	}
	if state.completed {
		s.mu.Unlock()
		return
	}
	s.completeWithNotice(state, "failed", "unsupported_input", message)
	s.mu.Unlock()
	s.drainHooks()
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

// StartingSessions reports sessions currently inside BeginStart before turn/start completes.
func (s *Synthesizer) StartingSessions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var starting []string
	for id, count := range s.starting {
		if count > 0 {
			starting = append(starting, id)
		}
	}
	sort.Strings(starting)
	return starting
}

// HasActiveWork reports whether any OpenCode session has an uncompleted turn or in-flight BeginStart.
func (s *Synthesizer) HasActiveWork() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, count := range s.starting {
		if count > 0 {
			return true
		}
	}
	for _, state := range s.turns {
		if state != nil && !state.completed {
			return true
		}
	}
	return false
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
	defer s.drainHooks()
	defer s.mu.Unlock()
	state := s.stateFor(data)
	if state == nil || state.completed && !isLateToolEvent(typ) {
		return
	}
	switch typ {
	case "session.execution.started":
		// turn/started is emitted by StartTurn once the prompt is accepted.
		// If the parent was held open in waiting_subagents and just woke up,
		// resume working immediately under the same turn and timer.
		if state.waitingSubagents {
			if state.waitingIdleAnchorID != "" {
				state.anchorBeforeID = state.waitingIdleAnchorID
				state.historyAnchor = "oc-wake:" + state.userID
			}
			state.waitingSubagents = false
			state.waitingIdleAnchorID = ""
			state.subagentsClearedAt = time.Time{}
			state.pendingIdleOutcome = ""
			state.wokeAt = time.Now()
			state.wakeEpoch++
			if s.coordinator != nil {
				s.coordinator.SetParentBusy(s.coordinatorIDLocked(state.sessionID), true)
			}
			s.emitExecutionUpdatedLocked(state, execution.PhaseWorking, len(state.activeChildIDs))
		}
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
	_ = s.reconcileWithChildren(session, messages, nil, nil)
}

func (s *Synthesizer) reconcile(session session, messages []message, expected *turnState) bool {
	return s.reconcileWithChildren(session, messages, expected, nil)
}

func (s *Synthesizer) reconcileWithChildren(session session, messages []message, expected *turnState, busyChildren []string) bool {
	return s.reconcileWithChildrenEpoch(session, messages, expected, busyChildren, 0)
}

func (s *Synthesizer) reconcileWithChildrenEpoch(session session, messages []message, expected *turnState, busyChildren []string, expectedEpoch uint64) bool {
	var emitUsage bool
	var needsWakeCheck bool
	var lastSnap, totalSnap *tokenUsage
	var preCtxWindow int64
	if s.ContextWindow != nil {
		preCtxWindow = s.ContextWindow(session.ID)
	}
	s.mu.Lock()
	state := s.turns[session.ID]
	if state == nil || state.completed || state.userID == "" || expected != nil && state != expected {
		s.mu.Unlock()
		return false
	}
	// Discard stale pre-wake poll snapshots when SSE or steer bumped wakeEpoch concurrently.
	if expected != nil && state.wakeEpoch != expectedEpoch {
		s.mu.Unlock()
		return false
	}

	// If held open in waiting_subagents, check whether the parent woke up
	// (new messages past the recorded idle marker, or sessionExternallyBusy).
	if state.waitingSubagents {
		postIdleIdx := -1
		if state.waitingIdleAnchorID != "" {
			for i, item := range messages {
				if item.ID == state.waitingIdleAnchorID {
					if i+1 < len(messages) {
						postIdleIdx = i + 1
					}
					break
				}
			}
		}
		if sessionExternallyBusy(session) || postIdleIdx >= 0 {
			state.waitingSubagents = false
			state.subagentsClearedAt = time.Time{}
			state.pendingIdleOutcome = ""
			state.wokeAt = time.Now()
			state.wakeEpoch++
			state.activeChildIDs = append([]string(nil), busyChildren...)
			if postIdleIdx >= 0 && messages[postIdleIdx].ID != "" {
				state.historyAnchor = messages[postIdleIdx].ID
				state.anchorBeforeID = ""
			} else if state.waitingIdleAnchorID != "" {
				state.anchorBeforeID = state.waitingIdleAnchorID
				state.historyAnchor = "oc-wake:" + state.userID
			}
			state.waitingIdleAnchorID = ""
			if s.coordinator != nil {
				key := s.coordinatorIDLocked(session.ID)
				s.coordinator.SetActiveSubagents(key, busyChildren)
				s.coordinator.SetParentBusy(key, true)
			}
			s.emitExecutionUpdatedLocked(state, execution.PhaseWorking, len(busyChildren))
		} else {
			if state.steeringInFlight > 0 {
				state.subagentsClearedAt = time.Time{}
				s.mu.Unlock()
				return false
			}
			if len(busyChildren) > 0 {
				changed := !sameStringSlice(state.activeChildIDs, busyChildren)
				state.activeChildIDs = append([]string(nil), busyChildren...)
				state.subagentsClearedAt = time.Time{}
				if s.coordinator != nil {
					key := s.coordinatorIDLocked(session.ID)
					s.coordinator.SetActiveSubagents(key, busyChildren)
					s.coordinator.SetParentBusy(key, false)
				}
				if changed {
					s.emitExecutionUpdatedLocked(state, execution.PhaseWaitingSubagents, len(busyChildren))
				}
				s.mu.Unlock()
				return false
			}
			// All subagents just settled while parent is still idle: wait one brief
			// grace window in case OpenCode's child-to-parent callback wakes the parent.
			now := time.Now()
			if state.subagentsClearedAt.IsZero() {
				state.subagentsClearedAt = now
				state.activeChildIDs = nil
				if s.coordinator != nil {
					s.coordinator.SetActiveSubagents(s.coordinatorIDLocked(session.ID), nil)
				}
				s.mu.Unlock()
				return false
			}
			if now.Sub(state.subagentsClearedAt) < s.effectiveSubagentSettleGraceLocked() {
				s.mu.Unlock()
				return false
			}
			s.complete(state, reconcileTerminalStatus(state, state.pendingIdleOutcome))
			s.mu.Unlock()
			s.drainHooks()
			return false
		}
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
		// complete it once OpenCode reports idle past a short grace window (anchored at wokeAt when woken
		// from waiting_subagents, never the stale original startedAt).
		graceAnchor := state.startedAt
		if !state.wokeAt.IsZero() {
			graceAnchor = state.wokeAt
		}
		if (strings.HasPrefix(state.historyAnchor, "oc-cmd:") || strings.HasPrefix(state.historyAnchor, "oc-wake:")) &&
			state.steeringInFlight == 0 && !sessionExternallyBusy(session) && len(busyChildren) == 0 && time.Since(graceAnchor) > 3*time.Second {
			s.complete(state, "completed")
		}
		s.mu.Unlock()
		s.drainHooks()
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
	if emitUsage {
		if usage := projectTokenUsage(lastSnap, totalSnap, preCtxWindow); usage != nil {
			s.emitEvent("thread/tokenUsage/updated", map[string]any{
				"threadId":   session.ID,
				"tokenUsage": usage,
			})
		}
		emitUsage = false
	}
	holdWaitingSubagents := func(outcome string) bool {
		if len(busyChildren) == 0 || state.interrupted || state.failed || reconcileTerminalStatus(state, outcome) != "completed" {
			return false
		}
		state.waitingSubagents = true
		state.waitingSince = time.Now()
		state.subagentsClearedAt = time.Time{}
		state.pendingIdleOutcome = outcome
		state.activeChildIDs = append([]string(nil), busyChildren...)
		if sawIdle && idleIdx >= 0 && messages[idleIdx].ID != "" {
			state.waitingIdleAnchorID = messages[idleIdx].ID
			state.historyAnchor = messages[idleIdx].ID
			state.anchorBeforeID = ""
		} else if len(messages) > 0 && messages[len(messages)-1].ID != "" {
			// When idle came from session.Time.Idle without an idle message item,
			// anchor on the last seen message so post-wake output is detected.
			state.waitingIdleAnchorID = messages[len(messages)-1].ID
			state.historyAnchor = messages[len(messages)-1].ID
			state.anchorBeforeID = ""
		}
		if s.coordinator != nil {
			key := s.coordinatorIDLocked(session.ID)
			s.coordinator.SetActiveSubagents(key, busyChildren)
			s.coordinator.SetParentBusy(key, false)
		}
		s.emitExecutionUpdatedLocked(state, execution.PhaseWaitingSubagents, len(busyChildren))
		return true
	}
	if sawIdle {
		hasPostIdleWork := sessionExternallyBusy(session) || (idleIdx >= 0 && idleIdx+1 < len(messages))
		if hasPostIdleWork && len(busyChildren) > 0 && !state.interrupted && !state.failed && reconcileTerminalStatus(state, idleOutcome) == "completed" {
			// Parent already resumed past idle_1 in the same poll window while children run:
			// advance anchor past idle_1 and stay working under the same active turn.
			if idleIdx >= 0 && idleIdx+1 < len(messages) && messages[idleIdx+1].ID != "" {
				state.historyAnchor = messages[idleIdx+1].ID
				state.anchorBeforeID = ""
			} else if idleIdx >= 0 && messages[idleIdx].ID != "" {
				state.anchorBeforeID = messages[idleIdx].ID
				state.historyAnchor = "oc-wake:" + state.userID
			}
			state.wokeAt = time.Now()
			state.wakeEpoch++
			if s.coordinator != nil {
				key := s.coordinatorIDLocked(session.ID)
				s.coordinator.SetActiveSubagents(key, busyChildren)
				s.coordinator.SetParentBusy(key, true)
			}
		} else if !holdWaitingSubagents(idleOutcome) {
			s.complete(state, reconcileTerminalStatus(state, idleOutcome))
			if hasPostIdleWork {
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
		}
	} else if !sessionExternallyBusy(session) {
		if session.Time.Idle != nil && *session.Time.Idle > 0 && anchorCreated > 0 && *session.Time.Idle >= anchorCreated {
			if !holdWaitingSubagents(session.Outcome) {
				s.complete(state, reconcileTerminalStatus(state, session.Outcome))
			}
		} else if state.interrupted && !state.interruptedAt.IsZero() && time.Since(state.interruptedAt) >= 2*time.Second {
			s.complete(state, "interrupted")
		}
	} else if s.coordinator != nil {
		s.coordinator.SetActiveSubagents(s.coordinatorIDLocked(session.ID), busyChildren)
	}
	s.mu.Unlock()
	s.drainHooks()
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
	state.waitingSubagents = false
	state.waitingIdleAnchorID = ""
	state.subagentsClearedAt = time.Time{}
	state.activeChildIDs = nil
	state.pendingIdleOutcome = ""
	switch status {
	case "failed":
		state.failed = true
	case "interrupted":
		state.interrupted = true
	}
	if s.coordinator != nil {
		if _, _, notify := s.coordinator.CompleteDetached(s.coordinatorIDLocked(state.sessionID), state.userID, status); notify != nil {
			s.pendingHooks = append(s.pendingHooks, notify)
		}
	}
	s.flushReasoning(state)
	var lastAssistantText string
	if state.assistantID != "" {
		text := state.finalText[state.assistantID]
		if text == "" {
			text = state.text[state.assistantID]
		}
		lastAssistantText = text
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
	var deltaTokens int64
	if cur, ok := s.lastTotal[state.sessionID]; ok && cur.totalTokens() > state.startTotalTokens {
		deltaTokens = cur.totalTokens() - state.startTotalTokens
	} else if last, ok := s.lastUsage[state.sessionID]; ok && last.totalTokens() > 0 && state.startTotalTokens == 0 {
		deltaTokens = last.totalTokens()
	}
	s.emitEvent("turn/completed", map[string]any{
		"threadId": state.sessionID,
		"turn":     map[string]any{"id": state.userID, "status": status, "durationMs": duration},
	})
	if s.OnTurnComplete != nil {
		s.OnTurnComplete(state.sessionID, state.userID)
	}
	if s.OnTurnSettled != nil {
		cb := s.OnTurnSettled
		settlement := TurnSettlement{
			SessionID:         state.sessionID,
			TurnID:            state.userID,
			Status:            status,
			DurationMs:        duration,
			DeltaTokens:       deltaTokens,
			LastAssistantText: lastAssistantText,
		}
		s.pendingHooks = append(s.pendingHooks, func() { cb(settlement) })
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
