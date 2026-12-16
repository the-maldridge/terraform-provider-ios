package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*bgpResource)(nil)
	_ resource.ResourceWithImportState = (*bgpResource)(nil)
)

type bgpResource struct {
	cfg *Config
}

type bgpModel struct {
	ID                 types.String                `tfsdk:"id"`
	ASNumber           types.Int64                 `tfsdk:"as_number"`
	RouterID           types.String                `tfsdk:"router_id"`
	LogNeighborChanges types.Bool                  `tfsdk:"log_neighbor_changes"`
	Keepalive          types.Int64                 `tfsdk:"keepalive"`
	HoldTime           types.Int64                 `tfsdk:"hold_time"`
	Neighbors          map[string]bgpNeighborModel `tfsdk:"neighbors"`
	Networks           []string                    `tfsdk:"networks"`
	Redistribute       []string                    `tfsdk:"redistribute"`
	Aggregates         []string                    `tfsdk:"aggregate_addresses"`
}

type bgpNeighborModel struct {
	RemoteAS     types.Int64  `tfsdk:"remote_as"`
	Description  types.String `tfsdk:"description"`
	UpdateSource types.String `tfsdk:"update_source"`
	NextHopSelf  types.Bool   `tfsdk:"next_hop_self"`
	Activate     types.Bool   `tfsdk:"activate"`
}

var bgpNeighborType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"remote_as": types.Int64Type, "description": types.StringType, "update_source": types.StringType, "next_hop_self": types.BoolType, "activate": types.BoolType,
}}

// NewBGPResource returns the ios_bgp resource.
func NewBGPResource() resource.Resource {
	return &bgpResource{}
}

func (r *bgpResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bgp"
}

const maxASN = 1<<32 - 1

func (r *bgpResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	asn := []validator.Int64{between{1, maxASN}}
	stringSet := func(desc string, v validator.Set) schema.SetAttribute {
		return schema.SetAttribute{
			Optional:    true,
			Computed:    true,
			ElementType: types.StringType,
			Default:     setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
			Description: desc + " Omit it for none.",
			Validators:  []validator.Set{v},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages BGP (`router bgp`) for IPv4 unicast. A router has at most one. " +
			"The resource owns the neighbors, networks and redistributed sources: those it does not list are removed. " +
			"Other settings, such as passwords and route maps of neighbors and other address families, are left as they are, " +
			"but destroying the resource removes all of BGP.\n\n" +
			"**A change can take away the route the provider reaches the router by**; the provider cannot tell.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The AS number.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"as_number": schema.Int64Attribute{
				Required:      true,
				Description:   "The router's AS number. Changing it replaces BGP.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:    asn,
			},
			"router_id": schema.StringAttribute{
				Optional:    true,
				Description: "The router ID. Omit it to let the router choose.",
				Validators:  []validator.String{stringFunc{desc: "must be an IPv4 address", check: validateIPv4}},
			},
			"log_neighbor_changes": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Whether neighbors going up and down are logged (`bgp log-neighbor-changes`). Defaults to false, which turns it off.",
				Default:     booldefault.StaticBool(false),
			},
			"keepalive": schema.Int64Attribute{
				Optional:    true,
				Description: "How often in seconds a keepalive is sent (`timers bgp`). Set it with `hold_time`, or neither.",
				Validators:  []validator.Int64{between{0, 65535}},
			},
			"hold_time": schema.Int64Attribute{
				Optional:    true,
				Description: "After how many seconds of silence a neighbor is given up: 3 or more. Set it with `keepalive`, or neither.",
				Validators:  []validator.Int64{between{3, 65535}},
			},
			"neighbors": schema.MapNestedAttribute{
				Optional:    true,
				Computed:    true,
				Default:     mapdefault.StaticValue(types.MapValueMust(bgpNeighborType, map[string]attr.Value{})),
				Description: "The neighbors, by their IPv4 address. Omit it for none.",
				Validators:  []validator.Map{neighborKeys{}},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"remote_as": schema.Int64Attribute{Required: true, Description: "The neighbor's AS number.", Validators: asn},
					"description": schema.StringAttribute{
						Optional:    true,
						Description: "A description. Omit it for none.",
						Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
					},
					"update_source": schema.StringAttribute{
						Optional:    true,
						Description: "The interface whose address the session is made from, such as `Loopback0`. Omit it for the one the route takes.",
						Validators:  []validator.String{stringFunc{desc: "must be the full name of an interface", check: validateInterface}},
					},
					"activate": schema.BoolAttribute{
						Optional:    true,
						Computed:    true,
						Default:     booldefault.StaticBool(true),
						Description: "Whether IPv4 unicast routes are exchanged with the neighbor (`neighbor activate`). Defaults to true.",
					},
					"next_hop_self": schema.BoolAttribute{
						Optional:    true,
						Computed:    true,
						Default:     booldefault.StaticBool(false),
						Description: "Whether routes are sent with this router as their next hop. Defaults to false.",
					},
				}},
			},
			"networks": stringSet("The networks to announce (`network`), such as `192.0.2.0/24`, or `0.0.0.0/0` for the default route.", stringSetOf{"IPv4 networks", validateNetwork}),
			"aggregate_addresses": stringSet("Summaries to announce (`aggregate-address`): a network such as `192.0.2.0/24`, optionally followed by `as-set`, `summary-only` or both, in that order.",
				stringSetOf{"aggregate addresses", validateAggregate}),
			"redistribute": stringSet("Where further routes to announce come from: `connected`, `static`, `rip`, `ospf N` or `eigrp N`.", stringSetOf{"route sources", validateRedistribute}),
		},
	}
}

