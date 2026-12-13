package orchestrator

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	runStoreFileName    = "orchestrator_runs.json"
	maxRunStoreBytes    = 8 << 20
	maxStoredRuns       = 64
	maxStepOutputBytes  = 64 * 1024
	maxSummaryRunes     = 400
	maxRunTextBytes     = 64 * 1024
	maxRunErrorBytes    = 1024
	defaultReviewRounds = 3
)

var validRunIDPattern = regexp.MustCompile(`^orch_[0-9a-f]{16}$`)

// RunStatus represents the coarse lifecycle state of an orchestrated run.
type RunStatus string

const (
	RunPending                RunStatus = "pending"
	RunRunning                RunStatus = "running"
	RunAwaitingPlanApproval   RunStatus = "awaiting_plan_approval"
	RunAwaitingDeployApproval RunStatus = "awaiting_deploy_approval"
	RunAwaitingBudgetApproval RunStatus = "awaiting_budget_approval"
	RunWaitingDecision        RunStatus = "waiting_decision"
	RunCompleted              RunStatus = "completed"
	RunFailed                 RunStatus = "failed"
	RunCancelled              RunStatus = "cancelled"
)

// IsTerminal reports whether the run has reached a terminal state.
func (s RunStatus) IsTerminal() bool {
	return s == RunCompleted || s == RunFailed || s == RunCancelled
}

// IsActive reports whether the run is currently executing inside the host runner.
func (s RunStatus) IsActive() bool {
	return s == RunPending || s == RunRunning || s == RunWaitingDecision
}

// IsAwaitingApproval reports whether the run is paused at a user approval gate.
func (s RunStatus) IsAwaitingApproval() bool {
	return s == RunAwaitingPlanApproval || s == RunAwaitingDeployApproval || s == RunAwaitingBudgetApproval
}

// StepStatus represents the lifecycle state of a single role execution step.
type StepStatus string

const (
	StepPending         StepStatus = "pending"
	StepRunning         StepStatus = "running"
	StepWaitingDecision StepStatus = "waiting_decision"
	StepCompleted       StepStatus = "completed"
	StepFailed          StepStatus = "failed"
	StepSkipped         StepStatus = "skipped"
	StepCancelled       StepStatus = "cancelled"
)

// HandoffBrief captures compact cross-provider context when Door 2 upgrades an existing thread.
type HandoffBrief struct {
	SourceThreadID       string `json:"source_thread_id,omitempty"`
	SourceConversationID string `json:"source_conversation_id,omitempty"`
	SourceAgent          string `json:"source_agent,omitempty"`
	SourceTitle          string `json:"source_title,omitempty"`
	Goal                 string `json:"goal,omitempty"`
	PlanSummary          string `json:"plan_summary,omitempty"`
	GitBranch            string `json:"git_branch,omitempty"`
	GitStatusSummary     string `json:"git_status_summary,omitempty"`
	SkipPlanner          bool   `json:"skip_planner,omitempty"`
}

// StepTokenUsage tracks token & cache consumption attributed to a single step or aggregated run.
type StepTokenUsage struct {
	InputTokens       int64 `json:"input_tokens,omitempty"`
	CachedInputTokens int64 `json:"cached_input_tokens,omitempty"`
	CacheWriteTokens  int64 `json:"cache_write_tokens,omitempty"`
	OutputTokens      int64 `json:"output_tokens,omitempty"`
	ReasoningTokens   int64 `json:"reasoning_tokens,omitempty"`
	TotalTokens       int64 `json:"total_tokens,omitempty"`
	ContextTokens     int64 `json:"context_tokens,omitempty"`
	ContextWindow     int64 `json:"context_window,omitempty"`
	Estimated         bool  `json:"estimated,omitempty"`
}

// RoleThreadState records an active warm thread lease for one orchestrator role.
type RoleThreadState struct {
	ThreadID          string         `json:"thread_id"`
	Agent             string         `json:"agent"`
	AccountID         string         `json:"account_id,omitempty"`
	Model             string         `json:"model,omitempty"`
	Effort            string         `json:"effort,omitempty"`
	Workspace         string         `json:"workspace"`
	TurnCount         int            `json:"turn_count,omitempty"`
	LastContextTokens int64          `json:"last_context_tokens,omitempty"`
	ContextWindow     int64          `json:"context_window,omitempty"`
	CumulativeUsage   StepTokenUsage `json:"cumulative_usage,omitempty"`
}

