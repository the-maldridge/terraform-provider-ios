package client

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/the-maldridge/bowden/transcript"
)

// Every console transcript here is SYNTHETIC, written from Cisco
// documentation (see the console texts in platform.go), until cme00's
// console is recorded.

// ccmd is a console command: written with "\r", echoed with "\r\n".
func ccmd(line, out, prompt string) []transcript.Event {
	return []transcript.Event{w(line + "\r"), r(line + "\r\n" + out + prompt)}
}

// consoleIdle is what a console nobody is logged in to shows, once
// woken.
const consoleIdle = "\r\n\r\n\r\ncme00 con0 is now available\r\n\r\n\r\n\r\n\r\n\r\nPress RETURN to get started.\r\n"

// consoleLogin answers the login prompts, landing at prompt.
func consoleLogin(prompt string) []transcript.Event {
	return []transcript.Event{
		r("\r\n\r\nUser Access Verification\r\n\r\nUsername: "),
		w("admin\r"),
		r("admin\r\nPassword: "),
		secret(),
		r("\r\n\r\n" + prompt),
	}
}

// consoleSetup is the probe of the prompt (in mode prompt), enable if
// needed, and the terminal setup.
func consoleSetup(prompt string, enable bool) []transcript.Event {
	ev := []transcript.Event{w("\r"), r("\r\n" + prompt)}
	if enable {
		ev = append(ev,
			w("enable\r"),
			r("enable\r\nPassword: "),
			secret(),
			r("\r\ncme00#"),
		)
	}
	return append(ev, join(
		ccmd("terminal length 0", "", "cme00#"),
		ccmd("terminal width 511", "", "cme00#"),
	)...)
}

func consoleLogout() []transcript.Event {
	return []transcript.Event{w("exit\r"), r("exit\r\n" + consoleIdle)}
}

// consoleReplay opens a console replay of events under every chunking
// and runs f, or, with wantErr, checks Open fails with it.
func consoleReplay(t *testing.T, events []transcript.Event, wantErr string, f func(t *testing.T, ctx context.Context, cl *Client)) {
	t.Helper()
	for _, ch := range chunkings {
		t.Run(ch.name, func(t *testing.T) {
			tr := &transcript.Transcript{
				Header: []transcript.Field{{Key: "transport", Value: TransportSerial}, {Key: "username", Value: "admin"}},
				Events: events,
			}
			cl := newReplay(tr, ch.c, t.Name())
			cl.cfg.Password = "secret"
			cl.cfg.EnablePassword = "enable-secret"
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := cl.Open(ctx)
			if wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), wantErr) {
					t.Fatalf("Open: %v, want an error containing %q", err, wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			f(t, ctx, cl)
		})
	}
}

func TestConsoleLoginFromIdle(t *testing.T) {
	events := join(
		[]transcript.Event{w("\r"), r(consoleIdle), w("\r")},
		consoleLogin("cme00#"),
		consoleSetup("cme00#", false),
		ccmd("show clock", "*20:00:00.000 UTC Mon Dec 14 2026\r\n", "cme00#"),
		consoleLogout(),
	)
	consoleReplay(t, events, "", func(t *testing.T, ctx context.Context, cl *Client) {
		out, err := cl.Show(ctx, "show clock")
		if err != nil || !strings.Contains(out, "Dec 14 2026") {
			t.Fatalf("Show = %q, %v", out, err)
		}
		closeUsed(t, ctx, cl)
	})
}

func TestConsoleLoginPromptShowing(t *testing.T) {
	// The console was already asking for a username.
	events := join(
		[]transcript.Event{w("\r")},
		consoleLogin("cme00#"),
		consoleSetup("cme00#", false),
		consoleLogout(),
	)
	consoleReplay(t, events, "", closeUsed)
}

func TestConsoleLoginEnables(t *testing.T) {
	events := join(
		[]transcript.Event{w("\r")},
		consoleLogin("cme00>"),
		consoleSetup("cme00>", true),
		consoleLogout(),
	)
	consoleReplay(t, events, "", closeUsed)
}

func TestConsoleLeftInConfig(t *testing.T) {
	// Someone left a session in an interface context: no login, and
	// "end" back to privileged exec.
	events := join(
		[]transcript.Event{w("\r"), r("\r\ncme00(config-if)#")},
		[]transcript.Event{w("\r"), r("\r\ncme00(config-if)#")},
		ccmd("end", "", "cme00#"),
		ccmd("terminal length 0", "", "cme00#"),
		ccmd("terminal width 511", "", "cme00#"),
		consoleLogout(),
	)
	consoleReplay(t, events, "", closeUsed)
}

