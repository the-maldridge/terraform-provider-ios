package client

import (
	"strconv"
	"strings"
)

// What SSH does when the configuration does not say. VERIFY: from Cisco
// documentation; cme00 has both set.
const (
	DefaultSSHTimeout = 120
	DefaultSSHRetries = 3
)

// ManagementServices are the ways to manage the router over the network.
// In a desired one, nil leaves the setting as it is.
type ManagementServices struct {
	// SSHVersion is nil for a router that takes 1 and 2.
	SSHVersion *int
	// NoSSHVersion, in a desired one, removes "ip ssh version".
	NoSSHVersion bool
	// SSHTimeout is in seconds, and is for logging in only.
	SSHTimeout, SSHRetries *int
	SCP, HTTP, HTTPS       *bool
	// RSAKeyPair names the key SSH uses; "" is for IOS to pick one. A
	// nil one, in a desired value, leaves it.
	RSAKeyPair *string
}

// rsaKeyPairLine ties SSH to one RSA key.
const rsaKeyPairLine = "ip ssh rsa keypair-name"

// RunningManagementServices returns the settings; only SSHVersion may be
// nil.
func RunningManagementServices(cfg Lines) (ManagementServices, error) {
	timeout, retries := DefaultSSHTimeout, DefaultSSHRetries
	m := ManagementServices{SSHTimeout: &timeout, SSHRetries: &retries}
	for _, s := range []struct {
		keywords string
		value    **int
	}{{"ip ssh version", &m.SSHVersion}, {"ip ssh time-out", &m.SSHTimeout}, {"ip ssh authentication-retries", &m.SSHRetries}} {
		l, err := cfg.One(s.keywords)
		if err != nil {
			return m, err
		}
		if l == nil {
			continue
		}
		n, err := strconv.Atoi(l.After(3))
		if err != nil {
			return m, halfRead(l.Text)
		}
		*s.value = &n
	}
	for _, s := range []struct {
		line  string
		value **bool
	}{{"ip scp server enable", &m.SCP}, {"ip http server", &m.HTTP}, {"ip http secure-server", &m.HTTPS}} {
		// A service that is off has a "no" line, or none at all.
		l, err := cfg.One(s.line)
		if err != nil {
			return m, err
		}
		on := l != nil
		*s.value = &on
	}
	pair := ""
	l, err := cfg.One(rsaKeyPairLine)
	if err != nil {
		return m, err
	}
	if l != nil {
		if pair = l.After(4); pair == "" {
			return m, halfRead(l.Text)
		}
	}
	m.RSAKeyPair = &pair
	return m, nil
}

// BuildManagementServicesConfig returns the configuration that takes the
// settings from current to desired; "" when there is nothing to change.
// Nothing it returns turns SSH off.
func BuildManagementServicesConfig(current, desired ManagementServices) string {
	var lines []string
	number := func(line string, from, to *int, def int) {
		if to != nil && (from == nil || *from != *to) {
			lines = append(lines, orNo(*to == def, line, strconv.Itoa(*to)))
		}
	}
	if to := desired.RSAKeyPair; to != nil && (current.RSAKeyPair == nil && *to != "" || current.RSAKeyPair != nil && *current.RSAKeyPair != *to) {
		if *to == "" {
			lines = append(lines, "no "+rsaKeyPairLine)
		} else {
			lines = append(lines, rsaKeyPairLine+" "+*to)
		}
	}
	number("ip ssh version", current.SSHVersion, desired.SSHVersion, 0)
	if desired.NoSSHVersion && current.SSHVersion != nil {
		lines = append(lines, "no ip ssh version")
	}
	number("ip ssh time-out", current.SSHTimeout, desired.SSHTimeout, DefaultSSHTimeout)
	number("ip ssh authentication-retries", current.SSHRetries, desired.SSHRetries, DefaultSSHRetries)
	service := func(line string, from, to *bool) {
		if to == nil || from != nil && *from == *to {
			return
		}
		if !*to {
			line = "no " + line
		}
		lines = append(lines, line)
	}
	service("ip scp server enable", current.SCP, desired.SCP)
	service("ip http server", current.HTTP, desired.HTTP)
	service("ip http secure-server", current.HTTPS, desired.HTTPS)
	return strings.Join(lines, "\n")
}

// BuildManagementServicesDelete returns the configuration that removes
// the settings; "" when the router has none. It does not turn SSH off.
func BuildManagementServicesDelete(current ManagementServices) string {
	var lines []string
	for _, s := range []struct {
		set  bool
		line string
	}{
		{current.SSHVersion != nil, "ip ssh version"},
		{*current.SSHTimeout != DefaultSSHTimeout, "ip ssh time-out"},
		{*current.SSHRetries != DefaultSSHRetries, "ip ssh authentication-retries"},
		{*current.SCP, "ip scp server enable"},
		{*current.HTTP, "ip http server"},
		{*current.HTTPS, "ip http secure-server"},
		{current.RSAKeyPair != nil && *current.RSAKeyPair != "", rsaKeyPairLine},
	} {
		if s.set {
			lines = append(lines, "no "+s.line)
		}
	}
	return strings.Join(lines, "\n")
}
