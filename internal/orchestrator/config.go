package orchestrator

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/warmdev/modex/internal/accounts"
	"github.com/warmdev/modex/internal/hoststate"
)

const (
	RolePlanner     = "planner"
	RoleImplementer = "implementer"
	RoleReviewer    = "reviewer"
	RoleDeployer    = "deployer"
	RoleUser        = "user"

	configFileName     = "orchestrator.json"
	maxConfigFileBytes = 256 * 1024
	maxSoftTokenBudget = int64(100_000_000)
)

// OrderedRoles defines canonical Phase 4 orchestration workflow roles.
var OrderedRoles = []string{RolePlanner, RoleImplementer, RoleReviewer, RoleDeployer}

var defaultRoleAgentOrder = map[string][]string{
	RolePlanner:     {"antigravity", "codex", "claude", "opencode"},
	RoleImplementer: {"codex", "claude", "antigravity", "opencode"},
	RoleReviewer:    {"claude", "antigravity", "codex", "opencode"},
	RoleDeployer:    {"codex", "opencode", "claude", "antigravity"},
}

// RoleAssignment configures which agent + account profile runs one role.
type RoleAssignment struct {
	Agent     string `json:"agent"`
	AccountID string `json:"account_id,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
}

// Config is the persisted host-level orchestrator configuration.
type Config struct {
	Version               int                       `json:"version"`
	Roles                 map[string]RoleAssignment `json:"roles"`
	WorktreeIsolation     bool                      `json:"worktree_isolation"`
	RequirePlanApproval   bool                      `json:"require_plan_approval"`
	RequireDeployApproval bool                      `json:"require_deploy_approval"`
	ReuseRoleThreads      bool                      `json:"reuse_role_threads"`
	SoftTokenBudget       int64                     `json:"soft_token_budget,omitempty"`
}

// ResolvedRole enriches a role assignment with live readiness & account metadata.
type ResolvedRole struct {
	Role         string `json:"role"`
	Agent        string `json:"agent"`
	AgentLabel   string `json:"agent_label,omitempty"`
	AccountID    string `json:"account_id"`
	AccountLabel string `json:"account_label,omitempty"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	Ready        bool   `json:"ready"`
	Reason       string `json:"reason,omitempty"`
	IsDefault    bool   `json:"is_default"`
}

// ResolvedConfig is returned by orchestrator/config/get and orchestrator/config/set.
type ResolvedConfig struct {
	Version               int            `json:"version"`
	Roles                 []ResolvedRole `json:"roles"`
	WorktreeIsolation     bool           `json:"worktree_isolation"`
	RequirePlanApproval   bool           `json:"require_plan_approval"`
	RequireDeployApproval bool           `json:"require_deploy_approval"`
	ReuseRoleThreads      bool           `json:"reuse_role_threads"`
	SoftTokenBudget       int64          `json:"soft_token_budget,omitempty"`
}

// Store persists <stateDir>/orchestrator.json safely.
type Store struct {
	mu       sync.Mutex
	stateDir string
	path     string
	cfg      Config
}

// DefaultConfig returns sensible defaults with empty role overrides (resolved dynamically).
func DefaultConfig() Config {
	return Config{
		Version:               1,
		Roles:                 map[string]RoleAssignment{},
		WorktreeIsolation:     true,
		RequirePlanApproval:   true,
		RequireDeployApproval: true,
		ReuseRoleThreads:      true,
		SoftTokenBudget:       0,
	}
}

// ValidRole returns true if role is one of the 4 canonical Phase 4 roles.
func ValidRole(role string) bool {
	for _, r := range OrderedRoles {
		if r == role {
			return true
		}
	}
	return false
}

