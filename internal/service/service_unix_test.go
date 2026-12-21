//go:build linux || darwin

package service

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestInstallIsPrivateExplicitAndDoesNotStartManager(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	config := filepath.Join(root, "config", "host.service")
	binary := filepath.Join(root, "fixture codex")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "")
	t.Setenv("OPENAI_API_KEY", "DO_NOT_COPY_SECRET")
	args := []string{"--workspace", root, "--state-dir", state, "--host-binary", binary, "--codex", binary}
	var out bytes.Buffer
	if err := install(args, root, config, &out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "DO_NOT_COPY_SECRET") || !strings.Contains(out.String(), "not started") {
		t.Fatal("unsafe configuration")
	}
	for _, p := range []string{state, config} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("non-private installation")
		}
	}
	if err := install(args, root, config, &out); err == nil {
		t.Fatal("overwrote registration")
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "owner.lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := install(args, root, config, &out); err == nil {
		t.Fatal("reused owned state")
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatal("partial registration")
	}
}

func TestInstallRejectsInvalidPaths(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	os.WriteFile(binary, []byte("#!/bin/sh\n"), 0700)
	t.Setenv("CODEX_HOME", "")
	for _, extra := range [][]string{{"--workspace", "relative"}, {"--codex", filepath.Join(root, "missing")}, {"--codex-home", "relative"}} {
		args := []string{"--workspace", root, "--state-dir", filepath.Join(root, "state"), "--host-binary", binary, "--codex", binary}
		args = append(args, extra...)
		if err := install(args, root, filepath.Join(root, "unit"), &bytes.Buffer{}); err == nil {
			t.Fatal("invalid install accepted", extra)
		}
	}
	public := filepath.Join(root, "public")
	if err := os.Mkdir(public, 0755); err != nil {
		t.Fatal(err)
	}
	// Set exact fixture permissions independently of the invoking shell's umask.
	if err := os.Chmod(public, 0755); err != nil {
		t.Fatal(err)
	}
	if err := hoststate.Validate(public, true); err == nil {
		t.Fatal("accepted public state")
	}
	link := filepath.Join(root, "link")
	os.Symlink(public, link)
	if err := hoststate.Validate(link, true); err == nil {
		t.Fatal("accepted symlink")
	}
}

