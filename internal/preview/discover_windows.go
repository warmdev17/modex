//go:build windows

package preview

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowsEphemeralPortStart = 49152
	tcpTableOwnerPIDListener  = 3
	mibTCPStateListen         = 2
	afInet                    = 2
	afInet6                   = 23
	maxTCPTableBytes          = 16 << 20
	tcp4RowSize               = 24
	tcp6RowSize               = 56
)

var (
	modIphlpapi             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIphlpapi.NewProc("GetExtendedTcpTable")
)

type winTCPListener struct {
	host     string
	port     int
	pid      uint32
	wildcard bool
}

func decodeNetworkPort(raw uint32) int {
	return int((raw&0xff)<<8 | (raw>>8)&0xff)
}

func getExtendedTcpTable(af uint32) ([]byte, error) {
	size := uint32(16 * 1024)
	for attempt := 0; attempt < 4; attempt++ {
		buf := make([]byte, size)
		r1, _, _ := procGetExtendedTcpTable.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)),
			0,
			uintptr(af),
			tcpTableOwnerPIDListener,
			0,
		)
		if r1 == 0 {
			if size > uint32(len(buf)) {
				size = uint32(len(buf))
			}
			return buf[:size], nil
		}
		if r1 == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) && size >= 4 && size <= maxTCPTableBytes {
			next := size + 4096
			if next < size || next > maxTCPTableBytes {
				next = maxTCPTableBytes
			}
			size = next
			continue
		}
		return nil, fmt.Errorf("GetExtendedTcpTable(%d): win32 error %d", af, r1)
	}
	return nil, fmt.Errorf("GetExtendedTcpTable(%d): buffer size exceeded retries", af)
}

func classifyWinLoopbackV4(addr []byte) (host string, wildcard bool, ok bool) {
	if len(addr) != 4 {
		return "", false, false
	}
	if addr[0] == 127 && addr[1] == 0 && addr[2] == 0 && addr[3] == 1 {
		return "127.0.0.1", false, true
	}
	if addr[0] == 0 && addr[1] == 0 && addr[2] == 0 && addr[3] == 0 {
		return "127.0.0.1", true, true
	}
	return "", false, false
}

func classifyWinLoopbackV6(addr []byte) (host string, wildcard bool, ok bool) {
	if len(addr) != 16 {
		return "", false, false
	}
	allZeroPrefix := true
	for i := 0; i < 10; i++ {
		if addr[i] != 0 {
			allZeroPrefix = false
			break
		}
	}
	if !allZeroPrefix {
		return "", false, false
	}
	// ::ffff:127.0.0.1
	if addr[10] == 0xff && addr[11] == 0xff {
		if addr[12] == 127 && addr[13] == 0 && addr[14] == 0 && addr[15] == 1 {
			return "127.0.0.1", false, true
		}
		return "", false, false
	}
	// :: or ::1
	for i := 10; i < 15; i++ {
		if addr[i] != 0 {
			return "", false, false
		}
	}
	if addr[15] == 0 {
		return "::1", true, true
	}
	if addr[15] == 1 {
		return "::1", false, true
	}
	return "", false, false
}

func parseExtendedTCP4Table(buf []byte) []winTCPListener {
	if len(buf) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(buf[0:4]))
	maxRows := (len(buf) - 4) / tcp4RowSize
	if count <= 0 || maxRows <= 0 {
		return nil
	}
	if count > maxRows {
		count = maxRows
	}
	out := make([]winTCPListener, 0, count)
	for i := 0; i < count; i++ {
		row := buf[4+i*tcp4RowSize : 4+(i+1)*tcp4RowSize]
		state := binary.LittleEndian.Uint32(row[0:4])
		if state != mibTCPStateListen {
			continue
		}
		pid := binary.LittleEndian.Uint32(row[20:24])
		if pid == 0 || pid == 4 {
			continue
		}
		port := decodeNetworkPort(binary.LittleEndian.Uint32(row[8:12]))
		if port < 1024 || port >= windowsEphemeralPortStart {
			continue
		}
		host, wildcard, ok := classifyWinLoopbackV4(row[4:8])
		if !ok {
			continue
		}
		out = append(out, winTCPListener{
			host:     host,
			port:     port,
			pid:      pid,
			wildcard: wildcard,
		})
	}
	return out
}

