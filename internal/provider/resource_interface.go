package provider

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*interfaceResource)(nil)
	_ resource.ResourceWithImportState = (*interfaceResource)(nil)
)

type interfaceResource struct {
	cfg *Config
}

type interfaceModel struct {
	ID          types.String `tfsdk:"id"`
	Interface   types.String `tfsdk:"interface"`
	Description types.String `tfsdk:"description"`
	Address     types.String `tfsdk:"ipv4_address"`
	Shutdown    types.Bool   `tfsdk:"shutdown"`
	Duplex      types.String `tfsdk:"duplex"`
	Speed       types.String `tfsdk:"speed"`
	NAT         types.String `tfsdk:"nat"`
	H323Source  types.String `tfsdk:"h323_source_address"`
	Portfast    types.Bool   `tfsdk:"portfast"`
	Dot1Q       types.Int64  `tfsdk:"dot1q_vlan"`
	Native      types.Bool   `tfsdk:"dot1q_native"`
	PPPoE       types.String `tfsdk:"pppoe_group"`
	MTU         types.Int64  `tfsdk:"mtu"`
	MediaType   types.String `tfsdk:"media_type"`
}

// NewInterfaceResource returns the ios_interface resource.
func NewInterfaceResource() resource.Resource {
	return &interfaceResource{}
}

func (r *interfaceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_interface"
}

func (r *interfaceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the settings of an interface of the router. " +
			"A loopback that is not there is created, and destroying the resource removes a loopback, with every setting it has. " +
			"Other interfaces must already be there: this does not create VLAN interfaces or subinterfaces. " +
			"The serial interface of a channel group, such as `Serial0/0/1:1`, is made by `channel_groups` of an `ios_controller_t1`. " +
			"Creating this resource takes over such an interface, and destroying it clears the settings below and shuts the interface down. " +
			"Settings this resource does not have are left as they are.\n\n" +
			"**The address the provider connects to is protected**: taking it off its interface, changing it or shutting that interface down is an error. Destroying the resource does not check this, and can cut the provider off. " +
			"The same goes for an unnumbered interface that uses that address. " +
			"Use `terraform state rm` to stop managing that interface. " +
			"The provider cannot tell when it reaches the router *through* another interface than the one with that address.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The name of the interface.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"interface": schema.StringAttribute{
				Required:      true,
				Description:   "The full name, such as `FastEthernet0/1`. Changing it clears the old interface and takes over the new one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be the full name of an interface", check: validateInterface}},
			},
			"description": schema.StringAttribute{
				Optional:    true,
				Description: "A description. Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
			},
			"ipv4_address": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The address and the length of its network, such as `192.0.2.1/24`, `dhcp` to ask a DHCP server for one, `unnumbered Loopback0` to use the address of another interface (`ip unnumbered`), or `none`. Defaults to `none`. Secondary addresses are not managed.",
				Default:     stringdefault.StaticString(client.NoAddress),
				Validators:  []validator.String{stringFunc{desc: "must be an IPv4 address with a length, dhcp, unnumbered and an interface, or none", check: validateInterfaceAddress}},
			},
			"shutdown": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Whether the interface is shut down. Defaults to false.",
				Default:     booldefault.StaticBool(false),
			},
			"duplex": ifPresent(choice("The duplex mode: `auto`, `full` or `half`. `full` and `half` need a fixed `speed`. Defaults to `auto`. Changing it interrupts the link.", "auto", "full", "half"), "auto"),
			"speed":  ifPresent(choice("The speed in Mbit/s: `auto`, `10`, `100` or `1000`. Defaults to `auto`. Changing it interrupts the link.", "auto", "10", "100", "1000"), "auto"),
			"nat": defaulted(choice("The side of address translation the interface is on (`ip nat`): `inside`, `outside` or `none`. See `ios_nat_inside_source`. Defaults to `none`.",
				client.NATInside, client.NATOutside, client.NoNAT), client.NoNAT),
			"h323_source_address": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The address the H.323 gateway sends from (`h323-gateway voip bind srcaddr`), or `none`. Defaults to `none`, which removes the line.",
				Default:     stringdefault.StaticString(client.NoAddress),
				Validators:  []validator.String{stringFunc{desc: "must be an IPv4 address or none", check: validateH323Source}},
			},
			"dot1q_vlan": schema.Int64Attribute{
				Optional:    true,
				Description: "The VLAN of a subinterface (`encapsulation dot1Q`). Omit it for none.",
				Validators:  []validator.Int64{between{1, 4094}},
			},
			"dot1q_native": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether the VLAN of `dot1q_vlan` is the untagged one (`native`). Defaults to false.",
			},
			"pppoe_group": schema.StringAttribute{
				Optional:    true,
				Description: "The `ios_bba_group_pppoe` that answers PPPoE callers here (`pppoe enable group`). Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			"mtu": schema.Int64Attribute{
				Optional:    true,
				Description: "The largest packet, in bytes (`mtu`). Omit it for the default of the kind of interface.",
				Validators:  []validator.Int64{between{64, 18000}},
			},
			"media_type": schema.StringAttribute{
				Optional: true,
				Description: "The connector a port with two of them uses (`media-type`), such as `sfp`. Omit it for the RJ45 one. " +
					"Changing it interrupts the link.",
				Validators: []validator.String{stringFunc{desc: "must be a media type other than rj45", check: validateMediaType}},
			},
			"portfast": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Description: "Whether a switch port passes traffic as soon as it is up (`spanning-tree portfast`). Only for ports with one host: elsewhere it can make a loop. " +
					"Defaults to false, which removes the line.",
				Default: booldefault.StaticBool(false),
			},
		},
	}
}

