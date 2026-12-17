package client

import (
	"reflect"
	"strings"
	"testing"
)

func TestTimeslots(t *testing.T) {
	for s, want := range map[string]string{
		"1-4,24": "1-4,24", "24": "24", "1-24": "1-24", "3,2,1,24": "1-3,24", "1-3,2-5,24": "1-5,24", "1-23,24": "1-24",
		"": "", "0-4": "", "1-25": "", "5-3": "", "1,,2": "", "1-": "", "a": "", "1 2": "", "1-2-3": "",
	} {
		got, err := Timeslots(s)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v, want %q", s, got, err, want)
		}
	}
}

func TestRunningControllerT1(t *testing.T) {
	cfg := cme00Config(t)
	up := false
	for name, want := range map[string]*ControllerT1{
		"0/0/0": {Controller: "0/0/0", Description: "T1 Tie to TDM Core", CableLength: "short 110", Framing: "esf", LineCode: "b8zs", ClockSource: "line", PRITimeslots: "1-4,24", Shutdown: &up},
		"0/0/1": {Controller: "0/0/1", CableLength: "short 110", Framing: "esf", LineCode: "b8zs", ClockSource: "line", Shutdown: &up},
		"0/0/2": nil,
	} {
		got, err := RunningControllerT1(cfg, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if (got == nil) != (want == nil) || got != nil && !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

// The configs here are SYNTHETIC; "framing SF" is how cme00 prints it.
func TestRunningControllerT1Forms(t *testing.T) {
	for block, want := range map[string]string{
		" framing SF\n clock source internal\n linecode ami\n cablelength long 0db\n channel-group 0 timeslots 1\n": "",
		" clock source line primary\n":             "more than this provider supports",
		" pri-group timeslots 1-24 service mgcp\n": "more than this provider supports",
		" pri-group timeslots 1-99\n":              "cannot parse",
		" pri-group timeslots\n":                   "cannot parse",
		" pri-group\n":                             "cannot parse",
		" clock\n":                                 "cannot parse",
		" framing\n":                               "cannot parse",
		" ds0-group 0 timeslots 1\n":               "cannot parse",
		" ds0-group 0 timeslots 1 type\n":          "cannot parse",
		" ds0-group x timeslots 1 type none\n":     "cannot parse",
		" ds0-group 0 timeslots 99 type none\n":    "cannot parse",
		" ds0-group\n":                             "cannot parse",
		" cablelength\n":                           "cannot parse",
		" description\n":                           "cannot parse",
	} {
		cfg, err := ParseRunningConfig("controller T1 1/0\n" + block + "!\nend\n")
		if err != nil {
			t.Fatal(err)
		}
		got, err := RunningControllerT1(cfg, "1/0")
		if want != "" {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%q: error = %v, want one with %q", block, err, want)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, &ControllerT1{Controller: "1/0", CableLength: "long 0db", Framing: "sf", LineCode: "ami", ClockSource: "internal", ChannelGroups: map[int]string{0: "1"}, Shutdown: new(bool)}) {
			t.Errorf("%q: got %+v, %v", block, got, err)
		}
	}
}

func TestBuildControllerT1Config(t *testing.T) {
	cfg := cme00Config(t)
	pri := ControllerT1{Controller: "0/0/0", Description: "T1 Tie to TDM Core", CableLength: "short 110", Framing: "esf", LineCode: "b8zs", ClockSource: "line", PRITimeslots: "1-4,24"}
	with := func(f func(*ControllerT1)) ControllerT1 { c := pri; f(&c); return c }
	for name, tc := range map[string]struct {
		desired   ControllerT1
		want, err string
	}{
		"unchanged":          {desired: pri},
		"cablelength kept":   {desired: with(func(c *ControllerT1) { c.CableLength = "" })},
		"settings":           {desired: with(func(c *ControllerT1) { c.Description, c.CableLength, c.ClockSource = "", "long 0db", "internal" }), want: "controller T1 0/0/0\nno description\nno cablelength\nclock source internal"},
		"line":               {desired: with(func(c *ControllerT1) { c.Description, c.Framing, c.LineCode = "New", "sf", "ami" }), want: "controller T1 0/0/0\ndescription New\nframing sf\nlinecode ami"},
		"timeslots":          {desired: with(func(c *ControllerT1) { c.PRITimeslots = "1-8,24" }), want: "controller T1 0/0/0\nvoice-port 0/0/0:23\nshutdown\ncontroller T1 0/0/0\nno pri-group timeslots 1-4,24\npri-group timeslots 1-8,24\ndial-peer voice 9999 pots\nport 0/0/0:23"},
		"no PRI, in use":     {desired: with(func(c *ControllerT1) { c.PRITimeslots = "" }), err: "dial-peer voice 9999 pots still uses voice port 0/0/0:23"},
		"new PRI":            {desired: ControllerT1{Controller: "0/0/1", Framing: "esf", LineCode: "b8zs", ClockSource: "line", PRITimeslots: "1-2,24"}, want: "controller T1 0/0/1\npri-group timeslots 1-2,24"},
		"no such controller": {desired: ControllerT1{Controller: "0/0/2"}, err: "has no controller T1 0/0/2"},
	} {
		got, err := BuildControllerT1Config(cfg, tc.desired)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: error = %v, want one with %q", name, err, tc.err)
			}
		} else if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, tc.want)
		}
	}
	if _, err := BuildControllerT1Clear(cfg, "0/0/0"); err == nil || !strings.Contains(err.Error(), "9999") {
		t.Errorf("clearing a PRI in use: %v", err)
	}
	for name, want := range map[string]string{"0/0/1": "controller T1 0/0/1\nno cablelength", "0/0/2": ""} {
		if got, err := BuildControllerT1Clear(cfg, name); err != nil || got != want {
			t.Errorf("clearing %s: %q, %v", name, got, err)
		}
	}
}

