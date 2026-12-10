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
	ParentExecID   string
	OnLiveUpdate   func(threadID, turnID string, status StepStatus, liveOutput string)
}

// StepResult returns the final outcome of a single orchestrated step.
type StepResult struct {
	ThreadID string
	TurnID   string
	Output   string
	Status   string // "completed" | "failed" | "interrupted"
	Err      error
}

// StepExecutor bridges orchestrator role steps onto Modex runtime adapters.
type StepExecutor interface {
	ExecuteStep(ctx context.Context, req StepRequest) StepResult
	InterruptStep(ctx context.Context, agent, threadID, turnID, workspace string)
}

// BindingRecorder records child role executions beneath a neutral conversation.
type BindingRecorder func(convID string, binding conversation.ExecutionBinding)

// RunnerConfig configures an Orchestrator DAG Runner.
type RunnerConfig struct {
	StateDir string
	Store    *RunStore
	Executor StepExecutor
	Emit     func(method string, payload any)
	BindExec BindingRecorder
}

type activeRunHandle struct {
	ctx       context.Context
	cancel    context.CancelFunc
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

	mu      sync.Mutex
	closing bool
	active  map[string]*activeRunHandle
	wg      sync.WaitGroup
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
		active:   map[string]*activeRunHandle{},
	}, nil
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
	if existing, ok := r.store.ActiveForConversation(run.ConversationID); ok && existing.ID != run.ID {
		r.mu.Unlock()
		return Run{}, errors.New("conversation already has an active orchestrator run")
	}
	h := r.registerActiveLocked(run.ID)
	r.mu.Unlock()

	if err := r.saveAndEmit(run); err != nil {
		r.detachActive(run.ID, h)
		h.cancel()
		r.wg.Done()
		return Run{}, err
	}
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
	run, ok := r.store.Get(runID)
	if !ok {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run not found")
	}
	if !run.Status.IsAwaitingApproval() || run.PendingGate == nil {
		r.mu.Unlock()
		return Run{}, errors.New("orchestrator run is not waiting for approval")
	}
	gateType := run.PendingGate.Gate
	now := time.Now().UnixMilli()
	run.PendingGate = nil
	run.Error = ""
	run.UpdatedAt = now

	if act == "reject" {
		run.Status = RunCancelled
		run.FinishedAt = now
		r.mu.Unlock()
		if err := r.saveAndEmit(run); err != nil {
			return Run{}, err
		}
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
	} else if nextStage == stageDeployer && !run.SkipDeployer {
		if err := ensureRequiredRolesReady(roles, RoleDeployer); err != nil {
			r.mu.Unlock()
			return Run{}, err
		}
	}

	run.Status = RunRunning
	h := r.registerActiveLocked(run.ID)
	r.mu.Unlock()

	if err := r.saveAndEmit(run); err != nil {
		r.detachActive(run.ID, h)
		h.cancel()
		r.wg.Done()
		return Run{}, err
	}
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
	r.mu.Unlock()

	if h != nil {
		h.stepMu.Lock()
		agent, tid, turnID, ws := h.curAgent, h.curThread, h.curTurn, h.curWS
		h.stepMu.Unlock()
		h.cancel()
		if agent != "" && tid != "" {
			ictx, icancel := context.WithTimeout(context.Background(), 5*time.Second)
			r.executor.InterruptStep(ictx, agent, tid, turnID, ws)
			icancel()
		}
		h.stepMu.Lock()
		defer h.stepMu.Unlock()
	}

	now := time.Now().UnixMilli()
	latest, exists := r.store.Get(runID)
	if !exists {
		return Run{}, errors.New("orchestrator run not found")
	}
	if !latest.Status.IsTerminal() {
		latest.Status = RunCancelled
		latest.PendingGate = nil
		latest.CurrentStepID = ""
		latest.UpdatedAt = now
		latest.FinishedAt = now
		for i := range latest.Steps {
			st := latest.Steps[i].Status
			if st == StepPending || st == StepRunning || st == StepWaitingDecision {
				latest.Steps[i].Status = StepCancelled
				latest.Steps[i].FinishedAt = now
			}
		}
		if h != nil {
			r.detachActive(runID, h)
		}
		if err := r.saveAndEmit(latest); err != nil {
			return Run{}, err
		}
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
	h := r.registerActiveLocked(run.ID)
	r.mu.Unlock()

	if err := r.saveAndEmit(run); err != nil {
		r.detachActive(run.ID, h)
		h.cancel()
		r.wg.Done()
		return Run{}, err
	}
	r.spawnPipeline(h, run.ID, cloneRoleMap(roles), stage, startRound, feedback)
	return cloneRun(run), nil
}

