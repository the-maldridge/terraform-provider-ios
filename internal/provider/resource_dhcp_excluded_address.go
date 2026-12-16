package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*dhcpExcludedResource)(nil)
	_ resource.ResourceWithImportState = (*dhcpExcludedResource)(nil)
)

type dhcpExcludedResource struct {
	cfg *Config
}

type dhcpExcludedModel struct {
	ID   types.String `tfsdk:"id"`
	Low  types.String `tfsdk:"low"`
	High types.String `tfsdk:"high"`
}

// NewDHCPExcludedResource returns the ios_dhcp_excluded_address resource.
func NewDHCPExcludedResource() resource.Resource {
	return &dhcpExcludedResource{}
}

func (r *dhcpExcludedResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dhcp_excluded_address"
}

func (r *dhcpExcludedResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	address := func(desc string, required bool) schema.StringAttribute {
		return schema.StringAttribute{
			Required:      required,
			Optional:      !required,
			Description:   desc + " Changing it replaces the resource.",
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			Validators:    []validator.String{stringFunc{desc: "must be an IPv4 address", check: validateIPv4}},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages addresses the DHCP server does not hand out (`ip dhcp excluded-address`): one, or a range.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The address, or the two ends of the range separated by a space.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"low":  address("The address, or the first of the range.", true),
			"high": address("The last address of the range. Omit it for a single address.", false),
		},
	}
}

func (r *dhcpExcludedResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *dhcpExcludedResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *dhcpExcludedResource) set(ctx context.Context, e client.DHCPExcluded, want bool) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the excluded addresses "+e.ID(), func(cfg client.Lines) (string, error) {
			return client.BuildDHCPExcludedConfig(cfg, e, want)
		})
	})
}

// write is Create and Update.
func (r *dhcpExcludedResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m dhcpExcludedModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	e, err := client.ParseDHCPExcludedID(m.Low.ValueString() + " " + m.High.ValueString())
	if err == nil {
		err = r.set(ctx, e, true)
	}
	if err != nil {
		diags.AddError("Error writing excluded addresses", err.Error())
		return diags
	}
	m.ID = types.StringValue(e.ID())
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *dhcpExcludedResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dhcpExcludedResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dhcpExcludedResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	found := false
	e, err := client.ParseDHCPExcludedID(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			found, err = client.RunningDHCPExcluded(cfg, e)
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading excluded addresses", err.Error())
		return
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	m := dhcpExcludedModel{ID: types.StringValue(e.ID()), Low: types.StringValue(e.Low.String()), High: types.StringNull()}
	if e.High.IsValid() {
		m.High = types.StringValue(e.High.String())
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *dhcpExcludedResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	e, err := client.ParseDHCPExcludedID(id.ValueString())
	if err == nil {
		err = r.set(ctx, e, false)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing excluded addresses", err.Error())
	}
}
