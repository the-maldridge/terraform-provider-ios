package client

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/the-maldridge/bowden/transcript"
)

// fixturesDir holds the committed recordings.
const fixturesDir = "../../fixtures"

// Secrets a fixture may only hold scrubbed, with cmd/scrub: each
// pattern's first group must be all zeros (a hash: scrubbedHash).
var fixtureSecrets = []struct {
	what string
	re   *regexp.Regexp
}{
	// Type 7 is a reversible encoding, not a hash.
	{"a type 7 password or key", regexp.MustCompile(`(?:password|key|secret) 7 ([0-9A-Fa-f]+)`)},
	// "ip ssh pubkey-chain" fingerprints name the owner's keys.
	{"an SSH key fingerprint", regexp.MustCompile(`key-hash ssh-\w+ ([0-9A-Fa-f]+)`)},
	// SNMP communities print in the clear.
	{"an SNMP community", regexp.MustCompile(`snmp-server community (\S+)`)},
}

// cryptHash is a crypt(3)-style hash, as type 5 ("$1$"), 8 ("$8$") and
// 9 ("$9$") secrets print.
var cryptHash = regexp.MustCompile(`\$[0-9a-z]{1,2}\$[./0-9A-Za-z]{1,16}\$[./0-9A-Za-z]{8,}`)

// scrubbedHash is the one hash a committed fixture may hold.
const scrubbedHash = "$1$scrubbed$0000000000000000000000"

// TestFixturesHoldNoSecrets keeps the owner's secrets out of the
// committed recordings. A transcript is checked as the router sent it,
// joined across reads, since the console delivers a character at a
// time.
func TestFixturesHoldNoSecrets(t *testing.T) {
	err := filepath.WalkDir(fixturesDir, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == fixturesDir {
			return nil // nothing recorded yet
		}
		if err != nil || d.IsDir() {
			return err
		}
		text, err := fixtureText(path)
		if err != nil {
			return err
		}
		checkNoSecrets(t, path, text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// fixtureText is a fixture file's text; for a transcript, its header
// values and what the router sent.
func fixtureText(path string) (string, error) {
	if !strings.HasSuffix(path, ".transcript") {
		b, err := os.ReadFile(path)
		return string(b), err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	tr, err := transcript.Decode(f)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, h := range tr.Header {
		b.WriteString(h.Value + "\n")
	}
	for _, e := range tr.Events {
		b.Write(e.Data)
	}
	return b.String(), nil
}

func checkNoSecrets(t *testing.T, path, text string) {
	t.Helper()
	for _, s := range fixtureSecrets {
		for _, m := range s.re.FindAllStringSubmatch(text, -1) {
			if strings.Trim(m[1], "0") != "" {
				t.Errorf("%s holds %s (%.4s...); scrub it to zeros with cmd/scrub", path, s.what, m[1])
			}
		}
	}
	for _, h := range cryptHash.FindAllString(text, -1) {
		if h != scrubbedHash {
			t.Errorf("%s holds a password hash (%.6s...); replace it with %s", path, h, scrubbedHash)
		}
	}
}

func TestCheckNoSecrets(t *testing.T) {
	for text, bad := range map[string]bool{
		"username bob privilege 15 password 7 0822455D0A16":    true,
		"username bob privilege 15 password 7 000000000000":    false,
		"   key-hash ssh-rsa 0123456789ABCDEF0123456789ABCDEF": true,
		"   key-hash ssh-rsa 00000000000000000000000000000000": false,
		"enable secret 5 $1$abcd$Kx2mPq1Fz9bY7cW3dE5gH.":       true,
		"enable secret 5 " + scrubbedHash:                      false,
		"snmp-server community public RO":                      true,
		"snmp-server community 0000 RO":                        false,
		"hostname cme00":                                       false,
	} {
		ft := &testing.T{}
		checkNoSecrets(ft, "x", text)
		if ft.Failed() != bad {
			t.Errorf("checkNoSecrets(%q) failed = %v, want %v", text, ft.Failed(), bad)
		}
	}
}