// Cleanup removes any isolated worktree associated with a non-active run.
func (r *Runner) Cleanup(ctx context.Context, runID string) (Run, error) {
	r.mu.Lock()
	if _, busy := r.active[runID]; busy {
		r.mu.Unlock()
		return Run{}, errors.New("cannot clean up worktree while orchestrator run is active")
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
	r.mu.Unlock()

	if run.WorktreePath != "" {
		if err := CleanupWorktree(ctx, r.stateDir, run.Workspace, run.WorktreePath); err != nil {
			return Run{}, err
		}
		run.WorktreePath = ""
		run.UpdatedAt = time.Now().UnixMilli()
		if err := r.saveAndEmit(run); err != nil {
			return Run{}, err
		}
	}
	return cloneRun(run), nil
}

func (r *Runner) registerActiveLocked(runID string) *activeRunHandle {
	ctx, cancel := context.WithCancel(context.Background())
	h := &activeRunHandle{ctx: ctx, cancel: cancel}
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
		defer func() {
			r.detachActive(runID, h)
			if h != nil {
				h.cancel()
			}
		}()
		r.runPipeline(h, runID, roles, stage, startRound, initialFeedback)
	}()
}

func (r *Runner) runPipeline(h *activeRunHandle, runID string, roles map[string]ResolvedRole, stage pipelineStage, startRound int, feedback string) {
	ctx := h.ctx
	if stage == stagePlanner {
		run, ok := r.store.Get(runID)
		if !ok {
			return
		}
		prompt := buildPlannerPrompt(run, feedback)
		step, res, okRun := r.executeAndRecordStep(h, runID, RolePlanner, 1, roles[RolePlanner], run.Workspace, prompt, "")
		if !okRun {
			return
		}
		run, ok = r.store.Get(runID)
		if !ok || run.Status == RunCancelled {
			return
		}
		run.PlanText = res.Output
		run.UpdatedAt = time.Now().UnixMilli()
		if run.RequirePlanApproval {
			run.Status = RunAwaitingPlanApproval
			run.CurrentStepID = ""
			run.PendingGate = &PendingGate{
				Gate:       "plan_approval",
				StepID:     step.ID,
				Title:      "Plan approval required",
				Summary:    truncateRunes(res.Output, maxSummaryRunes),
				PromptedAt: run.UpdatedAt,
			}
			r.detachActive(runID, h)
			_ = r.saveAndEmit(run)
			return
		}
		_ = r.saveAndEmit(run)
		stage = stageImplement
		startRound = 1
		feedback = ""
	}

	if stage == stageImplement {
		run, ok := r.store.Get(runID)
		if !ok {
			return
		}
		if ctx.Err() != nil || run.Status == RunCancelled {
			return
		}
		if run.WorktreeIsolation && run.WorktreePath == "" {
			wtRoot, _, branch, note, err := CreateIsolatedWorktree(ctx, r.stateDir, run.ID, run.Workspace)
			if err != nil {
				r.detachActive(runID, h)
				r.failRun(runID, fmt.Sprintf("Worktree setup failed: %v", err))
				return
			}
			run.WorktreePath = wtRoot
			run.WorktreeBranch = branch
			if note != "" {
				run.WorktreeFallbackNote = note
			}
			run.UpdatedAt = time.Now().UnixMilli()
			if err := r.saveAndEmit(run); err != nil {
				return
			}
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
			run, ok = r.store.Get(runID)
			if !ok || run.Status == RunCancelled || ctx.Err() != nil {
				return
			}
			run.ReviewRound = round
			run.UpdatedAt = time.Now().UnixMilli()
			_ = r.saveAndEmit(run)

			implParent := lastPlannerOrPrevStepID(run)
			implPrompt := buildImplementerPrompt(run, round, feedback)
			implStep, implRes, okImpl := r.executeAndRecordStep(h, runID, RoleImplementer, round, roles[RoleImplementer], effectiveWS, implPrompt, implParent)
			if !okImpl {
				return
			}

			diffSummary := WorkspaceDiffSummary(ctx, effectiveWS, defaultDiffCapBytes)
			run, ok = r.store.Get(runID)
			if !ok || run.Status == RunCancelled || ctx.Err() != nil {
				return
			}
			revPrompt := buildReviewerPrompt(run, round, implRes.Output, diffSummary)
			revStep, revRes, okRev := r.executeAndRecordStep(h, runID, RoleReviewer, round, roles[RoleReviewer], effectiveWS, revPrompt, implStep.ID)
			if !okRev {
				return
			}

			verdict := ParseReviewVerdict(revRes.Output)
			r.stampStepVerdict(runID, revStep.ID, verdict)
			lastReviewerOutput = revRes.Output
			lastReviewStepID = revStep.ID
			lastVerdict = verdict
			if verdict == "approved" {
				break
			}
			feedback = revRes.Output
		}

		run, ok = r.store.Get(runID)
		if !ok || run.Status == RunCancelled || ctx.Err() != nil {
			return
		}
		if lastVerdict != "approved" && !run.RequireDeployApproval && run.SkipDeployer {
			r.detachActive(runID, h)
			r.failRun(runID, fmt.Sprintf("Reviewer still requested changes after %d rounds.", maxRounds))
			return
		}
		if run.RequireDeployApproval || lastVerdict != "approved" {
			summary := truncateRunes(lastReviewerOutput, maxSummaryRunes)
			if lastVerdict != "approved" {
				summary = truncateRunes(fmt.Sprintf("Reached max %d review rounds without explicit approval. Review before proceeding: %s", maxRounds, lastReviewerOutput), maxSummaryRunes)
			}
			run.Status = RunAwaitingDeployApproval
			run.CurrentStepID = ""
			run.PendingGate = &PendingGate{
				Gate:       "deploy_approval",
				StepID:     lastReviewStepID,
				Title:      "Deploy & verification approval",
				Summary:    summary,
				PromptedAt: time.Now().UnixMilli(),
			}
			run.UpdatedAt = time.Now().UnixMilli()
			r.detachActive(runID, h)
			_ = r.saveAndEmit(run)
			return
		}
		stage = stageDeployer
	}

	if stage == stageDeployGate {
		run, ok := r.store.Get(runID)
		if !ok {
			return
		}
		stage = stageDeployer
		if run.RequireDeployApproval {
			run.Status = RunAwaitingDeployApproval
			run.CurrentStepID = ""
			run.PendingGate = &PendingGate{
				Gate:       "deploy_approval",
				Title:      "Deploy & verification approval",
				Summary:    "Review implementation and approve final verification.",
				PromptedAt: time.Now().UnixMilli(),
			}
			run.UpdatedAt = time.Now().UnixMilli()
			r.detachActive(runID, h)
			_ = r.saveAndEmit(run)
			return
		}
	}

	if stage == stageDeployer {
		run, ok := r.store.Get(runID)
		if !ok || run.Status == RunCancelled || ctx.Err() != nil {
			return
		}
		deployAssign, hasDeployer := roles[RoleDeployer]
		if run.SkipDeployer || !hasDeployer || strings.TrimSpace(deployAssign.Agent) == "" {
			now := time.Now().UnixMilli()
			run.Status = RunCompleted
			run.CurrentStepID = ""
			run.PendingGate = nil
			run.FinishedAt = now
			run.UpdatedAt = now
			if strings.TrimSpace(run.FinalSummary) == "" {
				run.FinalSummary = buildDefaultFinalSummary(run)
			}
			r.detachActive(runID, h)
			_ = r.saveAndEmit(run)
			return
		}

		effectiveWS := ResolveStepWorkspace(ctx, run.WorktreePath, run.Workspace)
		reviewOut := latestOutputByRole(run, RoleReviewer)
		depPrompt := buildDeployerPrompt(run, reviewOut)
		_, depRes, okDep := r.executeAndRecordStep(h, runID, RoleDeployer, maxInt(1, run.ReviewRound), deployAssign, effectiveWS, depPrompt, lastStepID(run))
		if !okDep {
			return
		}

		run, ok = r.store.Get(runID)
		if !ok || run.Status == RunCancelled || ctx.Err() != nil {
			return
		}
		now := time.Now().UnixMilli()
		run.Status = RunCompleted
		run.CurrentStepID = ""
		run.PendingGate = nil
		run.FinalSummary = depRes.Output
		run.FinishedAt = now
		run.UpdatedAt = now
		r.detachActive(runID, h)
		_ = r.saveAndEmit(run)
	}
}

