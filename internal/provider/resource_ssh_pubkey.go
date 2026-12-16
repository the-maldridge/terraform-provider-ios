package provider

import (
	"context"
	"fmt"
	"strings"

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
	_ resource.ResourceWithConfigure   = (*sshPubkeyResource)(nil)
	_ resource.ResourceWithImportState = (*sshPubkeyResource)(nil)
)

type sshPubkeyResource struct {
	cfg *Config
}

type sshPubkeyModel struct {
	ID        types.String `tfsdk:"id"`
	Username  types.String `tfsdk:"username"`
	PublicKey types.String `tfsdk:"public_key"`
	KeyHash   types.String `tfsdk:"key_hash"`
}

var _ resource.ResourceWithModifyPlan = (*sshPubkeyResource)(nil)

// NewSSHPubkeyResource returns the ios_ssh_pubkey resource.
func NewSSHPubkeyResource() resource.Resource {
	return &sshPubkeyResource{}
}

func (r *sshPubkeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_pubkey"
}

func (r *sshPubkeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a public key a user can log in with over SSH (`ip ssh pubkey-chain`). " +
			"Give the key as OpenSSH has it: the router keeps only a hash, which the provider works out. " +
			"A user can have several keys, each with a resource of its own; keys without one are left alone. " +
			"Creating one that the router already has adopts it. " +
			"After a user's last key is removed, the router keeps an empty entry for the user in its key list, which does nothing.\n\n" +
			"A provider that has no `password` refuses to remove the key it logs in with.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The user and the hash, separated by a space.",
			},
			"username": schema.StringAttribute{
				Required: true,
				Description: "The user the key logs in as. Refer to the `name` of an `ios_user`, if it has one, so that Terraform creates the user first. " +
					"Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a user name", check: validateUserName}},
			},
			"public_key": schema.StringAttribute{
				Required: true,
				Description: "The public key in OpenSSH format, `ssh-rsa AAAA... comment`: the one line of a `.pub` file. It must be an RSA key. " +
					"The comment is not sent to the router, and changing it changes nothing there. Another key replaces the resource.",
				Validators: []validator.String{stringFunc{desc: "must be an RSA public key in OpenSSH format", check: func(s string) error {
					_, err := client.SSHKeyHash(s)
					return err
				}}},
			},
			"key_hash": schema.StringAttribute{
				Computed:    true,
				Description: "The MD5 hash of the key, as in the router's `key-hash ssh-rsa`.",
			},
		},
	}
}

func (r *sshPubkeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *sshPubkeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	// The user and the key, or its hash. With the key, the state is
	// complete and the next plan has nothing to change.
	user, key, _ := strings.Cut(req.ID, " ")
	id := req.ID
	if hash, err := client.SSHKeyHash(key); err == nil {
		id = client.SSHKey{User: user, Hash: hash}.ID()
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("public_key"), key)...)
	}
	if _, err := client.ParseSSHKeyID(id); err != nil || validateUserName(user) != nil {
		resp.Diagnostics.AddError("Invalid import id", "The id must be a user name, a space, and an RSA public key in OpenSSH format or the key-hash the router shows.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func (r *sshPubkeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *sshPubkeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// key is the key m describes.
func (m sshPubkeyModel) key() (client.SSHKey, error) {
	hash, err := client.SSHKeyHash(m.PublicKey.ValueString())
	return client.SSHKey{User: m.Username.ValueString(), Hash: hash}, err
}

// ModifyPlan works out the hash, and replaces the resource when it is
// another one. The text of the key may change without that: the comment,
// or none at all after an import by hash.
func (r *sshPubkeyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan sshPubkeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID, plan.KeyHash = types.StringUnknown(), types.StringUnknown()
	if !plan.PublicKey.IsUnknown() {
		k, err := plan.key()
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("public_key"), "Invalid value", err.Error())
			return
		}
		plan.KeyHash = types.StringValue(k.Hash)
		if !plan.Username.IsUnknown() {
			plan.ID = types.StringValue(k.ID())
		}
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
	if req.State.Raw.IsNull() || plan.KeyHash.IsUnknown() {
		return
	}
	var old types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("key_hash"), &old)...)
	if !old.IsNull() && !old.Equal(plan.KeyHash) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("public_key"))
	}
}

// guardSSHKey is an error when removing the key could lock the provider
// out.
func guardSSHKey(cfg *Config, k client.SSHKey) error {
	if cfg.Password != "" || !strings.EqualFold(k.User, cfg.Username) {
		return nil
	}
	if cfg.SSHAgent {
		return fmt.Errorf("ios: the provider logs in as %s with a key from the SSH agent, which may be this one; give it a password, or a private_key_file instead of the agent, to remove the key", k.User)
	}
	mine, err := client.PrivateKeyHash(cfg.PrivateKeyFile)
	if err != nil {
		return fmt.Errorf("ios: cannot tell whether the provider logs in with this key: %w", err)
	}
	if mine == k.Hash {
		return fmt.Errorf("ios: the provider logs in as %s with this key; removing it would lock the provider out", k.User)
	}
	return nil
}

// set adds the key (present) or removes it.
func (r *sshPubkeyResource) set(ctx context.Context, k client.SSHKey, present bool) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the SSH key of "+k.User, func(cfg client.Lines) (string, error) {
			return client.BuildSSHKeyConfig(cfg, k, present)
		})
	})
}

// write is Create and Update. An update is of the text only, since
// another key is another resource, but it puts back a key that is gone.
func (r *sshPubkeyResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m sshPubkeyModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	k, err := m.key()
	if err == nil {
		err = r.set(ctx, k, true)
	}
	if err != nil {
		diags.AddError("Error adding SSH key", err.Error())
		return diags
	}
	m.ID, m.KeyHash = types.StringValue(k.ID()), types.StringValue(k.Hash)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *sshPubkeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m sshPubkeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	has := false
	k, err := client.ParseSSHKeyID(m.ID.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			has, err = client.RunningSSHKey(cfg, k)
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading SSH key", err.Error())
		return
	}
	if !has {
		resp.State.RemoveResource(ctx)
		return
	}
	// The router cannot tell the key itself: that stays as it was given.
	m.Username, m.KeyHash = types.StringValue(k.User), types.StringValue(k.Hash)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *sshPubkeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := client.ParseSSHKeyID(id.ValueString())
	if err == nil {
		err = guardSSHKey(r.cfg, k)
	}
	if err == nil {
		err = r.set(ctx, k, false)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing SSH key", err.Error())
	}
}
