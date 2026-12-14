package execution

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

// ErrWorkspaceRestoreInProgress is returned when a turn attempts to start in a workspace
// currently undergoing a checkpoint restore.
var ErrWorkspaceRestoreInProgress = errors.New("workspace_busy: checkpoint restore in progress")

// Phase describes the unified active state of an execution across all runtimes.
type Phase string

const (
	PhaseIdle             Phase = "idle"
	PhaseWorking          Phase = "working"
	PhaseWaitingSubagents Phase = "waiting_subagents"
	PhaseWaitingDecision  Phase = "waiting_decision"
)

// Snapshot is an immutable point-in-time view of an active thread execution.
type Snapshot struct {
	ThreadID         string
	Runtime          string
	TurnID           string
	Phase            Phase
	StartedAt        time.Time
	ActiveSubagents  int
	ActiveChildIDs   []string
	PendingDecisions int
}

// TurnEvent carries metadata to lifecycle hooks and concurrency policies.
type TurnEvent struct {
	ThreadID       string
	ConversationID string
	Runtime        string
	TurnID         string
	Workspace      string
	Summary        string
	Status         string
}

// TurnHooks lets agent-neutral host features (e.g. Checkpoint/Undo) observe turns.
type TurnHooks interface {
	BeforeTurnStart(ctx context.Context, ev TurnEvent) error
	AfterTurnComplete(ctx context.Context, ev TurnEvent)
}

// PendingTurnCanceller lets runtimes roll back pre-turn hook state when a turn
// aborts after BeforeTurnStart but before execution actually starts.
type PendingTurnCanceller interface {
	CancelBeforeStart(ev TurnEvent)
}

// ConcurrencyPolicy controls whether a new Modex-initiated turn may start.
type ConcurrencyPolicy interface {
	AllowStart(ctx context.Context, runtime, threadID string, activeCount int) error
}

// AllowAllPolicy permits unlimited concurrent turns (default).
type AllowAllPolicy struct{}

func (AllowAllPolicy) AllowStart(context.Context, string, string, int) error { return nil }

// NoopHooks ignores turn lifecycle callbacks (default).
type NoopHooks struct{}

func (NoopHooks) BeforeTurnStart(context.Context, TurnEvent) error { return nil }
func (NoopHooks) AfterTurnComplete(context.Context, TurnEvent)     {}

// Option configures a Coordinator.
type Option func(*Coordinator)

// WithHooks sets the lifecycle hook listener.
func WithHooks(hooks TurnHooks) Option {
	return func(c *Coordinator) {
		if hooks != nil {
			c.hooks = hooks
		}
	}
}

// WithPolicy sets the concurrency policy checked before Modex-initiated starts.
func WithPolicy(policy ConcurrencyPolicy) Option {
	return func(c *Coordinator) {
		if policy != nil {
			c.policy = policy
		}
	}
}

// WithNow overrides the clock for deterministic tests.
func WithNow(now func() time.Time) Option {
	return func(c *Coordinator) {
		if now != nil {
			c.now = now
		}
	}
}

type record struct {
	threadID         string
	runtime          string
	turnID           string
	workspace        string
	startedAt        time.Time
	parentBusy       bool
	activeChildIDs   []string
	pendingDecisions int
}

func (r *record) phase() Phase {
	if r == nil {
		return PhaseIdle
	}
	if r.pendingDecisions > 0 {
		return PhaseWaitingDecision
	}
	if !r.parentBusy && len(r.activeChildIDs) > 0 {
		return PhaseWaitingSubagents
	}
	if r.parentBusy {
		return PhaseWorking
	}
	return PhaseIdle
}

func (r *record) snapshot() Snapshot {
	if r == nil {
		return Snapshot{Phase: PhaseIdle}
	}
	children := append([]string(nil), r.activeChildIDs...)
	return Snapshot{
		ThreadID:         r.threadID,
		Runtime:          r.runtime,
		TurnID:           r.turnID,
		Phase:            r.phase(),
		StartedAt:        r.startedAt,
		ActiveSubagents:  len(children),
		ActiveChildIDs:   children,
		PendingDecisions: r.pendingDecisions,
	}
}

// Coordinator tracks active executions uniformly across all runtimes.
type Coordinator struct {
	mu         sync.RWMutex
	active     map[string]*record
	restoring  map[string]bool
	hooks      TurnHooks
	policy     ConcurrencyPolicy
	now        func() time.Time
	drainCheck func() bool
	drainAdmit func() (func(), error)
}

