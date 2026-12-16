package provider

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Hashes of made-up secrets.
const (
	hashA = "$1$abcd$0123456789ABCDEFGHIJK."
	hashB = "$1$wxyz$KJIHGFEDCBA9876543210/"
)

var userLine = regexp.MustCompile(`^(no )?username (\S+)(?: privilege (\d+))?(?: secret 5 (\S+))?$`)

// emulateUsers makes f take "username" lines as IOS does: a line changes
// only what it names, and privilege 1 is not shown.
func emulateUsers(f *fakeRouter) {
	f.onConfig = func(input string) {
		for _, line := range strings.Split(input, "\n") {
			m := userLine.FindStringSubmatch(line)
			cfg := f.shows["show running-config"]
			shown := regexp.MustCompile(`(?m)^username ` + regexp.QuoteMeta(m[2]) + `( privilege (\d+))?( .*)?\n`)
			old := shown.FindStringSubmatch(cfg)
			cfg = shown.ReplaceAllString(cfg, "")
			if m[1] == "" {
				level, rest := m[3], " secret 5 "+m[4]
				if old != nil && level == "" {
					level = old[2]
				}
				if m[4] == "" {
					rest = old[3]
				}
				if level != "" && level != "1" {
					rest = " privilege " + level + rest
				}
				cfg = strings.Replace(cfg, "\nend", "\nusername "+m[2]+rest+"\nend", 1)
			}
			f.shows["show running-config"] = cfg
		}
	}
}

func TestUserResource(t *testing.T) {
	const typ = "ios_user"
	f := cme00Router(t)
	emulateUsers(f)
	ts := newTestServer(t, f)
	wantAttrs(t, "imported", ts.read(typ, "maldridge"), map[string]any{"id": "maldridge", "name": "maldridge", "privilege": 15, "secret_hash": nil})
	// An account with a password can be adopted without its secret.
	ts.apply(typ, nil, map[string]any{"name": "maldridge", "privilege": 15})
	wantSent(t, f)
	_, diags := ts.tryApply(typ, nil, map[string]any{"name": "maldridge", "secret_hash": hashA})
	wantError(t, "password", diags, "has a password")
	_, diags = ts.tryApply(typ, nil, map[string]any{"name": "bob"})
	wantError(t, "no secret", diags, "needs a secret_hash")

	state := ts.apply(typ, nil, map[string]any{"name": "bob", "secret_hash": hashA})
	wantAttrs(t, "created", ts.attrs(ts.resourceType(typ), state), map[string]any{"id": "bob", "name": "bob", "privilege": 1, "secret_hash": hashA})
	state = ts.apply(typ, state, map[string]any{"name": "bob", "privilege": 2, "secret_hash": hashA})
	state = ts.apply(typ, state, map[string]any{"name": "bob", "privilege": 2, "secret_hash": hashB})
	wantAttrs(t, "changed", ts.refresh(typ, state), map[string]any{"privilege": 2, "secret_hash": hashB})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	wantSent(t, f, "username bob privilege 1 secret 5 "+hashA, "username bob privilege 2", "username bob secret 5 "+hashB, "no username bob")
	if got := ts.read(typ, "bob"); got != nil {
		t.Errorf("removed user reads as %v", got)
	}
}

// The provider of newTestServer logs in as "u".
func TestUserOwnAccount(t *testing.T) {
	const typ = "ios_user"
	for _, name := range []string{"u", "U"} {
		f := cme00Router(t)
		emulateUsers(f)
		f.shows["show running-config"] = strings.Replace(f.shows["show running-config"], "\nend", "\nusername "+name+" privilege 15 secret 5 "+hashA+"\nend", 1)
		ts := newTestServer(t, f)
		state := ts.apply(typ, nil, map[string]any{"name": name, "privilege": 15})
		_, diags := ts.tryApply(typ, state, map[string]any{"name": name, "privilege": 14})
		wantError(t, "lowered", diags, "could lock the provider out")
		wantSent(t, f)
		ts.apply(typ, state, nil)
		wantSent(t, f, "no username "+name)
	}
}

// A refused line is quoted in the error, but not its secret.
func TestUserErrorRedacted(t *testing.T) {
	f := cme00Router(t)
	f.onConfigErr = func(input string) error { return errors.New(`device rejected "` + input + `": % Invalid input`) }
	_, diags := newTestServer(t, f).tryApply("ios_user", nil, map[string]any{"name": "bob", "secret_hash": hashA})
	wantError(t, "refused", diags, "username bob privilege 1 secret 5 <redacted>")
	for _, d := range diags {
		if strings.Contains(d.Summary+d.Detail, hashA) {
			t.Errorf("the hash is in %q", d.Detail)
		}
	}
	cause := errors.New("x")
	if !errors.Is(redactedError{cause}, cause) {
		t.Error("redactedError hides its cause")
	}
}

func TestManagementServicesResource(t *testing.T) {
	const typ = "ios_management_services"
	f := cme00Router(t)
	ts := newTestServer(t, f)
	asIs := map[string]any{"id": "management-services", "ssh_version": 2, "ssh_timeout": 60, "ssh_authentication_retries": 2,
		"scp_server": true, "http_server": false, "https_server": false}
	wantAttrs(t, "imported", ts.read(typ, "anything"), asIs)
	base := overlaid(asIs, map[string]any{"id": nil})
	state := ts.apply(typ, nil, base)
	wantAttrs(t, "adopted", ts.attrs(ts.resourceType(typ), state), asIs)
	wantSent(t, f)

	f.onConfig = func(input string) {
		f.shows["show running-config"] = strings.Replace(f.shows["show running-config"], "ip ssh time-out 60", input, 1)
	}
	state = ts.apply(typ, state, overlaid(base, map[string]any{"ssh_timeout": 90}))
	wantAttrs(t, "changed", ts.refresh(typ, state), map[string]any{"ssh_timeout": 90, "ssh_version": 2, "scp_server": true})
	wantSent(t, f, "ip ssh time-out 90")
	// "no X" takes the line that sets X away.
	f.onConfig = func(input string) {
		for _, line := range strings.Split(input, "\n") {
			gone := strings.TrimPrefix(line, "no ")
			lines := strings.Split(f.shows["show running-config"], "\n")
			lines = slices.DeleteFunc(lines, func(l string) bool { return l == gone || strings.HasPrefix(l, gone+" ") })
			f.shows["show running-config"] = strings.Join(lines, "\n")
		}
	}
	f.config = nil
	ts.apply(typ, state, nil)
	wantSent(t, f, "no ip ssh version\nno ip ssh time-out\nno ip ssh authentication-retries\nno ip scp server enable")
}

func TestUserValidators(t *testing.T) {
	for _, s := range []string{"bob", "b.o-b_1@x", strings.Repeat("a", 64)} {
		if err := validateUserName(s); err != nil {
			t.Error(err)
		}
	}
	for _, s := range []string{"", "a b", "-a", "a\nend", "a?", strings.Repeat("a", 65)} {
		if validateUserName(s) == nil {
			t.Errorf("%q was accepted", s)
		}
	}
	if err := validateSecretHash(hashA); err != nil {
		t.Error(err)
	}
	if err := validateSecretHash("hunter2"); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("a secret that is not hashed: %v", err)
	}
}