func parseExtendedTCP6Table(buf []byte) []winTCPListener {
	if len(buf) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(buf[0:4]))
	maxRows := (len(buf) - 4) / tcp6RowSize
	if count <= 0 || maxRows <= 0 {
		return nil
	}
	if count > maxRows {
		count = maxRows
	}
	out := make([]winTCPListener, 0, count)
	for i := 0; i < count; i++ {
		row := buf[4+i*tcp6RowSize : 4+(i+1)*tcp6RowSize]
		state := binary.LittleEndian.Uint32(row[48:52])
		if state != mibTCPStateListen {
			continue
		}
		pid := binary.LittleEndian.Uint32(row[52:56])
		if pid == 0 || pid == 4 {
			continue
		}
		port := decodeNetworkPort(binary.LittleEndian.Uint32(row[20:24]))
		if port < 1024 || port >= windowsEphemeralPortStart {
			continue
		}
		host, wildcard, ok := classifyWinLoopbackV6(row[0:16])
		if !ok {
			continue
		}
		out = append(out, winTCPListener{
			host:     host,
			port:     port,
			pid:      pid,
			wildcard: wildcard,
		})
	}
	return out
}

func stripExecutableExt(name string) string {
	if len(name) >= 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
		return name[:len(name)-4]
	}
	return name
}

func resolveWindowsProcess(pid uint32, mySID *windows.SID) (string, bool) {
	if pid == 0 || pid == 4 || mySID == nil {
		return "", false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)

	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return "", false
	}
	defer tok.Close()

	tu, err := tok.GetTokenUser()
	if err != nil || tu == nil || tu.User.Sid == nil || !tu.User.Sid.Equals(mySID) {
		return "", false
	}

	buf := make([]uint16, 512)
	n := uint32(len(buf))
	err = windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
	if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		buf = make([]uint16, 32768)
		n = uint32(len(buf))
		err = windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
	}
	if err != nil || n == 0 || int(n) > len(buf) {
		return "", false
	}
	base := filepath.Base(windows.UTF16ToString(buf[:n]))
	proc := SanitizeLabel(stripExecutableExt(base))
	if proc == "" {
		return "", false
	}
	return proc, true
}

// DiscoverLoopback inspects same-user local TCP listening sockets via Win32
// GetExtendedTcpTable without spawning subprocesses and returns candidate
// loopback preview targets.
func DiscoverLoopback(ctx context.Context, _ string, excludePorts map[int]bool) []Target {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || tu == nil || tu.User.Sid == nil {
		return nil
	}
	mySID := tu.User.Sid

	var listeners []winTCPListener
	if buf, err := getExtendedTcpTable(afInet); err == nil {
		listeners = append(listeners, parseExtendedTCP4Table(buf)...)
	}
	if buf, err := getExtendedTcpTable(afInet6); err == nil {
		listeners = append(listeners, parseExtendedTCP6Table(buf)...)
	}
	if len(listeners) == 0 {
		return nil
	}

	// Merge IPv4 + IPv6 listeners per port, preferring 127.0.0.1 over ::1.
	byPort := make(map[int]winTCPListener, len(listeners))
	for _, ln := range listeners {
		if IsExcludedPort(ln.port, excludePorts) {
			continue
		}
		existing, ok := byPort[ln.port]
		if !ok || (existing.host != "127.0.0.1" && ln.host == "127.0.0.1") {
			byPort[ln.port] = ln
		}
	}
	if len(byPort) == 0 {
		return nil
	}

	type procCacheEntry struct {
		name string
		ok   bool
	}
	procCache := make(map[uint32]procCacheEntry, len(byPort))
	targets := make([]Target, 0, len(byPort))
	wildcardByPort := make(map[int]bool, len(byPort))

	for _, ln := range byPort {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		entry, cached := procCache[ln.pid]
		if !cached {
			name, ok := resolveWindowsProcess(ln.pid, mySID)
			entry = procCacheEntry{name: name, ok: ok}
			procCache[ln.pid] = entry
		}
		// Fail closed if process owner/name cannot be verified for the current user.
		if !entry.ok || isExcludedProcess(entry.name, entry.name, "") {
			continue
		}
		label := fmt.Sprintf("%s · :%d", entry.name, ln.port)
		targets = append(targets, Target{
			ID:        fmt.Sprintf("det_%d", ln.port),
			URL:       FormatLoopbackURL(ln.host, ln.port),
			Host:      ln.host,
			Port:      ln.port,
			Label:     SanitizeLabel(label),
			Source:    SourceDetected,
			Listening: true,
			Process:   entry.name,
		})
		wildcardByPort[ln.port] = ln.wildcard
	}
	if len(targets) == 0 {
		return nil
	}
	return finalizeDiscoveredTargets(ctx, targets, wildcardByPort)
}
