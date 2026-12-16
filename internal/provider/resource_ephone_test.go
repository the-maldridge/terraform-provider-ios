package provider

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// buttonSet is the value of ios_ephone's buttons, from pairs of a
// button and a tag.
func buttonSet(pairs ...[2]int) []tftypes.Value {
	typ := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"button": tftypes.Number, "dn_tag": tftypes.Number}}
	vals := []tftypes.Value{}
	for _, p := range pairs {
		vals = append(vals, tftypes.NewValue(typ, map[string]tftypes.Value{
			"button": tftypes.NewValue(tftypes.Number, p[0]), "dn_tag": tftypes.NewValue(tftypes.Number, p[1]),
		}))
	}
	return vals
}

func TestEphoneResource(t *testing.T) {
	const typ = "ios_ephone"
	f := cme00Router(t)
	emulateBlocks(f, "ephone")
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)
	ot := ts.resourceType(typ)

	wantAttrs(t, "imported", ts.read(typ, "11"), map[string]any{
		"id": "11", "ephone_tag": 11, "mac_address": "44D3.CA7B.8369", "type": "7925",
		"buttons": buttonSet([2]int{1, 11}), "max_calls_per_button": 4, "device_security_mode": "none",
	})
	if got := ts.read(typ, "20"); got != nil {
		t.Errorf("ephone 20 = %v, want none", got)
	}

	// Adopting a phone as it is sends nothing, however its MAC address
	// is written, and keeps the security mode the router has.
	state := ts.apply(typ, nil, map[string]any{
		"ephone_tag": 7, "mac_address": "fc:fb:fb:10:be:c9", "type": "7911", "buttons": buttonSet([2]int{1, 7}),
	})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
	wantAttrs(t, "adopted", ts.attrs(ot, state), map[string]any{"mac_address": "fc:fb:fb:10:be:c9", "device_security_mode": "none"})

	state = ts.apply(typ, nil, map[string]any{
		"ephone_tag": 20, "mac_address": "0011.2233.aabb", "type": "7911", "buttons": buttonSet([2]int{1, 5}, [2]int{2, 6}),
	})
	// A refresh keeps the spelling of the configuration.
	wantAttrs(t, "refreshed", ts.refresh(typ, state), map[string]any{"id": "20", "mac_address": "0011.2233.aabb", "max_calls_per_button": nil})
	state = ts.apply(typ, state, map[string]any{
		"ephone_tag": 20, "mac_address": "0011.2233.aabb", "max_calls_per_button": 2, "buttons": buttonSet([2]int{1, 6}, [2]int{2, 5}),
	})
	wantAttrs(t, "updated", ts.read(typ, "20"), map[string]any{
		"mac_address": "0011.2233.AABB", "type": nil, "max_calls_per_button": 2, "buttons": buttonSet([2]int{1, 6}, [2]int{2, 5}),
	})
	state = ts.apply(typ, state, map[string]any{"ephone_tag": 20, "mac_address": "0011.2233.aabb"})
	wantAttrs(t, "without buttons", ts.read(typ, "20"), map[string]any{"buttons": nil})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)

	if want := []string{
		"ephone 20\ndevice-security-mode none\nmac-address 0011.2233.AABB\ntype 7911\nbutton 1:5 2:6",
		"ephone 20\nmax-calls-per-button 2\nno type\nno button 1:5 2:6\nbutton 1:6 2:5",
		"ephone 20\nno max-calls-per-button\nno button 1:6 2:5",
		"no ephone 20",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	if f.shows["show running-config"] != before {
		t.Error("the rest of the running config changed")
	}
}

// A kind of button the resource would spoil is an error, but the phone
// can still be destroyed.
func TestEphoneResourceUnsupported(t *testing.T) {
	f := cme00Router(t)
	emulateBlocks(f, "ephone")
	f.shows["show running-config"] = strings.Replace(f.shows["show running-config"], " button  1:7\n", " button  1o7,8\n", 1)
	ts := newTestServer(t, f)
	config := map[string]any{"ephone_tag": 7, "mac_address": "FCFB.FB10.BEC9", "buttons": buttonSet([2]int{1, 7})}
	_, diags := ts.tryApply("ios_ephone", nil, config)
	wantError(t, "adopt", diags, "only ordinary buttons")
	if len(f.config) != 0 {
		t.Errorf("sent %q", f.config)
	}
	config["id"] = "7"
	ts.apply("ios_ephone", ts.object(ts.resourceType("ios_ephone"), config), nil)
	if !slices.Equal(f.config, []string{"no ephone 7"}) {
		t.Errorf("destroy sent %q", f.config)
	}
}

func TestEphoneResourceValidation(t *testing.T) {
	ts := newTestServer(t, cme00Router(t))
	ot := ts.resourceType("ios_ephone")
	for name, tc := range map[string]struct {
		set  map[string]any
		want string
	}{
		"ok":               {nil, ""},
		"mac":              {map[string]any{"mac_address": "0011"}, "is not a MAC address"},
		"type":             {map[string]any{"type": "7960 addon"}, "must be one word"},
		"security mode":    {map[string]any{"device_security_mode": "maybe"}, "must be none"},
		"no buttons":       {map[string]any{"buttons": buttonSet()}, "omit it instead"},
		"duplicate button": {map[string]any{"buttons": buttonSet([2]int{1, 5}, [2]int{1, 6})}, "listed twice"},
		"button 0":         {map[string]any{"buttons": buttonSet([2]int{0, 5})}, "must be 1 or more"},
	} {
		config := map[string]any{"ephone_tag": 20, "mac_address": "0011.2233.AABB", "buttons": buttonSet([2]int{1, 5})}
		for k, v := range tc.set {
			config[k] = v
		}
		resp, err := ts.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
			TypeName: "ios_ephone", Config: ts.object(ot, config),
		})
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" {
			failOnDiags(t, name, resp.Diagnostics)
			continue
		}
		wantError(t, name, resp.Diagnostics, tc.want)
	}
}
