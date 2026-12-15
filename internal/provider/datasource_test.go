package provider

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// cme00Output is a recorded command output of cme00.
func cme00Output(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "ios_cme00", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// testServer is the provider behind its protocol, talking to a
// fakeRouter.
type testServer struct {
	t       *testing.T
	server  tfprotov6.ProviderServer
	schemas *tfprotov6.GetProviderSchemaResponse
}

func newTestServer(t *testing.T, f *fakeRouter) *testServer {
	t.Helper()
	ctx := context.Background()
	server, err := providerserver.NewProtocol6WithError(&iosProvider{version: "test", dial: f.dial})()
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{
		Config: dynamicValue(t, schemas.Provider.ValueType(), map[string]string{
			"host": "fake", "username": "u", "password": "p",
			// Close the session after each operation so tests do not
			// leave idle timers running.
			"session_idle_timeout": "0s",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	failOnDiags(t, "ConfigureProvider", resp.Diagnostics)
	return &testServer{t: t, server: server, schemas: schemas}
}

// tryReadDataSource reads a data source that takes no arguments.
func (ts *testServer) tryReadDataSource(typ string) (tftypes.Value, []*tfprotov6.Diagnostic) {
	ts.t.Helper()
	s, ok := ts.schemas.DataSourceSchemas[typ]
	if !ok {
		ts.t.Fatalf("unknown data source %s", typ)
	}
	ot := s.ValueType()
	resp, err := ts.server.ReadDataSource(context.Background(), &tfprotov6.ReadDataSourceRequest{
		TypeName: typ, Config: dynamicValue(ts.t, ot, nil),
	})
	if err != nil {
		ts.t.Fatal(err)
	}
	if resp.State == nil {
		return tftypes.Value{}, resp.Diagnostics
	}
	v, err := resp.State.Unmarshal(ot)
	if err != nil {
		ts.t.Fatal(err)
	}
	return v, resp.Diagnostics
}

func (ts *testServer) readDataSource(typ string) map[string]tftypes.Value {
	ts.t.Helper()
	v, diags := ts.tryReadDataSource(typ)
	failOnDiags(ts.t, "ReadDataSource "+typ, diags)
	return asObject(ts.t, v)
}

func asObject(t *testing.T, v tftypes.Value) map[string]tftypes.Value {
	t.Helper()
	var m map[string]tftypes.Value
	if err := v.As(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

// wantAttrs compares attributes of an object; nil wants null.
func wantAttrs(t *testing.T, what string, got map[string]tftypes.Value, want map[string]any) {
	t.Helper()
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("%s has no %s", what, name)
			continue
		}
		if wv := tftypes.NewValue(g.Type(), w); !g.Equal(wv) {
			t.Errorf("%s: %s = %s, want %s", what, name, g, wv)
		}
	}
}

func TestVersionDataSource(t *testing.T) {
	out := cme00Output(t, "show_version.txt")
	ts := newTestServer(t, &fakeRouter{shows: map[string]string{"show version": out}})
	wantAttrs(t, "ios_version", ts.readDataSource("ios_version"), map[string]any{
		"id": "15.1(4)M12a", "version": "15.1(4)M12a", "model": "CISCO2811", "serial": "FTX0000A005",
		"config_register": "0x3922", "uptime": "31 minutes", "restarted_at": "02:25:59 UTC Tue Dec 15 2026",
	})

	ts = newTestServer(t, &fakeRouter{shows: map[string]string{"show version": "Cisco IOS Software, X (Y-M), Version 12.4(1), RELEASE\n"}})
	wantAttrs(t, "sparse ios_version", ts.readDataSource("ios_version"), map[string]any{
		"version": "12.4(1)", "image": "Y-M", "model": nil, "restarted_at": nil,
	})

	ts = newTestServer(t, &fakeRouter{shows: map[string]string{"show version": "nonsense"}})
	if _, diags := ts.tryReadDataSource("ios_version"); len(diags) == 0 {
		t.Error("unreadable output gave no error")
	}
}
