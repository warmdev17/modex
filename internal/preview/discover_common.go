package preview

import (
	"bytes"
	"context"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const httpProbeBudget = 300 * time.Millisecond

type httpProbeOutcome int

const (
	httpProbeYes httpProbeOutcome = iota
	httpProbeNonHTTP
	httpProbeTimeout
)

var excludedProcessNames = map[string]bool{
	"modex":              true,
	"modex-host":         true,
	"modex-relay":        true,
	"modex-relay-hos":    true, // TASK_COMM_LEN (15-byte) truncation of modex-relay-host
	"opencode":           true,
	"codex":              true,
	"agy":                true,
	"antigravity":        true,
	"claude":             true,
	"t3":                 true,
	"sshd":               true,
	"sshd-session":       true, // OpenSSH 9.8+
	"ssh":                true,
	"adb":                true,
	"netsimd":            true,
	"emulator":           true,
	"emulator-check":     true,
	"crashpad_handler":   true,
	"crashpad_handle":    true, // TASK_COMM_LEN (15-byte) truncation of crashpad_handler
	"socat":              true,
	"gradle":             true,
	"kotlinc":            true,
	"javac":              true,
	"gitnexus":           true,
	"language_server":    true,
	"prettierd":          true,
	"eslint_d":           true,
	"tsserver":           true,
	"gopls":              true,
	"rust-analyzer":      true,
	"clangd":             true,
	"pyright":            true,
	"pylsp":              true,
	"jdtls":              true,
	"code":               true,
	"code-insiders":      true,
	"cursor":             true,
	"windsurf":           true,
	"zed":                true,
	"electron":           true,
	"cloudflared":        true,
	"kdeconnectd":        true,
	"tailscaled":         true,
	"syncthing":          true,
	"ssh-agent":          true,
	"gpg-agent":          true,
	"postgres":           true,
	"redis-server":       true,
	"mysqld":             true,
	"mariadbd":           true,
	"mongod":             true,
	"ollama":             true,
	"dockerd":            true,
	"containerd":         true,
	"systemd":            true,
	"dbus-daemon":        true,
	"pulseaudio":         true,
	"pipewire":           true,
	"xorg":               true,
	"xwayland":           true,
	"gvfsd":              true,
	"chrome":             true,
	"chromium":           true,
	"firefox":            true,
	"svchost":            true,
	"system":             true,
	"idle":               true,
	"wininit":            true,
	"services":           true,
	"lsass":              true,
	"spoolsv":            true,
	"msedge":             true,
	"msedgewebview2":     true,
	"webview2":           true,
	"searchhost":         true,
	"runtimebroker":      true,
	"wslhost":            true,
	"wslrelay":           true,
	"vmmem":              true,
	"docker":             true,
	"com.docker.backend": true,
	"vpnkit":             true,
}

func trimTruncatedParen(name string) string {
	s := strings.TrimSpace(name)
	if idx := strings.Index(s, " ("); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func cleanProcessName(comm, exe string) string {
	c := trimTruncatedParen(comm)
	e := trimTruncatedParen(exe)
	lowerC := strings.ToLower(c)
	if (lowerC == "node-mainthread" || lowerC == "mainthread") && e != "" {
		return e
	}
	if c != "" {
		return c
	}
	return e
}

func isJavaBuildDaemon(cmdline string) bool {
	lower := strings.ToLower(cmdline)
	if lower == "" {
		return false
	}
	for _, marker := range []string{
		"org.gradle.launcher.daemon",
		"gradledaemon",
		"kotlincompiledaemon",
		"org.jetbrains.kotlin.daemon",
		"com.android.build",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isExcludedProcess(comm, exe, cmdline string) bool {
	isJava := false
	for _, raw := range []string{comm, exe, cleanProcessName(comm, exe)} {
		name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".exe")
		if name == "" {
			continue
		}
		if excludedProcessNames[name] ||
			strings.HasPrefix(name, "language_server") ||
			strings.HasPrefix(name, "qemu-system") ||
			strings.HasPrefix(name, "emulator") {
			return true
		}
		if name == "java" || strings.HasPrefix(name, "java") {
			isJava = true
		}
	}
	if isJava && isJavaBuildDaemon(cmdline) {
		return true
	}
	return false
}

var knownWebDevRuntimes = map[string]bool{
	"node":        true,
	"next-server": true,
	"vite":        true,
	"bun":         true,
	"deno":        true,
	"python":      true,
	"python3":     true,
	"uvicorn":     true,
	"gunicorn":    true,
	"flask":       true,
	"ruby":        true,
	"puma":        true,
	"rails":       true,
	"php":         true,
	"go":          true,
	"cargo":       true,
	"dotnet":      true,
	"java":        true,
	"caddy":       true,
	"nginx":       true,
	"webpack":     true,
	"esbuild":     true,
	"parcel":      true,
	"astro":       true,
	"nuxt":        true,
	"remix":       true,
	"svelte":      true,
	"http-server": true,
	"live-server": true,
	"hugo":        true,
	"trunk":       true,
	"air":         true,
	"tsx":         true,
	"ts-node":     true,
}

func isKnownWebDevRuntime(proc string) bool {
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(proc)), ".exe")
	if name == "" {
		return false
	}
	if knownWebDevRuntimes[name] {
		return true
	}
	for _, prefix := range []string{"python3.", "ruby", "php"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func shouldKeepProbedTarget(target Target, outcome httpProbeOutcome) bool {
	switch outcome {
	case httpProbeYes:
		return true
	case httpProbeTimeout:
		// Cold-compiling web frameworks (e.g. Next.js on :3000) may hold HEAD / open during
		// initial compilation. Grant grace only for workspace-matched preferred dev ports on
		// known web runtimes; never keep timed-out ephemeral/IPC sockets.
		return target.WorkspaceMatch && preferredDevPorts[target.Port] && isKnownWebDevRuntime(target.Process)
	default:
		return false
	}
}

var preferredDevPorts = map[int]bool{
	3000: true, 3001: true, 3002: true, 3333: true,
	4000: true, 4173: true, 4200: true, 4321: true,
	5000: true, 5173: true, 5174: true, 5175: true, 5500: true,
	6006: true, 8000: true, 8080: true, 8081: true, 8787: true, 8888: true, 9000: true,
}

func probeLoopbackHTTPOutcome(ctx context.Context, host string, port int) httpProbeOutcome {
	if ctx == nil {
		ctx = context.Background()
	}
	pctx, cancel := context.WithTimeout(ctx, httpProbeBudget)
	defer cancel()
	network := "tcp4"
	if host == "::1" {
		network = "tcp6"
	}
	dialer := net.Dialer{Timeout: httpProbeBudget}
	conn, err := dialer.DialContext(pctx, network, net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			return httpProbeTimeout
		}
		return httpProbeNonHTTP
	}
	defer conn.Close()
	if deadline, ok := pctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(httpProbeBudget))
	}
	if _, err := conn.Write([]byte("HEAD / HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")); err != nil {
		return httpProbeNonHTTP
	}
	const wantPrefix = "HTTP/"
	var buf [len(wantPrefix)]byte
	total := 0
	for total < len(wantPrefix) {
		n, err := conn.Read(buf[total:])
		if n > 0 {
			total += n
			if !bytes.Equal(buf[:total], []byte(wantPrefix[:total])) {
				return httpProbeNonHTTP
			}
			if total == len(wantPrefix) {
				return httpProbeYes
			}
		}
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return httpProbeTimeout
			}
			return httpProbeNonHTTP
		}
	}
	return httpProbeYes
}

