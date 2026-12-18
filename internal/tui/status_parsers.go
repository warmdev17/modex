package tui

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/hubclient"
)

type parsedThreadStatus struct {
	Model             string
	Mode              string
	Effort            string
	PermissionProfile string
	Sandbox           string
	ApprovalPolicy    string
	ApprovalsReviewer string
	AvailableModes    []string
	ModeOptions       []ModeOption
	Usage             *SessionUsage
}

func parseThreadStatusFull(raw json.RawMessage) parsedThreadStatus {
	var st struct {
		Session struct {
			Model             string            `json:"model"`
			Mode              string            `json:"collaboration_mode"`
			Effort            string            `json:"effort"`
			PermissionProfile string            `json:"permission_profile"`
			Sandbox           string            `json:"sandbox"`
			ApprovalPolicy    string            `json:"approval_policy"`
			ApprovalsReviewer string            `json:"approvals_reviewer"`
			AvailableModes    []json.RawMessage `json:"available_modes"`
			AvailableModesCC  []json.RawMessage `json:"availableModes"`
			Thread            struct {
				Model string `json:"model"`
			} `json:"thread"`
		} `json:"session"`
		TokenUsage json.RawMessage `json:"token_usage"`
		RateLimits json.RawMessage `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &st) != nil {
		return parsedThreadStatus{}
	}
	out := parsedThreadStatus{
		Model:             strings.TrimSpace(firstNonEmpty(st.Session.Model, st.Session.Thread.Model)),
		Mode:              strings.TrimSpace(st.Session.Mode),
		Effort:            strings.TrimSpace(st.Session.Effort),
		PermissionProfile: strings.TrimSpace(st.Session.PermissionProfile),
		Sandbox:           strings.TrimSpace(st.Session.Sandbox),
		ApprovalPolicy:    strings.TrimSpace(st.Session.ApprovalPolicy),
		ApprovalsReviewer: strings.TrimSpace(st.Session.ApprovalsReviewer),
	}
	rawModes := st.Session.AvailableModes
	if len(rawModes) == 0 {
		rawModes = st.Session.AvailableModesCC
	}
	seen := make(map[string]bool, len(rawModes))
	for _, rm := range rawModes {
		var s string
		if json.Unmarshal(rm, &s) == nil {
			if clean := strings.TrimSpace(s); clean != "" && !seen[clean] {
				seen[clean] = true
				out.AvailableModes = append(out.AvailableModes, clean)
				out.ModeOptions = append(out.ModeOptions, ModeOption{ID: clean, Label: firstNonEmpty(formatEffortLabel(clean), clean)})
			}
			continue
		}
		var obj struct {
			ID          string `json:"id"`
			Value       string `json:"value"`
			Label       string `json:"label"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if json.Unmarshal(rm, &obj) == nil {
			clean := strings.TrimSpace(firstNonEmpty(obj.ID, obj.Value))
			if clean != "" && !seen[clean] {
				seen[clean] = true
				lbl := singleLineTruncate(firstNonEmpty(obj.Label, obj.Name, formatEffortLabel(clean), clean), 48)
				desc := singleLineTruncate(obj.Description, 96)
				out.AvailableModes = append(out.AvailableModes, clean)
				out.ModeOptions = append(out.ModeOptions, ModeOption{ID: clean, Label: lbl, Description: desc})
			}
		}
	}
	if len(st.RateLimits) > 0 && string(st.RateLimits) != "null" {
		out.Usage = parseRateLimitsObject(st.RateLimits)
	}
	if len(st.TokenUsage) > 0 && string(st.TokenUsage) != "null" {
		out.Usage = applyTokenUsageObject(out.Usage, st.TokenUsage, false)
	}
	return out
}

func parseThreadStatus(raw json.RawMessage) (model, mode string, availableModes []string, usage *SessionUsage) {
	full := parseThreadStatusFull(raw)
	return full.Model, full.Mode, full.AvailableModes, full.Usage
}

func formatEffortLabel(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	switch s {
	case "none":
		return "None"
	case "minimal":
		return "Minimal"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "Extra High"
	case "max":
		return "Max"
	case "ultra":
		return "Ultra"
	case "default":
		return "Default"
	case "plan":
		return "Plan"
	case "auto":
		return "Auto"
	case "accept-edits":
		return "Accept edits"
	default:
		clean := strings.TrimSpace(raw)
		return strings.ToUpper(clean[:1]) + clean[1:]
	}
}

