//go:build windows

package preview

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"
)

func buildSyntheticTCP4Table(rows [][6]uint32, overrideCount *uint32) []byte {
	count := uint32(len(rows))
	if overrideCount != nil {
		count = *overrideCount
	}
	buf := make([]byte, 4+len(rows)*tcp4RowSize)
	binary.LittleEndian.PutUint32(buf[0:4], count)
	for i, r := range rows {
		off := 4 + i*tcp4RowSize
		binary.LittleEndian.PutUint32(buf[off+0:off+4], r[0])  // State
		binary.LittleEndian.PutUint32(buf[off+4:off+8], r[1])  // LocalAddr
		binary.LittleEndian.PutUint32(buf[off+8:off+12], r[2]) // LocalPort (network byte order in low 16 bits)
		binary.LittleEndian.PutUint32(buf[off+12:off+16], r[3])
		binary.LittleEndian.PutUint32(buf[off+16:off+20], r[4])
		binary.LittleEndian.PutUint32(buf[off+20:off+24], r[5]) // OwningPID
	}
	return buf
}

func encodeNetPort(port int) uint32 {
	return uint32((port>>8)&0xff) | uint32((port&0xff)<<8)
}

func buildSyntheticTCP6Row(local [16]byte, port int, state, pid uint32) []byte {
	row := make([]byte, tcp6RowSize)
	copy(row[0:16], local[:])
	binary.LittleEndian.PutUint32(row[20:24], encodeNetPort(port))
	binary.LittleEndian.PutUint32(row[48:52], state)
	binary.LittleEndian.PutUint32(row[52:56], pid)
	return row
}

func TestParseExtendedTCP4TableEndiannessAndFiltering(t *testing.T) {
	ipLoopback := binary.LittleEndian.Uint32([]byte{127, 0, 0, 1})
	ipWildcard := uint32(0)
	ipLAN := binary.LittleEndian.Uint32([]byte{192, 168, 1, 50})

	rows := [][6]uint32{
		{mibTCPStateListen, ipLoopback, encodeNetPort(5173), 0, 0, 1001}, // keep
		{mibTCPStateListen, ipWildcard, encodeNetPort(3000), 0, 0, 1002}, // keep wildcard
		{mibTCPStateListen, ipLoopback, encodeNetPort(80), 0, 0, 1003},   // skip < 1024
		{mibTCPStateListen, ipLoopback, encodeNetPort(49152), 0, 0, 1004},
		{5, ipLoopback, encodeNetPort(8080), 0, 0, 1005},                // skip non-LISTEN (ESTABLISHED)
		{mibTCPStateListen, ipLAN, encodeNetPort(8081), 0, 0, 1006},     // skip non-loopback
		{mibTCPStateListen, ipLoopback, encodeNetPort(8082), 0, 0, 4},   // skip System PID 4
		{mibTCPStateListen, ipLoopback, encodeNetPort(8083), 0, 0, 0},   // skip Idle PID 0
	}
	got := parseExtendedTCP4Table(buildSyntheticTCP4Table(rows, nil))
	if len(got) != 2 {
		t.Fatalf("expected 2 IPv4 listeners (5173, 3000), got %+v", got)
	}
	if got[0].host != "127.0.0.1" || got[0].port != 5173 || got[0].pid != 1001 || got[0].wildcard {
		t.Fatalf("unexpected listener 0: %+v", got[0])
	}
	if got[1].host != "127.0.0.1" || got[1].port != 3000 || got[1].pid != 1002 || !got[1].wildcard {
		t.Fatalf("unexpected listener 1: %+v", got[1])
	}

	// Truncated buffer / inflated header count must never panic.
	inflated := uint32(9999)
	truncated := buildSyntheticTCP4Table(rows[:2], &inflated)
	gotTrunc := parseExtendedTCP4Table(truncated[:4+tcp4RowSize+5])
	if len(gotTrunc) != 1 || gotTrunc[0].port != 5173 {
		t.Fatalf("expected safe parse of 1 complete row from truncated buffer, got %+v", gotTrunc)
	}
	if parseExtendedTCP4Table([]byte{1, 2}) != nil {
		t.Fatalf("expected nil on short header buffer")
	}
}

