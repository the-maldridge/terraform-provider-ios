package client

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/the-maldridge/bowden/transcript"
)

// Hashes of made-up secrets.
const (
	hashA = "$1$abcd$0123456789ABCDEFGHIJK."
	hashB = "$1$wxyz$KJIHGFEDCBA9876543210/"
)

var hashScrypt = "$9$" + strings.Repeat("s", 14) + "$" + strings.Repeat("h", 43)

func ptr[T any](v T) *T { return &v }

func TestSecretHashType(t *testing.T) {
	for hash, want := range map[string]string{
		hashA: "5", hashScrypt: "9", strings.Replace(hashScrypt, "$9", "$8", 1): "8",
		"": "", "hunter2": "", hashA + "x": "", hashA[:20]: "", "$1$ab cd$0123456789ABCDEFGHIJK.": "", hashA + "\nend": "", "$6$abcd$xyz": "",
	} {
		if got := SecretHashType(hash); got != want {
			t.Errorf("%q: %q, want %q", hash, got, want)
		}
	}
}

func TestRunningUser(t *testing.T) {
	got, err := RunningUser(cme00Config(t), "maldridge")
	if want := (&User{Name: "maldridge", Privilege: 15, HasPassword: true, Password: got.Password}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("cme00: %+v, %v, want %+v", got, err, want)
	}
	for line, want := range map[string]*User{
		"username bob secret 5 " + hashA:                   {Name: "bob", Privilege: 1, SecretHash: hashA},
		"username bob privilege 0 secret 5 " + hashA:       {Name: "bob", SecretHash: hashA},
		"username bob privilege 5 secret 9 " + hashScrypt:  {Name: "bob", Privilege: 5, SecretHash: hashScrypt},
		"username bob secret 4 abcdefg":                    {Name: "bob", Privilege: 1},
		"username bob password 0 two words":                {Name: "bob", Privilege: 1, HasPassword: true, Password: "two words"},
		"username bob privilege 2 password 7 070C285F4D06": {Name: "bob", Privilege: 2, HasPassword: true, Password: "cisco"},
		"username bob password 7 zz":                       {Name: "bob", Privilege: 1, HasPassword: true},
		"username bobby secret 5 " + hashA:                 nil,
		"username Bob secret 5 " + hashA:                   nil,
		// An attribute list has a line of its own.
		"username bob privilege 0 password 0 pw\nusername bob aaa attribute list static1": {Name: "bob", HasPassword: true, Password: "pw", AttributeList: "static1"},
		"username bob aaa attribute list static1":                                         {Name: "bob", Privilege: 1, AttributeList: "static1"},
	} {
		if got, err := RunningUser(parse(t, line+"\n"), "bob"); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v, want %+v", line, got, err, want)
		}
	}
	for line, text := range map[string]string{
		"username": "cannot parse", "username bob privilege": "cannot parse", "username bob privilege x": "cannot parse",
		"username bob secret": "cannot parse", "username bob secret 5": "cannot parse",
		"username bob nopassword": "more than this provider supports", "username bob secret 5 " + hashA + " view X": "more than this provider supports",
	} {
		_, err := RunningUser(parse(t, line+"\n"), "bob")
		wantErr(t, line, err, text)
		if err != nil && strings.Contains(err.Error(), hashA) {
			t.Errorf("%v quotes the hash", err)
		}
	}
}

func TestBuildUserConfig(t *testing.T) {
	bob := &User{Name: "bob", Privilege: 1, SecretHash: hashA}
	for name, tc := range map[string]struct {
		current *User
		desired UserSettings
		want    string
	}{
		"new":           {nil, UserSettings{SecretHash: hashA}, "username bob privilege 1 secret 5 " + hashA},
		"new, level":    {nil, UserSettings{Privilege: ptr(5), SecretHash: hashScrypt}, "username bob privilege 5 secret 9 " + hashScrypt},
		"unchanged":     {bob, UserSettings{Privilege: ptr(1), SecretHash: hashA}, ""},
		"nothing asked": {bob, UserSettings{}, ""},
		"level":         {bob, UserSettings{Privilege: ptr(0), SecretHash: hashA}, "username bob privilege 0"},
		"secret":        {bob, UserSettings{SecretHash: hashB}, "username bob secret 5 " + hashB},
		"password kept": {&User{Name: "bob", Privilege: 1, HasPassword: true}, UserSettings{Privilege: ptr(2)}, "username bob privilege 2"},
	} {
		if got, err := BuildUserConfig("bob", tc.current, tc.desired); err != nil || got != tc.want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, tc.want)
		}
	}
	_, err := BuildUserConfig("bob", nil, UserSettings{})
	wantErr(t, "no secret", err, "needs a secret_hash or a password")
	_, err = BuildUserConfig("bob", &User{Name: "bob", HasPassword: true}, UserSettings{SecretHash: hashA})
	wantErr(t, "password", err, "has a password")
	if got := BuildUserDelete(bob); got != "no username bob" {
		t.Errorf("delete: %q", got)
	}
	if got := BuildUserDelete(nil); got != "" {
		t.Errorf("delete none: %q", got)
	}
}

