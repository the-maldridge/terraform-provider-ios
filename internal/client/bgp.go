package client

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// BGP is the "router bgp" of the router: its IPv4 unicast routing. Lists
// are sorted.
type BGP struct {
	ASN      int64
	RouterID string
	// LogNeighborChanges is "bgp log-neighbor-changes". In a desired BGP,
	// nil leaves it.
	LogNeighborChanges *bool
	// Keepalive and HoldTime are "timers bgp", in seconds; both 0 for the
	// router's own.
	Keepalive, HoldTime int
	// Neighbors are by address.
	Neighbors map[string]BGPNeighbor
	// Networks are the networks announced.
	Networks []netip.Prefix
	// Redistribute are the sources of further routes: "connected",
	// "ospf 1".
	Redistribute []string
	// Aggregates are "aggregate-address": a network, followed by
	// " as-set", " summary-only" or both.
	Aggregates []string
}

// BGPNeighbor is what a BGP has of one neighbor.
type BGPNeighbor struct {
	RemoteAS                  int64
	Description, UpdateSource string
	NextHopSelf               bool
	// NoActivate is a neighbor that exchanges no IPv4 unicast routes,
	// which every neighbor does unless the router is told otherwise.
	NoActivate bool
}

// noDefaultUnicast reports whether "no bgp default ipv4-unicast" is set,
// which makes "neighbor A activate" needed.
func noDefaultUnicast(block *Line) bool {
	return slices.ContainsFunc(block.Children, func(l *Line) bool {
		return slices.Equal(l.Fields(), []string{"no", "bgp", "default", "ipv4-unicast"})
	})
}

// classful is the length of the network a "network" line without a mask
// means; -1 for an address that has no class.
func classful(a netip.Addr) int {
	switch first := a.As4()[0]; {
	case first < 128:
		return 8
	case first < 192:
		return 16
	case first < 224:
		return 24
	}
	return -1
}

func networkLine(p netip.Prefix) string {
	switch {
	case p.Bits() == 0:
		return "network 0.0.0.0"
	case p.Bits() == classful(p.Addr()):
		return "network " + p.Addr().String()
	}
	return "network " + p.Addr().String() + " mask " + netmask(p.Bits())
}

func readNetwork(l *Line) (netip.Prefix, error) {
	f := l.Fields()
	if len(f) < 2 {
		return netip.Prefix{}, halfRead(l.Text)
	}
	a, err := netip.ParseAddr(f[1])
	if err != nil || !a.Is4() {
		return netip.Prefix{}, halfRead(l.Text)
	}
	switch {
	case len(f) == 2 && a.IsUnspecified():
		return netip.PrefixFrom(a, 0), nil
	case len(f) == 2 && classful(a) > 0:
		return netip.PrefixFrom(a, classful(a)), nil
	case len(f) == 4 && f[2] == "mask":
		if p, ok := prefixFrom(f[1], f[3]); ok {
			return p, nil
		}
		return netip.Prefix{}, halfRead(l.Text)
	}
	return netip.Prefix{}, fmt.Errorf("ios: router bgp has %q, which is more than this provider supports", l.Text)
}

var redistributed = []string{"connected", "static", "rip", "eigrp", "ospf"}

// RunningBGPNumber returns the AS number of "router bgp"; 0 when the
// router has none.
func RunningBGPNumber(cfg Lines) (int64, error) {
	l, err := cfg.One("router bgp")
	if err != nil || l == nil {
		return 0, err
	}
	f := l.Fields()
	if len(f) != 3 {
		return 0, halfRead(l.Text)
	}
	n, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil {
		return 0, halfRead(l.Text)
	}
	return n, nil
}

// bgpLines are the lines of "router bgp" that are about IPv4 unicast:
// its own, and those of "address-family ipv4".
func bgpLines(block *Line) Lines {
	var out Lines
	for _, l := range block.Children {
		f := l.Fields()
		if f[0] != "address-family" {
			out = append(out, l)
			continue
		}
		if len(f) >= 2 && f[1] == "ipv4" && (len(f) == 2 || len(f) == 3 && f[2] == "unicast") {
			out = append(out, l.Children...)
		}
	}
	return out
}

