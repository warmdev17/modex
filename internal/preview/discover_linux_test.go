//go:build linux

package preview

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseProcNetTCPAndWildcardAndFiltering(t *testing.T) {
	tcp4 := []byte(`  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1435 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 11111 1 00000000 100 0 0 10 0
   1: 00000000:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00:00000000  1000        0 22222 1 00000000 100 0 0 10 0
   2: 0100007F:1436 00000000:0000 01 00000000:00000000 00:00000000 00:00000000  1000        0 33333 1 00000000 100 0 0 10 0
   3: 0100007F:1437 00000000:0000 0A 00000000:00000000 00:00000000 00:00000000   999        0 44444 1 00000000 100 0 0 10 0
   4: 0501A8C0:1438 00000000:0000 0A 00000000:00000000 00:00000000 00:00000000  1000        0 55555 1 00000000 100 0 0 10 0
   5: 0100007F:0050 00000000:0000 0A 00000000:00000000 00:00000000 00:00000000  1000        0 66666 1 00000000 100 0 0 10 0
`)
	got4 := parseProcNetTCP(tcp4, false, 1000)
	if len(got4) != 2 {
		t.Fatalf("expected 2 tcp4 listeners (5173 & 3000), got %+v", got4)
	}
	if got4[0].port != 5173 || got4[0].host != "127.0.0.1" || got4[0].wildcard || got4[0].inode != "11111" {
		t.Fatalf("unexpected listener 0: %+v", got4[0])
	}
	if got4[1].port != 3000 || got4[1].host != "127.0.0.1" || !got4[1].wildcard || got4[1].inode != "22222" {
		t.Fatalf("unexpected listener 1: %+v", got4[1])
	}

	tcp6 := []byte(`  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000001000000:104D 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 77777 1 00000000 100 0 0 10 0
   1: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 88888 1 00000000 100 0 0 10 0
   2: 0000000000000000FFFF00000100007F:1435 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 99999 1 00000000 100 0 0 10 0
`)
	got6 := parseProcNetTCP(tcp6, true, 1000)
	if len(got6) != 3 {
		t.Fatalf("expected 3 tcp6 listeners (::1, ::, ::ffff:127.0.0.1), got %+v", got6)
	}
	if got6[0].port != 4173 || got6[0].host != "::1" || got6[0].wildcard {
		t.Fatalf("unexpected explicit ::1 listener: %+v", got6[0])
	}
	if got6[1].port != 8080 || got6[1].host != "::1" || !got6[1].wildcard {
		t.Fatalf("unexpected wildcard :: listener: %+v", got6[1])
	}
	if got6[2].port != 5173 || got6[2].host != "127.0.0.1" || got6[2].wildcard {
		t.Fatalf("unexpected ipv4-mapped ipv6 listener: %+v", got6[2])
	}
}

func TestFilterResolvedListenersExcludesUnresolvedAndInternalDaemons(t *testing.T) {
	listeners := []procListener{
		{host: "127.0.0.1", port: 5173, inode: "1"},
		{host: "127.0.0.1", port: 5174, inode: "2"},
		{host: "127.0.0.1", port: 5175, inode: "3"},
		{host: "127.0.0.1", port: 5176, inode: "4"},
		{host: "127.0.0.1", port: 5177, inode: "5"},
	}
	infos := map[string]procInfo{
		"1": {comm: "vite", cwd: "/work"},
		"2": {comm: "modex-relay-hos", cwd: "/work"},
		"3": {comm: "sshd-session", cwd: "/work"},
		"4": {comm: "", cwd: "/work"},
		// inode "5" intentionally unresolved (simulating /proc deadline expiry)
	}
	got := filterResolvedListeners(listeners, infos, "/work")
	if len(got) != 1 || got[0].Port != 5173 || got[0].Process != "vite" {
		t.Fatalf("expected only vite on 5173 after filtering internal & unresolved daemons, got %+v", got)
	}
}

