package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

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
	_ resource.ResourceWithConfigure   = (*voicePortResource)(nil)
	_ resource.ResourceWithImportState = (*voicePortResource)(nil)

	_ resource.ResourceWithValidateConfig = (*voicePortResource)(nil)
)

type voicePortResource struct {
	cfg *Config
}

type voicePortModel struct {
	ID             types.String `tfsdk:"id"`
	Port           types.String `tfsdk:"port"`
	Description    types.String `tfsdk:"description"`
	ConnectionPLAR types.String `tfsdk:"connection_plar"`
	Trunk          types.String `tfsdk:"connection_trunk"`
	Attenuation    types.Int64  `tfsdk:"output_attenuation"`
	StationName    types.String `tfsdk:"station_id_name"`
	StationNumber  types.String `tfsdk:"station_id_number"`
	CallerID       types.Bool   `tfsdk:"caller_id"`
	TranslationIn  types.String `tfsdk:"translation_profile_incoming"`
	TranslationOut types.String `tfsdk:"translation_profile_outgoing"`
	VAD            types.Bool   `tfsdk:"vad"`
	NonLinear      types.Bool   `tfsdk:"non_linear"`
	ComfortNoise   types.Bool   `tfsdk:"comfort_noise"`
	BatteryRev     types.Bool   `tfsdk:"battery_reversal"`
	PlayoutMode    types.String `tfsdk:"playout_delay_mode"`
	RingFrequency  types.Int64  `tfsdk:"ring_frequency"`
	CallDisconnect types.Int64  `tfsdk:"call_disconnect_timeout"`
}

// NewVoicePortResource returns the ios_voice_port resource.
func NewVoicePortResource() resource.Resource {
	return &voicePortResource{}
}

func (r *voicePortResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_port"
}

func (r *voicePortResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	on := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: desc + " Defaults to true, as on the router."}
	}
	profile := func(calls string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Description: "The name of an `ios_voice_translation_profile` for calls that " + calls + " this port. Omit it for none.",
			Validators:  []validator.String{stringFunc{desc: "must be a profile name", check: validateProfileName}},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages the settings of a voice port (`voice-port`): an analog port, or the one a PRI has. " +
			"The hardware makes the ports, so creating this resource takes over a port that must already be there, and destroying it clears the settings below. " +
			"Settings this resource does not have, such as `cptone`, are left as they are. " +
			"The number that rings an analog phone is not set here but with `ios_dial_peer_pots`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The port.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"port": schema.StringAttribute{
				Required: true,
				Description: "The port, such as `1/0/0` for an analog port or `0/0/0:23` for a PRI. The `ios_voice_ports` data source lists them. " +
					"Changing it clears the old port and takes over the new one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a voice port", check: validateVoicePort}},
			},
			"description": schema.StringAttribute{
				Optional:    true,
				Description: "A description. Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
			},
			"connection_plar": schema.StringAttribute{
				Optional: true,
				Description: "The number called as soon as the phone is lifted, without a dial tone (`connection plar`). Omit it for none. " +
					"Conflicts with `connection_trunk`. A port with another kind of `connection`, such as `tie-line`, is an error.",
				Validators: []validator.String{stringFunc{desc: "must be a phone number", check: validatePLARNumber}},
			},
			"connection_trunk": schema.StringAttribute{
				Optional: true,
				Description: "The number of a permanent trunk the port is tied to (`connection trunk`). Omit it for none. " +
					"Conflicts with `connection_plar`. The router may apply a change only after the port is shut down and brought up again, which this resource does not do.",
				Validators: []validator.String{stringFunc{desc: "must be a phone number", check: validatePLARNumber}},
			},
			"output_attenuation": schema.Int64Attribute{
				Optional: true,
				Description: "By how many dB the sound sent out of the port is lowered, from -6 to 14; a negative number makes it louder. Omit it for the router's default. " +
					"That default is not the same for every card, and setting it is an error, since the router does not print it.",
				Validators: []validator.Int64{between{-6, 14}},
			},
			"station_id_name": schema.StringAttribute{
				Optional:    true,
				Description: "The name sent as the caller ID of calls from this port (`station-id name`). Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
			},
			"station_id_number": schema.StringAttribute{
				Optional:    true,
				Description: "The number sent as the caller ID of calls from this port (`station-id number`). Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be a phone number", check: validatePLARNumber}},
			},
			"caller_id": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether the phone on an analog port is sent the caller's number and name (`caller-id enable`). Defaults to false, as on the router.",
			},
			"translation_profile_incoming": profile("come in on"),
			"translation_profile_outgoing": profile("go out of"),
			"vad":                          on("Whether voice activity detection stops sending during silence."),
			"non_linear":                   on("Whether the echo canceller removes what is left of an echo (`non-linear`)."),
			"comfort_noise":                on("Whether background noise is played during silence that VAD leaves."),
			"battery_reversal":             on("Whether an analog port reverses the line's polarity to signal that a call was answered or ended."),
			"playout_delay_mode": schema.StringAttribute{
				Optional:    true,
				Description: "`fixed` for a jitter buffer of one size. Omit it for the router's default, one that adapts.",
				Validators: []validator.String{stringFunc{desc: "must be fixed", check: func(s string) error {
					if s != "fixed" {
						return fmt.Errorf("%q must be fixed; omit it for the default", s)
					}
					return nil
				}}},
			},
			"ring_frequency": schema.Int64Attribute{
				Optional:    true,
				Description: "The frequency of the ringing of an analog phone, in Hz (`ring frequency`). Which ones there are depends on the card. Omit it for none.",
				Validators:  []validator.Int64{positive{}},
			},
			"call_disconnect_timeout": schema.Int64Attribute{
				Optional:    true,
				Description: "How long, in seconds, the port stays in use after the other end hung up (`timeouts call-disconnect`). Omit it for the router's default.",
				Validators:  []validator.Int64{between{0, 120}},
			},
		},
	}
}