// RunningBGP returns the BGP of AS asn, or nil when there is none.
// Settings BGP has no field for are not read.
func RunningBGP(cfg Lines, asn int64) (*BGP, error) {
	n, err := RunningBGPNumber(cfg)
	if err != nil || n == 0 || n != asn {
		return nil, err
	}
	block, err := cfg.One("router bgp")
	if err != nil {
		return nil, err
	}
	logs := false
	b := &BGP{ASN: asn, LogNeighborChanges: &logs, Neighbors: map[string]BGPNeighbor{}, Networks: []netip.Prefix{}, Redistribute: []string{}, Aggregates: []string{}}
	// What "neighbor A activate" and its "no" say, by address.
	activate := map[string]bool{}
	for _, l := range bgpLines(block) {
		f := l.Fields()
		more := fmt.Errorf("ios: router bgp has %q, which is more than this provider supports", l.Text)
		switch {
		case f[0] == "bgp" && len(f) >= 2 && f[1] == "router-id":
			if len(f) != 3 {
				return nil, halfRead(l.Text)
			}
			b.RouterID = f[2]
		case f[0] == "bgp" && len(f) == 2 && f[1] == "log-neighbor-changes":
			logs = true
		case f[0] == "timers" && len(f) >= 2 && f[1] == "bgp":
			if len(f) != 4 {
				return nil, more
			}
			keepalive, err := strconv.Atoi(f[2])
			hold, err2 := strconv.Atoi(f[3])
			if err != nil || err2 != nil {
				return nil, halfRead(l.Text)
			}
			b.Keepalive, b.HoldTime = keepalive, hold
		case f[0] == "aggregate-address":
			if len(f) < 3 {
				return nil, halfRead(l.Text)
			}
			p, ok := prefixFrom(f[1], f[2])
			if !ok || p != p.Masked() {
				return nil, halfRead(l.Text)
			}
			for _, o := range f[3:] {
				if o != "as-set" && o != "summary-only" {
					return nil, more
				}
			}
			b.Aggregates = append(b.Aggregates, strings.Join(append([]string{p.String()}, f[3:]...), " "))
		case f[0] == "network":
			p, err := readNetwork(l)
			if err != nil {
				return nil, err
			}
			b.Networks = append(b.Networks, p)
		case f[0] == "redistribute":
			switch {
			case len(f) < 2 || !slices.Contains(redistributed, f[1]):
				return nil, halfRead(l.Text)
			case len(f) == 3 && (f[1] == "ospf" || f[1] == "eigrp"):
			case len(f) != 2:
				return nil, more
			}
			b.Redistribute = append(b.Redistribute, strings.Join(f[1:], " "))
		case len(f) == 4 && f[0] == "no" && f[1] == "neighbor" && f[3] == "activate":
			activate[f[2]] = false
		case f[0] == "neighbor":
			if len(f) < 3 {
				return nil, halfRead(l.Text)
			}
			if a, err := netip.ParseAddr(f[1]); err != nil || !a.Is4() {
				continue // A peer group, or IPv6.
			}
			nb := b.Neighbors[f[1]]
			switch f[2] {
			case "remote-as":
				if len(f) != 4 {
					return nil, halfRead(l.Text)
				}
				if nb.RemoteAS, err = strconv.ParseInt(f[3], 10, 64); err != nil {
					return nil, halfRead(l.Text)
				}
			case "description":
				if nb.Description = l.After(3); nb.Description == "" {
					return nil, halfRead(l.Text)
				}
			case "update-source":
				if len(f) != 4 {
					return nil, halfRead(l.Text)
				}
				nb.UpdateSource = f[3]
			case "next-hop-self":
				if len(f) != 3 {
					return nil, more
				}
				nb.NextHopSelf = true
			case "activate":
				if len(f) != 3 {
					return nil, more
				}
				activate[f[1]] = true
			case "peer-group":
				return nil, more
			}
			b.Neighbors[f[1]] = nb
		}
	}
	for _, a := range slices.Sorted(maps.Keys(b.Neighbors)) {
		if b.Neighbors[a].RemoteAS == 0 {
			return nil, fmt.Errorf("ios: router bgp has neighbor %s without a \"remote-as\", which this provider does not support", a)
		}
	}
	byDefault := !noDefaultUnicast(block)
	for a, n := range b.Neighbors {
		on, said := activate[a]
		if !said {
			on = byDefault
		}
		n.NoActivate = !on
		b.Neighbors[a] = n
	}
	slices.SortFunc(b.Networks, netip.Prefix.Compare)
	slices.Sort(b.Redistribute)
	slices.Sort(b.Aggregates)
	return b, nil
}