func TestParseExtendedTCP6TableAddressesAndTruncation(t *testing.T) {
	var addrLoopback [16]byte
	addrLoopback[15] = 1
	var addrWildcard [16]byte
	addrMapped := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 127, 0, 0, 1}
	addrGlobal := [16]byte{0x20, 0x01, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}

	rows := [][]byte{
		buildSyntheticTCP6Row(addrLoopback, 4173, mibTCPStateListen, 2001),
		buildSyntheticTCP6Row(addrWildcard, 8080, mibTCPStateListen, 2002),
		buildSyntheticTCP6Row(addrMapped, 5173, mibTCPStateListen, 2003),
		buildSyntheticTCP6Row(addrGlobal, 9000, mibTCPStateListen, 2004),
		buildSyntheticTCP6Row(addrLoopback, 55000, mibTCPStateListen, 2005),
	}
	buf := make([]byte, 4+len(rows)*tcp6RowSize)
	binary.LittleEndian.PutUint32(buf[0:4], 999) // inflated count
	for i, r := range rows {
		copy(buf[4+i*tcp6RowSize:], r)
	}

	got := parseExtendedTCP6Table(buf)
	if len(got) != 3 {
		t.Fatalf("expected 3 IPv6 listeners (::1, ::, ::ffff:127.0.0.1), got %+v", got)
	}
	if got[0].host != "::1" || got[0].port != 4173 || got[0].wildcard {
		t.Fatalf("unexpected ::1 listener: %+v", got[0])
	}
	if got[1].host != "::1" || got[1].port != 8080 || !got[1].wildcard {
		t.Fatalf("unexpected :: listener: %+v", got[1])
	}
	if got[2].host != "127.0.0.1" || got[2].port != 5173 || got[2].wildcard {
		t.Fatalf("unexpected ::ffff:127.0.0.1 listener: %+v", got[2])
	}
}

func TestWindowsProcessExclusions(t *testing.T) {
	for _, excluded := range []string{
		"svchost.exe",
		"SVCHOST.EXE",
		"msedgewebview2.exe",
		"modex-host.exe",
		"adb.exe",
	} {
		if !isExcludedProcess(excluded, excluded, "") {
			t.Fatalf("expected %q to be excluded", excluded)
		}
	}
	for _, allowed := range []string{"node.exe", "python.exe", "vite"} {
		if isExcludedProcess(allowed, allowed, "") {
			t.Fatalf("expected %q not to be excluded", allowed)
		}
		if !isKnownWebDevRuntime(allowed) {
			t.Fatalf("expected %q to be recognized as known web dev runtime", allowed)
		}
	}
}

func TestWindowsForeignOrExcludedIPv4DoesNotShadowSameUserIPv6(t *testing.T) {
	listeners := []winTCPListener{
		// Different user / unresolvable process holding 127.0.0.1:3000 first
		{host: "127.0.0.1", port: 3000, pid: 9991},
		// Excluded daemon holding 127.0.0.1:3001 first
		{host: "127.0.0.1", port: 3001, pid: 9992},
		// Current user's dev servers on [::1]:3000 and [::1]:3001
		{host: "::1", port: 3000, pid: 2001},
		{host: "::1", port: 3001, pid: 2002},
	}
	resolve := func(pid uint32) (string, bool) {
		switch pid {
		case 9991:
			return "", false // different user / ACCESS_DENIED
		case 9992:
			return "svchost", true // excluded daemon
		case 2001:
			return "node", true
		case 2002:
			return "vite", true
		default:
			return "", false
		}
	}
	targets, _ := buildWindowsTargets(listeners, nil, resolve)
	if len(targets) != 2 {
		t.Fatalf("expected 2 IPv6 targets preserved when foreign/excluded IPv4 listeners share ports, got %+v", targets)
	}
	byPort := map[int]Target{}
	for _, target := range targets {
		byPort[target.Port] = target
	}
	if byPort[3000].Host != "::1" || byPort[3000].Process != "node" {
		t.Fatalf("expected [::1]:3000 node preserved, got %+v", byPort[3000])
	}
	if byPort[3001].Host != "::1" || byPort[3001].Process != "vite" {
		t.Fatalf("expected [::1]:3001 vite preserved, got %+v", byPort[3001])
	}
}

func listenFreeFixedPort(t *testing.T, start int) (net.Listener, int) {
	t.Helper()
	for p := start; p < start+200; p++ {
		ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			return ln, p
		}
	}
	t.Fatalf("no free non-ephemeral test port found starting at %d", start)
	return nil, 0
}

func TestDiscoverLoopbackLiveWindowsHTTPAndExclusions(t *testing.T) {
	httpLn, httpPort := listenFreeFixedPort(t, 18080)
	defer httpLn.Close()
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
	}
	go func() { _ = srv.Serve(httpLn) }()
	defer srv.Close()

	rawLn, rawPort := listenFreeFixedPort(t, httpPort+1)
	defer rawLn.Close()
	go func() {
		for {
			conn, err := rawLn.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("NOTHTTP\r\n"))
			_ = conn.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	found := DiscoverLoopback(ctx, "", nil)
	var httpTarget *Target
	for i := range found {
		if found[i].Port == rawPort {
			t.Fatalf("expected non-HTTP listener on port %d to be filtered out, got %+v", rawPort, found)
		}
		if found[i].Port == httpPort {
			httpTarget = &found[i]
		}
	}
	if httpTarget == nil {
		t.Fatalf("expected DiscoverLoopback to detect live HTTP listener on port %d, got %+v", httpPort, found)
	}
	if !httpTarget.Listening || httpTarget.Source != SourceDetected || httpTarget.Host != "127.0.0.1" {
		t.Fatalf("unexpected discovered target: %+v", *httpTarget)
	}

	filtered := DiscoverLoopback(ctx, "", map[int]bool{httpPort: true})
	for _, item := range filtered {
		if item.Port == httpPort {
			t.Fatalf("expected excluded port %d omitted from discovery", httpPort)
		}
	}
}
