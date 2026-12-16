package provider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"golang.org/x/crypto/ssh"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// Public keys made for the tests, and the hashes ssh-keygen -E md5 has for
// them.
const (
	pubA     = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCf11tH7HYu+M3UdlQ/yvATfbn4+gwdWADwv17HK32AgIysgbTsDO0hvlwz0uDLVLyRyY9NQ1s+z6whX7Uw+yIge+f/6VE90bLdsajijKaJIfb/6pVej4iIIQ++EAcCj1UT7CBL+si3jjmghY3NDJlTCFqjPcsexyWQjFCziEHlEgtF7jfTe3ZoHDO/tyYVWwmkxtQZfkfzfcTzNDuXouPXhbVbTL4BaRmkzclXrLu+K5Dbc8r1QtEt+nbWnkttOO18gdrV+L5gN0WJE3PGMPD+ZKxM1Eidb6IBX2SZMu068dot2G3Lqu+rw/nUHdhbu0mbNzkmh4f7bIIqilS+RFWd a@example"
	hashPubA = "E8189F0A5F8E955BA34A16EB15B211BB"
	pubB     = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQC2P887+bMEr3xV7LzTZzxuwQmQrRaNGV/MdGNgbYmnVOgal5Xak2l0jA1hwny5w5ASMkyAoTeuU2G/qs2n7RQYYO26Us+vvbQUuTSYdn5nSTfkEGYh821ocbGSsTTWeukbBr0cPv+Lo3p7eO1yEota4jSBJ7syALXYV9UOmunIU/GwOKQaFYa/k5MpcLsMcljvpKD/UArHOfE2LtN4loAUERpkL/Feb0+0BM+MIAweJT2wi1AX6XoQ4uaLHd/n+KZTDWYK8qnhDBjOzZ1HPNdW5FVTEQJr747WAM08viWx3fsrDWl736duqmse4zKDzVMtdur1yCXf63FCCYfz3ZsH b@example"
	hashPubB = "7AD96BE1232EC1F9CD91EFFC7F219F71"
)

