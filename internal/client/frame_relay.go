package client

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The sides of "frame-relay intf-type". An interface is the DTE side
// unless told otherwise.
const (
	FrameRelayDTE = "dte"
	FrameRelayDCE = "dce"
	FrameRelayNNI = "nni"
)

const (
	frEncapsulation = "encapsulation frame-relay"
	frIETF          = "IETF"
)

// FrameRelay is an interface with frame relay encapsulation.
type FrameRelay struct {
	Interface string
	// IETF is "encapsulation frame-relay IETF".
	IETF bool
	// IntfType is FrameRelayDTE, FrameRelayDCE or FrameRelayNNI.
	IntfType string
	// LMIType is "frame-relay lmi-type"; "" for the one found by itself.
	LMIType string
	// Routes are what "frame-relay route" switches, by incoming DLCI.
	Routes map[int]FrameRelayRoute
}

// FrameRelayRoute is where the frames of a DLCI go.
type FrameRelayRoute struct {
	Interface string
	DLCI      int
}

func (r FrameRelayRoute) line(in int) string {
	return fmt.Sprintf("frame-relay route %d interface %s %d", in, r.Interface, r.DLCI)
}

// RunningFrameRelay returns the interface, or nil when there is none or
// it does not have frame relay encapsulation. Other "frame-relay" lines
// are not read.
func RunningFrameRelay(cfg Lines, name string) (*FrameRelay, error) {
	block, err := cfg.One("interface", name)
	if err != nil || block == nil {
		return nil, err
	}
	encapsulation, err := block.Children.One(frEncapsulation)
	if err != nil || encapsulation == nil {
		return nil, err
	}
	f := &FrameRelay{Interface: name, IntfType: FrameRelayDTE, Routes: map[int]FrameRelayRoute{}}
	switch w := encapsulation.Fields(); {
	case len(w) == 2:
	case len(w) == 3 && strings.EqualFold(w[2], frIETF):
		f.IETF = true
	default:
		return nil, halfRead(encapsulation.Text)
	}
	for _, s := range []struct {
		keyword string
		value   *string
	}{{"frame-relay intf-type", &f.IntfType}, {"frame-relay lmi-type", &f.LMIType}} {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			w := l.Fields()
			if len(w) != 3 {
				return nil, halfRead(l.Text)
			}
			*s.value = w[2]
		}
	}
	routes, err := block.Children.Find("frame-relay route")
	if err != nil {
		return nil, err
	}
	for _, l := range routes {
		// "frame-relay route 102 interface Serial0/1/3:1 201"
		w := l.Fields()
		if len(w) != 6 || w[3] != "interface" {
			return nil, halfRead(l.Text)
		}
		in, err := strconv.Atoi(w[2])
		out, err2 := strconv.Atoi(w[5])
		if _, again := f.Routes[in]; err != nil || err2 != nil || again {
			return nil, halfRead(l.Text)
		}
		f.Routes[in] = FrameRelayRoute{Interface: w[4], DLCI: out}
	}
	return f, nil
}

// BuildFrameRelayConfig returns the configuration that takes the
// interface from current to desired; "" when there is nothing to change.
// A nil current has no frame relay yet. Routes need the interface's side
// to be set, so they go before it changes and come after.
func BuildFrameRelayConfig(current *FrameRelay, desired FrameRelay) string {
	var lines []string
	have := FrameRelay{IntfType: FrameRelayDTE}
	if current != nil {
		have = *current
	}
	if current == nil || have.IETF != desired.IETF {
		line := frEncapsulation
		if desired.IETF {
			line += " " + frIETF
		}
		lines = append(lines, line)
	}
	for _, in := range slices.Sorted(maps.Keys(have.Routes)) {
		if r := have.Routes[in]; desired.Routes[in] != r {
			lines = append(lines, "no "+r.line(in))
		}
	}
	if have.IntfType != desired.IntfType {
		if desired.IntfType == FrameRelayDTE {
			// 15.0 wants the side named: without it the command is
			// "% Incomplete command."
			lines = append(lines, "no frame-relay intf-type "+have.IntfType)
		} else {
			lines = append(lines, "frame-relay intf-type "+desired.IntfType)
		}
	}
	if have.LMIType != desired.LMIType {
		if desired.LMIType == "" {
			lines = append(lines, "no frame-relay lmi-type "+have.LMIType)
		} else {
			lines = append(lines, "frame-relay lmi-type "+desired.LMIType)
		}
	}
	for _, in := range slices.Sorted(maps.Keys(desired.Routes)) {
		if r := desired.Routes[in]; have.Routes[in] != r {
			lines = append(lines, r.line(in))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "interface " + desired.Interface + "\n" + strings.Join(lines, "\n")
}

// BuildFrameRelayDelete returns the configuration that takes frame relay
// off the interface, with every setting of it; "" when it has none.
func BuildFrameRelayDelete(current *FrameRelay) string {
	if current == nil {
		return ""
	}
	// With no routes left, the side can go back before the
	// encapsulation does.
	bare := BuildFrameRelayConfig(current, FrameRelay{Interface: current.Interface, IETF: current.IETF, IntfType: FrameRelayDTE})
	if bare == "" {
		bare = "interface " + current.Interface
	}
	return bare + "\nno encapsulation"
}
