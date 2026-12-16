package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*telephonyServiceResource)(nil)
	_ resource.ResourceWithImportState = (*telephonyServiceResource)(nil)
)

type telephonyServiceResource struct {
	cfg *Config
}

type telephonyServiceModel struct {
	ID              types.String `tfsdk:"id"`
	MaxEphones      types.Int64  `tfsdk:"max_ephones"`
	MaxDN           types.Int64  `tfsdk:"max_dn"`
	SourceAddress   types.String `tfsdk:"source_address"`
	SourcePort      types.Int64  `tfsdk:"source_port"`
	SystemMessage   types.String `tfsdk:"system_message"`
	CnfFileLocation types.String `tfsdk:"cnf_file_location"`
	CnfFileType     types.String `tfsdk:"cnf_file_type"`
	TimeZone        types.Int64  `tfsdk:"time_zone"`
	MaxConferences  types.Int64  `tfsdk:"max_conferences"`
	ConferenceGain  types.Int64  `tfsdk:"conference_gain"`
	TransferSystem  types.String `tfsdk:"transfer_system"`
}

// telephonyServiceID is the id of the one ios_telephony_service.
const telephonyServiceID = "telephony-service"

// NewTelephonyServiceResource returns the ios_telephony_service resource.
func NewTelephonyServiceResource() resource.Resource {
	return &telephonyServiceResource{}
}

func (r *telephonyServiceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_telephony_service"
}

func (r *telephonyServiceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	text := func(desc, must string, check func(string) error) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Description: desc,
			Validators:  []validator.String{stringFunc{desc: must, check: check}},
		}
	}
	number := func(desc string, v validator.Int64) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional:    true,
			Description: desc,
			Validators:  []validator.Int64{v},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages the settings of CME, the router's phone system (`telephony-service`). " +
			"There is one per router, so declare this resource once. " +
			"Creating it when the router already has one adopts it. " +
			"**A setting that is left out is removed.** " +
			"Phones show a change only after a reload, with the `ios_ephone_reload` action.\n\n" +
			"Destroying it removes the whole phone system, so that is refused while the router has an ephone or ephone-dn. " +
			"Give those a `depends_on` for this resource, and Terraform removes them first.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + telephonyServiceID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"max_ephones": number("The highest tag an ephone can have. The router allows none until it is set. It cannot go below a tag in use.", positive{}),
			"max_dn":      number("The highest tag an ephone-dn can have. The router allows none until it is set. It cannot go below a tag in use.", positive{}),
			"source_address": text("The address of the router that phones register with (`ip source-address`). Changing it cuts off phones until they have a new configuration.",
				"must be an IPv4 address", validateIPv4),
			"source_port":    sourcePort(number("The port phones register on. Defaults to 2000. Needs `source_address`.", positive{})),
			"system_message": text("The text phones show at the bottom of the screen when idle.", "must be plain text", validateText),
			"cnf_file_location": text("Where the router keeps the configuration files of the phones, such as `flash:` or `system:/its/`.",
				"must be plain text", validateText),
			"cnf_file_type": text("What each configuration file is for: `perphone`, or `perphonetype` for all phones of a model.", "must be perphone or perphonetype", func(s string) error {
				if s != "perphone" && s != "perphonetype" {
					return fmt.Errorf("%q must be perphone or perphonetype", s)
				}
				return nil
			}),
			"time_zone":       number("The number of the phones' time zone, as `time-zone ?` lists them on the router.", positive{}),
			"max_conferences": number("How many three-party conferences there can be at a time.", positive{}),
			"conference_gain": number("The gain in decibels for outside callers in a conference: `-6`, `0`, `3` or `6`. Needs `max_conferences`.", conferenceGain{}),
			"transfer_system": transferSystem(text("How phones transfer calls: `full-consult`, `full-blind`, `local-consult` or `blind`, and `full-consult dss`.", "must be a transfer method", validateTransferSystem)),
		},
	}
}

func (r *telephonyServiceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *telephonyServiceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func validateIPv4(s string) error {
	if a, err := netip.ParseAddr(s); err != nil || !a.Is4() {
		return fmt.Errorf("%q must be an IPv4 address", s)
	}
	return nil
}

var transferSystemRe = regexp.MustCompile(`^(full-blind|local-consult|blind|full-consult( dss)?)$`)

func validateTransferSystem(s string) error {
	if !transferSystemRe.MatchString(s) {
		return fmt.Errorf("%q must be full-consult, full-consult dss, full-blind, local-consult or blind", s)
	}
	return nil
}

// conferenceGain takes the gains max-conferences does.
type conferenceGain struct{}

var _ validator.Int64 = conferenceGain{}

func (conferenceGain) Description(context.Context) string         { return "must be -6, 0, 3 or 6" }
func (conferenceGain) MarkdownDescription(context.Context) string { return "must be -6, 0, 3 or 6" }

func (conferenceGain) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	// A null or unknown value reads as 0.
	switch n := req.ConfigValue.ValueInt64(); n {
	case -6, 0, 3, 6:
	default:
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s must be -6, 0, 3 or 6 (got %d)", req.Path, n))
	}
}