func TestConsoleLeftInPager(t *testing.T) {
	events := join(
		[]transcript.Event{w("\r"), r(" --More-- "), w("q"), r("\r\ncme00#")},
		consoleSetup("cme00#", false),
		consoleLogout(),
	)
	consoleReplay(t, events, "", closeUsed)
}

func TestConsoleLoginRefused(t *testing.T) {
	events := []transcript.Event{
		w("\r"),
		r("\r\n\r\nUser Access Verification\r\n\r\nUsername: "),
		w("admin\r"),
		r("admin\r\nPassword: "),
		secret(),
		r("\r\n% Login invalid\r\n\r\nUsername: "),
	}
	consoleReplay(t, events, "login was refused", nil)
}

// Log messages as cme00 prints them: see console_log.go. The time stamps
// and the user are made up.
const (
	logA = "\r\nDec 16 08:00:01.117: %SYS-5-CONFIG_I: Configured from console by admin on console"
	logB = "\r\n*Dec 16 08:00:02.401: %LINK-3-UPDOWN: Interface FastEthernet0/1, changed state to up"
)

// consoleSession is a login, events, and a logout.
func consoleSession(events ...[]transcript.Event) []transcript.Event {
	return join([]transcript.Event{w("\r")}, consoleLogin("cme00#"), consoleSetup("cme00#", false), join(events...), consoleLogout())
}

// Messages at the prompt, where cme00 prints them, change nothing.
func TestConsoleLogAtPrompt(t *testing.T) {
	const clock = "08:00:00.000 UTC Wed Dec 16 2026\r\n"
	for name, events := range map[string][]transcript.Event{
		"with the prompt":       join(ccmd("show clock", clock, "cme00#"+logA+logB)),
		"after the prompt":      join(ccmd("show clock", clock, "cme00#"), []transcript.Event{r(logA), r(logB)}),
		"after a blank line":    join(ccmd("show clock", clock, "cme00#\r\n"+logA)),
		"ended by a line break": join(ccmd("show clock", clock, "cme00#"+logA+"\r\n")),
		"prompt drawn again":    join(ccmd("show clock", clock, "cme00#"+logA+"\r\ncme00#")),
	} {
		t.Run(name, func(t *testing.T) {
			// The next command is echoed right after the message.
			events := consoleSession(events, ccmd("show clock", clock, "cme00#"), ccmd("", "", "cme00#"+logB), ccmd("show clock", clock, "cme00#"))
			consoleReplay(t, events, "", func(t *testing.T, ctx context.Context, cl *Client) {
				for i := range 3 {
					if i == 2 {
						if p, err := cl.Prompt(ctx); err != nil || p != "cme00#" {
							t.Fatalf("Prompt = %q, %v", p, err)
						}
					}
					if out, err := cl.Show(ctx, "show clock"); err != nil || strings.TrimSpace(out) != strings.TrimSpace(clock) {
						t.Fatalf("Show %d = %q, %v", i, out, err)
					}
				}
				closeUsed(t, ctx, cl)
			})
		})
	}
}

// A message in the middle of a command's echo.
func TestConsoleLogInEcho(t *testing.T) {
	const clock = "08:00:00.000 UTC Wed Dec 16 2026\r\n"
	events := consoleSession([]transcript.Event{
		w("show clock\r"), r("sho" + logA + logB + "w clock\r\n" + clock + "cme00#"),
	})
	consoleReplay(t, events, "", func(t *testing.T, ctx context.Context, cl *Client) {
		if out, err := cl.Show(ctx, "show clock"); err != nil || strings.TrimSpace(out) != strings.TrimSpace(clock) {
			t.Fatalf("Show = %q, %v", out, err)
		}
		closeUsed(t, ctx, cl)
	})
}

// Wherever a message lands in a command's echo, output and prompt, Show
// returns the output as it is, or an error, but never anything else.
func TestConsoleLogAnywhere(t *testing.T) {
	// One line of output looks like a prompt.
	const config = "!\r\nhostname cme00\r\nbanner#\r\nephone-dn  1\r\n number 7800\r\nend\r\n\r\n"
	for _, chunking := range chunkings {
		config := config
		if chunking.c == transcript.Bytewise {
			// A line that looks like a prompt ends the output when it
			// is the last to have arrived, messages or not.
			config = strings.Replace(config, "banner#", "banner", 1)
		}
		t.Run(chunking.name, func(t *testing.T) { consoleLogAnywhere(t, chunking.c, config) })
	}
}

