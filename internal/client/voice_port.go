package client

import (
	"fmt"
	"strconv"
	"strings"
)

// VoicePort is a "voice-port": an analog port, or the one a PRI has. The
// hardware makes them, so one is never created or removed here. A string
// is "" when the setting is not there.
type VoicePort struct {
	// Port is the name, "1/0/0" or "0/0/0:23".
	Port        string
	Description string
	// ConnectionPLAR and ConnectionTrunk are the number of "connection
	// plar NUMBER" or "connection trunk NUMBER". A port has one
	// connection at most.
	ConnectionPLAR, ConnectionTrunk string
	// OutputAttenuation is in dB, as IOS prints it. "0" is a setting: some
	// cards have another default, which is not printed.
	OutputAttenuation string
	// StationName and StationNumber are "station-id name" and
	// "station-id number": the caller ID of calls from the port.
	StationName, StationNumber string
	// CallerID is "caller-id enable": an analog phone is sent the
	// caller's number and name.
	CallerID bool
	// TranslationIn and TranslationOut are the names of translation
	// profiles.
	TranslationIn, TranslationOut string
	// NoVAD, NoNonLinear, NoComfortNoise and NoBatteryReversal turn off
	// what is on by default, of which only the "no" form is printed.
	NoVAD, NoNonLinear, NoComfortNoise, NoBatteryReversal bool
	// PlayoutDelayMode is "" for the router's default.
	PlayoutDelayMode string
	// RingFrequency is in Hz and CallDisconnect, of "timeouts
	// call-disconnect", in seconds.
	RingFrequency, CallDisconnect string
}

// voicePortWords are the settings with one word as their value.
var voicePortWords = []struct {
	keyword string
	value   func(*VoicePort) *string
}{
	{"translation-profile incoming", func(p *VoicePort) *string { return &p.TranslationIn }},
	{"translation-profile outgoing", func(p *VoicePort) *string { return &p.TranslationOut }},
	{"playout-delay mode", func(p *VoicePort) *string { return &p.PlayoutDelayMode }},
	{"ring frequency", func(p *VoicePort) *string { return &p.RingFrequency }},
	{"timeouts call-disconnect", func(p *VoicePort) *string { return &p.CallDisconnect }},
}

// voicePortOff are the settings that are turned off with a "no" line.
var voicePortOff = []struct {
	keyword string
	value   func(*VoicePort) *bool
}{
	{"vad", func(p *VoicePort) *bool { return &p.NoVAD }},
	{"non-linear", func(p *VoicePort) *bool { return &p.NoNonLinear }},
	{"comfort-noise", func(p *VoicePort) *bool { return &p.NoComfortNoise }},
	{"battery-reversal", func(p *VoicePort) *bool { return &p.NoBatteryReversal }},
}