// BuildBGPConfig returns the configuration that takes BGP from what cfg
// has to desired; "" when there is nothing to change.
//
// What a neighbor is goes under "router bgp", and what is exchanged under
// "address-family ipv4", as IOS prints them; given to "router bgp" itself
// the latter leaves the router in the older form, without the family.
// New neighbors and networks come before old ones go.
func BuildBGPConfig(cfg Lines, desired BGP) (string, error) {
	have, err := RunningBGPNumber(cfg)
	if err != nil {
		return "", err
	}
	if have != 0 && have != desired.ASN {
		return "", fmt.Errorf("ios: the router runs BGP as AS %d; it can have only one", have)
	}
	current, err := RunningBGP(cfg, desired.ASN)
	if err != nil {
		return "", err
	}
	create := current == nil
	if create {
		current = &BGP{}
	}
	// family are the lines of "address-family ipv4".
	var lines, family []string
	if from, to := current.RouterID, desired.RouterID; from != to {
		if to == "" {
			lines = append(lines, "no bgp router-id")
		} else {
			lines = append(lines, "bgp router-id "+to)
		}
	}
	if to := desired.LogNeighborChanges; to != nil && (current.LogNeighborChanges == nil || *to != *current.LogNeighborChanges) {
		// A new one logs unless told not to.
		if *to {
			lines = append(lines, "bgp log-neighbor-changes")
		} else {
			lines = append(lines, "no bgp log-neighbor-changes")
		}
	}
	if current.Keepalive != desired.Keepalive || current.HoldTime != desired.HoldTime {
		if desired.HoldTime == 0 && desired.Keepalive == 0 {
			lines = append(lines, "no timers bgp")
		} else {
			lines = append(lines, fmt.Sprintf("timers bgp %d %d", desired.Keepalive, desired.HoldTime))
		}
	}
	for _, a := range slices.Sorted(maps.Keys(desired.Neighbors)) {
		from, to := current.Neighbors[a], desired.Neighbors[a]
		n := "neighbor " + a + " "
		if from.RemoteAS != to.RemoteAS {
			lines = append(lines, n+"remote-as "+strconv.FormatInt(to.RemoteAS, 10))
		}
		for _, s := range []struct{ keyword, from, to string }{
			{"description", from.Description, to.Description},
			{"update-source", from.UpdateSource, to.UpdateSource},
		} {
			switch {
			case s.from == s.to:
			case s.to == "":
				lines = append(lines, "no "+n+s.keyword)
			default:
				lines = append(lines, n+s.keyword+" "+s.to)
			}
		}
		if from.NextHopSelf != to.NextHopSelf {
			if to.NextHopSelf {
				family = append(family, n+"next-hop-self")
			} else {
				family = append(family, "no "+n+"next-hop-self")
			}
		}
	}
	// Last of the neighbor lines, since a neighbor needs its "remote-as"
	// first.
	for _, a := range slices.Sorted(maps.Keys(desired.Neighbors)) {
		had, exists := current.Neighbors[a]
		to := desired.Neighbors[a].NoActivate
		if !exists {
			block, err := cfg.One("router bgp")
			if err != nil {
				return "", err
			}
			// A new one is activated even where that is the default,
			// so that the family is there.
			had.NoActivate = !to || block != nil && noDefaultUnicast(block)
		}
		switch {
		case had.NoActivate == to:
		case to:
			family = append(family, "no neighbor "+a+" activate")
		default:
			family = append(family, "neighbor "+a+" activate")
		}
	}
	for _, s := range []struct{ from, to []string }{
		{networkLines(current.Networks), networkLines(desired.Networks)},
		{redistributeLines(current.Redistribute), redistributeLines(desired.Redistribute)},
	} {
		for _, l := range s.to {
			if !slices.Contains(s.from, l) {
				family = append(family, l)
			}
		}
		for _, l := range s.from {
			if !slices.Contains(s.to, l) {
				family = append(family, "no "+l)
			}
		}
	}
	// Removed before being added again: "no" with an option takes away
	// only the option (VERIFY).
	for _, a := range current.Aggregates {
		if !slices.Contains(desired.Aggregates, a) {
			family = append(family, "no "+aggregateLine(strings.Fields(a)[0]))
		}
	}
	for _, a := range slices.Sorted(slices.Values(desired.Aggregates)) {
		if !slices.Contains(current.Aggregates, a) {
			family = append(family, aggregateLine(a))
		}
	}
	if len(family) > 0 {
		lines = append(append(append(lines, "address-family ipv4"), family...), "exit-address-family")
	}
	for _, a := range slices.Sorted(maps.Keys(current.Neighbors)) {
		if _, kept := desired.Neighbors[a]; !kept {
			lines = append(lines, fmt.Sprintf("no neighbor %s remote-as %d", a, current.Neighbors[a].RemoteAS))
		}
	}
	if len(lines) == 0 && !create {
		return "", nil
	}
	return strings.Join(append([]string{"router bgp " + strconv.FormatInt(desired.ASN, 10)}, lines...), "\n"), nil
}

// aggregateLine is the line for an entry of BGP.Aggregates.
func aggregateLine(s string) string {
	prefix, options, _ := strings.Cut(s, " ")
	p, err := netip.ParsePrefix(prefix)
	if err != nil {
		return "aggregate-address " + s
	}
	return strings.TrimSpace("aggregate-address " + p.Addr().String() + " " + netmask(p.Bits()) + " " + options)
}

func networkLines(p []netip.Prefix) (out []string) {
	for _, n := range slices.SortedFunc(slices.Values(p), netip.Prefix.Compare) {
		out = append(out, networkLine(n))
	}
	return out
}

func redistributeLines(s []string) (out []string) {
	for _, r := range slices.Sorted(slices.Values(s)) {
		out = append(out, "redistribute "+r)
	}
	return out
}

// BuildBGPDelete returns the configuration that removes BGP of AS asn; ""
// when the router has none of that number.
func BuildBGPDelete(cfg Lines, asn int64) (string, error) {
	have, err := RunningBGPNumber(cfg)
	if err != nil || have != asn {
		return "", err
	}
	return "no router bgp " + strconv.FormatInt(asn, 10), nil
}
