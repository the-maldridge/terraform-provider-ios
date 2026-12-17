package provider

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// resolveTo makes every host name resolve to addr, or not at all for "".
func resolveTo(t *testing.T, addr string) {
	t.Helper()
	old := lookupHost
	t.Cleanup(func() { lookupHost = old })
	lookupHost = func(context.Context, string) ([]netip.Addr, error) {
		if addr == "" {
			return nil, errors.New("no such host")
		}
		return []netip.Addr{netip.MustParseAddr(addr)}, nil
	}
}

func wantSent(t *testing.T, f *fakeRouter, want ...string) {
	t.Helper()
	if !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
}

func TestInterfaceResource(t *testing.T) {
	const typ, name = "ios_interface", "FastEthernet0/1"
	resolveTo(t, "172.16.34.5")
	f := cme00Router(t)
	emulateBlocks(f, "interface")
	ts := newTestServer(t, f)
	asIs := map[string]any{"id": name, "interface": name, "description": nil, "ipv4_address": "none", "shutdown": true, "duplex": "auto", "speed": "auto"}
	wantAttrs(t, "imported", ts.read(typ, name), asIs)

	state := ts.apply(typ, nil, map[string]any{"interface": name, "shutdown": true})
	wantAttrs(t, "adopted", ts.attrs(ts.resourceType(typ), state), asIs)
	wantSent(t, f)

	state = ts.apply(typ, state, map[string]any{"interface": name, "description": "Lab port", "ipv4_address": "192.0.2.1/24", "duplex": "full", "speed": "100", "shutdown": true})
	wantAttrs(t, "changed", ts.refresh(typ, state), map[string]any{
		"description": "Lab port", "ipv4_address": "192.0.2.1/24", "shutdown": true, "duplex": "full", "speed": "100",
	})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	wantSent(t, f,
		"interface FastEthernet0/1\ndescription Lab port\nip address 192.0.2.1 255.255.255.0\nspeed 100\nduplex full",
		"interface FastEthernet0/1\nno description\nno ip address\nduplex auto\nspeed auto")

	_, diags := ts.tryApply(typ, nil, map[string]any{"interface": "FastEthernet0/7"})
	wantError(t, "no such interface", diags, "has no interface FastEthernet0/7")
	if got, diags := ts.tryRead(typ, "fa0/1"); len(diags) == 0 {
		t.Errorf("importing a short name gave %v", got)
	}
}

// Nothing may take away the address the session runs over.
func TestInterfaceGuard(t *testing.T) {
	const typ, name = "ios_interface", "FastEthernet0/0"
	for host, text := range map[string]string{"172.16.34.5": "would cut the provider off", "": "cannot tell whether"} {
		resolveTo(t, host)
		f := cme00Router(t)
		emulateBlocks(f, "interface")
		ts := newTestServer(t, f)
		state := ts.apply(typ, nil, map[string]any{"interface": name, "ipv4_address": "172.16.34.5/24", "shutdown": false})
		for what, config := range map[string]map[string]any{
			"shutdown":     {"interface": name, "shutdown": true},
			"no address":   {"interface": name, "ipv4_address": "none"},
			"new address":  {"interface": name, "ipv4_address": "192.0.2.1/24"},
			"other length": {"interface": name, "ipv4_address": "172.16.34.5/25"},
		} {
			_, diags := ts.tryApply(typ, state, config)
			wantError(t, what, diags, text)
		}
		wantSent(t, f)
		// What does not endanger the session is allowed.
		ts.apply(typ, state, map[string]any{"interface": name, "description": "Uplink", "ipv4_address": "172.16.34.5/24"})
		wantSent(t, f, "interface FastEthernet0/0\ndescription Uplink")
	}
	// An interface with another address is free to change.
	resolveTo(t, "198.51.100.1")
	f := cme00Router(t)
	emulateBlocks(f, "interface")
	newTestServer(t, f).apply(typ, nil, map[string]any{"interface": name, "shutdown": true, "ipv4_address": "172.16.34.5/24"})
	wantSent(t, f, "interface FastEthernet0/0\nshutdown")
}

// Over the console an interface can be taken down freely.
func TestInterfaceGuardConsole(t *testing.T) {
	down := true
	i := client.Interface{Name: "FastEthernet0/0", Address: "192.0.2.1/24"}
	s := client.InterfaceSettings{Shutdown: &down}
	for cfg, wantErr := range map[*Config]bool{{Host: "192.0.2.1"}: true, {SerialDevice: "/dev/ttyS9"}: false} {
		err := (&interfaceResource{cfg: cfg}).guard(context.Background(), i, s, nil)
		if (err != nil) != wantErr {
			t.Errorf("host %q, device %q: %v", cfg.Host, cfg.SerialDevice, err)
		}
	}
}

