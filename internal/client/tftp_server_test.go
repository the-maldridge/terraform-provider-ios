package client

import (
	"strings"
	"testing"
)

// Every file cme00 serves is found by its id and can be rebuilt.
func TestTFTPServerFilesFromCME00(t *testing.T) {
	cfg := cme00Config(t)
	lines, err := cfg.Find("tftp-server")
	if err != nil || len(lines) != 8 {
		t.Fatalf("%d lines, %v, want 8", len(lines), err)
	}
	for _, l := range lines {
		want, err := ParseTFTPServerFileID(strings.TrimPrefix(l.Text, "tftp-server "))
		if err != nil {
			t.Fatal(err)
		}
		got, err := RunningTFTPServerFile(cfg, want.File, want.Alias)
		if err != nil || got == nil || *got != want {
			t.Errorf("%q: got %+v, %v, want %+v", l.Text, got, err, want)
			continue
		}
		if sent, err := BuildTFTPServerFileConfig(nil, *got); err != nil || sent != l.Text {
			t.Errorf("would send %q, %v, want %q", sent, err, l.Text)
		}
	}
	// The alias is part of what tells files apart.
	for _, f := range []TFTPServerFile{{File: "flash:g3-tones.xml"}, {File: "flash:term11"}, {File: "flash:term11.default.loads", Alias: "x"}} {
		if got, err := RunningTFTPServerFile(cfg, f.File, f.Alias); err != nil || got != nil {
			t.Errorf("%s: got %+v, %v, want none", f.ID(), got, err)
		}
	}
}

// The configs here are SYNTHETIC.
func TestRunningTFTPServerFileForms(t *testing.T) {
	const good = "tftp-server flash:a 10\ntftp-server flash:a alias b PHONES\n"
	for config, wantErr := range map[string]string{
		good:                                   "",
		"tftp-serv\n":                          "cannot parse",
		"tftp-server\n":                        "cannot parse",
		good + "tftp-server flash:z alias\n":   "cannot parse",
		good + "tftp-server flash:z 10 more\n": "cannot parse",
	} {
		cfg, err := ParseRunningConfig(config + "end\n")
		if err != nil {
			t.Fatal(err)
		}
		got, err := RunningTFTPServerFile(cfg, "flash:a", "")
		if wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), wantErr) {
				t.Errorf("%q: error = %v, want one with %q", config, err, wantErr)
			}
			continue
		}
		if err != nil || got == nil || got.AccessList != "10" {
			t.Errorf("got %+v, %v", got, err)
		}
		if got, err = RunningTFTPServerFile(cfg, "flash:a", "b"); err != nil || got == nil || got.AccessList != "PHONES" {
			t.Errorf("alias: got %+v, %v", got, err)
		}
	}
	for _, id := range []string{"", "flash:a b", "flash:a alias", "flash:a alias b 10", "flash:a as b"} {
		if f, err := ParseTFTPServerFileID(id); err == nil {
			t.Errorf("id %q was read as %+v", id, f)
		}
	}
}

// The configs here are SYNTHETIC; the rules are cme00's.
func TestBuildTFTPServerFileConfig(t *testing.T) {
	const (
		plain = "tftp-server flash:a\n"
		x     = "tftp-server flash:a alias x\n"
		y     = "tftp-server flash:a alias y 10\n"
	)
	for name, tc := range map[string]struct {
		config, id, acl string
		remove          bool
		want, err       string
	}{
		"create":                  {config: "tftp-server flash:b\n", id: "flash:a", want: "tftp-server flash:a"},
		"unchanged":               {config: x + y, id: "flash:a alias y", acl: "10"},
		"another alias":           {config: x, id: "flash:a alias y", acl: "10", want: "tftp-server flash:a alias y 10"},
		"access list":             {config: x + y, id: "flash:a alias x", acl: "20", want: "no tftp-server flash:a alias x\ntftp-server flash:a alias x 20"},
		"no access list":          {config: x + y, id: "flash:a alias y", want: "no tftp-server flash:a alias y 10\ntftp-server flash:a alias y"},
		"plain over alias":        {config: x, id: "flash:a", err: `the router has "tftp-server flash:a alias x"`},
		"alias over plain":        {config: plain, id: "flash:a alias x", err: `the router has "tftp-server flash:a"`},
		"remove":                  {config: x + y, id: "flash:a alias y", remove: true, want: "no tftp-server flash:a alias y 10"},
		"remove none":             {config: x, id: "flash:a alias y", remove: true},
		"remove plain":            {config: plain + y, id: "flash:a", remove: true, want: "no tftp-server flash:a"},
		"remove plain, not there": {config: x, id: "flash:a", remove: true},
		"remove plain, not first": {config: x + plain, id: "flash:a", remove: true, err: `would remove "tftp-server flash:a alias x" instead`},
	} {
		cfg, err := ParseRunningConfig(tc.config + "end\n")
		if err != nil {
			t.Fatal(err)
		}
		f, err := ParseTFTPServerFileID(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		f.AccessList = tc.acl
		var got string
		if tc.remove {
			got, err = BuildTFTPServerFileDelete(cfg, f.File, f.Alias)
		} else {
			got, err = BuildTFTPServerFileConfig(cfg, f)
		}
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: error = %v, want one with %q", name, err, tc.err)
			}
		} else if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, tc.want)
		}
	}
}
