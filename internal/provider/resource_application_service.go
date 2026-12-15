package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*applicationServiceResource)(nil)
	_ resource.ResourceWithImportState = (*applicationServiceResource)(nil)
)

type applicationServiceResource struct {
	cfg *Config
}

type applicationServiceModel struct {
	ID          types.String                 `tfsdk:"id"`
	Name        types.String                 `tfsdk:"name"`
	URL         types.String                 `tfsdk:"url"`
	Params      map[string]string            `tfsdk:"params"`
	Paramspaces map[string]map[string]string `tfsdk:"paramspaces"`
}

// NewApplicationServiceResource returns the ios_application_service
// resource.
func NewApplicationServiceResource() resource.Resource {
	return &applicationServiceResource{}
}

func (r *applicationServiceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_service"
}

func (r *applicationServiceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a script that handles calls (`service` under `application`). " +
			"A dial peer sends calls to it by name, with the `outbound_service` of `ios_dial_peer_voip`. " +
			"The script and its audio must already be on the router: this manages only the configuration. " +
			"Creating one that already exists adopts it and changes only what differs.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The name.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name of the service. Changing it replaces the service.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			"url": schema.StringAttribute{
				Required: true,
				Description: "Where the script is, such as `flash:/apps/menu.tcl`. The router does not say when there is no such file, so check the path. " +
					"To change it, the router has to remove the service and create it again; dial peers keep referring to it.",
				Validators: []validator.String{stringFunc{desc: "must be the URL of a script", check: validateScriptURL}},
			},
			"params": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "The parameters of the script (`param`), by name. The script decides which there are. Omit it for none.",
				Validators:  []validator.Map{paramMap{}},
			},
			"paramspaces": schema.MapAttribute{
				Optional:    true,
				ElementType: types.MapType{ElemType: types.StringType},
				Description: "Parameters in a named space (`paramspace`), by space and then by name. " +
					"A language is one: `english` with an `index` and the `location` of its audio. Omit it for none.",
				Validators: []validator.Map{paramMap{}},
			},
		},
	}
}

func (r *applicationServiceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *applicationServiceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

var scriptURLRe = regexp.MustCompile(`^[a-z][a-z0-9]*:\S+$`)

func validateScriptURL(s string) error {
	if err := validateWord(s); err != nil {
		return err
	}
	if !scriptURLRe.MatchString(s) {
		return fmt.Errorf("%q must start with a file system or protocol, as in flash:/apps/menu.tcl", s)
	}
	return nil
}

// paramMap checks a map of parameters, or a map of those: names must be
// one word, values text, and no map empty, since that reads back as null.
type paramMap struct{}

var _ validator.Map = paramMap{}

func (paramMap) Description(context.Context) string {
	return "must not be empty; names must be one word, and values plain text"
}

func (v paramMap) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (paramMap) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	checkParams(req.Path, req.ConfigValue, &resp.Diagnostics)
}

func checkParams(at path.Path, m basetypes.MapValue, diags *diag.Diagnostics) {
	if m.IsNull() || m.IsUnknown() {
		return
	}
	if len(m.Elements()) == 0 {
		diags.AddAttributeError(at, "Invalid value", "must not be empty; omit it instead")
	}
	for name, v := range m.Elements() {
		at := at.AtMapKey(name)
		if err := validateWord(name); err != nil {
			diags.AddAttributeError(at, "Invalid name", err.Error())
		}
		if v.IsNull() {
			diags.AddAttributeError(at, "Invalid value", "must not be null; omit it instead")
			continue
		}
		checkParam(at, v, diags)
	}
}

func checkParam(at path.Path, v attr.Value, diags *diag.Diagnostics) {
	switch v := v.(type) {
	case basetypes.MapValue:
		checkParams(at, v, diags)
	case basetypes.StringValue:
		if v.IsUnknown() {
			return
		}
		if err := validateText(v.ValueString()); err != nil {
			diags.AddAttributeError(at, "Invalid value", err.Error())
		}
	}
}

// write is Create and Update. A create that failed half way leaves a
// service the next apply adopts.
func (r *applicationServiceResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m applicationServiceModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.ApplicationService{Name: m.Name.ValueString(), URL: m.URL.ValueString(), Params: m.Params, Paramspaces: m.Paramspaces}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "service "+desired.Name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningApplicationService(cfg, desired.Name)
			if err != nil {
				return "", err
			}
			return client.BuildApplicationServiceConfig(current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing application service", err.Error())
		return diags
	}
	m.ID = m.Name
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *applicationServiceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *applicationServiceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *applicationServiceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var s *client.ApplicationService
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		s, err = client.RunningApplicationService(cfg, id.ValueString())
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading application service", err.Error())
		return
	}
	if s == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := applicationServiceModel{ID: id, Name: id, URL: types.StringValue(s.URL)}
	// A nil map is null, as when the configuration leaves it out.
	if len(s.Params) > 0 {
		m.Params = s.Params
	}
	if len(s.Paramspaces) > 0 {
		m.Paramspaces = s.Paramspaces
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *applicationServiceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "service "+id.ValueString(), func(cfg client.Lines) (string, error) {
			return client.BuildApplicationServiceDelete(cfg, id.ValueString())
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing application service", err.Error())
	}
}