func permissionProfileLabel(id string) string {
	switch strings.TrimSpace(id) {
	case ":default":
		return "Default (ask)"
	case ":read-only":
		return "Read-only"
	case ":workspace":
		return "Workspace write"
	case ":danger-full-access":
		return "Full access"
	default:
		return strings.TrimSpace(id)
	}
}

func antigravityStartModes() []ModeOption {
	return []ModeOption{
		{ID: "default", Label: "Default", Description: "Ask before edits and commands, per permission settings"},
		{ID: "accept-edits", Label: "Accept edits", Description: "Approve file edits in workspace automatically"},
		{ID: "auto", Label: "Auto", Description: "Approve edits and safe commands automatically"},
		{ID: "plan", Label: "Plan", Description: "Plan carefully before executing a task"},
	}
}

func parseSessionPermissions(raw json.RawMessage) (profile, sandbox, approvalPolicy, approvalsReviewer string, profiles []PermissionProfile) {
	var p struct {
		PermissionProfile string `json:"permission_profile"`
		Profile           string `json:"profile"`
		Sandbox           string `json:"sandbox"`
		ApprovalPolicy    string `json:"approval_policy"`
		ApprovalsReviewer string `json:"approvals_reviewer"`
		Profiles          []struct {
			ID          string `json:"id"`
			Label       string `json:"label"`
			Description string `json:"description"`
			Allowed     bool   `json:"allowed"`
		} `json:"profiles"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return "", "", "", "", nil
	}
	profile = strings.TrimSpace(firstNonEmpty(p.PermissionProfile, p.Profile))
	sandbox = strings.TrimSpace(p.Sandbox)
	approvalPolicy = strings.TrimSpace(p.ApprovalPolicy)
	approvalsReviewer = strings.TrimSpace(p.ApprovalsReviewer)
	for _, pr := range p.Profiles {
		id := strings.TrimSpace(pr.ID)
		if id == "" {
			continue
		}
		profiles = append(profiles, PermissionProfile{
			ID:          id,
			Label:       singleLineTruncate(firstNonEmpty(pr.Label, permissionProfileLabel(id), id), 48),
			Description: singleLineTruncate(pr.Description, 96),
			Allowed:     pr.Allowed,
		})
	}
	return profile, sandbox, approvalPolicy, approvalsReviewer, profiles
}

func parseRateLimitsObject(raw json.RawMessage) *SessionUsage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var rl struct {
		LimitID   string           `json:"limitId"`
		LimitName string           `json:"limitName"`
		PlanType  string           `json:"planType"`
		Primary   *RateLimitWindow `json:"primary"`
		Secondary *RateLimitWindow `json:"secondary"`
		Groups    []QuotaGroup     `json:"groups"`
		Credits   *struct {
			Remaining *float64 `json:"remaining"`
		} `json:"credits"`
	}
	if json.Unmarshal(raw, &rl) != nil {
		return nil
	}
	if rl.LimitID == "" && rl.LimitName == "" && rl.PlanType == "" && rl.Primary == nil && rl.Secondary == nil && len(rl.Groups) == 0 && rl.Credits == nil {
		return nil
	}
	out := &SessionUsage{
		LimitID:   hubclient.SanitizeTerminalText(rl.LimitID),
		LimitName: hubclient.SanitizeTerminalText(rl.LimitName),
		PlanType:  hubclient.SanitizeTerminalText(rl.PlanType),
		Primary:   cloneRateLimitWindow(rl.Primary),
		Secondary: cloneRateLimitWindow(rl.Secondary),
		UpdatedAt: time.Now(),
	}
	for _, g := range rl.Groups {
		out.Groups = append(out.Groups, QuotaGroup{
			Name:      hubclient.SanitizeTerminalText(g.Name),
			Primary:   cloneRateLimitWindow(g.Primary),
			Secondary: cloneRateLimitWindow(g.Secondary),
		})
	}
	if rl.Credits != nil && rl.Credits.Remaining != nil {
		v := *rl.Credits.Remaining
		out.CreditsRemaining = &v
	}
	return out
}

func cloneRateLimitWindow(w *RateLimitWindow) *RateLimitWindow {
	if w == nil {
		return nil
	}
	cp := &RateLimitWindow{}
	if w.UsedPercent != nil {
		v := *w.UsedPercent
		cp.UsedPercent = &v
	}
	if w.WindowDurationMins != nil {
		v := *w.WindowDurationMins
		cp.WindowDurationMins = &v
	}
	if w.ResetsAt != nil {
		v := *w.ResetsAt
		cp.ResetsAt = &v
	}
	return cp
}

func fetchThreadStatus(ctx context.Context, hub HubTransport, threadID, workspace string, forceReload, allowResume bool) (json.RawMessage, error) {
	params := map[string]any{"thread_id": threadID, "workspace": workspace}
	if forceReload {
		params["force_reload"] = true
	}
	raw, err := hub.Call(ctx, "threads/status", params)
	if err != nil && allowResume && strings.Contains(err.Error(), "session_not_owned") {
		if _, rerr := hub.Call(ctx, "threads/resume", map[string]any{"thread_id": threadID, "workspace": workspace}); rerr == nil {
			raw, err = hub.Call(ctx, "threads/status", params)
		}
	}
	return raw, err
}

func applyTokenUsageParams(prev *SessionUsage, raw json.RawMessage) *SessionUsage {
	var p struct {
		TokenUsage json.RawMessage `json:"tokenUsage"`
	}
	if json.Unmarshal(raw, &p) != nil || len(p.TokenUsage) == 0 {
		return prev
	}
	if string(p.TokenUsage) == "null" {
		return applyTokenUsageObject(prev, nil, true)
	}
	return applyTokenUsageObject(prev, p.TokenUsage, false)
}

func applyTokenUsageObject(prev *SessionUsage, raw json.RawMessage, clearContext bool) *SessionUsage {
	out := cloneSessionUsage(prev)
	if out == nil {
		out = &SessionUsage{}
	}
	out.UpdatedAt = time.Now()
	if clearContext {
		out.ContextTokens = nil
		out.ContextWindow = nil
		return out
	}
	var tu struct {
		Last *struct {
			TotalTokens *int64 `json:"totalTokens"`
		} `json:"last"`
		Total *struct {
			TotalTokens *int64 `json:"totalTokens"`
		} `json:"total"`
		ModelContextWindow *int64 `json:"modelContextWindow"`
	}
	if json.Unmarshal(raw, &tu) != nil {
		return prev
	}
	var used *int64
	if tu.Last != nil && tu.Last.TotalTokens != nil && *tu.Last.TotalTokens >= 0 {
		v := *tu.Last.TotalTokens
		used = &v
	}
	var total *int64
	if tu.Total != nil && tu.Total.TotalTokens != nil && *tu.Total.TotalTokens >= 0 {
		v := *tu.Total.TotalTokens
		total = &v
	}
	window := out.ContextWindow
	if tu.ModelContextWindow != nil && *tu.ModelContextWindow > 0 {
		v := *tu.ModelContextWindow
		window = &v
	}
	hasContext := used != nil && window != nil && *window > 0
	if !hasContext && total == nil {
		return prev
	}
	if hasContext {
		out.ContextTokens = used
		out.ContextWindow = window
	}
	if total != nil {
		out.TotalTokens = total
	}
	return out
}

func cloneSessionUsage(u *SessionUsage) *SessionUsage {
	if u == nil {
		return nil
	}
	cp := *u
	if u.ContextTokens != nil {
		v := *u.ContextTokens
		cp.ContextTokens = &v
	}
	if u.TotalTokens != nil {
		v := *u.TotalTokens
		cp.TotalTokens = &v
	}
	if u.ContextWindow != nil {
		v := *u.ContextWindow
		cp.ContextWindow = &v
	}
	cp.Primary = cloneRateLimitWindow(u.Primary)
	cp.Secondary = cloneRateLimitWindow(u.Secondary)
	if len(u.Groups) > 0 {
		cp.Groups = make([]QuotaGroup, len(u.Groups))
		for i, g := range u.Groups {
			cp.Groups[i] = QuotaGroup{
				Name:      g.Name,
				Primary:   cloneRateLimitWindow(g.Primary),
				Secondary: cloneRateLimitWindow(g.Secondary),
			}
		}
	}
	if u.CreditsRemaining != nil {
		v := *u.CreditsRemaining
		cp.CreditsRemaining = &v
	}
	return &cp
}

func mergeSessionUsage(base, incoming *SessionUsage) *SessionUsage {
	if incoming == nil {
		return cloneSessionUsage(base)
	}
	if base == nil {
		return cloneSessionUsage(incoming)
	}
	out := cloneSessionUsage(base)
	if incoming.LimitID != "" {
		out.LimitID = incoming.LimitID
	}
	if incoming.LimitName != "" {
		out.LimitName = incoming.LimitName
	}
	if incoming.PlanType != "" {
		out.PlanType = incoming.PlanType
	}
	if incoming.ContextTokens != nil {
		v := *incoming.ContextTokens
		out.ContextTokens = &v
	}
	if incoming.TotalTokens != nil {
		v := *incoming.TotalTokens
		out.TotalTokens = &v
	}
	if incoming.ContextWindow != nil {
		v := *incoming.ContextWindow
		out.ContextWindow = &v
	}
	if incoming.Primary != nil {
		out.Primary = cloneRateLimitWindow(incoming.Primary)
	}
	if incoming.Secondary != nil {
		out.Secondary = cloneRateLimitWindow(incoming.Secondary)
	}
	if len(incoming.Groups) > 0 {
		out.Groups = cloneSessionUsage(incoming).Groups
	}
	if incoming.CreditsRemaining != nil {
		v := *incoming.CreditsRemaining
		out.CreditsRemaining = &v
	}
	out.UpdatedAt = incoming.UpdatedAt
	return out
}

func quotaFromUsageWithoutContext(u *SessionUsage) *SessionUsage {
	if u == nil {
		return nil
	}
	cp := cloneSessionUsage(u)
	cp.ContextTokens = nil
	cp.TotalTokens = nil
	cp.ContextWindow = nil
	return cp
}

func defaultModelID(models []ModelInfo) string {
	picked := ""
	for _, m := range models {
		if picked == "" {
			picked = m.ID
		}
		if m.IsDefault {
			return m.ID
		}
	}
	return picked
}

func isTakeoverErrorText(errText string) bool {
	lower := strings.ToLower(errText)
	return strings.Contains(lower, "active_writer") ||
		strings.Contains(lower, "session_not_owned") ||
		strings.Contains(lower, "session_busy")
}

func parseAccountSummaries(raw json.RawMessage) []AccountSummary {
	var wire struct {
		Data []AccountSummary `json:"data"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return nil
	}
	for i := range wire.Data {
		wire.Data[i].Label = hubclient.SanitizeTerminalText(wire.Data[i].Label)
		wire.Data[i].AuthSummary = hubclient.SanitizeTerminalText(wire.Data[i].AuthSummary)
		wire.Data[i].Reason = hubclient.SanitizeTerminalText(wire.Data[i].Reason)
		wire.Data[i].Note = hubclient.SanitizeTerminalText(wire.Data[i].Note)
		for j := range wire.Data[i].Accounts {
			wire.Data[i].Accounts[j].Label = hubclient.SanitizeTerminalText(wire.Data[i].Accounts[j].Label)
			wire.Data[i].Accounts[j].AuthSummary = hubclient.SanitizeTerminalText(wire.Data[i].Accounts[j].AuthSummary)
		}
	}
	return wire.Data
}

