package preview

import (
	"context"
	"fmt"
	"net"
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
	} {
		if err := reg.Register(Target{ID: "bad", Workspace: "/work", URL: bad}); err == nil {
			t.Fatalf("expected invalid URL %q rejected", bad)
		}
	}
	if err := reg.Register(Target{ID: "web1", Workspace: "/work", URL: "http://127.0.0.1:5173", Label: "Vite"}); err != nil {
		t.Fatalf("expected valid loopback target accepted, got %v", err)
	}
	got, ok := reg.Resolve("web1")
	if !ok || got.URL != "http://127.0.0.1:5173" || got.Host != "127.0.0.1" || got.Port != 5173 || got.Source != SourceRegistered {
		t.Fatalf("unexpected resolved target: ok=%v got=%+v", ok, got)
	}
	if list := reg.List("/work"); len(list) != 1 {
		t.Fatalf("expected 1 target for /work, got %d", len(list))
	}
	reg.Unregister("web1")
	if _, ok := reg.Resolve("web1"); ok {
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
		{"http://127.0.0.1:3000", 5173}, // conflicting url & different port
	} {
		if _, _, _, err := ParseLoopbackTarget(tc.url, tc.port); err == nil {
			t.Fatalf("expected rejection for url=%q port=%d", tc.url, tc.port)
		}
	}

	reg := NewMemoryRegistry()
	for i := 0; i < MaxTargets; i++ {
		if err := reg.Register(Target{
			ID:        fmt.Sprintf("prev_%02d", i),
			Workspace: "/work",
			URL:       fmt.Sprintf("http://127.0.0.1:%d", 3000+i),
		}); err != nil {
			t.Fatalf("register %d failed: %v", i, err)
		}
	}
	if err := reg.Register(Target{
		ID:        "prev_overflow",
		Workspace: "/work",
		URL:       "http://127.0.0.1:4999",
	}); err == nil {
		t.Fatal("expected error when exceeding MaxTargets")
	}
	// Updating an existing target ID at capacity must still succeed.
	if err := reg.Register(Target{
		ID:        "prev_00",
		Workspace: "/work",
		URL:       "http://127.0.0.1:3000",
		Label:     "Updated",
	}); err != nil {
		t.Fatalf("expected in-place update at capacity to succeed, got %v", err)
	}
}

func TestProbeLoopbackIPv4AndIPv6(t *testing.T) {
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

	// Closed port must report listening=false quickly.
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

	// IPv6-only listener must still be discovered when user registers by port (preferred 127.0.0.1 -> fallback ::1).
	if ln6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		defer ln6.Close()
		port6 := ln6.Addr().(*net.TCPAddr).Port
		gotHost, ok := ProbeLoopback(ctx, "127.0.0.1", port6)
		if !ok || gotHost != "::1" {
			t.Fatalf("expected IPv6 fallback ::1 for port %d, got host=%q ok=%v", port6, gotHost, ok)
		}
	}
}

func TestRegisterEndpointDedupAndExcludePort(t *testing.T) {
	reg := NewMemoryRegistry()
	exclude := map[int]bool{43210: true}
	if _, err := reg.RegisterEndpoint(context.Background(), "/work", "conv_1", "", 43210, "Forbidden", exclude); err == nil {
		t.Fatal("expected excluded supervisor port to be rejected")
	}
	first, err := reg.RegisterEndpoint(context.Background(), "/work", "conv_1", "", 5173, "Vite\nApp", exclude)
	if err != nil {
		t.Fatalf("RegisterEndpoint failed: %v", err)
	}
	if !strings.HasPrefix(first.ID, "prev_") || first.Port != 5173 || strings.ContainsAny(first.Label, "\r\n") {
		t.Fatalf("unexpected registered target: %+v", first)
	}
	// Re-registering the same workspace + port updates in place without creating duplicates.
	second, err := reg.RegisterEndpoint(context.Background(), "/work", "conv_1", "http://127.0.0.1:5173", 0, "Vite Updated", exclude)
	if err != nil {
		t.Fatalf("RegisterEndpoint update failed: %v", err)
	}
	if second.ID != first.ID || second.Label != "Vite Updated" {
		t.Fatalf("expected in-place dedup update: first=%+v second=%+v", first, second)
	}
	if got := reg.List("/work"); len(got) != 1 {
		t.Fatalf("expected 1 deduplicated entry, got %d", len(got))
	}
}
