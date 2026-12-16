package client

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// What IOS has for a line unless set, and does not show.
const (
	DefaultExecTimeout = 600
	defaultPrivilege   = 1
)

// TTYLine is a "line" of the router: the console, the auxiliary port, or
// a range of virtual terminals. Not to be confused with Line.
type TTYLine struct {
	// Name is "con 0", "aux 0", "vty 0 4", or the async lines of a card,
	// such as "4/0 4/23".
	Name string
	// Login and Exec are the AAA lists that decide who may log in and
	// as what; DefaultList unless set.
	Login, Exec string
	// PlainLogin is how the line logs in without AAA: "local", "line" for
	// its own password, "" for a line that says nothing.
	PlainLogin string
	Privilege  int
	// ExecTimeout is in seconds; 0 is never.
	ExecTimeout int
	// Input are the protocols that may connect, in alphabetical order;
	// nil when the router does not say.
	Input []string
	// Speed is 0 for a virtual terminal.
	Speed       int
	Synchronous bool
	// AutoselectPPP and AutoselectLogin are "autoselect ppp" and
	// "autoselect during-login": a caller's PPP is recognised.
	AutoselectPPP, AutoselectLogin bool
	// Modem is "modem InOut" and the like; LoginTimeout the seconds of
	// "timeout login response", 0 without the line.
	Modem        string
	LoginTimeout int
}

// TTYSettings are what a line should have; "" or nil leaves the setting
// as it is.
type TTYSettings struct {
	Login, Exec string
	Privilege   *int
	ExecTimeout *int
	Input       []string
	// NoInput removes "transport input", which leaves the default of
	// the release.
	NoInput     bool
	Speed       *int
	Synchronous *bool
	// The rest: nil leaves the setting; "" and 0 remove the line.
	AutoselectPPP, AutoselectLogin *bool
	Modem                          *string
	LoginTimeout                   *int
}

// IsVTY and IsConsole tell the kinds of line apart.
func (l TTYLine) IsVTY() bool     { return strings.HasPrefix(l.Name, "vty ") }
func (l TTYLine) IsConsole() bool { return strings.HasPrefix(l.Name, "con ") }

// RunningTTYLines reads every line.
func RunningTTYLines(cfg Lines) ([]TTYLine, error) {
	found, err := cfg.Find("line")
	if err != nil {
		return nil, err
	}
	var all []TTYLine
	for _, b := range found {
		l, err := ttyLine(b)
		if err != nil {
			return nil, err
		}
		all = append(all, l)
	}
	return all, nil
}

func ttyLine(b *Line) (TTYLine, error) {
	l := TTYLine{Login: DefaultList, Exec: DefaultList, Privilege: defaultPrivilege, ExecTimeout: DefaultExecTimeout}
	f := b.Fields()
	if len(f) < 2 {
		return l, halfRead(b.Text)
	}
	l.Name = strings.Join(f[1:], " ")
	if !l.IsVTY() {
		l.Speed = DefaultBaud
	}
	// values returns the words after keywords, nil when there is no such
	// line.
	var err error
	values := func(min, max int, keywords string) []string {
		if err != nil {
			return nil
		}
		var c *Line
		if c, err = b.Children.One(keywords); err != nil || c == nil {
			return nil
		}
		v := c.Fields()[len(strings.Fields(keywords)):]
		if len(v) < min {
			err = halfRead(c.Text)
		} else if len(v) > max {
			err = fmt.Errorf("ios: line %s has %q, which is more than this provider supports", l.Name, c.Text)
		}
		return v
	}
	number := func(s string) (n int) {
		if err == nil {
			if n, err = strconv.Atoi(s); err != nil || n < 0 {
				err = fmt.Errorf("ios: cannot parse a number of line %s: %q", l.Name, s)
			}
		}
		return n
	}
	// "login" alone and "login local" belong to a router without AAA.
	switch v := values(0, 2, "login"); {
	case err != nil || v == nil:
	case len(v) == 0:
		l.PlainLogin = "line"
	case v[0] == "authentication" && len(v) == 2:
		l.Login = v[1]
	case v[0] == "authentication" || strings.HasPrefix("authentication", v[0]):
		err = halfRead("login " + strings.Join(v, " "))
	default:
		l.PlainLogin = v[0]
	}
	if v := values(1, 1, "authorization exec"); err == nil && v != nil {
		l.Exec = v[0]
	}
	if v := values(1, 1, "privilege level"); err == nil && v != nil {
		l.Privilege = number(v[0])
	}
	if v := values(2, 2, "exec-timeout"); err == nil && v != nil {
		l.ExecTimeout = 60*number(v[0]) + number(v[1])
	}
	if v := values(1, 99, "transport input"); err == nil && v != nil {
		l.Input = slices.Sorted(slices.Values(v))
	}
	if v := values(1, 1, "speed"); err == nil && v != nil {
		l.Speed = number(v[0])
	}
	if v := values(0, 0, "logging synchronous"); err == nil && v != nil {
		l.Synchronous = true
	}
	if v := values(0, 0, "autoselect ppp"); err == nil && v != nil {
		l.AutoselectPPP = true
	}
	if v := values(0, 0, "autoselect during-login"); err == nil && v != nil {
		l.AutoselectLogin = true
	}
	if v := values(1, 8, "modem"); err == nil && v != nil {
		l.Modem = strings.Join(v, " ")
	}
	if v := values(1, 1, "timeout login response"); err == nil && v != nil {
		l.LoginTimeout = number(v[0])
	}
	return l, err
}