var aggregateRe = regexp.MustCompile(`^([0-9./]+)( as-set)?( summary-only)?$`)

func validateAggregate(s string) error {
	m := aggregateRe.FindStringSubmatch(s)
	if m != nil {
		if p, err := netip.ParsePrefix(m[1]); err == nil && p.Addr().Is4() && p == p.Masked() {
			return nil
		}
	}
	return fmt.Errorf("%q must be a network such as 192.0.2.0/24, optionally followed by as-set, summary-only or both", s)
}

var redistributeRe = regexp.MustCompile(`^(connected|static|rip|ospf \d+|eigrp \d+)$`)

func validateRedistribute(s string) error {
	if !redistributeRe.MatchString(s) {
		return fmt.Errorf("%q must be connected, static, rip, ospf N or eigrp N", s)
	}
	return nil
}

// stringSetOf checks every member of a set of strings.
type stringSetOf struct {
	desc  string
	check func(string) error
}

func (v stringSetOf) Description(context.Context) string         { return "must be " + v.desc }
func (v stringSetOf) MarkdownDescription(context.Context) string { return "must be " + v.desc }

func (v stringSetOf) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	for _, e := range req.ConfigValue.Elements() {
		if s, ok := e.(types.String); ok && !s.IsUnknown() {
			if err := v.check(s.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", err.Error())
			}
		}
	}
}

// neighborKeys checks that the keys of neighbors are addresses.
type neighborKeys struct{}

func (neighborKeys) Description(context.Context) string { return "keys must be IPv4 addresses" }

func (v neighborKeys) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (neighborKeys) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	for k := range req.ConfigValue.Elements() {
		if err := validateIPv4(k); err != nil {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid neighbor", err.Error())
		}
	}
}