func TestReinstallCanReuseStoppedNewFormatState(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	os.Mkdir(state, 0700)
	os.WriteFile(filepath.Join(state, "owner.lock"), []byte("modex-flock-v1\n"), 0600)
	attachment := filepath.Join(state, "keep")
	os.WriteFile(attachment, []byte("attachment"), 0600)
	binary := filepath.Join(root, "binary")
	os.WriteFile(binary, []byte("#!/bin/sh\n"), 0700)
	t.Setenv("CODEX_HOME", "")
	args := []string{"--workspace", root, "--state-dir", state, "--host-binary", binary, "--codex", binary}
	release, err := hoststate.Acquire(state)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(state, "endpoint.json")
	os.WriteFile(endpoint, []byte("private stale endpoint"), 0600)
	if err := install(args, root, filepath.Join(root, "unit"), &bytes.Buffer{}); err == nil {
		release()
		t.Fatal("accepted live owner")
	}
	release()
	if err := install(args, root, filepath.Join(root, "unit"), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(endpoint); string(b) != "private stale endpoint" {
		t.Fatal("install mutated endpoint")
	}
	if b, _ := os.ReadFile(attachment); string(b) != "attachment" {
		t.Fatal("lost state")
	}
}

func TestReloadInvokesRegisteredHostBinary(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", configDir)
	t.Setenv("HOME", root)

	regPath, err := registration(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(regPath), 0700); err != nil {
		t.Fatal(err)
	}

	hostBin := filepath.Join(root, "modex-host")
	callsLog := filepath.Join(root, "reload-calls")
	hostScript := `#!/bin/sh
printf '%s\n' "$*" >> "$MODEX_TEST_RELOAD_CALLS"
printf '{"ok":true}\n'
`
	if err := os.WriteFile(hostBin, []byte(hostScript), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(hostBin, 0700); err != nil {
		t.Fatal(err)
	}
	rendered, err := Render(runtime.GOOS, Config{
		Binary:    hostBin,
		Workspace: root,
		Codex:     hostBin,
		State:     stateDir,
		Path:      "/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(regPath, []byte(rendered), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(regPath, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODEX_TEST_RELOAD_CALLS", callsLog)

	cases := []struct {
		args     []string
		wantArgs string
	}{
		{[]string{"reload"}, "--state-dir " + stateDir + " --reload"},
		{[]string{"reload", "--gateway"}, "--state-dir " + stateDir + " --reload --gateway-only"},
		{[]string{"reload", "--gateway", "--wait", "--timeout", "30s"}, "--state-dir " + stateDir + " --reload --gateway-only --wait --timeout 30s"},
		{[]string{"reload", "--wait", "--timeout", "2m"}, "--state-dir " + stateDir + " --reload --wait --timeout 2m0s"},
		{[]string{"reload", "--cancel"}, "--state-dir " + stateDir + " --cancel-reload"},
		{[]string{"reload", "--status"}, "--state-dir " + stateDir + " --reload-status"},
	}
	for _, tc := range cases {
		if err := os.WriteFile(callsLog, nil, 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := Run(tc.args, &out); err != nil {
			t.Fatalf("Run(%v): %v (out=%s)", tc.args, err, out.String())
		}
		gotBytes, err := os.ReadFile(callsLog)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(gotBytes)); got != tc.wantArgs {
			t.Fatalf("args %v -> invoked %q, want %q", tc.args, got, tc.wantArgs)
		}
		if !strings.Contains(out.String(), `{"ok":true}`) {
			t.Fatalf("args %v -> missing output, got %q", tc.args, out.String())
		}
	}

	if err := os.WriteFile(callsLog, nil, 0600); err != nil {
		t.Fatal(err)
	}
	invalid := [][]string{
		{"reload", "--cancel", "--status"},
		{"reload", "--gateway", "--cancel"},
		{"reload", "--gateway", "--status"},
		{"reload", "--wait", "--cancel"},
		{"reload", "--wait", "--status"},
		{"reload", "--timeout", "2m"},
		{"reload", "--wait", "--timeout", (500 * time.Millisecond).String()},
		{"reload", "extra-arg"},
	}
	for _, args := range invalid {
		if err := Run(args, &bytes.Buffer{}); err == nil {
			t.Fatalf("expected invalid reload args %v to fail", args)
		}
	}
	if calls, _ := os.ReadFile(callsLog); len(bytes.TrimSpace(calls)) != 0 {
		t.Fatalf("invalid args unexpectedly invoked host binary: %s", calls)
	}

	// Non-0600 registration file must be rejected cleanly.
	if err := os.Chmod(regPath, 0644); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"reload"}, &bytes.Buffer{}); err == nil {
		t.Fatal("accepted non-private registration")
	}

	// Symlink registration file must be rejected cleanly.
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "real-reg")
	if err := os.WriteFile(target, []byte(rendered), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, regPath); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"reload"}, &bytes.Buffer{}); err == nil {
		t.Fatal("accepted symlink registration")
	}
}

func TestInstallSucceedsWithoutCodexOnPathAndRejectsMissingExplicitCodex(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	config := filepath.Join(root, "config", "host.service")
	binary := filepath.Join(root, "modex-host")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	emptyBin := filepath.Join(root, "empty-bin")
	if err := os.Mkdir(emptyBin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", emptyBin)
	t.Setenv("CODEX_HOME", "")

	var out bytes.Buffer
	if err := install([]string{"--workspace", root, "--state-dir", state, "--host-binary", binary}, root, config, &out); err != nil {
		t.Fatalf("agent-neutral install without codex failed: %v", err)
	}
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "--codex") {
		t.Fatalf("expected --codex omitted when codex absent from PATH:\n%s", string(data))
	}
	if strings.Contains(out.String(), "Codex and sshd") {
		t.Fatalf("expected agent-neutral install hint, got: %s", out.String())
	}

	if err := install([]string{
		"--workspace", root,
		"--state-dir", filepath.Join(root, "state2"),
		"--host-binary", binary,
		"--codex", filepath.Join(root, "missing-codex"),
	}, root, filepath.Join(root, "config2", "host.service"), &bytes.Buffer{}); err == nil {
		t.Fatal("expected explicit missing --codex to fail")
	}
}
