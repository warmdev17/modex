package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/conversation"
)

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
		} else if h.ctx.Err() != nil {
			capCtx, capCancel := context.WithTimeout(context.Background(), 2*time.Second)
			cpHooks.CaptureAfterStep(capCtx, cur, startedStep, workspace)
			capCancel()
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

func (r *Runner) emitDeleted(run Run) {
	if r.emitFn != nil {
		r.emitFn("orchestrator/run/deleted", map[string]any{
			"run_id":    run.ID,
			"workspace": run.Workspace,
		})
	}
}
