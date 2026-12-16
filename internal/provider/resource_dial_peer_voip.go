package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*dialPeerVoIPResource)(nil)
	_ resource.ResourceWithImportState = (*dialPeerVoIPResource)(nil)

	_ resource.ResourceWithValidateConfig = (*dialPeerVoIPResource)(nil)
)

type dialPeerVoIPResource struct {
	cfg *Config
}

type dialPeerVoIPModel struct {
	ID                 types.String `tfsdk:"id"`
	Tag                types.Int64  `tfsdk:"tag"`
	Description        types.String `tfsdk:"description"`
	DestinationPattern types.String `tfsdk:"destination_pattern"`
	IncomingCalled     types.String `tfsdk:"incoming_called_number"`
	OutboundService    types.String `tfsdk:"outbound_service"`
	SessionProtocol    types.String `tfsdk:"session_protocol"`
	SessionTarget      types.String `tfsdk:"session_target"`
	Codec              types.String `tfsdk:"codec"`
	VAD                types.Bool   `tfsdk:"vad"`
	CodecClass         types.Int64  `tfsdk:"voice_class_codec"`
	TranslationIn      types.String `tfsdk:"translation_profile_incoming"`
	TranslationOut     types.String `tfsdk:"translation_profile_outgoing"`
	Huntstop           types.Bool   `tfsdk:"huntstop"`
	AnswerAddress      types.String `tfsdk:"answer_address"`
	CorlistIn          types.String `tfsdk:"corlist_incoming"`
	CorlistOut         types.String `tfsdk:"corlist_outgoing"`
	IncomingService    types.String `tfsdk:"incoming_service"`
	Shutdown           types.Bool   `tfsdk:"shutdown"`
	SessionTransport   types.String `tfsdk:"session_transport"`
}

// NewDialPeerVoIPResource returns the ios_dial_peer_voip resource.
func NewDialPeerVoIPResource() resource.Resource {
	return &dialPeerVoIPResource{}
}

func (r *dialPeerVoIPResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dial_peer_voip"
}

func (r *dialPeerVoIPResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := dialPeerAttributes()
	word := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Description: desc,
			Validators:  []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
		}
	}
	attrs["outbound_service"] = word("The application that handles calls to this dial peer (`service NAME out-bound`): a `service` under `application`. The router takes any name, so check the spelling. Omit it for none.")
	attrs["session_target"] = word("Where calls go, such as `ipv4:192.0.2.10`, `dns:pbx.example.net`, or `loopback:rtp` for an application on the router.")
	attrs["codec"] = word("The codec, such as `g711ulaw`. Omit it for the router's default, `g729r8`, which must not be given here: the router does not print it.")
	attrs["voice_class_codec"] = schema.Int64Attribute{
		Optional:    true,
		Description: "The `tag` of an `ios_voice_class_codec`, a list of codecs to use in place of `codec`. Omit it for none.",
		Validators:  []validator.Int64{positive{}},
	}
	attrs["session_protocol"] = schema.StringAttribute{
		Optional:    true,
		Description: "`sipv2` for SIP. Omit it for H.323, the router's default.",
		Validators: []validator.String{stringFunc{desc: "must be sipv2", check: func(s string) error {
			if s != "sipv2" {
				return fmt.Errorf("%q must be sipv2; omit it for H.323", s)
			}
			return nil
		}}},
	}
	attrs["session_transport"] = schema.StringAttribute{
		Optional:    true,
		Description: "The transport of SIP (`session transport`): `udp` or `tcp`. Omit it for the router's default.",
		Validators: []validator.String{stringFunc{desc: "must be udp or tcp", check: func(s string) error {
			if s != "udp" && s != "tcp" {
				return fmt.Errorf("%q must be udp or tcp", s)
			}
			return nil
		}}},
	}
	attrs["vad"] = schema.BoolAttribute{
		Optional:    true,
		Computed:    true,
		Default:     booldefault.StaticBool(true),
		Description: "Whether voice activity detection stops sending during silence. Defaults to true, as on the router.",
	}
	resp.Schema = schema.Schema{
		Description: "Manages a VoIP dial peer (`dial-peer voice N voip`): calls to its numbers go to another system over IP, or to an application on the router. " +
			"Creating one that already exists adopts it and changes only what differs. " +
			"Settings this resource does not have, such as `preference`, are left as they are, but destroying it removes the whole dial peer.",
		Attributes: attrs,
	}
}

