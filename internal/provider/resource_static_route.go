package provider

import (
	"context"
	"fmt"
	"net/netip"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*staticRouteResource)(nil)
	_ resource.ResourceWithImportState = (*staticRouteResource)(nil)
)

type staticRouteResource struct {
	cfg *Config
}

type staticRouteModel struct {
	ID       types.String `tfsdk:"id"`
	Prefix   types.String `tfsdk:"prefix"`
	Via      types.String `tfsdk:"interface"`
	NextHop  types.String `tfsdk:"next_hop"`
	Distance types.Int64  `tfsdk:"distance"`
	Name     types.String `tfsdk:"name"`
}

// NewStaticRouteResource returns the ios_static_route resource.
func NewStaticRouteResource() resource.Resource {
	return &staticRouteResource{}
}

func (r *staticRouteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_static_route"
}

func (r *staticRouteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a static IPv4 route to a next hop, out of an interface, or both (`ip route`). " +
			"Creating one that already exists adopts it and changes only what differs. " +
			"Routes of a VRF are not supported. " +
			"**Removing the route Terraform itself reaches the router by cuts it off**; the provider cannot tell which one that is.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The network, the interface if there is one and the next hop if there is one, separated by spaces.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"prefix": schema.StringAttribute{
				Required:      true,
				Description:   "The network, such as `192.0.2.0/24`, or `0.0.0.0/0` for the default route. Changing it replaces the route.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be an IPv4 network", check: validateNetwork}},
			},
			"interface": schema.StringAttribute{
				Optional: true,
				Description: "The interface the route leaves by, by its full name, such as `Serial0/2/0:1` or `Null0`. " +
					"Give this, `next_hop` or both. Changing it replaces the route.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{stringFunc{desc: "must be the full name of an interface", check: func(s string) error {
					if !client.IsRouteInterface(s) {
						return fmt.Errorf("%q must be the full name of an interface, such as GigabitEthernet0/0", s)
					}
					return nil
				}}},
			},
			"next_hop": schema.StringAttribute{
				Optional:      true,
				Description:   "The address of the next router. Give this, `interface` or both. Changing it replaces the route.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be an IPv4 address", check: validateIPv4}},
			},
			"distance": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(client.DefaultRouteDistance),
				Description: "The administrative distance, from 1 to 255. Of several routes to a network the router uses the one with the lowest. Defaults to 1.",
				Validators:  []validator.Int64{between{1, 255}},
			},
			"name": schema.StringAttribute{
				Optional:    true,
				Description: "A name for the route, one word. Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
		},
	}
}

func (r *staticRouteResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *staticRouteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *staticRouteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *staticRouteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *staticRouteResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m staticRouteModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if m.Via.IsNull() && m.NextHop.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("next_hop"), "Missing setting", "a route needs an interface, a next_hop or both")
	}
}

func validateNetwork(s string) error {
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() {
		return fmt.Errorf("%q must be an IPv4 network, such as 192.0.2.0/24", s)
	}
	if p != p.Masked() {
		return fmt.Errorf("%q has bits set beyond its length; the network is %s", s, p.Masked())
	}
	return nil
}

// write is Create and Update.
func (r *staticRouteResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m staticRouteModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired, err := client.ParseStaticRouteID(strings.Join([]string{m.Prefix.ValueString(), m.Via.ValueString(), m.NextHop.ValueString()}, " "))
	if err == nil {
		desired.Distance, desired.Name = int(m.Distance.ValueInt64()), m.Name.ValueString()
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			return cl.converge(ctx, "the route "+desired.ID(), func(cfg client.Lines) (string, error) {
				current, err := client.RunningStaticRoute(cfg, desired)
				if err != nil {
					return "", err
				}
				return client.BuildStaticRouteConfig(current, desired), nil
			})
		})
	}
	if err != nil {
		diags.AddError("Error writing static route", err.Error())
		return diags
	}
	m.ID = types.StringValue(desired.ID())
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *staticRouteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var route *client.StaticRoute
	like, err := client.ParseStaticRouteID(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			route, err = client.RunningStaticRoute(cfg, like)
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading static route", err.Error())
		return
	}
	if route == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := staticRouteModel{
		ID:       types.StringValue(route.ID()),
		Prefix:   types.StringValue(route.Prefix.String()),
		Via:      stringOrNull(route.Interface),
		NextHop:  types.StringNull(),
		Distance: types.Int64Value(int64(route.Distance)),
		Name:     stringOrNull(route.Name),
	}
	if route.NextHop.IsValid() {
		m.NextHop = types.StringValue(route.NextHop.String())
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *staticRouteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	like, err := client.ParseStaticRouteID(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			return cl.converge(ctx, "the route "+like.ID(), func(cfg client.Lines) (string, error) {
				return client.BuildStaticRouteDelete(cfg, like)
			})
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing static route", err.Error())
	}
}
