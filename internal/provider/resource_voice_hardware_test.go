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
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// emulateLines makes f apply single lines of global config: a line is
// added once, "no" and a line removes it, and an "isdn switch-type"
// replaces the one before it.
func emulateLines(f *fakeRouter) {
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		drop := func(match func(string) bool) { lines = slices.DeleteFunc(lines, match) }
		for _, line := range strings.Split(input, "\n") {
			if old, ok := strings.CutPrefix(line, "no "); ok {
				drop(func(l string) bool { return strings.TrimRight(l, " ") == old })
				continue
			}
			if strings.HasPrefix(line, "isdn switch-type ") {
				drop(func(l string) bool { return strings.HasPrefix(l, "isdn switch-type ") })
			}
			lines = slices.Insert(lines, slices.Index(lines, "end"), line)
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

func stringSet(vals ...string) []tftypes.Value {
	out := []tftypes.Value{}
	for _, v := range vals {
		out = append(out, tftypes.NewValue(tftypes.String, v))
	}
	return out
}

type clockSource struct {
	priority   int
	controller string
}

func clockSources(sources ...clockSource) []tftypes.Value {
	typ := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"priority": tftypes.Number, "controller": tftypes.String}}
	out := []tftypes.Value{}
	for _, s := range sources {
		out = append(out, tftypes.NewValue(typ, map[string]tftypes.Value{
			"priority": tftypes.NewValue(tftypes.Number, s.priority), "controller": tftypes.NewValue(tftypes.String, s.controller),
		}))
	}
	return out
}

func TestCardTypeResource(t *testing.T) {
	const typ = "ios_card_type"
	f := cme00Router(t)
	emulateLines(f)
	ts := newTestServer(t, f)

	wantAttrs(t, "imported", ts.read(typ, "0/0"), map[string]any{"id": "0/0", "type": "t1", "slot": 0, "subslot": 0})
	if got := ts.read(typ, "1"); got != nil {
		t.Errorf("card 1 = %v, want none", got)
	}
	_, diags := ts.tryRead(typ, "wic0")
	wantError(t, "import of a bad id", diags, "is not a slot")

	// reloadWarning applies and reports whether it warned of a reload.
	reloadWarning := func(prior *tfprotov6.DynamicValue, config map[string]any) (*tfprotov6.DynamicValue, bool) {
		t.Helper()
		state, diags := ts.tryApply(typ, prior, config)
		for _, d := range diags {
			if d.Severity == tfprotov6.DiagnosticSeverityError {
				t.Fatalf("apply: %s: %s", d.Summary, d.Detail)
			}
		}
		return state, len(diags) == 1 && strings.Contains(d0(diags), "reload")
	}
	if _, warned := reloadWarning(nil, map[string]any{"type": "t1", "slot": 0, "subslot": 0}); warned || len(f.config) != 0 {
		t.Errorf("adopting warned: %v, sent %q", warned, f.config)
	}
	state, warned := reloadWarning(nil, map[string]any{"type": "t1", "slot": 1})
	if !warned {
		t.Error("create did not warn")
	}
	wantAttrs(t, "created", ts.read(typ, "1"), map[string]any{"id": "1", "type": "t1", "slot": 1, "subslot": nil})
	if state, warned = reloadWarning(state, map[string]any{"type": "e1", "slot": 1}); !warned {
		t.Error("change did not warn")
	}
	if _, warned = reloadWarning(state, nil); !warned {
		t.Error("destroy did not warn")
	}
	if want := []string{"card type t1 1", "no card type t1 1\ncard type e1 1", "no card type e1 1"}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
}

func d0(diags []*tfprotov6.Diagnostic) string { return diags[0].Summary }

