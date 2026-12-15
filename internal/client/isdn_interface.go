package client

import (
	"fmt"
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
}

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
	noCDP, err := block.Children.One("no cdp enable")
	if err != nil {
		return nil, err
	}
	i.CDP = noCDP == nil
	return i, nil
}

// BuildISDNInterfaceConfig returns the configuration that takes the
// interface from current to desired; "" when there is nothing to change.
func BuildISDNInterfaceConfig(current, desired ISDNInterface) string {
	var lines []string
	if desired.SwitchType != "" && current.SwitchType != desired.SwitchType {
		lines = append(lines, "isdn switch-type "+desired.SwitchType)
	}
	if current.IncomingVoice != desired.IncomingVoice {
		if desired.IncomingVoice == "" {
			lines = append(lines, "no isdn incoming-voice "+current.IncomingVoice)
		} else {
			lines = append(lines, "isdn incoming-voice "+desired.IncomingVoice)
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
	return BuildISDNInterfaceConfig(*current, ISDNInterface{Interface: name, SwitchType: global, IncomingVoice: DefaultIncomingVoice}), nil
}
