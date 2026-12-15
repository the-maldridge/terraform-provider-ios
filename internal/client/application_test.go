package client

import (
	"reflect"
	"strings"
	"testing"
)

func TestRunningApplicationService(t *testing.T) {
	cfg := cme00Config(t)
	type spaces = map[string]map[string]string
	for name, want := range map[string]*ApplicationService{
		"coldline": {Name: "coldline", URL: "flash:/apps/coldline.tcl", Params: map[string]string{},
			Paramspaces: spaces{"english": {"index": "1", "location": "flash:/media/en/"}}},
		"911":  {Name: "911", URL: "flash:/apps/playback.tcl", Params: map[string]string{"playback-file": "flash:/media/vertical/911.au"}, Paramspaces: spaces{}},
		"frog": {Name: "frog", URL: "flash:/apps/frogtips.tcl", Params: map[string]string{}, Paramspaces: spaces{}},
		"cold": nil,
	} {
		got, err := RunningApplicationService(cfg, name)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, %v, want %+v", name, got, err, want)
		}
	}
	if got, err := RunningApplicationService(Lines{}, "frog"); err != nil || got != nil {
		t.Errorf("no application: %+v, %v", got, err)
	}
}

// Every service of cme00 can be rebuilt as it is printed.
func TestApplicationServicesRoundTrip(t *testing.T) {
	cfg := cme00Config(t)
	app, err := cfg.One("application")
	if err != nil || app == nil || len(app.Children) != 6 {
		t.Fatalf("application = %+v, %v, want 6 services", app, err)
	}
	for _, b := range app.Children {
		s, err := RunningApplicationService(cfg, b.Fields()[1])
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"application", b.Text}
		for _, l := range b.Children {
			want = append(want, l.Text)
		}
		if got := BuildApplicationServiceConfig(nil, *s); got != strings.Join(want, "\n") {
			t.Errorf("%s: would send %q, want %q", s.Name, got, want)
		}
		if got := BuildApplicationServiceConfig(s, *s); got != "" {
			t.Errorf("%s: unchanged, but would send %q", s.Name, got)
		}
	}
}

// The configs here are SYNTHETIC.
func TestRunningApplicationServiceHalfRead(t *testing.T) {
	for _, block := range []string{
		"applic\n",
		"application\n serv\n",
		"application\n service\n",
		"application\n service a\n",
		"application\n service a flash:/a.tcl more\n",
		"application\n service a flash:/a.tcl\n  para\n",
		"application\n service a flash:/a.tcl\n  param x\n",
		"application\n service a flash:/a.tcl\n  paramspace en index\n",
		"application\n service a flash:/a.tcl\n  param x 1\n  param x 2\n",
	} {
		cfg, err := ParseRunningConfig(block + "end\n")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := RunningApplicationService(cfg, "a"); err == nil || !strings.Contains(err.Error(), "cannot parse") {
			t.Errorf("%q: got %+v, %v", block, got, err)
		}
	}
}

func TestBuildApplicationServiceConfig(t *testing.T) {
	full := ApplicationService{Name: "menu", URL: "flash:/a.tcl", Params: map[string]string{"file": "a b", "pin": "1"},
		Paramspaces: map[string]map[string]string{"english": {"index": "1", "location": "flash:/en/"}}}
	for name, tc := range map[string]struct {
		current *ApplicationService
		desired ApplicationService
		want    string
	}{
		"create bare": {nil, ApplicationService{Name: "menu", URL: "flash:/a.tcl"}, "application\nservice menu flash:/a.tcl"},
		"create":      {nil, full, "application\nservice menu flash:/a.tcl\nparam file a b\nparam pin 1\nparamspace english index 1\nparamspace english location flash:/en/"},
		"url only": {&full, ApplicationService{Name: "menu", URL: "flash:/b.tcl", Params: full.Params, Paramspaces: full.Paramspaces},
			"application\nno service menu flash:/a.tcl\nservice menu flash:/b.tcl\nparam file a b\nparam pin 1\nparamspace english index 1\nparamspace english location flash:/en/"},
		"change": {&full, ApplicationService{Name: "menu", URL: "flash:/a.tcl", Params: map[string]string{"file": "c"},
			Paramspaces: map[string]map[string]string{"english": {"index": "2", "location": "flash:/en/"}}},
			"application\nservice menu\nno param pin 1\nparam file c\nparamspace english index 2"},
		"strip": {&full, ApplicationService{Name: "menu", URL: "flash:/a.tcl"},
			"application\nservice menu\nno param file a b\nno param pin 1\nno paramspace english index 1\nno paramspace english location flash:/en/"},
	} {
		if got := BuildApplicationServiceConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	cfg := cme00Config(t)
	for name, want := range map[string]string{"frog": "application\nno service frog flash:/apps/frogtips.tcl", "toad": ""} {
		if got, err := BuildApplicationServiceDelete(cfg, name); err != nil || got != want {
			t.Errorf("delete %s: %q, %v, want %q", name, got, err, want)
		}
	}
}
