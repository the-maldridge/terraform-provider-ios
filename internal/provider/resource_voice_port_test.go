package provider

import (
	"slices"
	"testing"
)

func TestValidatePLARNumber(t *testing.T) {
	for _, s := range []string{"25", "+15555550100", "*9#", "A1"} {
		if err := validatePLARNumber(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"", "2.", "2 5", "opx", "2?", "25\nend", "123456789012345678901234567890123"} {
		if validatePLARNumber(s) == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}

func TestVoicePortResource(t *testing.T) {
	const typ = "ios_voice_port"
	f := cme00Router(t)
	emulateBlocks(f, "voice-port")
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)

	wantAttrs(t, "imported", ts.read(typ, "1/0/11"), map[string]any{
		"id": "1/0/11", "port": "1/0/11", "description": nil, "connection_plar": "7891", "output_attenuation": nil,
	})
	wantAttrs(t, "imported PRI", ts.read(typ, "0/0/0:23"), map[string]any{"port": "0/0/0:23", "connection_plar": nil})
	if got := ts.read(typ, "1/0/12"); got != nil {
		t.Errorf("voice-port 1/0/12 = %v, want none", got)
	}
	_, diags := ts.tryRead(typ, "lobby")
	wantError(t, "import of a bad id", diags, "must be a voice port")

	ts.apply(typ, nil, map[string]any{"port": "1/0/11", "connection_plar": "7891"})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}

	state := ts.apply(typ, nil, map[string]any{"port": "1/0/1", "description": "Front door", "connection_plar": "25"})
	state = ts.apply(typ, state, map[string]any{"port": "1/0/1", "description": "Back door", "connection_plar": "26"})
	state = ts.apply(typ, state, map[string]any{"port": "1/0/1", "connection_plar": "26"})
	wantAttrs(t, "updated", ts.read(typ, "1/0/1"), map[string]any{"description": nil, "connection_plar": "26"})
	state = ts.apply(typ, state, map[string]any{"port": "1/0/1", "connection_plar": "26", "output_attenuation": 0})
	wantAttrs(t, "attenuated", ts.refresh(typ, state), map[string]any{"output_attenuation": 0})
	state = ts.apply(typ, state, map[string]any{"port": "1/0/1", "connection_plar": "26", "output_attenuation": 0,
		"station_id_name": "FRONT DOOR", "station_id_number": "25", "caller_id": true})
	wantAttrs(t, "caller ID", ts.refresh(typ, state), map[string]any{"station_id_name": "FRONT DOOR", "station_id_number": "25", "caller_id": true})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	if want := []string{
		"voice-port 1/0/1\ndescription Front door\nconnection plar 25",
		"voice-port 1/0/1\ndescription Back door\nconnection plar 26",
		"voice-port 1/0/1\nno description",
		"voice-port 1/0/1\noutput attenuation 0",
		"voice-port 1/0/1\nstation-id name FRONT DOOR\nstation-id number 25\ncaller-id enable",
		"voice-port 1/0/1\nno connection plar 26\nno output attenuation\nno station-id name\nno station-id number\nno caller-id enable",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	if f.shows["show running-config"] != before {
		t.Error("the rest of the running config changed")
	}
}

// A port the hardware does not have is never entered, and one that went
// away can be destroyed.
func TestVoicePortMissing(t *testing.T) {
	const typ = "ios_voice_port"
	f := cme00Router(t)
	emulateBlocks(f, "voice-port")
	ts := newTestServer(t, f)
	_, diags := ts.tryApply(typ, nil, map[string]any{"port": "1/0/12", "connection_plar": "25"})
	wantError(t, "create", diags, "has no voice-port 1/0/12")
	ts.apply(typ, ts.object(ts.resourceType(typ), map[string]any{"id": "1/0/12", "port": "1/0/12"}), nil)
	if len(f.config) != 0 {
		t.Errorf("sent %q", f.config)
	}
}

func TestVoicePortTrunk(t *testing.T) {
	const typ = "ios_voice_port"
	f := cme00Router(t)
	emulateBlocks(f, "voice-port")
	ts := newTestServer(t, f)
	state := ts.apply(typ, nil, map[string]any{"port": "1/0/1", "connection_trunk": "5550100"})
	wantAttrs(t, "trunk", ts.read(typ, "1/0/1"), map[string]any{"connection_trunk": "5550100", "connection_plar": nil})
	ts.apply(typ, state, map[string]any{"port": "1/0/1", "connection_plar": "25"})
	wantAttrs(t, "plar", ts.read(typ, "1/0/1"), map[string]any{"connection_trunk": nil, "connection_plar": "25"})
	wantInvalid(t, ts, typ, map[string]any{"port": "1/0/2", "connection_plar": "25", "connection_trunk": "26"}, "not both")
}

func TestProfileNames(t *testing.T) {
	for name, ok := range map[string]bool{"1+10d-inbound": true, "a_b.c": true, "a b": false, "a?": false, "": false} {
		if err := validateProfileName(name); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestVoicePortQuality(t *testing.T) {
	const typ = "ios_voice_port"
	f := cme00Router(t)
	emulateBlocks(f, "voice-port")
	ts := newTestServer(t, f)
	set := map[string]any{"port": "1/0/1", "vad": false, "non_linear": false, "ring_frequency": 20, "call_disconnect_timeout": 3, "translation_profile_incoming": "a+b"}
	state := ts.apply(typ, nil, set)
	wantAttrs(t, "set", ts.read(typ, "1/0/1"), map[string]any{"vad": false, "non_linear": false, "comfort_noise": true, "ring_frequency": 20, "call_disconnect_timeout": 3, "translation_profile_incoming": "a+b"})
	ts.apply(typ, state, map[string]any{"port": "1/0/1"})
	wantAttrs(t, "left out", ts.read(typ, "1/0/1"), map[string]any{"vad": true, "non_linear": true, "ring_frequency": nil, "call_disconnect_timeout": nil, "translation_profile_incoming": nil})
}

func TestLineNames(t *testing.T) {
	for name, ok := range map[string]bool{"con 0": true, "vty 5 31": true, "4/0": true, "4/0 4/23": true, "4/0 23": false, "tty": false, "4/": false} {
		if err := validateLine(name); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
	}
}

// A D channel without "isdn incoming-voice" reads as "none", and "none"
// plans no line into being.
func TestISDNNoIncomingVoice(t *testing.T) {
	const typ = "ios_isdn_interface"
	f := &fakeRouter{shows: map[string]string{"show running-config": "!\nisdn switch-type primary-ni\n!\ninterface Serial0/0/0:23\n no ip address\n isdn switch-type primary-ni\n!\nend\n"}}
	ts := newTestServer(t, f)
	wantAttrs(t, "read", ts.read(typ, "Serial0/0/0:23"), map[string]any{"incoming_voice": "none"})
	ts.apply(typ, nil, map[string]any{"interface": "Serial0/0/0:23", "incoming_voice": "none", "protocol_emulate": "user", "cdp": true})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
}