// Open loads or initializes orchestrator configuration under stateDir.
func Open(stateDir string) (*Store, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("state directory is required")
	}
	if err := hoststate.ValidatePrivateDir(stateDir, "orchestrator directory"); err != nil {
		return nil, err
	}
	s := &Store{
		stateDir: stateDir,
		path:     filepath.Join(stateDir, configFileName),
		cfg:      DefaultConfig(),
	}
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) loadLocked() error {
	f, err := hoststate.OpenPrivateFile(s.path, "orchestrator config file")
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigFileBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxConfigFileBytes {
		return errors.New("orchestrator config exceeds maximum size")
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	var parsed struct {
		Version               int                       `json:"version"`
		Roles                 map[string]RoleAssignment `json:"roles"`
		WorktreeIsolation     bool                      `json:"worktree_isolation"`
		RequirePlanApproval   bool                      `json:"require_plan_approval"`
		RequireDeployApproval bool                      `json:"require_deploy_approval"`
		ReuseRoleThreads      *bool                     `json:"reuse_role_threads"`
		SoftTokenBudget       int64                     `json:"soft_token_budget,omitempty"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("invalid orchestrator config: %w", err)
	}
	cleaned := DefaultConfig()
	cleaned.WorktreeIsolation = parsed.WorktreeIsolation
	cleaned.RequirePlanApproval = parsed.RequirePlanApproval
	cleaned.RequireDeployApproval = parsed.RequireDeployApproval
	if parsed.ReuseRoleThreads != nil {
		cleaned.ReuseRoleThreads = *parsed.ReuseRoleThreads
	}
	cleaned.SoftTokenBudget = sanitizeSoftTokenBudget(parsed.SoftTokenBudget)
	for role, assign := range parsed.Roles {
		if !ValidRole(role) {
			continue
		}
		agent := strings.TrimSpace(assign.Agent)
		if !validAgentID(agent) {
			continue
		}
		acc := strings.TrimSpace(assign.AccountID)
		if acc == "" {
			acc = accounts.DefaultAccountID
		}
		cleaned.Roles[role] = RoleAssignment{
			Agent:     agent,
			AccountID: acc,
			Model:     sanitizeShort(assign.Model, 96),
			Effort:    sanitizeShort(assign.Effort, 24),
		}
	}
	s.cfg = cleaned
	return nil
}

func (s *Store) saveLocked() error {
	s.cfg.Version = 1
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(s.stateDir, "orchestrator.json.tmp-*")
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

// Config returns a copy of the stored Config.
func (s *Store) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Config{
		Version:               1,
		Roles:                 make(map[string]RoleAssignment, len(s.cfg.Roles)),
		WorktreeIsolation:     s.cfg.WorktreeIsolation,
		RequirePlanApproval:   s.cfg.RequirePlanApproval,
		RequireDeployApproval: s.cfg.RequireDeployApproval,
		ReuseRoleThreads:      s.cfg.ReuseRoleThreads,
		SoftTokenBudget:       sanitizeSoftTokenBudget(s.cfg.SoftTokenBudget),
	}
	for k, v := range s.cfg.Roles {
		out.Roles[k] = v
	}
	return out
}

// Resolve merges saved role assignments (or smart cross-provider defaults) against
// live runtime/account readiness.
func (s *Store) Resolve(summaries []accounts.AgentAccountSummary) ResolvedConfig {
	cfg := s.Config()
	return resolveWithConfig(cfg, summaries)
}

func resolveWithConfig(cfg Config, summaries []accounts.AgentAccountSummary) ResolvedConfig {
	byAgent := make(map[string]accounts.AgentAccountSummary, len(summaries))
	var readyAgents []string
	for _, sum := range summaries {
		byAgent[sum.Agent] = sum
		if sum.Ready {
			readyAgents = append(readyAgents, sum.Agent)
		}
	}

	resolved := ResolvedConfig{
		Version:               1,
		Roles:                 make([]ResolvedRole, 0, len(OrderedRoles)),
		WorktreeIsolation:     cfg.WorktreeIsolation,
		RequirePlanApproval:   cfg.RequirePlanApproval,
		RequireDeployApproval: cfg.RequireDeployApproval,
		ReuseRoleThreads:      cfg.ReuseRoleThreads,
		SoftTokenBudget:       sanitizeSoftTokenBudget(cfg.SoftTokenBudget),
	}

	usedDefaults := map[string]bool{}
	for _, role := range OrderedRoles {
		assign, explicit := cfg.Roles[role]
		isDefault := !explicit || assign.Agent == ""
		if !isDefault {
			sum, known := byAgent[assign.Agent]
			accID := normalizeAccountID(assign.AccountID)
			accLabel, accReady, accReason := lookupAccountStatus(sum, known, accID)
			rr := ResolvedRole{
				Role:         role,
				Agent:        assign.Agent,
				AgentLabel:   sum.Label,
				AccountID:    accID,
				AccountLabel: accLabel,
				Model:        assign.Model,
				Effort:       assign.Effort,
				Ready:        known && accReady,
				Reason:       accReason,
				IsDefault:    false,
			}
			if !known {
				rr.AgentLabel = assign.Agent
				rr.Ready = false
				rr.Reason = fmt.Sprintf("Agent %q is not available on this host.", assign.Agent)
			}
			resolved.Roles = append(resolved.Roles, rr)
			continue
		}

		// Compute smart cross-provider default from currently ready runtimes.
		picked := pickDefaultAgent(role, readyAgents, usedDefaults)
		if picked == "" {
			// Fall back to showing first unready agent reason or clear prompt.
			reason := "No authenticated coding agent is currently ready on this host."
			for _, candidate := range defaultRoleAgentOrder[role] {
				if sum, ok := byAgent[candidate]; ok && sum.Reason != "" {
					reason = sum.Reason
					break
				}
			}
			resolved.Roles = append(resolved.Roles, ResolvedRole{
				Role:      role,
				Agent:     "",
				AccountID: accounts.DefaultAccountID,
				Ready:     false,
				Reason:    reason,
				IsDefault: true,
			})
			continue
		}
		usedDefaults[picked] = true
		sum := byAgent[picked]
		accID := sum.ActiveAccountID
		if accID == "" {
			accID = accounts.DefaultAccountID
		}
		accLabel := sum.ActiveAccountLabel
		if accLabel == "" {
			accLabel = "Host default"
		}
		resolved.Roles = append(resolved.Roles, ResolvedRole{
			Role:         role,
			Agent:        picked,
			AgentLabel:   sum.Label,
			AccountID:    accID,
			AccountLabel: accLabel,
			Ready:        true,
			IsDefault:    true,
		})
	}
	return resolved
}

// ValidateAndSave validates role assignments against live readiness and persists atomically.
func (s *Store) ValidateAndSave(next Config, summaries []accounts.AgentAccountSummary) (ResolvedConfig, error) {
	byAgent := make(map[string]accounts.AgentAccountSummary, len(summaries))
	for _, sum := range summaries {
		byAgent[sum.Agent] = sum
	}
	cleaned := Config{
		Version:               1,
		Roles:                 make(map[string]RoleAssignment, len(next.Roles)),
		WorktreeIsolation:     next.WorktreeIsolation,
		RequirePlanApproval:   next.RequirePlanApproval,
		RequireDeployApproval: next.RequireDeployApproval,
		ReuseRoleThreads:      next.ReuseRoleThreads,
		SoftTokenBudget:       sanitizeSoftTokenBudget(next.SoftTokenBudget),
	}
	for role, assign := range next.Roles {
		if !ValidRole(role) {
			return ResolvedConfig{}, fmt.Errorf("unknown orchestrator role %q", role)
		}
		agent := strings.TrimSpace(assign.Agent)
		if agent == "" {
			continue
		}
		if !validAgentID(agent) {
			return ResolvedConfig{}, fmt.Errorf("unknown agent %q for %s", agent, role)
		}
		sum, ok := byAgent[agent]
		if !ok {
			return ResolvedConfig{}, fmt.Errorf("agent %q is unavailable for %s", agent, role)
		}
		accID := normalizeAccountID(assign.AccountID)
		_, accReady, accReason := lookupAccountStatus(sum, true, accID)
		if !accReady {
			if accReason != "" {
				return ResolvedConfig{}, errors.New(accReason)
			}
			return ResolvedConfig{}, fmt.Errorf("%s is not ready for %s", sum.Label, role)
		}
		cleaned.Roles[role] = RoleAssignment{
			Agent:     agent,
			AccountID: accID,
			Model:     sanitizeShort(assign.Model, 96),
			Effort:    sanitizeShort(assign.Effort, 24),
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := hoststate.ValidatePrivateDir(s.stateDir, "orchestrator directory"); err != nil {
		return ResolvedConfig{}, err
	}
	prev := s.cfg
	s.cfg = cleaned
	if err := s.saveLocked(); err != nil {
		s.cfg = prev
		return ResolvedConfig{}, err
	}
	return resolveWithConfig(cleaned, summaries), nil
}

func pickDefaultAgent(role string, ready []string, used map[string]bool) string {
	readySet := make(map[string]bool, len(ready))
	for _, id := range ready {
		readySet[id] = true
	}
	prefs := defaultRoleAgentOrder[role]
	for _, cand := range prefs {
		if readySet[cand] && !used[cand] {
			return cand
		}
	}
	for _, cand := range prefs {
		if readySet[cand] {
			return cand
		}
	}
	return ""
}

func lookupAccountStatus(sum accounts.AgentAccountSummary, known bool, accID string) (label string, ready bool, reason string) {
	if !known {
		return accID, false, "Agent unavailable"
	}
	if len(sum.Accounts) == 0 {
		if !sum.Ready {
			return "Host default", false, nonEmptyReason(sum.Reason, sum.Label+" is not signed in or installed.")
		}
		return "Host default", true, ""
	}
	for _, opt := range sum.Accounts {
		if opt.ID == accID {
			if !opt.Ready {
				r := sum.Reason
				if r == "" {
					r = fmt.Sprintf("%s account %q is not signed in.", sum.Label, opt.Label)
				}
				return opt.Label, false, r
			}
			if !sum.Ready && opt.Active {
				return opt.Label, false, nonEmptyReason(sum.Reason, sum.Label+" is not ready.")
			}
			return opt.Label, true, ""
		}
	}
	return accID, false, fmt.Sprintf("Account %q not found for %s.", accID, sum.Label)
}

func nonEmptyReason(r, fallback string) string {
	if strings.TrimSpace(r) != "" {
		return r
	}
	return fallback
}

func normalizeAccountID(id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return accounts.DefaultAccountID
	}
	return trimmed
}

func sanitizeSoftTokenBudget(v int64) int64 {
	if v <= 0 {
		return 0
	}
	if v > maxSoftTokenBudget {
		return maxSoftTokenBudget
	}
	return v
}

func validAgentID(id string) bool {
	return id == "codex" || id == "antigravity" || id == "opencode" || id == "claude"
}

func sanitizeShort(s string, maxLen int) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= maxLen {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
