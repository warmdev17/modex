package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/gitpanel"
	"github.com/warmdev/modex/internal/orchestrator"
)

func initHostTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Modex Test"},
		{"config", "user.email", "test@modex.local"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "main.go"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestGitRPCValidationBusyFenceAndOrchestratorWorktree(t *testing.T) {
	ws := initHostTestGitRepo(t)
	otherWS := t.TempDir()
	gitSvc, err := gitpanel.NewService()
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	conv, err := convs.EnsureForThread("th-git-1", "codex", ws, "Git chat")
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	pendingFlag := false

	deps := gitHandlerDeps{
		gitSvc: gitSvc,
		convs:  convs,
		coord:  coord,
		hasPending: func(tid string) bool {
			return pendingFlag && tid == "th-git-1"
		},
	}
	ctx := context.Background()

	// 1. Unknown params and workspace mismatch rejected
	if _, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/status",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "bogus": true}),
	}); err == nil {
		t.Fatal("expected unknown parameter error")
	}
	if _, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/status",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "workspace": otherWS}),
	}); err == nil {
		t.Fatal("expected thread outside workspace error")
	}
	if _, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/stage",
		Params: mustJSON(map[string]any{"thread_id": "cc-sub:1", "all": true}),
	}); err == nil {
		t.Fatal("expected read-only subagent rejection")
	}

	// 2. Active turn fences mutations while allowing OOB git/status with busy_reason
	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\nfunc main() { println(1) }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	coord.StartInWorkspace("th-git-1", "codex", "turn-1", ws, time.Now())
	res, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/status",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "workspace": ws}),
	})
	if err != nil {
		t.Fatalf("git/status during busy turn failed: %v", err)
	}
	st := res.(gitpanel.StatusResult)
	if !st.IsRepo || st.BusyReason == "" || len(st.UnstagedFiles) != 1 {
		t.Fatalf("expected busy status with 1 unstaged file, got %+v", st)
	}
	if _, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/stage",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "all": true}),
	}); err == nil || !strings.Contains(err.Error(), "workspace_busy:") {
		t.Fatalf("expected workspace_busy on stage during turn, got %v", err)
	}
	coord.Complete("th-git-1", "turn-1", "completed")

	// 3. Pending decision also fences mutations
	pendingFlag = true
	if _, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/commit",
		Params: mustJSON(map[string]any{"thread_id": "th-git-1", "message": "x"}),
	}); err == nil || !strings.Contains(err.Error(), "workspace_busy:") {
		t.Fatalf("expected workspace_busy on pending decision, got %v", err)
	}
	pendingFlag = false

	// 4. Read diff, stage, and commit succeed once idle
	diffAny, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/diff",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "path": "main.go", "staged": false}),
	})
	if err != nil || diffAny.(gitpanel.DiffResult).Added != 1 {
		t.Fatalf("unexpected diff result: %+v err=%v", diffAny, err)
	}
	if _, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/stage",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "paths": []string{"main.go"}}),
	}); err != nil {
		t.Fatalf("git/stage failed: %v", err)
	}
	commitAny, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/commit",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "message": "update main"}),
	})
	if err != nil || commitAny.(gitpanel.CommitResult).CommitSHA == "" {
		t.Fatalf("git/commit failed: %+v err=%v", commitAny, err)
	}

	// 5. Orchestrator run worktree targeting + worktree_cleaned state
	wt := initHostTestGitRepo(t)
	runDir := filepath.Join(stateDir, "runs")
	if err := os.MkdirAll(runDir, 0700); err != nil {
		t.Fatal(err)
	}
	runStore, err := orchestrator.OpenRunStore(runDir)
	if err != nil {
		t.Fatal(err)
	}
	run := orchestrator.Run{
		ID:           "orch_0123456789abcdef",
		Status:       orchestrator.RunCompleted,
		Workspace:    ws,
		WorktreePath: wt,
	}
	if err := runStore.Save(run); err != nil {
		t.Fatal(err)
	}
	ao := &accountsOrchestratorHost{
		runStore: runStore,
	}
	orchDeps := gitHandlerDeps{gitSvc: gitSvc, ao: ao}
	if err := os.WriteFile(filepath.Join(wt, "orch.txt"), []byte("worktree change\n"), 0644); err != nil {
		t.Fatal(err)
	}
	orchRes, err := handleGitCommandWithDeps(ctx, orchDeps, bridge.Command{
		Method: "git/status",
		Params: mustJSON(map[string]any{"thread_id": "orch:orch_0123456789abcdef", "workspace": ws}),
	})
	if err != nil {
		t.Fatalf("orchestrator git/status failed: %v", err)
	}
	orchSt := orchRes.(gitpanel.StatusResult)
	if len(orchSt.UnstagedFiles) != 1 || orchSt.UnstagedFiles[0].Path != "orch.txt" {
		t.Fatalf("expected orchestrator status from worktree %s, got %+v", wt, orchSt)
	}
}

