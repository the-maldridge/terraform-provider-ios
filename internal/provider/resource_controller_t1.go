package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*controllerT1Resource)(nil)
	_ resource.ResourceWithImportState = (*controllerT1Resource)(nil)
)

type controllerT1Resource struct {
	cfg *Config
}

type controllerT1Model struct {
	ID           types.String `tfsdk:"id"`
	Controller   types.String `tfsdk:"controller"`
	Description  types.String `tfsdk:"description"`
	CableLength  types.String `tfsdk:"cablelength"`
	Framing      types.String `tfsdk:"framing"`
	LineCode     types.String `tfsdk:"linecode"`
	ClockSource  types.String `tfsdk:"clock_source"`
	PRITimeslots types.String `tfsdk:"pri_group_timeslots"`

	DS0Groups map[string]ds0GroupModel `tfsdk:"ds0_groups"`
	CEMGroups map[string]types.String  `tfsdk:"cem_groups"`
	Channels  map[string]types.String  `tfsdk:"channel_groups"`
	Shutdown  types.Bool               `tfsdk:"shutdown"`
}

type ds0GroupModel struct {
	Timeslots types.String `tfsdk:"timeslots"`
	Type      types.String `tfsdk:"type"`
}

var ds0GroupType = types.ObjectType{AttrTypes: map[string]attr.Type{"timeslots": types.StringType, "type": types.StringType}}

// NewControllerT1Resource returns the ios_controller_t1 resource.
func NewControllerT1Resource() resource.Resource {
	return &controllerT1Resource{}
}

func (r *controllerT1Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_controller_t1"
}

func (r *controllerT1Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a T1 controller (`controller T1`), and the PRI or DS0 groups on it. " +
			"`ios_card_type` makes the controllers, so creating this resource takes over one that must already be there, and destroying it removes the settings below. " +
			"Settings this resource does not have, such as `channel-group`, are left as they are. " +
			"Most changes interrupt the trunk.\n\n" +
			"Each DS0 group brings a voice port named after its number (`0/0/0:0` for group 0), which goes when it goes. " +
			"As with a PRI, removing a group whose voice port a dial peer still uses is an error.\n\n" +
			"A PRI brings an interface (`Serial0/0/0:23`) and a voice port (`0/0/0:23`), which go when it goes. " +
			"The router would then also take the voice port off every dial peer without a word, so removing a PRI that a dial peer still uses is an error. " +
			"Build the name of the voice port from this resource, as in the example, and Terraform removes the dial peers first.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The controller.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"controller": schema.StringAttribute{
				Required:      true,
				Description:   "The controller, such as `0/0/0`. Changing it clears the old controller and takes over the new one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a controller", check: validateController}},
			},
			"description": schema.StringAttribute{
				Optional:    true,
				Description: "A description. Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
			},
			"cablelength": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Description: "The length of the cable: `short` and the feet it is at most, such as `short 110`, or `long` and the attenuation, such as `long 0db`. " +
					"Defaults to `long 0db`.",
				Default:    stringdefault.StaticString(client.DefaultT1CableLength),
				Validators: []validator.String{stringFunc{desc: "must be a cable length", check: validateCableLength}},
			},
			"framing":      t1Choice("The framing: `esf` or `sf`.", client.DefaultT1Framing, "sf"),
			"linecode":     t1Choice("The line code: `b8zs` or `ami`.", client.DefaultT1LineCode, "ami"),
			"clock_source": t1Choice("Who times the line: `line` for the other end, or `internal` for this router. One end must be `internal` and the other `line`.", client.DefaultT1ClockSource, "internal"),
			"pri_group_timeslots": schema.StringAttribute{
				Optional: true,
				Description: "The timeslots of the PRI, such as `1-4,24`: 24 is its D channel and must be there. Omit it for no PRI. " +
					"To change it, the router has to remove the PRI and make it again. Dial peers keep their port, " +
					"but other settings of the PRI's interface and voice port go back to their defaults: " +
					"run another apply to restore what Terraform manages there.",
				Validators: []validator.String{stringFunc{desc: "must be timeslots with 24", check: validateTimeslots}},
			},
			"cem_groups": schema.MapAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Default:     mapdefault.StaticValue(types.MapValueMust(types.StringType, map[string]attr.Value{})),
				Description: "The timeslots of each circuit emulation group (`cem-group`), by its number from 0 to 23, such as `{ \"0\" = \"1-24\" }`. " +
					"Each makes a `cem` interface, which `ios_cem_interface` sets up and which must have no `xconnect` when its group goes. Omit it for none.",
				Validators: []validator.Map{ds0Keys{}, cemSlots{}},
			},
			"channel_groups": schema.MapAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Default:     mapdefault.StaticValue(types.MapValueMust(types.StringType, map[string]attr.Value{})),
				Description: "The timeslots of each channel group (`channel-group`), by its number from 0 to 23, such as `{ \"1\" = \"1-17\" }`. " +
					"Each makes a serial interface, named after the controller and the number, such as `Serial0/0/1:1`, which `ios_interface` and `ios_ppp_interface` set up. " +
					"**Removing or changing a group removes its interface with its settings.** A group with options, such as `speed 56`, is an error. Omit it for none.",
				Validators: []validator.Map{ds0Keys{}, cemSlots{}},
			},
			"ds0_groups": schema.MapNestedAttribute{
				Optional: true,
				Computed: true,
				Default:  mapdefault.StaticValue(types.MapValueMust(ds0GroupType, map[string]attr.Value{})),
				Description: "The DS0 groups (`ds0-group`), by their number from 0 to 23: channel-associated signalling, such as towards a channel bank. " +
					"Omit it for none. To change a group, the router has to remove it and make it again. Dial peers keep their port, " +
					"but other settings of the group's voice port go back to their defaults: run another apply to restore what Terraform manages there.",
				Validators: []validator.Map{ds0Keys{}},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"timeslots": schema.StringAttribute{
						Required:    true,
						Description: "The timeslots of the group, such as `1` or `1-4`.",
						Validators:  []validator.String{stringFunc{desc: "must be timeslots", check: validateDS0Timeslots}},
					},
					"type": schema.StringAttribute{
						Required:    true,
						Description: "The signalling, as IOS shows it after `type`, such as `fxs-loop-start` or `e&m-wink-start`.",
						Validators:  []validator.String{stringFunc{desc: "must be a signalling type", check: validateDS0Type}},
					},
				}},
			},
			"shutdown": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Whether the controller is shut down. Defaults to false.",
				Default:     booldefault.StaticBool(false),
			},
		},
	}
}