// FindTTYLine returns the line called name. A name that is not there is
// an error that says which are: "vty 0 4" cannot be told from a range
// that was split.
func FindTTYLine(all []TTYLine, name string) (TTYLine, error) {
	var names []string
	for _, l := range all {
		if l.Name == name {
			return l, nil
		}
		names = append(names, strconv.Quote(l.Name))
	}
	return TTYLine{}, fmt.Errorf("ios: the router has no line %q; it has %s", name, strings.Join(names, ", "))
}

// With is the line there is once s is applied.
func (l TTYLine) With(s TTYSettings) TTYLine {
	if s.Login != "" {
		l.Login = s.Login
	}
	if s.Exec != "" {
		l.Exec = s.Exec
	}
	if s.Privilege != nil {
		l.Privilege = *s.Privilege
	}
	if s.ExecTimeout != nil {
		l.ExecTimeout = *s.ExecTimeout
	}
	if s.NoInput {
		l.Input = nil
	}
	if s.Input != nil {
		l.Input = slices.Sorted(slices.Values(s.Input))
	}
	if s.Speed != nil {
		l.Speed = *s.Speed
	}
	if s.Synchronous != nil {
		l.Synchronous = *s.Synchronous
	}
	if s.AutoselectPPP != nil {
		l.AutoselectPPP = *s.AutoselectPPP
	}
	if s.AutoselectLogin != nil {
		l.AutoselectLogin = *s.AutoselectLogin
	}
	if s.Modem != nil {
		l.Modem = *s.Modem
	}
	if s.LoginTimeout != nil {
		l.LoginTimeout = *s.LoginTimeout
	}
	return l
}

// BuildTTYLineConfig returns the configuration that takes a line from
// current to desired; "" when there is nothing to change.
func BuildTTYLineConfig(current TTYLine, desired TTYSettings) string {
	want := current.With(desired)
	var lines []string
	if want.Login != current.Login {
		lines = append(lines, orNo(want.Login == DefaultList, "login authentication", want.Login))
	}
	if want.Exec != current.Exec {
		lines = append(lines, orNo(want.Exec == DefaultList, "authorization exec", want.Exec))
	}
	if want.Privilege != current.Privilege {
		lines = append(lines, orNo(want.Privilege == defaultPrivilege, "privilege level", strconv.Itoa(want.Privilege)))
	}
	if want.ExecTimeout != current.ExecTimeout {
		lines = append(lines, orNo(want.ExecTimeout == DefaultExecTimeout, "exec-timeout", fmt.Sprintf("%d %d", want.ExecTimeout/60, want.ExecTimeout%60)))
	}
	if !slices.Equal(want.Input, current.Input) {
		if want.Input == nil {
			lines = append(lines, "no transport input")
		} else {
			lines = append(lines, "transport input "+strings.Join(want.Input, " "))
		}
	}
	if want.Speed != current.Speed {
		lines = append(lines, orNo(want.Speed == DefaultBaud, "speed", strconv.Itoa(want.Speed)))
	}
	if want.Synchronous != current.Synchronous {
		if want.Synchronous {
			lines = append(lines, "logging synchronous")
		} else {
			lines = append(lines, "no logging synchronous")
		}
	}
	flag := func(line string, from, to bool) {
		if from != to {
			if !to {
				line = "no " + line
			}
			lines = append(lines, line)
		}
	}
	if want.Modem != current.Modem {
		if want.Modem == "" {
			lines = append(lines, "no modem "+current.Modem)
		} else {
			lines = append(lines, "modem "+want.Modem)
		}
	}
	if want.LoginTimeout != current.LoginTimeout {
		lines = append(lines, orNo(want.LoginTimeout == 0, "timeout login response", strconv.Itoa(want.LoginTimeout)))
	}
	flag("autoselect during-login", current.AutoselectLogin, want.AutoselectLogin)
	flag("autoselect ppp", current.AutoselectPPP, want.AutoselectPPP)
	if len(lines) == 0 {
		return ""
	}
	return "line " + current.Name + "\n" + strings.Join(lines, "\n")
}

// BuildTTYLineDelete returns the configuration that removes the settings
// this provider manages from a line; "" when it has none. A line itself
// cannot be removed.
func BuildTTYLineDelete(current TTYLine) string {
	var lines []string
	for _, s := range []struct {
		set     bool
		command string
	}{
		{current.Login != DefaultList, "login authentication"},
		{current.Exec != DefaultList, "authorization exec"},
		{current.Privilege != defaultPrivilege, "privilege level"},
		{current.ExecTimeout != DefaultExecTimeout, "exec-timeout"},
		{current.Input != nil, "transport input"},
		{!current.IsVTY() && current.Speed != DefaultBaud, "speed"},
		{current.Synchronous, "logging synchronous"},
		{current.Modem != "", "modem " + current.Modem},
		{current.LoginTimeout != 0, "timeout login response"},
		{current.AutoselectLogin, "autoselect during-login"},
		{current.AutoselectPPP, "autoselect ppp"},
	} {
		if s.set {
			lines = append(lines, "no "+s.command)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "line " + current.Name + "\n" + strings.Join(lines, "\n")
}

// orNo sets command to value, or removes it for the default.
func orNo(isDefault bool, command, value string) string {
	if isDefault {
		return "no " + command
	}
	return command + " " + value
}
