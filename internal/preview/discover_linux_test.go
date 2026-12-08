//go:build linux

package preview

import (
	"context"
	"net"
	"os"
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

func TestDiscoverLoopbackFindsRealListenerAndRespectsExcludePorts(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	wd, _ := os.Getwd()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	found := DiscoverLoopback(ctx, wd, nil)
	matched := false
	for _, item := range found {
		if item.Port == port {
			matched = true
			if !item.Listening || item.Source != SourceDetected || !item.WorkspaceMatch {
				t.Fatalf("unexpected discovered target for port %d: %+v", port, item)
			}
		}
	}
	if !matched {
		t.Fatalf("expected DiscoverLoopback to find test listener on port %d, got %+v", port, found)
	}

	filtered := DiscoverLoopback(ctx, wd, map[int]bool{port: true})
	for _, item := range filtered {
		if item.Port == port {
			t.Fatalf("expected excluded port %d omitted from discovery", port)
		}
	}
}