// emulateKeyChain makes f keep "key-hash" lines of users that are in the
// chain or not yet.
func emulateKeyChain(f *fakeRouter) {
	f.onConfig = func(input string) {
		in := strings.Split(input, "\n")
		lines := strings.Split(f.shows["show running-config"], "\n")
		chain := slices.Index(lines, in[0])
		user := slices.Index(lines, "  "+in[1])
		if user < 0 {
			user = chain + 1
			lines = slices.Insert(lines, user, "  "+in[1])
		}
		if old, ok := strings.CutPrefix(in[2], "no "); ok {
			i := slices.Index(lines, "   "+old+" ")
			lines = slices.Delete(lines, i, i+1)
		} else {
			lines = slices.Insert(lines, user+1, "   "+in[2]+" ")
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

func TestSSHPubkeyResource(t *testing.T) {
	const typ = "ios_ssh_pubkey"
	f := cme00Router(t)
	emulateKeyChain(f)
	ts := newTestServer(t, f)
	bob := func(key string) map[string]any { return map[string]any{"username": "bob", "public_key": key} }
	state := ts.apply(typ, nil, bob(pubA))
	wantAttrs(t, "created", ts.attrs(ts.resourceType(typ), state), map[string]any{"id": "bob " + hashPubA, "username": "bob", "public_key": pubA, "key_hash": hashPubA})
	wantAttrs(t, "refreshed", ts.refresh(typ, state), map[string]any{"id": "bob " + hashPubA, "public_key": pubA, "key_hash": hashPubA})
	// Another comment is the same key.
	state = ts.apply(typ, state, bob(strings.Replace(pubA, "a@example", "laptop", 1)+"\n"))
	second := ts.apply(typ, nil, bob(pubB))
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	if got := ts.refresh(typ, state); got != nil {
		t.Errorf("removed key reads as %v", got)
	}
	wantAttrs(t, "the other key", ts.refresh(typ, second), map[string]any{"key_hash": hashPubB})
	const chain = "ip ssh pubkey-chain\nusername bob\n"
	wantSent(t, f, chain+"key-hash ssh-rsa "+hashPubA, chain+"key-hash ssh-rsa "+hashPubB, chain+"no key-hash ssh-rsa "+hashPubA)
}

// Only another key replaces the resource.
func TestSSHPubkeyPlan(t *testing.T) {
	const typ = "ios_ssh_pubkey"
	ts := newTestServer(t, cme00Router(t))
	ot := ts.resourceType(typ)
	prior := ts.object(ot, map[string]any{"id": "bob " + hashPubA, "username": "bob", "public_key": pubA, "key_hash": hashPubA})
	for name, tc := range map[string]struct {
		key      any
		replaces bool
		hash     any
	}{
		"same":    {pubA, false, hashPubA},
		"comment": {pubA + " x", false, hashPubA},
		"other":   {pubB, true, hashPubB},
		"unknown": {tftypes.UnknownValue, false, tftypes.UnknownValue},
	} {
		cfg := ts.object(ot, map[string]any{"username": "bob", "public_key": tc.key})
		proposed := ts.object(ot, map[string]any{"id": "bob " + hashPubA, "username": "bob", "public_key": tc.key, "key_hash": hashPubA})
		resp, err := ts.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{TypeName: typ, PriorState: prior, ProposedNewState: proposed, Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		failOnDiags(t, name, resp.Diagnostics)
		if got := len(resp.RequiresReplace) > 0; got != tc.replaces {
			t.Errorf("%s: replaces = %v", name, resp.RequiresReplace)
		}
		wantAttrs(t, name, ts.attrs(ot, resp.PlannedState), map[string]any{"key_hash": tc.hash})
	}
}

func TestSSHPubkeyImport(t *testing.T) {
	const typ = "ios_ssh_pubkey"
	f := cme00Router(t)
	emulateKeyChain(f)
	ts := newTestServer(t, f)
	ts.apply(typ, nil, map[string]any{"username": "bob", "public_key": pubA})
	for id, key := range map[string]any{"bob " + pubA: pubA, "bob " + pubA + "\n": pubA + "\n", "bob " + hashPubA: nil} {
		resp, err := ts.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: typ, ID: id})
		if err != nil {
			t.Fatal(err)
		}
		failOnDiags(t, "import", resp.Diagnostics)
		wantAttrs(t, id[:8], ts.refresh(typ, resp.ImportedResources[0].State), map[string]any{"id": "bob " + hashPubA, "username": "bob", "public_key": key, "key_hash": hashPubA})
	}
	for _, id := range []string{"", "bob", pubA, "bob 1234"} {
		resp, err := ts.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: typ, ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Diagnostics) == 0 {
			t.Errorf("%.20q was accepted", id)
		}
	}
}

func TestSSHPubkeyLastWayIn(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "id_rsa")
	if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	mine, err := client.PrivateKeyHash(file)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		cfg  Config
		key  client.SSHKey
		safe bool
	}{
		"key in use":       {Config{Username: "u", PrivateKeyFile: file}, client.SSHKey{User: "u", Hash: mine}, false},
		"other case":       {Config{Username: "u", PrivateKeyFile: file}, client.SSHKey{User: "U", Hash: mine}, false},
		"another key":      {Config{Username: "u", PrivateKeyFile: file}, client.SSHKey{User: "u", Hash: hashPubA}, true},
		"agent":            {Config{Username: "u", SSHAgent: true}, client.SSHKey{User: "u", Hash: hashPubA}, false},
		"password as well": {Config{Username: "u", Password: "p", PrivateKeyFile: file}, client.SSHKey{User: "u", Hash: mine}, true},
		"another user":     {Config{Username: "u", SSHAgent: true}, client.SSHKey{User: "bob", Hash: mine}, true},
		"file gone":        {Config{Username: "u", PrivateKeyFile: file + "x"}, client.SSHKey{User: "u", Hash: hashPubA}, false},
	} {
		if err := guardSSHKey(&tc.cfg, tc.key); (err == nil) != tc.safe {
			t.Errorf("%s: %v", name, err)
		}
	}
}
