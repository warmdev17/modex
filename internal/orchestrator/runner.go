package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/conversation"
)

const (
	maxWarmTurnsPerRoleThread = 6
	maxWarmContextPercent     = 75
)

// StepRequest describes one role execution delegated to a host runtime adapter.
type StepRequest struct {
	RunID          string
	ConversationID string
	StepID         string
	Role           string
	Round          int
	Agent          string
	AccountID      string
	Model          string
	Effort         string
	Workspace      string
	Prompt         string
	ColdPrompt     string
	ReuseThreadID  string
	Attachments    []StepAttachment
	BaselineUsage  StepTokenUsage
	ParentExecID   string
	OnLiveUpdate   func(threadID, turnID string, status StepStatus, liveOutput string)
	OnLiveUsage    func(usage StepTokenUsage)
}

// StepResult returns the final outcome of a single orchestrated step.
type StepResult struct {
	ThreadID         string
	TurnID           string
	Output           string
	Status           string // "completed" | "failed" | "interrupted"
	Err              error
	ReusedThread     bool
	Usage            *StepTokenUsage
	ThreadCumulative *StepTokenUsage
}

// StepExecutor bridges orchestrator role steps onto Modex runtime adapters.
type StepExecutor interface {
	ExecuteStep(ctx context.Context, req StepRequest) StepResult
	InterruptStep(ctx context.Context, agent, threadID, turnID, workspace string)
}

// BindingRecorder records child role executions beneath a neutral conversation.
type BindingRecorder func(convID string, binding conversation.ExecutionBinding)

// StepCheckpointHooks captures workspace snapshots around mutating orchestrator steps
// without relying on single-chat turn hooks (which suppress child role threads).
type StepCheckpointHooks interface {
	CaptureBeforeStep(ctx context.Context, run Run, step RunStep, workspace string) error
	CaptureAfterStep(ctx context.Context, run Run, step RunStep, workspace string)
	DiscardPendingStep(run Run, step RunStep, workspace string)
}

// RunnerConfig configures an Orchestrator DAG Runner.
type RunnerConfig struct {
	StateDir    string
	Store       *RunStore
	Executor    StepExecutor
	Emit        func(method string, payload any)
	BindExec    BindingRecorder
	Checkpoints StepCheckpointHooks
}

type activeRunHandle struct {
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	stepMu    sync.Mutex
	curAgent  string
	curThread string
	curTurn   string
	curWS     string
}

type pipelineStage string

const (
	stagePlanner    pipelineStage = "planner"
	stageImplement  pipelineStage = "implement"
	stageDeployGate pipelineStage = "deploy_gate"
	stageDeployer   pipelineStage = "deployer"
)

// Runner executes bounded cross-provider multi-agent DAG workflows with clean
// pause/exit at user approval gates, git worktree isolation, and graceful shutdown.
type Runner struct {
	stateDir string
	store    *RunStore
	executor StepExecutor
	emitFn   func(string, any)
	bindFn   BindingRecorder
	cpHooks  StepCheckpointHooks
	wsGuard  func(run Run) error

	mu            sync.Mutex
	closing       bool
	active        map[string]*activeRunHandle
	cleaning      map[string]bool
	transitioning map[string]bool
	cancelWait    time.Duration
	wg            sync.WaitGroup
}

// NewRunner creates a Runner with the supplied stores and executor.
func NewRunner(cfg RunnerConfig) (*Runner, error) {
	if cfg.Store == nil {
		return nil, errors.New("orchestrator run store is required")
	}
	if cfg.Executor == nil {
		return nil, errors.New("orchestrator step executor is required")
	}
	return &Runner{
		stateDir:      cfg.StateDir,
		store:         cfg.Store,
		executor:      cfg.Executor,
		emitFn:        cfg.Emit,
		bindFn:        cfg.BindExec,
		cpHooks:       cfg.Checkpoints,
		active:        map[string]*activeRunHandle{},
		cleaning:      map[string]bool{},
		transitioning: map[string]bool{},
	}, nil
}

func (r *Runner) cancelWaitTimeout() time.Duration {
	if r != nil && r.cancelWait > 0 {
		return r.cancelWait
	}
	return 6 * time.Second
}

