package provider

import (
	"slices"
	"testing"
)

// The fake router here only records what it is sent and answers with a
// config that already has it, or not at all.
func TestDialPeerCorResources(t *testing.T) {
	const config = "!\ndial-peer cor custom\n name red\n!\ndial-peer cor list mine\n member red\n!\nend\n"
	f := &fakeRouter{shows: map[string]string{"show running-config": config}}
	ts := newTestServer(t, f)
	wantAttrs(t, "names", ts.read("ios_dial_peer_cor_custom", "cor-custom"), map[string]any{"id": "cor-custom"})
	wantAttrs(t, "list", ts.read("ios_dial_peer_cor_list", "mine"), map[string]any{"name": "mine"})
	ts.apply("ios_dial_peer_cor_custom", nil, map[string]any{"names": stringSet("red")})
	state := ts.apply("ios_dial_peer_cor_list", nil, map[string]any{"name": "mine", "members": stringSet("red")})
	if len(f.config) != 0 {
		t.Fatalf("adopting sent %q", f.config)
	}
	f.onConfig = func(string) { f.shows["show running-config"] = "!\nend\n" }
	ts.apply("ios_dial_peer_cor_list", state, nil)
	if want := []string{"no dial-peer cor list mine"}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
}
