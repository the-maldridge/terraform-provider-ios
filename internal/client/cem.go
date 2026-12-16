package client

import (
	"fmt"
	"strconv"
	"strings"
)

// CEM is the "cem" interface a cem-group of a controller makes, which
// carries its timeslots over IP.
type CEM struct {
	// Name is as the router prints it after "cem", "1/0/0".
	Name                                             string
	DejitterBuffer                                   int
	PayloadCompression, DataProtection, AISOnFailure bool
	IdlePattern                                      string
	Xconnect                                         *Xconnect
}

// Xconnect is where a CEM interface sends its timeslots, over UDP.
type Xconnect struct {
	Peer                        string
	VCID                        int
	LocalIP                     string
	LocalUDPPort, RemoteUDPPort int
}

const cemLine = "cem"

var cemFlags = []struct {
	line  string
	value func(*CEM) *bool
}{
	{"payload-compression", func(c *CEM) *bool { return &c.PayloadCompression }},
	{"data-protection", func(c *CEM) *bool { return &c.DataProtection }},
	{"ais-on-failure", func(c *CEM) *bool { return &c.AISOnFailure }},
}

// RunningCEM returns the interface, or nil when there is none.
func RunningCEM(cfg Lines, name string) (*CEM, error) {
	block, err := cfg.One(cemLine, name)
	if err != nil || block == nil {
		return nil, err
	}
	c := &CEM{Name: name}
	// value returns the last word of the line under lines that starts
	// with keyword, "" without one.
	value := func(lines Lines, keyword string) (string, error) {
		l, err := lines.One(keyword)
		if err != nil || l == nil {
			return "", err
		}
		f, n := l.Fields(), len(strings.Fields(keyword))
		if len(f) != n+1 {
			return "", halfRead(l.Text)
		}
		return f[n], nil
	}
	number := func(s string, err error) (int, error) {
		if err != nil || s == "" {
			return 0, err
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, halfRead("cem " + name + ": " + s)
		}
		return n, nil
	}
	if c.DejitterBuffer, err = number(value(block.Children, "dejitter-buffer")); err != nil {
		return nil, err
	}
	if c.IdlePattern, err = value(block.Children, "idle-pattern"); err != nil {
		return nil, err
	}
	for _, s := range cemFlags {
		l, err := block.Children.One(s.line)
		if err != nil {
			return nil, err
		}
		*s.value(c) = l != nil
	}
	l, err := block.Children.One("xconnect")
	if err != nil || l == nil {
		return c, err
	}
	// "xconnect PEER VCID encapsulation udp"
	f := l.Fields()
	if len(f) != 5 || f[3] != "encapsulation" || f[4] != "udp" {
		return nil, fmt.Errorf("ios: cem %s has %q, which this provider does not support", name, l.Text)
	}
	x := &Xconnect{Peer: f[1]}
	if x.VCID, err = number(f[2], nil); err != nil {
		return nil, err
	}
	if x.LocalIP, err = value(l.Children, "local ip addr"); err != nil {
		return nil, err
	}
	if x.LocalUDPPort, err = number(value(l.Children, "local udp port")); err != nil {
		return nil, err
	}
	if x.RemoteUDPPort, err = number(value(l.Children, "remote udp port")); err != nil {
		return nil, err
	}
	if x.LocalIP == "" || x.LocalUDPPort == 0 || x.RemoteUDPPort == 0 {
		return nil, halfRead(l.Text)
	}
	c.Xconnect = x
	return c, nil
}

// BuildCEMConfig returns the configuration that takes the interface from
// current to desired; "" when there is nothing to change. A changed
// xconnect is removed and made again.
func BuildCEMConfig(current, desired CEM) string {
	var lines []string
	switch from, to := current.DejitterBuffer, desired.DejitterBuffer; {
	case from == to:
	case to == 0:
		lines = append(lines, "no dejitter-buffer")
	default:
		lines = append(lines, "dejitter-buffer "+strconv.Itoa(to))
	}
	switch from, to := current.IdlePattern, desired.IdlePattern; {
	case from == to:
	case to == "":
		lines = append(lines, "no idle-pattern")
	default:
		lines = append(lines, "idle-pattern "+to)
	}
	for _, s := range cemFlags {
		switch from, to := *s.value(&current), *s.value(&desired); {
		case from == to:
		case to:
			lines = append(lines, s.line)
		default:
			lines = append(lines, "no "+s.line)
		}
	}
	// Last, since it is a context of its own.
	from, to := current.Xconnect, desired.Xconnect
	if from != nil && (to == nil || *from != *to) {
		lines = append(lines, "no xconnect")
	}
	if to != nil && (from == nil || *from != *to) {
		lines = append(lines,
			fmt.Sprintf("xconnect %s %d encapsulation udp", to.Peer, to.VCID),
			"local ip addr "+to.LocalIP,
			"local udp port "+strconv.Itoa(to.LocalUDPPort),
			"remote udp port "+strconv.Itoa(to.RemoteUDPPort))
	}
	if len(lines) == 0 {
		return ""
	}
	return cemLine + " " + desired.Name + "\n" + strings.Join(lines, "\n")
}
