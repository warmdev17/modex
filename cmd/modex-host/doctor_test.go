package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/doctor"
	"github.com/warmdev/modex/internal/opencode"
)

func TestHostDoctorParamsDrainAndGate(t *testing.T) {
	if _, err := bridge.DecodeCommand([]byte(`{"id":1,"method":"host/doctor","params":{}}`)); err != nil {
		t.Fatalf("DecodeCommand host/doctor failed: %v", err)
	}

	for _, okRaw := range []json.RawMessage{
		nil,
		json.RawMessage(``),
		json.RawMessage(`null`),
		json.RawMessage(`{}`),
		json.RawMessage(`{"no_network":true}`),
	} {
		p, err := decodeHostDoctorParams(okRaw)
		if err != nil {
			t.Fatalf("decodeHostDoctorParams(%q) unexpected error: %v", string(okRaw), err)
		}
		if strings.Contains(string(okRaw), "true") && !p.NoNetwork {
			t.Fatalf("expected NoNetwork=true for %q", string(okRaw))
		}
	}

	for _, badRaw := range []json.RawMessage{
		json.RawMessage(`[]`),
		json.RawMessage(`"str"`),
		json.RawMessage(`{"unknown":1}`),
		json.RawMessage(`{}{}`),
	} {
		if _, err := decodeHostDoctorParams(badRaw); err == nil {
			t.Fatalf("decodeHostDoctorParams(%q) expected error", string(badRaw))
		}
	}

	dc := newDrainController(15*time.Millisecond, func() (int, []string) { return 0, nil }, nil)
	defer dc.Close()
	dc.SetDraining(true)
	if rel, err := dc.Admit("host/doctor", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("expected host/doctor admitted while draining, got %v", err)
	} else {
		rel()
	}
	dc.SetDraining(false)

	gate := newDoctorGate()
	if _, err := handleHostDoctorCommand(context.Background(), hostDoctorConfig{}, gate, bridge.Command{
		ID:     1,
		Method: "host/update/check",
	}, hostDoctorDeps{}); err == nil || !strings.Contains(err.Error(), "unsupported host doctor command") {
		t.Fatalf("expected unsupported method error, got %v", err)
	}

	started := make(chan struct{})
	releaseRun := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		_, err := handleHostDoctorCommand(context.Background(), hostDoctorConfig{}, gate, bridge.Command{
			ID:     2,
			Method: "host/doctor",
			Params: json.RawMessage(`{}`),
		}, hostDoctorDeps{
			Executable: func() (string, error) { return "", errors.New("none") },
			LookPath:   func(string) (string, error) { return "", errors.New("missing") },
			Run: func(context.Context, doctor.Options, doctor.Deps) doctor.Report {
				close(started)
				<-releaseRun
				return doctor.Report{OS: "linux", Arch: "amd64"}
			},
		})
		errCh <- err
	}()
	<-started

	if _, err := handleHostDoctorCommand(context.Background(), hostDoctorConfig{}, gate, bridge.Command{
		ID:     3,
		Method: "host/doctor",
		Params: json.RawMessage(`{}`),
	}, hostDoctorDeps{}); err == nil || !strings.Contains(err.Error(), "already in progress") {
		close(releaseRun)
		t.Fatalf("expected in-progress single-flight rejection, got %v", err)
	}
	close(releaseRun)
	if err := <-errCh; err != nil {
		t.Fatalf("first doctor run failed: %v", err)
	}

	// Gate must release cleanly for subsequent runs.
	res, err := handleHostDoctorCommand(context.Background(), hostDoctorConfig{}, gate, bridge.Command{
		ID:     4,
		Method: "host/doctor",
		Params: json.RawMessage(`{}`),
	}, hostDoctorDeps{
		Executable: func() (string, error) { return "", errors.New("none") },
		LookPath:   func(string) (string, error) { return "", errors.New("missing") },
		Run: func(context.Context, doctor.Options, doctor.Deps) doctor.Report {
			return doctor.Report{Summary: doctor.Summary{Passed: 6, ReadyAgents: 4, TotalAgents: 4}}
		},
	})
	if err != nil {
		t.Fatalf("subsequent host/doctor call failed: %v", err)
	}
	rep := res.(doctor.Report)
	if rep.Summary.Passed != 6 || rep.Summary.ReadyAgents != 4 {
		t.Fatalf("unexpected subsequent report: %+v", rep)
	}
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(dir)
}