// SetCheckpointHooks installs or replaces the checkpoint hook adapter safely at runtime.
func (r *Runner) SetCheckpointHooks(hooks StepCheckpointHooks) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.cpHooks = hooks
	r.mu.Unlock()
}

// SetWorkspaceGuard installs an atomic workspace safety check evaluated under r.mu.Lock
// before transitioning a run into active execution.
func (r *Runner) SetWorkspaceGuard(guard func(run Run) error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.wsGuard = guard
	r.mu.Unlock()
}

// IsActive reports whether runID currently has an active runner execution or non-terminal active state.
func (r *Runner) IsActive(runID string) bool {
	if r == nil || !ValidRunID(runID) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.active[runID]; ok {
		return true
	}
	if r.transitioning[runID] {
		return true
	}
	if r.store == nil {
		return false
	}
	run, ok := r.store.Get(runID)
	return ok && run.Status.IsActive()
}

// ActiveCount returns the number of orchestrations actively executing (excluding paused approval gates).
func (r *Runner) ActiveCount() int {
	if r == nil {
		return 0
	}
	seen := map[string]struct{}{}
	r.mu.Lock()
	for id := range r.active {
		seen[id] = struct{}{}
	}
	for id := range r.cleaning {
		seen[id] = struct{}{}
	}
	for id := range r.transitioning {
		seen[id] = struct{}{}
	}
	store := r.store
	r.mu.Unlock()
	if store != nil {
		for _, run := range store.List("", "") {
			if run.Status.IsActive() {
				seen[run.ID] = struct{}{}
			}
		}
	}
	return len(seen)
}

// Close cancels all running orchestrations, interrupts active runtime steps, and waits cleanly.
func (r *Runner) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closing = true
	handles := make([]*activeRunHandle, 0, len(r.active))
	for _, h := range r.active {
		handles = append(handles, h)
	}
	r.mu.Unlock()

	for _, h := range handles {
		h.stepMu.Lock()
		agent, tid, turnID, ws := h.curAgent, h.curThread, h.curTurn, h.curWS
		h.stepMu.Unlock()
		h.cancel()
		if agent != "" && tid != "" {
			ictx, icancel := context.WithTimeout(context.Background(), 3*time.Second)
			r.executor.InterruptStep(ictx, agent, tid, turnID, ws)
			icancel()
		}
	}

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

// Start saves a newly initialized Run and starts executing from Planner (or Implementer if SkipPlanner).
func (r *Runner) Start(ctx context.Context, run Run, roles map[string]ResolvedRole) (Run, error) {
	if !ValidRunID(run.ID) {
		id, err := NewRunID()
		if err != nil {
			return Run{}, err
		}
		run.ID = id
	}
	now := time.Now().UnixMilli()
	if run.CreatedAt == 0 {
		run.CreatedAt = now
	}
	run.UpdatedAt = now
	if run.MaxReviewRounds <= 0 {
		run.MaxReviewRounds = defaultReviewRounds
	}
	if run.Status == "" {
		run.Status = RunRunning
	}

	stage := stagePlanner
	if run.Brief.SkipPlanner {
		if strings.TrimSpace(run.PlanText) == "" {
			if strings.TrimSpace(run.Brief.PlanSummary) != "" {
				run.PlanText = run.Brief.PlanSummary
			} else {
				run.PlanText = run.Goal
			}
		}
		stage = stageImplement
	}

	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return Run{}, errors.New("host is shutting down")
	}
	if _, exists := r.active[run.ID]; exists {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is already active")
	}
	if r.cleaning[run.ID] || r.transitioning[run.ID] {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run transition in progress")
	}
	if existing, ok := r.store.ActiveForConversation(run.ConversationID); ok && existing.ID != run.ID {
		r.mu.Unlock()
		return Run{}, errors.New("conversation already has an active orchestrator run")
	}
	if r.wsGuard != nil {
		if err := r.wsGuard(run); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
	}
	if err := r.store.Save(run); err != nil {
		r.mu.Unlock()
		return Run{}, err
	}
	h := r.registerActiveLocked(run.ID)
	r.mu.Unlock()

	r.emitUpdated(run)
	r.spawnPipeline(h, run.ID, cloneRoleMap(roles), stage, 1, "")
	return cloneRun(run), nil
}

