package client

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// DefaultList is the method list of a line that names none.
const DefaultList = "default"

// AAA is how the router decides who may log in, and as what.
type AAA struct {
	// NewModel is "aaa new-model". Without it there are no lists.
	NewModel bool
	// Login and Exec are the methods of each list of "aaa authentication
	// login" and "aaa authorization exec", in order. A method is one
	// word, or "group" and the name of a server group.
	Login, Exec map[string][]string
	// PPP and Network are the lists of "aaa authentication ppp" and "aaa
	// authorization network".
	PPP, Network map[string][]string
	// Console is "aaa authorization console": without it the Exec lists
	// do not count on the console.
	Console bool
}

// AAASettings are what the router should have. A nil map or Console
// leaves it as it is; a map that is not nil names every list there
// should be.
type AAASettings struct {
	Login, Exec  map[string][]string
	PPP, Network map[string][]string
	Console      *bool
}

// The methods this provider knows, besides "group NAME".
var (
	LoginMethods = []string{"enable", "krb5", "krb5-telnet", "line", "local", "local-case", "none"}
	ExecMethods  = []string{"if-authenticated", "krb5-instance", "local", "none"}

	PPPMethods     = []string{"if-needed", "krb5", "local", "local-case", "none"}
	NetworkMethods = []string{"if-authenticated", "local", "none"}
)

// methodLists reads the lists that start with keywords.
func methodLists(cfg Lines, keywords string, known []string) (map[string][]string, error) {
	found, err := cfg.Find(keywords)
	if err != nil {
		return nil, err
	}
	lists := map[string][]string{}
	for _, l := range found {
		f := l.Fields()[len(strings.Fields(keywords)):]
		if len(f) < 2 || lists[f[0]] != nil {
			return nil, halfRead(l.Text)
		}
		for m := f[1:]; len(m) > 0; m = m[1:] {
			switch {
			case m[0] == "group" && len(m) == 1:
				return nil, halfRead(l.Text)
			case m[0] == "group":
				lists[f[0]] = append(lists[f[0]], "group "+m[1])
				m = m[1:]
			case slices.Contains(known, m[0]):
				lists[f[0]] = append(lists[f[0]], m[0])
			default:
				return nil, fmt.Errorf("ios: %q has more than this provider supports", l.Text)
			}
		}
	}
	return lists, nil
}

// RunningAAA reads the AAA settings.
func RunningAAA(cfg Lines) (a AAA, err error) {
	on, err := cfg.One("aaa new-model")
	if err != nil {
		return a, err
	}
	a.NewModel = on != nil
	if a.Login, err = methodLists(cfg, "aaa authentication login", LoginMethods); err != nil {
		return a, err
	}
	if a.Exec, err = methodLists(cfg, "aaa authorization exec", ExecMethods); err != nil {
		return a, err
	}
	if a.PPP, err = methodLists(cfg, "aaa authentication ppp", PPPMethods); err != nil {
		return a, err
	}
	if a.Network, err = methodLists(cfg, "aaa authorization network", NetworkMethods); err != nil {
		return a, err
	}
	console, err := cfg.One("aaa authorization console")
	a.Console = console != nil
	return a, err
}

// With is the AAA there is once desired is applied.
func (a AAA) With(desired AAASettings) AAA {
	a.NewModel = true
	if desired.Login != nil {
		a.Login = desired.Login
	}
	if desired.Exec != nil {
		a.Exec = desired.Exec
	}
	if desired.PPP != nil {
		a.PPP = desired.PPP
	}
	if desired.Network != nil {
		a.Network = desired.Network
	}
	if desired.Console != nil {
		a.Console = *desired.Console
	}
	return a
}

// BuildAAAConfig returns the configuration that takes the router from
// current to desired; "" when there is nothing to change. What lets
// someone in comes before what keeps someone out.
func BuildAAAConfig(current AAA, desired AAASettings) string {
	want := current.With(desired)
	var set, drop []string
	if !current.NewModel {
		set = append(set, "aaa new-model")
	}
	for _, k := range []struct {
		keywords      string
		current, want map[string][]string
	}{{"aaa authentication login ", current.Login, want.Login}, {"aaa authorization exec ", current.Exec, want.Exec},
		{"aaa authentication ppp ", current.PPP, want.PPP}, {"aaa authorization network ", current.Network, want.Network}} {
		for _, name := range slices.Sorted(maps.Keys(k.want)) {
			if !slices.Equal(k.current[name], k.want[name]) {
				set = append(set, k.keywords+name+" "+strings.Join(k.want[name], " "))
			}
		}
		for _, name := range slices.Sorted(maps.Keys(k.current)) {
			if k.want[name] == nil {
				drop = append(drop, "no "+k.keywords+name)
			}
		}
	}
	if want.Console != current.Console {
		if want.Console {
			set = append(set, "aaa authorization console")
		} else {
			set = append(set, "no aaa authorization console")
		}
	}
	return strings.Join(append(set, drop...), "\n")
}

// BuildAAADelete returns the configuration that turns AAA off, which
// takes every list along; "" when it is off.
func BuildAAADelete(current AAA) string {
	if !current.NewModel {
		return ""
	}
	out := "no aaa new-model"
	if current.Console {
		out = "no aaa authorization console\n" + out
	}
	return out
}