func consoleLogAnywhere(t *testing.T, chunking transcript.Chunking, config string) {
	const echo = "show running-config\r\n"
	whole := echo + config + "cme00#"
	want := strings.ReplaceAll(config, "\r\n", "\n")
	for at := range len(whole) + 1 {
		for _, nl := range []string{"", "\r\n"} {
			tr := &transcript.Transcript{
				Header: []transcript.Field{{Key: "transport", Value: TransportSerial}, {Key: "username", Value: "admin"}},
				Events: join([]transcript.Event{w("\r")}, consoleLogin("cme00#"), consoleSetup("cme00#", false),
					[]transcript.Event{w("show running-config\r"), r(whole[:at] + logA + nl + whole[at:])},
					ccmd("show running-config", config, "cme00#")),
			}
			cl := newReplay(tr, chunking, t.Name())
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := cl.Open(ctx); err != nil {
				t.Fatalf("Open: %v", err)
			}
			// Only a prompt broken in two is beyond help.
			inPrompt := at > len(echo+config) && at < len(whole)
			wait := 5 * time.Second
			if inPrompt {
				wait = 50 * time.Millisecond
			}
			short, cancelShort := context.WithTimeout(ctx, wait)
			out, err := cl.Show(short, "show running-config")
			if err == nil && out != want || err != nil && !inPrompt {
				t.Errorf("a message after %q, then %q: Show = %q, %v", whole[:at], nl, out, err)
			}
			cancelShort()
			_ = cl.conn.Close()
			cancel()
		}
	}
}

// Leaving configuration mode is what logs a message, every time.
func TestConsoleLogDuringConfig(t *testing.T) {
	const enter = "Enter configuration commands, one per line.  End with CNTL/Z.\r\n"
	events := consoleSession(
		ccmd("configure terminal", enter, "cme00(config)#"+logB),
		ccmd("interface FastEthernet0/1", "", "cme00(config-if)#"),
		ccmd("description lab", "", "cme00(config-if)#"+logB),
		ccmd("end", "", "cme00#"+logA),
		ccmd("show running-config", "!\r\nhostname cme00\r\nend\r\n\r\n", "cme00#"+logA),
	)
	consoleReplay(t, events, "", func(t *testing.T, ctx context.Context, cl *Client) {
		if said, err := cl.SendConfig(ctx, "interface FastEthernet0/1\ndescription lab"); err != nil || said != "" {
			t.Fatalf("SendConfig = %q, %v", said, err)
		}
		out, err := cl.Show(ctx, "show running-config")
		if err != nil || strings.Contains(out, "%") || !strings.Contains(out, "hostname cme00") {
			t.Fatalf("Show = %q, %v", out, err)
		}
		closeUsed(t, ctx, cl)
	})
}

func TestConsoleLogAtLogin(t *testing.T) {
	events := join(
		[]transcript.Event{
			w("\r"), r("\r\n\r\nUser Access Verification\r\n\r\nUsername: " + logB),
			w("admin\r"), r("admin\r\nPassword: " + logB), secret(), r("\r\n\r\ncme00#" + logB),
		},
		consoleSetup("cme00#", false), consoleLogout(),
	)
	consoleReplay(t, events, "", closeUsed)
}

// A message in the middle of output may take part of a line with it, so
// the command is sent again.
func TestConsoleLogInOutput(t *testing.T) {
	const config = "!\r\nhostname cme00\r\nephone-dn  1\r\n number 7800\r\nend\r\n\r\n"
	broken := strings.Replace(config, "\r\nephone-dn  1\r\n", "\r\nephone"+logA+"-dn  1\r\n", 1)
	lineEnd := strings.Replace(config, "\r\nephone-dn", "\r\n"+logA+"\r\nephone-dn", 1)
	for name, bad := range map[string]string{"in a line": broken, "between lines": lineEnd} {
		t.Run(name, func(t *testing.T) {
			events := consoleSession(ccmd("show running-config", bad, "cme00#"), ccmd("show running-config", config, "cme00#"))
			consoleReplay(t, events, "", func(t *testing.T, ctx context.Context, cl *Client) {
				out, err := cl.Show(ctx, "show running-config")
				if err != nil || !strings.Contains(out, "\nephone-dn  1\n number 7800\n") {
					t.Fatalf("Show = %q, %v", out, err)
				}
				closeUsed(t, ctx, cl)
			})
		})
	}
	var all [][]transcript.Event
	for range consoleShowTries {
		all = append(all, ccmd("show running-config", broken, "cme00#"))
	}
	consoleReplay(t, consoleSession(all...), "", func(t *testing.T, ctx context.Context, cl *Client) {
		_, err := cl.Show(ctx, "show running-config")
		wantErr(t, "always interrupted", err, "in the middle of")
		closeUsed(t, ctx, cl)
	})
}

