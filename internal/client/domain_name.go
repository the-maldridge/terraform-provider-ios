package client

// RunningDomainName returns the router's domain name; "" for none.
func RunningDomainName(cfg Lines) (string, error) {
	found, err := cfg.Find("ip domain name")
	if err != nil {
		return "", err
	}
	name := ""
	for _, l := range found {
		f := l.Fields()
		if len(f) == 6 && f[3] == "vrf" {
			continue
		}
		if len(f) != 4 || name != "" {
			return "", halfRead(l.Text)
		}
		name = f[3]
	}
	return name, nil
}

// BuildDomainNameConfig returns the configuration that takes the domain
// name from current to desired, where "" is none; "" when there is nothing
// to change.
func BuildDomainNameConfig(current, desired string) string {
	if current == desired {
		return ""
	}
	if desired == "" {
		return "no ip domain name"
	}
	return "ip domain name " + desired
}
