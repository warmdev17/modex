package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/selfupdate"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/version"
)

const (
	hostUpdateCheckTimeout = 20 * time.Second
	hostUpdateApplyTimeout = 120 * time.Second
)

// upgradeGate enforces single-flight host upgrades and fails fast on duplicate concurrent requests.
type upgradeGate chan struct{}

func newUpgradeGate() upgradeGate {
	return make(chan struct{}, 1)
}

func (g upgradeGate) tryAcquire() (func(), bool) {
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

type hostUpdateApplyParams struct {
	Version string `json:"version,omitempty"`
	Reload  *bool  `json:"reload,omitempty"`
}

func decodeHostUpdateApplyParams(raw json.RawMessage) (hostUpdateApplyParams, error) {
	var p hostUpdateApplyParams
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return p, nil
	}
	if trimmed[0] != '{' {
		return p, errors.New("host update params must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, errors.New("invalid host update parameters")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return p, errors.New("unexpected trailing data in host update parameters")
	}
	v := strings.TrimSpace(p.Version)
	if v != "" {
		if !strings.HasPrefix(v, "v") {
			v = "v" + v
		}
		if !selfupdate.IsValidTag(v) {
			return p, errors.New("invalid target release version")
		}
		p.Version = v
	}
	return p, nil
}

func rejectNonEmptyObjectParams(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(trimmed, &obj) != nil || obj == nil {
		return errors.New("params must be an object")
	}
	if len(obj) > 0 {
		return errors.New("unknown parameter")
	}
	return nil
}

type hostUpdateApplyResponse struct {
	selfupdate.ApplyResult
	ReloadArmed bool   `json:"reload_armed"`
	ReloadNote  string `json:"reload_note,omitempty"`
}

type hostUpdateDeps struct {
	Check           func(ctx context.Context, opts selfupdate.CheckOptions) (selfupdate.CheckResult, error)
	Apply           func(ctx context.Context, opts selfupdate.ApplyOptions) (selfupdate.ApplyResult, error)
	ResolveDir      func() (string, error)
	ReloadSupported func() bool
	ReadEndpoint    func(stateDir string) (supervisor.Endpoint, error)
	ControlHello    func(ep supervisor.Endpoint, hello supervisor.Hello, timeout time.Duration) (map[string]any, error)
}

func (d hostUpdateDeps) withDefaults() hostUpdateDeps {
	if d.Check == nil {
		d.Check = selfupdate.Check
	}
	if d.Apply == nil {
		d.Apply = selfupdate.Apply
	}
	if d.ResolveDir == nil {
		d.ResolveDir = defaultHostInstallDir
	}
	if d.ReloadSupported == nil {
		d.ReloadSupported = reloadSupported
	}
	if d.ReadEndpoint == nil {
		d.ReadEndpoint = supervisor.ReadEndpoint
	}
	if d.ControlHello == nil {
		d.ControlHello = supervisor.ControlHello
	}
	return d
}

func defaultHostInstallDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	resolved, err := filepath.EvalSymlinks(exe)
	if err == nil && resolved != "" {
		exe = resolved
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		return "", err
	}
	return filepath.Clean(filepath.Dir(abs)), nil
}

func handleHostUpdateCommand(
	ctx context.Context,
	supervisorStateDir string,
	gate upgradeGate,
	cmd bridge.Command,
	rawDeps hostUpdateDeps,
) (any, error) {
	deps := rawDeps.withDefaults()
	stateDir := strings.TrimSpace(supervisorStateDir)

	switch cmd.Method {
	case "host/update/check":
		if err := rejectNonEmptyObjectParams(cmd.Params); err != nil {
			return nil, err
		}
		opCtx, cancel := context.WithTimeout(ctx, hostUpdateCheckTimeout)
		defer cancel()
		res, err := deps.Check(opCtx, selfupdate.CheckOptions{
			CurrentVersion: version.Version,
		})
		if err != nil {
			return nil, err
		}
		liveReload := false
		if deps.ReloadSupported() && stateDir != "" {
			if _, rerr := deps.ReadEndpoint(stateDir); rerr == nil {
				liveReload = true
			}
		}
		res.ReloadSupported = liveReload
		return res, nil

	case "host/update/apply":
		params, err := decodeHostUpdateApplyParams(cmd.Params)
		if err != nil {
			return nil, err
		}
		release, ok := gate.tryAcquire()
		if !ok {
			return nil, errors.New("host upgrade is already in progress")
		}
		defer release()

		installDir, err := deps.ResolveDir()
		if err != nil {
			return nil, err
		}
		wantReload := true
		if params.Reload != nil {
			wantReload = *params.Reload
		}

		opCtx, cancel := context.WithTimeout(ctx, hostUpdateApplyTimeout)
		defer cancel()
		applied, err := deps.Apply(opCtx, selfupdate.ApplyOptions{
			CurrentVersion: version.Version,
			Version:        params.Version,
			InstallDir:     installDir,
		})
		if err != nil {
			return nil, err
		}

		out := hostUpdateApplyResponse{ApplyResult: applied}
		if !applied.Updated {
			out.ReloadNote = "Host is already running this version."
			return out, nil
		}
		if !wantReload {
			out.ReloadNote = "Host binaries updated. Run 'modex service reload' or restart manually when ready."
			return out, nil
		}
		if !deps.ReloadSupported() || stateDir == "" {
			out.ReloadNote = "Host binaries updated. Restart the standalone host process to use the new version."
			return out, nil
		}
		ep, rerr := deps.ReadEndpoint(stateDir)
		if rerr != nil {
			out.ReloadNote = "Host binaries updated, but supervisor endpoint is unavailable. Run 'modex service reload' on the host."
			return out, nil
		}
		if _, ctrlErr := deps.ControlHello(ep, supervisor.Hello{Instance: ep.Instance + ":upgrade-control", Reload: true}, 10*time.Second); ctrlErr != nil {
			if strings.Contains(strings.ToLower(ctrlErr.Error()), "reload already committing") {
				out.ReloadArmed = true
				out.ReloadNote = "Host reload is already committing replacement."
				return out, nil
			}
			out.ReloadNote = "Host binaries updated, but automatic reload failed (" + ctrlErr.Error() + "). Run 'modex service reload' on the host."
			return out, nil
		}
		out.ReloadArmed = true
		out.ReloadNote = "Host reload armed. Waiting for active work before swapping binaries."
		return out, nil

	default:
		return nil, errors.New("unsupported host update command")
	}
}
