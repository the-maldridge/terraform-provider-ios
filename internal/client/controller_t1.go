package client

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// What a T1 controller has when the running config does not say.
const (
	DefaultT1Framing     = "esf"
	DefaultT1LineCode    = "b8zs"
	DefaultT1ClockSource = "line"
)

// t1DChannel is the timeslot of a PRI's D channel.
const t1DChannel = 24

// ControllerT1 is a "controller T1". "card type" makes them, so one is
// never created or removed here.
type ControllerT1 struct {
	// Controller is the name, "0/0/0".
	Controller  string
	Description string
	// CableLength is "short 110" or "long 0db". In a desired
	// ControllerT1, "" leaves it as it is.
	CableLength string
	Framing     string
	LineCode    string
	ClockSource string
	// PRITimeslots is the timeslots of the PRI, as Timeslots writes
	// them; "" for no PRI.
	PRITimeslots string
}

// PRIVoicePort is the voice port the PRI of the controller has.
func PRIVoicePort(controller string) string { return controller + ":23" }

// Timeslots returns the timeslots s names the way IOS prints them:
// "2,1,24,3" is "1-3,24".
func Timeslots(s string) (string, error) {
	bad := fmt.Errorf("ios: %q is not a list of timeslots from 1 to %d, such as 1-4,24", s, t1DChannel)
	var in [t1DChannel + 2]bool
	for _, r := range strings.Split(s, ",") {
		from, to, isRange := strings.Cut(r, "-")
		if !isRange {
			to = from
		}
		a, err := strconv.Atoi(from)
		b, err2 := strconv.Atoi(to)
		if err != nil || err2 != nil || a < 1 || b < a || b > t1DChannel {
			return "", bad
		}
		for ; a <= b; a++ {
			in[a] = true
		}
	}
	var out []string
	for a := 1; a <= t1DChannel; a++ {
		if !in[a] {
			continue
		}
		b := a
		for in[b+1] {
			b++
		}
		if a == b {
			out = append(out, strconv.Itoa(a))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", a, b))
		}
		a = b
	}
	return strings.Join(out, ","), nil
}

// RunningControllerT1 returns the T1 controller, or nil when there is
// none. Settings ControllerT1 has no field for are not read. A value it
// cannot hold is an error.
func RunningControllerT1(cfg Lines, controller string) (*ControllerT1, error) {
	block, err := cfg.One("controller T1", controller)
	if err != nil || block == nil {
		return nil, err
	}
	c := &ControllerT1{Controller: controller, Framing: DefaultT1Framing, LineCode: DefaultT1LineCode, ClockSource: DefaultT1ClockSource}
	var slots string
	for _, s := range []struct {
		keyword string
		max     int // words in the value
		value   *string
	}{
		{"description", 0, &c.Description},
		{"cablelength", 2, &c.CableLength},
		{"framing", 1, &c.Framing},
		{"linecode", 1, &c.LineCode},
		{"clock source", 1, &c.ClockSource},
		{"pri-group timeslots", 1, &slots},
	} {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l == nil {
			continue
		}
		v := l.After(len(strings.Fields(s.keyword)))
		if v == "" {
			return nil, halfRead(l.Text)
		}
		if s.max > 0 && len(strings.Fields(v)) > s.max {
			// "clock source line primary", "pri-group timeslots 1-24
			// service mgcp": writing it again would lose the rest.
			return nil, fmt.Errorf("ios: controller T1 %s has %q, which is more than this provider supports", controller, l.Text)
		}
		*s.value = v
	}
	// IOS takes "framing sf" and prints "framing SF".
	c.Framing, c.LineCode = strings.ToLower(c.Framing), strings.ToLower(c.LineCode)
	if slots != "" {
		if c.PRITimeslots, err = Timeslots(slots); err != nil {
			return nil, halfRead("pri-group timeslots " + slots)
		}
	}
	return c, nil
}

// dialPeersOn returns the headers of the dial peers that use voice port
// port.
func dialPeersOn(cfg Lines, port string) ([]string, error) {
	peers, err := cfg.Find("dial-peer voice")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range peers {
		l, err := p.Children.One("port", port)
		if err != nil {
			return nil, err
		}
		if l != nil {
			out = append(out, strings.Join(p.Fields(), " "))
		}
	}
	return out, nil
}

// BuildControllerT1Config returns the configuration that takes the T1
// controller from what cfg has to desired; "" when there is nothing to
// change.
//
// "pri-group" makes the D channel's interface and voice port, and
// removing it removes them. IOS wants the voice port shut down first,
// and then takes it off every dial peer without a word. So removing a
// PRI that a dial peer uses is an error here. Other timeslots also take
// a removal, after which the dial peers get their port back; settings of
// the interface and the voice port are lost.
func BuildControllerT1Config(cfg Lines, desired ControllerT1) (string, error) {
	current, err := RunningControllerT1(cfg, desired.Controller)
	if err != nil {
		return "", err
	}
	if current == nil {
		return "", fmt.Errorf("ios: the router has no controller T1 %s; \"card type\" makes them, and may need a reload of the router", desired.Controller)
	}
	header := "controller T1 " + desired.Controller
	var lines []string
	set := func(keyword, from, to string) {
		if from != to {
			lines = append(lines, keyword+" "+to)
		}
	}
	if desired.Description == "" && current.Description != "" {
		lines = append(lines, "no description")
	} else {
		set("description", current.Description, desired.Description)
	}
	if desired.CableLength != "" {
		set("cablelength", current.CableLength, desired.CableLength)
	}
	set("framing", current.Framing, desired.Framing)
	set("linecode", current.LineCode, desired.LineCode)
	set("clock source", current.ClockSource, desired.ClockSource)

	var after []string
	if current.PRITimeslots != desired.PRITimeslots {
		if current.PRITimeslots != "" {
			port := PRIVoicePort(desired.Controller)
			peers, err := dialPeersOn(cfg, port)
			if err != nil {
				return "", err
			}
			if desired.PRITimeslots == "" && len(peers) > 0 {
				return "", fmt.Errorf("ios: %s still uses voice port %s, which goes with the PRI of %s; remove or change it first", strings.Join(peers, ", "), port, header)
			}
			for _, p := range peers {
				after = append(after, p, "port "+port)
			}
			voicePort, err := cfg.One("voice-port", port)
			if err != nil {
				return "", err
			}
			if voicePort != nil {
				lines = slices.Concat(lines, []string{"voice-port " + port, "shutdown", header})
			}
			lines = append(lines, "no pri-group timeslots "+current.PRITimeslots)
		}
		if desired.PRITimeslots != "" {
			lines = append(lines, "pri-group timeslots "+desired.PRITimeslots)
		}
	}
	if len(lines) == 0 {
		return "", nil
	}
	return strings.Join(slices.Concat([]string{header}, lines, after), "\n"), nil
}

// BuildControllerT1Clear returns the configuration that takes a T1
// controller back to its defaults; "" when it has them or is not there.
// The cable length stays: it fits the cable, and IOS always has one.
func BuildControllerT1Clear(cfg Lines, controller string) (string, error) {
	current, err := RunningControllerT1(cfg, controller)
	if err != nil || current == nil {
		return "", err
	}
	return BuildControllerT1Config(cfg, ControllerT1{
		Controller: controller, Framing: DefaultT1Framing, LineCode: DefaultT1LineCode, ClockSource: DefaultT1ClockSource,
	})
}