func parseAccountLoginInfo(raw json.RawMessage) *AccountLoginInfo {
	var info AccountLoginInfo
	if json.Unmarshal(raw, &info) != nil || strings.TrimSpace(info.Mode) == "" {
		return nil
	}
	info.VerificationURL = hubclient.SanitizeTerminalText(info.VerificationURL)
	info.UserCode = hubclient.SanitizeTerminalText(info.UserCode)
	info.Command = hubclient.SanitizeTerminalText(info.Command)
	info.Note = hubclient.SanitizeTerminalText(info.Note)
	return &info
}

func parseOrchConfig(raw json.RawMessage) *OrchConfig {
	var cfg OrchConfig
	if json.Unmarshal(raw, &cfg) != nil || len(cfg.Roles) == 0 {
		return nil
	}
	for i := range cfg.Roles {
		cfg.Roles[i].AgentLabel = hubclient.SanitizeTerminalText(cfg.Roles[i].AgentLabel)
		cfg.Roles[i].AccountLabel = hubclient.SanitizeTerminalText(cfg.Roles[i].AccountLabel)
		cfg.Roles[i].Reason = hubclient.SanitizeTerminalText(cfg.Roles[i].Reason)
	}
	return &cfg
}

func sanitizeOrchRun(r *OrchRunSummary) {
	if r == nil {
		return
	}
	r.Title = hubclient.SanitizeTerminalText(r.Title)
	r.Goal = hubclient.SanitizeTerminalText(r.Goal)
	r.Error = hubclient.SanitizeTerminalText(r.Error)
	r.WorktreeBranch = hubclient.SanitizeTerminalText(r.WorktreeBranch)
	r.WorktreeFallbackNote = hubclient.SanitizeTerminalText(r.WorktreeFallbackNote)
	r.PlanText = hubclient.SanitizeTerminalText(r.PlanText)
	r.FinalSummary = hubclient.SanitizeTerminalText(r.FinalSummary)
	r.Brief.SourceAgent = hubclient.SanitizeTerminalText(r.Brief.SourceAgent)
	r.Brief.SourceTitle = hubclient.SanitizeTerminalText(r.Brief.SourceTitle)
	r.Brief.Goal = hubclient.SanitizeTerminalText(r.Brief.Goal)
	r.Brief.PlanSummary = hubclient.SanitizeTerminalText(r.Brief.PlanSummary)
	r.CreatedAt = normalizeTimestampMs(float64(r.CreatedAt))
	r.UpdatedAt = normalizeTimestampMs(float64(r.UpdatedAt))
	r.FinishedAt = normalizeTimestampMs(float64(r.FinishedAt))
	if r.PendingGate != nil {
		r.PendingGate.Title = hubclient.SanitizeTerminalText(r.PendingGate.Title)
		r.PendingGate.Summary = hubclient.SanitizeTerminalText(r.PendingGate.Summary)
		r.PendingGate.ResumeFeedback = hubclient.SanitizeTerminalText(r.PendingGate.ResumeFeedback)
	}
	for i := range r.Steps {
		s := &r.Steps[i]
		s.AgentLabel = hubclient.SanitizeTerminalText(s.AgentLabel)
		s.AccountLabel = hubclient.SanitizeTerminalText(s.AccountLabel)
		s.Model = hubclient.SanitizeTerminalText(s.Model)
		s.Effort = hubclient.SanitizeTerminalText(s.Effort)
		s.Verdict = hubclient.SanitizeTerminalText(s.Verdict)
		s.Summary = hubclient.SanitizeTerminalText(s.Summary)
		s.Output = hubclient.SanitizeTerminalText(s.Output)
		s.Error = hubclient.SanitizeTerminalText(s.Error)
		s.StartedAt = normalizeTimestampMs(float64(s.StartedAt))
		s.FinishedAt = normalizeTimestampMs(float64(s.FinishedAt))
	}
}

