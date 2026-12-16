package provider

import (
	"slices"
	"strings"
	"testing"
)

func TestDialPeerValidators(t *testing.T) {
	for name, tc := range map[string]struct {
		check   func(string) error
		ok, bad []string
	}{
		"pattern":        {validatePattern, []string{".T", "787.", "911", "9[2-9]..", "+1555.......", "9,1T", "T", "0$"}, []string{"", "78?", "7 8", "T9", "abc", "9\nend"}},
		"word":           {validateWord, []string{"ipv4:192.0.2.1", "loopback:rtp", "g711ulaw"}, []string{"", "a b", "a?", "x\ny"}},
		"voice port":     {validateVoicePort, []string{"1/0/0", "0/0/0:23", "0/1", "1", "0:D"}, []string{"", "1/0/", "1/0/0:", "a/b", "1/0/0 x", "1/2/3/4"}},
		"forward digits": {validateForwardDigits, []string{"all", "0", "4", "32"}, []string{"", "33", "-1", "04", "extra", "+4"}},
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

func TestDialPeerPOTSResource(t *testing.T) {
	const typ = "ios_dial_peer_pots"
	f := cme00Router(t)
	emulateBlocks(f, "dial-peer voice")
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)

	wantAttrs(t, "imported", ts.read(typ, "9999"), map[string]any{
		"id": "9999", "tag": 9999, "description": nil, "destination_pattern": ".T", "port": "0/0/0:23", "forward_digits": "all", "direct_inward_dial": true,
	})
	// 911 is a VoIP dial peer.
	if got := ts.read(typ, "911"); got != nil {
		t.Errorf("dial-peer 911 = %v, want none", got)
	}
	ts.apply(typ, nil, map[string]any{"tag": 7830, "destination_pattern": "7830", "port": "1/0/0"})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}

	state := ts.apply(typ, nil, map[string]any{"tag": 2150, "destination_pattern": "2150", "port": "1/0/0", "description": "Work shop"})
	state = ts.apply(typ, state, map[string]any{"tag": 2150, "destination_pattern": "215.", "port": "1/0/0", "forward_digits": "2", "direct_inward_dial": true, "incoming_called_number": "21.."})
	wantAttrs(t, "incoming", ts.refresh(typ, state), map[string]any{"incoming_called_number": "21.."})
	wantAttrs(t, "updated", ts.read(typ, "2150"), map[string]any{
		"description": nil, "destination_pattern": "215.", "port": "1/0/0", "forward_digits": "2", "direct_inward_dial": true,
	})
	state = ts.apply(typ, state, map[string]any{"tag": 2150, "destination_pattern": "215.", "port": "1/0/0", "direct_inward_dial": true})
	wantAttrs(t, "default digits", ts.read(typ, "2150"), map[string]any{"forward_digits": nil})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	if want := []string{
		"dial-peer voice 2150 pots\ndescription Work shop\ndestination-pattern 2150\nport 1/0/0",
		"dial-peer voice 2150 pots\nno description Work shop\ndestination-pattern 215.\nincoming called-number 21..\nforward-digits 2\ndirect-inward-dial",
		"dial-peer voice 2150 pots\nno incoming called-number 21..\ndefault forward-digits",
		"no dial-peer voice 2150 pots",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	if f.shows["show running-config"] != before {
		t.Error("the rest of the running config changed")
	}
}

func TestDialPeerVoIPResource(t *testing.T) {
	const typ = "ios_dial_peer_voip"
	f := cme00Router(t)
	emulateBlocks(f, "dial-peer voice")
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)

	wantAttrs(t, "imported", ts.read(typ, "7870"), map[string]any{
		"id": "7870", "description": "Valcom PagePro", "destination_pattern": "787.", "outbound_service": nil,
		"session_protocol": "sipv2", "session_target": "ipv4:192.0.2.5", "codec": "g711ulaw", "vad": false,
	})
	ts.apply(typ, nil, map[string]any{"tag": 911, "destination_pattern": "911", "outbound_service": "911", "session_target": "loopback:rtp"})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}

	state := ts.apply(typ, nil, map[string]any{
		"tag": 2400, "destination_pattern": "24..", "session_protocol": "sipv2", "session_target": "ipv4:192.0.2.10", "codec": "g711ulaw", "vad": false,
	})
	state = ts.apply(typ, state, map[string]any{
		"tag": 2400, "destination_pattern": "24..", "outbound_service": "app", "session_target": "loopback:rtp",
	})
	wantAttrs(t, "updated", ts.read(typ, "2400"), map[string]any{
		"outbound_service": "app", "session_protocol": nil, "session_target": "loopback:rtp", "codec": nil, "vad": true,
		"huntstop": false, "translation_profile_outgoing": nil, "voice_class_codec": nil,
	})
	// Removing the outbound service keeps the one for incoming calls that
	// the configuration names.
	f.shows["show running-config"] = strings.Replace(f.shows["show running-config"], "dial-peer voice 2400 voip\n", "dial-peer voice 2400 voip\n service in\n", 1)
	ts = newTestServer(t, f)
	state = ts.apply(typ, state, map[string]any{"tag": 2400, "destination_pattern": "24..", "incoming_service": "in", "session_target": "loopback:rtp"})
	wantAttrs(t, "without the service", ts.read(typ, "2400"), map[string]any{"outbound_service": nil, "incoming_service": "in"})
	if !strings.Contains(f.shows["show running-config"], "dial-peer voice 2400 voip\n service in\n") {
		t.Error("the service for incoming calls is gone")
	}
	ts.apply(typ, state, nil)
	if want := []string{
		"dial-peer voice 2400 voip\ndestination-pattern 24..\nsession protocol sipv2\nsession target ipv4:192.0.2.10\ncodec g711ulaw\nno vad",
		"dial-peer voice 2400 voip\nservice app out-bound\nno session protocol sipv2\nsession target loopback:rtp\nno codec g711ulaw\nvad",
		"dial-peer voice 2400 voip\nno service out-bound",
		"no dial-peer voice 2400 voip",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	if f.shows["show running-config"] != before {
		t.Error("the rest of the running config changed")
	}
}

