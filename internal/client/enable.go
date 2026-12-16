package client

import (
	"errors"
	"strings"
)

// Enable is what gets a login below privilege 15 to it. Passwords for
// other levels ("enable secret level 7") are not part of it.
type Enable struct {
	// HasSecret is set for an "enable secret", SecretHash is its hash;
	// "" for one of a type that is not in secretHashes.
	HasSecret  bool
	SecretHash string
	// HasPassword is set for an "enable password", which IOS stores
	// readably and ignores once there is a secret.
	HasPassword bool
}

// RunningEnable reads the enable settings. Errors do not quote the line:
// it holds a secret.
func RunningEnable(cfg Lines) (e Enable, err error) {
	secrets, err := cfg.Find("enable secret")
	if err != nil {
		return e, err
	}
	for _, l := range secrets {
		f := l.Fields()[2:]
		switch {
		case len(f) == 2:
			e.HasSecret = true
			if SecretHashType(f[1]) == f[0] {
				e.SecretHash = f[1]
			}
		case len(f) == 4 && f[0] == "level":
		default:
			return e, errors.New("ios: cannot parse the running-config line of the enable secret")
		}
	}
	passwords, err := cfg.Find("enable password")
	if err != nil {
		return e, err
	}
	for _, l := range passwords {
		// A password may be the word "level", but then there is nothing
		// after it.
		if f := l.Fields()[2:]; len(f) < 3 || f[0] != "level" {
			e.HasPassword = true
		}
	}
	return e, nil
}

// BuildEnableConfig returns the configuration that gives the router the
// secret with hash, and with removePassword takes its enable password
// away; "" when there is nothing to change. The secret comes first, so
// that the router is never without both.
func BuildEnableConfig(current Enable, hash string, removePassword bool) string {
	var lines []string
	if current.SecretHash != hash {
		lines = append(lines, "enable secret "+SecretHashType(hash)+" "+hash)
	}
	if removePassword && current.HasPassword {
		lines = append(lines, "no enable password")
	}
	return strings.Join(lines, "\n")
}

// CheckEnableDelete is an error when the provider needs the enable secret
// to configure the router, or might.
func CheckEnableDelete(a Access) error {
	if !a.Enable {
		return nil
	}
	a.Enable = false
	if err := a.Check(); err != nil {
		return errors.New("ios: the provider may need the enable secret to configure the router; nothing was sent: " + err.Error())
	}
	return nil
}
