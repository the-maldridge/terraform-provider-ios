package client

import (
	"slices"
	"strings"
	"testing"
)

func TestRunningEphoneTags(t *testing.T) {
	got, err := RunningEphoneTags(cme00Config(t))
	want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 19}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
	for cfg, want := range map[string]string{
		"hostname a\nend\n":                  "no telephony-service",
		"telephony-service\nephone\nend\n":   `"ephone"`,
		"telephony-service\nephone x\nend\n": `"ephone x"`,
	} {
		lines, err := ParseRunningConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := RunningEphoneTags(lines); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error = %v, want one with %s", cfg, err, want)
		}
	}
}

func TestBuildEphoneReload(t *testing.T) {
	if got := BuildEphoneReload(7, ReloadRestart); got != "ephone 7\nrestart" {
		t.Errorf("got %q", got)
	}
}
