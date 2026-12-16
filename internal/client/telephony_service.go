package client

import (
	"fmt"
	"strconv"
	"strings"
)

// DefaultSourcePort is the port phones register on (SCCP).
const DefaultSourcePort = "2000"

// DefaultTransferSystem is what IOS shows unless set.
const DefaultTransferSystem = "full-consult"

// TelephonyService is the "telephony-service" of CME. A setting is as
// the config writes it, numbers too, and "" when it is not there. In a
// desired TelephonyService, "" removes the setting.
type TelephonyService struct {
	MaxEphones, MaxDN         string
	SourceAddress, SourcePort string
	SystemMessage             string
	CnfFileLocation           string
	// CnfFileType is "perphone" or "perphonetype".
	CnfFileType                    string
	TimeZone                       string
	MaxConferences, ConferenceGain string
	TransferSystem                 string
}

// RunningTelephonyService returns the telephony-service, or nil when
// there is none. Settings TelephonyService has no field for are not
// read. A value it cannot hold is an error.
func RunningTelephonyService(cfg Lines) (*TelephonyService, error) {
	block, err := cfg.One("telephony-service")
	if err != nil || block == nil {
		return nil, err
	}
	t := &TelephonyService{}
	// value returns what follows keyword; "" when there is no such line.
	value := func(keyword string) (string, error) {
		l, err := block.Children.One(keyword)
		if err != nil || l == nil {
			return "", err
		}
		v := l.After(len(strings.Fields(keyword)))
		if v == "" {
			return "", halfRead(l.Text)
		}
		return v, nil
	}
	tooMuch := func(keyword, v string) error {
		return fmt.Errorf("ios: telephony-service has %q, which is more than this provider supports", keyword+" "+v)
	}
	for _, s := range []struct {
		keyword string
		value   *string
	}{
		{"max-ephones", &t.MaxEphones},
		{"max-dn", &t.MaxDN},
		{"time-zone", &t.TimeZone},
	} {
		v, err := value(s.keyword)
		if err != nil {
			return nil, err
		}
		if len(strings.Fields(v)) > 1 {
			// "max-dn 42 no-reg primary".
			return nil, tooMuch(s.keyword, v)
		}
		if _, err := strconv.Atoi(v); v != "" && err != nil {
			return nil, halfRead(s.keyword + " " + v)
		}
		*s.value = v
	}
	if t.SystemMessage, err = value("system message"); err != nil {
		return nil, err
	}
	if t.TransferSystem, err = value("transfer-system"); t.TransferSystem == "" {
		t.TransferSystem = DefaultTransferSystem
	}
	if err != nil {
		return nil, err
	}

	v, err := value("ip source-address")
	if err != nil {
		return nil, err
	}
	switch f := strings.Fields(v); {
	case len(f) == 0:
	case len(f) == 1:
		t.SourceAddress, t.SourcePort = f[0], DefaultSourcePort
	case f[1] != "port" || len(f) > 3:
		// "... port 2000 secondary 192.0.2.2", "... strict-match".
		return nil, tooMuch("ip source-address", v)
	case len(f) == 2:
		return nil, halfRead("ip source-address " + v)
	default:
		t.SourceAddress, t.SourcePort = f[0], f[2]
	}

	if v, err = value("max-conferences"); err != nil {
		return nil, err
	}
	switch f := strings.Fields(v); {
	case len(f) == 0:
	case len(f) == 1:
		t.MaxConferences = f[0]
	case len(f) == 3 && f[1] == "gain":
		t.MaxConferences, t.ConferenceGain = f[0], f[2]
	default:
		return nil, halfRead("max-conferences " + v)
	}
	for _, n := range []string{t.SourcePort, t.MaxConferences, t.ConferenceGain} {
		if _, err := strconv.Atoi(n); n != "" && err != nil {
			return nil, fmt.Errorf("ios: telephony-service has %q where a number should be", n)
		}
	}

	files, err := block.Children.Find("cnf-file")
	if err != nil {
		return nil, err
	}
	for _, l := range files {
		switch f := l.Fields(); {
		case len(f) > 2 && f[1] == "location" && t.CnfFileLocation == "":
			t.CnfFileLocation = l.After(2)
		case len(f) == 2 && (f[1] == "perphone" || f[1] == "perphonetype") && t.CnfFileType == "":
			t.CnfFileType = f[1]
		default:
			return nil, halfRead(l.Text)
		}
	}
	return t, nil
}

