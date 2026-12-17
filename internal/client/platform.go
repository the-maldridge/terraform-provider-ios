package client

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/the-maldridge/bowden"
	"github.com/the-maldridge/bowden/channel"
	"github.com/the-maldridge/bowden/term"
	"github.com/the-maldridge/bowden/transport"
)

// The prompts, the terminal setup, the console login and the first
// three failure strings are as recorded from cme00, a Cisco 2811 on IOS
// 15.1(4)M12a (fixtures/ios_cme00). What cme00 does not show (it never
// asks for an enable password) is from Cisco documentation and common
// IOS behaviour, and marked VERIFY.

// Modes of an IOS session.
const (
	// ModeUser is user exec ("rtr1>"), where a login below privilege
	// level 15 lands.
	ModeUser = "user_exec"
	// ModePrivileged is privileged exec ("rtr1#").
	ModePrivileged = "privileged_exec"
	// ModeConfig is configuration mode and every context under it:
	// "rtr1(config)#", "rtr1(config-if)#", "rtr1(config-router)#",
	// "rtr1(config-ext-nacl)#", and the contexts whose name does not
	// start with "config", such as "rtr1(ca-trustpoint)#" and
	// "rtr1(dhcp-config)#".
	ModeConfig = "configuration"
)

// Prompts. IOS prints the hostname followed by ">" or "#", with no
// trailing space, and puts the configuration context in parentheses
// before the "#". A hostname is letters, digits and hyphens (dots are
// taken too, and the prompt shows only the part before the first one),
// so it holds no space, "(" or ")": the privileged prompt cannot match
// a configuration prompt, and an output line with a space in it is
// never taken for a prompt. Cisco documents that a long hostname is cut
// short in them, which can leave a hyphen at the end, so only the first
// character must not be one (VERIFY how long is long).
var (
	userPrompt       = regexp.MustCompile(`\w[\w.\-]{0,62}>`)
	privilegedPrompt = regexp.MustCompile(`\w[\w.\-]{0,62}#`)
	configPrompt     = regexp.MustCompile(`\w[\w.\-]{0,62}\([\w.\-/]{1,63}\)#`)
)

// failures are the substrings that mean the router rejected a command.
// IOS starts its complaints with "% " (with the space; syslog messages
// such as "%SYS-5-CONFIG_I" have none) but also uses that prefix for
// warnings and notes that change nothing, so only known rejections are
// listed. "% Invalid input", "% Incomplete
// command." and "% Ambiguous command" were recorded; VERIFY the rest.
var failures = []string{
	// "% Invalid input detected at '^' marker.", and argument errors
	// such as "% Invalid IP address" or "% Invalid interface type".
	"% Invalid ",
	"% Incomplete command.",
	// "% Ambiguous command:  \"sh\"".
	"% Ambiguous command",
	// User exec takes an unknown word for a host to telnet to:
	// "% Unknown command or computer name, or unable to find computer
	// address". IOS XE says "% Unrecognized command".
	"% Unknown command",
	"% Unrecognized command",
	// "enable" with a wrong password, three times: "% Bad secrets" (an
	// enable secret) or "% Bad passwords" (an enable password).
	"% Bad secrets",
	"% Bad passwords",
	// "enable" over a VTY when the router has no enable password or
	// secret at all: it refuses rather than letting the user through.
	"% No password set",
	"% Access denied",
	// "dn 43 exceeds max-dn 42", without a "%", to "ephone-dn 43". The
	// session stays at "(config)#", where the lines meant for the
	// ephone-dn must not be sent.
	" exceeds max-dn ",
	// "isdn incoming-voice voice" on a D channel with "isdn integrate
	// calltype all": "% ERROR: Input CLI is NOT accepted due to the
	// interface being" "% currently in integrated service mode."
	// Recorded on a 3825, IOS 15.0(1)M4.
	"% ERROR: Input CLI is NOT accepted",
}

// enablePasswordPrompt is what "enable" asks when the router has an
// enable secret or password: "Password: ". VERIFY.
var enablePasswordPrompt = channel.Contains(`Password:`)

