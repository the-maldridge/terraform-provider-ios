package client

import (
	"maps"
	"testing"
)

// The configs here are SYNTHETIC.
func TestNumberedBlockRunning(t *testing.T) {
	cfg := parse(t, `voice class codec 1
 codec preference 1 g711ulaw
 codec preference 2 g729r8 bytes 40
voice class codec 10
voice class h323 1
 h225 timeout setup 3
voice translation-rule 4
 rule 1 /^9\(.*\)/ /\1/ type any national
 rule 10 reject /^900/
voice translation-profile out
 translate called 4
 translate redirect-called 5
`)
	for _, tc := range []struct {
		b    NumberedBlock
		id   string
		want map[string]string
	}{
		{CodecClass, "1", map[string]string{"1": "g711ulaw", "2": "g729r8 bytes 40"}},
		{CodecClass, "10", map[string]string{}},
		{CodecClass, "2", nil},
		{TranslationRule, "4", map[string]string{"1": `/^9\(.*\)/ /\1/ type any national`, "10": "reject /^900/"}},
		{TranslationProfile, "out", map[string]string{"called": "4", "redirect-called": "5"}},
		{TranslationProfile, "ou", nil},
	} {
		got, err := tc.b.Running(cfg, tc.id)
		if err != nil || (got == nil) != (tc.want == nil) || !maps.Equal(got, tc.want) {
			t.Errorf("%s %s: %v, %v, want %v", tc.b.Header, tc.id, got, err, tc.want)
		}
	}
	for _, block := range []string{
		"voice class cod\n", "voice class codec\n", "voice class codec 1\n codec pref\n", "voice class codec 1\n codec preference 1\n",
		"voice class codec 1\n codec preference 1 g711ulaw\n codec preference 1 g711alaw\n",
	} {
		_, err := CodecClass.Running(parse(t, block), "1")
		wantErr(t, block, err, "cannot parse")
	}
	_, err := TranslationRule.Running(parse(t, "voice translation-rule 4\n rule 1\n"), "4")
	wantErr(t, "rule cut", err, "cannot parse")
}

func TestNumberedBlockBuild(t *testing.T) {
	type m = map[string]string
	for name, tc := range map[string]struct {
		b                NumberedBlock
		current, desired m
		want             string
	}{
		"create":         {TranslationRule, nil, m{"10": "/a/ /b/", "2": "/^9/ //"}, "voice translation-rule 5\nrule 2 /^9/ //\nrule 10 /a/ /b/"},
		"create empty":   {TranslationProfile, nil, m{}, "voice translation-profile 5"},
		"unchanged":      {TranslationRule, m{"1": "/a/ /b/"}, m{"1": "/a/ /b/"}, ""},
		"change rule":    {TranslationRule, m{"1": "/a/ /b/", "2": "/c/ /d/"}, m{"1": "/a/ /c/"}, "voice translation-rule 5\nno rule 2\nrule 1 /a/ /c/"},
		"swap codecs":    {CodecClass, m{"1": "g711ulaw", "2": "g711alaw", "3": "g729r8"}, m{"1": "g711alaw", "2": "g711ulaw", "3": "g729r8"}, "voice class codec 5\nno codec preference 1 g711ulaw\nno codec preference 2 g711alaw\ncodec preference 1 g711alaw\ncodec preference 2 g711ulaw"},
		"change profile": {TranslationProfile, m{"called": "1", "calling": "2"}, m{"called": "3"}, "voice translation-profile 5\nno translate calling 2\ntranslate called 3"},
	} {
		if got := tc.b.Build("5", tc.current, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	cfg := parse(t, "voice class codec 1\n codec preference 1\n")
	for id, want := range map[string]string{"1": "no voice class codec 1", "10": ""} {
		if got, err := CodecClass.BuildDelete(cfg, id); err != nil || got != want {
			t.Errorf("delete %s: %q, %v, want %q", id, got, err, want)
		}
	}
}
