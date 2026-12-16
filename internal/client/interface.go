package client

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// NoAddress is the Address of an Interface without one.
const NoAddress = "none"

// DHCPAddress is the Address of an Interface that asks a DHCP server for
// one. InterfaceLease finds what it got.
const DHCPAddress = "dhcp"

const h323SourceLine = "h323-gateway voip bind srcaddr"

// unnumberedPrefix starts the Address of an Interface that uses the
// address of another one: "unnumbered Loopback0".
const unnumberedPrefix = "unnumbered "

// Unnumbered is the interface whose address an Address borrows; false
// when it is not one that borrows.
func Unnumbered(address string) (string, bool) {
	return strings.CutPrefix(address, unnumberedPrefix)
}

// autoNegotiate is what Duplex and Speed are unless set.
const autoNegotiate = "auto"

// Interface is an interface of the router. Of them only a loopback is
// ever created or removed here.
type Interface struct {
	// Name is the full name: "FastEthernet0/0".
	Name        string
	Description string
	// Address is the address and the length of its network,
	// "192.0.2.1/24", NoAddress, DHCPAddress or "unnumbered Loopback0".
	Address string
	// Lender is the interface an unnumbered one borrows its address
	// from; nil for any other, or when it is not there.
	Lender *Interface
	// Secondary are the further addresses, which are only read.
	Secondary []netip.Addr
	Shutdown  bool
	// NAT is the side of address translation the interface is on,
	// NATInside, NATOutside or NoNAT.
	NAT string
	// H323Source is the address of "h323-gateway voip bind srcaddr", or
	// NoAddress.
	H323Source string
	// Portfast is "spanning-tree portfast" of a switch port. Its forms
	// for trunks count as off.
	Portfast bool
	// Duplex and Speed are "" for an interface that has none.
	Duplex, Speed string
	// Dot1Q is the VLAN of "encapsulation dot1Q" of a subinterface,
	// PPPoEGroup the group of "pppoe enable group" and MTU "mtu"; "" for
	// none.
	Dot1Q, PPPoEGroup, MTU string
	// MediaType is the connector of a port that has two, "sfp"; "" for
	// the RJ45 one, whether or not the router says so.
	MediaType string
}

// MediaRJ45 is the "media-type" a port with two connectors starts with.
const MediaRJ45 = "rj45"

const nativeVLAN = "native"

// InterfaceSettings are what an interface should have. A description of
// "" is none; any other "" or nil leaves the setting as it is.
type InterfaceSettings struct {
	Description   string
	Address       string
	Shutdown      *bool
	Duplex, Speed string
	NAT           string
	H323Source    string
	Portfast      *bool
	// Dot1Q, PPPoEGroup and MTU: nil leaves the setting, "" removes it.
	Dot1Q, PPPoEGroup, MTU, MediaType *string
}

// The sides of "ip nat", and NoNAT for an interface on neither.
const (
	NATInside  = "inside"
	NATOutside = "outside"
	NoNAT      = "none"
)

var loopbackRe = regexp.MustCompile(`^Loopback[0-9]+$`)

// IsLoopback reports whether name is a loopback, the one kind of
// interface that is made and removed here.
func IsLoopback(name string) bool { return loopbackRe.MatchString(name) }

