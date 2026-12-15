package client

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// EphoneStatus is one phone of "show ephone summary".
type EphoneStatus struct {
	// Tag is the N of "ephone N".
	Tag int
	// MAC is the phone's address as IOS prints it, "0004.F2F2.0AB3".
	MAC string
	// State is "REGISTERED", "UNREGISTERED" or "DECEASED".
	State string
	// IP is the phone's last known address; "" when the router has none
	// for it, where IOS prints 0.0.0.0.
	IP string
	// PrimaryDN is the tag of the phone's first ephone-dn; 0 for none.
	PrimaryDN int
}

// A phone is a header line, then a line with primary_dn and one with
// the address. An unregistered phone, then a registered one's address:
//
//	ephone-1[0] Mac:0011.2233.4455 TCP socket:[-1] activeLine:0 whisperLine:0 UNREGISTERED
//	mediaActive:0 ... debug:0  primary_dn: 1*
//	IP:0.0.0.0* Unknown 0  keepalive 0   music 0
//
//	IP:192.0.2.18 * 7911  keepalive 3   music 0  1:7
//
// A DECEASED phone, one whose connection was lost, still shows the
// address it had. All are as cme00 prints them.
var (
	ephoneHeadRe  = regexp.MustCompile(`^ephone-(\d+)\[\d+\] Mac:([0-9A-Fa-f]{4}(?:\.[0-9A-Fa-f]{4}){2}) .*\b(REGISTERED|UNREGISTERED|DECEASED)\b`)
	ephoneDNRe    = regexp.MustCompile(`\bprimary_dn:\s*(\d+)`)
	ephoneIPRe    = regexp.MustCompile(`^IP:\s*([0-9A-Fa-f.:]+)`)
	ephoneTotalRe = regexp.MustCompile(`^Max \d+, Registered \d+`)
)

// ParseShowEphoneSummary parses "show ephone summary", keeping the
// router's order. The totals under the phones are required: without
// them the output was cut short, and phones would read as absent.
func ParseShowEphoneSummary(output string) ([]EphoneStatus, error) {
	phones := []EphoneStatus{}
	gotIP := true
	for line := range strings.Lines(output) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "ephone-"):
			m := ephoneHeadRe.FindStringSubmatch(line)
			if m == nil || !gotIP {
				return nil, halfReadShow("show ephone summary", line)
			}
			tag, err := strconv.Atoi(m[1])
			if err != nil {
				return nil, halfReadShow("show ephone summary", line)
			}
			phones = append(phones, EphoneStatus{Tag: tag, MAC: m[2], State: m[3]})
			gotIP = false
		case ephoneTotalRe.MatchString(line):
			if !gotIP {
				return nil, halfReadShow("show ephone summary", line)
			}
			return phones, nil
		case len(phones) == 0:
		case strings.Contains(line, "primary_dn:"):
			m := ephoneDNRe.FindStringSubmatch(line)
			if m == nil {
				// A phone without buttons may print no number.
				continue
			}
			dn, err := strconv.Atoi(m[1])
			if err != nil {
				return nil, halfReadShow("show ephone summary", line)
			}
			phones[len(phones)-1].PrimaryDN = dn
		case strings.HasPrefix(line, "IP:"):
			m := ephoneIPRe.FindStringSubmatch(line)
			if m == nil {
				return nil, halfReadShow("show ephone summary", line)
			}
			if m[1] != "0.0.0.0" {
				phones[len(phones)-1].IP = m[1]
			}
			gotIP = true
		}
	}
	return nil, errors.New("ios: no totals in show ephone summary output")
}
