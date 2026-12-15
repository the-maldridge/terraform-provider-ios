package client

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/the-maldridge/bowden/transcript"
	"golang.org/x/crypto/ssh"
)

// cme00Options are the contexts cmd/collect visits on cme00; each
// exists there.
var cme00Options = CollectOptions{
	Interface:        "FastEthernet0/0",
	Controller:       "T1 0/0/0",
	VoicePort:        "1/0/0",
	DialPeer:         "7830 pots",
	EphoneDN:         "1",
	Ephone:           "1",
	TelephonyService: true,
	VoiceServiceVoIP: true,
}

// TestCollect runs the collection over SSH against the stand-in IOS
// shell, and checks what it captured and every line it sent: entering
// contexts and the rejected commands, and nothing that changes or
// saves the configuration.
func TestCollect(t *testing.T) {
	k := newRSAKey(t)
	pub, _ := ssh.NewPublicKey(&k.PublicKey)
	f := startFakeIOS(t, pub, "")
	host, port, _ := net.SplitHostPort(f.addr)
	cfg := Config{Host: host, Username: "admin", PrivateKeyFile: writeKeyFile(t, k), KnownHosts: f.knownHosts, Legacy: true}
	cfg.Port, _ = strconv.Atoi(port)
	cl, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Open(ctx); err != nil {
		t.Fatalf("Open: %v", err)
	}
	got := Collect(ctx, cl, cme00Options)
	for _, err := range got.Errors {
		t.Error(err)
	}
	if err := cl.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	var sh *iosShell
	select {
	case sh = <-f.shells:
	case <-ctx.Done():
		t.Fatal("the session did not end")
	}

	want := map[string][]string{
		"show_version.txt":   {"output of show version"},
		"running_config.cfg": {"output of show running-config"},
		"prompts.log": {
			`privileged_exec: "rtr1#"`,
			`configuration: "rtr1(config)#"`,
			`interface FastEthernet0/0: "rtr1(config-if)#"`,
			`ephone-dn 1: "rtr1(config-ephone-dn)#"`,
			`sip: "rtr1(conf-serv-sip)#"`,
		},
		"shows/show_ephone_registered.txt": {"output of show ephone registered"},
		"shows/show_controllers_t1.txt":    {"output of show controllers T1"},
	}
	for file, subs := range want {
		for _, sub := range subs {
			if !strings.Contains(got.Files[file], sub) {
				t.Errorf("%s does not contain %q:\n%s", file, sub, got.Files[file])
			}
		}
	}
	for label, sub := range map[string]string{
		"unknown_command":          "% Invalid input detected",
		"incomplete_command":       "% Incomplete command.",
		"ambiguous_command":        "% Ambiguous command",
		"bad_interface":            "% Invalid input detected",
		"config_unknown_command":   "% Invalid input detected",
		"config_unknown_interface": "% Invalid input detected",
	} {
		if sec := logSection(got.Files["errors.log"], label); !strings.Contains(sec, sub) {
			t.Errorf("errors.log section %s = %q, want %q in it", label, sec, sub)
		}
	}
	if n := len(got.Files); n != 4+len(collectShows) {
		t.Errorf("captured %d files, want %d", n, 4+len(collectShows))
	}

	// Outside "show", only these lines may reach the router.
	allowed := []string{
		"", "terminal length 0", "terminal width 511", "configure terminal", "end", "exit",
		"badcommand123", "interface FastEthernet9/9",
		"interface FastEthernet0/0", "controller T1 0/0/0", "voice-port 1/0/0",
		"dial-peer voice 7830 pots", "ephone-dn 1", "ephone 1",
		"telephony-service", "voice service voip", "sip",
	}
	for _, line := range sh.sent {
		if !strings.HasPrefix(line, "show ") && !slices.Contains(allowed, line) {
			t.Errorf("the collection sent %q", line)
		}
	}
}

func TestCollectOptionsSkipUnnamed(t *testing.T) {
	if got := (CollectOptions{}).contexts(); len(got) != 0 {
		t.Errorf("empty options visit %v; nothing may be entered unless named", got)
	}
}

// logSection returns the text under "=== label ===" in a log, up to the
// next section.
func logSection(log, label string) string {
	_, rest, ok := strings.Cut(log, "=== "+label+" ===\n")
	if !ok {
		return ""
	}
	sec, _, _ := strings.Cut(rest, "\n=== ")
	return sec
}

func TestCollectOptionsHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.transcript")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := transcript.NewEncoder(f, cme00Options.Header())
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(r("rtr1#")); err != nil {
		t.Fatal(err)
	}
	f.Close()
	got, err := CollectOptionsFromFixture(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != cme00Options {
		t.Errorf("options read back = %+v, want %+v", got, cme00Options)
	}
}

// TestFixtureReplay replays every recording under fixtures/ through
// Collect, with the options its header names, under every chunking. A
// write the recording does not have next fails the replay at once,
// naming the section; afterwards the recording must be used up. It
// covers each new recording without a code change.
func TestFixtureReplay(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(fixturesDir, "*", "session.transcript"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(filepath.Dir(path)), func(t *testing.T) {
			opts, err := CollectOptionsFromFixture(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, ch := range chunkings {
				t.Run(ch.name, func(t *testing.T) {
					cl, err := NewFromFixture(path, ch.c)
					if err != nil {
						t.Fatal(err)
					}
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					if err := cl.Open(ctx); err != nil {
						t.Fatalf("Open: %v", err)
					}
					got := Collect(ctx, cl, opts)
					for _, err := range got.Errors {
						t.Error(err)
					}
					if err := cl.Close(ctx); err != nil {
						t.Fatalf("Close: %v", err)
					}
					used(t, cl)
				})
			}
		})
	}
}