// Approve handles user actions ("approve", "revise", "reject") at awaiting_plan_approval or awaiting_deploy_approval.
func (r *Runner) Approve(ctx context.Context, runID, action, feedback string, roles map[string]ResolvedRole) (Run, error) {
	act := strings.ToLower(strings.TrimSpace(action))
	if act != "approve" && act != "revise" && act != "reject" {
		return Run{}, errors.New("invalid approval action; expected approve, revise, or reject")
	}
	cleanFeedback := strings.TrimSpace(feedback)
	if act == "revise" && cleanFeedback == "" {
		cleanFeedback = "Please revise this step based on user feedback."
	}

	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return Run{}, errors.New("host is shutting down")
	}
	if _, busy := r.active[runID]; busy {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is currently executing")
	}
	if r.cleaning[runID] || r.transitioning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("cannot approve orchestrator run while transition or worktree cleanup is in progress")
	}
	run, ok := r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if !run.Status.IsAwaitingApproval() || run.PendingGate == nil {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is not waiting for approval")
	}
	gate := *run.PendingGate
	gateType := gate.Gate
	now := time.Now().UnixMilli()
	run.PendingGate = nil
	run.Error = ""
	run.UpdatedAt = now

	if act == "reject" {
		run.Status = RunCancelled
		run.CurrentStepID = ""
		run.FinishedAt = now
		if err := r.store.Save(run); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
		r.mu.Unlock()
		r.emitUpdated(run)
		return cloneRun(run), nil
	}

	var nextStage pipelineStage
	nextRound := 1
	switch gateType {
	case "plan_approval":
		if act == "approve" {
			nextStage = stageImplement
		} else {
			nextStage = stagePlanner
		}
	case "deploy_approval":
		if act == "approve" {
			nextStage = stageDeployer
		} else {
			nextStage = stageImplement
			nextRound = run.ReviewRound + 1
			if nextRound < 1 {
				nextRound = 1
			}
			if nextRound > run.MaxReviewRounds {
				run.MaxReviewRounds = nextRound
			}
		}
	case "budget_approval":
		if act == "revise" {
			r.mu.Unlock()
			return Run{}, errors.New("budget gate only supports approve or reject")
		}
		stageStr := strings.TrimSpace(gate.ResumeStage)
		if stageStr == "" {
			stageStr = string(stageImplement)
		}
		switch pipelineStage(stageStr) {
		case stagePlanner, stageImplement, stageDeployGate, stageDeployer:
			nextStage = pipelineStage(stageStr)
		default:
			r.mu.Unlock()
			return Run{}, fmt.Errorf("unknown resume stage %q", stageStr)
		}
		nextRound = maxInt(1, gate.ResumeRound)
		cleanFeedback = gate.ResumeFeedback
		if run.SoftTokenBudget > 0 {
			nextCount := run.BudgetAlertCount + 1
			if div := int(run.TokenUsage.TotalTokens / run.SoftTokenBudget); div > nextCount {
				nextCount = div
			}
			run.BudgetAlertCount = nextCount
		} else {
			run.BudgetAlertCount++
		}
	default:
		r.mu.Unlock()
		return Run{}, fmt.Errorf("unknown gate %q", gateType)
	}

	if nextStage == stageImplement {
		if err := ensureRequiredRolesReady(roles, RoleImplementer, RoleReviewer); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
	} else if nextStage == stagePlanner {
		if err := ensureRequiredRolesReady(roles, RolePlanner); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
	} else if (nextStage == stageDeployer || nextStage == stageDeployGate) && !run.SkipDeployer {
		if err := ensureRequiredRolesReady(roles, RoleDeployer); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
	}

	run.Status = RunRunning
	if r.wsGuard != nil {
		if err := r.wsGuard(run); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
	}
	if err := r.store.Save(run); err != nil {
		r.mu.Unlock()
		return Run{}, err
	}
	h := r.registerActiveLocked(run.ID)
	r.mu.Unlock()

	r.emitUpdated(run)
	r.spawnPipeline(h, run.ID, cloneRoleMap(roles), nextStage, nextRound, cleanFeedback)
	return cloneRun(run), nil
}