// StepAttachment records a user-provided image or file attachment on a follow-up step.
type StepAttachment struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // "image" | "file"
}

// RunStep records one role execution inside an orchestrator run.
type RunStep struct {
	ID           string           `json:"id"`
	Role         string           `json:"role"`
	Round        int              `json:"round"`
	Agent        string           `json:"agent"`
	AgentLabel   string           `json:"agent_label,omitempty"`
	AccountID    string           `json:"account_id,omitempty"`
	AccountLabel string           `json:"account_label,omitempty"`
	Model        string           `json:"model,omitempty"`
	Effort       string           `json:"effort,omitempty"`
	ThreadID     string           `json:"thread_id,omitempty"`
	TurnID       string           `json:"turn_id,omitempty"`
	WorktreePath string           `json:"worktree_path,omitempty"`
	ReusedThread bool             `json:"reused_thread,omitempty"`
	Status       StepStatus       `json:"status"`
	Verdict      string           `json:"verdict,omitempty"`
	Summary      string           `json:"summary,omitempty"`
	Output       string           `json:"output,omitempty"`
	Error        string           `json:"error,omitempty"`
	Attachments  []StepAttachment `json:"attachments,omitempty"`
	Usage        *StepTokenUsage  `json:"usage,omitempty"`
	StartedAt    int64            `json:"started_at,omitempty"`
	FinishedAt   int64            `json:"finished_at,omitempty"`
}

// PendingGate describes an explicit user approval gate pausing the DAG.
type PendingGate struct {
	Gate           string `json:"gate"` // "plan_approval" | "deploy_approval" | "budget_approval"
	StepID         string `json:"step_id,omitempty"`
	Title          string `json:"title"`
	Summary        string `json:"summary,omitempty"`
	ResumeStage    string `json:"resume_stage,omitempty"`
	ResumeRound    int    `json:"resume_round,omitempty"`
	ResumeFeedback string `json:"resume_feedback,omitempty"`
	PromptedAt     int64  `json:"prompted_at"`
}

// Run captures the complete state and timeline of a multi-agent orchestrated workflow.
type Run struct {
	ID                    string                     `json:"id"`
	ConversationID        string                     `json:"conversation_id"`
	SourceThreadID        string                     `json:"source_thread_id,omitempty"`
	SourceAgent           string                     `json:"source_agent,omitempty"`
	EntryMode             string                     `json:"entry_mode"` // "new" | "handoff"
	Workspace             string                     `json:"workspace"`
	ProjectID             string                     `json:"project_id,omitempty"`
	Title                 string                     `json:"title"`
	Goal                  string                     `json:"goal"`
	Status                RunStatus                  `json:"status"`
	CurrentStepID         string                     `json:"current_step_id,omitempty"`
	MaxReviewRounds       int                        `json:"max_review_rounds"`
	ReviewRound           int                        `json:"review_round"`
	WorktreeIsolation     bool                       `json:"worktree_isolation"`
	WorktreePath          string                     `json:"worktree_path,omitempty"`
	WorktreeBranch        string                     `json:"worktree_branch,omitempty"`
	WorktreeFallbackNote  string                     `json:"worktree_fallback_note,omitempty"`
	RequirePlanApproval   bool                       `json:"require_plan_approval"`
	RequireDeployApproval bool                       `json:"require_deploy_approval"`
	SkipDeployer          bool                       `json:"skip_deployer,omitempty"`
	ReuseRoleThreads      bool                       `json:"reuse_role_threads,omitempty"`
	SoftTokenBudget       int64                      `json:"soft_token_budget,omitempty"`
	BudgetAlertCount      int                        `json:"budget_alert_count,omitempty"`
	TokenUsage            StepTokenUsage             `json:"token_usage,omitempty"`
	RoleThreads           map[string]RoleThreadState `json:"role_threads,omitempty"`
	LastReviewTreeSHA     string                     `json:"last_review_tree_sha,omitempty"`
	PendingAttachments    []StepAttachment           `json:"pending_attachments,omitempty"`
	Brief                 HandoffBrief               `json:"brief,omitempty"`
	PendingGate           *PendingGate               `json:"pending_gate,omitempty"`
	Steps                 []RunStep                  `json:"steps,omitempty"`
	PlanText              string                     `json:"plan_text,omitempty"`
	FinalSummary          string                     `json:"final_summary,omitempty"`
	Error                 string                     `json:"error,omitempty"`
	CreatedAt             int64                      `json:"created_at"`
	UpdatedAt             int64                      `json:"updated_at"`
	FinishedAt            int64                      `json:"finished_at,omitempty"`
}

