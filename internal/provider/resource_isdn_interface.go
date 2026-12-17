package provider

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*isdnInterfaceResource)(nil)
	_ resource.ResourceWithImportState = (*isdnInterfaceResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*isdnInterfaceResource)(nil)
)

type isdnInterfaceResource struct {
	cfg *Config
}

// noIncomingVoice is incoming_voice of a D channel without the line.
const noIncomingVoice = "none"

type isdnInterfaceModel struct {
	ID            types.String `tfsdk:"id"`
	Interface     types.String `tfsdk:"interface"`
	SwitchType    types.String `tfsdk:"switch_type"`
	IncomingVoice types.String `tfsdk:"incoming_voice"`
	CDP           types.Bool   `tfsdk:"cdp"`
	Description   types.String `tfsdk:"description"`
	Emulate       types.String `tfsdk:"protocol_emulate"`
	CallingName   types.Bool   `tfsdk:"calling_name"`
	NegotiateB    types.Bool   `tfsdk:"negotiate_bchan"`
	SendAlerting  types.Bool   `tfsdk:"send_alerting"`
	DisplayIE     types.Bool   `tfsdk:"outgoing_display_ie"`
	Connected     types.Bool   `tfsdk:"outgoing_connected_number"`
	NumberMaps    types.List   `tfsdk:"number_maps"`
	Unnumbered    types.String `tfsdk:"ip_unnumbered"`
	T310          types.Int64  `tfsdk:"t310_timeout"`
	Integrate     types.Bool   `tfsdk:"integrate_calltype_all"`
	Address       types.String `tfsdk:"ipv4_address"`
}

// NewISDNInterfaceResource returns the ios_isdn_interface resource.
func NewISDNInterfaceResource() resource.Resource {
	return &isdnInterfaceResource{}
}

func (r *isdnInterfaceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_isdn_interface"
}

func (r *isdnInterfaceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	flag := func(desc string, def bool) schema.BoolAttribute {
		return schema.BoolAttribute{
			Optional:    true,
			Computed:    true,
			Description: desc,
			Default:     booldefault.StaticBool(def),
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages the ISDN settings of a PRI's interface, such as `Serial0/0/0:23`. " +
			"The `pri_group_timeslots` of an `ios_controller_t1` makes the interface, so creating this resource takes over one that must already be there, " +
			"and destroying it returns the settings below to what a new PRI has. Settings this resource does not have are left as they are.\n\n" +
			"Changing the `pri_group_timeslots` of the controller makes the interface anew, without these settings: the next apply puts back those the configuration has, " +
			"",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The interface.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"interface": schema.StringAttribute{
				Required:      true,
				Description:   "The interface: `Serial`, the controller and `:23`, as in `Serial0/0/0:23`. Changing it clears the old interface and takes over the new one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a PRI's interface", check: validateISDNInterface}},
			},
			"switch_type": schema.StringAttribute{
				Optional: true,

				Description: "The switch type, such as `primary-ni`. A new PRI starts with the one of `ios_isdn_switch_type`, but does not follow it later. " +
					"Omit it for the one of `ios_isdn_switch_type`.",

				Validators: []validator.String{stringFunc{desc: "must be an ISDN switch type", check: validateSwitchType}},
			},
			"incoming_voice": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString(client.DefaultIncomingVoice),
				Description: "How incoming voice calls are handled: `voice`, `modem` to send them to the modems, or `none` for no `isdn incoming-voice` line, " +
					"as on a D channel that takes data calls. Defaults to `voice`, or to `none` with `integrate_calltype_all`, " +
					"with which the router does not take `voice`.",
				Validators: []validator.String{stringFunc{desc: "must be voice or modem", check: func(s string) error {
					if s != "voice" && s != "modem" && s != noIncomingVoice {
						return fmt.Errorf("%q must be voice, modem or none", s)
					}
					return nil
				}}},
			},
			"cdp": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether CDP runs on the interface. Defaults to false.",
			},
			"description": schema.StringAttribute{
				Optional:    true,
				Description: "A description. Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
			},
			"protocol_emulate": defaulted(choice("The side of the line the router plays (`isdn protocol-emulate`): `user`, as towards a carrier and the router's default, or `network`, as towards a PBX. "+
				"One end of the line must be each, or no calls pass. Defaults to `user`.", client.EmulateUser, client.EmulateNetwork), client.EmulateUser),
			"calling_name":              flag("Whether the caller's name is sent along (`isdn supp-service name calling`).", false),
			"negotiate_bchan":           flag("Whether the router takes another B channel than the one it asked for (`isdn negotiate-bchan`). One with options, such as `resend-setup`, is an error.", false),
			"send_alerting":             flag("Whether the caller is told that the phone rings before the call is answered (`isdn send-alerting`).", false),
			"outgoing_display_ie":       flag("Whether the display information element is sent; false is `no isdn outgoing display-ie`.", true),
			"outgoing_connected_number": flag("Whether the connected number is sent; false is `no isdn outgoing ie connected-number`.", true),
			"ip_unnumbered": schema.StringAttribute{
				Optional:    true,
				Description: "The interface whose address a D channel that carries data borrows (`ip unnumbered`). Omit it for no address.",
				Validators:  []validator.String{stringFunc{desc: "must be the full name of an interface", check: validateInterface}},
			},
			"ipv4_address": schema.StringAttribute{
				Optional: true,
				Description: "The channel's own address and the length of its network, such as `192.0.2.1/24`. Omit it for none. " +
					"It cannot be used together with `ip_unnumbered`. Secondary addresses are not managed.",
				Validators: []validator.String{stringFunc{desc: "must be an IPv4 address with a length", check: validatePrefix}},
			},
			"t310_timeout": schema.Int64Attribute{
				Optional:    true,
				Description: "How many milliseconds a call may stay proceeding (`isdn timer T310`). Omit it for the router's default.",
				Validators:  []validator.Int64{positive{}},
			},
			"integrate_calltype_all": flag("Whether the B channels take data calls as well as voice (`isdn integrate calltype all`). The router drops `isdn incoming-voice voice` when this is turned on.", false),
			"number_maps": schema.ListAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Description: "The numbering plan and type given to numbers (`isdn map address`), each as IOS shows it after `address`, " +
					"such as `.* plan isdn type national`, in the router's order. Omit it for none.",
				Default:    listdefault.StaticValue(stringList(nil)),
				Validators: []validator.List{numberMapList{}},
			},
		},
	}
}

