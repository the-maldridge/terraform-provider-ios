package provider

import (
	"context"
	"fmt"
	"strings"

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
	_ resource.ResourceWithConfigure   = (*licenseBootResource)(nil)
	_ resource.ResourceWithImportState = (*licenseBootResource)(nil)
)

type licenseBootResource struct {
	cfg *Config
}

type licenseBootModel struct {
	ID     types.String `tfsdk:"id"`
	Lines  types.Set    `tfsdk:"lines"`
	Accept types.Bool   `tfsdk:"accept_end_user_agreement"`
}

// licenseBootID is the id of the one ios_license_boot.
const licenseBootID = "license-boot"

// NewLicenseBootResource returns the ios_license_boot resource.
func NewLicenseBootResource() resource.Resource { return &licenseBootResource{} }

func (r *licenseBootResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_license_boot"
}

// licenseLines checks that each line is a module or a suite.
type licenseLines struct{ configLines }

func (licenseLines) Description(context.Context) string {
	return "each must start with module or suite"
}

func (v licenseLines) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v licenseLines) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	v.configLines.ValidateSet(ctx, req, resp)
	for _, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() {
			continue
		}
		if f := strings.Fields(s.ValueString()); len(f) < 2 || f[0] != "module" && f[0] != "suite" {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid line",
				fmt.Sprintf("%q must be what follows license boot, starting with module or suite", s.ValueString()))
		}
	}
}

func (r *licenseBootResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	lines := linesAttribute("What follows `license boot` on each line, as the router shows it, such as `suite FoundationSuiteK9` or " +
		"`module c2900 technology-package uck9`.")
	lines.Validators = []validator.Set{licenseLines{}}
	resp.Schema = schema.Schema{
		Description: "Manages which features IOS starts with (`license boot`). There is one per router, so declare this resource once. " +
			"**The resource owns every such line**: one it does not list is removed, and destroying it removes them all. " +
			"**A change takes effect when the router is next reloaded**, which the provider never does; " +
			"without its package a feature, such as voice, is then gone.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + licenseBootID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"lines": lines,
			"accept_end_user_agreement": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether you accept Cisco's licence agreement (`license accept end user agreement`). " +
					"Adding a line needs it, since IOS would otherwise stop and ask. Defaults to false, which removes the line.",
			},
		},
	}
}

func (r *licenseBootResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *licenseBootResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != licenseBootID {
		resp.Diagnostics.AddError("Invalid import id", "The id must be \""+licenseBootID+"\".")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *licenseBootResource) converge(ctx context.Context, desired client.License) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "license boot", func(cfg client.Lines) (string, error) {
			current, err := client.RunningLicense(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildLicenseConfig(current, desired)
		})
	})
}

// write is Create and Update.
func (r *licenseBootResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m licenseBootModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.License{Boot: stringsFromSet(ctx, m.Lines, &diags), Accept: m.Accept.ValueBool()}
	if err := r.converge(ctx, desired); err != nil {
		diags.AddError("Error writing license boot", err.Error())
		return diags
	}
	m.ID = types.StringValue(licenseBootID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *licenseBootResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *licenseBootResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *licenseBootResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var current client.License
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		current, err = client.RunningLicense(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading license boot", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &licenseBootModel{
		ID:     types.StringValue(licenseBootID),
		Lines:  setOfStrings(ctx, types.StringType, current.Boot, &resp.Diagnostics),
		Accept: types.BoolValue(current.Accept),
	})...)
}

// Delete removes every line of the resource.
func (r *licenseBootResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.converge(ctx, client.License{}); err != nil {
		resp.Diagnostics.AddError("Error removing license boot", err.Error())
	}
}
