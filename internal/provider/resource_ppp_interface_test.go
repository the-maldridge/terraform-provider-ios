package provider

import (
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The config here is SYNTHETIC. Applying what is already there sends
// nothing; a changed one is given to the router as a delta.
func TestPPPResources(t *testing.T) {
	const config = "!\nip local pool DIAL 192.0.2.10 192.0.2.20\n!\nbba-group pppoe global\n virtual-template 1\n!\n" +
		"aaa attribute list host1\n attribute type addr 192.0.2.9 service ppp\n!\n" +
		"interface Serial0/0/0:23\n encapsulation ppp\n peer default ip address pool DIAL\n ppp authentication chap pap\n dialer idle-timeout 0\n!\n" +
		"dial-peer data 9 pots\n huntstop\n!\nvoice source-group far\n access-list 9\n!\nvoice vad-time 500\n!\nbanner motd ^C\nhello\n^C\n!\ncem 2/0/1\n data-protection\n!\nend\n"
	ppp := map[string]any{"interface": "Serial0/0/0:23", "encapsulation_ppp": true, "dialer_idle_timeout": 0,
		"peer_default_address_pools": []tftypes.Value{tftypes.NewValue(tftypes.String, "DIAL")}, "authentication": []tftypes.Value{tftypes.NewValue(tftypes.String, "chap"), tftypes.NewValue(tftypes.String, "pap")}}
	for typ, tc := range map[string]struct {
		id, del string
		attrs   map[string]any
	}{
		"ios_ip_local_pool": {"DIAL", "no ip local pool DIAL",
			map[string]any{"name": "DIAL", "ranges": stringSet("192.0.2.10 192.0.2.20")}},
		"ios_bba_group_pppoe": {"global", "no bba-group pppoe global",
			map[string]any{"name": "global", "virtual_template": 1}},
		"ios_aaa_attribute_list": {"host1", "no aaa attribute list host1",
			map[string]any{"name": "host1", "attributes": stringSet("addr 192.0.2.9 service ppp")}},
		"ios_ppp_interface": {"Serial0/0/0:23",
			"interface Serial0/0/0:23\nno dialer idle-timeout\nno peer default ip address\nno ppp authentication\nno encapsulation ppp", ppp},
		"ios_dial_peer_data":     {"9", "no dial-peer data 9 pots", map[string]any{"tag": 9, "huntstop": true}},
		"ios_voice_source_group": {"far", "no voice source-group far", map[string]any{"name": "far", "access_list": "9"}},
		"ios_banner":             {"motd", "no banner motd", map[string]any{"kind": "motd", "text": "hello\n"}},
		"ios_voice_vad_time":     {"vad-time", "no voice vad-time", map[string]any{"milliseconds": 500}},
		"ios_cem_interface":      {"2/0/1", "cem 2/0/1\nno data-protection", map[string]any{"interface": "2/0/1", "data_protection": true}},
	} {
		f := &fakeRouter{shows: map[string]string{"show running-config": config}}
		ts := newTestServer(t, f)
		ts.read(typ, tc.id)
		state := ts.apply(typ, nil, tc.attrs)
		if len(f.config) != 0 {
			t.Fatalf("%s: adopting sent %q", typ, f.config)
		}
		f.onConfig = func(string) { f.shows["show running-config"] = "!\ninterface Serial0/0/0:23\n!\ncem 2/0/1\n!\nend\n" }
		ts.apply(typ, state, nil)
		if !slices.Equal(f.config, []string{tc.del}) {
			t.Errorf("%s: sent %q, want %q", typ, f.config, tc.del)
		}
	}
}
