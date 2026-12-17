package client

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// What a T1 controller has when the running config does not say.
const (
	DefaultT1Framing     = "esf"
	DefaultT1LineCode    = "b8zs"
	DefaultT1ClockSource = "line"
	// IOS prints this one, so there is no removing it.
	DefaultT1CableLength = "long 0db"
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
	// DS0Groups are the channel-associated signalling groups by number.
	// Unlike a PRI, each makes a voice port of its own.
	DS0Groups map[int]DS0Group
	// CEMGroups are the timeslots of each "cem-group", by number. Each
	// makes a "cem" interface.
	CEMGroups map[int]string
	// ChannelGroups are the timeslots of each "channel-group", by number.
	// Each makes a serial interface, such as "Serial0/0/1:1" for group 1.
	ChannelGroups map[int]string
	// Shutdown is always set by RunningControllerT1. In a desired
	// ControllerT1, nil leaves it as it is.
	Shutdown *bool
}

// DS0Group is a "ds0-group" of a T1 controller.
type DS0Group struct {
	// Timeslots is as Timeslots writes them.
	Timeslots string
	// Type is the signalling, everything after "type": "fxs-loop-start",
	// "e&m-fgd dtmf dnis".
	Type string
}

// DS0VoicePort is the voice port a ds0-group of the controller has.
func DS0VoicePort(controller string, group int) string {
	return controller + ":" + strconv.Itoa(group)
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
	c := &ControllerT1{Controller: controller, CableLength: DefaultT1CableLength, Framing: DefaultT1Framing, LineCode: DefaultT1LineCode, ClockSource: DefaultT1ClockSource}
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
	groups, err := block.Children.Find("ds0-group")
	if err != nil {
		return nil, err
	}
	for _, l := range groups {
		// "ds0-group 0 timeslots 1 type fxs-loop-start"
		f := l.Fields()
		if len(f) < 6 || f[2] != "timeslots" || f[4] != "type" {
			return nil, halfRead(l.Text)
		}
		n, err := strconv.Atoi(f[1])
		ts, err2 := Timeslots(f[3])
		if _, again := c.DS0Groups[n]; err != nil || err2 != nil || again {
			return nil, halfRead(l.Text)
		}
		if c.DS0Groups == nil {
			c.DS0Groups = map[int]DS0Group{}
		}
		c.DS0Groups[n] = DS0Group{Timeslots: ts, Type: l.After(5)}
	}
	cems, err := block.Children.Find("cem-group")
	if err != nil {
		return nil, err
	}
	for _, l := range cems {
		// "cem-group 0 timeslots 13-24"
		f := l.Fields()
		if len(f) != 4 || f[2] != "timeslots" {
			return nil, fmt.Errorf("ios: controller T1 %s has %q, which this provider does not support", controller, l.Text)
		}
		n, err := strconv.Atoi(f[1])
		ts, err2 := Timeslots(f[3])
		if _, again := c.CEMGroups[n]; err != nil || err2 != nil || again {
			return nil, halfRead(l.Text)
		}
		if c.CEMGroups == nil {
			c.CEMGroups = map[int]string{}
		}
		c.CEMGroups[n] = ts
	}
	channels, err := block.Children.Find("channel-group")
	if err != nil {
		return nil, err
	}
	for _, l := range channels {
		// "channel-group 1 timeslots 1-17"
		f := l.Fields()
		if len(f) != 4 || f[2] != "timeslots" {
			return nil, fmt.Errorf("ios: controller T1 %s has %q, which this provider does not support", controller, l.Text)
		}
		n, err := strconv.Atoi(f[1])
		ts, err2 := Timeslots(f[3])
		if _, again := c.ChannelGroups[n]; err != nil || err2 != nil || again {
			return nil, halfRead(l.Text)
		}
		if c.ChannelGroups == nil {
			c.ChannelGroups = map[int]string{}
		}
		c.ChannelGroups[n] = ts
	}
	shutdown, err := block.Children.One("shutdown")
	if err != nil {
		return nil, err
	}
	down := shutdown != nil
	c.Shutdown = &down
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
// "ds0-group" a voice port; removing the group removes them. For a PRI,
// IOS wants the voice port shut down first, and then takes it off every
// dial peer without a word. A ds0-group is treated the same way (VERIFY).
// So removing a group that a dial peer uses is an error here. Changing a
// group also takes a removal, after which the dial peers get their port
// back; settings of the interface and the voice port are lost. Every
// group that goes does so before any is made, so timeslots can move.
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
	switch desired.CableLength {
	case "", current.CableLength:
	case DefaultT1CableLength:
		lines = append(lines, "no cablelength")
	default:
		set("cablelength", current.CableLength, desired.CableLength)
	}
	set("framing", current.Framing, desired.Framing)
	set("linecode", current.LineCode, desired.LineCode)
	set("clock source", current.ClockSource, desired.ClockSource)
	if desired.Shutdown != nil && *desired.Shutdown != *current.Shutdown {
		if *desired.Shutdown {
			lines = append(lines, "shutdown")
		} else {
			lines = append(lines, "no shutdown")
		}
	}

	var add, after []string
	// remove takes away a group and the voice port port it made, which
	// goes for good unless the group is made again.
	remove := func(line, port string, again bool) error {
		peers, err := dialPeersOn(cfg, port)
		if err != nil {
			return err
		}
		if !again && len(peers) > 0 {
			return fmt.Errorf("ios: %s still uses voice port %s, which goes with \"%s\" of %s; remove or change it first", strings.Join(peers, ", "), port, line, header)
		}
		for _, p := range peers {
			after = append(after, p, "port "+port)
		}
		voicePort, err := cfg.One("voice-port", port)
		if err != nil {
			return err
		}
		if voicePort != nil {
			lines = append(lines, "voice-port "+port, "shutdown", header)
		}
		lines = append(lines, "no "+line)
		return nil
	}
	if from, to := current.PRITimeslots, desired.PRITimeslots; from != to {
		if from != "" {
			if err := remove("pri-group timeslots "+from, PRIVoicePort(desired.Controller), to != ""); err != nil {
				return "", err
			}
		}
		if to != "" {
			add = append(add, "pri-group timeslots "+to)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(current.DS0Groups)) {
		to, again := desired.DS0Groups[n]
		if again && to == current.DS0Groups[n] {
			continue
		}
		if err := remove(fmt.Sprintf("ds0-group %d", n), DS0VoicePort(desired.Controller, n), again); err != nil {
			return "", err
		}
	}
	// The router refuses to remove a cem-group whose interface still has
	// an xconnect.
	for _, n := range slices.Sorted(maps.Keys(current.CEMGroups)) {
		if to := desired.CEMGroups[n]; to != current.CEMGroups[n] {
			lines = append(lines, fmt.Sprintf("no cem-group %d", n))
		}
	}
	// Its serial interface goes with a channel-group, and every setting
	// of that.
	for _, n := range slices.Sorted(maps.Keys(current.ChannelGroups)) {
		if to := desired.ChannelGroups[n]; to != current.ChannelGroups[n] {
			lines = append(lines, fmt.Sprintf("no channel-group %d", n))
		}
	}
	for _, n := range slices.Sorted(maps.Keys(desired.ChannelGroups)) {
		if to := desired.ChannelGroups[n]; to != current.ChannelGroups[n] {
			add = append(add, fmt.Sprintf("channel-group %d timeslots %s", n, to))
		}
	}
	for _, n := range slices.Sorted(maps.Keys(desired.CEMGroups)) {
		if to := desired.CEMGroups[n]; to != current.CEMGroups[n] {
			add = append(add, fmt.Sprintf("cem-group %d timeslots %s", n, to))
		}
	}
	for _, n := range slices.Sorted(maps.Keys(desired.DS0Groups)) {
		if to := desired.DS0Groups[n]; to != current.DS0Groups[n] {
			add = append(add, fmt.Sprintf("ds0-group %d timeslots %s type %s", n, to.Timeslots, to.Type))
		}
	}
	lines = append(lines, add...)
	if len(lines) == 0 {
		return "", nil
	}
	return strings.Join(slices.Concat([]string{header}, lines, after), "\n"), nil
}

// BuildControllerT1Clear returns the configuration that takes a T1
// controller back to its defaults; "" when it has them or is not there.
// The cable length stays, since it fits the cable and IOS always has one,
// and so does "shutdown".
func BuildControllerT1Clear(cfg Lines, controller string) (string, error) {
	current, err := RunningControllerT1(cfg, controller)
	if err != nil || current == nil {
		return "", err
	}
	up := false
	return BuildControllerT1Config(cfg, ControllerT1{
		Controller: controller, CableLength: DefaultT1CableLength, Framing: DefaultT1Framing, LineCode: DefaultT1LineCode, ClockSource: DefaultT1ClockSource, Shutdown: &up,
	})
}
