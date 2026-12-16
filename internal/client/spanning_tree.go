package client

import (
	"strconv"
	"strings"
)

// DefaultBridgePriority is the spanning tree priority a VLAN has unless
// set, which the router does not show.
const DefaultBridgePriority = 32768

const spanningTreeLine = "spanning-tree vlan"

// inVLANList reports whether vlan is in a list such as "1,10-20"; false
// for ok when s is not such a list.
func inVLANList(s string, vlan int) (in, ok bool) {
	for _, r := range strings.Split(s, ",") {
		from, to, isRange := strings.Cut(r, "-")
		if !isRange {
			to = from
		}
		a, err := strconv.Atoi(from)
		b, err2 := strconv.Atoi(to)
		if err != nil || err2 != nil {
			return false, false
		}
		in = in || a <= vlan && vlan <= b
	}
	return in, true
}

// RunningBridgePriority returns the spanning tree priority set for vlan;
// DefaultBridgePriority when none is.
func RunningBridgePriority(cfg Lines, vlan int) (int, error) {
	found, err := cfg.Find(spanningTreeLine)
	if err != nil {
		return 0, err
	}
	priority := DefaultBridgePriority
	for _, l := range found {
		f := l.Fields()
		if len(f) < 4 {
			return 0, halfRead(l.Text)
		}
		in, ok := inVLANList(f[2], vlan)
		if !ok {
			return 0, halfRead(l.Text)
		}
		if f[3] != "priority" {
			continue // "hello-time", "max-age" and the like.
		}
		if len(f) != 5 {
			return 0, halfRead(l.Text)
		}
		n, err := strconv.Atoi(f[4])
		if err != nil {
			return 0, halfRead(l.Text)
		}
		if in {
			priority = n
		}
	}
	return priority, nil
}

// BuildBridgePriorityConfig returns the configuration that takes the
// priority of vlan from current to desired; "" when there is nothing to
// change.
func BuildBridgePriorityConfig(vlan, current, desired int) string {
	line := spanningTreeLine + " " + strconv.Itoa(vlan) + " priority"
	switch desired {
	case current:
		return ""
	case DefaultBridgePriority:
		return "no " + line
	}
	return line + " " + strconv.Itoa(desired)
}
