package client

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// NoTimestamps is for messages without the time.
const NoTimestamps = "none"

// timestampOptions are what may follow "datetime", in the order this
// provider writes them.
var timestampOptions = []string{"msec", "localtime", "show-timezone", "year"}

// CanonicalTimestamps puts the options of a "service timestamps" in
// order; "" when s is not "uptime" or "datetime" with options.
func CanonicalTimestamps(s string) string {
	f := strings.Fields(s)
	if len(f) == 1 && f[0] == "uptime" {
		return "uptime"
	}
	if len(f) == 0 || f[0] != "datetime" {
		return ""
	}
	out := f[0]
	for _, o := range timestampOptions {
		if slices.Contains(f[1:], o) {
			out += " " + o
		}
	}
	if len(strings.Fields(out)) != len(f) {
		return ""
	}
	return out
}

const (
	sourceRouteLine = "ip source-route"
	forwardNDLine   = "ip forward-protocol nd"
	frSwitchingLine = "frame-relay switching"
)

// Services are the "service" settings of the router, and source routing.
// Nil and "" leave a setting as it is.
type Services struct {
	PasswordEncryption *bool
	// SourceRoute is "ip source-route", which IOS 15 shows when it is on.
	SourceRoute *bool
	// LogTimestamps and DebugTimestamps are "uptime", "datetime" and its
	// options, or NoTimestamps.
	LogTimestamps, DebugTimestamps string
	// CEF is "ip cef" and IPv6CEF "ipv6 cef": the router shows "no"
	// forms of them when off.
	CEF, IPv6CEF *bool
	// ForwardND is "ip forward-protocol nd", on unless the router has
	// "no" in front of it.
	ForwardND *bool
	// FrameRelaySwitching is "frame-relay switching".
	FrameRelaySwitching *bool
	// MultilinkBundleName is "multilink bundle-name" and ModemCountry
	// "modem country", such as "mica usa". Read, "" is none; desired,
	// nil leaves the line and "" removes it.
	MultilinkBundleName, ModemCountry *string
}

// RunningServices reads the services; every field is set.
func RunningServices(cfg Lines) (s Services, err error) {
	l, err := cfg.One("service password-encryption")
	if err != nil {
		return s, err
	}
	on := l != nil
	s.PasswordEncryption = &on
	route, err := cfg.One(sourceRouteLine)
	if err != nil {
		return s, err
	}
	routed := route != nil
	s.SourceRoute = &routed
	switching, err := cfg.One(frSwitchingLine)
	if err != nil {
		return s, err
	}
	switches := switching != nil
	s.FrameRelaySwitching = &switches
	noND, err := cfg.One("no " + forwardNDLine)
	if err != nil {
		return s, err
	}
	nd := noND == nil
	s.ForwardND = &nd
	for _, c := range []struct {
		keyword string
		value   **bool
	}{{"ip cef", &s.CEF}, {"ipv6 cef", &s.IPv6CEF}} {
		lines, err := cfg.Find(c.keyword)
		if err != nil {
			return s, err
		}
		// "ip cef load-sharing" and the like do not turn it on.
		on := slices.ContainsFunc(lines, func(l *Line) bool {
			rest := l.After(2)
			return rest == "" || rest == "distributed"
		})
		*c.value = &on
	}
	for _, w := range []struct {
		keyword string
		value   **string
	}{{"multilink bundle-name", &s.MultilinkBundleName}, {"modem country", &s.ModemCountry}} {
		l, err := cfg.One(w.keyword)
		if err != nil {
			return s, err
		}
		v := ""
		if l != nil {
			if v = l.After(2); v == "" {
				return s, halfRead(l.Text)
			}
		}
		*w.value = &v
	}
	for kind, v := range map[string]*string{"log": &s.LogTimestamps, "debug": &s.DebugTimestamps} {
		l, err := cfg.One("service timestamps " + kind)
		if err != nil {
			return s, err
		}
		*v = NoTimestamps
		if l != nil {
			if *v = CanonicalTimestamps(l.After(3)); *v == "" {
				return s, halfRead(l.Text)
			}
		}
	}
	return s, nil
}