func sortOrchRunsDesc(runs []OrchRunSummary) {
	sort.SliceStable(runs, func(i, j int) bool {
		ti := runs[i].UpdatedAt
		if ti == 0 {
			ti = runs[i].CreatedAt
		}
		tj := runs[j].UpdatedAt
		if tj == 0 {
			tj = runs[j].CreatedAt
		}
		if tj != ti {
			return tj < ti
		}
		return runs[i].ID < runs[j].ID
	})
}

func orchRunIsActive(status string) bool {
	return status == "pending" ||
		status == "running" ||
		status == "waiting_decision" ||
		strings.HasPrefix(status, "awaiting_")
}

// orchRunIsExecuting reports whether the pipeline is actively progressing (not paused on a user gate).
func orchRunIsExecuting(status string) bool {
	return status == "pending" ||
		status == "running" ||
		status == "waiting_decision"
}

func orchRunIsTerminal(status string) bool {
	return status == "completed" || status == "failed" || status == "cancelled"
}

func orchRunStepThreadIDs(run *OrchRunSummary) map[string]bool {
	if run == nil {
		return nil
	}
	ids := make(map[string]bool, len(run.Steps)+len(run.RoleThreads))
	for _, s := range run.Steps {
		if tid := strings.TrimSpace(s.ThreadID); tid != "" {
			ids[tid] = true
		}
	}
	for _, rt := range run.RoleThreads {
		if tid := strings.TrimSpace(rt.ThreadID); tid != "" {
			ids[tid] = true
		}
	}
	return ids
}

