package client

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// DefaultRouteDistance is the distance of a static route whose line has
// none.
const DefaultRouteDistance = 1

// StaticRoute is an "ip route" to a next hop. The prefix and the next hop
// together tell one from another.
type StaticRoute struct {
	// Prefix is the network, "0.0.0.0/0", without host bits.
	Prefix netip.Prefix
	// NextHop is an address. Routes out of an interface are not read.
	NextHop  netip.Addr
	Distance int
	Name     string
}

// ID is the prefix and the next hop: "0.0.0.0/0 192.0.2.1".
func (r StaticRoute) ID() string { return r.Prefix.String() + " " + r.NextHop.String() }

func (r StaticRoute) line() string {
	s := fmt.Sprintf("ip route %s %s %s", r.Prefix.Addr(), netmask(r.Prefix.Bits()), r.NextHop)
	if r.Distance != DefaultRouteDistance {
		s += " " + strconv.Itoa(r.Distance)
	}
	if r.Name != "" {
		s += " name " + r.Name
	}
	return s
}

// ParseStaticRouteID reads what ID writes.
func ParseStaticRouteID(id string) (StaticRoute, error) {
	if f := strings.Fields(id); len(f) == 2 {
		p, err := netip.ParsePrefix(f[0])
		hop, err2 := netip.ParseAddr(f[1])
		if err == nil && err2 == nil && p.Addr().Is4() && hop.Is4() && p == p.Masked() {
			return StaticRoute{Prefix: p, NextHop: hop, Distance: DefaultRouteDistance}, nil
		}
	}
	return StaticRoute{}, fmt.Errorf("ios: id %q is not a route: want a network and a next hop, such as %q", id, "0.0.0.0/0 192.0.2.1")
}

// RunningStaticRoute returns the route with the prefix and next hop of
// like, or nil when there is none. Options it cannot hold, such as
// "track 1", are an error.
func RunningStaticRoute(cfg Lines, like StaticRoute) (*StaticRoute, error) {
	found, err := cfg.Find("ip route")
	if err != nil {
		return nil, err
	}
	var out *StaticRoute
	for _, l := range found {
		f := l.Fields()[2:]
		if len(f) == 0 {
			return nil, halfRead(l.Text)
		}
		if _, err := netip.ParseAddr(f[0]); err != nil {
			continue // "ip route vrf NAME ...", "ip route static ..."
		}
		if len(f) < 3 {
			return nil, halfRead(l.Text)
		}
		p, ok := prefixFrom(f[0], f[1])
		if !ok {
			return nil, halfRead(l.Text)
		}
		hop, err := netip.ParseAddr(f[2])
		if err != nil || p != like.Prefix || hop != like.NextHop {
			continue // Out of an interface, or another route.
		}
		if out != nil {
			return nil, fmt.Errorf("ios: running config has two routes %s", like.ID())
		}
		out = &StaticRoute{Prefix: p, NextHop: hop, Distance: DefaultRouteDistance}
		f = f[3:]
		if len(f) > 0 {
			if n, err := strconv.Atoi(f[0]); err == nil {
				out.Distance = n
				f = f[1:]
			}
		}
		if len(f) > 0 && f[0] == "name" {
			if len(f) == 1 {
				return nil, halfRead(l.Text)
			}
			out.Name = f[1]
			f = f[2:]
		}
		if len(f) > 0 {
			return nil, fmt.Errorf("ios: %q has more than this provider supports", l.Text)
		}
	}
	return out, nil
}

// BuildStaticRouteConfig returns the configuration that takes a route
// from current (nil: there is none) to desired; "" when there is nothing
// to change. The new line replaces the old one, so the route is never
// gone: it may be the one the session depends on.
func BuildStaticRouteConfig(current *StaticRoute, desired StaticRoute) string {
	if current != nil && *current == desired {
		return ""
	}
	return desired.line()
}

// BuildStaticRouteDelete returns the configuration that removes the route
// with the prefix and next hop of like; "" when there is none.
func BuildStaticRouteDelete(cfg Lines, like StaticRoute) (string, error) {
	r, err := RunningStaticRoute(cfg, like)
	if err != nil || r == nil {
		return "", err
	}
	return "no " + r.line(), nil
}