func (r *controllerT1Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *controllerT1Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *controllerT1Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *controllerT1Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// t1Choice is a setting with a default, which the running config does not
// print, and one other value.
func t1Choice(desc, def, other string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional:    true,
		Computed:    true,
		Default:     stringdefault.StaticString(def),
		Description: desc + " Defaults to `" + def + "`.",
		Validators: []validator.String{stringFunc{desc: "must be " + def + " or " + other, check: func(s string) error {
			if s != def && s != other {
				return fmt.Errorf("%q must be %s or %s", s, def, other)
			}
			return nil
		}}},
	}
}

var (
	controllerRe  = regexp.MustCompile(`^\d+(/\d+){1,2}$`)
	cableLengthRe = regexp.MustCompile(`^(short ([1-9]\d?|[1-5]\d\d|6[0-5]\d|660)|long (0db|-7\.5db|-15db|-22\.5db))$`)
)

func validateController(s string) error {
	if !controllerRe.MatchString(s) {
		return fmt.Errorf("%q must be a controller, such as 0/0/0", s)
	}
	return nil
}

// validateCableLength takes any short length: which ones there are
// depends on the card, and the router says.
func validateCableLength(s string) error {
	if !cableLengthRe.MatchString(s) {
		return fmt.Errorf("%q must be \"short\" and a length up to 660 feet, or \"long\" and 0db, -7.5db, -15db or -22.5db", s)
	}
	return nil
}

// validateTimeslots takes only what the router prints: it adds timeslot
// 24 by itself and takes "5-3" for "3,5".
func validateTimeslots(s string) error {
	want, err := client.Timeslots(s)
	if err != nil {
		return err
	}
	if want != s {
		return fmt.Errorf("%q must be written as %q", s, want)
	}
	last := s[strings.LastIndexAny(s, ",-")+1:]
	if last != "24" || s == "24" {
		return fmt.Errorf("%q must hold timeslot 24, the D channel, and at least one other", s)
	}
	return nil
}

// validateDS0Timeslots takes only what the router prints.
func validateDS0Timeslots(s string) error {
	want, err := client.Timeslots(s)
	if err != nil {
		return err
	}
	if want != s {
		return fmt.Errorf("%q must be written as %q", s, want)
	}
	return nil
}

var ds0TypeRe = regexp.MustCompile(`^[a-z0-9&-]+( [a-z0-9&-]+)*$`)

func validateDS0Type(s string) error {
	if !ds0TypeRe.MatchString(s) {
		return fmt.Errorf("%q must be a signalling type, such as fxs-loop-start", s)
	}
	return nil
}

// cemSlots checks the timeslots of cem_groups.
type cemSlots struct{}

func (cemSlots) Description(context.Context) string         { return "values must be timeslots" }
func (cemSlots) MarkdownDescription(context.Context) string { return "values must be timeslots" }

func (cemSlots) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	for k, v := range req.ConfigValue.Elements() {
		if s, ok := v.(types.String); ok && !s.IsUnknown() {
			if err := validateDS0Timeslots(s.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(k), "Invalid timeslots", err.Error())
			}
		}
	}
}

