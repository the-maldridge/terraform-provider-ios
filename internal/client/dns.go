package client

import (
	"net/netip"
	"slices"
	"strings"
)

// DNS is how the router looks names up, and whether it answers others.
type DNS struct {
	// NameServers are the "ip name-server" addresses, the first being
	// asked first.
	NameServers []string
	// Server is "ip dns server".
	Server bool
}

const (
	nameServerLine = "ip name-server"
	dnsServerLine  = "ip dns server"
)

// RunningDNS reads the name servers and the DNS server. Name servers of
// a VRF are not read.
func RunningDNS(cfg Lines) (DNS, error) {
	d := DNS{NameServers: []string{}}
	found, err := cfg.Find(nameServerLine)
	if err != nil {
		return d, err
	}
	for _, l := range found {
		f := l.Fields()[2:]
		if len(f) == 0 {
			return d, halfRead(l.Text)
		}
		if f[0] == "vrf" {
			continue
		}
		for _, s := range f {
			if _, err := netip.ParseAddr(s); err != nil {
				return d, halfRead(l.Text)
			}
			d.NameServers = append(d.NameServers, s)
		}
	}
	server, err := cfg.One(dnsServerLine)
	if err != nil {
		return d, err
	}
	d.Server = server != nil
	return d, nil
}

// BuildDNSConfig returns the configuration that takes the settings from
// current to desired; "" when there is nothing to change. Name servers
// are added at the end; another order takes removing them first.
func BuildDNSConfig(current, desired DNS) string {
	var lines []string
	if !slices.Equal(current.NameServers, desired.NameServers) {
		from := current.NameServers
		kept := len(from)
		if kept > len(desired.NameServers) || !slices.Equal(from, desired.NameServers[:kept]) {
			for _, s := range from {
				lines = append(lines, "no "+nameServerLine+" "+s)
			}
			kept = 0
		}
		for _, s := range desired.NameServers[kept:] {
			lines = append(lines, nameServerLine+" "+s)
		}
	}
	if current.Server != desired.Server {
		if desired.Server {
			lines = append(lines, dnsServerLine)
		} else {
			lines = append(lines, "no "+dnsServerLine)
		}
	}
	return strings.Join(lines, "\n")
}
