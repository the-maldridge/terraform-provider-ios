package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// wantInvalid checks that a configuration is refused with text.
func wantInvalid(t *testing.T, ts *testServer, typ string, config map[string]any, text string) {
	t.Helper()
	resp, err := ts.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
		TypeName: typ, Config: ts.object(ts.resourceType(typ), config),
	})
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, typ, resp.Diagnostics, text)
}

func TestNumberedBlockResources(t *testing.T) {
	for _, tc := range []struct {
		typ, keyword, entries string
		first, second         map[string]string
		sent                  []string
	}{
		{"ios_voice_translation_rule", "voice translation-rule", "rules",
			map[string]string{"1": `/^9\(.*\)/ /\1/`, "2": "reject /^900/"}, map[string]string{"1": "/^8/ //", "10": "/^7/ /6/ type any national"},
			[]string{
				"voice translation-rule 5\nrule 1 /^9\\(.*\\)/ /\\1/\nrule 2 reject /^900/",
				"voice translation-rule 5\nno rule 2\nrule 1 /^8/ //\nrule 10 /^7/ /6/ type any national",
				"no voice translation-rule 5",
			}},
		{"ios_voice_class_codec", "voice class codec", "preferences",
			map[string]string{"1": "g711ulaw", "2": "g729r8 bytes 40"}, map[string]string{"1": "g729r8 bytes 40", "2": "g711ulaw"},
			[]string{
				"voice class codec 5\ncodec preference 1 g711ulaw\ncodec preference 2 g729r8 bytes 40",
				"voice class codec 5\nno codec preference 1 g711ulaw\nno codec preference 2 g729r8 bytes 40\ncodec preference 1 g729r8 bytes 40\ncodec preference 2 g711ulaw",
				"no voice class codec 5",
			}},
	} {
		f := cme00Router(t)
		emulateBlocks(f, tc.keyword)
		before := f.shows["show running-config"]
		ts := newTestServer(t, f)
		entries := func(what string, want map[string]string) {
			t.Helper()
			got := ts.read(tc.typ, "5")
			if w := tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, stringMap(want)); !got[tc.entries].Equal(w) {
				t.Errorf("%s %s: got %v, want %v", tc.typ, what, got[tc.entries], want)
			}
			wantAttrs(t, what, got, map[string]any{"id": "5", "tag": 5})
		}
		state := ts.apply(tc.typ, nil, map[string]any{"tag": 5, tc.entries: stringMap(tc.first)})
		entries("created", tc.first)
		// Another resource for the same one adopts it.
		ts.apply(tc.typ, nil, map[string]any{"tag": 5, tc.entries: stringMap(tc.first)})
		state = ts.apply(tc.typ, state, map[string]any{"tag": 5, tc.entries: stringMap(tc.second)})
		entries("changed", tc.second)
		ts.apply(tc.typ, state, nil)
		ts.apply(tc.typ, state, nil)
		wantSent(t, f, tc.sent...)
		if got := ts.read(tc.typ, "5"); got != nil {
			t.Errorf("%s: removed, but reads as %v", tc.typ, got)
		}
		if f.shows["show running-config"] != before {
			t.Errorf("%s: the rest of the running config changed", tc.typ)
		}
		_, diags := ts.tryRead(tc.typ, "five")
		wantError(t, "bad id", diags, "is not a tag")
		for key, text := range map[string]string{"0": "must be a number from 1", "01": "must be a number from 1", "101": "must be a number from 1", "a": "must be a number from 1"} {
			wantInvalid(t, ts, tc.typ, map[string]any{"tag": 5, tc.entries: stringMap(map[string]string{key: "x"})}, text)
		}
		wantInvalid(t, ts, tc.typ, map[string]any{"tag": 5, tc.entries: stringMap(nil)}, "at least one")
	}
}

func TestNumberedBlockValidators(t *testing.T) {
	for name, tc := range map[string]struct {
		check   func(string) error
		ok, bad []string
	}{
		"rule": {validateTranslationRule,
			[]string{"/^.../ //", `/^\([2-9]..\)$/ /555\1/`, "reject /^900/", "/1/ /2/ type any national plan any isdn", "// /1/"},
			[]string{"", "/1/", "1 2", "/1/ /2", "/1/  /2/", "/1?/ /2/", "reject /1/ /2/", "/1/ /2/ ", "/1/ /2/\nend", "/1/ /2/ junk"}},
		"codec":   {validateCodecPreference, []string{"clear-channel", "g711ulaw", "g729r8 bytes 40", "ilbc mode 20"}, []string{"", "1", "g711ulaw bytes", "g711ulaw\nend", "G711ulaw"}},
		"profile": {validateProfileName, []string{"to_carrier", "a.b-1"}, []string{"", "a b", "a?", "a\nend"}},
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
}

func TestVoiceTranslationProfileResource(t *testing.T) {
	const typ = "ios_voice_translation_profile"
	f := cme00Router(t)
	emulateBlocks(f, "voice translation-profile")
	ts := newTestServer(t, f)
	state := ts.apply(typ, nil, map[string]any{"name": "carrier", "called": 5, "calling": 6})
	wantAttrs(t, "created", ts.read(typ, "carrier"), map[string]any{"id": "carrier", "name": "carrier", "called": 5, "calling": 6, "redirect_called": nil, "redirect_target": nil})
	// What the resource has no attribute for stays.
	f.onConfig("voice translation-profile carrier\ntranslate callback-number 7")
	ts = newTestServer(t, f)
	state = ts.apply(typ, state, map[string]any{"name": "carrier", "called": 8, "redirect_called": 9, "redirect_target": 10})
	wantAttrs(t, "changed", ts.refresh(typ, state), map[string]any{"called": 8, "calling": nil, "redirect_called": 9, "redirect_target": 10})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	wantSent(t, f,
		"voice translation-profile carrier\ntranslate called 5\ntranslate calling 6",
		"voice translation-profile carrier\nno translate calling 6\ntranslate called 8\ntranslate redirect-called 9\ntranslate redirect-target 10",
		"no voice translation-profile carrier")
	_, diags := ts.tryRead(typ, "a b")
	wantError(t, "bad id", diags, "must be 1 to 31")

	f.onConfig("voice translation-profile odd\ntranslate called x")
	_, diags = newTestServer(t, f).tryRead(typ, "odd")
	wantError(t, "not a number", diags, "is not a rule")
}
