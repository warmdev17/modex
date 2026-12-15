package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/selfupdate"
	"github.com/warmdev/modex/internal/service"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestUpgradeCheckAndApplyFlows(t *testing.T) {
	home := t.TempDir()
	prefix := filepath.Join(t.TempDir(), "bin")

	// 1. --check --json reports update without touching prefix.
	var out bytes.Buffer
	deps := upgradeDeps{
		UserHomeDir:    func() (string, error) { return home, nil },
		Executable:     func() (string, error) { return "/tmp/go-build123/modex", nil },
		TempDir:        func() string { return "/tmp" },
		InspectService: func(string) (string, service.RegistrationInfo, error) { return "", service.RegistrationInfo{}, os.ErrNotExist },
		Check: func(context.Context, selfupdate.CheckOptions) (selfupdate.CheckResult, error) {
			return selfupdate.CheckResult{
				CurrentVersion:  "v0.1.0-dev.94",
				LatestVersion:   "v0.1.0-dev.95",
				UpdateAvailable: true,
				Prerelease:      true,
				ReleaseURL:      "https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.95",
				ReloadSupported: true,
			}, nil
		},
	}
	if err := runUpgradeWithDeps([]string{"--check", "--json"}, &out, deps); err != nil {
		t.Fatalf("--check --json: %v", err)
	}
	var chk selfupdate.CheckResult
	if err := json.Unmarshal(out.Bytes(), &chk); err != nil || !chk.UpdateAvailable || chk.LatestVersion != "v0.1.0-dev.95" {
		t.Fatalf("unexpected check output: err=%v chk=%+v", err, chk)
	}

	// 2. Apply with running supervisor endpoint arms reload cleanly.
	out.Reset()
	var gotHello supervisor.Hello
	deps.Apply = func(_ context.Context, opts selfupdate.ApplyOptions) (selfupdate.ApplyResult, error) {
		if opts.InstallDir != prefix {
			t.Fatalf("InstallDir=%q want %q", opts.InstallDir, prefix)
		}
		return selfupdate.ApplyResult{
			Updated:         true,
			CurrentVersion:  "v0.1.0-dev.94",
			TargetVersion:   "v0.1.0-dev.95",
			InstallDir:      prefix,
			AssetName:       "modex_0.1.0-dev.95_linux_amd64.tar.gz",
			SHA256:          strings.Repeat("b", 64),
			ReloadSupported: true,
		}, nil
	}
	deps.ReadEndpoint = func(string) (supervisor.Endpoint, error) {
		return supervisor.Endpoint{Address: "127.0.0.1:41234", Token: "tok", Instance: "inst-up"}, nil
	}
	deps.ControlHello = func(_ supervisor.Endpoint, h supervisor.Hello, _ time.Duration) (map[string]any, error) {
		gotHello = h
		return map[string]any{"ok": true, "draining": true}, nil
	}
	if err := runUpgradeWithDeps([]string{"--prefix", prefix, "--json"}, &out, deps); err != nil {
		t.Fatalf("upgrade apply --json: %v", err)
	}
	var res upgradeCLIResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("decode apply JSON: %v\n%s", err, out.String())
	}
	if !res.Updated || !res.ReloadArmed || !gotHello.Reload {
		t.Fatalf("unexpected apply JSON/hello: res=%+v hello=%+v", res, gotHello)
	}

	// 3. --no-reload skips ControlHello.
	out.Reset()
	deps.ControlHello = func(supervisor.Endpoint, supervisor.Hello, time.Duration) (map[string]any, error) {
		t.Fatal("ControlHello must not run when --no-reload is set")
		return nil, nil
	}
	if err := runUpgradeWithDeps([]string{"--prefix", prefix, "--no-reload"}, &out, deps); err != nil {
		t.Fatalf("upgrade --no-reload: %v", err)
	}
	if !strings.Contains(out.String(), "--no-reload") {
		t.Fatalf("expected --no-reload note in output:\n%s", out.String())
	}

	// 4. --wait delegates to WaitReload and never corrupts --json.
	out.Reset()
	var waitedHost string
	deps.WaitReload = func(hostBin, stateDir string, timeout time.Duration, w io.Writer) error {
		waitedHost = hostBin
		return nil
	}
	if err := runUpgradeWithDeps([]string{"--prefix", prefix, "--wait", "--json"}, &out, deps); err != nil {
		t.Fatalf("upgrade --wait --json: %v", err)
	}
	wantHostName := "modex-host"
	if runtime.GOOS == "windows" {
		wantHostName = "modex-host.exe"
	}
	if waitedHost != filepath.Join(prefix, wantHostName) {
		t.Fatalf("waitedHost=%q want %q", waitedHost, filepath.Join(prefix, wantHostName))
	}
	var waitRes upgradeCLIResult
	if err := json.Unmarshal(out.Bytes(), &waitRes); err != nil || !waitRes.ReloadCompleted {
		t.Fatalf("unexpected --wait JSON: err=%v res=%+v", err, waitRes)
	}

	// 5. Connection refused when checking endpoint degrades cleanly to offline notice without failing update.
	out.Reset()
	deps.ControlHello = func(supervisor.Endpoint, supervisor.Hello, time.Duration) (map[string]any, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp4", Err: errors.New("connect: connection refused")}
	}
	if err := runUpgradeWithDeps([]string{"--prefix", prefix}, &out, deps); err != nil {
		t.Fatalf("upgrade with offline dial error failed: %v", err)
	}
	if !strings.Contains(out.String(), "next start") {
		t.Fatalf("expected offline restart note, got:\n%s", out.String())
	}
}

