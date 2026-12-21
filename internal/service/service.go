package service

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

func InspectRegistration(home string) (string, RegistrationInfo, error) {
	path, err := registration(home)
	if err != nil {
		return "", RegistrationInfo{}, err
	}
	reg, err := readRegistrationFile(path)
	return path, reg, err
}

func registration(home string) (string, error) {
	switch runtime.GOOS {
	case "linux":
		root, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(root) {
			return "", errors.New("configuration directory must be absolute")
		}
		return filepath.Join(root, "systemd", "user", Name+".service"), nil
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", Name+".plist"), nil
	case "windows":
		root, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		if !hoststate.IsSafeWindowsAbs(root) {
			return "", errors.New("Windows configuration directory must be a local absolute drive path")
		}
		return filepath.Join(root, "modex", Name+".xml"), nil
	default:
		return "", errors.New("native host services require Linux, macOS, or Windows")
	}
}

var (
	runManagerCommand = func(out io.Writer, name string, args ...string) error {
		cmd := exec.Command(name, args...)
		cmd.Stdout = out
		cmd.Stderr = out
		return cmd.Run()
	}
	queryManagerOutput = func(name string, args ...string) ([]byte, error) {
		return exec.Command(name, args...).CombinedOutput()
	}
	gracefulStopBinary = func(binary, stateDir string) error {
		return exec.Command(binary, "--state-dir", stateDir, "--stop").Run()
	}
)

func Run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: modex service install|start|restart|reload|stop|status|uninstall")
	}
	action := args[0]
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path, err := registration(home)
	if err != nil {
		return err
	}
	if action == "install" {
		return install(args[1:], home, path, out)
	}
	if action == "reload" {
		return reloadService(args[1:], path, out)
	}
	if len(args) != 1 {
		return errors.New("unexpected service arguments")
	}
	if action != "start" && action != "restart" && action != "stop" && action != "status" && action != "uninstall" {
		return errors.New("unknown service action")
	}
	if err := hoststate.Validate(path, false); err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			return fmt.Errorf("service is not installed: %w", err)
		}
		return errors.New("service registration must be a private regular file")
	}
	run := func(name string, args ...string) error {
		return runManagerCommand(out, name, args...)
	}
	if action == "restart" {
		fmt.Fprintln(out, "Restarting can interrupt active turns; uncertain prompts are never replayed.")
	}
	unit := Name + ".service"
	if runtime.GOOS == "linux" {
		switch action {
		case "start":
			if err := run("systemctl", "--user", "daemon-reload"); err != nil {
				return err
			}
			return run("systemctl", "--user", "enable", "--now", unit)
		case "restart":
			if err := run("systemctl", "--user", "daemon-reload"); err != nil {
				return err
			}
			return run("systemctl", "--user", "restart", unit)
		case "stop":
			fmt.Fprintln(out, "Stopping can interrupt active turns; uncertain prompts are never replayed.")
			return run("systemctl", "--user", "disable", "--now", unit)
		case "status":
			return run("systemctl", "--user", "status", unit)
		case "uninstall":
			cmd := exec.Command("systemctl", "--user", "show", unit, "--property=ActiveState", "--value")
			state, err := cmd.Output()
			if err != nil {
				return errors.New("cannot confirm stopped service; check systemd user bus")
			}
			if s := strings.TrimSpace(string(state)); s != "inactive" && s != "failed" {
				return errors.New("stop the service before uninstalling")
			}
			if err := run("systemctl", "--user", "disable", unit); err != nil {
				return err
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			return run("systemctl", "--user", "daemon-reload")
		}
	}
	if runtime.GOOS == "windows" {
		return runWindowsServiceAction(action, path, out, run)
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	target := domain + "/" + Name
	switch action {
	case "start":
		return run("launchctl", "bootstrap", domain, path)
	case "restart":
		return run("launchctl", "kickstart", "-k", target)
	case "status":
		return run("launchctl", "print", target)
	case "stop":
		fmt.Fprintln(out, "Stopping can interrupt active turns; uncertain prompts are never replayed.")
		return run("launchctl", "bootout", target)
	case "uninstall":
		if err := exec.Command("launchctl", "print", domain).Run(); err != nil {
			return errors.New("no logged-in launchd domain; stop/uninstall from the user login session")
		}
		if err := exec.Command("launchctl", "print", target).Run(); err == nil {
			return errors.New("stop the service before uninstalling")
		}
		return os.Remove(path)
	}
	return nil
}

func reloadService(args []string, path string, out io.Writer) error {
	f := flag.NewFlagSet("modex service reload", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	wait := f.Bool("wait", false, "Wait until zero-downtime reload completes")
	gateway := f.Bool("gateway", false, "Hot-swap only the Gateway process while keeping the Engine and active turns alive")
	cancel := f.Bool("cancel", false, "Cancel active pre-commit reload drain")
	status := f.Bool("status", false, "Inspect drain/reload state of the running supervisor")
	timeout := f.Duration("timeout", 5*time.Minute, "Maximum wait duration for --wait")
	if err := f.Parse(args); err != nil {
		return err
	}
	timeoutExplicit := false
	f.Visit(func(fl *flag.Flag) {
		if fl.Name == "timeout" {
			timeoutExplicit = true
		}
	})
	if f.NArg() != 0 {
		return errors.New("unexpected service reload arguments")
	}
	if *cancel && *status {
		return errors.New("choose at most one of --cancel or --status")
	}
	if *gateway && (*cancel || *status) {
		return errors.New("--gateway cannot be combined with --cancel or --status")
	}
	if *wait && (*cancel || *status) {
		return errors.New("--wait cannot be combined with --cancel or --status")
	}
	if timeoutExplicit && !*wait {
		return errors.New("--timeout requires --wait")
	}
	if *wait && *timeout < time.Second {
		return errors.New("--timeout must be at least 1s")
	}
	file, err := hoststate.OpenPrivateFile(path, "service registration")
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("service is not installed: %w", err)
		}
		return err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, 64*1024))
	closeErr := file.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	reg, err := ParseRegistration(runtime.GOOS, string(data))
	if err != nil {
		return err
	}
	reloadArgs := []string{"--state-dir", reg.State}
	switch {
	case *cancel:
		reloadArgs = append(reloadArgs, "--cancel-reload")
	case *status:
		reloadArgs = append(reloadArgs, "--reload-status")
	default:
		reloadArgs = append(reloadArgs, "--reload")
		if *gateway {
			reloadArgs = append(reloadArgs, "--gateway-only")
		}
		if *wait {
			reloadArgs = append(reloadArgs, "--wait")
			if timeoutExplicit {
				reloadArgs = append(reloadArgs, "--timeout", timeout.String())
			}
		}
	}
	cmd := exec.Command(reg.Binary, reloadArgs...)
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

