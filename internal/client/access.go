package client

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Access is what decides whether the provider can log in: how it
// connects, and the part of the configuration that is asked.
type Access struct {
	// Console is set for a provider on the console; otherwise it comes in
	// over SSH, on any of the virtual terminals.
	Console bool
	// Enable is set when the provider has an enable password, and so does
	// not need to land at privilege 15.
	Enable bool
	// User is the provider's account on the router, nil for none.
	User  *User
	AAA   AAA
	Lines []TTYLine
}

// adminPrivilege is the level that may configure the router.
const adminPrivilege = 15

// Check returns why the provider could not log in and configure the
// router, or that it cannot tell. nil means that it can.
func (a Access) Check() error {
	found := false
	for _, l := range a.Lines {
		if a.Console && !l.IsConsole() || !a.Console && !l.IsVTY() {
			continue
		}
		found = true
		if err := a.checkLine(l); err != nil {
			return fmt.Errorf("on line %s: %w", l.Name, err)
		}
	}
	if !found {
		return errors.New("there is no line to come in on")
	}
	return nil
}

func (a Access) checkLine(l TTYLine) error {
	if !a.Console && l.Input != nil && !slices.Contains(l.Input, "ssh") && !slices.Contains(l.Input, "all") {
		return errors.New("SSH is not allowed in")
	}
	if !a.AAA.NewModel {
		// A line takes the higher of its own level and the user's, when
		// it asks for a user.
		level := l.Privilege
		if a.User != nil && l.PlainLogin == "local" {
			level = max(level, a.User.Privilege)
		}
		return a.checkLevel(level)
	}

	methods, ok := a.AAA.Login[l.Login]
	if !ok {
		if l.Login != DefaultList {
			return fmt.Errorf("the login list %s does not exist", l.Login)
		}
		// Without a default list, IOS asks the local users, and nobody on
		// the console.
		methods = []string{"local"}
		if a.Console {
			methods = []string{"none"}
		}
	}
	switch methods[0] {
	case "none":
	case "local", "local-case":
		if a.User == nil {
			return errors.New("the router has no user with the provider's name")
		}
	default:
		return fmt.Errorf("the login list %s starts with %q, and the provider cannot tell whether that lets it in", l.Login, methods[0])
	}

	methods, ok = a.AAA.Exec[l.Exec]
	if a.Console && !a.AAA.Console {
		methods, ok = nil, true
	}
	if !ok && l.Exec != DefaultList {
		return fmt.Errorf("the exec list %s does not exist", l.Exec)
	}
	if len(methods) == 0 {
		// The user's level counts only with exec authorization.
		return a.checkLevel(l.Privilege)
	}
	switch methods[0] {
	case "none", "if-authenticated":
		return a.checkLevel(l.Privilege)
	case "local":
		if a.User == nil {
			return errors.New("the router has no user with the provider's name")
		}
		return a.checkLevel(a.User.Privilege)
	}
	return fmt.Errorf("the exec list %s starts with %q, and the provider cannot tell which privilege that gives it", l.Exec, methods[0])
}

func (a Access) checkLevel(level int) error {
	if level < adminPrivilege && !a.Enable {
		return fmt.Errorf("the provider would get privilege %d, and has no enable_password to get to %d", level, adminPrivilege)
	}
	return nil
}

// CheckChange is an error when the provider can log in as things are, and
// could not after a change. When it cannot tell how things are, it does
// not stand in the way.
func CheckChange(before, after Access) error {
	if before.Check() != nil {
		return nil
	}
	if err := after.Check(); err != nil {
		return fmt.Errorf("ios: this change could lock the provider out: %w; nothing was sent", err)
	}
	return nil
}

// CheckLists is an error when a line names a list that does not exist:
// nobody could log in there.
func CheckLists(a AAA, lines []TTYLine) error {
	if !a.NewModel {
		return nil
	}
	for _, l := range lines {
		if _, ok := a.Login[l.Login]; !ok && l.Login != DefaultList {
			return fmt.Errorf("ios: line %s uses the login list %q, which would not exist; nothing was sent", l.Name, l.Login)
		}
		if _, ok := a.Exec[l.Exec]; !ok && l.Exec != DefaultList {
			return fmt.Errorf("ios: line %s uses the exec list %q, which would not exist; nothing was sent", l.Name, l.Exec)
		}
	}
	return nil
}

// RunningAccess reads how a provider that logs in as user gets in.
func RunningAccess(cfg Lines, user string, console, enable bool) (a Access, err error) {
	a.Console, a.Enable = console, enable
	if a.AAA, err = RunningAAA(cfg); err != nil {
		return a, err
	}
	if a.Lines, err = RunningTTYLines(cfg); err != nil {
		return a, err
	}
	users, err := cfg.Find("username")
	if err != nil {
		return a, err
	}
	for _, l := range users {
		// IOS may not tell capitals from small letters.
		if f := l.Fields(); len(f) > 1 && strings.EqualFold(f[1], user) {
			a.User, err = RunningUser(cfg, f[1])
		}
	}
	return a, err
}

// WithLine is a with one of its lines changed.
func (a Access) WithLine(l TTYLine) Access {
	a.Lines = slices.Clone(a.Lines)
	for i := range a.Lines {
		if a.Lines[i].Name == l.Name {
			a.Lines[i] = l
		}
	}
	return a
}
