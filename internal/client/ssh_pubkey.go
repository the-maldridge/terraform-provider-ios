package client

import (
	"crypto/md5"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
)

// sshKeyHashRe is a key the way IOS keeps it: the MD5 hash in capitals.
var sshKeyHashRe = regexp.MustCompile(`^[0-9A-F]{32}$`)

// SSHKey is a public key of a user, by its hash.
type SSHKey struct {
	User, Hash string
}

// ID is the user and the hash.
func (k SSHKey) ID() string { return k.User + " " + k.Hash }

// ParseSSHKeyID reads what ID writes.
func ParseSSHKeyID(id string) (SSHKey, error) {
	user, hash, _ := strings.Cut(id, " ")
	if user == "" || !sshKeyHashRe.MatchString(hash) {
		return SSHKey{}, fmt.Errorf("ios: id %q is not a user and a key-hash of 32 digits and capital letters", id)
	}
	return SSHKey{User: user, Hash: hash}, nil
}

// SSHKeyHash turns a public key in OpenSSH format ("ssh-rsa AAAA...
// comment") into the hash IOS has for it. IOS never shows the key itself:
// one given to it whole, with "key-string", is kept as its hash too.
//
// Errors do not quote the key: it could be a private one, by mistake.
func SSHKeyHash(publicKey string) (string, error) {
	line := strings.TrimSpace(publicKey)
	if strings.Contains(line, "\n") {
		return "", errors.New("ios: the key must be one line, as in an OpenSSH .pub file")
	}
	key, _, options, _, err := ssh.ParseAuthorizedKey([]byte(line))
	switch {
	case err != nil:
		return "", errors.New(`ios: the key is not in OpenSSH format, such as "ssh-rsa AAAA... comment"`)
	case len(options) > 0:
		return "", errors.New("ios: IOS has no options for a key; give it from the ssh-rsa on")
	case key.Type() != ssh.KeyAlgoRSA:
		return "", fmt.Errorf("ios: the key is %s; IOS takes only ssh-rsa", key.Type())
	}
	return hashOfKey(key), nil
}

func hashOfKey(key ssh.PublicKey) string { return fmt.Sprintf("%X", md5.Sum(key.Marshal())) }

// PrivateKeyHash is SSHKeyHash for the public half of the private key at
// path.
func PrivateKeyHash(path string) (string, error) {
	signer, err := LoadPrivateKey(path)
	if err != nil {
		return "", err
	}
	return hashOfKey(signer.PublicKey()), nil
}

// RunningSSHKey reports whether the router has the key. The comment a
// key can have there is not looked at.
func RunningSSHKey(cfg Lines, key SSHKey) (bool, error) {
	chain, err := cfg.One("ip ssh pubkey-chain")
	if err != nil || chain == nil {
		return false, err
	}
	user, err := chain.Children.One("username", key.User)
	if err != nil || user == nil {
		return false, err
	}
	hashes, err := user.Children.Find("key-hash")
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(hashes, func(l *Line) bool {
		f := l.Fields()
		return len(f) > 2 && f[1] == ssh.KeyAlgoRSA && strings.EqualFold(f[2], key.Hash)
	}), nil
}

// BuildSSHKeyConfig returns the configuration that adds a key (present)
// or removes it; "" when there is nothing to change.
//
// A user left without keys stays in the chain: its "no username" would
// remove the account itself if the router were not in the chain after
// all.
func BuildSSHKeyConfig(cfg Lines, key SSHKey, present bool) (string, error) {
	has, err := RunningSSHKey(cfg, key)
	if err != nil || has == present {
		return "", err
	}
	line := "key-hash " + ssh.KeyAlgoRSA + " " + key.Hash
	if !present {
		line = "no " + line
	}
	return "ip ssh pubkey-chain\nusername " + key.User + "\n" + line, nil
}
