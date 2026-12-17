package client

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

// The configs here are SYNTHETIC.

func syntheticConfig(t *testing.T, s string) Lines {
	t.Helper()
	cfg, err := ParseRunningConfig(s + "!\nend\n")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// check compares what a builder returned with a config, or a part of an
// error.
func check(t *testing.T, name, got string, err error, want, wantErr string) {
	t.Helper()
	switch {
	case wantErr != "":
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: error = %v, want one with %q", name, err, wantErr)
		}
	case err != nil || got != want:
		t.Errorf("%s: got %q, %v, want %q", name, got, err, want)
	}
}

func TestAccessList(t *testing.T) {
	cfg := syntheticConfig(t, "access-list 1 permit 192.0.2.0 0.0.0.255\naccess-list 1 permit   198.51.100.7\naccess-list 10 permit any\n"+
		"ip access-list extended WEB\n 10 permit tcp any any eq www\n deny   ip any any\n"+
		"line vty 0 4\n access-class 10 in\ninterface GigabitEthernet0/0\n ip access-group WEB in\n")
	one := []string{"permit 192.0.2.0 0.0.0.255", "permit 198.51.100.7"}
	for name, want := range map[string]*AccessList{
		"1":   {"1", StandardList, one},
		"WEB": {"WEB", ExtendedList, []string{"permit tcp any any eq www", "deny ip any any"}},
		"2":   nil,
		"web": nil,
	} {
		got, err := RunningAccessList(cfg, name)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, %v, want %+v", name, got, err, want)
		}
	}
	for name, tc := range map[string]struct {
		desired   AccessList
		want, err string
	}{
		"unchanged":            {desired: AccessList{"1", StandardList, one}},
		"append":               {desired: AccessList{"1", StandardList, append(one[:2:2], "deny any")}, want: "access-list 1 deny any"},
		"rewrite":              {desired: AccessList{"1", StandardList, one[1:]}, want: "no access-list 1\naccess-list 1 permit 198.51.100.7"},
		"new":                  {desired: AccessList{"LAB", StandardList, []string{"permit any"}}, want: "ip access-list standard LAB\npermit any"},
		"append to a filter":   {desired: AccessList{"10", StandardList, []string{"permit any", "deny any"}}, want: "access-list 10 deny any"},
		"rewrite a filter":     {desired: AccessList{"10", StandardList, []string{"deny any", "permit any"}}, err: "filters line vty 0 4"},
		"rewrite named filter": {desired: AccessList{"WEB", ExtendedList, []string{"permit ip any any"}}, err: "filters interface GigabitEthernet0/0"},
	} {
		got, err := BuildAccessListConfig(cfg, tc.desired)
		check(t, name, got, err, tc.want, tc.err)
	}
	for name, tc := range map[string]struct{ want, err string }{"1": {want: "no access-list 1"}, "2": {}, "10": {err: "filters"}, "WEB": {err: "filters"}} {
		got, err := BuildAccessListDelete(cfg, name)
		check(t, name, got, err, tc.want, tc.err)
	}
	for _, name := range []string{"0", "200", "1000"} {
		if kind, err := NumberedListType(name); err == nil {
			t.Errorf("list %s is %s", name, kind)
		}
	}
}

func TestNATSource(t *testing.T) {
	cfg := syntheticConfig(t, "ip nat inside source list 1 interface GigabitEthernet0/0 overload\nip nat inside source list 2 pool P\n"+
		"ip nat inside source list 3 interface\nip nat inside source static 192.0.2.1 203.0.113.1\n")
	old := NATSource{"1", "GigabitEthernet0/0", true}
	if got, err := RunningNATSource(cfg, "1"); err != nil || *got != old {
		t.Errorf("got %+v, %v", got, err)
	}
	for list, want := range map[string]string{"2": "more than", "3": "cannot parse"} {
		if _, err := RunningNATSource(cfg, list); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("list %s: %v", list, err)
		}
	}
	moved := NATSource{"1", "GigabitEthernet0/1", true}
	if got, want := BuildNATSourceConfig(&old, moved), "no ip nat inside source list 1 interface GigabitEthernet0/0 overload\nip nat inside source list 1 interface GigabitEthernet0/1 overload"; got != want {
		t.Errorf("got %q", got)
	}
	cl := &Client{}
	if len(cl.questions("no "+old.line())) != 1 || len(cl.questions(old.line())) != 0 {
		t.Error("only removing a rule may be answered")
	}
	if _, _, ok := translations.Match("Dynamic mapping in use, do you want to delete all entries? [no]: "); !ok {
		t.Error("the question is not recognized")
	}
}

