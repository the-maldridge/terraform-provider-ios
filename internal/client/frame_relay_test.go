package client

import (
	"reflect"
	"testing"
)

// SYNTHETIC: the circuits are made up.
func TestFrameRelay(t *testing.T) {
	cfg := parse(t, "interface Serial0/0/0:1\n encapsulation frame-relay\n frame-relay intf-type dce\n"+
		" frame-relay route 100 interface Serial0/0/1:1 200\n!\ninterface Serial0/0/1:1\n encapsulation frame-relay IETF\n frame-relay lmi-type ansi\n!\ninterface Serial0/0/2:1\n encapsulation ppp\n!\n")
	a, err := RunningFrameRelay(cfg, "Serial0/0/0:1")
	want := &FrameRelay{Interface: "Serial0/0/0:1", IntfType: "dce", Routes: map[int]FrameRelayRoute{100: {"Serial0/0/1:1", 200}}}
	if err != nil || !reflect.DeepEqual(a, want) {
		t.Fatalf("got %+v, %v", a, err)
	}
	if b, err := RunningFrameRelay(cfg, "Serial0/0/1:1"); err != nil || !b.IETF || b.LMIType != "ansi" || b.IntfType != "dte" {
		t.Errorf("got %+v, %v", b, err)
	}
	for _, name := range []string{"Serial0/0/2:1", "Serial0/0/3:1"} {
		if got, err := RunningFrameRelay(cfg, name); err != nil || got != nil {
			t.Errorf("%s: %+v, %v, want none", name, got, err)
		}
	}
	if got := BuildFrameRelayConfig(a, *want); got != "" {
		t.Errorf("unchanged: %q", got)
	}
	create := "interface Serial0/0/0:1\nencapsulation frame-relay\nframe-relay intf-type dce\nframe-relay route 100 interface Serial0/0/1:1 200"
	if got := BuildFrameRelayConfig(nil, *want); got != create {
		t.Errorf("new: %q", got)
	}
	moved := *want
	moved.IETF, moved.Routes = true, map[int]FrameRelayRoute{100: {"Serial0/0/1:1", 201}}
	if got := BuildFrameRelayConfig(a, moved); got != "interface Serial0/0/0:1\nencapsulation frame-relay IETF\nno frame-relay route 100 interface Serial0/0/1:1 200\nframe-relay route 100 interface Serial0/0/1:1 201" {
		t.Errorf("changed: %q", got)
	}
	if got := BuildFrameRelayDelete(a); got != "interface Serial0/0/0:1\nno frame-relay route 100 interface Serial0/0/1:1 200\nno frame-relay intf-type dce\nno encapsulation" {
		t.Errorf("delete: %q", got)
	}
	for _, line := range []string{"encapsulation frame-relay mfr", "encapsulation frame-relay\n frame-relay route 100", "encapsulation frame-relay\n frame-relay intf-type"} {
		_, err := RunningFrameRelay(parse(t, "interface Serial0/0/0:1\n "+line+"\n!\n"), "Serial0/0/0:1")
		wantErr(t, line, err, "cannot parse")
	}
}

// SYNTHETIC: the packages are made up.
func TestLicense(t *testing.T) {
	got, err := RunningLicense(parse(t, "license udi pid X sn Y\nlicense accept end user agreement\nlicense boot suite B\nlicense boot module c2900 technology-package uck9\n"))
	want := License{Boot: []string{"module c2900 technology-package uck9", "suite B"}, Accept: true}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, tc := range []struct {
		current, desired License
		want             string
	}{
		{want, want, ""},
		{want, License{Boot: []string{"suite B"}, Accept: true}, "no license boot module c2900 technology-package uck9"},
		{License{}, License{Boot: []string{"suite B"}, Accept: true}, "license accept end user agreement\nlicense boot suite B"},
		{want, License{}, "no license boot module c2900 technology-package uck9\nno license boot suite B\nno license accept end user agreement"},
	} {
		if got, err := BuildLicenseConfig(tc.current, tc.desired); err != nil || got != tc.want {
			t.Errorf("%v: %q, %v, want %q", tc.desired, got, err, tc.want)
		}
	}
	_, err = BuildLicenseConfig(License{}, License{Boot: []string{"suite B"}})
	wantErr(t, "not accepted", err, "accept_end_user_agreement")
	_, err = RunningLicense(parse(t, "license boot suite\n"))
	wantErr(t, "cut", err, "cannot parse")
}
