package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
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
	_ resource.ResourceWithConfigure   = (*pppInterfaceResource)(nil)
	_ resource.ResourceWithImportState = (*pppInterfaceResource)(nil)
)

type pppInterfaceResource struct{ cfg *Config }

type pppInterfaceModel struct {
	ID                types.String `tfsdk:"id"`
	Interface         types.String `tfsdk:"interface"`
	Encapsulation     types.Bool   `tfsdk:"encapsulation_ppp"`
	HeaderCompression types.Bool   `tfsdk:"tcp_header_compression"`
	Multilink         types.Bool   `tfsdk:"multilink"`
	Keepalive         types.Bool   `tfsdk:"keepalive"`
	DialerIdle        types.Int64  `tfsdk:"dialer_idle_timeout"`
	Autodetect        types.List   `tfsdk:"autodetect_encapsulation"`
	PeerPools         types.List   `tfsdk:"peer_default_address_pools"`
	Authentication    types.List   `tfsdk:"authentication"`
	IPCPDNS           types.List   `tfsdk:"ipcp_dns"`
	Compress          types.String `tfsdk:"compress"`
	AsyncMode         types.String `tfsdk:"async_mode"`
	GroupRange        types.String `tfsdk:"group_range"`
}

// NewPPPInterfaceResource returns the ios_ppp_interface resource.
func NewPPPInterfaceResource() resource.Resource { return &pppInterfaceResource{} }

func (r *pppInterfaceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ppp_interface"
}

// wordList is a list whose elements are each one word of a line.
type wordList struct{}

var _ validator.List = wordList{}

func (wordList) Description(context.Context) string         { return "must be a list of words" }
func (wordList) MarkdownDescription(context.Context) string { return "must be a list of words" }

func (wordList) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if !req.ConfigValue.IsNull() && !req.ConfigValue.IsUnknown() && len(req.ConfigValue.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", "leave the list out for none")
	}
	for _, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() {
			continue
		}
		if err := validateWord(s.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", err.Error())
		}
	}
}

func (r *pppInterfaceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	off := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), Description: desc + " Defaults to false."}
	}
	list := func(desc string) schema.ListAttribute {
		return schema.ListAttribute{ElementType: types.StringType, Optional: true, Description: desc + " Omit it for none.", Validators: []validator.List{wordList{}}}
	}
	word := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Description: desc + " Omit it for none.", Validators: []validator.String{stringFunc{desc: "must be plain text", check: validateText}}}
	}
	resp.Schema = schema.Schema{
		Description: "Manages the PPP and dial-up settings of an interface: the D channel of a PRI, a `Virtual-Template` or a `Group-Async`. " +
			"Its address and description are set with `ios_interface`, or for a D channel `ios_isdn_interface`. " +
			"A virtual template or async group that is not there is made; any other interface must exist. " +
			"**A setting that is left out is removed**, and destroying the resource removes them all, leaving the interface.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "The interface.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"interface": schema.StringAttribute{
				Required:      true,
				Description:   "The full name, such as `Serial0/0/0:23` or `Virtual-Template1`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be the full name of an interface", check: validatePPPInterface}},
			},
			"encapsulation_ppp":      off("Whether `encapsulation ppp` is set. A virtual template has PPP without it, and shows no such line."),
			"tcp_header_compression": off("Whether TCP headers are compressed (`ip tcp header-compression`)."),
			"multilink":              off("Whether links to one caller are bundled (`ppp multilink`)."),
			"keepalive": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				Description: "Whether keepalives are sent. False is `no keepalive`. Defaults to true.",
			},
			"dialer_idle_timeout":        schema.Int64Attribute{Optional: true, Description: "After how many idle seconds a call is dropped (`dialer idle-timeout`); 0 for never. Omit it for the router's default.", Validators: []validator.Int64{notNegative{}}},
			"autodetect_encapsulation":   list("What a call is recognised as (`autodetect encapsulation`), such as `[\"ppp\", \"v120\"]`."),
			"peer_default_address_pools": list("The `ios_ip_local_pool`s callers get an address from (`peer default ip address pool`), in order."),
			"authentication":             list("How callers prove who they are (`ppp authentication`), such as `[\"chap\", \"pap\"]`, in order."),
			"ipcp_dns":                   list("The name servers given to callers (`ppp ipcp dns`)."),
			"compress":                   word("The compression (`compress`), such as `stac`."),
			"async_mode":                 word("`interactive` or `dedicated`, for async interfaces (`async mode`)."),
			"group_range":                word("The async interfaces of a `Group-Async` (`group-range`), such as `4/0 4/23`."),
		},
	}
}