func TestDHCP(t *testing.T) {
	cfg := syntheticConfig(t, "ip dhcp excluded-address 192.0.2.1 192.0.2.20\nip dhcp excluded-address 192.0.2.99\n"+
		"ip dhcp pool lan\n network 192.0.2.0 255.255.255.0\n network 198.51.100.0 255.255.255.0 secondary\n dns-server 192.0.2.1 192.0.2.2 \n default-router 192.0.2.1 \n domain-name example.net\n option 150 ip 192.0.2.1\n lease 0 12\n"+
		"ip dhcp pool box\n host 192.0.2.30 255.255.255.0\n client-identifier 0100.1122.3344.55\n")
	for id, want := range map[string]bool{"192.0.2.1 192.0.2.20": true, "192.0.2.99": true, "192.0.2.1": false} {
		e, err := ParseDHCPExcludedID(id)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := RunningDHCPExcluded(cfg, e); err != nil || got != want {
			t.Errorf("%s: %v, %v", id, got, err)
		}
	}
	lan, err := RunningDHCPPool(cfg, "lan")
	want := &DHCPPool{Name: "lan", Network: netip.MustParsePrefix("192.0.2.0/24"), DNSServers: []string{"192.0.2.1", "192.0.2.2"},
		DefaultRouters: []string{"192.0.2.1"}, DomainName: "example.net", Lease: "0 12"}
	if err != nil || !reflect.DeepEqual(lan, want) {
		t.Fatalf("got %+v, %v", lan, err)
	}
	if got := BuildDHCPPoolConfig(lan, *lan); got != "" {
		t.Errorf("unchanged: %q", got)
	}
	box, err := RunningDHCPPool(cfg, "box")
	if err != nil {
		t.Fatal(err)
	}
	net := DHCPPool{Name: "box", Network: netip.MustParsePrefix("203.0.113.0/24"), DefaultRouters: []string{}, DNSServers: []string{}}
	if got, want := BuildDHCPPoolConfig(box, net), "ip dhcp pool box\nno client-identifier\nno host\nnetwork 203.0.113.0 255.255.255.0"; got != want {
		t.Errorf("got %q", got)
	}
	for _, block := range []string{" network 192.0.2.0\n", " host\n", " domain-name\n", " client-identifier\n", " default-router\n", " lease\n"} {
		if p, err := RunningDHCPPool(syntheticConfig(t, "ip dhcp pool x\n"+block), "x"); err == nil {
			t.Errorf("%q was read: %+v", block, p)
		}
	}
}