func TestNetworkClockResource(t *testing.T) {
	const typ = "ios_network_clock"
	f := cme00Router(t)
	emulateLines(f)
	ts := newTestServer(t, f)

	both := map[string]any{"participate": stringSet("wic 0"), "select": clockSources(clockSource{8, "T1 0/0/1"})}
	imported := ts.read(typ, "anything")
	state := ts.apply(typ, nil, both)
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
	adopted := ts.attrs(ts.resourceType(typ), state)
	for name, v := range adopted {
		if !v.Equal(imported[name]) {
			t.Errorf("%s: imported as %v, applied as %v", name, imported[name], v)
		}
	}
	// Leaving select out means the router's own clock.
	state = ts.apply(typ, state, map[string]any{"participate": stringSet("wic 0")})
	state = ts.apply(typ, state, map[string]any{"participate": stringSet("wic 0", "slot 1"), "select": clockSources(clockSource{1, "T1 0/0/0"})})
	ts.apply(typ, state, nil)
	if want := []string{
		"no network-clock-select 8 T1 0/0/1",
		"network-clock-participate slot 1\nnetwork-clock-select 1 T1 0/0/0",
		"no network-clock-select 1 T1 0/0/0\nno network-clock-participate slot 1\nno network-clock-participate wic 0",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}

	// None at all is a state of its own, not a missing resource.
	f.config = nil
	ts = newTestServer(t, f)
	state = ts.apply(typ, nil, map[string]any{"participate": stringSet()})
	if got, want := ts.refresh(typ, state), ts.attrs(ts.resourceType(typ), state); got == nil || !got["participate"].Equal(want["participate"]) || !got["select"].Equal(want["select"]) {
		t.Errorf("refreshed %v, want %v", got, want)
	}
	if len(f.config) != 0 {
		t.Errorf("sent %q", f.config)
	}
}

func TestISDNSwitchTypeResource(t *testing.T) {
	const typ = "ios_isdn_switch_type"
	f := cme00Router(t)
	emulateLines(f)
	ts := newTestServer(t, f)
	wantAttrs(t, "imported", ts.read(typ, "anything"), map[string]any{"id": "primary-ni", "switch_type": "primary-ni"})
	state := ts.apply(typ, nil, map[string]any{"switch_type": "primary-ni"})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
	state = ts.apply(typ, state, map[string]any{"switch_type": "primary-5ess"})
	ts.apply(typ, state, nil)
	if got := ts.read(typ, "anything"); got != nil {
		t.Errorf("after destroy: %v", got)
	}
	if want := []string{"isdn switch-type primary-5ess", "no isdn switch-type primary-5ess"}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
}

func TestVoiceHardwareValidators(t *testing.T) {
	for _, s := range []string{"T1 0/0/0", "E1 1/0", "BRI 0/1/0"} {
		if err := validateClockSource(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"", "0/0/0", "t1 0/0/0", "T1", "T1 0/0/0 x", "T1  0/0/0"} {
		if validateClockSource(s) == nil {
			t.Errorf("%q was accepted", s)
		}
	}
	for s, ok := range map[string]bool{"primary-ni": true, "basic-net3": true, "": false, "ni": false, "primary-ni x": false, "primary-": false} {
		if (validateSwitchType(s) == nil) != ok {
			t.Errorf("%q: accepted is not %v", s, ok)
		}
	}

	source := func(n int64) attr.Value {
		return types.ObjectValueMust(clockSourceType.AttrTypes, map[string]attr.Value{"priority": types.Int64Value(n), "controller": types.StringValue("T1 0/0/0")})
	}
	for name, tc := range map[string]struct {
		v   validator.Set
		set types.Set
		ok  bool
	}{
		"modules":       {clockModules{}, types.SetValueMust(types.StringType, []attr.Value{types.StringValue("wic 0"), types.StringUnknown()}), true},
		"bad module":    {clockModules{}, types.SetValueMust(types.StringType, []attr.Value{types.StringValue("wic0")}), false},
		"priorities":    {uniquePriorities{}, types.SetValueMust(clockSourceType, []attr.Value{source(1), source(2)}), true},
		"same priority": {uniquePriorities{}, types.SetValueMust(clockSourceType, []attr.Value{source(1), types.ObjectValueMust(clockSourceType.AttrTypes, map[string]attr.Value{"priority": types.Int64Value(1), "controller": types.StringValue("T1 0/0/1")})}), false},
		"null":          {uniquePriorities{}, types.SetNull(clockSourceType), true},
		"unknown":       {clockModules{}, types.SetUnknown(types.StringType), true},
	} {
		var resp validator.SetResponse
		tc.v.ValidateSet(context.Background(), validator.SetRequest{Path: path.Root("x"), ConfigValue: tc.set}, &resp)
		if resp.Diagnostics.HasError() == tc.ok {
			t.Errorf("%s: %v", name, resp.Diagnostics)
		}
	}
}