func TestHandleHostDoctorCommandConfigAndBinaryResolution(t *testing.T) {
	binDir := canonicalTempDir(t)
	hostBin := filepath.Join(binDir, "modex-host")
	cliBin := filepath.Join(binDir, "modex")
	for _, p := range []string{hostBin, cliBin} {
		if err := os.WriteFile(p, []byte("stub"), 0700); err != nil {
			t.Fatalf("write stub %s: %v", p, err)
		}
	}

	var gotOpts doctor.Options
	var gotExe string
	var gotModexVer string
	cfg := hostDoctorConfig{
		StateDir:    "/state/modex-phone",
		Workspace:   "/ws/repo",
		CodexBin:    "/bin/codex",
		ClaudeBin:   "/bin/claude",
		OpenCodeBin: "/bin/opencode",
		AgyBin:      "/bin/agy",
	}
	res, err := handleHostDoctorCommand(context.Background(), cfg, newDoctorGate(), bridge.Command{
		ID:     7,
		Method: "host/doctor",
		Params: json.RawMessage(`{"no_network":true}`),
	}, hostDoctorDeps{
		GOOS:       "linux",
		Executable: func() (string, error) { return hostBin + " (deleted)", nil },
		LookPath:   func(string) (string, error) { return "", errors.New("not found") },
		RunCommand: func(_ context.Context, binary string, args []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			if binary != cliBin || len(args) != 1 || args[0] != "--version" {
				t.Fatalf("unexpected version probe call: bin=%s args=%v", binary, args)
			}
			return []byte("modex 0.1.0-dev.96 (abc123)\n"), nil, 0, nil
		},
		Run: func(_ context.Context, opts doctor.Options, dDeps doctor.Deps) doctor.Report {
			gotOpts = opts
			if dDeps.Executable != nil {
				gotExe, _ = dDeps.Executable()
			}
			if dDeps.ModexVersion != nil {
				gotModexVer = dDeps.ModexVersion()
			}
			return doctor.Report{ModexVersion: gotModexVer, OS: "linux", Arch: "amd64"}
		},
	})
	if err != nil {
		t.Fatalf("handleHostDoctorCommand: %v", err)
	}
	rep := res.(doctor.Report)
	if rep.ModexVersion != "modex 0.1.0-dev.96 (abc123)" {
		t.Fatalf("expected on-disk CLI version in report, got %q", rep.ModexVersion)
	}
	if gotOpts.StateDir != cfg.StateDir ||
		gotOpts.Workspace != cfg.Workspace ||
		gotOpts.CodexBin != cfg.CodexBin ||
		gotOpts.ClaudeBin != cfg.ClaudeBin ||
		gotOpts.OpenCodeBin != cfg.OpenCodeBin ||
		gotOpts.AgyBin != cfg.AgyBin ||
		!gotOpts.NoNetwork ||
		gotOpts.HostBinary != hostBin {
		t.Fatalf("unexpected propagated options: %+v", gotOpts)
	}
	if gotExe != cliBin {
		t.Fatalf("expected sibling cliExe %q, got %q", cliBin, gotExe)
	}

	// Fallback when sibling modex CLI does not exist and LookPath misses.
	onlyHostDir := canonicalTempDir(t)
	onlyHost := filepath.Join(onlyHostDir, "modex-host")
	if err := os.WriteFile(onlyHost, []byte("stub"), 0700); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	var fallbackModexVerNil bool
	var fallbackExe string
	_, err = handleHostDoctorCommand(context.Background(), cfg, newDoctorGate(), bridge.Command{
		ID:     8,
		Method: "host/doctor",
		Params: json.RawMessage(`{}`),
	}, hostDoctorDeps{
		GOOS:       "linux",
		Executable: func() (string, error) { return onlyHost, nil },
		LookPath:   func(string) (string, error) { return "", errors.New("not found") },
		Run: func(_ context.Context, opts doctor.Options, dDeps doctor.Deps) doctor.Report {
			fallbackModexVerNil = dDeps.ModexVersion == nil
			if dDeps.Executable != nil {
				fallbackExe, _ = dDeps.Executable()
			}
			if opts.HostBinary != onlyHost || opts.NoNetwork {
				t.Fatalf("unexpected fallback options: %+v", opts)
			}
			return doctor.Report{OS: "linux", Arch: "amd64"}
		},
	})
	if err != nil {
		t.Fatalf("fallback handleHostDoctorCommand: %v", err)
	}
	if !fallbackModexVerNil || fallbackExe != onlyHost {
		t.Fatalf("expected nil ModexVersion override and host fallback exe %q, got nil=%v exe=%q", onlyHost, fallbackModexVerNil, fallbackExe)
	}

	// Broken sibling (fails --version) and Windows GOOS=windows LookPath("modex.exe") fallback.
	winDir := canonicalTempDir(t)
	winHost := filepath.Join(winDir, "modex-host.exe")
	brokenSibling := filepath.Join(winDir, "modex.exe")
	for _, p := range []string{winHost, brokenSibling} {
		if err := os.WriteFile(p, []byte("stub"), 0700); err != nil {
			t.Fatalf("write stub %s: %v", p, err)
		}
	}
	winFallbackPath := filepath.Join(canonicalTempDir(t), "modex.exe")
	var lookedUpName string
	var winGotExe string
	var winGotVer string
	_, err = handleHostDoctorCommand(context.Background(), cfg, newDoctorGate(), bridge.Command{
		ID:     9,
		Method: "host/doctor",
		Params: json.RawMessage(`{}`),
	}, hostDoctorDeps{
		GOOS:       "windows",
		Executable: func() (string, error) { return winHost, nil },
		LookPath: func(name string) (string, error) {
			lookedUpName = name
			if name == "modex.exe" {
				return winFallbackPath, nil
			}
			return "", errors.New("unexpected")
		},
		RunCommand: func(_ context.Context, binary string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			if binary == brokenSibling {
				return nil, []byte("exec error"), 1, errors.New("exit 1")
			}
			return []byte("modex 0.1.0-dev.96 (win)\n"), nil, 0, nil
		},
		Run: func(_ context.Context, opts doctor.Options, dDeps doctor.Deps) doctor.Report {
			if dDeps.Executable != nil {
				winGotExe, _ = dDeps.Executable()
			}
			if dDeps.ModexVersion != nil {
				winGotVer = dDeps.ModexVersion()
			}
			return doctor.Report{OS: "windows", Arch: "amd64"}
		},
	})
	if err != nil {
		t.Fatalf("windows fallback handleHostDoctorCommand: %v", err)
	}
	if lookedUpName != "modex.exe" || winGotExe != winFallbackPath || winGotVer != "modex 0.1.0-dev.96 (win)" {
		t.Fatalf("unexpected windows fallback resolution: lookup=%q exe=%q ver=%q", lookedUpName, winGotExe, winGotVer)
	}
}

