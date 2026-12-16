package client

import "fmt"

// NATSource is an "ip nat inside source list": the hosts an access list
// permits are translated to the address of an interface.
type NATSource struct {
	AccessList string
	Interface  string
	// Overload lets many hosts share the address.
	Overload bool
}

const natSourceLine = "ip nat inside source list"

func (n NATSource) line() string {
	s := natSourceLine + " " + n.AccessList + " interface " + n.Interface
	if n.Overload {
		s += " overload"
	}
	return s
}

// RunningNATSource returns the rule of the access list, or nil when
// there is none. A rule to a pool, or of a VRF, is an error.
func RunningNATSource(cfg Lines, accessList string) (*NATSource, error) {
	l, err := cfg.One(natSourceLine, accessList)
	if err != nil || l == nil {
		return nil, err
	}
	f := l.Fields()[6:]
	if len(f) < 2 {
		return nil, halfRead(l.Text)
	}
	n := &NATSource{AccessList: accessList, Interface: f[1], Overload: len(f) == 3 && f[2] == "overload"}
	if f[0] != "interface" || len(f) > 3 || len(f) == 3 && !n.Overload {
		return nil, fmt.Errorf("ios: %q has more than this provider supports", l.Text)
	}
	return n, nil
}

// BuildNATSourceConfig returns the configuration that takes a rule from
// current (nil: there is none) to desired; "" when there is nothing to
// change. The router has one rule for a list, so the old one goes first.
func BuildNATSourceConfig(current *NATSource, desired NATSource) string {
	switch {
	case current == nil:
		return desired.line()
	case *current == desired:
		return ""
	}
	return "no " + current.line() + "\n" + desired.line()
}

// BuildNATSourceDelete returns the configuration that removes a rule; ""
// for nil.
func BuildNATSourceDelete(current *NATSource) string {
	if current == nil {
		return ""
	}
	return "no " + current.line()
}
