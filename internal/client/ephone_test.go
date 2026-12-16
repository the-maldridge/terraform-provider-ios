package client

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeMAC(t *testing.T) {
	for _, s := range []string{"0011.2233.AABB", "0011.2233.aabb", "00:11:22:33:aa:bb", "00-11-22-33-AA-BB", "00112233aabb"} {
		if got, err := NormalizeMAC(s); err != nil || got != "0011.2233.AABB" {
			t.Errorf("%q: %q, %v", s, got, err)
		}
	}
	for _, s := range []string{"", "0011.2233", "0011.2233.AABG", "00:11:22:33:aa:bb:cc", "0011 2233 AABB"} {
		if got, err := NormalizeMAC(s); err == nil {
			t.Errorf("%q was accepted as %q", s, got)
		}
	}
}

func TestRunningEphone(t *testing.T) {
	cfg := cme00Config(t)
	for tag, want := range map[int]*Ephone{
		1:  {Tag: 1, MAC: "FCFB.FB10.B69B", Type: "7911", Buttons: map[int]int{1: 1}, SecurityMode: "none"},
		11: {Tag: 11, MAC: "44D3.CA7B.8369", Type: "7925", Buttons: map[int]int{1: 11}, MaxCallsPerButton: 4, SecurityMode: "none"},
		19: {Tag: 19, MAC: "0004.F2F2.0AB3", Type: "7937", Buttons: map[int]int{1: 19}, SecurityMode: "none"},
		18: nil,
	} {
		got, err := RunningEphone(cfg, tag)
		if err != nil {
			t.Errorf("%d: %v", tag, err)
		} else if !reflect.DeepEqual(got, want) {
			t.Errorf("%d: got %+v, want %+v", tag, got, want)
		}
	}
}

// The configs here are SYNTHETIC.
func TestRunningEphoneForms(t *testing.T) {
	for name, tc := range map[string]struct {
		block string
		want  *Ephone
		err   string
	}{
		"two buttons, other settings": {
			block: " username \"x\" password y\n button  1:5 2:6\n pin 1234\n",
			want:  &Ephone{Tag: 5, Buttons: map[int]int{1: 5, 2: 6}, SecurityMode: "none"},
		},
		"empty":        {block: "", want: &Ephone{Tag: 5, Buttons: map[int]int{}, SecurityMode: "none"}},
		"mac cut":      {block: " mac-address 0011.22\n", err: `"mac-address 0011.22"`},
		"mac missing":  {block: " mac-address\n", err: `"mac-address"`},
		"keyword cut":  {block: " max-calls\n", err: `"max-calls"`},
		"calls bad":    {block: " max-calls-per-button x\n", err: `"max-calls-per-button x"`},
		"button cut":   {block: " button  1:\n", err: "only ordinary buttons"},
		"button bare":  {block: " button\n", err: `"button"`},
		"overlay":      {block: " button  1o5,6\n", err: "only ordinary buttons"},
		"type, add-on": {block: " type 7960 addon 1 7914\n", err: "more than this provider supports"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := ParseRunningConfig("ephone-dn  5\n number 1\nephone  50\n type 7911\nephone  5\n" + tc.block + "end\n")
			if err != nil {
				t.Fatal(err)
			}
			got, err := RunningEphone(cfg, 5)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error = %v, want one with %s", err, tc.err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

func TestBuildEphoneConfig(t *testing.T) {
	base := func(f func(*Ephone)) *Ephone {
		e := &Ephone{Tag: 5, MAC: "0011.2233.AABB", Type: "7911", Buttons: map[int]int{1: 5, 2: 6}, MaxCallsPerButton: 4, SecurityMode: "none"}
		if f != nil {
			f(e)
		}
		return e
	}
	for name, tc := range map[string]struct {
		current *Ephone
		desired *Ephone
		want    string
	}{
		"create":                  {nil, base(nil), "ephone 5\ndevice-security-mode none\nmac-address 0011.2233.AABB\nmax-calls-per-button 4\ntype 7911\nbutton 1:5 2:6"},
		"create, bare":            {nil, &Ephone{Tag: 5}, "ephone 5"},
		"unchanged":               {base(nil), base(nil), ""},
		"security mode not given": {base(nil), base(func(e *Ephone) { e.SecurityMode = "" }), ""},
		"new phone":               {base(nil), base(func(e *Ephone) { e.MAC = "0011.2233.CCDD" }), "ephone 5\nmac-address 0011.2233.CCDD"},
		"defaults": {base(nil), base(func(e *Ephone) { e.Type, e.MaxCallsPerButton = "", 0 }),
			"ephone 5\nno max-calls-per-button\nno type"},
		"add a button":    {base(nil), base(func(e *Ephone) { e.Buttons = map[int]int{1: 5, 2: 6, 3: 7} }), "ephone 5\nbutton 3:7"},
		"remove a button": {base(nil), base(func(e *Ephone) { e.Buttons = map[int]int{1: 5} }), "ephone 5\nno button 2:6"},
		"change a button": {base(nil), base(func(e *Ephone) { e.Buttons = map[int]int{1: 5, 2: 7} }), "ephone 5\nno button 2:6\nbutton 2:7"},
		"trade buttons":   {base(nil), base(func(e *Ephone) { e.Buttons = map[int]int{1: 6, 2: 5} }), "ephone 5\nno button 1:5 2:6\nbutton 1:6 2:5"},
		"no buttons":      {base(nil), base(func(e *Ephone) { e.Buttons = nil }), "ephone 5\nno button 1:5 2:6"},
	} {
		if got := BuildEphoneConfig(tc.current, *tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
