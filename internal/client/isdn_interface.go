package client

import (
	"fmt"
	"net/netip"
	"strings"
)

// DefaultIncomingVoice is the "isdn incoming-voice" a new PRI has.
const DefaultIncomingVoice = "voice"

// ISDNInterface is the interface of a PRI's D channel. "pri-group" makes
// them, so one is never created or removed here.
type ISDNInterface struct {
	// Interface is the name, "Serial0/0/0:23".
	Interface string
	// SwitchType is always there on a router with a global one, which it
	// starts as. In a desired ISDNInterface, "" leaves it as it is.
	SwitchType string
	// IncomingVoice is "voice" or "modem"; "" when not set.
	IncomingVoice string
	CDP           bool
	Description   string
	// Emulate is the side of the line the router plays, EmulateUser or
	// EmulateNetwork. In a desired ISDNInterface, "" leaves it.
	Emulate string
	// CallingName is "isdn supp-service name calling", NegotiateB
	// "isdn negotiate-bchan". RunningISDNInterface always sets them; nil in
	// a desired ISDNInterface leaves the setting.
	CallingName, NegotiateB *bool
	// SendAlerting is "isdn send-alerting".
	SendAlerting *bool
	// DisplayIE and ConnectedNumber are whether the display and the
	// connected number information elements are sent. Both are, unless a
	// "no isdn outgoing ..." line says otherwise (VERIFY for every switch
	// type). As with CallingName, they and SendAlerting are always set
	// when read, and nil leaves them in a desired ISDNInterface.
	DisplayIE, ConnectedNumber *bool
	// NumberMaps are what follows "isdn map address", in the router's
	// order: ".* plan isdn type national". Never nil when read; nil in a
	// desired ISDNInterface leaves them, and empty removes them.
	NumberMaps []string
	// Unnumbered is the interface of "ip unnumbered", and T310 the
	// milliseconds of "isdn timer T310"; "" for none.
	Unnumbered, T310 string
	// Address is the channel's own, "192.0.2.1/24"; "" for none.
	// Secondary addresses are not read.
	Address string
	// IntegrateCalltype is "isdn integrate calltype all": the B channels
	// take data calls as well as voice.
	IntegrateCalltype bool
}

// The values of "isdn protocol-emulate". A PRI is the user side unless
// told otherwise.
const (
	EmulateUser    = "user"
	EmulateNetwork = "network"
)

