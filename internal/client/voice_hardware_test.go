package client

import (
	"reflect"
	"strings"
	"testing"
)

func TestVoiceHardwareFromCME00(t *testing.T) {
	cfg := cme00Config(t)
	for slot, want := range map[CardSlot]string{"0/0": "t1", "0/1": "", "0": ""} {
		if got, err := RunningCardType(cfg, slot); err != nil || got != want {
			t.Errorf("card %s: %q, %v, want %q", slot, got, err, want)
		}
	}
	want := NetworkClock{Participate: []string{"wic 0"}, Select: map[int]string{8: "T1 0/0/1"}}
	if got, err := RunningNetworkClock(cfg); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("clock: %+v, %v, want %+v", got, err, want)
	}
	if got, err := RunningISDNSwitchType(cfg); err != nil || got != "primary-ni" {
		t.Errorf("switch type: %q, %v", got, err)
	}
}

// A line that is cut short is an error for the setting it belongs to.
// The configs here are SYNTHETIC.
func TestVoiceHardwareHalfRead(t *testing.T) {
	card := func(c Lines) error { _, err := RunningCardType(c, "0/0"); return err }
	clock := func(c Lines) error { _, err := RunningNetworkClock(c); return err }
	isdn := func(c Lines) error { _, err := RunningISDNSwitchType(c); return err }
	for line, read := range map[string]func(Lines) error{
		"card ty":                         card,
		"card type":                       card,
		"card type t1":                    card,
		"network-clock-part":              clock,
		"network-clock-participate wic":   clock,
		"network-clock-select 8":          clock,
		"network-clock-select 8 T1":       clock,
		"network-clock-select x T1 0/0/1": clock,
		"network-clock-select 1 T1 0/0/0\nnetwork-clock-select 1 T1 0/0/1": clock,
		"isdn switch-type": isdn,
		"isdn sw":          isdn,
	} {
		cfg, err := ParseRunningConfig("hostname a\n" + line + "\nend\n")
		if err != nil {
			t.Fatal(err)
		}
		if err := read(cfg); err == nil || !strings.Contains(err.Error(), "cannot parse") {
			t.Errorf("%q: error = %v", line, err)
		}
	}
	// What this does not manage is no error.
	cfg, err := ParseRunningConfig("card type e1 1\nno network-clock-participate slot 1\nisdn logging\ninterface Serial0/0/0:23\n isdn switch-type primary-ni\nend\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := RunningCardType(cfg, "1"); err != nil || got != "e1" {
		t.Errorf("card 1: %q, %v", got, err)
	}
	if got, err := RunningNetworkClock(cfg); err != nil || len(got.Participate)+len(got.Select) != 0 {
		t.Errorf("clock: %+v, %v", got, err)
	}
	if got, err := RunningISDNSwitchType(cfg); err != nil || got != "" {
		t.Errorf("switch type: %q, %v", got, err)
	}
}

func TestBuildVoiceHardwareConfig(t *testing.T) {
	old := NetworkClock{Participate: []string{"wic 0"}, Select: map[int]string{1: "T1 0/0/0", 8: "T1 0/0/1"}}
	for name, tc := range map[string]struct{ got, want string }{
		"card set":       {BuildCardTypeConfig("0/0", "", "t1"), "card type t1 0 0"},
		"card same":      {BuildCardTypeConfig("0/0", "t1", "t1"), ""},
		"card change":    {BuildCardTypeConfig("1", "t1", "e1"), "no card type t1 1\ncard type e1 1"},
		"card remove":    {BuildCardTypeConfig("0/0", "t1", ""), "no card type t1 0 0"},
		"card none":      {BuildCardTypeConfig("0/0", "", ""), ""},
		"clock same":     {BuildNetworkClockConfig(old, old), ""},
		"clock internal": {BuildNetworkClockConfig(old, NetworkClock{Participate: []string{"wic 0"}}), "no network-clock-select 1 T1 0/0/0\nno network-clock-select 8 T1 0/0/1"},
		"clock set":      {BuildNetworkClockConfig(NetworkClock{}, old), "network-clock-participate wic 0\nnetwork-clock-select 1 T1 0/0/0\nnetwork-clock-select 8 T1 0/0/1"},
		"clock move": {
			BuildNetworkClockConfig(old, NetworkClock{Participate: []string{"wic 1"}, Select: map[int]string{1: "T1 0/1/0", 8: "T1 0/0/1"}}),
			"no network-clock-select 1 T1 0/0/0\nno network-clock-participate wic 0\nnetwork-clock-participate wic 1\nnetwork-clock-select 1 T1 0/1/0",
		},
		"isdn same":   {BuildISDNSwitchTypeConfig("primary-ni", "primary-ni"), ""},
		"isdn change": {BuildISDNSwitchTypeConfig("primary-ni", "primary-5ess"), "isdn switch-type primary-5ess"},
		"isdn remove": {BuildISDNSwitchTypeConfig("primary-ni", ""), "no isdn switch-type primary-ni"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", name, tc.got, tc.want)
		}
	}
}
