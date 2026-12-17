package provider

import (
	"context"
	"fmt"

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
	_ resource.ResourceWithConfigure   = (*servicesResource)(nil)
	_ resource.ResourceWithImportState = (*servicesResource)(nil)
)

type servicesResource struct {
	cfg *Config
}

type servicesModel struct {
	ID                 types.String `tfsdk:"id"`
	PasswordEncryption types.Bool   `tfsdk:"password_encryption"`
	SourceRoute        types.Bool   `tfsdk:"ip_source_route"`
	LogTimestamps      types.String `tfsdk:"timestamps_log"`
	DebugTimestamps    types.String `tfsdk:"timestamps_debug"`
	CEF                types.Bool   `tfsdk:"ip_cef"`
	IPv6CEF            types.Bool   `tfsdk:"ipv6_cef"`
	ForwardND          types.Bool   `tfsdk:"ip_forward_protocol_nd"`
	FrameRelay         types.Bool   `tfsdk:"frame_relay_switching"`
	Multilink          types.String `tfsdk:"multilink_bundle_name"`
	ModemCountry       types.String `tfsdk:"modem_country"`
}

// servicesID is the id of the one ios_services.
const servicesID = "services"

// NewServicesResource returns the ios_services resource.
func NewServicesResource() resource.Resource { return &servicesResource{} }

func (r *servicesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_services"
}

func (r *servicesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	timestamps := func(of string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional: true,
			Computed: true,
			Description: "The time in front of " + of + ": `uptime`, the time since the router started; `datetime`, the time of its clock; or `none`, which is the default. " +
				"After `datetime` may come, in this order, `msec`, `localtime` (rather than UTC), `show-timezone` and `year`, as in `datetime msec localtime`.",
			Default:    stringdefault.StaticString(client.NoTimestamps),
			Validators: []validator.String{stringFunc{desc: "must be uptime, none, or datetime and its options", check: validateTimestamps}},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages the general services of the router (`service`): whether it hides passwords in its configuration, and the time in front of its messages; and whether it follows source routes. " +
			"There is one per router, so declare this resource once. " +
			"**A setting that is left out is removed**; other services stay as they are.\n\n" +
			"**Destroying it removes all the settings below** from the router.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + servicesID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"password_encryption": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Description: "Whether passwords are stored in type 7 form (`service password-encryption`). **That form can be turned back into the password** by anyone who reads the configuration: " +
					"it only keeps passwords from being read over a shoulder. Turning it on changes the passwords that are there, and turning it off does not change them back.",
				Default: booldefault.StaticBool(false),
			},
			"ip_source_route": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				Description: "Whether the router follows the route a packet's sender put in it (`ip source-route`). " +
					"A sender can use that to get around the router's own routes. Defaults to false, which removes the line.",
			},
			"ip_cef": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				Description: "Whether IPv4 packets are switched by CEF (`ip cef`). Defaults to true, as routers do.",
			},
			"ipv6_cef": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether IPv6 packets are switched by CEF (`ipv6 cef`). Defaults to false.",
			},
			"ip_forward_protocol_nd": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				Description: "Whether Sun network disk broadcasts are forwarded where `ip helper-address` says (`ip forward-protocol nd`). Defaults to true, as routers do.",
			},
			"frame_relay_switching": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether the router switches frame relay between its interfaces (`frame-relay switching`), which `ios_frame_relay_interface` needs to be the `dce` side. Defaults to false.",
			},
			"multilink_bundle_name": schema.StringAttribute{
				Optional: true, Computed: true,
				PlanModifiers: []planmodifier.String{defaultStringIfPresent{"authenticated"}},
				Description:   "What PPP multilink bundles are named after (`multilink bundle-name`), such as `authenticated`, which is the default where the router shows the line.",
				Validators:    []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
			},
			"modem_country": schema.StringAttribute{
				Optional:    true,
				Description: "The country a modem card is set for (`modem country`), such as `mica usa`. Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
			},
			"timestamps_log":   timestamps("log messages (`service timestamps log`)"),
			"timestamps_debug": timestamps("debug messages (`service timestamps debug`)"),
		},
	}
}

