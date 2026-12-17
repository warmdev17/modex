//go:build !windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/engineipc"
	"github.com/warmdev/modex/internal/hoststate"
)

type wave3Fixture struct {
	liveBin   string
	v1Build   string
	v2Build   string
	workspace string
	stateDir  string
	fakeCodex string
}

type reloadStatusPayload struct {
	Architecture   string `json:"architecture"`
	GatewayPID     int    `json:"gateway_pid"`
	EnginePID      int    `json:"engine_pid"`
	EngineID       string `json:"engine_id"`
	EngineVersion  string `json:"engine_version"`
	RunningVersion string `json:"running_version"`
	Version        string `json:"version"`
	Instance       string `json:"instance"`
	Draining       bool   `json:"draining"`
	Committing     bool   `json:"committing"`
	Active         int    `json:"active"`
}

func setupWave3Fixture(t *testing.T, ctx context.Context) wave3Fixture {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 required")
	}

	buildDir := t.TempDir()
	v1Build := filepath.Join(buildDir, "modex-host-v1")
	v2Build := filepath.Join(buildDir, "modex-host-v2")
	for _, spec := range []struct {
		out string
		ver string
	}{
		{v1Build, "w3-v1"},
		{v2Build, "w3-v2"},
	} {
		if out, err := exec.CommandContext(ctx, "go", "build",
			"-ldflags", "-X github.com/warmdev/modex/internal/version.Version="+spec.ver,
			"-o", spec.out, ".").CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v: %s", spec.ver, err, out)
		}
	}

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	if err := os.Mkdir(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	liveBin := filepath.Join(binDir, "modex-host")
	copyExecutableFile(t, v1Build, liveBin, 0700)

	workspace := filepath.Join(root, "work")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "state")

	fakeCodex := filepath.Join(root, "codex")
	codexScript := `import json, os, sys
work = os.environ["FAKE_WORK"]
for line in sys.stdin:
 r = json.loads(line)
 m = r.get("method")
 if m == "initialized":
  continue
 if "id" in r and m is None:
  if r["id"] == 99:
   print(json.dumps({"method": "item/agentMessage/delta", "params": {"threadId": "thr-1", "turnId": "turn-1", "itemId": "msg-1", "delta": "approved-output"}}), flush=True)
   print(json.dumps({"method": "turn/completed", "params": {"threadId": "thr-1", "turn": {"id": "turn-1", "status": "completed"}}}), flush=True)
  continue
 if m == "config/read":
  res = {"config": {"model": "fixture", "model_provider": "fixture"}}
 elif m == "thread/read":
  res = {"thread": {"id": r["params"]["threadId"], "cwd": work}}
 elif m == "turn/start":
  res = {"turn": {"id": "turn-1"}}
  print(json.dumps({"id": r["id"], "result": res}), flush=True)
  print(json.dumps({"method": "turn/started", "params": {"threadId": "thr-1", "turn": {"id": "turn-1"}}}), flush=True)
  print(json.dumps({"id": 99, "method": "item/commandExecution/requestApproval", "params": {"threadId": "thr-1", "turnId": "turn-1", "itemId": "item-1", "command": "echo ok"}}), flush=True)
  continue
 else:
  res = {}
 print(json.dumps({"id": r["id"], "result": res}), flush=True)
`
	if err := os.WriteFile(fakeCodex, []byte("#!"+python+"\n"+codexScript), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(fakeCodex, 0700); err != nil {
		t.Fatal(err)
	}

	return wave3Fixture{
		liveBin:   liveBin,
		v1Build:   v1Build,
		v2Build:   v2Build,
		workspace: workspace,
		stateDir:  stateDir,
		fakeCodex: fakeCodex,
	}
}

func startWave3Supervisor(t *testing.T, ctx context.Context, bin, workspace, codex, stateDir string) (*exec.Cmd, chan struct{}, *error) {
	t.Helper()
	cmd := exec.CommandContext(ctx, bin, "--supervise", "--workspace", workspace, "--codex", codex, "--state-dir", stateDir)
	cmd.Env = append(os.Environ(), "FAKE_WORK="+workspace)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start supervisor: %v", err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	return cmd, done, &waitErr
}

