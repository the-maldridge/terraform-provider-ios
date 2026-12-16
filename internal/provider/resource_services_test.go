package provider

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// emulateServices is emulateLines for settings that have one line each:
// a new one replaces the old.
func emulateServices(f *fakeRouter) {
	heads := []string{"ip source-route", "service password-encryption", "service timestamps log", "service timestamps debug", "scheduler allocate", "crypto pki token default removal timeout", "crypto pki token usbtoken0 removal timeout"}
	emulateLines(f)
	add := f.onConfig
	f.onConfig = func(input string) {
		for _, line := range strings.Split(input, "\n") {
			plain, no := strings.CutPrefix(line, "no ")
			i := slices.IndexFunc(heads, func(h string) bool { return strings.HasPrefix(plain, h) })
			lines := strings.Split(f.shows["show running-config"], "\n")
			lines = slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, heads[i]) })
			f.shows["show running-config"] = strings.Join(lines, "\n")
			if !no {
				add(line)
			}
		}
	}
}

func TestServicesResource(t *testing.T) {
	const typ = "ios_services"
	f := cme00Router(t)
	emulateServices(f)
	ts := newTestServer(t, f)
	all := map[string]any{"password_encryption": true, "ip_source_route": true, "timestamps_log": "datetime msec", "timestamps_debug": "datetime msec"}
	wantAttrs(t, "imported", ts.read(typ, "x"), map[string]any{"id": "services", "ip_source_route": true, "password_encryption": true, "timestamps_log": "datetime msec", "timestamps_debug": "datetime msec"})
	state := ts.apply(typ, nil, all)
	// Left out, every setting is removed.
	bare := ts.apply(typ, state, map[string]any{})
	wantAttrs(t, "left out", ts.refresh(typ, bare), map[string]any{"ip_source_route": false, "password_encryption": false})
	wantSent(t, f, "no service password-encryption\nno ip source-route\nno service timestamps debug\nno service timestamps log")
	state = ts.apply(typ, bare, all)
	f.config = nil
	state = ts.apply(typ, state, map[string]any{"password_encryption": false, "ip_source_route": false, "timestamps_log": "datetime msec localtime show-timezone", "timestamps_debug": "none"})
	wantSent(t, f, "no service password-encryption\nno ip source-route\nno service timestamps debug\nservice timestamps log datetime msec localtime show-timezone")
	wantAttrs(t, "changed", ts.refresh(typ, state), map[string]any{"password_encryption": false, "timestamps_log": "datetime msec localtime show-timezone", "timestamps_debug": "none"})
	state = ts.apply(typ, state, map[string]any{"password_encryption": true, "ip_source_route": true, "timestamps_log": "uptime"})
	f.config = nil
	ts.apply(typ, state, nil)
	wantSent(t, f, "no service password-encryption\nno ip source-route\nno service timestamps log")
}

func TestSchedulerResource(t *testing.T) {
	const typ = "ios_scheduler"
	f := cme00Router(t)
	emulateServices(f)
	ts := newTestServer(t, f)
	wantAttrs(t, "imported", ts.read(typ, "x"), map[string]any{"id": "scheduler", "interrupt_time": 20000, "process_time": 1000})
	state := ts.apply(typ, nil, map[string]any{"interrupt_time": 20000, "process_time": 1000})
	wantSent(t, f)
	state = ts.apply(typ, state, map[string]any{"interrupt_time": 30000, "process_time": 1000})
	ts.apply(typ, state, nil)
	wantSent(t, f, "scheduler allocate 30000 1000", "no scheduler allocate")
	if got := ts.read(typ, "x"); got != nil {
		t.Errorf("after the destroy: %v", got)
	}
	ts.apply(typ, state, nil)
	wantSent(t, f, "scheduler allocate 30000 1000", "no scheduler allocate")
}

func TestPKITokenResource(t *testing.T) {
	const typ = "ios_pki_token"
	f := cme00Router(t)
	emulateServices(f)
	ts := newTestServer(t, f)
	wantAttrs(t, "imported", ts.read(typ, "default"), map[string]any{"id": "default", "token": "default", "removal_timeout": 0})
	ts.apply(typ, nil, map[string]any{"token": "default", "removal_timeout": 0})
	wantSent(t, f)
	state := ts.apply(typ, nil, map[string]any{"token": "usbtoken0", "removal_timeout": 0})
	state = ts.apply(typ, state, map[string]any{"token": "usbtoken0", "removal_timeout": 60})
	ts.apply(typ, state, nil)
	wantSent(t, f, "crypto pki token usbtoken0 removal timeout 0", "crypto pki token usbtoken0 removal timeout 60", "no crypto pki token usbtoken0 removal timeout")
	if got := ts.read(typ, "usbtoken0"); got != nil {
		t.Errorf("after the destroy: %v", got)
	}
	wantAttrs(t, "the other one", ts.read(typ, "default"), map[string]any{"removal_timeout": 0})
}

func TestServicesValidation(t *testing.T) {
	ts := newTestServer(t, cme00Router(t))
	for _, tc := range []struct {
		typ    string
		config map[string]any
		want   string
	}{
		{"ios_services", map[string]any{"timestamps_log": "uptime", "timestamps_debug": "datetime msec year"}, ""},
		{"ios_services", map[string]any{"timestamps_log": "datetime localtime msec"}, "must be written as \"datetime msec localtime\""},
		{"ios_services", map[string]any{"timestamps_log": "datetime  msec"}, "must be written as"},
		{"ios_services", map[string]any{"timestamps_log": "uptime msec"}, "must be uptime, none"},
		{"ios_services", map[string]any{"timestamps_log": ""}, "must be uptime, none"},
		{"ios_scheduler", map[string]any{"interrupt_time": 399, "process_time": 1000}, "must be from 400 to 60000"},
		{"ios_scheduler", map[string]any{"interrupt_time": 20000, "process_time": 8001}, "must be from 100 to 8000"},
		{"ios_pki_token", map[string]any{"token": "default", "removal_timeout": 481}, "must be from 0 to 480"},
		{"ios_pki_token", map[string]any{"token": "a b", "removal_timeout": 0}, "must be the name of a token"},
	} {
		resp, err := ts.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
			TypeName: tc.typ, Config: ts.object(ts.resourceType(tc.typ), tc.config),
		})
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" {
			failOnDiags(t, tc.typ, resp.Diagnostics)
			continue
		}
		wantError(t, tc.typ, resp.Diagnostics, tc.want)
	}
}

func TestCreateCnfFiles(t *testing.T) {
	const typ, files = "ios_create_cnf_files", "telephony-service\ncreate cnf-files"
	f := cme00Router(t)
	f.reply = "Creating CNF files"
	messages, diags := newTestServer(t, f).invoke(typ, map[string]any{})
	failOnDiags(t, "invoke", diags)
	wantSent(t, f, files)
	if want := []string{"wrote the phones' configuration files; the router answered: Creating CNF files"}; !slices.Equal(messages, want) {
		t.Errorf("progress = %q, want %q", messages, want)
	}
	// Without CME it must not turn it on.
	f = &fakeRouter{shows: map[string]string{"show running-config": "hostname r\nend\n"}}
	_, diags = newTestServer(t, f).invoke(typ, map[string]any{})
	wantError(t, "no CME", diags, "no telephony-service")
	wantSent(t, f)
}