func TestUpgradePathResolutionAndFlagValidation(t *testing.T) {
	home := t.TempDir()
	// Registered service binary directory wins over fallback ~/.local/bin.
	regBin := filepath.Join(home, "custom", "bin", "modex-host")
	dir, _, _, err := resolveUpgradePaths("", upgradeDeps{
		UserHomeDir:    func() (string, error) { return home, nil },
		InspectService: func(string) (string, service.RegistrationInfo, error) { return "", service.RegistrationInfo{Binary: regBin}, nil },
		Executable:     func() (string, error) { return filepath.Join(os.TempDir(), "go-build", "modex"), nil },
		TempDir:        os.TempDir,
	}.withDefaults())
	if err != nil || dir != filepath.Dir(regBin) {
		t.Fatalf("dir=%q err=%v want %q", dir, err, filepath.Dir(regBin))
	}

	// go run inside os.TempDir falls back to ~/.local/bin cleanly rather than TempDir.
	dirFallback, _, _, err := resolveUpgradePaths("", upgradeDeps{
		UserHomeDir:    func() (string, error) { return home, nil },
		InspectService: func(string) (string, service.RegistrationInfo, error) { return "", service.RegistrationInfo{}, os.ErrNotExist },
		Executable:     func() (string, error) { return filepath.Join(os.TempDir(), "go-build123", "exe", "modex"), nil },
		TempDir:        os.TempDir,
	}.withDefaults())
	if err != nil || dirFallback != filepath.Join(home, ".local", "bin") {
		t.Fatalf("dirFallback=%q err=%v", dirFallback, err)
	}

	// Flag combinations rejected cleanly.
	var out bytes.Buffer
	badCases := [][]string{
		{"extra"},
		{"--check", "--wait"},
		{"--check", "--version", "v0.1.0-dev.94"},
		{"--wait", "--no-reload"},
		{"--timeout", "10s"},
		{"--wait", "--timeout", "100ms"},
		{"--prefix", "relative/dir"},
	}
	for _, tc := range badCases {
		if err := runUpgradeWithDeps(tc, &out, upgradeDeps{}); err == nil {
			t.Fatalf("expected validation error for args %v", tc)
		}
	}
}
