package provider

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// emulateTrunk makes f treat T1 controllers, their PRIs and what uses
// them as cme00 does: a pri-group makes an interface and a voice port, is
// not changed in place, goes only once the voice port is shut down, and
// takes the voice port off the dial peers when it goes.
func emulateTrunk(f *fakeRouter) {
	newBlock := func(ctl string) (iface, port []string) {
		return []string{"interface Serial" + ctl + ":23", " no ip address", " encapsulation hdlc", " isdn switch-type primary-ni", " isdn incoming-voice voice", " no cdp enable", "!"},
			[]string{"voice-port " + ctl + ":23", " local-alerting", "!"}
	}
	header := regexp.MustCompile(`^(controller|interface|voice-port|dial-peer) `)
	hidden := []string{"framing esf", "linecode b8zs", "clock source line", "cdp enable"}
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		block := func(head string) (start, end int) {
			start = slices.Index(lines, head)
			if start < 0 {
				return -1, -1
			}
			for end = start + 1; strings.HasPrefix(lines[end], " "); end++ {
			}
			return start, end
		}
		// key is what a line sets: one word, or two for the settings
		// that take two.
		key := func(line string) string {
			w := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "no "))
			// There are several maps, and several things go out.
			if len(w) > 1 && w[0] == "isdn" && (w[1] == "map" || w[1] == "outgoing") {
				return strings.Join(w, " ")
			}
			if slices.Contains([]string{"isdn", "clock", "ip", "ds0-group"}, w[0]) {
				return w[0] + " " + w[1]
			}
			return w[0]
		}
		in := ""
		for _, line := range strings.Split(input, "\n") {
			if header.MatchString(line) {
				in = line
				continue
			}
			start, end := block(in)
			if start < 0 {
				continue
			}
			ctl, isT1 := strings.CutPrefix(in, "controller T1 ")
			at := end
			has := false
			for i := start + 1; i < end; i++ {
				if key(lines[i]) == key(line) {
					at, has = i, true
				}
			}
			if isT1 && strings.HasPrefix(key(line), "ds0-group ") {
				w := strings.Fields(strings.TrimPrefix(line, "no "))
				port := "voice-port " + ctl + ":" + w[1]
				if !strings.HasPrefix(line, "no ") {
					lines = slices.Insert(lines, at, " "+line)
					lines = slices.Insert(lines, slices.Index(lines, "end"), port, "!")
					continue
				}
				ps, pe := block(port)
				lines = slices.Delete(lines, ps, pe+1)
				start, end = block(in)
				for i := start + 1; i < end; i++ {
					if key(lines[i]) == key(line) {
						lines = slices.Delete(lines, i, i+1)
						break
					}
				}
				lines = slices.DeleteFunc(lines, func(l string) bool { return l == " port "+ctl+":"+w[1] })
				continue
			}
			if isT1 && key(line) == "pri-group" {
				iface, port := newBlock(ctl)
				if !strings.HasPrefix(line, "no ") {
					if has {
						f.reply = "%The Primary-group is already defined"
						continue
					}
					lines = slices.Insert(lines, at, " "+line)
					lines = slices.Insert(lines, slices.Index(lines, "end"), slices.Concat(iface, port)...)
					continue
				}
				ps, pe := block(port[0])
				if !slices.Contains(lines[ps:pe], " shutdown") {
					f.reply = "%Voice interface must be shutdown before deleting pri-group."
					continue
				}
				lines = slices.Delete(lines, ps, pe+1)
				is, ie := block(iface[0])
				lines = slices.Delete(lines, is, ie+1)
				start, _ = block(in)
				for i := start; i < len(lines); i++ {
					if strings.HasPrefix(lines[i], " pri-group") {
						lines = slices.Delete(lines, i, i+1)
						break
					}
				}
				lines = slices.DeleteFunc(lines, func(l string) bool { return l == " port "+ctl+":23" })
				continue
			}
			if has {
				lines = slices.Delete(lines, at, at+1)
			}
			if line == "framing sf" {
				line = "framing SF"
			}
			if (!strings.HasPrefix(line, "no ") || line == "no cdp enable" || strings.HasPrefix(line, "no isdn outgoing")) && !strings.HasPrefix(line, "isdn outgoing") && !slices.Contains(hidden, line) {
				lines = slices.Insert(lines, at, " "+line)
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

func TestControllerT1Resource(t *testing.T) {
	const typ = "ios_controller_t1"
	f := cme00Router(t)
	emulateTrunk(f)
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)

	pri := map[string]any{"controller": "0/0/0", "description": "T1 Tie to TDM Core", "cablelength": "short 110", "pri_group_timeslots": "1-4,24"}
	defaults := map[string]any{"framing": "esf", "linecode": "b8zs", "clock_source": "line"}
	wantAttrs(t, "imported", ts.read(typ, "0/0/0"), pri)
	wantAttrs(t, "imported defaults", ts.read(typ, "0/0/0"), defaults)
	_, diags := ts.tryRead(typ, "T1 0/0/0")
	wantError(t, "import of a bad id", diags, "must be a controller")
	if got := ts.read(typ, "0/0/2"); got != nil {
		t.Errorf("controller 0/0/2 = %v, want none", got)
	}

	inUse := ts.apply(typ, nil, pri)
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
	// Dial peer 9999 uses this PRI.
	_, diags = ts.tryApply(typ, inUse, nil)
	wantError(t, "destroy in use", diags, "dial-peer voice 9999 pots still uses voice port 0/0/0:23")
	_, diags = ts.tryApply(typ, inUse, map[string]any{"controller": "0/0/0", "description": "T1 Tie to TDM Core"})
	wantError(t, "no PRI in use", diags, "9999")
	if len(f.config) != 0 {
		t.Errorf("a refused change sent %q", f.config)
	}

	// The cable length is kept by saying it.
	state := ts.apply(typ, nil, map[string]any{"controller": "0/0/1", "description": "Spare", "cablelength": "short 110", "framing": "sf", "linecode": "ami", "clock_source": "internal", "pri_group_timeslots": "1-2,24"})
	wantAttrs(t, "created", ts.attrs(ts.resourceType(typ), state), map[string]any{"id": "0/0/1", "cablelength": "short 110", "framing": "sf"})
	state = ts.apply(typ, state, map[string]any{"controller": "0/0/1", "cablelength": "short 110", "pri_group_timeslots": "1-3,24"})
	wantAttrs(t, "updated", ts.refresh(typ, state), map[string]any{"description": nil, "framing": "esf", "clock_source": "line", "pri_group_timeslots": "1-3,24"})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	if want := []string{
		"controller T1 0/0/1\ndescription Spare\nframing sf\nlinecode ami\nclock source internal\npri-group timeslots 1-2,24",
		"controller T1 0/0/1\nno description\nframing esf\nlinecode b8zs\nclock source line\nvoice-port 0/0/1:23\nshutdown\ncontroller T1 0/0/1\nno pri-group timeslots 1-2,24\npri-group timeslots 1-3,24",
		"controller T1 0/0/1\nno cablelength\nvoice-port 0/0/1:23\nshutdown\ncontroller T1 0/0/1\nno pri-group timeslots 1-3,24",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	if f.shows["show running-config"] != withoutCableLength(before) {
		t.Error("the rest of the running config changed")
	}

	// Other timeslots leave the dial peer its port.
	pri["pri_group_timeslots"] = "1-8,24"
	ts.apply(typ, inUse, pri)
	wantAttrs(t, "dial peer", ts.read("ios_dial_peer_pots", "9999"), map[string]any{"port": "0/0/0:23"})

	_, diags = ts.tryApply(typ, nil, map[string]any{"controller": "0/0/2"})
	wantError(t, "missing controller", diags, "has no controller T1 0/0/2")
}

func TestControllerT1DS0Resource(t *testing.T) {
	const typ = "ios_controller_t1"
	f := cme00Router(t)
	emulateTrunk(f)
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)
	groupType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"timeslots": tftypes.String, "type": tftypes.String}}
	group := func(slots, kind string) tftypes.Value {
		return tftypes.NewValue(groupType, map[string]tftypes.Value{
			"timeslots": tftypes.NewValue(tftypes.String, slots), "type": tftypes.NewValue(tftypes.String, kind),
		})
	}
	config := func(shutdown bool, groups map[string]tftypes.Value) map[string]any {
		return map[string]any{"controller": "0/0/1", "cablelength": "short 110", "ds0_groups": groups, "shutdown": shutdown}
	}

	state := ts.apply(typ, nil, config(true, map[string]tftypes.Value{"0": group("1", "fxs-loop-start"), "1": group("2", "fxs-loop-start")}))
	state = ts.apply(typ, state, config(false, map[string]tftypes.Value{"0": group("1", "fxs-ground-start")}))
	ts.refresh(typ, state)
	got := ts.read(typ, "0/0/1")
	var groups map[string]tftypes.Value
	if err := got["ds0_groups"].As(&groups); err != nil || len(groups) != 1 {
		t.Errorf("ds0_groups = %v, %v", got["ds0_groups"], err)
	}
	wantAttrs(t, "updated", got, map[string]any{"shutdown": false})
	ts.apply(typ, state, nil)
	if want := []string{
		"controller T1 0/0/1\nshutdown\nds0-group 0 timeslots 1 type fxs-loop-start\nds0-group 1 timeslots 2 type fxs-loop-start",
		"controller T1 0/0/1\nno shutdown\nvoice-port 0/0/1:0\nshutdown\ncontroller T1 0/0/1\nno ds0-group 0\nvoice-port 0/0/1:1\nshutdown\ncontroller T1 0/0/1\nno ds0-group 1\nds0-group 0 timeslots 1 type fxs-ground-start",
		"controller T1 0/0/1\nno cablelength\nvoice-port 0/0/1:0\nshutdown\ncontroller T1 0/0/1\nno ds0-group 0",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q", f.config)
	}
	if f.shows["show running-config"] != withoutCableLength(before) {
		t.Error("the rest of the running config changed")
	}
}

