package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/worktree"
)

func initHostTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != "" {
		dir = resolved
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Modex",
			"GIT_AUTHOR_EMAIL=test@modex.local",
			"GIT_COMMITTER_NAME=Modex",
			"GIT_COMMITTER_EMAIL=test@modex.local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.name", "Modex")
	runGit("config", "user.email", "test@modex.local")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")
	return dir
}

func TestHandleWorktreeCommandBusyPTYAndEvents(t *testing.T) {
	ctx := context.Background()
	repo := initHostTestRepo(t)
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	mgr, err := worktree.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	ptyB := ptybroker.New(nil)
	defer ptyB.CloseAll()

	var events []string
	emit := func(method string, _ json.RawMessage) {
		events = append(events, method)
	}
	deps := worktreeHandlerDeps{
		mgr:              mgr,
		defaultWorkspace: repo,
		coord:            coord,
		ptyBroker:        ptyB,
	}

	createdRaw, err := handleWorktreeCommand(ctx, deps, bridge.Command{
		ID:     1,
		Method: "worktrees/create",
		Params: json.RawMessage(`{"label":"Worker One"}`),
	}, emit)
	if err != nil {
		t.Fatalf("worktrees/create: %v", err)
	}
	wt := createdRaw.(map[string]any)["worktree"].(worktree.WorktreeInfo)

	// Open a PTY inside the worktree: normal remove refuses; force=true closes PTY and removes cleanly.
	termCmd := []string{"sh", "-c", "sleep 20"}
	if runtime.GOOS == "windows" {
		termCmd = []string{"cmd.exe"}
	}
	if _, err := ptyB.Create(ptybroker.CreateRequest{Cwd: wt.Path, Command: termCmd}); err != nil {
		t.Fatalf("pty Create inside worktree: %v", err)
	}
	if _, err := handleWorktreeCommand(ctx, deps, bridge.Command{
		ID:     2,
		Method: "worktrees/remove",
		Params: json.RawMessage(`{"worktree_id":"` + wt.WorktreeID + `"}`),
	}, emit); err == nil || !strings.Contains(err.Error(), "worktree_has_terminal") {
		t.Fatalf("expected worktree_has_terminal error, got %v", err)
	}

	// Simulate an active turn in the worktree -> even force=true refuses!
	coord.StartInWorkspace("th-1", "codex", "turn-1", wt.Path, time.Now())
	if _, err := handleWorktreeCommand(ctx, deps, bridge.Command{
		ID:     3,
		Method: "worktrees/remove",
		Params: json.RawMessage(`{"worktree_id":"` + wt.WorktreeID + `","force":true}`),
	}, emit); err == nil || !strings.Contains(err.Error(), "worktree_busy") {
		t.Fatalf("expected worktree_busy error while turn active, got %v", err)
	}
	coord.Complete("th-1", "turn-1", "completed")

	// Now force=true succeeds, closes the open PTY, removes worktree & deletes branch.
	remRaw, err := handleWorktreeCommand(ctx, deps, bridge.Command{
		ID:     4,
		Method: "worktrees/remove",
		Params: json.RawMessage(`{"worktree_id":"` + wt.WorktreeID + `","force":true,"delete_branch":true}`),
	}, emit)
	if err != nil {
		t.Fatalf("force worktrees/remove: %v", err)
	}
	if !remRaw.(worktree.RemoveResult).Removed {
		t.Fatalf("expected Removed=true, got %+v", remRaw)
	}
	if ptyB.ActiveInWorkspace(wt.Path) {
		t.Fatal("expected PTY in removed worktree to be closed")
	}
	if len(events) != 2 || events[0] != "worktrees/updated" || events[1] != "worktrees/updated" {
		t.Fatalf("expected two worktrees/updated events, got %v", events)
	}
}
