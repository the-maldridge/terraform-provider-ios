package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cme00Output is a recorded command output of cme00.
func cme00Output(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixturesDir, "ios_cme00", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseVersion(t *testing.T) {
	want := Version{
		Version:        "15.1(4)M12a",
		Image:          "C2800NM-ADVENTERPRISEK9_IVS-M",
		BuildDate:      "Tue 04-Oct-16 03:37",
		BootROM:        "12.4(13r)T",
		SystemImage:    "flash:c2800nm-adventerprisek9_ivs-mz.151-4.M12a.bin",
		Model:          "CISCO2811",
		Serial:         "FTX0000A005",
		ConfigRegister: "0x3922",
		Uptime:         "31 minutes",
		RestartedAt:    "02:25:59 UTC Tue Dec 15 2026",
	}
	out := cme00Output(t, "show_version.txt")
	for name, out := range map[string]string{"recorded": out, "CRLF": strings.ReplaceAll(out, "\n", "\r\n")} {
		got, err := ParseVersion(out)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
	// A release that prints no license UDI still names the router.
	i := strings.Index(out, "License Info:")
	got, err := ParseVersion(out[:i])
	if err != nil || got.Model != "2811" {
		t.Errorf("without a UDI: model %q, %v", got.Model, err)
	}
}

func TestParseVersionRejectsOtherOutput(t *testing.T) {
	for name, out := range map[string]string{
		"empty": "",
		"error": "show version\n     ^\n% Invalid input detected at '^' marker.\n",
	} {
		if _, err := ParseVersion(out); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
