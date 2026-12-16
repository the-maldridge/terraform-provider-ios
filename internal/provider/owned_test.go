package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// replan plans config over state, as the next run does, and reports the
// attributes it would change.
func (ts *testServer) replan(typ string, state *tfprotov6.DynamicValue, config map[string]any) []string {
	ts.t.Helper()
	ot := ts.resourceType(typ)
	// Terraform proposes the prior value of a computed attribute that the
	// configuration leaves out.
	proposed := ts.attrs(ot, state)
	cfg := ts.attrs(ot, ts.object(ot, config))
	for name, v := range cfg {
		if !v.IsNull() {
			proposed[name] = v
		}
	}
	value, err := tfprotov6.NewDynamicValue(ot, tftypes.NewValue(ot, proposed))
	if err != nil {
		ts.t.Fatal(err)
	}
	resp, err := ts.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: typ, PriorState: state, ProposedNewState: &value, Config: ts.object(ot, config),
	})
	if err != nil {
		ts.t.Fatal(err)
	}
	failOnDiags(ts.t, "replan "+typ, resp.Diagnostics)
	was, planned := ts.attrs(ot, state), ts.attrs(ot, resp.PlannedState)
	var changed []string
	for name, v := range planned {
		if !v.Equal(was[name]) {
			changed = append(changed, name)
		}
	}
	return changed
}

// A setting that hardware does not have is not planned into being.
func TestOmittedSettingsSettle(t *testing.T) {
	f, ts, _ := routingRouter(t)
	config := map[string]any{"interface": "Loopback7"}
	state := ts.apply("ios_interface", nil, config)
	wantAttrs(t, "loopback", ts.attrs(ts.resourceType("ios_interface"), state), map[string]any{"duplex": nil, "speed": nil, "ipv4_address": "none", "shutdown": false})
	if got := ts.replan("ios_interface", state, config); len(got) > 0 {
		t.Errorf("a loopback plans changes to %v", got)
	}
	_ = f

	g := cme00Router(t)
	emulateBlocks(g, "line")
	line := accessServer(t, g, nil)
	vty := map[string]any{"line": "vty 0 4", "privilege_level": 15, "transport_input": words("ssh")}
	state = line.apply("ios_line", nil, vty)
	if got := line.replan("ios_line", state, vty); len(got) > 0 {
		t.Errorf("a virtual terminal plans changes to %v", got)
	}
}

// A line removed one time is not sent again, though the router shows a
// default of its own for it.
func TestRemoveOnce(t *testing.T) {
	changes := []string{"telephony-service\nno time-zone\nmax-dn 2", "telephony-service\nno time-zone"}
	build := removeOnce(func(client.Lines) (string, error) {
		next := changes[0]
		changes = changes[1:]
		return next, nil
	}, "no time-zone")
	for _, want := range []string{"telephony-service\nno time-zone\nmax-dn 2", ""} {
		if got, err := build(nil); err != nil || got != want {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
}