// BuildServicesConfig returns the configuration that takes the services
// from current to desired; "" when there is nothing to change.
func BuildServicesConfig(current, desired Services) string {
	var lines []string
	if d := desired.PasswordEncryption; d != nil && *d != *current.PasswordEncryption {
		no := "no "
		if *d {
			no = ""
		}
		lines = append(lines, no+"service password-encryption")
	}
	if d := desired.SourceRoute; d != nil && *d != *current.SourceRoute {
		if *d {
			lines = append(lines, sourceRouteLine)
		} else {
			lines = append(lines, "no "+sourceRouteLine)
		}
	}
	for _, c := range []struct {
		line             string
		current, desired *bool
	}{{"ip cef", current.CEF, desired.CEF}, {"ipv6 cef", current.IPv6CEF, desired.IPv6CEF}, {forwardNDLine, current.ForwardND, desired.ForwardND}, {frSwitchingLine, current.FrameRelaySwitching, desired.FrameRelaySwitching}} {
		switch {
		case c.desired == nil || c.current != nil && *c.current == *c.desired:
		case *c.desired:
			lines = append(lines, c.line)
		default:
			lines = append(lines, "no "+c.line)
		}
	}
	for _, w := range []struct {
		keyword          string
		current, desired *string
	}{{"multilink bundle-name", current.MultilinkBundleName, desired.MultilinkBundleName}, {"modem country", current.ModemCountry, desired.ModemCountry}} {
		from := ""
		if w.current != nil {
			from = *w.current
		}
		switch {
		case w.desired == nil || from == *w.desired:
		case *w.desired == "":
			lines = append(lines, "no "+w.keyword)
		default:
			lines = append(lines, w.keyword+" "+*w.desired)
		}
	}
	for _, t := range []struct{ kind, current, desired string }{
		{"debug", current.DebugTimestamps, desired.DebugTimestamps},
		{"log", current.LogTimestamps, desired.LogTimestamps},
	} {
		switch t.desired {
		case "", t.current:
		case NoTimestamps:
			lines = append(lines, "no service timestamps "+t.kind)
		default:
			lines = append(lines, "service timestamps "+t.kind+" "+t.desired)
		}
	}
	return strings.Join(lines, "\n")
}

// Scheduler is "scheduler allocate": how many microseconds at a time go
// to interrupts, and at least to processes in between.
type Scheduler struct {
	Interrupt, Process int
}

// RunningScheduler returns nil when the router allocates nothing, which
// cme00 shows as "no scheduler allocate".
func RunningScheduler(cfg Lines) (*Scheduler, error) {
	l, err := cfg.One("scheduler allocate")
	if err != nil || l == nil {
		return nil, err
	}
	var s Scheduler
	f := l.Fields()
	if len(f) != 4 {
		return nil, halfRead(l.Text)
	}
	for i, n := range []*int{&s.Interrupt, &s.Process} {
		if *n, err = strconv.Atoi(f[2+i]); err != nil {
			return nil, halfRead(l.Text)
		}
	}
	return &s, nil
}

// BuildSchedulerConfig returns the configuration that takes the scheduler
// from current to desired, where nil is no allocation.
func BuildSchedulerConfig(current, desired *Scheduler) string {
	switch {
	case desired == nil && current == nil, desired != nil && current != nil && *desired == *current:
		return ""
	case desired == nil:
		return "no scheduler allocate"
	}
	return fmt.Sprintf("scheduler allocate %d %d", desired.Interrupt, desired.Process)
}

// RunningTokenRemoval returns after how many seconds the keys of a USB
// token are dropped once it is taken out; nil when that is not set.
func RunningTokenRemoval(cfg Lines, token string) (*int, error) {
	found, err := cfg.Find("crypto pki token", token)
	if err != nil {
		return nil, err
	}
	var removal *int
	for _, l := range found {
		// A token has other settings too, which are left alone.
		f := l.Fields()[4:]
		if len(f) == 0 {
			return nil, halfRead(l.Text)
		}
		if f[0] != "removal" {
			if strings.HasPrefix("removal", f[0]) {
				return nil, halfRead(l.Text)
			}
			continue
		}
		if len(f) != 3 || f[1] != "timeout" || removal != nil {
			return nil, halfRead(l.Text)
		}
		n, err := strconv.Atoi(f[2])
		if err != nil {
			return nil, halfRead(l.Text)
		}
		removal = &n
	}
	return removal, nil
}

// BuildTokenRemovalConfig returns the configuration that takes the removal
// timeout of a token from current to desired, where nil is not set.
func BuildTokenRemovalConfig(token string, current, desired *int) string {
	line := "crypto pki token " + token + " removal timeout"
	switch {
	case desired == nil && current == nil, desired != nil && current != nil && *desired == *current:
		return ""
	case desired == nil:
		return "no " + line
	}
	return fmt.Sprintf("%s %d", line, *desired)
}
