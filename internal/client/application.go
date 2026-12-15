package client

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ApplicationService is a "service" under "application": a script that
// handles calls.
type ApplicationService struct {
	Name string
	// URL is where the script is: "flash:/apps/menu.tcl".
	URL string
	// Params are the "param NAME VALUE" lines.
	Params map[string]string
	// Paramspaces are the "paramspace SPACE NAME VALUE" lines, by space
	// and name.
	Paramspaces map[string]map[string]string
}

// lines are the settings as IOS prints them, in a fixed order.
func (s ApplicationService) lines() []string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(s.Params)) {
		out = append(out, "param "+n+" "+s.Params[n])
	}
	for _, space := range slices.Sorted(maps.Keys(s.Paramspaces)) {
		for _, n := range slices.Sorted(maps.Keys(s.Paramspaces[space])) {
			out = append(out, "paramspace "+space+" "+n+" "+s.Paramspaces[space][n])
		}
	}
	return out
}

// RunningApplicationService returns the service called name, or nil when
// there is none.
func RunningApplicationService(cfg Lines, name string) (*ApplicationService, error) {
	app, err := cfg.One("application")
	if err != nil || app == nil {
		return nil, err
	}
	block, err := app.Children.One("service", name)
	if err != nil || block == nil {
		return nil, err
	}
	f := block.Fields()
	if len(f) != 3 {
		return nil, halfRead(block.Text)
	}
	s := &ApplicationService{Name: name, URL: f[2], Params: map[string]string{}, Paramspaces: map[string]map[string]string{}}
	params, err := block.Children.Find("param")
	if err != nil {
		return nil, err
	}
	for _, l := range params {
		f, v := l.Fields(), l.After(2)
		if v == "" || s.Params[f[1]] != "" {
			return nil, halfRead(l.Text)
		}
		s.Params[f[1]] = v
	}
	spaces, err := block.Children.Find("paramspace")
	if err != nil {
		return nil, err
	}
	for _, l := range spaces {
		f, v := l.Fields(), l.After(3)
		if v == "" || s.Paramspaces[f[1]][f[2]] != "" {
			return nil, halfRead(l.Text)
		}
		if s.Paramspaces[f[1]] == nil {
			s.Paramspaces[f[1]] = map[string]string{}
		}
		s.Paramspaces[f[1]][f[2]] = v
	}
	return s, nil
}

// BuildApplicationServiceConfig returns the configuration that takes a
// service from current (nil: it does not exist) to desired; "" when there
// is nothing to change.
//
// IOS refuses "service NAME URL" for a service it has, even with the URL
// it has. A change of parameters enters it by name alone; another URL
// takes removing it and creating it again.
func BuildApplicationServiceConfig(current *ApplicationService, desired ApplicationService) string {
	enter := []string{"application", "service " + desired.Name}
	create := current == nil || current.URL != desired.URL
	if create {
		enter = []string{"application"}
		if current != nil {
			enter = append(enter, "no service "+current.Name+" "+current.URL)
		}
		enter = append(enter, "service "+desired.Name+" "+desired.URL)
		current = &ApplicationService{}
	}
	var lines []string
	for n, v := range current.Params {
		if _, keep := desired.Params[n]; !keep {
			lines = append(lines, "no param "+n+" "+v)
		}
	}
	for space, params := range current.Paramspaces {
		for n, v := range params {
			if _, keep := desired.Paramspaces[space][n]; !keep {
				lines = append(lines, "no paramspace "+space+" "+n+" "+v)
			}
		}
	}
	slices.Sort(lines)
	have := current.lines()
	for _, l := range desired.lines() {
		if !slices.Contains(have, l) {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 && !create {
		return ""
	}
	return strings.Join(append(enter, lines...), "\n")
}

// BuildApplicationServiceDelete returns the configuration that removes
// the service called name; "" when there is none. It does not read the
// settings, so a service a resource cannot read can be removed.
func BuildApplicationServiceDelete(cfg Lines, name string) (string, error) {
	app, err := cfg.One("application")
	if err != nil || app == nil {
		return "", err
	}
	l, err := app.Children.One("service", name)
	if err != nil || l == nil {
		return "", err
	}
	return fmt.Sprintf("application\nno %s", strings.Join(l.Fields(), " ")), nil
}
