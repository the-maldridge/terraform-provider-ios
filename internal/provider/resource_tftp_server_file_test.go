package provider

import (
	"slices"
	"testing"
)

func TestTFTPServerFileResource(t *testing.T) {
	const typ = "ios_tftp_server_file"
	f := cme00Router(t)
	emulateLines(f)
	before := f.shows["show running-config"]
	ts := newTestServer(t, f)

	const tones = "flash:g3-tones.xml alias United_States/g3-tones.xml"
	wantAttrs(t, "imported", ts.read(typ, tones), map[string]any{
		"id": tones, "file": "flash:g3-tones.xml", "alias": "United_States/g3-tones.xml", "access_list": nil,
	})
	wantAttrs(t, "imported without alias", ts.read(typ, "flash:SCCP11.9-2-1S.loads"), map[string]any{"file": "flash:SCCP11.9-2-1S.loads", "alias": nil})
	if got := ts.read(typ, "flash:g3-tones.xml"); got != nil {
		t.Errorf("the file without its alias = %v, want none", got)
	}
	_, diags := ts.tryRead(typ, "flash:a as b")
	wantError(t, "import of a bad id", diags, "is not a file")

	ts.apply(typ, nil, map[string]any{"file": "flash:g3-tones.xml", "alias": "United_States/g3-tones.xml"})
	if len(f.config) != 0 {
		t.Errorf("adopting sent %q", f.config)
	}
	state := ts.apply(typ, nil, map[string]any{"file": "flash:a.xml", "alias": "b.xml"})
	state = ts.apply(typ, state, map[string]any{"file": "flash:a.xml", "alias": "b.xml", "access_list": "10"})
	wantAttrs(t, "refreshed", ts.refresh(typ, state), map[string]any{"id": "flash:a.xml alias b.xml", "access_list": "10"})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	if want := []string{
		"tftp-server flash:a.xml alias b.xml",
		"no tftp-server flash:a.xml alias b.xml\ntftp-server flash:a.xml alias b.xml 10",
		"no tftp-server flash:a.xml alias b.xml 10",
	}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
	if f.shows["show running-config"] != before {
		t.Error("the rest of the running config changed")
	}
}

func TestValidateLocalFile(t *testing.T) {
	for s, ok := range map[string]bool{
		"flash:a.xml": true, "flash:/d/a.xml": true, "nvram:startup-config": true,
		"": false, "a.xml": false, "flash:": false, "flash:a b": false, "flash:a?": false,
	} {
		if (validateLocalFile(s) == nil) != ok {
			t.Errorf("%q: accepted is not %v", s, ok)
		}
	}
}
