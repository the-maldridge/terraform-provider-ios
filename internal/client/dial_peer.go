package client

import (
	"fmt"
	"strconv"
	"strings"
)

const passThroughLine = "supplementary-service pass-through"

// The kinds of dial peer. They share one range of tags.
const (
	DialPeerPOTS = "pots"
	DialPeerVoIP = "voip"
)

// DialPeer is a "dial-peer voice". A string is "" when the setting is
// not there.
type DialPeer struct {
	Tag  int
	Kind string

	Description        string
	DestinationPattern string
	// IncomingCalledNumber is the pattern of the called numbers whose
	// incoming calls this dial peer takes.
	IncomingCalledNumber string
	// AnswerAddress is the pattern of the calling numbers whose incoming
	// calls it takes.
	AnswerAddress string
	// CorlistIn and CorlistOut are the names of "dial-peer cor list"s.
	CorlistIn, CorlistOut string
	// IncomingService is the NAME of "service NAME", the application for
	// incoming calls.
	IncomingService string
	// Shutdown takes the dial peer out of use.
	Shutdown bool
	// TranslationIn and TranslationOut are the names of translation
	// profiles.
	TranslationIn, TranslationOut string
	// Huntstop ends the search for a dial peer at this one.
	Huntstop bool

	// Port, ForwardDigits, DirectInwardDial and PassThrough are for
	// DialPeerPOTS.
	Port             string
	ForwardDigits    string
	DirectInwardDial bool
	// PassThrough is "supplementary-service pass-through".
	PassThrough bool

	// The rest are for DialPeerVoIP. OutboundService is the NAME of
	// "service NAME out-bound".
	OutboundService string
	SessionProtocol string
	SessionTarget   string
	// SessionTransport is "udp" or "tcp", for SIP.
	SessionTransport string
	Codec            string
	// CodecClass is the tag of a "voice class codec", used in place of
	// Codec.
	CodecClass string
	// NoVAD turns voice activity detection off. It is on by default, and
	// only "no vad" is printed.
	NoVAD bool
}

// dialPeerWords are the settings with one word as their value, and
// whether they belong to a kind only.
var dialPeerWords = []struct {
	keyword, kind string
	value         func(*DialPeer) *string
}{
	{"destination-pattern", "", func(p *DialPeer) *string { return &p.DestinationPattern }},
	{"incoming called-number", "", func(p *DialPeer) *string { return &p.IncomingCalledNumber }},
	{"answer-address", "", func(p *DialPeer) *string { return &p.AnswerAddress }},
	{"corlist incoming", "", func(p *DialPeer) *string { return &p.CorlistIn }},
	{"corlist outgoing", "", func(p *DialPeer) *string { return &p.CorlistOut }},
	{"translation-profile incoming", "", func(p *DialPeer) *string { return &p.TranslationIn }},
	{"translation-profile outgoing", "", func(p *DialPeer) *string { return &p.TranslationOut }},
	{"port", DialPeerPOTS, func(p *DialPeer) *string { return &p.Port }},
	{"forward-digits", DialPeerPOTS, func(p *DialPeer) *string { return &p.ForwardDigits }},
	{"session protocol", DialPeerVoIP, func(p *DialPeer) *string { return &p.SessionProtocol }},
	{"session target", DialPeerVoIP, func(p *DialPeer) *string { return &p.SessionTarget }},
	{"session transport", DialPeerVoIP, func(p *DialPeer) *string { return &p.SessionTransport }},
	{"codec", DialPeerVoIP, func(p *DialPeer) *string { return &p.Codec }},
	{"voice-class codec", DialPeerVoIP, func(p *DialPeer) *string { return &p.CodecClass }},
}

