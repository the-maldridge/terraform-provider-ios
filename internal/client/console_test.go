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

// TestConsoleFailedSessionLogsOut covers what cme00's console did on
// 2026-12-15: syslog messages followed a prompt, which IOS does not draw
// again, so the command waited for its deadline and failed. Closing
// must still log out, though the context is spent and the session dead.
func TestConsoleFailedSessionLogsOut(t *testing.T) {
	events := join(
		[]transcript.Event{w("\r")},
		consoleLogin("cme00#"),
		consoleSetup("cme00#", false),
		[]transcript.Event{
			w("show clock\r"),
			r("show clock\r\n*20:00:00.000 UTC Mon Dec 14 2026\r\ncme00#" +
				"\r\nDec 15 02:57:30.098: %SYS-5-CONFIG_I: Configured from console by admin on console"),
			w(consoleAbandon),
		},
	)
	tr := &transcript.Transcript{
		Header: []transcript.Field{{Key: "transport", Value: TransportSerial}, {Key: "username", Value: "admin"}},
		Events: events,
	}
	// Coalesced: the messages arrive together with the prompt.
	cl := newReplay(tr, transcript.Coalesced, t.Name())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := cl.Open(ctx); err != nil {
		t.Fatalf("Open: %v", err)
	}
	short, cancelShort := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancelShort()
	if _, err := cl.Show(short, "show clock"); err == nil {
		t.Fatal("Show succeeded; console syslog is handled now, so update this test")
	}
	_ = cl.Close(short)
	used(t, cl)
}