// Cancel interrupts an active run or cancels a run paused at an approval gate.
func (r *Runner) Cancel(runID string) (Run, error) {
	r.mu.Lock()
	run, ok := r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if run.Status.IsTerminal() {
		r.mu.Unlock()
		return cloneRun(run), nil
	}
	if r.transitioning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run transition is in progress; retry cancel")
	}
	h := r.active[runID]
	if h == nil {
		markRunCancelled(&run, time.Now().UnixMilli())
		if err := r.store.Save(run); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
		r.mu.Unlock()
		r.emitUpdated(run)
		return cloneRun(run), nil
	}

	h.stepMu.Lock()
	agent, tid, turnID, ws := h.curAgent, h.curThread, h.curTurn, h.curWS
	h.stepMu.Unlock()
	r.mu.Unlock()

	h.cancel()
	if agent != "" && tid != "" {
		ictx, icancel := context.WithTimeout(context.Background(), 5*time.Second)
		r.executor.InterruptStep(ictx, agent, tid, turnID, ws)
		icancel()
	}
	finished := false
	timer := time.NewTimer(r.cancelWaitTimeout())
	select {
	case <-h.done:
		finished = true
		timer.Stop()
	case <-timer.C:
	}

	r.mu.Lock()
	latest, exists := r.store.Get(runID)
	if !exists {
		if finished && r.active[runID] == h {
			delete(r.active, runID)
		}
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if curActive := r.active[runID]; curActive != nil && curActive != h {
		r.mu.Unlock()
		return cloneRun(latest), nil
	}
	emitted := false
	if !latest.Status.IsTerminal() {
		markRunCancelled(&latest, time.Now().UnixMilli())
		// Leave r.active[runID] intact until spawnPipeline's deferred detachActive
		// runs if the worker goroutine is still unwinding.
		if finished && r.active[runID] == h {
			delete(r.active, runID)
		}
		if err := r.store.Save(latest); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
		emitted = true
	} else if finished && r.active[runID] == h {
		delete(r.active, runID)
	}
	r.mu.Unlock()

	if emitted {
		r.emitUpdated(latest)
	}
	return cloneRun(latest), nil
}

// Retry resumes a failed or cancelled run from the point where it stopped.
func (r *Runner) Retry(ctx context.Context, runID string, roles map[string]ResolvedRole) (Run, error) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return Run{}, errors.New("host is shutting down")
	}
	if _, busy := r.active[runID]; busy {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is already active")
	}
	if r.cleaning[runID] || r.transitioning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("cannot retry orchestrator run while transition or worktree cleanup is in progress")
	}
	run, ok := r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if run.Status != RunFailed && run.Status != RunCancelled {
		r.mu.Unlock()
		return Run{}, errors.New("only failed or cancelled runs can be retried")
	}
	if existing, active := r.store.ActiveForConversation(run.ConversationID); active && existing.ID != run.ID {
		r.mu.Unlock()
		return Run{}, errors.New("conversation already has another active orchestrator run")
	}

	stage, startRound, feedback := determineRetryStage(run)
	required := requiredRolesFromStage(stage, run.SkipDeployer)
	if err := ensureRequiredRolesReady(roles, required...); err != nil {
		r.mu.Unlock()
		return Run{}, err
	}

	if run.WorktreeIsolation && run.WorktreePath != "" {
		if info, err := os.Stat(run.WorktreePath); err != nil || !info.IsDir() {
			run.WorktreePath = ""
		}
	}
	run.Status = RunRunning
	run.Error = ""
	run.PendingGate = nil
	run.FinishedAt = 0
	run.UpdatedAt = time.Now().UnixMilli()
	if r.wsGuard != nil {
		if err := r.wsGuard(run); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
	}
	if err := r.store.Save(run); err != nil {
		r.mu.Unlock()
		return Run{}, err
	}
	h := r.registerActiveLocked(run.ID)
	r.mu.Unlock()

	r.emitUpdated(run)
	r.spawnPipeline(h, run.ID, cloneRoleMap(roles), stage, startRound, feedback)
	return cloneRun(run), nil
}

// FollowUpOption configures optional run policy updates applied on follow-up iterations.
type FollowUpOption func(*Run)

