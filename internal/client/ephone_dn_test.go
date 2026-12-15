package client

import (
	"strings"
	"testing"
)

func TestRunningEphoneDN(t *testing.T) {
	cfg := cme00Config(t)
	for tag, want := range map[int]*EphoneDN{
		1:  {Tag: 1, Number: "7800", header: "ephone-dn 1"},
		11: {Tag: 11, Number: "7810", Name: "maldridge", header: "ephone-dn 11"},
		19: {Tag: 19, Number: "7820", header: "ephone-dn 19"},
		18: nil,
	} {
		got, err := RunningEphoneDN(cfg, tag)
		if err != nil {
			t.Errorf("%d: %v", tag, err)
			continue
		}
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%d: got %+v, want %+v", tag, got, want)
		}
	}
}

// The configs here are SYNTHETIC.
func TestRunningEphoneDNForms(t *testing.T) {
	for name, tc := range map[string]struct {
		block string
		want  EphoneDN
		err   string
	}{
		"dual-line, spaces in the name, other settings": {
			block: "ephone-dn  5  dual-line\n number 7804\n label Front\n name Front  Desk\n call-forward busy 7900\n",
			want:  EphoneDN{Tag: 5, Number: "7804", Label: "Front", Name: "Front  Desk", header: "ephone-dn 5 dual-line"},
		},
		"empty":          {block: "ephone-dn  5\n", want: EphoneDN{Tag: 5, header: "ephone-dn 5"}},
		"number cut":     {block: "ephone-dn  5\n num\n", err: `"num"`},
		"number missing": {block: "ephone-dn  5\n number\n", err: `"number"`},
		"name missing":   {block: "ephone-dn  5\n number 7804\n name\n", err: `"name"`},
		"label missing":  {block: "ephone-dn  5\n number 7804\n label\n", err: `"label"`},
		"secondary":      {block: "ephone-dn  5\n number 7804 secondary 7904\n", err: "only a plain number"},
		"header cut":     {block: "ephone-d\n", err: `"ephone-d"`},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := ParseRunningConfig("ephone-dn  50\n number 7850\n" + tc.block + "end\n")
			if err != nil {
				t.Fatal(err)
			}
			got, err := RunningEphoneDN(cfg, 5)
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

func TestBuildEphoneDNConfig(t *testing.T) {
	plain := &EphoneDN{Tag: 5, Number: "7804", Name: "Front", header: "ephone-dn 5"}
	dual := &EphoneDN{Tag: 5, Number: "7804", header: "ephone-dn 5 dual-line"}
	for name, tc := range map[string]struct {
		current *EphoneDN
		desired EphoneDN
		want    string
	}{
		"create":            {nil, EphoneDN{Tag: 5, Number: "7804", Name: "Front Desk"}, "ephone-dn 5\nnumber 7804\nname Front Desk"},
		"create, no name":   {nil, EphoneDN{Tag: 5, Number: "7804"}, "ephone-dn 5\nnumber 7804"},
		"unchanged":         {plain, EphoneDN{Tag: 5, Number: "7804", Name: "Front"}, ""},
		"renumber":          {plain, EphoneDN{Tag: 5, Number: "7805", Name: "Front"}, "ephone-dn 5\nnumber 7805"},
		"rename":            {plain, EphoneDN{Tag: 5, Number: "7804", Name: "Back"}, "ephone-dn 5\nname Back"},
		"remove the name":   {plain, EphoneDN{Tag: 5, Number: "7804"}, "ephone-dn 5\nno name"},
		"keeps the mode":    {dual, EphoneDN{Tag: 5, Number: "7805"}, "ephone-dn 5 dual-line\nnumber 7805"},
		"mode, no change":   {dual, EphoneDN{Tag: 5, Number: "7804"}, ""},
		"label":             {plain, EphoneDN{Tag: 5, Number: "7804", Label: "Front Desk", Name: "Front"}, "ephone-dn 5\nlabel Front Desk"},
		"remove the label":  {&EphoneDN{Tag: 5, Number: "7804", Label: "x"}, EphoneDN{Tag: 5, Number: "7804"}, "ephone-dn 5\nno label"},
		"remove the number": {plain, EphoneDN{Tag: 5, Name: "Front"}, "ephone-dn 5\nno number"},
	} {
		if got := BuildEphoneDNConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
