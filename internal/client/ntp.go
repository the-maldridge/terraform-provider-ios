package client

import (
	"fmt"
	"slices"
	"strings"
)

// RunningNTPServers returns the servers of the "ntp server" lines.
// Options, such as "prefer", are an error: writing the server again would
// lose them.
func RunningNTPServers(cfg Lines) ([]string, error) {
	found, err := cfg.Find("ntp server")
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, l := range found {
		switch f := l.Fields(); len(f) {
		case 2:
			return nil, halfRead(l.Text)
		case 3:
			out = append(out, f[2])
		default:
			return nil, fmt.Errorf("ios: %q has more than this provider supports", l.Text)
		}
	}
	return out, nil
}

// BuildNTPConfig returns the configuration that takes the NTP servers
// from current to desired; "" when there is nothing to change. New ones
// come first, so that the router is never without.
func BuildNTPConfig(current, desired []string) string {
	var lines []string
	for _, s := range slices.Sorted(slices.Values(desired)) {
		if !slices.Contains(current, s) {
			lines = append(lines, "ntp server "+s)
		}
	}
	for _, s := range slices.Sorted(slices.Values(current)) {
		if !slices.Contains(desired, s) {
			lines = append(lines, "no ntp server "+s)
		}
	}
	return strings.Join(lines, "\n")
}

const updateCalendar = "ntp update-calendar"

// RunningNTPUpdateCalendar reports whether NTP sets the hardware clock.
func RunningNTPUpdateCalendar(cfg Lines) (bool, error) {
	l, err := cfg.One(updateCalendar)
	return l != nil, err
}

// BuildNTPCalendarConfig takes "ntp update-calendar" from current to
// desired.
func BuildNTPCalendarConfig(current, desired bool) string {
	switch {
	case current == desired:
		return ""
	case desired:
		return updateCalendar
	}
	return "no " + updateCalendar
}
