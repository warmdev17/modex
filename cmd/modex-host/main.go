package main

import (
	"bufio"
	"context"
	"encoding/json"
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

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/version"
)

// backendSpec selects which agent backend the host runs. Codex keeps the
// existing stdio app-server path; OpenCode uses an isolated `opencode serve`
// child with an HTTP/SSE surface added by later milestones.
type backendSpec struct {
	kind     string // "codex" | "opencode"
	codex    string
	opencode string
	agy      string
	claude   string
	home     string // codex-home; codex only
}

// backendFlags captures the flags that decide whether an opencode backend is
// compatible with the selected host mode.
type backendFlags struct {
	backend      string
	nativeSocket string
	home         string
	thread       string
	cli          bool
	nativeCLI    bool
	serve        bool
	background   bool
	supervise    bool
	engine       bool
	serviceWatch bool
	attach       bool
	stop         bool
	reload       bool
	cancelReload bool
	reloadStatus bool
}

// validateBackendFlags rejects opencode only for modes that spawn or open a
// backend. attach/stop/reload controls are backend-agnostic and must ignore --backend entirely.
func validateBackendFlags(f backendFlags) error {
	if f.backend != "opencode" || f.attach || f.stop || f.reload || f.cancelReload || f.reloadStatus {
		return nil
	}
	switch {
	case f.cli:
		return fmt.Errorf("open code backend does not support --cli")
	case f.nativeCLI:
		return fmt.Errorf("open code backend does not support --native")
	case f.nativeSocket != "":
		return fmt.Errorf("open code backend does not support --native-socket")
	case f.home != "":
		return fmt.Errorf("open code backend does not support --codex-home")
	case f.thread != "":
		return fmt.Errorf("open code backend does not support --thread")
	case !f.serve && !f.background && !f.supervise && !f.engine && !f.serviceWatch:
		return fmt.Errorf("open code backend requires --serve, --background, or --supervise")
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "modex-host:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version.String("modex-host"))
		return nil
	}
	workspace := flag.String("workspace", "", "Existing workspace directory (required)")
	binary := flag.String("codex", "codex", "Codex executable")
	backend := flag.String("backend", "codex", "Agent backend: codex or opencode")
	opencodeBinary := flag.String("opencode", "opencode", "OpenCode executable")
	probeAntigravity := flag.Bool("probe-antigravity", false, "Probe Antigravity ACP compatibility without running a turn")
	agy := flag.String("agy", "agy", "Antigravity CLI executable")
	claudeBinary := flag.String("claude", "claude", "Claude Code CLI executable")
	home := flag.String("codex-home", "", "Override CODEX_HOME; defaults to inherited environment")
	profile := flag.String("profile", "", "Named profile (not yet supported; fails explicitly)")
	cli := flag.Bool("cli", false, "Open a shared realtime CLI or native TUI on the supervisor backend")
	nativeCLI := flag.Bool("native", false, "Open Claude Code's native TUI directly with --cli (locks mobile send while open; mobile watches live updates)")
	nativeSocket := flag.String("native-socket", "", "Private native TUI gateway socket (internal --serve option)")
	thread := flag.String("thread", "", "Existing session ID for --cli; omit to choose an agent and conversation")
	serve := flag.Bool("serve", false, "Serve Modex commands over stdin/stdout for the lifetime of this connection")
	background := flag.Bool("background", false, "Start a detached supervisor (Linux/macOS)")
	supervise := flag.Bool("supervise", false, "Run a persistent foreground supervisor (Linux/macOS)")
	engine := flag.Bool("engine", false, "Run a persistent background Engine daemon over private loopback IPC (internal)")
	serviceWatch := flag.Bool("service-watch", false, "Watch a managed foreground supervisor and respawn across zero-downtime reloads (Windows)")
	attach := flag.Bool("attach", false, "Attach to a running supervisor using stdin/stdout")
	hub := flag.Bool("hub", false, "Attach using the multi-client Event Hub protocol (requires --attach)")
	clientKind := flag.String("client-kind", "", "Optional Hub client kind (tui, cli, desktop, web, android, other)")
	heartbeat := flag.Bool("heartbeat", false, "Require attach heartbeats to release stale clients")
	stop := flag.Bool("stop", false, "Stop the authenticated supervisor")
	reload := flag.Bool("reload", false, "Drain active work cleanly and replace the running supervisor executable in place")
	gatewayOnly := flag.Bool("gateway-only", false, "Hot-swap only the Gateway process during --reload without draining or restarting the Engine")
	cancelReload := flag.Bool("cancel-reload", false, "Cancel an active pre-commit host reload drain")
	reloadStatus := flag.Bool("reload-status", false, "Inspect drain/reload state of the running supervisor")
	waitReload := flag.Bool("wait", false, "Wait until --reload completes replacement")
	reloadTimeout := flag.Duration("timeout", 5*time.Minute, "Maximum wait duration for --reload --wait")
	relay := flag.Bool("relay", false, "Run the outbound Modex Cloud relay connector for local sshd")
	relayConfig := flag.String("relay-config", "", "Private JSON config file (0600) for --relay or --login mode")
	login := flag.Bool("login", false, "Authenticate this computer with Modex Cloud via browser and save relay.json")
	cloudURL := flag.String("cloud-url", "", "Modex Cloud base URL for --login (defaults to MODEX_CLOUD_URL or free community relay https://relay.modex.io.vn)")
	hostName := flag.String("host-name", "", "Optional display name for this computer during --login")
	noBrowser := flag.Bool("no-browser", false, "Print login link without attempting to open a browser during --login")
	noSyncSSHKeys := flag.Bool("no-sync-ssh-keys", false, "Do not sync authorized Modex device public keys into ~/.ssh/authorized_keys")
	stateDir := flag.String("state-dir", "", "Private supervisor state directory (required for supervisor modes)")
	cursor := flag.Uint64("cursor", 0, "Last observed supervisor sequence number")
	instance := flag.String("instance", "", "Supervisor instance from the attach acknowledgement")
	clientID := flag.String("client-id", "", "Optional Modex device client ID for immediate reconnect handover")
	flag.Parse()
	modes := 0
	for _, enabled := range []bool{*serve, *background, *supervise, *engine, *serviceWatch, *attach, *stop, *reload, *cancelReload, *reloadStatus, *cli, *probeAntigravity, *relay, *login} {
		if enabled {
			modes++
		}
	}
	if modes > 1 {
		return fmt.Errorf("choose only one host mode")
	}
	if *relayConfig != "" && !*relay && !*login {
		return fmt.Errorf("--relay-config requires --relay or --login")
	}
	if *login {
		if flag.NArg() != 0 {
			return fmt.Errorf("unexpected positional arguments")
		}
		return runCloudLogin(*cloudURL, *hostName, *stateDir, *relayConfig, *noBrowser, *noSyncSSHKeys)
	}
	if *relay {
		if *relayConfig == "" {
			return fmt.Errorf("--relay-config is required for --relay")
		}
		if flag.NArg() != 0 {
			return fmt.Errorf("unexpected positional arguments")
		}
		return runRelayConnector(*relayConfig)
	}
	if *backend != "codex" && *backend != "opencode" {
		return fmt.Errorf("--backend must be codex or opencode")
	}
	codexExplicit := false
	timeoutExplicit := false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "codex":
			codexExplicit = true
		case "timeout":
			timeoutExplicit = true
		}
	})

	if *backend == "opencode" && codexExplicit {
		return fmt.Errorf("--codex requires --backend codex")
	}
	if err := validateBackendFlags(backendFlags{
		backend:      *backend,
		nativeSocket: *nativeSocket,
		home:         *home,
		thread:       *thread,
		cli:          *cli,
		nativeCLI:    *nativeCLI,
		serve:        *serve,
		background:   *background,
		supervise:    *supervise,
		engine:       *engine,
		serviceWatch: *serviceWatch,
		attach:       *attach,
		stop:         *stop,
		reload:       *reload,
		cancelReload: *cancelReload,
		reloadStatus: *reloadStatus,
	}); err != nil {
		return err
	}
	if *nativeSocket != "" && (!*serve || !filepath.IsAbs(*nativeSocket)) {
		return fmt.Errorf("--native-socket requires --serve and an absolute private path")
	}
	if *background || *supervise || *engine || *serviceWatch || *attach || *stop || *reload || *cancelReload || *reloadStatus || *cli {
		defaultStateDir := *cli || *attach || *stop || *reload || *cancelReload || *reloadStatus
		resolvedStateDir, err := resolveSupervisorStateDir(*stateDir, defaultStateDir, *background || *supervise || *engine || *serviceWatch)
		if err != nil {
			return err
		}
		*stateDir = resolvedStateDir
	} else if *stateDir != "" || *cursor != 0 || *instance != "" {
		return fmt.Errorf("supervisor options require a supervisor mode")
	}
	if err := validateAttachClientID(*clientID, *attach); err != nil {
		return err
	}
	if *hub && !*attach {
		return fmt.Errorf("--hub requires --attach")
	}
	if err := validateAttachHubOptions(*hub, *clientKind); err != nil {
		return err
	}
	if *gatewayOnly && !*reload {
		return fmt.Errorf("--gateway-only requires --reload")
	}
	if (*waitReload || timeoutExplicit) && !*reload {
		return fmt.Errorf("--wait and --timeout require --reload")
	}
	if *waitReload && *reloadTimeout < time.Second {
		return fmt.Errorf("--timeout must be at least 1s")
	}
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	if *thread != "" && !*cli {
		return fmt.Errorf("--thread requires --cli")
	}
	if *nativeCLI && !*cli {
		return fmt.Errorf("--native requires --cli")
	}
	if *heartbeat && !*attach {
		return fmt.Errorf("--heartbeat requires --attach")
	}
	if *profile != "" {
		return fmt.Errorf("named profiles are not supported by this diagnostic; no profile was applied")
	}
	if *reload || *cancelReload || *reloadStatus {
		return supervisorReloadClientWithOptions(*stateDir, *reload, *gatewayOnly, *cancelReload, *reloadStatus, *waitReload, *reloadTimeout, os.Stdout)
	}
	if *attach || *stop {
		return supervisorClientWithOptions(*stateDir, *cursor, *instance, *stop, *heartbeat, *clientID, *hub, *clientKind)
	}
	if *workspace == "" {
		if !*cli {
			return fmt.Errorf("--workspace is required")
		}
		*workspace = "."
	}
	cwd, err := filepath.Abs(*workspace)
	if err != nil {
		return err
	}
	stat, err := os.Stat(cwd)
	if err != nil {
		return err
	}
	if !stat.IsDir() {
		return fmt.Errorf("workspace must be a directory")
	}
	if *probeAntigravity {
		return runAntigravityProbe(cwd, *agy)
	}
	if *home != "" {
		absolute, err := filepath.Abs(*home)
		if err != nil {
			return err
		}
		*home = absolute
	}
	if *cli {
		err := runSharedCLI(cwd, *binary, *home, *thread, *stateDir, *nativeCLI)
		if errors.Is(err, errCLICancelled) {
			return nil
		}
		return err
	}
	spec := backendSpec{kind: *backend, codex: *binary, opencode: *opencodeBinary, agy: *agy, claude: *claudeBinary, home: *home}
	if *background {
		return startBackground(cwd, spec, *stateDir)
	}
	if *serviceWatch {
		return runServiceWatch(cwd, spec, *stateDir)
	}
	if *supervise {
		return superviseHost(cwd, spec, *stateDir)
	}
	if *engine {
		return runEngineHost(cwd, spec, *stateDir)
	}
	if *serve {
		return serveHostWithSocket(cwd, spec, *nativeSocket)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, *binary, "app-server", "--listen", "stdio://")
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	if *home != "" {
		absolute, err := filepath.Abs(*home)
		if err != nil {
			return err
		}
		cmd.Env = append(cmd.Env, "CODEX_HOME="+absolute)
	}
	// Startup stderr may include credential-bearing URLs; never forward it by default.
	cmd.Stderr = io.Discard
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	reader := bufio.NewReader(stdout)
	if _, err = diagnostic.Call(stdin, reader, 1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "modex_host", "version": "0.0.1"}}); err != nil {
		return err
	}
	if err = json.NewEncoder(stdin).Encode(map[string]string{"method": "initialized"}); err != nil {
		return err
	}
	raw, err := diagnostic.Call(stdin, reader, 2, "config/read", map[string]any{"cwd": cwd, "includeLayers": false})
	if err != nil {
		return err
	}
	summary, err := diagnostic.Summarize(raw)
	if err != nil {
		return err
	}
	raw, err = diagnostic.Call(stdin, reader, 3, "thread/list", map[string]any{"cwd": cwd, "limit": 20, "modelProviders": []string{}})
	if err != nil {
		return err
	}
	var page struct {
		Data []struct {
			ID       string `json:"id"`
			Cwd      string `json:"cwd"`
			Provider string `json:"modelProvider"`
		} `json:"data"`
		NextCursor *string `json:"nextCursor"`
	}
	if json.Unmarshal(raw, &page) != nil {
		return fmt.Errorf("invalid thread list response")
	}
	report := struct {
		Workspace string             `json:"workspace"`
		Config    diagnostic.Summary `json:"config"`
		Threads   any                `json:"threads"`
		HasMore   bool               `json:"has_more_threads"`
	}{cwd, summary, page.Data, page.NextCursor != nil}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

