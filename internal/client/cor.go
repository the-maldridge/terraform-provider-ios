package client

import (
	"slices"
	"strings"
)

// Class of restriction: "dial-peer cor custom" declares the names, and a
// "dial-peer cor list" picks from them. A dial peer takes a list with
// "corlist incoming" or "corlist outgoing".

const (
	corCustom = "dial-peer cor custom"
	corList   = "dial-peer cor list"
)

// corBlock returns the values of the keyword lines of a block, and
// whether the block is there.
func corBlock(block *Line, keyword string) ([]string, error) {
	lines, err := block.Children.Find(keyword)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, l := range lines {
		f := l.Fields()
		if len(f) != 2 {
			return nil, halfRead(l.Text)
		}
		out = append(out, f[1])
	}
	slices.Sort(out)
	return out, nil
}

// RunningCorCustom returns the names declared, sorted; nil when there is
// no "dial-peer cor custom".
func RunningCorCustom(cfg Lines) ([]string, error) {
	block, err := cfg.One(corCustom)
	if err != nil || block == nil {
		return nil, err
	}
	return corBlock(block, "name")
}

// RunningCorList returns the members of the list called name, sorted;
// nil when there is no such list, and empty for a list with none.
func RunningCorList(cfg Lines, name string) ([]string, error) {
	block, err := cfg.One(corList, name)
	if err != nil || block == nil {
		return nil, err
	}
	return corBlock(block, "member")
}

// buildCor returns the lines that take the block under header from
// current (nil: it is not there) to desired; "" when there is nothing to
// change.
func buildCor(header, keyword string, current, desired []string) string {
	var lines []string
	for _, v := range current {
		if !slices.Contains(desired, v) {
			lines = append(lines, "no "+keyword+" "+v)
		}
	}
	for _, v := range slices.Sorted(slices.Values(desired)) {
		if !slices.Contains(current, v) {
			lines = append(lines, keyword+" "+v)
		}
	}
	if len(lines) == 0 && current != nil {
		return ""
	}
	return strings.Join(append([]string{header}, lines...), "\n")
}

// BuildCorCustomConfig returns the configuration that declares exactly
// the names in desired.
func BuildCorCustomConfig(current, desired []string) string {
	return buildCor(corCustom, "name", current, desired)
}

// BuildCorListConfig returns the configuration that gives the list
// called name exactly the members in desired.
func BuildCorListConfig(name string, current, desired []string) string {
	return buildCor(corList+" "+name, "member", current, desired)
}

// BuildCorCustomDelete returns the configuration that removes every
// name; "" when there is none.
func BuildCorCustomDelete(current []string) string {
	if current == nil {
		return ""
	}
	return "no " + corCustom
}

// BuildCorListDelete returns the configuration that removes the list
// called name; "" when there is none.
func BuildCorListDelete(name string, current []string) string {
	if current == nil {
		return ""
	}
	return "no " + corList + " " + name
}
