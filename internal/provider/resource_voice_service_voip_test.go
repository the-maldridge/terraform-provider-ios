package provider

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// emulateVoiceService makes f apply config to its "voice service voip"
// block. As on IOS, the trusted list and "sip" are contexts of their own
// in which the lines of the block are not understood.
func emulateVoiceService(f *fakeRouter) {
	subs := []string{" ip address trusted list", " sip"}
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		in := ""
		for _, line := range strings.Split(input, "\n") {
			start := slices.Index(lines, "voice service voip")
			if line == "voice service voip" {
				in = line
				continue
			}
			if in == "voice service voip" && slices.Contains(subs, " "+line) {
				in = " " + line
				if !slices.Contains(lines, in) {
					lines = slices.Insert(lines, start+1, in)
				}
				continue
			}
			inSub := strings.HasPrefix(line, "ipv4 ") || strings.HasPrefix(line, "bind ") || strings.HasPrefix(line, "no ipv4 ") || strings.HasPrefix(line, "no bind ")
			if inSub != slices.Contains(subs, in) {
				continue // Refused.
			}
			at, indent := start+1, " "
			if inSub {
				at, indent = slices.Index(lines, in)+1, "  "
			}
			if old, ok := strings.CutPrefix(line, "no "); ok {
				if i := slices.IndexFunc(lines, func(l string) bool {
					return l == indent+old || old == "fax protocol" && strings.HasPrefix(l, " fax protocol ")
				}); i >= 0 {
					lines = slices.Delete(lines, i, i+1)
				}
			} else {
				if strings.HasPrefix(line, "fax protocol ") {
					lines = slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, " fax protocol ") })
				}
				if w := strings.Fields(line); w[0] == "bind" {
					lines = slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, "  bind "+w[1]+" ") })
				}
				// The entries are printed sorted.
				for strings.HasPrefix(lines[at], indent) && lines[at] < indent+line && !slices.Contains(subs, lines[at]) {
					at++
				}
				lines = slices.Insert(lines, at, indent+line)
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

func TestVoiceServiceVoIPResource(t *testing.T) {
	const typ = "ios_voice_service_voip"
	f := cme00Router(t)
	emulateVoiceService(f)
	ts := newTestServer(t, f)
	sets := func(what string, got map[string]tftypes.Value, trusted, allow []string) {
		t.Helper()
		for name, want := range map[string][]string{"trusted_addresses": trusted, "allow_connections": allow} {
			if w := tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, stringSet(want...)); !got[name].Equal(w) {
				t.Errorf("%s: %s = %v, want %v", what, name, got[name], want)
			}
		}
	}
	calls := []string{"h323 to sip", "sip to h323", "sip to sip"}
	binds := map[string]any{"id": "voice-service-voip", "bind_control_interface": "FastEthernet0/0", "bind_media_interface": "FastEthernet0/0"}
	imported := ts.read(typ, "anything")
	wantAttrs(t, "imported", imported, binds)
	sets("imported", imported, []string{"172.16.34.19"}, calls)

	// The configuration says all that the router has.
	base := overlaid(binds, map[string]any{"id": nil, "trusted_addresses": stringSet("172.16.34.19"), "allow_connections": stringSet(calls...)})
	state := ts.apply(typ, nil, base)
	sets("adopted", ts.attrs(ts.resourceType(typ), state), []string{"172.16.34.19"}, calls)
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
	base = overlaid(base, map[string]any{"trusted_addresses": stringSet("172.16.34.19", "192.0.2.0/24"), "bind_media_interface": "Loopback0"})
	state = ts.apply(typ, state, base)
	got := ts.refresh(typ, state)
	wantAttrs(t, "changed", got, map[string]any{"bind_control_interface": "FastEthernet0/0", "bind_media_interface": "Loopback0"})
	sets("changed", got, []string{"172.16.34.19", "192.0.2.0/24"}, calls)
	state = ts.apply(typ, state, overlaid(base, map[string]any{"trusted_addresses": stringSet(), "allow_connections": stringSet("sip to sip"), "fax_protocol": "none"}))
	wantAttrs(t, "fax", ts.refresh(typ, state), map[string]any{"fax_protocol": "none"})
	sets("shrunk", ts.refresh(typ, state), nil, []string{"sip to sip"})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	if want := []string{
		"voice service voip\nip address trusted list\nipv4 192.0.2.0 255.255.255.0\nvoice service voip\nsip\nbind media source-interface Loopback0",
		"voice service voip\nip address trusted list\nno ipv4 172.16.34.19\nno ipv4 192.0.2.0 255.255.255.0\nvoice service voip\nno allow-connections h323 to sip\nno allow-connections sip to h323\nvoice service voip\nfax protocol none",
		"voice service voip\nno allow-connections sip to sip\nvoice service voip\nno fax protocol\nvoice service voip\nsip\nno bind control source-interface FastEthernet0/0\nno bind media source-interface Loopback0",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
}

func TestVoiceServiceVoIPValidators(t *testing.T) {
	for name, tc := range map[string]struct {
		check   func(string) error
		ok, bad []string
	}{
		"address":    {validateTrustedAddress, []string{"192.0.2.1", "192.0.2.0/24"}, []string{"", "192.0.2.1/32", "192.0.2.1/24", "any"}},
		"connection": {validateConnection, []string{"sip to sip", "h323 to sip"}, []string{"", "sip", "sip to", "sip  to sip", "SIP to SIP"}},
		"fax":        {validateFaxProtocol, []string{"none", "cisco", "pass-through g711ulaw", "t38 version 0 ls-redundancy 0 hs-redundancy 0 fallback none"}, []string{"", "system", "pass-through", "none ", "t38\nend"}},
		"interface":  {validateInterface, []string{"FastEthernet0/0", "Loopback0", "GigabitEthernet0/1.100", "Vlan10"}, []string{"", "fa0/0", "FastEthernet", "FastEthernet 0/0", "Fa 0"}},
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
	for name, tc := range map[string]struct {
		set types.Set
		ok  bool
	}{
		"good":    {types.SetValueMust(types.StringType, []attr.Value{types.StringValue("sip to sip"), types.StringUnknown()}), true},
		"bad":     {types.SetValueMust(types.StringType, []attr.Value{types.StringValue("sip to sip"), types.StringValue("x")}), false},
		"null":    {types.SetNull(types.StringType), true},
		"unknown": {types.SetUnknown(types.StringType), true},
	} {
		var resp validator.SetResponse
		eachString{check: validateConnection}.ValidateSet(context.Background(), validator.SetRequest{Path: path.Root("x"), ConfigValue: tc.set}, &resp)
		if resp.Diagnostics.HasError() == tc.ok {
			t.Errorf("%s: %v", name, resp.Diagnostics)
		}
	}
}