// RunningISDNInterface returns the interface, or nil when there is none.
// Settings ISDNInterface has no field for are not read.
func RunningISDNInterface(cfg Lines, name string) (*ISDNInterface, error) {
	block, err := cfg.One("interface", name)
	if err != nil || block == nil {
		return nil, err
	}
	i := &ISDNInterface{Interface: name}
	if i.SwitchType, err = RunningISDNSwitchType(block.Children); err != nil {
		return nil, err
	}
	voice, err := block.Children.One("isdn incoming-voice")
	if err != nil {
		return nil, err
	}
	if voice != nil {
		f := voice.Fields()
		if len(f) < 3 {
			return nil, halfRead(voice.Text)
		}
		if len(f) > 3 {
			// "isdn incoming-voice modem 56".
			return nil, fmt.Errorf("ios: interface %s has %q, which is more than this provider supports", name, voice.Text)
		}
		i.IncomingVoice = f[2]
	}
	for _, s := range []struct {
		keyword string
		value   *string
	}{{"ip unnumbered", &i.Unnumbered}, {t310Line, &i.T310}} {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			f, n := l.Fields(), len(strings.Fields(s.keyword))
			if len(f) != n+1 {
				return nil, halfRead(l.Text)
			}
			*s.value = f[n]
		}
	}
	addresses, err := block.Children.Find("ip address")
	if err != nil {
		return nil, err
	}
	for _, l := range addresses {
		f := l.Fields()
		if len(f) == 5 && f[4] == "secondary" {
			continue
		}
		if len(f) != 4 || i.Address != "" {
			return nil, halfRead(l.Text)
		}
		p, ok := prefixFrom(f[2], f[3])
		if !ok {
			return nil, halfRead(l.Text)
		}
		i.Address = p.String()
	}
	integrate, err := block.Children.One(integrateLine)
	if err != nil {
		return nil, err
	}
	i.IntegrateCalltype = integrate != nil
	noCDP, err := block.Children.One("no cdp enable")
	if err != nil {
		return nil, err
	}
	i.CDP = noCDP == nil
	description, err := block.Children.One("description")
	if err != nil {
		return nil, err
	}
	if description != nil {
		if i.Description = description.After(1); i.Description == "" {
			return nil, halfRead(description.Text)
		}
	}
	emulate, err := block.Children.One("isdn protocol-emulate")
	if err != nil {
		return nil, err
	}
	i.Emulate = EmulateUser
	if emulate != nil {
		if f := emulate.Fields(); len(f) != 3 || f[2] != EmulateUser && f[2] != EmulateNetwork {
			return nil, halfRead(emulate.Text)
		}
		i.Emulate = emulate.Fields()[2]
	}
	for _, s := range []struct {
		line string
		into **bool
	}{{callingNameLine, &i.CallingName}, {negotiateBLine, &i.NegotiateB}, {sendAlertingLine, &i.SendAlerting}} {
		l, err := block.Children.One(s.line)
		if err != nil {
			return nil, err
		}
		// "isdn negotiate-bchan resend-setup": sending the line without
		// the option could drop it.
		if l != nil && len(l.Fields()) != len(strings.Fields(s.line)) {
			return nil, fmt.Errorf("ios: interface %s has %q, which is more than this provider supports", name, l.Text)
		}
		on := l != nil
		*s.into = &on
	}
	for _, s := range []struct {
		line string
		into **bool
	}{{displayIELine, &i.DisplayIE}, {connectedNumberLine, &i.ConnectedNumber}} {
		l, err := block.Children.One("no " + s.line)
		if err != nil {
			return nil, err
		}
		sent := l == nil
		*s.into = &sent
	}
	maps, err := block.Children.Find(numberMapLine)
	if err != nil {
		return nil, err
	}
	i.NumberMaps = []string{}
	for _, l := range maps {
		// An address alone says nothing about it.
		if len(l.Fields()) < 5 {
			return nil, halfRead(l.Text)
		}
		i.NumberMaps = append(i.NumberMaps, l.After(3))
	}
	return i, nil
}

const (
	callingNameLine = "isdn supp-service name calling"
	negotiateBLine  = "isdn negotiate-bchan"

	sendAlertingLine    = "isdn send-alerting"
	displayIELine       = "isdn outgoing display-ie"
	connectedNumberLine = "isdn outgoing ie connected-number"
	numberMapLine       = "isdn map address"
	t310Line            = "isdn timer T310"
	integrateLine       = "isdn integrate calltype all"
)

