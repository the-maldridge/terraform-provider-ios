package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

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
}

// NewControllerT1Resource returns the ios_controller_t1 resource.
func NewControllerT1Resource() resource.Resource {
	return &controllerT1Resource{}
}

func (r *controllerT1Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_controller_t1"
}

func (r *controllerT1Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a T1 controller (`controller T1`), and the PRI on it. " +
			"`ios_card_type` makes the controllers, so creating this resource takes over one that must already be there, and destroying it clears the settings below except `cablelength`. " +
			"Settings this resource does not have, such as `channel-group`, are left as they are. " +
			"Most changes interrupt the trunk.\n\n" +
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
					"When omitted, it stays as the router has it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{stringFunc{desc: "must be a cable length", check: validateCableLength}},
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
	cableLengthRe = regexp.MustCompile(`^(short (110|220|330|440|550|660)|long (0db|-7\.5db|-15db|-22\.5db))$`)
)

func validateController(s string) error {
	if !controllerRe.MatchString(s) {
		return fmt.Errorf("%q must be a controller, such as 0/0/0", s)
	}
	return nil
}

func validateCableLength(s string) error {
	if !cableLengthRe.MatchString(s) {
		return fmt.Errorf("%q must be \"short\" and 110, 220, 330, 440, 550 or 660, or \"long\" and 0db, -7.5db, -15db or -22.5db", s)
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

func controllerT1State(c client.ControllerT1) controllerT1Model {
	return controllerT1Model{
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