func install(args []string, home, path string, out io.Writer) error {
	f := flag.NewFlagSet("modex service install", flag.ContinueOnError)
	workspace := f.String("workspace", "", "Existing absolute workspace directory (required)")
	codex := f.String("codex", "codex", "Codex executable")
	state := f.String("state-dir", filepath.Join(home, ".local", "state", "modex-phone"), "New private state directory")
	codexHome := f.String("codex-home", os.Getenv("CODEX_HOME"), "Explicit Codex home")
	self, err := os.Executable()
	if err != nil {
		return err
	}
	hostBinName := "modex-host"
	if runtime.GOOS == "windows" {
		hostBinName = "modex-host.exe"
	}
	binary := f.String("host-binary", filepath.Join(filepath.Dir(self), hostBinName), "Absolute host executable")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected install arguments")
	}
	codexExplicit := false
	f.Visit(func(fl *flag.Flag) {
		if fl.Name == "codex" {
			codexExplicit = true
		}
	})
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return errors.New("registration already exists; stop and uninstall before changing it")
	}
	for _, dir := range []string{*workspace, *state} {
		if !filepath.IsAbs(dir) || (runtime.GOOS == "windows" && !hoststate.IsSafeWindowsAbs(dir)) {
			return errors.New("workspace and state directory must be absolute")
		}
	}
	for _, dir := range []string{*workspace, *codexHome} {
		if dir == "" {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return errors.New("workspace/CODEX_HOME must be existing directories")
		}
	}
	if *workspace == "" {
		return errors.New("workspace is required")
	}
	resolvedBin, err := exec.LookPath(*binary)
	if err != nil {
		return fmt.Errorf("executable unavailable: %s", *binary)
	}
	*binary, err = filepath.Abs(resolvedBin)
	if err != nil {
		return err
	}
	if codexExplicit {
		resolvedCodex, err := exec.LookPath(*codex)
		if err != nil {
			return fmt.Errorf("executable unavailable: %s", *codex)
		}
		*codex, err = filepath.Abs(resolvedCodex)
		if err != nil {
			return err
		}
	} else if resolvedCodex, err := exec.LookPath(*codex); err == nil {
		if absCodex, absErr := filepath.Abs(resolvedCodex); absErr == nil {
			*codex = absCodex
		} else {
			*codex = ""
		}
	} else {
		*codex = ""
	}
	if *codexHome != "" && (!filepath.IsAbs(*codexHome) || (runtime.GOOS == "windows" && !hoststate.IsSafeWindowsAbs(*codexHome))) {
		return errors.New("CODEX_HOME must be absolute")
	}
	if runtime.GOOS == "windows" && (!hoststate.IsSafeWindowsAbs(*binary) || (*codex != "" && !hoststate.IsSafeWindowsAbs(*codex))) {
		return errors.New("host and codex binaries must be local absolute paths")
	}
	// Hold exclusive ownership until registration is written; preserve endpoint and attachments.
	release, err := hoststate.Acquire(*state)
	if err != nil {
		return err
	}
	defer release()
	content, err := Render(runtime.GOOS, Config{*binary, *workspace, *codex, *state, os.Getenv("PATH"), *codexHome})
	if err != nil {
		return err
	}
	if err := hoststate.EnsureDirIfMissing(filepath.Dir(path)); err != nil {
		return err
	}
	if err := hoststate.WritePrivateFileIfAbsent(path, []byte(content)); err != nil {
		return err
	}
	fmt.Fprintf(out, "Installed (not started): %s\nAndroid host binary: %s\nAndroid state directory: %s\nRun modex service start when ready. Configure your preferred coding agents and sshd separately.\n", path, *binary, *state)
	return nil
}

