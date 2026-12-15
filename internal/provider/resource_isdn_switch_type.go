package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*isdnSwitchTypeResource)(nil)
	_ resource.ResourceWithImportState = (*isdnSwitchTypeResource)(nil)
)

type isdnSwitchTypeResource struct {
	cfg *Config
}

type isdnSwitchTypeModel struct {
	ID         types.String `tfsdk:"id"`
	SwitchType types.String `tfsdk:"switch_type"`
}

// NewISDNSwitchTypeResource returns the ios_isdn_switch_type resource.
func NewISDNSwitchTypeResource() resource.Resource {
	return &isdnSwitchTypeResource{}
}

func (r *isdnSwitchTypeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_isdn_switch_type"
}

func (r *isdnSwitchTypeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the router's default ISDN switch type (`isdn switch-type`), which a new PRI starts with. " +
			"There is one per router, so declare this resource once. " +
			"A PRI that is already there has its own setting on its interface, which this does not manage. " +
			"Destroying it leaves the router without a default, which the router says takes full effect only after a reload.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The switch type.",
				// No UseStateForUnknown: the id changes with the value.
			},
			"switch_type": schema.StringAttribute{
				Required:    true,
				Description: "The switch type, such as `primary-ni`, `primary-5ess` or `basic-net3`.",
				Validators:  []validator.String{stringFunc{desc: "must be an ISDN switch type", check: validateSwitchType}},
			},
		},
	}
}

func (r *isdnSwitchTypeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *isdnSwitchTypeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *isdnSwitchTypeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *isdnSwitchTypeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var switchTypeRe = regexp.MustCompile(`^(primary|basic)-[a-z0-9-]+$`)

func validateSwitchType(s string) error {
	if !switchTypeRe.MatchString(s) {
		return fmt.Errorf("%q must be a switch type that starts with primary- or basic-, such as primary-ni", s)
	}
	return nil
}

// set makes the switch type name, "" for none.
func (r *isdnSwitchTypeResource) set(ctx context.Context, name string) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the ISDN switch type", func(cfg client.Lines) (string, error) {
			current, err := client.RunningISDNSwitchType(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildISDNSwitchTypeConfig(current, name), nil
		})
	})
}

// write is Create and Update.
func (r *isdnSwitchTypeResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m isdnSwitchTypeModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	if err := r.set(ctx, m.SwitchType.ValueString()); err != nil {
		diags.AddError("Error setting the ISDN switch type", err.Error())
		return diags
	}
	m.ID = m.SwitchType
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *isdnSwitchTypeResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	name := ""
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		name, err = client.RunningISDNSwitchType(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading the ISDN switch type", err.Error())
		return
	}
	if name == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	m := isdnSwitchTypeModel{ID: types.StringValue(name), SwitchType: types.StringValue(name)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *isdnSwitchTypeResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.set(ctx, ""); err != nil {
		resp.Diagnostics.AddError("Error removing the ISDN switch type", err.Error())
	}
}
