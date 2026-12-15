package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/accounts"
	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/service"
	"github.com/warmdev/modex/internal/version"
)

const DefaultCloudURL = "https://relay.modex.io.vn"

type Status string

const (
	StatusOK   Status = "ok"
	StatusWarn Status = "warn"
	StatusFail Status = "fail"
	StatusSkip Status = "skip"
)

type Check struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Name     string `json:"name"`
	Status   Status `json:"status"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail,omitempty"`
	Fix      string `json:"fix,omitempty"`
}

type AgentStatus struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Installed   bool   `json:"installed"`
	Ready       bool   `json:"ready"`
	AuthStatus  string `json:"auth_status"`
	AuthSummary string `json:"auth_summary,omitempty"`
	Version     string `json:"version,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Fix         string `json:"fix,omitempty"`
}

type Summary struct {
	Passed      int `json:"passed"`
	Warnings    int `json:"warnings"`
	Failed      int `json:"failed"`
	Skipped     int `json:"skipped"`
	ReadyAgents int `json:"ready_agents"`
	TotalAgents int `json:"total_agents"`
}

type Report struct {
	ModexVersion string        `json:"modex_version"`
	HostVersion  string        `json:"host_version,omitempty"`
	OS           string        `json:"os"`
	Arch         string        `json:"arch"`
	GeneratedAt  string        `json:"generated_at"`
	Summary      Summary       `json:"summary"`
	Checks       []Check       `json:"checks"`
	Agents       []AgentStatus `json:"agents"`
}

type SSHKeysReport struct {
	DirErr           error
	FileErr          error
	Missing          bool
	KeyCount         int
	WindowsAdminRule bool
	AdminKeysPath    string
	SSHDConfigPath   string
}

type AntigravityACPInfo struct {
	LoadSession  bool
	ListSessions bool
}

type Options struct {
	StateDir    string
	HostBinary  string
	RelayConfig string
	CloudURL    string
	Workspace   string
	CodexBin    string
	ClaudeBin   string
	OpenCodeBin string
	AgyBin      string
	NoNetwork   bool
	Timeout     time.Duration
}

type Deps struct {
	GOOS                string
	GOARCH              string
	HomeDir             func() (string, error)
	Getwd               func() (string, error)
	Executable          func() (string, error)
	ModexVersion        func() string
	Env                 []string
	LookPath            accounts.LookPathFunc
	RunCommand          accounts.CommandRunner
	Stat                func(string) (os.FileInfo, error)
	HTTPClient          func(tlsPin string) *http.Client
	DialTimeout         func(network, address string, timeout time.Duration) (net.Conn, error)
	DetectSSHPin        func(targetAddr string) string
	InspectSSHKeys      func(homeDir, goos, programData string) SSHKeysReport
	InspectService      func(home string) (string, service.RegistrationInfo, error)
	ValidatePrivateDir  func(dir, label string) error
	LoadRelayConfig     func(path string) (relayclient.Config, error)
	ProbeAntigravityACP func(ctx context.Context, binary, workspace string, env []string) (AntigravityACPInfo, error)
	Now                 func() time.Time
}

func (d Deps) withDefaults() Deps {
	if d.GOOS == "" {
		d.GOOS = runtime.GOOS
	}
	if d.GOARCH == "" {
		d.GOARCH = runtime.GOARCH
	}
	if d.HomeDir == nil {
		d.HomeDir = os.UserHomeDir
	}
	if d.Getwd == nil {
		d.Getwd = os.Getwd
	}
	if d.Executable == nil {
		d.Executable = os.Executable
	}
	if d.ModexVersion == nil {
		d.ModexVersion = func() string { return version.String("modex") }
	}
	if d.Env == nil {
		d.Env = os.Environ()
	}
	if d.LookPath == nil {
		d.LookPath = exec.LookPath
	}
	if d.RunCommand == nil {
		d.RunCommand = defaultCommandRunner
	}
	if d.Stat == nil {
		d.Stat = os.Lstat
	}
	if d.HTTPClient == nil {
		d.HTTPClient = relayclient.NewHTTPClient
	}
	if d.DialTimeout == nil {
		d.DialTimeout = net.DialTimeout
	}
	if d.DetectSSHPin == nil {
		d.DetectSSHPin = relayclient.DetectLocalSSHHostPin
	}
	if d.InspectSSHKeys == nil {
		d.InspectSSHKeys = defaultInspectSSHKeys
	}
	if d.InspectService == nil {
		d.InspectService = service.InspectRegistration
	}
	if d.ValidatePrivateDir == nil {
		d.ValidatePrivateDir = hoststate.ValidatePrivateDir
	}
	if d.LoadRelayConfig == nil {
		d.LoadRelayConfig = relayclient.LoadConfig
	}
	if d.ProbeAntigravityACP == nil {
		d.ProbeAntigravityACP = defaultProbeAntigravityACP
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return d
}

func defaultCommandRunner(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) ([]byte, []byte, int, error) {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	var stdout, stderr limitedBuf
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

func defaultProbeAntigravityACP(ctx context.Context, binary, workspace string, env []string) (AntigravityACPInfo, error) {
	c, err := acp.StartWithEnvironment(ctx, binary, workspace, env, nil, nil)
	if err != nil {
		return AntigravityACPInfo{}, err
	}
	info := c.Info()
	c.Close()
	return AntigravityACPInfo{
		LoadSession:  info.LoadSession,
		ListSessions: info.ListSessions,
	}, nil
}

type limitedBuf struct {
	buf       bytes.Buffer
	remaining int
}

func (w *limitedBuf) Write(p []byte) (int, error) {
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

func Run(ctx context.Context, opts Options) Report {
	return RunWithDeps(ctx, opts, Deps{})
}

func RunWithDeps(ctx context.Context, opts Options, rawDeps Deps) Report {
	deps := rawDeps.withDefaults()
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	home, _ := deps.HomeDir()
	modexExe, _ := deps.Executable()
	modexVer := sanitizeLine(deps.ModexVersion())

	regPath, reg, regErr := "", service.RegistrationInfo{}, error(nil)
	if home != "" {
		regPath, reg, regErr = deps.InspectService(home)
	} else {
		regErr = errors.New("home directory is unavailable")
	}

	hostPath, hostVer, binariesCheck := checkBinaries(runCtx, opts, deps, modexExe, modexVer, reg, regErr)
	stateDir, stateExists, stateCheck := checkStateDir(opts, deps, home, reg, regErr)
	serviceCheck := checkService(runCtx, deps, regPath, reg, regErr, stateDir, stateExists, hostPath, hostVer)
	relayCfg, relayCfgValid, relayCheck := checkCloudRelay(runCtx, opts, deps, stateDir)
	sshCheck := checkSSH(opts, deps, home, relayCfg, relayCfgValid)

	agents := probeAllAgents(runCtx, opts, deps, home)
	agentsCheck := summarizeAgentsCheck(agents)

	checks := []Check{binariesCheck, stateCheck, serviceCheck, sshCheck, relayCheck, agentsCheck}
	summary := buildSummary(checks, agents)

	return Report{
		ModexVersion: modexVer,
		HostVersion:  hostVer,
		OS:           deps.GOOS,
		Arch:         deps.GOARCH,
		GeneratedAt:  deps.Now().UTC().Format(time.RFC3339),
		Summary:      summary,
		Checks:       checks,
		Agents:       agents,
	}
}

func hostBinName(goos string) string {
	if goos == "windows" {
		return "modex-host.exe"
	}
	return "modex-host"
}

func installerFix(goos string) string {
	if goos == "windows" {
		return "Install matching binaries: irm https://modex.io.vn/install.ps1 | iex"
	}
	return "Install matching binaries: curl -fsSL https://modex.io.vn/install.sh | sh"
}

func checkBinaries(
	ctx context.Context,
	opts Options,
	deps Deps,
	modexExe, modexVer string,
	reg service.RegistrationInfo,
	regErr error,
) (string, string, Check) {
	cliName := "modex"
	if deps.GOOS == "windows" {
		cliName = "modex.exe"
	}
	_, cliLookupErr := deps.LookPath(cliName)
	if cliLookupErr != nil && deps.GOOS == "windows" {
		_, cliLookupErr = deps.LookPath("modex")
	}
	onPath := cliLookupErr == nil

	hostName := hostBinName(deps.GOOS)
	hostPath := resolveHostBinary(opts, deps, modexExe, hostName, reg, regErr)
	if hostPath == "" {
		return "", "", Check{
			ID:       "binaries",
			Category: "host",
			Name:     "Modex binaries",
			Status:   StatusFail,
			Summary:  hostName + " executable not found",
			Detail:   fmt.Sprintf("modex=%s", fallbackStr(modexExe, cliName)),
			Fix:      installerFix(deps.GOOS),
		}
	}

	pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	stdout, stderr, exitCode, err := deps.RunCommand(pctx, hostPath, []string{"--version"}, deps.Env, "", 16*1024)
	hostVer := sanitizeLine(string(stdout))
	if err != nil || exitCode != 0 || hostVer == "" {
		detail := sanitizeLine(string(stderr))
		if detail == "" && err != nil {
			detail = sanitizeLine(err.Error())
		}
		return hostPath, hostVer, Check{
			ID:       "binaries",
			Category: "host",
			Name:     "Modex binaries",
			Status:   StatusFail,
			Summary:  hostName + " failed --version check",
			Detail:   joinNonEmpty(hostPath, detail),
			Fix:      installerFix(deps.GOOS),
		}
	}

	if !versionsMatch(modexVer, hostVer) {
		return hostPath, hostVer, Check{
			ID:       "binaries",
			Category: "host",
			Name:     "Modex binaries",
			Status:   StatusWarn,
			Summary:  "modex and modex-host versions differ",
			Detail:   fmt.Sprintf("%s vs %s (%s)", modexVer, hostVer, hostPath),
			Fix:      installerFix(deps.GOOS) + " (and run 'modex service reload' if a service is running)",
		}
	}

	if !onPath {
		binDir := filepath.Dir(hostPath)
		fix := fmt.Sprintf("Add %s to your PATH", binDir)
		if deps.GOOS == "windows" {
			fix = fmt.Sprintf(`Add %s to your User PATH (scripts\install.ps1 does this automatically)`, binDir)
		}
		return hostPath, hostVer, Check{
			ID:       "binaries",
			Category: "host",
			Name:     "Modex binaries",
			Status:   StatusWarn,
			Summary:  "Binaries match, but modex is not on PATH",
			Detail:   fmt.Sprintf("%s · %s", hostVer, hostPath),
			Fix:      fix,
		}
	}

	return hostPath, hostVer, Check{
		ID:       "binaries",
		Category: "host",
		Name:     "Modex binaries",
		Status:   StatusOK,
		Summary:  "modex and modex-host match",
		Detail:   fmt.Sprintf("%s · %s", hostVer, hostPath),
	}
}

func resolveHostBinary(opts Options, deps Deps, modexExe, hostName string, reg service.RegistrationInfo, regErr error) string {
	tryPath := func(candidate string) string {
		c := strings.TrimSpace(candidate)
		if c == "" {
			return ""
		}
		if strings.ContainsAny(c, `/\`) {
			if info, err := deps.Stat(c); err == nil && !info.IsDir() {
				return c
			}
			return ""
		}
		if p, err := deps.LookPath(c); err == nil {
			return p
		}
		return ""
	}
	if strings.TrimSpace(opts.HostBinary) != "" {
		return tryPath(opts.HostBinary)
	}
	if regErr == nil && reg.Binary != "" {
		if resolved := tryPath(reg.Binary); resolved != "" {
			return resolved
		}
	}
	if modexExe != "" {
		sibling := filepath.Join(filepath.Dir(modexExe), hostName)
		if resolved := tryPath(sibling); resolved != "" {
			return resolved
		}
	}
	if p, err := deps.LookPath(hostName); err == nil {
		return p
	}
	return ""
}

func absOptionPath(deps Deps, raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	if deps.Getwd != nil {
		if cwd, err := deps.Getwd(); err == nil && strings.TrimSpace(cwd) != "" {
			return filepath.Clean(filepath.Join(cwd, p))
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

func checkStateDir(
	opts Options,
	deps Deps,
	home string,
	reg service.RegistrationInfo,
	regErr error,
) (string, bool, Check) {
	stateDir := absOptionPath(deps, opts.StateDir)
	if stateDir == "" && regErr == nil && strings.TrimSpace(reg.State) != "" {
		stateDir = strings.TrimSpace(reg.State)
	}
	if stateDir == "" && home != "" {
		stateDir = filepath.Join(home, ".local", "state", "modex-phone")
	}
	if stateDir == "" {
		return "", false, Check{
			ID:       "state_dir",
			Category: "host",
			Name:     "Private state directory",
			Status:   StatusWarn,
			Summary:  "Could not determine state directory",
			Fix:      "Pass --state-dir <path> or run 'modex service install --workspace <dir>'.",
		}
	}

	_, err := deps.Stat(stateDir)
	if err != nil {
		if os.IsNotExist(err) {
			return stateDir, false, Check{
				ID:       "state_dir",
				Category: "host",
				Name:     "Private state directory",
				Status:   StatusWarn,
				Summary:  "State directory has not been created yet",
				Detail:   stateDir,
				Fix:      "Run 'modex service install --workspace <absolute-project>' or 'modex-host --login'.",
			}
		}
		return stateDir, false, Check{
			ID:       "state_dir",
			Category: "host",
			Name:     "Private state directory",
			Status:   StatusFail,
			Summary:  "State directory cannot be inspected",
			Detail:   fmt.Sprintf("%s: %s", stateDir, sanitizeLine(err.Error())),
			Fix:      statePermFix(deps.GOOS, stateDir),
		}
	}

	if err := deps.ValidatePrivateDir(stateDir, "state directory"); err != nil {
		return stateDir, true, Check{
			ID:       "state_dir",
			Category: "host",
			Name:     "Private state directory",
			Status:   StatusFail,
			Summary:  "State directory permissions or ownership are unsafe",
			Detail:   fmt.Sprintf("%s: %s", stateDir, sanitizeLine(err.Error())),
			Fix:      statePermFix(deps.GOOS, stateDir),
		}
	}

	return stateDir, true, Check{
		ID:       "state_dir",
		Category: "host",
		Name:     "Private state directory",
		Status:   StatusOK,
		Summary:  "Private owner-only state directory verified",
		Detail:   stateDir,
	}
}

func statePermFix(goos, stateDir string) string {
	if goos == "windows" {
		return fmt.Sprintf("Restrict ACLs on %s to current user and SYSTEM (or choose a fresh --state-dir).", stateDir)
	}
	return fmt.Sprintf("Run: chmod 700 %q (and ensure parent directory is not a symlink)", stateDir)
}

type reloadStatusJSON struct {
	Draining       bool   `json:"draining"`
	Committing     bool   `json:"committing"`
	Active         int    `json:"active"`
	RunningVersion string `json:"running_version"`
	Version        string `json:"version"`
	LastError      string `json:"last_error"`
}

func supRunningVersion(s reloadStatusJSON) string {
	if v := sanitizeLine(s.RunningVersion); v != "" {
		return v
	}
	return sanitizeLine(s.Version)
}

func querySupervisorReloadStatus(ctx context.Context, deps Deps, hostPath, stateDir string) (reloadStatusJSON, bool) {
	if hostPath == "" || stateDir == "" {
		return reloadStatusJSON{}, false
	}
	pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	stdout, _, exitCode, err := deps.RunCommand(pctx, hostPath, []string{"--state-dir", stateDir, "--reload-status"}, deps.Env, "", 32*1024)
	if err != nil || exitCode != 0 {
		return reloadStatusJSON{}, false
	}
	lines := strings.Split(strings.ReplaceAll(string(stdout), "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
			var parsed reloadStatusJSON
			if json.Unmarshal([]byte(line), &parsed) == nil {
				return parsed, true
			}
		}
	}
	return reloadStatusJSON{}, false
}

func checkServiceManagerActive(ctx context.Context, deps Deps) (known bool, active bool) {
	pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	switch deps.GOOS {
	case "linux":
		out, _, code, err := deps.RunCommand(pctx, "systemctl", []string{"--user", "show", service.Name + ".service", "--property=ActiveState", "--value"}, deps.Env, "", 4096)
		if err != nil && code == -1 {
			return false, false
		}
		return true, strings.EqualFold(strings.TrimSpace(string(out)), "active")
	case "darwin":
		target := fmt.Sprintf("gui/%d/%s", os.Getuid(), service.Name)
		_, _, code, err := deps.RunCommand(pctx, "launchctl", []string{"print", target}, deps.Env, "", 16*1024)
		if err != nil && code == -1 {
			return false, false
		}
		return true, err == nil && code == 0
	case "windows":
		out, _, code, err := deps.RunCommand(pctx, "schtasks.exe", []string{"/Query", "/TN", service.WindowsTaskName, "/FO", "CSV", "/NH"}, deps.Env, "", 8192)
		if err != nil && code == -1 {
			return false, false
		}
		lower := strings.ToLower(string(out))
		return true, code == 0 && (strings.Contains(lower, `,"running"`) || strings.HasSuffix(strings.TrimSpace(lower), `,"running"`))
	default:
		return false, false
	}
}

func checkService(
	ctx context.Context,
	deps Deps,
	regPath string,
	reg service.RegistrationInfo,
	regErr error,
	stateDir string,
	stateExists bool,
	hostPath string,
	hostVer string,
) Check {
	var supStatus reloadStatusJSON
	supOK := false
	if stateExists {
		supStatus, supOK = querySupervisorReloadStatus(ctx, deps, hostPath, stateDir)
	}

	if regErr != nil {
		if os.IsNotExist(regErr) {
			if supOK {
				runningVer := supRunningVersion(supStatus)
				detail := joinNonEmpty(stateDir, runningVer)
				if supStatus.Draining || supStatus.Committing {
					return Check{
						ID:       "service",
						Category: "host",
						Name:     "Background host service",
						Status:   StatusWarn,
						Summary:  fmt.Sprintf("Standalone supervisor is active (reload drain in progress, %d active item(s))", supStatus.Active),
						Detail:   detail,
						Fix:      fmt.Sprintf("Run '%s --state-dir %s --reload-status' to inspect progress or '--cancel-reload' to abort pre-commit.", hostBinName(deps.GOOS), stateDir),
					}
				}
				if !versionsMatch(hostVer, runningVer) {
					return Check{
						ID:       "service",
						Category: "host",
						Name:     "Background host service",
						Status:   StatusWarn,
						Summary:  "Standalone supervisor is running an older modex-host binary",
						Detail:   fmt.Sprintf("running=%s, installed=%s (%s)", runningVer, hostVer, stateDir),
						Fix:      fmt.Sprintf("Run '%s --state-dir %s --reload' when idle to hot-swap cleanly.", hostBinName(deps.GOOS), stateDir),
					}
				}
				return Check{
					ID:       "service",
					Category: "host",
					Name:     "Background host service",
					Status:   StatusOK,
					Summary:  "Standalone supervisor is running (no OS service registered)",
					Detail:   detail,
					Fix:      "Optional: register auto-start via 'modex service install --workspace <absolute-project>'.",
				}
			}
			return Check{
				ID:       "service",
				Category: "host",
				Name:     "Background host service",
				Status:   StatusWarn,
				Summary:  "Background service is not installed",
				Detail:   regPath,
				Fix:      "Run 'modex service install --workspace <absolute-project> && modex service start'.",
			}
		}
		return Check{
			ID:       "service",
			Category: "host",
			Name:     "Background host service",
			Status:   StatusFail,
			Summary:  "Service registration failed validation",
			Detail:   joinNonEmpty(regPath, sanitizeLine(regErr.Error())),
			Fix:      "Inspect service registration permissions or reinstall cleanly with 'modex service install'.",
		}
	}

	mgrKnown, mgrActive := checkServiceManagerActive(ctx, deps)
	if supOK {
		runningVer := supRunningVersion(supStatus)
		if supStatus.Draining || supStatus.Committing {
			return Check{
				ID:       "service",
				Category: "host",
				Name:     "Background host service",
				Status:   StatusWarn,
				Summary:  fmt.Sprintf("Service is active (reload drain in progress, %d active item(s))", supStatus.Active),
				Detail:   joinNonEmpty(regPath, runningVer),
				Fix:      "Run 'modex service reload --status' to inspect progress or '--cancel' to abort pre-commit.",
			}
		}
		if !versionsMatch(hostVer, runningVer) {
			return Check{
				ID:       "service",
				Category: "host",
				Name:     "Background host service",
				Status:   StatusWarn,
				Summary:  "Running supervisor version lags behind installed modex-host",
				Detail:   fmt.Sprintf("running=%s, installed=%s (%s)", runningVer, hostVer, regPath),
				Fix:      "Run 'modex service reload' to hot-swap cleanly without dropping active turns.",
			}
		}
		return Check{
			ID:       "service",
			Category: "host",
			Name:     "Background host service",
			Status:   StatusOK,
			Summary:  "Service is active and supervisor is responsive",
			Detail:   joinNonEmpty(regPath, runningVer),
		}
	}

	if mgrKnown && !mgrActive {
		return Check{
			ID:       "service",
			Category: "host",
			Name:     "Background host service",
			Status:   StatusWarn,
			Summary:  "Service is installed but not running",
			Detail:   regPath,
			Fix:      "Run 'modex service start' (and check 'modex service status' if it fails).",
		}
	}

	return Check{
		ID:       "service",
		Category: "host",
		Name:     "Background host service",
		Status:   StatusWarn,
		Summary:  "Service registered, but supervisor control endpoint did not respond",
		Detail:   joinNonEmpty(regPath, stateDir),
		Fix:      "Run 'modex service status' to inspect logs or start the service with 'modex service start'.",
	}
}

func checkCloudRelay(ctx context.Context, opts Options, deps Deps, stateDir string) (relayclient.Config, bool, Check) {
	relayPath := absOptionPath(deps, opts.RelayConfig)
	explicit := relayPath != ""
	if relayPath == "" && stateDir != "" {
		relayPath = filepath.Join(stateDir, "relay.json")
	}

	var cfg relayclient.Config
	var cfgValid bool
	if relayPath != "" {
		_, stErr := deps.Stat(relayPath)
		if stErr != nil {
			if os.IsNotExist(stErr) && !explicit {
				return checkUnlinkedCloudRelay(ctx, opts, deps)
			}
			return relayclient.Config{}, false, Check{
				ID:       "cloud_relay",
				Category: "network",
				Name:     "Modex Cloud Relay",
				Status:   StatusFail,
				Summary:  "Cloud relay config file cannot be opened",
				Detail:   fmt.Sprintf("%s: %s", relayPath, sanitizeLine(stErr.Error())),
				Fix:      "Pass an existing --relay-config or run 'modex-host --login' to create one.",
			}
		}
		loaded, loadErr := deps.LoadRelayConfig(relayPath)
		if loadErr != nil {
			return relayclient.Config{}, false, Check{
				ID:       "cloud_relay",
				Category: "network",
				Name:     "Modex Cloud Relay",
				Status:   StatusFail,
				Summary:  "Cloud relay config is invalid or has unsafe permissions",
				Detail:   fmt.Sprintf("%s: %s", relayPath, sanitizeLine(loadErr.Error())),
				Fix:      "Fix file permissions (0600 / private NTFS ACL) or re-run 'modex-host --login'.",
			}
		}
		cfg = loaded
		cfgValid = true
	}

	targetURL := strings.TrimRight(strings.TrimSpace(opts.CloudURL), "/")
	if targetURL == "" {
		targetURL = cfg.ControlURL
	}
	if opts.NoNetwork {
		return cfg, cfgValid, Check{
			ID:       "cloud_relay",
			Category: "network",
			Name:     "Modex Cloud Relay",
			Status:   StatusOK,
			Summary:  "Relay config verified (network ping skipped by --no-network)",
			Detail:   fmt.Sprintf("%s · host=%s -> %s", targetURL, fallbackStr(cfg.HostName, cfg.HostID), cfg.TargetAddr),
		}
	}

	tlsPin := ""
	if cfgValid && (strings.TrimSpace(opts.CloudURL) == "" || targetURL == cfg.ControlURL) {
		tlsPin = cfg.TLSPin
	}
	statusCode, rttMs, pingErr := pingRelay(ctx, deps, targetURL, tlsPin)
	if pingErr != nil || statusCode != http.StatusOK {
		detail := fmt.Sprintf("%s · HTTP %d", targetURL, statusCode)
		if pingErr != nil {
			detail = fmt.Sprintf("%s · %s", targetURL, sanitizeLine(pingErr.Error()))
		}
		return cfg, cfgValid, Check{
			ID:       "cloud_relay",
			Category: "network",
			Name:     "Modex Cloud Relay",
			Status:   StatusWarn,
			Summary:  "Relay configured, but /v1/ping is unreachable",
			Detail:   detail,
			Fix:      "Verify HTTPS connectivity, firewall rules, or TLS pin; re-run 'modex-host --login' if URL changed.",
		}
	}

	return cfg, cfgValid, Check{
		ID:       "cloud_relay",
		Category: "network",
		Name:     "Modex Cloud Relay",
		Status:   StatusOK,
		Summary:  "Cloud Relay configured and reachable",
		Detail:   fmt.Sprintf("%s · host=%s -> %s · /v1/ping 200 OK (%dms)", targetURL, fallbackStr(cfg.HostName, cfg.HostID), cfg.TargetAddr, rttMs),
	}
}

func checkUnlinkedCloudRelay(ctx context.Context, opts Options, deps Deps) (relayclient.Config, bool, Check) {
	explicitURL := strings.TrimRight(strings.TrimSpace(opts.CloudURL), "/")
	envURL := ""
	for _, entry := range deps.Env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == "MODEX_CLOUD_URL" {
			envURL = strings.TrimRight(strings.TrimSpace(v), "/")
			break
		}
	}
	pingURL := explicitURL
	if pingURL == "" {
		pingURL = envURL
	}
	if pingURL == "" {
		pingURL = DefaultCloudURL
	}

	if opts.NoNetwork {
		return relayclient.Config{}, false, Check{
			ID:       "cloud_relay",
			Category: "network",
			Name:     "Modex Cloud Relay",
			Status:   StatusSkip,
			Summary:  "Not linked (Direct SSH works standalone; network check skipped)",
			Fix:      "Optional: run 'modex-host --login' to connect via " + pingURL,
		}
	}

	statusCode, rttMs, pingErr := pingRelay(ctx, deps, pingURL, "")
	if pingErr != nil || statusCode != http.StatusOK {
		if explicitURL != "" {
			detail := fmt.Sprintf("%s · HTTP %d", pingURL, statusCode)
			if pingErr != nil {
				detail = fmt.Sprintf("%s · %s", pingURL, sanitizeLine(pingErr.Error()))
			}
			return relayclient.Config{}, false, Check{
				ID:       "cloud_relay",
				Category: "network",
				Name:     "Modex Cloud Relay",
				Status:   StatusWarn,
				Summary:  "Explicit --cloud-url is unreachable",
				Detail:   detail,
				Fix:      "Check network connectivity and --cloud-url value.",
			}
		}
		return relayclient.Config{}, false, Check{
			ID:       "cloud_relay",
			Category: "network",
			Name:     "Modex Cloud Relay",
			Status:   StatusSkip,
			Summary:  "Not linked (Direct SSH works standalone)",
			Fix:      "Optional: run 'modex-host --login' when online to link free Community Relay " + pingURL,
		}
	}

	return relayclient.Config{}, false, Check{
		ID:       "cloud_relay",
		Category: "network",
		Name:     "Modex Cloud Relay",
		Status:   StatusSkip,
		Summary:  fmt.Sprintf("Not linked (Direct SSH works standalone; %s reachable in %dms)", pingURL, rttMs),
		Fix:      "Optional: run 'modex-host --login' for mobile-network relay and FCM push.",
	}
}

func pingRelay(ctx context.Context, deps Deps, baseURL, tlsPin string) (int, int64, error) {
	pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/ping", nil)
	if err != nil {
		return 0, 0, err
	}
	client := deps.HTTPClient(tlsPin)
	if client != nil {
		defer client.CloseIdleConnections()
	}
	start := deps.Now()
	resp, err := client.Do(req)
	elapsed := deps.Now().Sub(start).Milliseconds()
	if err != nil {
		return 0, elapsed, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode, elapsed, nil
}

func checkSSH(opts Options, deps Deps, home string, relayCfg relayclient.Config, relayValid bool) Check {
	targetAddr := "127.0.0.1:22"
	if relayValid && relayCfg.TargetAddr != "" {
		targetAddr = relayCfg.TargetAddr
	}
	conn, dialErr := deps.DialTimeout("tcp", targetAddr, 1500*time.Millisecond)
	if conn != nil {
		_ = conn.Close()
	}

	var keysRep SSHKeysReport
	if home != "" {
		programData := ""
		for _, e := range deps.Env {
			if k, v, ok := strings.Cut(e, "="); ok && strings.EqualFold(k, "ProgramData") {
				programData = v
				break
			}
		}
		keysRep = deps.InspectSSHKeys(home, deps.GOOS, programData)
	}

	if keysRep.DirErr != nil || keysRep.FileErr != nil {
		errMsg := ""
		if keysRep.DirErr != nil {
			errMsg = sanitizeLine(keysRep.DirErr.Error())
		} else {
			errMsg = sanitizeLine(keysRep.FileErr.Error())
		}
		fix := "Run: chmod 700 ~/.ssh && chmod 600 ~/.ssh/authorized_keys"
		if deps.GOOS == "windows" {
			fix = `Ensure %USERPROFILE%\.ssh and authorized_keys are regular directories/files owned by your user with private ACLs.`
		}
		return Check{
			ID:       "ssh",
			Category: "network",
			Name:     "Local SSH server & keys",
			Status:   StatusFail,
			Summary:  "SSH authorized_keys directory or file failed safety verification",
			Detail:   errMsg,
			Fix:      fix,
		}
	}

	if dialErr != nil {
		fix := "Start OpenSSH server (Linux: 'sudo systemctl enable --now ssh' or 'sshd')"
		switch deps.GOOS {
		case "darwin":
			fix = "Enable Remote Login in System Settings -> General -> Sharing -> Remote Login."
		case "windows":
			fix = "Install and start Windows OpenSSH Server (Add-WindowsCapability OpenSSH.Server~~~~0.0.1.0; Start-Service sshd; Set-Service sshd -StartupType Automatic)."
		}
		return Check{
			ID:       "ssh",
			Category: "network",
			Name:     "Local SSH server & keys",
			Status:   StatusWarn,
			Summary:  fmt.Sprintf("Local SSH server is not listening on %s", targetAddr),
			Detail:   fmt.Sprintf("%s · authorized_keys=%d", sanitizeLine(dialErr.Error()), keysRep.KeyCount),
			Fix:      fix,
		}
	}

	pin := deps.DetectSSHPin(targetAddr)
	if pin == "" {
		fix := "Verify SSH host public keys exist in /etc/ssh/ssh_host_*_key.pub."
		if deps.GOOS == "windows" {
			fix = `Start sshd once to generate host keys in %PROGRAMDATA%\ssh\ssh_host_*_key.pub.`
		}
		return Check{
			ID:       "ssh",
			Category: "network",
			Name:     "Local SSH server & keys",
			Status:   StatusWarn,
			Summary:  fmt.Sprintf("SSH listening on %s, but host key fingerprint was not readable", targetAddr),
			Detail:   fmt.Sprintf("authorized_keys=%d", keysRep.KeyCount),
			Fix:      fix,
		}
	}

	detail := fmt.Sprintf("%s · pin=%s · authorized_keys=%d", targetAddr, pin, keysRep.KeyCount)
	if keysRep.WindowsAdminRule && keysRep.AdminKeysPath != "" {
		detail += fmt.Sprintf(" · Note: %s enables Match Group administrators -> %s (handled automatically by modex-host --login from an Admin shell)", keysRep.SSHDConfigPath, keysRep.AdminKeysPath)
	}
	fix := ""
	if keysRep.KeyCount == 0 && !relayValid && !keysRep.WindowsAdminRule {
		fix = "No keys in authorized_keys yet; add your Modex mobile SSH public key or run 'modex-host --login' to sync keys automatically."
	}

	return Check{
		ID:       "ssh",
		Category: "network",
		Name:     "Local SSH server & keys",
		Status:   StatusOK,
		Summary:  "Local SSH server listening and host key verified",
		Detail:   detail,
		Fix:      fix,
	}
}

func probeAllAgents(ctx context.Context, opts Options, deps Deps, home string) []AgentStatus {
	agents := make([]AgentStatus, 4)
	var wg sync.WaitGroup
	wg.Add(4)
	go func() { defer wg.Done(); agents[0] = probeCodexAgent(ctx, opts, deps) }()
	go func() { defer wg.Done(); agents[1] = probeClaudeAgent(ctx, opts, deps) }()
	go func() { defer wg.Done(); agents[2] = probeOpenCodeAgent(ctx, opts, deps) }()
	go func() { defer wg.Done(); agents[3] = probeAntigravityAgent(ctx, opts, deps, home) }()
	wg.Wait()
	return agents
}

func probeBinaryVersion(ctx context.Context, deps Deps, resolvedPath string, args ...string) string {
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	stdout, stderr, exitCode, err := deps.RunCommand(pctx, resolvedPath, args, deps.Env, "", 8*1024)
	if err != nil || exitCode != 0 {
		return ""
	}
	if s := sanitizeLine(string(stdout)); s != "" {
		return s
	}
	return sanitizeLine(string(stderr))
}

func probeCodexAgent(ctx context.Context, opts Options, deps Deps) AgentStatus {
	bin := fallbackStr(strings.TrimSpace(opts.CodexBin), "codex")
	path, err := deps.LookPath(bin)
	ver := ""
	if err == nil {
		ver = probeBinaryVersion(ctx, deps, path, "--version")
	}
	res := accounts.ProbeCodex(ctx, bin, deps.Env, deps.LookPath, deps.RunCommand)
	fix := ""
	if !res.Ready {
		if !res.Installed {
			fix = "Install Codex CLI ('codex') and sign in with 'codex login' (or configure OPENAI_API_KEY)."
		} else {
			fix = "Run 'codex login' on the host (or select Device Code inside Modex Android)."
		}
	}
	return AgentStatus{
		ID:          "codex",
		Label:       "Codex",
		Installed:   res.Installed,
		Ready:       res.Ready,
		AuthStatus:  res.AuthStatus,
		AuthSummary: res.AuthSummary,
		Version:     ver,
		Reason:      res.Reason,
		Fix:         fix,
	}
}

func probeClaudeAgent(ctx context.Context, opts Options, deps Deps) AgentStatus {
	bin := fallbackStr(strings.TrimSpace(opts.ClaudeBin), "claude")
	path, err := deps.LookPath(bin)
	ver := ""
	if err == nil {
		ver = probeBinaryVersion(ctx, deps, path, "--version")
	}
	res := accounts.ProbeClaude(ctx, bin, deps.Env, deps.LookPath, deps.RunCommand)
	fix := ""
	if !res.Ready {
		if !res.Installed {
			fix = "Install Claude Code CLI ('claude') and run 'claude auth login' (or set ANTHROPIC_API_KEY)."
		} else {
			fix = "Run 'claude auth login' on the host (or sign in from Modex Android Agents)."
		}
	}
	return AgentStatus{
		ID:          "claude",
		Label:       "Claude Code",
		Installed:   res.Installed,
		Ready:       res.Ready,
		AuthStatus:  res.AuthStatus,
		AuthSummary: res.AuthSummary,
		Version:     ver,
		Reason:      res.Reason,
		Fix:         fix,
	}
}

func probeOpenCodeAgent(ctx context.Context, opts Options, deps Deps) AgentStatus {
	bin := fallbackStr(strings.TrimSpace(opts.OpenCodeBin), "opencode")
	path, err := deps.LookPath(bin)
	if err != nil {
		return AgentStatus{
			ID:         "opencode",
			Label:      "OpenCode",
			Installed:  false,
			Ready:      false,
			AuthStatus: "unavailable",
			Reason:     "Install OpenCode 2.4+ ('opencode') and configure a provider via 'opencode auth login'.",
			Fix:        "Install OpenCode 2.4+ and run 'opencode auth login'.",
		}
	}

	rawVer := probeBinaryVersion(ctx, deps, path, "--version")
	parsedVer := extractSemverToken(rawVer)
	if parsedVer == "" {
		return AgentStatus{
			ID:         "opencode",
			Label:      "OpenCode",
			Installed:  true,
			Ready:      false,
			AuthStatus: "unknown",
			Version:    rawVer,
			Reason:     "Could not determine OpenCode version.",
			Fix:        "Verify 'opencode --version' reports 2.4 or newer in the 2.x series.",
		}
	}
	if !opencode.CompatibleVersion(parsedVer) {
		return AgentStatus{
			ID:         "opencode",
			Label:      "OpenCode",
			Installed:  true,
			Ready:      false,
			AuthStatus: "incompatible",
			Version:    rawVer,
			Reason:     "OpenCode 2.4 or newer in the 2.x series is required.",
			Fix:        "Upgrade OpenCode to v2.4+ (2.x).",
		}
	}

	creds, _, credErr := accounts.ListOpenCodeCredentials(ctx, bin, deps.Env, deps.LookPath, deps.RunCommand)
	if len(creds) == 0 {
		reason := "Configure an OpenCode provider credential ('opencode auth login') or API key env var."
		if credErr != nil {
			reason = "OpenCode credential probe failed; run 'opencode auth list' on the host."
		}
		return AgentStatus{
			ID:         "opencode",
			Label:      "OpenCode",
			Installed:  true,
			Ready:      false,
			AuthStatus: "signed_out",
			Version:    rawVer,
			Reason:     reason,
			Fix:        "Run 'opencode auth login' (or configure a provider API key environment variable).",
		}
	}

	return AgentStatus{
		ID:          "opencode",
		Label:       "OpenCode",
		Installed:   true,
		Ready:       true,
		AuthStatus:  "authenticated",
		AuthSummary: fmt.Sprintf("%d credential(s)", len(creds)),
		Version:     rawVer,
	}
}

func probeAntigravityAgent(ctx context.Context, opts Options, deps Deps, home string) AgentStatus {
	bin := fallbackStr(strings.TrimSpace(opts.AgyBin), "agy")
	path, err := deps.LookPath(bin)
	if err != nil {
		return AgentStatus{
			ID:         "antigravity",
			Label:      "Antigravity",
			Installed:  false,
			Ready:      false,
			AuthStatus: "unavailable",
			Reason:     "Install the Antigravity CLI ('agy') and sign in with 'agy acp --login'.",
			Fix:        "Install 'agy' and run 'agy acp --login'.",
		}
	}

	ver := probeBinaryVersion(ctx, deps, path, "--version")
	ws := resolveProbeWorkspace(opts, deps, home)
	agyEnv := acp.Environment(deps.Env)

	mctx, mcancel := context.WithTimeout(ctx, 6*time.Second)
	defer mcancel()
	stdout, stderr, exitCode, runErr := deps.RunCommand(mctx, path, []string{"models"}, agyEnv, ws, 64*1024)
	if runErr != nil || exitCode != 0 {
		reason := "Antigravity model discovery failed."
		authStatus := "unknown"
		fix := "Run 'agy models' on the host to verify Antigravity setup."
		if errors.Is(mctx.Err(), context.DeadlineExceeded) {
			reason = "Antigravity model discovery timed out."
		} else if strings.Contains(strings.ToLower(string(stderr)), "sign in") {
			reason = "Sign in to Antigravity on the host ('agy acp --login')."
			authStatus = "signed_out"
			fix = "Run 'agy acp --login' on the host."
		}
		return AgentStatus{
			ID:         "antigravity",
			Label:      "Antigravity",
			Installed:  true,
			Ready:      false,
			AuthStatus: authStatus,
			Version:    ver,
			Reason:     reason,
			Fix:        fix,
		}
	}
	if len(bytes.TrimSpace(stdout)) == 0 {
		return AgentStatus{
			ID:         "antigravity",
			Label:      "Antigravity",
			Installed:  true,
			Ready:      false,
			AuthStatus: "signed_out",
			Version:    ver,
			Reason:     "Antigravity returned no models.",
			Fix:        "Sign in with 'agy acp --login' and verify 'agy models' lists available models.",
		}
	}

	actx, acancel := context.WithTimeout(ctx, 6*time.Second)
	defer acancel()
	info, acpErr := deps.ProbeAntigravityACP(actx, path, ws, agyEnv)
	if acpErr != nil {
		return AgentStatus{
			ID:         "antigravity",
			Label:      "Antigravity",
			Installed:  true,
			Ready:      false,
			AuthStatus: "unavailable",
			Version:    ver,
			Reason:     "Antigravity ACP handshake failed.",
			Fix:        fmt.Sprintf("Check '%s --probe-antigravity --workspace %q' and update 'agy'.", hostBinName(deps.GOOS), ws),
		}
	}
	if !info.LoadSession || !info.ListSessions {
		return AgentStatus{
			ID:         "antigravity",
			Label:      "Antigravity",
			Installed:  true,
			Ready:      false,
			AuthStatus: "incompatible",
			Version:    ver,
			Reason:     "Antigravity ACP lacks load_session/list_sessions capability.",
			Fix:        "Update Antigravity CLI ('agy') to a version supporting ACP loadSession and listSessions.",
		}
	}

	return AgentStatus{
		ID:          "antigravity",
		Label:       "Antigravity",
		Installed:   true,
		Ready:       true,
		AuthStatus:  "authenticated",
		AuthSummary: "ACP ready",
		Version:     ver,
	}
}

func resolveProbeWorkspace(opts Options, deps Deps, home string) string {
	candidates := []string{strings.TrimSpace(opts.Workspace)}
	if cwd, err := deps.Getwd(); err == nil {
		candidates = append(candidates, cwd)
	}
	candidates = append(candidates, home, os.TempDir())
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := deps.Stat(c); err == nil {
			if info.IsDir() {
				return c
			}
			if info.Mode()&os.ModeSymlink != 0 {
				if realInfo, rErr := os.Stat(c); rErr == nil && realInfo.IsDir() {
					return c
				}
			}
		}
	}
	return "."
}

func summarizeAgentsCheck(agents []AgentStatus) Check {
	var readyLabels []string
	var fixes []string
	for _, a := range agents {
		if a.Ready {
			readyLabels = append(readyLabels, a.Label)
		} else if a.Fix != "" {
			fixes = append(fixes, fmt.Sprintf("%s: %s", a.Label, a.Fix))
		}
	}
	if len(readyLabels) > 0 {
		return Check{
			ID:       "agents_ready",
			Category: "agents",
			Name:     "Coding agent runtimes",
			Status:   StatusOK,
			Summary:  fmt.Sprintf("%d/%d agent runtime(s) ready", len(readyLabels), len(agents)),
			Detail:   "Ready: " + strings.Join(readyLabels, ", "),
		}
	}
	return Check{
		ID:       "agents_ready",
		Category: "agents",
		Name:     "Coding agent runtimes",
		Status:   StatusWarn,
		Summary:  fmt.Sprintf("0/%d agent runtimes ready", len(agents)),
		Detail:   "Modex supports Codex, Claude Code, OpenCode, and Antigravity — at least one ready runtime is required to chat.",
		Fix:      strings.Join(fixes, "; "),
	}
}

func buildSummary(checks []Check, agents []AgentStatus) Summary {
	s := Summary{TotalAgents: len(agents)}
	for _, c := range checks {
		switch c.Status {
		case StatusOK:
			s.Passed++
		case StatusWarn:
			s.Warnings++
		case StatusFail:
			s.Failed++
		case StatusSkip:
			s.Skipped++
		}
	}
	for _, a := range agents {
		if a.Ready {
			s.ReadyAgents++
		}
	}
	return s
}

func FormatJSON(w io.Writer, r Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

func FormatText(w io.Writer, r Report) {
	fmt.Fprintf(w, "Modex Doctor (%s %s/%s)\n", fallbackStr(r.ModexVersion, "modex"), r.OS, r.Arch)
	fmt.Fprintf(w, "Summary: %d ok, %d warn, %d fail, %d skip · %d/%d agents ready\n\n",
		r.Summary.Passed, r.Summary.Warnings, r.Summary.Failed, r.Summary.Skipped,
		r.Summary.ReadyAgents, r.Summary.TotalAgents)

	for _, c := range r.Checks {
		tag := statusBadge(c.Status)
		fmt.Fprintf(w, "[%s] %-32s %s\n", tag, c.Name, c.Summary)
		if c.Detail != "" {
			fmt.Fprintf(w, "       %s\n", c.Detail)
		}
		if c.Fix != "" {
			fmt.Fprintf(w, "       Fix: %s\n", c.Fix)
		}
	}

	fmt.Fprintln(w, "\nAgent Runtimes:")
	for _, a := range r.Agents {
		tag := "OFF "
		state := a.Reason
		switch {
		case a.Ready:
			tag = "OK  "
			state = fallbackStr(a.AuthSummary, "Ready")
		case a.Installed:
			tag = "WARN"
			if state == "" {
				state = a.AuthStatus
			}
		default:
			tag = "MISS"
			if state == "" {
				state = "Not installed"
			}
		}
		ver := ""
		if a.Version != "" {
			ver = " (" + a.Version + ")"
		}
		fmt.Fprintf(w, "  [%s] %-12s%s — %s\n", tag, a.Label, ver, state)
		if !a.Ready && a.Fix != "" {
			fmt.Fprintf(w, "         Fix: %s\n", a.Fix)
		}
	}
}

func statusBadge(s Status) string {
	switch s {
	case StatusOK:
		return "OK  "
	case StatusWarn:
		return "WARN"
	case StatusFail:
		return "FAIL"
	case StatusSkip:
		return "SKIP"
	default:
		return string(s)
	}
}

func versionsMatch(cliVer, hostVer string) bool {
	a := normalizeVersionToken(cliVer)
	b := normalizeVersionToken(hostVer)
	if a == "" || b == "" {
		return true
	}
	if a == b {
		return true
	}
	// If either binary omitted commit metadata, compare the core version string cleanly.
	aHead, _, aHasSpace := strings.Cut(a, " ")
	bHead, _, bHasSpace := strings.Cut(b, " ")
	if aHead == bHead && (!aHasSpace || !bHasSpace) {
		return true
	}
	return false
}

func normalizeVersionToken(raw string) string {
	s := sanitizeLine(raw)
	for _, p := range []string{"modex-host ", "modex "} {
		if strings.HasPrefix(strings.ToLower(s), p) {
			s = strings.TrimSpace(s[len(p):])
			break
		}
	}
	return s
}

var semverPattern = regexp.MustCompile(`v?([0-9]+\.[0-9]+\.[0-9]+(?:\+[0-9A-Za-z.-]+)?)`)

func extractSemverToken(raw string) string {
	m := semverPattern.FindString(sanitizeLine(raw))
	return m
}

func sanitizeLine(s string) string {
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

func joinNonEmpty(parts ...string) string {
	var clean []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			clean = append(clean, t)
		}
	}
	return strings.Join(clean, " · ")
}

func fallbackStr(val, def string) string {
	if strings.TrimSpace(val) != "" {
		return val
	}
	return def
}
