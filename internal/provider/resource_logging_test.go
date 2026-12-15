package provider

import (
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// emulateLogging makes f apply "logging" lines: a new one replaces that
// for the same place or discriminator, and a place at its default has
// none.
func emulateLogging(f *fakeRouter) {
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		for _, line := range strings.Split(input, "\n") {
			w := strings.Fields(strings.TrimPrefix(line, "no "))
			key := strings.Join(w[:2], " ")
			if w[1] == "discriminator" {
				key = strings.Join(w[:3], " ")
			}
			lines = slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(strings.TrimPrefix(l, "no ")+" ", key+" ") })
			place := w[1] == "console" || w[1] == "monitor"
			if off := strings.HasPrefix(line, "no "); off == place && (off || line != key) || !off && place && line != key {
				lines = slices.Insert(lines, slices.Index(lines, "end"), line)
			} else if !off && !place {
				lines = slices.Insert(lines, slices.Index(lines, "end"), line)
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

// loggingConfig builds nested values for the schema's types.
func loggingConfig(ts *testServer, vals map[string]any) map[string]any {
	typ := ts.resourceType("ios_logging")
	object := func(t tftypes.Type, v map[string]any) tftypes.Value {
		all := map[string]tftypes.Value{}
		for name, at := range t.(tftypes.Object).AttributeTypes {
			all[name] = tftypes.NewValue(at, v[name])
		}
		return tftypes.NewValue(t, all)
	}
	out := map[string]any{}
	for name, v := range vals {
		at := typ.AttributeTypes[name]
		if m, ok := at.(tftypes.Map); ok {
			all := map[string]tftypes.Value{}
			for k, e := range v.(map[string]any) {
				all[k] = object(m.ElementType, e.(map[string]any))
			}
			out[name] = all
			continue
		}
		var all map[string]tftypes.Value
		if err := object(at, v.(map[string]any)).As(&all); err != nil {
			ts.t.Fatal(err)
		}
		out[name] = all
	}
	return out
}

func TestLoggingResource(t *testing.T) {
	const typ = "ios_logging"
	f := cme00Router(t)
	emulateLogging(f)
	ts := newTestServer(t, f)
	same := func(what string, got map[string]tftypes.Value, want map[string]any) {
		t.Helper()
		for name, at := range ts.resourceType(typ).AttributeTypes {
			if name == "id" {
				continue
			}
			if w := tftypes.NewValue(at, loggingConfig(ts, want)[name]); !got[name].Equal(w) {
				t.Errorf("%s: %s = %v, want %v", what, name, got[name], w)
			}
		}
	}
	fan := map[string]any{"discriminator": "FAN"}
	filter := map[string]any{"FAN": map[string]any{"severity": "drops 3", "facility": "drops FAN", "mnemonics": "drops FAN"}}
	asIs := map[string]any{
		"discriminators": filter,
		"buffered":       map[string]any{"size": 10000, "discriminator": "FAN"},
		"persistent":     map[string]any{"url": "flash:/coldline-logs", "size": 104857600, "file_size": 104857600},
		"console":        fan, "monitor": fan,
	}
	same("imported", ts.read(typ, "anything"), asIs)
	state := ts.apply(typ, nil, loggingConfig(ts, asIs))
	wantSent(t, f)

	changed := map[string]any{
		"discriminators": map[string]any{"LAB": map[string]any{"message_body": "includes lab"}},
		"buffered":       map[string]any{"size": 8192, "severity": "warnings"},
		"console":        map[string]any{"severity": "off"},
		"monitor":        map[string]any{"severity": "errors", "discriminator": "LAB"},
	}
	state = ts.apply(typ, state, loggingConfig(ts, changed))
	same("changed", ts.refresh(typ, state), changed)
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	wantSent(t, f,
		"logging discriminator LAB msg-body includes lab\nno logging persistent\nno logging buffered\nlogging buffered 8192 warnings\n"+
			"no logging console\nlogging monitor discriminator LAB errors\nno logging discriminator FAN",
		"no logging buffered\nlogging console\nno logging monitor\nlogging monitor\nno logging discriminator LAB")
	same("cleared", ts.read(typ, "logging"), nil)
}

func TestLoggingInvalid(t *testing.T) {
	f := cme00Router(t)
	ts := newTestServer(t, f)
	for text, config := range map[string]map[string]any{
		"discriminators is empty":    {"discriminators": map[string]any{}},
		"up to 8 letters and digits": {"discriminators": map[string]any{"TOO LONG1": map[string]any{"severity": "drops 3"}}},
		"has nothing to filter by":   {"discriminators": map[string]any{"A": map[string]any{}}},
		"no discriminator A":         {"buffered": map[string]any{"size": 4096, "discriminator": "A"}},
		"console is empty":           {"console": map[string]any{}},
	} {
		_, diags := ts.tryApply("ios_logging", nil, loggingConfig(ts, config))
		wantError(t, text, diags, text)
	}
	wantSent(t, f)
	for s, ok := range map[string]bool{"drops 3": true, "includes CONFIG_I": true, "drops": false, "keeps 3": false, "drops a b": false, "drops a?": false, "": false} {
		if err := validateDiscriminatorRule(s); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
}
