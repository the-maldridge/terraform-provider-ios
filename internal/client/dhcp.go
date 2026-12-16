package client

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// DHCPExcluded is an "ip dhcp excluded-address": addresses the server
// does not hand out. High is the zero Addr for a single one.
type DHCPExcluded struct{ Low, High netip.Addr }

const excludedLine = "ip dhcp excluded-address"

// ID is the address, or the two ends of the range.
func (e DHCPExcluded) ID() string {
	if !e.High.IsValid() {
		return e.Low.String()
	}
	return e.Low.String() + " " + e.High.String()
}

// ParseDHCPExcludedID reads what ID writes.
func ParseDHCPExcludedID(id string) (DHCPExcluded, error) {
	bad := fmt.Errorf("ios: id %q is not an excluded range: want one address, or two", id)
	f := strings.Fields(id)
	if len(f) < 1 || len(f) > 2 {
		return DHCPExcluded{}, bad
	}
	var e DHCPExcluded
	var err error
	if e.Low, err = netip.ParseAddr(f[0]); err != nil || !e.Low.Is4() {
		return DHCPExcluded{}, bad
	}
	if len(f) == 2 {
		if e.High, err = netip.ParseAddr(f[1]); err != nil || !e.High.Is4() || !e.Low.Less(e.High) {
			return DHCPExcluded{}, bad
		}
	}
	return e, nil
}

// RunningDHCPExcluded reports whether the range is there.
func RunningDHCPExcluded(cfg Lines, e DHCPExcluded) (bool, error) {
	found, err := cfg.Find(excludedLine)
	if err != nil {
		return false, err
	}
	for _, l := range found {
		f := l.Fields()
		if len(f) < 4 {
			return false, halfRead(l.Text)
		}
		if strings.Join(f[3:], " ") == e.ID() {
			return true, nil
		}
	}
	return false, nil
}

// BuildDHCPExcludedConfig returns the configuration that adds the range,
// or removes it; "" when there is nothing to change.
func BuildDHCPExcludedConfig(cfg Lines, e DHCPExcluded, want bool) (string, error) {
	have, err := RunningDHCPExcluded(cfg, e)
	switch {
	case err != nil || have == want:
		return "", err
	case want:
		return excludedLine + " " + e.ID(), nil
	}
	return "no " + excludedLine + " " + e.ID(), nil
}

// DHCPPool is an "ip dhcp pool". A string is "", a prefix is not valid
// and a list is empty when the setting is not there.
type DHCPPool struct {
	Name string
	// Network is the network addresses are handed out of. Host is the one
	// address of a pool for one client, with the length of its network.
	Network, Host netip.Prefix
	// ClientIdentifier and HardwareAddress say which client Host is for,
	// as IOS prints them.
	ClientIdentifier, HardwareAddress string
	DefaultRouters, DNSServers        []string
	DomainName                        string
	// Lease is what follows "lease": "7", "0 12" or "infinite".
	Lease string
}

const poolLine = "ip dhcp pool"

