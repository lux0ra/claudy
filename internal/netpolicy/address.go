// Package netpolicy checks untrusted outbound targets at dial time.
package netpolicy

import "net/netip"

// Private and loopback ranges are handled by each caller. Never allow
// metadata, translation or special-use addresses, even for local MinIO.
var denied = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("fd00:ec2::254/128"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("::/96"),
}

func Blocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Zone() != "" || (!ip.IsGlobalUnicast() && !ip.IsLoopback()) {
		return true
	}
	for _, prefix := range denied {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}
