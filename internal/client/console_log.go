package client

import (
	"regexp"
	"strings"
	"sync"

	"github.com/the-maldridge/bowden/term"
	"github.com/the-maldridge/bowden/transport"
)

// IOS prints log messages on the console in the middle of whatever is
// going on there, as recorded from cme00:
//
//	cme00#\r\nDec 15 03:04:41.117: %SYS-5-CONFIG_I: Configured from console by admin on console
//
// There is no line break after one, and the prompt is not drawn again. So
// the prompt is no longer the last line, and the echo of the next command
// is glued to the message. consoleLines takes the messages out, and what
// is left reads as if there had been none.
//
// A message in the middle of a command's output may have the rest of an
// output line glued to it, which is then lost with it. consoleLog
// remembers that, and Show asks again.
//
// The price: output that is itself log messages ("show logging") cannot
// be read on the console. The provider does not.

// consoleLog is what consoleConn and consoleLines share.
type consoleLog struct {
	mu sync.Mutex
	// sent is the last line written, until its echo is seen.
	sent string
	// entered is set when the last thing written is a bare Enter, which
	// IOS answers with a new prompt.
	entered bool
	// interrupted is set when a message came in the middle of output.
	interrupted bool
}

func (l *consoleLog) setSent(p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line, ok := strings.CutSuffix(string(p), consoleNewline)
	if !ok {
		line = ""
	}
	l.sent, l.entered = line, string(p) == consoleNewline
}

// typed returns how much of the line sent has been echoed at the end of
// line, an input line, and whether line is one: a message may come in the
// middle of the echo. l.mu is held.
func (l *consoleLog) typed(line string) (int, bool) {
	for k := len(l.sent) - 1; k > 0; k-- {
		if prompt, ok := strings.CutSuffix(line, l.sent[:k]); ok && inputLine.MatchString(prompt) {
			return k, true
		}
	}
	return 0, inputLine.MatchString(line)
}

// reset forgets interruptions; took reports whether there was one since.
func (l *consoleLog) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.interrupted = false
}

func (l *consoleLog) took() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.interrupted
}

// consoleConn tells log what is written.
type consoleConn struct {
	transport.Conn
	log *consoleLog
}

func (c *consoleConn) Write(p []byte) (int, error) {
	c.log.setSent(p)
	return c.Conn.Write(p)
}

// WriteSecret keeps the secret from the log: it has no echo.
func (c *consoleConn) WriteSecret(p []byte) (int, error) {
	c.log.setSent(nil)
	if sw, ok := c.Conn.(transport.SecretWriter); ok {
		return sw.WriteSecret(p)
	}
	return c.Conn.Write(p)
}

var (
	// A message: an optional sequence number and time stamp, which
	// "service sequence-numbers" and "service timestamps" decide on
	// ("000012: ", "*Dec 15 2026 03:04:41.117 UTC: ", "1d02h: ",
	// "00:00:12: "), then "%FACILITY-SEVERITY-MNEMONIC: ". The "*" and
	// "." say the clock is not set or not in step.
	logStamp   = `(?:[*.]?(?:[0-9]|(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) )[0-9A-Za-z:. ]{0,60}: )?`
	logMessage = regexp.MustCompile(`^` + logStamp + `%[A-Z0-9_]+(?:-[A-Z0-9_]+)*-[0-7]-[A-Z0-9_]+: `)
	// The start of what may become one.
	logStart = regexp.MustCompile(`^(?:[*.]?(?:[0-9][0-9A-Za-z:. ]{0,60}|(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)(?: [0-9A-Za-z:. ]{0,60})?|[JFMASOND][a-z]?)?|` +
		logStamp + `%[A-Z0-9_-]*:?)$`)
	// A line that waits for input, which is where a message leaves the
	// session stuck.
	inputLine = regexp.MustCompile(`^(?:` + userPrompt.String() + `|` + privilegedPrompt.String() + `|` + configPrompt.String() + `|Username:|Password:|.*\[confirm\]|.*\[no\]:|.*\[yes/no\]:)[ \t]*$`)
)

// consoleLines is a Normalizer that takes log messages out of the text
// of another one.
type consoleLines struct {
	in  term.Normalizer
	log *consoleLog
	// held is an input line that has ended: by a message, if one
	// follows, which must leave it the last line, or by the echo of
	// Enter. typed is how much of a command has been echoed on it, blank
	// counts the empty lines after it, and messaged is set once a message
	// has followed.
	held     string
	holding  bool
	typed    int
	blank    int
	messaged bool
	// prompt matches the router's prompt at the end of a line. The echo
	// of a command shows which it is.
	prompt       *regexp.Regexp
	out, pending []byte
}

