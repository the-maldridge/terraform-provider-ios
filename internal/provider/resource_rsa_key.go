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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*rsaKeyResource)(nil)
	_ resource.ResourceWithImportState = (*rsaKeyResource)(nil)
)

type rsaKeyResource struct {
	cfg *Config
}

type rsaKeyModel struct {
	ID        types.String `tfsdk:"id"`
	Label     types.String `tfsdk:"label"`
	Modulus   types.Int64  `tfsdk:"modulus"`
	PublicKey types.String `tfsdk:"public_key"`
}

// NewRSAKeyResource returns the ios_rsa_key resource.
func NewRSAKeyResource() resource.Resource {
	return &rsaKeyResource{}
}

func (r *rsaKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rsa_key"
}

func (r *rsaKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a named, general purpose RSA key (`crypto key generate rsa`), such as the one SSH uses. " +
			"A router that already has a key of this name must be imported.\n\n" +
			"**The router's SSH host key changes with a new key**, so a later login fails until `known_hosts` has the new one, which `public_key` holds.\n\n" +
			"**Destroying it removes the key** (`crypto key zeroize rsa`). If SSH has no other key, it stops, and the provider can then only get in over the console (`serial_device`). " +
			"The same holds for a blank router: SSH does not run without a key, so the first one is made over the console.\n\n" +
			"IOS keeps a new key over a reload only once the configuration is saved; see `save_config`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The label.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"label": schema.StringAttribute{
				Required: true,
				Description: "The name of the key. Changing it removes the old key and makes a new one; " +
					"use `create_before_destroy` if it is the key SSH uses.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be the label of a key", check: validateKeyLabel}},
			},
			"modulus": schema.Int64Attribute{
				Required: true,
				Description: "The size of the key in bits, such as 2048. SSH version 2 needs 768 or more, and releases differ in the largest they take. " +
					"Changing it removes the key and makes a new one in the same session.",
				Validators: []validator.Int64{between{client.MinRSAModulus, client.MaxRSAModulus}},
			},
			"public_key": schema.StringAttribute{
				Computed:    true,
				Description: "The public key, as `ssh-rsa AAAA...`.",
			},
		},
	}
}

var keyLabelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func validateKeyLabel(s string) error {
	// NAME.server is a key IOS makes for itself.
	if !keyLabelRe.MatchString(s) || strings.HasSuffix(s, ".server") {
		return fmt.Errorf("%q must be letters, digits, dots, hyphens and underscores, and not end in .server", s)
	}
	return nil
}

func (r *rsaKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *rsaKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func rsaKeyState(k client.RSAKey) rsaKeyModel {
	return rsaKeyModel{
		ID:        types.StringValue(k.Label),
		Label:     types.StringValue(k.Label),
		Modulus:   types.Int64Value(int64(k.Modulus)),
		PublicKey: types.StringValue(k.PublicKey),
	}
}

// runningRSAKey reads the key; nil when there is none.
func runningRSAKey(ctx context.Context, cl *session, label string) (*client.RSAKey, error) {
	out, err := cl.Show(ctx, client.ShowRSAKeys)
	if err != nil {
		return nil, err
	}
	return client.RunningRSAKey(out, label)
}

func (r *rsaKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State, false)...)
}

func (r *rsaKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State, true)...)
}

// write makes the key. An update may find one of another size, which it
// replaces; a create must find none.
func (r *rsaKeyResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter, replace bool) (diags diag.Diagnostics) {
	var m rsaKeyModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	label, modulus := m.Label.ValueString(), int(m.Modulus.ValueInt64())
	var key *client.RSAKey
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		have, err := runningRSAKey(ctx, cl, label)
		if err != nil {
			return err
		}
		if have != nil && !replace {
			return fmt.Errorf("ios: the router already has a key %q; import it", label)
		}
		if have == nil || have.Modulus != modulus {
			commands := client.GenerateRSAKeyCommand(label, modulus)
			if have != nil {
				// Both in one session: once the key is gone a new
				// login may not be possible.
				commands = client.ZeroizeRSAKeyCommand(label) + "\n" + commands
			}
			said, err := cl.SendConfig(ctx, commands)
			if err != nil {
				return err
			}
			if have, err = runningRSAKey(ctx, cl, label); err != nil {
				return err
			}
			if have == nil || have.Modulus != modulus {
				return fmt.Errorf("ios: the router did not make the key %q of %d bits; it answered: %s", label, modulus, said)
			}
		}
		key = have
		return nil
	})
	if err != nil {
		diags.AddError("Error writing RSA key", err.Error())
		return diags
	}
	m = rsaKeyState(*key)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *rsaKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An import takes the id as the user typed it.
	err := validateKeyLabel(id.ValueString())
	var key *client.RSAKey
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) (err error) {
			key, err = runningRSAKey(ctx, cl, id.ValueString())
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading RSA key", err.Error())
		return
	}
	if key == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := rsaKeyState(*key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete removes the key; one that is gone is removed.
func (r *rsaKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	label := id.ValueString()
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		have, err := runningRSAKey(ctx, cl, label)
		if err != nil || have == nil {
			return err
		}
		if _, err := cl.SendConfig(ctx, client.ZeroizeRSAKeyCommand(label)); err != nil {
			return err
		}
		if have, err = runningRSAKey(ctx, cl, label); err == nil && have != nil {
			err = errors.New("ios: the router still has the key " + label)
		}
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing RSA key", err.Error())
	}
}