func (r *Runner) executeAndRecordStep(
	h *activeRunHandle,
	runID, role string,
	round int,
	assign ResolvedRole,
	workspace string,
	prompt string,
	parentExecID string,
) (RunStep, StepResult, bool) {
	ctx := h.ctx
	now := time.Now().UnixMilli()

	h.stepMu.Lock()
	run, ok := r.store.Get(runID)
	if !ok || run.Status == RunCancelled || ctx.Err() != nil {
		h.stepMu.Unlock()
		return RunStep{}, StepResult{}, false
	}
	stepID := fmt.Sprintf("step-%d", len(run.Steps)+1)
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
	run.Steps = append(run.Steps, step)
	run.CurrentStepID = stepID
	run.Status = RunRunning
	run.UpdatedAt = now
	h.curAgent = assign.Agent
	h.curThread = ""
	h.curTurn = ""
	h.curWS = workspace
	err := r.store.Save(run)
	h.stepMu.Unlock()
	if err != nil {
		return RunStep{}, StepResult{}, false
	}
	r.emitUpdated(run)

	boundThread := ""
	res := r.executor.ExecuteStep(ctx, StepRequest{
		RunID:          runID,
		ConversationID: run.ConversationID,
		StepID:         stepID,
		Role:           role,
		Round:          round,
		Agent:          assign.Agent,
		AccountID:      assign.AccountID,
		Model:          assign.Model,
		Effort:         assign.Effort,
		Workspace:      workspace,
		Prompt:         prompt,
		ParentExecID:   parentExecID,
		OnLiveUpdate: func(threadID, turnID string, status StepStatus, liveOutput string) {
			h.stepMu.Lock()
			if threadID != "" {
				h.curThread = threadID
			}
			if turnID != "" {
				h.curTurn = turnID
			}
			cur, ok := r.store.Get(runID)
			if !ok || cur.Status.IsTerminal() {
				h.stepMu.Unlock()
				return
			}
			idx := findStepIndex(cur.Steps, stepID)
			if idx < 0 {
				h.stepMu.Unlock()
				return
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
			saveErr := r.store.Save(cur)
			shouldBind := threadID != "" && threadID != boundThread && r.bindFn != nil
			if shouldBind {
				boundThread = threadID
			}
			h.stepMu.Unlock()

			if shouldBind {
				r.bindFn(cur.ConversationID, conversation.ExecutionBinding{
					ExecID:       stepID,
					Runtime:      assign.Agent,
					NativeID:     threadID,
					Role:         role,
					ParentExecID: parentExecID,
					Worktree:     workspace,
					Status:       string(cur.Steps[idx].Status),
				})
			}
			if saveErr == nil {
				r.emitUpdated(cur)
			}
		},
	})

	finishedAt := time.Now().UnixMilli()
	h.stepMu.Lock()
	h.curAgent = ""
	h.curThread = ""
	h.curTurn = ""
	h.curWS = ""
	cur, ok := r.store.Get(runID)
	if !ok {
		h.stepMu.Unlock()
		return RunStep{}, StepResult{}, false
	}
	idx := findStepIndex(cur.Steps, stepID)
	if idx < 0 {
		h.stepMu.Unlock()
		return RunStep{}, StepResult{}, false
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
	cur.Steps[idx].FinishedAt = finishedAt
	cur.UpdatedAt = finishedAt

	cancelled := ctx.Err() != nil || cur.Status == RunCancelled || res.Status == "interrupted"
	succeeded := !cancelled && res.Err == nil && (res.Status == "" || res.Status == "completed")
	if cancelled {
		cur.Steps[idx].Status = StepCancelled
		cur.Status = RunCancelled
		cur.FinishedAt = finishedAt
	} else if !succeeded {
		errMsg := "Step execution failed"
		if res.Err != nil {
			errMsg = res.Err.Error()
		}
		cur.Steps[idx].Status = StepFailed
		cur.Steps[idx].Error = errMsg
		cur.Status = RunFailed
		cur.Error = fmt.Sprintf("%s (%s): %s", roleTitle(role), assign.AgentLabel, errMsg)
		cur.FinishedAt = finishedAt
	} else {
		cur.Steps[idx].Status = StepCompleted
		cur.Status = RunRunning
	}
	finalStep := cur.Steps[idx]
	if cancelled || !succeeded {
		r.detachActive(runID, h)
	}
	saveErr := r.store.Save(cur)
	shouldBind := finalStep.ThreadID != "" && r.bindFn != nil
	h.stepMu.Unlock()

	if shouldBind {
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
	if saveErr == nil {
		r.emitUpdated(cur)
	}
	if cancelled || !succeeded {
		return finalStep, res, false
	}
	return finalStep, res, true
}

func (r *Runner) stampStepVerdict(runID, stepID, verdict string) {
	run, ok := r.store.Get(runID)
	if !ok {
		return
	}
	idx := findStepIndex(run.Steps, stepID)
	if idx < 0 {
		return
	}
	run.Steps[idx].Verdict = verdict
	run.UpdatedAt = time.Now().UnixMilli()
	_ = r.saveAndEmit(run)
}

func (r *Runner) failRun(runID, message string) {
	run, ok := r.store.Get(runID)
	if !ok || run.Status.IsTerminal() {
		return
	}
	now := time.Now().UnixMilli()
	run.Status = RunFailed
	run.Error = message
	run.CurrentStepID = ""
	run.FinishedAt = now
	run.UpdatedAt = now
	_ = r.saveAndEmit(run)
}

func (r *Runner) saveAndEmit(run Run) error {
	if err := r.store.Save(run); err != nil {
		return err
	}
	r.emitUpdated(run)
	return nil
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

func buildReviewerPrompt(run Run, round int, implOutput, diffSummary string) string {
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
		b.WriteString("Workspace Git Diff:\n")
		b.WriteString(diffSummary)
		b.WriteString("\n\n")
	}
	b.WriteString("List concrete findings if any, and end your final line with EXACTLY either:\nVERDICT: APPROVED\nor\nVERDICT: CHANGES_REQUESTED")
	return b.String()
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

func lastPlannerOrPrevStepID(run Run) string {
	for i := len(run.Steps) - 1; i >= 0; i-- {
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
		if run.Steps[i].Role == role && strings.TrimSpace(run.Steps[i].Output) != "" {
			return run.Steps[i].Output
		}
	}
	return ""
}

func latestOutputBeforeStep(run Run, role, beforeID string) string {
	seenBefore := false
	for i := len(run.Steps) - 1; i >= 0; i-- {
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