// platform describes IOS: a login lands at ">" or, for a privilege 15
// user, "#"; "enable" reaches "#"; "configure terminal" and "end" enter
// and leave configuration mode.
//
// enablePassword answers the prompt "enable" shows; it may be empty.
func platform(enablePassword string) *bowden.Platform {
	return &bowden.Platform{
		Name: "cisco_ios",
		Modes: []bowden.Mode{
			{Name: ModeUser, Prompt: userPrompt},
			{Name: ModePrivileged, Prompt: privilegedPrompt},
			{Name: ModeConfig, Prompt: configPrompt},
		},
		Transitions: []bowden.Transition{
			{
				From: ModeUser, To: ModePrivileged,
				Send: []string{"enable"},
				// Not Once: IOS asks again after a wrong password, three
				// times in all, then says "% Bad secrets" and returns to
				// ">". A step that fired once would leave the second
				// "Password:" unanswered, and the session would wait
				// for a prompt that never comes; Terraform's requests
				// carry no deadline. Answering every time ends the
				// exchange in the failure instead.
				Steps: []channel.Step{{
					Name:   "enable password",
					When:   enablePasswordPrompt,
					Send:   enablePassword,
					Secret: true,
				}},
			},
			// IOS answers with "Enter configuration commands, one per
			// line.  End with CNTL/Z." before the first config prompt.
			{From: ModePrivileged, To: ModeConfig, Send: []string{"configure terminal"}},
			{From: ModeConfig, To: ModePrivileged, Send: []string{"end"}},
		},
		Failures:   failures,
		Normalizer: term.VTLines,
		OnOpen:     onOpen,
		OnClose:    onClose,
	}
}

// onOpen finds the first prompt (after any banner), gets to privileged
// exec, and turns the pager and line wrapping off for this session
// only; neither command changes the configuration.
func onOpen(ctx context.Context, s *bowden.Session) error {
	if _, err := s.WaitPrompt(ctx); err != nil {
		return fmt.Errorf("waiting for the first prompt: %w", err)
	}
	return settle(ctx, s)
}

// settle takes a session whose mode is known to privileged exec, and
// sets up the terminal; see onOpen.
func settle(ctx context.Context, s *bowden.Session) error {
	if err := s.Enter(ctx, ModePrivileged); err != nil {
		return err
	}
	// A " --More-- " stop would hold every later command hostage.
	if _, err := s.Send(ctx, ModePrivileged, "terminal length 0"); err != nil {
		return fmt.Errorf("turning the pager off: %w", err)
	}
	// IOS wraps long output lines at the terminal width; 511 is the
	// widest some releases take (the range is 0-512, and 0 is not
	// "unlimited" everywhere). cme00 takes it without a word.
	if _, err := s.Send(ctx, ModePrivileged, "terminal width 511"); err != nil {
		return fmt.Errorf("turning line wrapping off: %w", err)
	}
	return nil
}

// logoutWait bounds logging out, from "exit" to the router hanging up.
const logoutWait = 2 * time.Second

// onClose logs out and reads until the router hangs up. The connection
// is closed after logoutWait whatever happened, so a failed logout never
// fails Close. It never saves: that is save_config's job. "exit" in
// exec mode ends a VTY session; IOS asks nothing on the way out, even
// with unsaved changes.
func onClose(ctx context.Context, s *bowden.Session) error {
	ctx, cancel := context.WithTimeout(ctx, logoutWait)
	defer cancel()
	if s.Mode() == ModeConfig {
		// Best effort; "exit" in configuration mode only leaves the
		// context.
		_ = s.Enter(ctx, ModePrivileged)
	}
	if err := s.Channel().Write(ctx, []byte("exit\n")); err != nil {
		return err
	}
	_, _ = s.Channel().WaitClosed(ctx)
	return nil
}

// consoleNewline ends a line on the console, as a terminal's Enter key
// does.
const consoleNewline = "\r"

// Console texts. A console nobody is logged in to says "cme00 con0 is
// now available" and "Press RETURN to get started."; after Enter come
// any banners, then "User Access Verification", "Username: " and
// "Password: ", all seen on cme00. A refused login says "% Login
// invalid" and asks "Username: " again (VERIFY, as is the pager). The
// prompts are the same as over SSH.
var (
	// The whole line, so that a logout has read it all when it closes.
	consolePressReturn = channel.Contains(`Press RETURN to get started\.[ \t]*\n`)
	consoleUsername    = channel.Contains(`Username:`)
	consolePassword    = channel.Contains(`Password:`)
	// consoleMore is the pager of a session someone left mid-output:
	// " --More-- ". Any key but Space and Return quits it.
	consoleMore = channel.Contains(`--More--`)
)

