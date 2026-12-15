package client

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/the-maldridge/bowden/transcript"
)

// Every transcript in this file is SYNTHETIC; TestFixtureReplay replays
// the real recording. They were hand-written from Cisco
// documentation, not recorded from a router. They pin down what the
// platform does with the guesses in platform.go, and must be replaced
// by (or checked against) a real recording; see PLAN.md.

// chunkings are the ways a replay can deliver recorded output. A session
// must behave the same under all of them.
var chunkings = []struct {
	name string
	c    transcript.Chunking
}{
	{"as-recorded", transcript.AsRecorded},
	{"bytewise", transcript.Bytewise},
	{"coalesced", transcript.Coalesced},
}

// w and r build written and read events.
func w(s string) transcript.Event { return transcript.Event{Kind: transcript.Write, Data: []byte(s)} }
func r(s string) transcript.Event { return transcript.Event{Kind: transcript.Read, Data: []byte(s)} }

// secret is a redacted credential write.
func secret() transcript.Event { return transcript.Event{Kind: transcript.Write, Secret: true} }

// cmd is a command the router echoes, answers with out, and ends with
// prompt.
func cmd(line, out, prompt string) []transcript.Event {
	return []transcript.Event{w(line + "\n"), r(line + "\r\n" + out + prompt)}
}

// terminalSetup is what onOpen sends once it is in privileged exec.
func terminalSetup() []transcript.Event {
	return join(
		cmd("terminal length 0", "", "rtr1#"),
		cmd("terminal width 511", "", "rtr1#"),
	)
}

// banner is a login banner, which may hold anything but a prompt line.
const banner = "\r\n**************************************\r\n* Authorized access only. Use > and # *\r\n**************************************\r\n\r\n"

// loginPrivileged is a privilege 15 login that lands at "rtr1#".
func loginPrivileged() []transcript.Event {
	return append([]transcript.Event{r(banner + "rtr1#")}, terminalSetup()...)
}

// loginUser is a login that lands at "rtr1>" and enables with a
// password.
func loginUser() []transcript.Event {
	ev := []transcript.Event{
		r(banner + "rtr1>"),
		w("enable\n"),
		r("enable\r\nPassword: "),
		secret(), // the password and its newline
		r("\r\nrtr1#"),
	}
	return append(ev, terminalSetup()...)
}

func logout() []transcript.Event {
	return []transcript.Event{w("exit\n"), r("exit\r\n")}
}

// synthetic opens a replay of events under every chunking and runs f.
func synthetic(t *testing.T, enablePassword string, events []transcript.Event, f func(t *testing.T, ctx context.Context, cl *Client)) {
	t.Helper()
	for _, ch := range chunkings {
		t.Run(ch.name, func(t *testing.T) {
			tr := &transcript.Transcript{Events: events}
			cl := newReplay(tr, ch.c, t.Name())
			cl.cfg.EnablePassword = enablePassword
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := cl.Open(ctx); err != nil {
				t.Fatalf("Open: %v", err)
			}
			f(t, ctx, cl)
		})
	}
}

// used checks a replay ended exactly where its recording does. The
// session's reader may still be taking the last bytes when the
// operation returns; they get a moment to arrive.
func used(t *testing.T, cl *Client) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		err := cl.Done()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("replay not used up: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func join(parts ...[]transcript.Event) []transcript.Event {
	var out []transcript.Event
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func closeUsed(t *testing.T, ctx context.Context, cl *Client) {
	t.Helper()
	if err := cl.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	used(t, cl)
}

func TestOpenPrivileged(t *testing.T) {
	synthetic(t, "", join(loginPrivileged(), logout()), closeUsed)
}

func TestOpenEnablesFromUserExec(t *testing.T) {
	synthetic(t, "hunter2", join(loginUser(), logout()), closeUsed)
}

// TestOpenEnableRefused checks a wrong enable password ends in an error
// rather than a wait: IOS asks three times, and the platform answers
// each.
func TestOpenEnableRefused(t *testing.T) {
	events := []transcript.Event{
		r("rtr1>"),
		w("enable\n"),
		r("enable\r\nPassword: "),
		secret(),
		r("\r\nPassword: "),
		secret(),
		r("\r\nPassword: "),
		secret(),
		r("\r\n% Bad secrets\r\n\r\nrtr1>"),
	}
	for _, ch := range chunkings {
		t.Run(ch.name, func(t *testing.T) {
			cl := newReplay(&transcript.Transcript{Events: events}, ch.c, t.Name())
			cl.cfg.EnablePassword = "wrong"
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := cl.Open(ctx)
			if err == nil {
				t.Fatal("Open succeeded with a refused enable password")
			}
			if ctx.Err() != nil {
				t.Fatalf("Open waited for its deadline: %v", err)
			}
		})
	}
}

func TestShow(t *testing.T) {
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("show version", "Cisco IOS Software, Version 15.9(3)M9, RELEASE SOFTWARE (fc1)\r\n", "rtr1#"),
		logout(),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		out, err := cl.Show(ctx, "show version")
		if err != nil {
			t.Fatalf("Show: %v", err)
		}
		if !strings.Contains(out, "15.9(3)M9") {
			t.Fatalf("Show = %q, want the version", out)
		}
		closeUsed(t, ctx, cl)
	})
}

