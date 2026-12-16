package client

import (
	"maps"
	"slices"
	"strings"
)

// DefaultMGCPProfile is the profile every router shows, and that cannot
// be removed.
const DefaultMGCPProfile = "default"

// MGCP are the "mgcp" lines of a router.
type MGCP struct {
	// Settings are the global lines, "mgcp" and "no mgcp" ones, whole.
	Settings []string
	// Profiles are the lines of each "mgcp profile". The default one is
	// left out while it has none.
	Profiles map[string][]string
}

// RunningMGCP returns the MGCP lines of a running config.
func RunningMGCP(cfg Lines) (MGCP, error) {
	m := MGCP{Settings: []string{}, Profiles: map[string][]string{}}
	for _, l := range cfg {
		f := l.Fields()
		switch {
		case len(f) >= 2 && f[0] == "mgcp" && f[1] == "profile":
			if len(f) != 3 {
				return m, halfRead(l.Text)
			}
			lines, err := blockLines(l)
			if err != nil {
				return m, err
			}
			if f[2] != DefaultMGCPProfile || len(lines) > 0 {
				m.Profiles[f[2]] = lines
			}
		case f[0] == "mgcp", len(f) > 1 && f[0] == "no" && f[1] == "mgcp":
			if len(l.Children) > 0 {
				return m, halfRead(l.Text)
			}
			m.Settings = append(m.Settings, strings.Join(f, " "))
		}
	}
	return m, nil
}

// BuildMGCPConfig returns the configuration that takes MGCP from current
// to desired; "" when there is nothing to change. The global lines come
// first, since a profile is a context of its own.
func BuildMGCPConfig(current, desired MGCP) string {
	lines := lineChanges(current.Settings, desired.Settings)
	for _, name := range slices.Sorted(maps.Keys(current.Profiles)) {
		if _, ok := desired.Profiles[name]; !ok && name != DefaultMGCPProfile {
			lines = append(lines, "no mgcp profile "+name)
		}
	}
	all := maps.Clone(current.Profiles)
	if all == nil {
		all = map[string][]string{}
	}
	maps.Copy(all, desired.Profiles)
	for _, name := range slices.Sorted(maps.Keys(all)) {
		want, keep := desired.Profiles[name]
		if !keep && name != DefaultMGCPProfile {
			continue
		}
		have, there := current.Profiles[name]
		changes := lineChanges(have, want)
		if len(changes) == 0 && (there || name == DefaultMGCPProfile) {
			continue
		}
		lines = append(lines, "mgcp profile "+name)
		lines = append(lines, changes...)
	}
	return strings.Join(lines, "\n")
}
