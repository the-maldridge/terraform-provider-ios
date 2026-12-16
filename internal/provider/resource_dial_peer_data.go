package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*dialPeerDataResource)(nil)
	_ resource.ResourceWithImportState = (*dialPeerDataResource)(nil)
)

type dialPeerDataResource struct{ cfg *Config }

type dialPeerDataModel struct {
	ID             types.String `tfsdk:"id"`
	Tag            types.Int64  `tfsdk:"tag"`
	Description    types.String `tfsdk:"description"`
	IncomingCalled types.String `tfsdk:"incoming_called_number"`
	Huntstop       types.Bool   `tfsdk:"huntstop"`
}

// NewDialPeerDataResource returns the ios_dial_peer_data resource.
func NewDialPeerDataResource() resource.Resource { return &dialPeerDataResource{} }

func (r *dialPeerDataResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dial_peer_data"
}

func (r *dialPeerDataResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	all := dialPeerAttributes()
	attrs := map[string]schema.Attribute{}
	for _, name := range []string{"id", "tag", "description", "incoming_called_number", "huntstop"} {
		attrs[name] = all[name]
	}
	resp.Schema = schema.Schema{
		Description: "Manages a data dial peer (`dial-peer data N pots`), which takes data calls such as PPP and V.120 by the number called.",
		Attributes:  attrs,
	}
}

func (r *dialPeerDataResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *dialPeerDataResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *dialPeerDataResource) converge(ctx context.Context, tag int, build func(*client.DataDialPeer) string) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, fmt.Sprintf("dial-peer data %d", tag), func(cfg client.Lines) (string, error) {
			current, err := client.RunningDataDialPeer(cfg, tag)
			if err != nil {
				return "", err
			}
			return build(current), nil
		})
	})
}

// write is Create and Update.
func (r *dialPeerDataResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m dialPeerDataModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.DataDialPeer{
		Tag: int(m.Tag.ValueInt64()), Description: m.Description.ValueString(),
		IncomingCalledNumber: m.IncomingCalled.ValueString(), Huntstop: m.Huntstop.ValueBool(),
	}
	err := r.converge(ctx, desired.Tag, func(current *client.DataDialPeer) string { return client.BuildDataDialPeerConfig(current, desired) })
	if err != nil {
		diags.AddError("Error writing dial peer", err.Error())
		return diags
	}
	m.ID = dialPeerID(desired.Tag)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *dialPeerDataResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dialPeerDataResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dialPeerDataResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tag, err := tagFromID(id)
	var p *client.DataDialPeer
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			p, err = client.RunningDataDialPeer(cfg, tag)
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading dial peer", err.Error())
		return
	}
	if p == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &dialPeerDataModel{
		ID: dialPeerID(p.Tag), Tag: types.Int64Value(int64(p.Tag)), Description: stringOrNull(p.Description),
		IncomingCalled: stringOrNull(p.IncomingCalledNumber), Huntstop: types.BoolValue(p.Huntstop),
	})...)
}

func (r *dialPeerDataResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tag, err := tagFromID(id)
	if err == nil {
		err = r.converge(ctx, tag, client.BuildDataDialPeerDelete)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing dial peer", err.Error())
	}
}
