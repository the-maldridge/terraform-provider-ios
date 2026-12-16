package client

import (
	"reflect"
	"strings"
	"testing"
)

func TestTrustedAddress(t *testing.T) {
	for s, want := range map[string]string{
		"192.0.2.1": "192.0.2.1", "192.0.2.0/24": "192.0.2.0/24", "192.0.2.1/32": "192.0.2.1", "0.0.0.0/0": "0.0.0.0/0",
		"": "", "192.0.2.1/24": "", "192.0.2": "", "2001:db8::1": "", "2001:db8::/32": "", "192.0.2.0 255.255.255.0": "", "192.0.2.0/33": "",
	} {
		if got, err := TrustedAddress(s); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v, want %q", s, got, err, want)
		}
	}
}

func TestRunningVoiceServiceVoIP(t *testing.T) {
	got, err := RunningVoiceServiceVoIP(cme00Config(t))
	want := VoiceServiceVoIP{
		TrustedAddresses: []string{"172.16.34.19"},
		AllowConnections: []string{"h323 to sip", "sip to h323", "sip to sip"},
		BindControl:      "FastEthernet0/0", BindMedia: "FastEthernet0/0",
		RedirectIP2IP: new(bool),
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	none := VoiceServiceVoIP{TrustedAddresses: []string{}, AllowConnections: []string{}, RedirectIP2IP: new(bool)}
	if got, err := RunningVoiceServiceVoIP(Lines{}); err != nil || !reflect.DeepEqual(got, none) {
		t.Errorf("none: %+v, %v", got, err)
	}
	// Without its settings, cme00 would get them back as they were.
	if got, want := BuildVoiceServiceVoIPConfig(none, got), "voice service voip\nip address trusted list\nipv4 172.16.34.19\n"+
		"voice service voip\nallow-connections h323 to sip\nallow-connections sip to h323\nallow-connections sip to sip\n"+
		"voice service voip\nsip\nbind control source-interface FastEthernet0/0\nbind media source-interface FastEthernet0/0"; got != want {
		t.Errorf("would send %q, want %q", got, want)
	}
}

// The configs here are SYNTHETIC.
func TestRunningVoiceServiceVoIPForms(t *testing.T) {
	const ok = ""
	for block, want := range map[string]string{
		" no ip address trusted authenticate\n ip address trusted list\n  ipv4 192.0.2.0 255.255.255.0\n  ipv6 2001:DB8::1\n fax protocol t38\n sip\n  registrar server\n": ok,
		" fax\n":                                     "cannot parse",
		" fax protocol\n":                            "cannot parse",
		" ip address trusted\n":                      "cannot parse",
		" ip address trusted list\n  ipv4\n":         "cannot parse",
		" ip address trusted list\n  ipv4 192.0.2\n": "cannot parse",
		" ip address trusted list\n  ipv4 192.0.2.0 255.0.255.0\n": "cannot parse",
		" ip address trusted list\n  ipv4 192.0.2.0 255.255\n":     "cannot parse",
		" allow-connections\n":                                                 "cannot parse",
		" allow-connections sip to\n":                                          "cannot parse",
		" sip\n  bind\n":                                                       "cannot parse",
		" sip\n  bind control source-interface\n":                              "cannot parse",
		" sip\n  bind all source-interface FastEthernet0/0\n":                  "does not support",
		" sip\n  bind media source-interface FastEthernet0/0 ipv4-address x\n": "does not support",
	} {
		cfg, err := ParseRunningConfig("voice service voip\n" + block + "!\nend\n")
		if err != nil {
			t.Fatal(err)
		}
		got, err := RunningVoiceServiceVoIP(cfg)
		if want == ok {
			if err != nil || !reflect.DeepEqual(got.TrustedAddresses, []string{"192.0.2.0/24"}) {
				t.Errorf("%q: %+v, %v", block, got, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %+v, %v, want an error with %q", block, got, err, want)
		}
	}
}

func TestBuildVoiceServiceVoIPConfig(t *testing.T) {
	current := VoiceServiceVoIP{TrustedAddresses: []string{"192.0.2.1", "192.0.2.2"}, AllowConnections: []string{"sip to sip"}, BindControl: "Loopback0", BindMedia: "Loopback0"}
	for name, tc := range map[string]struct {
		desired VoiceServiceVoIP
		want    string
	}{
		"unchanged":     {current, ""},
		"nothing asked": {VoiceServiceVoIP{}, ""},
		"other order":   {VoiceServiceVoIP{TrustedAddresses: []string{"192.0.2.2", "192.0.2.1"}}, ""},
		"replace":       {VoiceServiceVoIP{TrustedAddresses: []string{"192.0.2.1", "198.51.100.0/24"}}, "voice service voip\nip address trusted list\nipv4 198.51.100.0 255.255.255.0\nno ipv4 192.0.2.2"},
		"empty list":    {VoiceServiceVoIP{AllowConnections: []string{}}, "voice service voip\nno allow-connections sip to sip"},
		"fax":           {VoiceServiceVoIP{FaxProtocol: "none"}, "voice service voip\nfax protocol none"},
		"one bind":      {VoiceServiceVoIP{BindMedia: "FastEthernet0/0"}, "voice service voip\nsip\nbind media source-interface FastEthernet0/0"},
	} {
		// The binds are settings that "" removes: keep them unless the
		// case is about them.
		desired := tc.desired
		if desired.BindControl == "" {
			desired.BindControl = current.BindControl
		}
		if desired.BindMedia == "" {
			desired.BindMedia = current.BindMedia
		}
		if got := BuildVoiceServiceVoIPConfig(current, desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if got, want := BuildVoiceServiceVoIPConfig(current, VoiceServiceVoIP{BindMedia: "Loopback0", FaxProtocol: ""}), "voice service voip\nsip\nno bind control source-interface Loopback0"; got != want {
		t.Errorf("a bind left out: got %q, want %q", got, want)
	}
	if got, want := BuildVoiceServiceVoIPClear(current), "voice service voip\nip address trusted list\nno ipv4 192.0.2.1\nno ipv4 192.0.2.2\n"+
		"voice service voip\nno allow-connections sip to sip\nvoice service voip\nsip\nno bind control source-interface Loopback0\nno bind media source-interface Loopback0"; got != want {
		t.Errorf("clear: got %q, want %q", got, want)
	}
	if got := BuildVoiceServiceVoIPClear(VoiceServiceVoIP{FaxProtocol: "none"}); got != "voice service voip\nno fax protocol" {
		t.Errorf("clearing fax: %q", got)
	}
	if got := BuildVoiceServiceVoIPClear(VoiceServiceVoIP{}); got != "" {
		t.Errorf("clearing nothing: %q", got)
	}
}