// BuildISDNInterfaceConfig returns the configuration that takes the
// interface from current to desired; "" when there is nothing to change.
func BuildISDNInterfaceConfig(current, desired ISDNInterface) string {
	var lines []string
	switch desired.Description {
	case current.Description:
	case "":
		lines = append(lines, "no description")
	default:
		lines = append(lines, "description "+desired.Description)
	}
	// An address goes before "ip unnumbered" comes, and comes after it
	// has gone.
	if current.Address != "" && desired.Address == "" {
		lines = append(lines, "no ip address")
	}
	for _, s := range []struct{ keyword, from, to string }{{"ip unnumbered", current.Unnumbered, desired.Unnumbered}, {t310Line, current.T310, desired.T310}} {
		switch {
		case s.from == s.to:
		case s.to == "":
			lines = append(lines, "no "+s.keyword)
		default:
			lines = append(lines, s.keyword+" "+s.to)
		}
	}
	if desired.Address != "" && desired.Address != current.Address {
		// The provider has checked that it is a prefix.
		if p, err := netip.ParsePrefix(desired.Address); err == nil {
			lines = append(lines, "ip address "+p.Addr().String()+" "+netmask(p.Bits()))
		}
	}
	switch {
	case current.IntegrateCalltype == desired.IntegrateCalltype:
	case desired.IntegrateCalltype:
		lines = append(lines, integrateLine)
	default:
		lines = append(lines, "no "+integrateLine)
	}
	if desired.SwitchType != "" && current.SwitchType != desired.SwitchType {
		lines = append(lines, "isdn switch-type "+desired.SwitchType)
	}
	// Integrating the call types removes "isdn incoming-voice voice"
	// by itself.
	integrating := desired.IntegrateCalltype && !current.IntegrateCalltype
	removedByRouter := integrating && desired.IncomingVoice == "" && current.IncomingVoice == DefaultIncomingVoice
	if current.IncomingVoice != desired.IncomingVoice && !removedByRouter {
		if desired.IncomingVoice == "" {
			lines = append(lines, "no isdn incoming-voice "+current.IncomingVoice)
		} else {
			lines = append(lines, "isdn incoming-voice "+desired.IncomingVoice)
		}
	}
	if desired.Emulate != "" && desired.Emulate != current.Emulate {
		lines = append(lines, "isdn protocol-emulate "+desired.Emulate)
	}
	for _, s := range []struct {
		line     string
		from, to *bool
		// def is what a new PRI has.
		def bool
	}{
		{callingNameLine, current.CallingName, desired.CallingName, false},
		{negotiateBLine, current.NegotiateB, desired.NegotiateB, false},
		{sendAlertingLine, current.SendAlerting, desired.SendAlerting, false},
		{displayIELine, current.DisplayIE, desired.DisplayIE, true},
		{connectedNumberLine, current.ConnectedNumber, desired.ConnectedNumber, true},
	} {
		on := s.def
		if s.from != nil {
			on = *s.from
		}
		switch {
		case s.to == nil || *s.to == on:
		case *s.to:
			lines = append(lines, s.line)
		default:
			lines = append(lines, "no "+s.line)
		}
	}
	if desired.NumberMaps != nil {
		// The router keeps them in the order they came, so everything
		// from the first difference on is made again.
		same := 0
		for same < len(current.NumberMaps) && same < len(desired.NumberMaps) && current.NumberMaps[same] == desired.NumberMaps[same] {
			same++
		}
		for _, m := range current.NumberMaps[same:] {
			lines = append(lines, "no "+numberMapLine+" "+m)
		}
		for _, m := range desired.NumberMaps[same:] {
			lines = append(lines, numberMapLine+" "+m)
		}
	}
	if current.CDP != desired.CDP {
		if desired.CDP {
			lines = append(lines, "cdp enable")
		} else {
			lines = append(lines, "no cdp enable")
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "interface " + desired.Interface + "\n" + strings.Join(lines, "\n")
}

// BuildISDNInterfaceClear returns the configuration that takes the
// interface back to what a new PRI has; "" when it has that or is not
// there. The switch type becomes the global one, if there is one.
func BuildISDNInterfaceClear(cfg Lines, name string) (string, error) {
	current, err := RunningISDNInterface(cfg, name)
	if err != nil || current == nil {
		return "", err
	}
	global, err := RunningISDNSwitchType(cfg)
	if err != nil {
		return "", err
	}
	off, on := false, true
	return BuildISDNInterfaceConfig(*current, ISDNInterface{
		Interface: name, SwitchType: global, IncomingVoice: DefaultIncomingVoice, Emulate: EmulateUser, CallingName: &off, NegotiateB: &off,
		SendAlerting: &off, DisplayIE: &on, ConnectedNumber: &on, NumberMaps: []string{},
	}), nil
}
