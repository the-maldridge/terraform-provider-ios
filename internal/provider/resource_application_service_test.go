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

// emulateApplication makes f apply config to the services of its
// "application" block. Like cme00 it refuses "service NAME URL" for a
// service it has, and then what follows.
func emulateApplication(f *fakeRouter) {
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		// service returns where the service called name is; its end is
		// its " !".
		service := func(name string) (start, end int) {
			start = slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, " service "+name+" ") })
			if start < 0 {
				return -1, -1
			}
			return start, start + slices.Index(lines[start:], " !")
		}
		in := ""
		for _, line := range strings.Split(input, "\n") {
			w := strings.Fields(line)
			switch {
			case line == "application":
			case w[0] == "service":
				in = w[1]
				if start, _ := service(in); (start >= 0) != (len(w) == 2) {
					in = ""
				} else if start < 0 {
					app := slices.Index(lines, "application")
					lines = slices.Insert(lines, app+1, " "+line, " !")
				}
			case w[0] == "no" && w[1] == "service":
				start, end := service(w[2])
				lines = slices.Delete(lines, start, end+1)
			case in == "":
			case w[0] == "no":
				start, end := service(in)
				i := slices.Index(lines[start:end], "  "+strings.TrimPrefix(line, "no "))
				lines = slices.Delete(lines, start+i, start+i+1)
			default:
				start, end := service(in)
				name := w[:2]
				if w[0] == "paramspace" {
					name = w[:3]
				}
				at := slices.IndexFunc(lines[start:end], func(l string) bool {
					return strings.HasPrefix(l, "  "+strings.Join(name, " ")+" ")
				})
				if at >= 0 {
					lines[start+at] = "  " + line
				} else {
					lines = slices.Insert(lines, end, "  "+line)
				}
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

func stringMap(m map[string]string) map[string]tftypes.Value {
	out := map[string]tftypes.Value{}
	for k, v := range m {
		out[k] = tftypes.NewValue(tftypes.String, v)
	}
	return out
}

func stringMaps(m map[string]map[string]string) map[string]tftypes.Value {
	out := map[string]tftypes.Value{}
	for k, v := range m {
		out[k] = tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, stringMap(v))
	}
	return out
}

func TestApplicationServiceResource(t *testing.T) {
	const typ = "ios_application_service"
	f := cme00Router(t)
	emulateApplication(f)
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)

	if got := ts.read(typ, "toad"); got != nil {
		t.Errorf("toad = %v, want none", got)
	}
	// Each kind as cme00 has it: imported and adopted alike, sending
	// nothing.
	for _, config := range []map[string]any{
		{"name": "frog", "url": "flash:/apps/frogtips.tcl"},
		{"name": "911", "url": "flash:/apps/playback.tcl", "params": stringMap(map[string]string{"playback-file": "flash:/media/vertical/911.au"})},
		{"name": "anac", "url": "flash:/apps/anac.tcl", "paramspaces": stringMaps(map[string]map[string]string{"english": {"index": "1", "location": "flash:/media/en/"}})},
	} {
		adopted := ts.attrs(ts.resourceType(typ), ts.apply(typ, nil, config))
		for name, v := range ts.read(typ, config["name"].(string)) {
			if !v.Equal(adopted[name]) {
				t.Errorf("%s %s: imported as %v, adopted as %v", config["name"], name, v, adopted[name])
			}
		}
	}
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}

	state := ts.apply(typ, nil, map[string]any{
		"name": "menu", "url": "flash:/apps/a.tcl", "params": stringMap(map[string]string{"file": "x y", "pin": "1"}),
		"paramspaces": stringMaps(map[string]map[string]string{"english": {"index": "1"}}),
	})
	state = ts.apply(typ, state, map[string]any{"name": "menu", "url": "flash:/apps/a.tcl", "params": stringMap(map[string]string{"file": "z"})})
	state = ts.apply(typ, state, map[string]any{"name": "menu", "url": "flash:/apps/b.tcl", "params": stringMap(map[string]string{"file": "z"})})
	for name, v := range ts.refresh(typ, state) {
		if want := ts.attrs(ts.resourceType(typ), state)[name]; !v.Equal(want) {
			t.Errorf("%s: refreshed as %v, want %v", name, v, want)
		}
	}
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	if want := []string{
		"application\nservice menu flash:/apps/a.tcl\nparam file x y\nparam pin 1\nparamspace english index 1",
		"application\nservice menu\nno param pin 1\nno paramspace english index 1\nparam file z",
		"application\nno service menu flash:/apps/a.tcl\nservice menu flash:/apps/b.tcl\nparam file z",
		"application\nno service menu flash:/apps/b.tcl",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	if f.shows["show running-config"] != before {
		t.Error("the rest of the running config changed")
	}
}

func TestApplicationServiceValidators(t *testing.T) {
	for s, ok := range map[string]bool{
		"flash:/apps/a.tcl": true, "tftp://192.0.2.1/a.tcl": true, "builtin:app": true,
		"": false, "a.tcl": false, "flash:": false, "flash:/a b.tcl": false, "flash:/a?.tcl": false,
	} {
		if (validateScriptURL(s) == nil) != ok {
			t.Errorf("%q: accepted is not %v", s, ok)
		}
	}
	strs := func(kv ...string) types.Map {
		m := map[string]attr.Value{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = types.StringValue(kv[i+1])
		}
		return types.MapValueMust(types.StringType, m)
	}
	nested := func(m types.Map) types.Map {
		return types.MapValueMust(types.MapType{ElemType: types.StringType}, map[string]attr.Value{"english": m})
	}
	for name, tc := range map[string]struct {
		m  types.Map
		ok bool
	}{
		"null":           {types.MapNull(types.StringType), true},
		"unknown":        {types.MapUnknown(types.StringType), true},
		"good":           {strs("file", "a b"), true},
		"unknown value":  {types.MapValueMust(types.StringType, map[string]attr.Value{"a": types.StringUnknown()}), true},
		"null value":     {types.MapValueMust(types.StringType, map[string]attr.Value{"a": types.StringNull()}), false},
		"empty":          {strs(), false},
		"name":           {strs("a b", "1"), false},
		"empty value":    {strs("a", ""), false},
		"line in value":  {strs("a", "1\nend"), false},
		"nested":         {nested(strs("index", "1")), true},
		"nested empty":   {nested(strs()), false},
		"nested bad":     {nested(strs("index", "1?")), false},
		"nested unknown": {nested(types.MapUnknown(types.StringType)), true},
	} {
		var resp validator.MapResponse
		paramMap{}.ValidateMap(context.Background(), validator.MapRequest{Path: path.Root("x"), ConfigValue: tc.m}, &resp)
		if resp.Diagnostics.HasError() == tc.ok {
			t.Errorf("%s: %v", name, resp.Diagnostics)
		}
	}
}
