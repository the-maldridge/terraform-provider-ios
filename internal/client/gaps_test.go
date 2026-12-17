package client

import (
	"reflect"
	"testing"
)

// The config here is SYNTHETIC.
const gapsConfig = `voice vad-time 500
voice source-group far
 access-list 9
 description far side
 translation-profile incoming in
!
cem 2/0/1
 dejitter-buffer 100
 data-protection
 idle-pattern 0x55
 xconnect 192.0.2.1 7 encapsulation udp
  local ip addr 192.0.2.2
  local udp port 15000
  remote udp port 15001
!
router bgp 65000
 !
 address-family ipv4
  aggregate-address 198.51.100.0 255.255.255.0 summary-only
 exit-address-family
!
`

func TestGapReads(t *testing.T) {
	cfg := parse(t, gapsConfig)
	group := VoiceSourceGroup{Name: "far", Description: "far side", AccessList: "9", TranslationIncoming: "in"}
	if g, err := RunningVoiceSourceGroup(cfg, "far"); err != nil || g == nil || *g != group {
		t.Errorf("group: %+v, %v", g, err)
	}
	if n, err := RunningVoiceVADTime(cfg); err != nil || n != 500 {
		t.Errorf("vad-time: %d, %v", n, err)
	}
	cem := CEM{Name: "2/0/1", DejitterBuffer: 100, DataProtection: true, IdlePattern: "0x55",
		Xconnect: &Xconnect{Peer: "192.0.2.1", VCID: 7, LocalIP: "192.0.2.2", LocalUDPPort: 15000, RemoteUDPPort: 15001}}
	got, err := RunningCEM(cfg, "2/0/1")
	if err != nil || got == nil || !reflect.DeepEqual(*got, cem) {
		t.Fatalf("cem: %+v, %v", got, err)
	}
	b, err := RunningBGP(cfg, 65000)
	if err != nil || !reflect.DeepEqual(b.Aggregates, []string{"198.51.100.0/24 summary-only"}) {
		t.Errorf("aggregates: %+v, %v", b, err)
	}

	want := "cem 2/0/1\ndejitter-buffer 100\nidle-pattern 0x55\ndata-protection\n" +
		"xconnect 192.0.2.1 7 encapsulation udp\nlocal ip addr 192.0.2.2\nlocal udp port 15000\nremote udp port 15001"
	if out := BuildCEMConfig(CEM{Name: "2/0/1"}, cem); out != want {
		t.Errorf("set: %q", out)
	}
	if out := BuildCEMConfig(cem, CEM{Name: "2/0/1"}); out != "cem 2/0/1\nno dejitter-buffer\nno idle-pattern\nno data-protection\nno xconnect" {
		t.Errorf("clear: %q", out)
	}
	if out := BuildCEMConfig(cem, cem); out != "" {
		t.Errorf("same: %q", out)
	}
	if out := BuildVoiceSourceGroupConfig(&group, VoiceSourceGroup{Name: "far"}); out != "voice source-group far\nno description\nno access-list\nno translation-profile incoming" {
		t.Errorf("group clear: %q", out)
	}
	for what, out := range map[string][2]string{
		"vad set": {BuildVoiceVADTimeConfig(0, 9), "voice vad-time 9"}, "vad off": {BuildVoiceVADTimeConfig(9, 0), "no voice vad-time"},
	} {
		if out[0] != out[1] {
			t.Errorf("%s: %q", what, out[0])
		}
	}
}

func TestBuildBGPAggregates(t *testing.T) {
	out, err := BuildBGPConfig(parse(t, gapsConfig), BGP{ASN: 65000, Aggregates: []string{"198.51.100.0/24"}})
	want := "router bgp 65000\naddress-family ipv4\nno aggregate-address 198.51.100.0 255.255.255.0\naggregate-address 198.51.100.0 255.255.255.0\nexit-address-family"
	if err != nil || out != want {
		t.Errorf("option dropped: %q, %v", out, err)
	}
}
