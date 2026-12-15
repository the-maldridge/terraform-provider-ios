package provider

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// emulateTelephony makes f apply config to its telephony-service block,
// where a line replaces the one that sets the same thing.
func emulateTelephony(f *fakeRouter) {
	// key is what a line sets.
	key := func(line string) string {
		w := strings.Fields(line)
		if slices.Contains([]string{"ip", "system"}, w[0]) || w[0] == "cnf-file" && w[1] == "location" {
			return w[0] + " " + w[1]
		}
		return w[0]
	}
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		start := slices.Index(lines, "telephony-service")
		if input == "no telephony-service" {
			end := start + slices.Index(lines[start:], "!")
			lines = slices.Delete(lines, start, end+1)
			f.shows["show running-config"] = strings.Join(lines, "\n")
			return
		}
		if start < 0 {
			start = slices.Index(lines, "end")
			lines = slices.Insert(lines, start, "telephony-service", "!")
		}
		for _, line := range strings.Split(input, "\n")[1:] {
			end := start + slices.Index(lines[start:], "!")
			if i := slices.IndexFunc(lines[start+1:end], func(l string) bool { return key(l) == key(line) }); i >= 0 {
				lines[start+1+i] = " " + line
			} else {
				lines = slices.Insert(lines, end, " "+line)
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

func TestTelephonyServiceResource(t *testing.T) {
	const typ = "ios_telephony_service"
	f := cme00Router(t)
	emulateTelephony(f)
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)

	all := map[string]any{
		"id": "telephony-service", "max_ephones": 42, "max_dn": 42, "source_address": "172.16.34.5", "source_port": 2000,
		"system_message": "Welcome to VCFMW", "cnf_file_location": "flash:", "cnf_file_type": "perphone", "time_zone": 8,
		"max_conferences": 4, "conference_gain": -6, "transfer_system": "full-consult",
	}
	wantAttrs(t, "imported", ts.read(typ, "anything"), all)

	// What the configuration leaves out is read, not changed.
	state := ts.apply(typ, nil, map[string]any{"system_message": "Welcome to VCFMW"})
	wantAttrs(t, "adopted", ts.attrs(ts.resourceType(typ), state), all)
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
	state = ts.apply(typ, state, map[string]any{"system_message": "Out of order", "max_dn": 50, "conference_gain": 0})
	wantAttrs(t, "changed", ts.refresh(typ, state), map[string]any{"system_message": "Out of order", "max_dn": 50, "max_ephones": 42, "max_conferences": 4, "conference_gain": 0})
	_, diags := ts.tryApply(typ, state, map[string]any{"max_dn": 5})
	wantError(t, "limit too low", diags, "max-dn 5 is too low")
	_, diags = ts.tryApply(typ, state, nil)
	wantError(t, "destroy in use", diags, "telephony-service is in use: the router has 17 ephones and 17 ephone-dns")
	ts.apply(typ, state, map[string]any{"system_message": "Welcome to VCFMW", "max_dn": 42, "conference_gain": -6})
	if want := []string{
		"telephony-service\nmax-dn 50\nsystem message Out of order\nmax-conferences 4 gain 0",
		"telephony-service\nmax-dn 42\nsystem message Welcome to VCFMW\nmax-conferences 4 gain -6",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	if f.shows["show running-config"] != before {
		t.Error("the rest of the running config changed")
	}
}

// A router without CME gets one, and loses it again.
func TestTelephonyServiceFromNothing(t *testing.T) {
	const typ = "ios_telephony_service"
	f := &fakeRouter{shows: map[string]string{"show running-config": "hostname a\n!\nend\n"}}
	emulateTelephony(f)
	ts := newTestServer(t, f)
	if got := ts.read(typ, "anything"); got != nil {
		t.Errorf("telephony-service = %v, want none", got)
	}
	state := ts.apply(typ, nil, map[string]any{"max_ephones": 4, "max_dn": 8, "source_address": "192.0.2.1"})
	wantAttrs(t, "created", ts.refresh(typ, state), map[string]any{"max_ephones": 4, "source_port": 2000, "system_message": nil})
	ts.apply(typ, state, nil)
	if want := []string{"telephony-service\nmax-ephones 4\nmax-dn 8\nip source-address 192.0.2.1 port 2000", "no telephony-service"}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
}

func TestTelephonyServiceValidators(t *testing.T) {
	for s, ok := range map[string]bool{"192.0.2.1": true, "": false, "192.0.2": false, "2001:db8::1": false, "192.0.2.1/24": false} {
		if (validateIPv4(s) == nil) != ok {
			t.Errorf("address %q: accepted is not %v", s, ok)
		}
	}
	for s, ok := range map[string]bool{"full-consult": true, "full-consult dss": true, "blind": true, "": false, "consult": false, "blind dss": false} {
		if (validateTransferSystem(s) == nil) != ok {
			t.Errorf("transfer %q: accepted is not %v", s, ok)
		}
	}
	for n, ok := range map[int64]bool{-6: true, 0: true, 3: true, 6: true, 1: false, -3: false} {
		var resp validator.Int64Response
		conferenceGain{}.ValidateInt64(context.Background(), validator.Int64Request{Path: path.Root("x"), ConfigValue: types.Int64Value(n)}, &resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("gain %d: %v", n, resp.Diagnostics)
		}
	}
}
