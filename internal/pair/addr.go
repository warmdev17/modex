package pair

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
)

var (
	tailscaleV4Prefix = netip.MustParsePrefix("100.64.0.0/10")
	tailscaleV6Prefix = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// InterfaceAddr represents a single interface IP address candidate during host discovery.
type InterfaceAddr struct {
	Name     string
	Up       bool
	Loopback bool
	IP       netip.Addr
}

// DetectHostCandidates inspects the local host network interfaces and returns the preferred
// primary host/IP and up to MaxAlternates fallback IP addresses. If override is non-empty,
// it validates and returns override directly.
func DetectHostCandidates(override string) (string, []string, error) {
	if clean := normalizeHostCandidate(override); clean != "" {
		return SelectHostCandidates(clean, nil)
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", nil, fmt.Errorf("list network interfaces: %w", err)
	}
	var addrs []InterfaceAddr
	for _, iface := range ifaces {
		ifaceAddrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		up := iface.Flags&net.FlagUp != 0
		loopback := iface.Flags&net.FlagLoopback != 0
		for _, a := range ifaceAddrs {
			ip, ok := parseInterfaceAddr(a)
			if !ok {
				continue
			}
			addrs = append(addrs, InterfaceAddr{
				Name:     iface.Name,
				Up:       up,
				Loopback: loopback,
				IP:       ip,
			})
		}
	}
	return SelectHostCandidates("", addrs)
}

func parseInterfaceAddr(a net.Addr) (netip.Addr, bool) {
	var rawIP net.IP
	switch v := a.(type) {
	case *net.IPNet:
		rawIP = v.IP
	case *net.IPAddr:
		rawIP = v.IP
	default:
		return netip.Addr{}, false
	}
	addr, ok := netip.AddrFromSlice(rawIP)
	if !ok {
		return netip.Addr{}, false
	}
	addr = addr.Unmap().WithZone("")
	return addr, addr.IsValid()
}

// SelectHostCandidates ranks discovered interface addresses with Tailscale first,
// followed by RFC1918 LAN IPv4, other global IPv4, and IPv6 fallbacks.
func SelectHostCandidates(override string, ifaces []InterfaceAddr) (string, []string, error) {
	if clean := normalizeHostCandidate(override); clean != "" {
		if !isValidHostCandidate(clean) {
			return "", nil, fmt.Errorf("invalid --host value %q", override)
		}
		return clean, nil, nil
	}

	type ranked struct {
		ip      string
		tier    int
		virt    bool
		subRank int
	}
	var realPool []ranked
	var virtPool []ranked

	for idx, entry := range ifaces {
		ip := entry.IP.Unmap().WithZone("")
		if !entry.Up || entry.Loopback || !ip.IsValid() ||
			ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
			ip.IsMulticast() || ip.IsUnspecified() {
			continue
		}
		tier := candidateTier(entry.Name, ip)
		if tier < 0 {
			continue
		}
		item := ranked{
			ip:      ip.String(),
			tier:    tier,
			virt:    isVirtualBridgeInterface(entry.Name),
			subRank: idx,
		}
		if item.virt && !tailscaleV4Prefix.Contains(ip) && !tailscaleV6Prefix.Contains(ip) {
			virtPool = append(virtPool, item)
		} else {
			realPool = append(realPool, item)
		}
	}

	pool := realPool
	if len(pool) == 0 {
		pool = virtPool
	}
	if len(pool) == 0 {
		return "", nil, errors.New("no reachable Tailscale or LAN IP addresses detected; pass --host explicitly")
	}

	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].tier != pool[j].tier {
			return pool[i].tier < pool[j].tier
		}
		if pool[i].ip != pool[j].ip {
			return pool[i].ip < pool[j].ip
		}
		return pool[i].subRank < pool[j].subRank
	})

	hasV4 := false
	hasTailscaleV4 := false
	for _, item := range pool {
		if item.tier <= 3 {
			hasV4 = true
		}
		if item.tier == 0 {
			hasTailscaleV4 = true
		}
	}

	var unique []string
	seen := map[string]struct{}{}
	for _, item := range pool {
		// Omit long IPv6 literals from the QR payload when equivalent IPv4 paths exist so the QR stays compact.
		if item.tier == 5 && hasV4 {
			continue
		}
		if item.tier == 4 && hasTailscaleV4 {
			continue
		}
		if _, dup := seen[item.ip]; dup {
			continue
		}
		seen[item.ip] = struct{}{}
		unique = append(unique, item.ip)
		if len(unique) >= 1+MaxAlternates {
			break
		}
	}
	if len(unique) == 1 {
		return unique[0], nil, nil
	}
	return unique[0], unique[1:], nil
}

func candidateTier(ifaceName string, ip netip.Addr) int {
	lowerName := strings.ToLower(strings.TrimSpace(ifaceName))
	if ip.Is4() {
		if tailscaleV4Prefix.Contains(ip) {
			if strings.HasPrefix(lowerName, "tailscale") || strings.HasPrefix(lowerName, "ts") || strings.HasPrefix(lowerName, "utun") {
				return 0
			}
			return 1
		}
		if ip.IsPrivate() {
			return 2
		}
		if ip.IsGlobalUnicast() {
			return 3
		}
		return -1
	}
	if ip.Is6() {
		if tailscaleV6Prefix.Contains(ip) {
			return 4
		}
		if ip.IsGlobalUnicast() {
			return 5
		}
		return -1
	}
	return -1
}

func isVirtualBridgeInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{
		"docker", "br-", "veth", "virbr", "cni", "flannel", "kube", "podman", "vboxnet", "vmnet", "vethernet (wsl)", "vethernet (default switch)",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