func TestFilterResolvedListenersExcludesDesktopDaemonsEphemeralPortsAndCleansLabels(t *testing.T) {
	listeners := []procListener{
		{host: "127.0.0.1", port: 3001, inode: "1"},
		{host: "127.0.0.1", port: 1716, inode: "2"},
		{host: "127.0.0.1", port: 3773, inode: "3"},
		{host: "127.0.0.1", port: 36201, inode: "4"},
		{host: "127.0.0.1", port: 37057, inode: "5"},
		{host: "127.0.0.1", port: 40835, inode: "6"},
		{host: "127.0.0.1", port: 43007, inode: "7"},
		{host: "127.0.0.1", port: 44555, inode: "8"},
		{host: "127.0.0.1", port: 44556, inode: "9"},
	}
	infos := map[string]procInfo{
		"1": {comm: "next-server (v1", exe: "next-server", cwd: "/work"},
		"2": {comm: "kdeconnectd", exe: "kdeconnectd", cwd: "/home/user"},
		"3": {comm: "node-MainThread", exe: "t3", cwd: "/home/user"},
		"4": {comm: "language_server", exe: "language_server_linux_x64", cwd: "/home/user"},
		"5": {comm: "cloudflared", exe: "cloudflared", cwd: "/home/user"},
		"6": {comm: "antigravity", exe: "antigravity", cwd: "/home/user"},
		"7": {comm: "prettierd", exe: "prettierd", cwd: "/home/user"},
		"8": {comm: "custom-ipc", exe: "custom-ipc", cwd: "/other"},
		"9": {comm: "vite", exe: "vite", cwd: "/work"},
	}
	got := filterResolvedListeners(listeners, infos, "/work")
	if len(got) != 2 {
		t.Fatalf("expected only next-server:3001 and workspace-matched vite:44556, got %+v", got)
	}
	byPort := map[int]Target{}
	for _, target := range got {
		byPort[target.Port] = target
	}
	next, ok := byPort[3001]
	if !ok {
		t.Fatalf("expected port 3001 in %+v", got)
	}
	if next.Process != "next-server" || next.Label != "next-server · :3001" {
		t.Fatalf("expected cleaned next-server label without truncated '(v1', got %+v", next)
	}
	if _, ok := byPort[44556]; !ok {
		t.Fatalf("expected workspace-matched ephemeral port 44556 kept, got %+v", got)
	}
}

func TestProbeLoopbackHTTPFiltersNonHTTPServers(t *testing.T) {
	httpLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen http: %v", err)
	}
	defer httpLn.Close()
	go func() {
		for {
			conn, err := httpLn.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"))
			_ = conn.Close()
		}
	}()

	bannerLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen banner: %v", err)
	}
	defer bannerLn.Close()
	go func() {
		for {
			conn, err := bannerLn.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("RFB 003.008\n"))
			_ = conn.Close()
		}
	}()

	silentLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen silent: %v", err)
	}
	defer silentLn.Close()
	go func() {
		for {
			conn, err := silentLn.Accept()
			if err != nil {
				return
			}
			time.Sleep(500 * time.Millisecond)
			_ = conn.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if got := probeLoopbackHTTPOutcome(ctx, "127.0.0.1", httpLn.Addr().(*net.TCPAddr).Port); got != httpProbeYes {
		t.Fatalf("expected HTTP server to pass probeLoopbackHTTPOutcome, got %v", got)
	}
	if got := probeLoopbackHTTPOutcome(ctx, "127.0.0.1", bannerLn.Addr().(*net.TCPAddr).Port); got == httpProbeYes {
		t.Fatalf("expected non-HTTP banner server to fail probeLoopbackHTTPOutcome")
	}
	if got := probeLoopbackHTTPOutcome(ctx, "127.0.0.1", silentLn.Addr().(*net.TCPAddr).Port); got == httpProbeYes {
		t.Fatalf("expected silent non-HTTP daemon to fail probeLoopbackHTTPOutcome")
	}

	// Fragmented "HTTP" + "/1.0 200 OK" across separate writes must still classify as HTTP.
	splitLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen split: %v", err)
	}
	defer splitLn.Close()
	go func() {
		for {
			conn, err := splitLn.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("HT"))
			time.Sleep(15 * time.Millisecond)
			_, _ = conn.Write([]byte("TP/1.0 200 OK\r\n\r\n"))
			_ = conn.Close()
		}
	}()
	if got := probeLoopbackHTTPOutcome(ctx, "127.0.0.1", splitLn.Addr().(*net.TCPAddr).Port); got != httpProbeYes {
		t.Fatalf("expected fragmented HTTP/ response to pass probeLoopbackHTTPOutcome, got %v", got)
	}
}

func TestReadProcCmdlineCapturesLongGradleClasspath(t *testing.T) {
	dir := t.TempDir()
	longCP := strings.Repeat("/home/user/.gradle/caches/modules-2/files-2.1/jar.jar:", 80) // > 4 KiB
	raw := "/usr/lib/jvm/java-17/bin/java\x00-cp\x00" + longCP + "\x00org.gradle.launcher.daemon.bootstrap.GradleDaemon\x008.14.3\x00"
	if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(raw), 0o600); err != nil {
		t.Fatalf("write cmdline: %v", err)
	}
	exe, cmdline := readProcCmdline(dir)
	if exe != "java" {
		t.Fatalf("expected exe=java, got %q", exe)
	}
	if !isExcludedProcess("java", exe, cmdline) {
		t.Fatalf("expected long-classpath GradleDaemon (>4 KiB) to be excluded")
	}
}