func (r *bgpResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *bgpResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func bgpState(b client.BGP) bgpModel {
	m := bgpModel{
		ID:                 types.StringValue(strconv.FormatInt(b.ASN, 10)),
		ASNumber:           types.Int64Value(b.ASN),
		RouterID:           stringOrNull(b.RouterID),
		LogNeighborChanges: types.BoolPointerValue(b.LogNeighborChanges),
		Keepalive:          types.Int64Null(),
		HoldTime:           types.Int64Null(),
		Neighbors:          map[string]bgpNeighborModel{},
		Networks:           []string{},
		Redistribute:       append([]string{}, b.Redistribute...),
		Aggregates:         append([]string{}, b.Aggregates...),
	}
	if b.HoldTime != 0 || b.Keepalive != 0 {
		m.Keepalive, m.HoldTime = types.Int64Value(int64(b.Keepalive)), types.Int64Value(int64(b.HoldTime))
	}
	for a, n := range b.Neighbors {
		m.Neighbors[a] = bgpNeighborModel{
			RemoteAS: types.Int64Value(n.RemoteAS), Description: stringOrNull(n.Description),
			UpdateSource: stringOrNull(n.UpdateSource), NextHopSelf: types.BoolValue(n.NextHopSelf), Activate: types.BoolValue(!n.NoActivate),
		}
	}
	for _, p := range b.Networks {
		m.Networks = append(m.Networks, p.String())
	}
	return m
}

// write is Create and Update.
func (r *bgpResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m bgpModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	if m.Keepalive.IsNull() != m.HoldTime.IsNull() {
		diags.AddError("Error writing BGP", "ios: set keepalive and hold_time together, or neither")
		return diags
	}
	desired := client.BGP{
		ASN:                m.ASNumber.ValueInt64(),
		RouterID:           m.RouterID.ValueString(),
		LogNeighborChanges: boolOrNil(m.LogNeighborChanges),
		Keepalive:          int(m.Keepalive.ValueInt64()),
		HoldTime:           int(m.HoldTime.ValueInt64()),
		Neighbors:          map[string]client.BGPNeighbor{},
		Redistribute:       m.Redistribute,
		Aggregates:         m.Aggregates,
	}
	for a, n := range m.Neighbors {
		desired.Neighbors[a] = client.BGPNeighbor{
			RemoteAS: n.RemoteAS.ValueInt64(), Description: n.Description.ValueString(),
			UpdateSource: n.UpdateSource.ValueString(), NextHopSelf: n.NextHopSelf.ValueBool(), NoActivate: !n.Activate.IsNull() && !n.Activate.ValueBool(),
		}
	}
	for _, s := range m.Networks {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			diags.AddError("Error writing BGP", err.Error())
			return diags
		}
		desired.Networks = append(desired.Networks, p)
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "router bgp", func(cfg client.Lines) (string, error) {
			return client.BuildBGPConfig(cfg, desired)
		})
	})
	if err != nil {
		diags.AddError("Error writing BGP", err.Error())
		return diags
	}
	// log_neighbor_changes may have been left to the router.
	now, err := r.read(ctx, desired.ASN)
	if err != nil || now == nil {
		diags.AddError("Error reading BGP", fmt.Sprintf("after the change: %v", err))
		return diags
	}
	m = bgpState(*now)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

// read returns nil when there is none.
func (r *bgpResource) read(ctx context.Context, asn int64) (b *client.BGP, err error) {
	err = useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		b, err = client.RunningBGP(cfg, asn)
		return err
	})
	return b, err
}

func (r *bgpResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *bgpResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func asnFromID(id types.String) (int64, error) {
	n, err := strconv.ParseInt(id.ValueString(), 10, 64)
	if err != nil || n < 1 || n > maxASN {
		return 0, fmt.Errorf("ios: id %q is not an AS number", id.ValueString())
	}
	return n, nil
}

func (r *bgpResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	asn, err := asnFromID(id)
	var b *client.BGP
	if err == nil {
		b, err = r.read(ctx, asn)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading BGP", err.Error())
		return
	}
	if b == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := bgpState(*b)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *bgpResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	asn, err := asnFromID(id)
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			return cl.converge(ctx, "router bgp", func(cfg client.Lines) (string, error) {
				return client.BuildBGPDelete(cfg, asn)
			})
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing BGP", err.Error())
	}
}