func TestBGP(t *testing.T) {
	// As 15.0 prints it, with an address family, and without one.
	family := syntheticConfig(t, "router bgp 64500\n bgp router-id 192.0.2.1\n bgp log-neighbor-changes\n timers bgp 15 30\n neighbor 192.0.2.2 remote-as 64501\n neighbor 192.0.2.2 password 7 XXXX\n !\n"+
		" address-family ipv4\n  no synchronization\n  network 0.0.0.0\n  network 198.51.100.0\n  network 203.0.113.0 mask 255.255.255.128\n  redistribute connected\n  neighbor 192.0.2.2 activate\n  neighbor 192.0.2.2 next-hop-self\n  no auto-summary\n exit-address-family\n !\n"+
		" address-family ipv4 vrf X\n  network 10.0.0.0\n exit-address-family\n")
	flat := syntheticConfig(t, "router bgp 64500\n bgp router-id 192.0.2.1\n bgp log-neighbor-changes\n timers bgp 15 30\n neighbor 192.0.2.2 remote-as 64501\n neighbor 192.0.2.2 next-hop-self\n"+
		" network 0.0.0.0\n network 198.51.100.0\n network 203.0.113.0 mask 255.255.255.128\n redistribute connected\n")
	on := true
	want := BGP{ASN: 64500, RouterID: "192.0.2.1", LogNeighborChanges: &on, Keepalive: 15, HoldTime: 30,
		Neighbors:    map[string]BGPNeighbor{"192.0.2.2": {RemoteAS: 64501, NextHopSelf: true}},
		Networks:     []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/25")},
		Redistribute: []string{"connected"}, Aggregates: []string{}}
	for name, cfg := range map[string]Lines{"family": family, "flat": flat} {
		got, err := RunningBGP(cfg, 64500)
		if err != nil || !reflect.DeepEqual(got, &want) {
			t.Errorf("%s: got %+v, %v", name, got, err)
		}
		out, err := BuildBGPConfig(cfg, want)
		check(t, name, out, err, "", "")
	}
	changed := want
	changed.Keepalive, changed.HoldTime, changed.RouterID = 0, 0, ""
	changed.Neighbors = map[string]BGPNeighbor{"192.0.2.3": {RemoteAS: 64500, Description: "Core", UpdateSource: "Loopback0"}}
	changed.Networks = want.Networks[1:]
	changed.Redistribute = []string{"static"}
	out, err := BuildBGPConfig(flat, changed)
	check(t, "changed", out, err, "router bgp 64500\nno bgp router-id\nno timers bgp\nneighbor 192.0.2.3 remote-as 64500\nneighbor 192.0.2.3 description Core\n"+
		"neighbor 192.0.2.3 update-source Loopback0\naddress-family ipv4\nneighbor 192.0.2.3 activate\nno network 0.0.0.0\nredistribute static\nno redistribute connected\nexit-address-family\n"+
		"no neighbor 192.0.2.2 remote-as 64501", "")

	// A new one, on a router without BGP.
	out, err = BuildBGPConfig(syntheticConfig(t, ""), want)
	check(t, "new", out, err, "router bgp 64500\nbgp router-id 192.0.2.1\nbgp log-neighbor-changes\ntimers bgp 15 30\nneighbor 192.0.2.2 remote-as 64501\n"+
		"address-family ipv4\nneighbor 192.0.2.2 next-hop-self\nneighbor 192.0.2.2 activate\nnetwork 0.0.0.0\nnetwork 198.51.100.0\nnetwork 203.0.113.0 mask 255.255.255.128\n"+
		"redistribute connected\nexit-address-family", "")
	other := want
	other.ASN = 64999
	out, err = BuildBGPConfig(flat, other)
	check(t, "second AS", out, err, "", "only one")
	out, err = BuildBGPDelete(flat, 64999)
	check(t, "delete another", out, err, "", "")
	for _, block := range []string{" neighbor 192.0.2.9 description x\n", " neighbor 192.0.2.9 peer-group p\n", " neighbor 192.0.2.9 remote-as\n",
		" network 192.0.2.0 mask\n", " network 192.0.2.0 route-map x\n", " redistribute\n", " redistribute static route-map x\n", " timers bgp 1\n"} {
		if b, err := RunningBGP(syntheticConfig(t, "router bgp 1\n"+block), 1); err == nil {
			t.Errorf("%q was read: %+v", block, b)
		}
	}
}

func TestLoopbackAndNATSide(t *testing.T) {
	out, err := BuildLoopbackConfig("Loopback1", InterfaceSettings{})
	check(t, "bare", out, err, "interface Loopback1", "")
	out, err = BuildLoopbackConfig("Loopback1", InterfaceSettings{Address: "192.0.2.1/32", NAT: NATInside})
	check(t, "set", out, err, "interface Loopback1\nip address 192.0.2.1 255.255.255.255\nip nat inside", "")
	out, err = BuildInterfaceConfig(Interface{Name: "Vlan1", Address: NoAddress, NAT: NATOutside}, InterfaceSettings{NAT: NoNAT})
	check(t, "off", out, err, "interface Vlan1\nno ip nat outside", "")
}

