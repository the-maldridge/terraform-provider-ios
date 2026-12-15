package client

import (
	"context"
	"strings"
	"testing"
)

func TestRunningHostname(t *testing.T) {
	if got, err := RunningHostname(cme00Config(t)); err != nil || got != "cme00" {
		t.Errorf("cme00: %q, %v", got, err)
	}
	for cfg, want := range map[string]string{
		"hostname r1\nend\n":                             "r1",
		"version 15.1\nend\n":                            "",
		"dhcp pool a\n hostname nested\nend\n":           "",
		"hostname\nend\n":                                `"hostname"`,
		"hostn\nend\n":                                   `"hostn"`,
		"hostname a b\nend\n":                            `"hostname a b"`,
		"hostname r1\nhostname r2\nend\n":                "want one",
		"hostname r1\nip host hostname 192.0.2.1\nend\n": "r1",
	} {
		lines, err := ParseRunningConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		got, err := RunningHostname(lines)
		if err != nil {
			got = err.Error()
		}
		if got != want && (err == nil || !strings.Contains(got, want)) {
			t.Errorf("%q: got %q, want %q", cfg, got, want)
		}
	}
}

func TestBuildHostnameConfig(t *testing.T) {
	for _, tc := range []struct{ current, desired, want string }{
		{"Router", "r1", "hostname r1"},
		{"", "r1", "hostname r1"},
		{"r1", "R1", "hostname R1"},
		{"r1", "r1", ""},
		{"r1", "", "no hostname"},
		{"Router", "", ""},
		{"", "", ""},
	} {
		if got := BuildHostnameConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("BuildHostnameConfig(%q, %q) = %q, want %q", tc.current, tc.desired, got, tc.want)
		}
	}
}

// TestRenameMidSession is SYNTHETIC: the prompt after "hostname" already
// shows the new name, and the session must go on from it.
func TestRenameMidSession(t *testing.T) {
	events := join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		cmd("hostname edge-2", "", "edge-2(config)#"),
		cmd("end", "", "edge-2#"),
		cmd("show clock", "12:00:00.000 UTC Mon Dec 14 2026\r\n", "edge-2#"),
		logout(),
	)
	synthetic(t, "", events, func(t *testing.T, ctx context.Context, cl *Client) {
		if _, err := cl.SendConfig(ctx, BuildHostnameConfig("rtr1", "edge-2")); err != nil {
			t.Fatal(err)
		}
		if out, err := cl.Show(ctx, "show clock"); err != nil || !strings.Contains(out, "12:00") {
			t.Fatalf("Show after the rename = %q, %v", out, err)
		}
		closeUsed(t, ctx, cl)
	})
}
