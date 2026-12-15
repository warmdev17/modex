package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/selfupdate"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestHostUpdateParamsGateDrainAndReloadOrder(t *testing.T) {
	dc := newDrainController(15*time.Millisecond, func() (int, []string) { return 0, nil }, nil)
	defer dc.Close()

	// 1. Drain blocks host/update/apply while admitting host/update/check.
	dc.SetDraining(true)
	if rel, err := dc.Admit("host/update/check", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("expected host/update/check admitted while draining, got %v", err)
	} else {
		rel()
	}
	if _, err := dc.Admit("host/update/apply", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "host_draining") {
		t.Fatalf("expected host_draining for host/update/apply while draining, got %v", err)
	}
	dc.SetDraining(false)

	// 2. Strict params reject injected URLs or install paths.
	gate := newUpgradeGate()
	if _, err := handleHostUpdateCommand(context.Background(), "/tmp/state", gate, bridge.Command{
		ID:     1,
		Method: "host/update/apply",
		Params: json.RawMessage(`{"download_url":"https://evil.invalid/modex.tgz"}`),
	}, hostUpdateDeps{}); err == nil {
		t.Fatal("expected unknown param download_url rejection")
	}
	if _, err := handleHostUpdateCommand(context.Background(), "/tmp/state", gate, bridge.Command{
		ID:     2,
		Method: "host/update/apply",
		Params: json.RawMessage(`{"version":"bad/tag"}`),
	}, hostUpdateDeps{}); err == nil {
		t.Fatal("expected invalid tag rejection")
	}

	// 3. Concurrent upgradeGate fails fast without queuing duplicate downloads.
	relGate, acquired := gate.tryAcquire()
	if !acquired {
		t.Fatal("expected initial gate acquire")
	}
	if _, err := handleHostUpdateCommand(context.Background(), "/tmp/state", gate, bridge.Command{
		ID:     3,
		Method: "host/update/apply",
		Params: json.RawMessage(`{}`),
	}, hostUpdateDeps{}); err == nil || !strings.Contains(err.Error(), "already in progress") {
		t.Fatalf("expected busy upgrade rejection, got %v", err)
	}
	relGate()

	// 4. host/update/apply calls Apply then arms supervisor reload via ControlHello(Reload: true).
	applyDir := t.TempDir()
	ep := supervisor.Endpoint{Address: "127.0.0.1:41234", Token: "tok", Instance: "inst-u"}
	var gotHello supervisor.Hello
	resAny, err := handleHostUpdateCommand(context.Background(), "/tmp/state", gate, bridge.Command{
		ID:     4,
		Method: "host/update/apply",
		Params: json.RawMessage(`{"version":"v0.1.0-dev.95"}`),
	}, hostUpdateDeps{
		ResolveDir:      func() (string, error) { return applyDir, nil },
		ReloadSupported: func() bool { return true },
		Apply: func(_ context.Context, opts selfupdate.ApplyOptions) (selfupdate.ApplyResult, error) {
			if opts.InstallDir != applyDir || opts.Version != "v0.1.0-dev.95" {
				t.Fatalf("unexpected ApplyOptions: %+v", opts)
			}
			return selfupdate.ApplyResult{
				Updated:        true,
				CurrentVersion: "v0.1.0-dev.94",
				TargetVersion:  "v0.1.0-dev.95",
				InstallDir:     applyDir,
				AssetName:      "modex_0.1.0-dev.95_linux_amd64.tar.gz",
				SHA256:         strings.Repeat("a", 64),
			}, nil
		},
		ReadEndpoint: func(string) (supervisor.Endpoint, error) { return ep, nil },
		ControlHello: func(_ supervisor.Endpoint, hello supervisor.Hello, _ time.Duration) (map[string]any, error) {
			gotHello = hello
			return map[string]any{"ok": true, "draining": true}, nil
		},
	})
	if err != nil {
		t.Fatalf("host/update/apply: %v", err)
	}
	rep := resAny.(hostUpdateApplyResponse)
	if !rep.Updated || !rep.ReloadArmed || !gotHello.Reload || gotHello.Instance != ep.Instance+":upgrade-control" {
		t.Fatalf("unexpected apply response/hello: rep=%+v hello=%+v", rep, gotHello)
	}

	// 5. host/update/check reports reload_supported based on live endpoint readability.
	chkAny, err := handleHostUpdateCommand(context.Background(), "/tmp/state", gate, bridge.Command{
		ID:     5,
		Method: "host/update/check",
		Params: json.RawMessage(`{}`),
	}, hostUpdateDeps{
		Check: func(context.Context, selfupdate.CheckOptions) (selfupdate.CheckResult, error) {
			return selfupdate.CheckResult{CurrentVersion: "v0.1.0-dev.94", LatestVersion: "v0.1.0-dev.95", UpdateAvailable: true}, nil
		},
		ReloadSupported: func() bool { return true },
		ReadEndpoint:    func(string) (supervisor.Endpoint, error) { return ep, nil },
	})
	if err != nil {
		t.Fatalf("host/update/check: %v", err)
	}
	chk := chkAny.(selfupdate.CheckResult)
	if !chk.UpdateAvailable || !chk.ReloadSupported {
		t.Fatalf("unexpected CheckResult: %+v", chk)
	}
}

func TestBridgeServeCommandsRunsHostUpdateOutOfBand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	slowStarted := make(chan struct{})
	releaseSlow := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		done <- bridge.ServeCommandsWithBackgroundSlots(ctx, inR, outW, func(cctx context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, error) {
			if cmd.Method == "threads/start" {
				close(slowStarted)
				<-releaseSlow
				return map[string]any{"ok": true}, nil
			}
			if cmd.Method == "host/update/check" {
				return handleHostUpdateCommand(cctx, "", newUpgradeGate(), cmd, hostUpdateDeps{
					Check: func(context.Context, selfupdate.CheckOptions) (selfupdate.CheckResult, error) {
						return selfupdate.CheckResult{CurrentVersion: "v0.1.0-dev.94", LatestVersion: "v0.1.0-dev.94"}, nil
					},
				})
			}
			return nil, errors.New("unexpected method")
		}, nil)
		_ = outW.Close()
	}()

	lines := make(chan string, 8)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 4096), bridge.MaxResponseFrame)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()

	_, _ = inW.Write([]byte(`{"id":1,"method":"threads/start","params":{}}` + "\n"))
	<-slowStarted
	_, _ = inW.Write([]byte(`{"id":2,"method":"host/update/check","params":{}}` + "\n"))

	select {
	case line := <-lines:
		if !strings.Contains(line, `"id":2`) || !strings.Contains(line, `"latest_version"`) {
			t.Fatalf("expected out-of-band host/update/check reply, got %q", line)
		}
	case <-time.After(500 * time.Millisecond):
		close(releaseSlow)
		t.Fatal("host/update/check blocked behind slow sequential command")
	}

	close(releaseSlow)
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeCommandsWithBackgroundSlots: %v", err)
	}
	for range lines {
	}
}
