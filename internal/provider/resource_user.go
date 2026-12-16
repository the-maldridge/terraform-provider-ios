package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*userResource)(nil)
	_ resource.ResourceWithImportState = (*userResource)(nil)
)

type userResource struct {
	cfg *Config
}

type userModel struct {
	ID         types.String `tfsdk:"id"`
	Name       types.String `tfsdk:"name"`
	Privilege  types.Int64  `tfsdk:"privilege"`
	SecretHash types.String `tfsdk:"secret_hash"`
	Attributes types.String `tfsdk:"aaa_attribute_list"`
	Password   types.String `tfsdk:"password"`
}

// NewUserResource returns the ios_user resource.
func NewUserResource() resource.Resource {
	return &userResource{}
}

func (r *userResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (r *userResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a local user account (`username`). Creating the resource for a user that exists adopts it and changes only what differs. " +
			"The secret is given as its hash, which the router stores as it is, so a changed secret shows as drift.\n\n" +
			"**The account the provider logs in as is protected**: removing it or lowering its privilege is an error. " +
			"Use `terraform state rm` to stop managing it. " +
			"Its secret can be changed, which makes the provider's own `password` wrong from then on, also for the rest of that apply.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The user name.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The user name: up to 64 letters, digits, `_`, `.`, `@` or `-`. Changing it removes the user and creates another.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a user name", check: validateUserName}},
			},
			"privilege": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Description: "The privilege level, from 0 to 15; 15 can do everything. Defaults to 1.",
				Default:     int64default.StaticInt64(client.DefaultUserPrivilege),
				Validators:  []validator.Int64{between{0, 15}},
			},
			"aaa_attribute_list": schema.StringAttribute{
				Optional: true,
				Description: "The `ios_aaa_attribute_list` given to this user when it calls in (`aaa attribute list`). " +
					"Once set it can be changed but not left out: IOS may remove the whole user with the line, so that is an error.",
				Validators: []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			"password": schema.StringAttribute{
				Optional:  true,
				Computed:  true,
				Sensitive: true,
				Description: "A password the router keeps so that it can be read back (`password`), which PPP CHAP needs. " +
					"**It is in the state, and in the router's configuration, as good as in clear**, also with `service password-encryption`; use `secret_hash` where CHAP is not needed. " +
					"A user has one or the other. When omitted, the password stays as the router has it: IOS cannot take one away without removing the user.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{stringFunc{desc: "must be a password", check: validatePassword}},
			},
			"secret_hash": schema.StringAttribute{
				Optional:  true,
				Computed:  true,
				Sensitive: true,
				Description: "The hash of the secret. Every IOS takes an MD5-crypt one, as `openssl passwd -1 -salt XXXX` makes it, with a salt of four characters. " +
					"Newer releases also take the `$8$` and `$9$` hashes their own configuration shows. " +
					"Anyone who reads the state can try to guess the secret from it, so make that long and random. " +
					"A new user needs this or a `password`. When omitted, the secret stays as the router has it: IOS cannot take a secret away without removing the user. " +
					"It cannot be set for a user with a `password`: IOS does not replace one with a secret.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{stringFunc{desc: "must be a hash, such as $1$salt$hash", check: validateSecretHash}},
			},
		},
	}
}

func (r *userResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *userResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *userResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *userResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var userNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,63}$`)

func validateUserName(s string) error {
	if !userNameRe.MatchString(s) {
		return fmt.Errorf("%q must be 1 to 64 letters, digits, '_', '.', '@' or '-', and not start with one of the last three", s)
	}
	return nil
}

// validatePassword does not quote the value either.
func validatePassword(s string) error {
	if validateText(s) != nil {
		return errors.New("the password must be printable ASCII without a question mark, and not start or end with a space")
	}
	return nil
}

func (r *userResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m userModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !m.Password.IsNull() && !m.SecretHash.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("password"), "Invalid setting", "a user has a password or a secret_hash, not both")
	}
}

// validateSecretHash does not quote the value: it may be the secret
// itself, given by mistake.
func validateSecretHash(s string) error {
	if client.SecretHashType(s) == "" {
		return errors.New("the value is not a hash IOS takes, such as $1$salt$hash; to make one, use openssl passwd -1")
	}
	return nil
}

// own reports whether the provider logs in as name. IOS may not tell
// capitals from small letters, so neither does this.
func (r *userResource) own(name string) bool { return strings.EqualFold(name, r.cfg.Username) }

func (r *userResource) read(ctx context.Context, name string) (u *client.User, err error) {
	err = useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		u, err = client.RunningUser(cfg, name)
		return err
	})
	return u, err
}

func userState(u client.User) userModel {
	return userModel{
		ID:         types.StringValue(u.Name),
		Name:       types.StringValue(u.Name),
		Privilege:  types.Int64Value(int64(u.Privilege)),
		SecretHash: stringOrNull(u.SecretHash),
		Attributes: stringOrNull(u.AttributeList),
		Password:   stringOrNull(u.Password),
	}
}

// write is Create and Update.
func (r *userResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m userModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	name := m.Name.ValueString()
	list := m.Attributes.ValueString()
	desired := client.UserSettings{SecretHash: m.SecretHash.ValueString(), Password: m.Password.ValueString(), AttributeList: &list}
	if !m.Privilege.IsNull() && !m.Privilege.IsUnknown() {
		n := int(m.Privilege.ValueInt64())
		desired.Privilege = &n
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "user "+name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningUser(cfg, name)
			if err != nil {
				return "", err
			}
			if current != nil && desired.Privilege != nil && *desired.Privilege < current.Privilege && r.own(name) {
				return "", fmt.Errorf("ios: the provider logs in as %s; lowering its privilege from %d to %d could lock the provider out", name, current.Privilege, *desired.Privilege)
			}
			if p := desired.Password; p != "" && current != nil && p != current.Password && p != r.cfg.Password && r.cfg.Password != "" && r.own(name) {
				return "", fmt.Errorf("ios: the provider logs in as %s with another password; setting this one could lock the provider out", name)
			}
			return client.BuildUserConfig(name, current, desired)
		})
	})
	if err != nil {
		diags.AddError("Error writing user", err.Error())
		return diags
	}
	u, err := r.read(ctx, name)
	if err != nil || u == nil {
		diags.AddError("Error reading user", fmt.Sprintf("after the change: %v", err))
		return diags
	}
	m = userState(*u)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *userResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	u, err := r.read(ctx, id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading user", err.Error())
		return
	}
	if u == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := userState(*u)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *userResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := id.ValueString()
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "user "+name, func(cfg client.Lines) (string, error) {
			u, err := client.RunningUser(cfg, name)
			if err != nil {
				return "", err
			}
			return client.BuildUserDelete(u), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing user", err.Error())
	}
}
