package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*dhcpPoolResource)(nil)
	_ resource.ResourceWithImportState = (*dhcpPoolResource)(nil)
)

type dhcpPoolResource struct {
	cfg *Config
}

type dhcpPoolModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	Network          types.String `tfsdk:"network"`
	Host             types.String `tfsdk:"host"`
	ClientIdentifier types.String `tfsdk:"client_identifier"`
	HardwareAddress  types.String `tfsdk:"hardware_address"`
	DefaultRouters   []string     `tfsdk:"default_routers"`
	DNSServers       []string     `tfsdk:"dns_servers"`
	DomainName       types.String `tfsdk:"domain_name"`
	Lease            types.String `tfsdk:"lease"`
}

// NewDHCPPoolResource returns the ios_dhcp_pool resource.
func NewDHCPPoolResource() resource.Resource {
	return &dhcpPoolResource{}
}

func (r *dhcpPoolResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dhcp_pool"
}

var (
	clientIDRe = regexp.MustCompile(`^[0-9a-f]{2,4}(\.[0-9a-f]{2,4})*$`)
	leaseRe    = regexp.MustCompile(`^(infinite|\d{1,3}( \d{1,2}( \d{1,2})?)?)$`)
)

func (r *dhcpPoolResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	text := func(desc, must string, check func(string) error) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Description: desc + " Omit it for none.",
			Validators:  []validator.String{stringFunc{desc: must, check: check}},
		}
	}
	matches := func(re *regexp.Regexp, must string) func(string) error {
		return func(s string) error {
			if !re.MatchString(s) {
				return fmt.Errorf("%q %s", s, must)
			}
			return nil
		}
	}
	addresses := func(desc string) schema.ListAttribute {
		return schema.ListAttribute{
			Optional:    true,
			Computed:    true,
			ElementType: types.StringType,
			Default:     listdefault.StaticValue(stringList(nil)),
			Description: desc + " Up to eight, the preferred one first.",
			Validators:  []validator.List{addressList{}},
		}
	}
	idCheck := matches(clientIDRe, "must be in the dotted hex IOS shows, such as 0100.1122.3344.55")
	resp.Schema = schema.Schema{
		Description: "Manages a pool of the DHCP server (`ip dhcp pool`): a network to hand addresses out of, or one address for one client. " +
			"Settings this resource does not have, such as `option`, are left as they are, but destroying it removes the whole pool.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The name.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name of the pool. Changing it replaces the pool.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			"network": text("The network to hand addresses out of, such as `192.0.2.0/24`. Not with `host`.", "must be an IPv4 network", validateNetwork),
			"host": text("The one address of a pool for one client, with the length of its network, such as `192.0.2.5/24`. Not with `network`.",
				"must be an IPv4 address with a length", validateHostPrefix),
			"client_identifier": text("The client identifier of the client of `host`, as IOS shows it.", "must be dotted hex", idCheck),
			"hardware_address":  text("The hardware address of the client of `host`, as IOS shows it.", "must be dotted hex", idCheck),
			"default_routers":   addresses("The routers clients are given (`default-router`)."),
			"dns_servers":       addresses("The name servers clients are given (`dns-server`)."),
			"domain_name":       text("The domain clients are given.", "must be one word", validateWord),
			"lease": text("How long an address is lent, as IOS shows it: days, hours and minutes, such as `7` or `0 12`, or `infinite`. The default of one day is not shown, and must be left out.",
				"must be days, hours and minutes, or infinite", matches(leaseRe, "must be days, hours and minutes, or infinite")),
		},
	}
}

func validateHostPrefix(s string) error {
	if p, err := netip.ParsePrefix(s); err != nil || !p.Addr().Is4() {
		return fmt.Errorf("%q must be an IPv4 address with the length of its network, such as 192.0.2.5/24", s)
	}
	return nil
}

// addressList checks a list of IPv4 addresses.
type addressList struct{}

func (addressList) Description(context.Context) string { return "up to eight IPv4 addresses" }

func (v addressList) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (addressList) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if len(req.ConfigValue.Elements()) > 8 {
		resp.Diagnostics.AddAttributeError(req.Path, "Too many addresses", "IOS takes up to eight")
	}
	for i, e := range req.ConfigValue.Elements() {
		if s, ok := e.(types.String); ok && !s.IsUnknown() {
			if err := validateIPv4(s.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Invalid address", err.Error())
			}
		}
	}
}

func (r *dhcpPoolResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *dhcpPoolResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// write is Create and Update.
func (r *dhcpPoolResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m dhcpPoolModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.DHCPPool{
		Name:             m.Name.ValueString(),
		ClientIdentifier: m.ClientIdentifier.ValueString(),
		HardwareAddress:  m.HardwareAddress.ValueString(),
		DefaultRouters:   m.DefaultRouters,
		DNSServers:       m.DNSServers,
		DomainName:       m.DomainName.ValueString(),
		Lease:            m.Lease.ValueString(),
	}
	// The validators have checked them; "" leaves them invalid.
	desired.Network, _ = netip.ParsePrefix(m.Network.ValueString())
	desired.Host, _ = netip.ParsePrefix(m.Host.ValueString())
	if desired.Network.IsValid() && desired.Host.IsValid() {
		diags.AddError("Error writing DHCP pool", "ios: a pool has a network or a host, not both")
		return diags
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "dhcp pool "+desired.Name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningDHCPPool(cfg, desired.Name)
			if err != nil {
				return "", err
			}
			return client.BuildDHCPPoolConfig(current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing DHCP pool", err.Error())
		return diags
	}
	m.ID = m.Name
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *dhcpPoolResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dhcpPoolResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dhcpPoolResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var p *client.DHCPPool
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		p, err = client.RunningDHCPPool(cfg, id.ValueString())
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading DHCP pool", err.Error())
		return
	}
	if p == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	prefix := func(p netip.Prefix) types.String {
		if !p.IsValid() {
			return types.StringNull()
		}
		return types.StringValue(p.String())
	}
	m := dhcpPoolModel{
		ID:               id,
		Name:             id,
		Network:          prefix(p.Network),
		Host:             prefix(p.Host),
		ClientIdentifier: stringOrNull(p.ClientIdentifier),
		HardwareAddress:  stringOrNull(p.HardwareAddress),
		DefaultRouters:   p.DefaultRouters,
		DNSServers:       p.DNSServers,
		DomainName:       stringOrNull(p.DomainName),
		Lease:            stringOrNull(p.Lease),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *dhcpPoolResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "dhcp pool "+id.ValueString(), func(cfg client.Lines) (string, error) {
			return client.BuildDHCPPoolDelete(cfg, id.ValueString())
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing DHCP pool", err.Error())
	}
}