// RunningVoicePort returns the voice port named port, or nil when there
// is none. Settings VoicePort has no field for are not read, except that
// another kind of "connection" is an error: there is one per port, so
// writing one of these would replace it.
func RunningVoicePort(cfg Lines, port string) (*VoicePort, error) {
	block, err := cfg.One("voice-port", port)
	if err != nil || block == nil {
		return nil, err
	}
	p := &VoicePort{Port: port}
	description, err := block.Children.One("description")
	if err != nil {
		return nil, err
	}
	if description != nil {
		if p.Description = description.After(1); p.Description == "" {
			return nil, halfRead(description.Text)
		}
	}
	attenuation, err := block.Children.One("output attenuation")
	if err != nil {
		return nil, err
	}
	if attenuation != nil {
		f := attenuation.Fields()
		if len(f) != 3 {
			return nil, halfRead(attenuation.Text)
		}
		if _, err := strconv.Atoi(f[2]); err != nil {
			return nil, halfRead(attenuation.Text)
		}
		p.OutputAttenuation = f[2]
	}
	for _, s := range []struct {
		keyword string
		value   *string
	}{{"station-id name", &p.StationName}, {"station-id number", &p.StationNumber}} {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			if *s.value = l.After(2); *s.value == "" {
				return nil, halfRead(l.Text)
			}
		}
	}
	callerID, err := block.Children.One("caller-id enable")
	if err != nil {
		return nil, err
	}
	if callerID != nil {
		// Options would be lost by writing the plain line.
		if len(callerID.Fields()) != 2 {
			return nil, fmt.Errorf("ios: voice-port %s has %q, which is more than this provider supports", port, callerID.Text)
		}
		p.CallerID = true
	}
	for _, s := range voicePortWords {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l == nil {
			continue
		}
		f, n := l.Fields(), len(strings.Fields(s.keyword))
		if len(f) != n+1 {
			return nil, halfRead(l.Text)
		}
		*s.value(p) = f[n]
	}
	for _, s := range voicePortOff {
		l, err := block.Children.One("no " + s.keyword)
		if err != nil {
			return nil, err
		}
		*s.value(p) = l != nil
	}
	connection, err := block.Children.One("connection")
	if err != nil || connection == nil {
		return p, err
	}
	f := connection.Fields()
	switch {
	case len(f) < 3:
		return nil, halfRead(connection.Text)
	case len(f) == 3 && f[1] == "plar":
		p.ConnectionPLAR = f[2]
	case len(f) == 3 && f[1] == "trunk":
		p.ConnectionTrunk = f[2]
	default:
		// "connection tie-line 5", "connection trunk 5 answer-mode".
		return nil, fmt.Errorf("ios: voice-port %s has %q; only \"connection plar NUMBER\" and \"connection trunk NUMBER\" are supported", port, connection.Text)
	}
	return p, nil
}

// BuildVoicePortConfig returns the configuration that takes a voice port
// from current to desired; "" when there is nothing to change.
func BuildVoicePortConfig(current, desired VoicePort) string {
	var lines []string
	if current.Description != desired.Description {
		if desired.Description == "" {
			lines = append(lines, "no description")
		} else {
			lines = append(lines, "description "+desired.Description)
		}
	}
	connections := []struct{ kind, from, to string }{
		{"plar", current.ConnectionPLAR, desired.ConnectionPLAR},
		{"trunk", current.ConnectionTrunk, desired.ConnectionTrunk},
	}
	// The old kind of connection goes before another one comes.
	for _, c := range connections {
		if c.from != "" && c.to == "" {
			lines = append(lines, "no connection "+c.kind+" "+c.from)
		}
	}
	for _, c := range connections {
		if c.to != "" && c.from != c.to {
			lines = append(lines, "connection "+c.kind+" "+c.to)
		}
	}
	if current.OutputAttenuation != desired.OutputAttenuation {
		if desired.OutputAttenuation == "" {
			lines = append(lines, "no output attenuation")
		} else {
			lines = append(lines, "output attenuation "+desired.OutputAttenuation)
		}
	}
	for _, s := range []struct{ keyword, from, to string }{
		{"station-id name", current.StationName, desired.StationName},
		{"station-id number", current.StationNumber, desired.StationNumber},
	} {
		switch {
		case s.from == s.to:
		case s.to == "":
			lines = append(lines, "no "+s.keyword)
		default:
			lines = append(lines, s.keyword+" "+s.to)
		}
	}
	if current.CallerID != desired.CallerID {
		if desired.CallerID {
			lines = append(lines, "caller-id enable")
		} else {
			lines = append(lines, "no caller-id enable")
		}
	}
	for _, s := range voicePortWords {
		switch from, to := *s.value(&current), *s.value(&desired); {
		case from == to:
		case to == "":
			lines = append(lines, "no "+s.keyword)
		default:
			lines = append(lines, s.keyword+" "+to)
		}
	}
	for _, s := range voicePortOff {
		switch from, to := *s.value(&current), *s.value(&desired); {
		case from == to:
		case to:
			lines = append(lines, "no "+s.keyword)
		default:
			lines = append(lines, s.keyword)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "voice-port " + desired.Port + "\n" + strings.Join(lines, "\n")
}
