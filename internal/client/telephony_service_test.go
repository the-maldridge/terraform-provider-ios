package client

import (
	"reflect"
	"strings"
	"testing"
)

func TestRunningTelephonyService(t *testing.T) {
	got, err := RunningTelephonyService(cme00Config(t))
	want := TelephonyService{
		MaxEphones: "42", MaxDN: "42", SourceAddress: "172.16.34.5", SourcePort: "2000", SystemMessage: "Welcome to VCFMW",
		CnfFileLocation: "flash:", CnfFileType: "perphone", TimeZone: "8", MaxConferences: "4", ConferenceGain: "-6", TransferSystem: "full-consult",
	}
	if err != nil || got == nil || *got != want {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	if got, err := RunningTelephonyService(Lines{}); err != nil || got != nil {
		t.Errorf("none: %+v, %v", got, err)
	}
}

// The configs here are SYNTHETIC.
func TestRunningTelephonyServiceForms(t *testing.T) {
	for block, want := range map[string]string{
		" no auto-reg-ephone\n web admin system name a password b\n": "",
		" ip source-address 192.0.2.1\n":                             "",
		" max-conferences 8\n cnf-file perphonetype\n":               "",
		" cnf-file location tftp tftp://192.0.2.1/\n":                "",
		" max-dn 42 no-reg primary\n":                                "more than this provider supports",
		" ip source-address 192.0.2.1 port 2000 strict-match\n":      "more than this provider supports",
		" ip source-address 192.0.2.1 secondary 192.0.2.2\n":         "more than this provider supports",
		" ip source-address 192.0.2.1 port\n":                        "cannot parse",
		" ip source-address 192.0.2.1 port x\n":                      "where a number should be",
		" ip source-address\n":                                       "cannot parse",
		" max-ephones\n":                                             "cannot parse",
		" max-ephones many\n":                                        "cannot parse",
		" system\n":                                                  "cannot parse",
		" system message\n":                                          "cannot parse",
		" max-conferences 4 gain\n":                                  "cannot parse",
		" cnf-file\n":                                                "cannot parse",
		" cnf-file location\n":                                       "cannot parse",
		" cnf-file perph\n":                                          "cannot parse",
		" transfer-system\n":                                         "cannot parse",
	} {
		cfg, err := ParseRunningConfig("telephony-service\n" + block + "!\nend\n")
		if err != nil {
			t.Fatal(err)
		}
		got, err := RunningTelephonyService(cfg)
		if want == "" {
			if err != nil {
				t.Errorf("%q: %v", block, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %+v, %v, want an error with %q", block, got, err, want)
		}
	}
}

func TestBuildTelephonyServiceConfig(t *testing.T) {
	cme := cme00Config(t) // ephones up to 19, ephone-dns up to 19
	bare, err := ParseRunningConfig("telephony-service\n!\nend\n")
	if err != nil {
		t.Fatal(err)
	}
	current, err := RunningTelephonyService(cme)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		cfg       Lines
		desired   TelephonyService
		want, err string
	}{
		"unchanged":      {cfg: cme, desired: *current},
		"nothing asked":  {cfg: cme},
		"one setting":    {cfg: cme, desired: TelephonyService{SystemMessage: "Hello  there"}, want: "telephony-service\nsystem message Hello  there"},
		"port only":      {cfg: cme, desired: TelephonyService{SourcePort: "2001"}, want: "telephony-service\nip source-address 172.16.34.5 port 2001"},
		"address only":   {cfg: cme, desired: TelephonyService{SourceAddress: "192.0.2.1"}, want: "telephony-service\nip source-address 192.0.2.1 port 2000"},
		"gain only":      {cfg: cme, desired: TelephonyService{ConferenceGain: "3"}, want: "telephony-service\nmax-conferences 4 gain 3"},
		"conferences":    {cfg: cme, desired: TelephonyService{MaxConferences: "2"}, want: "telephony-service\nmax-conferences 2 gain -6"},
		"raise limits":   {cfg: cme, desired: TelephonyService{MaxEphones: "50", MaxDN: "60"}, want: "telephony-service\nmax-ephones 50\nmax-dn 60"},
		"ephones in use": {cfg: cme, desired: TelephonyService{MaxEphones: "5"}, err: "max-ephones 5 is too low: the router has ephone "},
		"dns in use":     {cfg: cme, desired: TelephonyService{MaxDN: "5"}, err: "max-dn 5 is too low: the router has ephone-dn "},
		"create bare":    {cfg: Lines{}, want: "telephony-service"},
		"create": {cfg: Lines{}, desired: *current, want: "telephony-service\nmax-ephones 42\nmax-dn 42\nip source-address 172.16.34.5 port 2000\nsystem message Welcome to VCFMW\n" +
			"cnf-file location flash:\ncnf-file perphone\ntime-zone 8\ntransfer-system full-consult\nmax-conferences 4 gain -6"},
		"port without address": {cfg: bare, desired: TelephonyService{SourcePort: "2000"}, err: "no source address"},
		"gain without number":  {cfg: bare, desired: TelephonyService{ConferenceGain: "3"}, err: "no max-conferences"},
	} {
		// "" removes a setting: a case on cme keeps what it does not name.
		desired := tc.desired
		if bare, _ := tc.cfg.One("telephony-service"); bare != nil && len(bare.Children) > 0 {
			keep := reflect.ValueOf(&desired).Elem()
			for i := range keep.NumField() {
				if keep.Field(i).String() == "" {
					keep.Field(i).Set(reflect.ValueOf(*current).Field(i))
				}
			}
		}
		got, err := BuildTelephonyServiceConfig(tc.cfg, desired)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: error = %v, want one with %q", name, err, tc.err)
			}
		} else if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, tc.want)
		}
	}

	less := *current
	less.SystemMessage, less.MaxConferences, less.ConferenceGain = "", "", ""
	if got, err := BuildTelephonyServiceConfig(cme, less); err != nil || got != "telephony-service\nno system message\nno max-conferences" {
		t.Errorf("left out: %q, %v", got, err)
	}
	if got, err := BuildTelephonyServiceDelete(cme); err == nil || !strings.Contains(err.Error(), "17 ephones and 17 ephone-dns") {
		t.Errorf("delete in use: %q, %v", got, err)
	}
	if got, err := BuildTelephonyServiceDelete(bare); err != nil || got != "no telephony-service" {
		t.Errorf("delete: %q, %v", got, err)
	}
	if got, err := BuildTelephonyServiceDelete(Lines{}); err != nil || got != "" {
		t.Errorf("delete none: %q, %v", got, err)
	}
}
