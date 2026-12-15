package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*networkClockResource)(nil)
	_ resource.ResourceWithImportState = (*networkClockResource)(nil)
)

type networkClockResource struct {
	cfg *Config
}

type networkClockModel struct {
	ID          types.String       `tfsdk:"id"`
	Participate types.Set          `tfsdk:"participate"`
	Select      []clockSourceModel `tfsdk:"select"`
}

type clockSourceModel struct {
	Priority   types.Int64  `tfsdk:"priority"`
	Controller types.String `tfsdk:"controller"`
}

// networkClockID is the id of the one ios_network_clock.
const networkClockID = "network-clock"

// clockSourceType is the type of an element of select.
var clockSourceType = types.ObjectType{AttrTypes: map[string]attr.Type{"priority": types.Int64Type, "controller": types.StringType}}

// NewNetworkClockResource returns the ios_network_clock resource.
func NewNetworkClockResource() resource.Resource {
	return &networkClockResource{}
}

func (r *networkClockResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_network_clock"
}

func (r *networkClockResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages where the router's voice hardware takes its clock from (`network-clock-participate` and `network-clock-select`). " +
			"There is one per router, so declare this resource once, with every module and every source: what it does not list is removed, also when it is created. " +
			"The wrong clock causes slips, heard as clicks, and errors on a trunk. " +
			"Destroying it removes all these settings.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + networkClockID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"participate": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "The modules that run on the router's clock, such as `wic 0` or `slot 1`. A module with a PRI needs to be here. May be empty.",
				Validators:  []validator.Set{clockModules{}},
			},
			"select": schema.SetNestedAttribute{
				Optional: true,
				Computed: true,
				Default:  setdefault.StaticValue(types.SetValueMust(clockSourceType, []attr.Value{})),
				Description: "The lines to take the clock from, the best first. " +
					"Omit it for the router's own clock.",
				Validators: []validator.Set{uniquePriorities{}},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"priority": schema.Int64Attribute{
						Required:    true,
						Description: "The priority, 1 being the first choice.",
						Validators:  []validator.Int64{positive{}},
					},
					"controller": schema.StringAttribute{
						Required:    true,
						Description: "The controller, such as `T1 0/0/0`.",
						Validators:  []validator.String{stringFunc{desc: "must be a controller", check: validateClockSource}},
					},
				}},
			},
		},
	}
}

func (r *networkClockResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *networkClockResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *networkClockResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *networkClockResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var (
	clockSourceRe = regexp.MustCompile(`^(T1|E1|BRI) \d+(/\d+){0,2}$`)
	clockModuleRe = regexp.MustCompile(`^(wic|slot|aim) \d+$`)
)

func validateClockSource(s string) error {
	if !clockSourceRe.MatchString(s) {
		return fmt.Errorf("%q must be a controller as the running config names it, such as \"T1 0/0/0\"", s)
	}
	return nil
}

// clockModules checks the elements of participate.
type clockModules struct{}

var _ validator.Set = clockModules{}

func (clockModules) Description(context.Context) string {
	return "must hold modules such as wic 0, slot 1 or aim 0"
}

func (v clockModules) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (clockModules) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	for _, e := range req.ConfigValue.Elements() {
		s, ok := e.(basetypes.StringValue)
		if ok && !s.IsUnknown() && !clockModuleRe.MatchString(s.ValueString()) {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%q must be a module such as \"wic 0\", \"slot 1\" or \"aim 0\"", s.ValueString()))
		}
	}
}

// uniquePriorities rejects two sources with one priority.
type uniquePriorities struct{}

var _ validator.Set = uniquePriorities{}

func (uniquePriorities) Description(context.Context) string { return "must use each priority once" }

func (v uniquePriorities) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (uniquePriorities) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	seen := map[int64]bool{}
	for _, e := range req.ConfigValue.Elements() {
		o, ok := e.(basetypes.ObjectValue)
		if !ok {
			continue
		}
		p, ok := o.Attributes()["priority"].(basetypes.Int64Value)
		if !ok || p.IsNull() || p.IsUnknown() {
			continue
		}
		if n := p.ValueInt64(); seen[n] {
			resp.Diagnostics.AddAttributeError(req.Path, "Duplicate priority", fmt.Sprintf("priority %d is used twice", n))
		} else {
			seen[n] = true
		}
	}
}

func (r *networkClockResource) set(ctx context.Context, desired client.NetworkClock) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the network clock", func(cfg client.Lines) (string, error) {
			current, err := client.RunningNetworkClock(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildNetworkClockConfig(current, desired), nil
		})
	})
}

// write is Create and Update.
func (r *networkClockResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m networkClockModel
	diags.Append(plan.Get(ctx, &m)...)
	desired := client.NetworkClock{Participate: stringsFromSet(ctx, m.Participate, &diags), Select: map[int]string{}}
	if diags.HasError() {
		return diags
	}
	for _, s := range m.Select {
		desired.Select[int(s.Priority.ValueInt64())] = s.Controller.ValueString()
	}
	if err := r.set(ctx, desired); err != nil {
		diags.AddError("Error setting the network clock", err.Error())
		return diags
	}
	m.ID = types.StringValue(networkClockID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

// Read never removes the resource: a router without any of the settings
// is one on its own clock, which a configuration can ask for.
func (r *networkClockResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var c client.NetworkClock
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		c, err = client.RunningNetworkClock(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading the network clock", err.Error())
		return
	}
	m := networkClockModel{
		ID:          types.StringValue(networkClockID),
		Participate: setOfStrings(ctx, types.StringType, c.Participate, &resp.Diagnostics),
		Select:      []clockSourceModel{},
	}
	for _, n := range slices.Sorted(maps.Keys(c.Select)) {
		m.Select = append(m.Select, clockSourceModel{Priority: types.Int64Value(int64(n)), Controller: types.StringValue(c.Select[n])})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *networkClockResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.set(ctx, client.NetworkClock{}); err != nil {
		resp.Diagnostics.AddError("Error removing the network clock settings", err.Error())
	}
}
