package client

import (
	"strconv"
	"strings"
	"testing"
)

func TestRunningDialPeer(t *testing.T) {
	cfg := cme00Config(t)
	for tag, want := range map[int]*DialPeer{
		9999: {Tag: 9999, Kind: "pots", DestinationPattern: ".T", Port: "0/0/0:23", ForwardDigits: "all", DirectInwardDial: true},
		7841: {Tag: 7841, Kind: "pots", DestinationPattern: "7841", Port: "1/0/11"},
		911:  {Tag: 911, Kind: "voip", DestinationPattern: "911", OutboundService: "911", SessionTarget: "loopback:rtp"},
		7870: {Tag: 7870, Kind: "voip", Description: "Valcom PagePro", DestinationPattern: "787.", SessionProtocol: "sipv2",
			SessionTarget: "ipv4:192.0.2.5", Codec: "g711ulaw", NoVAD: true},
		787: nil,
	} {
		got, err := RunningDialPeer(cfg, tag)
		if err != nil {
			t.Errorf("%d: %v", tag, err)
		} else if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%d: got %+v, want %+v", tag, got, want)
		}
	}
}

// Every dial peer of cme00 can be rebuilt: each line of its block is
// one BuildDialPeerConfig would send, and the other way around.
func TestDialPeersRoundTrip(t *testing.T) {
	cfg := cme00Config(t)
	blocks, err := cfg.Find("dial-peer voice")
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 20 {
		t.Fatalf("%d dial peers, want 20", len(blocks))
	}
	for _, b := range blocks {
		tag, err := strconv.Atoi(b.Fields()[2])
		if err != nil {
			t.Fatal(err)
		}
		p, err := RunningDialPeer(cfg, tag)
		if err != nil {
			t.Fatal(err)
		}
		change, err := BuildDialPeerConfig(nil, *p)
		if err != nil {
			t.Fatal(err)
		}
		sent := map[string]bool{}
		for _, line := range strings.Split(change, "\n") {
			sent[line] = true
		}
		printed := append(Lines{b}, b.Children...)
		for _, l := range printed {
			if !sent[l.Text] {
				t.Errorf("%d: %q would not be sent", tag, l.Text)
			}
		}
		if len(sent) != len(printed) {
			t.Errorf("%d: would send %q", tag, change)
		}
	}
}

