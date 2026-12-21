package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/supervisor"
)

func copyExecutableFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dst, mode); err != nil {
		t.Fatal(err)
	}
}

func TestValidateReloadExecutableSecurityMatrix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions required")
	}
	root := t.TempDir()
	safeDir := filepath.Join(root, "safe")
	if err := os.Mkdir(safeDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(safeDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeScript := func(path, versionOut string, exitCode int, mode os.FileMode) {
		t.Helper()
		script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then\n"
		if versionOut != "" {
			script += "  printf '%s\\n' '" + versionOut + "'\n"
		}
		script += "  exit " + strconv.Itoa(exitCode) + "\nfi\nexit 1\n"
		if err := os.WriteFile(path, []byte(script), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}

	validBin := filepath.Join(safeDir, "modex-host")
	writeScript(validBin, "modex-host test-v2 (abc)", 0, 0700)
	ver, err := validateReloadExecutable(validBin)
	if err != nil || ver != "modex-host test-v2 (abc)" {
		t.Fatalf("valid binary failed: ver=%q err=%v", ver, err)
	}

	linkBin := filepath.Join(safeDir, "modex-host-link")
	if err := os.Symlink(validBin, linkBin); err != nil {
		t.Fatal(err)
	}
	ver, err = validateReloadExecutable(linkBin)
	if err != nil || ver != "modex-host test-v2 (abc)" {
		t.Fatalf("valid symlink failed: ver=%q err=%v", ver, err)
	}

	origArgs := os.Args
	t.Cleanup(func() { os.Args = origArgs })
	os.Args = []string{linkBin}
	resolved, err := resolveReloadExecutable()
	if err != nil || resolved != linkBin {
		t.Fatalf("expected symlink preserved by resolveReloadExecutable, got %q err=%v", resolved, err)
	}

	if _, err := validateReloadExecutable(filepath.Join(safeDir, "missing")); err == nil {
		t.Fatal("accepted missing executable")
	}
	if _, err := validateReloadExecutable("relative/modex-host"); err == nil {
		t.Fatal("accepted relative executable path")
	}

	nonExec := filepath.Join(safeDir, "nonexec")
	writeScript(nonExec, "modex-host test-v2 (abc)", 0, 0644)
	if _, err := validateReloadExecutable(nonExec); err == nil {
		t.Fatal("accepted non-executable file")
	}

	worldExec := filepath.Join(safeDir, "worldexec")
	writeScript(worldExec, "modex-host test-v2 (abc)", 0, 0777)
	if _, err := validateReloadExecutable(worldExec); err == nil {
		t.Fatal("accepted world-writable binary")
	}

	badDir := filepath.Join(root, "worlddir")
	if err := os.Mkdir(badDir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(badDir, 0777); err != nil {
		t.Fatal(err)
	}
	inWorldDir := filepath.Join(badDir, "modex-host")
	writeScript(inWorldDir, "modex-host test-v2 (abc)", 0, 0700)
	if _, err := validateReloadExecutable(inWorldDir); err == nil {
		t.Fatal("accepted binary in world-writable parent directory")
	}
	badLink := filepath.Join(safeDir, "bad-target-link")
	if err := os.Symlink(inWorldDir, badLink); err != nil {
		t.Fatal(err)
	}
	if _, err := validateReloadExecutable(badLink); err == nil {
		t.Fatal("accepted symlink to world-writable target directory")
	}

	wrongVersion := filepath.Join(safeDir, "wrong-ver")
	writeScript(wrongVersion, "other-binary 1.0", 0, 0700)
	if _, err := validateReloadExecutable(wrongVersion); err == nil {
		t.Fatal("accepted non-modex-host version output")
	}

	failingVersion := filepath.Join(safeDir, "fail-ver")
	writeScript(failingVersion, "modex-host test-v2 (abc)", 2, 0700)
	if _, err := validateReloadExecutable(failingVersion); err == nil {
		t.Fatal("accepted failing --version probe")
	}
}

func TestSupervisorReloadControlLegacyFallback(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeEndpoint(dir, supervisorEndpoint{
		Address:   listener.Addr().String(),
		Token:     "secret",
		Instance:  "legacy-inst",
		Workspace: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}

	gotHello := make(chan supervisor.Hello, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var h supervisor.Hello
		if json.NewDecoder(conn).Decode(&h) != nil {
			return
		}
		gotHello <- h
		if h.Instance != "" {
			_ = json.NewEncoder(conn).Encode(map[string]string{"error": "supervisor instance changed; do not reuse cursor"})
			return
		}
		_ = json.NewEncoder(conn).Encode(map[string]bool{"ready": true})
	}()

	var out bytes.Buffer
	err = supervisorReloadClient(dir, true, false, false, false, 5*time.Second, &out)
	if err == nil || !strings.Contains(err.Error(), "one-time bootstrap restart") {
		t.Fatalf("expected legacy bootstrap restart guidance, got %v", err)
	}
	h := <-gotHello
	if !h.Reload || h.Instance == "" {
		t.Fatalf("expected non-empty Instance on reload hello so legacy supervisors reject cleanly, got %+v", h)
	}
}

func runSupervisorAttachWithPipes(t *testing.T, dir string) (string, error) {
	t.Helper()
	origIn, origOut := os.Stdin, os.Stdout
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		t.Fatal(err)
	}
	os.Stdin = inR
	os.Stdout = outW
	defer func() {
		os.Stdin = origIn
		os.Stdout = origOut
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
	}()

	errCh := make(chan error, 1)
	go func() {
		err := supervisorClient(dir, 0, "", false, false)
		_ = outW.Close()
		errCh <- err
	}()

	lineCh := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(outR).ReadString('\n')
		lineCh <- line
	}()

	select {
	case line := <-lineCh:
		if line != "" {
			_ = inW.Close()
			return strings.TrimSpace(line), <-errCh
		}
		return "", <-errCh
	case err := <-errCh:
		return "", err
	}
}

func TestSupervisorAttachPollsAcrossReloadGap(t *testing.T) {
	origWait, origPoll := attachWaitTimeout, reloadPollInterval
	t.Cleanup(func() {
		attachWaitTimeout = origWait
		reloadPollInterval = origPoll
	})
	reloadPollInterval = 20 * time.Millisecond

	t.Run("endpoint_appears_after_gap", func(t *testing.T) {
		attachWaitTimeout = 1500 * time.Millisecond
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()

		dir := t.TempDir()
		if runtime.GOOS != "windows" {
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		go func() {
			time.Sleep(120 * time.Millisecond)
			_ = writeEndpoint(dir, supervisorEndpoint{
				Address:   listener.Addr().String(),
				Token:     "secret",
				Instance:  "inst-2",
				Workspace: dir,
			})
		}()
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var h supervisor.Hello
			if json.NewDecoder(conn).Decode(&h) != nil {
				return
			}
			_ = json.NewEncoder(conn).Encode(map[string]any{"ready": true, "instance": "inst-2"})
			_, _ = io.Copy(io.Discard, conn)
		}()

		line, err := runSupervisorAttachWithPipes(t, dir)
		if err != nil || !strings.Contains(line, `"inst-2"`) {
			t.Fatalf("expected attach across endpoint gap, line=%q err=%v", line, err)
		}
	})

	t.Run("committing_error_retried", func(t *testing.T) {
		attachWaitTimeout = 1500 * time.Millisecond
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()

		dir := t.TempDir()
		if runtime.GOOS != "windows" {
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := writeEndpoint(dir, supervisorEndpoint{
			Address:   listener.Addr().String(),
			Token:     "secret",
			Instance:  "inst-2",
			Workspace: dir,
		}); err != nil {
			t.Fatal(err)
		}
		go func() {
			for attempt := 0; attempt < 2; attempt++ {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				var h supervisor.Hello
				_ = json.NewDecoder(conn).Decode(&h)
				if attempt == 0 {
					_ = json.NewEncoder(conn).Encode(map[string]string{"error": "supervisor is unavailable; reload in progress"})
					_ = conn.Close()
					continue
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"ready": true, "instance": "inst-2"})
				_, _ = io.Copy(io.Discard, conn)
				_ = conn.Close()
			}
		}()

		line, err := runSupervisorAttachWithPipes(t, dir)
		if err != nil || !strings.Contains(line, `"inst-2"`) {
			t.Fatalf("expected attach retry after reload-in-progress, line=%q err=%v", line, err)
		}
	})

	t.Run("public_dir_fails_fast", func(t *testing.T) {
		attachWaitTimeout = 2 * time.Second
		badDir := filepath.Join(t.TempDir(), "public")
		if err := os.Mkdir(badDir, 0755); err != nil {
			t.Fatal(err)
		}
		grantWorldReadForTest(t, badDir, true)
		start := time.Now()
		err := supervisorClient(badDir, 0, "", false, false)
		if err == nil || strings.Contains(err.Error(), "unavailable") {
			t.Fatalf("expected immediate permission error, got %v", err)
		}
		if time.Since(start) >= 500*time.Millisecond {
			t.Fatalf("permission failure unexpectedly polled for %v", time.Since(start))
		}
	})

	t.Run("timeout_never_replays", func(t *testing.T) {
		attachWaitTimeout = 150 * time.Millisecond
		dir := t.TempDir()
		if runtime.GOOS != "windows" {
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		err := supervisorClient(dir, 0, "", false, false)
		if err == nil || err.Error() != "supervisor is unavailable; do not replay uncertain commands" {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestSupervisorReloadCancelAndRealExecvePreservesPID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix execve required")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	buildDir := t.TempDir()
	v1Build := filepath.Join(buildDir, "modex-host-v1")
	v2Build := filepath.Join(buildDir, "modex-host-v2")
	for _, spec := range []struct {
		out string
		ver string
	}{
		{v1Build, "reload-v1"},
		{v2Build, "reload-v2"},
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

	supCmd := exec.CommandContext(ctx, liveBin, "--supervise", "--workspace", workspace, "--codex", fakeCodex, "--state-dir", stateDir)
	supCmd.Env = append(os.Environ(), "FAKE_WORK="+workspace)
	supCmd.Stderr = os.Stderr
	if err := supCmd.Start(); err != nil {
		t.Fatalf("start supervisor: %v", err)
	}
	origPID := supCmd.Process.Pid
	var supWaitErr error
	supDone := make(chan struct{})
	go func() {
		supWaitErr = supCmd.Wait()
		close(supDone)
	}()
	t.Cleanup(func() {
		select {
		case <-supDone:
			return
		default:
		}
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		_ = exec.CommandContext(stopCtx, liveBin, "--stop", "--state-dir", stateDir).Run()
		select {
		case <-supDone:
		case <-time.After(3 * time.Second):
			_ = supCmd.Process.Kill()
			<-supDone
		}
	})

	var origEndpoint supervisorEndpoint
	deadline := time.Now().Add(15 * time.Second)
	for {
		ep, epErr := readEndpoint(stateDir)
		if epErr == nil {
			origEndpoint = ep
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("supervisor endpoint did not appear: %v", epErr)
		}
		time.Sleep(50 * time.Millisecond)
	}

	attach := exec.CommandContext(ctx, liveBin, "--attach", "--state-dir", stateDir)
	stdin, err := attach.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := attach.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := attach.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		if attach.Process != nil {
			_ = attach.Process.Kill()
		}
		_ = attach.Wait()
	})

	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 4096), 1024*1024)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	waitLine := func(match func(string) bool) string {
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatal("attach stream closed unexpectedly")
				}
				if match(l) {
					return l
				}
			case <-timer.C:
				t.Fatal("timed out waiting for attach output")
			}
		}
	}

	readyLine := waitLine(func(s string) bool { return strings.Contains(s, `"ready":true`) })
	if !strings.Contains(readyLine, origEndpoint.Instance) {
		t.Fatalf("unexpected ready line: %s", readyLine)
	}

	preStOut, preStErr := exec.CommandContext(ctx, liveBin, "--reload-status", "--state-dir", stateDir).CombinedOutput()
	if preStErr != nil {
		t.Fatalf("pre-reload --reload-status failed: %v: %s", preStErr, preStOut)
	}
	var preSt struct {
		RunningVersion string `json:"running_version"`
		Version        string `json:"version"`
	}
	if err := json.Unmarshal(preStOut, &preSt); err != nil || !strings.Contains(preSt.RunningVersion, "reload-v1") || !strings.Contains(preSt.Version, "reload-v1") {
		t.Fatalf("expected reload-v1 running_version in --reload-status, got %s err=%v", preStOut, err)
	}

	writeCmd := func(v any) {
		b, _ := json.Marshal(v)
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}

	writeCmd(map[string]any{
		"id":     2,
		"method": "turn/start",
		"params": map[string]any{"workspace": workspace, "thread_id": "thr-1", "text": "hold on approval"},
	})
	decLine := waitLine(func(s string) bool { return strings.Contains(s, `"decision/required"`) })
	var decEv struct {
		Message struct {
			Params struct {
				DecisionID string `json:"decision_id"`
			} `json:"params"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(decLine), &decEv); err != nil || decEv.Message.Params.DecisionID == "" {
		t.Fatalf("failed to parse decision/required %q: %v", decLine, err)
	}

	// Atomically install v2 binary while v1 owns active turn + pending approval.
	stageBin := filepath.Join(binDir, ".modex-host.v2.tmp")
	copyExecutableFile(t, v2Build, stageBin, 0700)
	if err := os.Rename(stageBin, liveBin); err != nil {
		t.Fatal(err)
	}

	reloadOut, err := exec.CommandContext(ctx, liveBin, "--reload", "--state-dir", stateDir).CombinedOutput()
	if err != nil {
		t.Fatalf("--reload failed: %v: %s", err, reloadOut)
	}
	var reloadResp struct {
		OK       bool   `json:"ok"`
		Draining bool   `json:"draining"`
		Active   int    `json:"active"`
		Version  string `json:"version"`
	}
	if err := json.Unmarshal(reloadOut, &reloadResp); err != nil || !reloadResp.OK || !reloadResp.Draining || reloadResp.Active < 1 || !strings.Contains(reloadResp.Version, "reload-v2") {
		t.Fatalf("unexpected --reload reply: %s err=%v", reloadOut, err)
	}

	// New turns must be refused with host_draining while draining.
	writeCmd(map[string]any{
		"id":     3,
		"method": "turn/start",
		"params": map[string]any{"workspace": workspace, "thread_id": "thr-1", "text": "should be blocked"},
	})
	blockedLine := waitLine(func(s string) bool { return strings.Contains(s, `"id":3`) })
	if !strings.Contains(blockedLine, "host_draining") {
		t.Fatalf("expected host_draining error on turn/start, got %s", blockedLine)
	}

	// --cancel-reload must release the drain without killing active work, allowing new turns again.
	cancelOut, err := exec.CommandContext(ctx, liveBin, "--cancel-reload", "--state-dir", stateDir).CombinedOutput()
	if err != nil {
		t.Fatalf("--cancel-reload failed: %v: %s", err, cancelOut)
	}
	var cancelResp struct {
		Cancelled bool `json:"cancelled"`
		Draining  bool `json:"draining"`
	}
	if err := json.Unmarshal(cancelOut, &cancelResp); err != nil || !cancelResp.Cancelled || cancelResp.Draining {
		t.Fatalf("unexpected --cancel-reload reply: %s err=%v", cancelOut, err)
	}

	// Start --reload --wait concurrently while turn still awaits approval.
	waitDone := make(chan struct {
		out []byte
		err error
	}, 1)
	go func() {
		out, err := exec.CommandContext(ctx, liveBin, "--reload", "--wait", "--timeout", "25s", "--state-dir", stateDir).CombinedOutput()
		waitDone <- struct {
			out []byte
			err error
		}{out, err}
	}()

	// Wait until supervisor enters draining state again before resolving approval.
	for i := 0; i < 40; i++ {
		stOut, stErr := exec.CommandContext(ctx, liveBin, "--reload-status", "--state-dir", stateDir).CombinedOutput()
		if stErr == nil && strings.Contains(string(stOut), `"draining":true`) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	writeCmd(map[string]any{
		"id":     4,
		"method": "decision/respond",
		"params": map[string]any{"decision_id": decEv.Message.Params.DecisionID, "result": map[string]any{"decision": "accept"}},
	})
	_ = waitLine(func(s string) bool { return strings.Contains(s, `"turn/completed"`) })

	res := <-waitDone
	if res.err != nil {
		t.Fatalf("--reload --wait failed: %v: %s", res.err, res.out)
	}
	var waitResp struct {
		Reloaded bool   `json:"reloaded"`
		Instance string `json:"instance"`
	}
	if err := json.Unmarshal(res.out, &waitResp); err != nil || !waitResp.Reloaded || waitResp.Instance == "" || waitResp.Instance == origEndpoint.Instance {
		t.Fatalf("unexpected --reload --wait output: %s err=%v", res.out, err)
	}

	// Verify exact same OS PID survived syscall.Exec!
	if err := exec.Command("kill", "-0", strconv.Itoa(origPID)).Run(); err != nil {
		t.Fatalf("expected original supervisor PID %d to survive execve: %v", origPID, err)
	}
	select {
	case <-supDone:
		t.Fatalf("supervisor process exited instead of execve-replacing in place: %v", supWaitErr)
	default:
	}

	// Verify new endpoint instance, running_version, and attach readiness after replacement.
	newEp, err := readEndpoint(stateDir)
	if err != nil || newEp.Instance != waitResp.Instance || newEp.Instance == origEndpoint.Instance {
		t.Fatalf("unexpected post-reload endpoint %+v err=%v", newEp, err)
	}

	postStOut, postStErr := exec.CommandContext(ctx, liveBin, "--reload-status", "--state-dir", stateDir).CombinedOutput()
	if postStErr != nil {
		t.Fatalf("post-reload --reload-status failed: %v: %s", postStErr, postStOut)
	}
	var postSt struct {
		RunningVersion string `json:"running_version"`
		Version        string `json:"version"`
	}
	if err := json.Unmarshal(postStOut, &postSt); err != nil || !strings.Contains(postSt.RunningVersion, "reload-v2") {
		t.Fatalf("expected reload-v2 running_version after reload, got %s err=%v", postStOut, err)
	}

	attach2 := exec.CommandContext(ctx, liveBin, "--attach", "--state-dir", stateDir)
	in2, _ := attach2.StdinPipe()
	out2, _ := attach2.StdoutPipe()
	if err := attach2.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in2.Close()
		if attach2.Process != nil {
			_ = attach2.Process.Kill()
		}
		_ = attach2.Wait()
	})
	line2, err := bufio.NewReader(out2).ReadString('\n')
	if err != nil || !strings.Contains(line2, `"ready":true`) || !strings.Contains(line2, newEp.Instance) {
		t.Fatalf("post-reload attach failed: line=%q err=%v", line2, err)
	}

	// Cleanly stop reloaded v2 supervisor and verify process exit.
	if out, err := exec.CommandContext(ctx, liveBin, "--stop", "--state-dir", stateDir).CombinedOutput(); err != nil {
		t.Fatalf("--stop after reload failed: %v: %s", err, out)
	}
	select {
	case <-supDone:
		var exitErr *exec.ExitError
		if supWaitErr != nil && errors.As(supWaitErr, &exitErr) {
			t.Fatalf("reloaded supervisor exited non-zero: %v", supWaitErr)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("reloaded supervisor did not exit on --stop")
	}
}

func TestIsTransientReloadError(t *testing.T) {
	for _, err := range []error{
		os.ErrNotExist,
		io.EOF,
		io.ErrUnexpectedEOF,
		syscall.ECONNRESET,
		syscall.EPIPE,
		syscall.ECONNABORTED,
		errors.New("read tcp 127.0.0.1:12345: connection reset by peer"),
		errors.New("wsarecv: An existing connection was forcibly closed by the remote host"),
		errors.New("write broken pipe"),
	} {
		if !isTransientReloadError(err) {
			t.Fatalf("expected transient reload error for %v", err)
		}
	}
	for _, err := range []error{
		nil,
		errors.New("permission denied"),
		errors.New("invalid supervisor endpoint"),
	} {
		if isTransientReloadError(err) {
			t.Fatalf("expected non-transient error for %v", err)
		}
	}
}
