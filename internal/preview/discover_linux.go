//go:build linux

package preview

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const ephemeralPortStart = 32768

type procListener struct {
	host     string
	port     int
	inode    string
	wildcard bool
}

type procInfo struct {
	comm    string
	exe     string
	cwd     string
	cmdline string
}

func readProcCmdline(pidDir string) (exe string, cmdline string) {
	f, err := os.Open(filepath.Join(pidDir, "cmdline"))
	if err != nil {
		return "", ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 32768))
	if err != nil || len(data) == 0 {
		return "", ""
	}
	arg0Bytes := data
	if idx := bytes.IndexByte(data, 0); idx >= 0 {
		arg0Bytes = data[:idx]
	}
	arg0 := strings.TrimSpace(string(arg0Bytes))
	if arg0 != "" {
		exe = SanitizeLabel(filepath.Base(arg0))
	}
	cmdline = strings.TrimSpace(string(bytes.ReplaceAll(data, []byte{0}, []byte{' '})))
	return exe, cmdline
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
		exe, cmdline := readProcCmdline(pidDir)
		cwd, _ := os.Readlink(filepath.Join(pidDir, "cwd"))
		info := procInfo{comm: comm, exe: exe, cwd: cwd, cmdline: cmdline}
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
		if isExcludedProcess(info.comm, info.exe, info.cmdline) {
			continue
		}
		wsMatch := workspace != "" && workspacesMatch(workspace, info.cwd)
		// Drop OS-ephemeral high ports (>= 32768) outside the active workspace; internal IDE/tunnel
		// IPC sockets bind ephemeral ports, while users can still manually register any custom port.
		if !wsMatch && ln.port >= ephemeralPortStart {
			continue
		}
		displayProc := SanitizeLabel(cleanProcessName(info.comm, info.exe))
		if displayProc == "" {
			displayProc = info.comm
		}
		label := fmt.Sprintf("%s · :%d", displayProc, ln.port)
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
			Process:        displayProc,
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
	return finalizeDiscoveredTargets(ctx, targets, wildcardByPort)
}
