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
		if sent := BuildTFTPServerFileConfig(nil, got); sent != l.Text {
			t.Errorf("would send %q, want %q", sent, l.Text)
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
		good + "tftp-server flash:a\n":         "two tftp-server lines",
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

func TestBuildTFTPServerFileConfig(t *testing.T) {
	a, b := TFTPServerFile{File: "flash:a", Alias: "x"}, TFTPServerFile{File: "flash:a", Alias: "x", AccessList: "10"}
	for name, tc := range map[string]struct {
		current, desired *TFTPServerFile
		want             string
	}{
		"none":      {nil, nil, ""},
		"unchanged": {&b, &b, ""},
		"create":    {nil, &a, "tftp-server flash:a alias x"},
		"change":    {&a, &b, "no tftp-server flash:a alias x\ntftp-server flash:a alias x 10"},
		"remove":    {&b, nil, "no tftp-server flash:a alias x 10"},
	} {
		if got := BuildTFTPServerFileConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
