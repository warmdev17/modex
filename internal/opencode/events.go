package opencode

import (
	"encoding/json"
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
	sessionID        string
	userID           string
	dir              string
	startedAt        time.Time
	startTotalTokens int64
	completedAt      time.Time
	interruptedAt    time.Time
	historyAnchor    string
	anchorBeforeID   string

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
	text               map[string]*strings.Builder
	finalText          map[string]string
	reasoning          map[string]map[int]*strings.Builder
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
		text:               map[string]*strings.Builder{},
		finalText:          map[string]string{},
		reasoning:          map[string]map[int]*strings.Builder{},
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
