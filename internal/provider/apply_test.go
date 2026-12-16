package provider

import (
	"context"
	"maps"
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
	return newTestServerAs(t, f, map[string]string{"host": "fake", "username": "u", "password": "p"})
}

// newTestServerAs is newTestServer with a provider configuration.
func newTestServerAs(t *testing.T, f *fakeRouter, config map[string]string) *testServer {
	t.Helper()
	// Close the session after each operation so tests do not leave idle
	// timers running.
	config["session_idle_timeout"] = "0s"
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
		Config: dynamicValue(t, schemas.Provider.ValueType(), config),
	})
	if err != nil {
		t.Fatal(err)
	}
	failOnDiags(t, "ConfigureProvider", resp.Diagnostics)
	return &testServer{t: t, server: server, schemas: schemas}
}

// cme00Router is a fake router serving cme00's running config.
func cme00Router(t *testing.T) *fakeRouter {
	t.Helper()
	return &fakeRouter{shows: map[string]string{"show running-config": cme00Output(t, "running_config.cfg")}}
}

func (ts *testServer) resourceType(typ string) tftypes.Object {
	ts.t.Helper()
	s, ok := ts.schemas.ResourceSchemas[typ]
	if !ok {
		ts.t.Fatalf("unknown resource type %s", typ)
	}
	return s.ValueType().(tftypes.Object)
}

// object builds an object of typ from plain Go values; attributes vals
// leaves out are null. A nil vals is a null object: no resource.
func (ts *testServer) object(typ tftypes.Object, vals map[string]any) *tfprotov6.DynamicValue {
	ts.t.Helper()
	v := tftypes.NewValue(typ, nil)
	if vals != nil {
		all := make(map[string]tftypes.Value, len(typ.AttributeTypes))
		for name, at := range typ.AttributeTypes {
			all[name] = tftypes.NewValue(at, vals[name])
		}
		v = tftypes.NewValue(typ, all)
	}
	dv, err := tfprotov6.NewDynamicValue(typ, v)
	if err != nil {
		ts.t.Fatal(err)
	}
	return &dv
}

// tryApply plans config (nil: destroy) against prior (nil: create) and
// applies the plan, as Terraform does, checking that every value the
// plan knew comes back unchanged. It returns the new state, nil for
// none, and the diagnostics of the step that failed.
func (ts *testServer) tryApply(typ string, prior *tfprotov6.DynamicValue, config map[string]any) (*tfprotov6.DynamicValue, []*tfprotov6.Diagnostic) {
	ts.t.Helper()
	ctx, ot := context.Background(), ts.resourceType(typ)
	if prior == nil {
		prior = ts.object(ot, nil)
	}
	cfg := ts.object(ot, config)
	pr, err := ts.server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: typ, PriorState: prior, ProposedNewState: cfg, Config: cfg,
	})
	if err != nil {
		ts.t.Fatal(err)
	}
	failOnDiags(ts.t, "plan "+typ, pr.Diagnostics)
	ar, err := ts.server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
		TypeName: typ, PriorState: prior, PlannedState: pr.PlannedState, Config: cfg,
	})
	if err != nil {
		ts.t.Fatal(err)
	}
	for _, d := range ar.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			return ar.NewState, ar.Diagnostics
		}
	}
	planned, got := ts.attrs(ot, pr.PlannedState), ts.attrs(ot, ar.NewState)
	for name, pv := range planned {
		if pv.IsFullyKnown() && !pv.Equal(got[name]) {
			ts.t.Fatalf("%s: inconsistent result after apply: %s was planned as %v, applied as %v", typ, name, pv, got[name])
		}
	}
	return ar.NewState, ar.Diagnostics
}

// apply is tryApply for a change that must succeed.
func (ts *testServer) apply(typ string, prior *tfprotov6.DynamicValue, config map[string]any) *tfprotov6.DynamicValue {
	ts.t.Helper()
	state, diags := ts.tryApply(typ, prior, config)
	failOnDiags(ts.t, "apply "+typ, diags)
	return state
}

// tryRead refreshes a state that holds only id, as an import leaves it.
// The attributes are nil when the resource is gone.
func (ts *testServer) tryRead(typ, id string) (map[string]tftypes.Value, []*tfprotov6.Diagnostic) {
	ts.t.Helper()
	ot := ts.resourceType(typ)
	resp, err := ts.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{
		TypeName: typ, CurrentState: ts.object(ot, map[string]any{"id": id}),
	})
	if err != nil {
		ts.t.Fatal(err)
	}
	return ts.attrs(ot, resp.NewState), resp.Diagnostics
}

// refresh reads a whole state again, as a plan does.
func (ts *testServer) refresh(typ string, state *tfprotov6.DynamicValue) map[string]tftypes.Value {
	ts.t.Helper()
	resp, err := ts.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: typ, CurrentState: state})
	if err != nil {
		ts.t.Fatal(err)
	}
	failOnDiags(ts.t, "refresh "+typ, resp.Diagnostics)
	return ts.attrs(ts.resourceType(typ), resp.NewState)
}

// read is tryRead for a refresh that must succeed.
func (ts *testServer) read(typ, id string) map[string]tftypes.Value {
	ts.t.Helper()
	got, diags := ts.tryRead(typ, id)
	failOnDiags(ts.t, "read "+typ, diags)
	return got
}

// attrs decodes a state; nil means there is none.
func (ts *testServer) attrs(typ tftypes.Type, dv *tfprotov6.DynamicValue) map[string]tftypes.Value {
	ts.t.Helper()
	if dv == nil {
		return nil
	}
	v, err := dv.Unmarshal(typ)
	if err != nil {
		ts.t.Fatal(err)
	}
	if v.IsNull() {
		return nil
	}
	return asObject(ts.t, v)
}

// overlaid is base with the settings of changes; a nil one is left out.
func overlaid(base, changes map[string]any) map[string]any {
	out := maps.Clone(base)
	for k, v := range changes {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}
