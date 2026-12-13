package preview

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMemoryRegistryLoopbackValidationAndLifecycle(t *testing.T) {
	reg := NewMemoryRegistry()
	for _, bad := range []string{
		"http://192.168.1.5:3000",
		"https://127.0.0.1:3000",
		"http://127.0.0.1:3000/admin",
		"http://127.0.0.1:3000//evil.example",
		"http://127.0.0.1:3000?",
		"http://127.0.0.1:3000#",
		"http://user:pass@127.0.0.1:3000",
		"http://127.1:3000",
		"http://0177.0.0.1:3000",
		"http://2130706433:3000",
		"http://0.0.0.0:3000",
		"http://[::]:3000",
		"http://[::ffff:127.0.0.1]:3000",
		"http://[::1%25eth0]:3000",
	} {
		if _, err := reg.RegisterEndpoint(context.Background(), "/work", "", bad, 0, "", nil); err == nil {
			t.Fatalf("expected invalid URL %q rejected", bad)
		}
	}
	got, err := reg.RegisterEndpoint(context.Background(), "/work", "", "http://127.0.0.1:5173", 0, "Vite", nil)
	if err != nil {
		t.Fatalf("expected valid loopback target accepted, got %v", err)
	}
	if got.URL != "http://127.0.0.1:5173" || got.Host != "127.0.0.1" || got.Port != 5173 || got.Source != SourceRegistered || got.Label != "Vite" {
		t.Fatalf("unexpected registered target: got=%+v", got)
	}
	list := reg.ListAll("/work")
	if len(list) != 1 || list[0].ID != got.ID || !list[0].WorkspaceMatch {
		t.Fatalf("expected 1 target for /work, got %+v", list)
	}
	if !reg.UnregisterWithStatus(got.ID) || reg.UnregisterWithStatus(got.ID) {
		t.Fatalf("unexpected unregister status for %q", got.ID)
	}
	if len(reg.ListAll("/work")) != 0 {
		t.Fatalf("expected unregistered target removed")
	}
}

func TestParseLoopbackTargetAndRegistryBounds(t *testing.T) {
	host, port, normalized, err := ParseLoopbackTarget("", 5173)
	if err != nil || host != "127.0.0.1" || port != 5173 || normalized != "http://127.0.0.1:5173" {
		t.Fatalf("port-only parse failed: host=%q port=%d url=%q err=%v", host, port, normalized, err)
	}
	host, port, normalized, err = ParseLoopbackTarget("http://[::1]:3000/", 0)
	if err != nil || host != "::1" || port != 3000 || normalized != "http://[::1]:3000" {
		t.Fatalf("ipv6 parse failed: host=%q port=%d url=%q err=%v", host, port, normalized, err)
	}
	host, port, normalized, err = ParseLoopbackTarget("http://LOCALHOST:8080", 0)
	if err != nil || host != "localhost" || port != 8080 || normalized != "http://localhost:8080" {
		t.Fatalf("localhost parse failed: host=%q port=%d url=%q err=%v", host, port, normalized, err)
	}
	for _, tc := range []struct {
		url  string
		port int
	}{
		{"", 0},
		{"", -1},
		{"", 65536},
		{"http://10.0.0.1:3000", 0},
		{"http://127.0.0.1:3000", 5173},
	} {
		if _, _, _, err := ParseLoopbackTarget(tc.url, tc.port); err == nil {
			t.Fatalf("expected rejection for url=%q port=%d", tc.url, tc.port)
		}
	}

	reg := NewMemoryRegistry()
	for i := 0; i < MaxTargets; i++ {
		if _, err := reg.RegisterEndpoint(
			context.Background(),
			"/work",
			"",
			fmt.Sprintf("http://127.0.0.1:%d", 3000+i),
			0,
			"",
			nil,
		); err != nil {
			t.Fatalf("register %d failed: %v", i, err)
		}
	}
	if _, err := reg.RegisterEndpoint(
		context.Background(),
		"/work",
		"",
		"http://127.0.0.1:4999",
		0,
		"",
		nil,
	); err == nil {
		t.Fatal("expected error when exceeding MaxTargets")
	}
	if _, err := reg.RegisterEndpoint(
		context.Background(),
		"/work",
		"",
		"http://127.0.0.1:3000",
		0,
		"Updated",
		nil,
	); err != nil {
		t.Fatalf("expected in-place update at capacity to succeed, got %v", err)
	}
}

