//go:build windows

package service

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestWindowsInstallAndLifecycle(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "AppData")
	t.Setenv("APPDATA", appData)
	t.Setenv("USERPROFILE", root)
	t.Setenv("CODEX_HOME", "")

	state := filepath.Join(root, "state")
	workspace := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	hostBin := filepath.Join(root, "modex-host.exe")
	codexBin := filepath.Join(root, "codex.exe")
	for _, p := range []string{hostBin, codexBin} {
		if err := os.WriteFile(p, []byte("MZ"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	regPath, err := registration(root)
	if err != nil {
		t.Fatalf("registration: %v", err)
	}
	wantReg := filepath.Join(appData, "modex", Name+".xml")
	if regPath != wantReg {
		t.Fatalf("registration path = %q, want %q", regPath, wantReg)
	}

	var installOut bytes.Buffer
	if err := Run([]string{"install", "--workspace", workspace, "--state-dir", state, "--host-binary", hostBin, "--codex", codexBin}, &installOut); err != nil {
		t.Fatalf("install: %v", err)
	}
	if !strings.Contains(installOut.String(), "not started") {
		t.Fatalf("missing 'not started' hint: %q", installOut.String())
	}
	if err := hoststate.Validate(regPath, false); err != nil {
		t.Fatalf("installed XML lacks private ACL: %v", err)
	}
	if _, err := ReadRegistrationForTest(regPath); err != nil {
		t.Fatalf("installed XML failed parse: %v", err)
	}
	// Re-installing without uninstalling must fail closed.
	if err := Run([]string{"install", "--workspace", workspace, "--state-dir", state, "--host-binary", hostBin, "--codex", codexBin}, &bytes.Buffer{}); err == nil {
		t.Fatal("re-install overwrote existing registration")
	}

	// Verify schtasks.exe schema validation on Windows CI when Task Scheduler is accessible.
	if _, lookErr := exec.LookPath("schtasks.exe"); lookErr == nil {
		testTask := `\ModexTestSchema_` + filepath.Base(root)
		out, err := exec.Command("schtasks.exe", "/Create", "/TN", testTask, "/XML", regPath, "/F").CombinedOutput()
		if err == nil {
			_ = exec.Command("schtasks.exe", "/Delete", "/TN", testTask, "/F").Run()
		} else {
			t.Logf("schtasks live schema create note (non-fatal if runner restricts task folder): %v (%s)", err, out)
		}
	}

	// Mock schtasks & graceful stop seams to verify full action dispatch + safety guards.
	origRun := runManagerCommand
	origQuery := queryManagerOutput
	origStop := gracefulStopBinary
	t.Cleanup(func() {
		runManagerCommand = origRun
		queryManagerOutput = origQuery
		gracefulStopBinary = origStop
	})

	var calls [][]string
	runManagerCommand = func(out io.Writer, name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		return nil
	}
	taskRunning := true
	queryManagerOutput = func(name string, args ...string) ([]byte, error) {
		if taskRunning {
			return []byte(`"\ModexHost","N/A","Running"` + "\r\n"), nil
		}
		return []byte(`"\ModexHost","N/A","Ready"` + "\r\n"), nil
	}
	stopped := false
	gracefulStopBinary = func(binary, st string) error {
		stopped = true
		return nil
	}

	if err := Run([]string{"start"}, &bytes.Buffer{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	wantStart := [][]string{
		{"schtasks.exe", "/Create", "/TN", WindowsTaskName, "/XML", regPath, "/F"},
		{"schtasks.exe", "/Run", "/TN", WindowsTaskName},
	}
	if !reflect.DeepEqual(calls, wantStart) {
		t.Fatalf("start calls = %#v, want %#v", calls, wantStart)
	}

	// Uninstall while Running must refuse cleanly.
	if err := Run([]string{"uninstall"}, &bytes.Buffer{}); err == nil {
		t.Fatal("uninstalled while scheduled task reported Running")
	}
	if _, err := os.Stat(regPath); err != nil {
		t.Fatal("registration deleted despite running task")
	}

	// Also test live LockFileEx owner lock blocks uninstall even if schtasks reports Ready.
	taskRunning = false
	rel, err := hoststate.Acquire(state)
	if err != nil {
		t.Fatalf("Acquire state: %v", err)
	}
	if err := Run([]string{"uninstall"}, &bytes.Buffer{}); err == nil {
		rel()
		t.Fatal("uninstalled while supervisor held LockFileEx on state directory")
	}
	rel()

	calls = nil
	var stopOut bytes.Buffer
	if err := Run([]string{"stop"}, &stopOut); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if !stopped || !strings.Contains(stopOut.String(), "interrupt active turns") {
		t.Fatalf("stop did not invoke graceful stop / warning: stopped=%v out=%q", stopped, stopOut.String())
	}

	calls = nil
	var restartOut bytes.Buffer
	if err := Run([]string{"restart"}, &restartOut); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if !strings.Contains(restartOut.String(), "interrupt active turns") {
		t.Fatalf("restart missing warning: %q", restartOut.String())
	}

	calls = nil
	// Unexpected schtasks /Query error must fail closed without deleting registration.
	queryManagerOutput = func(name string, args ...string) ([]byte, error) {
		return []byte("ERROR: Access is denied."), errors.New("exit status 1")
	}
	if err := Run([]string{"uninstall"}, &bytes.Buffer{}); err == nil {
		t.Fatal("uninstalled despite unexpected schtasks /Query failure")
	}
	if _, err := os.Stat(regPath); err != nil {
		t.Fatal("registration deleted despite unexpected schtasks /Query failure")
	}

	// Task-not-found from schtasks /Query is tolerated when lock is released.
	queryManagerOutput = func(name string, args ...string) ([]byte, error) {
		return []byte("ERROR: The system cannot find the file specified."), errors.New("exit status 1")
	}
	if err := Run([]string{"uninstall"}, &bytes.Buffer{}); err != nil {
		t.Fatalf("uninstall after stop (missing task): %v", err)
	}
	if _, err := os.Stat(regPath); !os.IsNotExist(err) {
		t.Fatalf("registration XML not removed after uninstall: %v", err)
	}
}

func ReadRegistrationForTest(path string) (RegistrationInfo, error) {
	return readRegistrationFile(path)
}
