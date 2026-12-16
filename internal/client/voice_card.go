package client

import (
	"slices"
	"strings"
)

// negate returns the line that undoes a line.
func negate(line string) string {
	if rest, ok := strings.CutPrefix(line, "no "); ok {
		return rest
	}
	return "no " + line
}

// lineChanges returns what takes one set of lines to another: first the
// ones that undo what is not wanted, then the new ones.
func lineChanges(current, desired []string) []string {
	var lines []string
	for _, l := range slices.Sorted(slices.Values(current)) {
		// A wanted line that is the opposite of this one replaces it.
		if !slices.Contains(desired, l) && !slices.Contains(desired, negate(l)) {
			lines = append(lines, negate(l))
		}
	}
	for _, l := range slices.Sorted(slices.Values(desired)) {
		if !slices.Contains(current, l) {
			lines = append(lines, l)
		}
	}
	return lines
}

// blockLines are the lines of a context that enters no further one, with
// single spaces.
func blockLines(block *Line) ([]string, error) {
	out := []string{}
	for _, l := range block.Children {
		if len(l.Children) > 0 {
			return nil, halfRead(l.Text)
		}
		out = append(out, strings.Join(l.Fields(), " "))
	}
	return out, nil
}

// RunningVoiceCard returns the lines of "voice-card slot"; nil when the
// router has no such card, and empty for one with no settings.
func RunningVoiceCard(cfg Lines, slot string) ([]string, error) {
	block, err := cfg.One("voice-card", slot)
	if err != nil || block == nil {
		return nil, err
	}
	return blockLines(block)
}

// BuildVoiceCardConfig returns the configuration that takes the lines of
// a voice card from current to desired; "" when there is nothing to
// change.
func BuildVoiceCardConfig(slot string, current, desired []string) string {
	lines := lineChanges(current, desired)
	if len(lines) == 0 {
		return ""
	}
	return "voice-card " + slot + "\n" + strings.Join(lines, "\n")
}
