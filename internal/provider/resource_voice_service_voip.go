package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*voiceServiceVoIPResource)(nil)
	_ resource.ResourceWithImportState = (*voiceServiceVoIPResource)(nil)
)

type voiceServiceVoIPResource struct {
	cfg *Config
}

type voiceServiceVoIPModel struct {
	ID               types.String `tfsdk:"id"`
	TrustedAddresses types.Set    `tfsdk:"trusted_addresses"`
	AllowConnections types.Set    `tfsdk:"allow_connections"`
	BindControl      types.String `tfsdk:"bind_control_interface"`
	BindMedia        types.String `tfsdk:"bind_media_interface"`
	FaxProtocol      types.String `tfsdk:"fax_protocol"`
	RedirectIP2IP    types.Bool   `tfsdk:"redirect_ip2ip"`
}

// voiceServiceVoIPID is the id of the one ios_voice_service_voip.
const voiceServiceVoIPID = "voice-service-voip"

// NewVoiceServiceVoIPResource returns the ios_voice_service_voip
// resource.
func NewVoiceServiceVoIPResource() resource.Resource {
	return &voiceServiceVoIPResource{}
}

func (r *voiceServiceVoIPResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_service_voip"
}

func (r *voiceServiceVoIPResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	list := func(desc, must string, check func(string) error) schema.SetAttribute {
		return schema.SetAttribute{
			Optional:    true,
			Computed:    true,
			ElementType: types.StringType,
			Description: desc,
			Default:     setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
			Validators:  []validator.Set{eachString{desc: must, check: check}},
		}
	}
	iface := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Description: desc + " The full name, such as `FastEthernet0/0`. The router refuses to change it during a SIP call.",
			Validators:  []validator.String{stringFunc{desc: "must be the full name of an interface", check: validateInterface}},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages the settings for all VoIP calls (`voice service voip`). " +
			"There is one per router, so declare this resource once. " +
			"**A setting that is left out is removed. A list is the whole list**: what it does not hold is removed, also when the resource is created. " +
			"Destroying it removes all the settings below.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + voiceServiceVoIPID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"trusted_addresses": list("The IPv4 addresses and networks that may place VoIP calls through the router (`ip address trusted list`), such as `192.0.2.10` or `192.0.2.0/24`. "+
				"The router also trusts the session targets of its VoIP dial peers. Whoever is on this list can run up a phone bill.",
				"must be IPv4 addresses or networks", validateTrustedAddress),
			"allow_connections": list("Which calls the router may connect from one VoIP leg to another (`allow-connections`), such as `sip to sip` or `h323 to sip`.",
				"must be such as \"sip to h323\"", validateConnection),
			"fax_protocol": schema.StringAttribute{
				Optional: true,

				Description: "How faxes are sent, for dial peers that do not say (`fax protocol`), as IOS shows it: `none`, `cisco`, `pass-through g711ulaw`, or `t38` with all its parameters. " +
					"One that is the router's default is not shown, and must be left out.",

				Validators: []validator.String{stringFunc{desc: "must be a fax protocol", check: validateFaxProtocol}},
			},
			"redirect_ip2ip": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether a call that is redirected is passed on (`redirect ip2ip`). Defaults to false.",
			},
			"bind_control_interface": iface("The interface whose address SIP signalling uses."),
			"bind_media_interface":   iface("The interface whose address the audio of SIP calls uses."),
		},
	}
}

