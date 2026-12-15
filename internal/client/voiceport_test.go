package client

import (
	"strings"
	"testing"
)

func TestParseShowVoicePortSummary(t *testing.T) {
	out := cme00Output(t, "shows/show_voice_port_summary.txt")
	for name, out := range map[string]string{"recorded": out, "CRLF": strings.ReplaceAll(out, "\n", "\r\n")} {
		ports, err := ParseShowVoicePortSummary(out)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// 4 PRI channels, 12 FXS ports and 17 ephone-dns; nothing from
		// the failover table below them.
		if len(ports) != 33 {
			t.Fatalf("%s: %d ports, want 33", name, len(ports))
		}
		for i, want := range map[int]VoicePortStatus{
			0:  {"0/0/0:23", "01", "isdn-voice", "up", "down", "none", "none"},
			4:  {"1/0/0", "", "fxs-ls", "up", "dorm", "on-hook", "idle"},
			32: {"50/0/19", "1", "efxs", "up", "up", "on-hook", "idle"},
		} {
			if ports[i] != want {
				t.Errorf("%s: row %d = %+v, want %+v", name, i, ports[i], want)
			}
		}
	}
}

// The rows here are SYNTHETIC, on the recorded header.
func TestParseShowVoicePortSummaryRows(t *testing.T) {
	const head = "                                           IN       OUT\n" +
		"PORT            CH   SIG-TYPE   ADMIN OPER STATUS   STATUS   EC\n" +
		"=============== == ============ ===== ==== ======== ======== ==\n"
	ports, err := ParseShowVoicePortSummary(head +
		"1/0/0           --  fxs-ls      down  down          idle     y \n")
	if err != nil || len(ports) != 1 || ports[0].InStatus != "" || ports[0].OutStatus != "idle" {
		t.Errorf("empty cell: %+v, %v", ports, err)
	}
	if ports, err = ParseShowVoicePortSummary(head); err != nil || ports == nil || len(ports) != 0 {
		t.Errorf("no ports: %+v, %v", ports, err)
	}
	for name, out := range map[string]string{
		"empty":     "",
		"error":     "% Invalid input detected at '^' marker.\n",
		"no ruler":  strings.Join(strings.SplitAfter(head, "\n")[:2], "") + "1/0/0\n",
		"row cut":   head + "1/0/0           --  fxs\n",
		"row moved": head + "1/0/0 -- fxs-ls up dorm on-hook idle y\n",
	} {
		if ports, err := ParseShowVoicePortSummary(out); err == nil {
			t.Errorf("%s: no error, got %+v", name, ports)
		}
	}
}
