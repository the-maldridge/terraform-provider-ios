package client

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// LoggingOff is the Severity of a LogTarget that gets no messages.
const LoggingOff = "off"

// defaultLogSeverity is the severity IOS logs at unless told otherwise,
// and does not print.
const defaultLogSeverity = "debugging"

// defaultLogBuffer is the size of the buffer "logging buffered" gives
// when it names none. VERIFY: from Cisco documentation.
const defaultLogBuffer = 4096

// LogSeverities are the severities besides defaultLogSeverity, the most
// serious first.
var LogSeverities = []string{"emergencies", "alerts", "critical", "errors", "warnings", "notifications", "informational"}

// LogDiscriminator is a filter for messages. Each part is "drops" or
// "includes" and what it looks for, or "".
type LogDiscriminator struct {
	Severity, Facility, Mnemonics, MessageBody string
}

// parts are the parts in the order IOS prints them.
func (d *LogDiscriminator) parts() []struct {
	keyword string
	value   *string
} {
	return []struct {
		keyword string
		value   *string
	}{{"severity", &d.Severity}, {"facility", &d.Facility}, {"mnemonics", &d.Mnemonics}, {"msg-body", &d.MessageBody}}
}

// LogTarget is what a place gets to see of the messages: the ones of a
// severity ("": all) that a discriminator ("": none) lets through.
type LogTarget struct {
	Severity, Discriminator string
}

// LogBuffer is the buffer in memory.
type LogBuffer struct {
	Size int
	LogTarget
}

// LogFiles are the files the buffer is kept in, in bytes.
type LogFiles struct {
	URL            string
	Size, FileSize int
}

// Logging is where the router's messages go. Syslog servers are not part
// of it.
type Logging struct {
	Discriminators map[string]LogDiscriminator
	// Buffered and Persistent are nil when off.
	Buffered         *LogBuffer
	Persistent       *LogFiles
	Console, Monitor LogTarget
}

// Check reports a discriminator that is used but not there.
func (l Logging) Check() error {
	used := []string{l.Console.Discriminator, l.Monitor.Discriminator}
	if l.Buffered != nil {
		used = append(used, l.Buffered.Discriminator)
	}
	for _, name := range used {
		if _, ok := l.Discriminators[name]; name != "" && !ok {
			return fmt.Errorf("ios: there is no discriminator %s among the discriminators of the resource", name)
		}
	}
	for _, t := range []LogTarget{l.Console, l.Monitor} {
		if t.Severity == LoggingOff && t.Discriminator != "" {
			return errors.New("ios: a severity of off does not go with a discriminator")
		}
	}
	return nil
}

func unsupported(l *Line) error {
	return fmt.Errorf("ios: %q has more than this provider supports", l.Text)
}

// readTarget reads what follows "logging buffered", "console" or
// "monitor". size is nil where there is none.
func readTarget(l *Line, size *int) (t LogTarget, err error) {
	for f := l.Fields()[2:]; len(f) > 0; f = f[1:] {
		n, notNumber := strconv.Atoi(f[0])
		switch {
		case f[0] == "discriminator":
			if len(f) == 1 {
				return t, halfRead(l.Text)
			}
			t.Discriminator = f[1]
			f = f[1:]
		case size != nil && notNumber == nil:
			*size = n
		case f[0] == defaultLogSeverity:
		case slices.Contains(LogSeverities, f[0]):
			t.Severity = f[0]
		default:
			return t, unsupported(l)
		}
	}
	return t, nil
}

