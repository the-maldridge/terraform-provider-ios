package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*dnsResource)(nil)
	_ resource.ResourceWithImportState = (*dnsResource)(nil)
)

type dnsResource struct {
	cfg *Config
}

type dnsModel struct {
	ID          types.String `tfsdk:"id"`
	NameServers []string     `tfsdk:"name_servers"`
	Server      types.Bool   `tfsdk:"server"`
}

const dnsID = "dns"

// NewDNSResource returns the ios_dns resource.
func NewDNSResource() resource.Resource {
	return &dnsResource{}
}

func (r *dnsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns"
}

func (r *dnsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the router's name servers (`ip name-server`) and its DNS server (`ip dns server`). " +
			"There is one per router. The resource owns the list of name servers, and destroying it removes them and turns the server off.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `dns`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name_servers": schema.ListAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Default:     listdefault.StaticValue(stringList(nil)),
				Description: "The IPv4 addresses of the name servers the router asks, the first one first. Omit it for none.",
				Validators:  []validator.List{addressList{}},
			},
			"server": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether the router answers the DNS queries of others (`ip dns server`). Defaults to false.",
			},
		},
	}
}

func (r *dnsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *dnsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *dnsResource) set(ctx context.Context, desired client.DNS) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the DNS settings", func(cfg client.Lines) (string, error) {
			current, err := client.RunningDNS(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildDNSConfig(current, desired), nil
		})
	})
}

// write is Create and Update.
func (r *dnsResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m dnsModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	if err := r.set(ctx, client.DNS{NameServers: m.NameServers, Server: m.Server.ValueBool()}); err != nil {
		diags.AddError("Error writing DNS settings", err.Error())
		return diags
	}
	m.ID = types.StringValue(dnsID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *dnsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dnsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dnsResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var d client.DNS
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		d, err = client.RunningDNS(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading DNS settings", err.Error())
		return
	}
	m := dnsModel{ID: types.StringValue(dnsID), NameServers: d.NameServers, Server: types.BoolValue(d.Server)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *dnsResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.set(ctx, client.DNS{}); err != nil {
		resp.Diagnostics.AddError("Error removing DNS settings", err.Error())
	}
}
