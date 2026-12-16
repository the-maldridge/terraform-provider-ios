package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*cemResource)(nil)
	_ resource.ResourceWithImportState = (*cemResource)(nil)
)

type cemResource struct{ cfg *Config }

type cemModel struct {
	ID                 types.String   `tfsdk:"id"`
	Interface          types.String   `tfsdk:"interface"`
	DejitterBuffer     types.Int64    `tfsdk:"dejitter_buffer"`
	PayloadCompression types.Bool     `tfsdk:"payload_compression"`
	DataProtection     types.Bool     `tfsdk:"data_protection"`
	AISOnFailure       types.Bool     `tfsdk:"ais_on_failure"`
	IdlePattern        types.String   `tfsdk:"idle_pattern"`
	Xconnect           *xconnectModel `tfsdk:"xconnect"`
}

type xconnectModel struct {
	Peer          types.String `tfsdk:"peer"`
	VCID          types.Int64  `tfsdk:"vc_id"`
	LocalIP       types.String `tfsdk:"local_ip"`
	LocalUDPPort  types.Int64  `tfsdk:"local_udp_port"`
	RemoteUDPPort types.Int64  `tfsdk:"remote_udp_port"`
}

// NewCEMInterfaceResource returns the ios_cem_interface resource.
func NewCEMInterfaceResource() resource.Resource { return &cemResource{} }

func (r *cemResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cem_interface"
}

var cemNameRe = regexp.MustCompile(`^\d+(/\d+){2}$`)

func validateCEMName(s string) error {
	if !cemNameRe.MatchString(s) {
		return fmt.Errorf("%q must be as the running config shows it after \"cem\", such as 1/0/0", s)
	}
	return nil
}

func (r *cemResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	off := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), Description: desc + " Defaults to false."}
	}
	address := []validator.String{stringFunc{desc: "must be an IPv4 address", check: validateIPv4}}
	port := []validator.Int64{between{1, 65535}}
	resp.Schema = schema.Schema{
		Description: "Manages a circuit emulation interface (`cem`), which carries the timeslots of an `ios_controller_t1` `cem_groups` entry over IP. " +
			"**A setting that is left out is removed**, and destroying the resource removes them all. The interface itself goes with its group.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "The interface.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"interface": schema.StringAttribute{
				Required:      true,
				Description:   "What follows `cem` in the running config, such as `1/0/0`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a CEM interface", check: validateCEMName}},
			},
			"dejitter_buffer":     schema.Int64Attribute{Optional: true, Description: "The buffer that evens out arrival, in milliseconds (`dejitter-buffer`). Omit it for the router's default.", Validators: []validator.Int64{positive{}}},
			"payload_compression": off("Whether idle payloads are left out (`payload-compression`)."),
			"data_protection":     off("`data-protection`."),
			"ais_on_failure":      off("Whether an alarm signal is sent towards the line when the far side is lost (`ais-on-failure`)."),
			"idle_pattern": schema.StringAttribute{
				Optional:    true,
				Description: "What an idle timeslot is filled with (`idle-pattern`), such as `0xFF`. Omit it for the router's default.",
				Validators:  []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			"xconnect": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Where the timeslots are sent, over UDP (`xconnect`). Omit it for nowhere. Changing any of it removes it and sets it anew.",
				Attributes: map[string]schema.Attribute{
					"peer":            schema.StringAttribute{Required: true, Description: "The far router's address.", Validators: address},
					"vc_id":           schema.Int64Attribute{Required: true, Description: "The number of the circuit.", Validators: []validator.Int64{notNegative{}}},
					"local_ip":        schema.StringAttribute{Required: true, Description: "The address packets are sent from (`local ip addr`).", Validators: address},
					"local_udp_port":  schema.Int64Attribute{Required: true, Description: "`local udp port`.", Validators: port},
					"remote_udp_port": schema.Int64Attribute{Required: true, Description: "`remote udp port`.", Validators: port},
				},
			},
		},
	}
}

func (r *cemResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *cemResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// converge sends desired; an interface that is not there is an error
// unless its settings are being removed.
func (r *cemResource) converge(ctx context.Context, desired client.CEM, removing bool) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "cem "+desired.Name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningCEM(cfg, desired.Name)
			switch {
			case err != nil:
				return "", err
			case current != nil:
				return client.BuildCEMConfig(*current, desired), nil
			case removing:
				return "", nil
			}
			return "", fmt.Errorf("ios: the router has no interface cem %s; a cem-group of its T1 controller makes it", desired.Name)
		})
	})
}

// write is Create and Update.
func (r *cemResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m cemModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.CEM{
		Name: m.Interface.ValueString(), DejitterBuffer: int(m.DejitterBuffer.ValueInt64()), IdlePattern: m.IdlePattern.ValueString(),
		PayloadCompression: m.PayloadCompression.ValueBool(), DataProtection: m.DataProtection.ValueBool(), AISOnFailure: m.AISOnFailure.ValueBool(),
	}
	if x := m.Xconnect; x != nil {
		desired.Xconnect = &client.Xconnect{
			Peer: x.Peer.ValueString(), VCID: int(x.VCID.ValueInt64()), LocalIP: x.LocalIP.ValueString(),
			LocalUDPPort: int(x.LocalUDPPort.ValueInt64()), RemoteUDPPort: int(x.RemoteUDPPort.ValueInt64()),
		}
	}
	if err := r.converge(ctx, desired, false); err != nil {
		diags.AddError("Error writing CEM interface", err.Error())
		return diags
	}
	m.ID = m.Interface
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *cemResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *cemResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *cemResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var c *client.CEM
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		c, err = client.RunningCEM(cfg, id.ValueString())
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading CEM interface", err.Error())
		return
	}
	if c == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := cemModel{
		ID: id, Interface: id, DejitterBuffer: types.Int64Null(), IdlePattern: stringOrNull(c.IdlePattern),
		PayloadCompression: types.BoolValue(c.PayloadCompression), DataProtection: types.BoolValue(c.DataProtection), AISOnFailure: types.BoolValue(c.AISOnFailure),
	}
	if c.DejitterBuffer != 0 {
		m.DejitterBuffer = types.Int64Value(int64(c.DejitterBuffer))
	}
	if x := c.Xconnect; x != nil {
		m.Xconnect = &xconnectModel{
			Peer: types.StringValue(x.Peer), VCID: types.Int64Value(int64(x.VCID)), LocalIP: types.StringValue(x.LocalIP),
			LocalUDPPort: types.Int64Value(int64(x.LocalUDPPort)), RemoteUDPPort: types.Int64Value(int64(x.RemoteUDPPort)),
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *cemResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.converge(ctx, client.CEM{Name: id.ValueString()}, true); err != nil {
		resp.Diagnostics.AddError("Error clearing CEM interface", err.Error())
	}
}