func TestUnnumbered(t *testing.T) {
	cfg := syntheticConfig(t, "interface Loopback0\n ip address 192.0.2.1 255.255.255.0\ninterface Vlan1\n ip unnumbered Loopback0\n")
	got, err := RunningInterface(cfg, "Vlan1")
	if err != nil || got.Address != "unnumbered Loopback0" || got.Lender == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if !got.Holds([]netip.Addr{netip.MustParseAddr("192.0.2.1")}) {
		t.Error("the borrowed address is not held")
	}
	for name, tc := range map[string]struct{ to, want string }{
		"unchanged": {"unnumbered Loopback0", ""},
		"other":     {"unnumbered Loopback1", "interface Vlan1\nip unnumbered Loopback1"},
		"fixed":     {"198.51.100.1/24", "interface Vlan1\nip address 198.51.100.1 255.255.255.0"},
		"none":      {NoAddress, "interface Vlan1\nno ip unnumbered"},
	} {
		out, err := BuildInterfaceConfig(*got, InterfaceSettings{Address: tc.to})
		check(t, name, out, err, tc.want, "")
	}
	for _, block := range []string{" ip unnumbered\n", " ip unnumbered Loopback0 poll\n", " ip unnumbered Vlan1\n"} {
		if i, err := RunningInterface(syntheticConfig(t, "interface Vlan1\n"+block), "Vlan1"); err == nil {
			t.Errorf("%q was read: %+v", block, i)
		}
	}
}

func TestDNS(t *testing.T) {
	cfg := syntheticConfig(t, "ip name-server 192.0.2.1 192.0.2.2\nip name-server vrf x 192.0.2.9\nip name-server 192.0.2.3\nip dns server\n")
	got, err := RunningDNS(cfg)
	want := DNS{NameServers: []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}, Server: true}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	more := DNS{NameServers: append(want.NameServers[:3:3], "192.0.2.4"), Server: true}
	if out := BuildDNSConfig(got, more); out != "ip name-server 192.0.2.4" {
		t.Errorf("append: %q", out)
	}
	swapped := DNS{NameServers: []string{"192.0.2.2", "192.0.2.1"}}
	if out := BuildDNSConfig(DNS{NameServers: want.NameServers[:2]}, swapped); out != "no ip name-server 192.0.2.1\nno ip name-server 192.0.2.2\nip name-server 192.0.2.2\nip name-server 192.0.2.1" {
		t.Errorf("reorder: %q", out)
	}
	for _, line := range []string{"ip name-server", "ip name-server x", "ip dns"} {
		if d, err := RunningDNS(syntheticConfig(t, line+"\n")); err == nil {
			t.Errorf("%q was read: %+v", line, d)
		}
	}
}

func TestBridgePriority(t *testing.T) {
	cfg := syntheticConfig(t, "spanning-tree vlan 1,10-20 priority 8192\nspanning-tree vlan 5 hello-time 3\n")
	for vlan, want := range map[int]int{1: 8192, 15: 8192, 5: DefaultBridgePriority, 21: DefaultBridgePriority} {
		if got, err := RunningBridgePriority(cfg, vlan); err != nil || got != want {
			t.Errorf("vlan %d: %d, %v", vlan, got, err)
		}
	}
	if out := BuildBridgePriorityConfig(1, 8192, DefaultBridgePriority); out != "no spanning-tree vlan 1 priority" {
		t.Errorf("got %q", out)
	}
	for _, line := range []string{"spanning-tree vlan 1 priority", "spanning-tree vlan x priority 1", "spanning-tree vlan 1"} {
		if _, err := RunningBridgePriority(syntheticConfig(t, line+"\n"), 1); err == nil {
			t.Errorf("%q was read", line)
		}
	}
}

