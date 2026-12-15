package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/doctor"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/service"
)

func TestRunDoctorCLIJSONAndExitCodes(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	hostExe := filepath.Join(binDir, "modex-host")
	deps := doctor.Deps{
		GOOS:         "linux",
		GOARCH:       "amd64",
		HomeDir:      func() (string, error) { return tmp, nil },
		Getwd:        func() (string, error) { return tmp, nil },
		Executable:   func() (string, error) { return filepath.Join(binDir, "modex"), nil },
		ModexVersion: func() string { return "modex 0.1.0-dev.91 (d6feb7c)" },
		Env:          []string{"PATH=" + binDir},
		Now:          func() time.Time { return time.Unix(1700000000, 0) },
		Stat: func(p string) (os.FileInfo, error) {
			if p == stateDir || p == tmp {
				return os.Stat(stateDir)
			}
			if p == hostExe {
				return os.Stat(stateDir) // unused IsDir checked below if overwritten; custom nil below:
			}
			return nil, os.ErrNotExist
		},
		LookPath: func(file string) (string, error) {
			switch file {
			case "modex":
				return filepath.Join(binDir, "modex"), nil
			case "modex-host":
				return hostExe, nil
			default:
				return "", errors.New("missing")
			}
		},
		RunCommand: func(_ context.Context, binary string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			if filepath.Base(binary) == "modex-host" {
				return []byte("modex-host 0.1.0-dev.91 (d6feb7c)\n"), nil, 0, nil
			}
			return nil, nil, 1, errors.New("missing")
		},
		InspectService:     func(string) (string, service.RegistrationInfo, error) { return "", service.RegistrationInfo{}, os.ErrNotExist },
		ValidatePrivateDir: func(string, string) error { return nil },
		LoadRelayConfig:    func(string) (relayclient.Config, error) { return relayclient.Config{}, os.ErrNotExist },
		HTTPClient:         func(string) *http.Client { return http.DefaultClient },
		DialTimeout:        func(string, string, time.Duration) (net.Conn, error) { return nil, errors.New("refused") },
		DetectSSHPin:       func(string) string { return "" },
		InspectSSHKeys:     func(string, string, string) doctor.SSHKeysReport { return doctor.SSHKeysReport{} },
	}
	// Overwrite Stat so hostExe reports non-dir via actual file.
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostExe, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	deps.Stat = os.Lstat

	var out bytes.Buffer
	if err := runDoctorWithDeps([]string{"--json", "--no-network"}, &out, deps); err != nil {
		t.Fatalf("expected 0 exit when no fail checks, got %v out=%s", err, out.String())
	}
	var rep doctor.Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, out.String())
	}
	if rep.Summary.Failed != 0 || len(rep.Checks) != 6 || len(rep.Agents) != 4 {
		t.Fatalf("unexpected report shape: %+v", rep)
	}

	// Missing host binary triggers exit status 1.
	deps.LookPath = func(string) (string, error) { return "", errors.New("missing") }
	out.Reset()
	err := runDoctorWithDeps([]string{"--host-binary", filepath.Join(binDir, "missing-host"), "--no-network"}, &out, deps)
	var exitErr *cliExitError
	if !errors.As(err, &exitErr) || exitErr.code != 1 {
		t.Fatalf("expected cliExitError(1) when binaries fail, got err=%v", err)
	}

	if err := runDoctorWithDeps([]string{"extra-pos"}, &out, deps); err == nil {
		t.Fatal("expected error for unexpected positional argument")
	}
}