// WithFollowUpPolicy updates warm-thread reuse and soft token budget policy from host config.
func WithFollowUpPolicy(reuseRoleThreads bool, softTokenBudget int64) FollowUpOption {
	return func(r *Run) {
		prevBudget := r.SoftTokenBudget
		nextBudget := sanitizeSoftTokenBudget(softTokenBudget)
		r.ReuseRoleThreads = reuseRoleThreads
		r.SoftTokenBudget = nextBudget
		if nextBudget != prevBudget {
			if nextBudget > 0 {
				r.BudgetAlertCount = int(r.TokenUsage.TotalTokens / nextBudget)
			} else {
				r.BudgetAlertCount = 0
			}
		}
	}
}

// WithFollowUpAttachments attaches multimodal image/file references to the follow-up iteration.
func WithFollowUpAttachments(attachments []StepAttachment) FollowUpOption {
	return func(r *Run) {
		r.PendingAttachments = SanitizeStepAttachments(attachments)
	}
}

// FollowUp appends a user follow-up turn to a completed, failed, or cancelled run
// and continues execution inside the same conversation and workspace/worktree.
func (r *Runner) FollowUp(ctx context.Context, runID, message string, replan bool, roles map[string]ResolvedRole, opts ...FollowUpOption) (Run, error) {
	msg := truncateUTF8Bytes(strings.TrimSpace(message), 24*1024)
	if msg == "" {
		return Run{}, errors.New("follow-up message is required")
	}

	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return Run{}, errors.New("host is shutting down")
	}
	if _, busy := r.active[runID]; busy {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is already active")
	}
	if r.cleaning[runID] || r.transitioning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("cannot follow up while transition or worktree cleanup is in progress")
	}
	run, ok := r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if !run.Status.IsTerminal() {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is still active or awaiting approval")
	}
	if existing, active := r.store.ActiveForConversation(run.ConversationID); active && existing.ID != run.ID {
		r.mu.Unlock()
		return Run{}, errors.New("conversation already has another active orchestrator run")
	}

	stage := stageImplement
	if replan {
		stage = stagePlanner
	}
	required := requiredRolesFromStage(stage, run.SkipDeployer)
	if err := ensureRequiredRolesReady(roles, required...); err != nil {
		r.mu.Unlock()
		return Run{}, err
	}

	if r.transitioning == nil {
		r.transitioning = map[string]bool{}
	}
	r.transitioning[runID] = true
	wtIsolation := run.WorktreeIsolation
	wtPath := run.WorktreePath
	ws := run.Workspace
	r.mu.Unlock()

	clearedWT := false
	if wtIsolation && wtPath != "" {
		if info, err := os.Stat(wtPath); err != nil || !info.IsDir() {
			wtPath = ""
			clearedWT = true
		}
	}
	inspectWS := ResolveStepWorkspace(ctx, wtPath, ws)
	var gitBranch, gitStatus, capturedTreeSHA string
	if replan {
		_, gitBranch, gitStatus, _ = InspectGitWorkspace(ctx, inspectWS)
	}
	// Snapshot current workspace/worktree state before follow-up edits begin so
	// the follow-up's first Reviewer diffs only changes from this iteration.
	if !wtIsolation || wtPath != "" {
		if treeSHA, okTree := CaptureWorktreeTree(ctx, inspectWS); okTree {
			capturedTreeSHA = treeSHA
		}
	}

	r.mu.Lock()
	delete(r.transitioning, runID)
	if r.closing {
		r.mu.Unlock()
		return Run{}, errors.New("host is shutting down")
	}
	if _, busy := r.active[runID]; busy {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is already active")
	}
	if r.cleaning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("cannot follow up while worktree cleanup is in progress")
	}
	run, ok = r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if !run.Status.IsTerminal() {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is still active or awaiting approval")
	}
	if existing, active := r.store.ActiveForConversation(run.ConversationID); active && existing.ID != run.ID {
		r.mu.Unlock()
		return Run{}, errors.New("conversation already has another active orchestrator run")
	}
	if err := ensureRequiredRolesReady(roles, required...); err != nil {
		r.mu.Unlock()
		return Run{}, err
	}
	if clearedWT {
		run.WorktreePath = ""
	}
	if replan {
		run.Brief.GitBranch = gitBranch
		run.Brief.GitStatusSummary = gitStatus
	}
	run.LastReviewTreeSHA = capturedTreeSHA
	run.PendingAttachments = nil
	for _, opt := range opts {
		if opt != nil {
			opt(&run)
		}
	}

	prevSummary := strings.TrimSpace(run.FinalSummary)
	if prevSummary == "" {
		for i := len(run.Steps) - 1; i >= 0; i-- {
			st := run.Steps[i]
			if st.Role == RoleUser {
				break
			}
			if st.Status == StepCompleted && strings.TrimSpace(st.Output) != "" {
				prevSummary = strings.TrimSpace(st.Output)
				break
			}
		}
	}
	if prevSummary != "" {
		run.Brief.PlanSummary = "Previous iteration summary:\n" + truncateUTF8Bytes(prevSummary, 12*1024)
	} else {
		run.Brief.PlanSummary = ""
	}
	run.Brief.SkipPlanner = !replan
	run.PlanText = ""

	now := time.Now().UnixMilli()
	userStep := RunStep{
		ID:          nextStepID(run),
		Role:        RoleUser,
		Round:       0,
		Status:      StepCompleted,
		Summary:     truncateRunes(msg, maxSummaryRunes),
		Output:      msg,
		Attachments: CloneStepAttachments(run.PendingAttachments),
		StartedAt:   now,
		FinishedAt:  now,
	}
	run.Steps = append(run.Steps, userStep)
	run.Goal = msg
	run.Status = RunRunning
	run.CurrentStepID = ""
	run.PendingGate = nil
	run.Error = ""
	run.FinalSummary = ""
	run.ReviewRound = 0
	run.FinishedAt = 0
	run.UpdatedAt = now
	if r.wsGuard != nil {
		if err := r.wsGuard(run); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
	}
	if err := r.store.Save(run); err != nil {
		r.mu.Unlock()
		return Run{}, err
	}
	h := r.registerActiveLocked(run.ID)
	r.mu.Unlock()

	r.emitUpdated(run)
	r.spawnPipeline(h, run.ID, cloneRoleMap(roles), stage, 1, "")
	return cloneRun(run), nil
}

