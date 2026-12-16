package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*mgcpResource)(nil)
	_ resource.ResourceWithImportState = (*mgcpResource)(nil)
)

type mgcpResource struct {
	cfg *Config
}

type mgcpModel struct {
	ID       types.String `tfsdk:"id"`
	Settings types.Set    `tfsdk:"settings"`
	Profiles types.Map    `tfsdk:"profiles"`
}

// mgcpID is the id of the one ios_mgcp.
const mgcpID = "mgcp"

var mgcpProfileType = types.SetType{ElemType: types.StringType}

// NewMGCPResource returns the ios_mgcp resource.
func NewMGCPResource() resource.Resource { return &mgcpResource{} }

func (r *mgcpResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_mgcp"
}

// mgcpLines checks the global lines: each must be one of MGCP's.
type mgcpLines struct{ configLines }

func (mgcpLines) Description(context.Context) string {
	return "each must be a line that starts with mgcp or no mgcp"
}

func (v mgcpLines) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v mgcpLines) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	v.configLines.ValidateSet(ctx, req, resp)
	for _, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() {
			continue
		}
		line := strings.TrimPrefix(s.ValueString(), "no ")
		if f := strings.Fields(line); len(f) == 0 || f[0] != "mgcp" || len(f) > 1 && f[1] == "profile" {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid line",
				fmt.Sprintf("%q must start with mgcp or no mgcp; profiles go in profiles", s.ValueString()))
		}
	}
}

// mgcpProfiles checks the names and lines of the profiles.
type mgcpProfiles struct{}

var _ validator.Map = mgcpProfiles{}

func (mgcpProfiles) Description(context.Context) string {
	return "each must be a profile name and its lines"
}

func (v mgcpProfiles) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (mgcpProfiles) ValidateMap(ctx context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	for name, v := range req.ConfigValue.Elements() {
		if err := validateWord(name); err != nil {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid profile name", err.Error())
		}
		set, ok := v.(types.Set)
		if !ok || set.IsUnknown() {
			continue
		}
		if name == client.DefaultMGCPProfile && len(set.Elements()) == 0 {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid profile", "leave the default profile out while it has no lines")
		}
		in := validator.SetRequest{Path: req.Path.AtMapKey(name), ConfigValue: set}
		out := &validator.SetResponse{}
		configLines{}.ValidateSet(ctx, in, out)
		resp.Diagnostics.Append(out.Diagnostics...)
	}
}

func (r *mgcpResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	settings := linesAttribute("The global lines, whole, as the router shows them, such as `mgcp`, `mgcp call-agent 192.0.2.1` or `no mgcp timer receive-rtcp`. " +
		"A line the router does not show once set, such as one that states a default, fails the apply.")
	settings.Validators = []validator.Set{mgcpLines{}}
	resp.Schema = schema.Schema{
		Description: "Manages MGCP, the protocol by which a call agent runs the gateway's voice ports (`mgcp` and `mgcp profile`). " +
			"There is one per router, so declare this resource once. " +
			"**The resource owns every such line**: one it does not list is removed, and destroying it removes them all. " +
			"`ccm-manager` lines are not among them.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + mgcpID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"settings": settings,
			"profiles": schema.MapAttribute{
				ElementType: mgcpProfileType,
				Optional:    true,
				Computed:    true,
				Default:     mapdefault.StaticValue(types.MapValueMust(mgcpProfileType, nil)),
				Description: "The lines of each `mgcp profile`, by name. Leave out the `" + client.DefaultMGCPProfile +
					"` profile, which every router has, while it has no lines.",
				Validators: []validator.Map{mgcpProfiles{}},
			},
		},
	}
}

func (r *mgcpResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *mgcpResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != mgcpID {
		resp.Diagnostics.AddError("Invalid import id", "The id must be \""+mgcpID+"\".")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *mgcpResource) converge(ctx context.Context, desired client.MGCP) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "MGCP", func(cfg client.Lines) (string, error) {
			current, err := client.RunningMGCP(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildMGCPConfig(current, desired), nil
		})
	})
}

// write is Create and Update.
func (r *mgcpResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m mgcpModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.MGCP{Settings: stringsFromSet(ctx, m.Settings, &diags), Profiles: map[string][]string{}}
	slices.Sort(desired.Settings)
	for name, v := range m.Profiles.Elements() {
		if set, ok := v.(types.Set); ok {
			desired.Profiles[name] = stringsFromSet(ctx, set, &diags)
		}
	}
	if diags.HasError() {
		return diags
	}
	if err := r.converge(ctx, desired); err != nil {
		diags.AddError("Error writing MGCP", err.Error())
		return diags
	}
	m.ID = types.StringValue(mgcpID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *mgcpResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *mgcpResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *mgcpResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var current client.MGCP
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		current, err = client.RunningMGCP(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading MGCP", err.Error())
		return
	}
	profiles, diags := types.MapValueFrom(ctx, mgcpProfileType, current.Profiles)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &mgcpModel{
		ID:       types.StringValue(mgcpID),
		Settings: setOfStrings(ctx, types.StringType, current.Settings, &resp.Diagnostics),
		Profiles: profiles,
	})...)
}

// Delete removes every line of the resource.
func (r *mgcpResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.converge(ctx, client.MGCP{}); err != nil {
		resp.Diagnostics.AddError("Error removing MGCP", err.Error())
	}
}
