package client

import "strings"

// PPPInterface are the PPP and dial-up settings of an interface: the D
// channel of a PRI, a Virtual-Template or a Group-Async. A string is what
// follows the keywords of its line, "" without one.
type PPPInterface struct {
	Interface string
	// Encapsulation is "encapsulation ppp", which a Virtual-Template has
	// without saying so.
	Encapsulation, HeaderCompression, Multilink bool
	// NoKeepalive is "no keepalive".
	NoKeepalive bool
	// NoCDP is "no cdp enable". It is read only, to be put back: the line
	// is not this type's to change.
	NoCDP bool

	DialerIdleTimeout string
	// Autodetect is "autodetect encapsulation", such as "ppp v120".
	Autodetect string
	// PeerPools is "peer default ip address pool": one pool or several.
	PeerPools      string
	Authentication string
	IPCPDNS        string
	Compress       string
	AsyncMode      string
	GroupRange     string
}

type pppSetting struct {
	keyword string
	// no is what removes the line.
	no    string
	value func(*PPPInterface) *string
}

var pppValues = []pppSetting{
	{"group-range", "no group-range", func(p *PPPInterface) *string { return &p.GroupRange }},
	{"async mode", "no async mode", func(p *PPPInterface) *string { return &p.AsyncMode }},
	{"dialer idle-timeout", "no dialer idle-timeout", func(p *PPPInterface) *string { return &p.DialerIdleTimeout }},
	{"autodetect encapsulation", "no autodetect encapsulation", func(p *PPPInterface) *string { return &p.Autodetect }},
	{"peer default ip address pool", "no peer default ip address", func(p *PPPInterface) *string { return &p.PeerPools }},
	{"compress", "no compress", func(p *PPPInterface) *string { return &p.Compress }},
	{"ppp authentication", "no ppp authentication", func(p *PPPInterface) *string { return &p.Authentication }},
	{"ppp ipcp dns", "no ppp ipcp dns", func(p *PPPInterface) *string { return &p.IPCPDNS }},
}

var pppFlags = []struct {
	line  string
	value func(*PPPInterface) *bool
}{
	{"ip tcp header-compression", func(p *PPPInterface) *bool { return &p.HeaderCompression }},
	{"ppp multilink", func(p *PPPInterface) *bool { return &p.Multilink }},
}

const pppEncapsulation = "encapsulation ppp"

// MadeByEntering reports whether "interface NAME" makes the interface:
// a virtual template or an async group.
func MadeByEntering(name string) bool {
	return strings.HasPrefix(name, "Virtual-Template") || strings.HasPrefix(name, "Group-Async")
}

// RunningPPPInterface returns the settings of the interface, or nil when
// there is no such interface.
func RunningPPPInterface(cfg Lines, name string) (*PPPInterface, error) {
	block, err := cfg.One("interface", name)
	if err != nil || block == nil {
		return nil, err
	}
	p := &PPPInterface{Interface: name}
	for _, s := range pppValues {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			if *s.value(p) = l.After(len(strings.Fields(s.keyword))); *s.value(p) == "" {
				return nil, halfRead(l.Text)
			}
		}
	}
	for _, s := range pppFlags {
		l, err := block.Children.One(s.line)
		if err != nil {
			return nil, err
		}
		if l != nil && len(l.Fields()) != len(strings.Fields(s.line)) {
			return nil, halfRead(l.Text)
		}
		*s.value(p) = l != nil
	}
	l, err := block.Children.One(pppEncapsulation)
	if err != nil {
		return nil, err
	}
	p.Encapsulation = l != nil
	if l, err = block.Children.One("no keepalive"); err != nil {
		return nil, err
	}
	p.NoKeepalive = l != nil
	if l, err = block.Children.One("no cdp enable"); err != nil {
		return nil, err
	}
	p.NoCDP = l != nil
	return p, nil
}

// BuildPPPInterfaceConfig returns the configuration that takes the
// interface from current to desired; "" when there is nothing to change.
// The encapsulation is set before what needs it, and removed after.
func BuildPPPInterfaceConfig(current, desired PPPInterface) string {
	var lines []string
	if desired.Encapsulation && !current.Encapsulation {
		lines = append(lines, pppEncapsulation)
	}
	for _, s := range pppValues {
		switch from, to := *s.value(&current), *s.value(&desired); {
		case from == to:
		case to == "":
			lines = append(lines, s.no)
		default:
			lines = append(lines, s.keyword+" "+to)
		}
	}
	for _, s := range pppFlags {
		switch from, to := *s.value(&current), *s.value(&desired); {
		case from == to:
		case to:
			lines = append(lines, s.line)
		default:
			lines = append(lines, "no "+s.line)
		}
	}
	switch {
	case current.NoKeepalive == desired.NoKeepalive:
	case desired.NoKeepalive:
		lines = append(lines, "no keepalive")
	default:
		lines = append(lines, "keepalive")
	}
	if current.Encapsulation && !desired.Encapsulation {
		lines = append(lines, "no encapsulation ppp")
	}
	// 15.0 turns CDP back on when the encapsulation changes.
	if current.NoCDP && current.Encapsulation != desired.Encapsulation {
		lines = append(lines, "no cdp enable")
	}
	if len(lines) == 0 {
		return ""
	}
	return "interface " + desired.Interface + "\n" + strings.Join(lines, "\n")
}