// Cleanup removes any isolated worktree associated with a non-active run.
func (r *Runner) Cleanup(ctx context.Context, runID string) (Run, error) {
	r.mu.Lock()
	if _, busy := r.active[runID]; busy {
		r.mu.Unlock()
		return Run{}, errors.New("cannot clean up worktree while orchestrator run is active")
	}
	if r.cleaning[runID] || r.transitioning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("worktree cleanup or transition already in progress")
	}
	run, ok := r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if run.Status.IsActive() {
		r.mu.Unlock()
		return Run{}, errors.New("cannot clean up worktree while orchestrator run is active")
	}
	if run.WorktreePath == "" {
		r.mu.Unlock()
		return cloneRun(run), nil
	}
	r.cleaning[runID] = true
	ws := run.Workspace
	wtPath := run.WorktreePath
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		delete(r.cleaning, runID)
		r.mu.Unlock()
	}()

	if err := CleanupWorktree(ctx, r.stateDir, ws, wtPath); err != nil {
		return Run{}, err
	}

	r.mu.Lock()
	latest, ok := r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	latest.WorktreePath = ""
	latest.UpdatedAt = time.Now().UnixMilli()
	if err := r.store.Save(latest); err != nil {
		r.mu.Unlock()
		return Run{}, err
	}
	r.mu.Unlock()

	r.emitUpdated(latest)
	return cloneRun(latest), nil
}

// Delete removes a terminal orchestrator run record after best-effort cleanup of its
// isolated worktree. It refuses active, awaiting-gate, transitioning, or cleaning runs.
func (r *Runner) Delete(ctx context.Context, runID string) (Run, error) {
	if r == nil || r.store == nil {
		return Run{}, errors.New("orchestrator runner unavailable")
	}
	if !ValidRunID(runID) {
		return Run{}, errors.New("invalid orchestrator run id")
	}
	r.mu.Lock()
	if _, busy := r.active[runID]; busy {
		r.mu.Unlock()
		return Run{}, errors.New("cannot delete an active orchestrator run; cancel it first")
	}
	if r.transitioning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is currently transitioning; try again")
	}
	if r.cleaning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator worktree cleanup already in progress")
	}
	cur, ok := r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if !cur.Status.IsTerminal() {
		r.mu.Unlock()
		return Run{}, errors.New("only completed, failed, or cancelled runs can be deleted; cancel it first")
	}
	r.transitioning[runID] = true
	r.cleaning[runID] = true
	ws := cur.Workspace
	wtPath := cur.WorktreePath
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		delete(r.transitioning, runID)
		delete(r.cleaning, runID)
		r.mu.Unlock()
	}()

	if strings.TrimSpace(wtPath) != "" {
		if err := CleanupWorktree(ctx, r.stateDir, ws, wtPath); err != nil {
			return Run{}, err
		}
	}

	deleted, ok, err := r.store.Delete(runID)
	if err != nil {
		return Run{}, err
	}
	if !ok {
		return Run{}, errors.New("orchestrator run not found")
	}
	r.emitDeleted(deleted)
	return deleted, nil
}