func waitForEndpoint(t *testing.T, stateDir, prevInstance string) supervisorEndpoint {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		ep, err := readEndpoint(stateDir)
		if err == nil && ep.Instance != "" && ep.Instance != prevInstance {
			return ep
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for endpoint (prev=%q): lastErr=%v", prevInstance, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func queryReloadStatus(t *testing.T, ctx context.Context, bin, stateDir string) reloadStatusPayload {
	t.Helper()
	out, err := exec.CommandContext(ctx, bin, "--reload-status", "--state-dir", stateDir).CombinedOutput()
	if err != nil {
		t.Fatalf("--reload-status failed: %v: %s", err, out)
	}
	var st reloadStatusPayload
	if err := json.Unmarshal(out, &st); err != nil {
		t.Fatalf("decode --reload-status %q: %v", out, err)
	}
	return st
}

type attachHandle struct {
	cmd   *exec.Cmd
	stdin interface{ Write([]byte) (int, error); Close() error }
	lines <-chan string
	close func()
}

func startAttachHandle(t *testing.T, ctx context.Context, bin, stateDir string, cursor uint64, instance string) *attachHandle {
	t.Helper()
	args := []string{"--attach", "--state-dir", stateDir}
	if cursor > 0 {
		args = append(args, "--cursor", strconv.FormatUint(cursor, 10), "--instance", instance)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 128)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 4096), 1024*1024)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			_ = stdin.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
	}
	t.Cleanup(cleanup)
	return &attachHandle{cmd: cmd, stdin: stdin, lines: lines, close: cleanup}
}

func (a *attachHandle) waitLine(t *testing.T, match func(string) bool) string {
	t.Helper()
	timer := time.NewTimer(12 * time.Second)
	defer timer.Stop()
	for {
		select {
		case l, ok := <-a.lines:
			if !ok {
				t.Fatal("attach stream closed unexpectedly")
			}
			if match(l) {
				return l
			}
		case <-timer.C:
			t.Fatal("timed out waiting for matching attach line")
		}
	}
}

func (a *attachHandle) sendJSON(t *testing.T, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.stdin.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
}