func TestHandleGitCommandMutatingFencesParentRepoRootBusy(t *testing.T) {
	gitSvc, err := gitpanel.NewService()
	if err != nil {
		t.Fatal(err)
	}
	repoDir := initHostTestGitRepo(t)
	subDir := filepath.Join(repoDir, "apps", "mobile")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "feature.kt"), []byte("package demo\n"), 0644); err != nil {
		t.Fatal(err)
	}

	subStateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(subStateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(subStateDir)
	if err != nil {
		t.Fatal(err)
	}
	conv, err := convs.EnsureForThread("th-sub-1", "codex", subDir, "Mobile subproject")
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	deps := gitHandlerDeps{
		gitSvc: gitSvc,
		convs:  convs,
		coord:  coord,
	}

	ctx := context.Background()
	coord.StartInWorkspace("th-parent-1", "codex", "turn-parent", repoDir, time.Now())
	res, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/status",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "workspace": subDir}),
	})
	if err != nil {
		t.Fatalf("git/status on subdir during parent turn failed: %v", err)
	}
	st := res.(gitpanel.StatusResult)
	if st.BusyReason == "" {
		t.Fatalf("expected BusyReason when parent repo has active turn, got %+v", st)
	}
	if _, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/stage",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "workspace": subDir, "all": true}),
	}); err == nil || !strings.Contains(err.Error(), "workspace_busy:") {
		t.Fatalf("expected workspace_busy on git/stage when parent repo has active turn, got %v", err)
	}
	coord.Complete("th-parent-1", "turn-parent", "completed")

	if _, err := handleGitCommandWithDeps(ctx, deps, bridge.Command{
		Method: "git/stage",
		Params: mustJSON(map[string]any{"thread_id": conv.ID, "workspace": subDir, "all": true}),
	}); err != nil {
		t.Fatalf("expected git/stage to succeed after parent turn completed, got %v", err)
	}
}

func TestGitReadsBypassBlockedTurnQueueAndRespectDrain(t *testing.T) {
	ws := initHostTestGitRepo(t)
	if err := os.WriteFile(filepath.Join(ws, "dirty.txt"), []byte("hi\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dc := newDrainController(defaultDrainSettleGrace, func() (int, []string) { return 0, nil }, nil)
	defer dc.Close()
	gitSvc, err := gitpanel.NewService()
	if err != nil {
		t.Fatal(err)
	}

	// Drain controller blocks mutating git/commit while permitting read-only git/status
	if !isBlockedWhileDraining("git/commit", nil) || isBlockedWhileDraining("git/status", nil) {
		t.Fatal("drain predicate mismatch for git methods")
	}
	if !tracksAdmitMethod("git/stage") || tracksAdmitMethod("git/diff") {
		t.Fatal("admit tracking mismatch for git methods")
	}

	inR, inW, _ := os.Pipe()
	outR, outW, _ := os.Pipe()
	defer inW.Close()
	defer outR.Close()

	startedSlow := make(chan struct{})
	releaseSlow := make(chan struct{})
	deps := gitHandlerDeps{gitSvc: gitSvc}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		_ = bridge.ServeCommandsWithBackgroundSlots(ctx, inR, outW, func(ctx context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, error) {
			if cmd.Method == "status" {
				close(startedSlow)
				<-releaseSlow
				return map[string]bool{"ok": true}, nil
			}
			if bridge.IsGitReadMethod(cmd.Method) {
				release, admitErr := dc.Admit(cmd.Method, cmd.Params)
				if admitErr != nil {
					return nil, admitErr
				}
				defer release()
				return handleGitCommandWithDeps(ctx, deps, cmd)
			}
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleGitCommandWithDeps(ctx, deps, cmd)
		}, nil)
		_ = outW.Close()
	}()

	// Queue a blocking command on sequential worker, then verify git/status answers immediately out-of-band.
	_, _ = inW.Write([]byte(`{"id":1,"method":"status","params":{}}` + "\n"))
	<-startedSlow
	gitReq, _ := json.Marshal(map[string]any{"id": 2, "method": "git/status", "params": map[string]any{"thread_id": "t1", "workspace": ws}})
	_, _ = inW.Write(append(gitReq, '\n'))

	sc := bufio.NewScanner(outR)
	if !sc.Scan() {
		t.Fatalf("expected out-of-band git/status frame: %v", sc.Err())
	}
	var frame map[string]any
	if json.Unmarshal(sc.Bytes(), &frame) != nil || frame["id"] != float64(2) {
		t.Fatalf("expected git/status id=2 ahead of blocked command 1, got %s", sc.Text())
	}
	close(releaseSlow)
}