// OnWorkspaceRestored invalidates stale review diff baselines after a workspace checkpoint restore.
func (r *Runner) OnWorkspaceRestored(runID string) {
	if r == nil || !ValidRunID(runID) {
		return
	}
	r.mu.Lock()
	run, ok := r.store.Get(runID)
	if !ok || run.Status.IsActive() {
		r.mu.Unlock()
		return
	}
	if run.LastReviewTreeSHA == "" {
		r.mu.Unlock()
		return
	}
	run.LastReviewTreeSHA = ""
	run.UpdatedAt = time.Now().UnixMilli()
	if err := r.store.Save(run); err != nil {
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	r.emitUpdated(run)
}

func (r *Runner) registerActiveLocked(runID string) *activeRunHandle {
	ctx, cancel := context.WithCancel(context.Background())
	h := &activeRunHandle{
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	r.active[runID] = h
	r.wg.Add(1)
	return h
}

func (r *Runner) detachActive(runID string, h *activeRunHandle) {
	r.mu.Lock()
	if r.active[runID] == h {
		delete(r.active, runID)
	}
	r.mu.Unlock()
}

func (r *Runner) spawnPipeline(h *activeRunHandle, runID string, roles map[string]ResolvedRole, stage pipelineStage, startRound int, initialFeedback string) {
	go func() {
		defer r.wg.Done()
		defer close(h.done)
		defer func() {
			r.detachActive(runID, h)
			if h != nil {
				h.cancel()
			}
		}()
		r.runPipeline(h, runID, roles, stage, startRound, initialFeedback)
	}()
}

func (r *Runner) activeRunSnapshot(runID string, h *activeRunHandle) (Run, bool) {
	if h == nil {
		return Run{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[runID] != h || h.ctx.Err() != nil {
		return Run{}, false
	}
	cur, ok := r.store.Get(runID)
	if !ok || cur.Status.IsTerminal() {
		return Run{}, false
	}
	return cur, true
}

func (r *Runner) mutateActiveRun(
	runID string,
	h *activeRunHandle,
	detach bool,
	allowCancelledCtx bool,
	mutate func(*Run) (emit bool, err error),
) (Run, bool) {
	return r.mutateActiveRunMaybeDetach(runID, h, allowCancelledCtx, func(cur *Run) (bool, bool, error) {
		emit, err := mutate(cur)
		return emit, detach, err
	})
}

func (r *Runner) mutateActiveRunMaybeDetach(
	runID string,
	h *activeRunHandle,
	allowCancelledCtx bool,
	mutate func(*Run) (emit bool, detach bool, err error),
) (Run, bool) {
	if h == nil {
		return Run{}, false
	}
	r.mu.Lock()
	if r.active[runID] != h {
		r.mu.Unlock()
		return Run{}, false
	}
	if !allowCancelledCtx && h.ctx.Err() != nil {
		r.mu.Unlock()
		return Run{}, false
	}
	cur, ok := r.store.Get(runID)
	if !ok || cur.Status.IsTerminal() {
		r.mu.Unlock()
		return Run{}, false
	}
	emit, detach, err := mutate(&cur)
	if err != nil {
		r.mu.Unlock()
		return Run{}, false
	}
	if err := r.store.Save(cur); err != nil {
		r.mu.Unlock()
		return Run{}, false
	}
	if detach && r.active[runID] == h {
		delete(r.active, runID)
	}
	r.mu.Unlock()
	if emit {
		r.emitUpdated(cur)
	}
	return cloneRun(cur), true
}
