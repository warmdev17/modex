package pair

import (
	"net/netip"
	"reflect"
	"testing"
)

func TestSelectHostCandidatesRankingAndFiltering(t *testing.T) {
	ifaces := []InterfaceAddr{
		{Name: "lo", Up: true, Loopback: true, IP: netip.MustParseAddr("127.0.0.1")},
		{Name: "docker0", Up: true, IP: netip.MustParseAddr("172.17.0.1")},
		{Name: "br-deadbeef", Up: true, IP: netip.MustParseAddr("172.18.0.1")},
		{Name: "eth0", Up: true, IP: netip.MustParseAddr("192.168.1.44")},
		{Name: "wlan0", Up: true, IP: netip.MustParseAddr("10.0.0.15")},
		{Name: "enp0s3", Up: true, IP: netip.MustParseAddr("fe80::1")}, // link-local skipped
		{Name: "tailscale0", Up: true, IP: netip.MustParseAddr("100.88.12.34")},
		{Name: "tailscale0", Up: true, IP: netip.MustParseAddr("fd7a:115c:a1e0::1234")},
		{Name: "down0", Up: false, IP: netip.MustParseAddr("192.168.99.9")},
	}

	primary, alts, err := SelectHostCandidates("", ifaces)
	if err != nil {
		t.Fatalf("SelectHostCandidates: %v", err)
	}
	if primary != "100.88.12.34" {
		t.Fatalf("expected Tailscale IPv4 primary, got %q", primary)
	}
	wantAlts := []string{"10.0.0.15", "192.168.1.44", "fd7a:115c:a1e0::1234"}
	if !reflect.DeepEqual(alts, wantAlts) {
		t.Fatalf("alternates = %#v, want %#v (virtual docker/br-* must be skipped)", alts, wantAlts)
	}
}

func TestSelectHostCandidatesOverrideAndEmpty(t *testing.T) {
	primary, alts, err := SelectHostCandidates("[2001:db8::7]", nil)
	if err != nil {
		t.Fatalf("override failed: %v", err)
	}
	if primary != "2001:db8::7" || len(alts) != 0 {
		t.Fatalf("unexpected override result: primary=%q alts=%#v", primary, alts)
	}

	if _, _, err := SelectHostCandidates("", []InterfaceAddr{
		{Name: "lo", Up: true, Loopback: true, IP: netip.MustParseAddr("127.0.0.1")},
	}); err == nil {
		t.Fatal("expected error when only loopback exists")
	}

	if _, _, err := SelectHostCandidates("bad host", nil); err == nil {
		t.Fatal("expected invalid override host error")
	}
}