func TestProbeLoopbackIPv4AndIPv6AndParallel(t *testing.T) {
	ln4, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp4: %v", err)
	}
	defer ln4.Close()
	port4 := ln4.Addr().(*net.TCPAddr).Port

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	host, listening := ProbeLoopback(ctx, "127.0.0.1", port4)
	if !listening || host != "127.0.0.1" {
		t.Fatalf("expected 127.0.0.1:%d listening, got host=%q listening=%v", port4, host, listening)
	}

	lnClosed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := lnClosed.Addr().(*net.TCPAddr).Port
	_ = lnClosed.Close()
	_, listening = ProbeLoopback(ctx, "127.0.0.1", closedPort)
	if listening {
		t.Fatalf("expected closed port %d to report listening=false", closedPort)
	}

	probed := ProbeTargetsParallel(ctx, []Target{
		{ID: "open", Host: "127.0.0.1", Port: port4},
		{ID: "closed", Host: "127.0.0.1", Port: closedPort},
	}, 4)
	if !probed[0].Listening || probed[1].Listening {
		t.Fatalf("unexpected parallel probe result: %+v", probed)
	}

	if ln6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		defer ln6.Close()
		port6 := ln6.Addr().(*net.TCPAddr).Port
		gotHost, ok := ProbeLoopback(ctx, "127.0.0.1", port6)
		if !ok || gotHost != "::1" {
			t.Fatalf("expected IPv6 fallback ::1 for port %d, got host=%q ok=%v", port6, gotHost, ok)
		}
	}
}

func TestRegisterEndpointDedupAndExcludeDefaultAndDynamicPorts(t *testing.T) {
	reg := NewMemoryRegistry()
	exclude := map[int]bool{43210: true}
	for _, forbidden := range []int{43210, 9222, 5037, 49374, 5432, 6379} {
		if _, err := reg.RegisterEndpoint(context.Background(), "/work", "conv_1", "", forbidden, "Forbidden", exclude); err == nil {
			t.Fatalf("expected excluded/reserved port %d to be rejected", forbidden)
		}
	}
	first, err := reg.RegisterEndpoint(context.Background(), "/work", "conv_1", "", 5173, "Vite\nApp", exclude)
	if err != nil {
		t.Fatalf("RegisterEndpoint failed: %v", err)
	}
	if !strings.HasPrefix(first.ID, "prev_") || first.Port != 5173 || strings.ContainsAny(first.Label, "\r\n") {
		t.Fatalf("unexpected registered target: %+v", first)
	}
	second, err := reg.RegisterEndpoint(context.Background(), "/work", "conv_1", "http://127.0.0.1:5173", 0, "Vite Updated", exclude)
	if err != nil {
		t.Fatalf("RegisterEndpoint update failed: %v", err)
	}
	if second.ID != first.ID || second.Label != "Vite Updated" {
		t.Fatalf("expected in-place dedup update: first=%+v second=%+v", first, second)
	}
	if got := reg.ListAll("/work"); len(got) != 1 {
		t.Fatalf("expected 1 deduplicated entry, got %d", len(got))
	}
}

func TestWorkspacesMatchAndFourTierSortOrder(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "work")
	sub := filepath.Join(ws, "web")
	sibling := filepath.Join(base, "work2")
	for _, dir := range []string{sub, sibling} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "work-link")
	if err := os.Symlink(ws, link); err != nil {
		t.Fatal(err)
	}

	if !workspacesMatch(ws, ws) || !workspacesMatch(ws, sub) || !workspacesMatch(link, sub) {
		t.Fatal("expected exact, subdir, and symlink workspace matches")
	}
	if workspacesMatch(ws, sibling) {
		t.Fatal("prefix-similar sibling /work2 must not match /work")
	}

	items := []Target{
		{ID: "det_other", Source: SourceDetected, WorkspaceMatch: false, Port: 3000},
		{ID: "reg_other", Source: SourceRegistered, WorkspaceMatch: false, Port: 3001},
		{ID: "det_match", Source: SourceDetected, WorkspaceMatch: true, Port: 5173},
		{ID: "reg_match", Source: SourceRegistered, WorkspaceMatch: true, Port: 8080},
	}
	SortTargets(items)
	gotOrder := []string{items[0].ID, items[1].ID, items[2].ID, items[3].ID}
	want := []string{"reg_match", "det_match", "reg_other", "det_other"}
	for i := range want {
		if gotOrder[i] != want[i] {
			t.Fatalf("unexpected 4-tier sort order: got=%v want=%v", gotOrder, want)
		}
	}
}
