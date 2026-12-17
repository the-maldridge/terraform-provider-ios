package client

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

// RSA keys are not part of the running config. They are listed by
// ShowRSAKeys and made and removed by commands given in configuration
// mode. All of the router's words here are VERIFY: they are from Cisco
// documentation and have not been recorded from a router.

// ShowRSAKeys lists the public halves of the router's RSA keys.
const ShowRSAKeys = "show crypto key mypubkey rsa"

// The sizes IOS takes. Releases differ in the largest.
const (
	MinRSAModulus = 360
	MaxRSAModulus = 4096
)

// RSAKey is a named general purpose key.
type RSAKey struct {
	Label   string
	Modulus int
	// PublicKey is in the form of known_hosts and authorized_keys.
	PublicKey string
}

// GenerateRSAKeyCommand makes a key. With the modulus given IOS asks
// nothing, unless there is a key of that name already.
func GenerateRSAKeyCommand(label string, modulus int) string {
	return generateRSAPrefix + label + " modulus " + strconv.Itoa(modulus)
}

// ZeroizeRSAKeyCommand removes a key; IOS asks first.
func ZeroizeRSAKeyCommand(label string) string {
	return zeroizeRSAPrefix + label
}

const (
	generateRSAPrefix = "crypto key generate rsa label "
	zeroizeRSAPrefix  = "crypto key zeroize rsa "
)

// RunningRSAKey finds label in the output of ShowRSAKeys; nil when there
// is none. Output it does not understand is an error rather than "none",
// since a key is only made where there is none.
func RunningRSAKey(out, label string) (*RSAKey, error) {
	var (
		name, data string
		inData     bool
		names      int
		found      *RSAKey
	)
	end := func() error {
		inData = false
		if name != label || data == "" {
			return nil
		}
		if found != nil {
			return fmt.Errorf("ios: the router lists two keys named %q; usage keys are not supported", label)
		}
		der, err := hex.DecodeString(data)
		if err != nil {
			return halfRead("Key Data of " + label)
		}
		pub, err := x509.ParsePKIXPublicKey(der)
		if err != nil {
			return fmt.Errorf("ios: reading the public key %q: %w", label, err)
		}
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("ios: the key %q is not an RSA key", label)
		}
		sshPub, err := ssh.NewPublicKey(rsaPub)
		if err != nil {
			return fmt.Errorf("ios: reading the public key %q: %w", label, err)
		}
		found = &RSAKey{Label: label, Modulus: rsaPub.N.BitLen(), PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))}
		data = ""
		return nil
	}
	unknown := ""
	for _, line := range strings.Split(out, "\n") {
		text := strings.TrimSpace(line)
		if inData {
			if h := strings.ReplaceAll(text, " ", ""); h != "" && isHex(h) {
				data += h
				continue
			}
			if err := end(); err != nil {
				return nil, err
			}
		}
		switch {
		case strings.HasPrefix(text, "Key name:"):
			name, data = strings.TrimSpace(strings.TrimPrefix(text, "Key name:")), ""
			names++
		case text == "Key Data:":
			inData = true
		case text != "" && !strings.HasPrefix(text, "%") && names == 0:
			unknown = text
		}
	}
	if err := end(); err != nil {
		return nil, err
	}
	if unknown != "" {
		return nil, halfRead(unknown)
	}
	if found == nil && listsName(out, label) {
		return nil, halfRead("Key name: " + label)
	}
	return found, nil
}

// listsName reports whether out names the key at all.
func listsName(out, label string) bool {
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Key name:"); ok && strings.TrimSpace(rest) == label {
			return true
		}
	}
	return false
}

func isHex(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return !strings.ContainsRune("0123456789abcdefABCDEF", r)
	}) < 0
}
