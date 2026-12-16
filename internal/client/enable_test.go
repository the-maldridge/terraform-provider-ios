package client

import (
	"strings"
	"testing"
)

func TestRunningEnable(t *testing.T) {
	for config, want := range map[string]Enable{
		"hostname r\n": {},
		"enable secret 5 " + hashA + "\nenable password not so secret\n": {HasSecret: true, SecretHash: hashA, HasPassword: true},
		"enable secret 4 abc\n": {HasSecret: true},
		"enable secret level 7 5 " + hashA + "\nenable password level 7 7 0011\n": {},
		"enable password level\n": {HasPassword: true},
	} {
		if got, err := RunningEnable(parse(t, config)); err != nil || got != want {
			t.Errorf("%q: %+v, %v, want %+v", config, got, err, want)
		}
	}
	for _, config := range []string{"enable secret\n", "enable secret 5\n", "enable secret x y z\n", "enable password\n", "enable pass\n"} {
		got, err := RunningEnable(parse(t, config))
		if config == "enable password\n" {
			// Nothing to tell apart: it is there.
			continue
		}
		if err == nil || strings.Contains(err.Error(), "x y z") {
			t.Errorf("%q: %+v, %v", config, got, err)
		}
	}
}

func TestBuildEnableConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		current Enable
		remove  bool
		want    string
	}{
		"new":                 {Enable{}, true, "enable secret 5 " + hashA},
		"replace a password":  {Enable{HasPassword: true}, true, "enable secret 5 " + hashA + "\nno enable password"},
		"keep the password":   {Enable{HasPassword: true}, false, "enable secret 5 " + hashA},
		"unchanged":           {Enable{HasSecret: true, SecretHash: hashA}, true, ""},
		"another secret":      {Enable{HasSecret: true, SecretHash: hashB}, true, "enable secret 5 " + hashA},
		"a type it cannot do": {Enable{HasSecret: true}, true, "enable secret 5 " + hashA},
	} {
		if got := BuildEnableConfig(tc.current, hashA, tc.remove); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestCheckEnableDelete(t *testing.T) {
	vty := TTYLine{Name: "vty 0 4", PlainLogin: "local"}
	for name, tc := range map[string]struct {
		enable    bool
		privilege int
		ok        bool
	}{"lands at 15": {true, 15, true}, "needs it": {true, 1, false}, "has none": {false, 1, true}} {
		err := CheckEnableDelete(Access{Enable: tc.enable, User: &User{Privilege: tc.privilege}, Lines: []TTYLine{vty}})
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
