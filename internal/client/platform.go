package client

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/the-maldridge/bowden"
	"github.com/the-maldridge/bowden/channel"
	"github.com/the-maldridge/bowden/term"
)

// Everything in this file is taken from Cisco documentation and common
// IOS behaviour, not from a recording of the target router: each such
// guess is marked VERIFY until cmd/collect records one (see PLAN.md).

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
// never taken for a prompt. VERIFY the exact prompts, and whether a
// long hostname is cut short in them.
var (
	userPrompt       = regexp.MustCompile(`[\w.\-]{0,62}\w>`)
	privilegedPrompt = regexp.MustCompile(`[\w.\-]{0,62}\w#`)
	configPrompt     = regexp.MustCompile(`[\w.\-]{0,62}\w\([\w.\-/]{1,63}\)#`)
)

// failures are the substrings that mean the router rejected a command.
// IOS starts its complaints with "% " (with the space; syslog messages
// such as "%SYS-5-CONFIG_I" have none) but also uses that prefix for
// warnings and notes that change nothing, so only known rejections are
// listed. VERIFY each against the router, and add the ones it shows.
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
	if err := s.Enter(ctx, ModePrivileged); err != nil {
		return err
	}
	// A " --More-- " stop would hold every later command hostage.
	if _, err := s.Send(ctx, ModePrivileged, "terminal length 0"); err != nil {
		return fmt.Errorf("turning the pager off: %w", err)
	}
	// IOS wraps long output lines at the terminal width; 511 is the
	// widest some releases take (the range is 0-512, and 0 is not
	// "unlimited" everywhere). VERIFY.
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
