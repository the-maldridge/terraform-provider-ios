package provider

import (
	"context"
	"fmt"
	"regexp"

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
	_ resource.ResourceWithConfigure   = (*ntpResource)(nil)
	_ resource.ResourceWithImportState = (*ntpResource)(nil)
)

type ntpResource struct {
	cfg *Config
}

type ntpModel struct {
	ID      types.String `tfsdk:"id"`
	Servers types.Set    `tfsdk:"servers"`
}

// ntpID is the id of the one ios_ntp.
const ntpID = "ntp"

// NewNTPResource returns the ios_ntp resource.
func NewNTPResource() resource.Resource {
	return &ntpResource{}
}

func (r *ntpResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ntp"
}

func (r *ntpResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the time servers of the router (`ntp server`). " +
			"There is one per router, so declare this resource once, with every server: what it does not list is removed, also when it is created. " +
			"Destroying it removes them all; other `ntp` settings are left as they are.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + ntpID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"servers": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "The servers, by IPv4 address or name. The router looks a name up when it is added, so it needs a working name server for that. " +
					"Servers with options, such as `prefer`, are not supported.",
				Validators: []validator.Set{eachString{desc: "must be addresses or host names", check: validateServer}},
			},
		},
	}
}

func (r *ntpResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *ntpResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *ntpResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *ntpResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var serverRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

func validateServer(s string) error {
	if !serverRe.MatchString(s) {
		return fmt.Errorf("%q must be an IPv4 address or a host name", s)
	}
	return nil
}

func (r *ntpResource) set(ctx context.Context, servers []string) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the NTP servers", func(cfg client.Lines) (string, error) {
			current, err := client.RunningNTPServers(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildNTPConfig(current, servers), nil
		})
	})
}

// write is Create and Update.
func (r *ntpResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m ntpModel
	diags.Append(plan.Get(ctx, &m)...)
	servers := stringsFromSet(ctx, m.Servers, &diags)
	if diags.HasError() {
		return diags
	}
	if err := r.set(ctx, servers); err != nil {
		diags.AddError("Error writing NTP servers", err.Error())
		return diags
	}
	m.ID = types.StringValue(ntpID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

// Read never removes the resource: having no servers is something a
// configuration can ask for.
func (r *ntpResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var servers []string
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		servers, err = client.RunningNTPServers(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading NTP servers", err.Error())
		return
	}
	m := ntpModel{ID: types.StringValue(ntpID), Servers: setOfStrings(ctx, types.StringType, servers, &resp.Diagnostics)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ntpResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.set(ctx, nil); err != nil {
		resp.Diagnostics.AddError("Error removing NTP servers", err.Error())
	}
}