func TestISDNInterfaceResource(t *testing.T) {
	const typ, name = "ios_isdn_interface", "Serial0/0/0:23"
	f := cme00Router(t)
	emulateTrunk(f)
	ts := newTestServer(t, f)
	initial := map[string]any{"id": name, "interface": name, "switch_type": "primary-ni", "incoming_voice": "voice", "cdp": false, "protocol_emulate": "user", "calling_name": false, "negotiate_bchan": false, "description": nil,
		"send_alerting": false, "outgoing_display_ie": true, "outgoing_connected_number": true}
	initial["switch_type"] = nil
	wantAttrs(t, "imported", ts.read(typ, name), initial)
	if got := ts.read(typ, "Serial0/0/1:23"); got != nil {
		t.Errorf("Serial0/0/1:23 = %v, want none", got)
	}
	_, diags := ts.tryRead(typ, "FastEthernet0/0")
	wantError(t, "import of another interface", diags, "must be a PRI's interface")

	// The switch type is left out, and stays.
	state := ts.apply(typ, nil, map[string]any{"interface": name})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
	wantAttrs(t, "adopted", ts.attrs(ts.resourceType(typ), state), initial)
	state = ts.apply(typ, state, map[string]any{"interface": name, "switch_type": "primary-5ess", "incoming_voice": "modem", "cdp": true,
		"protocol_emulate": "network", "calling_name": true, "negotiate_bchan": true, "description": "To a PBX",
		"send_alerting": true, "outgoing_display_ie": false, "outgoing_connected_number": false,
		"number_maps": []tftypes.Value{tftypes.NewValue(tftypes.String, ".* plan isdn type national")}})
	wantAttrs(t, "changed", ts.refresh(typ, state), map[string]any{"switch_type": "primary-5ess", "incoming_voice": "modem", "cdp": true,
		"protocol_emulate": "network", "calling_name": true, "negotiate_bchan": true, "description": "To a PBX",
		"send_alerting": true, "outgoing_display_ie": false, "outgoing_connected_number": false})
	ts.apply(typ, state, nil)
	wantAttrs(t, "cleared", ts.read(typ, name), initial)
	if want := []string{
		"interface Serial0/0/0:23\ndescription To a PBX\nisdn switch-type primary-5ess\nisdn incoming-voice modem\nisdn protocol-emulate network\nisdn supp-service name calling\nisdn negotiate-bchan\nisdn send-alerting\nno isdn outgoing display-ie\nno isdn outgoing ie connected-number\nisdn map address .* plan isdn type national\ncdp enable",
		"interface Serial0/0/0:23\nno description\nisdn switch-type primary-ni\nisdn incoming-voice voice\nisdn protocol-emulate user\nno isdn supp-service name calling\nno isdn negotiate-bchan\nno isdn send-alerting\nisdn outgoing display-ie\nisdn outgoing ie connected-number\nno isdn map address .* plan isdn type national\nno cdp enable",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	_, diags = ts.tryApply(typ, nil, map[string]any{"interface": "Serial0/0/1:23"})
	wantError(t, "missing interface", diags, "has no interface Serial0/0/1:23")
}

func TestTrunkValidators(t *testing.T) {
	for name, tc := range map[string]struct {
		check   func(string) error
		ok, bad []string
	}{
		"controller":  {validateController, []string{"0/0/0", "1/0"}, []string{"", "0", "T1 0/0/0", "0/0/0:23"}},
		"cablelength": {validateCableLength, []string{"short 110", "short 600", "long -7.5db"}, []string{"", "short", "short 0", "short 661", "long 110", "short 110 "}},
		"timeslots":   {validateTimeslots, []string{"1-4,24", "1-24", "23-24", "3,5,24"}, []string{"", "24", "1-4", "1,2,24", "5-3", "1-23,24", "1-24 service mgcp"}},
		"interface":   {validateISDNInterface, []string{"Serial0/0/0:23", "Serial1/0:15"}, []string{"", "0/0/0:23", "Serial0/0/0", "serial0/0/0:23"}},
	} {
		for _, s := range tc.ok {
			if err := tc.check(s); err != nil {
				t.Errorf("%s %q: %v", name, s, err)
			}
		}
		for _, s := range tc.bad {
			if tc.check(s) == nil {
				t.Errorf("%s %q was accepted", name, s)
			}
		}
	}
}

// withoutCableLength is cfg once the length of controller 0/0/1 is gone.
func withoutCableLength(cfg string) string {
	head, tail, found := strings.Cut(cfg, "controller T1 0/0/1")
	if !found {
		return cfg
	}
	return head + "controller T1 0/0/1" + strings.Replace(tail, " cablelength short 110\n", "", 1)
}

// The config here is SYNTHETIC.
func TestChannelGroupResources(t *testing.T) {
	const config = "!\ncontroller T1 0/0/1\n cablelength short 110\n channel-group 1 timeslots 1-17\n!\n" +
		"interface Serial0/0/1:1\n description lab\n no ip address\n encapsulation ppp\n!\nend\n"
	f := &fakeRouter{shows: map[string]string{"show running-config": config}}
	ts := newTestServer(t, f)
	wantAttrs(t, "interface", ts.read("ios_interface", "Serial0/0/1:1"), map[string]any{"interface": "Serial0/0/1:1", "description": "lab", "duplex": nil})
	wantAttrs(t, "ppp", ts.read("ios_ppp_interface", "Serial0/0/1:1"), map[string]any{"encapsulation_ppp": true})
	attrs := map[string]any{"controller": "0/0/1", "cablelength": "short 110",
		"channel_groups": map[string]tftypes.Value{"1": tftypes.NewValue(tftypes.String, "1-17")}}
	state := ts.apply("ios_controller_t1", nil, attrs)
	wantSent(t, f)
	f.onConfig = func(string) {
		f.shows["show running-config"] = "!\ncontroller T1 0/0/1\n!\nend\n"
	}
	ts.apply("ios_controller_t1", state, nil)
	wantSent(t, f, "controller T1 0/0/1\nno cablelength\nno channel-group 1")
}