func TestDialPeerVoiceClass(t *testing.T) {
	const typ = "ios_dial_peer_voip"
	f := cme00Router(t)
	emulateBlocks(f, "dial-peer voice")
	ts := newTestServer(t, f)
	state := ts.apply(typ, nil, map[string]any{"tag": 2400, "session_target": "ipv4:192.0.2.10", "codec": "g711ulaw"})
	state = ts.apply(typ, state, map[string]any{"tag": 2400, "session_target": "ipv4:192.0.2.10", "voice_class_codec": 10,
		"translation_profile_incoming": "in", "translation_profile_outgoing": "out", "huntstop": true})
	wantAttrs(t, "class", ts.refresh(typ, state), map[string]any{"codec": nil, "voice_class_codec": 10,
		"translation_profile_incoming": "in", "translation_profile_outgoing": "out", "huntstop": true})
	state = ts.apply(typ, state, map[string]any{"tag": 2400, "session_target": "ipv4:192.0.2.10", "codec": "g711alaw"})
	wantAttrs(t, "codec", ts.refresh(typ, state), map[string]any{"codec": "g711alaw", "voice_class_codec": nil,
		"translation_profile_incoming": nil, "translation_profile_outgoing": nil, "huntstop": false})
	wantSent(t, f,
		"dial-peer voice 2400 voip\nsession target ipv4:192.0.2.10\ncodec g711ulaw",
		"dial-peer voice 2400 voip\ntranslation-profile incoming in\ntranslation-profile outgoing out\nno codec g711ulaw\nvoice-class codec 10\nhuntstop",
		"dial-peer voice 2400 voip\nno voice-class codec 10\nno translation-profile incoming in\nno translation-profile outgoing out\ncodec g711alaw\nno huntstop")
	wantInvalid(t, ts, typ, map[string]any{"tag": 2400, "codec": "g711ulaw", "voice_class_codec": 10}, "cannot both be set")
}

// A tag of the other kind is neither taken over nor removed.
func TestDialPeerOtherKind(t *testing.T) {
	f := cme00Router(t)
	emulateBlocks(f, "dial-peer voice")
	ts := newTestServer(t, f)
	_, diags := ts.tryApply("ios_dial_peer_voip", nil, map[string]any{"tag": 7830, "session_target": "loopback:rtp"})
	wantError(t, "create", diags, "is a pots dial peer, not voip")
	prior := ts.object(ts.resourceType("ios_dial_peer_voip"), map[string]any{"id": "7830", "tag": 7830, "vad": true})
	ts.apply("ios_dial_peer_voip", prior, nil)
	if len(f.config) != 0 {
		t.Errorf("sent %q", strings.Join(f.config, "|"))
	}
}