// The configs here are SYNTHETIC.
func TestRunningDialPeerForms(t *testing.T) {
	for name, tc := range map[string]struct {
		block string
		want  DialPeer
		err   string
	}{
		"other settings": {
			block: "dial-peer voice 5 voip\n preference 1\n service in\n service out out-bound\n incoming called-number .\n dtmf-relay rtp-nte\n",
			want:  DialPeer{Tag: 5, Kind: "voip", OutboundService: "out", IncomingService: "in", IncomingCalledNumber: "."},
		},
		"incoming service only": {block: "dial-peer voice 5 voip\n service in\n", want: DialPeer{Tag: 5, Kind: "voip", IncomingService: "in"}},
		"restricted": {
			block: "dial-peer voice 5 voip\n corlist incoming in-list\n corlist outgoing out-list\n answer-address .%\n session protocol sipv2\n session transport udp\n shutdown\n",
			want:  DialPeer{Tag: 5, Kind: "voip", CorlistIn: "in-list", CorlistOut: "out-list", AnswerAddress: ".%", SessionProtocol: "sipv2", SessionTransport: "udp", Shutdown: true},
		},
		"POTS service": {
			block: "dial-peer voice 5 pots\n service fail\n answer-address [46]..\n",
			want:  DialPeer{Tag: 5, Kind: "pots", IncomingService: "fail", AnswerAddress: "[46].."},
		},
		"corlist cut":     {block: "dial-peer voice 5 voip\n corlist incoming\n", err: `"corlist incoming"`},
		"another kind":    {block: "dial-peer voice 5 mmoip\n", want: DialPeer{Tag: 5, Kind: "mmoip"}},
		"no kind":         {block: "dial-peer voice 5\n", err: `"dial-peer voice 5"`},
		"header cut":      {block: "dial-peer vo\n", err: `"dial-peer vo"`},
		"target cut":      {block: "dial-peer voice 5 voip\n session target\n", err: `"session target"`},
		"session cut":     {block: "dial-peer voice 5 voip\n session\n", err: `"session"`},
		"port cut":        {block: "dial-peer voice 5 pots\n port\n", err: `"port"`},
		"description cut": {block: "dial-peer voice 5 pots\n description\n", err: `"description"`},
		"service cut":     {block: "dial-peer voice 5 voip\n service x out-b\n", err: `"service x out-b"`},
		"class and profiles": {
			block: "dial-peer voice 5 voip\n translation-profile incoming in\n translation-profile outgoing out\n huntstop\n voice-class sip profiles 1\n voice-class codec 10  \n",
			want:  DialPeer{Tag: 5, Kind: "voip", TranslationIn: "in", TranslationOut: "out", Huntstop: true, CodecClass: "10"},
		},
		"class with options": {block: "dial-peer voice 5 voip\n voice-class codec 10 offer-all\n", err: "more than this provider supports"},
		"class cut":          {block: "dial-peer voice 5 voip\n voice-class codec\n", err: `"voice-class codec"`},
		"profile cut":        {block: "dial-peer voice 5 pots\n translation-profile outgoing\n", err: `"translation-profile outgoing"`},
		"codec bytes":        {block: "dial-peer voice 5 voip\n codec g729r8 bytes 40\n", err: "more than this provider supports"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := ParseRunningConfig("dial-peer voice 55 pots\n port 1/0/0\n" + tc.block + "dial-peer hunt 0\nend\n")
			if err != nil {
				t.Fatal(err)
			}
			got, err := RunningDialPeer(cfg, 5)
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

func TestBuildDialPeerConfig(t *testing.T) {
	pots := DialPeer{Tag: 5, Kind: DialPeerPOTS, Description: "A phone", DestinationPattern: "5", Port: "1/0/0", ForwardDigits: "all", DirectInwardDial: true}
	voip := DialPeer{Tag: 6, Kind: DialPeerVoIP, DestinationPattern: "6", OutboundService: "app", SessionProtocol: "sipv2", SessionTarget: "ipv4:192.0.2.1", Codec: "g711ulaw", NoVAD: true}
	with := func(p DialPeer, f func(*DialPeer)) DialPeer { f(&p); return p }
	for name, tc := range map[string]struct {
		current *DialPeer
		desired DialPeer
		want    string
	}{
		"create pots": {nil, pots, "dial-peer voice 5 pots\ndescription A phone\ndestination-pattern 5\nport 1/0/0\nforward-digits all\ndirect-inward-dial"},
		"create voip": {nil, voip, "dial-peer voice 6 voip\nservice app out-bound\ndestination-pattern 6\nsession protocol sipv2\nsession target ipv4:192.0.2.1\ncodec g711ulaw\nno vad"},
		"codec to class": {&voip, with(voip, func(p *DialPeer) { p.Codec, p.CodecClass = "", "10" }),
			"dial-peer voice 6 voip\nno codec g711ulaw\nvoice-class codec 10"},
		"class to codec": {&DialPeer{Tag: 6, Kind: DialPeerVoIP, CodecClass: "10"}, DialPeer{Tag: 6, Kind: DialPeerVoIP, Codec: "g711ulaw"},
			"dial-peer voice 6 voip\nno voice-class codec 10\ncodec g711ulaw"},
		"profiles": {&DialPeer{Tag: 5, Kind: DialPeerPOTS, TranslationIn: "a"}, DialPeer{Tag: 5, Kind: DialPeerPOTS, TranslationOut: "b", Huntstop: true},
			"dial-peer voice 5 pots\nno translation-profile incoming a\ntranslation-profile outgoing b\nhuntstop"},
		"create bare": {nil, DialPeer{Tag: 6, Kind: DialPeerVoIP}, "dial-peer voice 6 voip"},
		"unchanged":   {&voip, voip, ""},
		"change": {&pots, with(pots, func(p *DialPeer) { p.Port, p.ForwardDigits = "1/0/1", "4" }),
			"dial-peer voice 5 pots\nport 1/0/1\nforward-digits 4"},
		"strip pots": {&pots, DialPeer{Tag: 5, Kind: DialPeerPOTS},
			"dial-peer voice 5 pots\nno description A phone\nno destination-pattern 5\nno port 1/0/0\ndefault forward-digits\nno direct-inward-dial"},
		"strip voip": {&voip, DialPeer{Tag: 6, Kind: DialPeerVoIP},
			"dial-peer voice 6 voip\nno service out-bound\nno destination-pattern 6\nno session protocol sipv2\nno session target ipv4:192.0.2.1\nno codec g711ulaw\nvad"},
	} {
		if got, err := BuildDialPeerConfig(tc.current, tc.desired); err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, tc.want)
		}
	}
	if got, err := BuildDialPeerConfig(&pots, DialPeer{Tag: 5, Kind: DialPeerVoIP}); err == nil {
		t.Errorf("a pots dial peer became voip: %q", got)
	}
}

func TestBuildDialPeerDelete(t *testing.T) {
	cfg := cme00Config(t)
	for _, tc := range []struct {
		tag  int
		kind string
		want string
	}{
		{7830, DialPeerPOTS, "no dial-peer voice 7830 pots"},
		{7830, DialPeerVoIP, ""},
		{783, DialPeerPOTS, ""},
	} {
		if got, err := BuildDialPeerDelete(cfg, tc.tag, tc.kind); err != nil || got != tc.want {
			t.Errorf("%d %s: %q, %v, want %q", tc.tag, tc.kind, got, err, tc.want)
		}
	}
}

// The config here is SYNTHETIC.
func TestDialPeerIncomingCalledNumber(t *testing.T) {
	cfg, err := ParseRunningConfig("dial-peer voice 1 voip\n incoming called-number 55[12]\n!\ndial-peer voice 2 pots\n incoming called-number .\n!\nend\n")
	if err != nil {
		t.Fatal(err)
	}
	for tag, want := range map[int]string{1: "55[12]", 2: "."} {
		p, err := RunningDialPeer(cfg, tag)
		if err != nil || p.IncomingCalledNumber != want {
			t.Fatalf("%d: %+v, %v", tag, p, err)
		}
		gone := *p
		gone.IncomingCalledNumber = ""
		out, err := BuildDialPeerConfig(p, gone)
		if line := "\nno incoming called-number " + want; err != nil || !strings.HasSuffix(out, line) {
			t.Errorf("%d: %q, %v", tag, out, err)
		}
	}
}

func TestBuildDialPeerRestrictions(t *testing.T) {
	bare := &DialPeer{Tag: 5, Kind: DialPeerPOTS}
	full := DialPeer{Tag: 5, Kind: DialPeerPOTS, AnswerAddress: "2...", CorlistIn: "in-list", CorlistOut: "out-list", IncomingService: "fail", Shutdown: true}
	for name, tc := range map[string]struct {
		current *DialPeer
		desired DialPeer
		want    string
	}{
		"set":   {bare, full, "dial-peer voice 5 pots\nservice fail\nanswer-address 2...\ncorlist incoming in-list\ncorlist outgoing out-list\nshutdown"},
		"clear": {&full, *bare, "dial-peer voice 5 pots\nno service\nno answer-address 2...\nno corlist incoming in-list\nno corlist outgoing out-list\nno shutdown"},
		"same":  {&full, full, ""},
	} {
		if got, err := BuildDialPeerConfig(tc.current, tc.desired); err != nil || got != tc.want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, tc.want)
		}
	}
}