func allOrchChildThreadIDs(runs []OrchRunSummary) map[string]bool {
	if len(runs) == 0 {
		return nil
	}
	protected := make(map[string]bool, len(runs))
	hidden := make(map[string]bool, len(runs)*3)
	for i := range runs {
		if src := strings.TrimSpace(firstNonEmpty(runs[i].SourceThreadID, runs[i].Brief.SourceThreadID)); src != "" {
			protected[src] = true
		}
		for _, s := range runs[i].Steps {
			if tid := strings.TrimSpace(s.ThreadID); tid != "" {
				hidden[tid] = true
			}
		}
		for _, rt := range runs[i].RoleThreads {
			if tid := strings.TrimSpace(rt.ThreadID); tid != "" {
				hidden[tid] = true
			}
		}
	}
	for src := range protected {
		delete(hidden, src)
	}
	return hidden
}

// filterVisibleSessions hides internal orchestrator step/role threads from session lists
// while always protecting source chats that launched an orchestrator handoff.
func filterVisibleSessions(sessions []SessionItem, runs []OrchRunSummary) []SessionItem {
	if len(runs) == 0 || len(sessions) == 0 {
		return sessions
	}
	hidden := allOrchChildThreadIDs(runs)
	if len(hidden) == 0 {
		return sessions
	}
	out := make([]SessionItem, 0, len(sessions))
	for _, s := range sessions {
		if !hidden[s.ID] {
			out = append(out, s)
		}
	}
	return out
}

