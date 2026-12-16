package client

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Public keys made for the tests, and the hashes ssh-keygen -E md5 has for
// them.
const (
	pubA     = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCf11tH7HYu+M3UdlQ/yvATfbn4+gwdWADwv17HK32AgIysgbTsDO0hvlwz0uDLVLyRyY9NQ1s+z6whX7Uw+yIge+f/6VE90bLdsajijKaJIfb/6pVej4iIIQ++EAcCj1UT7CBL+si3jjmghY3NDJlTCFqjPcsexyWQjFCziEHlEgtF7jfTe3ZoHDO/tyYVWwmkxtQZfkfzfcTzNDuXouPXhbVbTL4BaRmkzclXrLu+K5Dbc8r1QtEt+nbWnkttOO18gdrV+L5gN0WJE3PGMPD+ZKxM1Eidb6IBX2SZMu068dot2G3Lqu+rw/nUHdhbu0mbNzkmh4f7bIIqilS+RFWd a@example"
	hashPubA = "E8189F0A5F8E955BA34A16EB15B211BB"
	pubB     = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQC2P887+bMEr3xV7LzTZzxuwQmQrRaNGV/MdGNgbYmnVOgal5Xak2l0jA1hwny5w5ASMkyAoTeuU2G/qs2n7RQYYO26Us+vvbQUuTSYdn5nSTfkEGYh821ocbGSsTTWeukbBr0cPv+Lo3p7eO1yEota4jSBJ7syALXYV9UOmunIU/GwOKQaFYa/k5MpcLsMcljvpKD/UArHOfE2LtN4loAUERpkL/Feb0+0BM+MIAweJT2wi1AX6XoQ4uaLHd/n+KZTDWYK8qnhDBjOzZ1HPNdW5FVTEQJr747WAM08viWx3fsrDWl736duqmse4zKDzVMtdur1yCXf63FCCYfz3ZsH b@example"
	hashPubB = "7AD96BE1232EC1F9CD91EFFC7F219F71"
	pubEd    = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFLQgbCMLcj8Z5hyszkgbBJXpp+/qfbk/UwTEHRcNtSF ed@example"
)

func TestSSHKeyHash(t *testing.T) {
	for key, want := range map[string]string{
		pubA: hashPubA, pubB: hashPubB, pubA + "\n": hashPubA,
		strings.TrimSuffix(pubA, " a@example"): hashPubA, pubA + " with more words": hashPubA,
	} {
		if got, err := SSHKeyHash(key); err != nil || got != want {
			t.Errorf("%.20s...: %q, %v, want %q", key, got, err, want)
		}
	}
	for key, text := range map[string]string{
		"": "not in OpenSSH format", "hunter2": "not in OpenSSH format", pubA[:100]: "not in OpenSSH format",
		hashPubA: "not in OpenSSH format", pubEd: "takes only ssh-rsa", "no-pty " + pubA: "no options", pubA + "\n" + pubB: "one line",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nhunter2\n": "one line",
	} {
		_, err := SSHKeyHash(key)
		wantErr(t, key, err, text)
		if err != nil && strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%v quotes the key", err)
		}
	}
}

func TestPrivateKeyHash(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "id_rsa")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	want, err := SSHKeyHash(string(ssh.MarshalAuthorizedKey(pub)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := PrivateKeyHash(path); err != nil || got != want {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
	if _, err := PrivateKeyHash(path + "x"); err == nil {
		t.Error("a missing file has a hash")
	}
}

func TestSSHKeys(t *testing.T) {
	// Scrubbed to zeros in the recording.
	zeros := strings.Repeat("0", 32)
	if has, err := RunningSSHKey(cme00Config(t), SSHKey{"maldridge", zeros}); err != nil || !has {
		t.Errorf("cme00: %v, %v", has, err)
	}
	cfg := parse(t, "ip ssh pubkey-chain\n  username bob\n   key-hash ssh-rsa "+hashPubA+" bob on his laptop\n   key-hash ssh-ed25519 "+hashPubB+" \n  username eve\n  quit\n")
	for _, tc := range []struct {
		key     SSHKey
		present bool
		want    string
	}{
		{SSHKey{"bob", hashPubA}, true, ""},
		{SSHKey{"bob", hashPubA}, false, "ip ssh pubkey-chain\nusername bob\nno key-hash ssh-rsa " + hashPubA},
		{SSHKey{"bob", hashPubB}, true, "ip ssh pubkey-chain\nusername bob\nkey-hash ssh-rsa " + hashPubB},
		{SSHKey{"eve", hashPubA}, false, ""},
		{SSHKey{"eve", hashPubA}, true, "ip ssh pubkey-chain\nusername eve\nkey-hash ssh-rsa " + hashPubA},
		{SSHKey{"Bob", hashPubA}, false, ""},
	} {
		if got, err := BuildSSHKeyConfig(cfg, tc.key, tc.present); err != nil || got != tc.want {
			t.Errorf("%s %v: %q, %v, want %q", tc.key.ID(), tc.present, got, err, tc.want)
		}
	}
	if got, err := BuildSSHKeyConfig(Lines{}, SSHKey{"bob", hashPubA}, false); err != nil || got != "" {
		t.Errorf("no chain: %q, %v", got, err)
	}
	for _, c := range []string{"ip ssh pubkey-ch\n", "ip ssh pubkey-chain\n  username\n", "ip ssh pubkey-chain\n  username bob\n   key-ha\n"} {
		_, err := RunningSSHKey(parse(t, c), SSHKey{"bob", hashPubA})
		wantErr(t, c, err, "cannot parse")
	}
	for id, ok := range map[string]bool{"bob " + hashPubA: true, "bob": false, hashPubA: false, "bob " + strings.ToLower(hashPubA): false, "bob " + pubA: false, "": false} {
		if k, err := ParseSSHKeyID(id); (err == nil) != ok || ok && k.ID() != id {
			t.Errorf("%q: %+v, %v", id, k, err)
		}
	}
}
