package client

import (
	"slices"
	"strconv"
	"strings"
)

// What serves dial-up and PPPoE callers, apart from their interfaces.
// Each is read as a set of values; nil when the object is not there.

// RunningIPLocalPool returns the ranges of "ip local pool NAME", each
// "LOW HIGH" or one address.
func RunningIPLocalPool(cfg Lines, name string) ([]string, error) {
	lines, err := cfg.Find("ip local pool", name)
	if err != nil || len(lines) == 0 {
		return nil, err
	}
	var out []string
	for _, l := range lines {
		// "ip local pool NAME LOW HIGH group G" would lose its group.
		f := l.Fields()[4:]
		if len(f) < 1 || len(f) > 2 {
			return nil, halfRead(l.Text)
		}
		out = append(out, strings.Join(f, " "))
	}
	slices.Sort(out)
	return out, nil
}

// BuildIPLocalPoolConfig returns the configuration that gives the pool
// exactly the ranges in desired.
func BuildIPLocalPoolConfig(name string, current, desired []string) string {
	var lines []string
	for _, r := range current {
		if !slices.Contains(desired, r) {
			lines = append(lines, "no ip local pool "+name+" "+r)
		}
	}
	for _, r := range slices.Sorted(slices.Values(desired)) {
		if !slices.Contains(current, r) {
			lines = append(lines, "ip local pool "+name+" "+r)
		}
	}
	return strings.Join(lines, "\n")
}

// BuildIPLocalPoolDelete removes the pool; "" when there is none.
func BuildIPLocalPoolDelete(name string, current []string) string {
	if current == nil {
		return ""
	}
	return "no ip local pool " + name
}

const (
	aaaAttributeList = "aaa attribute list"
	bbaGroup         = "bba-group pppoe"
)

// RunningAAAAttributeList returns what follows "attribute type " on each
// line of the list.
func RunningAAAAttributeList(cfg Lines, name string) ([]string, error) {
	block, err := cfg.One(aaaAttributeList, name)
	if err != nil || block == nil {
		return nil, err
	}
	lines, err := block.Children.Find("attribute type")
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, l := range lines {
		v := l.After(2)
		if v == "" {
			return nil, halfRead(l.Text)
		}
		out = append(out, v)
	}
	slices.Sort(out)
	return out, nil
}

// BuildAAAAttributeListConfig returns the configuration that gives the
// list exactly the attributes in desired.
func BuildAAAAttributeListConfig(name string, current, desired []string) string {
	return buildCor(aaaAttributeList+" "+name, "attribute type", current, desired)
}

// BuildAAAAttributeListDelete removes the list; "" when there is none.
func BuildAAAAttributeListDelete(name string, current []string) string {
	if current == nil {
		return ""
	}
	return "no " + aaaAttributeList + " " + name
}

// RunningBBAGroup returns the virtual template of the PPPoE group, in a
// set of one; empty for a group without one.
func RunningBBAGroup(cfg Lines, name string) ([]string, error) {
	block, err := cfg.One(bbaGroup, name)
	if err != nil || block == nil {
		return nil, err
	}
	l, err := block.Children.One("virtual-template")
	if err != nil || l == nil {
		return []string{}, err
	}
	f := l.Fields()
	if len(f) != 2 {
		return nil, halfRead(l.Text)
	}
	if _, err := strconv.Atoi(f[1]); err != nil {
		return nil, halfRead(l.Text)
	}
	return []string{f[1]}, nil
}

// BuildBBAGroupConfig returns the configuration that gives the group the
// virtual template in desired, a set of one or none.
func BuildBBAGroupConfig(name string, current, desired []string) string {
	header := bbaGroup + " " + name
	switch {
	case current != nil && slices.Equal(current, desired):
		return ""
	case len(desired) > 0:
		return header + "\nvirtual-template " + desired[0]
	case len(current) > 0:
		return header + "\nno virtual-template"
	}
	return header
}

// BuildBBAGroupDelete removes the group; "" when there is none.
func BuildBBAGroupDelete(name string, current []string) string {
	if current == nil {
		return ""
	}
	return "no " + bbaGroup + " " + name
}

// DataDialPeer is a "dial-peer data N pots", which takes data calls such
// as V.120 and PPP.
type DataDialPeer struct {
	Tag                               int
	Description, IncomingCalledNumber string
	Huntstop                          bool
}

const dataPeer = "dial-peer data"

// RunningDataDialPeer returns the data dial peer with tag, or nil.
func RunningDataDialPeer(cfg Lines, tag int) (*DataDialPeer, error) {
	block, err := cfg.One(dataPeer, strconv.Itoa(tag), "pots")
	if err != nil || block == nil {
		return nil, err
	}
	p := &DataDialPeer{Tag: tag}
	for _, s := range []struct {
		keyword string
		value   *string
	}{{"description", &p.Description}, {"incoming called-number", &p.IncomingCalledNumber}} {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			if *s.value = l.After(len(strings.Fields(s.keyword))); *s.value == "" {
				return nil, halfRead(l.Text)
			}
		}
	}
	huntstop, err := block.Children.One("huntstop")
	p.Huntstop = huntstop != nil
	return p, err
}

// BuildDataDialPeerConfig returns the configuration that takes a data
// dial peer from current (nil: it is not there) to desired.
func BuildDataDialPeerConfig(current *DataDialPeer, desired DataDialPeer) string {
	create := current == nil
	if create {
		current = &DataDialPeer{}
	}
	var lines []string
	set := func(keyword, from, to string) {
		switch {
		case from == to:
		case to == "":
			lines = append(lines, "no "+keyword)
		default:
			lines = append(lines, keyword+" "+to)
		}
	}
	set("description", current.Description, desired.Description)
	set("incoming called-number", current.IncomingCalledNumber, desired.IncomingCalledNumber)
	switch {
	case current.Huntstop == desired.Huntstop:
	case desired.Huntstop:
		lines = append(lines, "huntstop")
	default:
		lines = append(lines, "no huntstop")
	}
	if len(lines) == 0 && !create {
		return ""
	}
	header := dataPeer + " " + strconv.Itoa(desired.Tag) + " pots"
	return strings.Join(append([]string{header}, lines...), "\n")
}

// BuildDataDialPeerDelete removes the dial peer; "" when there is none.
func BuildDataDialPeerDelete(current *DataDialPeer) string {
	if current == nil {
		return ""
	}
	return "no " + dataPeer + " " + strconv.Itoa(current.Tag) + " pots"
}
