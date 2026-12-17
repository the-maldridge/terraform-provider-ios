package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*managementServicesResource)(nil)
	_ resource.ResourceWithImportState = (*managementServicesResource)(nil)
)

type managementServicesResource struct {
	cfg *Config
}

type managementServicesModel struct {
	ID         types.String `tfsdk:"id"`
	SSHVersion types.Int64  `tfsdk:"ssh_version"`
	SSHTimeout types.Int64  `tfsdk:"ssh_timeout"`
	SSHRetries types.Int64  `tfsdk:"ssh_authentication_retries"`
	SCP        types.Bool   `tfsdk:"scp_server"`
	HTTP       types.Bool   `tfsdk:"http_server"`
	HTTPS      types.Bool   `tfsdk:"https_server"`
	RSAKeyPair types.String `tfsdk:"ssh_rsa_keypair_name"`
}

// managementServicesID is the id of the one ios_management_services.
const managementServicesID = "management-services"

// NewManagementServicesResource returns the ios_management_services resource.
func NewManagementServicesResource() resource.Resource {
	return &managementServicesResource{}
}

func (r *managementServicesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_management_services"
}

func (r *managementServicesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	number := func(desc string, min, max, def int64) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional:    true,
			Computed:    true,
			Description: desc,
			Default:     int64default.StaticInt64(def),
			Validators:  []validator.Int64{between{min, max}},
		}
	}
	service := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{
			Optional:    true,
			Computed:    true,
			Description: desc,
			Default:     booldefault.StaticBool(false),
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages the SSH settings of the router and its SCP and web servers. " +
			"There is one per router, so declare this resource once. " +
			"**A setting that is left out is removed**: SSH takes the default of IOS and a server is off. " +
			"Nothing here turns SSH off: the provider logs in over it.\n\n" +
			"**Destroying it removes the settings below**: SSH returns to the defaults of IOS, which allow version 1, and the SCP and web servers are turned off.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + managementServicesID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"ssh_version": noDefault(number("The only SSH version the router takes (`ip ssh version`). It can only be set to 2. Omit it to take versions 1 and 2.", 2, 2, 0)),
			"ssh_rsa_keypair_name": schema.StringAttribute{
				Optional: true,
				Description: "The RSA key SSH uses (`ip ssh rsa keypair-name`), such as the `label` of an `ios_rsa_key`. " +
					"The router must have the key already. Omit it for IOS to pick one.",
				Validators: []validator.String{stringFunc{desc: "must be the label of a key", check: validateKeyLabel}},
			},
			"ssh_timeout": number("How many seconds a client has to log in (`ip ssh time-out`), from 1 to 120. A session that is logged in is not affected.", 1, 120, client.DefaultSSHTimeout),
			"ssh_authentication_retries": number("How often a client may try again to log in (`ip ssh authentication-retries`), from 0 to 5. "+
				"Clients that offer several keys use up tries: a low number can keep them out.", 0, 5, client.DefaultSSHRetries),
			"scp_server":   service("Whether files can be copied to and from the router with SCP (`ip scp server enable`)."),
			"http_server":  service("Whether the web server answers over HTTP (`ip http server`)."),
			"https_server": service("Whether the web server answers over HTTPS (`ip http secure-server`). Turning it on can make the router create a certificate."),
		},
	}
}

func (r *managementServicesResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *managementServicesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *managementServicesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *managementServicesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// between accepts a number from min to max.
type between struct{ min, max int64 }

var _ validator.Int64 = between{}

func (v between) Description(context.Context) string {
	if v.min == v.max {
		return fmt.Sprintf("must be %d", v.min)
	}
	return fmt.Sprintf("must be from %d to %d", v.min, v.max)
}

func (v between) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v between) ValidateInt64(ctx context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if n := req.ConfigValue.ValueInt64(); n < v.min || n > v.max {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s %s (got %d)", req.Path, v.Description(ctx), n))
	}
}

func (r *managementServicesResource) read(ctx context.Context, diags *diag.Diagnostics) (m managementServicesModel) {
	var v client.ManagementServices
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		v, err = client.RunningManagementServices(cfg)
		return err
	})
	if err != nil {
		diags.AddError("Error reading the management services", err.Error())
		return m
	}
	number := func(n *int) types.Int64 {
		if n == nil {
			return types.Int64Null()
		}
		return types.Int64Value(int64(*n))
	}
	return managementServicesModel{
		ID:         types.StringValue(managementServicesID),
		SSHVersion: number(v.SSHVersion),
		SSHTimeout: number(v.SSHTimeout),
		SSHRetries: number(v.SSHRetries),
		SCP:        types.BoolPointerValue(v.SCP),
		HTTP:       types.BoolPointerValue(v.HTTP),
		HTTPS:      types.BoolPointerValue(v.HTTPS),
		RSAKeyPair: stringOrNull(*v.RSAKeyPair),
	}
}

// write is Create and Update.
func (r *managementServicesResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m managementServicesModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	// A value that is not known is one the configuration leaves to the
	// router: nil.
	number := func(v types.Int64) *int {
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		n := int(v.ValueInt64())
		return &n
	}
	service := func(v types.Bool) *bool {
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		return v.ValueBoolPointer()
	}
	desired := client.ManagementServices{
		SSHVersion: number(m.SSHVersion), SSHTimeout: number(m.SSHTimeout), SSHRetries: number(m.SSHRetries),
		SCP: service(m.SCP), HTTP: service(m.HTTP), HTTPS: service(m.HTTPS),
		RSAKeyPair: m.RSAKeyPair.ValueStringPointer(),
	}
	if desired.RSAKeyPair == nil {
		// Left out, it is removed.
		desired.RSAKeyPair = new(string)
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the management services", func(cfg client.Lines) (string, error) {
			current, err := client.RunningManagementServices(cfg)
			if err != nil {
				return "", err
			}
			want := desired
			want.NoSSHVersion = m.SSHVersion.IsNull()
			return client.BuildManagementServicesConfig(current, want), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing the management services", err.Error())
		return diags
	}
	m = r.read(ctx, &diags)
	if diags.HasError() {
		return diags
	}
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *managementServicesResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	m := r.read(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete returns SSH to its defaults and turns the servers off.
func (r *managementServicesResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the management services", func(cfg client.Lines) (string, error) {
			current, err := client.RunningManagementServices(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildManagementServicesDelete(current), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing the management services", err.Error())
	}
}

// noDefault is a number that is null when left out.
func noDefault(a schema.Int64Attribute) schema.Int64Attribute {
	a.Computed, a.Default = false, nil
	return a
}