func finalizeDiscoveredTargets(ctx context.Context, targets []Target, wildcardByPort map[int]bool) []Target {
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].WorkspaceMatch != targets[j].WorkspaceMatch {
			return targets[i].WorkspaceMatch
		}
		pi, pj := preferredDevPorts[targets[i].Port], preferredDevPorts[targets[j].Port]
		if pi != pj {
			return pi
		}
		return targets[i].Port < targets[j].Port
	})
	if len(targets) > MaxTargets {
		targets = targets[:MaxTargets]
	}

	parentCtx := ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	// Only probe IPv4 loopback for dual-stack wildcard IPv6 (::) sockets after capping to MaxTargets;
	// explicit [::1] sockets never accept IPv4 and must never be rewritten onto another user's 127.0.0.1 listener.
	var wildcardIdxs []int
	for i := range targets {
		if targets[i].Host == "::1" && wildcardByPort[targets[i].Port] {
			wildcardIdxs = append(wildcardIdxs, i)
		}
	}
	if len(wildcardIdxs) > 0 {
		workers := min(8, len(wildcardIdxs))
		jobs := make(chan int, len(wildcardIdxs))
		for _, idx := range wildcardIdxs {
			jobs <- idx
		}
		close(jobs)
		dialer := net.Dialer{Timeout: probeDialBudget}
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					if parentCtx.Err() != nil {
						return
					}
					dctx, cancel := context.WithTimeout(parentCtx, probeDialBudget)
					conn, err := dialer.DialContext(dctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(targets[idx].Port)))
					cancel()
					if err == nil {
						_ = conn.Close()
						targets[idx].Host = "127.0.0.1"
						targets[idx].URL = FormatLoopbackURL("127.0.0.1", targets[idx].Port)
					}
				}
			}()
		}
		wg.Wait()
	}

	// Probe all auto-discovered listeners for HTTP so non-HTTP workspace daemons (emulator gRPC,
	// netsimd, Gradle RMI, IDE IPC) never leak into preview/list. Cold-compiling web dev servers
	// on preferred workspace ports retain bounded timeout grace via shouldKeepProbedTarget.
	if len(targets) > 0 {
		keep := make([]bool, len(targets))
		workers := min(8, len(targets))
		jobs := make(chan int, len(targets))
		for i := range targets {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					if parentCtx.Err() != nil {
						return
					}
					outcome := probeLoopbackHTTPOutcome(parentCtx, targets[idx].Host, targets[idx].Port)
					if shouldKeepProbedTarget(targets[idx], outcome) {
						keep[idx] = true
					}
				}
			}()
		}
		wg.Wait()
		filtered := targets[:0]
		for i, target := range targets {
			if keep[i] {
				filtered = append(filtered, target)
			}
		}
		targets = filtered
	}
	return targets
}
