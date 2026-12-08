//go:build linux

package preview

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type procListener struct {
	host  string
	port  int
	inode string
}

type procInfo struct {
	comm string
	cwd  string
}

var excludedProcessNames = map[string]bool{
	"modex":        true,
	"modex-host":   true,
	"modex-relay":  true,
	"opencode":     true,
	"codex":        true,
	"agy":          true,
	"claude":       true,
	"sshd":         true,
	"adb":          true,
	"gitnexus":     true,
	"postgres":     true,
	"redis-server": true,
	"mysqld":       true,
	"mariadbd":     true,
	"mongod":       true,
	"ollama":       true,
	"dockerd":      true,
	"containerd":   true,
	"systemd":      true,
	"dbus-daemon":  true,
	"pulseaudio":   true,
	"pipewire":     true,
	"xorg":         true,
	"xwayland":     true,
	"gvfsd":        true,
	"chrome":       true,
	"chromium":     true,
	"firefox":      true,
}

var excludedDefaultPorts = map[int]bool{
	5037:  true, // ADB server
	5432:  true, // PostgreSQL
	6379:  true, // Redis
	3306:  true, // MySQL/MariaDB
	27017: true, // MongoDB
	11434: true, // Ollama
	9222:  true, // Chrome DevTools
	49374: true, // OpenCode default service
}

var preferredDevPorts = map[int]bool{
	3000: true, 3001: true, 3002: true, 3333: true,
	4000: true, 4173: true, 4200: true, 4321: true,
	5000: true, 5173: true, 5174: true, 5175: true, 5500: true,
	6006: true, 8000: true, 8080: true, 8081: true, 8787: true, 8888: true, 9000: true,
}

func isLoopbackOrWildcardHex(hexIP string, ipv6 bool) (string, bool) {
	upper := strings.ToUpper(hexIP)
	if !ipv6 {
		switch upper {
		case "0100007F", "7F000001", "00000000":
			return "127.0.0.1", true
		default:
			return "", false
		}
	}
	switch upper {
	case "00000000000000000000000001000000", "00000000000000000000000000000001", "00000000000000000000000000000000":
		return "::1", true
	case "0000000000000000FFFF00000100007F", "00000000000000000000FFFF7F000001":
		return "127.0.0.1", true
	default:
		return "", false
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
		host, ok := isLoopbackOrWildcardHex(localParts[0], ipv6)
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
			host:  host,
			port:  int(port64),
			inode: inode,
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
	deadline := time.Now().Add(450 * time.Millisecond)
	for _, entry := range entries {
		if len(result) == len(wanted) || time.Now().After(deadline) {
			break
		}
		if ctx != nil && ctx.Err() != nil {
			break
		}
		name := entry.Name()
		if !entry.IsDir() || len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		pidDir := filepath.Join("/proc", name)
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
		for _, fd := range fds {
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
		if excludedDefaultPorts[ln.port] || (excludePorts != nil && excludePorts[ln.port]) {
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
	targets := make([]Target, 0, len(byPort))
	for _, ln := range byPort {
		info := infos[ln.inode]
		procLower := strings.ToLower(info.comm)
		if procLower != "" && excludedProcessNames[procLower] {
			continue
		}
		host := ln.host
		// Dual-stack wildcard IPv6 sockets on Linux accept 127.0.0.1 too; probe to pick the cleanest loopback host.
		if host == "::1" {
			if probed, ok := ProbeLoopback(ctx, "127.0.0.1", ln.port); ok {
				host = probed
			}
		}
		wsMatch := workspace != "" && workspacesMatch(workspace, info.cwd)
		label := fmt.Sprintf(":%d", ln.port)
		if info.comm != "" {
			label = fmt.Sprintf("%s · :%d", info.comm, ln.port)
		}
		targets = append(targets, Target{
			ID:             fmt.Sprintf("det_%d", ln.port),
			Workspace:      info.cwd,
			URL:            FormatLoopbackURL(host, ln.port),
			Host:           host,
			Port:           ln.port,
			Label:          SanitizeLabel(label),
			Source:         SourceDetected,
			Listening:      true,
			WorkspaceMatch: wsMatch,
			Process:        info.comm,
		})
	}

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
	return targets
}
