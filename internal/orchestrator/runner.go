package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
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

	mu       sync.Mutex
	closing  bool
	active   map[string]*activeRunHandle
	cleaning map[string]bool
	wg       sync.WaitGroup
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
		stateDir: cfg.StateDir,
		store:    cfg.Store,
		executor: cfg.Executor,
		emitFn:   cfg.Emit,
		bindFn:   cfg.BindExec,
		cpHooks:  cfg.Checkpoints,
		active:   map[string]*activeRunHandle{},
		cleaning: map[string]bool{},
	}, nil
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
	if r.cleaning[run.ID] {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator worktree cleanup in progress")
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
	if r.cleaning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("cannot approve orchestrator run while worktree cleanup is in progress")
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
	select {
	case <-h.done:
	case <-time.After(6 * time.Second):
	}

	r.mu.Lock()
	latest, exists := r.store.Get(runID)
	if !exists {
		if r.active[runID] == h {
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
		if r.active[runID] == h {
			delete(r.active, runID)
		}
		if err := r.store.Save(latest); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
		emitted = true
	} else if r.active[runID] == h {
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
	if r.cleaning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("cannot retry orchestrator run while worktree cleanup is in progress")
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
	if r.cleaning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("cannot follow up while worktree cleanup is in progress")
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

	if run.WorktreeIsolation && run.WorktreePath != "" {
		if info, err := os.Stat(run.WorktreePath); err != nil || !info.IsDir() {
			run.WorktreePath = ""
		}
	}
	inspectWS := ResolveStepWorkspace(ctx, run.WorktreePath, run.Workspace)
	if replan {
		_, gitBranch, gitStatus, _ := InspectGitWorkspace(ctx, inspectWS)
		run.Brief.GitBranch = gitBranch
		run.Brief.GitStatusSummary = gitStatus
	}
	// Snapshot current workspace/worktree state before follow-up edits begin so
	// the follow-up's first Reviewer diffs only changes from this iteration.
	run.LastReviewTreeSHA = ""
	if !run.WorktreeIsolation || run.WorktreePath != "" {
		if treeSHA, okTree := CaptureWorktreeTree(ctx, inspectWS); okTree {
			run.LastReviewTreeSHA = treeSHA
		}
	}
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
	if r.cleaning[runID] {
		r.mu.Unlock()
		return Run{}, errors.New("worktree cleanup already in progress")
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

func (r *Runner) runPipeline(h *activeRunHandle, runID string, roles map[string]ResolvedRole, stage pipelineStage, startRound int, feedback string) {
	ctx := h.ctx
	if stage == stagePlanner {
		run, ok := r.activeRunSnapshot(runID, h)
		if !ok {
			return
		}
		plannerWS := ResolveStepWorkspace(ctx, run.WorktreePath, run.Workspace)
		coldPrompt := buildPlannerPrompt(run, feedback)
		warmPrompt := ""
		if strings.TrimSpace(feedback) != "" && hasCurrentIterRoleStep(run, RolePlanner) {
			warmPrompt = buildWarmPlannerRevisionPrompt(feedback)
		} else if hasUserStepInRun(run) {
			warmPrompt = buildWarmPlannerFollowUpPrompt(run, feedback)
		}
		step, res, okRun := r.executeAndRecordStep(h, runID, RolePlanner, 1, roles[RolePlanner], plannerWS, warmPrompt, coldPrompt, "")
		if !okRun {
			return
		}
		updated, ok := r.mutateActiveRun(runID, h, run.RequirePlanApproval, false, func(cur *Run) (bool, error) {
			now := time.Now().UnixMilli()
			cur.PlanText = res.Output
			cur.UpdatedAt = now
			if cur.RequirePlanApproval {
				cur.Status = RunAwaitingPlanApproval
				cur.CurrentStepID = ""
				cur.PendingGate = &PendingGate{
					Gate:       "plan_approval",
					StepID:     step.ID,
					Title:      "Plan approval required",
					Summary:    truncateRunes(res.Output, maxSummaryRunes),
					PromptedAt: now,
				}
			}
			return true, nil
		})
		if !ok || updated.Status == RunAwaitingPlanApproval {
			return
		}
		if r.maybePauseForBudget(runID, h, stageImplement, 1, "") {
			return
		}
		stage = stageImplement
		startRound = 1
		feedback = ""
	}

	if stage == stageImplement {
		run, ok := r.activeRunSnapshot(runID, h)
		if !ok {
			return
		}
		if run.WorktreeIsolation && run.WorktreePath == "" {
			wtRoot, _, branch, note, err := CreateIsolatedWorktree(ctx, r.stateDir, run.ID, run.Workspace)
			if err != nil {
				r.failActiveRun(runID, h, fmt.Sprintf("Worktree setup failed: %v", err))
				return
			}
			saved, ok := r.mutateActiveRun(runID, h, false, false, func(cur *Run) (bool, error) {
				cur.WorktreePath = wtRoot
				cur.WorktreeBranch = branch
				cur.LastReviewTreeSHA = ""
				if note != "" {
					cur.WorktreeFallbackNote = note
				}
				cur.UpdatedAt = time.Now().UnixMilli()
				return true, nil
			})
			if !ok {
				if wtRoot != "" {
					r.mu.Lock()
					canClean := r.active[runID] == h || (r.active[runID] == nil && !r.cleaning[runID])
					r.mu.Unlock()
					if canClean {
						_ = CleanupWorktree(context.Background(), r.stateDir, run.Workspace, wtRoot)
					}
				}
				return
			}
			run = saved
		}
		effectiveWS := ResolveStepWorkspace(ctx, run.WorktreePath, run.Workspace)
		if startRound <= 0 {
			startRound = 1
		}
		maxRounds := run.MaxReviewRounds
		if maxRounds <= 0 {
			maxRounds = defaultReviewRounds
		}

		var lastReviewerOutput string
		var lastReviewStepID string
		lastVerdict := "approved"

		for round := startRound; round <= maxRounds; round++ {
			roundRun, ok := r.mutateActiveRun(runID, h, false, false, func(cur *Run) (bool, error) {
				cur.ReviewRound = round
				cur.UpdatedAt = time.Now().UnixMilli()
				return true, nil
			})
			if !ok {
				return
			}

			implParent := lastPlannerOrPrevStepID(roundRun)
			coldImplPrompt := buildImplementerPrompt(roundRun, round, feedback)
			warmImplPrompt := ""
			if round > 1 && strings.TrimSpace(feedback) != "" {
				warmImplPrompt = buildWarmImplementerReviewPrompt(roundRun, round, feedback)
			} else if round == 1 && hasUserStepInRun(roundRun) {
				warmImplPrompt = buildWarmImplementerFollowUpPrompt(roundRun, feedback)
			}
			implStep, implRes, okImpl := r.executeAndRecordStep(h, runID, RoleImplementer, round, roles[RoleImplementer], effectiveWS, warmImplPrompt, coldImplPrompt, implParent)
			if !okImpl {
				return
			}

			revRun, ok := r.activeRunSnapshot(runID, h)
			if !ok {
				return
			}
			diffSummary, newTreeSHA, usedDelta := WorkspaceDeltaDiffSummary(ctx, effectiveWS, revRun.LastReviewTreeSHA, defaultDiffCapBytes)
			coldRevPrompt := buildReviewerPromptWithDelta(revRun, round, implRes.Output, diffSummary, usedDelta)
			warmRevPrompt := ""
			if round > 1 && hasCurrentIterRoleStep(revRun, RoleReviewer) {
				warmRevPrompt = buildWarmReviewerRoundPrompt(revRun, round, implRes.Output, diffSummary, usedDelta)
			} else if round == 1 && hasUserStepInRun(revRun) {
				warmRevPrompt = buildWarmReviewerFollowUpPrompt(revRun, round, implRes.Output, diffSummary, usedDelta)
			}
			revStep, revRes, okRev := r.executeAndRecordStep(h, runID, RoleReviewer, round, roles[RoleReviewer], effectiveWS, warmRevPrompt, coldRevPrompt, implStep.ID)
			if !okRev {
				return
			}

			verdict := ParseReviewVerdict(revRes.Output)
			if !r.stampStepVerdictAndReviewTree(runID, h, revStep.ID, verdict, newTreeSHA) {
				return
			}
			lastReviewerOutput = revRes.Output
			lastReviewStepID = revStep.ID
			lastVerdict = verdict
			if verdict == "approved" {
				break
			}
			feedback = revRes.Output
			if round < maxRounds {
				if r.maybePauseForBudget(runID, h, stageImplement, round+1, feedback) {
					return
				}
			}
		}

		afterLoop, ok := r.activeRunSnapshot(runID, h)
		if !ok {
			return
		}
		if lastVerdict != "approved" && !afterLoop.RequireDeployApproval && afterLoop.SkipDeployer {
			r.failActiveRun(runID, h, fmt.Sprintf("Reviewer still requested changes after %d rounds.", maxRounds))
			return
		}
		if afterLoop.RequireDeployApproval || lastVerdict != "approved" {
			summary := truncateRunes(lastReviewerOutput, maxSummaryRunes)
			if lastVerdict != "approved" {
				summary = truncateRunes(fmt.Sprintf("Reached max %d review rounds without explicit approval. Review before proceeding: %s", maxRounds, lastReviewerOutput), maxSummaryRunes)
			}
			_, _ = r.mutateActiveRun(runID, h, true, false, func(cur *Run) (bool, error) {
				now := time.Now().UnixMilli()
				cur.Status = RunAwaitingDeployApproval
				cur.CurrentStepID = ""
				cur.PendingGate = &PendingGate{
					Gate:       "deploy_approval",
					StepID:     lastReviewStepID,
					Title:      "Deploy & verification approval",
					Summary:    summary,
					PromptedAt: now,
				}
				cur.UpdatedAt = now
				return true, nil
			})
			return
		}
		if !afterLoop.SkipDeployer {
			if r.maybePauseForBudget(runID, h, stageDeployer, maxInt(1, afterLoop.ReviewRound), "") {
				return
			}
		}
		stage = stageDeployer
	}

	if stage == stageDeployGate {
		run, ok := r.activeRunSnapshot(runID, h)
		if !ok {
			return
		}
		lastRev := latestStepByRole(run, RoleReviewer)
		unapprovedExhausted := lastRev != nil && lastRev.Verdict != "approved"
		if unapprovedExhausted && !run.RequireDeployApproval && run.SkipDeployer {
			r.failActiveRun(runID, h, fmt.Sprintf("Reviewer still requested changes after %d rounds.", maxInt(1, run.MaxReviewRounds)))
			return
		}
		if run.RequireDeployApproval || unapprovedExhausted {
			revOut := latestOutputByRole(run, RoleReviewer)
			summary := "Review implementation and approve final verification."
			if unapprovedExhausted {
				summary = truncateRunes(fmt.Sprintf("Reached max %d review rounds without explicit approval. Review before proceeding: %s", maxInt(1, run.MaxReviewRounds), revOut), maxSummaryRunes)
			} else if strings.TrimSpace(revOut) != "" {
				summary = truncateRunes(revOut, maxSummaryRunes)
			}
			stepID := lastStepID(run)
			_, _ = r.mutateActiveRun(runID, h, true, false, func(cur *Run) (bool, error) {
				now := time.Now().UnixMilli()
				cur.Status = RunAwaitingDeployApproval
				cur.CurrentStepID = ""
				cur.PendingGate = &PendingGate{
					Gate:       "deploy_approval",
					StepID:     stepID,
					Title:      "Deploy & verification approval",
					Summary:    summary,
					PromptedAt: now,
				}
				cur.UpdatedAt = now
				return true, nil
			})
			return
		}
		if !run.SkipDeployer {
			if r.maybePauseForBudget(runID, h, stageDeployer, maxInt(1, run.ReviewRound), "") {
				return
			}
		}
		stage = stageDeployer
	}

	if stage == stageDeployer {
		run, ok := r.activeRunSnapshot(runID, h)
		if !ok {
			return
		}
		deployAssign, hasDeployer := roles[RoleDeployer]
		if run.SkipDeployer || !hasDeployer || strings.TrimSpace(deployAssign.Agent) == "" {
			_, _ = r.mutateActiveRun(runID, h, true, false, func(cur *Run) (bool, error) {
				now := time.Now().UnixMilli()
				cur.Status = RunCompleted
				cur.CurrentStepID = ""
				cur.PendingGate = nil
				cur.FinishedAt = now
				cur.UpdatedAt = now
				if strings.TrimSpace(cur.FinalSummary) == "" {
					cur.FinalSummary = buildDefaultFinalSummary(*cur)
				}
				return true, nil
			})
			return
		}

		effectiveWS := ResolveStepWorkspace(ctx, run.WorktreePath, run.Workspace)
		reviewOut := latestOutputByRole(run, RoleReviewer)
		coldDepPrompt := buildDeployerPrompt(run, reviewOut)
		warmDepPrompt := ""
		if hasUserStepInRun(run) {
			warmDepPrompt = buildWarmDeployerPrompt(run, reviewOut)
		}
		_, depRes, okDep := r.executeAndRecordStep(h, runID, RoleDeployer, maxInt(1, run.ReviewRound), deployAssign, effectiveWS, warmDepPrompt, coldDepPrompt, lastStepID(run))
		if !okDep {
			return
		}

		_, _ = r.mutateActiveRun(runID, h, true, false, func(cur *Run) (bool, error) {
			now := time.Now().UnixMilli()
			cur.Status = RunCompleted
			cur.CurrentStepID = ""
			cur.PendingGate = nil
			cur.FinalSummary = depRes.Output
			cur.FinishedAt = now
			cur.UpdatedAt = now
			return true, nil
		})
	}
}

func (r *Runner) maybePauseForBudget(runID string, h *activeRunHandle, resumeStage pipelineStage, resumeRound int, resumeFeedback string) bool {
	paused := false
	_, _ = r.mutateActiveRunMaybeDetach(runID, h, false, func(cur *Run) (bool, bool, error) {
		if cur.SoftTokenBudget <= 0 {
			return false, false, errors.New("budget disabled")
		}
		threshold := cur.SoftTokenBudget * int64(cur.BudgetAlertCount+1)
		if cur.TokenUsage.TotalTokens < threshold {
			return false, false, errors.New("under budget")
		}
		paused = true
		now := time.Now().UnixMilli()
		cur.Status = RunAwaitingBudgetApproval
		cur.CurrentStepID = ""
		cur.PendingGate = &PendingGate{
			Gate:           "budget_approval",
			StepID:         lastStepID(*cur),
			Title:          "Token budget threshold reached",
			Summary:        formatBudgetGateSummary(*cur, threshold),
			ResumeStage:    string(resumeStage),
			ResumeRound:    maxInt(1, resumeRound),
			ResumeFeedback: truncateUTF8Bytes(resumeFeedback, 16*1024),
			PromptedAt:     now,
		}
		cur.UpdatedAt = now
		return true, true, nil
	})
	return paused
}

func formatBudgetGateSummary(run Run, threshold int64) string {
	used := formatShortTokens(run.TokenUsage.TotalTokens)
	limit := formatShortTokens(threshold)
	if !run.TokenUsage.Estimated {
		denom := run.TokenUsage.InputTokens + run.TokenUsage.CachedInputTokens + run.TokenUsage.CacheWriteTokens
		if denom > 0 && run.TokenUsage.CachedInputTokens > 0 {
			pct := run.TokenUsage.CachedInputTokens * 100 / denom
			return fmt.Sprintf("Spent %s tokens (soft budget threshold: %s; %d%% cached).", used, limit, pct)
		}
	} else if run.TokenUsage.Estimated {
		return fmt.Sprintf("Spent ~%s estimated tokens (soft budget threshold: %s).", used, limit)
	}
	return fmt.Sprintf("Spent %s tokens (soft budget threshold: %s).", used, limit)
}

func formatShortTokens(v int64) string {
	switch {
	case v >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(v)/1_000_000.0)
	case v >= 1_000:
		return fmt.Sprintf("%.1fk", float64(v)/1_000.0)
	default:
		return strconv.FormatInt(v, 10)
	}
}

func selectReusableRoleThread(run Run, role string, assign ResolvedRole, workspace string) (RoleThreadState, bool) {
	if !run.ReuseRoleThreads || len(run.RoleThreads) == 0 {
		return RoleThreadState{}, false
	}
	lease, ok := run.RoleThreads[role]
	if !ok || strings.TrimSpace(lease.ThreadID) == "" {
		return RoleThreadState{}, false
	}
	if lease.Agent != assign.Agent ||
		normalizeAccountID(lease.AccountID) != normalizeAccountID(assign.AccountID) ||
		strings.TrimSpace(lease.Model) != strings.TrimSpace(assign.Model) ||
		strings.TrimSpace(lease.Effort) != strings.TrimSpace(assign.Effort) ||
		strings.TrimSpace(lease.Workspace) != strings.TrimSpace(workspace) {
		return RoleThreadState{}, false
	}
	if lease.TurnCount >= maxWarmTurnsPerRoleThread {
		return RoleThreadState{}, false
	}
	if lease.ContextWindow > 0 && lease.LastContextTokens > 0 {
		if lease.LastContextTokens*100/lease.ContextWindow >= maxWarmContextPercent {
			return RoleThreadState{}, false
		}
	}
	return lease, true
}

func addStepTokenUsage(a, b StepTokenUsage) StepTokenUsage {
	out := StepTokenUsage{
		InputTokens:       a.InputTokens + b.InputTokens,
		CachedInputTokens: a.CachedInputTokens + b.CachedInputTokens,
		CacheWriteTokens:  a.CacheWriteTokens + b.CacheWriteTokens,
		OutputTokens:      a.OutputTokens + b.OutputTokens,
		ReasoningTokens:   a.ReasoningTokens + b.ReasoningTokens,
		TotalTokens:       a.TotalTokens + b.TotalTokens,
		ContextTokens:     b.ContextTokens,
		ContextWindow:     b.ContextWindow,
		Estimated:         a.Estimated || b.Estimated,
	}
	if out.ContextTokens == 0 {
		out.ContextTokens = a.ContextTokens
	}
	if out.ContextWindow == 0 {
		out.ContextWindow = a.ContextWindow
	}
	return SanitizeStepTokenUsage(out)
}

func shouldCaptureStepCheckpoint(role string) bool {
	return role == RoleImplementer || role == RoleDeployer
}

func (r *Runner) executeAndRecordStep(
	h *activeRunHandle,
	runID, role string,
	round int,
	assign ResolvedRole,
	workspace string,
	warmPrompt string,
	coldPrompt string,
	parentExecID string,
) (RunStep, StepResult, bool) {
	ctx := h.ctx
	now := time.Now().UnixMilli()

	var startedStep RunStep
	var stepID string
	var convID string
	var stepAttachments []StepAttachment
	cur, ok := r.mutateActiveRun(runID, h, false, false, func(run *Run) (bool, error) {
		if run.Status == RunCancelled {
			return false, errors.New("run cancelled")
		}
		stepID = nextStepID(*run)
		step := RunStep{
			ID:           stepID,
			Role:         role,
			Round:        round,
			Agent:        assign.Agent,
			AgentLabel:   assign.AgentLabel,
			AccountID:    assign.AccountID,
			AccountLabel: assign.AccountLabel,
			Model:        assign.Model,
			Effort:       assign.Effort,
			WorktreePath: workspace,
			Status:       StepRunning,
			StartedAt:    now,
		}
		if (role == RoleImplementer || role == RolePlanner) && round == 1 && len(run.PendingAttachments) > 0 {
			stepAttachments = CloneStepAttachments(run.PendingAttachments)
		}
		startedStep = step
		run.Steps = append(run.Steps, step)
		run.CurrentStepID = stepID
		run.Status = RunRunning
		run.UpdatedAt = now
		convID = run.ConversationID
		return true, nil
	})
	if !ok {
		return RunStep{}, StepResult{}, false
	}

	lease, hasLease := selectReusableRoleThread(cur, role, assign, workspace)
	reuseThreadID := ""
	var baseline StepTokenUsage
	promptToSend := coldPrompt
	if hasLease {
		reuseThreadID = lease.ThreadID
		baseline = lease.CumulativeUsage
		if strings.TrimSpace(warmPrompt) != "" {
			promptToSend = warmPrompt
		}
	}

	h.stepMu.Lock()
	h.curAgent = assign.Agent
	h.curThread = ""
	h.curTurn = ""
	h.curWS = workspace
	h.stepMu.Unlock()

	r.mu.Lock()
	cpHooks := r.cpHooks
	r.mu.Unlock()
	captureCheckpoint := shouldCaptureStepCheckpoint(role) && cpHooks != nil
	if captureCheckpoint {
		_ = cpHooks.CaptureBeforeStep(ctx, cur, startedStep, workspace)
	}

	var bindMu sync.Mutex
	var boundThread string
	res := r.executor.ExecuteStep(ctx, StepRequest{
		RunID:          runID,
		ConversationID: convID,
		StepID:         stepID,
		Role:           role,
		Round:          round,
		Agent:          assign.Agent,
		AccountID:      assign.AccountID,
		Model:          assign.Model,
		Effort:         assign.Effort,
		Workspace:      workspace,
		Prompt:         promptToSend,
		ColdPrompt:     coldPrompt,
		ReuseThreadID:  reuseThreadID,
		Attachments:    stepAttachments,
		BaselineUsage:  baseline,
		ParentExecID:   parentExecID,
		OnLiveUsage: func(liveDelta StepTokenUsage) {
			_, _ = r.mutateActiveRun(runID, h, false, false, func(cur *Run) (bool, error) {
				idx := findStepIndex(cur.Steps, stepID)
				if idx < 0 {
					return false, errors.New("step not found")
				}
				if cur.Steps[idx].Status != StepRunning && cur.Steps[idx].Status != StepWaitingDecision {
					return false, errors.New("step already finished")
				}
				sanitized := SanitizeStepTokenUsage(liveDelta)
				cur.Steps[idx].Usage = &sanitized
				cur.TokenUsage = AggregateStepUsage(cur.Steps)
				cur.UpdatedAt = time.Now().UnixMilli()
				return true, nil
			})
		},
		OnLiveUpdate: func(threadID, turnID string, status StepStatus, liveOutput string) {
			h.stepMu.Lock()
			if threadID != "" {
				h.curThread = threadID
			}
			if turnID != "" {
				h.curTurn = turnID
			}
			h.stepMu.Unlock()

			var stepStatus StepStatus
			liveRun, okLive := r.mutateActiveRun(runID, h, false, false, func(cur *Run) (bool, error) {
				idx := findStepIndex(cur.Steps, stepID)
				if idx < 0 {
					return false, errors.New("step not found")
				}
				if cur.Steps[idx].Status != StepRunning && cur.Steps[idx].Status != StepWaitingDecision {
					return false, errors.New("step already finished")
				}
				if threadID != "" {
					cur.Steps[idx].ThreadID = threadID
				}
				if turnID != "" {
					cur.Steps[idx].TurnID = turnID
				}
				if status == StepWaitingDecision || status == StepRunning {
					cur.Steps[idx].Status = status
					if status == StepWaitingDecision {
						cur.Status = RunWaitingDecision
					} else if cur.Status == RunWaitingDecision {
						cur.Status = RunRunning
					}
				}
				if liveOutput != "" {
					cur.Steps[idx].Output = liveOutput
					cur.Steps[idx].Summary = truncateRunes(liveOutput, maxSummaryRunes)
				}
				cur.UpdatedAt = time.Now().UnixMilli()
				stepStatus = cur.Steps[idx].Status
				return true, nil
			})
			if !okLive {
				return
			}

			if threadID != "" && r.bindFn != nil {
				bindMu.Lock()
				shouldBind := threadID != boundThread
				if shouldBind {
					boundThread = threadID
				}
				bindMu.Unlock()
				if shouldBind {
					r.bindFn(liveRun.ConversationID, conversation.ExecutionBinding{
						ExecID:       stepID,
						Runtime:      assign.Agent,
						NativeID:     threadID,
						Role:         role,
						ParentExecID: parentExecID,
						Worktree:     workspace,
						Status:       string(stepStatus),
					})
				}
			}
		},
	})

	h.stepMu.Lock()
	h.curAgent = ""
	h.curThread = ""
	h.curTurn = ""
	h.curWS = ""
	h.stepMu.Unlock()

	finishedAt := time.Now().UnixMilli()
	succeededCandidate := res.Err == nil && (res.Status == "" || res.Status == "completed") && res.Status != "interrupted" && ctx.Err() == nil
	if captureCheckpoint {
		if !succeededCandidate && res.ThreadID == "" && res.TurnID == "" {
			cpHooks.DiscardPendingStep(cur, startedStep, workspace)
		} else {
			cpHooks.CaptureAfterStep(context.Background(), cur, startedStep, workspace)
		}
	}
	detach := !succeededCandidate
	allowCancelled := !succeededCandidate

	recordFinal := func(detachFlag, allowCancelFlag bool) (Run, bool) {
		return r.mutateActiveRun(runID, h, detachFlag, allowCancelFlag, func(cur *Run) (bool, error) {
			idx := findStepIndex(cur.Steps, stepID)
			if idx < 0 {
				return false, errors.New("step not found")
			}
			if res.ThreadID != "" {
				cur.Steps[idx].ThreadID = res.ThreadID
			}
			if res.TurnID != "" {
				cur.Steps[idx].TurnID = res.TurnID
			}
			if res.Output != "" {
				cur.Steps[idx].Output = res.Output
				cur.Steps[idx].Summary = truncateRunes(res.Output, maxSummaryRunes)
			}
			cur.Steps[idx].ReusedThread = res.ReusedThread
			if res.Usage != nil {
				u := SanitizeStepTokenUsage(*res.Usage)
				cur.Steps[idx].Usage = &u
			}
			cur.Steps[idx].FinishedAt = finishedAt
			cur.UpdatedAt = finishedAt

			cancelled := h.ctx.Err() != nil || cur.Status == RunCancelled || res.Status == "interrupted"
			succeeded := !cancelled && res.Err == nil && (res.Status == "" || res.Status == "completed")
			if cancelled {
				cur.Steps[idx].Status = StepCancelled
				cur.Status = RunCancelled
				cur.CurrentStepID = ""
				cur.PendingGate = nil
				cur.FinishedAt = finishedAt
				delete(cur.RoleThreads, role)
			} else if !succeeded {
				errMsg := "Step execution failed"
				if res.Err != nil {
					errMsg = res.Err.Error()
				}
				cur.Steps[idx].Status = StepFailed
				cur.Steps[idx].Error = errMsg
				cur.Status = RunFailed
				cur.CurrentStepID = ""
				cur.Error = fmt.Sprintf("%s (%s): %s", roleTitle(role), assign.AgentLabel, errMsg)
				cur.FinishedAt = finishedAt
				delete(cur.RoleThreads, role)
			} else {
				cur.Steps[idx].Status = StepCompleted
				if role == RoleImplementer {
					cur.PendingAttachments = nil
				}
				cur.Status = RunRunning
				if cur.Steps[idx].ThreadID != "" {
					if cur.RoleThreads == nil {
						cur.RoleThreads = make(map[string]RoleThreadState)
					}
					turnCount := 1
					if res.ReusedThread {
						if prev, has := cur.RoleThreads[role]; has && prev.ThreadID == cur.Steps[idx].ThreadID {
							turnCount = prev.TurnCount + 1
						} else {
							turnCount = 2
						}
					}
					var cum StepTokenUsage
					if res.ThreadCumulative != nil {
						cum = SanitizeStepTokenUsage(*res.ThreadCumulative)
					} else if res.ReusedThread {
						prev := cur.RoleThreads[role].CumulativeUsage
						if cur.Steps[idx].Usage != nil {
							cum = addStepTokenUsage(prev, *cur.Steps[idx].Usage)
						} else {
							cum = prev
						}
					} else if cur.Steps[idx].Usage != nil {
						cum = *cur.Steps[idx].Usage
					}
					var lastCtx, ctxWin int64
					if cum.ContextTokens > 0 {
						lastCtx = cum.ContextTokens
						ctxWin = cum.ContextWindow
					} else if cur.Steps[idx].Usage != nil {
						lastCtx = cur.Steps[idx].Usage.ContextTokens
						ctxWin = cur.Steps[idx].Usage.ContextWindow
					}
					cur.RoleThreads[role] = RoleThreadState{
						ThreadID:          cur.Steps[idx].ThreadID,
						Agent:             assign.Agent,
						AccountID:         normalizeAccountID(assign.AccountID),
						Model:             assign.Model,
						Effort:            assign.Effort,
						Workspace:         workspace,
						TurnCount:         turnCount,
						LastContextTokens: lastCtx,
						ContextWindow:     ctxWin,
						CumulativeUsage:   cum,
					}
				}
			}
			cur.TokenUsage = AggregateStepUsage(cur.Steps)
			return true, nil
		})
	}

	cur, ok = recordFinal(detach, allowCancelled)
	if !ok && succeededCandidate && h.ctx.Err() != nil {
		cur, ok = recordFinal(true, true)
	}
	if !ok {
		return RunStep{}, res, false
	}
	idx := findStepIndex(cur.Steps, stepID)
	if idx < 0 {
		return RunStep{}, res, false
	}
	finalStep := cur.Steps[idx]
	if finalStep.ThreadID != "" && r.bindFn != nil {
		r.bindFn(cur.ConversationID, conversation.ExecutionBinding{
			ExecID:       stepID,
			Runtime:      assign.Agent,
			NativeID:     finalStep.ThreadID,
			Role:         role,
			ParentExecID: parentExecID,
			Worktree:     workspace,
			Status:       string(finalStep.Status),
		})
	}
	if finalStep.Status != StepCompleted {
		return finalStep, res, false
	}
	return finalStep, res, true
}

func (r *Runner) stampStepVerdictAndReviewTree(runID string, h *activeRunHandle, stepID, verdict, reviewedTreeSHA string) bool {
	_, ok := r.mutateActiveRun(runID, h, false, false, func(run *Run) (bool, error) {
		idx := findStepIndex(run.Steps, stepID)
		if idx < 0 {
			return false, errors.New("step not found")
		}
		run.Steps[idx].Verdict = verdict
		if validTreeOID(reviewedTreeSHA) {
			run.LastReviewTreeSHA = reviewedTreeSHA
		}
		run.UpdatedAt = time.Now().UnixMilli()
		return true, nil
	})
	return ok
}

func (r *Runner) failActiveRun(runID string, h *activeRunHandle, message string) {
	_, _ = r.mutateActiveRun(runID, h, true, false, func(run *Run) (bool, error) {
		now := time.Now().UnixMilli()
		run.Status = RunFailed
		run.Error = message
		run.CurrentStepID = ""
		run.FinishedAt = now
		run.UpdatedAt = now
		return true, nil
	})
}

func markRunCancelled(run *Run, now int64) {
	run.Status = RunCancelled
	run.PendingGate = nil
	run.CurrentStepID = ""
	run.UpdatedAt = now
	run.FinishedAt = now
	for i := range run.Steps {
		st := run.Steps[i].Status
		if st == StepPending || st == StepRunning || st == StepWaitingDecision {
			run.Steps[i].Status = StepCancelled
			run.Steps[i].FinishedAt = now
		}
	}
}

func (r *Runner) emitUpdated(run Run) {
	if r.emitFn != nil {
		r.emitFn("orchestrator/run/updated", map[string]any{"run": cloneRun(run)})
	}
}

// ParseReviewVerdict scans reviewer output bottom-up for an explicit VERDICT marker.
// Missing markers conservatively resolve to "changes_requested".
func ParseReviewVerdict(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		line = strings.TrimLeft(line, "#*-`> ")
		line = strings.Trim(line, "*` ")
		upper := strings.ToUpper(line)
		if !strings.HasPrefix(upper, "VERDICT") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(upper, "VERDICT"))
		rest = strings.TrimSpace(strings.TrimPrefix(rest, ":"))
		rest = strings.Trim(rest, "*`[](). ")
		if strings.Contains(rest, "CHANGES_REQUESTED") ||
			strings.Contains(rest, "CHANGES REQUESTED") ||
			strings.Contains(rest, "REJECTED") ||
			strings.Contains(rest, "NEEDS_CHANGES") ||
			strings.Contains(rest, "NOT APPROVED") {
			return "changes_requested"
		}
		if strings.HasPrefix(rest, "APPROVED") || strings.Contains(rest, "APPROVED") {
			return "approved"
		}
	}
	return "changes_requested"
}

func buildPlannerPrompt(run Run, revisionFeedback string) string {
	var b strings.Builder
	b.WriteString("You are the PLANNER role in a Modex multi-agent workflow.\n")
	b.WriteString("Produce a concise, actionable, numbered implementation and verification plan WITHOUT editing repository files.\n\n")
	b.WriteString("Task Goal:\n")
	b.WriteString(run.Goal)
	b.WriteString("\n\n")
	if run.Brief.GitBranch != "" || run.Brief.GitStatusSummary != "" {
		b.WriteString("Repository State:\n")
		if run.Brief.GitBranch != "" {
			b.WriteString("Branch: " + run.Brief.GitBranch + "\n")
		}
		if run.Brief.GitStatusSummary != "" {
			b.WriteString(run.Brief.GitStatusSummary + "\n")
		}
		b.WriteByte('\n')
	}
	if strings.TrimSpace(run.Brief.PlanSummary) != "" {
		b.WriteString("Prior Conversation Context / Handoff Brief:\n")
		b.WriteString(run.Brief.PlanSummary)
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(revisionFeedback) != "" {
		b.WriteString("User Revision Feedback:\n")
		b.WriteString(revisionFeedback)
		b.WriteString("\n\n")
	}
	b.WriteString("Output numbered implementation steps, exact target files/areas, edge cases, and verification checks.")
	return b.String()
}

func buildImplementerPrompt(run Run, round int, reviewFeedback string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("You are the IMPLEMENTER role (round %d/%d) in a Modex multi-agent workflow.\n", round, maxInt(1, run.MaxReviewRounds)))
	b.WriteString("Implement the requested changes cleanly, keep edits minimal, and run relevant verification tests before reporting.\n\n")
	b.WriteString("Task Goal:\n")
	b.WriteString(run.Goal)
	b.WriteString("\n\n")
	if strings.TrimSpace(run.PlanText) != "" {
		b.WriteString("Approved Plan:\n")
		b.WriteString(truncateUTF8Bytes(run.PlanText, 16*1024))
		b.WriteString("\n\n")
	} else if strings.TrimSpace(run.Brief.PlanSummary) != "" {
		b.WriteString("Handoff Plan / Context:\n")
		b.WriteString(truncateUTF8Bytes(run.Brief.PlanSummary, 16*1024))
		b.WriteString("\n\n")
	}
	if run.WorktreeBranch != "" {
		b.WriteString(fmt.Sprintf("Working in isolated Git branch: %s\n\n", run.WorktreeBranch))
	}
	if strings.TrimSpace(reviewFeedback) != "" {
		b.WriteString("Feedback To Address (Reviewer / User):\n")
		b.WriteString(truncateUTF8Bytes(reviewFeedback, 16*1024))
		b.WriteString("\n\n")
	}
	b.WriteString("Summarize changed files and exact test/verification output.")
	return b.String()
}

func buildReviewerPromptWithDelta(run Run, round int, implOutput, diffSummary string, usedDelta bool) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("You are the REVIEWER role (round %d/%d) in a Modex multi-agent workflow.\n", round, maxInt(1, run.MaxReviewRounds)))
	b.WriteString("Independently inspect the implementation for correctness, security, race/error handling, and regression coverage WITHOUT modifying code.\n\n")
	b.WriteString("Task Goal:\n")
	b.WriteString(run.Goal)
	b.WriteString("\n\n")
	if strings.TrimSpace(run.PlanText) != "" {
		b.WriteString("Approved Plan:\n")
		b.WriteString(truncateUTF8Bytes(run.PlanText, 12*1024))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(implOutput) != "" {
		b.WriteString("Implementer Report:\n")
		b.WriteString(truncateUTF8Bytes(implOutput, 12*1024))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(diffSummary) != "" {
		if usedDelta {
			b.WriteString("Workspace Git Delta Diff (since previous review round):\n")
		} else {
			b.WriteString("Workspace Git Diff:\n")
		}
		b.WriteString(diffSummary)
		b.WriteString("\n\n")
	}
	b.WriteString("List concrete findings if any, and end your final line with EXACTLY either:\nVERDICT: APPROVED\nor\nVERDICT: CHANGES_REQUESTED")
	return b.String()
}

func buildWarmPlannerRevisionPrompt(revisionFeedback string) string {
	var b strings.Builder
	b.WriteString("Revise your implementation & verification plan on this thread WITHOUT editing repository files.\n\n")
	b.WriteString("User Revision Feedback:\n")
	b.WriteString(truncateUTF8Bytes(strings.TrimSpace(revisionFeedback), 16*1024))
	b.WriteString("\n\nOutput the updated numbered implementation steps, target files/areas, edge cases, and verification checks.")
	return b.String()
}

func buildWarmPlannerFollowUpPrompt(run Run, revisionFeedback string) string {
	var b strings.Builder
	b.WriteString("Plan the next follow-up iteration on this thread WITHOUT editing repository files.\n\n")
	b.WriteString("New Follow-up Goal:\n")
	b.WriteString(run.Goal)
	b.WriteString("\n\n")
	if run.Brief.GitBranch != "" || run.Brief.GitStatusSummary != "" {
		b.WriteString("Updated Repository State:\n")
		if run.Brief.GitBranch != "" {
			b.WriteString("Branch: " + run.Brief.GitBranch + "\n")
		}
		if run.Brief.GitStatusSummary != "" {
			b.WriteString(truncateUTF8Bytes(run.Brief.GitStatusSummary, 4*1024) + "\n")
		}
		b.WriteByte('\n')
	}
	if strings.TrimSpace(run.Brief.PlanSummary) != "" {
		b.WriteString("Handoff Summary:\n")
		b.WriteString(truncateUTF8Bytes(run.Brief.PlanSummary, 6*1024))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(revisionFeedback) != "" {
		b.WriteString("User Revision Feedback:\n")
		b.WriteString(truncateUTF8Bytes(strings.TrimSpace(revisionFeedback), 8*1024))
		b.WriteString("\n\n")
	}
	b.WriteString("Output numbered implementation steps, exact target files/areas, edge cases, and verification checks.")
	return b.String()
}

func buildWarmImplementerReviewPrompt(run Run, round int, reviewFeedback string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("You are continuing as IMPLEMENTER (round %d/%d) on your existing thread.\n", round, maxInt(1, run.MaxReviewRounds)))
	b.WriteString("Address the feedback below cleanly without re-doing already-verified work, run relevant verification tests, and report results.\n\n")
	if run.WorktreeBranch != "" {
		b.WriteString(fmt.Sprintf("Working in isolated Git branch: %s\n\n", run.WorktreeBranch))
	}
	b.WriteString("Feedback To Address (Reviewer / User):\n")
	b.WriteString(truncateUTF8Bytes(reviewFeedback, 16*1024))
	b.WriteString("\n\nSummarize changed files and exact test/verification output.")
	return b.String()
}

func buildWarmImplementerFollowUpPrompt(run Run, feedback string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Continue as IMPLEMENTER (round 1/%d) on this thread for a new user follow-up request.\n", maxInt(1, run.MaxReviewRounds)))
	b.WriteString("Implement the follow-up cleanly, keep edits minimal, and run relevant verification tests.\n\n")
	b.WriteString("Follow-up Goal:\n")
	b.WriteString(run.Goal)
	b.WriteString("\n\n")
	if strings.TrimSpace(run.PlanText) != "" {
		b.WriteString("Approved Plan:\n")
		b.WriteString(truncateUTF8Bytes(run.PlanText, 8*1024))
		b.WriteString("\n\n")
	} else if strings.TrimSpace(run.Brief.PlanSummary) != "" {
		b.WriteString("Handoff Summary:\n")
		b.WriteString(truncateUTF8Bytes(run.Brief.PlanSummary, 4*1024))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("Feedback To Address:\n")
		b.WriteString(truncateUTF8Bytes(feedback, 8*1024))
		b.WriteString("\n\n")
	}
	b.WriteString("Summarize changed files and exact test/verification output.")
	return b.String()
}

func buildWarmReviewerRoundPrompt(run Run, round int, implOutput, diffSummary string, usedDelta bool) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Continue as REVIEWER (round %d/%d) on your existing thread.\n", round, maxInt(1, run.MaxReviewRounds)))
	b.WriteString("Verify the Implementer's new fixes and inspect ONLY the new changes/regressions WITHOUT modifying code.\n\n")
	if strings.TrimSpace(implOutput) != "" {
		b.WriteString("Implementer Report:\n")
		b.WriteString(truncateUTF8Bytes(implOutput, 8*1024))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(diffSummary) != "" {
		if usedDelta {
			b.WriteString("Workspace Git Delta Diff (since your previous review):\n")
		} else {
			b.WriteString("Workspace Git Diff:\n")
		}
		b.WriteString(diffSummary)
		b.WriteString("\n\n")
	}
	b.WriteString("List concrete remaining findings if any, and end your final line with EXACTLY either:\nVERDICT: APPROVED\nor\nVERDICT: CHANGES_REQUESTED")
	return b.String()
}

func buildWarmReviewerFollowUpPrompt(run Run, round int, implOutput, diffSummary string, usedDelta bool) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Continue as REVIEWER (round %d/%d) on this thread for the user's new follow-up.\n", round, maxInt(1, run.MaxReviewRounds)))
	b.WriteString("Independently inspect the new follow-up implementation for correctness, security, and regression coverage WITHOUT modifying code.\n\n")
	b.WriteString("Follow-up Goal:\n")
	b.WriteString(run.Goal)
	b.WriteString("\n\n")
	if strings.TrimSpace(run.PlanText) != "" {
		b.WriteString("Approved Plan:\n")
		b.WriteString(truncateUTF8Bytes(run.PlanText, 6*1024))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(implOutput) != "" {
		b.WriteString("Implementer Report:\n")
		b.WriteString(truncateUTF8Bytes(implOutput, 8*1024))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(diffSummary) != "" {
		if usedDelta {
			b.WriteString("Workspace Git Delta Diff (follow-up changes):\n")
		} else {
			b.WriteString("Workspace Git Diff:\n")
		}
		b.WriteString(diffSummary)
		b.WriteString("\n\n")
	}
	b.WriteString("List concrete findings if any, and end your final line with EXACTLY either:\nVERDICT: APPROVED\nor\nVERDICT: CHANGES_REQUESTED")
	return b.String()
}

func buildWarmDeployerPrompt(run Run, reviewOutput string) string {
	var b strings.Builder
	b.WriteString("You are continuing as the DEPLOYER role on your existing thread in a Modex multi-agent workflow.\n")
	b.WriteString("Run final build/verification checks for this iteration and produce a crisp release/delivery handoff summary. Do NOT push, publish, or modify shared remotes unless explicitly requested in the Follow-up Goal.\n\n")
	b.WriteString("Follow-up Goal:\n")
	b.WriteString(run.Goal)
	b.WriteString("\n\n")
	if run.WorktreeBranch != "" {
		b.WriteString(fmt.Sprintf("Worktree Branch: %s\n\n", run.WorktreeBranch))
	}
	if strings.TrimSpace(reviewOutput) != "" {
		b.WriteString("Reviewer Sign-off:\n")
		b.WriteString(truncateUTF8Bytes(reviewOutput, 8*1024))
		b.WriteString("\n\n")
	}
	b.WriteString("Report exact final verification commands run, results, and remaining manual checks if any.")
	return b.String()
}

func hasUserStepInRun(run Run) bool {
	for i := len(run.Steps) - 1; i >= 0; i-- {
		if run.Steps[i].Role == RoleUser {
			return true
		}
	}
	return false
}

func hasCurrentIterRoleStep(run Run, role string) bool {
	for i := len(run.Steps) - 1; i >= 0; i-- {
		st := run.Steps[i]
		if st.Role == RoleUser {
			break
		}
		if st.Role == role && st.Status == StepCompleted {
			return true
		}
	}
	return false
}

func buildDeployerPrompt(run Run, reviewOutput string) string {
	var b strings.Builder
	b.WriteString("You are the DEPLOYER role in a Modex multi-agent workflow.\n")
	b.WriteString("Run final build/verification checks and produce a crisp release/delivery handoff summary. Do NOT push, publish, or modify shared remotes unless explicitly requested in the Task Goal.\n\n")
	b.WriteString("Task Goal:\n")
	b.WriteString(run.Goal)
	b.WriteString("\n\n")
	if run.WorktreeBranch != "" {
		b.WriteString(fmt.Sprintf("Worktree Branch: %s\n\n", run.WorktreeBranch))
	}
	if strings.TrimSpace(reviewOutput) != "" {
		b.WriteString("Reviewer Sign-off:\n")
		b.WriteString(truncateUTF8Bytes(reviewOutput, 12*1024))
		b.WriteString("\n\n")
	}
	b.WriteString("Report exact final verification commands run, results, and remaining manual checks if any.")
	return b.String()
}

func determineRetryStage(run Run) (pipelineStage, int, string) {
	if len(run.Steps) == 0 {
		if run.Brief.SkipPlanner {
			return stageImplement, 1, ""
		}
		return stagePlanner, 1, ""
	}
	last := run.Steps[len(run.Steps)-1]
	switch last.Role {
	case RoleUser:
		if run.Brief.SkipPlanner {
			return stageImplement, 1, ""
		}
		return stagePlanner, 1, ""
	case RolePlanner:
		if run.Brief.SkipPlanner {
			return stageImplement, 1, ""
		}
		return stagePlanner, 1, ""
	case RoleImplementer:
		prevRev := latestOutputBeforeStep(run, RoleReviewer, last.ID)
		return stageImplement, maxInt(1, last.Round), prevRev
	case RoleReviewer:
		if last.Status == StepCompleted && last.Verdict == "approved" {
			if run.RequireDeployApproval {
				return stageDeployGate, maxInt(1, last.Round), ""
			}
			return stageDeployer, maxInt(1, last.Round), ""
		}
		if last.Status == StepCompleted && last.Verdict == "changes_requested" {
			nextRound := last.Round + 1
			if nextRound <= maxInt(1, run.MaxReviewRounds) {
				return stageImplement, nextRound, last.Output
			}
			return stageDeployGate, maxInt(1, last.Round), ""
		}
		prevRev := latestOutputBeforeStep(run, RoleReviewer, last.ID)
		return stageImplement, maxInt(1, last.Round), prevRev
	case RoleDeployer:
		return stageDeployer, maxInt(1, run.ReviewRound), ""
	default:
		return stageImplement, 1, ""
	}
}

func requiredRolesFromStage(stage pipelineStage, skipDeployer bool) []string {
	switch stage {
	case stagePlanner:
		if skipDeployer {
			return []string{RolePlanner, RoleImplementer, RoleReviewer}
		}
		return []string{RolePlanner, RoleImplementer, RoleReviewer, RoleDeployer}
	case stageImplement, stageDeployGate:
		if skipDeployer {
			return []string{RoleImplementer, RoleReviewer}
		}
		return []string{RoleImplementer, RoleReviewer, RoleDeployer}
	case stageDeployer:
		if skipDeployer {
			return nil
		}
		return []string{RoleDeployer}
	default:
		return nil
	}
}

func ensureRequiredRolesReady(roles map[string]ResolvedRole, reqRoles ...string) error {
	for _, role := range reqRoles {
		rr, ok := roles[role]
		if !ok || strings.TrimSpace(rr.Agent) == "" {
			return fmt.Errorf("%s role is not assigned", roleTitle(role))
		}
		if !rr.Ready {
			reason := strings.TrimSpace(rr.Reason)
			if reason == "" {
				reason = fmt.Sprintf("%s (%s) is not ready", roleTitle(role), rr.AgentLabel)
			}
			return fmt.Errorf("%s role unavailable: %s", roleTitle(role), reason)
		}
	}
	return nil
}

func cloneRoleMap(src map[string]ResolvedRole) map[string]ResolvedRole {
	out := make(map[string]ResolvedRole, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func findStepIndex(steps []RunStep, stepID string) int {
	for i := range steps {
		if steps[i].ID == stepID {
			return i
		}
	}
	return -1
}

func nextStepID(run Run) string {
	maxNum := len(run.Steps)
	for _, st := range run.Steps {
		if strings.HasPrefix(st.ID, "step-") {
			if n, err := strconv.Atoi(strings.TrimPrefix(st.ID, "step-")); err == nil && n > maxNum {
				maxNum = n
			}
		}
	}
	return fmt.Sprintf("step-%d", maxNum+1)
}

func lastPlannerOrPrevStepID(run Run) string {
	for i := len(run.Steps) - 1; i >= 0; i-- {
		if run.Steps[i].Role == RoleUser {
			break
		}
		if run.Steps[i].Status == StepCompleted {
			return run.Steps[i].ID
		}
	}
	return ""
}

func lastStepID(run Run) string {
	if len(run.Steps) == 0 {
		return ""
	}
	return run.Steps[len(run.Steps)-1].ID
}

func latestOutputByRole(run Run, role string) string {
	for i := len(run.Steps) - 1; i >= 0; i-- {
		if run.Steps[i].Role == RoleUser {
			break
		}
		if run.Steps[i].Role == role && strings.TrimSpace(run.Steps[i].Output) != "" {
			return run.Steps[i].Output
		}
	}
	return ""
}

func latestStepByRole(run Run, role string) *RunStep {
	for i := len(run.Steps) - 1; i >= 0; i-- {
		if run.Steps[i].Role == RoleUser {
			break
		}
		if run.Steps[i].Role == role {
			step := run.Steps[i]
			return &step
		}
	}
	return nil
}

func latestOutputBeforeStep(run Run, role, beforeID string) string {
	seenBefore := false
	for i := len(run.Steps) - 1; i >= 0; i-- {
		if seenBefore && run.Steps[i].Role == RoleUser {
			break
		}
		if run.Steps[i].ID == beforeID {
			seenBefore = true
			continue
		}
		if seenBefore && run.Steps[i].Role == role && strings.TrimSpace(run.Steps[i].Output) != "" {
			return run.Steps[i].Output
		}
	}
	return ""
}

func buildDefaultFinalSummary(run Run) string {
	if rev := latestOutputByRole(run, RoleReviewer); rev != "" {
		return rev
	}
	if impl := latestOutputByRole(run, RoleImplementer); impl != "" {
		return impl
	}
	return "Orchestrator workflow completed."
}

func roleTitle(role string) string {
	switch role {
	case RolePlanner:
		return "Planner"
	case RoleImplementer:
		return "Implementer"
	case RoleReviewer:
		return "Reviewer"
	case RoleDeployer:
		return "Deployer"
	case RoleUser:
		return "User"
	default:
		return role
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
