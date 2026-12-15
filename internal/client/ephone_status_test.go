package client

import (
	"strings"
	"testing"
)

func TestParseShowEphoneSummary(t *testing.T) {
	out := cme00Output(t, "shows/show_ephone_summary.txt")
	for name, out := range map[string]string{"recorded": out, "CRLF": strings.ReplaceAll(out, "\n", "\r\n")} {
		phones, err := ParseShowEphoneSummary(out)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The totals line says "Unregistered 17".
		if len(phones) != 17 {
			t.Fatalf("%s: %d phones, want 17", name, len(phones))
		}
		if want := (EphoneStatus{Tag: 19, MAC: "0004.F2F2.0AB3", State: "UNREGISTERED", PrimaryDN: 19}); phones[16] != want {
			t.Errorf("%s: last phone = %+v, want %+v", name, phones[16], want)
		}
	}
}

// The registered phone is as cme00 printed it on 2026-12-14, after the
// fixture was recorded; the broken forms are made from it.
func TestParseShowEphoneSummaryStates(t *testing.T) {
	const (
		head  = "ephone-7[6] Mac:FCFB.FB10.BEC9 TCP socket:[1] activeLine:0 whisperLine:0 REGISTERED\n"
		media = "mediaActive:0 whisper_mediaActive:0 startMedia:0 offhook:0 ringing:0 reset:0 reset_sent:0 debug:0  primary_dn: 7*\n"
		ip    = "IP:172.16.34.18 * 7911  keepalive 3   music 0  1:7 \n"
		total = "Max 42, Registered 1, Unregistered 16, Deceased 0 High Water Mark 43, Sockets 1\n"
	)
	phones, err := ParseShowEphoneSummary("\nhairpin_block:\n" + head + media + ip + "\n" + total)
	if err != nil {
		t.Fatal(err)
	}
	if want := (EphoneStatus{7, "FCFB.FB10.BEC9", "REGISTERED", "172.16.34.18", 7}); len(phones) != 1 || phones[0] != want {
		t.Errorf("got %+v, want %+v", phones, want)
	}
	// The same phone a few minutes after it was unplugged.
	phones, err = ParseShowEphoneSummary(
		"ephone-7[6] Mac:FCFB.FB10.BEC9 TCP socket:[-1] activeLine:0 whisperLine:0 DECEASED\n" + media +
			"IP:172.16.34.18 * 7911  keepalive 87   music 0  1:7 \n\n" +
			"Max 42, Registered 0, Unregistered 16, Deceased 1 High Water Mark 43, Sockets 0\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := (EphoneStatus{7, "FCFB.FB10.BEC9", "DECEASED", "172.16.34.18", 7}); len(phones) != 1 || phones[0] != want {
		t.Errorf("unplugged: got %+v, want %+v", phones, want)
	}
	if phones, err = ParseShowEphoneSummary(total); err != nil || phones == nil || len(phones) != 0 {
		t.Errorf("no phones: %+v, %v", phones, err)
	}
	for name, out := range map[string]string{
		"empty":         "",
		"error":         "% Invalid input detected at '^' marker.\n",
		"no totals":     head + media + ip,
		"header cut":    "ephone-7[6] Mac:FCFB.FB10.BEC9 TCP sock\n" + total,
		"unknown state": strings.Replace(head, "REGISTERED", "PONDERING", 1) + media + ip + total,
		"no address":    head + media + head + media + ip + total,
		"address cut":   head + media + "IP:\n" + total,
	} {
		if phones, err := ParseShowEphoneSummary(out); err == nil {
			t.Errorf("%s: no error, got %+v", name, phones)
		}
	}
}
