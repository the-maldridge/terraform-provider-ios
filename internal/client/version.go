package client

import (
	"errors"
	"regexp"
	"strings"
)

// Version is the parsed "show version" output. A field the router does
// not print is "".
type Version struct {
	// Version is the software release, "15.1(4)M12a".
	Version string
	// Image is the feature set, "C2800NM-ADVENTERPRISEK9_IVS-M".
	Image string
	// BuildDate is when the image was compiled, "Tue 04-Oct-16 03:37".
	BuildDate string
	// BootROM is the bootstrap version, "12.4(13r)T".
	BootROM string
	// SystemImage is the file IOS was booted from, "flash:c2800nm-....bin".
	SystemImage string
	// Model is the product ID, "CISCO2811".
	Model string
	// Serial is the chassis serial number.
	Serial string
	// ConfigRegister is the configuration register in use, "0x2102".
	ConfigRegister string
	// Uptime is the time since the last restart, "31 minutes".
	Uptime string
	// RestartedAt is when that was, "02:25:59 UTC Tue Dec 15 2026".
	RestartedAt string
}

// versionRes finds each fact on its own line. Where two patterns set
// one field, the first to match wins: the model is the product ID of
// the license UDI, and without one (older releases) the name in the
// "Cisco 2811 (revision 1.0) with ... bytes of memory" line.
var versionRes = []struct {
	re    *regexp.Regexp
	field func(*Version) *string
}{
	{regexp.MustCompile(`(?m)^Cisco IOS Software, .*\bVersion ([^\s,]+)`), func(v *Version) *string { return &v.Version }},
	{regexp.MustCompile(`(?m)^Cisco IOS Software, .*\(([^\s()]+)\), Version `), func(v *Version) *string { return &v.Image }},
	{regexp.MustCompile(`(?m)^Compiled (.+?) by `), func(v *Version) *string { return &v.BuildDate }},
	{regexp.MustCompile(`(?m)^ROM: .*\bVersion ([^\s,]+)`), func(v *Version) *string { return &v.BootROM }},
	{regexp.MustCompile(`(?m)^System image file is "([^"]+)"`), func(v *Version) *string { return &v.SystemImage }},
	{regexp.MustCompile(`(?m)^\*\d+\s+(\S+)\s+\S+\s*$`), func(v *Version) *string { return &v.Model }},
	{regexp.MustCompile(`(?m)^[Cc]isco (\S+) .*bytes of memory`), func(v *Version) *string { return &v.Model }},
	{regexp.MustCompile(`(?m)^Processor board ID (\S+)`), func(v *Version) *string { return &v.Serial }},
	{regexp.MustCompile(`(?m)^Configuration register is (0x[0-9A-Fa-f]+)`), func(v *Version) *string { return &v.ConfigRegister }},
	{regexp.MustCompile(`(?m)^\S+ uptime is (.+?)\s*$`), func(v *Version) *string { return &v.Uptime }},
	{regexp.MustCompile(`(?m)^System restarted at (.+?)\s*$`), func(v *Version) *string { return &v.RestartedAt }},
}

// ParseVersion parses "show version". The release is required: output
// without it is not a show version.
func ParseVersion(output string) (Version, error) {
	var v Version
	output = strings.ReplaceAll(output, "\r", "")
	for _, p := range versionRes {
		if f := p.field(&v); *f == "" {
			if m := p.re.FindStringSubmatch(output); m != nil {
				*f = m[1]
			}
		}
	}
	if v.Version == "" {
		return Version{}, errors.New("ios: no software version in show version output")
	}
	return v, nil
}