func (r *dialPeerVoIPResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *dialPeerVoIPResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *dialPeerVoIPResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m dialPeerVoIPModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !m.Codec.IsNull() && !m.Codec.IsUnknown() && !m.CodecClass.IsNull() && !m.CodecClass.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("voice_class_codec"), "Invalid value", "codec and voice_class_codec cannot both be set: a dial peer has one codec or a list of them")
	}
}

// write is Create and Update. A create that failed half way leaves a
// dial peer the next apply adopts.
func (r *dialPeerVoIPResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m dialPeerVoIPModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	p := client.DialPeer{
		Tag:                  int(m.Tag.ValueInt64()),
		Kind:                 client.DialPeerVoIP,
		Description:          m.Description.ValueString(),
		DestinationPattern:   m.DestinationPattern.ValueString(),
		IncomingCalledNumber: m.IncomingCalled.ValueString(),
		TranslationIn:        m.TranslationIn.ValueString(),
		TranslationOut:       m.TranslationOut.ValueString(),
		Huntstop:             m.Huntstop.ValueBool(),
		OutboundService:      m.OutboundService.ValueString(),
		SessionProtocol:      m.SessionProtocol.ValueString(),
		SessionTarget:        m.SessionTarget.ValueString(),
		Codec:                m.Codec.ValueString(),
		NoVAD:                !m.VAD.ValueBool(),
		AnswerAddress:        m.AnswerAddress.ValueString(),
		CorlistIn:            m.CorlistIn.ValueString(),
		CorlistOut:           m.CorlistOut.ValueString(),
		IncomingService:      m.IncomingService.ValueString(),
		Shutdown:             m.Shutdown.ValueBool(),
		SessionTransport:     m.SessionTransport.ValueString(),
	}
	if !m.CodecClass.IsNull() {
		p.CodecClass = strconv.FormatInt(m.CodecClass.ValueInt64(), 10)
	}
	if err := writeDialPeer(ctx, r.cfg, p); err != nil {
		diags.AddError("Error writing dial peer", err.Error())
		return diags
	}
	m.ID = dialPeerID(p.Tag)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *dialPeerVoIPResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dialPeerVoIPResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dialPeerVoIPResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := readDialPeer(ctx, r.cfg, id, client.DialPeerVoIP)
	if err != nil {
		resp.Diagnostics.AddError("Error reading dial peer", err.Error())
		return
	}
	if p == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := dialPeerVoIPModel{
		ID:                 dialPeerID(p.Tag),
		Tag:                types.Int64Value(int64(p.Tag)),
		Description:        stringOrNull(p.Description),
		DestinationPattern: stringOrNull(p.DestinationPattern),
		IncomingCalled:     stringOrNull(p.IncomingCalledNumber),
		TranslationIn:      stringOrNull(p.TranslationIn),
		TranslationOut:     stringOrNull(p.TranslationOut),
		Huntstop:           types.BoolValue(p.Huntstop),
		OutboundService:    stringOrNull(p.OutboundService),
		SessionProtocol:    stringOrNull(p.SessionProtocol),
		SessionTarget:      stringOrNull(p.SessionTarget),
		Codec:              stringOrNull(p.Codec),
		VAD:                types.BoolValue(!p.NoVAD),
		AnswerAddress:      stringOrNull(p.AnswerAddress),
		CorlistIn:          stringOrNull(p.CorlistIn),
		CorlistOut:         stringOrNull(p.CorlistOut),
		IncomingService:    stringOrNull(p.IncomingService),
		Shutdown:           types.BoolValue(p.Shutdown),
		SessionTransport:   stringOrNull(p.SessionTransport),
	}
	if p.CodecClass != "" {
		n, err := strconv.ParseInt(p.CodecClass, 10, 64)
		if err != nil {
			resp.Diagnostics.AddError("Error reading dial peer", fmt.Sprintf("ios: dial-peer %d has the codec class %q, which is not a number", p.Tag, p.CodecClass))
			return
		}
		m.CodecClass = types.Int64Value(n)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *dialPeerVoIPResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteDialPeer(ctx, r.cfg, id, client.DialPeerVoIP); err != nil {
		resp.Diagnostics.AddError("Error removing dial peer", err.Error())
	}
}
