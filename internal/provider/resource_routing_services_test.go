package provider

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// emulateRouting makes f apply access lists, NAT rules, DHCP, BGP and
// loopbacks to its running config, roughly as IOS does.
func emulateRouting(f *fakeRouter) {
	header := regexp.MustCompile(`^(interface|ip dhcp pool|router bgp|ip access-list (standard|extended)|gw-accounting) \S+$`)
	global := regexp.MustCompile(`^(no )?(access-list |ip nat inside source |ip dhcp excluded-address |ip name-server |ip dns server|spanning-tree vlan |voice rtp )`)
	// starts reports whether line has the words of prefix first.
	starts := func(line, prefix string) bool {
		l, p := strings.Fields(line), strings.Fields(prefix)
		return len(l) >= len(p) && slices.Equal(l[:len(p)], p)
	}
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		add := func(s ...string) { lines = slices.Insert(lines, slices.Index(lines, "end"), s...) }
		end := func(start int) int {
			for start++; strings.HasPrefix(lines[start], " "); start++ {
			}
			return start
		}
		in := ""
		for _, line := range strings.Split(input, "\n") {
			rest, no := strings.CutPrefix(line, "no ")
			switch {
			case header.MatchString(line):
				in = line
				if !slices.Contains(lines, line) {
					add(line, "!")
				}
			case no && header.MatchString(rest):
				i := slices.Index(lines, rest)
				lines = slices.Delete(lines, i, end(i))
			case global.MatchString(line):
				in = ""
				if !no {
					add(line)
					continue
				}
				lines = slices.DeleteFunc(lines, func(l string) bool { return starts(l, rest) })
			default:
				i := slices.Index(lines, in)
				w := strings.Fields(rest)
				// key is how many words say what a line sets; 0 for a
				// line that is one of many.
				key := 1
				switch {
				case strings.HasPrefix(in, "router bgp") && w[0] == "neighbor":
					key = 3
				case strings.HasPrefix(in, "router bgp") && (w[0] == "network" || w[0] == "redistribute"), strings.HasPrefix(in, "ip access-list"):
					key = 0
				case w[0] == "ip" || w[0] == "bgp":
					key = 2
				}
				match := rest
				if no && len(w) > 2 && w[0] == "neighbor" && w[2] == "remote-as" {
					match = "neighbor " + w[1] // All of the neighbor goes.
				}
				at := end(i)
				for j := at - 1; j > i; j-- {
					if no && starts(lines[j], match) || !no && key > 0 && starts(lines[j], strings.Join(w[:key], " ")) {
						lines, at = slices.Delete(lines, j, j+1), j
					}
				}
				if !no {
					lines = slices.Insert(lines, at, " "+line)
				}
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

func routingRouter(t *testing.T) (*fakeRouter, *testServer, string) {
	t.Helper()
	resolveTo(t, "203.0.113.250")
	f := cme00Router(t)
	emulateRouting(f)
	return f, newTestServer(t, f), f.shows["show running-config"]
}

func unchanged(t *testing.T, f *fakeRouter, before string) {
	t.Helper()
	// An emulated block leaves the "!" after it behind.
	strip := func(s string) string { return strings.ReplaceAll(s, "!\n", "") }
	if strip(f.shows["show running-config"]) != strip(before) {
		t.Errorf("the running config is not as it was; sent %q", f.config)
	}
}

func list(v ...string) []tftypes.Value {
	out := []tftypes.Value{}
	for _, s := range v {
		out = append(out, tftypes.NewValue(tftypes.String, s))
	}
	return out
}

func TestLoopbackResource(t *testing.T) {
	const typ, name = "ios_interface", "Loopback7"
	f, ts, before := routingRouter(t)
	state := ts.apply(typ, nil, map[string]any{"interface": name, "ipv4_address": "192.0.2.7/32", "nat": "inside"})
	wantAttrs(t, "created", ts.refresh(typ, state), map[string]any{"ipv4_address": "192.0.2.7/32", "nat": "inside", "shutdown": false})
	ts.apply(typ, state, nil)
	wantSent(t, f, "interface Loopback7\nip address 192.0.2.7 255.255.255.255\nip nat inside", "no interface Loopback7")
	unchanged(t, f, before)
}

func TestAccessListAndNATResources(t *testing.T) {
	f, ts, before := routingRouter(t)
	const acl, nat = "ios_access_list", "ios_nat_inside_source"
	config := func(entries ...string) map[string]any {
		return map[string]any{"name": "1", "entries": list(entries...)}
	}
	state := ts.apply(acl, nil, config("permit 192.0.2.0 0.0.0.255"))
	state = ts.apply(acl, state, config("permit 192.0.2.0 0.0.0.255", "permit 198.51.100.0 0.0.0.255"))
	wantAttrs(t, "list", ts.refresh(acl, state), map[string]any{"type": "standard", "id": "1"})

	rule := ts.apply(nat, nil, map[string]any{"access_list": "1", "interface": "FastEthernet0/0", "overload": true})
	rule = ts.apply(nat, rule, map[string]any{"access_list": "1", "interface": "FastEthernet0/1", "overload": true})
	wantAttrs(t, "rule", ts.read(nat, "1"), map[string]any{"interface": "FastEthernet0/1", "overload": true})
	ts.apply(nat, rule, nil)
	ts.apply(acl, state, nil)
	wantSent(t, f,
		"access-list 1 permit 192.0.2.0 0.0.0.255",
		"access-list 1 permit 198.51.100.0 0.0.0.255",
		"ip nat inside source list 1 interface FastEthernet0/0 overload",
		"no ip nat inside source list 1 interface FastEthernet0/0 overload\nip nat inside source list 1 interface FastEthernet0/1 overload",
		"no ip nat inside source list 1 interface FastEthernet0/1 overload",
		"no access-list 1")
	unchanged(t, f, before)
	_, diags := ts.tryApply(acl, nil, map[string]any{"name": "LAB", "entries": list("permit any")})
	wantError(t, "named without a type", diags, "needs a type")
}

func TestDHCPResources(t *testing.T) {
	f, ts, before := routingRouter(t)
	const pool, excluded = "ios_dhcp_pool", "ios_dhcp_excluded_address"
	ex := ts.apply(excluded, nil, map[string]any{"low": "192.0.2.1", "high": "192.0.2.20"})
	wantAttrs(t, "excluded", ts.read(excluded, "192.0.2.1 192.0.2.20"), map[string]any{"low": "192.0.2.1", "high": "192.0.2.20"})
	state := ts.apply(pool, nil, map[string]any{"name": "lan", "network": "192.0.2.0/24", "default_routers": list("192.0.2.1"), "domain_name": "example.net"})
	state = ts.apply(pool, state, map[string]any{"name": "lan", "network": "192.0.2.0/24", "dns_servers": list("192.0.2.2", "192.0.2.3"), "lease": "7"})
	wantAttrs(t, "pool", ts.refresh(pool, state), map[string]any{"domain_name": nil, "lease": "7", "host": nil})
	ts.apply(pool, state, nil)
	ts.apply(excluded, ex, nil)
	wantSent(t, f,
		"ip dhcp excluded-address 192.0.2.1 192.0.2.20",
		"ip dhcp pool lan\nnetwork 192.0.2.0 255.255.255.0\ndomain-name example.net\ndefault-router 192.0.2.1",
		"ip dhcp pool lan\nno domain-name\nno default-router\ndns-server 192.0.2.2 192.0.2.3\nlease 7",
		"no ip dhcp pool lan",
		"no ip dhcp excluded-address 192.0.2.1 192.0.2.20")
	unchanged(t, f, before)
	_, diags := ts.tryApply(pool, nil, map[string]any{"name": "x", "network": "192.0.2.0/24", "host": "192.0.2.5/24"})
	wantError(t, "both", diags, "not both")
}

func TestBGPResource(t *testing.T) {
	const typ = "ios_bgp"
	f, ts, before := routingRouter(t)
	neighborType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"remote_as": tftypes.Number, "description": tftypes.String, "update_source": tftypes.String, "next_hop_self": tftypes.Bool, "activate": tftypes.Bool}}
	neighbor := func(as int, self bool) tftypes.Value {
		return tftypes.NewValue(neighborType, map[string]tftypes.Value{
			"remote_as": tftypes.NewValue(tftypes.Number, as), "description": tftypes.NewValue(tftypes.String, nil),
			"update_source": tftypes.NewValue(tftypes.String, nil), "next_hop_self": tftypes.NewValue(tftypes.Bool, self), "activate": tftypes.NewValue(tftypes.Bool, true),
		})
	}
	config := map[string]any{"as_number": 64500, "keepalive": 15, "hold_time": 30,
		"neighbors": map[string]tftypes.Value{"192.0.2.2": neighbor(64501, true)}, "networks": list("0.0.0.0/0", "192.0.2.0/24"), "redistribute": list("connected")}
	state := ts.apply(typ, nil, config)
	wantAttrs(t, "created", ts.refresh(typ, state), map[string]any{"id": "64500", "keepalive": 15, "router_id": nil})
	ts.apply(typ, state, config)
	config["neighbors"] = map[string]tftypes.Value{"192.0.2.3": neighbor(64500, false)}
	state = ts.apply(typ, state, config)
	ts.apply(typ, state, nil)
	wantSent(t, f,
		"router bgp 64500\nno bgp log-neighbor-changes\ntimers bgp 15 30\nneighbor 192.0.2.2 remote-as 64501\naddress-family ipv4\nneighbor 192.0.2.2 next-hop-self\nneighbor 192.0.2.2 activate\nnetwork 0.0.0.0\nnetwork 192.0.2.0\nredistribute connected\nexit-address-family",
		"router bgp 64500\nneighbor 192.0.2.3 remote-as 64500\naddress-family ipv4\nneighbor 192.0.2.3 activate\nexit-address-family\nno neighbor 192.0.2.2 remote-as 64501",
		"no router bgp 64500")
	unchanged(t, f, before)
}

// Changing the loopback the provider connects to is refused; destroying
// it is not.
func TestLoopbackGuard(t *testing.T) {
	const typ = "ios_interface"
	f, ts, _ := routingRouter(t)
	resolveTo(t, "192.0.2.7")
	state := ts.apply(typ, nil, map[string]any{"interface": "Loopback7", "ipv4_address": "192.0.2.7/32"})
	_, diags := ts.tryApply(typ, state, map[string]any{"interface": "Loopback7", "shutdown": true})
	wantError(t, "shutdown", diags, "would cut the provider off")
	ts.apply(typ, state, nil)
	wantSent(t, f, "interface Loopback7\nip address 192.0.2.7 255.255.255.255", "no interface Loopback7")
}

func TestUnnumberedInterface(t *testing.T) {
	const typ = "ios_interface"
	f, ts, _ := routingRouter(t)
	ts.apply(typ, nil, map[string]any{"interface": "Loopback7", "ipv4_address": "192.0.2.7/32"})
	borrow := map[string]any{"interface": "Loopback8", "ipv4_address": "unnumbered Loopback7"}
	state := ts.apply(typ, nil, borrow)
	wantAttrs(t, "borrowed", ts.refresh(typ, state), map[string]any{"ipv4_address": "unnumbered Loopback7"})
	// The provider connects to the borrowed address.
	resolveTo(t, "192.0.2.7")
	_, diags := ts.tryApply(typ, state, map[string]any{"interface": "Loopback8", "ipv4_address": "none"})
	wantError(t, "taking it away", diags, "would cut the provider off")
	resolveTo(t, "203.0.113.250")
	ts.apply(typ, state, map[string]any{"interface": "Loopback8", "ipv4_address": "none"})
	wantSent(t, f,
		"interface Loopback7\nip address 192.0.2.7 255.255.255.255",
		"interface Loopback8\nip unnumbered Loopback7",
		"interface Loopback8\nno ip unnumbered")
}

func TestDNSAndSpanningTreeResources(t *testing.T) {
	f, ts, before := routingRouter(t)
	const dns, stp = "ios_dns", "ios_spanning_tree_vlan"
	before = strings.ReplaceAll(before, "ip name-server", "ip unused")
	f.shows["show running-config"] = before

	config := map[string]any{"name_servers": list("192.0.2.1"), "server": true}
	state := ts.apply(dns, nil, config)
	wantAttrs(t, "dns", ts.refresh(dns, state), map[string]any{"server": true})
	ts.apply(dns, state, nil)

	vlan := ts.apply(stp, nil, map[string]any{"vlan": 1, "priority": 8192})
	wantAttrs(t, "priority", ts.read(stp, "1"), map[string]any{"priority": 8192})
	ts.apply(stp, vlan, nil)
	wantSent(t, f,
		"ip name-server 192.0.2.1\nip dns server",
		"no ip name-server 192.0.2.1\nno ip dns server",
		"spanning-tree vlan 1 priority 8192",
		"no spanning-tree vlan 1 priority")
	unchanged(t, f, before)
}

func TestH323SourceAndPortfastResource(t *testing.T) {
	const typ, name = "ios_interface", "Loopback7"
	f, ts, _ := routingRouter(t)
	state := ts.apply(typ, nil, map[string]any{"interface": name, "h323_source_address": "192.0.2.7", "portfast": true})
	wantAttrs(t, "set", ts.refresh(typ, state), map[string]any{"h323_source_address": "192.0.2.7", "portfast": true})
	ts.apply(typ, state, map[string]any{"interface": name, "h323_source_address": "none", "portfast": false})
	wantSent(t, f,
		"interface Loopback7\nh323-gateway voip bind srcaddr 192.0.2.7\nspanning-tree portfast",
		"interface Loopback7\nno h323-gateway voip bind srcaddr 192.0.2.7\nno spanning-tree portfast")
}

func TestGWAccountingAndVoiceRTPResources(t *testing.T) {
	f, ts, before := routingRouter(t)
	const gw, rtp = "ios_gw_accounting_file", "ios_voice_rtp"
	records := ts.apply(gw, nil, map[string]any{"primary_ifs": "flash:cdr"})
	wantAttrs(t, "records", ts.read(gw, "gw-accounting-file"), map[string]any{"primary_ifs": "flash:cdr"})
	audio := ts.apply(rtp, nil, map[string]any{"send_recv": true})
	wantAttrs(t, "audio", ts.read(rtp, "voice-rtp"), map[string]any{"send_recv": true})
	ts.apply(gw, records, nil)
	ts.apply(rtp, audio, nil)
	wantSent(t, f,
		"gw-accounting file\nprimary ifs flash:cdr",
		"voice rtp send-recv",
		"no gw-accounting file",
		"no voice rtp send-recv")
	unchanged(t, f, before)
}
