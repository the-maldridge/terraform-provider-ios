package client

import (
	"fmt"
	"strconv"
	"strings"
)

// EphoneDN is an "ephone-dn" of CME: an extension.
type EphoneDN struct {
	Tag int
	// Number is the extension's number; "" for none.
	Number string
	// Label is what a phone shows beside the button instead of the
	// number; "" for none.
	Label string
	// Name is the caller ID name; "" for none.
	Name string

	// header is the line that enters an ephone-dn already on the router.
	// It may hold more than the tag ("ephone-dn  1  dual-line"), which
	// BuildEphoneDNConfig repeats so as not to change it.
	header string
}

// RunningEphoneDN returns the ephone-dn with tag, or nil when there is
// none. Settings other than the number, label and name are not read.
func RunningEphoneDN(cfg Lines, tag int) (*EphoneDN, error) {
	l, err := cfg.One("ephone-dn", strconv.Itoa(tag))
	if err != nil || l == nil {
		return nil, err
	}
	dn := &EphoneDN{Tag: tag, header: strings.Join(l.Fields(), " ")}
	number, err := l.Children.One("number")
	if err != nil {
		return nil, err
	}
	if number != nil {
		switch f := number.Fields(); len(f) {
		case 1:
			return nil, halfRead(number.Text)
		case 2:
			dn.Number = f[1]
		default:
			// "number 7800 secondary 7900" or "... no-reg": writing the
			// number again would drop the rest.
			return nil, fmt.Errorf("ios: ephone-dn %d has %q; only a plain number is supported", tag, number.Text)
		}
	}
	for keyword, value := range map[string]*string{"label": &dn.Label, "name": &dn.Name} {
		text, err := l.Children.One(keyword)
		if err != nil {
			return nil, err
		}
		if text != nil {
			if *value = text.After(1); *value == "" {
				return nil, halfRead(text.Text)
			}
		}
	}
	return dn, nil
}

// BuildEphoneDNConfig returns the configuration that takes an ephone-dn
// from current (nil: it does not exist) to desired; "" when there is
// nothing to change.
func BuildEphoneDNConfig(current *EphoneDN, desired EphoneDN) string {
	var lines []string
	header := fmt.Sprintf("ephone-dn %d", desired.Tag)
	if current == nil {
		current = &EphoneDN{}
		lines = append(lines, header)
	} else if current.Number != desired.Number || current.Label != desired.Label || current.Name != desired.Name {
		if current.header != "" {
			header = current.header
		}
		lines = append(lines, header)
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
	set("number", current.Number, desired.Number)
	set("label", current.Label, desired.Label)
	set("name", current.Name, desired.Name)
	return strings.Join(lines, "\n")
}