// consoleLoginAttempts bounds how many times the console may ask for a
// username after one was given: asking again means the login was
// refused, and trying again would only count against the router's
// limits.
const consoleLoginAttempts = 1

// consoleOnOpen logs in on the console. A console is a line that stays
// up between sessions, so it may show anything: nothing until a key is
// pressed, "Press RETURN to get started", a login prompt, a pager, or
// the prompt of a session someone left logged in (possibly in a
// configuration context). It presses Enter, answers what it is asked,
// probes the prompt so the session knows its mode, and then goes on as
// onOpen does over SSH.
//
// loggedIn is called once a prompt shows: from then on, a session that
// fails has to be logged out.
//
// Log messages do not get here: see consoleLines.
func consoleOnOpen(username, password string, loggedIn func()) func(context.Context, *bowden.Session) error {
	anyPrompt := channel.PromptFunc(func(line string) bool {
		for _, re := range []*regexp.Regexp{userPrompt, privilegedPrompt, configPrompt} {
			if m := re.FindStringIndex(line); m != nil && m[0] == 0 && m[1] == len(line) {
				return true
			}
		}
		return false
	})
	return func(ctx context.Context, s *bowden.Session) error {
		ch := s.Channel()
		if err := ch.Write(ctx, []byte(consoleNewline)); err != nil {
			return fmt.Errorf("waking the console: %w", err)
		}
		logins := 0
	login:
		for {
			m, err := ch.Expect(ctx, anyPrompt, consolePressReturn, consoleUsername, consolePassword, consoleMore)
			if err != nil {
				return fmt.Errorf("logging in on the console: %w", err)
			}
			switch m.Index {
			case 0:
				break login
			case 1:
				err = ch.Write(ctx, []byte(consoleNewline))
			case 2:
				if logins++; logins > consoleLoginAttempts {
					return errors.New("logging in on the console: the login was refused")
				}
				err = ch.SendLine(ctx, username)
			case 3:
				err = ch.WriteSecret(ctx, []byte(password+consoleNewline))
			case 4:
				// Quit the pager rather than page through the rest.
				err = ch.Write(ctx, []byte("q"))
			}
			if err != nil {
				return fmt.Errorf("logging in on the console: %w", err)
			}
		}
		loggedIn()
		if _, err := s.Probe(ctx); err != nil {
			return fmt.Errorf("reading the console prompt: %w", err)
		}
		return settle(ctx, s)
	}
}

// consoleOnClose logs out of the console. The line stays up, so instead
// of waiting for a hang-up it waits for the "Press RETURN to get
// started" IOS prints after a logout, for at most logoutWait.
func consoleOnClose(ctx context.Context, s *bowden.Session) error {
	ctx, cancel := context.WithTimeout(ctx, logoutWait)
	defer cancel()
	if s.Mode() == ModeConfig {
		_ = s.Enter(ctx, ModePrivileged)
	}
	if err := s.Channel().Write(ctx, []byte("exit"+consoleNewline)); err != nil {
		return err
	}
	_, _ = s.Channel().Expect(ctx, consolePressReturn)
	return nil
}

// consoleAbandon logs out of a console whose session has failed, from
// wherever it stopped: Ctrl-U drops a half-typed line, Ctrl-Z leaves
// configuration mode from any depth (and is an empty line in exec),
// and "exit" logs out.
const consoleAbandon = "\x15\x1aexit" + consoleNewline

// abandonConsole writes consoleAbandon to conn, best effort and for at
// most logoutWait: the session is already an error, and there is no
// prompt matching left to check the answer with.
func abandonConsole(ctx context.Context, conn transport.Conn) {
	// The failure is often ctx running out, which must not stop the
	// logout.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logoutWait)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = conn.Write([]byte(consoleAbandon))
	}()
	select {
	case <-done:
		// The write returns once the bytes are queued; closing the port
		// at once could drop them.
		time.Sleep(consoleDrain)
	case <-ctx.Done():
	}
}

// consoleDrain is how long the port stays open after consoleAbandon:
// its few bytes take under 10 ms at 9600 baud.
const consoleDrain = 100 * time.Millisecond
