package client

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Ephone is an "ephone" of CME: a phone.
type Ephone struct {
	Tag int
	// MAC is the phone's address as IOS prints it, "0011.2233.AABB"; ""
	// for none.
	MAC string
	// Type is the phone model, "7911"; "" for none.
	Type string
	// Buttons are the ephone-dn tags by button number.
	Buttons map[int]int
	// MaxCallsPerButton is 0 for the default, which IOS does not print.
	MaxCallsPerButton int
	// SecurityMode is the device-security-mode, "none"; "" when IOS
	// prints none.
	SecurityMode string
}

var macDigits = regexp.MustCompile(`^[0-9A-Fa-f]{12}$`)

// NormalizeMAC returns a MAC address the way an ephone prints it,
// "0011.2233.AABB", from any usual notation: with colons, hyphens, dots
// or nothing between the digits.
func NormalizeMAC(s string) (string, error) {
	d := strings.NewReplacer(":", "", "-", "", ".", "").Replace(s)
	if !macDigits.MatchString(d) {
		return "", fmt.Errorf("%q is not a MAC address, such as 0011.2233.AABB or 00:11:22:33:aa:bb", s)
	}
	d = strings.ToUpper(d)
	return d[:4] + "." + d[4:8] + "." + d[8:], nil
}

// ephoneButton is a button with an ordinary line, "1:7". IOS has other
// separators for other kinds, such as "1s7" (silent) and "1o7,8"
// (overlay).
var ephoneButton = regexp.MustCompile(`^(\d+):(\d+)$`)

// RunningEphone returns the ephone with tag, or nil when there is none.
// Settings Ephone has no field for are not read. A button or type it
// cannot hold is an error, since writing it again would lose part of it.
func RunningEphone(cfg Lines, tag int) (*Ephone, error) {
	block, err := cfg.One("ephone", strconv.Itoa(tag))
	if err != nil || block == nil {
		return nil, err
	}
	e := &Ephone{Tag: tag, Buttons: map[int]int{}}
	// one returns the only argument of a setting, "" when it is not set.
	one := func(keyword string) (string, error) {
		l, err := block.Children.One(keyword)
		if err != nil || l == nil {
			return "", err
		}
		switch f := l.Fields(); len(f) {
		case 1:
			return "", halfRead(l.Text)
		case 2:
			return f[1], nil
		}
		return "", fmt.Errorf("ios: ephone %d has %q, which is more than this provider supports", tag, l.Text)
	}
	mac, err := one("mac-address")
	if err != nil {
		return nil, err
	}
	if mac != "" {
		if e.MAC, err = NormalizeMAC(mac); err != nil {
			return nil, halfRead("mac-address " + mac)
		}
	}
	if e.Type, err = one("type"); err != nil {
		return nil, err
	}
	if e.SecurityMode, err = one("device-security-mode"); e.SecurityMode == "" {
		e.SecurityMode = "none"
	}
	if err != nil {
		return nil, err
	}
	calls, err := one("max-calls-per-button")
	if err != nil {
		return nil, err
	}
	if calls != "" {
		if e.MaxCallsPerButton, err = strconv.Atoi(calls); err != nil {
			return nil, halfRead("max-calls-per-button " + calls)
		}
	}
	lines, err := block.Children.Find("button")
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		if len(l.Fields()) == 1 {
			return nil, halfRead(l.Text)
		}
		for _, b := range l.Fields()[1:] {
			m := ephoneButton.FindStringSubmatch(b)
			if m == nil {
				return nil, fmt.Errorf("ios: ephone %d has %q; only ordinary buttons such as 1:7 are supported", tag, l.Text)
			}
			n, errN := strconv.Atoi(m[1])
			dn, errDN := strconv.Atoi(m[2])
			if errN != nil || errDN != nil {
				return nil, halfRead(l.Text)
			}
			e.Buttons[n] = dn
		}
	}
	return e, nil
}

// BuildEphoneConfig returns the configuration that takes an ephone from
// current (nil: it does not exist) to desired; "" when there is nothing
// to change. A desired SecurityMode of "" leaves it as it is.
//
// Buttons that go or change are removed first, so two buttons can trade
// extensions, and the rest are sent on one line, as IOS prints them.
func BuildEphoneConfig(current *Ephone, desired Ephone) string {
	var lines []string
	create := current == nil
	if create {
		current = &Ephone{}
	}
	set := func(keyword, from, to string) {
		switch {
		case from == to:
		case to == "":
			lines = append(lines, "no "+keyword)
		default:
			lines = append(lines, keyword+" "+to)
		}
	}
	number := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	if desired.SecurityMode != "" {
		set("device-security-mode", current.SecurityMode, desired.SecurityMode)
	}
	set("mac-address", current.MAC, desired.MAC)
	set("max-calls-per-button", number(current.MaxCallsPerButton), number(desired.MaxCallsPerButton))
	set("type", current.Type, desired.Type)

	var gone, want []string
	for _, n := range slices.Sorted(maps.Keys(current.Buttons)) {
		if desired.Buttons[n] != current.Buttons[n] {
			gone = append(gone, fmt.Sprintf("%d:%d", n, current.Buttons[n]))
		}
	}
	for _, n := range slices.Sorted(maps.Keys(desired.Buttons)) {
		if desired.Buttons[n] != current.Buttons[n] {
			want = append(want, fmt.Sprintf("%d:%d", n, desired.Buttons[n]))
		}
	}
	if len(gone) > 0 {
		lines = append(lines, "no button "+strings.Join(gone, " "))
	}
	if len(want) > 0 {
		lines = append(lines, "button "+strings.Join(want, " "))
	}
	if len(lines) == 0 && !create {
		return ""
	}
	return strings.Join(append([]string{fmt.Sprintf("ephone %d", desired.Tag)}, lines...), "\n")
}
