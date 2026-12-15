package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/selfupdate"
	"github.com/warmdev/modex/internal/service"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/version"
)

const staleUpgradeLockAge = 10 * time.Minute

type upgradeDeps struct {
	UserHomeDir    func() (string, error)
	Executable     func() (string, error)
	TempDir        func() string
	InspectService func(home string) (string, service.RegistrationInfo, error)
	Check          func(ctx context.Context, opts selfupdate.CheckOptions) (selfupdate.CheckResult, error)
	Apply          func(ctx context.Context, opts selfupdate.ApplyOptions) (selfupdate.ApplyResult, error)
	ReadEndpoint   func(stateDir string) (supervisor.Endpoint, error)
	ControlHello   func(ep supervisor.Endpoint, hello supervisor.Hello, timeout time.Duration) (map[string]any, error)
	WaitReload     func(hostBinary, stateDir string, timeout time.Duration, out io.Writer) error
	Now            func() time.Time
}

func (d upgradeDeps) withDefaults() upgradeDeps {
	if d.UserHomeDir == nil {
		d.UserHomeDir = os.UserHomeDir
	}
	if d.Executable == nil {
		d.Executable = os.Executable
	}
	if d.TempDir == nil {
		d.TempDir = os.TempDir
	}
	if d.InspectService == nil {
		d.InspectService = service.InspectRegistration
	}
	if d.Check == nil {
		d.Check = selfupdate.Check
	}
	if d.Apply == nil {
		d.Apply = selfupdate.Apply
	}
	if d.ReadEndpoint == nil {
		d.ReadEndpoint = supervisor.ReadEndpoint
	}
	if d.ControlHello == nil {
		d.ControlHello = supervisor.ControlHello
	}
	if d.WaitReload == nil {
		d.WaitReload = defaultWaitHostReload
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return d
}

func defaultWaitHostReload(hostBinary, stateDir string, timeout time.Duration, out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout+10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, hostBinary, "--state-dir", stateDir, "--reload", "--wait", "--timeout", timeout.String())
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

func isPathUnderDir(path, root string) bool {
	if path == "" || root == "" {
		return false
	}
	pClean := filepath.Clean(path)
	rClean := filepath.Clean(root)
	if pClean == rClean {
		return true
	}
	rel, err := filepath.Rel(rClean, pClean)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveUpgradePaths(prefixFlag string, deps upgradeDeps) (installDir string, reg service.RegistrationInfo, home string, err error) {
	home, homeErr := deps.UserHomeDir()
	if homeErr == nil {
		home = strings.TrimSpace(home)
		if home != "" {
			_, reg, _ = deps.InspectService(home)
		}
	}
	if rawPrefix := strings.TrimSpace(prefixFlag); rawPrefix != "" {
		if !filepath.IsAbs(rawPrefix) {
			return "", reg, home, errors.New("--prefix must be an absolute path")
		}
		return filepath.Clean(rawPrefix), reg, home, nil
	}
	if bin := strings.TrimSpace(reg.Binary); bin != "" && filepath.IsAbs(bin) {
		return filepath.Clean(filepath.Dir(bin)), reg, home, nil
	}
	if exe, eerr := deps.Executable(); eerr == nil && strings.TrimSpace(exe) != "" {
		exe = strings.TrimSuffix(exe, " (deleted)")
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil && resolved != "" {
			exe = resolved
		}
		tmpRoot := strings.TrimSpace(deps.TempDir())
		exeDir := filepath.Clean(filepath.Dir(exe))
		if filepath.IsAbs(exeDir) && !isPathUnderDir(exeDir, tmpRoot) {
			hostName := "modex-host"
			if runtime.GOOS == "windows" {
				hostName = "modex-host.exe"
			}
			if info, serr := os.Stat(filepath.Join(exeDir, hostName)); serr == nil && info.Mode().IsRegular() {
				return exeDir, reg, home, nil
			}
		}
	}
	if home == "" {
		return "", reg, "", errors.New("cannot resolve user home directory; pass --prefix")
	}
	return filepath.Join(home, ".local", "bin"), reg, home, nil
}

func acquireUpgradeLock(installDir string, nowFn func() time.Time) (func(), error) {
	if err := os.MkdirAll(installDir, 0755); err != nil {
		return nil, fmt.Errorf("create install directory: %w", err)
	}
	lockPath := filepath.Join(installDir, ".modex-upgrade.lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "pid=%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		info, lerr := os.Lstat(lockPath)
		if lerr == nil && info.Mode()&os.ModeSymlink == 0 && nowFn().Sub(info.ModTime()) > staleUpgradeLockAge {
			_ = os.Remove(lockPath)
			continue
		}
		return nil, errors.New("another modex upgrade is already in progress")
	}
	return nil, errors.New("another modex upgrade is already in progress")
}

func isOfflineUpgradeDialError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "connection refused") || strings.Contains(lower, "actively refused")
}

