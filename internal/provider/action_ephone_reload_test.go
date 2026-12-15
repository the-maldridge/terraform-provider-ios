package provider

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// invoke validates and runs an action as Terraform does, and returns
// its progress messages and diagnostics.
func (ts *testServer) invoke(typ string, config map[string]any) ([]string, []*tfprotov6.Diagnostic) {
	ts.t.Helper()
	ctx := context.Background()
	server, ok := ts.server.(tfprotov6.ProviderServerWithActions)
	if !ok {
		ts.t.Fatal("the provider server has no actions")
	}
	s, ok := ts.schemas.ActionSchemas[typ]
	if !ok {
		ts.t.Fatalf("unknown action %s", typ)
	}
	dv := ts.object(s.Schema.ValueType().(tftypes.Object), config)
	v, err := server.ValidateActionConfig(ctx, &tfprotov6.ValidateActionConfigRequest{ActionType: typ, Config: dv})
	if err != nil {
		ts.t.Fatal(err)
	}
	if len(v.Diagnostics) > 0 {
		return nil, v.Diagnostics
	}
	stream, err := server.InvokeAction(ctx, &tfprotov6.InvokeActionRequest{ActionType: typ, Config: dv})
	if err != nil {
		ts.t.Fatal(err)
	}
	var (
		messages []string
		diags    []*tfprotov6.Diagnostic
	)
	for e := range stream.Events {
		switch e := e.Type.(type) {
		case tfprotov6.ProgressInvokeActionEventType:
			messages = append(messages, e.Message)
		case tfprotov6.CompletedInvokeActionEventType:
			diags = e.Diagnostics
		}
	}
	return messages, diags
}

func intSet(ns ...int) []tftypes.Value {
	vals := []tftypes.Value{}
	for _, n := range ns {
		vals = append(vals, tftypes.NewValue(tftypes.Number, n))
	}
	return vals
}

func TestEphoneReload(t *testing.T) {
	const files = "telephony-service\ncreate cnf-files"
	everyone := []string{files}
	for _, tag := range strings.Fields("1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 19") {
		everyone = append(everyone, "ephone "+tag+"\nreset")
	}
	for name, tc := range map[string]struct {
		config map[string]any
		want   []string
		err    string
	}{
		"default":          {config: map[string]any{"ephones": intSet(11, 7)}, want: []string{files, "ephone 7\nrestart", "ephone 11\nrestart"}},
		"reset, old files": {config: map[string]any{"ephones": intSet(7), "mode": "reset", "create_cnf_files": false}, want: []string{"ephone 7\nreset"}},
		"all":              {config: map[string]any{"all": true, "mode": "reset"}, want: everyone},
		"missing phone":    {config: map[string]any{"ephones": intSet(7, 18, 20)}, err: "no such ephone: 18, 20"},
		"nothing named":    {config: map[string]any{}, err: "set ephones"},
		"all false":        {config: map[string]any{"all": false}, err: "set ephones"},
		"empty":            {config: map[string]any{"ephones": intSet()}, err: "must not be empty"},
		"both":             {config: map[string]any{"ephones": intSet(7), "all": true}, err: "not both"},
		"bad mode":         {config: map[string]any{"ephones": intSet(7), "mode": "reload"}, err: "must be restart or reset"},
	} {
		t.Run(name, func(t *testing.T) {
			f := cme00Router(t)
			messages, diags := newTestServer(t, f).invoke("ios_ephone_reload", tc.config)
			if !slices.Equal(f.config, tc.want) {
				t.Errorf("sent %q, want %q", f.config, tc.want)
			}
			if tc.err != "" {
				wantError(t, name, diags, tc.err)
				return
			}
			failOnDiags(t, name, diags)
			if len(messages) != len(tc.want) {
				t.Errorf("progress = %q, want one for each of %q", messages, tc.want)
			}
		})
	}
}

func TestEphoneReloadAnswers(t *testing.T) {
	f := cme00Router(t)
	f.reply = "phone is busy"
	messages, diags := newTestServer(t, f).invoke("ios_ephone_reload", map[string]any{"ephones": intSet(7), "create_cnf_files": false})
	failOnDiags(t, "invoke", diags)
	if want := []string{"sent restart to ephone 7; the router answered: phone is busy"}; !slices.Equal(messages, want) {
		t.Errorf("progress = %q, want %q", messages, want)
	}

	// The first failure stops it, and says how far it got.
	f = cme00Router(t)
	f.onConfigErr = func(input string) error {
		if strings.HasPrefix(input, "ephone 11") {
			return errors.New("connection lost")
		}
		return nil
	}
	_, diags = newTestServer(t, f).invoke("ios_ephone_reload", map[string]any{"ephones": intSet(7, 11, 12)})
	wantError(t, "failure", diags, "ephone 11, after 1 of 3 phones: connection lost")
	if n := len(f.config); n != 3 {
		t.Errorf("sent %q after the failure", f.config)
	}
}
