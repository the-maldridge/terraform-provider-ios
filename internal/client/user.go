package client

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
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
	// Password is that password, "" when it is of a type this provider
	// cannot turn back.
	Password string
	// AttributeList is the "aaa attribute list" of the user, or "".
	AttributeList string
}

// UserSettings are what a user should have. A nil privilege and a "" hash
// or password leave the setting as it is.
type UserSettings struct {
	Privilege  *int
	SecretHash string
	Password   string
	// AttributeList: nil leaves it as it is.
	AttributeList *string
}

// RunningUser returns the user called name, or nil when there is none.
// Errors do not quote the line: it holds a secret.
func RunningUser(cfg Lines, name string) (*User, error) {
	// A user may have more than one line: what names an attribute list
	// has one of its own.
	lines, err := cfg.Find("username", name)
	if err != nil || len(lines) == 0 {
		return nil, err
	}
	u := &User{Name: name, Privilege: DefaultUserPrivilege}
	for _, l := range lines {
		f := l.Fields()[2:]
		if len(f) == 4 && slices.Equal(f[:3], []string{"aaa", "attribute", "list"}) {
			u.AttributeList = f[3]
			continue
		}
		if err := u.parse(l, f, 2); err != nil {
			return nil, err
		}
	}
	return u, nil
}

// parse reads what follows "username NAME".
func (u *User) parse(line *Line, f []string, at int) (err error) {
	for len(f) > 0 {
		switch {
		case f[0] == "privilege" && len(f) > 1:
			if u.Privilege, err = strconv.Atoi(f[1]); err != nil {
				return fmt.Errorf("ios: cannot parse the privilege of username %s", u.Name)
			}
			f, at = f[2:], at+2
		case (f[0] == "secret" || f[0] == "password") && len(f) > 2:
			if f[0] == "password" {
				// A password may hold spaces; it is the last thing on
				// the line.
				u.HasPassword = true
				switch value := line.After(at + 2); f[1] {
				case "0":
					u.Password = value
				case "7":
					u.Password = type7(value)
				}
				return nil
			}
			if SecretHashType(f[2]) == f[1] {
				u.SecretHash = f[2]
			}
			f, at = f[3:], at+3
		case f[0] == "privilege" || f[0] == "secret" || f[0] == "password":
			return fmt.Errorf("ios: cannot parse the running-config line of username %s: it ends after a %q", u.Name, f[0])
		default:
			return fmt.Errorf("ios: username %s has a %q, which is more than this provider supports", u.Name, f[0])
		}
	}
	return nil
}

// type7Key is what IOS hides a type 7 password with, as is widely known.
const type7Key = "dsfd;kfoA,.iyewrkldJKDHSUBsgvca69834ncxv9873254k;fg87"

// type7 turns a type 7 password back, which is what
// "service password-encryption" makes of one; "" when s is not one.
func type7(s string) string {
	if len(s) < 4 || len(s)%2 != 0 {
		return ""
	}
	seed, err := strconv.Atoi(s[:2])
	hidden, err2 := hex.DecodeString(s[2:])
	if err != nil || err2 != nil || seed < 0 {
		return ""
	}
	for i := range hidden {
		hidden[i] ^= type7Key[(seed+i)%len(type7Key)]
	}
	return string(hidden)
}

// BuildUserConfig returns the configuration that takes a user from
// current (nil: there is none) to desired; "" when there is nothing to
// change. IOS does not let a user have a password and a secret, and to
// take the password away is to remove the user, so that is an error.
func BuildUserConfig(name string, current *User, desired UserSettings) (string, error) {
	if current == nil {
		if desired.SecretHash == "" && desired.Password == "" {
			return "", fmt.Errorf("ios: there is no user %s, and a new one needs a secret_hash or a password", name)
		}
		privilege := DefaultUserPrivilege
		if desired.Privilege != nil {
			privilege = *desired.Privilege
		}
		out := fmt.Sprintf("username %s privilege %d ", name, privilege)
		if desired.Password != "" {
			out += "password 0 " + desired.Password
		} else {
			out += "secret " + SecretHashType(desired.SecretHash) + " " + desired.SecretHash
		}
		if desired.AttributeList != nil && *desired.AttributeList != "" {
			out += "\nusername " + name + " aaa attribute list " + *desired.AttributeList
		}
		return out, nil
	}
	var lines []string
	if desired.Password != "" && desired.Password != current.Password {
		if current.SecretHash != "" {
			return "", fmt.Errorf("ios: user %s has a secret, and IOS does not replace one with a password: leave password out, or remove the user on the router first", name)
		}
		lines = append(lines, "username "+name+" password 0 "+desired.Password)
	}
	if desired.SecretHash != "" && desired.SecretHash != current.SecretHash {
		if current.HasPassword {
			return "", fmt.Errorf("ios: user %s has a password, and IOS does not replace one with a secret: leave secret_hash out, or remove the user on the router first", name)
		}
		lines = append(lines, "username "+name+" secret "+SecretHashType(desired.SecretHash)+" "+desired.SecretHash)
	}
	if desired.Privilege != nil && *desired.Privilege != current.Privilege {
		lines = append(lines, fmt.Sprintf("username %s privilege %d", name, *desired.Privilege))
	}
	if a := desired.AttributeList; a != nil && *a != current.AttributeList {
		if *a == "" {
			// VERIFY: IOS is known to take "no username NAME ..." for the
			// removal of the whole user.
			return "", fmt.Errorf("ios: user %s has the attribute list %s, which is not removed here, since IOS may remove the whole user with it: set aaa_attribute_list, or remove it on the router", name, current.AttributeList)
		}
		lines = append(lines, "username "+name+" aaa attribute list "+*a)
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
