package client

// DefaultHostname is the name of a router that has none configured,
// and what "no hostname" returns to. VERIFY: from Cisco documentation.
const DefaultHostname = "Router"

// RunningHostname returns the hostname in a running config; "" when
// there is no hostname line.
func RunningHostname(cfg Lines) (string, error) {
	l, err := cfg.One("hostname")
	if err != nil || l == nil {
		return "", err
	}
	if len(l.Fields()) != 2 {
		return "", halfRead(l.Text)
	}
	return l.After(1), nil
}

// BuildHostnameConfig returns the configuration that takes the hostname
// from current to desired; "" when there is nothing to change. A desired
// "" returns it to DefaultHostname.
func BuildHostnameConfig(current, desired string) string {
	if desired == "" {
		if current == "" || current == DefaultHostname {
			return ""
		}
		return "no hostname"
	}
	if current == desired {
		return ""
	}
	return "hostname " + desired
}