// RunningInterface returns the interface called name, or nil when there
// is none. Settings Interface has no field for are not read. "ip address
// dhcp" with options, and other ways to get an address, are errors.
func RunningInterface(cfg Lines, name string) (*Interface, error) {
	block, err := cfg.One("interface", name)
	if err != nil || block == nil {
		return nil, err
	}
	i := &Interface{Name: name, Address: NoAddress, NAT: NoNAT, H323Source: NoAddress}
	h323, err := block.Children.One(h323SourceLine)
	if err != nil {
		return nil, err
	}
	if h323 != nil {
		f := h323.Fields()
		if len(f) != 5 {
			return nil, halfRead(h323.Text)
		}
		i.H323Source = f[4]
	}
	portfast, err := block.Children.Find("spanning-tree portfast")
	if err != nil {
		return nil, err
	}
	for _, l := range portfast {
		f := l.Fields()
		i.Portfast = i.Portfast || len(f) == 2 || len(f) == 3 && f[2] == "edge"
	}
	for _, side := range []string{NATInside, NATOutside} {
		l, err := block.Children.One("ip nat " + side)
		if err != nil {
			return nil, err
		}
		if l != nil {
			i.NAT = side
		}
	}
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
	for _, s := range []struct {
		keyword string
		value   *string
	}{{"encapsulation dot1Q", &i.Dot1Q}, {"pppoe enable group", &i.PPPoEGroup}, {"mtu", &i.MTU}} {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			f, n := l.Fields(), len(strings.Fields(s.keyword))
			if len(f) == n+2 && s.value == &i.Dot1Q && f[n+1] == nativeVLAN {
				*s.value = f[n] + " " + nativeVLAN
				continue
			}
			if len(f) != n+1 {
				return nil, halfRead(l.Text)
			}
			*s.value = f[n]
		}
	}
	media, err := block.Children.One("media-type")
	if err != nil {
		return nil, err
	}
	if media != nil {
		switch i.MediaType = media.After(1); i.MediaType {
		case "":
			return nil, halfRead(media.Text)
		case MediaRJ45:
			i.MediaType = ""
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
		if f[2] == DHCPAddress && len(f) == 3 && i.Address == NoAddress {
			i.Address = DHCPAddress
			continue
		}
		if _, err := netip.ParseAddr(f[2]); err != nil {
			return nil, fmt.Errorf("ios: interface %s has %q; only a fixed address and a plain \"ip address dhcp\" are supported", name, l.Text)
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
	unnumbered, err := block.Children.One("ip unnumbered")
	if err != nil {
		return nil, err
	}
	if unnumbered != nil {
		// "ip unnumbered Loopback0 poll" would lose its option.
		f := unnumbered.Fields()
		if len(f) != 3 || i.Address != NoAddress || f[2] == name {
			return nil, halfRead(unnumbered.Text)
		}
		i.Address = unnumberedPrefix + f[2]
		lender, err := cfg.One("interface", f[2])
		if err != nil {
			return nil, err
		}
		// One that borrows itself has nothing to lend, and reading it
		// could go round for ever.
		if lender != nil {
			again, err := lender.Children.One("ip unnumbered")
			if err != nil {
				return nil, err
			}
			if again == nil {
				if i.Lender, err = RunningInterface(cfg, f[2]); err != nil {
					return nil, err
				}
			}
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
	if i.Lender != nil {
		return i.Lender.Holds(addrs)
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
	// The encapsulation is set before what needs it, and removed after.
	set := func(keyword, from string, to *string) {
		switch {
		case to == nil || *to == from:
		case *to == "":
			lines = append(lines, "no "+keyword)
		default:
			lines = append(lines, keyword+" "+*to)
		}
	}
	if desired.Dot1Q != nil && *desired.Dot1Q != "" {
		set("encapsulation dot1Q", current.Dot1Q, desired.Dot1Q)
	}
	set("mtu", current.MTU, desired.MTU)
	set("media-type", current.MediaType, desired.MediaType)
	if desired.Address != "" && desired.Address != current.Address {
		switch desired.Address {
		case NoAddress:
			if _, ok := Unnumbered(current.Address); ok {
				lines = append(lines, "no ip unnumbered")
			} else {
				lines = append(lines, "no ip address")
			}
		case DHCPAddress:
			lines = append(lines, "ip address dhcp")
		default:
			if from, ok := Unnumbered(desired.Address); ok {
				lines = append(lines, "ip unnumbered "+from)
				break
			}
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
	if desired.NAT != "" && desired.NAT != current.NAT && !(desired.NAT == NoNAT && current.NAT == "") {
		if desired.NAT == NoNAT {
			lines = append(lines, "no ip nat "+current.NAT)
		} else {
			lines = append(lines, "ip nat "+desired.NAT)
		}
	}
	if desired.H323Source != "" && desired.H323Source != current.H323Source && !(desired.H323Source == NoAddress && current.H323Source == "") {
		if desired.H323Source == NoAddress {
			lines = append(lines, "no "+h323SourceLine+" "+current.H323Source)
		} else {
			lines = append(lines, h323SourceLine+" "+desired.H323Source)
		}
	}
	if desired.Portfast != nil && *desired.Portfast != current.Portfast {
		if *desired.Portfast {
			lines = append(lines, "spanning-tree portfast")
		} else {
			lines = append(lines, "no spanning-tree portfast")
		}
	}
	set("pppoe enable group", current.PPPoEGroup, desired.PPPoEGroup)
	if desired.Dot1Q != nil && *desired.Dot1Q == "" {
		set("encapsulation dot1Q", current.Dot1Q, desired.Dot1Q)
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

// ShowIPInterfaceBrief is the command InterfaceLease reads.
const ShowIPInterfaceBrief = "show ip interface brief"

// InterfaceLease returns the address an interface has right now, from the
// output of ShowIPInterfaceBrief; not valid when it has none. An interface
// that is not listed, or cannot be read, is an error.
func InterfaceLease(output, name string) (netip.Addr, error) {
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != name {
			continue
		}
		// Interface, IP-Address, OK?, Method, Status (one or two words),
		// Protocol.
		if len(f) < 6 {
			return netip.Addr{}, halfReadShow(ShowIPInterfaceBrief, line)
		}
		if f[1] == "unassigned" {
			return netip.Addr{}, nil
		}
		a, err := netip.ParseAddr(f[1])
		if err != nil {
			return netip.Addr{}, halfReadShow(ShowIPInterfaceBrief, line)
		}
		return a, nil
	}
	return netip.Addr{}, fmt.Errorf("ios: %s does not list %s", ShowIPInterfaceBrief, name)
}

// ClearedInterface is what an interface of a new router has: nothing,
// and shut down.
func ClearedInterface(current Interface) InterfaceSettings {
	down := true
	off := false
	none := ""
	s := InterfaceSettings{Address: NoAddress, Shutdown: &down, NAT: NoNAT, H323Source: NoAddress, Portfast: &off, Dot1Q: &none, PPPoEGroup: &none, MTU: &none, MediaType: &none}
	if current.Duplex != "" {
		s.Duplex = autoNegotiate
	}
	if current.Speed != "" {
		s.Speed = autoNegotiate
	}
	return s
}

// BuildLoopbackConfig returns the configuration that creates the
// loopback name with the settings s. A new one is up and has nothing.
func BuildLoopbackConfig(name string, s InterfaceSettings) (string, error) {
	out, err := BuildInterfaceConfig(Interface{Name: name, Address: NoAddress, NAT: NoNAT, H323Source: NoAddress}, s)
	if err != nil || out != "" {
		return out, err
	}
	return "interface " + name, nil
}
