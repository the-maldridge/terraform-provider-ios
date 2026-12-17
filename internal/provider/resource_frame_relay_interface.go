package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*frameRelayResource)(nil)
	_ resource.ResourceWithImportState = (*frameRelayResource)(nil)
)

type frameRelayResource struct {
	cfg *Config
}

type frameRelayModel struct {
	ID        types.String            `tfsdk:"id"`
	Interface types.String            `tfsdk:"interface"`
	IETF      types.Bool              `tfsdk:"ietf"`
	IntfType  types.String            `tfsdk:"intf_type"`
	LMIType   types.String            `tfsdk:"lmi_type"`
	Routes    map[string]frRouteModel `tfsdk:"routes"`
}

type frRouteModel struct {
	Interface types.String `tfsdk:"interface"`
	DLCI      types.Int64  `tfsdk:"dlci"`
}

var frRouteType = types.ObjectType{AttrTypes: map[string]attr.Type{"interface": types.StringType, "dlci": types.Int64Type}}

// NewFrameRelayInterfaceResource returns the ios_frame_relay_interface
// resource.
func NewFrameRelayInterfaceResource() resource.Resource { return &frameRelayResource{} }

func (r *frameRelayResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_frame_relay_interface"
}

// frRoutes checks the incoming DLCIs that routes are keyed by.
type frRoutes struct{}

func (frRoutes) Description(context.Context) string               { return "keys must be DLCIs from 16 to 1007" }
func (v frRoutes) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v frRoutes) ValidateMap(ctx context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	for k := range req.ConfigValue.Elements() {
		if n, err := strconv.Atoi(k); err != nil || n < 16 || n > 1007 || strconv.Itoa(n) != k {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid DLCI", fmt.Sprintf("%q must be a number from 16 to 1007", k))
		}
	}
}

func (r *frameRelayResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	lmi := choice("How the two ends manage the link (`frame-relay lmi-type`): `cisco`, `ansi` or `q933a`. Omit it to have the router find out.", "cisco", "ansi", "q933a")
	lmi.Computed = false
	resp.Schema = schema.Schema{
		Description: "Manages frame relay on a serial interface (`encapsulation frame-relay`), such as that of a channel group. " +
			"Creating this resource gives the interface that encapsulation, and destroying it takes it off again with the settings below. " +
			"Other `frame-relay` settings are left as they are. " +
			"Switching frames between interfaces needs `frame_relay_switching` of `ios_services`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The interface.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"interface": schema.StringAttribute{
				Required:      true,
				Description:   "The interface, such as `Serial0/1/2:1`. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be the full name of an interface", check: validateInterface}},
			},
			"ietf": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether frames are wrapped as RFC 1490 says rather than as Cisco does (`encapsulation frame-relay IETF`). Defaults to false.",
			},
			"intf_type": defaulted(choice("The side of the link (`frame-relay intf-type`): `dte`, `dce` or `nni`. Defaults to `dte`.",
				client.FrameRelayDTE, client.FrameRelayDCE, client.FrameRelayNNI), client.FrameRelayDTE),
			"lmi_type": lmi,
			"routes": schema.MapNestedAttribute{
				Optional: true,
				Computed: true,
				Default:  mapdefault.StaticValue(types.MapValueMust(frRouteType, nil)),
				Description: "Where the frames of each DLCI that comes in here go (`frame-relay route`), by that DLCI. " +
					"Needs `intf_type` `dce` or `nni`. Omit it for none.",
				Validators: []validator.Map{frRoutes{}},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"interface": schema.StringAttribute{
						Required:    true,
						Description: "The interface they leave by.",
						Validators:  []validator.String{stringFunc{desc: "must be the full name of an interface", check: validateInterface}},
					},
					"dlci": schema.Int64Attribute{Required: true, Description: "The DLCI they have there.", Validators: []validator.Int64{between{16, 1007}}},
				}},
			},
		},
	}
}

func (r *frameRelayResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var routes types.Map
	var side types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("routes"), &routes)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("intf_type"), &side)...)
	if len(routes.Elements()) > 0 && !side.IsUnknown() && (side.IsNull() || side.ValueString() == client.FrameRelayDTE) {
		resp.Diagnostics.AddAttributeError(path.Root("routes"), "Invalid setting", "routes need intf_type dce or nni")
	}
}

func (r *frameRelayResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *frameRelayResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// write is Create and Update.
func (r *frameRelayResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m frameRelayModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.FrameRelay{
		Interface: m.Interface.ValueString(), IETF: m.IETF.ValueBool(), IntfType: m.IntfType.ValueString(),
		LMIType: m.LMIType.ValueString(), Routes: map[int]client.FrameRelayRoute{},
	}
	for k, v := range m.Routes {
		// frRoutes has checked that it is a number.
		n, err := strconv.Atoi(k)
		if err != nil {
			diags.AddError("Invalid DLCI", err.Error())
			return diags
		}
		desired.Routes[n] = client.FrameRelayRoute{Interface: v.Interface.ValueString(), DLCI: int(v.DLCI.ValueInt64())}
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "frame relay on "+desired.Interface, func(cfg client.Lines) (string, error) {
			block, err := cfg.One("interface", desired.Interface)
			if err != nil {
				return "", err
			}
			if block == nil {
				return "", fmt.Errorf("ios: the router has no interface %s", desired.Interface)
			}
			current, err := client.RunningFrameRelay(cfg, desired.Interface)
			if err != nil {
				return "", err
			}
			return client.BuildFrameRelayConfig(current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing frame relay", err.Error())
		return diags
	}
	m.ID = m.Interface
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *frameRelayResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *frameRelayResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *frameRelayResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var f *client.FrameRelay
	// An import takes the id as the user typed it.
	err := validateInterface(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			f, err = client.RunningFrameRelay(cfg, id.ValueString())
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading frame relay", err.Error())
		return
	}
	if f == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := frameRelayModel{
		ID: id, Interface: id, IETF: types.BoolValue(f.IETF), IntfType: types.StringValue(f.IntfType),
		LMIType: stringOrNull(f.LMIType), Routes: map[string]frRouteModel{},
	}
	for in, route := range f.Routes {
		m.Routes[strconv.Itoa(in)] = frRouteModel{Interface: types.StringValue(route.Interface), DLCI: types.Int64Value(int64(route.DLCI))}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *frameRelayResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := id.ValueString()
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "frame relay on "+name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningFrameRelay(cfg, name)
			if err != nil {
				return "", err
			}
			return client.BuildFrameRelayDelete(current), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing frame relay", err.Error())
	}
}
