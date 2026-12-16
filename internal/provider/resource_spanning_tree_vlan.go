package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*spanningTreeVLANResource)(nil)
	_ resource.ResourceWithImportState = (*spanningTreeVLANResource)(nil)
)

type spanningTreeVLANResource struct {
	cfg *Config
}

type spanningTreeVLANModel struct {
	ID       types.String `tfsdk:"id"`
	VLAN     types.Int64  `tfsdk:"vlan"`
	Priority types.Int64  `tfsdk:"priority"`
}

// NewSpanningTreeVLANResource returns the ios_spanning_tree_vlan resource.
func NewSpanningTreeVLANResource() resource.Resource {
	return &spanningTreeVLANResource{}
}

func (r *spanningTreeVLANResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_spanning_tree_vlan"
}

func (r *spanningTreeVLANResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the spanning tree priority of a VLAN (`spanning-tree vlan N priority`). " +
			"Destroying it returns the VLAN to the default. The priority decides which switch is the root, so a change can interrupt traffic.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The VLAN.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"vlan": schema.Int64Attribute{
				Required:      true,
				Description:   "The VLAN, from 1 to 4094. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:    []validator.Int64{between{1, 4094}},
			},
			"priority": schema.Int64Attribute{
				Required:    true,
				Description: "The priority, a multiple of 4096 up to 61440; the lowest wins. Not 32768, the default: do without the resource for that.",
				Validators:  []validator.Int64{bridgePriority{}},
			},
		},
	}
}

// bridgePriority checks a priority that the router would show.
type bridgePriority struct{}

func (bridgePriority) Description(context.Context) string {
	return "a multiple of 4096 up to 61440, other than 32768"
}

func (v bridgePriority) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v bridgePriority) ValidateInt64(ctx context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if n := req.ConfigValue.ValueInt64(); n < 0 || n > 61440 || n%4096 != 0 || n == client.DefaultBridgePriority {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s must be %s (got %d)", req.Path, v.Description(ctx), n))
	}
}

func (r *spanningTreeVLANResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *spanningTreeVLANResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *spanningTreeVLANResource) set(ctx context.Context, vlan, priority int) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the spanning tree of VLAN "+strconv.Itoa(vlan), func(cfg client.Lines) (string, error) {
			current, err := client.RunningBridgePriority(cfg, vlan)
			if err != nil {
				return "", err
			}
			return client.BuildBridgePriorityConfig(vlan, current, priority), nil
		})
	})
}

// write is Create and Update.
func (r *spanningTreeVLANResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m spanningTreeVLANModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	if err := r.set(ctx, int(m.VLAN.ValueInt64()), int(m.Priority.ValueInt64())); err != nil {
		diags.AddError("Error writing spanning tree priority", err.Error())
		return diags
	}
	m.ID = types.StringValue(strconv.FormatInt(m.VLAN.ValueInt64(), 10))
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *spanningTreeVLANResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *spanningTreeVLANResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func vlanFromID(id types.String) (int, error) {
	n, err := strconv.Atoi(id.ValueString())
	if err != nil || n < 1 || n > 4094 {
		return 0, fmt.Errorf("ios: id %q is not a VLAN", id.ValueString())
	}
	return n, nil
}

func (r *spanningTreeVLANResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	priority := client.DefaultBridgePriority
	vlan, err := vlanFromID(id)
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			priority, err = client.RunningBridgePriority(cfg, vlan)
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading spanning tree priority", err.Error())
		return
	}
	if priority == client.DefaultBridgePriority {
		resp.State.RemoveResource(ctx)
		return
	}
	m := spanningTreeVLANModel{ID: id, VLAN: types.Int64Value(int64(vlan)), Priority: types.Int64Value(int64(priority))}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *spanningTreeVLANResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vlan, err := vlanFromID(id)
	if err == nil {
		err = r.set(ctx, vlan, client.DefaultBridgePriority)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing spanning tree priority", err.Error())
	}
}
