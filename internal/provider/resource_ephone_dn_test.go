package provider

import (
	"slices"
	"strings"
	"testing"
)

func TestValidateDNNumber(t *testing.T) {
	for _, ok := range []string{"7800", "+15551234567", "0", "A100", "78..", "*9#"} {
		if err := validateDNNumber(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "+", "78 00", "78?", "7800\nend", "seven", strings.Repeat("1", 33)} {
		if validateDNNumber(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestValidateText(t *testing.T) {
	for _, ok := range []string{"Lobby", "Front  Desk", "O'Brien & co!"} {
		if err := validateText(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", " x", "x ", "who?", "a\nno ephone-dn 1", "a\tb", "Zoë"} {
		if validateText(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestEphoneDNResource(t *testing.T) {
	const typ = "ios_ephone_dn"
	f := cme00Router(t)
	emulateBlocks(f, "ephone-dn")
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)
	ot := ts.resourceType(typ)

	wantAttrs(t, "imported", ts.read(typ, "11"), map[string]any{"id": "11", "dn_tag": 11, "number": "7810", "name": "maldridge"})
	wantAttrs(t, "imported", ts.read(typ, "7"), map[string]any{"id": "7", "dn_tag": 7, "number": "7806", "name": nil})
	if got := ts.read(typ, "20"); got != nil {
		t.Errorf("ephone-dn 20 = %v, want none", got)
	}
	_, diags := ts.tryRead(typ, "7806x")
	wantError(t, "bad id", diags, "is not a tag")

	// Adopting an extension as it is sends nothing.
	ts.apply(typ, nil, map[string]any{"dn_tag": 11, "number": "7810", "name": "maldridge"})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}

	state := ts.apply(typ, nil, map[string]any{"dn_tag": 20, "number": "7821", "name": "Front Desk"})
	wantAttrs(t, "created", ts.attrs(ot, state), map[string]any{"id": "20", "number": "7821", "name": "Front Desk"})
	state = ts.apply(typ, state, map[string]any{"dn_tag": 20, "number": "7822", "name": "Front Desk"})
	state = ts.apply(typ, state, map[string]any{"dn_tag": 20, "number": "7822"})
	wantAttrs(t, "updated", ts.read(typ, "20"), map[string]any{"number": "7822", "name": nil})
	state = ts.apply(typ, state, map[string]any{"dn_tag": 20, "number": "7822", "label": "Front"})
	wantAttrs(t, "labelled", ts.read(typ, "20"), map[string]any{"label": "Front", "name": nil})
	ts.apply(typ, state, nil)
	// Destroying again finds it gone and sends nothing.
	ts.apply(typ, state, nil)

	if want := []string{
		"ephone-dn 20\nnumber 7821\nname Front Desk",
		"ephone-dn 20\nnumber 7822",
		"ephone-dn 20\nno name",
		"ephone-dn 20\nlabel Front",
		"no ephone-dn 20",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	// Nothing else moved.
	if f.shows["show running-config"] != before {
		t.Error("the rest of the running config changed")
	}
}

// A router that takes the commands but does nothing fails the apply.
func TestEphoneDNResourceNotApplied(t *testing.T) {
	f := cme00Router(t)
	f.reply = "not today"
	ts := newTestServer(t, f)
	_, diags := ts.tryApply("ios_ephone_dn", nil, map[string]any{"dn_tag": 20, "number": "7821"})
	wantError(t, "create", diags, `did not take the change to ephone-dn 20; still to do: "ephone-dn 20\nnumber 7821"; it answered: not today`)
	prior := ts.apply("ios_ephone_dn", nil, map[string]any{"dn_tag": 7, "number": "7806"})
	_, diags = ts.tryApply("ios_ephone_dn", prior, nil)
	wantError(t, "destroy", diags, `still to do: "no ephone-dn 7"`)
}

// A setting the resource would overwrite is an error, not a change.
func TestEphoneDNResourceUnsupported(t *testing.T) {
	f := cme00Router(t)
	f.shows["show running-config"] = strings.Replace(f.shows["show running-config"], " number 7806\n", " number 7806 secondary 7906\n", 1)
	ts := newTestServer(t, f)
	_, diags := ts.tryApply("ios_ephone_dn", nil, map[string]any{"dn_tag": 7, "number": "7806"})
	wantError(t, "adopt", diags, "only a plain number")
	if len(f.config) != 0 {
		t.Errorf("sent %q", f.config)
	}
}
