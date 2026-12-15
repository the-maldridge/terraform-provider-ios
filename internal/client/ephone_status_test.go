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

// The phones here are SYNTHETIC: no recording has one registered.
func TestParseShowEphoneSummaryStates(t *testing.T) {
	const (
		head  = "ephone-3[2] Mac:0011.2233.4455 TCP socket:[1] activeLine:0 whisperLine:0 REGISTERED in SCCP ver 11/9\n"
		media = "mediaActive:0 whisper_mediaActive:0 startMedia:0 offhook:0 ringing:0 reset:0 reset_sent:0 debug:0  primary_dn: 7*\n"
		ip    = "IP:192.0.2.30 7960  keepalive 28 music 0\n"
		total = "Max 42, Registered 1, Unregistered 0, Deceased 0 High Water Mark 1, Sockets 1\n"
	)
	phones, err := ParseShowEphoneSummary("\nhairpin_block:\n" + head + media + ip + "\n" + total)
	if err != nil {
		t.Fatal(err)
	}
	if want := (EphoneStatus{3, "0011.2233.4455", "REGISTERED", "192.0.2.30", 7}); len(phones) != 1 || phones[0] != want {
		t.Errorf("got %+v, want %+v", phones, want)
	}
	if phones, err = ParseShowEphoneSummary(total); err != nil || phones == nil || len(phones) != 0 {
		t.Errorf("no phones: %+v, %v", phones, err)
	}
	for name, out := range map[string]string{
		"empty":         "",
		"error":         "% Invalid input detected at '^' marker.\n",
		"no totals":     head + media + ip,
		"header cut":    "ephone-3[2] Mac:0011.2233.4455 TCP sock\n" + total,
		"unknown state": strings.Replace(head, "REGISTERED", "PONDERING", 1) + media + ip + total,
		"no address":    head + media + head + media + ip + total,
		"address cut":   head + media + "IP:\n" + total,
	} {
		if phones, err := ParseShowEphoneSummary(out); err == nil {
			t.Errorf("%s: no error, got %+v", name, phones)
		}
	}
}