func newConsoleLines(log *consoleLog) term.Normalizer {
	return &consoleLines{in: term.VTLines(), log: log}
}

// promptParts splits a line that starts with a prompt after the host name.
var promptParts = regexp.MustCompile(`^([^()#>\s]+)(?:\([^()]*\))?[#>]`)

// echoed learns the prompt from a line with the echo of a command.
func (c *consoleLines) echoed(line string) {
	if m := promptParts.FindStringSubmatch(line); m != nil {
		c.prompt = regexp.MustCompile(regexp.QuoteMeta(m[1]) + `(?:\([^()]*\))?[#>][ \t]*$`)
	}
}

// glued returns the prompt at the end of a message, "" if there is none:
// the output was over when the message came, but for its prompt.
func (c *consoleLines) glued(line string) string {
	if c.prompt == nil || !logMessage.MatchString(line) {
		return ""
	}
	return c.prompt.FindString(line)
}

// release lets the held line go. c.log.mu is held.
func (c *consoleLines) release(dst []byte) []byte {
	if c.holding {
		if c.messaged {
			// The line was output after all, and what followed it may
			// have been lost with the message.
			c.log.interrupted = true
		}
		dst = append(dst, c.held...)
		dst = append(dst, strings.Repeat("\n", 1+c.blank)...)
		c.drop()
	}
	return dst
}

// drop forgets the held line.
func (c *consoleLines) drop() {
	c.held, c.holding, c.typed, c.blank, c.messaged = "", false, 0, 0, false
}

// redrawn reports whether line is the held one drawn again after a
// message, as "logging synchronous" does, rather than a new prompt that
// answers an Enter. c.log.mu is held.
func (c *consoleLines) redrawn(line string) bool {
	return c.holding && c.messaged && !c.log.entered && strings.HasPrefix(line, c.held)
}

func (c *consoleLines) Feed(dst, raw []byte) []byte {
	c.out = c.in.Feed(c.out[:0], raw)
	for rest := string(c.out); rest != ""; {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		dst = c.line(dst, line)
	}
	// The line in progress.
	p := c.in.Pending()
	c.log.mu.Lock()
	defer c.log.mu.Unlock()
	if prompt := c.glued(string(p)); prompt != "" && !c.holding {
		c.log.interrupted = true
		p = []byte(prompt)
	}
	if c.holding && len(p) > 0 && !logMessage.Match(p) && !logStart.Match(p) {
		switch {
		case c.redrawn(string(p)):
			c.drop()
		case c.messaged && !c.log.entered && strings.HasPrefix(c.held, string(p)):
			// Perhaps being drawn again.
		case c.log.sent != "" && strings.HasPrefix(c.log.sent[min(c.typed, len(c.log.sent)):], string(p)):
			// Perhaps the echo, on a line of its own.
		default:
			dst = c.release(dst)
		}
	}
	if c.holding {
		p = []byte(c.held)
	}
	c.pending = append(c.pending[:0], p...)
	return dst
}

// line takes a finished line.
func (c *consoleLines) line(dst []byte, line string) []byte {
	c.log.mu.Lock()
	defer c.log.mu.Unlock()
	echo := c.log.sent != "" && strings.HasSuffix(strings.TrimRight(line, " "), c.log.sent[min(c.typed, len(c.log.sent)):])
	if !logMessage.MatchString(line) && !(echo && c.messaged) {
		if echo {
			c.echoed(line)
			c.log.sent = ""
		}
		if c.holding && line == "" {
			c.blank++
			return dst
		}
		if c.redrawn(line) {
			c.drop()
		}
		dst = c.release(dst)
		if n, ok := c.log.typed(line); ok {
			c.held, c.holding, c.typed = line, true, n
			return dst
		}
		return append(append(dst, line...), '\n')
	}
	if echo {
		// The echo of a command, or the rest of it, after the message.
		dst = append(append(append(dst, c.held...), c.log.sent[min(c.typed, len(c.log.sent)):]...), '\n')
		c.echoed(c.held)
		c.log.sent = ""
		c.drop()
		return dst
	}
	if c.holding {
		c.messaged = true
		return dst
	}
	c.log.interrupted = true
	if prompt := c.glued(line); prompt != "" {
		c.held, c.holding = prompt, true
	}
	return dst
}

func (c *consoleLines) Pending() []byte { return c.pending }