func (r *servicesResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *servicesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *servicesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *servicesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func validateTimestamps(s string) error {
	switch c := client.CanonicalTimestamps(s); {
	case s == client.NoTimestamps, c == s && c != "":
		return nil
	case c != "":
		return fmt.Errorf("%q must be written as %q", s, c)
	}
	return fmt.Errorf("%q must be uptime, none, or datetime with any of msec, localtime, show-timezone and year", s)
}

func (r *servicesResource) read(ctx context.Context, diags *diag.Diagnostics) servicesModel {
	var s client.Services
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		s, err = client.RunningServices(cfg)
		return err
	})
	if err != nil {
		diags.AddError("Error reading the services", err.Error())
	}
	return servicesModel{
		ID:                 types.StringValue(servicesID),
		PasswordEncryption: types.BoolPointerValue(s.PasswordEncryption),
		SourceRoute:        types.BoolPointerValue(s.SourceRoute),
		LogTimestamps:      types.StringValue(s.LogTimestamps),
		DebugTimestamps:    types.StringValue(s.DebugTimestamps),
		CEF:                types.BoolPointerValue(s.CEF),
		IPv6CEF:            types.BoolPointerValue(s.IPv6CEF),
		ForwardND:          types.BoolPointerValue(s.ForwardND),
		FrameRelay:         types.BoolPointerValue(s.FrameRelaySwitching),
		Multilink:          optionalString(s.MultilinkBundleName),
		ModemCountry:       optionalString(s.ModemCountry),
	}
}

// write is Create and Update.
func (r *servicesResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m servicesModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	// A value that is not known is one the configuration leaves to the
	// router.
	desired := client.Services{LogTimestamps: m.LogTimestamps.ValueString(), DebugTimestamps: m.DebugTimestamps.ValueString()}
	if !m.PasswordEncryption.IsNull() && !m.PasswordEncryption.IsUnknown() {
		desired.PasswordEncryption = m.PasswordEncryption.ValueBoolPointer()
	}
	desired.SourceRoute = m.SourceRoute.ValueBoolPointer()
	desired.CEF, desired.IPv6CEF = m.CEF.ValueBoolPointer(), m.IPv6CEF.ValueBoolPointer()
	if !m.Multilink.IsUnknown() {
		name := m.Multilink.ValueString()
		desired.MultilinkBundleName = &name
	}
	desired.ForwardND = m.ForwardND.ValueBoolPointer()
	desired.FrameRelaySwitching = m.FrameRelay.ValueBoolPointer()
	country := m.ModemCountry.ValueString()
	desired.ModemCountry = &country
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the services", func(cfg client.Lines) (string, error) {
			current, err := client.RunningServices(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildServicesConfig(current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing the services", err.Error())
		return diags
	}
	m = r.read(ctx, &diags)
	if diags.HasError() {
		return diags
	}
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *servicesResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	m := r.read(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete removes every setting of the resource.
func (r *servicesResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	// The router's own settings for what it has on by default.
	off, on, none, authenticated := false, true, "", "authenticated"
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the services", func(cfg client.Lines) (string, error) {
			current, err := client.RunningServices(cfg)
			if err != nil {
				return "", err
			}
			desired := client.Services{
				PasswordEncryption: &off, SourceRoute: &off, LogTimestamps: client.NoTimestamps, DebugTimestamps: client.NoTimestamps,
				CEF: &on, IPv6CEF: &off, ForwardND: &on, FrameRelaySwitching: &off, ModemCountry: &none,
			}
			if current.MultilinkBundleName != nil && *current.MultilinkBundleName != "" {
				desired.MultilinkBundleName = &authenticated
			}
			return client.BuildServicesConfig(current, desired), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing the services", err.Error())
	}
}

// optionalString is null for a setting that is not there.
func optionalString(s *string) types.String {
	if s == nil {
		return types.StringNull()
	}
	return stringOrNull(*s)
}