func (r *voiceServiceVoIPResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *voiceServiceVoIPResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// validateTrustedAddress takes only the form the state holds.
func validateTrustedAddress(s string) error {
	want, err := client.TrustedAddress(s)
	if err == nil && want != s {
		err = fmt.Errorf("%q must be written as %q", s, want)
	}
	return err
}

var (
	connectionRe = regexp.MustCompile(`^(h323|sip) to (h323|sip)$`)
	faxRe        = regexp.MustCompile(`^(none|cisco|pass-through g711[ua]law|t38( [a-z0-9-]+)*)$`)
	interfaceRe  = regexp.MustCompile(`^[A-Z][A-Za-z-]{2,}\d+(/\d+)*(\.\d+)?(:\d+)?$`)
)

func validateConnection(s string) error {
	if !connectionRe.MatchString(s) {
		return fmt.Errorf("%q must be \"A to B\", where A and B are h323 or sip", s)
	}
	return nil
}

func validateFaxProtocol(s string) error {
	if !faxRe.MatchString(s) {
		return fmt.Errorf("%q must be none, cisco, \"pass-through g711ulaw\", \"pass-through g711alaw\" or t38 with its parameters", s)
	}
	return nil
}

func validateInterface(s string) error {
	if !interfaceRe.MatchString(s) {
		return fmt.Errorf("%q must be the full name of an interface, such as FastEthernet0/0", s)
	}
	return nil
}

// eachString applies check to every string of a set.
type eachString struct {
	desc  string
	check func(string) error
}

var _ validator.Set = eachString{}

func (v eachString) Description(context.Context) string         { return v.desc }
func (v eachString) MarkdownDescription(context.Context) string { return v.desc }

func (v eachString) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	for _, e := range req.ConfigValue.Elements() {
		s, ok := e.(basetypes.StringValue)
		if !ok || s.IsUnknown() {
			continue
		}
		if err := v.check(s.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", err.Error())
		}
	}
}

// change sends what build makes of the running settings.
func (r *voiceServiceVoIPResource) change(ctx context.Context, build func(client.VoiceServiceVoIP) string) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "voice service voip", func(cfg client.Lines) (string, error) {
			current, err := client.RunningVoiceServiceVoIP(cfg)
			if err != nil {
				return "", err
			}
			return build(current), nil
		})
	})
}

// read returns the state. There is always one: a router without any of
// the settings is one a configuration can ask for.
func (r *voiceServiceVoIPResource) read(ctx context.Context, diags *diag.Diagnostics) (m voiceServiceVoIPModel) {
	var v client.VoiceServiceVoIP
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		v, err = client.RunningVoiceServiceVoIP(cfg)
		return err
	})
	if err != nil {
		diags.AddError("Error reading voice service voip", err.Error())
		return m
	}
	return voiceServiceVoIPModel{
		ID:               types.StringValue(voiceServiceVoIPID),
		TrustedAddresses: setOfStrings(ctx, types.StringType, v.TrustedAddresses, diags),
		AllowConnections: setOfStrings(ctx, types.StringType, v.AllowConnections, diags),
		BindControl:      stringOrNull(v.BindControl),
		BindMedia:        stringOrNull(v.BindMedia),
		FaxProtocol:      stringOrNull(v.FaxProtocol),
		RedirectIP2IP:    types.BoolValue(v.RedirectIP2IP != nil && *v.RedirectIP2IP),
	}
}

// write is Create and Update.
func (r *voiceServiceVoIPResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m voiceServiceVoIPModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	// A list that is not known is one the configuration leaves to the
	// router: nil, not empty, which would remove every entry.
	list := func(s types.Set) []string {
		if s.IsNull() || s.IsUnknown() {
			return nil
		}
		return stringsFromSet(ctx, s, &diags)
	}
	desired := client.VoiceServiceVoIP{
		TrustedAddresses: list(m.TrustedAddresses),
		AllowConnections: list(m.AllowConnections),
		BindControl:      m.BindControl.ValueString(),
		BindMedia:        m.BindMedia.ValueString(),
		FaxProtocol:      m.FaxProtocol.ValueString(),
		RedirectIP2IP:    boolOrNil(m.RedirectIP2IP),
	}
	if diags.HasError() {
		return diags
	}
	err := r.change(ctx, func(current client.VoiceServiceVoIP) string {
		return client.BuildVoiceServiceVoIPConfig(current, desired)
	})
	if err != nil {
		diags.AddError("Error writing voice service voip", err.Error())
		return diags
	}
	m = r.read(ctx, &diags)
	if diags.HasError() {
		return diags
	}
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *voiceServiceVoIPResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voiceServiceVoIPResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voiceServiceVoIPResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	m := r.read(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *voiceServiceVoIPResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.change(ctx, client.BuildVoiceServiceVoIPClear); err != nil {
		resp.Diagnostics.AddError("Error clearing voice service voip", err.Error())
	}
}
