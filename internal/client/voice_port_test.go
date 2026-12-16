package client

import (
	"strings"
	"testing"
)

func TestRunningVoicePort(t *testing.T) {
	cfg := cme00Config(t)
	for port, want := range map[string]*VoicePort{
		"1/0/1":    {Port: "1/0/1"},
		"1/0/11":   {Port: "1/0/11", ConnectionPLAR: "7891"},
		"0/0/0:23": {Port: "0/0/0:23"},
		"0/0/0":    nil,
		"1/0/12":   nil,
	} {
		got, err := RunningVoicePort(cfg, port)
		if err != nil {
			t.Errorf("%s: %v", port, err)
		} else if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: got %+v, want %+v", port, got, want)
		}
	}
}

// The configs here are SYNTHETIC.
func TestRunningVoicePortForms(t *testing.T) {
	for name, tc := range map[string]struct {
		block string
		want  VoicePort
		err   string
	}{
		"all": {
			block: "voice-port 1/0/1\n cptone GB\n description Front  door\n station-id name FRONT  DOOR\n station-id number 25\n caller-id enable\n connection plar 25\n output attenuation -3\n shutdown\n",
			want:  VoicePort{Port: "1/0/1", Description: "Front  door", ConnectionPLAR: "25", OutputAttenuation: "-3", StationName: "FRONT  DOOR", StationNumber: "25", CallerID: true},
		},
		"header cut":      {block: "voice-po\n", err: `"voice-po"`},
		"description cut": {block: "voice-port 1/0/1\n description\n", err: `"description"`},
		"connection cut":  {block: "voice-port 1/0/1\n connection\n", err: `"connection"`},
		"plar cut":        {block: "voice-port 1/0/1\n connection plar\n", err: `"connection plar"`},
		"attenuation cut": {block: "voice-port 1/0/1\n output attenuation\n", err: `"output attenuation"`},
		"attenuation odd": {block: "voice-port 1/0/1\n output attenuation x\n", err: `"output attenuation x"`},
		"station cut":     {block: "voice-port 1/0/1\n station-id name\n", err: `"station-id name"`},
		"caller-id odd":   {block: "voice-port 1/0/1\n caller-id enable type 2\n", err: "more than"},
		"trunk":           {block: "voice-port 1/0/1\n connection trunk 25\n", want: VoicePort{Port: "1/0/1", ConnectionTrunk: "25"}},
		"turned off": {
			block: "voice-port 1/0/1\n no vad\n no non-linear\n no comfort-noise\n no battery-reversal\n translation-profile incoming a+b\n translation-profile outgoing c\n playout-delay mode fixed\n ring frequency 20\n timeouts call-disconnect 3\n",
			want: VoicePort{Port: "1/0/1", NoVAD: true, NoNonLinear: true, NoComfortNoise: true, NoBatteryReversal: true,
				TranslationIn: "a+b", TranslationOut: "c", PlayoutDelayMode: "fixed", RingFrequency: "20", CallDisconnect: "3"},
		},
		"playout cut":     {block: "voice-port 1/0/1\n playout-delay mode\n", err: `"playout-delay mode"`},
		"trunk answering": {block: "voice-port 1/0/1\n connection trunk 25 answer-mode\n", err: "only"},
		"tie-line":        {block: "voice-port 1/0/1\n connection tie-line 25\n", err: "only"},
		"opx":             {block: "voice-port 1/0/1\n connection plar opx 25\n", err: "only"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := ParseRunningConfig("voice-port 1/0/10\n connection plar 99\n" + tc.block + "end\n")
			if err != nil {
				t.Fatal(err)
			}
			got, err := RunningVoicePort(cfg, "1/0/1")
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error = %v, want one with %s", err, tc.err)
				}
				return
			}
			if err != nil || got == nil || *got != tc.want {
				t.Fatalf("got %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

func TestBuildVoicePortConfig(t *testing.T) {
	bare := VoicePort{Port: "1/0/1"}
	full := VoicePort{Port: "1/0/1", Description: "Front door", ConnectionPLAR: "25"}
	for name, tc := range map[string]struct {
		current, desired VoicePort
		want             string
	}{
		"nothing":      {bare, bare, ""},
		"unchanged":    {full, full, ""},
		"set":          {bare, full, "voice-port 1/0/1\ndescription Front door\nconnection plar 25"},
		"change":       {full, VoicePort{Port: "1/0/1", Description: "Front door", ConnectionPLAR: "26"}, "voice-port 1/0/1\nconnection plar 26"},
		"attenuate":    {bare, VoicePort{Port: "1/0/1", OutputAttenuation: "0"}, "voice-port 1/0/1\noutput attenuation 0"},
		"default":      {VoicePort{Port: "1/0/1", OutputAttenuation: "0"}, bare, "voice-port 1/0/1\nno output attenuation"},
		"clear":        {full, bare, "voice-port 1/0/1\nno description\nno connection plar 25"},
		"trunk":        {bare, VoicePort{Port: "1/0/1", ConnectionTrunk: "25"}, "voice-port 1/0/1\nconnection trunk 25"},
		"to a trunk":   {full, VoicePort{Port: "1/0/1", Description: "Front door", ConnectionTrunk: "26"}, "voice-port 1/0/1\nno connection plar 25\nconnection trunk 26"},
		"from a trunk": {VoicePort{Port: "1/0/1", ConnectionTrunk: "26"}, VoicePort{Port: "1/0/1", ConnectionPLAR: "25"}, "voice-port 1/0/1\nno connection trunk 26\nconnection plar 25"},
		"caller ID":    {bare, VoicePort{Port: "1/0/1", StationName: "FRONT DOOR", StationNumber: "25", CallerID: true}, "voice-port 1/0/1\nstation-id name FRONT DOOR\nstation-id number 25\ncaller-id enable"},
		"no caller ID": {VoicePort{Port: "1/0/1", StationName: "A", StationNumber: "25", CallerID: true}, bare, "voice-port 1/0/1\nno station-id name\nno station-id number\nno caller-id enable"},
	} {
		if got := BuildVoicePortConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestBuildVoicePortQuality(t *testing.T) {
	bare := VoicePort{Port: "1/0/1"}
	set := VoicePort{Port: "1/0/1", TranslationIn: "in", PlayoutDelayMode: "fixed", CallDisconnect: "3", NoVAD: true, NoComfortNoise: true}
	for name, tc := range map[string]struct {
		current, desired VoicePort
		want             string
	}{
		"set":   {bare, set, "voice-port 1/0/1\ntranslation-profile incoming in\nplayout-delay mode fixed\ntimeouts call-disconnect 3\nno vad\nno comfort-noise"},
		"clear": {set, bare, "voice-port 1/0/1\nno translation-profile incoming\nno playout-delay mode\nno timeouts call-disconnect\nvad\ncomfort-noise"},
		"same":  {set, set, ""},
	} {
		if got := BuildVoicePortConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