func TestBridgeAndOpenCodeRunHostDoctorOutOfBand(t *testing.T) {
	t.Run("bridge", func(t *testing.T) {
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
				if cmd.Method == "host/doctor" {
					return handleHostDoctorCommand(cctx, hostDoctorConfig{}, newDoctorGate(), cmd, hostDoctorDeps{
						Executable: func() (string, error) { return "", errors.New("none") },
						LookPath:   func(string) (string, error) { return "", errors.New("missing") },
						Run: func(context.Context, doctor.Options, doctor.Deps) doctor.Report {
							return doctor.Report{
								ModexVersion: "modex 0.1.0-dev.96",
								OS:           "linux",
								Arch:         "amd64",
								Summary:      doctor.Summary{Passed: 5, ReadyAgents: 3, TotalAgents: 4},
							}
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
		_, _ = inW.Write([]byte(`{"id":2,"method":"host/doctor","params":{}}` + "\n"))

		select {
		case line := <-lines:
			if !strings.Contains(line, `"id":2`) || !strings.Contains(line, `"ready_agents":3`) {
				close(releaseSlow)
				t.Fatalf("expected out-of-band bridge host/doctor reply, got %q", line)
			}
		case <-time.After(500 * time.Millisecond):
			close(releaseSlow)
			t.Fatal("bridge host/doctor blocked behind slow sequential command")
		}

		close(releaseSlow)
		_ = inW.Close()
		if err := <-done; err != nil {
			t.Fatalf("ServeCommandsWithBackgroundSlots: %v", err)
		}
		for range lines {
		}
	})

	t.Run("opencode", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		writer := opencode.NewWriter(newSyncLineWriter(outW))
		synth := opencode.NewSynthesizer(t.TempDir(), writer.Emit)
		slowStarted := make(chan struct{})
		releaseSlow := make(chan struct{})
		done := make(chan error, 1)

		go func() {
			defer outW.Close()
			done <- opencode.ServeEventsWithInterceptor(ctx, inR, t.TempDir(), nil, writer, synth,
				func(cctx context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, bool, error) {
					if cmd.Method == "host/doctor" {
						res, err := handleHostDoctorCommand(cctx, hostDoctorConfig{}, newDoctorGate(), cmd, hostDoctorDeps{
							Executable: func() (string, error) { return "", errors.New("none") },
							LookPath:   func(string) (string, error) { return "", errors.New("missing") },
							Run: func(context.Context, doctor.Options, doctor.Deps) doctor.Report {
								return doctor.Report{
									ModexVersion: "modex 0.1.0-dev.96",
									OS:           "linux",
									Arch:         "amd64",
									Summary:      doctor.Summary{Passed: 6, ReadyAgents: 1, TotalAgents: 4},
								}
							},
						})
						return res, true, err
					}
					close(slowStarted)
					<-releaseSlow
					return map[string]any{"ok": true}, true, nil
				})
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

		_, _ = inW.Write([]byte(`{"id":1,"method":"threads/read","params":{}}` + "\n"))
		<-slowStarted
		_, _ = inW.Write([]byte(`{"id":2,"method":"host/doctor","params":{"no_network":true}}` + "\n"))

		select {
		case line := <-lines:
			if !strings.Contains(line, `"id":2`) || !strings.Contains(line, `"ready_agents":1`) {
				close(releaseSlow)
				t.Fatalf("expected out-of-band opencode host/doctor reply, got %q", line)
			}
		case <-time.After(500 * time.Millisecond):
			close(releaseSlow)
			t.Fatal("opencode host/doctor blocked behind slow sequential command")
		}

		close(releaseSlow)
		_ = inW.Close()
		if err := <-done; err != nil {
			t.Fatalf("ServeEventsWithInterceptor: %v", err)
		}
		for range lines {
		}
	})
}
