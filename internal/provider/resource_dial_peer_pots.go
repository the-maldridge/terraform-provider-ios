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
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*dialPeerPOTSResource)(nil)
	_ resource.ResourceWithImportState = (*dialPeerPOTSResource)(nil)
)

type dialPeerPOTSResource struct {
	cfg *Config
}

type dialPeerPOTSModel struct {
	ID                 types.String `tfsdk:"id"`
	Tag                types.Int64  `tfsdk:"tag"`
	Description        types.String `tfsdk:"description"`
	DestinationPattern types.String `tfsdk:"destination_pattern"`
	IncomingCalled     types.String `tfsdk:"incoming_called_number"`
	Port               types.String `tfsdk:"port"`
	ForwardDigits      types.String `tfsdk:"forward_digits"`
	DirectInwardDial   types.Bool   `tfsdk:"direct_inward_dial"`
	PassThrough        types.Bool   `tfsdk:"supplementary_service_pass_through"`
	TranslationIn      types.String `tfsdk:"translation_profile_incoming"`
	TranslationOut     types.String `tfsdk:"translation_profile_outgoing"`
	Huntstop           types.Bool   `tfsdk:"huntstop"`
	AnswerAddress      types.String `tfsdk:"answer_address"`
	CorlistIn          types.String `tfsdk:"corlist_incoming"`
	CorlistOut         types.String `tfsdk:"corlist_outgoing"`
	IncomingService    types.String `tfsdk:"incoming_service"`
	Shutdown           types.Bool   `tfsdk:"shutdown"`
}

// NewDialPeerPOTSResource returns the ios_dial_peer_pots resource.
func NewDialPeerPOTSResource() resource.Resource {
	return &dialPeerPOTSResource{}
}

func (r *dialPeerPOTSResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dial_peer_pots"
}

func (r *dialPeerPOTSResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := dialPeerAttributes()
	attrs["port"] = schema.StringAttribute{
		Optional:    true,
		Description: "The voice port calls go to, such as `1/0/0` for an analog port or `0/0/0:23` for a PRI. Omit it for none.",
		Validators:  []validator.String{stringFunc{desc: "must be a voice port", check: validateVoicePort}},
	}
	attrs["forward_digits"] = schema.StringAttribute{
		Optional: true,
		Description: "How many of the dialled digits to send on, counted from the last: `0` to `32`, or `all`. " +
			"When omitted, the router sends the digits the pattern does not spell out.",
		Validators: []validator.String{stringFunc{desc: "must be all or 0 to 32", check: validateForwardDigits}},
	}
	attrs["direct_inward_dial"] = schema.BoolAttribute{
		Optional:    true,
		Computed:    true,
		Default:     booldefault.StaticBool(false),
		Description: "Whether an incoming call is sent straight to the number it called, without a second dial tone. Defaults to false.",
	}
	attrs["supplementary_service_pass_through"] = schema.BoolAttribute{
		Optional:    true,
		Computed:    true,
		Default:     booldefault.StaticBool(false),
		Description: "Whether supplementary services, such as transfer and hold, are passed on to the other end (`supplementary-service pass-through`). Defaults to false.",
	}
	resp.Schema = schema.Schema{
		Description: "Manages a POTS dial peer (`dial-peer voice N pots`): calls to its numbers go out of a voice port, such as an analog phone or a PRI. " +
			"Creating one that already exists adopts it and changes only what differs. " +
			"Settings this resource does not have, such as `preference`, are left as they are, but destroying it removes the whole dial peer.",
		Attributes: attrs,
	}
}

func (r *dialPeerPOTSResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *dialPeerPOTSResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// voicePortRe is a voice port: "1/0/0", or "0/0/0:23" for a PRI.
var voicePortRe = regexp.MustCompile(`^\d+(/\d+){0,2}(:(\d+|D))?$`)

func validateVoicePort(s string) error {
	if !voicePortRe.MatchString(s) {
		return fmt.Errorf("%q must be a voice port, such as 1/0/0 or 0/0/0:23", s)
	}
	return nil
}

func validateForwardDigits(s string) error {
	if n, err := strconv.Atoi(s); s == "all" || err == nil && n >= 0 && n <= 32 && s == strconv.Itoa(n) {
		return nil
	}
	return fmt.Errorf("%q must be all, or a number from 0 to 32", s)
}

// write is Create and Update. A create that failed half way leaves a
// dial peer the next apply adopts.
func (r *dialPeerPOTSResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m dialPeerPOTSModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	p := client.DialPeer{
		Tag:                  int(m.Tag.ValueInt64()),
		Kind:                 client.DialPeerPOTS,
		Description:          m.Description.ValueString(),
		DestinationPattern:   m.DestinationPattern.ValueString(),
		IncomingCalledNumber: m.IncomingCalled.ValueString(),
		TranslationIn:        m.TranslationIn.ValueString(),
		TranslationOut:       m.TranslationOut.ValueString(),
		Huntstop:             m.Huntstop.ValueBool(),
		Port:                 m.Port.ValueString(),
		ForwardDigits:        m.ForwardDigits.ValueString(),
		DirectInwardDial:     m.DirectInwardDial.ValueBool(),
		PassThrough:          m.PassThrough.ValueBool(),
		AnswerAddress:        m.AnswerAddress.ValueString(),
		CorlistIn:            m.CorlistIn.ValueString(),
		CorlistOut:           m.CorlistOut.ValueString(),
		IncomingService:      m.IncomingService.ValueString(),
		Shutdown:             m.Shutdown.ValueBool(),
	}
	if err := writeDialPeer(ctx, r.cfg, p); err != nil {
		diags.AddError("Error writing dial peer", err.Error())
		return diags
	}
	m.ID = dialPeerID(p.Tag)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *dialPeerPOTSResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dialPeerPOTSResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *dialPeerPOTSResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := readDialPeer(ctx, r.cfg, id, client.DialPeerPOTS)
	if err != nil {
		resp.Diagnostics.AddError("Error reading dial peer", err.Error())
		return
	}
	if p == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := dialPeerPOTSModel{
		ID:                 dialPeerID(p.Tag),
		Tag:                types.Int64Value(int64(p.Tag)),
		Description:        stringOrNull(p.Description),
		DestinationPattern: stringOrNull(p.DestinationPattern),
		IncomingCalled:     stringOrNull(p.IncomingCalledNumber),
		TranslationIn:      stringOrNull(p.TranslationIn),
		TranslationOut:     stringOrNull(p.TranslationOut),
		Huntstop:           types.BoolValue(p.Huntstop),
		Port:               stringOrNull(p.Port),
		ForwardDigits:      stringOrNull(p.ForwardDigits),
		DirectInwardDial:   types.BoolValue(p.DirectInwardDial),
		PassThrough:        types.BoolValue(p.PassThrough),
		AnswerAddress:      stringOrNull(p.AnswerAddress),
		CorlistIn:          stringOrNull(p.CorlistIn),
		CorlistOut:         stringOrNull(p.CorlistOut),
		IncomingService:    stringOrNull(p.IncomingService),
		Shutdown:           types.BoolValue(p.Shutdown),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *dialPeerPOTSResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteDialPeer(ctx, r.cfg, id, client.DialPeerPOTS); err != nil {
		resp.Diagnostics.AddError("Error removing dial peer", err.Error())
	}
}
