package provider

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The key listing here is SYNTHETIC.
func TestRSAKeyResource(t *testing.T) {
	listing := func(bits int) string {
		k, err := rsa.GenerateKey(rand.Reader, bits)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("Key name: rtr1\n Usage: General Purpose Key\n Key Data:\n  %X\n", der)
	}
	const show = "show crypto key mypubkey rsa"
	f := &fakeRouter{shows: map[string]string{show: ""}}
	f.onConfig = func(in string) {
		switch {
		case strings.HasSuffix(in, "modulus 1024"):
			f.shows[show] = listing(1024)
		case strings.HasSuffix(in, "modulus 2048"):
			f.shows[show] = listing(2048)
		default:
			f.shows[show] = ""
		}
	}
	ts := newTestServer(t, f)
	config := func(bits int) map[string]any { return map[string]any{"label": "rtr1", "modulus": bits} }

	state := ts.apply("ios_rsa_key", nil, config(1024))
	wantSent(t, f, "crypto key generate rsa label rtr1 modulus 1024")

	// A key that is there is not written over.
	f.config = nil
	if _, diags := ts.tryApply("ios_rsa_key", nil, config(2048)); len(diags) == 0 {
		t.Error("a second create succeeded")
	}
	wantSent(t, f)

	got := ts.refresh("ios_rsa_key", state)
	bits := got["modulus"]
	if !bits.Equal(tftypes.NewValue(tftypes.Number, 1024)) {
		t.Errorf("modulus: %s", bits)
	}

	state = ts.apply("ios_rsa_key", state, config(2048))
	wantSent(t, f, "crypto key zeroize rsa rtr1\ncrypto key generate rsa label rtr1 modulus 2048")

	f.config = nil
	ts.apply("ios_rsa_key", state, nil)
	wantSent(t, f, "crypto key zeroize rsa rtr1")
	if got := ts.read("ios_rsa_key", "rtr1"); got != nil {
		t.Errorf("still there: %v", got)
	}
}