// SYNTHETIC: the question is from Cisco documentation. It is answered
// with one key, which the router does not echo.
func TestSendConfigRemoveUser(t *testing.T) {
	const ask = "This operation will remove all username related configurations with same name.\r\nDo you want to continue? [confirm]"
	for name, removal := range map[string][]transcript.Event{
		"asked":     {w("no username bob\n"), r("no username bob\r\n" + ask), w("\n"), r("\r\nrtr1(config)#")},
		"not asked": cmd("no username bob", "", "rtr1(config)#"),
	} {
		t.Run(name, func(t *testing.T) {
			synthetic(t, "", join(
				loginPrivileged(),
				cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
				removal,
				cmd("end", "", "rtr1#"),
				logout(),
			), func(t *testing.T, ctx context.Context, cl *Client) {
				if _, err := cl.SendConfig(ctx, "no username bob"); err != nil {
					t.Fatal(err)
				}
				closeUsed(t, ctx, cl)
			})
		})
	}
}

func TestQuestions(t *testing.T) {
	cl := &Client{}
	for line, want := range map[string]int{"no username bob": 1, "username bob privilege 1": 0, "no telephony-service": 0, "no ip domain name": 0} {
		if got := len(cl.questions(line)); got != want {
			t.Errorf("%q: %d answers, want %d", line, got, want)
		}
	}
}

func TestManagementServices(t *testing.T) {
	cme00 := ManagementServices{SSHVersion: ptr(2), SSHTimeout: ptr(60), SSHRetries: ptr(2), SCP: ptr(true), HTTP: ptr(false), HTTPS: ptr(false), RSAKeyPair: ptr("")}
	if got, err := RunningManagementServices(cme00Config(t)); err != nil || !reflect.DeepEqual(got, cme00) {
		t.Errorf("cme00: %+v, %v", got, err)
	}
	none := ManagementServices{SSHTimeout: ptr(120), SSHRetries: ptr(3), SCP: ptr(false), HTTP: ptr(false), HTTPS: ptr(false), RSAKeyPair: ptr("")}
	if got, err := RunningManagementServices(parse(t, "ip ssh logging events\nip http port 8080\n")); err != nil || !reflect.DeepEqual(got, none) {
		t.Errorf("none: %+v, %v", got, err)
	}
	if got, err := RunningManagementServices(parse(t, "ip http server\nip http secure-server\n")); err != nil || !*got.HTTP || !*got.HTTPS || *got.SCP {
		t.Errorf("web: %+v, %v", got, err)
	}
	pair := ManagementServices{RSAKeyPair: ptr("rtr1")}
	if got, err := RunningManagementServices(parse(t, "ip ssh rsa keypair-name rtr1\n")); err != nil || *got.RSAKeyPair != "rtr1" {
		t.Errorf("key pair: %+v, %v", got, err)
	}
	if got := BuildManagementServicesConfig(none, pair); got != "ip ssh rsa keypair-name rtr1" {
		t.Errorf("tie: %q", got)
	}
	if got := BuildManagementServicesConfig(pair, ManagementServices{RSAKeyPair: ptr("")}); got != "no ip ssh rsa keypair-name" {
		t.Errorf("untie: %q", got)
	}
	for _, line := range []string{"ip ssh time-out", "ip ssh time-out x", "ip ssh version 2 3", "ip ssh authentication-retries", "ip scp server", "ip http"} {
		_, err := RunningManagementServices(parse(t, line+"\n"))
		wantErr(t, line, err, "cannot parse")
	}
	for _, tc := range []struct {
		current, desired ManagementServices
		want             string
	}{
		{cme00, cme00, ""},
		{cme00, ManagementServices{}, ""},
		{cme00, ManagementServices{SSHTimeout: ptr(90)}, "ip ssh time-out 90"},
		{cme00, ManagementServices{SCP: ptr(false), HTTPS: ptr(true)}, "no ip scp server enable\nip http secure-server"},
		{none, cme00, "ip ssh version 2\nip ssh time-out 60\nip ssh authentication-retries 2\nip scp server enable"},
	} {
		if got := BuildManagementServicesConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestBuildUserPassword(t *testing.T) {
	has := &User{Name: "bob", Privilege: 1, HasPassword: true, Password: "old"}
	for what, tc := range map[string]struct {
		current *User
		want    string
	}{
		"new":   {nil, "username bob privilege 1 password 0 a b"},
		"other": {has, "username bob password 0 a b"},
		"none":  {&User{Name: "bob", Privilege: 1}, "username bob password 0 a b"},
		"same":  {&User{Name: "bob", Privilege: 1, HasPassword: true, Password: "a b"}, ""},
	} {
		if got, err := BuildUserConfig("bob", tc.current, UserSettings{Password: "a b"}); err != nil || got != tc.want {
			t.Errorf("%s: %q, %v", what, got, err)
		}
	}
	_, err := BuildUserConfig("bob", &User{Name: "bob", SecretHash: hashA}, UserSettings{Password: "x"})
	wantErr(t, "over a secret", err, "has a secret")
}
