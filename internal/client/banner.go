package client

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/the-maldridge/bowden/channel"
)

// BannerKinds are the banners this provider manages.
var BannerKinds = []string{"exec", "incoming", "login", "motd"}

// bannerDelimiter is how the running config shows whatever delimiter a
// banner was typed with. It cannot be typed: control-C gives up.
const bannerDelimiter = "^C"

// RunningBanner returns the text of "banner KIND", each line ending in a
// newline; "" when there is none.
func RunningBanner(cfg Lines, kind string) (string, error) {
	l, err := cfg.One("banner " + kind)
	if err != nil || l == nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range l.Children {
		b.WriteString(c.Text)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// BuildBannerConfig takes the banner from current to desired; "" when
// there is nothing to change. A new text is written the way the running
// config shows it, which Client.SendConfig knows how to type.
func BuildBannerConfig(kind, current, desired string) string {
	switch {
	case current == desired:
		return ""
	case desired == "":
		return "no banner " + kind
	}
	return "banner " + kind + " " + bannerDelimiter + "\n" + desired + bannerDelimiter
}

var bannerChange = regexp.MustCompile(`(?s)^banner (\w+) \^C\n(.*\n)\^C$`)

// delimiterFor picks a character to type around text.
func delimiterFor(text string) (string, error) {
	for _, d := range "#~|%@$&=+*" {
		if !strings.ContainsRune(text, d) {
			return string(d), nil
		}
	}
	return "", errors.New("ios: the banner uses every character this provider can put around it: # ~ | % @ $ & = + *")
}

// sendBanner types a banner. IOS prints no prompt while it reads the
// text, so the lines are paced by their echo.
func (cl *Client) sendBanner(ctx context.Context, kind, text string) error {
	delim, err := delimiterFor(text)
	if err != nil {
		return err
	}
	if err := cl.s.Enter(ctx, ModeConfig); err != nil {
		return err
	}
	ch := cl.s.Channel()
	if err := ch.SendLine(ctx, "banner "+kind+" "+delim); err != nil {
		return err
	}
	// The text must not be typed unless it is taken as text: each line
	// would be a command.
	m, err := ch.Expect(ctx, channel.Contains(`End with the character`), channel.Contains(`% [^\r\n]*`))
	if err != nil {
		return err
	}
	if m.Index != 0 {
		if _, err := cl.s.WaitPrompt(ctx); err != nil {
			return err
		}
		return fmt.Errorf("the router rejected \"banner %s\": %s", kind, m.Text)
	}
	for _, line := range append(strings.Split(strings.TrimSuffix(text, "\n"), "\n"), delim) {
		if err := cl.typeLine(ctx, ch, line); err != nil {
			// Control-C gives up on the banner (VERIFY), lest what is
			// typed next becomes part of it.
			_ = ch.Write(context.WithoutCancel(ctx), []byte{3})
			return err
		}
	}
	_, err = cl.s.WaitPrompt(ctx)
	return err
}

// typeLine types a line of a banner and waits for its echo. IOS takes "?"
// for a call for help and drops it, even here, unless control-V comes
// first; the echo does not show the control-V.
func (cl *Client) typeLine(ctx context.Context, ch *channel.Channel, line string) error {
	if !strings.Contains(line, "?") {
		return ch.SendLine(ctx, line)
	}
	ch.Discard()
	if err := ch.Write(ctx, []byte(strings.ReplaceAll(line, "?", "\x16?")+cl.newline())); err != nil {
		return err
	}
	_, err := ch.Expect(ctx, channel.Contains(regexp.QuoteMeta(line)))
	return err
}