func (r *interfaceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *interfaceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *interfaceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *interfaceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// choice is an optional setting with a few values. Its caller says what
// leaving it out means.
func choice(desc string, values ...string) schema.StringAttribute {
	must := "must be one of " + strings.Join(values, ", ")
	return schema.StringAttribute{
		Optional:    true,
		Computed:    true,
		Description: desc,
		Validators: []validator.String{stringFunc{desc: must, check: func(s string) error {
			if !slices.Contains(values, s) {
				return fmt.Errorf("%q %s", s, must)
			}
			return nil
		}}},
	}
}

func validateInterfaceAddress(s string) error {
	if s == client.NoAddress || s == client.DHCPAddress {
		return nil
	}
	if from, ok := client.Unnumbered(s); ok {
		return validateInterface(from)
	}
	if p, err := netip.ParsePrefix(s); err != nil || !p.Addr().Is4() {
		return fmt.Errorf("%q must be an IPv4 address with the length of its network, such as 192.0.2.1/24, dhcp, unnumbered Loopback0 or none", s)
	}
	return nil
}

func validateMediaType(s string) error {
	if s == client.MediaRJ45 {
		return fmt.Errorf("leave media_type out for the RJ45 connector")
	}
	return validateText(s)
}

func validateH323Source(s string) error {
	if s == client.NoAddress {
		return nil
	}
	return validateIPv4(s)
}

// lookupHost finds the addresses of a host name; tests replace it.
var lookupHost = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
}

// hostAddresses are the addresses the provider may be connected to.
func hostAddresses(ctx context.Context, cfg *Config) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(strings.Trim(cfg.Host, "[]")); err == nil {
		return []netip.Addr{a}, nil
	}
	found, err := lookupHost(ctx, cfg.Host)
	for i := range found {
		found[i] = found[i].Unmap()
	}
	return found, err
}

// guard is an error when changing the interface i to s would end the
// provider's own session, or might. lease finds the address an interface
// got from DHCP.
func (r *interfaceResource) guard(ctx context.Context, i client.Interface, s client.InterfaceSettings, lease func(name string) (netip.Addr, error)) error {
	if r.cfg.SerialDevice != "" {
		// Nothing done to an interface cuts off the console.
		return nil
	}
	if !s.CutsOff(i) || i.Address == client.NoAddress {
		return nil
	}
	addrs, err := hostAddresses(ctx, r.cfg)
	if err != nil {
		return fmt.Errorf("ios: cannot tell whether %s has the address the provider connects to, so its address and state are not changed; set the provider's host to an address: %w", i.Name, err)
	}
	holds := i.Holds(addrs)
	// The address may be one a DHCP server gave this interface, or the
	// one it borrows from.
	leased := &i
	if i.Lender != nil {
		leased = i.Lender
	}
	if leased.Address == client.DHCPAddress && !holds {
		a, err := lease(leased.Name)
		if err != nil {
			return fmt.Errorf("ios: cannot tell which address %s got from DHCP, and so whether the provider connects to it; the address and state of %s are not changed: %w", leased.Name, i.Name, err)
		}
		holds = a.IsValid() && slices.Contains(addrs, a)
	}
	if holds {
		return fmt.Errorf("ios: %s has the address the provider connects to (%s); taking it away or shutting the interface down would cut the provider off", i.Name, r.cfg.Host)
	}
	return nil
}

func interfaceLease(ctx context.Context, cl *session, name string) (netip.Addr, error) {
	out, err := cl.Show(ctx, client.ShowIPInterfaceBrief)
	if err != nil {
		return netip.Addr{}, err
	}
	return client.InterfaceLease(out, name)
}

