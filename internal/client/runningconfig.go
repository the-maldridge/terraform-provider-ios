package client

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Line is one line of a running config, with the lines nested under it.
type Line struct {
	// Text is the line without its indentation or trailing spaces.
	// Spaces inside it are kept: IOS prints "ephone-dn  1" and
	// "button  1:1", and a description may hold any. Compare Fields,
	// not Text.
	Text string
	// Children are the lines of the context this line enters, in order;
	// for a banner, its text.
	Children Lines
}

// Lines are sibling lines: a whole config's root, or one context.
type Lines []*Line

// Fields are the line's words.
func (l *Line) Fields() []string { return strings.Fields(l.Text) }

// After returns the text after the first n words, its inner spaces
// kept: After(1) of "description T1 to  core" is "T1 to  core".
func (l *Line) After(n int) string {
	s := l.Text
	for range n {
		i := strings.IndexFunc(s, unicode.IsSpace)
		if i < 0 {
			return ""
		}
		s = strings.TrimSpace(s[i:])
	}
	return s
}

// Find returns the lines that start with keywords (separated by single
// spaces) and then args, in order, whatever the spacing in the config:
// Find("dial-peer voice", "7830").
//
// A line that breaks off inside keywords ("telephony-serv", "ip
// domain"), or just before args, is an error (see halfRead), not a line
// that does not match. Names, tags and numbers must be given as args:
// they are compared whole, since "ephone-dn  1" is not a broken
// "ephone-dn  19".
func (ls Lines) Find(keywords string, args ...string) (Lines, error) {
	kw := strings.Fields(keywords)
	want := slices.Concat(kw, args)
	var out Lines
	for _, l := range ls {
		f := l.Fields()
		switch {
		case len(f) >= len(want) && slices.Equal(f[:len(want)], want):
			out = append(out, l)
		case cutShort(f, kw):
			return nil, halfRead(l.Text)
		}
	}
	return out, nil
}

// One is Find for a line that appears at most once; nil when absent.
func (ls Lines) One(keywords string, args ...string) (*Line, error) {
	found, err := ls.Find(keywords, args...)
	switch {
	case err != nil:
		return nil, err
	case len(found) == 0:
		return nil, nil
	case len(found) > 1:
		return nil, fmt.Errorf("ios: running config has %d %q lines, want one",
			len(found), strings.Join(append([]string{keywords}, args...), " "))
	}
	return found[0], nil
}

// cutShort reports whether f is keywords broken off: all of f matches,
// and its last word may stop part way. Keywords that are all there
// count too: Find asks only once the line did not match, so its args
// are missing.
func cutShort(f, keywords []string) bool {
	if len(f) == 0 || len(f) > len(keywords) {
		return false
	}
	last := len(f) - 1
	return slices.Equal(f[:last], keywords[:last]) && strings.HasPrefix(keywords[last], f[last])
}

// halfRead is the error for a running-config line that is recognized
// but cannot be read to its end. Skipping such a line would read the
// setting as absent, and the next apply would "fix" it. Add a case to
// the parser's test for each.
func halfRead(line string) error {
	return halfReadShow("running-config", line)
}

// halfReadShow is halfRead for the output of another command.
func halfReadShow(command, line string) error {
	return fmt.Errorf("ios: cannot parse %s line %q", command, line)
}

// ParseRunningConfig reads "show running-config" output into a tree,
// nested as its indentation says. It drops what carries no
// configuration: the lines before the config, blank lines, "!" comments
// (one holds the time of the last change) and the "quit" that closes
// key and certificate data.
//
// It takes every line it does not know: each resource looks up its
// own, and leaves the others alone. Output that stops before the final
// "end" is an error, since whatever is missing would read as absent.
func ParseRunningConfig(output string) (Lines, error) {
	type open struct {
		indent int
		line   *Line
	}
	root := &Line{}
	// stack holds the contexts the next line may belong to, outermost
	// first.
	stack := []open{{-1, root}}

	lines := strings.Split(output, "\n")
	for i := 0; i < len(lines); i++ {
		raw := strings.TrimRightFunc(lines[i], unicode.IsSpace)
		text := strings.TrimLeftFunc(raw, unicode.IsSpace)
		indent := len(raw) - len(text)
		switch {
		case text == "", text[0] == '!', text == "quit" && indent > 0:
			continue
		case raw == "end":
			return root.Children, nil
		case raw == "Building configuration...", strings.HasPrefix(raw, "Current configuration : "):
			continue
		}
		for stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		parent := stack[len(stack)-1].line
		if parent == root && indent > 0 {
			// Nested under nothing: the line above it was lost.
			return nil, halfRead(raw)
		}
		l := &Line{Text: text}
		parent.Children = append(parent.Children, l)
		if indent == 0 && strings.HasPrefix(text, "banner ") {
			n, err := readBanner(l, lines[i:])
			if err != nil {
				return nil, err
			}
			i += n
			continue
		}
		stack = append(stack, open{indent, l})
	}
	return nil, errors.New("ios: the running config stops before its \"end\" line")
}

// readBanner moves a banner's text into l's Children, unindented or
// not, and returns how many lines after the first it took. lines[0] is
// the banner line: "banner motd ^C", then text up to the next "^C",
// which may be on the same line. The text is free: it can hold "!" or
// "end" on a line of its own, which must not be read as config.
//
// VERIFY: cme00 has no banner. IOS prints the delimiter as "^C" however
// the banner was entered.
func readBanner(l *Line, lines []string) (int, error) {
	const delim = "^C"
	head, first, ok := strings.Cut(strings.TrimRight(lines[0], "\r"), delim)
	if !ok {
		return 0, halfRead(l.Text)
	}
	l.Text = strings.TrimSpace(head)
	if text, _, closed := strings.Cut(first, delim); closed {
		l.Children = Lines{{Text: text}}
		return 0, nil
	}
	if first != "" {
		l.Children = append(l.Children, &Line{Text: first})
	}
	for n, line := range lines[1:] {
		text, _, closed := strings.Cut(strings.TrimRight(line, "\r"), delim)
		if !closed || text != "" {
			l.Children = append(l.Children, &Line{Text: text})
		}
		if closed {
			return n + 1, nil
		}
	}
	return 0, fmt.Errorf("ios: the running config stops inside %q", l.Text)
}

// BuildBlockDelete returns the configuration that removes the block
// "keyword tag", such as "ephone-dn 5"; "" when there is none. It does
// not read the block, so one with settings a resource cannot read can
// still be removed.
func BuildBlockDelete(cfg Lines, keyword string, tag int) (string, error) {
	l, err := cfg.One(keyword, strconv.Itoa(tag))
	if err != nil || l == nil {
		return "", err
	}
	return fmt.Sprintf("no %s %d", keyword, tag), nil
}
