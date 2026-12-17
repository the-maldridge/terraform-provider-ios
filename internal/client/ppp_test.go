package client

import (
	"reflect"
	"testing"
)

// The config here is SYNTHETIC.
const pppConfig = `aaa attribute list host1
 attribute type addr 192.0.2.9 service ppp protocol ip
!
ip local pool DIAL 192.0.2.10 192.0.2.20
ip local pool DIAL 192.0.2.30
ip local pool GROUPED 192.0.2.40 192.0.2.41 group g
bba-group pppoe global
 virtual-template 1
!
interface Serial0/0/0:23
 encapsulation ppp
 ip tcp header-compression
 dialer idle-timeout 0
 autodetect encapsulation ppp v120
 peer default ip address pool DIAL OTHER
 compress stac
 ppp authentication chap pap
 ppp multilink
 no keepalive
!
dial-peer data 9 pots
 description data calls
 huntstop
 incoming called-number 100
!
`

func TestPPPInterface(t *testing.T) {
	cfg := parse(t, pppConfig)
	full := PPPInterface{Interface: "Serial0/0/0:23", Encapsulation: true, HeaderCompression: true, Multilink: true, NoKeepalive: true,
		DialerIdleTimeout: "0", Autodetect: "ppp v120", PeerPools: "DIAL OTHER", Authentication: "chap pap", Compress: "stac"}
	got, err := RunningPPPInterface(cfg, "Serial0/0/0:23")
	if err != nil || got == nil || !reflect.DeepEqual(*got, full) {
		t.Fatalf("read %+v, %v", got, err)
	}
	bare := PPPInterface{Interface: "Serial0/0/0:23"}
	want := "interface Serial0/0/0:23\nencapsulation ppp\ndialer idle-timeout 0\nautodetect encapsulation ppp v120\npeer default ip address pool DIAL OTHER\n" +
		"compress stac\nppp authentication chap pap\nip tcp header-compression\nppp multilink\nno keepalive"
	if out := BuildPPPInterfaceConfig(bare, full); out != want {
		t.Errorf("set: %q", out)
	}
	want = "interface Serial0/0/0:23\nno dialer idle-timeout\nno autodetect encapsulation\nno peer default ip address\nno compress\nno ppp authentication\n" +
		"no ip tcp header-compression\nno ppp multilink\nkeepalive\nno encapsulation ppp"
	if out := BuildPPPInterfaceConfig(full, bare); out != want {
		t.Errorf("clear: %q", out)
	}
	quiet := bare
	quiet.NoCDP = true
	if out := BuildPPPInterfaceConfig(quiet, PPPInterface{Interface: bare.Interface, Encapsulation: true}); out != "interface Serial0/0/0:23\nencapsulation ppp\nno cdp enable" {
		t.Errorf("cdp: %q", out)
	}
	if out := BuildPPPInterfaceConfig(full, full); out != "" {
		t.Errorf("same: %q", out)
	}
}

func TestDialupSets(t *testing.T) {
	cfg := parse(t, pppConfig)
	for what, tc := range map[string]struct {
		read func(Lines, string) ([]string, error)
		name string
		want []string
	}{
		"pool":       {RunningIPLocalPool, "DIAL", []string{"192.0.2.10 192.0.2.20", "192.0.2.30"}},
		"no pool":    {RunningIPLocalPool, "NONE", nil},
		"attributes": {RunningAAAAttributeList, "host1", []string{"addr 192.0.2.9 service ppp protocol ip"}},
		"group":      {RunningBBAGroup, "global", []string{"1"}},
		"no group":   {RunningBBAGroup, "other", nil},
	} {
		if got, err := tc.read(cfg, tc.name); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %#v, %v", what, got, err)
		}
	}
	_, err := RunningIPLocalPool(cfg, "GROUPED")
	wantErr(t, "a pool in a group", err, "group g")
	for what, tc := range map[string][2]string{
		"pool change": {BuildIPLocalPoolConfig("P", []string{"a b"}, []string{"c"}), "no ip local pool P a b\nip local pool P c"},
		"list":        {BuildAAAAttributeListConfig("l", nil, []string{"x y"}), "aaa attribute list l\nattribute type x y"},
		"group":       {BuildBBAGroupConfig("g", nil, []string{"1"}), "bba-group pppoe g\nvirtual-template 1"},
		"group same":  {BuildBBAGroupConfig("g", []string{"1"}, []string{"1"}), ""},
		"group bare":  {BuildBBAGroupConfig("g", []string{"1"}, []string{}), "bba-group pppoe g\nno virtual-template"},
		"delete":      {BuildBBAGroupDelete("g", []string{}), "no bba-group pppoe g"},
	} {
		if tc[0] != tc[1] {
			t.Errorf("%s: got %q, want %q", what, tc[0], tc[1])
		}
	}
}

func TestDataDialPeer(t *testing.T) {
	want := DataDialPeer{Tag: 9, Description: "data calls", IncomingCalledNumber: "100", Huntstop: true}
	got, err := RunningDataDialPeer(parse(t, pppConfig), 9)
	if err != nil || got == nil || *got != want {
		t.Fatalf("read %+v, %v", got, err)
	}
	if out := BuildDataDialPeerConfig(nil, want); out != "dial-peer data 9 pots\ndescription data calls\nincoming called-number 100\nhuntstop" {
		t.Errorf("create: %q", out)
	}
	if out := BuildDataDialPeerConfig(&want, DataDialPeer{Tag: 9}); out != "dial-peer data 9 pots\nno description\nno incoming called-number\nno huntstop" {
		t.Errorf("clear: %q", out)
	}
}