func TestSendConfig(t *testing.T) {
	// Each line is sent on its own, without running-config's
	// indentation, and the session returns to privileged exec.
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		cmd("interface GigabitEthernet0/1", "", "rtr1(config-if)#"),
		cmd("description uplink", "", "rtr1(config-if)#"),
		cmd("end", "", "rtr1#"),
		logout(),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		if said, err := cl.SendConfig(ctx, "interface GigabitEthernet0/1\n description uplink\n"); err != nil || said != "" {
			t.Fatalf("SendConfig = %q, %v", said, err)
		}
		closeUsed(t, ctx, cl)
	})
}

func TestSendConfigRejected(t *testing.T) {
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		cmd("interface Bogus0/1", "                    ^\r\n% Invalid input detected at '^' marker.\r\n\r\n", "rtr1(config)#"),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		_, err := cl.SendConfig(ctx, "interface Bogus0/1")
		if err == nil || !strings.Contains(err.Error(), "Invalid input") {
			t.Fatalf("SendConfig = %v, want the router's rejection", err)
		}
	})
}

// The answer is as cme00 gave it.
func TestSendConfigOverMaxDN(t *testing.T) {
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		cmd("ephone-dn 43", "dn 43 exceeds max-dn 42\r\n", "rtr1(config)#"),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		_, err := cl.SendConfig(ctx, "ephone-dn 43\nnumber 7860")
		if err == nil || !strings.Contains(err.Error(), `rejected "ephone-dn 43": dn 43 exceeds max-dn 42`) {
			t.Fatalf("SendConfig = %v, want the router's rejection", err)
		}
		// Nothing was sent after the refused line.
		used(t, cl)
	})
}

// A refused context line in words the platform does not know: the error
// on the next line must pass them on. Every line's text stays out.
func TestSendConfigRejectedContext(t *testing.T) {
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		cmd("widget 43", "widget tag is too high\r\n", "rtr1(config)#"),
		cmd("number 1", "    ^\r\n% Invalid input detected at '^' marker.\r\n\r\n", "rtr1(config)#"),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		_, err := cl.SendConfig(ctx, "widget 43\nnumber 1")
		const want = "(before that, the router said: widget tag is too high)"
		if err == nil || !strings.HasSuffix(err.Error(), want) || !strings.Contains(err.Error(), `rejected "number 1"`) {
			t.Fatalf("SendConfig = %v, want it to end in %s", err, want)
		}
		if strings.Contains(err.Error(), "widget 43") {
			t.Errorf("SendConfig = %v quotes an earlier line", err)
		}
	})
}

func TestSendConfigEmpty(t *testing.T) {
	synthetic(t, "", loginPrivileged(), func(t *testing.T, ctx context.Context, cl *Client) {
		if _, err := cl.SendConfig(ctx, " \n"); err == nil {
			t.Fatal("SendConfig of nothing succeeded")
		}
	})
}

func TestPrompts(t *testing.T) {
	whole := func(re interface{ FindStringIndex(string) []int }, s string) bool {
		m := re.FindStringIndex(s)
		return m != nil && m[0] == 0 && m[1] == len(s)
	}
	for _, tc := range []struct {
		line             string
		user, priv, conf bool
	}{
		{line: "rtr1>", user: true},
		{line: "rtr1#", priv: true},
		{line: "edge-rtr.lab#", priv: true},
		{line: "rtr1(config)#", conf: true},
		// A long hostname cut short after a hyphen.
		{line: "distribution-router-#", priv: true},
		{line: "distribution-(config)#", conf: true},
		{line: "rtr1(config-if)#", conf: true},
		{line: "rtr1(config-subif)#", conf: true},
		{line: "rtr1(config-router)#", conf: true},
		{line: "rtr1(ca-trustpoint)#", conf: true},
		{line: "rtr1(dhcp-config)#", conf: true},
		// Output lines that end in ">" or "#" but hold a space.
		{line: " description core #"},
		{line: "Use > and #"},
		{line: "-#"},
	} {
		if got := whole(userPrompt, tc.line); got != tc.user {
			t.Errorf("userPrompt matches %q = %v, want %v", tc.line, got, tc.user)
		}
		if got := whole(privilegedPrompt, tc.line); got != tc.priv {
			t.Errorf("privilegedPrompt matches %q = %v, want %v", tc.line, got, tc.priv)
		}
		if got := whole(configPrompt, tc.line); got != tc.conf {
			t.Errorf("configPrompt matches %q = %v, want %v", tc.line, got, tc.conf)
		}
	}
}