func TestFilterResolvedListenersExcludesEmulatorAndGradleDaemonsButKeepsJavaWeb(t *testing.T) {
	listeners := []procListener{
		{host: "127.0.0.1", port: 8554, inode: "1"},
		{host: "127.0.0.1", port: 37123, inode: "2"},
		{host: "127.0.0.1", port: 39167, inode: "3"},
		{host: "127.0.0.1", port: 41234, inode: "4"},
		{host: "127.0.0.1", port: 8080, inode: "5"},
	}
	infos := map[string]procInfo{
		"1": {comm: "qemu-system-x86", exe: "qemu-system-x86_64", cwd: "/work"},
		"2": {comm: "netsimd", exe: "netsimd", cwd: "/work"},
		"3": {comm: "java", exe: "java", cwd: "/work", cmdline: "/usr/lib/jvm/java-17/bin/java -Xmx2g org.gradle.launcher.daemon.bootstrap.GradleDaemon 8.14.3"},
		"4": {comm: "java", exe: "java", cwd: "/work", cmdline: "/usr/lib/jvm/java-17/bin/java org.jetbrains.kotlin.daemon.KotlinCompileDaemon"},
		"5": {comm: "java", exe: "java", cwd: "/work", cmdline: "/usr/lib/jvm/java-17/bin/java -jar /work/build/libs/app.jar"},
	}
	got := filterResolvedListeners(listeners, infos, "/work")
	if len(got) != 1 || got[0].Port != 8080 || got[0].Process != "java" {
		t.Fatalf("expected only non-Gradle java web server on 8080, got %+v", got)
	}
}

func TestShouldKeepProbedTargetDropsNonHTTPAndWorkspaceEphemeralTimeouts(t *testing.T) {
	wsNext := Target{Port: 3000, Process: "next-server", WorkspaceMatch: true}
	wsEphemeral := Target{Port: 39167, Process: "java", WorkspaceMatch: true}
	wsUnknownPort := Target{Port: 19999, Process: "custom-ipc", WorkspaceMatch: true}
	nonWSNext := Target{Port: 3000, Process: "next-server", WorkspaceMatch: false}

	if !shouldKeepProbedTarget(wsEphemeral, httpProbeYes) {
		t.Fatalf("confirmed HTTP server on ephemeral port must be kept")
	}
	if shouldKeepProbedTarget(wsNext, httpProbeNonHTTP) {
		t.Fatalf("confirmed non-HTTP response must be dropped even for workspace preferred port")
	}
	if shouldKeepProbedTarget(wsEphemeral, httpProbeTimeout) {
		t.Fatalf("timed-out workspace ephemeral port must be dropped")
	}
	if shouldKeepProbedTarget(wsUnknownPort, httpProbeTimeout) {
		t.Fatalf("timed-out non-preferred workspace port must be dropped")
	}
	if shouldKeepProbedTarget(nonWSNext, httpProbeTimeout) {
		t.Fatalf("timed-out non-workspace port must be dropped")
	}
	if !shouldKeepProbedTarget(wsNext, httpProbeTimeout) {
		t.Fatalf("cold-compiling workspace preferred dev server should keep timeout grace")
	}
}

func TestDiscoverLoopbackFindsRealListenerAndRespectsExcludePorts(t *testing.T) {
	httpLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen http: %v", err)
	}
	defer httpLn.Close()
	go func() {
		for {
			conn, err := httpLn.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"))
			_ = conn.Close()
		}
	}()
	port := httpLn.Addr().(*net.TCPAddr).Port

	silentLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen silent: %v", err)
	}
	defer silentLn.Close()
	go func() {
		for {
			conn, err := silentLn.Accept()
			if err != nil {
				return
			}
			time.Sleep(600 * time.Millisecond)
			_ = conn.Close()
		}
	}()
	silentPort := silentLn.Addr().(*net.TCPAddr).Port

	wd, _ := os.Getwd()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	found := DiscoverLoopback(ctx, wd, nil)
	matched := false
	for _, item := range found {
		if item.Port == silentPort {
			t.Fatalf("expected silent non-HTTP workspace ephemeral listener on %d to be filtered out, got %+v", silentPort, found)
		}
		if item.Port == port {
			matched = true
			if !item.Listening || item.Source != SourceDetected || !item.WorkspaceMatch {
				t.Fatalf("unexpected discovered target for port %d: %+v", port, item)
			}
		}
	}
	if !matched {
		t.Fatalf("expected DiscoverLoopback to find HTTP test listener on port %d, got %+v", port, found)
	}

	filtered := DiscoverLoopback(ctx, wd, map[int]bool{port: true})
	for _, item := range filtered {
		if item.Port == port {
			t.Fatalf("expected excluded port %d omitted from discovery", port)
		}
	}
}
