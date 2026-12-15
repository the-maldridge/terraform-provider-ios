package client

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// cme00Config is cme00's recorded running config.
func cme00Config(t *testing.T) Lines {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixturesDir, "ios_cme00", "running_config.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseRunningConfig(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// dump prints a tree with two spaces per level, for comparison.
func dump(ls Lines) string {
	var b strings.Builder
	var walk func(Lines, string)
	walk = func(ls Lines, indent string) {
		for _, l := range ls {
			b.WriteString(indent + l.Text + "\n")
			walk(l.Children, indent+"  ")
		}
	}
	walk(ls, "")
	return b.String()
}

// one is One for a line that must be there.
func one(t *testing.T, ls Lines, keywords string, args ...string) *Line {
	t.Helper()
	l, err := ls.One(keywords, args...)
	if err != nil {
		t.Fatal(err)
	}
	if l == nil {
		t.Fatalf("no %q %v line", keywords, args)
	}
	return l
}

func TestParseRunningConfigNesting(t *testing.T) {
	cfg := cme00Config(t)
	for _, tc := range []struct {
		keywords string
		args     []string
		want     string
	}{
		{"hostname", nil, "hostname cme00\n"},
		{"interface", []string{"FastEthernet0/1"}, `interface FastEthernet0/1
  no ip address
  shutdown
  duplex auto
  speed auto
`},
		// Two levels, and a "sip" whose own lines end at the next "!".
		{"voice service voip", nil, `voice service voip
  ip address trusted list
    ipv4 172.16.34.19
  allow-connections h323 to sip
  allow-connections sip to h323
  allow-connections sip to sip
  sip
    bind control source-interface FastEthernet0/0
    bind media source-interface FastEthernet0/0
`},
		// " !" between services does not end "application".
		{"application", nil, `application
  service coldline flash:/apps/coldline.tcl
    paramspace english index 1
    paramspace english location flash:/media/en/
  service anac flash:/apps/anac.tcl
    paramspace english index 1
    paramspace english location flash:/media/en/
  service frog flash:/apps/frogtips.tcl
  service rickroll flash:/apps/playback.tcl
    param playback-file flash:/media/fun/rickroll.au
  service catfacts flash:/apps/catfacts.tcl
  service 911 flash:/apps/playback.tcl
    param playback-file flash:/media/vertical/911.au
`},
		// Indented by two and three, and closed by "quit".
		{"ip ssh pubkey-chain", nil, `ip ssh pubkey-chain
  username maldridge
    key-hash ssh-rsa 00000000000000000000000000000000
    key-hash ssh-rsa 00000000000000000000000000000000
`},
		{"ephone-dn", []string{"11"}, "ephone-dn  11\n  number 7810\n  name maldridge\n"},
		{"sip-ua", nil, "sip-ua\n"},
	} {
		if got := dump(Lines{one(t, cfg, tc.keywords, tc.args...)}); got != tc.want {
			t.Errorf("%s %v:\n%swant:\n%s", tc.keywords, tc.args, got, tc.want)
		}
	}
	if got := cfg[len(cfg)-1].Text; got != "ntp server pool.ntp.org" {
		t.Errorf("last line = %q", got)
	}
	if strings.Contains(dump(cfg), "!") {
		t.Error("a comment was kept")
	}
}

// TestRunningConfigKeepsEveryLine checks nothing but the known noise is
// dropped, so a line cannot go missing without an error.
func TestRunningConfigKeepsEveryLine(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(fixturesDir, "ios_cme00", "running_config.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '!' || slices.Contains([]string{"quit", "end", "Building configuration..."}, line) ||
			strings.HasPrefix(line, "Current configuration") {
			continue
		}
		want = append(want, line)
	}
	var got []string
	for line := range strings.Lines(dump(cme00Config(t))) {
		got = append(got, strings.TrimSpace(line))
	}
	if !slices.Equal(got, want) {
		t.Errorf("parsed %d lines, want %d", len(got), len(want))
	}
}

// Root lines of cme00's config by what the provider does with them; see
// PLAN.md, section 1.
var (
	// managedLines belong to a planned resource or data source.
	managedLines = []string{
		"version", "hostname", "ip domain name", "interface", "ip route", "ntp server", "username",
		"ip ssh", "ip scp server", "no ip http server", "no ip http secure-server",
		"card type", "network-clock-participate", "network-clock-select", "voice-card",
		"isdn switch-type", "controller",
		"voice service voip", "application", "voice-port", "dial-peer voice", "tftp-server",
		"telephony-service", "ephone-dn", "ephone",
	}
	// unmanagedLines are left alone, or deferred (AAA and lines).
	unmanagedLines = []string{
		"service", "boot-start-marker", "boot-end-marker", "logging", "dot11 syslog", "ip source-route",
		"ip cef", "no ipv6 cef", "multilink bundle-name", "crypto pki token", "license udi", "redundancy",
		"ip forward-protocol", "control-plane", "mgcp profile", "sip-ua", "gatekeeper", "scheduler allocate",
		"aaa", "line",
	}
)

// TestRunningConfigLinesAccountedFor checks every root line of cme00 is
// either managed or left alone on purpose, so a new recording with a
// line nobody has considered fails here. It also looks up every keyword,
// so none of them mistakes a valid line for one cut short.
func TestRunningConfigLinesAccountedFor(t *testing.T) {
	cfg := cme00Config(t)
	owner := map[*Line]string{}
	for _, keywords := range slices.Concat(managedLines, unmanagedLines) {
		found, err := cfg.Find(keywords)
		if err != nil {
			t.Errorf("Find(%q): %v", keywords, err)
		}
		if len(found) == 0 {
			t.Errorf("no %q line", keywords)
		}
		for _, l := range found {
			if owner[l] != "" {
				t.Errorf("%q is both %q and %q", l.Text, owner[l], keywords)
			}
			owner[l] = keywords
		}
	}
	for _, l := range cfg {
		if owner[l] == "" {
			t.Errorf("%q is neither managed nor left alone", l.Text)
		}
	}
}

func TestLinesFind(t *testing.T) {
	cfg := cme00Config(t)
	for keywords, want := range map[string]int{
		"dial-peer voice": 20, "ephone-dn": 17, "ephone": 17, "voice-port": 13, "tftp-server": 8,
		"snmp-server community": 0,
	} {
		found, err := cfg.Find(keywords)
		if err != nil {
			t.Errorf("Find(%q): %v", keywords, err)
		}
		if len(found) != want {
			t.Errorf("Find(%q) = %d lines, want %d", keywords, len(found), want)
		}
	}
	// Identifiers are compared whole, though "1" and "1/0/1" start
	// other lines' identifiers.
	for _, id := range [][2]string{{"ephone-dn", "1"}, {"ephone-dn", "19"}, {"voice-port", "1/0/1"}, {"voice-port", "1/0/11"}} {
		if f := one(t, cfg, id[0], id[1]).Fields(); f[1] != id[1] {
			t.Errorf("One(%q, %q) = %q", id[0], id[1], f)
		}
	}
	if l, err := cfg.One("ephone-dn", "18"); l != nil || err != nil {
		t.Errorf("One of a missing DN = %v, %v", l, err)
	}
	if _, err := cfg.One("ephone-dn"); err == nil {
		t.Error("One took several lines")
	}
}

func TestLineAfter(t *testing.T) {
	l := &Line{Text: "description T1  Tie to TDM"}
	for n, want := range map[int]string{0: l.Text, 1: "T1  Tie to TDM", 2: "Tie to TDM", 5: "", 9: ""} {
		if got := l.After(n); got != want {
			t.Errorf("After(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestRunningConfigHalfRead feeds lines cut short, which must be errors
// rather than settings that read as absent.
func TestRunningConfigHalfRead(t *testing.T) {
	find := func(keywords string, args ...string) func(Lines) error {
		return func(ls Lines) error { _, err := ls.Find(keywords, args...); return err }
	}
	for name, tc := range map[string]struct {
		cfg  string
		look func(Lines) error
		want string
	}{
		"keyword cut":    {"telephony-serv\nend\n", find("telephony-service"), `"telephony-serv"`},
		"keywords cut":   {"ip domain\nend\n", find("ip domain name"), `"ip domain"`},
		"identifier cut": {"ephone-dn  \nend\n", find("ephone-dn", "1"), `"ephone-dn"`},
		"no end":         {"hostname cme00\n", nil, "stops before"},
		"empty":          {"", nil, "stops before"},
		"indented end":   {"line vty 0 4\n end\n", nil, "stops before"},
		"lost parent":    {"!\n number 7800\nend\n", nil, `" number 7800"`},
		"banner cut":     {"banner motd ^C\nhello\nend\n", nil, `inside "banner motd"`},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := ParseRunningConfig(tc.cfg)
			if err == nil && tc.look != nil {
				err = tc.look(cfg)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one with %s", err, tc.want)
			}
		})
	}
}

// TestRunningConfigBanner is SYNTHETIC: cme00 has no banner. Its text
// is free, so it must not be read as configuration.
func TestRunningConfigBanner(t *testing.T) {
	cfg, err := ParseRunningConfig("hostname a\r\n" +
		"banner motd ^C\r\n! Keep out\r\nend\r\n\r\n  hostname b\r\n^C\r\n" +
		"banner exec ^Chello^C\r\nline con 0\r\n speed 9600\r\nend\r\n")
	if err != nil {
		t.Fatal(err)
	}
	want := "hostname a\nbanner motd\n  ! Keep out\n  end\n  \n    hostname b\nbanner exec\n  hello\nline con 0\n  speed 9600\n"
	if got := dump(cfg); got != want {
		t.Errorf("got:\n%swant:\n%s", got, want)
	}
}

func TestBuildBlockDelete(t *testing.T) {
	cfg := cme00Config(t)
	for tag, want := range map[int]string{5: "no ephone-dn 5", 18: ""} {
		if got, err := BuildBlockDelete(cfg, "ephone-dn", tag); err != nil || got != want {
			t.Errorf("%d: %q, %v, want %q", tag, got, err, want)
		}
	}
}
