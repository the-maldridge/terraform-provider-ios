package client

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// DefaultRouteDistance is the distance of a static route whose line has
// none.
const DefaultRouteDistance = 1

// StaticRoute is an "ip route" to a next hop, out of an interface, or
// both. The prefix, interface and next hop together tell one from
// another.
type StaticRoute struct {
	// Prefix is the network, "0.0.0.0/0", without host bits.
	Prefix netip.Prefix
	// Interface is the one the route leaves by, "Serial0/2/0:1"; ""
	// for none.
	Interface string
	// NextHop is an address; the zero Addr for a route that names only
	// its interface.
	NextHop  netip.Addr
	Distance int
	Name     string
}

var routeInterfaceRe = regexp.MustCompile(`^[A-Z][A-Za-z-]{2,}\d+(/\d+)*(\.\d+)?(:\d+)?$`)

// IsRouteInterface reports whether s is the full name of an interface a
// route can leave by.
func IsRouteInterface(s string) bool { return routeInterfaceRe.MatchString(s) }

// via is what follows the mask: the interface, the next hop or both.
func (r StaticRoute) via() string {
	var via []string
	if r.Interface != "" {
		via = append(via, r.Interface)
	}
	if r.NextHop.IsValid() {
		via = append(via, r.NextHop.String())
	}
	return strings.Join(via, " ")
}

// ID is the prefix and where the route goes: "0.0.0.0/0 192.0.2.1",
// "192.0.2.0/24 Serial0/0/0:1".
func (r StaticRoute) ID() string { return r.Prefix.String() + " " + r.via() }

func (r StaticRoute) line() string {
	s := fmt.Sprintf("ip route %s %s %s", r.Prefix.Addr(), netmask(r.Prefix.Bits()), r.via())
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
	bad := fmt.Errorf("ios: id %q is not a route: want a network and then an interface, a next hop or both, such as %q", id, "0.0.0.0/0 192.0.2.1")
	f := strings.Fields(id)
	if len(f) < 2 {
		return StaticRoute{}, bad
	}
	p, err := netip.ParsePrefix(f[0])
	if err != nil || !p.Addr().Is4() || p != p.Masked() {
		return StaticRoute{}, bad
	}
	r := StaticRoute{Prefix: p, Distance: DefaultRouteDistance}
	rest := r.readVia(f[1:])
	if len(rest) != 0 {
		return StaticRoute{}, bad
	}
	return r, nil
}

// readVia takes the interface and next hop off the front of f, and
// returns what follows them.
func (r *StaticRoute) readVia(f []string) []string {
	if len(f) > 0 && IsRouteInterface(f[0]) {
		r.Interface, f = f[0], f[1:]
	}
	if len(f) > 0 {
		if hop, err := netip.ParseAddr(f[0]); err == nil && hop.Is4() {
			r.NextHop, f = hop, f[1:]
		}
	}
	return f
}

// RunningStaticRoute returns the route with the prefix, interface and
// next hop of like, or nil when there is none. Options it cannot hold, such as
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
		route := StaticRoute{Prefix: p, Distance: DefaultRouteDistance}
		rest := route.readVia(f[2:])
		if route.via() == "" || p != like.Prefix || route.Interface != like.Interface || route.NextHop != like.NextHop {
			continue // Another route, or "dhcp".
		}
		if out != nil {
			return nil, fmt.Errorf("ios: running config has two routes %s", like.ID())
		}
		out, f = &route, rest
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
// with the prefix, interface and next hop of like; "" when there is none.
func BuildStaticRouteDelete(cfg Lines, like StaticRoute) (string, error) {
	r, err := RunningStaticRoute(cfg, like)
	if err != nil || r == nil {
		return "", err
	}
	return "no " + r.line(), nil
}