// The config here is SYNTHETIC.
func TestControllerT1DS0Groups(t *testing.T) {
	cfg, err := ParseRunningConfig("controller T1 1/0\n ds0-group 0 timeslots 1 type fxs-loop-start\n ds0-group 1 timeslots 2-3 type e&m-fgd dtmf dnis\n shutdown\n!\n" +
		"voice-port 1/0:0\n!\nvoice-port 1/0:1\n!\ndial-peer voice 100 pots\n port 1/0:0\n!\nend\n")
	if err != nil {
		t.Fatal(err)
	}
	got, err := RunningControllerT1(cfg, "1/0")
	if err != nil {
		t.Fatal(err)
	}
	first, second := DS0Group{"1", "fxs-loop-start"}, DS0Group{"2-3", "e&m-fgd dtmf dnis"}
	if want := map[int]DS0Group{0: first, 1: second}; !reflect.DeepEqual(got.DS0Groups, want) || !*got.Shutdown {
		t.Fatalf("got %+v", got)
	}
	up := false
	with := func(groups map[int]DS0Group) ControllerT1 {
		c := *got
		c.DS0Groups = groups
		return c
	}
	noShut := *got
	noShut.Shutdown = &up
	kept := *got
	kept.Shutdown = nil
	for name, tc := range map[string]struct {
		desired   ControllerT1
		want, err string
	}{
		"unchanged":     {desired: *got},
		"shutdown kept": {desired: kept},
		"no shutdown":   {desired: noShut, want: "controller T1 1/0\nno shutdown"},
		"add":           {desired: with(map[int]DS0Group{0: first, 1: second, 2: {"4", "none"}}), want: "controller T1 1/0\nds0-group 2 timeslots 4 type none"},
		"remove":        {desired: with(map[int]DS0Group{0: first}), want: "controller T1 1/0\nvoice-port 1/0:1\nshutdown\ncontroller T1 1/0\nno ds0-group 1"},
		"change in use": {desired: with(map[int]DS0Group{0: {"1", "fxs-ground-start"}, 1: second}), want: "controller T1 1/0\nvoice-port 1/0:0\nshutdown\ncontroller T1 1/0\nno ds0-group 0\nds0-group 0 timeslots 1 type fxs-ground-start\ndial-peer voice 100 pots\nport 1/0:0"},
		"remove in use": {desired: with(map[int]DS0Group{1: second}), err: "dial-peer voice 100 pots still uses voice port 1/0:0"},
	} {
		out, err := BuildControllerT1Config(cfg, tc.desired)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: error = %v, want one with %q", name, err, tc.err)
			}
		} else if err != nil || out != tc.want {
			t.Errorf("%s: got %q, %v, want %q", name, out, err, tc.want)
		}
	}
}