// read returns nil when there is no such interface.
func (r *interfaceResource) read(ctx context.Context, name string) (i *client.Interface, err error) {
	err = useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		i, err = client.RunningInterface(cfg, name)
		return err
	})
	return i, err
}

func interfaceState(i client.Interface) interfaceModel {
	return interfaceModel{
		ID:          types.StringValue(i.Name),
		Interface:   types.StringValue(i.Name),
		Description: stringOrNull(i.Description),
		Address:     types.StringValue(i.Address),
		Shutdown:    types.BoolValue(i.Shutdown),
		Duplex:      stringOrNull(i.Duplex),
		Speed:       stringOrNull(i.Speed),
		NAT:         types.StringValue(i.NAT),
		H323Source:  types.StringValue(i.H323Source),
		Portfast:    types.BoolValue(i.Portfast),
		Dot1Q:       numberOrNull(strings.TrimSuffix(i.Dot1Q, " native")),
		Native:      types.BoolValue(strings.HasSuffix(i.Dot1Q, " native")),
		PPPoE:       stringOrNull(i.PPPoEGroup),
		MTU:         numberOrNull(i.MTU),
		MediaType:   stringOrNull(i.MediaType),
	}
}

// write is Create and Update.
func (r *interfaceResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m interfaceModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	name := m.Interface.ValueString()
	// ValueString is "" for a value that is not known, too: one the
	// configuration leaves to the router.
	desired := client.InterfaceSettings{
		Description: m.Description.ValueString(),
		Address:     m.Address.ValueString(),
		Duplex:      m.Duplex.ValueString(),
		Speed:       m.Speed.ValueString(),
		NAT:         m.NAT.ValueString(),
		H323Source:  m.H323Source.ValueString(),
		Portfast:    boolOrNil(m.Portfast),
	}
	dot1q, pppoe, mtu := numberText(m.Dot1Q), m.PPPoE.ValueString(), numberText(m.MTU)
	if m.Native.ValueBool() && dot1q != "" {
		dot1q += " native"
	}
	desired.Dot1Q, desired.PPPoEGroup, desired.MTU = &dot1q, &pppoe, &mtu
	media := m.MediaType.ValueString()
	desired.MediaType = &media
	if !m.Shutdown.IsNull() && !m.Shutdown.IsUnknown() {
		desired.Shutdown = m.Shutdown.ValueBoolPointer()
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "interface "+name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningInterface(cfg, name)
			if err != nil {
				return "", err
			}
			if current == nil {
				if !client.IsLoopback(name) {
					return "", fmt.Errorf("ios: the router has no interface %s", name)
				}
				return client.BuildLoopbackConfig(name, desired)
			}
			if err := r.guard(ctx, *current, desired, func(of string) (netip.Addr, error) { return interfaceLease(ctx, cl, of) }); err != nil {
				return "", err
			}
			want := desired
			// Left out of a new resource, on hardware that has them.
			if m.Duplex.IsUnknown() && current.Duplex != "" {
				want.Duplex = "auto"
			}
			if m.Speed.IsUnknown() && current.Speed != "" {
				want.Speed = "auto"
			}
			return client.BuildInterfaceConfig(*current, want)
		})
	})
	if err != nil {
		diags.AddError("Error writing interface", err.Error())
		return diags
	}
	now, err := r.read(ctx, name)
	if err != nil || now == nil {
		diags.AddError("Error reading interface", fmt.Sprintf("after the change: %v", err))
		return diags
	}
	m = interfaceState(*now)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *interfaceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An import takes the id as the user typed it.
	err := validateInterface(id.ValueString())
	var i *client.Interface
	if err == nil {
		i, err = r.read(ctx, id.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading interface", err.Error())
		return
	}
	if i == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := interfaceState(*i)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete clears the interface, or removes a loopback. One that is gone,
// with its card, has nothing left.
func (r *interfaceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := id.ValueString()
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "interface "+name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningInterface(cfg, name)
			if err != nil || current == nil {
				return "", err
			}
			if client.IsLoopback(name) {
				return "no interface " + name, nil
			}
			cleared := client.ClearedInterface(*current)
			return client.BuildInterfaceConfig(*current, cleared)
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error clearing interface", err.Error())
	}
}

// defaulted is a choice that is def when left out.
func defaulted(a schema.StringAttribute, def string) schema.StringAttribute {
	a.Default = stringdefault.StaticString(def)
	return a
}

// ifPresent is a choice that is def when left out, on hardware that has
// it.
func ifPresent(a schema.StringAttribute, def string) schema.StringAttribute {
	a.PlanModifiers = []planmodifier.String{defaultStringIfPresent{def}}
	return a
}