// ds0Keys checks that the keys of ds0_groups are group numbers.
type ds0Keys struct{}

func (ds0Keys) Description(context.Context) string { return "keys must be 0 to 23" }

func (v ds0Keys) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (ds0Keys) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	for k := range req.ConfigValue.Elements() {
		if n, err := strconv.Atoi(k); err != nil || n < 0 || n > 23 || strconv.Itoa(n) != k {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid group number", fmt.Sprintf("%q must be a number from 0 to 23", k))
		}
	}
}

func controllerT1State(c client.ControllerT1) controllerT1Model {
	cems := map[string]types.String{}
	for n, ts := range c.CEMGroups {
		cems[strconv.Itoa(n)] = types.StringValue(ts)
	}
	channels := map[string]types.String{}
	for n, ts := range c.ChannelGroups {
		channels[strconv.Itoa(n)] = types.StringValue(ts)
	}
	groups := map[string]ds0GroupModel{}
	for n, g := range c.DS0Groups {
		groups[strconv.Itoa(n)] = ds0GroupModel{Timeslots: types.StringValue(g.Timeslots), Type: types.StringValue(g.Type)}
	}
	return controllerT1Model{
		DS0Groups:    groups,
		CEMGroups:    cems,
		Channels:     channels,
		Shutdown:     types.BoolPointerValue(c.Shutdown),
		ID:           types.StringValue(c.Controller),
		Controller:   types.StringValue(c.Controller),
		Description:  stringOrNull(c.Description),
		CableLength:  stringOrNull(c.CableLength),
		Framing:      types.StringValue(c.Framing),
		LineCode:     types.StringValue(c.LineCode),
		ClockSource:  types.StringValue(c.ClockSource),
		PRITimeslots: stringOrNull(c.PRITimeslots),
	}
}

// write is Create and Update.
func (r *controllerT1Resource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m controllerT1Model
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.ControllerT1{
		Controller:   m.Controller.ValueString(),
		Description:  m.Description.ValueString(),
		CableLength:  m.CableLength.ValueString(),
		Framing:      m.Framing.ValueString(),
		LineCode:     m.LineCode.ValueString(),
		ClockSource:  m.ClockSource.ValueString(),
		PRITimeslots: m.PRITimeslots.ValueString(),
		DS0Groups:    map[int]client.DS0Group{},
	}
	desired.CEMGroups = map[int]string{}
	for k, ts := range m.CEMGroups {
		n, err := strconv.Atoi(k)
		if err != nil {
			diags.AddError("Invalid CEM group number", err.Error())
			return diags
		}
		desired.CEMGroups[n] = ts.ValueString()
	}
	desired.ChannelGroups = map[int]string{}
	for k, ts := range m.Channels {
		n, err := strconv.Atoi(k)
		if err != nil {
			diags.AddError("Invalid channel group number", err.Error())
			return diags
		}
		desired.ChannelGroups[n] = ts.ValueString()
	}
	for k, g := range m.DS0Groups {
		// ds0Keys has checked that it is a number.
		n, err := strconv.Atoi(k)
		if err != nil {
			diags.AddError("Invalid DS0 group number", err.Error())
			return diags
		}
		desired.DS0Groups[n] = client.DS0Group{Timeslots: g.Timeslots.ValueString(), Type: g.Type.ValueString()}
	}
	if !m.Shutdown.IsUnknown() {
		desired.Shutdown = m.Shutdown.ValueBoolPointer()
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "controller T1 "+desired.Controller, func(cfg client.Lines) (string, error) {
			return client.BuildControllerT1Config(cfg, desired)
		})
	})
	if err != nil {
		diags.AddError("Error writing T1 controller", err.Error())
		return diags
	}
	// The cable length may be one the configuration left to the router.
	now, err := r.read(ctx, desired.Controller)
	if err != nil || now == nil {
		diags.AddError("Error reading T1 controller", fmt.Sprintf("after the change: %v", err))
		return diags
	}
	m = controllerT1State(*now)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

// read returns nil when there is none.
func (r *controllerT1Resource) read(ctx context.Context, name string) (x *client.ControllerT1, err error) {
	err = useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		x, err = client.RunningControllerT1(cfg, name)
		return err
	})
	return x, err
}

func (r *controllerT1Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An import takes the id as the user typed it.
	err := validateController(id.ValueString())
	var x *client.ControllerT1
	if err == nil {
		x, err = r.read(ctx, id.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading T1 controller", err.Error())
		return
	}
	if x == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := controllerT1State(*x)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete clears the settings. One that is gone has none left.
func (r *controllerT1Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := id.ValueString()
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "controller T1 "+name, func(cfg client.Lines) (string, error) {
			return client.BuildControllerT1Clear(cfg, name)
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error clearing T1 controller", err.Error())
	}
}