// numberText is the text of a number in the config, "" for one that is
// null or not known.
func numberText(n types.Int64) string {
	if n.IsNull() || n.IsUnknown() {
		return ""
	}
	return strconv.FormatInt(n.ValueInt64(), 10)
}

// numberOrNull is the other way around. The client has checked that s is
// a number.
func numberOrNull(s string) types.Int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return types.Int64Null()
	}
	return types.Int64Value(n)
}

func telephonyServiceState(t client.TelephonyService) telephonyServiceModel {
	return telephonyServiceModel{
		ID:              types.StringValue(telephonyServiceID),
		MaxEphones:      numberOrNull(t.MaxEphones),
		MaxDN:           numberOrNull(t.MaxDN),
		SourceAddress:   stringOrNull(t.SourceAddress),
		SourcePort:      numberOrNull(t.SourcePort),
		SystemMessage:   stringOrNull(t.SystemMessage),
		CnfFileLocation: stringOrNull(t.CnfFileLocation),
		CnfFileType:     stringOrNull(t.CnfFileType),
		TimeZone:        numberOrNull(t.TimeZone),
		MaxConferences:  numberOrNull(t.MaxConferences),
		ConferenceGain:  numberOrNull(t.ConferenceGain),
		TransferSystem:  stringOrNull(t.TransferSystem),
	}
}

// read returns nil when there is none.
func (r *telephonyServiceResource) read(ctx context.Context) (t *client.TelephonyService, err error) {
	err = useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		t, err = client.RunningTelephonyService(cfg)
		return err
	})
	return t, err
}

// write is Create and Update.
func (r *telephonyServiceResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m telephonyServiceModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	// ValueString is "" for a value that is not known, too: one the
	// configuration leaves to the router.
	desired := client.TelephonyService{
		MaxEphones:      numberText(m.MaxEphones),
		MaxDN:           numberText(m.MaxDN),
		SourceAddress:   m.SourceAddress.ValueString(),
		SourcePort:      numberText(m.SourcePort),
		SystemMessage:   m.SystemMessage.ValueString(),
		CnfFileLocation: m.CnfFileLocation.ValueString(),
		CnfFileType:     m.CnfFileType.ValueString(),
		TimeZone:        numberText(m.TimeZone),
		MaxConferences:  numberText(m.MaxConferences),
		ConferenceGain:  numberText(m.ConferenceGain),
		TransferSystem:  m.TransferSystem.ValueString(),
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "telephony-service", removeOnce(func(cfg client.Lines) (string, error) {
			return client.BuildTelephonyServiceConfig(cfg, desired)
		}, "no max-conferences", "no cnf-file", "no time-zone"))
	})
	if err != nil {
		diags.AddError("Error writing telephony-service", err.Error())
		return diags
	}
	now, err := r.read(ctx)
	if err != nil || now == nil {
		diags.AddError("Error reading telephony-service", fmt.Sprintf("after the change: %v", err))
		return diags
	}
	planned := m
	m = telephonyServiceState(*now)
	// The router may show a default for what was removed.
	if planned.MaxConferences.IsNull() {
		m.MaxConferences, m.ConferenceGain = planned.MaxConferences, planned.ConferenceGain
	}
	if planned.CnfFileLocation.IsNull() {
		m.CnfFileLocation = planned.CnfFileLocation
	}
	if planned.CnfFileType.IsNull() {
		m.CnfFileType = planned.CnfFileType
	}
	if planned.TimeZone.IsNull() {
		m.TimeZone = planned.TimeZone
	}
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *telephonyServiceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *telephonyServiceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *telephonyServiceResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	t, err := r.read(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error reading telephony-service", err.Error())
		return
	}
	if t == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := telephonyServiceState(*t)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *telephonyServiceResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "telephony-service", client.BuildTelephonyServiceDelete)
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing telephony-service", err.Error())
	}
}

// sourcePort is 2000 when left out, on a router with a source address.
func sourcePort(a schema.Int64Attribute) schema.Int64Attribute {
	a.Computed = true
	a.PlanModifiers = []planmodifier.Int64{portOfAddress{}}
	return a
}

// transferSystem has a default the router shows.
func transferSystem(a schema.StringAttribute) schema.StringAttribute {
	a.Computed, a.Default = true, stringdefault.StaticString(client.DefaultTransferSystem)
	return a
}

type portOfAddress struct{}

func (portOfAddress) Description(context.Context) string {
	return "is the default port when left out and there is a source address"
}

func (m portOfAddress) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (portOfAddress) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if !req.ConfigValue.IsNull() {
		return
	}
	var address types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("source_address"), &address)...)
	switch {
	case address.IsNull():
		resp.PlanValue = types.Int64Null()
	case !address.IsUnknown():
		port, err := strconv.ParseInt(client.DefaultSourcePort, 10, 64)
		if err != nil {
			resp.Diagnostics.AddError("Invalid default port", err.Error())
			return
		}
		resp.PlanValue = types.Int64Value(port)
	}
}
