package client

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// DefaultUserPrivilege is the privilege level of a user whose line has
// none.
const DefaultUserPrivilege = 1

// secretHashes are the forms of "username NAME secret TYPE HASH", by
// TYPE: MD5-crypt, PBKDF2 and scrypt. 15.1 takes only type 5; VERIFY 8
// and 9.
var secretHashes = map[string]*regexp.Regexp{
	"5": regexp.MustCompile(`^\$1\$[./A-Za-z0-9]{1,8}\$[./A-Za-z0-9]{22}$`),
	"8": regexp.MustCompile(`^\$8\$[./A-Za-z0-9]{14}\$[./A-Za-z0-9]{43}$`),
	"9": regexp.MustCompile(`^\$9\$[./A-Za-z0-9]{14}\$[./A-Za-z0-9]{43}$`),
}

// SecretHashType is the type number IOS has for a hash; "" when it is not
// a hash IOS takes.
func SecretHashType(hash string) string {
	for t, re := range secretHashes {
		if re.MatchString(hash) {
			return t
		}
	}
	return ""
}

// User is a local account ("username").
type User struct {
	Name      string
	Privilege int
	// SecretHash is the hash of its secret; "" when it has none, or one
	// of a type that is not in secretHashes.
	SecretHash string
	// HasPassword is set for an account with a "password", which IOS
	// stores readably or in type 7, as good as readable.
	HasPassword bool
}

// UserSettings are what a user should have. A nil privilege and a "" hash
// leave the setting as it is.
type UserSettings struct {
	Privilege  *int
	SecretHash string
}

// RunningUser returns the user called name, or nil when there is none.
// Errors do not quote the line: it holds a secret.
func RunningUser(cfg Lines, name string) (*User, error) {
	l, err := cfg.One("username", name)
	if err != nil || l == nil {
		return nil, err
	}
	u := &User{Name: name, Privilege: DefaultUserPrivilege}
	for f := l.Fields()[2:]; len(f) > 0; {
		switch {
		case f[0] == "privilege" && len(f) > 1:
			if u.Privilege, err = strconv.Atoi(f[1]); err != nil {
				return nil, fmt.Errorf("ios: cannot parse the privilege of username %s", name)
			}
			f = f[2:]
		case (f[0] == "secret" || f[0] == "password") && len(f) > 2:
			if f[0] == "password" {
				// A password may hold spaces; it is the last thing on
				// the line.
				u.HasPassword = true
				return u, nil
			}
			if SecretHashType(f[2]) == f[1] {
				u.SecretHash = f[2]
			}
			f = f[3:]
		case f[0] == "privilege" || f[0] == "secret" || f[0] == "password":
			return nil, fmt.Errorf("ios: cannot parse the running-config line of username %s: it ends after a %q", name, f[0])
		default:
			return nil, fmt.Errorf("ios: username %s has a %q, which is more than this provider supports", name, f[0])
		}
	}
	return u, nil
}

// BuildUserConfig returns the configuration that takes a user from
// current (nil: there is none) to desired; "" when there is nothing to
// change. IOS does not let a user have a password and a secret, and to
// take the password away is to remove the user, so that is an error.
func BuildUserConfig(name string, current *User, desired UserSettings) (string, error) {
	if current == nil {
		if desired.SecretHash == "" {
			return "", fmt.Errorf("ios: there is no user %s, and a new one needs a secret_hash", name)
		}
		privilege := DefaultUserPrivilege
		if desired.Privilege != nil {
			privilege = *desired.Privilege
		}
		return fmt.Sprintf("username %s privilege %d secret %s %s", name, privilege, SecretHashType(desired.SecretHash), desired.SecretHash), nil
	}
	var lines []string
	if desired.SecretHash != "" && desired.SecretHash != current.SecretHash {
		if current.HasPassword {
			return "", fmt.Errorf("ios: user %s has a password, and IOS does not replace one with a secret: leave secret_hash out, or remove the user on the router first", name)
		}
		lines = append(lines, "username "+name+" secret "+SecretHashType(desired.SecretHash)+" "+desired.SecretHash)
	}
	if desired.Privilege != nil && *desired.Privilege != current.Privilege {
		lines = append(lines, fmt.Sprintf("username %s privilege %d", name, *desired.Privilege))
	}
	return strings.Join(lines, "\n"), nil
}

// BuildUserDelete returns the configuration that removes a user; "" for
// nil. SendConfig answers the question IOS asks about it.
func BuildUserDelete(current *User) string {
	if current == nil {
		return ""
	}
	return "no username " + current.Name
}