func (r *isdnInterfaceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *isdnInterfaceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *isdnInterfaceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *isdnInterfaceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var isdnInterfaceRe = regexp.MustCompile(`^Serial\d+(/\d+){1,2}:(23|15)$`)

func validateISDNInterface(s string) error {
	if !isdnInterfaceRe.MatchString(s) {
		return fmt.Errorf("%q must be a PRI's interface, such as Serial0/0/0:23", s)
	}
	return nil
}

func stringList(s []string) types.List {
	values := make([]attr.Value, len(s))
	for i, v := range s {
		values[i] = types.StringValue(v)
	}
	return types.ListValueMust(types.StringType, values)
}

func validatePrefix(s string) error {
	if p, err := netip.ParsePrefix(s); err != nil || !p.Addr().Is4() {
		return fmt.Errorf("%q must be an IPv4 address with the length of its network, such as 192.0.2.1/24", s)
	}
	return nil
}

func (r *isdnInterfaceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m isdnInterfaceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !m.Address.IsNull() && !m.Unnumbered.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("ipv4_address"), "Invalid setting", "an interface has an ipv4_address or is ip_unnumbered, not both")
	}
	if m.Integrate.ValueBool() && m.IncomingVoice.ValueString() == client.DefaultIncomingVoice {
		resp.Diagnostics.AddAttributeError(path.Root("incoming_voice"), "Invalid setting", "with integrate_calltype_all the router takes modem or none, not voice")
	}
}

// ModifyPlan gives incoming_voice the only default a D channel with
// integrated call types can have.
func (r *isdnInterfaceResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var configured types.String
	var integrate types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("incoming_voice"), &configured)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("integrate_calltype_all"), &integrate)...)
	if configured.IsNull() && integrate.ValueBool() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("incoming_voice"), noIncomingVoice)...)
	}
}

// numberMapList checks the entries of number_maps.
type numberMapList struct{}

func (numberMapList) Description(context.Context) string {
	return "each entry must be an address and what it is mapped to"
}

func (v numberMapList) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (numberMapList) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	for i, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() {
			continue
		}
		if err := validateNumberMap(s.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Invalid number map", err.Error())
		}
	}
}

func validateNumberMap(s string) error {
	if err := validateText(s); err != nil {
		return err
	}
	if len(strings.Fields(s)) < 2 {
		return fmt.Errorf("%q must be an address and what it is mapped to, such as \".* plan isdn type national\"", s)
	}
	return nil
}