// RunningDHCPPool returns the pool called name, or nil when there is
// none. Settings DHCPPool has no field for are not read.
func RunningDHCPPool(cfg Lines, name string) (*DHCPPool, error) {
	block, err := cfg.One(poolLine, name)
	if err != nil || block == nil {
		return nil, err
	}
	p := &DHCPPool{Name: name, DefaultRouters: []string{}, DNSServers: []string{}}
	// words returns the line starting with keyword and what follows it,
	// at most max words.
	words := func(keyword string, max int) (*Line, []string, error) {
		l, err := block.Children.One(keyword)
		if err != nil || l == nil {
			return nil, nil, err
		}
		v := l.Fields()[1:]
		if len(v) == 0 {
			return nil, nil, halfRead(l.Text)
		}
		if len(v) > max {
			return nil, nil, fmt.Errorf("ios: dhcp pool %s has %q, which is more than this provider supports", name, l.Text)
		}
		return l, v, nil
	}
	for _, s := range []struct {
		keyword string
		into    *netip.Prefix
	}{{"network", &p.Network}, {"host", &p.Host}} {
		found, err := block.Children.Find(s.keyword)
		if err != nil {
			return nil, err
		}
		for _, l := range found {
			f := l.Fields()
			if len(f) == 4 && f[3] == "secondary" {
				continue
			}
			if len(f) != 3 || s.into.IsValid() {
				return nil, halfRead(l.Text)
			}
			prefix, ok := prefixFrom(f[1], f[2])
			if !ok {
				return nil, halfRead(l.Text)
			}
			*s.into = prefix
		}
	}
	for _, s := range []struct {
		keyword string
		max     int
		into    *string
	}{
		{"client-identifier", 1, &p.ClientIdentifier},
		{"hardware-address", 1, &p.HardwareAddress},
		{"domain-name", 1, &p.DomainName},
		{"lease", 3, &p.Lease},
	} {
		_, v, err := words(s.keyword, s.max)
		if err != nil {
			return nil, err
		}
		*s.into = strings.Join(v, " ")
	}
	for _, s := range []struct {
		keyword string
		into    *[]string
	}{{"default-router", &p.DefaultRouters}, {"dns-server", &p.DNSServers}} {
		_, v, err := words(s.keyword, 8)
		if err != nil {
			return nil, err
		}
		*s.into = append(*s.into, v...)
	}
	return p, nil
}

func addressLine(keyword string, p netip.Prefix) string {
	if !p.IsValid() {
		return ""
	}
	return keyword + " " + p.Addr().String() + " " + netmask(p.Bits())
}

// BuildDHCPPoolConfig returns the configuration that takes a pool from
// current (nil: there is none) to desired; "" when there is nothing to
// change. What goes does so first, since a pool cannot have a network and
// a host at once.
func BuildDHCPPoolConfig(current *DHCPPool, desired DHCPPool) string {
	create := current == nil
	if create {
		current = &DHCPPool{}
	}
	var remove, add []string
	set := func(keyword, from, to string) {
		switch {
		case from == to:
		case to == "":
			remove = append(remove, "no "+keyword)
		default:
			add = append(add, keyword+" "+to)
		}
	}
	for _, s := range []struct {
		keyword  string
		from, to netip.Prefix
	}{{"network", current.Network, desired.Network}, {"host", current.Host, desired.Host}} {
		switch {
		case s.from == s.to:
		case !s.to.IsValid():
			remove = append(remove, "no "+s.keyword)
		default:
			add = append(add, addressLine(s.keyword, s.to))
		}
	}
	set("client-identifier", current.ClientIdentifier, desired.ClientIdentifier)
	set("hardware-address", current.HardwareAddress, desired.HardwareAddress)
	set("domain-name", current.DomainName, desired.DomainName)
	for _, s := range []struct {
		keyword  string
		from, to []string
	}{{"default-router", current.DefaultRouters, desired.DefaultRouters}, {"dns-server", current.DNSServers, desired.DNSServers}} {
		if !slices.Equal(s.from, s.to) {
			set(s.keyword, strings.Join(s.from, " "), strings.Join(s.to, " "))
		}
	}
	set("lease", current.Lease, desired.Lease)
	// The client goes before the address it is for.
	slices.SortStableFunc(remove, func(a, b string) int {
		rank := func(l string) int {
			if l == "no host" {
				return 1
			}
			return 0
		}
		return rank(a) - rank(b)
	})
	lines := append(remove, add...)
	if len(lines) == 0 && !create {
		return ""
	}
	return strings.Join(append([]string{poolLine + " " + desired.Name}, lines...), "\n")
}

// BuildDHCPPoolDelete returns the configuration that removes the pool; ""
// when there is none.
func BuildDHCPPoolDelete(cfg Lines, name string) (string, error) {
	l, err := cfg.One(poolLine, name)
	if err != nil || l == nil {
		return "", err
	}
	return "no " + poolLine + " " + name, nil
}
