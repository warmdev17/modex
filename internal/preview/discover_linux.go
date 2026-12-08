//go:build linux

package preview

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type procListener struct {
	host     string
	port     int
	inode    string
	wildcard bool
}

type procInfo struct {
	comm string
	cwd  string
}

var excludedProcessNames = map[string]bool{
	"modex":           true,
	"modex-host":      true,
	"modex-relay":     true,
	"modex-relay-hos": true, // TASK_COMM_LEN (15-byte) truncation of modex-relay-host
	"opencode":        true,
	"codex":           true,
	"agy":             true,
	"claude":          true,
	"sshd":            true,
	"sshd-session":    true, // OpenSSH 9.8+
	"adb":             true,
	"gitnexus":        true,
	"postgres":        true,
	"redis-server":    true,
	"mysqld":          true,
	"mariadbd":        true,
	"mongod":          true,
	"ollama":          true,
	"dockerd":         true,
	"containerd":      true,
	"systemd":         true,
	"dbus-daemon":     true,
	"pulseaudio":      true,
	"pipewire":        true,
	"xorg":            true,
	"xwayland":        true,
	"gvfsd":           true,
	"chrome":          true,
	"chromium":        true,
	"firefox":         true,
}

var preferredDevPorts = map[int]bool{
	3000: true, 3001: true, 3002: true, 3333: true,
	4000: true, 4173: true, 4200: true, 4321: true,
	5000: true, 5173: true, 5174: true, 5175: true, 5500: true,
	6006: true, 8000: true, 8080: true, 8081: true, 8787: true, 8888: true, 9000: true,
}

func isLoopbackOrWildcardHex(hexIP string, ipv6 bool) (host string, wildcard bool, ok bool) {
	upper := strings.ToUpper(hexIP)
	if !ipv6 {
		switch upper {
		case "0100007F", "7F000001":
			return "127.0.0.1", false, true
		case "00000000":
			return "127.0.0.1", true, true
		default:
			return "", false, false
		}
	}
	switch upper {
	case "00000000000000000000000001000000", "00000000000000000000000000000001":
		return "::1", false, true
	case "00000000000000000000000000000000":
		return "::1", true, true
	case "0000000000000000FFFF00000100007F", "00000000000000000000FFFF7F000001":
		return "127.0.0.1", false, true
	default:
		return "", false, false
	}
}

func parseProcNetTCP(data []byte, ipv6 bool, myUID int) []procListener {
	var out []procListener
	scanner := bufio.NewScanner(bytes.NewReader(data))
	first := true
	for scanner.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 {
			continue
		}
		// State 0A = TCP_LISTEN.
		if !strings.EqualFold(fields[3], "0A") {
			continue
		}
		uid, err := strconv.Atoi(fields[7])
		if err != nil || uid != myUID {
			continue
		}
		localParts := strings.Split(fields[1], ":")
		if len(localParts) != 2 {
			continue
		}
		host, wildcard, ok := isLoopbackOrWildcardHex(localParts[0], ipv6)
		if !ok {
			continue
		}
		port64, err := strconv.ParseInt(localParts[1], 16, 32)
		if err != nil || port64 < 1024 || port64 > 65535 {
			continue
		}
		inode := fields[9]
		if inode == "" || inode == "0" {
			continue
		}
		out = append(out, procListener{
			host:     host,
			port:     int(port64),
			inode:    inode,
			wildcard: wildcard,
		})
	}
	return out
}

