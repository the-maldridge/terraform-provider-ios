package client

import (
	"reflect"
	"testing"
)

func TestCanonicalTimestamps(t *testing.T) {
	for s, want := range map[string]string{
		"uptime": "uptime", "datetime": "datetime", "datetime msec": "datetime msec", "datetime show-timezone year  localtime msec": "datetime msec localtime show-timezone year",
		"": "", "uptime msec": "", "datetime ms": "", "datetime msec msec": "", "none": "", "date": "", "datetime\nend": "",
	} {
		if got := CanonicalTimestamps(s); got != want {
			t.Errorf("%q: %q, want %q", s, got, want)
		}
	}
}

func TestServices(t *testing.T) {
	cme00 := Services{PasswordEncryption: ptr(true), SourceRoute: ptr(true), LogTimestamps: "datetime msec", DebugTimestamps: "datetime msec",
		CEF: ptr(true), IPv6CEF: ptr(false), ForwardND: ptr(true), FrameRelaySwitching: ptr(false), MultilinkBundleName: ptr("authenticated"), ModemCountry: ptr("")}
	if got, err := RunningServices(cme00Config(t)); err != nil || !reflect.DeepEqual(got, cme00) {
		t.Errorf("cme00: %+v, %v", got, err)
	}
	none := Services{PasswordEncryption: ptr(false), SourceRoute: ptr(false), LogTimestamps: "none", DebugTimestamps: "none",
		CEF: ptr(false), IPv6CEF: ptr(false), ForwardND: ptr(false), FrameRelaySwitching: ptr(false), MultilinkBundleName: ptr(""), ModemCountry: ptr("")}
	if got, err := RunningServices(parse(t, "no service pad\nservice tcp-keepalives-in\nno service timestamps debug uptime\nno service timestamps log uptime\nno service password-encryption\nno ip source-route\nno ip forward-protocol nd\n")); err != nil || !reflect.DeepEqual(got, none) {
		t.Errorf("none: %+v, %v", got, err)
	}
	for _, line := range []string{"service", "service password-encr", "service timestamps", "service timestamps log", "service timestamps log datetime ms", "service timestamps debug up"} {
		_, err := RunningServices(parse(t, line+"\n"))
		wantErr(t, line, err, "cannot parse")
	}
	for _, tc := range []struct {
		current, desired Services
		want             string
	}{
		{cme00, cme00, ""},
		{cme00, Services{}, ""},
		{cme00, Services{SourceRoute: ptr(false)}, "no ip source-route"},
		{none, cme00, "service password-encryption\nip source-route\nip cef\nip forward-protocol nd\nmultilink bundle-name authenticated\nservice timestamps debug datetime msec\nservice timestamps log datetime msec"},
		{cme00, none, "no service password-encryption\nno ip source-route\nno ip cef\nno ip forward-protocol nd\nno multilink bundle-name\nno service timestamps debug\nno service timestamps log"},
		{cme00, Services{LogTimestamps: "datetime msec localtime"}, "service timestamps log datetime msec localtime"},
	} {
		if got := BuildServicesConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestScheduler(t *testing.T) {
	cme00 := &Scheduler{20000, 1000}
	if got, err := RunningScheduler(cme00Config(t)); err != nil || !reflect.DeepEqual(got, cme00) {
		t.Errorf("cme00: %+v, %v", got, err)
	}
	if got, err := RunningScheduler(parse(t, "no scheduler allocate\n")); err != nil || got != nil {
		t.Errorf("none: %+v, %v", got, err)
	}
	for _, line := range []string{"scheduler", "scheduler alloc", "scheduler allocate", "scheduler allocate 20000", "scheduler allocate 20000 x", "scheduler allocate 1 2 3"} {
		_, err := RunningScheduler(parse(t, line+"\n"))
		wantErr(t, line, err, "cannot parse")
	}
	for _, tc := range []struct {
		current, desired *Scheduler
		want             string
	}{
		{nil, nil, ""}, {cme00, &Scheduler{20000, 1000}, ""}, {nil, cme00, "scheduler allocate 20000 1000"},
		{cme00, &Scheduler{4000, 1000}, "scheduler allocate 4000 1000"}, {cme00, nil, "no scheduler allocate"},
	} {
		if got := BuildSchedulerConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestTokenRemoval(t *testing.T) {
	if got, err := RunningTokenRemoval(cme00Config(t), "default"); err != nil || got == nil || *got != 0 {
		t.Errorf("cme00: %v, %v", got, err)
	}
	const config = "crypto pki token default max-retries 5\ncrypto pki token usbtoken0 removal timeout 60\ncrypto pki trustpoint x\n"
	for token, want := range map[string]*int{"default": nil, "usbtoken0": ptr(60), "usbtoken1": nil, "usbtoken": nil} {
		if got, err := RunningTokenRemoval(parse(t, config), token); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, %v", token, got, err)
		}
	}
	for _, line := range []string{"crypto pki", "crypto pki token", "crypto pki token default", "crypto pki token default remov", "crypto pki token default removal", "crypto pki token default removal timeout", "crypto pki token default removal timeout x",
		"crypto pki token default removal timeout 1\ncrypto pki token default removal timeout 2"} {
		_, err := RunningTokenRemoval(parse(t, line+"\n"), "default")
		wantErr(t, line, err, "cannot parse")
	}
	for _, tc := range []struct {
		current, desired *int
		want             string
	}{
		{nil, nil, ""}, {ptr(0), ptr(0), ""}, {nil, ptr(0), "crypto pki token default removal timeout 0"}, {ptr(0), ptr(60), "crypto pki token default removal timeout 60"}, {ptr(0), nil, "no crypto pki token default removal timeout"},
	} {
		if got := BuildTokenRemovalConfig("default", tc.current, tc.desired); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestBuildServicesGlobals(t *testing.T) {
	current := Services{CEF: ptr(true), IPv6CEF: ptr(false), MultilinkBundleName: ptr("authenticated"), ModemCountry: ptr("mica usa")}
	got := BuildServicesConfig(current, Services{CEF: ptr(false), IPv6CEF: ptr(true), MultilinkBundleName: ptr("endpoint"), ModemCountry: ptr("")})
	want := "no ip cef\nipv6 cef\nmultilink bundle-name endpoint\nno modem country"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