// An address from DHCP is protected like a fixed one, and so is one that
// cannot be read.
func TestInterfaceGuardDHCP(t *testing.T) {
	const typ, name = "ios_interface", "FastEthernet0/0"
	for brief, text := range map[string]string{
		"FastEthernet0/0  172.16.34.5  YES DHCP  up  up\n":                      "would cut the provider off",
		"FastEthernet0/0  192.0.2.1    YES DHCP  up  up\n":                      "",
		"FastEthernet0/0  unassigned   YES DHCP  up  up\n":                      "",
		"FastEthernet0/1  unassigned   YES NVRAM administratively down  down\n": "cannot tell which address",
	} {
		resolveTo(t, "172.16.34.5")
		f := cme00Router(t)
		f.shows["show running-config"] = strings.Replace(f.shows["show running-config"], " ip address 172.16.34.5 255.255.255.0", " ip address dhcp", 1)
		f.shows[client.ShowIPInterfaceBrief] = brief
		emulateBlocks(f, "interface")
		ts := newTestServer(t, f)
		wantAttrs(t, "imported", ts.read(typ, name), map[string]any{"ipv4_address": "dhcp"})
		state := ts.apply(typ, nil, map[string]any{"interface": name, "ipv4_address": "dhcp"})
		wantSent(t, f)
		_, diags := ts.tryApply(typ, state, map[string]any{"interface": name, "shutdown": true, "ipv4_address": "dhcp"})
		if text == "" {
			failOnDiags(t, brief, diags)
			wantSent(t, f, "interface FastEthernet0/0\nshutdown")
		} else {
			wantError(t, brief, diags, text)
			wantSent(t, f)
		}
	}
}

func TestHostAddresses(t *testing.T) {
	resolveTo(t, "::ffff:192.0.2.1")
	for host, want := range map[string]string{"192.0.2.9": "192.0.2.9", "[2001:db8::1]": "2001:db8::1", "rtr.example": "192.0.2.1"} {
		got, err := hostAddresses(context.Background(), &Config{Host: host})
		if err != nil || len(got) != 1 || got[0].String() != want {
			t.Errorf("%s: %v, %v, want %s", host, got, err, want)
		}
	}
}

// emulateRoutes is emulateLines for "ip route": a line for the same
// network and next hop replaces the one before it.
func emulateRoutes(f *fakeRouter) {
	emulateLines(f)
	add := f.onConfig
	f.onConfig = func(input string) {
		if w := strings.Fields(input); w[0] == "ip" {
			same := strings.Join(w[:5], " ")
			lines := strings.Split(f.shows["show running-config"], "\n")
			lines = slices.DeleteFunc(lines, func(l string) bool { return l == same || strings.HasPrefix(l, same+" ") })
			f.shows["show running-config"] = strings.Join(lines, "\n")
		}
		add(input)
	}
}

func TestStaticRouteResource(t *testing.T) {
	const typ, def = "ios_static_route", "0.0.0.0/0 172.16.34.1"
	f := cme00Router(t)
	emulateRoutes(f)
	ts := newTestServer(t, f)
	wantAttrs(t, "imported", ts.read(typ, def), map[string]any{"id": def, "prefix": "0.0.0.0/0", "next_hop": "172.16.34.1", "distance": 1, "name": nil})
	ts.apply(typ, nil, map[string]any{"prefix": "0.0.0.0/0", "next_hop": "172.16.34.1"})
	wantSent(t, f)

	const id = "198.51.100.0/24 192.0.2.1"
	state := ts.apply(typ, nil, map[string]any{"prefix": "198.51.100.0/24", "next_hop": "192.0.2.1"})
	state = ts.apply(typ, state, map[string]any{"prefix": "198.51.100.0/24", "next_hop": "192.0.2.1", "distance": 5, "name": "lab"})
	wantAttrs(t, "changed", ts.read(typ, id), map[string]any{"id": id, "distance": 5, "name": "lab"})
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	wantSent(t, f, "ip route 198.51.100.0 255.255.255.0 192.0.2.1", "ip route 198.51.100.0 255.255.255.0 192.0.2.1 5 name lab",
		"no ip route 198.51.100.0 255.255.255.0 192.0.2.1 5 name lab")
	if got := ts.read(typ, id); got != nil {
		t.Errorf("removed route reads as %v", got)
	}
	_, diags := ts.tryRead(typ, "default")
	wantError(t, "bad id", diags, "is not a route")
	_, diags = ts.tryRead(typ, "198.51.100.0/24 192.0.2.1 5")
	wantError(t, "long id", diags, "is not a route")
}

