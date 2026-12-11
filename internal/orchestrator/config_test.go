package orchestrator

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/accounts"
)

func sampleSummaries(readyMap map[string]bool) []accounts.AgentAccountSummary {
	makeOne := func(id, lbl string) accounts.AgentAccountSummary {
		r := readyMap[id]
		reason := ""
		if !r {
			reason = "Sign in to " + lbl + " on the host."
		}
		return accounts.AgentAccountSummary{
			Agent:              id,
			Label:              lbl,
			Installed:          true,
			Ready:              r,
			Reason:             reason,
			ActiveAccountID:    accounts.DefaultAccountID,
			ActiveAccountLabel: "Host default",
			Accounts: []accounts.AccountOption{
				{ID: accounts.DefaultAccountID, Label: "Host default", Active: true, Ready: r},
				{ID: "alt-profile", Label: "Alt", Active: false, Ready: r},
			},
		}
	}
	return []accounts.AgentAccountSummary{
		makeOne("codex", "Codex"),
		makeOne("antigravity", "Antigravity"),
		makeOne("claude", "Claude Code"),
		makeOne("opencode", "OpenCode"),
	}
}

func TestOrchestratorDefaultsValidationAndReload(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := Open(stateDir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	// 1. Cross-provider defaults spread across distinct ready agents.
	summaries := sampleSummaries(map[string]bool{"codex": true, "claude": true, "antigravity": true, "opencode": false})
	resolved := store.Resolve(summaries)
	if !resolved.ReuseRoleThreads || resolved.SoftTokenBudget != 0 {
		t.Fatalf("expected default ReuseRoleThreads=true SoftTokenBudget=0, got reuse=%v budget=%d", resolved.ReuseRoleThreads, resolved.SoftTokenBudget)
	}
	if len(resolved.Roles) != 4 {
		t.Fatalf("expected 4 roles, got %d", len(resolved.Roles))
	}
	if resolved.Roles[0].Agent != "antigravity" || resolved.Roles[1].Agent != "codex" || resolved.Roles[2].Agent != "claude" {
		t.Fatalf("expected cross-provider defaults (antigravity/codex/claude), got %+v", resolved.Roles)
	}
	for _, role := range resolved.Roles {
		if !role.Ready || !role.IsDefault {
			t.Fatalf("expected ready default role, got %+v", role)
		}
	}

	// 2. Reject unavailable agent or unknown role with concrete reason.
	if _, err := store.ValidateAndSave(Config{
		Roles: map[string]RoleAssignment{RoleReviewer: {Agent: "opencode"}},
	}, summaries); err == nil || !strings.Contains(err.Error(), "Sign in to OpenCode") {
		t.Fatalf("expected unready reason error, got %v", err)
	}
	if _, err := store.ValidateAndSave(Config{
		Roles: map[string]RoleAssignment{"bogus": {Agent: "codex"}},
	}, summaries); err == nil {
		t.Fatal("accepted unknown role")
	}

	// 3. Reject nonexistent account_id.
	if _, err := store.ValidateAndSave(Config{
		Roles: map[string]RoleAssignment{RolePlanner: {Agent: "codex", AccountID: "missing"}},
	}, summaries); err == nil {
		t.Fatal("accepted unknown account ID")
	}

	// 4. Valid save persists (0600) and survives reload; stale readiness is flagged without wiping saved config.
	saved, err := store.ValidateAndSave(Config{
		Roles: map[string]RoleAssignment{
			RolePlanner:     {Agent: "claude", AccountID: "alt-profile"},
			RoleImplementer: {Agent: "codex", AccountID: "default"},
			RoleReviewer:    {Agent: "antigravity", AccountID: "default"},
			RoleDeployer:    {Agent: "codex", AccountID: "alt-profile"},
		},
		WorktreeIsolation:     false,
		RequirePlanApproval:   true,
		RequireDeployApproval: false,
		ReuseRoleThreads:      true,
	}, summaries)
	if err != nil {
		t.Fatalf("ValidateAndSave failed: %v", err)
	}
	if saved.Roles[0].Agent != "claude" || saved.Roles[0].AccountID != "alt-profile" || saved.WorktreeIsolation {
		t.Fatalf("unexpected saved resolved config: %+v", saved)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(stateDir, configFileName))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("orchestrator.json mode=%v err=%v, want 0600", info.Mode().Perm(), err)
		}
	}

	reloaded, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	// If claude later logs out, resolved flags planner Ready=false cleanly while keeping saved choice!
	degraded := reloaded.Resolve(sampleSummaries(map[string]bool{"codex": true, "claude": false, "antigravity": true, "opencode": false}))
	if degraded.Roles[0].Agent != "claude" || degraded.Roles[0].Ready || !strings.Contains(degraded.Roles[0].Reason, "Sign in to Claude Code") {
		t.Fatalf("expected degraded planner status preserving choice, got %+v", degraded.Roles[0])
	}
	if !degraded.ReuseRoleThreads || degraded.SoftTokenBudget != 0 {
		t.Fatalf("expected default ReuseRoleThreads=true SoftTokenBudget=0, got reuse=%v budget=%d", degraded.ReuseRoleThreads, degraded.SoftTokenBudget)
	}
}

func TestConfigUpgradeDefaultReuseAndBudgetSanitization(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	// Legacy v0.1.0-dev.83 config missing reuse_role_threads must default ReuseRoleThreads=true.
	legacyJSON := `{
  "version": 1,
  "roles": {"implementer": {"agent": "codex", "account_id": "default"}},
  "worktree_isolation": true,
  "require_plan_approval": true,
  "require_deploy_approval": true
}`
	if err := os.WriteFile(filepath.Join(stateDir, configFileName), []byte(legacyJSON), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(stateDir)
	if err != nil {
		t.Fatalf("Open legacy config: %v", err)
	}
	cfg := store.Config()
	if !cfg.ReuseRoleThreads || cfg.SoftTokenBudget != 0 {
		t.Fatalf("expected legacy config upgrade to enable ReuseRoleThreads=true and SoftTokenBudget=0, got %+v", cfg)
	}

	summaries := sampleSummaries(map[string]bool{"codex": true})
	// Save explicit false and out-of-range budgets -> clamped safely.
	saved, err := store.ValidateAndSave(Config{
		Roles:            map[string]RoleAssignment{RoleImplementer: {Agent: "codex"}},
		ReuseRoleThreads: false,
		SoftTokenBudget:  -500,
	}, summaries)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ReuseRoleThreads || saved.SoftTokenBudget != 0 {
		t.Fatalf("expected ReuseRoleThreads=false and negative budget clamped to 0, got %+v", saved)
	}

	savedHigh, err := store.ValidateAndSave(Config{
		Roles:            map[string]RoleAssignment{RoleImplementer: {Agent: "codex"}},
		ReuseRoleThreads: true,
		SoftTokenBudget:  999_999_999,
	}, summaries)
	if err != nil {
		t.Fatal(err)
	}
	if !savedHigh.ReuseRoleThreads || savedHigh.SoftTokenBudget != maxSoftTokenBudget {
		t.Fatalf("expected upper budget clamp %d, got %+v", maxSoftTokenBudget, savedHigh)
	}

	reopened, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reopened.Config().ReuseRoleThreads || reopened.Config().SoftTokenBudget != maxSoftTokenBudget {
		t.Fatalf("reloaded config mismatch: %+v", reopened.Config())
	}
}