func readRegistrationFile(path string) (RegistrationInfo, error) {
	file, err := hoststate.OpenPrivateFile(path, "service registration")
	if err != nil {
		return RegistrationInfo{}, err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, 64*1024))
	closeErr := file.Close()
	if readErr != nil {
		return RegistrationInfo{}, readErr
	}
	if closeErr != nil {
		return RegistrationInfo{}, closeErr
	}
	return ParseRegistration(runtime.GOOS, string(data))
}

func isWindowsTaskRunningCSV(out []byte) bool {
	for _, rawLine := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		// Standard schtasks /FO CSV /NH row: "\ModexHost","<next run>","Running"
		lower := strings.ToLower(line)
		if strings.HasSuffix(lower, `,"running"`) || strings.Contains(lower, `,"running",`) {
			return true
		}
	}
	return false
}

func isWindowsTaskMissing(out []byte, err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(string(out) + " " + err.Error())
	return strings.Contains(msg, "cannot find the file specified") ||
		strings.Contains(msg, "cannot find the path") ||
		strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "error_file_not_found")
}

func waitStateUnlocked(stateDir string, timeout time.Duration) {
	if _, err := os.Lstat(stateDir); err != nil {
		return
	}
	deadline := time.Now().Add(timeout)
	for {
		if rel, err := hoststate.Acquire(stateDir); err == nil {
			rel()
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func runWindowsServiceAction(action, path string, out io.Writer, run func(string, ...string) error) error {
	reg, err := readRegistrationFile(path)
	if err != nil {
		return err
	}
	switch action {
	case "start":
		if err := run("schtasks.exe", "/Create", "/TN", WindowsTaskName, "/XML", path, "/F"); err != nil {
			return err
		}
		return run("schtasks.exe", "/Run", "/TN", WindowsTaskName)
	case "stop":
		fmt.Fprintln(out, "Stopping can interrupt active turns; uncertain prompts are never replayed.")
		if err := gracefulStopBinary(reg.Binary, reg.State); err == nil {
			waitStateUnlocked(reg.State, 3*time.Second)
		}
		if endErr := run("schtasks.exe", "/End", "/TN", WindowsTaskName); endErr != nil {
			if qOut, qErr := queryManagerOutput("schtasks.exe", "/Query", "/TN", WindowsTaskName, "/FO", "CSV", "/NH"); qErr == nil && !isWindowsTaskRunningCSV(qOut) {
				return nil
			}
			return endErr
		}
		return nil
	case "restart":
		if err := gracefulStopBinary(reg.Binary, reg.State); err == nil {
			waitStateUnlocked(reg.State, 3*time.Second)
		}
		if qOut, qErr := queryManagerOutput("schtasks.exe", "/Query", "/TN", WindowsTaskName, "/FO", "CSV", "/NH"); qErr == nil && isWindowsTaskRunningCSV(qOut) {
			_ = run("schtasks.exe", "/End", "/TN", WindowsTaskName)
		}
		if err := run("schtasks.exe", "/Create", "/TN", WindowsTaskName, "/XML", path, "/F"); err != nil {
			return err
		}
		return run("schtasks.exe", "/Run", "/TN", WindowsTaskName)
	case "status":
		return run("schtasks.exe", "/Query", "/TN", WindowsTaskName, "/V", "/FO", "LIST")
	case "uninstall":
		qOut, qErr := queryManagerOutput("schtasks.exe", "/Query", "/TN", WindowsTaskName, "/FO", "CSV", "/NH")
		if qErr != nil && !isWindowsTaskMissing(qOut, qErr) {
			return errors.New("cannot confirm Windows scheduled task status; check Task Scheduler")
		}
		taskExists := qErr == nil
		if taskExists && isWindowsTaskRunningCSV(qOut) {
			return errors.New("stop the service before uninstalling")
		}
		if _, stErr := os.Lstat(reg.State); stErr == nil {
			rel, lockErr := hoststate.Acquire(reg.State)
			if lockErr != nil {
				return errors.New("stop the service before uninstalling")
			}
			rel()
		}
		if taskExists {
			if err := run("schtasks.exe", "/Delete", "/TN", WindowsTaskName, "/F"); err != nil {
				return err
			}
		}
		return os.Remove(path)
	}
	return nil
}