func validatePPPInterface(s string) error {
	if isdnInterfaceRe.MatchString(s) {
		return nil
	}
	return validateInterface(s)
}

func (r *pppInterfaceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *pppInterfaceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func joined(ctx context.Context, l types.List, diags *diag.Diagnostics) string {
	var w []string
	if !l.IsNull() && !l.IsUnknown() {
		diags.Append(l.ElementsAs(ctx, &w, false)...)
	}
	return strings.Join(w, " ")
}

func split(s string) types.List {
	if s == "" {
		return types.ListNull(types.StringType)
	}
	var v []attr.Value
	for _, w := range strings.Fields(s) {
		v = append(v, types.StringValue(w))
	}
	return types.ListValueMust(types.StringType, v)
}

func (r *pppInterfaceResource) converge(ctx context.Context, name string, desired client.PPPInterface, creating bool) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "interface "+name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningPPPInterface(cfg, name)
			if err != nil {
				return "", err
			}
			switch {
			case current != nil:
			case !creating:
				return "", nil
			case client.MadeByEntering(name):
				out := client.BuildPPPInterfaceConfig(client.PPPInterface{Interface: name}, desired)
				if out == "" {
					out = "interface " + name
				}
				return out, nil
			default:
				return "", fmt.Errorf("ios: the router has no interface %s", name)
			}
			return client.BuildPPPInterfaceConfig(*current, desired), nil
		})
	})
}

// write is Create and Update.
func (r *pppInterfaceResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m pppInterfaceModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.PPPInterface{
		Interface:     m.Interface.ValueString(),
		Encapsulation: m.Encapsulation.ValueBool(), HeaderCompression: m.HeaderCompression.ValueBool(),
		Multilink: m.Multilink.ValueBool(), NoKeepalive: !m.Keepalive.ValueBool(),
		Autodetect: joined(ctx, m.Autodetect, &diags), PeerPools: joined(ctx, m.PeerPools, &diags),
		Authentication: joined(ctx, m.Authentication, &diags), IPCPDNS: joined(ctx, m.IPCPDNS, &diags),
		Compress: m.Compress.ValueString(), AsyncMode: m.AsyncMode.ValueString(), GroupRange: m.GroupRange.ValueString(),
	}
	if !m.DialerIdle.IsNull() {
		desired.DialerIdleTimeout = strconv.FormatInt(m.DialerIdle.ValueInt64(), 10)
	}
	if diags.HasError() {
		return diags
	}
	if err := r.converge(ctx, desired.Interface, desired, true); err != nil {
		diags.AddError("Error writing PPP settings", err.Error())
		return diags
	}
	m.ID = m.Interface
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *pppInterfaceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *pppInterfaceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *pppInterfaceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var p *client.PPPInterface
	err := validatePPPInterface(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			p, err = client.RunningPPPInterface(cfg, id.ValueString())
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading PPP settings", err.Error())
		return
	}
	if p == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := pppInterfaceModel{
		ID: id, Interface: id,
		Encapsulation: types.BoolValue(p.Encapsulation), HeaderCompression: types.BoolValue(p.HeaderCompression),
		Multilink: types.BoolValue(p.Multilink), Keepalive: types.BoolValue(!p.NoKeepalive),
		Autodetect: split(p.Autodetect), PeerPools: split(p.PeerPools), Authentication: split(p.Authentication), IPCPDNS: split(p.IPCPDNS),
		Compress: stringOrNull(p.Compress), AsyncMode: stringOrNull(p.AsyncMode), GroupRange: stringOrNull(p.GroupRange),
	}
	if p.DialerIdleTimeout != "" {
		n, err := strconv.ParseInt(p.DialerIdleTimeout, 10, 64)
		if err != nil {
			resp.Diagnostics.AddError("Error reading PPP settings", "ios: the dialer idle-timeout of "+p.Interface+" is not a number")
			return
		}
		m.DialerIdle = types.Int64Value(n)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *pppInterfaceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := id.ValueString()
	if err := r.converge(ctx, name, client.PPPInterface{Interface: name}, false); err != nil {
		resp.Diagnostics.AddError("Error removing PPP settings", err.Error())
	}
}
