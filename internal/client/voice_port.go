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
	// ConnectionPLAR is the number of "connection plar NUMBER".
	ConnectionPLAR string
	// OutputAttenuation is in dB, as IOS prints it. "0" is a setting: some
	// cards have another default, which is not printed.
	OutputAttenuation string
}

// RunningVoicePort returns the voice port named port, or nil when there
// is none. Settings VoicePort has no field for are not read, except that
// another kind of "connection" is an error: there is one per port, so
// writing a PLAR number would replace it.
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
	connection, err := block.Children.One("connection")
	if err != nil || connection == nil {
		return p, err
	}
	f := connection.Fields()
	switch {
	case len(f) < 3:
		return nil, halfRead(connection.Text)
	case len(f) > 3 || f[1] != "plar":
		// "connection trunk 5", "connection plar opx 5".
		return nil, fmt.Errorf("ios: voice-port %s has %q; only \"connection plar NUMBER\" is supported", port, connection.Text)
	}
	p.ConnectionPLAR = f[2]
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
	if current.ConnectionPLAR != desired.ConnectionPLAR {
		if desired.ConnectionPLAR == "" {
			lines = append(lines, "no connection plar "+current.ConnectionPLAR)
		} else {
			lines = append(lines, "connection plar "+desired.ConnectionPLAR)
		}
	}
	if current.OutputAttenuation != desired.OutputAttenuation {
		if desired.OutputAttenuation == "" {
			lines = append(lines, "no output attenuation")
		} else {
			lines = append(lines, "output attenuation "+desired.OutputAttenuation)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "voice-port " + desired.Port + "\n" + strings.Join(lines, "\n")
}