func TestStaticRouteByInterfaceResource(t *testing.T) {
	const typ, id = "ios_static_route", "198.51.100.0/24 Serial0/0/0:1"
	f := cme00Router(t)
	emulateRoutes(f)
	ts := newTestServer(t, f)
	state := ts.apply(typ, nil, map[string]any{"prefix": "198.51.100.0/24", "interface": "Serial0/0/0:1"})
	wantAttrs(t, "read", ts.read(typ, id), map[string]any{"id": id, "interface": "Serial0/0/0:1", "next_hop": nil, "distance": 1})
	ts.apply(typ, state, nil)
	wantSent(t, f, "ip route 198.51.100.0 255.255.255.0 Serial0/0/0:1", "no ip route 198.51.100.0 255.255.255.0 Serial0/0/0:1")
}

func TestNTPResource(t *testing.T) {
	const typ = "ios_ntp"
	f := cme00Router(t)
	emulateLines(f)
	ts := newTestServer(t, f)
	servers := func(what string, got map[string]tftypes.Value, want ...string) {
		t.Helper()
		if w := tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, stringSet(want...)); !got["servers"].Equal(w) {
			t.Errorf("%s: servers = %v, want %v", what, got["servers"], want)
		}
	}
	servers("imported", ts.read(typ, "anything"), "pool.ntp.org")
	state := ts.apply(typ, nil, map[string]any{"servers": stringSet("pool.ntp.org")})
	wantSent(t, f)
	state = ts.apply(typ, state, map[string]any{"servers": stringSet("pool.ntp.org", "192.0.2.123")})
	servers("added", ts.refresh(typ, state), "pool.ntp.org", "192.0.2.123")
	ts.apply(typ, state, nil)
	ts.apply(typ, state, nil)
	wantSent(t, f, "ntp server 192.0.2.123", "no ntp server 192.0.2.123\nno ntp server pool.ntp.org")
	servers("none", ts.read(typ, "ntp"))
}

var domainNameLine = regexp.MustCompile(`(?m)^ip domain name .*\n`)

func TestDomainNameResource(t *testing.T) {
	const typ = "ios_domain_name"
	f := cme00Router(t)
	ts := newTestServer(t, f)
	wantAttrs(t, "imported", ts.read(typ, "anything"), map[string]any{"id": "example.net", "domain_name": "example.net"})
	state := ts.apply(typ, nil, map[string]any{"domain_name": "example.net"})
	wantSent(t, f)

	f.onConfig = func(input string) {
		line := input + "\n"
		if input == "no ip domain name" {
			line = ""
		}
		f.shows["show running-config"] = domainNameLine.ReplaceAllString(f.shows["show running-config"], line)
	}
	state = ts.apply(typ, state, map[string]any{"domain_name": "lab.example"})
	wantAttrs(t, "changed", ts.refresh(typ, state), map[string]any{"id": "lab.example", "domain_name": "lab.example"})
	ts.apply(typ, state, nil)
	// Destroying again finds no name and sends nothing.
	ts.apply(typ, state, nil)
	wantSent(t, f, "ip domain name lab.example", "no ip domain name")
	if got := ts.read(typ, "anything"); got != nil {
		t.Errorf("removed domain name reads as %v", got)
	}
}

func TestGenericValidators(t *testing.T) {
	for name, tc := range map[string]struct {
		check   func(string) error
		ok, bad []string
	}{
		"network": {validateNetwork, []string{"0.0.0.0/0", "192.0.2.0/24"}, []string{"", "192.0.2.0", "192.0.2.1/24", "::/0"}},
		"address": {validateInterfaceAddress, []string{"none", "dhcp", "192.0.2.1/24", "unnumbered Loopback0"}, []string{"", "unnumbered", "unnumbered lo0", "192.0.2.1", "DHCP", "2001:db8::1/64"}},
		"server":  {validateServer, []string{"pool.ntp.org", "192.0.2.1"}, []string{"", "a b", "a\nend", "-a", "a?"}},
		"domain":  {validateDomainName, []string{"example.net", "lab"}, []string{"", "a..b", ".a", "a b", "a\nend", strings.Repeat("a", 254)}},
	} {
		for _, s := range tc.ok {
			if err := tc.check(s); err != nil {
				t.Errorf("%s %q: %v", name, s, err)
			}
		}
		for _, s := range tc.bad {
			if tc.check(s) == nil {
				t.Errorf("%s %q was accepted", name, s)
			}
		}
	}
}
