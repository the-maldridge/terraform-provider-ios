package client

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// CardSlot is where a card is: "0/0", or "1" for a card in a slot
// without subslots.
type CardSlot string

// args are the slot as "card type" takes it: "0 0".
func (s CardSlot) args() string { return strings.ReplaceAll(string(s), "/", " ") }

// RunningCardType returns the type ("t1", "e1") set for the card in
// slot; "" for none.
func RunningCardType(cfg Lines, slot CardSlot) (string, error) {
	found, err := cfg.Find("card type")
	if err != nil {
		return "", err
	}
	kind := ""
	for _, l := range found {
		f := l.Fields()
		if len(f) != 4 && len(f) != 5 {
			return "", halfRead(l.Text)
		}
		if strings.Join(f[3:], " ") == slot.args() {
			kind = f[2]
		}
	}
	return kind, nil
}

// BuildCardTypeConfig returns the configuration that takes the type of
// the card in slot from current to desired; "" when there is nothing to
// change. A "" is no type.
func BuildCardTypeConfig(slot CardSlot, current, desired string) string {
	var lines []string
	if current != "" && current != desired {
		lines = append(lines, "no card type "+current+" "+slot.args())
	}
	if desired != "" && current != desired {
		lines = append(lines, "card type "+desired+" "+slot.args())
	}
	return strings.Join(lines, "\n")
}

// NetworkClock is where the router's TDM bus takes its clock from.
type NetworkClock struct {
	// Participate are the modules on the router's clock: "wic 0".
	Participate []string
	// Select is the clock sources by priority: 8 is "T1 0/0/1". Without
	// one the router uses its own oscillator.
	Select map[int]string
}

// RunningNetworkClock returns the clock settings of a running config. A
// router without any has an empty NetworkClock.
func RunningNetworkClock(cfg Lines) (NetworkClock, error) {
	c := NetworkClock{Select: map[int]string{}}
	found, err := cfg.Find("network-clock-participate")
	if err != nil {
		return c, err
	}
	for _, l := range found {
		f := l.Fields()
		if len(f) != 3 {
			return c, halfRead(l.Text)
		}
		c.Participate = append(c.Participate, strings.Join(f[1:], " "))
	}
	if found, err = cfg.Find("network-clock-select"); err != nil {
		return c, err
	}
	for _, l := range found {
		f := l.Fields()
		if len(f) != 4 {
			return c, halfRead(l.Text)
		}
		n, err := strconv.Atoi(f[1])
		if err != nil || c.Select[n] != "" {
			return c, halfRead(l.Text)
		}
		c.Select[n] = strings.Join(f[2:], " ")
	}
	return c, nil
}

// BuildNetworkClockConfig returns the configuration that takes the clock
// settings from current to desired; "" when there is nothing to change.
//
// The order keeps a source usable while it is selected: old sources go
// first, then modules change, then new sources come. A source is removed
// before another takes its priority, since whether IOS replaces it is
// not known.
func BuildNetworkClockConfig(current, desired NetworkClock) string {
	var lines []string
	for _, n := range slices.Sorted(maps.Keys(current.Select)) {
		if current.Select[n] != desired.Select[n] {
			lines = append(lines, fmt.Sprintf("no network-clock-select %d %s", n, current.Select[n]))
		}
	}
	for _, m := range slices.Sorted(slices.Values(current.Participate)) {
		if !slices.Contains(desired.Participate, m) {
			lines = append(lines, "no network-clock-participate "+m)
		}
	}
	for _, m := range slices.Sorted(slices.Values(desired.Participate)) {
		if !slices.Contains(current.Participate, m) {
			lines = append(lines, "network-clock-participate "+m)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(desired.Select)) {
		if current.Select[n] != desired.Select[n] {
			lines = append(lines, fmt.Sprintf("network-clock-select %d %s", n, desired.Select[n]))
		}
	}
	return strings.Join(lines, "\n")
}

// RunningISDNSwitchType returns the global ISDN switch type; "" for
// none. An interface has its own, inside its block.
func RunningISDNSwitchType(cfg Lines) (string, error) {
	l, err := cfg.One("isdn switch-type")
	if err != nil || l == nil {
		return "", err
	}
	f := l.Fields()
	if len(f) != 3 {
		return "", halfRead(l.Text)
	}
	return f[2], nil
}

// BuildISDNSwitchTypeConfig returns the configuration that takes the
// global ISDN switch type from current to desired, "" being none; ""
// when there is nothing to change.
func BuildISDNSwitchTypeConfig(current, desired string) string {
	switch desired {
	case current:
		return ""
	case "":
		return "no isdn switch-type " + current
	}
	return "isdn switch-type " + desired
}