func (r *voicePortResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *voicePortResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// plarNumberRe is like dnNumberRe without ".": a PLAR number is dialled,
// not matched.
var plarNumberRe = regexp.MustCompile(`^\+?[0-9A-D*#]{1,32}$`)

func validatePLARNumber(s string) error {
	if !plarNumberRe.MatchString(s) {
		return fmt.Errorf("%q must be 1 to 32 digits, A-D, * or #, with an optional + first", s)
	}
	return nil
}

func (r *voicePortResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var plar, trunk types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("connection_plar"), &plar)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("connection_trunk"), &trunk)...)
	if !plar.IsNull() && !trunk.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("connection_trunk"), "Invalid voice port settings", "a port has one connection: set connection_plar or connection_trunk, not both")
	}
}

// write is Create and Update.
func (r *voicePortResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m voicePortModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.VoicePort{
		Port: m.Port.ValueString(), Description: m.Description.ValueString(), ConnectionPLAR: m.ConnectionPLAR.ValueString(), ConnectionTrunk: m.Trunk.ValueString(),
		StationName: m.StationName.ValueString(), StationNumber: m.StationNumber.ValueString(), CallerID: m.CallerID.ValueBool(),
	}
	if !m.Attenuation.IsNull() {
		desired.OutputAttenuation = strconv.FormatInt(m.Attenuation.ValueInt64(), 10)
	}
	desired.TranslationIn, desired.TranslationOut = m.TranslationIn.ValueString(), m.TranslationOut.ValueString()
	desired.NoVAD, desired.NoNonLinear = !m.VAD.ValueBool(), !m.NonLinear.ValueBool()
	desired.NoComfortNoise, desired.NoBatteryReversal = !m.ComfortNoise.ValueBool(), !m.BatteryRev.ValueBool()
	desired.PlayoutDelayMode = m.PlayoutMode.ValueString()
	if !m.RingFrequency.IsNull() {
		desired.RingFrequency = strconv.FormatInt(m.RingFrequency.ValueInt64(), 10)
	}
	if !m.CallDisconnect.IsNull() {
		desired.CallDisconnect = strconv.FormatInt(m.CallDisconnect.ValueInt64(), 10)
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "voice-port "+desired.Port, func(cfg client.Lines) (string, error) {
			current, err := client.RunningVoicePort(cfg, desired.Port)
			if err != nil {
				return "", err
			}
			if current == nil {
				return "", fmt.Errorf("ios: the router has no voice-port %s; ports come with the hardware, and a PRI's with the pri-group of its controller", desired.Port)
			}
			return client.BuildVoicePortConfig(*current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing voice port", err.Error())
		return diags
	}
	m.ID = m.Port
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *voicePortResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voicePortResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voicePortResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var p *client.VoicePort
	// An import takes the id as the user typed it.
	err := validateVoicePort(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			p, err = client.RunningVoicePort(cfg, id.ValueString())
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading voice port", err.Error())
		return
	}
	if p == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := voicePortModel{
		ID:             types.StringValue(p.Port),
		Port:           types.StringValue(p.Port),
		Description:    stringOrNull(p.Description),
		ConnectionPLAR: stringOrNull(p.ConnectionPLAR),
		Trunk:          stringOrNull(p.ConnectionTrunk),
		StationName:    stringOrNull(p.StationName),
		StationNumber:  stringOrNull(p.StationNumber),
		CallerID:       types.BoolValue(p.CallerID),
	}
	m.TranslationIn, m.TranslationOut = stringOrNull(p.TranslationIn), stringOrNull(p.TranslationOut)
	m.VAD, m.NonLinear = types.BoolValue(!p.NoVAD), types.BoolValue(!p.NoNonLinear)
	m.ComfortNoise, m.BatteryRev = types.BoolValue(!p.NoComfortNoise), types.BoolValue(!p.NoBatteryReversal)
	m.PlayoutMode = stringOrNull(p.PlayoutDelayMode)
	for _, s := range []struct {
		from string
		to   *types.Int64
	}{{p.RingFrequency, &m.RingFrequency}, {p.CallDisconnect, &m.CallDisconnect}} {
		if s.from == "" {
			continue
		}
		n, err := strconv.ParseInt(s.from, 10, 64)
		if err != nil {
			resp.Diagnostics.AddError("Error reading voice port", fmt.Sprintf("ios: voice-port %s has %q where a number goes", p.Port, s.from))
			return
		}
		*s.to = types.Int64Value(n)
	}
	// RunningVoicePort has checked that it is a number.
	if n, err := strconv.ParseInt(p.OutputAttenuation, 10, 64); err == nil {
		m.Attenuation = types.Int64Value(n)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete clears the settings. A port that is gone, with its card or its
// pri-group, has none left.
func (r *voicePortResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	port := id.ValueString()
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "voice-port "+port, func(cfg client.Lines) (string, error) {
			current, err := client.RunningVoicePort(cfg, port)
			if err != nil || current == nil {
				return "", err
			}
			return client.BuildVoicePortConfig(*current, client.VoicePort{Port: port}), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error clearing voice port", err.Error())
	}
}