// highestTag returns the highest tag of the blocks keyword enters, 0 for
// none, and how many there are.
func highestTag(cfg Lines, keyword string) (highest, count int, err error) {
	blocks, err := cfg.Find(keyword)
	if err != nil {
		return 0, 0, err
	}
	for _, b := range blocks {
		f := b.Fields()
		if len(f) < 2 {
			return 0, 0, halfRead(b.Text)
		}
		tag, err := strconv.Atoi(f[1])
		if err != nil {
			return 0, 0, halfRead(b.Text)
		}
		highest = max(highest, tag)
	}
	return highest, len(blocks), nil
}

// BuildTelephonyServiceConfig returns the configuration that takes the
// telephony-service from what cfg has to desired; "" when there is
// nothing to change. A limit below a tag in use is an error: the router
// may drop the phones and extensions above it.
func BuildTelephonyServiceConfig(cfg Lines, desired TelephonyService) (string, error) {
	current, err := RunningTelephonyService(cfg)
	if err != nil {
		return "", err
	}
	lines := []string{"telephony-service"}
	create := current == nil
	if create {
		current = &TelephonyService{}
	}
	for _, s := range []struct{ setting, keyword, from, to string }{
		{"max-ephones", "ephone", current.MaxEphones, desired.MaxEphones},
		{"max-dn", "ephone-dn", current.MaxDN, desired.MaxDN},
	} {
		if s.to == s.from {
			continue
		}
		highest, _, err := highestTag(cfg, s.keyword)
		if err != nil {
			return "", err
		}
		if s.to == "" {
			if highest > 0 {
				return "", fmt.Errorf("ios: %s cannot be removed: the router has %s %d; remove it first", s.setting, s.keyword, highest)
			}
			lines = append(lines, "no "+s.setting)
			continue
		}
		if n, err := strconv.Atoi(s.to); err != nil || n < highest {
			return "", fmt.Errorf("ios: %s %s is too low: the router has %s %d; remove it first", s.setting, s.to, s.keyword, highest)
		}
		lines = append(lines, s.setting+" "+s.to)
	}

	address, port := desired.SourceAddress, desired.SourcePort
	if address == "" && port != "" {
		return "", fmt.Errorf("ios: telephony-service has no source address, so it cannot have port %s", port)
	}
	if port == "" {
		port = DefaultSourcePort
	}
	switch {
	case address == "" && current.SourceAddress != "":
		lines = append(lines, "no ip source-address")
	case address != "" && (address != current.SourceAddress || port != current.SourcePort):
		lines = append(lines, "ip source-address "+address+" port "+port)
	}
	for _, s := range []struct{ keyword, from, to string }{
		{"system message", current.SystemMessage, desired.SystemMessage},
		{"cnf-file location", current.CnfFileLocation, desired.CnfFileLocation},
		{"cnf-file", current.CnfFileType, desired.CnfFileType},
		{"time-zone", current.TimeZone, desired.TimeZone},
		{"transfer-system", current.TransferSystem, desired.TransferSystem},
	} {
		switch {
		case s.to == s.from:
		case s.to == "":
			lines = append(lines, "no "+s.keyword)
		default:
			lines = append(lines, s.keyword+" "+s.to)
		}
	}
	conferences, gain := desired.MaxConferences, desired.ConferenceGain
	if conferences == "" && gain != "" {
		return "", fmt.Errorf("ios: telephony-service has no max-conferences, so it cannot have gain %s", gain)
	}
	switch {
	case conferences == current.MaxConferences && gain == current.ConferenceGain:
	case conferences == "":
		lines = append(lines, "no max-conferences")
	default:
		l := "max-conferences " + conferences
		if gain != "" {
			l += " gain " + gain
		}
		lines = append(lines, l)
	}
	if len(lines) == 1 && !create {
		return "", nil
	}
	return strings.Join(lines, "\n"), nil
}

// BuildTelephonyServiceDelete returns the configuration that removes the
// telephony-service; "" when there is none. While there are phones or
// extensions, which cannot work without it, it is an error.
func BuildTelephonyServiceDelete(cfg Lines) (string, error) {
	block, err := cfg.One("telephony-service")
	if err != nil || block == nil {
		return "", err
	}
	var left []string
	for _, keyword := range []string{"ephone", "ephone-dn"} {
		_, n, err := highestTag(cfg, keyword)
		if err != nil {
			return "", err
		}
		if n > 0 {
			left = append(left, fmt.Sprintf("%d %ss", n, keyword))
		}
	}
	if len(left) > 0 {
		return "", fmt.Errorf("ios: telephony-service is in use: the router has %s; remove them first", strings.Join(left, " and "))
	}
	return "no telephony-service", nil
}
