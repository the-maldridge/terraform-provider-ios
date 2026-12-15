package client

import (
	"fmt"
	"net/netip"
	"strings"
)

// NoAddress is the Address of an Interface without one.
const NoAddress = "none"

// autoNegotiate is what Duplex and Speed are unless set.
const autoNegotiate = "auto"

// Interface is a hardware interface. It is never created or removed here.
type Interface struct {
	// Name is the full name: "FastEthernet0/0".
	Name        string
	Description string
	// Address is the address and the length of its network,
	// "192.0.2.1/24", or NoAddress.
	Address string
	// Secondary are the further addresses, which are only read.
	Secondary []netip.Addr
	Shutdown  bool
	// Duplex and Speed are "" for an interface that has none.
	Duplex, Speed string
}

// InterfaceSettings are what an interface should have. A description of
// "" is none; any other "" or nil leaves the setting as it is.
type InterfaceSettings struct {
	Description   string
	Address       string
	Shutdown      *bool
	Duplex, Speed string
}

// RunningInterface returns the interface called name, or nil when there
// is none. Settings Interface has no field for are not read. An address
// from DHCP is an error.
func RunningInterface(cfg Lines, name string) (*Interface, error) {
	block, err := cfg.One("interface", name)
	if err != nil || block == nil {
		return nil, err
	}
	i := &Interface{Name: name, Address: NoAddress}
	for _, s := range []struct {
		keyword string
		value   *string
	}{{"description", &i.Description}, {"duplex", &i.Duplex}, {"speed", &i.Speed}} {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			if *s.value = l.After(1); *s.value == "" {
				return nil, halfRead(l.Text)
			}
		}
	}
	shutdown, err := block.Children.One("shutdown")
	if err != nil {
		return nil, err
	}
	i.Shutdown = shutdown != nil
	addresses, err := block.Children.Find("ip address")
	if err != nil {
		return nil, err
	}
	for _, l := range addresses {
		f := l.Fields()
		if len(f) == 2 {
			return nil, halfRead(l.Text)
		}
		if _, err := netip.ParseAddr(f[2]); err != nil {
			return nil, fmt.Errorf("ios: interface %s has %q; only a fixed address is supported", name, l.Text)
		}
		if len(f) < 4 {
			return nil, halfRead(l.Text)
		}
		p, ok := prefixFrom(f[2], f[3])
		switch {
		case !ok:
			return nil, halfRead(l.Text)
		case len(f) == 5 && f[4] == "secondary":
			i.Secondary = append(i.Secondary, p.Addr())
		case len(f) != 4 || i.Address != NoAddress:
			return nil, halfRead(l.Text)
		default:
			i.Address = p.String()
		}
	}
	return i, nil
}

// Holds reports whether one of the interface's addresses is one of addrs.
func (i Interface) Holds(addrs []netip.Addr) bool {
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(i.Address); err == nil && p.Addr() == a {
			return true
		}
		for _, s := range i.Secondary {
			if s == a {
				return true
			}
		}
	}
	return false
}

// CutsOff reports whether changing the interface to s would end a
// session to one of its addresses.
func (s InterfaceSettings) CutsOff(i Interface) bool {
	return s.Address != "" && s.Address != i.Address || s.Shutdown != nil && *s.Shutdown && !i.Shutdown
}

// BuildInterfaceConfig returns the configuration that takes an interface
// from current to desired; "" when there is nothing to change.
func BuildInterfaceConfig(current Interface, desired InterfaceSettings) (string, error) {
	var lines []string
	switch desired.Description {
	case current.Description:
	case "":
		lines = append(lines, "no description")
	default:
		lines = append(lines, "description "+desired.Description)
	}
	if desired.Address != "" && desired.Address != current.Address {
		if desired.Address == NoAddress {
			lines = append(lines, "no ip address")
		} else {
			p, err := netip.ParsePrefix(desired.Address)
			if err != nil || !p.Addr().Is4() {
				return "", fmt.Errorf("ios: %q is not an address and a length, such as 192.0.2.1/24", desired.Address)
			}
			lines = append(lines, "ip address "+p.Addr().String()+" "+netmask(p.Bits()))
		}
	}
	// IOS wants a fixed speed before a fixed duplex.
	speed, duplex := "", ""
	if desired.Speed != "" && desired.Speed != current.Speed {
		speed = "speed " + desired.Speed
	}
	if desired.Duplex != "" && desired.Duplex != current.Duplex {
		duplex = "duplex " + desired.Duplex
	}
	if desired.Speed == autoNegotiate {
		speed, duplex = duplex, speed
	}
	for _, l := range []string{speed, duplex} {
		if l != "" {
			lines = append(lines, l)
		}
	}
	if desired.Shutdown != nil && *desired.Shutdown != current.Shutdown {
		if *desired.Shutdown {
			lines = append(lines, "shutdown")
		} else {
			lines = append(lines, "no shutdown")
		}
	}
	if len(lines) == 0 {
		return "", nil
	}
	return "interface " + current.Name + "\n" + strings.Join(lines, "\n"), nil
}

// ClearedInterface is what an interface of a new router has: nothing,
// and shut down.
func ClearedInterface(current Interface) InterfaceSettings {
	down := true
	s := InterfaceSettings{Address: NoAddress, Shutdown: &down}
	if current.Duplex != "" {
		s.Duplex = autoNegotiate
	}
	if current.Speed != "" {
		s.Speed = autoNegotiate
	}
	return s
}
