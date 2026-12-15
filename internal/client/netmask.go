package client

import (
	"net"
	"net/netip"
)

// netmask is a prefix length the way IOS writes it: 24 is 255.255.255.0.
func netmask(bits int) string { return net.IP(net.CIDRMask(bits, 32)).String() }

// prefixFrom joins an address and a mask from a config line; false when
// they are not both that. The host bits stay.
func prefixFrom(address, mask string) (netip.Prefix, bool) {
	a, err := netip.ParseAddr(address)
	m := net.ParseIP(mask).To4()
	if err != nil || !a.Is4() || m == nil {
		return netip.Prefix{}, false
	}
	ones, bits := net.IPMask(m).Size()
	if bits != 32 {
		return netip.Prefix{}, false // 255.0.255.0
	}
	return netip.PrefixFrom(a, ones), true
}
