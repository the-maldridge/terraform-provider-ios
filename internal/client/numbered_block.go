package client

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// NumberedBlock is a kind of block that holds a list of entries, each a
// line with a key of its own: "voice translation-rule 5" with "rule 1
// /^9/ //".
type NumberedBlock struct {
	// Header starts the block, before its id.
	Header string
	// Item starts a line in it, before the key.
	Item string
	// Unique is set when two keys cannot have the same value, so that a
	// value must leave its old key before another can have it.
	Unique bool
	// NoValue is set when a line is removed by its key alone.
	NoValue bool
}

// The blocks this provider has. A translation profile has a word as its
// key: "translate called 5".
var (
	TranslationRule    = NumberedBlock{Header: "voice translation-rule", Item: "rule", NoValue: true}
	TranslationProfile = NumberedBlock{Header: "voice translation-profile", Item: "translate"}
	CodecClass         = NumberedBlock{Header: "voice class codec", Item: "codec preference", Unique: true}
)

// Running returns the entries of the block called id by their key, or nil
// when there is no such block. Its other lines are not read.
func (b NumberedBlock) Running(cfg Lines, id string) (map[string]string, error) {
	block, err := cfg.One(b.Header, id)
	if err != nil || block == nil {
		return nil, err
	}
	items, err := block.Children.Find(b.Item)
	if err != nil {
		return nil, err
	}
	entries, n := map[string]string{}, len(strings.Fields(b.Item))
	for _, l := range items {
		value := l.After(n + 1)
		if value == "" || entries[l.Fields()[n]] != "" {
			return nil, halfRead(l.Text)
		}
		entries[l.Fields()[n]] = value
	}
	return entries, nil
}

// Build returns the configuration that takes the block called id from
// current (nil: there is none) to desired; "" when there is nothing to
// change.
func (b NumberedBlock) Build(id string, current, desired map[string]string) string {
	var lines []string
	for _, k := range sortedKeys(current) {
		to, keep := desired[k]
		if keep && (to == current[k] || !b.Unique) {
			continue
		}
		line := "no " + b.Item + " " + k
		if !b.NoValue {
			line += " " + current[k]
		}
		lines = append(lines, line)
	}
	for _, k := range sortedKeys(desired) {
		if current[k] != desired[k] {
			lines = append(lines, b.Item+" "+k+" "+desired[k])
		}
	}
	if len(lines) == 0 && current != nil {
		return ""
	}
	return strings.Join(append([]string{b.Header + " " + id}, lines...), "\n")
}

// BuildDelete returns the configuration that removes the block called id;
// "" when there is none. It does not read the entries.
func (b NumberedBlock) BuildDelete(cfg Lines, id string) (string, error) {
	l, err := cfg.One(b.Header, id)
	if err != nil || l == nil {
		return "", err
	}
	return "no " + b.Header + " " + id, nil
}

// sortedKeys puts 2 before 10.
func sortedKeys(m map[string]string) []string {
	return slices.SortedFunc(maps.Keys(m), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	})
}
