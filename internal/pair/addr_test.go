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
	wantAlts := []string{"10.0.0.15", "192.168.1.44"}
	if !reflect.DeepEqual(alts, wantAlts) {
		t.Fatalf("alternates = %#v, want %#v (virtual docker/br-* and redundant Tailscale IPv6 when Tailscale IPv4 exists must be omitted)", alts, wantAlts)
	}
}

func TestSelectHostCandidatesIPv6FallbackWhenNoIPv4(t *testing.T) {
	// IPv6-only host retains both Tailscale IPv6 and global IPv6 fallbacks.
	primary, alts, err := SelectHostCandidates("", []InterfaceAddr{
		{Name: "eth0", Up: true, IP: netip.MustParseAddr("2001:db8::1")},
		{Name: "tailscale0", Up: true, IP: netip.MustParseAddr("fd7a:115c:a1e0::1234")},
	})
	if err != nil {
		t.Fatalf("SelectHostCandidates IPv6-only: %v", err)
	}
	if primary != "fd7a:115c:a1e0::1234" || !reflect.DeepEqual(alts, []string{"2001:db8::1"}) {
		t.Fatalf("unexpected IPv6-only result: primary=%q alts=%#v", primary, alts)
	}

	// Private IPv4 + Tailscale IPv6 (no Tailscale IPv4) drops global IPv6 but keeps Tailscale IPv6.
	primary, alts, err = SelectHostCandidates("", []InterfaceAddr{
		{Name: "eth0", Up: true, IP: netip.MustParseAddr("192.168.1.20")},
		{Name: "eth0", Up: true, IP: netip.MustParseAddr("2001:db8::1")},
		{Name: "tailscale0", Up: true, IP: netip.MustParseAddr("fd7a:115c:a1e0::1234")},
	})
	if err != nil {
		t.Fatalf("SelectHostCandidates IPv4+TailscaleV6: %v", err)
	}
	if primary != "192.168.1.20" || !reflect.DeepEqual(alts, []string{"fd7a:115c:a1e0::1234"}) {
		t.Fatalf("unexpected IPv4+TailscaleV6 result: primary=%q alts=%#v", primary, alts)
	}

	// Carrier CGNAT (100.64.0.0/10 on eth0, tier 1) must not suppress named tailscale0 IPv6 (tier 4).
	primary, alts, err = SelectHostCandidates("", []InterfaceAddr{
		{Name: "eth0", Up: true, IP: netip.MustParseAddr("100.64.5.10")},
		{Name: "tailscale0", Up: true, IP: netip.MustParseAddr("fd7a:115c:a1e0::1234")},
	})
	if err != nil {
		t.Fatalf("SelectHostCandidates CGNAT+TailscaleV6: %v", err)
	}
	if primary != "100.64.5.10" || !reflect.DeepEqual(alts, []string{"fd7a:115c:a1e0::1234"}) {
		t.Fatalf("unexpected CGNAT+TailscaleV6 result: primary=%q alts=%#v", primary, alts)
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
