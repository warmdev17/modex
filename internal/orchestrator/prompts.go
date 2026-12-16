package orchestrator

import (
	"fmt"
	"strconv"
	"strings"
)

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