// The configs here are SYNTHETIC.
func TestISDNInterface(t *testing.T) {
	got, err := RunningISDNInterface(cme00Config(t), "Serial0/0/0:23")
	on, off := true, false
	if want := (&ISDNInterface{Interface: "Serial0/0/0:23", SwitchType: "primary-ni", IncomingVoice: "voice", Emulate: "user", CallingName: &off, NegotiateB: &off,
		SendAlerting: &off, DisplayIE: &on, ConnectedNumber: &on, NumberMaps: []string{}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("cme00: %+v, %v, want %+v", got, err, want)
	}
	const name = "Serial1/0:23"
	for block, want := range map[string]string{
		" isdn switch-type primary-5ess\n isdn incoming-voice modem\n":               "interface Serial1/0:23\nisdn switch-type primary-ni\nisdn incoming-voice voice\nno cdp enable",
		" isdn switch-type primary-ni\n no cdp enable\n":                             "interface Serial1/0:23\nisdn incoming-voice voice",
		" isdn switch-type primary-ni\n isdn incoming-voice voice\n no cdp enable\n": "",
		" description To a  PBX\n isdn switch-type primary-ni\n isdn protocol-emulate network\n isdn incoming-voice voice\n isdn supp-service name calling\n isdn negotiate-bchan\n isdn send-alerting\n no isdn outgoing display-ie\n no isdn outgoing ie connected-number \n isdn map address .* plan isdn type national\n no cdp enable\n": "interface Serial1/0:23\nno description\n" +
			"isdn protocol-emulate user\nno isdn supp-service name calling\nno isdn negotiate-bchan\nno isdn send-alerting\nisdn outgoing display-ie\nisdn outgoing ie connected-number\nno isdn map address .* plan isdn type national",
		" isdn map address .*\n":               "error",
		" isdn map\n":                          "error",
		" no isdn outgoing ie\n":               "error",
		" isdn negotiate-bchan resend-setup\n": "error",
		" isdn protocol-emulate\n":             "error",
		" isdn protocol-emulate netw\n":        "error",
		" isdn supp-service name\n":            "error",
		" description\n":                       "error",
		" isdn incoming-voice\n":               "error",
		" isdn incoming-voice modem 56\n":      "error",
		" isdn switch-type\n":                  "error",
		" isdn\n":                              "error",
		" no cdp\n":                            "error",
	} {
		cfg, err := ParseRunningConfig("isdn switch-type primary-ni\n!\ninterface " + name + "\n" + block + "!\nend\n")
		if err != nil {
			t.Fatal(err)
		}
		got, err := BuildISDNInterfaceClear(cfg, name)
		if want == "error" {
			if err == nil {
				t.Errorf("%q was read: %q", block, got)
			}
		} else if err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", block, got, err, want)
		}
		if got, err := BuildISDNInterfaceClear(cfg, "Serial1/1:23"); err != nil || got != "" {
			t.Errorf("missing interface: %q, %v", got, err)
		}
	}
	maps := func(m ...string) ISDNInterface { return ISDNInterface{Interface: name, NumberMaps: m} }
	a, b, c := "1.* plan isdn type national", "2.* plan isdn type local", "3.* transparent"
	if got, want := BuildISDNInterfaceConfig(maps(a, b), maps(a, c, b)), "interface Serial1/0:23\nno isdn map address "+b+"\nisdn map address "+c+"\nisdn map address "+b; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := BuildISDNInterfaceConfig(maps(a), maps()); got != "" {
		t.Errorf("maps left to the router: %q", got)
	}
	// What is left to the router is not touched.
	set := ISDNInterface{Interface: name, Description: "PBX", Emulate: "network", CallingName: &on, NegotiateB: &on}
	if got := BuildISDNInterfaceConfig(ISDNInterface{}, set); got != "interface Serial1/0:23\ndescription PBX\nisdn protocol-emulate network\nisdn supp-service name calling\nisdn negotiate-bchan" {
		t.Errorf("got %q", got)
	}
	if got := BuildISDNInterfaceConfig(set, ISDNInterface{Interface: name, Description: "PBX"}); got != "" {
		t.Errorf("got %q", got)
	}
	if got := BuildISDNInterfaceConfig(ISDNInterface{IncomingVoice: "voice"}, ISDNInterface{Interface: name, CDP: true}); got != "interface Serial1/0:23\nno isdn incoming-voice voice\ncdp enable" {
		t.Errorf("got %q", got)
	}
}

// A cable length that was set goes with the rest.
func TestControllerT1ClearCableLength(t *testing.T) {
	cfg := syntheticConfig(t, "controller T1 1/0\n cablelength short 110\n")
	got, err := BuildControllerT1Clear(cfg, "1/0")
	check(t, "clear", got, err, "controller T1 1/0\nno cablelength", "")
}

// SYNTHETIC: the groups are made up.
func TestControllerT1ChannelGroups(t *testing.T) {
	cfg := parse(t, "controller T1 0/0/1\n cablelength short 110\n channel-group 1 timeslots 1-17\n pri-group timeslots 18-24\n!\n")
	c, err := RunningControllerT1(cfg, "0/0/1")
	if err != nil || len(c.ChannelGroups) != 1 || c.ChannelGroups[1] != "1-17" || c.PRITimeslots != "18-24" {
		t.Fatalf("got %+v, %v", c, err)
	}
	for _, tc := range []struct {
		groups map[int]string
		want   string
	}{
		{map[int]string{1: "1-17"}, ""},
		{map[int]string{1: "1-4"}, "controller T1 0/0/1\nno channel-group 1\nchannel-group 1 timeslots 1-4"},
		{map[int]string{2: "1-17"}, "controller T1 0/0/1\nno channel-group 1\nchannel-group 2 timeslots 1-17"},
		{nil, "controller T1 0/0/1\nno channel-group 1"},
	} {
		desired := *c
		desired.ChannelGroups = tc.groups
		got, err := BuildControllerT1Config(cfg, desired)
		if err != nil || got != tc.want {
			t.Errorf("%v: %q, %v, want %q", tc.groups, got, err, tc.want)
		}
	}
	for _, line := range []string{"channel-group 1 timeslots 1-24 speed 56", "channel-group 1", "channel-group x timeslots 1", "channel-gr"} {
		if _, err := RunningControllerT1(parse(t, "controller T1 0/0/1\n "+line+"\n!\n"), "0/0/1"); err == nil {
			t.Errorf("%q: no error", line)
		}
	}
}