// RunningDialPeer returns the dial peer with tag, of either kind, or
// nil when there is none. Settings DialPeer has no field for are not
// read. A value it cannot hold is an error, since writing it again
// would lose part of it.
func RunningDialPeer(cfg Lines, tag int) (*DialPeer, error) {
	block, err := cfg.One("dial-peer voice", strconv.Itoa(tag))
	if err != nil || block == nil {
		return nil, err
	}
	f := block.Fields()
	if len(f) != 4 {
		return nil, halfRead(block.Text)
	}
	p := &DialPeer{Tag: tag, Kind: f[3]}
	description, err := block.Children.One("description")
	if err != nil {
		return nil, err
	}
	if description != nil {
		if p.Description = description.After(1); p.Description == "" {
			return nil, halfRead(description.Text)
		}
	}
	for _, s := range dialPeerWords {
		if s.kind != "" && s.kind != p.Kind {
			continue
		}
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l == nil {
			continue
		}
		switch f, n := l.Fields(), len(strings.Fields(s.keyword)); len(f) - n {
		case 0:
			return nil, halfRead(l.Text)
		case 1:
			*s.value(p) = f[n]
		default:
			return nil, fmt.Errorf("ios: dial-peer %d has %q, which is more than this provider supports", tag, l.Text)
		}
	}
	huntstop, err := block.Children.One("huntstop")
	if err != nil {
		return nil, err
	}
	p.Huntstop = huntstop != nil
	shutdown, err := block.Children.One("shutdown")
	if err != nil {
		return nil, err
	}
	p.Shutdown = shutdown != nil
	services, err := block.Children.Find("service")
	if err != nil {
		return nil, err
	}
	for _, l := range services {
		switch f := l.Fields(); {
		case len(f) == 2:
			p.IncomingService = f[1]
		case len(f) == 3 && f[2] == "out-bound":
			p.OutboundService = f[1]
		default:
			return nil, halfRead(l.Text)
		}
	}
	switch p.Kind {
	case DialPeerPOTS:
		l, err := block.Children.One("direct-inward-dial")
		if err != nil {
			return nil, err
		}
		p.DirectInwardDial = l != nil
		if l, err = block.Children.One(passThroughLine); err != nil {
			return nil, err
		}
		p.PassThrough = l != nil
	case DialPeerVoIP:
		l, err := block.Children.One("no vad")
		if err != nil {
			return nil, err
		}
		p.NoVAD = l != nil
	}
	return p, nil
}

// BuildDialPeerConfig returns the configuration that takes a dial peer
// from current (nil: it does not exist) to desired; "" when there is
// nothing to change. A tag in use by the other kind is an error.
func BuildDialPeerConfig(current *DialPeer, desired DialPeer) (string, error) {
	create := current == nil
	if create {
		current = &DialPeer{Kind: desired.Kind}
	}
	if current.Kind != desired.Kind {
		return "", fmt.Errorf("ios: dial-peer %d is a %s dial peer, not %s; remove it or use another tag", desired.Tag, current.Kind, desired.Kind)
	}
	var lines []string
	// set replaces a setting. A setting is removed with its value, as
	// Cisco documents it, except for "no forward-digits all": that
	// leaves "forward-digits 0", which sends no digits at all, so the
	// default needs "default".
	set := func(keyword, from, to string) {
		switch {
		case from == to:
		case to != "":
			lines = append(lines, keyword+" "+to)
		case keyword == "forward-digits":
			lines = append(lines, "default "+keyword)
		default:
			lines = append(lines, "no "+keyword+" "+from)
		}
	}
	flag := func(line string, from, to bool) {
		if from != to {
			if !to {
				line = "no " + line
			}
			lines = append(lines, line)
		}
	}
	set("description", current.Description, desired.Description)
	switch {
	case current.IncomingService == desired.IncomingService:
	case desired.IncomingService != "":
		lines = append(lines, "service "+desired.IncomingService)
	default:
		lines = append(lines, "no service")
	}
	switch {
	case current.OutboundService == desired.OutboundService:
	case desired.OutboundService != "":
		lines = append(lines, "service "+desired.OutboundService+" out-bound")
	default:
		// Without the name, which IOS refuses here. "no service" alone
		// removes the service for incoming calls.
		lines = append(lines, "no service out-bound")
	}
	if from := *current; desired.Codec != "" && from.CodecClass != "" && desired.CodecClass == "" {
		// A dial peer has a codec or a class, so the old one goes first.
		// The order of dialPeerWords sees to the other way around.
		set("voice-class codec", from.CodecClass, "")
		from.CodecClass = ""
		current = &from
	}
	for _, s := range dialPeerWords {
		set(s.keyword, *s.value(current), *s.value(&desired))
	}
	flag("huntstop", current.Huntstop, desired.Huntstop)
	flag("shutdown", current.Shutdown, desired.Shutdown)
	flag("direct-inward-dial", current.DirectInwardDial, desired.DirectInwardDial)
	flag(passThroughLine, current.PassThrough, desired.PassThrough)
	flag("vad", !current.NoVAD, !desired.NoVAD)
	if len(lines) == 0 && !create {
		return "", nil
	}
	header := fmt.Sprintf("dial-peer voice %d %s", desired.Tag, desired.Kind)
	return strings.Join(append([]string{header}, lines...), "\n"), nil
}

// BuildDialPeerDelete returns the configuration that removes the dial
// peer with tag; "" when there is none of that kind. It does not read
// the settings, so a dial peer a resource cannot read can be removed.
func BuildDialPeerDelete(cfg Lines, tag int, kind string) (string, error) {
	l, err := cfg.One("dial-peer voice", strconv.Itoa(tag), kind)
	if err != nil || l == nil {
		return "", err
	}
	return fmt.Sprintf("no dial-peer voice %d %s", tag, kind), nil
}