func TestH323SourceAndPortfast(t *testing.T) {
	cfg := syntheticConfig(t, "interface Fa1/0\n spanning-tree portfast\n h323-gateway voip bind srcaddr 192.0.2.1\ninterface Fa1/1\n spanning-tree portfast trunk\n")
	on, err := RunningInterface(cfg, "Fa1/0")
	if err != nil || !on.Portfast || on.H323Source != "192.0.2.1" {
		t.Fatalf("got %+v, %v", on, err)
	}
	if trunk, err := RunningInterface(cfg, "Fa1/1"); err != nil || trunk.Portfast {
		t.Errorf("trunk: %+v, %v", trunk, err)
	}
	off := false
	out, err := BuildInterfaceConfig(*on, InterfaceSettings{H323Source: NoAddress, Portfast: &off})
	check(t, "off", out, err, "interface Fa1/0\nno h323-gateway voip bind srcaddr 192.0.2.1\nno spanning-tree portfast", "")
}

func TestGWAccountingAndVoiceRTP(t *testing.T) {
	cfg := syntheticConfig(t, "gw-accounting file\n primary ifs flash:cdr\nvoice rtp send-recv\n")
	got, err := RunningGWAccountingFile(cfg)
	if err != nil || got == nil || got.Primary != "flash:cdr" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if out := BuildGWAccountingFileConfig(got, GWAccountingFile{}); out != "gw-accounting file\nno primary" {
		t.Errorf("got %q", out)
	}
	if on, err := RunningVoiceRTPSendRecv(cfg); err != nil || !on {
		t.Errorf("send-recv: %v, %v", on, err)
	}
	for _, line := range []string{" primary\n", " primary ifs\n", " primary ftp host/file username u password hunter2\n"} {
		_, err := RunningGWAccountingFile(syntheticConfig(t, "gw-accounting file\n"+line))
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: %v", line, err)
		}
	}
	pots := syntheticConfig(t, "dial-peer voice 1 pots\n supplementary-service pass-through\n")
	p, err := RunningDialPeer(pots, 1)
	if err != nil || !p.PassThrough {
		t.Fatalf("got %+v, %v", p, err)
	}
	off := *p
	off.PassThrough = false
	out, err := BuildDialPeerConfig(p, off)
	check(t, "off", out, err, "dial-peer voice 1 pots\nno supplementary-service pass-through", "")
}

func TestBGPActivate(t *testing.T) {
	const peer = " neighbor 192.0.2.2 remote-as 65001\n"
	for config, off := range map[string]bool{
		"router bgp 65000\n" + peer: false,
		"router bgp 65000\n" + peer + " address-family ipv4\n  neighbor 192.0.2.2 activate\n":                               false,
		"router bgp 65000\n" + peer + " address-family ipv4\n  no neighbor 192.0.2.2 activate\n":                            true,
		"router bgp 65000\n no bgp default ipv4-unicast\n" + peer:                                                           true,
		"router bgp 65000\n no bgp default ipv4-unicast\n" + peer + " address-family ipv4\n  neighbor 192.0.2.2 activate\n": false,
	} {
		cfg := parse(t, config)
		b, err := RunningBGP(cfg, 65000)
		if err != nil || b.Neighbors["192.0.2.2"].NoActivate != off {
			t.Errorf("%q: %+v, %v", config, b, err)
			continue
		}
		desired := *b
		desired.Neighbors = map[string]BGPNeighbor{"192.0.2.2": {RemoteAS: 65001, NoActivate: !off}}
		want := "router bgp 65000\naddress-family ipv4\nneighbor 192.0.2.2 activate\nexit-address-family"
		if !off {
			want = "router bgp 65000\naddress-family ipv4\nno neighbor 192.0.2.2 activate\nexit-address-family"
		}
		if out, err := BuildBGPConfig(cfg, desired); err != nil || out != want {
			t.Errorf("%q: %q, %v", config, out, err)
		}
	}
}
