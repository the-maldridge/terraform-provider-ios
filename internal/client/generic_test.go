package client

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

// parse is ParseRunningConfig for a SYNTHETIC config.
func parse(t *testing.T, config string) Lines {
	t.Helper()
	cfg, err := ParseRunningConfig(config + "end\n")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func wantErr(t *testing.T, what string, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("%s: error = %v, want one with %q", what, err, text)
	}
}

func TestStaticRoute(t *testing.T) {
	route := func(id string, distance int, name string) StaticRoute {
		t.Helper()
		r, err := ParseStaticRouteID(id)
		if err != nil {
			t.Fatal(err)
		}
		r.Distance, r.Name = distance, name
		return r
	}
	def := route("0.0.0.0/0 172.16.34.1", 1, "")
	if got, err := RunningStaticRoute(cme00Config(t), def); err != nil || got == nil || *got != def {
		t.Errorf("cme00: %+v, %v, want %+v", got, err, def)
	}
	cfg := parse(t, "ip route vrf A 0.0.0.0 0.0.0.0 192.0.2.1\nip route static bfd Gi0/0 192.0.2.1\nip route 192.0.2.0 255.255.255.0 Null0\n"+
		"ip route 198.51.100.0 255.255.255.0 192.0.2.1 5 name lab\nip route 198.51.100.0 255.255.255.0 192.0.2.2 name two\nip route 203.0.113.7 255.255.255.255 192.0.2.1 track 1\n")
	for _, want := range []StaticRoute{route("198.51.100.0/24 192.0.2.1", 5, "lab"), route("198.51.100.0/24 192.0.2.2", 1, "two")} {
		got, err := RunningStaticRoute(cfg, want)
		if err != nil || got == nil || *got != want {
			t.Errorf("got %+v, %v, want %+v", got, err, want)
		}
	}
	for _, id := range []string{"0.0.0.0/0 192.0.2.1", "192.0.2.0/24 192.0.2.1", "198.51.100.0/25 192.0.2.1"} {
		if got, err := RunningStaticRoute(cfg, route(id, 1, "")); err != nil || got != nil {
			t.Errorf("%s: %+v, %v, want none", id, got, err)
		}
	}
	_, err := RunningStaticRoute(cfg, route("203.0.113.7/32 192.0.2.1", 1, ""))
	wantErr(t, "track", err, "more than this provider supports")
	for _, line := range []string{"ip route", "ip rou", "ip route 192.0.2.0", "ip route 192.0.2.0 255.255.255.0", "ip route 192.0.2.0 255.0.255.0 192.0.2.1", "ip route 0.0.0.0 0.0.0.0 172.16.34.1 name"} {
		_, err := RunningStaticRoute(parse(t, line+"\n"), def)
		wantErr(t, line, err, "cannot parse")
	}
	for _, id := range []string{"", "0.0.0.0/0", "0.0.0.0/0 nowhere", "0.0.0.0/0 192.0.2.1 Null0", "192.0.2.1/24 192.0.2.1", "::/0 2001:db8::1", "0.0.0.0/0 192.0.2.1 5"} {
		_, err := ParseStaticRouteID(id)
		wantErr(t, id, err, "is not a route")
	}

	lab := route("198.51.100.0/24 192.0.2.1", 5, "lab")
	plain := route("198.51.100.0/24 192.0.2.1", 1, "")
	for _, tc := range []struct {
		current *StaticRoute
		desired StaticRoute
		want    string
	}{
		{&lab, lab, ""},
		{nil, lab, "ip route 198.51.100.0 255.255.255.0 192.0.2.1 5 name lab"},
		{&lab, plain, "ip route 198.51.100.0 255.255.255.0 192.0.2.1"},
	} {
		if got := BuildStaticRouteConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	if got, err := BuildStaticRouteDelete(cfg, plain); err != nil || got != "no ip route 198.51.100.0 255.255.255.0 192.0.2.1 5 name lab" {
		t.Errorf("delete: %q, %v", got, err)
	}
	if got, err := BuildStaticRouteDelete(cfg, def); err != nil || got != "" {
		t.Errorf("delete none: %q, %v", got, err)
	}
}

// SYNTHETIC: the routes are made up.
func TestStaticRouteByInterface(t *testing.T) {
	cfg := parse(t, "ip route 192.0.2.0 255.255.255.0 Serial0/2/0:1\nip route 198.51.100.0 255.255.255.0 GigabitEthernet0/0.2 192.0.2.1 5 name lab\n"+
		"ip route 203.0.113.0 255.255.255.0 Null0 250\nip route 0.0.0.0 0.0.0.0 dhcp\nip route 0.0.0.0 0.0.0.0 192.0.2.1\n")
	for id, want := range map[string]struct {
		distance int
		name     string
		line     string
	}{
		"192.0.2.0/24 Serial0/2/0:1":                     {1, "", "ip route 192.0.2.0 255.255.255.0 Serial0/2/0:1"},
		"198.51.100.0/24 GigabitEthernet0/0.2 192.0.2.1": {5, "lab", "ip route 198.51.100.0 255.255.255.0 GigabitEthernet0/0.2 192.0.2.1 5 name lab"},
		"203.0.113.0/24 Null0":                           {250, "", "ip route 203.0.113.0 255.255.255.0 Null0 250"},
		"0.0.0.0/0 192.0.2.1":                            {1, "", "ip route 0.0.0.0 0.0.0.0 192.0.2.1"},
	} {
		like, err := ParseStaticRouteID(id)
		if err != nil || like.ID() != id {
			t.Fatalf("%s: %q, %v", id, like.ID(), err)
		}
		got, err := RunningStaticRoute(cfg, like)
		if err != nil || got == nil || got.Distance != want.distance || got.Name != want.name {
			t.Fatalf("%s: %+v, %v", id, got, err)
		}
		if line := BuildStaticRouteConfig(nil, *got); line != want.line {
			t.Errorf("%s: %q, want %q", id, line, want.line)
		}
		if out, err := BuildStaticRouteDelete(cfg, like); err != nil || out != "no "+want.line {
			t.Errorf("%s: delete %q, %v", id, out, err)
		}
	}
	// The interface and the next hop each tell routes apart.
	for _, id := range []string{"198.51.100.0/24 192.0.2.1", "198.51.100.0/24 GigabitEthernet0/0.2", "192.0.2.0/24 Serial0/2/1:1"} {
		like, err := ParseStaticRouteID(id)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := RunningStaticRoute(cfg, like); err != nil || got != nil {
			t.Errorf("%s: %+v, %v, want none", id, got, err)
		}
	}
	like, _ := ParseStaticRouteID("192.0.2.0/24 Null0")
	_, err := RunningStaticRoute(parse(t, "ip route 192.0.2.0 255.255.255.0 Null0 permanent\n"), like)
	wantErr(t, "permanent", err, "more than this provider supports")
}

func TestNTP(t *testing.T) {
	if got, err := RunningNTPServers(cme00Config(t)); err != nil || !reflect.DeepEqual(got, []string{"pool.ntp.org"}) {
		t.Errorf("cme00: %v, %v", got, err)
	}
	if got, err := RunningNTPServers(parse(t, "ntp logging\n")); err != nil || got == nil || len(got) != 0 {
		t.Errorf("none: %v, %v", got, err)
	}
	_, err := RunningNTPServers(parse(t, "ntp server\n"))
	wantErr(t, "cut", err, "cannot parse")
	_, err = RunningNTPServers(parse(t, "ntp server 192.0.2.1 prefer\n"))
	wantErr(t, "prefer", err, "more than this provider supports")
	if got := BuildNTPConfig([]string{"a", "b"}, []string{"b", "c"}); got != "ntp server c\nno ntp server a" {
		t.Errorf("got %q", got)
	}
	if got := BuildNTPConfig([]string{"a", "b"}, []string{"b", "a"}); got != "" {
		t.Errorf("unchanged: %q", got)
	}
}

func TestDomainName(t *testing.T) {
	if got, err := RunningDomainName(cme00Config(t)); err != nil || got != "example.net" {
		t.Errorf("cme00: %q, %v", got, err)
	}
	if got, err := RunningDomainName(parse(t, "no ip domain lookup\nip domain name vrf A a.example\n")); err != nil || got != "" {
		t.Errorf("none: %q, %v", got, err)
	}
	for _, c := range []string{"ip domain name\n", "ip domain\n", "ip domain name a b\n", "ip domain name a\nip domain name b\n"} {
		_, err := RunningDomainName(parse(t, c))
		wantErr(t, c, err, "cannot parse")
	}
	for _, tc := range [][3]string{{"a", "b", "ip domain name b"}, {"a", "a", ""}, {"a", "", "no ip domain name"}, {"", "", ""}} {
		if got := BuildDomainNameConfig(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%q to %q: got %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}

func TestRunningInterface(t *testing.T) {
	cfg := cme00Config(t)
	for name, want := range map[string]*Interface{
		"FastEthernet0/0": {Name: "FastEthernet0/0", NAT: NoNAT, H323Source: NoAddress, Address: "172.16.34.5/24", Duplex: "auto", Speed: "auto"},
		"FastEthernet0/1": {Name: "FastEthernet0/1", NAT: NoNAT, H323Source: NoAddress, Address: NoAddress, Shutdown: true, Duplex: "auto", Speed: "auto"},
		"FastEthernet0":   nil,
	} {
		if got, err := RunningInterface(cfg, name); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v, want %+v", name, got, err, want)
		}
	}
	got, err := RunningInterface(parse(t, "interface Gi0/0\n description To  core\n ip address 192.0.2.9 255.255.255.0 secondary\n ip address 192.0.2.1 255.255.255.252\n ip nat inside\n"), "Gi0/0")
	want := &Interface{Name: "Gi0/0", NAT: NATInside, H323Source: NoAddress, Description: "To  core", Address: "192.0.2.1/30", Secondary: []netip.Addr{netip.MustParseAddr("192.0.2.9")}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	for _, a := range []string{"192.0.2.1", "192.0.2.9"} {
		if !got.Holds([]netip.Addr{netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr(a)}) {
			t.Errorf("does not hold %s", a)
		}
	}
	if got.Holds([]netip.Addr{netip.MustParseAddr("192.0.2.2")}) || got.Holds(nil) {
		t.Error("holds an address it does not have")
	}
	for line, text := range map[string]string{
		"ip address": "cannot parse", "ip address 192.0.2.1": "cannot parse", "ip address 192.0.2.1 255.255": "cannot parse",
		"ip address 192.0.2.1 255.255.255.0 sec": "cannot parse", "ip address dhcp client-id Gi0/0": "only a fixed address", "ip address negotiated": "only a fixed address", "ip address dhcp\n ip address dhcp": "only a fixed address", "ip addr": "cannot parse",
		"shut": "cannot parse", "description": "cannot parse", "duplex": "cannot parse", "speed": "cannot parse",
		"ip address 192.0.2.1 255.255.255.0\n ip address 192.0.2.2 255.255.255.0": "cannot parse",
	} {
		_, err := RunningInterface(parse(t, "interface Gi0/0\n "+line+"\n"), "Gi0/0")
		wantErr(t, line, err, text)
	}
}

func TestInterfaceDHCP(t *testing.T) {
	got, err := RunningInterface(parse(t, "interface Gi0/0\n ip address dhcp\n"), "Gi0/0")
	if err != nil || got.Address != DHCPAddress {
		t.Fatalf("got %+v, %v", got, err)
	}
	// SYNTHETIC, in the columns IOS prints.
	const brief = "Interface                  IP-Address      OK? Method Status                Protocol\n" +
		"Gi0/0                      192.0.2.7       YES DHCP   up                    up      \n" +
		"Gi0/1                      unassigned      YES NVRAM  administratively down down    \n" +
		"Gi0/2                      192.0.2\n"
	for name, want := range map[string]string{"Gi0/0": "192.0.2.7", "Gi0/1": "invalid IP", "Gi0/2": "cannot parse", "Gi0": "does not list"} {
		a, err := InterfaceLease(brief, name)
		if err != nil && !strings.Contains(err.Error(), want) || err == nil && a.String() != want {
			t.Errorf("%s: %v, %v, want %s", name, a, err, want)
		}
	}
}

func TestBuildInterfaceConfig(t *testing.T) {
	yes, no := true, false
	up := Interface{Name: "Gi0/0", Description: "Core", Address: "192.0.2.1/24", Duplex: "auto", Speed: "auto"}
	fixed := Interface{Name: "Gi0/0", Address: NoAddress, Shutdown: true, Duplex: "full", Speed: "100"}
	for name, tc := range map[string]struct {
		current Interface
		desired InterfaceSettings
		want    string
		cutsOff bool
	}{
		"nothing asked":  {up, InterfaceSettings{Description: "Core"}, "", false},
		"unchanged":      {up, InterfaceSettings{Description: "Core", Address: "192.0.2.1/24", Shutdown: &no, Duplex: "auto", Speed: "auto"}, "", false},
		"description":    {up, InterfaceSettings{}, "interface Gi0/0\nno description", false},
		"address":        {up, InterfaceSettings{Description: "Core", Address: "192.0.2.2/25"}, "interface Gi0/0\nip address 192.0.2.2 255.255.255.128", true},
		"other length":   {up, InterfaceSettings{Description: "Core", Address: "192.0.2.1/25"}, "interface Gi0/0\nip address 192.0.2.1 255.255.255.128", true},
		"no address":     {up, InterfaceSettings{Description: "Core", Address: NoAddress}, "interface Gi0/0\nno ip address", true},
		"dhcp":           {up, InterfaceSettings{Description: "Core", Address: DHCPAddress}, "interface Gi0/0\nip address dhcp", true},
		"dhcp to fixed":  {Interface{Name: "Gi0/0", Address: DHCPAddress}, InterfaceSettings{Address: "192.0.2.1/24"}, "interface Gi0/0\nip address 192.0.2.1 255.255.255.0", true},
		"shutdown":       {up, InterfaceSettings{Description: "Core", Shutdown: &yes}, "interface Gi0/0\nshutdown", true},
		"fixed":          {up, InterfaceSettings{Description: "Core", Duplex: "full", Speed: "100"}, "interface Gi0/0\nspeed 100\nduplex full", false},
		"negotiated":     {fixed, InterfaceSettings{Duplex: "auto", Speed: "auto"}, "interface Gi0/0\nduplex auto\nspeed auto", false},
		"no shutdown":    {fixed, InterfaceSettings{Address: "192.0.2.1/24", Shutdown: &no}, "interface Gi0/0\nip address 192.0.2.1 255.255.255.0\nno shutdown", true},
		"cleared":        {up, ClearedInterface(up), "interface Gi0/0\nno description\nno ip address\nshutdown", true},
		"cleared, fixed": {fixed, ClearedInterface(fixed), "interface Gi0/0\nduplex auto\nspeed auto", false},
	} {
		got, err := BuildInterfaceConfig(tc.current, tc.desired)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, tc.want)
		}
		if c := tc.desired.CutsOff(tc.current); c != tc.cutsOff {
			t.Errorf("%s: CutsOff = %v", name, c)
		}
	}
	if _, err := BuildInterfaceConfig(up, InterfaceSettings{Address: "192.0.2.1"}); err == nil {
		t.Error("an address without a length was accepted")
	}
}