type upgradeCLIResult struct {
	selfupdate.ApplyResult
	ReloadArmed     bool   `json:"reload_armed"`
	ReloadCompleted bool   `json:"reload_completed,omitempty"`
	ReloadNote      string `json:"reload_note,omitempty"`
}

func formatUpgradeCheckText(w io.Writer, r selfupdate.CheckResult) {
	fmt.Fprintf(w, "Modex CLI / Host update check\n")
	fmt.Fprintf(w, "  Installed: %s\n", r.CurrentVersion)
	if r.LatestVersion == "" {
		fmt.Fprintf(w, "  Latest:    unavailable for current OS/CPU\n")
		return
	}
	tagLabel := r.LatestVersion
	if r.Prerelease {
		tagLabel += " (pre-release)"
	}
	fmt.Fprintf(w, "  Latest:    %s\n", tagLabel)
	if r.UpdateAvailable {
		fmt.Fprintf(w, "  Status:    Update available (%s -> %s)\n", r.CurrentVersion, r.LatestVersion)
	} else {
		fmt.Fprintf(w, "  Status:    Up to date\n")
	}
	if r.ReleaseURL != "" {
		fmt.Fprintf(w, "  Release:   %s\n", r.ReleaseURL)
	}
}

func formatUpgradeApplyText(w io.Writer, r upgradeCLIResult) {
	if !r.Updated {
		fmt.Fprintf(w, "Modex is already up to date (%s).\n", r.TargetVersion)
		return
	}
	fmt.Fprintf(w, "Updated Modex in %s: %s -> %s\n", r.InstallDir, r.CurrentVersion, r.TargetVersion)
	if r.SHA256 != "" {
		fmt.Fprintf(w, "  SHA-256: %s (%s)\n", r.SHA256, r.AssetName)
	}
	if r.ReloadNote != "" {
		fmt.Fprintf(w, "  Service: %s\n", r.ReloadNote)
	}
}

