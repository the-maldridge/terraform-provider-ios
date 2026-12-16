package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The config here is SYNTHETIC.
func TestVoiceCardAndMGCPResources(t *testing.T) {
	const config = "!\nvoice-card 0\n dsp services dspfarm\n!\nmgcp\nmgcp call-agent 192.0.2.1\n!\nmgcp profile default\n!\nend\n"
	const bare = "!\nvoice-card 0\n!\nmgcp profile default\n!\nend\n"
	noProfiles := map[string]tftypes.Value{}
	for typ, tc := range map[string]struct {
		id, del string
		attrs   map[string]any
	}{
		"ios_voice_card": {"0", "voice-card 0\nno dsp services dspfarm",
			map[string]any{"slot": "0", "settings": stringSet("dsp services dspfarm")}},
		"ios_mgcp": {"mgcp", "no mgcp\nno mgcp call-agent 192.0.2.1",
			map[string]any{"settings": stringSet("mgcp", "mgcp call-agent 192.0.2.1"), "profiles": noProfiles}},
	} {
		f := &fakeRouter{shows: map[string]string{"show running-config": config}}
		ts := newTestServer(t, f)
		ts.read(typ, tc.id)
		state := ts.apply(typ, nil, tc.attrs)
		if len(f.config) != 0 {
			t.Fatalf("%s: adopting sent %q", typ, f.config)
		}
		f.onConfig = func(string) { f.shows["show running-config"] = bare }
		ts.apply(typ, state, nil)
		wantSent(t, f, tc.del)
	}
}