func parseOrchRunSingle(raw json.RawMessage) *OrchRunSummary {
	var wrap struct {
		Run OrchRunSummary `json:"run"`
	}
	if json.Unmarshal(raw, &wrap) == nil && wrap.Run.ID != "" {
		sanitizeOrchRun(&wrap.Run)
		return &wrap.Run
	}
	var direct OrchRunSummary
	if json.Unmarshal(raw, &direct) == nil && direct.ID != "" {
		sanitizeOrchRun(&direct)
		return &direct
	}
	return nil
}

func parseOrchRuns(raw json.RawMessage) []OrchRunSummary {
	var wire struct {
		Data []OrchRunSummary `json:"data"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return nil
	}
	for i := range wire.Data {
		sanitizeOrchRun(&wire.Data[i])
	}
	sortOrchRunsDesc(wire.Data)
	return wire.Data
}

func parseGitStashes(raw json.RawMessage) []GitStashItem {
	var wire struct {
		Stashes []GitStashItem `json:"stashes"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return nil
	}
	for i := range wire.Stashes {
		wire.Stashes[i].Ref = hubclient.SanitizeTerminalText(wire.Stashes[i].Ref)
		wire.Stashes[i].Message = hubclient.SanitizeTerminalText(wire.Stashes[i].Message)
		wire.Stashes[i].CreatedAt = hubclient.SanitizeTerminalText(wire.Stashes[i].CreatedAt)
	}
	return wire.Stashes
}

func parseHostUpdateInfo(raw json.RawMessage) (HostUpdateInfo, error) {
	var info HostUpdateInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return HostUpdateInfo{}, err
	}
	info.CurrentVersion = hubclient.SanitizeTerminalText(info.CurrentVersion)
	info.LatestVersion = hubclient.SanitizeTerminalText(info.LatestVersion)
	info.AssetName = hubclient.SanitizeTerminalText(info.AssetName)
	return info, nil
}

func parseHostUpdateApplyInfo(raw json.RawMessage) (HostUpdateApplyInfo, error) {
	var info HostUpdateApplyInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return HostUpdateApplyInfo{}, err
	}
	info.CurrentVersion = hubclient.SanitizeTerminalText(info.CurrentVersion)
	info.TargetVersion = hubclient.SanitizeTerminalText(info.TargetVersion)
	info.ReloadNote = hubclient.SanitizeTerminalText(info.ReloadNote)
	return info, nil
}
