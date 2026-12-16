package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*schedulerResource)(nil)
	_ resource.ResourceWithImportState = (*schedulerResource)(nil)
)

type schedulerResource struct {
	cfg *Config
}

type schedulerModel struct {
	ID        types.String `tfsdk:"id"`
	Interrupt types.Int64  `tfsdk:"interrupt_time"`
	Process   types.Int64  `tfsdk:"process_time"`
}

// schedulerID is the id of the one ios_scheduler.
const schedulerID = "scheduler"

// NewSchedulerResource returns the ios_scheduler resource.
func NewSchedulerResource() resource.Resource { return &schedulerResource{} }

func (r *schedulerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduler"
}

func (r *schedulerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages how the router divides its processor between traffic and everything else (`scheduler allocate`). " +
			"There is one per router, so declare this resource once. Destroying it turns the allocation off (`no scheduler allocate`), which is not what routers come with: theirs is often 20000 and 1000. " +
			"Which values a router takes depends on the model and release: `scheduler allocate ?` in configuration mode lists them. One it does not take is an error, and changes nothing.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + schedulerID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"interrupt_time": schema.Int64Attribute{
				Required:    true,
				Description: "How many microseconds the router may spend on traffic in one go, up to 60000. A 2811 with IOS 15.1 takes 20000 and more, others take less: at least 400.",
				Validators:  []validator.Int64{between{400, 60000}},
			},
			"process_time": schema.Int64Attribute{
				Required:    true,
				Description: "How many microseconds its processes get after that at least, up to 8000. A 2811 with IOS 15.1 takes 1000 and more, others take less: at least 100. **With too few, the router hardly answers when there is much traffic.**",
				Validators:  []validator.Int64{between{100, 8000}},
			},
		},
	}
}

func (r *schedulerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *schedulerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *schedulerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *schedulerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// set gives the router the scheduler settings; nil turns them off.
func (r *schedulerResource) set(ctx context.Context, desired *client.Scheduler) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the scheduler", func(cfg client.Lines) (string, error) {
			current, err := client.RunningScheduler(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildSchedulerConfig(current, desired), nil
		})
	})
}

// write is Create and Update.
func (r *schedulerResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m schedulerModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	if err := r.set(ctx, &client.Scheduler{Interrupt: int(m.Interrupt.ValueInt64()), Process: int(m.Process.ValueInt64())}); err != nil {
		diags.AddError("Error writing the scheduler", err.Error())
		return diags
	}
	m.ID = types.StringValue(schedulerID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *schedulerResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var s *client.Scheduler
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		s, err = client.RunningScheduler(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading the scheduler", err.Error())
		return
	}
	if s == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := schedulerModel{ID: types.StringValue(schedulerID), Interrupt: types.Int64Value(int64(s.Interrupt)), Process: types.Int64Value(int64(s.Process))}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *schedulerResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.set(ctx, nil); err != nil {
		resp.Diagnostics.AddError("Error resetting the scheduler", err.Error())
	}
}