func waitProcessDead(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected PID %d to be dead", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func killPIDIfAlive(pid int) {
	if pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func TestWave3GatewayOnlyReloadPreservesEnginePIDAndMidTurnWork(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	fx := setupWave3Fixture(t, ctx)

	supCmd, supDone, supWaitErr := startWave3Supervisor(t, ctx, fx.liveBin, fx.workspace, fx.fakeCodex, fx.stateDir)
	origGatewayPID := supCmd.Process.Pid
	var trackedEnginePID int
	t.Cleanup(func() {
		select {
		case <-supDone:
			killPIDIfAlive(trackedEnginePID)
			return
		default:
		}
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		_ = exec.CommandContext(stopCtx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).Run()
		select {
		case <-supDone:
		case <-time.After(3 * time.Second):
			_ = supCmd.Process.Kill()
			<-supDone
		}
		killPIDIfAlive(trackedEnginePID)
	})

	origEp := waitForEndpoint(t, fx.stateDir, "")
	preSt := queryReloadStatus(t, ctx, fx.liveBin, fx.stateDir)
	trackedEnginePID = preSt.EnginePID
	if preSt.Architecture != "split" || preSt.GatewayPID != origGatewayPID || preSt.EnginePID <= 0 || preSt.EnginePID == origGatewayPID || preSt.EngineID == "" {
		t.Fatalf("unexpected split pre-reload status: %+v", preSt)
	}
	if !strings.Contains(preSt.RunningVersion, "w3-v1") || !strings.Contains(preSt.EngineVersion, "w3-v1") {
		t.Fatalf("expected w3-v1 versions before swap, got %+v", preSt)
	}

	att1 := startAttachHandle(t, ctx, fx.liveBin, fx.stateDir, 0, "")
	ready1 := att1.waitLine(t, func(s string) bool { return strings.Contains(s, `"ready":true`) })
	if !strings.Contains(ready1, origEp.Instance) {
		t.Fatalf("unexpected ready1=%s want instance %s", ready1, origEp.Instance)
	}

	att1.sendJSON(t, map[string]any{
		"id":     2,
		"method": "turn/start",
		"params": map[string]any{"workspace": fx.workspace, "thread_id": "thr-1", "text": "hold across gateway reload"},
	})
	decLine := att1.waitLine(t, func(s string) bool { return strings.Contains(s, `"decision/required"`) })
	var decEv struct {
		Message struct {
			Params struct {
				DecisionID string `json:"decision_id"`
			} `json:"params"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(decLine), &decEv); err != nil || decEv.Message.Params.DecisionID == "" {
		t.Fatalf("parse decision/required %q: %v", decLine, err)
	}

	// Atomically swap binary to v2 while turn + approval are still active!
	stageBin := filepath.Join(filepath.Dir(fx.liveBin), ".modex-host.v2.tmp")
	copyExecutableFile(t, fx.v2Build, stageBin, 0700)
	if err := os.Rename(stageBin, fx.liveBin); err != nil {
		t.Fatal(err)
	}

	swapStart := time.Now()
	reloadOut, err := exec.CommandContext(ctx, fx.liveBin, "--reload", "--gateway-only", "--wait", "--timeout", "20s", "--state-dir", fx.stateDir).CombinedOutput()
	if err != nil {
		t.Fatalf("--reload --gateway-only --wait failed: %v: %s", err, reloadOut)
	}
	if elapsed := time.Since(swapStart); elapsed > 8*time.Second {
		t.Fatalf("gateway-only reload unexpectedly waited %v during active turn", elapsed)
	}
	var swapResp struct {
		Reloaded       bool   `json:"reloaded"`
		Instance       string `json:"instance"`
		Architecture   string `json:"architecture"`
		GatewayPID     int    `json:"gateway_pid"`
		EnginePID      int    `json:"engine_pid"`
		EngineID       string `json:"engine_id"`
		EngineVersion  string `json:"engine_version"`
		RunningVersion string `json:"running_version"`
	}
	if err := json.Unmarshal(reloadOut, &swapResp); err != nil {
		t.Fatalf("decode gateway-only reload reply %q: %v", reloadOut, err)
	}
	if !swapResp.Reloaded || swapResp.Architecture != "split" || swapResp.Instance == "" || swapResp.Instance == origEp.Instance {
		t.Fatalf("unexpected gateway-only reload response: %+v", swapResp)
	}
	if swapResp.GatewayPID != origGatewayPID || swapResp.EnginePID != preSt.EnginePID || swapResp.EngineID != preSt.EngineID {
		t.Fatalf("PIDs/ID changed unexpectedly: pre=%+v post=%+v", preSt, swapResp)
	}
	if !strings.Contains(swapResp.RunningVersion, "w3-v2") || !strings.Contains(swapResp.EngineVersion, "w3-v1") {
		t.Fatalf("expected gateway=w3-v2 engine=w3-v1 after gateway-only reload, got %+v", swapResp)
	}
	if err := syscall.Kill(origGatewayPID, 0); err != nil {
		t.Fatalf("expected gateway PID %d alive: %v", origGatewayPID, err)
	}
	if err := syscall.Kill(preSt.EnginePID, 0); err != nil {
		t.Fatalf("expected engine PID %d alive: %v", preSt.EnginePID, err)
	}

	// Re-attach to swapped v2 Gateway, verify replayed pending approval, accept, and finish turn.
	att1.close()
	att2 := startAttachHandle(t, ctx, fx.liveBin, fx.stateDir, 0, "")
	ready2 := att2.waitLine(t, func(s string) bool { return strings.Contains(s, `"ready":true`) })
	if !strings.Contains(ready2, swapResp.Instance) {
		t.Fatalf("expected ready2 instance %s, got %s", swapResp.Instance, ready2)
	}
	_ = att2.waitLine(t, func(s string) bool {
		return strings.Contains(s, `"decision/required"`) && strings.Contains(s, decEv.Message.Params.DecisionID)
	})
	att2.sendJSON(t, map[string]any{
		"id":     3,
		"method": "decision/respond",
		"params": map[string]any{"decision_id": decEv.Message.Params.DecisionID, "result": map[string]any{"decision": "accept"}},
	})
	_ = att2.waitLine(t, func(s string) bool { return strings.Contains(s, "approved-output") })
	_ = att2.waitLine(t, func(s string) bool { return strings.Contains(s, `"turn/completed"`) })
	att2.close()

	// Stopping Gateway must cleanly stop both Gateway and Engine and remove endpoints.
	if out, err := exec.CommandContext(ctx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).CombinedOutput(); err != nil {
		t.Fatalf("--stop failed: %v: %s", err, out)
	}
	select {
	case <-supDone:
		var exitErr *exec.ExitError
		if *supWaitErr != nil && errors.As(*supWaitErr, &exitErr) {
			t.Fatalf("gateway exited non-zero on stop: %v", *supWaitErr)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("gateway did not exit on --stop")
	}
	waitProcessDead(t, preSt.EnginePID, 5*time.Second)
	if _, err := os.Lstat(filepath.Join(fx.stateDir, "endpoint.json")); !os.IsNotExist(err) {
		t.Fatalf("endpoint.json still exists after stop: %v", err)
	}
	if _, err := os.Lstat(engineEndpointPath(fx.stateDir)); !os.IsNotExist(err) {
		t.Fatalf("engine.json still exists after stop: %v", err)
	}
}

func TestWave3GatewayCrashRecoveryAdoptsRunningEngine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	fx := setupWave3Fixture(t, ctx)

	sup1, sup1Done, _ := startWave3Supervisor(t, ctx, fx.liveBin, fx.workspace, fx.fakeCodex, fx.stateDir)
	var trackedEnginePID int
	t.Cleanup(func() { killPIDIfAlive(trackedEnginePID) })

	ep1 := waitForEndpoint(t, fx.stateDir, "")
	st1 := queryReloadStatus(t, ctx, fx.liveBin, fx.stateDir)
	trackedEnginePID = st1.EnginePID

	att1 := startAttachHandle(t, ctx, fx.liveBin, fx.stateDir, 0, "")
	_ = att1.waitLine(t, func(s string) bool { return strings.Contains(s, `"ready":true`) })
	att1.sendJSON(t, map[string]any{
		"id":     2,
		"method": "turn/start",
		"params": map[string]any{"workspace": fx.workspace, "thread_id": "thr-1", "text": "survive gateway crash"},
	})
	decLine := att1.waitLine(t, func(s string) bool { return strings.Contains(s, `"decision/required"`) })
	var decEv struct {
		Message struct {
			Params struct {
				DecisionID string `json:"decision_id"`
			} `json:"params"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(decLine), &decEv); err != nil || decEv.Message.Params.DecisionID == "" {
		t.Fatalf("parse decision/required %q: %v", decLine, err)
	}
	att1.close()

	// SIGKILL ONLY the Gateway; Engine must keep running untouched!
	if err := sup1.Process.Kill(); err != nil {
		t.Fatalf("kill gateway: %v", err)
	}
	<-sup1Done
	if err := syscall.Kill(st1.EnginePID, 0); err != nil {
		t.Fatalf("expected Engine PID %d alive after Gateway SIGKILL: %v", st1.EnginePID, err)
	}

	// Start a replacement Gateway; it must adopt the exact same Engine PID & Engine ID.
	sup2, sup2Done, sup2WaitErr := startWave3Supervisor(t, ctx, fx.liveBin, fx.workspace, fx.fakeCodex, fx.stateDir)
	t.Cleanup(func() {
		select {
		case <-sup2Done:
			return
		default:
		}
		_ = exec.CommandContext(ctx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).Run()
		select {
		case <-sup2Done:
		case <-time.After(3 * time.Second):
			_ = sup2.Process.Kill()
			<-sup2Done
		}
	})

	ep2 := waitForEndpoint(t, fx.stateDir, ep1.Instance)
	st2 := queryReloadStatus(t, ctx, fx.liveBin, fx.stateDir)
	if st2.EnginePID != st1.EnginePID || st2.EngineID != st1.EngineID || ep2.Instance == ep1.Instance {
		t.Fatalf("recovery did not adopt original engine: st1=%+v st2=%+v ep1=%s ep2=%s", st1, st2, ep1.Instance, ep2.Instance)
	}

	att2 := startAttachHandle(t, ctx, fx.liveBin, fx.stateDir, 0, "")
	_ = att2.waitLine(t, func(s string) bool { return strings.Contains(s, `"ready":true`) })
	_ = att2.waitLine(t, func(s string) bool {
		return strings.Contains(s, `"decision/required"`) && strings.Contains(s, decEv.Message.Params.DecisionID)
	})
	att2.sendJSON(t, map[string]any{
		"id":     3,
		"method": "decision/respond",
		"params": map[string]any{"decision_id": decEv.Message.Params.DecisionID, "result": map[string]any{"decision": "accept"}},
	})
	_ = att2.waitLine(t, func(s string) bool { return strings.Contains(s, `"turn/completed"`) })
	att2.close()

	if out, err := exec.CommandContext(ctx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).CombinedOutput(); err != nil {
		t.Fatalf("--stop after recovery failed: %v: %s", err, out)
	}
	select {
	case <-sup2Done:
		var exitErr *exec.ExitError
		if *sup2WaitErr != nil && errors.As(*sup2WaitErr, &exitErr) {
			t.Fatalf("recovered gateway exited non-zero on stop: %v", *sup2WaitErr)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("recovered gateway did not exit on --stop")
	}
	waitProcessDead(t, st1.EnginePID, 5*time.Second)
}

func TestWave3FullReloadUpgradesEngineAndStopLeavesNoOrphan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	fx := setupWave3Fixture(t, ctx)

	supCmd, supDone, supWaitErr := startWave3Supervisor(t, ctx, fx.liveBin, fx.workspace, fx.fakeCodex, fx.stateDir)
	origGatewayPID := supCmd.Process.Pid
	var eng1PID, eng2PID int
	t.Cleanup(func() {
		select {
		case <-supDone:
			killPIDIfAlive(eng1PID)
			killPIDIfAlive(eng2PID)
			return
		default:
		}
		_ = exec.CommandContext(ctx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).Run()
		select {
		case <-supDone:
		case <-time.After(3 * time.Second):
			_ = supCmd.Process.Kill()
			<-supDone
		}
		killPIDIfAlive(eng1PID)
		killPIDIfAlive(eng2PID)
	})

	_ = waitForEndpoint(t, fx.stateDir, "")
	preSt := queryReloadStatus(t, ctx, fx.liveBin, fx.stateDir)
	eng1PID = preSt.EnginePID
	if !strings.Contains(preSt.EngineVersion, "w3-v1") {
		t.Fatalf("expected w3-v1 engine before full reload, got %+v", preSt)
	}

	stageBin := filepath.Join(filepath.Dir(fx.liveBin), ".modex-host.v2.tmp")
	copyExecutableFile(t, fx.v2Build, stageBin, 0700)
	if err := os.Rename(stageBin, fx.liveBin); err != nil {
		t.Fatal(err)
	}

	out, err := exec.CommandContext(ctx, fx.liveBin, "--reload", "--wait", "--timeout", "25s", "--state-dir", fx.stateDir).CombinedOutput()
	if err != nil {
		t.Fatalf("full --reload --wait failed: %v: %s", err, out)
	}
	var resp struct {
		Reloaded       bool   `json:"reloaded"`
		GatewayPID     int    `json:"gateway_pid"`
		EnginePID      int    `json:"engine_pid"`
		EngineID       string `json:"engine_id"`
		EngineVersion  string `json:"engine_version"`
		RunningVersion string `json:"running_version"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("decode full reload reply %q: %v", out, err)
	}
	eng2PID = resp.EnginePID
	if !resp.Reloaded || resp.GatewayPID != origGatewayPID || resp.EnginePID == preSt.EnginePID || resp.EngineID == preSt.EngineID {
		t.Fatalf("unexpected full reload response (want new engine PID/ID, same gateway PID): pre=%+v post=%+v", preSt, resp)
	}
	if !strings.Contains(resp.RunningVersion, "w3-v2") || !strings.Contains(resp.EngineVersion, "w3-v2") {
		t.Fatalf("expected both gateway and engine upgraded to w3-v2: %+v", resp)
	}
	waitProcessDead(t, preSt.EnginePID, 5*time.Second)

	if stopOut, err := exec.CommandContext(ctx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).CombinedOutput(); err != nil {
		t.Fatalf("--stop failed: %v: %s", err, stopOut)
	}
	select {
	case <-supDone:
		var exitErr *exec.ExitError
		if *supWaitErr != nil && errors.As(*supWaitErr, &exitErr) {
			t.Fatalf("gateway exited non-zero on stop: %v", *supWaitErr)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("gateway did not exit on --stop")
	}
	waitProcessDead(t, resp.EnginePID, 5*time.Second)
	if _, err := os.Lstat(filepath.Join(fx.stateDir, "endpoint.json")); !os.IsNotExist(err) {
		t.Fatalf("endpoint.json left behind: %v", err)
	}
	if _, err := os.Lstat(engineEndpointPath(fx.stateDir)); !os.IsNotExist(err) {
		t.Fatalf("engine.json left behind: %v", err)
	}
}

func TestWave3RejectsMismatchedEngineWorkspaceOrBackend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	fx := setupWave3Fixture(t, ctx)

	sup1, sup1Done, _ := startWave3Supervisor(t, ctx, fx.liveBin, fx.workspace, fx.fakeCodex, fx.stateDir)
	var trackedEnginePID int
	t.Cleanup(func() { killPIDIfAlive(trackedEnginePID) })

	ep1 := waitForEndpoint(t, fx.stateDir, "")
	st1 := queryReloadStatus(t, ctx, fx.liveBin, fx.stateDir)
	trackedEnginePID = st1.EnginePID

	if err := sup1.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-sup1Done
	if err := syscall.Kill(st1.EnginePID, 0); err != nil {
		t.Fatalf("expected Engine PID %d alive: %v", st1.EnginePID, err)
	}

	otherWorkspace := filepath.Join(filepath.Dir(fx.workspace), "work-b")
	if err := os.Mkdir(otherWorkspace, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(otherWorkspace, 0700); err != nil {
		t.Fatal(err)
	}
	mismatchCmd := exec.CommandContext(ctx, fx.liveBin, "--supervise", "--workspace", otherWorkspace, "--codex", fx.fakeCodex, "--state-dir", fx.stateDir)
	mismatchCmd.Env = append(os.Environ(), "FAKE_WORK="+otherWorkspace)
	mismatchOut, mismatchErr := mismatchCmd.CombinedOutput()
	if mismatchErr == nil || !strings.Contains(string(mismatchOut), "different workspace or backend") {
		t.Fatalf("expected workspace mismatch rejection without killing engine, err=%v out=%s", mismatchErr, mismatchOut)
	}
	if err := syscall.Kill(st1.EnginePID, 0); err != nil {
		t.Fatalf("mismatched Gateway killed or damaged original Engine PID %d: %v", st1.EnginePID, err)
	}

	// Cleanly adopt with the original workspace and tear down via --stop.
	epAfter, err := readEngineEndpoint(fx.stateDir)
	if err != nil || epAfter.EngineID != st1.EngineID {
		t.Fatalf("expected engine endpoint preserved untouched: ep=%+v err=%v", epAfter, err)
	}
	sup2, sup2Done, _ := startWave3Supervisor(t, ctx, fx.liveBin, fx.workspace, fx.fakeCodex, fx.stateDir)
	_ = waitForEndpoint(t, fx.stateDir, ep1.Instance)
	if out, err := exec.CommandContext(ctx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).CombinedOutput(); err != nil {
		_ = sup2.Process.Kill()
		t.Fatalf("stop original workspace failed: %v: %s", err, out)
	}
	<-sup2Done
	waitProcessDead(t, st1.EnginePID, 5*time.Second)
}

func TestWave3GatewayOnlyThenFullReloadUpgradesAdoptedEngine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	fx := setupWave3Fixture(t, ctx)

	supCmd, supDone, _ := startWave3Supervisor(t, ctx, fx.liveBin, fx.workspace, fx.fakeCodex, fx.stateDir)
	var eng1PID, eng2PID int
	t.Cleanup(func() {
		select {
		case <-supDone:
			killPIDIfAlive(eng1PID)
			killPIDIfAlive(eng2PID)
			return
		default:
		}
		_ = exec.CommandContext(ctx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).Run()
		select {
		case <-supDone:
		case <-time.After(3 * time.Second):
			_ = supCmd.Process.Kill()
			<-supDone
		}
		killPIDIfAlive(eng1PID)
		killPIDIfAlive(eng2PID)
	})

	_ = waitForEndpoint(t, fx.stateDir, "")
	st0 := queryReloadStatus(t, ctx, fx.liveBin, fx.stateDir)
	eng1PID = st0.EnginePID

	stageBin := filepath.Join(filepath.Dir(fx.liveBin), ".modex-host.v2.tmp")
	copyExecutableFile(t, fx.v2Build, stageBin, 0700)
	if err := os.Rename(stageBin, fx.liveBin); err != nil {
		t.Fatal(err)
	}

	// Step 1: Gateway-only reload leaves Gateway v2 running with adopted Engine v1 (childDone == nil).
	if out, err := exec.CommandContext(ctx, fx.liveBin, "--reload", "--gateway-only", "--wait", "--timeout", "20s", "--state-dir", fx.stateDir).CombinedOutput(); err != nil {
		t.Fatalf("gateway-only reload failed: %v: %s", err, out)
	}
	stMid := queryReloadStatus(t, ctx, fx.liveBin, fx.stateDir)
	if stMid.EnginePID != eng1PID || !strings.Contains(stMid.EngineVersion, "w3-v1") {
		t.Fatalf("expected adopted Engine v1 untouched after gateway-only swap: %+v", stMid)
	}

	// Step 2: Full reload from Gateway v2 shuts down adopted Engine v1 cleanly and spawns Engine v2.
	fullOut, err := exec.CommandContext(ctx, fx.liveBin, "--reload", "--wait", "--timeout", "25s", "--state-dir", fx.stateDir).CombinedOutput()
	if err != nil {
		t.Fatalf("full reload from adopted gateway failed: %v: %s", err, fullOut)
	}
	var resp reloadStatusPayload
	if err := json.Unmarshal(fullOut, &resp); err != nil {
		t.Fatalf("decode full reload response %q: %v", fullOut, err)
	}
	eng2PID = resp.EnginePID
	if resp.EnginePID == eng1PID || !strings.Contains(resp.EngineVersion, "w3-v2") {
		t.Fatalf("expected adopted engine upgraded to v2 with new PID: pre=%+v post=%+v", stMid, resp)
	}
	waitProcessDead(t, eng1PID, 5*time.Second)

	if out, err := exec.CommandContext(ctx, fx.liveBin, "--stop", "--state-dir", fx.stateDir).CombinedOutput(); err != nil {
		t.Fatalf("--stop failed: %v: %s", err, out)
	}
	<-supDone
	waitProcessDead(t, eng2PID, 5*time.Second)
}

func TestWave3WaitEngineShutdownKillsStuckAdoptedEngine(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 required")
	}
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	engDir := engineDir(stateDir)
	if err := hoststate.EnsurePrivateDir(engDir); err != nil {
		t.Fatal(err)
	}

	helper := filepath.Join(root, "stuck_engine.py")
	script := `import fcntl, json, os, signal, socket, sys, time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
signal.signal(signal.SIGINT, signal.SIG_IGN)
eng_dir = sys.argv[1]
ep_path = os.path.join(eng_dir, "engine.json")
lock_path = os.path.join(eng_dir, "owner.lock")
fd = os.open(lock_path, os.O_RDWR | os.O_CREAT, 0o600)
os.write(fd, b"modex-flock-v1\n")
os.fsync(fd)
fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
srv.bind(("127.0.0.1", 0))
srv.listen(4)
port = srv.getsockname()[1]
with open(ep_path, "w") as f:
    os.fchmod(f.fileno(), 0o600)
    json.dump({
        "address": f"127.0.0.1:{port}",
        "token": "tok-stuck",
        "engine_id": "eng-stuck-1",
        "pid": os.getpid(),
        "version": "stuck",
        "workspace": eng_dir,
        "backend": "codex",
        "spec_hash": "abc",
    }, f)
print(port, flush=True)
while True:
    conn, _ = srv.accept()
    data = conn.recv(4096)
    conn.sendall((json.dumps({"ready": False, "stopping": True, "engine_id": "eng-stuck-1", "pid": os.getpid()}) + "\n").encode())
    conn.close()
`
	if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, helper, engDir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
	})

	portLine, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read stuck engine port: %v", err)
	}
	ep := engineipc.Endpoint{
		Address:  fmt.Sprintf("127.0.0.1:%s", strings.TrimSpace(portLine)),
		Token:    "tok-stuck",
		EngineID: "eng-stuck-1",
		PID:      cmd.Process.Pid,
	}
	waitEngineShutdown(stateDir, ep, nil, nil, 250*time.Millisecond)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("waitEngineShutdown did not kill stuck adopted engine")
	}
	if _, err := os.Lstat(engineEndpointPath(stateDir)); !os.IsNotExist(err) {
		t.Fatalf("expected stale engine.json cleaned up after killing stuck engine, err=%v", err)
	}
	rel, err := hoststate.Acquire(engDir)
	if err != nil {
		t.Fatalf("expected engine/owner.lock free after forced shutdown: %v", err)
	}
	rel()
}