func resolveInodes(ctx context.Context, wanted map[string]bool, myUID int) map[string]procInfo {
	result := make(map[string]procInfo, len(wanted))
	if len(wanted) == 0 {
		return result
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return result
	}
	// Scan descending PID order so recently started dev servers resolve first within the budget.
	pids := make([]int, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if pid, err := strconv.Atoi(entry.Name()); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(pids)))

	deadline := time.Now().Add(450 * time.Millisecond)
	for _, pid := range pids {
		if len(result) == len(wanted) || time.Now().After(deadline) {
			break
		}
		if ctx != nil && ctx.Err() != nil {
			break
		}
		pidDir := filepath.Join("/proc", strconv.Itoa(pid))
		fi, err := os.Stat(pidDir)
		if err != nil {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != myUID {
			continue
		}
		fdDir := filepath.Join(pidDir, "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		matchedInodes := make([]string, 0, 2)
		for idx, fd := range fds {
			if idx&63 == 0 {
				if time.Now().After(deadline) || (ctx != nil && ctx.Err() != nil) {
					break
				}
			}
			link, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil || !strings.HasPrefix(link, "socket:[") || !strings.HasSuffix(link, "]") {
				continue
			}
			inode := link[len("socket:[") : len(link)-1]
			if wanted[inode] {
				if _, already := result[inode]; !already {
					matchedInodes = append(matchedInodes, inode)
				}
			}
		}
		if len(matchedInodes) == 0 {
			continue
		}
		commRaw, _ := os.ReadFile(filepath.Join(pidDir, "comm"))
		comm := SanitizeLabel(string(commRaw))
		cwd, _ := os.Readlink(filepath.Join(pidDir, "cwd"))
		info := procInfo{comm: comm, cwd: cwd}
		for _, inode := range matchedInodes {
			result[inode] = info
		}
	}
	return result
}

func filterResolvedListeners(listeners []procListener, infos map[string]procInfo, workspace string) []Target {
	targets := make([]Target, 0, len(listeners))
	for _, ln := range listeners {
		info, ok := infos[ln.inode]
		// Fail closed if process metadata could not be resolved before the /proc deadline,
		// preventing excluded internal daemons from leaking into preview/list.
		if !ok || info.comm == "" {
			continue
		}
		if excludedProcessNames[strings.ToLower(info.comm)] {
			continue
		}
		wsMatch := workspace != "" && workspacesMatch(workspace, info.cwd)
		label := fmt.Sprintf("%s · :%d", info.comm, ln.port)
		targets = append(targets, Target{
			ID:             fmt.Sprintf("det_%d", ln.port),
			Workspace:      info.cwd,
			URL:            FormatLoopbackURL(ln.host, ln.port),
			Host:           ln.host,
			Port:           ln.port,
			Label:          SanitizeLabel(label),
			Source:         SourceDetected,
			Listening:      true,
			WorkspaceMatch: wsMatch,
			Process:        info.comm,
		})
	}
	return targets
}

// DiscoverLoopback inspects same-UID local TCP listening sockets from /proc
// without spawning subprocesses and returns candidate loopback preview targets.
func DiscoverLoopback(ctx context.Context, workspace string, excludePorts map[int]bool) []Target {
	myUID := os.Getuid()
	var listeners []procListener
	if data, err := os.ReadFile("/proc/net/tcp"); err == nil {
		listeners = append(listeners, parseProcNetTCP(data, false, myUID)...)
	}
	if data, err := os.ReadFile("/proc/net/tcp6"); err == nil {
		listeners = append(listeners, parseProcNetTCP(data, true, myUID)...)
	}
	if len(listeners) == 0 {
		return nil
	}

	// Merge IPv4 + IPv6 listeners per port, preferring 127.0.0.1 over ::1.
	byPort := make(map[int]procListener, len(listeners))
	wantedInodes := make(map[string]bool, len(listeners))
	for _, ln := range listeners {
		if IsExcludedPort(ln.port, excludePorts) {
			continue
		}
		existing, ok := byPort[ln.port]
		if !ok || (existing.host != "127.0.0.1" && ln.host == "127.0.0.1") {
			byPort[ln.port] = ln
		}
		wantedInodes[ln.inode] = true
	}
	if len(byPort) == 0 {
		return nil
	}

	infos := resolveInodes(ctx, wantedInodes, myUID)
	mergedListeners := make([]procListener, 0, len(byPort))
	wildcardByPort := make(map[int]bool, len(byPort))
	for _, ln := range byPort {
		mergedListeners = append(mergedListeners, ln)
		wildcardByPort[ln.port] = ln.wildcard
	}
	targets := filterResolvedListeners(mergedListeners, infos, workspace)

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

	// Only probe IPv4 loopback for dual-stack wildcard IPv6 (::) sockets after capping to MaxTargets;
	// explicit [::1] sockets never accept IPv4 and must never be rewritten onto another UID's 127.0.0.1 listener.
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
					if ctx != nil && ctx.Err() != nil {
						return
					}
					dctx, cancel := context.WithTimeout(ctx, probeDialBudget)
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
	return targets
}
