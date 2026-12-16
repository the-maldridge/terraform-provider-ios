package client

import (
	"context"
	"strings"
	"testing"

	"github.com/the-maldridge/bowden/transcript"
)

// The exchange is SYNTHETIC: IOS prints no prompt while it reads a
// banner.
func TestSendBanner(t *testing.T) {
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		cmd("banner motd ~", "Enter TEXT message.  End with the character '~'.\r\n", ""),
		cmd("# Keep out", "", ""),
		cmd("", "", ""),
		cmd("rtr1#", "", ""),
		[]transcript.Event{w("why\x16?\n"), r("why?\r\n")},
		cmd("~", "", "rtr1(config)#"),
		cmd("end", "", "rtr1#"),
		logout(),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		change := BuildBannerConfig("motd", "", "# Keep out\n\nrtr1#\nwhy?\n")
		if _, err := cl.SendConfig(ctx, change); err != nil {
			t.Fatal(err)
		}
		closeUsed(t, ctx, cl)
	})
}

// Nothing of the text is typed when the command is refused.
func TestSendBannerRejected(t *testing.T) {
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		cmd("banner motd #", "% Invalid input detected at '^' marker.\r\n", "rtr1(config)#"),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		_, err := cl.SendConfig(ctx, BuildBannerConfig("motd", "", "hello\n"))
		if err == nil || !strings.Contains(err.Error(), "Invalid input") {
			t.Fatalf("SendConfig = %v", err)
		}
		used(t, cl)
	})
}

func TestBanner(t *testing.T) {
	cfg := parse(t, "banner motd ^C\nfirst\n\n! not a comment\nend\n^C\nbanner login ^Cone line^C\n")
	for kind, want := range map[string]string{"motd": "first\n\n! not a comment\nend\n", "login": "one line\n", "exec": ""} {
		if got, err := RunningBanner(cfg, kind); err != nil || got != want {
			t.Errorf("%s: %q, %v", kind, got, err)
		}
	}
	// What is written reads back as it was.
	text := "a\n  b  \n\n"
	if got, err := RunningBanner(parse(t, BuildBannerConfig("exec", "", text)+"\n"), "exec"); err != nil || got != text {
		t.Errorf("round trip: %q, %v", got, err)
	}
	if got := BuildBannerConfig("exec", text, ""); got != "no banner exec" {
		t.Errorf("remove: %q", got)
	}
}
