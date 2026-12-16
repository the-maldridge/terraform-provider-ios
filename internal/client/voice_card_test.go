package client

import (
	"reflect"
	"testing"
)

// SYNTHETIC: the settings are made up.
func TestVoiceCard(t *testing.T) {
	cfg := parse(t, "voice-card 0\n codec  complexity high\n no local-bypass\n!\nvoice-card 1\n!\n")
	got, err := RunningVoiceCard(cfg, "0")
	want := []string{"codec complexity high", "no local-bypass"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("card 0 = %q, %v, want %q", got, err, want)
	}
	if got, err := RunningVoiceCard(cfg, "1"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("card 1 = %#v, %v, want empty", got, err)
	}
	if got, err := RunningVoiceCard(cfg, "2"); err != nil || got != nil {
		t.Errorf("card 2 = %#v, %v, want nil", got, err)
	}
	for _, c := range []struct {
		current, desired []string
		want             string
	}{
		{want, want, ""},
		{want, []string{"dsp services dspfarm", "local-bypass"}, "voice-card 0\nno codec complexity high\ndsp services dspfarm\nlocal-bypass"},
		{want, nil, "voice-card 0\nno codec complexity high\nlocal-bypass"},
	} {
		if got := BuildVoiceCardConfig("0", c.current, c.desired); got != c.want {
			t.Errorf("%q to %q: %q, want %q", c.current, c.desired, got, c.want)
		}
	}
	for _, config := range []string{"voice-car\n", "voice-card 0\n dsp\n  services\n"} {
		_, err := RunningVoiceCard(parse(t, config), "0")
		wantErr(t, config, err, "cannot parse")
	}
}

// SYNTHETIC: the settings are made up.
func TestMGCP(t *testing.T) {
	cfg := parse(t, "mgcp\nmgcp call-agent 192.0.2.1\nno mgcp timer receive-rtcp\n!\nmgcp profile default\n!\nmgcp profile lab\n call-agent 192.0.2.2\n!\n")
	got, err := RunningMGCP(cfg)
	want := MGCP{
		Settings: []string{"mgcp", "mgcp call-agent 192.0.2.1", "no mgcp timer receive-rtcp"},
		Profiles: map[string][]string{"lab": {"call-agent 192.0.2.2"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, %v, want %#v", got, err, want)
	}
	if got, err := RunningMGCP(parse(t, "mgcp profile default\n!\n")); err != nil || len(got.Settings) != 0 || len(got.Profiles) != 0 {
		t.Errorf("an idle router: %#v, %v", got, err)
	}
	for _, c := range []struct {
		current, desired MGCP
		want             string
	}{
		{want, want, ""},
		{want, MGCP{}, "no mgcp\nno mgcp call-agent 192.0.2.1\nmgcp timer receive-rtcp\nno mgcp profile lab"},
		{MGCP{}, MGCP{Settings: []string{"mgcp"}, Profiles: map[string][]string{"new": {}}}, "mgcp\nmgcp profile new"},
		{MGCP{Profiles: map[string][]string{"default": {"a"}}}, MGCP{}, "mgcp profile default\nno a"},
		{MGCP{}, MGCP{Profiles: map[string][]string{"default": {"a"}}}, "mgcp profile default\na"},
	} {
		if got := BuildMGCPConfig(c.current, c.desired); got != c.want {
			t.Errorf("%v to %v: %q, want %q", c.current, c.desired, got, c.want)
		}
	}
	for _, config := range []string{"mgcp profile\n", "mgcp profile a b\n", "mgcp fax\n t38\n"} {
		_, err := RunningMGCP(parse(t, config))
		wantErr(t, config, err, "cannot parse")
	}
}

// SYNTHETIC: the addresses are made up.
func TestNewInterfaceSettings(t *testing.T) {
	cfg := parse(t, "interface GigabitEthernet0/0\n media-type sfp\n!\ninterface GigabitEthernet0/1\n media-type rj45\n!\n"+
		"interface Serial0/0/0:23\n ip address 192.0.2.1 255.255.255.0\n!\nno ip forward-protocol nd\n")
	for name, want := range map[string]string{"GigabitEthernet0/0": "sfp", "GigabitEthernet0/1": ""} {
		i, err := RunningInterface(cfg, name)
		if err != nil || i.MediaType != want {
			t.Fatalf("%s: %+v, %v, want media type %q", name, i, err, want)
		}
		none := ""
		out, err := BuildInterfaceConfig(*i, InterfaceSettings{MediaType: &none})
		wantOut := ""
		if want != "" {
			wantOut = "interface " + name + "\nno media-type"
		}
		if err != nil || out != wantOut {
			t.Errorf("%s: %q, %v, want %q", name, out, err, wantOut)
		}
	}
	d, err := RunningISDNInterface(cfg, "Serial0/0/0:23")
	if err != nil || d.Address != "192.0.2.1/24" {
		t.Fatalf("D channel: %+v, %v", d, err)
	}
	moved := *d
	moved.Address, moved.Unnumbered = "", "Loopback0"
	if got, want := BuildISDNInterfaceConfig(*d, moved), "interface Serial0/0/0:23\nno ip address\nip unnumbered Loopback0"; got != want {
		t.Errorf("to unnumbered: %q, want %q", got, want)
	}
	if got, want := BuildISDNInterfaceConfig(moved, *d), "interface Serial0/0/0:23\nno ip unnumbered\nip address 192.0.2.1 255.255.255.0"; got != want {
		t.Errorf("back: %q, want %q", got, want)
	}
	s, err := RunningServices(cfg)
	if err != nil || *s.ForwardND {
		t.Fatalf("services: %v, %v", s.ForwardND, err)
	}
	on := true
	if got := BuildServicesConfig(s, Services{ForwardND: &on}); got != "ip forward-protocol nd" {
		t.Errorf("forward-protocol: %q", got)
	}
}
