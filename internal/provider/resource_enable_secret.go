package provider

import (
	"context"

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
	_ resource.ResourceWithConfigure   = (*enableSecretResource)(nil)
	_ resource.ResourceWithImportState = (*enableSecretResource)(nil)
)

type enableSecretResource struct {
	cfg *Config
}

type enableSecretModel struct {
	ID             types.String `tfsdk:"id"`
	SecretHash     types.String `tfsdk:"secret_hash"`
	RemovePassword types.Bool   `tfsdk:"remove_password"`
}

// enableSecretID is the id of the one ios_enable_secret.
const enableSecretID = "enable-secret"

// NewEnableSecretResource returns the ios_enable_secret resource.
func NewEnableSecretResource() resource.Resource { return &enableSecretResource{} }

func (r *enableSecretResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_enable_secret"
}

func (r *enableSecretResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the secret that gets a login to privilege 15 (`enable secret`), and removes the older `enable password`, which the router stores readably. " +
			"There is one per router, so declare this resource once. Secrets for other levels are left as they are.\n\n" +
			"A changed secret makes the provider's own `enable_password` wrong from then on, also for the rest of that apply. " +
			"The provider needs that only when its user does not get privilege 15 at login. " +
			"Destroying the resource removes the secret, which is an error when the provider needs it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + enableSecretID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"secret_hash": schema.StringAttribute{
				Required:  true,
				Sensitive: true,
				Description: "The hash of the secret. Every IOS takes an MD5-crypt one, as `openssl passwd -1 -salt XXXX` makes it, with a salt of four characters. " +
					"Newer releases also take the `$8$` and `$9$` hashes their own configuration shows. " +
					"Anyone who reads the state can try to guess the secret from it, so make that long and random.",
				Validators: []validator.String{stringFunc{desc: "must be a hash, such as $1$salt$hash", check: validateSecretHash}},
			},
			"remove_password": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Whether to remove an `enable password`, which the router ignores once there is a secret. Defaults to true.",
			},
		},
	}
}

func (r *enableSecretResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *enableSecretResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *enableSecretResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *enableSecretResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// write is Create and Update.
func (r *enableSecretResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m enableSecretModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "enable secret", func(cfg client.Lines) (string, error) {
			current, err := client.RunningEnable(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildEnableConfig(current, m.SecretHash.ValueString(), m.RemovePassword.ValueBool()), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing enable secret", err.Error())
		return diags
	}
	m.ID = types.StringValue(enableSecretID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *enableSecretResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m enableSecretModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var e client.Enable
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		e, err = client.RunningEnable(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading enable secret", err.Error())
		return
	}
	if !e.HasSecret {
		resp.State.RemoveResource(ctx)
		return
	}
	m.ID = types.StringValue(enableSecretID)
	m.SecretHash = stringOrNull(e.SecretHash)
	// A password that is there has not been removed, which makes the next
	// plan do so. With none, what the configuration asked for stands.
	if e.HasPassword {
		m.RemovePassword = types.BoolValue(false)
	} else if m.RemovePassword.IsNull() {
		m.RemovePassword = types.BoolValue(true)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *enableSecretResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "enable secret", func(cfg client.Lines) (string, error) {
			current, err := client.RunningEnable(cfg)
			if err != nil || !current.HasSecret {
				return "", err
			}
			access, err := r.cfg.access(cfg)
			if err != nil {
				return "", err
			}
			if err := client.CheckEnableDelete(access); err != nil {
				return "", err
			}
			return "no enable secret", nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing enable secret", err.Error())
	}
}
