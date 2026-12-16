package provider

import (
	"context"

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
	_ resource.ResourceWithConfigure   = (*natSourceResource)(nil)
	_ resource.ResourceWithImportState = (*natSourceResource)(nil)
)

type natSourceResource struct {
	cfg *Config
}

type natSourceModel struct {
	ID         types.String `tfsdk:"id"`
	AccessList types.String `tfsdk:"access_list"`
	Interface  types.String `tfsdk:"interface"`
	Overload   types.Bool   `tfsdk:"overload"`
}

// NewNATSourceResource returns the ios_nat_inside_source resource.
func NewNATSourceResource() resource.Resource {
	return &natSourceResource{}
}

func (r *natSourceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_nat_inside_source"
}

func (r *natSourceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a source NAT rule to the address of an interface (`ip nat inside source list N interface X`). " +
			"The interfaces also need the `nat` of `ios_interface`. Static rules and pools are not supported.\n\n" +
			"**Changing or destroying a rule in use drops its translations**, and so the connections through it, " +
			"which cuts the provider off if it reaches the router that way.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The access list.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"access_list": schema.StringAttribute{
				Required:      true,
				Description:   "The access list of the hosts to translate, the `name` of an `ios_access_list`. Changing it replaces the rule.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a list name or number", check: validateAccessListName}},
			},
			"interface": schema.StringAttribute{
				Required:    true,
				Description: "The full name of the interface whose address the hosts share.",
				Validators:  []validator.String{stringFunc{desc: "must be the full name of an interface", check: validateInterface}},
			},
			"overload": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether many hosts share the address, told apart by port (`overload`). Defaults to false.",
			},
		},
	}
}

func (r *natSourceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *natSourceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// write is Create and Update.
func (r *natSourceResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m natSourceModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.NATSource{AccessList: m.AccessList.ValueString(), Interface: m.Interface.ValueString(), Overload: m.Overload.ValueBool()}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the NAT rule of list "+desired.AccessList, func(cfg client.Lines) (string, error) {
			current, err := client.RunningNATSource(cfg, desired.AccessList)
			if err != nil {
				return "", err
			}
			return client.BuildNATSourceConfig(current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing NAT rule", err.Error())
		return diags
	}
	m.ID = m.AccessList
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *natSourceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *natSourceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *natSourceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var n *client.NATSource
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		n, err = client.RunningNATSource(cfg, id.ValueString())
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading NAT rule", err.Error())
		return
	}
	if n == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := natSourceModel{ID: id, AccessList: id, Interface: types.StringValue(n.Interface), Overload: types.BoolValue(n.Overload)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *natSourceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the NAT rule of list "+id.ValueString(), func(cfg client.Lines) (string, error) {
			current, err := client.RunningNATSource(cfg, id.ValueString())
			if err != nil {
				return "", err
			}
			return client.BuildNATSourceDelete(current), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing NAT rule", err.Error())
	}
}
