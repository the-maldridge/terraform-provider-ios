package client

import (
	"reflect"
	"testing"
)

// The config here is SYNTHETIC.
func TestCor(t *testing.T) {
	cfg := parse(t, "dial-peer cor custom\n name red\n name blue\n!\ndial-peer cor list both\n member red\n member blue\n!\ndial-peer cor list none\n!\ndial-peer voice 1 pots\n corlist incoming both\n")
	if got, err := RunningCorCustom(cfg); err != nil || !reflect.DeepEqual(got, []string{"blue", "red"}) {
		t.Errorf("custom: %q, %v", got, err)
	}
	for name, want := range map[string][]string{"both": {"blue", "red"}, "none": {}, "other": nil} {
		if got, err := RunningCorList(cfg, name); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %#v, %v, want %#v", name, got, err, want)
		}
	}
	_, err := RunningCorList(parse(t, "dial-peer cor list x\n member\n"), "x")
	wantErr(t, "cut", err, `"member"`)

	for what, tc := range map[string][2]string{
		"new empty":     {BuildCorListConfig("l", nil, []string{}), "dial-peer cor list l"},
		"new":           {BuildCorListConfig("l", nil, []string{"b", "a"}), "dial-peer cor list l\nmember a\nmember b"},
		"change":        {BuildCorListConfig("l", []string{"a", "b"}, []string{"b", "c"}), "dial-peer cor list l\nno member a\nmember c"},
		"same":          {BuildCorCustomConfig([]string{"a"}, []string{"a"}), ""},
		"names":         {BuildCorCustomConfig(nil, []string{"a"}), "dial-peer cor custom\nname a"},
		"delete":        {BuildCorListDelete("l", []string{}), "no dial-peer cor list l"},
		"delete gone":   {BuildCorListDelete("l", nil), ""},
		"delete custom": {BuildCorCustomDelete([]string{"a"}), "no dial-peer cor custom"},
	} {
		if tc[0] != tc[1] {
			t.Errorf("%s: got %q, want %q", what, tc[0], tc[1])
		}
	}
}