func isdnInterfaceState(i client.ISDNInterface) isdnInterfaceModel {
	return isdnInterfaceModel{
		ID:            types.StringValue(i.Interface),
		Interface:     types.StringValue(i.Interface),
		SwitchType:    stringOrNull(i.SwitchType),
		IncomingVoice: types.StringValue(cmp.Or(i.IncomingVoice, noIncomingVoice)),
		CDP:           types.BoolValue(i.CDP),
		Description:   stringOrNull(i.Description),
		Emulate:       types.StringValue(i.Emulate),
		CallingName:   types.BoolPointerValue(i.CallingName),
		NegotiateB:    types.BoolPointerValue(i.NegotiateB),
		SendAlerting:  types.BoolPointerValue(i.SendAlerting),
		DisplayIE:     types.BoolPointerValue(i.DisplayIE),
		Connected:     types.BoolPointerValue(i.ConnectedNumber),
		NumberMaps:    stringList(i.NumberMaps),
		Unnumbered:    stringOrNull(i.Unnumbered),
		T310:          numberOrNull(i.T310),
		Integrate:     types.BoolValue(i.IntegrateCalltype),
		Address:       stringOrNull(i.Address),
	}
}

// write is Create and Update.
func (r *isdnInterfaceResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m isdnInterfaceModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.ISDNInterface{
		Interface:     m.Interface.ValueString(),
		SwitchType:    m.SwitchType.ValueString(),
		IncomingVoice: strings.TrimPrefix(m.IncomingVoice.ValueString(), noIncomingVoice),
		CDP:           m.CDP.ValueBool(),
		Description:   m.Description.ValueString(),
		Emulate:       m.Emulate.ValueString(),
		CallingName:   boolOrNil(m.CallingName),
		NegotiateB:    boolOrNil(m.NegotiateB),

		SendAlerting:    boolOrNil(m.SendAlerting),
		DisplayIE:       boolOrNil(m.DisplayIE),
		ConnectedNumber: boolOrNil(m.Connected),

		Address:    m.Address.ValueString(),
		Unnumbered: m.Unnumbered.ValueString(), T310: numberText(m.T310), IntegrateCalltype: m.Integrate.ValueBool(),
	}
	if !m.NumberMaps.IsUnknown() && !m.NumberMaps.IsNull() {
		// Not nil even when empty, which leaves them alone.
		desired.NumberMaps = []string{}
		diags.Append(m.NumberMaps.ElementsAs(ctx, &desired.NumberMaps, false)...)
		if diags.HasError() {
			return diags
		}
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "interface "+desired.Interface, func(cfg client.Lines) (string, error) {
			current, err := client.RunningISDNInterface(cfg, desired.Interface)
			if err != nil {
				return "", err
			}
			if current == nil {
				return "", fmt.Errorf("ios: the router has no interface %s; the pri-group of its T1 controller makes it", desired.Interface)
			}
			want := desired
			if want.SwitchType == "" {
				if want.SwitchType, err = client.RunningISDNSwitchType(cfg); err != nil {
					return "", err
				}
			}
			return client.BuildISDNInterfaceConfig(*current, want), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing ISDN interface", err.Error())
		return diags
	}
	// Some settings may be ones the configuration left to the router.
	now, err := r.read(ctx, desired.Interface)
	if err != nil || now == nil {
		diags.AddError("Error reading ISDN interface", fmt.Sprintf("after the change: %v", err))
		return diags
	}
	planned := m.SwitchType
	m = isdnInterfaceState(*now)
	// Left out, it stays out of the state, though the router shows one.
	m.SwitchType = planned
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

// read returns nil when there is none.
func (r *isdnInterfaceResource) read(ctx context.Context, name string) (x *client.ISDNInterface, err error) {
	err = useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		x, err = client.RunningISDNInterface(cfg, name)
		return err
	})
	return x, err
}

func (r *isdnInterfaceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An import takes the id as the user typed it.
	err := validateISDNInterface(id.ValueString())
	var x *client.ISDNInterface
	if err == nil {
		x, err = r.read(ctx, id.ValueString())
	}
	// A switch type left out is the router's one, and stays out of the
	// state while the interface has it.
	var prior types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("switch_type"), &prior)...)
	var global string
	if err == nil && x != nil && prior.IsNull() {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			global, err = client.RunningISDNSwitchType(cfg)
			return err
		})
		if err == nil && x.SwitchType == global {
			x.SwitchType = ""
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading ISDN interface", err.Error())
		return
	}
	if x == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := isdnInterfaceState(*x)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete clears the settings. One that is gone has none left.
func (r *isdnInterfaceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := id.ValueString()
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "interface "+name, func(cfg client.Lines) (string, error) {
			return client.BuildISDNInterfaceClear(cfg, name)
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error clearing ISDN interface", err.Error())
	}
}