// NewCoordinator constructs a thread-safe cross-runtime Coordinator.
func NewCoordinator(opts ...Option) *Coordinator {
	c := &Coordinator{
		active:    map[string]*record{},
		restoring: map[string]bool{},
		hooks:     NoopHooks{},
		policy:    AllowAllPolicy{},
		now:       time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// SetHooks updates the lifecycle hook listener on an existing Coordinator.
func (c *Coordinator) SetHooks(hooks TurnHooks) {
	if c == nil || hooks == nil {
		return
	}
	c.mu.Lock()
	c.hooks = hooks
	c.mu.Unlock()
}

// SetDrainGate configures cross-runtime drain checks and continuation admission hooks.
func (c *Coordinator) SetDrainGate(isDraining func() bool, admit func() (func(), error)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.drainCheck = isDraining
	c.drainAdmit = admit
	c.mu.Unlock()
}

// IsDraining reports whether host reload drain is active across runtimes.
func (c *Coordinator) IsDraining() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	fn := c.drainCheck
	c.mu.RUnlock()
	if fn == nil {
		return false
	}
	return fn()
}

// AdmitAutoTurn admits an internally initiated continuation or fallback turn against host drain.
func (c *Coordinator) AdmitAutoTurn() (func(), error) {
	if c == nil {
		return func() {}, nil
	}
	c.mu.RLock()
	fn := c.drainAdmit
	c.mu.RUnlock()
	if fn == nil {
		return func() {}, nil
	}
	return fn()
}

// CheckConcurrency enforces only ConcurrencyPolicy without firing TurnHooks.
func (c *Coordinator) CheckConcurrency(ctx context.Context, runtime, threadID string) error {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	activeCount := c.activeCountLocked()
	policy := c.policy
	c.mu.RUnlock()
	if policy != nil {
		return policy.AllowStart(ctx, runtime, threadID, activeCount)
	}
	return nil
}

// NotifyBeforeStart invokes TurnHooks.BeforeTurnStart outside internal locks.
func (c *Coordinator) NotifyBeforeStart(ctx context.Context, ev TurnEvent) error {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	hooks := c.hooks
	c.mu.RUnlock()
	if hooks != nil {
		return hooks.BeforeTurnStart(ctx, ev)
	}
	return nil
}

// CancelBeforeStart notifies PendingTurnCanceller hooks when a turn aborts
// after BeforeTurnStart but before execution begins. If the turn is already
// active in the coordinator, pending hook state is left intact for AfterTurnComplete.
func (c *Coordinator) CancelBeforeStart(ev TurnEvent) {
	if c == nil {
		return
	}
	c.mu.RLock()
	_, active := c.active[ev.ThreadID]
	hooks := c.hooks
	c.mu.RUnlock()
	if active {
		return
	}
	if canceller, ok := hooks.(PendingTurnCanceller); ok && canceller != nil {
		canceller.CancelBeforeStart(ev)
	}
}

// CheckWorkspaceIdleForStart rejects starting a turn while a checkpoint restore is
// actively mutating the same canonical workspace.
func (c *Coordinator) CheckWorkspaceIdleForStart(workspace string) error {
	if c == nil || strings.TrimSpace(workspace) == "" {
		return nil
	}
	want, err := hoststate.CanonicalPath(workspace)
	if err != nil {
		return nil
	}
	c.mu.RLock()
	busy := c.restoring[want]
	c.mu.RUnlock()
	if busy {
		return ErrWorkspaceRestoreInProgress
	}
	return nil
}

// CheckAndBeforeStart enforces ConcurrencyPolicy, workspace-restore exclusion, and
// TurnHooks.BeforeTurnStart for Modex-initiated turn/start RPCs without holding internal locks.
func (c *Coordinator) CheckAndBeforeStart(ctx context.Context, ev TurnEvent) error {
	if err := c.CheckConcurrency(ctx, ev.Runtime, ev.ThreadID); err != nil {
		return err
	}
	if err := c.CheckWorkspaceIdleForStart(ev.Workspace); err != nil {
		return err
	}
	return c.NotifyBeforeStart(ctx, ev)
}

// Start registers or refreshes an active execution while preserving StartedAt
// for the same active turn.
func (c *Coordinator) Start(threadID, runtime, turnID string, startedAt time.Time) Snapshot {
	return c.StartInWorkspace(threadID, runtime, turnID, "", startedAt)
}

// StartInWorkspace registers or refreshes an active execution with workspace metadata.
func (c *Coordinator) StartInWorkspace(threadID, runtime, turnID, workspace string, startedAt time.Time) Snapshot {
	if c == nil || threadID == "" {
		return Snapshot{Phase: PhaseIdle}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if startedAt.IsZero() {
		startedAt = c.now()
	}
	rec, ok := c.active[threadID]
	if !ok {
		rec = &record{threadID: threadID, startedAt: startedAt}
		c.active[threadID] = rec
	} else if rec.startedAt.IsZero() || (turnID != "" && rec.turnID != "" && rec.turnID != turnID) {
		rec.startedAt = startedAt
		rec.activeChildIDs = nil
		rec.pendingDecisions = 0
	}
	if runtime != "" {
		rec.runtime = runtime
	}
	if turnID != "" {
		rec.turnID = turnID
	}
	if workspace != "" {
		rec.workspace = workspace
	}
	rec.parentBusy = true
	return rec.snapshot()
}

// SetParentBusy toggles whether the parent runtime turn itself is actively running.
func (c *Coordinator) SetParentBusy(threadID string, busy bool) (Snapshot, bool) {
	if c == nil || threadID == "" {
		return Snapshot{Phase: PhaseIdle}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, ok := c.active[threadID]
	if !ok {
		return Snapshot{Phase: PhaseIdle}, false
	}
	rec.parentBusy = busy
	return rec.snapshot(), true
}

// SetActiveSubagents replaces the deduplicated set of active child session IDs.
func (c *Coordinator) SetActiveSubagents(threadID string, childIDs []string) (Snapshot, bool) {
	if c == nil || threadID == "" {
		return Snapshot{Phase: PhaseIdle}, false
	}
	clean := dedupStrings(childIDs)
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, ok := c.active[threadID]
	if !ok {
		return Snapshot{Phase: PhaseIdle}, false
	}
	rec.activeChildIDs = clean
	return rec.snapshot(), true
}

// SetPendingDecisions sets the count of pending decisions for an active execution.
func (c *Coordinator) SetPendingDecisions(threadID string, count int) (Snapshot, bool) {
	if c == nil || threadID == "" {
		return Snapshot{Phase: PhaseIdle}, false
	}
	if count < 0 {
		count = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, ok := c.active[threadID]
	if !ok {
		return Snapshot{Phase: PhaseIdle}, false
	}
	rec.pendingDecisions = count
	return rec.snapshot(), true
}

// AddPendingDecision increments pending decisions for an active execution.
func (c *Coordinator) AddPendingDecision(threadID string) (Snapshot, bool) {
	if c == nil || threadID == "" {
		return Snapshot{Phase: PhaseIdle}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, ok := c.active[threadID]
	if !ok {
		return Snapshot{Phase: PhaseIdle}, false
	}
	rec.pendingDecisions++
	return rec.snapshot(), true
}

// RemovePendingDecision decrements pending decisions for an active execution.
func (c *Coordinator) RemovePendingDecision(threadID string) (Snapshot, bool) {
	if c == nil || threadID == "" {
		return Snapshot{Phase: PhaseIdle}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, ok := c.active[threadID]
	if !ok {
		return Snapshot{Phase: PhaseIdle}, false
	}
	if rec.pendingDecisions > 0 {
		rec.pendingDecisions--
	}
	return rec.snapshot(), true
}

// Complete removes an execution if turnID is empty or matches the active turn,
// then invokes AfterTurnComplete outside internal locks.
func (c *Coordinator) Complete(threadID, turnID, status string) (Snapshot, bool) {
	snap, cleared, notify := c.CompleteDetached(threadID, turnID, status)
	if notify != nil {
		notify()
	}
	return snap, cleared
}

// CompleteDetached removes an execution under the coordinator lock and returns
// a callback to invoke TurnHooks.AfterTurnComplete after callers release their
// own mutexes, avoiding lock-order inversions with lifecycle hooks.
func (c *Coordinator) CompleteDetached(threadID, turnID, status string) (Snapshot, bool, func()) {
	if c == nil || threadID == "" {
		return Snapshot{Phase: PhaseIdle}, false, nil
	}
	c.mu.Lock()
	rec, ok := c.active[threadID]
	if !ok {
		c.mu.Unlock()
		return Snapshot{Phase: PhaseIdle}, false, nil
	}
	if turnID != "" && rec.turnID != "" && rec.turnID != turnID {
		c.mu.Unlock()
		return rec.snapshot(), false, nil
	}
	ev := TurnEvent{
		ThreadID:  rec.threadID,
		Runtime:   rec.runtime,
		TurnID:    rec.turnID,
		Workspace: rec.workspace,
		Status:    status,
	}
	if ev.TurnID == "" {
		ev.TurnID = turnID
	}
	hooks := c.hooks
	delete(c.active, threadID)
	c.mu.Unlock()

	var notify func()
	if hooks != nil {
		notify = func() {
			hooks.AfterTurnComplete(context.Background(), ev)
		}
	}
	return Snapshot{ThreadID: threadID, Runtime: ev.Runtime, TurnID: ev.TurnID, Phase: PhaseIdle}, true, notify
}

// Snapshot returns the current execution snapshot for threadID, if tracked.
func (c *Coordinator) Snapshot(threadID string) (Snapshot, bool) {
	if c == nil || threadID == "" {
		return Snapshot{Phase: PhaseIdle}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	rec, ok := c.active[threadID]
	if !ok {
		return Snapshot{Phase: PhaseIdle}, false
	}
	return rec.snapshot(), true
}

// ActiveCount returns the number of executions currently in a non-idle phase.
func (c *Coordinator) ActiveCount() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.activeCountLocked()
}

func (c *Coordinator) activeCountLocked() int {
	n := 0
	for _, rec := range c.active {
		if rec.phase() != PhaseIdle {
			n++
		}
	}
	return n
}

// RestoringCount returns the number of workspaces currently executing a checkpoint restore.
func (c *Coordinator) RestoringCount() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.restoring)
}

func (c *Coordinator) activeInCanonicalWorkspaceLocked(want string) (Snapshot, bool) {
	if c.restoring[want] {
		return Snapshot{Phase: PhaseWorking}, true
	}
	for _, rec := range c.active {
		if rec.phase() == PhaseIdle {
			continue
		}
		// Fail closed if an active execution does not have a known workspace path yet.
		if rec.workspace == "" {
			return rec.snapshot(), true
		}
		if rec.workspace == want {
			return rec.snapshot(), true
		}
		if got, err := hoststate.CanonicalPath(rec.workspace); err == nil && got == want {
			return rec.snapshot(), true
		}
	}
	return Snapshot{Phase: PhaseIdle}, false
}

// ActiveInWorkspace reports whether any non-idle execution (or active checkpoint restore)
// across any runtime targets the same canonical workspace directory.
func (c *Coordinator) ActiveInWorkspace(workspace string) (Snapshot, bool) {
	if c == nil {
		return Snapshot{Phase: PhaseIdle}, false
	}
	want, err := hoststate.CanonicalPath(workspace)
	if err != nil {
		return Snapshot{Phase: PhaseIdle}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.activeInCanonicalWorkspaceLocked(want)
}

// AcquireRestore atomically verifies no execution or restore is active in workspace
// and marks the workspace as restoring until the returned release callback runs.
func (c *Coordinator) AcquireRestore(workspace string) (func(), bool) {
	if c == nil {
		return func() {}, true
	}
	want, err := hoststate.CanonicalPath(workspace)
	if err != nil {
		return nil, false
	}
	c.mu.Lock()
	if _, active := c.activeInCanonicalWorkspaceLocked(want); active {
		c.mu.Unlock()
		return nil, false
	}
	c.restoring[want] = true
	c.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			delete(c.restoring, want)
			c.mu.Unlock()
		})
	}, true
}

// ActiveIDs returns sorted thread IDs with non-idle executions.
func (c *Coordinator) ActiveIDs() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	out := make([]string, 0, len(c.active))
	for id, rec := range c.active {
		if rec.phase() != PhaseIdle {
			out = append(out, id)
		}
	}
	c.mu.RUnlock()
	sort.Strings(out)
	return out
}

// AnnotateReadResult normalizes active-turn wire fields across all runtimes.
func AnnotateReadResult(result map[string]any, active bool, turnID string, elapsedMs *int64, phase Phase) {
	if result == nil {
		return
	}
	result["active_turn"] = active
	if active {
		result["active_turn_id"] = turnID
		if elapsedMs != nil && *elapsedMs >= 0 {
			result["active_turn_elapsed_ms"] = *elapsedMs
		} else {
			delete(result, "active_turn_elapsed_ms")
		}
		if phase == "" || phase == PhaseIdle {
			phase = PhaseWorking
		}
		result["execution_phase"] = string(phase)
		return
	}
	result["active_turn_id"] = ""
	delete(result, "active_turn_elapsed_ms")
	result["execution_phase"] = string(PhaseIdle)
}

// ExecutionUpdatedParams builds the payload for the additive thread/execution/updated event.
func ExecutionUpdatedParams(threadID string, snap Snapshot, now time.Time) map[string]any {
	phase := snap.Phase
	if phase == "" {
		phase = PhaseIdle
	}
	params := map[string]any{
		"threadId":        threadID,
		"turnId":          snap.TurnID,
		"phase":           string(phase),
		"activeSubagents": snap.ActiveSubagents,
	}
	if !snap.StartedAt.IsZero() {
		elapsed := now.Sub(snap.StartedAt).Milliseconds()
		if elapsed < 0 {
			elapsed = 0
		}
		params["elapsedMs"] = elapsed
	}
	return params
}

func dedupStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}