// NewRunID generates a new orchestrator run identifier (`orch_<16 hex>`).
func NewRunID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "orch_" + hex.EncodeToString(b[:]), nil
}

// ValidRunID validates run IDs accepted on RPC boundaries and filesystem worktree paths.
func ValidRunID(id string) bool {
	return validRunIDPattern.MatchString(id)
}

// RunStore persists non-secret orchestrator run state safely inside stateDir.
type RunStore struct {
	mu       sync.Mutex
	stateDir string
	path     string
	maxRuns  int
	runs     map[string]Run
}

// OpenRunStore loads `<stateDir>/orchestrator_runs.json` and reconciles any active runs
// interrupted by a host restart into an explicit retryable failed state.
func OpenRunStore(stateDir string) (*RunStore, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("state directory is required")
	}
	if err := hoststate.ValidatePrivateDir(stateDir, "orchestrator directory"); err != nil {
		return nil, err
	}
	s := &RunStore{
		stateDir: stateDir,
		path:     filepath.Join(stateDir, runStoreFileName),
		maxRuns:  maxStoredRuns,
		runs:     map[string]Run{},
	}
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *RunStore) loadLocked() error {
	f, err := hoststate.OpenPrivateFile(s.path, "orchestrator config file")
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRunStoreBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxRunStoreBytes {
		return errors.New("orchestrator runs store exceeds maximum size")
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	var records []Run
	if err := json.Unmarshal(data, &records); err != nil {
		return fmt.Errorf("invalid orchestrator runs store: %w", err)
	}
	now := time.Now().UnixMilli()
	dirty := false
	const restartErr = "Host restarted while this orchestrator run was in progress; retry to resume."
	for _, rec := range records {
		if !ValidRunID(rec.ID) {
			dirty = true
			continue
		}
		if rec.Status.IsActive() {
			rec.Status = RunFailed
			rec.Error = restartErr
			rec.UpdatedAt = now
			rec.FinishedAt = now
			for i := range rec.Steps {
				st := rec.Steps[i].Status
				if st == StepRunning || st == StepPending || st == StepWaitingDecision {
					rec.Steps[i].Status = StepFailed
					rec.Steps[i].Error = restartErr
					rec.Steps[i].FinishedAt = now
				}
			}
			dirty = true
		}
		s.runs[rec.ID] = sanitizeRun(cloneRun(rec))
	}
	if dirty {
		return s.saveLocked()
	}
	return nil
}

// Save atomically persists r and enforces bounded retention across terminal runs.
func (s *RunStore) Save(r Run) error {
	if s == nil {
		return errors.New("orchestrator run store is unavailable")
	}
	if !ValidRunID(r.ID) {
		return errors.New("invalid orchestrator run id")
	}
	cleaned := sanitizeRun(cloneRun(r))
	if cleaned.UpdatedAt == 0 {
		cleaned.UpdatedAt = time.Now().UnixMilli()
	}
	if cleaned.CreatedAt == 0 {
		cleaned.CreatedAt = cleaned.UpdatedAt
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := hoststate.ValidatePrivateDir(s.stateDir, "orchestrator directory"); err != nil {
		return err
	}
	prev, hadPrev := s.runs[cleaned.ID]
	s.runs[cleaned.ID] = cleaned
	evicted := s.pruneLocked(cleaned.ID)
	if err := s.saveLocked(); err != nil {
		if hadPrev {
			s.runs[cleaned.ID] = prev
		} else {
			delete(s.runs, cleaned.ID)
		}
		for _, old := range evicted {
			s.runs[old.ID] = old
		}
		return err
	}
	return nil
}

// Get returns a deep-cloned Run matching runID.
func (s *RunStore) Get(runID string) (Run, bool) {
	if s == nil || !ValidRunID(runID) {
		return Run{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.runs[runID]
	if !ok {
		return Run{}, false
	}
	return cloneRun(rec), true
}

// ByConversation returns the most recently updated Run associated with convID.
func (s *RunStore) ByConversation(convID string) (Run, bool) {
	if s == nil || strings.TrimSpace(convID) == "" {
		return Run{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best Run
	found := false
	for _, rec := range s.runs {
		if rec.ConversationID != convID {
			continue
		}
		if !found || rec.UpdatedAt > best.UpdatedAt || (rec.UpdatedAt == best.UpdatedAt && rec.ID > best.ID) {
			best = rec
			found = true
		}
	}
	if !found {
		return Run{}, false
	}
	return cloneRun(best), true
}

// ActiveForConversation returns a non-terminal Run (running or awaiting gate approval) for convID.
func (s *RunStore) ActiveForConversation(convID string) (Run, bool) {
	if s == nil || strings.TrimSpace(convID) == "" {
		return Run{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best Run
	found := false
	for _, rec := range s.runs {
		if rec.ConversationID != convID || rec.Status.IsTerminal() {
			continue
		}
		if !found || rec.UpdatedAt > best.UpdatedAt || (rec.UpdatedAt == best.UpdatedAt && rec.ID > best.ID) {
			best = rec
			found = true
		}
	}
	if !found {
		return Run{}, false
	}
	return cloneRun(best), true
}

// List returns runs filtered optionally by canonical/exact workspace and/or conversationID,
// ordered newest first.
func (s *RunStore) List(workspace, convID string) []Run {
	if s == nil {
		return nil
	}
	wsFilter := strings.TrimSpace(workspace)
	convFilter := strings.TrimSpace(convID)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Run, 0, len(s.runs))
	for _, rec := range s.runs {
		if wsFilter != "" && rec.Workspace != wsFilter {
			continue
		}
		if convFilter != "" && rec.ConversationID != convFilter {
			continue
		}
		out = append(out, cloneRun(rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// StepThreadIDs returns all non-empty child step thread IDs across persisted runs,
// excluding any Door 2 source thread IDs so primary user chats stay visible.
func (s *RunStore) StepThreadIDs() map[string]struct{} {
	out := make(map[string]struct{})
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.runs {
		for _, step := range rec.Steps {
			if tid := strings.TrimSpace(step.ThreadID); tid != "" {
				out[tid] = struct{}{}
			}
		}
		for _, lease := range rec.RoleThreads {
			if tid := strings.TrimSpace(lease.ThreadID); tid != "" {
				out[tid] = struct{}{}
			}
		}
	}
	for _, rec := range s.runs {
		if src := strings.TrimSpace(rec.SourceThreadID); src != "" {
			delete(out, src)
		}
	}
	return out
}

// SourceThreadIDs returns all non-empty Door 2 source thread IDs across persisted runs.
func (s *RunStore) SourceThreadIDs() map[string]struct{} {
	out := make(map[string]struct{})
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.runs {
		if src := strings.TrimSpace(rec.SourceThreadID); src != "" {
			out[src] = struct{}{}
		}
	}
	return out
}

// StepWorkspaceLookup returns the recorded worktree_path and parent run workspace
// for an orchestrator step thread ID, if present.
func (s *RunStore) StepWorkspaceLookup(threadID string) (stepWS, runWS string, ok bool) {
	tid := strings.TrimSpace(threadID)
	if s == nil || tid == "" {
		return "", "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.runs {
		for _, step := range rec.Steps {
			if strings.TrimSpace(step.ThreadID) == tid {
				return strings.TrimSpace(step.WorktreePath), strings.TrimSpace(rec.Workspace), true
			}
		}
	}
	return "", "", false
}

func (s *RunStore) pruneLocked(protectedID string) []Run {
	limit := s.maxRuns
	if limit <= 0 {
		limit = maxStoredRuns
	}
	if len(s.runs) <= limit {
		return nil
	}
	candidates := make([]Run, 0, len(s.runs))
	for _, rec := range s.runs {
		if rec.ID == protectedID {
			continue
		}
		candidates = append(candidates, rec)
	}
	sort.Slice(candidates, func(i, j int) bool {
		ti, tj := candidates[i].Status.IsTerminal(), candidates[j].Status.IsTerminal()
		if ti != tj {
			return ti
		}
		if candidates[i].UpdatedAt != candidates[j].UpdatedAt {
			return candidates[i].UpdatedAt < candidates[j].UpdatedAt
		}
		return candidates[i].ID < candidates[j].ID
	})
	toRemove := len(s.runs) - limit
	evicted := make([]Run, 0, toRemove)
	for i := 0; i < toRemove && i < len(candidates); i++ {
		rec := candidates[i]
		delete(s.runs, rec.ID)
		evicted = append(evicted, rec)
	}
	return evicted
}

func (s *RunStore) saveLocked() error {
	records := make([]Run, 0, len(s.runs))
	for _, rec := range s.runs {
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].UpdatedAt != records[j].UpdatedAt {
			return records[i].UpdatedAt > records[j].UpdatedAt
		}
		return records[i].ID > records[j].ID
	})
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(s.stateDir, "orchestrator_runs.json.tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// CloneStepTokenUsage deep-clones an optional StepTokenUsage pointer.
func CloneStepTokenUsage(u *StepTokenUsage) *StepTokenUsage {
	if u == nil {
		return nil
	}
	cp := *u
	return &cp
}

// SanitizeStepTokenUsage clamps negative counters cleanly.
func SanitizeStepTokenUsage(u StepTokenUsage) StepTokenUsage {
	clampNonNeg := func(v int64) int64 {
		if v < 0 {
			return 0
		}
		return v
	}
	u.InputTokens = clampNonNeg(u.InputTokens)
	u.CachedInputTokens = clampNonNeg(u.CachedInputTokens)
	u.CacheWriteTokens = clampNonNeg(u.CacheWriteTokens)
	u.OutputTokens = clampNonNeg(u.OutputTokens)
	u.ReasoningTokens = clampNonNeg(u.ReasoningTokens)
	u.TotalTokens = clampNonNeg(u.TotalTokens)
	u.ContextTokens = clampNonNeg(u.ContextTokens)
	u.ContextWindow = clampNonNeg(u.ContextWindow)
	return u
}

// AggregateStepUsage sums token consumption across all non-user steps of a run.
func AggregateStepUsage(steps []RunStep) StepTokenUsage {
	var agg StepTokenUsage
	for _, st := range steps {
		if st.Role == RoleUser || st.Usage == nil {
			continue
		}
		u := SanitizeStepTokenUsage(*st.Usage)
		if u.TotalTokens == 0 && u.ContextTokens == 0 && u.InputTokens == 0 && u.OutputTokens == 0 {
			continue
		}
		agg.InputTokens += u.InputTokens
		agg.CachedInputTokens += u.CachedInputTokens
		agg.CacheWriteTokens += u.CacheWriteTokens
		agg.OutputTokens += u.OutputTokens
		agg.ReasoningTokens += u.ReasoningTokens
		agg.TotalTokens += u.TotalTokens
		if u.ContextTokens > agg.ContextTokens {
			agg.ContextTokens = u.ContextTokens
		}
		if u.ContextWindow > agg.ContextWindow {
			agg.ContextWindow = u.ContextWindow
		}
		if u.Estimated {
			agg.Estimated = true
		}
	}
	return agg
}

// CloneStepAttachments returns a deep copy of attachments (or nil when empty).
func CloneStepAttachments(src []StepAttachment) []StepAttachment {
	if len(src) == 0 {
		return nil
	}
	out := make([]StepAttachment, len(src))
	copy(out, src)
	return out
}

// SanitizeStepAttachments normalizes attachment paths/kinds and drops invalid items.
func SanitizeStepAttachments(src []StepAttachment) []StepAttachment {
	if len(src) == 0 {
		return nil
	}
	const maxAttachments = 8
	out := make([]StepAttachment, 0, min(len(src), maxAttachments))
	for _, att := range src {
		p := strings.TrimSpace(att.Path)
		if p == "" || strings.ContainsAny(p, "\r\n\x00") {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(att.Kind))
		if kind != "image" {
			kind = "file"
		}
		out = append(out, StepAttachment{Path: p, Kind: kind})
		if len(out) >= maxAttachments {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// HasWorktreeStepHistory reports whether this run ever used an isolated worktree distinct from its project workspace.
func HasWorktreeStepHistory(r Run) bool {
	if strings.TrimSpace(r.WorktreeBranch) != "" {
		return true
	}
	baseWS := canonicalizeDir(r.Workspace)
	for _, st := range r.Steps {
		wt := strings.TrimSpace(st.WorktreePath)
		if wt == "" {
			continue
		}
		if baseWS == "" || canonicalizeDir(wt) != baseWS {
			return true
		}
	}
	return false
}

func cloneRun(r Run) Run {
	r.PendingAttachments = CloneStepAttachments(r.PendingAttachments)
	if len(r.Steps) > 0 {
		steps := make([]RunStep, len(r.Steps))
		for i, st := range r.Steps {
			st.Usage = CloneStepTokenUsage(st.Usage)
			st.Attachments = CloneStepAttachments(st.Attachments)
			steps[i] = st
		}
		r.Steps = steps
	}
	if len(r.RoleThreads) > 0 {
		rt := make(map[string]RoleThreadState, len(r.RoleThreads))
		for k, v := range r.RoleThreads {
			rt[k] = v
		}
		r.RoleThreads = rt
	}
	if r.PendingGate != nil {
		g := *r.PendingGate
		r.PendingGate = &g
	}
	return r
}

func sanitizeRun(r Run) Run {
	if r.MaxReviewRounds <= 0 {
		r.MaxReviewRounds = defaultReviewRounds
	}
	r.SoftTokenBudget = sanitizeSoftTokenBudget(r.SoftTokenBudget)
	if r.BudgetAlertCount < 0 {
		r.BudgetAlertCount = 0
	}
	r.PlanText = truncateUTF8Bytes(r.PlanText, maxRunTextBytes)
	r.FinalSummary = truncateUTF8Bytes(r.FinalSummary, maxRunTextBytes)
	r.Error = truncateUTF8Bytes(r.Error, maxRunErrorBytes)
	r.Brief.PlanSummary = truncateUTF8Bytes(r.Brief.PlanSummary, maxRunTextBytes)
	if r.PendingGate != nil {
		r.PendingGate.Summary = truncateRunes(r.PendingGate.Summary, maxSummaryRunes)
		r.PendingGate.ResumeFeedback = truncateUTF8Bytes(r.PendingGate.ResumeFeedback, maxRunTextBytes)
		if r.PendingGate.ResumeRound < 0 {
			r.PendingGate.ResumeRound = 0
		}
	}
	r.PendingAttachments = SanitizeStepAttachments(r.PendingAttachments)
	hasStepUsage := false
	for i := range r.Steps {
		r.Steps[i].Output = truncateUTF8Bytes(r.Steps[i].Output, maxStepOutputBytes)
		r.Steps[i].Summary = truncateRunes(r.Steps[i].Summary, maxSummaryRunes)
		r.Steps[i].Error = truncateUTF8Bytes(r.Steps[i].Error, maxRunErrorBytes)
		r.Steps[i].Attachments = SanitizeStepAttachments(r.Steps[i].Attachments)
		if r.Steps[i].Usage != nil {
			u := SanitizeStepTokenUsage(*r.Steps[i].Usage)
			r.Steps[i].Usage = &u
			hasStepUsage = true
		}
	}
	if len(r.RoleThreads) > 0 {
		for k, lease := range r.RoleThreads {
			if lease.TurnCount < 0 {
				lease.TurnCount = 0
			}
			if lease.LastContextTokens < 0 {
				lease.LastContextTokens = 0
			}
			if lease.ContextWindow < 0 {
				lease.ContextWindow = 0
			}
			lease.CumulativeUsage = SanitizeStepTokenUsage(lease.CumulativeUsage)
			r.RoleThreads[k] = lease
		}
	}
	if hasStepUsage {
		r.TokenUsage = AggregateStepUsage(r.Steps)
	} else {
		r.TokenUsage = SanitizeStepTokenUsage(r.TokenUsage)
	}
	if r.LastReviewTreeSHA != "" && !validTreeOID(r.LastReviewTreeSHA) {
		r.LastReviewTreeSHA = ""
	}
	return r
}

func truncateRunes(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	if maxRunes <= 0 || trimmed == "" {
		return trimmed
	}
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
