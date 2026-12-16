package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/accounts"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/doctor"
)

const (
	hostDoctorTimeout    = 20 * time.Second
	hostDoctorRunTimeout = 15 * time.Second
)

// doctorGate enforces single-flight host/doctor execution so rapid taps fail fast without stacking probes.
type doctorGate chan struct{}

func newDoctorGate() doctorGate {
	return make(chan struct{}, 1)
}

func (g doctorGate) tryAcquire() (func(), bool) {
	if g == nil {
		return func() {}, true
	}
	select {
	case g <- struct{}{}:
		return func() { <-g }, true
	default:
		return nil, false
	}
}

type hostDoctorParams struct {
	NoNetwork bool `json:"no_network,omitempty"`
}

func decodeHostDoctorParams(raw json.RawMessage) (hostDoctorParams, error) {
	var p hostDoctorParams
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return p, nil
	}
	if trimmed[0] != '{' {
		return p, errors.New("host doctor params must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, errors.New("invalid host doctor parameters")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return p, errors.New("unexpected trailing data in host doctor parameters")
	}
	return p, nil
}

type hostDoctorConfig struct {
	StateDir    string
	Workspace   string
	CodexBin    string
	ClaudeBin   string
	OpenCodeBin string
	AgyBin      string
}

type hostDoctorDeps struct {
	Run        func(context.Context, doctor.Options, doctor.Deps) doctor.Report
	Executable func() (string, error)
	LookPath   accounts.LookPathFunc
	RunCommand accounts.CommandRunner
	Stat       func(string) (os.FileInfo, error)
	GOOS       string
}

func (d hostDoctorDeps) withDefaults() hostDoctorDeps {
	if d.Run == nil {
		d.Run = doctor.RunWithDeps
	}
	if d.Executable == nil {
		d.Executable = os.Executable
	}
	if d.LookPath == nil {
		d.LookPath = exec.LookPath
	}
	if d.RunCommand == nil {
		d.RunCommand = runDoctorProbeCommand
	}
	if d.Stat == nil {
		d.Stat = os.Stat
	}
	if d.GOOS == "" {
		d.GOOS = runtime.GOOS
	}
	return d
}

type boundedDoctorBuf struct {
	buf       bytes.Buffer
	remaining int
}

func (w *boundedDoctorBuf) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		if w.remaining > 0 {
			_, _ = w.buf.Write(p[:w.remaining])
			w.remaining = 0
		}
		return len(p), nil
	}
	w.remaining -= len(p)
	return w.buf.Write(p)
}

func runDoctorProbeCommand(
	ctx context.Context,
	binary string,
	args []string,
	env []string,
	dir string,
	maxBytes int,
) ([]byte, []byte, int, error) {
	if maxBytes <= 0 {
		maxBytes = 16 * 1024
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	var stdout, stderr boundedDoctorBuf
	stdout.remaining = maxBytes
	stderr.remaining = maxBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return stdout.buf.Bytes(), stderr.buf.Bytes(), exitCode, err
}

func sanitizeDoctorLine(s string) string {
	line, _, _ := strings.Cut(strings.ReplaceAll(strings.TrimSpace(s), "\r\n", "\n"), "\n")
	var b strings.Builder
	for _, r := range line {
		if r < 32 || r == 127 {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func resolveHostDoctorCLI(ctx context.Context, deps hostDoctorDeps) (hostBin string, cliExe string, cliVersion string) {
	if exe, err := deps.Executable(); err == nil {
		candidate := strings.TrimSuffix(strings.TrimSpace(exe), " (deleted)")
		if candidate != "" {
			if resolved, rErr := filepath.EvalSymlinks(candidate); rErr == nil && resolved != "" {
				candidate = resolved
			}
			if abs, aErr := filepath.Abs(candidate); aErr == nil && abs != "" {
				candidate = filepath.Clean(abs)
			}
			if info, sErr := deps.Stat(candidate); sErr == nil && !info.IsDir() {
				hostBin = candidate
			}
		}
	}

	cliName := "modex"
	if deps.GOOS == "windows" {
		cliName = "modex.exe"
	}
	probeCLIVersion := func(path string) (string, bool) {
		if path == "" {
			return "", false
		}
		vCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		stdout, _, exitCode, rErr := deps.RunCommand(vCtx, path, []string{"--version"}, os.Environ(), "", 16*1024)
		if rErr != nil || exitCode != 0 {
			return "", false
		}
		return sanitizeDoctorLine(string(stdout)), true
	}
	if hostBin != "" {
		sibling := filepath.Join(filepath.Dir(hostBin), cliName)
		if info, sErr := deps.Stat(sibling); sErr == nil && !info.IsDir() {
			if ver, ok := probeCLIVersion(sibling); ok {
				return hostBin, sibling, ver
			}
		}
	}
	if found, lErr := deps.LookPath(cliName); lErr == nil && strings.TrimSpace(found) != "" {
		cliExe = strings.TrimSpace(found)
	} else if deps.GOOS == "windows" {
		if found, lErr := deps.LookPath("modex"); lErr == nil && strings.TrimSpace(found) != "" {
			cliExe = strings.TrimSpace(found)
		}
	}
	if cliExe != "" {
		if ver, ok := probeCLIVersion(cliExe); ok {
			cliVersion = ver
		}
	}
	return hostBin, cliExe, cliVersion
}

func handleHostDoctorCommand(
	ctx context.Context,
	cfg hostDoctorConfig,
	gate doctorGate,
	cmd bridge.Command,
	rawDeps hostDoctorDeps,
) (any, error) {
	if cmd.Method != "host/doctor" {
		return nil, errors.New("unsupported host doctor command")
	}
	params, err := decodeHostDoctorParams(cmd.Params)
	if err != nil {
		return nil, err
	}
	release, ok := gate.tryAcquire()
	if !ok {
		return nil, errors.New("host doctor check is already in progress")
	}
	defer release()

	deps := rawDeps.withDefaults()
	opCtx, cancel := context.WithTimeout(ctx, hostDoctorTimeout)
	defer cancel()

	hostBin, cliExe, cliVersion := resolveHostDoctorCLI(opCtx, deps)
	opts := doctor.Options{
		StateDir:    strings.TrimSpace(cfg.StateDir),
		HostBinary:  hostBin,
		Workspace:   strings.TrimSpace(cfg.Workspace),
		CodexBin:    strings.TrimSpace(cfg.CodexBin),
		ClaudeBin:   strings.TrimSpace(cfg.ClaudeBin),
		OpenCodeBin: strings.TrimSpace(cfg.OpenCodeBin),
		AgyBin:      strings.TrimSpace(cfg.AgyBin),
		NoNetwork:   params.NoNetwork,
		Timeout:     hostDoctorRunTimeout,
	}

	var dDeps doctor.Deps
	resolvedExe := cliExe
	if resolvedExe == "" {
		resolvedExe = hostBin
	}
	if resolvedExe != "" {
		dDeps.Executable = func() (string, error) { return resolvedExe, nil }
	}
	if cliVersion != "" {
		dDeps.ModexVersion = func() string { return cliVersion }
	}

	return deps.Run(opCtx, opts, dDeps), nil
}
