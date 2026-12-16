package client

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// VoiceServiceVoIP is the "voice service voip" of the router: settings
// for all VoIP calls. In a desired one, a nil list and a "" leave the
// setting as it is; an empty list removes every entry.
type VoiceServiceVoIP struct {
	// TrustedAddresses are the hosts ("192.0.2.1") and networks
	// ("192.0.2.0/24") of "ip address trusted list".
	TrustedAddresses []string
	// AllowConnections are the call types that may be connected:
	// "sip to h323".
	AllowConnections []string
	// BindControl and BindMedia are the interfaces SIP uses.
	BindControl, BindMedia string
	// FaxProtocol is what follows "fax protocol"; "" when the router has
	// its default.
	FaxProtocol string
	// RedirectIP2IP is "redirect ip2ip": a redirected call is passed on.
	// In a desired one, nil leaves it.
	RedirectIP2IP *bool
}

// TrustedAddress returns an address or a network the way
// VoiceServiceVoIP holds it. Host bits in a network are an error.
func TrustedAddress(s string) (string, error) {
	if a, err := netip.ParseAddr(s); err == nil && a.Is4() {
		return a.String(), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() {
		return "", fmt.Errorf("ios: %q is not an IPv4 address or network, such as 192.0.2.1 or 192.0.2.0/24", s)
	}
	if p != p.Masked() {
		return "", fmt.Errorf("ios: %q has bits set beyond its length; the network is %s", s, p.Masked())
	}
	if p.Bits() == 32 {
		return p.Addr().String(), nil
	}
	return p.String(), nil
}

// trustedLine is the "ipv4" line for an address TrustedAddress returned.
func trustedLine(s string) string {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return "ipv4 " + s
	}
	return "ipv4 " + p.Addr().String() + " " + netmask(p.Bits())
}

// readTrustedLine is the other way around.
func readTrustedLine(l *Line) (string, error) {
	f := l.Fields()
	switch len(f) {
	case 2:
		if a, err := netip.ParseAddr(f[1]); err == nil && a.Is4() {
			return f[1], nil
		}
	case 3:
		if p, ok := prefixFrom(f[1], f[2]); ok {
			if s, err := TrustedAddress(p.String()); err == nil {
				return s, nil
			}
		}
	}
	return "", halfRead(l.Text)
}

// RunningVoiceServiceVoIP returns the settings of "voice service voip".
// A router without any has an empty one, with lists that are not nil.
// Settings VoiceServiceVoIP has no field for are not read.
func RunningVoiceServiceVoIP(cfg Lines) (VoiceServiceVoIP, error) {
	v := VoiceServiceVoIP{TrustedAddresses: []string{}, AllowConnections: []string{}}
	block, err := cfg.One("voice service voip")
	off := false
	v.RedirectIP2IP = &off
	if err != nil || block == nil {
		return v, err
	}
	redirect, err := block.Children.One("redirect ip2ip")
	if err != nil {
		return v, err
	}
	*v.RedirectIP2IP = redirect != nil
	list, err := block.Children.One("ip address trusted list")
	if err != nil {
		return v, err
	}
	if list != nil {
		hosts, err := list.Children.Find("ipv4")
		if err != nil {
			return v, err
		}
		for _, l := range hosts {
			a, err := readTrustedLine(l)
			if err != nil {
				return v, err
			}
			v.TrustedAddresses = append(v.TrustedAddresses, a)
		}
	}
	allow, err := block.Children.Find("allow-connections")
	if err != nil {
		return v, err
	}
	for _, l := range allow {
		if f := l.Fields(); len(f) != 4 || f[2] != "to" {
			return v, halfRead(l.Text)
		}
		v.AllowConnections = append(v.AllowConnections, strings.Join(l.Fields()[1:], " "))
	}
	fax, err := block.Children.One("fax protocol")
	if err != nil {
		return v, err
	}
	if fax != nil {
		if v.FaxProtocol = fax.After(2); v.FaxProtocol == "" {
			return v, halfRead(fax.Text)
		}
	}
	sip, err := block.Children.One("sip")
	if err != nil || sip == nil {
		return v, err
	}
	binds, err := sip.Children.Find("bind")
	if err != nil {
		return v, err
	}
	for _, l := range binds {
		f := l.Fields()
		if len(f) < 4 {
			return v, halfRead(l.Text)
		}
		into := map[string]*string{"control": &v.BindControl, "media": &v.BindMedia}[f[1]]
		if into == nil || *into != "" || f[2] != "source-interface" || len(f) > 4 {
			return v, fmt.Errorf("ios: sip under voice service voip has %q, which this provider does not support", l.Text)
		}
		*into = f[3]
	}
	return v, nil
}

// BuildVoiceServiceVoIPConfig returns the configuration that takes the
// settings from current to desired; "" when there is nothing to change.
//
// The trusted list and "sip" are contexts of their own, and a line of the
// level above is not understood inside them, so each part enters "voice
// service voip" again. New entries come before old ones go: a moment
// with both beats one with neither.
func BuildVoiceServiceVoIPConfig(current, desired VoiceServiceVoIP) string {
	var lines []string
	part := func(context string, change []string) {
		if len(change) == 0 {
			return
		}
		lines = append(lines, "voice service voip")
		if context != "" {
			lines = append(lines, context)
		}
		lines = append(lines, change...)
	}
	diff := func(from, to []string, line func(string) string) (change []string) {
		if to == nil {
			return nil
		}
		for _, s := range slices.Sorted(slices.Values(to)) {
			if !slices.Contains(from, s) {
				change = append(change, line(s))
			}
		}
		for _, s := range slices.Sorted(slices.Values(from)) {
			if !slices.Contains(to, s) {
				change = append(change, "no "+line(s))
			}
		}
		return change
	}
	part("ip address trusted list", diff(current.TrustedAddresses, desired.TrustedAddresses, trustedLine))
	part("", diff(current.AllowConnections, desired.AllowConnections, func(s string) string { return "allow-connections " + s }))
	switch desired.FaxProtocol {
	case current.FaxProtocol:
	case "":
		part("", []string{"no fax protocol"})
	default:
		part("", []string{"fax protocol " + desired.FaxProtocol})
	}
	if to := desired.RedirectIP2IP; to != nil && *to != (current.RedirectIP2IP != nil && *current.RedirectIP2IP) {
		if *to {
			part("", []string{"redirect ip2ip"})
		} else {
			part("", []string{"no redirect ip2ip"})
		}
	}
	var binds []string
	for _, b := range []struct{ kind, from, to string }{
		{"control", current.BindControl, desired.BindControl},
		{"media", current.BindMedia, desired.BindMedia},
	} {
		switch b.to {
		case b.from:
		case "":
			binds = append(binds, "no bind "+b.kind+" source-interface "+b.from)
		default:
			binds = append(binds, "bind "+b.kind+" source-interface "+b.to)
		}
	}
	part("sip", binds)
	return strings.Join(lines, "\n")
}

// BuildVoiceServiceVoIPClear returns the configuration that removes every
// setting VoiceServiceVoIP has; "" when there are none.
func BuildVoiceServiceVoIPClear(current VoiceServiceVoIP) string {
	off := false
	return BuildVoiceServiceVoIPConfig(current, VoiceServiceVoIP{TrustedAddresses: []string{}, AllowConnections: []string{}, RedirectIP2IP: &off})
}
