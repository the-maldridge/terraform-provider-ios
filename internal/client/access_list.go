package client

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The types of access list.
const (
	StandardList = "standard"
	ExtendedList = "extended"
)

// AccessList is an IPv4 access list: a numbered one of "access-list"
// lines, or a named one of "ip access-list".
type AccessList struct {
	// Name is the number or the name.
	Name string
	// Type is StandardList or ExtendedList; a number says which.
	Type string
	// Entries are the lines, as IOS prints them after the number, or
	// inside the named list: "permit 192.0.2.0 0.0.0.255".
	Entries []string
}

// Numbered reports whether name is the number of a list.
func Numbered(name string) bool {
	_, err := strconv.Atoi(name)
	return err == nil
}

// NumberedListType is the type of the list numbered name.
func NumberedListType(name string) (string, error) {
	n, err := strconv.Atoi(name)
	switch {
	case err == nil && (n >= 1 && n <= 99 || n >= 1300 && n <= 1999):
		return StandardList, nil
	case err == nil && (n >= 100 && n <= 199 || n >= 2000 && n <= 2699):
		return ExtendedList, nil
	}
	return "", fmt.Errorf("ios: %q is not the number of an IPv4 access list", name)
}

// entry is an entry as AccessList holds it. IOS pads some, "deny   any",
// so the spaces between words do not count, except in a remark's text.
func entry(s string) string {
	f := strings.Fields(s)
	if len(f) > 0 && f[0] == "remark" {
		return s
	}
	return strings.Join(f, " ")
}

// RunningAccessList returns the list called name, or nil when there is
// none.
func RunningAccessList(cfg Lines, name string) (*AccessList, error) {
	if Numbered(name) {
		found, err := cfg.Find("access-list", name)
		if err != nil || len(found) == 0 {
			return nil, err
		}
		kind, err := NumberedListType(name)
		if err != nil {
			return nil, err
		}
		a := &AccessList{Name: name, Type: kind}
		for _, l := range found {
			e := l.After(2)
			if e == "" {
				return nil, halfRead(l.Text)
			}
			a.Entries = append(a.Entries, entry(e))
		}
		return a, nil
	}
	var out *AccessList
	for _, kind := range []string{StandardList, ExtendedList} {
		block, err := cfg.One("ip access-list "+kind, name)
		if err != nil {
			return nil, err
		}
		if block == nil {
			continue
		}
		out = &AccessList{Name: name, Type: kind, Entries: []string{}}
		for _, l := range block.Children {
			e := l.Text
			// Some releases print the sequence number.
			if f := l.Fields(); Numbered(f[0]) {
				e = l.After(1)
			}
			if e == "" {
				return nil, halfRead(l.Text)
			}
			out.Entries = append(out.Entries, entry(e))
		}
	}
	return out, nil
}

// filters returns the headers of the interfaces and lines that let
// traffic in or out by the list called name.
func filters(cfg Lines, name string) ([]string, error) {
	var out []string
	for _, c := range []struct{ context, keyword string }{{"interface", "ip access-group"}, {"line", "access-class"}} {
		blocks, err := cfg.Find(c.context)
		if err != nil {
			return nil, err
		}
		for _, b := range blocks {
			used, err := b.Children.Find(c.keyword, name)
			if err != nil {
				return nil, err
			}
			if len(used) > 0 {
				out = append(out, strings.Join(b.Fields(), " "))
			}
		}
	}
	return out, nil
}

// lines is the configuration that adds entries to the list.
func (a AccessList) lines(entries []string) []string {
	var out []string
	if !Numbered(a.Name) {
		out = append(out, "ip access-list "+a.Type+" "+a.Name)
		return append(out, entries...)
	}
	for _, e := range entries {
		out = append(out, "access-list "+a.Name+" "+e)
	}
	return out
}

func (a AccessList) removal() string {
	if Numbered(a.Name) {
		return "no access-list " + a.Name
	}
	return "no ip access-list " + a.Type + " " + a.Name
}

// BuildAccessListConfig returns the configuration that takes a list from
// what cfg has to desired; "" when there is nothing to change.
//
// Entries are added at the end. Any other change removes the list and
// makes it again. A list that filters an interface or a line may be what
// lets the provider in, and a list half written denies all it does not
// yet permit, so such a list is only ever added to.
func BuildAccessListConfig(cfg Lines, desired AccessList) (string, error) {
	current, err := RunningAccessList(cfg, desired.Name)
	if err != nil {
		return "", err
	}
	if current != nil && current.Type == desired.Type && slices.Equal(current.Entries, desired.Entries) {
		return "", nil
	}
	appends := current != nil && current.Type == desired.Type && len(current.Entries) > 0 &&
		len(desired.Entries) > len(current.Entries) && slices.Equal(current.Entries, desired.Entries[:len(current.Entries)])
	if appends {
		return strings.Join(desired.lines(desired.Entries[len(current.Entries):]), "\n"), nil
	}
	used, err := filters(cfg, desired.Name)
	if err != nil {
		return "", err
	}
	if len(used) > 0 {
		return "", fmt.Errorf("ios: access list %s filters %s: only entries added at its end are safe, so take it off there first", desired.Name, strings.Join(used, ", "))
	}
	var lines []string
	if current != nil {
		lines = append(lines, current.removal())
	}
	return strings.Join(append(lines, desired.lines(desired.Entries)...), "\n"), nil
}

// BuildAccessListDelete returns the configuration that removes the list;
// "" when there is none.
func BuildAccessListDelete(cfg Lines, name string) (string, error) {
	current, err := RunningAccessList(cfg, name)
	if err != nil || current == nil {
		return "", err
	}
	used, err := filters(cfg, name)
	if err != nil {
		return "", err
	}
	if len(used) > 0 {
		return "", fmt.Errorf("ios: access list %s filters %s; take it off there first", name, strings.Join(used, ", "))
	}
	return current.removal(), nil
}