// RunningLogging returns the logging settings in a running config.
func RunningLogging(cfg Lines) (Logging, error) {
	out := Logging{Discriminators: map[string]LogDiscriminator{}}
	found, err := cfg.Find("logging discriminator")
	if err != nil {
		return out, err
	}
	for _, l := range found {
		f := l.Fields()[2:]
		if len(f) < 4 {
			return out, halfRead(l.Text)
		}
		d := LogDiscriminator{}
		for rest := f[1:]; len(rest) > 0; rest = rest[3:] {
			i := slices.IndexFunc(d.parts(), func(p struct {
				keyword string
				value   *string
			}) bool {
				return p.keyword == rest[0]
			})
			switch {
			case i < 0:
				return out, unsupported(l)
			case len(rest) < 3 || rest[1] != "drops" && rest[1] != "includes":
				return out, halfRead(l.Text)
			}
			*d.parts()[i].value = rest[1] + " " + rest[2]
		}
		out.Discriminators[f[0]] = d
	}

	l, err := cfg.One("logging buffered")
	if err != nil {
		return out, err
	}
	if l != nil {
		b := &LogBuffer{Size: defaultLogBuffer}
		if b.LogTarget, err = readTarget(l, &b.Size); err != nil {
			return out, err
		}
		out.Buffered = b
	}

	if l, err = cfg.One("logging persistent"); err != nil {
		return out, err
	}
	if l != nil {
		f := l.Fields()[2:]
		p := &LogFiles{}
		for ; len(f) > 1; f = f[2:] {
			switch f[0] {
			case "url":
				p.URL = f[1]
			case "size":
				p.Size, err = strconv.Atoi(f[1])
			case "filesize":
				p.FileSize, err = strconv.Atoi(f[1])
			default:
				return out, unsupported(l)
			}
			if err != nil {
				return out, halfRead(l.Text)
			}
		}
		switch {
		case len(f) > 0 && !slices.Contains([]string{"url", "size", "filesize"}, f[0]):
			return out, unsupported(l) // "immediate", "protected"
		case len(f) > 0 || p.URL == "":
			return out, halfRead(l.Text)
		}
		out.Persistent = p
	}

	for _, t := range []struct {
		name string
		into *LogTarget
	}{{"console", &out.Console}, {"monitor", &out.Monitor}} {
		l, err := cfg.One("logging " + t.name)
		if err != nil {
			return out, err
		}
		if l != nil {
			if *t.into, err = readTarget(l, nil); err != nil {
				return out, err
			}
			continue
		}
		if l, err = cfg.One("no logging " + t.name); err != nil {
			return out, err
		}
		if l != nil {
			t.into.Severity = LoggingOff
		}
	}
	return out, nil
}

// targetLines takes "logging NAME" from one target to another; size goes
// before the severity. A line without a discriminator may leave the one
// before it in place, so that is turned off first (VERIFY).
func targetLines(name, size string, from, to LogTarget) []string {
	if to.Severity == LoggingOff {
		return []string{"no logging " + name}
	}
	var lines []string
	if from.Discriminator != "" && to.Discriminator == "" {
		lines = append(lines, "no logging "+name)
	}
	line := "logging " + name
	if to.Discriminator != "" {
		line += " discriminator " + to.Discriminator
	}
	if size != "" {
		line += " " + size
	}
	if to.Severity != "" {
		line += " " + to.Severity
	}
	return append(lines, line)
}

// BuildLoggingConfig returns the configuration that takes the logging
// settings from current to desired; "" when there is nothing to change.
// Discriminators come before what uses them, and go after it.
func BuildLoggingConfig(current, desired Logging) string {
	var lines []string
	for _, name := range slices.Sorted(maps.Keys(desired.Discriminators)) {
		d := desired.Discriminators[name]
		if old, ok := current.Discriminators[name]; ok && old == d {
			continue
		}
		line := "logging discriminator " + name
		for _, p := range d.parts() {
			if *p.value != "" {
				line += " " + p.keyword + " " + *p.value
			}
		}
		lines = append(lines, line)
	}
	// The files are written from the buffer.
	if current.Persistent != nil && desired.Persistent == nil {
		lines = append(lines, "no logging persistent")
	}
	if b := desired.Buffered; b == nil {
		if current.Buffered != nil {
			lines = append(lines, "no logging buffered")
		}
	} else if current.Buffered == nil || *current.Buffered != *b {
		from := LogTarget{}
		if current.Buffered != nil {
			from = current.Buffered.LogTarget
		}
		lines = append(lines, targetLines("buffered", strconv.Itoa(b.Size), from, b.LogTarget)...)
	}
	if p := desired.Persistent; p != nil && (current.Persistent == nil || *current.Persistent != *p) {
		lines = append(lines, fmt.Sprintf("logging persistent url %s size %d filesize %d", p.URL, p.Size, p.FileSize))
	}
	if current.Console != desired.Console {
		lines = append(lines, targetLines("console", "", current.Console, desired.Console)...)
	}
	if current.Monitor != desired.Monitor {
		lines = append(lines, targetLines("monitor", "", current.Monitor, desired.Monitor)...)
	}
	for _, name := range slices.Sorted(maps.Keys(current.Discriminators)) {
		if _, ok := desired.Discriminators[name]; !ok {
			lines = append(lines, "no logging discriminator "+name)
		}
	}
	return strings.Join(lines, "\n")
}
