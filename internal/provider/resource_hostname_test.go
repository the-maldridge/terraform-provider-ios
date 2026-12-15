package provider

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func TestValidateHostname(t *testing.T) {
	for _, ok := range []string{"cme00", "a", "core-rtr-01", "Router", strings.Repeat("a", 63)} {
		if err := validateHostname(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "1rtr", "-rtr", "rtr-", "rtr_1", "rtr.example", "rtr 1", "rtr(1)", "rtr\nend", strings.Repeat("a", 64)} {
		if validateHostname(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

var hostnameLine = regexp.MustCompile(`(?m)^hostname .*$`)

// emulateHostname makes f rename itself as IOS does.
func emulateHostname(f *fakeRouter) {
	f.onConfig = func(input string) {
		name := strings.TrimPrefix(input, "hostname ")
		if input == "no hostname" {
			name = "Router"
		}
		f.shows["show running-config"] = hostnameLine.ReplaceAllString(f.shows["show running-config"], "hostname "+name)
	}
}

func TestHostnameResource(t *testing.T) {
	const typ = "ios_hostname"
	f := cme00Router(t)
	emulateHostname(f)
	ts := newTestServer(t, f)

	wantAttrs(t, "imported", ts.read(typ, "anything"), map[string]any{"id": "cme00", "hostname": "cme00"})

	// Adopting the name the router has sends nothing.
	state := ts.apply(typ, nil, map[string]any{"hostname": "cme00"})
	if len(f.config) != 0 {
		t.Errorf("create with the current name sent %q", f.config)
	}
	state = ts.apply(typ, state, map[string]any{"hostname": "cme01"})
	wantAttrs(t, "renamed", ts.attrs(ts.resourceType(typ), state), map[string]any{"id": "cme01", "hostname": "cme01"})
	wantAttrs(t, "refreshed", ts.read(typ, "cme01"), map[string]any{"id": "cme01", "hostname": "cme01"})

	ts.apply(typ, state, nil)
	// Destroying again finds the default name and sends nothing.
	ts.apply(typ, state, nil)
	if want := []string{"hostname cme01", "no hostname"}; !slices.Equal(f.config, want) {
		t.Errorf("sent %q, want %q", f.config, want)
	}
}

// A router that takes the command but keeps its name fails the apply.
func TestHostnameResourceNotApplied(t *testing.T) {
	ts := newTestServer(t, cme00Router(t))
	prior := ts.apply("ios_hostname", nil, map[string]any{"hostname": "cme00"})
	for name, config := range map[string]map[string]any{"rename": {"hostname": "cme01"}, "destroy": nil} {
		_, diags := ts.tryApply("ios_hostname", prior, config)
		wantError(t, name, diags, "did not take the change to the hostname")
	}
}

func TestHostnameResourceReadMissing(t *testing.T) {
	f := cme00Router(t)
	full := f.shows["show running-config"]
	f.shows["show running-config"] = hostnameLine.ReplaceAllString(full, "!")
	if got := newTestServer(t, f).read("ios_hostname", "cme00"); got != nil {
		t.Errorf("state = %v, want the resource removed", got)
	}
	// Output cut short must not read as a missing hostname.
	f.shows["show running-config"] = full[:strings.Index(full, "hostname")]
	_, diags := newTestServer(t, f).tryRead("ios_hostname", "cme00")
	wantError(t, "cut short", diags, `stops before its "end"`)
}

// wantError checks diags has an error with text in its detail.
func wantError(t *testing.T, what string, diags []*tfprotov6.Diagnostic, text string) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError && strings.Contains(d.Detail, text) {
			return
		}
	}
	t.Errorf("%s: diagnostics %v, want an error with %q", what, diags, text)
}
