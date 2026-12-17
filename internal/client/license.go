package client

import (
	"errors"
	"slices"
	"strings"
)

const (
	licenseBoot   = "license boot"
	licenseAccept = "license accept end user agreement"
)

// License are the "license boot" lines, which say what features IOS
// starts with, and whether the licence agreement is accepted.
type License struct {
	// Boot are the lines without "license boot": "suite
	// FoundationSuiteK9".
	Boot []string
	// Accept is "license accept end user agreement".
	Accept bool
}

// RunningLicense returns the licence lines of a running config.
func RunningLicense(cfg Lines) (License, error) {
	l := License{Boot: []string{}}
	found, err := cfg.Find(licenseBoot)
	if err != nil {
		return l, err
	}
	for _, line := range found {
		f := line.Fields()
		if len(f) < 4 || f[2] != "module" && f[2] != "suite" {
			return l, halfRead(line.Text)
		}
		l.Boot = append(l.Boot, strings.Join(f[2:], " "))
	}
	slices.Sort(l.Boot)
	accept, err := cfg.One(licenseAccept)
	if err != nil {
		return l, err
	}
	l.Accept = accept != nil
	return l, nil
}

// BuildLicenseConfig returns the configuration that takes the licence
// lines from current to desired; "" when there is nothing to change.
//
// Without the agreement accepted, IOS may stop and ask when a package is
// added, which would hang the session, so that is refused.
func BuildLicenseConfig(current, desired License) (string, error) {
	var remove, add []string
	for _, b := range current.Boot {
		if !slices.Contains(desired.Boot, b) {
			remove = append(remove, "no "+licenseBoot+" "+b)
		}
	}
	for _, b := range slices.Sorted(slices.Values(desired.Boot)) {
		if !slices.Contains(current.Boot, b) {
			add = append(add, licenseBoot+" "+b)
		}
	}
	if len(add) > 0 && !desired.Accept {
		return "", errors.New("ios: adding a \"license boot\" line needs the licence agreement accepted, or IOS asks about it: set accept_end_user_agreement")
	}
	var lines []string
	if desired.Accept && !current.Accept {
		lines = append(lines, licenseAccept)
	}
	lines = append(append(lines, remove...), add...)
	if !desired.Accept && current.Accept {
		lines = append(lines, "no "+licenseAccept)
	}
	return strings.Join(lines, "\n"), nil
}
