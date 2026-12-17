package provider

import "testing"

// The config here is SYNTHETIC.
func TestFrameRelayAndLicenseResources(t *testing.T) {
	const config = "!\nlicense accept end user agreement\nlicense boot suite B\n!\ninterface Serial0/0/0:1\n encapsulation frame-relay\n frame-relay intf-type dce\n!\nend\n"
	const bare = "!\ninterface Serial0/0/0:1\n!\nend\n"
	for typ, tc := range map[string]struct {
		id, del string
		attrs   map[string]any
	}{
		"ios_frame_relay_interface": {"Serial0/0/0:1", "interface Serial0/0/0:1\nno frame-relay intf-type dce\nno encapsulation",
			map[string]any{"interface": "Serial0/0/0:1", "intf_type": "dce"}},
		"ios_license_boot": {"license-boot", "no license boot suite B\nno license accept end user agreement",
			map[string]any{"lines": stringSet("suite B"), "accept_end_user_agreement": true}},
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
