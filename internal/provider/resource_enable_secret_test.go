package provider

import (
	"strings"
	"testing"
)

func TestEnableSecretResource(t *testing.T) {
	const typ = "ios_enable_secret"
	// SYNTHETIC.
	const hashA, hashB = "$1$abcd$0123456789abcdefghijkl", "$1$abcd$ABCDEFGHIJKLMNOPQRSTUV"
	f := cme00Router(t)
	f.onConfig = func(input string) {
		cfg := f.shows["show running-config"]
		for _, line := range strings.Split(input, "\n") {
			what := strings.Join(strings.Fields(strings.TrimPrefix(line, "no "))[:2], " ")
			var keep []string
			for _, l := range strings.Split(cfg, "\n") {
				if !strings.HasPrefix(l, what+" ") {
					keep = append(keep, l)
				}
			}
			cfg = strings.Join(keep, "\n")
			if !strings.HasPrefix(line, "no ") {
				cfg = strings.Replace(cfg, "\nend", "\n"+line+"\nend", 1)
			}
		}
		f.shows["show running-config"] = cfg
	}
	f.onConfig("enable password junk")
	ts := newTestServer(t, f)
	if got := ts.read(typ, "x"); got != nil {
		t.Errorf("only a password reads as %v", got)
	}
	state := ts.apply(typ, nil, map[string]any{"secret_hash": hashA, "remove_password": false})
	wantAttrs(t, "password kept", ts.refresh(typ, state), map[string]any{"id": "enable-secret", "secret_hash": hashA, "remove_password": false})
	state = ts.apply(typ, state, map[string]any{"secret_hash": hashB})
	wantAttrs(t, "changed", ts.read(typ, "x"), map[string]any{"secret_hash": hashB, "remove_password": true})
	wantSent(t, f, "enable secret 5 "+hashA, "enable secret 5 "+hashB+"\nno enable password")

	// A password that comes back shows, and goes again.
	f.onConfig("enable password junk")
	ts = newTestServer(t, f)
	wantAttrs(t, "password is back", ts.refresh(typ, state), map[string]any{"remove_password": false})

	// A provider that needs the secret does not remove it.
	needs := newTestServerAs(t, f, map[string]string{"host": "fake", "username": "nobody", "password": "p", "enable_password": "e"})
	_, diags := needs.tryApply(typ, state, nil)
	wantError(t, "destroy", diags, "may need the enable secret")
	f.config = nil
	ts = newTestServer(t, f)
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	wantSent(t, f, "no enable secret")
	wantInvalid(t, ts, typ, map[string]any{"secret_hash": "hunter2"}, "not a hash IOS takes")
}
