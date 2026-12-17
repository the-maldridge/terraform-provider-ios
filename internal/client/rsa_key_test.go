package client

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"fmt"
	"strings"
	"testing"

	"github.com/the-maldridge/bowden/transcript"
)

// syntheticKeyListing lays a made-up key out as IOS does.
func syntheticKeyListing(t *testing.T, name string, bits int) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	h := strings.ToUpper(fmt.Sprintf("%x", der))
	var b strings.Builder
	fmt.Fprintf(&b, "%% Key pair was generated at: 12:00:00 UTC Jan 1 2000\nKey name: %s\n Storage Device: private-config\n Usage: General Purpose Key\n Key is not exportable.\n Key Data:\n", name)
	for i := 0; i < len(h); i += 8 {
		if i%64 == 0 {
			b.WriteString("\n ")
			if i > 0 {
				b.WriteString(" ")
			}
		}
		b.WriteString(h[i:min(i+8, len(h))] + " ")
	}
	return b.String() + "\n"
}

func TestRunningRSAKey(t *testing.T) {
	// The blank line after "Key Data:" above is taken out: IOS has none.
	listing := func(name string, bits int) string {
		return strings.Replace(syntheticKeyListing(t, name, bits), "Key Data:\n\n", "Key Data:\n", 1)
	}
	out := listing("other", 1024) + listing("rtr1", 2048) + listing("rtr1.server", 1024)
	got, err := RunningRSAKey(out, "rtr1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Modulus != 2048 || !strings.HasPrefix(got.PublicKey, "ssh-rsa AAAA") {
		t.Errorf("got %+v", got)
	}
	for what, tc := range map[string]string{"none": "", "another": listing("other", 1024)} {
		if got, err := RunningRSAKey(tc, "rtr1"); err != nil || got != nil {
			t.Errorf("%s: %+v, %v", what, got, err)
		}
	}
	for what, tc := range map[string]string{
		"not a listing": "Something else entirely\n",
		"no data":       "Key name: rtr1\n Usage: General Purpose Key\n",
		"cut short":     "Key name: rtr1\n Key Data:\n  30820122 300D0609\n",
		"two":           listing("rtr1", 1024) + listing("rtr1", 1024),
	} {
		if got, err := RunningRSAKey(tc, "rtr1"); err == nil {
			t.Errorf("%s: %+v without an error", what, got)
		}
	}
}

// The zeroize question is the text a 3825 printed; the replace question
// is from Cisco documentation, and the session is SYNTHETIC.
func TestRSAKeyQuestions(t *testing.T) {
	cl := &Client{}
	for line, want := range map[string]int{GenerateRSAKeyCommand("rtr1", 2048): 1, ZeroizeRSAKeyCommand("rtr1"): 1} {
		if got := len(cl.questions(line)); got != want {
			t.Errorf("%q: %d answers, want %d", line, got, want)
		}
	}
	const ask = "% Keys to be removed are named named 'rtr1'.\r\n% All router certs issued using these keys will also be removed.\r\nDo you really want to remove these keys? [yes/no]: "
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		[]transcript.Event{w("crypto key zeroize rsa rtr1\n"), r("crypto key zeroize rsa rtr1\r\n" + ask), w("yes\n"), r("yes\r\nrtr1(config)#")},
		cmd("end", "", "rtr1#"),
		logout(),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		if _, err := cl.SendConfig(ctx, ZeroizeRSAKeyCommand("rtr1")); err != nil {
			t.Fatal(err)
		}
		closeUsed(t, ctx, cl)
	})
}

// SYNTHETIC: the question is from Cisco documentation.
func TestSendConfigDropTranslations(t *testing.T) {
	const line = "no ip nat inside source list 1 interface GigabitEthernet0/0 overload"
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		[]transcript.Event{w(line + "\n"), r(line + "\r\n\r\nDynamic mapping in use, do you want to delete all entries? [no]: "), w("yes\n"), r("yes\r\nrtr1(config)#")},
		cmd("end", "", "rtr1#"),
		logout(),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		if _, err := cl.SendConfig(ctx, line); err != nil {
			t.Fatal(err)
		}
		closeUsed(t, ctx, cl)
	})
}