func TestLogMessage(t *testing.T) {
	for _, m := range []string{
		"Dec 15 03:04:41.117: %SYS-5-CONFIG_I: Configured", "*Mar  1 00:00:12.123: %LINK-3-UPDOWN: x", ".Dec 15 2026 03:04:41.117 UTC: %SYS-5-CONFIG_I: x",
		"%SYS-5-CONFIG_I: x", "000012: Dec 15 03:04:41: %SYS-5-CONFIG_I: x", "00:00:12: %SYS-5-CONFIG_I: x", "1d02h: %C2800-SLOT-3-ERR: x",
	} {
		if !logMessage.MatchString(m) {
			t.Errorf("%q is not taken for a message", m)
		}
		head := logMessage.FindString(m)
		for i := 1; i < len(head); i++ {
			if !logStart.MatchString(head[:i]) {
				t.Errorf("%q could not become %q", head[:i], m)
			}
		}
	}
	for _, l := range []string{
		"", "cme00#", "03:04:43.018 UTC Tue Dec 15 2026", "% Invalid input detected at '^' marker.", "logging discriminator A mnemonics drops %SYS-5-CONFIG_I: x",
		" description %SYS-5-CONFIG_I: x", "Dec 15: 100%", "%SYS-9-X: x",
	} {
		if logMessage.MatchString(l) {
			t.Errorf("%q is taken for a message", l)
		}
	}
	for _, p := range []string{"cme00#", "2811#", "Dec15#", "may#", "cme00(config)#", "Username: ", "Password: ", " number 1"} {
		if logStart.MatchString(p) {
			t.Errorf("%q could become a message", p)
		}
	}
}

// A console whose session has failed must still be logged out, though the
// context is spent and the session dead.
func TestConsoleFailedSessionLogsOut(t *testing.T) {
	events := join(
		[]transcript.Event{w("\r")},
		consoleLogin("cme00#"),
		consoleSetup("cme00#", false),
		[]transcript.Event{
			w("show clock\r"),
			r("show clock\r\n*20:00:00.000 UTC Mon Dec 14 2026\r\ncme00#" + logA + "\r\n-Traceback= 0x400 0x404"),
			w(consoleAbandon),
		},
	)
	failedConsole(t, events, func(ctx context.Context, cl *Client) {
		if err := cl.Open(ctx); err != nil {
			t.Fatalf("Open: %v", err)
		}
		short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		if _, err := cl.Show(short, "show clock"); err == nil {
			t.Fatal("Show succeeded without a prompt")
		}
	})
}

// So must one that fails between the login and the end of Open, but not
// one that never got in: "exit" would be a username there.
func TestConsoleFailedOpen(t *testing.T) {
	open := func(ctx context.Context, cl *Client) {
		short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		if err := cl.Open(short); err == nil {
			t.Fatal("Open succeeded")
		}
	}
	in := join([]transcript.Event{w("\r")}, consoleLogin("cme00#"))
	failedConsole(t, join(in, []transcript.Event{w("\r"), r("\r\nstuck"), w(consoleAbandon)}), open)
	// A refused enable, at the ">" prompt.
	failedConsole(t, join([]transcript.Event{w("\r")}, consoleLogin("cme00>"), []transcript.Event{
		w("\r"), r("\r\ncme00>"), w("enable\r"), r("enable\r\nPassword: "), secret(), r("\r\n% Bad secrets\r\n\r\ncme00>"), w(consoleAbandon),
	}), open)
	failedConsole(t, []transcript.Event{w("\r"), r("\r\nrommon 1 >")}, open)
}

// failedConsole runs f, which leaves a failed session, and checks that
// closing it uses up events.
func failedConsole(t *testing.T, events []transcript.Event, f func(context.Context, *Client)) {
	t.Helper()
	tr := &transcript.Transcript{
		Header: []transcript.Field{{Key: "transport", Value: TransportSerial}, {Key: "username", Value: "admin"}},
		Events: events,
	}
	cl := newReplay(tr, transcript.Coalesced, t.Name())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	f(ctx, cl)
	_ = cl.Close(ctx)
	used(t, cl)
}

func TestConsoleLimit(t *testing.T) {
	for transport, want := range map[string]bool{TransportSerial: true, TransportSSH: false} {
		cl := &Client{cfg: Config{Transport: transport}}
		ctx, cancel := cl.limit(context.Background(), time.Minute)
		defer cancel()
		if _, got := ctx.Deadline(); got != want {
			t.Errorf("%s: deadline %v", transport, got)
		}
	}
}