func runAntigravityProbe(cwd, binary string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := acp.Start(ctx, binary, cwd, nil)
	if err != nil {
		return err
	}
	defer client.Close()
	return json.NewEncoder(os.Stdout).Encode(struct {
		Backend        string `json:"backend"`
		Authentication string `json:"authentication"`
		acp.Info
	}{
		Backend: "antigravity", Authentication: "unverified", Info: client.Info(),
	})
}

func resolveSupervisorStateDir(raw string, allowDefault, requireExplicit bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if !allowDefault || requireExplicit {
			return "", errors.New("--state-dir is required for supervisor modes")
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		trimmed = filepath.Join(home, ".local", "state", "modex-phone")
	}
	if runtime.GOOS == "windows" {
		if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
			return "", errors.New("--state-dir cannot be a UNC network path")
		}
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" && !hoststate.IsSafeWindowsAbs(absolute) {
		return "", errors.New("--state-dir must be a clean local drive path")
	}
	return absolute, nil
}

func validateAttachClientID(raw string, attach bool) error {
	if raw == "" {
		return nil
	}
	if !attach {
		return errors.New("--client-id requires --attach")
	}
	if supervisor.ValidClientID(raw) == "" {
		return errors.New("invalid --client-id")
	}
	return nil
}

func validateAttachHubOptions(hub bool, clientKind string) error {
	if clientKind == "" {
		return nil
	}
	if !hub {
		return errors.New("--client-kind requires --hub")
	}
	if _, ok := supervisor.ValidClientKind(clientKind); !ok {
		return errors.New("invalid --client-kind")
	}
	return nil
}