func runUpgradeWithDeps(args []string, out io.Writer, rawDeps upgradeDeps) error {
	deps := rawDeps.withDefaults()
	if out == nil {
		out = os.Stdout
	}
	f := flag.NewFlagSet("modex upgrade", flag.ContinueOnError)
	f.SetOutput(out)
	checkOnly := f.Bool("check", false, "Check GitHub Releases without modifying installed binaries")
	targetVersion := f.String("version", "", "Install a specific release tag (e.g. v0.1.0-dev.94)")
	prefixFlag := f.String("prefix", "", "Destination binary directory containing modex and modex-host")
	reloadFlag := f.Bool("reload", true, "Automatically arm zero-downtime host reload when a supervisor is running")
	noReloadFlag := f.Bool("no-reload", false, "Skip automatic host reload after installing binaries")
	waitFlag := f.Bool("wait", false, "Wait for zero-downtime host reload to finish committing")
	timeoutFlag := f.Duration("timeout", 5*time.Minute, "Maximum wait duration when --wait is enabled")
	jsonOut := f.Bool("json", false, "Emit JSON report")
	forceFlag := f.Bool("force", false, "Reinstall even if installed version matches target release")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional arguments; use modex upgrade --help")
	}

	var seenReload, seenTimeout, seenNoReload bool
	f.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "reload":
			seenReload = true
		case "no-reload":
			seenNoReload = true
		case "timeout":
			seenTimeout = true
		}
	})
	if seenReload && seenNoReload && *reloadFlag && *noReloadFlag {
		return errors.New("cannot combine --reload and --no-reload")
	}
	wantReload := *reloadFlag && !*noReloadFlag
	if *checkOnly {
		if strings.TrimSpace(*targetVersion) != "" || *waitFlag || *noReloadFlag || seenTimeout || *forceFlag {
			return errors.New("--check cannot be combined with --version, --wait, --no-reload, --timeout, or --force")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		chk, err := deps.Check(ctx, selfupdate.CheckOptions{
			CurrentVersion: version.Version,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSONIndented(out, chk)
		}
		formatUpgradeCheckText(out, chk)
		return nil
	}
	if *waitFlag && !wantReload {
		return errors.New("--wait cannot be combined with --no-reload")
	}
	if seenTimeout && !*waitFlag {
		return errors.New("--timeout requires --wait")
	}
	if *waitFlag && *timeoutFlag < time.Second {
		return errors.New("--timeout must be at least 1s")
	}

	installDir, reg, home, err := resolveUpgradePaths(*prefixFlag, deps)
	if err != nil {
		return err
	}
	releaseLock, err := acquireUpgradeLock(installDir, deps.Now)
	if err != nil {
		return err
	}
	defer releaseLock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	applied, err := deps.Apply(ctx, selfupdate.ApplyOptions{
		CurrentVersion: version.Version,
		Version:        *targetVersion,
		InstallDir:     installDir,
		Force:          *forceFlag,
	})
	if err != nil {
		return err
	}

	res := upgradeCLIResult{ApplyResult: applied}
	if applied.Updated {
		if !wantReload {
			res.ReloadNote = "Skipped automatic reload (--no-reload). Run 'modex service reload' when ready."
		} else {
			stateDir := strings.TrimSpace(reg.State)
			if stateDir == "" && home != "" {
				stateDir = filepath.Join(home, ".local", "state", "modex-phone")
			}
			hostName := "modex-host"
			if runtime.GOOS == "windows" {
				hostName = "modex-host.exe"
			}
			installedHost := filepath.Join(installDir, hostName)
			if stateDir == "" {
				res.ReloadNote = "Supervisor state directory unknown; restart running services manually."
			} else if ep, epErr := deps.ReadEndpoint(stateDir); epErr != nil {
				if isOfflineUpgradeDialError(epErr) || errors.Is(epErr, os.ErrNotExist) {
					res.ReloadNote = "No running supervisor detected; updated binaries will be used on next start."
				} else {
					res.ReloadNote = "Could not inspect running supervisor (" + epErr.Error() + "); run 'modex service reload' when ready."
				}
			} else if *waitFlag {
				waitOut := out
				if *jsonOut {
					waitOut = io.Discard
				}
				if wErr := deps.WaitReload(installedHost, stateDir, *timeoutFlag, waitOut); wErr != nil {
					return fmt.Errorf("binaries updated in %s, but waiting for reload failed: %w", installDir, wErr)
				}
				res.ReloadArmed = true
				res.ReloadCompleted = true
				res.ReloadNote = "Zero-downtime host reload completed."
			} else if _, cErr := deps.ControlHello(ep, supervisor.Hello{Instance: ep.Instance + ":upgrade-control", Reload: true}, 10*time.Second); cErr != nil {
				msg := cErr.Error()
				switch {
				case isOfflineUpgradeDialError(cErr):
					res.ReloadNote = "No live supervisor listening; updated binaries will take effect on next start."
				case strings.Contains(strings.ToLower(msg), "reload already committing"):
					res.ReloadArmed = true
					res.ReloadNote = "Host reload is already committing replacement."
				case msg == "supervisor reload is unsupported" || msg == "another client is attached" || msg == "supervisor instance changed; do not reuse cursor":
					res.ReloadNote = "Running modex-host predates live reload; run a one-time 'modex service restart' when idle."
				default:
					res.ReloadNote = "Binaries updated, but automatic reload failed (" + msg + "). Run 'modex service reload'."
				}
			} else {
				res.ReloadArmed = true
				res.ReloadNote = "Host reload armed. Active turns will drain before swapping binaries."
			}
		}
	}

	if *jsonOut {
		return writeJSONIndented(out, res)
	}
	formatUpgradeApplyText(out, res)
	return nil
}

func runUpgrade(args []string, out io.Writer) error {
	return runUpgradeWithDeps(args, out, upgradeDeps{})
}
